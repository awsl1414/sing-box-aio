package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/notify"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	defaultAPILocalListen = "127.0.0.1:9090"
)

// StateStore 抽象 state.json 的原子读写存储。
type StateStore interface {
	Path() string
	Load() (*state.State, error)
	Save(st *state.State) error
}

// CoreManager 抽象 sing-box 内核版本探测、安装升级与静态校验能力。
type CoreManager interface {
	Version(ctx context.Context) (core.SemVer, error)
	Check(ctx context.Context, configPath string) error
	Install(ctx context.Context, opts core.InstallOptions) (*core.InstallResult, error)
}

// ECHKeyGenerator 抽象 ECH 密钥对生成能力（*core.Manager 默认实现）。
type ECHKeyGenerator interface {
	GenerateECHKeypair(ctx context.Context, serverName ...string) (keyPEM, configPEM string, err error)
}

// ControlAPI 抽象 sing-box 原生 Control API 客户端能力。
type ControlAPI interface {
	Version(ctx context.Context) (*core.APIVersion, error)
	Connections(ctx context.Context) (*core.ConnectionsSnapshot, error)
	ReloadConfigs(ctx context.Context, configPath string) error
	Proxies(ctx context.Context) (*core.ProxiesSnapshot, error)
}

// CertManager 抽象统一证书中心的解析、体检、导入、同步、绑定与移除能力。
type CertManager interface {
	ResolveCertRef(st *state.State, ref string) (*cert.ResolvedCert, error)
	InspectTag(st *state.State, tag string) (*cert.CertInfo, error)
	ListStatus(st *state.State) []cert.CertStatus
	ImportLocal(st *state.State, opts cert.ImportLocalOptions) (*cert.CertInfo, error)
	ImportRemote(ctx context.Context, st *state.State, opts cert.ImportRemoteOptions) (*cert.CertInfo, error)
	SyncOne(ctx context.Context, st *state.State, tag string, opts cert.SyncOptions) (*cert.SyncResult, error)
	SyncAll(ctx context.Context, st *state.State, opts cert.SyncOptions) []*cert.SyncResult
	Bind(st *state.State, target, tag string) error
	Remove(st *state.State, tag string, force bool) error
}

// GitLabPusher 抽象 GitLab 私有仓库订阅推送客户端。
type GitLabPusher interface {
	PushFiles(ctx context.Context, files []notify.GitLabFile, commitMessage string) (*notify.GitLabPushResult, error)
}

// TelegramSender 抽象 Telegram Bot 消息与附件推送客户端。
type TelegramSender interface {
	SendMessage(ctx context.Context, text, parseMode string) error
	SendDocument(ctx context.Context, filename string, content []byte, caption string) error
}

// SubscriptionRefresher 是在 Apply 成功后刷新订阅服务内存缓存的解耦钩子。
type SubscriptionRefresher interface {
	Refresh(ctx context.Context, st *state.State) error
}

// SubscriptionBundle 描述一次本地客户端订阅渲染产物（由客户端渲染器产出）。
type SubscriptionBundle struct {
	BaseURL     string              `json:"base_url,omitempty"`
	URIsText    string              `json:"uris_text,omitempty"`
	URIsBase64  string              `json:"uris_base64,omitempty"`
	SingBoxJSON []byte              `json:"singbox_json,omitempty"`
	MihomoYAML  []byte              `json:"mihomo_yaml,omitempty"`
	SummaryText string              `json:"summary_text,omitempty"`
	Files       []notify.GitLabFile `json:"files,omitempty"`
}

// SubscriptionRenderer 是生成全套客户端订阅内容的解耦钩子接口。
type SubscriptionRenderer interface {
	RenderBundle(ctx context.Context, st *state.State) (*SubscriptionBundle, error)
}

// Deps 集中声明 Service 所需的全部可注入依赖。
type Deps struct {
	Store           StateStore
	Core            CoreManager
	Cert            CertManager
	Registry        *protocol.Registry
	SysRunner       sys.Runner
	SysRootDir      string
	ServiceManager  sys.ServiceManager
	ScheduleManager sys.ScheduleManager
	Firewall        sys.FirewallManager
	FirewallCleanup func(ctx context.Context) error
	SubRefresher    SubscriptionRefresher
	SubRenderer     SubscriptionRenderer
	APIClient       func(st *state.State) ControlAPI
	GitLabClient    func(cfg state.GitLabConfig) (GitLabPusher, error)
	TelegramClient  func(cfg state.TelegramConfig) (TelegramSender, error)
	SelfSign        func(opts cert.SelfSignOptions) (*cert.SelfSignResult, error)
	RenderServer    func(st *state.State, opts render.ServerRenderOptions) ([]byte, error)
	SyncRulesets    func(ctx context.Context, st *state.State, opts routing.SyncOptions) (*routing.SyncReport, error)
	RegisterWARP    func(ctx context.Context, opts routing.WARPRegisterOptions) (state.WARPConfig, error)
	HostProber      func(ctx context.Context, opts sys.ProbeOptions) (sys.HostInfo, error)
	HealthProbe     func(ctx context.Context, st *state.State) error
	PortAvailable   func(network string, port int) bool
	DoctorDialer    sys.DialContextFunc
	SNIProber       func(ctx context.Context, hosts []string) []sys.SNIProbeResult
	SelfUpdater     func(currentVersion string) SelfUpdater
	Now             func() time.Time
	ProbeOptions    sys.ProbeOptions
	SelfBinaryPath  string
	CertDir         string
	CacheDBPath     string
}

// Service 是 CLI 与 TUI 100% 共享的应用编排层。
type Service struct {
	mu               sync.Mutex
	deps             Deps
	healthCheckDelay time.Duration
}

// NewService 使用注入的依赖构造 Service 实例。
func NewService(deps Deps) *Service {
	if deps.Registry == nil {
		deps.Registry = protocol.NewRegistry()
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.SelfSign == nil {
		deps.SelfSign = cert.GenerateSelfSigned
	}
	if deps.RenderServer == nil {
		deps.RenderServer = render.RenderServerConfig
	}
	if deps.SyncRulesets == nil {
		deps.SyncRulesets = routing.SyncRulesets
	}
	if deps.RegisterWARP == nil {
		deps.RegisterWARP = routing.RegisterWARP
	}
	if deps.HostProber == nil {
		deps.HostProber = sys.ProbeHost
	}
	if deps.SNIProber == nil {
		deps.SNIProber = func(ctx context.Context, hosts []string) []sys.SNIProbeResult {
			return sys.ProbeRealitySNIs(ctx, hosts, sys.DefaultSNIProbeTimeout)
		}
	}
	if deps.APIClient == nil {
		deps.APIClient = func(st *state.State) ControlAPI {
			if st == nil || !st.Core.API.Enabled || strings.TrimSpace(st.Core.API.Listen) == "" {
				return nil
			}
			return core.NewAPIClient(st.Core.API.Listen, st.Core.API.Secret, core.DefaultAPITimeout)
		}
	}
	if deps.GitLabClient == nil {
		deps.GitLabClient = func(cfg state.GitLabConfig) (GitLabPusher, error) {
			return notify.NewGitLabClient(cfg)
		}
	}
	if deps.TelegramClient == nil {
		deps.TelegramClient = func(cfg state.TelegramConfig) (TelegramSender, error) {
			return notify.NewTelegramClient(cfg)
		}
	}
	return &Service{
		deps:             deps,
		healthCheckDelay: defaultSettleDelay,
	}
}

func (s *Service) healthSettleDelay() time.Duration {
	if s.healthCheckDelay < 0 {
		return 0
	}
	return s.healthCheckDelay
}

// NewWiredService 自动探测宿主机 Init/防火墙并装配包含默认订阅渲染与重载触发器的生产依赖。
func NewWiredService(statePath string) *Service {
	store := state.NewStore(statePath)
	runner := sys.ExecRunner{}
	initSys := sys.DetectInitSystem("/", runner)

	var (
		svcMgr   sys.ServiceManager
		schedMgr sys.ScheduleManager
		fwMgr    sys.FirewallManager
	)
	if m, err := sys.NewServiceManager(initSys, sys.ManagerOptions{Runner: runner}); err == nil {
		svcMgr = m
	}
	if m, err := sys.NewScheduleManager(initSys, sys.ManagerOptions{Runner: runner}); err == nil {
		schedMgr = m
	}
	if m, err := sys.NewFirewallManager(runner); err == nil {
		fwMgr = m
	}

	binaryPath := core.DefaultBinaryPath
	if st, err := store.Load(); err == nil && strings.TrimSpace(st.Core.BinaryPath) != "" {
		binaryPath = st.Core.BinaryPath
	}

	selfBin := app.DefaultSelfBinaryPath
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		selfBin = exe
	}

	return NewService(Deps{
		Store:           store,
		Core:            core.NewManager(binaryPath),
		Cert:            cert.NewManager(),
		Registry:        protocol.NewRegistry(),
		SysRunner:       runner,
		ServiceManager:  svcMgr,
		ScheduleManager: schedMgr,
		Firewall:        fwMgr,
		FirewallCleanup: func(ctx context.Context) error {
			return sys.CleanupAllManagedFirewalls(ctx, runner, "/")
		},
		ProbeOptions:   sys.ProbeOptions{Runner: runner},
		SelfBinaryPath: selfBin,
		CertDir:        cert.DefaultManagedCertDir,
		SubRenderer:    DefaultSubscriptionRenderer{},
		SubRefresher:   subServerReloadRefresher{svcMgr: svcMgr},
	})
}

func (s *Service) registry() *protocol.Registry {
	if s.deps.Registry == nil {
		return protocol.NewRegistry()
	}
	return s.deps.Registry
}

func (s *Service) now() time.Time {
	if s.deps.Now == nil {
		return time.Now().UTC()
	}
	return s.deps.Now().UTC()
}

func (s *Service) certDir() string {
	if p := strings.TrimSpace(s.deps.CertDir); p != "" {
		return p
	}
	return cert.DefaultManagedCertDir
}

func (s *Service) cacheDBPath(st *state.State) string {
	if p := strings.TrimSpace(s.deps.CacheDBPath); p != "" {
		return p
	}
	if root := strings.TrimSpace(s.deps.SysRootDir); root != "" && filepath.Clean(root) != "/" {
		return filepath.Join(root, strings.TrimPrefix(render.DefaultCacheDBPath, "/"))
	}
	if st != nil {
		if cacheDir := strings.TrimSpace(st.Routing.Ruleset.CacheDir); cacheDir != "" &&
			filepath.Clean(cacheDir) != filepath.Clean(routing.DefaultCacheDir) {
			return filepath.Join(filepath.Dir(cacheDir), "cache.db")
		}
	}
	if certDir := s.certDir(); filepath.Clean(certDir) != filepath.Clean(cert.DefaultManagedCertDir) {
		return filepath.Join(filepath.Dir(certDir), "cache.db")
	}
	if s.deps.Store != nil {
		if sp := strings.TrimSpace(s.deps.Store.Path()); sp != "" &&
			filepath.Clean(sp) != filepath.Clean(state.DefaultStatePath) &&
			filepath.Clean(configPathOf(st)) != filepath.Clean(DefaultConfigPath) {
			return filepath.Join(filepath.Dir(sp), "cache.db")
		}
	}
	return render.DefaultCacheDBPath
}

// FirewallSyncResult 描述一次仅防火墙规则同步的结果。
type FirewallSyncResult struct {
	Synced      bool     `json:"synced"`
	Backend     string   `json:"backend,omitempty"`
	AllowCount  int      `json:"allow_count"`
	UDPHopCount int      `json:"udp_hop_count"`
	Warnings    []string `json:"warnings,omitempty"`
}

func (s *Service) detectNFTDropChainWarnings(ctx context.Context) []string {
	if s.deps.SysRunner == nil {
		return nil
	}
	chains, err := sys.DetectNFTDropChains(ctx, s.deps.SysRunner)
	if err != nil || len(chains) == 0 {
		return nil
	}
	return []string{
		fmt.Sprintf(
			"检测到外部 nftables 存在 policy drop 的 input 基链（%s）；请确认已在这些链中放行 sing-box 与订阅服务监听端口，否则外部流量仍会被丢弃",
			strings.Join(chains, ", "),
		),
	}
}

// SyncFirewall 仅加载 state.json 并同步自有防火墙规则，绝不重载或重启 sing-box（避免 ExecStartPre 死锁）。
func (s *Service) SyncFirewall(ctx context.Context) (*FirewallSyncResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	plan := sys.BuildFirewallPlan(st)
	res := &FirewallSyncResult{
		AllowCount:  len(plan.AllowRules),
		UDPHopCount: len(plan.UDPHops),
	}
	if s.deps.Firewall == nil {
		return res, nil
	}
	res.Backend = string(s.deps.Firewall.Backend())
	if err := s.deps.Firewall.Apply(ctx, plan); err != nil {
		return res, app.SystemError("firewall_sync_failed", fmt.Sprintf("同步防火墙规则失败: %v", err), err)
	}
	res.Synced = true
	if res.Backend == string(sys.FirewallNFTables) {
		res.Warnings = append(res.Warnings, s.detectNFTDropChainWarnings(ctx)...)
	}
	return res, nil
}

func (s *Service) selfBinaryPath() string {
	if p := strings.TrimSpace(s.deps.SelfBinaryPath); p != "" {
		return p
	}
	return app.DefaultSelfBinaryPath
}

func (s *Service) loadState() (*state.State, error) {
	if s.deps.Store == nil {
		return nil, app.SystemError("store_missing", "未配置状态存储", nil)
	}
	st, err := s.deps.Store.Load()
	if err != nil {
		if app.IsPermissionError(err) {
			return nil, app.PermissionError("permission_denied", fmt.Sprintf("无权读取状态文件 %s: %v", s.deps.Store.Path(), err), err)
		}
		if errors.Is(err, state.ErrNotFound) {
			return nil, app.NotFoundError("state_not_found", fmt.Sprintf("未找到状态文件 %s，请先执行 init", s.deps.Store.Path()), err)
		}
		if errors.Is(err, state.ErrValidation) {
			return nil, app.ValidationError("state_invalid", fmt.Sprintf("状态文件校验失败: %v", err), err)
		}
		return nil, app.SystemError("state_load_failed", fmt.Sprintf("读取状态文件失败: %v", err), err)
	}
	return st, nil
}

func (s *Service) saveState(st *state.State) error {
	if s.deps.Store == nil {
		return app.SystemError("store_missing", "未配置状态存储", nil)
	}
	if err := s.deps.Store.Save(st); err != nil {
		if app.IsPermissionError(err) {
			return app.PermissionError("permission_denied", fmt.Sprintf("无权保存状态文件 %s: %v", s.deps.Store.Path(), err), err)
		}
		if errors.Is(err, state.ErrValidation) {
			return app.ValidationError("state_invalid", fmt.Sprintf("状态校验失败: %v", err), err)
		}
		return app.SystemError("state_save_failed", fmt.Sprintf("保存状态文件失败: %v", err), err)
	}
	return nil
}

func (s *Service) syncCoreBinaryPath(st *state.State) {
	if mgr, ok := s.deps.Core.(*core.Manager); ok && st != nil && strings.TrimSpace(st.Core.BinaryPath) != "" {
		mgr.BinaryPath = st.Core.BinaryPath
	}
}

// 初始化与全景状态

// ProgressEvent 描述初始化部署期间的单条真实进度或日志事件。
type ProgressEvent struct {
	StepIndex int       `json:"step_index"` // 0..StepTotal-1；-1 表示纯日志行
	StepTotal int       `json:"step_total"`
	StepTitle string    `json:"step_title"`
	Status    string    `json:"status"` // "running" | "done" | "warn" | "error" | "log"
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

// InitProgressSteps 定义 Service.Init 按真实执行顺序发射的 6 个部署阶段标题。
var InitProgressSteps = [6]string{
	"检查端口可用性",
	"探测服务器环境与公网网络",
	"安装与校验 sing-box 内核",
	"生成内置安全证书与协议凭据",
	"渲染服务端配置并静态校验",
	"同步防火墙并启动代理与订阅服务",
}

func emitProgress(fn func(ProgressEvent), ev ProgressEvent) {
	if fn == nil {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	fn(ev)
}

func emitInitStep(fn func(ProgressEvent), idx int, status, msg string) {
	if fn == nil {
		return
	}
	title := ""
	if idx >= 0 && idx < len(InitProgressSteps) {
		title = InitProgressSteps[idx]
	}
	emitProgress(fn, ProgressEvent{
		StepIndex: idx,
		StepTotal: len(InitProgressSteps),
		StepTitle: title,
		Status:    status,
		Message:   msg,
	})
}

func shortDigestPrefix(s string, n int) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) <= n || n <= 0 {
		return trimmed
	}
	return trimmed[:n]
}

// InitOptions 控制一键初始化行为。
type InitOptions struct {
	Force            bool
	ForceInstallCore bool
	CoreVersion      string
	CoreBeta         bool
	HostnameTag      string
	ConfigPath       string
	BinaryPath       string
	SelfSignSNI      string
	VLESSPort        int
	HY2Port          int
	AnyTLSPort       int
	SubPort          int
	DisableSubServer bool
	// AutoResolvePorts 为 true 时显式授权将冲突端口改为实测空闲端口并记录警告；默认 false，遇冲突报错且不写盘。
	AutoResolvePorts bool
	NAT64DNS         string
	DisableNAT64     bool
	EnableKTLS       *bool
	SkipCoreInstall  bool
	// PortAvailable 为可注入的端口可用性探测钩子；为空时默认尝试 net.Listen 并立即关闭。
	PortAvailable func(network string, port int) bool
	// OnProgress 在各真实阶段推进与关键明细产生时被回调；为 nil 时零开销且完全向后兼容。
	OnProgress func(ProgressEvent)
}

// InitResult 汇总一键初始化执行结果。
type InitResult struct {
	Host                sys.HostInfo `json:"host"`
	StatePath           string       `json:"state_path"`
	ConfigPath          string       `json:"config_path"`
	CoreVersion         string       `json:"core_version"`
	CoreInstalled       bool         `json:"core_installed"`
	SelfSignedSHA256    string       `json:"self_signed_sha256"`
	EnabledProtocols    []string     `json:"enabled_protocols"`
	Apply               *ApplyResult `json:"apply"`
	SingBoxStarted      bool         `json:"sing_box_started"`
	SubServerStarted    bool         `json:"sub_server_started"`
	SchedulesConfigured []string     `json:"schedules_configured,omitempty"`
	Warnings            []string     `json:"warnings,omitempty"`
}

// Init 执行全生命周期一键初始化。
func (s *Service) Init(ctx context.Context, opts InitOptions) (*InitResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	onProgress := opts.OnProgress

	var st *state.State
	if s.deps.Store != nil {
		existing, err := s.deps.Store.Load()
		if err != nil {
			if app.IsPermissionError(err) {
				return nil, app.PermissionError("permission_denied", fmt.Sprintf("无权读取状态文件 %s: %v", s.deps.Store.Path(), err), err)
			}
		} else if existing != nil && !opts.Force {
			return nil, app.ValidationError("already_initialized", fmt.Sprintf("检测到已有状态文件 %s，如需重新初始化请指定 Force", s.deps.Store.Path()), nil)
		}
	}

	st, err := state.DefaultState()
	if err != nil {
		return nil, app.SystemError("init_default_state_failed", fmt.Sprintf("生成默认状态失败: %v", err), err)
	}

	if p := strings.TrimSpace(opts.ConfigPath); p != "" {
		st.Core.ConfigPath = p
	}
	if p := strings.TrimSpace(opts.BinaryPath); p != "" {
		st.Core.BinaryPath = p
	}
	portAvail := s.portAvailableFunc(opts.PortAvailable)
	if err := resolveInitPorts(st, opts, portAvail); err != nil {
		return nil, err
	}

	// 阶段 0：前置全端口冲突检测必须在探测外网、安装内核、生成证书、落盘 state.json 与启服务之前完成。
	candidates := buildInitPortCandidates(st)
	portLabels := make([]string, 0, len(candidates))
	for _, c := range candidates {
		portLabels = append(portLabels, fmt.Sprintf("%d/%s", c.port, c.network))
	}
	portListText := strings.Join(portLabels, ", ")
	emitInitStep(onProgress, 0, "running", "待检测端口: "+portListText)

	conflicts, err := detectInitPortConflicts(st, portAvail)
	if err != nil {
		emitInitStep(onProgress, 0, "error", err.Error())
		return nil, err
	}
	var portWarnings []string
	if len(conflicts) > 0 {
		conflictParts := make([]string, 0, len(conflicts))
		for _, c := range conflicts {
			conflictParts = append(conflictParts, fmt.Sprintf("%s %d/%s", c.DisplayName, c.Port, c.Network))
		}
		conflictSummary := strings.Join(conflictParts, ", ")
		if !opts.AutoResolvePorts {
			conflictErr := &InitPortConflictError{Conflicts: conflicts}
			emitInitStep(onProgress, 0, "error", "检测到端口冲突: "+conflictSummary)
			return nil, app.ValidationError("port_in_use", conflictErr.Error(), conflictErr)
		}
		portWarnings, err = applyInitPortConflictResolutions(st, conflicts)
		if err != nil {
			emitInitStep(onProgress, 0, "error", err.Error())
			return nil, err
		}
		for _, warn := range portWarnings {
			emitInitStep(onProgress, 0, "log", warn)
		}
		emitInitStep(onProgress, 0, "warn", "存在冲突并已按授权调整: "+conflictSummary)
	} else {
		emitInitStep(onProgress, 0, "done", "全部端口可用: "+portListText)
	}

	if sni := strings.TrimSpace(opts.SelfSignSNI); sni != "" {
		st.Certificates.SelfSigned.SNI = sni
	}

	// 将内置自签证书路径对齐到可注入的 CertDir（默认 app.DefaultCertsDir）。
	certDir := s.certDir()
	st.Certificates.SelfSigned.CertPath = filepath.Join(certDir, "self.pem")
	st.Certificates.SelfSigned.KeyPath = filepath.Join(certDir, "self.key")

	// 阶段 1：探测服务器环境与公网网络。
	emitInitStep(onProgress, 1, "running", "正在识别系统架构、公网地址与防火墙类型")
	probeOpts := s.deps.ProbeOptions
	probeOpts.DetectGeo = true
	hostInfo, err := s.deps.HostProber(ctx, probeOpts)
	if err != nil {
		emitInitStep(onProgress, 1, "error", fmt.Sprintf("探测宿主机环境失败: %v", err))
		return nil, app.SystemError("init_probe_failed", fmt.Sprintf("探测宿主机环境失败: %v", err), err)
	}
	st.Server.IPv4 = hostInfo.PublicIPv4
	st.Server.IPv6 = hostInfo.PublicIPv6
	st.Server.GeoCountry = firstNonEmpty(hostInfo.Geo.Country, hostInfo.Geo.CountryCode)
	st.Server.GeoRegion = strings.TrimSpace(hostInfo.Geo.Region)
	st.Server.GeoASN = strings.TrimSpace(hostInfo.Geo.ASN)
	st.Server.GeoOrg = strings.TrimSpace(hostInfo.Geo.Org)
	isIPv6Only := hostInfo.IPv6Only || sys.IsIPv6Only(hostInfo.PublicIPv4, hostInfo.PublicIPv6)
	hostInfo.IPv6Only = isIPv6Only
	if opts.DisableNAT64 {
		st.Server.NAT64Enabled = false
	} else if dns := strings.TrimSpace(opts.NAT64DNS); dns != "" {
		st.Server.NAT64Enabled = true
		st.Server.NAT64DNS = dns
	} else if isIPv6Only {
		st.Server.NAT64Enabled = true
		st.Server.NAT64DNS = sys.DefaultNAT64DNS
	}
	// 默认保持 OutputIPMode="auto" 与 ClientIPv6="auto"，由订阅服务按客户端 IP 协议族自适应，
	// 并在单栈宿主机上自动收敛至可用公网协议栈。
	if tag := strings.TrimSpace(opts.HostnameTag); tag != "" {
		st.Server.HostnameTag = tag
	} else if hn, hnErr := os.Hostname(); hnErr == nil && strings.TrimSpace(hn) != "" {
		st.Server.HostnameTag = strings.TrimSpace(hn)
	}
	st.Server.KTLSEnabled = opts.EnableKTLS != nil && *opts.EnableKTLS && hostInfo.KTLSSupported

	if onProgress != nil {
		osLabel := strings.TrimSpace(strings.TrimSpace(hostInfo.OSName + " " + hostInfo.OSVersion))
		if osLabel == "" {
			osLabel = "Linux"
		}
		archLabel := firstNonEmpty(hostInfo.Arch, "unknown")
		fwLabel := "未检测到"
		if s.deps.Firewall != nil {
			if b := strings.TrimSpace(string(s.deps.Firewall.Backend())); b != "" {
				fwLabel = b
			}
		}
		emitInitStep(onProgress, 1, "log", fmt.Sprintf("系统与防火墙: %s (%s) · 防火墙=%s", osLabel, archLabel, fwLabel))

		var ipParts []string
		if v4 := strings.TrimSpace(hostInfo.PublicIPv4); v4 != "" {
			ipParts = append(ipParts, "IPv4 "+v4)
		}
		if v6 := strings.TrimSpace(hostInfo.PublicIPv6); v6 != "" {
			ipParts = append(ipParts, "IPv6 "+v6)
		}
		addrSummary := strings.Join(ipParts, " · ")
		if addrSummary == "" {
			addrSummary = "未检测到公网 IP"
		}
		var geoParts []string
		for _, g := range []string{st.Server.GeoCountry, st.Server.GeoRegion, st.Server.GeoASN, st.Server.GeoOrg} {
			if trimmed := strings.TrimSpace(g); trimmed != "" {
				geoParts = append(geoParts, trimmed)
			}
		}
		if len(geoParts) > 0 {
			emitInitStep(onProgress, 1, "log", fmt.Sprintf("公网网络: %s（%s）", addrSummary, strings.Join(geoParts, " / ")))
		} else {
			emitInitStep(onProgress, 1, "log", "公网网络: "+addrSummary)
		}
		if isIPv6Only {
			if st.Server.NAT64Enabled {
				emitInitStep(onProgress, 1, "log", fmt.Sprintf("检测到纯 IPv6 环境，已开启 NAT64 兼容（DNS64: %s）", st.Server.NAT64DNS))
			} else {
				emitInitStep(onProgress, 1, "log", "检测到纯 IPv6 环境（已按参数关闭 NAT64 兼容）")
			}
		}
		summaryParts := []string{fmt.Sprintf("%s (%s)", osLabel, archLabel)}
		if addrSummary != "" {
			summaryParts = append(summaryParts, addrSummary)
		}
		summaryParts = append(summaryParts, fwLabel)
		emitInitStep(onProgress, 1, "done", strings.Join(summaryParts, " · "))
	}

	res := &InitResult{
		Host:       hostInfo,
		ConfigPath: configPathOf(st),
		Warnings:   portWarnings,
	}
	if s.deps.Store != nil {
		res.StatePath = s.deps.Store.Path()
	}

	// 阶段 2：安装与校验 sing-box 内核。
	emitInitStep(onProgress, 2, "running", "正在检测本地 sing-box 内核")
	s.syncCoreBinaryPath(st)
	if s.deps.Core != nil {
		ver, verErr := s.deps.Core.Version(ctx)
		needInstall := opts.ForceInstallCore || verErr != nil || !ver.AtLeast(core.MinVersion)
		if needInstall && !opts.SkipCoreInstall {
			targetDesc := "官方最新稳定版"
			if v := strings.TrimSpace(opts.CoreVersion); v != "" {
				targetDesc = "v" + strings.TrimPrefix(v, "v")
			} else if opts.CoreBeta {
				targetDesc = "最新测试版"
			}
			emitInitStep(onProgress, 2, "log", fmt.Sprintf("正在下载并校验官方 sing-box 内核（%s）", targetDesc))
			installRes, installErr := s.deps.Core.Install(ctx, core.InstallOptions{
				Version: opts.CoreVersion,
				Beta:    opts.CoreBeta,
				Arch:    hostInfo.Arch,
			})
			if installErr != nil {
				emitInitStep(onProgress, 2, "error", fmt.Sprintf("安装 sing-box 内核失败: %v", installErr))
				return nil, fmt.Errorf("安装 sing-box 内核失败: %w", installErr)
			}
			st.Core.Version = installRes.Version
			if installRes.BinaryPath != "" {
				st.Core.BinaryPath = installRes.BinaryPath
			}
			res.CoreInstalled = true
			res.CoreVersion = installRes.Version
			binPath := firstNonEmpty(installRes.BinaryPath, st.Core.BinaryPath)
			emitInitStep(onProgress, 2, "log", fmt.Sprintf("内核已就绪: v%s（%s）", strings.TrimPrefix(installRes.Version, "v"), binPath))
			emitInitStep(onProgress, 2, "done", fmt.Sprintf("已安装 v%s · %s", strings.TrimPrefix(installRes.Version, "v"), binPath))
		} else if verErr == nil {
			st.Core.Version = ver.String()
			res.CoreVersion = ver.String()
			emitInitStep(onProgress, 2, "done", fmt.Sprintf("复用已有内核 v%s · %s", strings.TrimPrefix(ver.String(), "v"), st.Core.BinaryPath))
		} else {
			res.Warnings = append(res.Warnings, fmt.Sprintf("跳过内核安装，当前探测结果: %v", verErr))
			emitInitStep(onProgress, 2, "log", fmt.Sprintf("跳过安装（当前探测结果: %v）", verErr))
			emitInitStep(onProgress, 2, "warn", "已跳过内核安装，请确认宿主机已安装 sing-box >= 1.14")
		}
	} else {
		emitInitStep(onProgress, 2, "warn", "未配置内核管理器，跳过安装与校验")
	}

	// 阶段 3：生成内置安全证书与协议凭据。
	emitInitStep(onProgress, 3, "running", "正在生成 ECDSA P-256 自签证书与默认协议凭据")
	ssRes, err := s.deps.SelfSign(cert.SelfSignOptions{
		SNI:       st.Certificates.SelfSigned.SNI,
		ValidDays: cert.DefaultSelfSignedValidDays,
		CertPath:  st.Certificates.SelfSigned.CertPath,
		KeyPath:   st.Certificates.SelfSigned.KeyPath,
		Now:       s.now,
	})
	if err != nil {
		emitInitStep(onProgress, 3, "error", fmt.Sprintf("生成 ECDSA P-256 自签证书失败: %v", err))
		return nil, fmt.Errorf("生成 ECDSA P-256 自签证书失败: %w", err)
	}
	st.Certificates.SelfSigned.SHA256 = ssRes.SHA256
	st.Certificates.SelfSigned.PubKeySHA256 = ssRes.PubKeySHA256
	res.SelfSignedSHA256 = ssRes.SHA256
	emitInitStep(onProgress, 3, "log", fmt.Sprintf("ECDSA P-256 自签证书已生成: SNI=%s · 指纹=%s…", st.Certificates.SelfSigned.SNI, shortDigestPrefix(ssRes.SHA256, 12)))
	emitInitStep(onProgress, 3, "log", fmt.Sprintf("Reality 密钥对已就绪: SNI=%s · 公钥=%s…", st.Protocols.VLESSReality.SNI, shortDigestPrefix(st.Protocols.VLESSReality.PublicKey, 12)))
	emitInitStep(onProgress, 3, "log", fmt.Sprintf("主力协议端口: VLESS-Reality:%d/tcp · Hysteria2:%d/udp · AnyTLS:%d/tcp", st.Protocols.VLESSReality.Port, st.Protocols.Hysteria2.Port, st.Protocols.AnyTLS.Port))
	emitInitStep(onProgress, 3, "done", fmt.Sprintf("证书 SNI=%s · 3 个主力协议凭据就绪", st.Certificates.SelfSigned.SNI))

	// 阶段 4：渲染服务端配置并静态校验。
	emitInitStep(onProgress, 4, "running", fmt.Sprintf("正在写入 state.json 与 %s 并执行 sing-box check", configPathOf(st)))
	applyRes, err := s.ApplyWithOptions(ctx, st, ApplyOptions{SkipReload: true, SkipSubRefresh: true})
	if err != nil {
		emitInitStep(onProgress, 4, "error", fmt.Sprintf("渲染或校验配置失败: %v", err))
		return nil, err
	}
	res.Apply = applyRes
	res.EnabledProtocols = enabledProtocolNames(st)
	if res.StatePath != "" {
		emitInitStep(onProgress, 4, "log", "已写入状态文件: "+res.StatePath)
	}
	emitInitStep(onProgress, 4, "log", fmt.Sprintf("已写入服务端配置 %s 并通过 sing-box check 静态校验", applyRes.ConfigPath))
	emitInitStep(onProgress, 4, "done", fmt.Sprintf("静态校验通过 · 已启用 %d 个主力协议", len(res.EnabledProtocols)))

	// 阶段 5：同步防火墙并启动代理与订阅服务。
	emitInitStep(onProgress, 5, "running", "正在同步防火墙并启动代理与订阅服务")
	if applyRes.FirewallSynced {
		emitInitStep(onProgress, 5, "log", fmt.Sprintf("防火墙（%s）独立表/链精准放行已同步", applyRes.FirewallBackend))
	} else if s.deps.Firewall == nil {
		emitInitStep(onProgress, 5, "log", "未检测到可托管防火墙后端，已跳过放行同步")
	}

	if s.deps.ServiceManager != nil {
		sbSpec := sys.DefaultSingBoxServiceSpec(st.Core.BinaryPath, configPathOf(st))
		sbSpec.ExecStartPre = []string{sys.FormatSyncFirewallExecStartPre(s.selfBinaryPath(), res.StatePath)}
		if err := s.deps.ServiceManager.Install(ctx, sbSpec); err != nil {
			emitInitStep(onProgress, 5, "error", fmt.Sprintf("安装 sing-box 服务单元失败: %v", err))
			return nil, app.SystemError("init_install_singbox_failed", fmt.Sprintf("安装 sing-box 服务单元失败: %v", err), err)
		}
		if err := s.deps.ServiceManager.Start(ctx, sys.SingBoxServiceName); err != nil {
			emitInitStep(onProgress, 5, "error", fmt.Sprintf("启动 sing-box 服务失败: %v", err))
			return nil, app.SystemError("init_start_singbox_failed", fmt.Sprintf("启动 sing-box 服务失败: %v", err), err)
		}
		if err := s.probeServiceHealth(ctx, st); err != nil {
			emitInitStep(onProgress, 5, "error", fmt.Sprintf("sing-box 启动后探活失败: %v", err))
			return nil, app.SystemError("init_probe_singbox_failed", fmt.Sprintf("sing-box 启动后探活失败: %v", err), err)
		}
		res.SingBoxStarted = true
		emitInitStep(onProgress, 5, "log", "sing-box 服务已启动并通过探活")

		if st.Subscription.Server.Enabled {
			subSpec := sys.DefaultSubServerServiceSpec(s.selfBinaryPath(), res.StatePath)
			if err := s.deps.ServiceManager.Install(ctx, subSpec); err != nil {
				emitInitStep(onProgress, 5, "error", fmt.Sprintf("安装订阅服务单元失败: %v", err))
				return nil, app.SystemError("init_install_sub_failed", fmt.Sprintf("安装订阅服务单元失败: %v", err), err)
			}
			if err := s.deps.ServiceManager.Start(ctx, sys.SubServerServiceName); err != nil {
				emitInitStep(onProgress, 5, "error", fmt.Sprintf("启动订阅服务失败: %v", err))
				return nil, app.SystemError("init_start_sub_failed", fmt.Sprintf("启动订阅服务失败: %v", err), err)
			}
			res.SubServerStarted = true
			emitInitStep(onProgress, 5, "log", fmt.Sprintf("内置订阅服务已启动（监听 %s）", st.Subscription.Server.Listen))
		} else {
			emitInitStep(onProgress, 5, "log", "已按配置禁用内置订阅服务")
		}
	} else {
		emitInitStep(onProgress, 5, "log", "未配置服务管理器，跳过服务安装与启动")
	}

	if s.deps.ScheduleManager != nil {
		if st.Certificates.SyncSchedule.Enabled {
			if interval, parseErr := parseScheduleInterval(st.Certificates.SyncSchedule.Interval); parseErr == nil {
				execCmd := buildScheduleExec(s.selfBinaryPath(), res.StatePath, "cert sync")
				if err := s.deps.ScheduleManager.SetSchedule(ctx, sys.CertSyncScheduleName, interval, execCmd); err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("配置证书定时同步失败: %v", err))
					emitInitStep(onProgress, 5, "log", fmt.Sprintf("⚠ 配置证书定时同步失败: %v", err))
				} else {
					res.SchedulesConfigured = append(res.SchedulesConfigured, sys.CertSyncScheduleName)
					emitInitStep(onProgress, 5, "log", "已配置证书定时同步任务")
				}
			}
		}
		if st.Routing.Ruleset.Schedule.Enabled {
			if interval, parseErr := parseScheduleInterval(st.Routing.Ruleset.Schedule.Interval); parseErr == nil {
				execCmd := buildScheduleExec(s.selfBinaryPath(), res.StatePath, "route ruleset sync")
				if err := s.deps.ScheduleManager.SetSchedule(ctx, sys.RulesetSyncScheduleName, interval, execCmd); err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("配置规则集定时同步失败: %v", err))
					emitInitStep(onProgress, 5, "log", fmt.Sprintf("⚠ 配置规则集定时同步失败: %v", err))
				} else {
					res.SchedulesConfigured = append(res.SchedulesConfigured, sys.RulesetSyncScheduleName)
					emitInitStep(onProgress, 5, "log", "已配置规则集定时同步任务")
				}
			}
		}
	}

	var doneParts []string
	if applyRes.FirewallSynced {
		doneParts = append(doneParts, "防火墙("+applyRes.FirewallBackend+")")
	}
	if res.SingBoxStarted {
		doneParts = append(doneParts, "sing-box 已启动")
	}
	if res.SubServerStarted {
		doneParts = append(doneParts, "订阅服务("+st.Subscription.Server.Listen+") 已启动")
	}
	if len(doneParts) == 0 {
		doneParts = append(doneParts, "服务同步步骤完成")
	}
	emitInitStep(onProgress, 5, "done", strings.Join(doneParts, " · "))

	return res, nil
}

// APIStatusSummary 描述原生 Control API 在全景状态中的聚合信息。
type APIStatusSummary struct {
	Enabled         bool   `json:"enabled"`
	Available       bool   `json:"available"`
	Listen          string `json:"listen,omitempty"`
	Version         string `json:"version,omitempty"`
	ConnectionCount int    `json:"connection_count"`
	DownloadTotal   int64  `json:"download_total"`
	UploadTotal     int64  `json:"upload_total"`
	Error           string `json:"error,omitempty"`
}

// SubscriptionStatusSummary 描述订阅服务与外部推送配置状态（不含敏感凭据）。
type SubscriptionStatusSummary struct {
	Enabled         bool              `json:"enabled"`
	Listen          string            `json:"listen"`
	TLSMode         string            `json:"tls_mode"`
	PublicURL       string            `json:"public_url,omitempty"`
	Service         sys.ServiceStatus `json:"service"`
	GitLabEnabled   bool              `json:"gitlab_enabled"`
	TelegramEnabled bool              `json:"telegram_enabled"`
}

// StatusReport 聚合系统全维度运行态快照（可直接供 --json 与 TUI 仪表盘消费）。
type StatusReport struct {
	Host             sys.HostInfo              `json:"host"`
	GeoCountry       string                    `json:"geo_country,omitempty"`
	GeoRegion        string                    `json:"geo_region,omitempty"`
	GeoASN           string                    `json:"geo_asn,omitempty"`
	GeoOrg           string                    `json:"geo_org,omitempty"`
	NAT64Enabled     bool                      `json:"nat64_enabled"`
	NAT64DNS         string                    `json:"nat64_dns,omitempty"`
	CoreVersion      string                    `json:"core_version,omitempty"`
	CoreError        string                    `json:"core_error,omitempty"`
	SingBoxService   sys.ServiceStatus         `json:"sing_box_service"`
	API              APIStatusSummary          `json:"api"`
	Protocols        []ProtocolSummary         `json:"protocols"`
	Certificates     []cert.CertStatus         `json:"certificates"`
	ExpiringCerts    []cert.CertStatus         `json:"expiring_certs,omitempty"`
	WarnBeforeDays   int                       `json:"warn_before_days"`
	FirewallBackend  string                    `json:"firewall_backend"`
	Subscription     SubscriptionStatusSummary `json:"subscription"`
	CloudflaredOn    bool                      `json:"cloudflared_enabled"`
	WARPEnabled      bool                      `json:"warp_enabled"`
	ExternalOutbound int                       `json:"external_outbound_count"`
	Warnings         []string                  `json:"warnings,omitempty"`
}

// Status 聚合宿主机、内核、服务、API 连接数、协议端口、证书预警、防火墙与订阅全景状态。
func (s *Service) Status(ctx context.Context) (*StatusReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}

	report := &StatusReport{
		GeoCountry:       st.Server.GeoCountry,
		GeoRegion:        st.Server.GeoRegion,
		GeoASN:           st.Server.GeoASN,
		GeoOrg:           st.Server.GeoOrg,
		NAT64Enabled:     st.Server.NAT64Enabled,
		NAT64DNS:         st.Server.NAT64DNS,
		WarnBeforeDays:   cert.WarnBeforeDays(st),
		FirewallBackend:  string(sys.FirewallNone),
		CloudflaredOn:    st.Tunnel.Cloudflared.Enabled,
		WARPEnabled:      st.Routing.WARP.Enabled,
		ExternalOutbound: len(st.Routing.ExternalOutbounds),
		Subscription: SubscriptionStatusSummary{
			Enabled:         st.Subscription.Server.Enabled,
			Listen:          st.Subscription.Server.Listen,
			TLSMode:         st.Subscription.Server.TLSMode,
			PublicURL:       st.Subscription.Server.PublicURL,
			GitLabEnabled:   st.Subscription.GitLab.Enabled,
			TelegramEnabled: st.Subscription.Telegram.Enabled,
		},
		API: APIStatusSummary{
			Enabled: st.Core.API.Enabled,
			Listen:  st.Core.API.Listen,
		},
	}

	probeOpts := s.deps.ProbeOptions
	probeOpts.SkipPublicIP = true
	if hostInfo, hErr := s.deps.HostProber(ctx, probeOpts); hErr == nil {
		hostInfo.PublicIPv4 = st.Server.IPv4
		hostInfo.PublicIPv6 = st.Server.IPv6
		if st.Server.OutputIPMode == "v4" || st.Server.OutputIPMode == "v6" {
			hostInfo.PreferOutputIP = st.Server.OutputIPMode
		} else {
			hostInfo.PreferOutputIP = sys.DefaultPreferOutputIP(st.Server.IPv4, st.Server.IPv6)
		}
		hostInfo.IPv6Only = sys.IsIPv6Only(st.Server.IPv4, st.Server.IPv6)
		hostInfo.Geo = sys.GeoInfo{
			Country: st.Server.GeoCountry,
			Region:  st.Server.GeoRegion,
			ASN:     st.Server.GeoASN,
			Org:     st.Server.GeoOrg,
		}
		report.Host = hostInfo
	} else {
		report.Warnings = append(report.Warnings, fmt.Sprintf("探测宿主机信息失败: %v", hErr))
	}

	s.syncCoreBinaryPath(st)
	if s.deps.Core != nil {
		if ver, vErr := s.deps.Core.Version(ctx); vErr == nil {
			report.CoreVersion = ver.String()
		} else {
			report.CoreVersion = st.Core.Version
			report.CoreError = vErr.Error()
		}
	} else {
		report.CoreVersion = st.Core.Version
	}

	if s.deps.ServiceManager != nil {
		if svc, sErr := s.deps.ServiceManager.Status(ctx, sys.SingBoxServiceName); sErr == nil {
			report.SingBoxService = svc
		} else {
			report.SingBoxService = sys.ServiceStatus{Name: sys.SingBoxServiceName, State: "unknown"}
			report.Warnings = append(report.Warnings, fmt.Sprintf("查询 sing-box 服务状态失败: %v", sErr))
		}
		if subSvc, sErr := s.deps.ServiceManager.Status(ctx, sys.SubServerServiceName); sErr == nil {
			report.Subscription.Service = subSvc
		} else {
			report.Subscription.Service = sys.ServiceStatus{Name: sys.SubServerServiceName, State: "unknown"}
		}
	}

	if st.Core.API.Enabled && s.deps.APIClient != nil {
		if api := s.deps.APIClient(st); api != nil {
			var apiErrs []string
			if ver, vErr := api.Version(ctx); vErr == nil && ver != nil {
				report.API.Version = ver.Version
				report.API.Available = true
			} else if vErr != nil {
				apiErrs = append(apiErrs, vErr.Error())
			}
			if conns, cErr := api.Connections(ctx); cErr == nil && conns != nil {
				report.API.ConnectionCount = len(conns.Connections)
				report.API.DownloadTotal = conns.DownloadTotal
				report.API.UploadTotal = conns.UploadTotal
				report.API.Available = true
			} else if cErr != nil {
				apiErrs = append(apiErrs, cErr.Error())
			}
			if len(apiErrs) > 0 && !report.API.Available {
				report.API.Error = strings.Join(apiErrs, "; ")
			}
		}
	}

	report.Protocols = s.buildProtocolSummaries(st)

	if s.deps.Cert != nil {
		report.Certificates = s.deps.Cert.ListStatus(st)
		for _, cs := range report.Certificates {
			if cs.Expired || cs.ExpiringSoon {
				report.ExpiringCerts = append(report.ExpiringCerts, cs)
			}
		}
	}

	if s.deps.Firewall != nil {
		report.FirewallBackend = string(s.deps.Firewall.Backend())
		if report.FirewallBackend == string(sys.FirewallNFTables) {
			nftCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			report.Warnings = append(report.Warnings, s.detectNFTDropChainWarnings(nftCtx)...)
			cancel()
		}
	}

	return report, nil
}

// 协议与端口管理

// ProtocolSummary 描述单个协议的开关、端口、证书与就绪度摘要。
type ProtocolSummary struct {
	Name            string                    `json:"name"`
	DisplayName     string                    `json:"display_name"`
	Group           string                    `json:"group"`
	Transport       string                    `json:"transport"`
	Enabled         bool                      `json:"enabled"`
	Port            int                       `json:"port"`
	Ports           []protocol.PortBinding    `json:"ports,omitempty"`
	CertRef         string                    `json:"cert_ref,omitempty"`
	HopPorts        []string                  `json:"hop_ports,omitempty"`
	ExtraPorts      []int                     `json:"extra_ports,omitempty"`
	Ready           bool                      `json:"ready"`
	ReadinessStatus string                    `json:"readiness_status"`
	NeedsDomainCert bool                      `json:"needs_domain_cert,omitempty"`
	MissingItems    []string                  `json:"missing_items,omitempty"`
	ClientSupport   []string                  `json:"client_support,omitempty"`
	CompatNote      string                    `json:"compat_note,omitempty"`
	Checks          []protocol.ReadinessCheck `json:"checks,omitempty"`
}

// ProtoSetOptions 覆盖全部 8 协议可调参数（指针字段为 nil 表示保持原值；Enable=true 时校验就绪度并同步启用）。
type ProtoSetOptions struct {
	Port              *int
	SNI               *string
	UUID              *string
	Password          *string
	Username          *string
	STLSPassword      *string
	SSPassword        *string
	Path              *string
	CDNHost           *string
	CDNAddresses      *[]string
	TLS               *bool
	CertRef           *string
	QUIC              *bool
	ECHEnabled        *bool
	ObfsType          *string
	ObfsPassword      *string
	ObfsMinPacketSize *int
	ObfsMaxPacketSize *int
	HopIntervalMax    *string
	BBRProfile        *string
	UpMbps            *int
	DownMbps          *int
	IPMode            *string
	SSMethod          *string
	Enable            bool
}

// ProtoResetResult 返回凭据重置后的协议名与 Apply 结果。
type ProtoResetResult struct {
	Protocol string       `json:"protocol"`
	Apply    *ApplyResult `json:"apply"`
}

// PortHopListResult 描述协议的 UDP 端口跳跃/复用清单。
type PortHopListResult struct {
	Protocol   string   `json:"protocol"`
	TargetPort int      `json:"target_port"`
	HopPorts   []string `json:"hop_ports,omitempty"`
	ExtraPorts []int    `json:"extra_ports,omitempty"`
}

// ProtoList 返回全部 8 个注册协议的状态摘要。
func (s *Service) ProtoList(_ context.Context) ([]ProtocolSummary, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	return s.buildProtocolSummaries(st), nil
}

func (s *Service) buildProtocolSummaries(st *state.State) []ProtocolSummary {
	reg := s.registry()
	list := reg.List()
	out := make([]ProtocolSummary, 0, len(list))
	for _, d := range list {
		item := ProtocolSummary{
			Name:        d.Name,
			DisplayName: d.DisplayName,
			Group:       d.DefaultGroup,
			Transport:   d.Transport,
			Ports:       d.RequiredPorts(st),
		}
		switch d.Name {
		case "vless_reality":
			item.Enabled = st.Protocols.VLESSReality.Enabled
			item.Port = st.Protocols.VLESSReality.Port
		case "hysteria2":
			item.Enabled = st.Protocols.Hysteria2.Enabled
			item.Port = st.Protocols.Hysteria2.Port
			item.CertRef = st.Protocols.Hysteria2.CertRef
			item.HopPorts = slices.Clone(st.Protocols.Hysteria2.HopPorts)
		case "anytls":
			item.Enabled = st.Protocols.AnyTLS.Enabled
			item.Port = st.Protocols.AnyTLS.Port
			item.CertRef = st.Protocols.AnyTLS.CertRef
		case "tuic_v5":
			item.Enabled = st.Protocols.TUICv5.Enabled
			item.Port = st.Protocols.TUICv5.Port
			item.CertRef = st.Protocols.TUICv5.CertRef
			item.ExtraPorts = slices.Clone(st.Protocols.TUICv5.ExtraPorts)
		case "vmess_ws":
			item.Enabled = st.Protocols.VMessWS.Enabled
			item.Port = st.Protocols.VMessWS.Port
			item.CertRef = st.Protocols.VMessWS.CertRef
		case "naive":
			item.Enabled = st.Protocols.Naive.Enabled
			item.Port = st.Protocols.Naive.Port
			item.CertRef = st.Protocols.Naive.CertRef
		case "shadowtls_ss2022":
			item.Enabled = st.Protocols.ShadowTLSSS2022.Enabled
			item.Port = st.Protocols.ShadowTLSSS2022.Port
		case "vless_httpupgrade_ech":
			item.Enabled = st.Protocols.VLESSHTTPUpgradeECH.Enabled
			item.Port = st.Protocols.VLESSHTTPUpgradeECH.Port
			item.CertRef = st.Protocols.VLESSHTTPUpgradeECH.CertRef
		}
		rep := protocol.CheckReadiness(st, d.Name)
		item.Ready = rep.Ready
		item.ReadinessStatus = string(rep.Status)
		item.NeedsDomainCert = rep.NeedsDomainCert
		item.MissingItems = slices.Clone(rep.MissingItems)
		item.ClientSupport = slices.Clone(rep.ClientSupport)
		item.CompatNote = rep.CompatNote
		item.Checks = slices.Clone(rep.Checks)
		out = append(out, item)
	}
	return out
}

// ProtoDisable 禁用指定协议并原子生效。
func (s *Service) ProtoDisable(ctx context.Context, name string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	proto := strings.TrimSpace(strings.ToLower(name))
	if err := setProtocolEnabledState(st, proto, false); err != nil {
		return nil, err
	}
	return s.Apply(ctx, st)
}

func (s *Service) ensureECHKeypair(ctx context.Context, st *state.State) error {
	if st == nil {
		return nil
	}
	cfg := &st.Protocols.VLESSHTTPUpgradeECH
	if !cfg.ECHEnabled || strings.TrimSpace(cfg.ECHKey) != "" {
		return nil
	}
	gen, ok := s.deps.Core.(ECHKeyGenerator)
	if !ok {
		return nil
	}
	s.syncCoreBinaryPath(st)
	firstCDNAddr := ""
	if len(cfg.CDNAddresses) > 0 {
		firstCDNAddr = cfg.CDNAddresses[0]
	}
	serverName := firstNonEmpty(cfg.CDNHost, firstCDNAddr, st.Certificates.SelfSigned.SNI, core.DefaultECHServerName)
	keyPEM, configPEM, err := gen.GenerateECHKeypair(ctx, serverName)
	if err != nil {
		return fmt.Errorf("自动生成 ECH 密钥对失败: %w", err)
	}
	cfg.ECHKey = keyPEM
	cfg.ECHConfig = configPEM
	return nil
}

// ProtoResetUUID 重置指定协议的 UUID/密钥/密码凭据并原子生效。
func (s *Service) ProtoResetUUID(ctx context.Context, name string) (*ProtoResetResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	proto := strings.TrimSpace(strings.ToLower(name))
	d, ok := s.registry().Get(proto)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", name), nil)
	}
	if err := d.ResetCredentials(st); err != nil {
		return nil, app.SystemError("protocol_reset_failed", fmt.Sprintf("重置协议 %s 凭据失败: %v", proto, err), err)
	}
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	return &ProtoResetResult{Protocol: proto, Apply: applyRes}, nil
}

// PortHopAdd 为 hysteria2 添加 UDP 跳跃端口/区间，或为 tuic_v5 添加额外复用端口，并联动防火墙生效。
func (s *Service) PortHopAdd(ctx context.Context, proto, spec string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	trimmedSpec := strings.TrimSpace(spec)
	from, to, err := sys.ParsePortRange(trimmedSpec)
	if err != nil {
		return nil, app.ValidationError("port_hop_invalid", fmt.Sprintf("无效端口范围 %q: %v", spec, err), err)
	}

	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "hysteria2":
		canonical := formatPortRangeSpec(from, to)
		if owner, conflict := stateUDPPortRangeOwner(st, "", from, to, canonical); conflict {
			return nil, app.ValidationError("port_in_use", fmt.Sprintf("跳跃端口范围 %s/udp 与 %s 冲突", canonical, owner), nil)
		}
		if !slices.Contains(st.Protocols.Hysteria2.HopPorts, canonical) {
			st.Protocols.Hysteria2.HopPorts = append(st.Protocols.Hysteria2.HopPorts, canonical)
		}
	case "tuic_v5":
		if from != to {
			return nil, app.ValidationError("port_hop_invalid", "tuic_v5 extra_ports 仅支持单端口", nil)
		}
		if st.Protocols.TUICv5.Port > 0 && from == st.Protocols.TUICv5.Port {
			return nil, app.ValidationError("port_in_use", fmt.Sprintf("tuic_v5 extra_ports 端口 %d 不能与主监听端口重复", from), nil)
		}
		if owner, conflict := stateUDPPortRangeOwner(st, "tuic_v5", from, from, ""); conflict {
			return nil, app.ValidationError("port_in_use", fmt.Sprintf("端口 %d/udp 与 %s 冲突", from, owner), nil)
		}
		if !slices.Contains(st.Protocols.TUICv5.ExtraPorts, from) {
			st.Protocols.TUICv5.ExtraPorts = append(st.Protocols.TUICv5.ExtraPorts, from)
		}
	default:
		return nil, app.ValidationError("port_hop_unsupported", fmt.Sprintf("协议 %q 不支持 UDP 端口跳跃或复用（仅支持 hysteria2 / tuic_v5）", proto), nil)
	}
	return s.Apply(ctx, st)
}

// PortHopDel 移除 hysteria2 跳跃端口/区间或 tuic_v5 额外复用端口，并联动防火墙生效。
func (s *Service) PortHopDel(ctx context.Context, proto, spec string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	from, to, err := sys.ParsePortRange(strings.TrimSpace(spec))
	if err != nil {
		return nil, app.ValidationError("port_hop_invalid", fmt.Sprintf("无效端口范围 %q: %v", spec, err), err)
	}

	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "hysteria2":
		canonical := formatPortRangeSpec(from, to)
		st.Protocols.Hysteria2.HopPorts = slices.DeleteFunc(st.Protocols.Hysteria2.HopPorts, func(item string) bool {
			if strings.TrimSpace(item) == canonical || strings.TrimSpace(item) == strings.TrimSpace(spec) {
				return true
			}
			f2, t2, pErr := sys.ParsePortRange(item)
			return pErr == nil && f2 == from && t2 == to
		})
	case "tuic_v5":
		if from != to {
			return nil, app.ValidationError("port_hop_invalid", "tuic_v5 extra_ports 仅支持单端口", nil)
		}
		st.Protocols.TUICv5.ExtraPorts = slices.DeleteFunc(st.Protocols.TUICv5.ExtraPorts, func(p int) bool {
			return p == from
		})
	default:
		return nil, app.ValidationError("port_hop_unsupported", fmt.Sprintf("协议 %q 不支持 UDP 端口跳跃或复用", proto), nil)
	}
	return s.Apply(ctx, st)
}

// PortHopList 查询 hysteria2 或 tuic_v5 的端口跳跃/复用列表。
func (s *Service) PortHopList(_ context.Context, proto string) (*PortHopListResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "hysteria2":
		return &PortHopListResult{
			Protocol:   "hysteria2",
			TargetPort: st.Protocols.Hysteria2.Port,
			HopPorts:   slices.Clone(st.Protocols.Hysteria2.HopPorts),
		}, nil
	case "tuic_v5":
		return &PortHopListResult{
			Protocol:   "tuic_v5",
			TargetPort: st.Protocols.TUICv5.Port,
			ExtraPorts: slices.Clone(st.Protocols.TUICv5.ExtraPorts),
		}, nil
	default:
		return nil, app.ValidationError("port_hop_unsupported", fmt.Sprintf("协议 %q 不支持 UDP 端口跳跃或复用", proto), nil)
	}
}

// 统一证书管理中心

// CertSelfSignOptions 描述自签证书生成参数。
type CertSelfSignOptions struct {
	SNI       string
	ValidDays int
}

// CertSelfSignResult 描述自签证书生成与原子生效结果。
type CertSelfSignResult struct {
	Cert  *cert.SelfSignResult `json:"cert"`
	Apply *ApplyResult         `json:"apply"`
}

// CertImportResult 描述本地或远端证书导入结果。
type CertImportResult struct {
	Info  *cert.CertInfo `json:"info"`
	Apply *ApplyResult   `json:"apply,omitempty"`
}

// CertReloadResult 描述校验并重载受影响服务的结果。
type CertReloadResult struct {
	ConfigChecked   bool     `json:"config_checked"`
	ReloadedTargets []string `json:"reloaded_targets,omitempty"`
}

// CertSyncReport 汇总证书增量同步、重载与 Telegram 告警结果。
type CertSyncReport struct {
	Results       []*cert.SyncResult `json:"results"`
	Reloaded      bool               `json:"reloaded"`
	ReloadTargets []string           `json:"reload_targets,omitempty"`
	AlertsSent    int                `json:"alerts_sent"`
	AlertErrors   []string           `json:"alert_errors,omitempty"`
}

// ScheduleResult 描述定时任务配置结果。
type ScheduleResult struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Interval string `json:"interval,omitempty"`
	Backend  string `json:"backend,omitempty"`
}

// CertList 返回全部证书看板状态。
func (s *Service) CertList(_ context.Context) ([]cert.CertStatus, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	return s.deps.Cert.ListStatus(st), nil
}

// CertInspect 体检指定证书的本地文件与合规信息。
func (s *Service) CertInspect(_ context.Context, tag string) (*cert.CertInfo, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	return s.deps.Cert.InspectTag(st, tag)
}

// CertSelfSign 重新生成内置 ECDSA P-256 自签证书并原子生效。
func (s *Service) CertSelfSign(ctx context.Context, opts CertSelfSignOptions) (*CertSelfSignResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	sni := strings.TrimSpace(opts.SNI)
	if sni == "" {
		sni = st.Certificates.SelfSigned.SNI
	}
	if sni == "" {
		sni = cert.DefaultSelfSignedSNI
	}
	certPath := st.Certificates.SelfSigned.CertPath
	keyPath := st.Certificates.SelfSigned.KeyPath
	if certPath == "" || keyPath == "" {
		certPath = filepath.Join(s.certDir(), "self.pem")
		keyPath = filepath.Join(s.certDir(), "self.key")
	}

	certDir := filepath.Dir(certPath)
	keyDir := filepath.Dir(keyPath)
	if err := os.MkdirAll(certDir, 0o755); err != nil {
		return nil, app.SystemError("cert_mkdir_failed", fmt.Sprintf("创建证书目录 %s 失败: %v", certDir, err), err)
	}
	if err := os.MkdirAll(keyDir, 0o755); err != nil {
		return nil, app.SystemError("cert_mkdir_failed", fmt.Sprintf("创建私钥目录 %s 失败: %v", keyDir, err), err)
	}

	oldCert, err := snapshotFile(certPath, 0o644)
	if err != nil {
		return nil, app.SystemError("cert_backup_failed", fmt.Sprintf("备份旧自签证书失败: %v", err), err)
	}
	oldKey, err := snapshotFile(keyPath, 0o600)
	if err != nil {
		return nil, app.SystemError("cert_backup_failed", fmt.Sprintf("备份旧自签私钥失败: %v", err), err)
	}

	tmpCertFile, err := os.CreateTemp(certDir, ".self-cert-*.tmp")
	if err != nil {
		return nil, app.SystemError("cert_tmp_failed", fmt.Sprintf("创建临时证书文件失败: %v", err), err)
	}
	tmpCertPath := tmpCertFile.Name()
	_ = tmpCertFile.Close()

	tmpKeyFile, err := os.CreateTemp(keyDir, ".self-key-*.tmp")
	if err != nil {
		_ = os.Remove(tmpCertPath)
		return nil, app.SystemError("cert_tmp_failed", fmt.Sprintf("创建临时私钥文件失败: %v", err), err)
	}
	tmpKeyPath := tmpKeyFile.Name()
	_ = tmpKeyFile.Close()

	cleanupTmp := func() {
		_ = os.Remove(tmpCertPath)
		_ = os.Remove(tmpKeyPath)
	}

	ssRes, err := s.deps.SelfSign(cert.SelfSignOptions{
		SNI:       sni,
		ValidDays: opts.ValidDays,
		CertPath:  tmpCertPath,
		KeyPath:   tmpKeyPath,
		Now:       s.now,
	})
	if err != nil {
		cleanupTmp()
		return nil, err
	}

	if err := os.Rename(tmpCertPath, certPath); err != nil {
		cleanupTmp()
		return nil, app.SystemError("cert_replace_failed", fmt.Sprintf("原子替换自签证书 %s 失败: %v", certPath, err), err)
	}
	if err := os.Rename(tmpKeyPath, keyPath); err != nil {
		cleanupTmp()
		_ = restoreFileSnapshot(certPath, oldCert)
		return nil, app.SystemError("cert_replace_failed", fmt.Sprintf("原子替换自签私钥 %s 失败: %v", keyPath, err), err)
	}

	ssRes.CertPath = certPath
	ssRes.KeyPath = keyPath
	st.Certificates.SelfSigned.CertPath = certPath
	st.Certificates.SelfSigned.KeyPath = keyPath
	st.Certificates.SelfSigned.SHA256 = ssRes.SHA256
	st.Certificates.SelfSigned.PubKeySHA256 = ssRes.PubKeySHA256
	st.Certificates.SelfSigned.SNI = ssRes.SNI

	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		var rbErrs []string
		if rbErr := restoreFileSnapshot(certPath, oldCert); rbErr != nil {
			rbErrs = append(rbErrs, fmt.Sprintf("恢复证书 %s 失败: %v", certPath, rbErr))
		}
		if rbErr := restoreFileSnapshot(keyPath, oldKey); rbErr != nil {
			rbErrs = append(rbErrs, fmt.Sprintf("恢复私钥 %s 失败: %v", keyPath, rbErr))
		}
		if s.deps.ServiceManager != nil {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			if status, sErr := s.deps.ServiceManager.Status(rbCtx, sys.SingBoxServiceName); sErr == nil && status.Active {
				if reloadErr := s.deps.ServiceManager.Reload(rbCtx, sys.SingBoxServiceName); reloadErr != nil {
					if restartErr := s.deps.ServiceManager.Restart(rbCtx, sys.SingBoxServiceName); restartErr != nil {
						rbErrs = append(rbErrs, fmt.Sprintf("重载 sing-box 恢复旧证书失败: %v (restart: %v)", reloadErr, restartErr))
					}
				}
			}
			if st.Subscription.Server.Enabled && strings.EqualFold(strings.TrimSpace(st.Subscription.Server.TLSMode), "self_signed") {
				if status, sErr := s.deps.ServiceManager.Status(rbCtx, sys.SubServerServiceName); sErr == nil && status.Active {
					if restartErr := s.deps.ServiceManager.Restart(rbCtx, sys.SubServerServiceName); restartErr != nil {
						rbErrs = append(rbErrs, fmt.Sprintf("重启 sub-server 恢复旧自签证书失败: %v", restartErr))
					}
				}
			}
			cancel()
		}
		if len(rbErrs) > 0 {
			return nil, fmt.Errorf("应用新自签证书失败且证书文件回滚异常 (%s): %w", strings.Join(rbErrs, "; "), err)
		}
		return nil, err
	}
	return &CertSelfSignResult{Cert: ssRes, Apply: applyRes}, nil
}

type fileSnapshot struct {
	existed bool
	data    []byte
	perm    os.FileMode
}

func snapshotFile(path string, defaultPerm os.FileMode) (fileSnapshot, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileSnapshot{perm: defaultPerm}, nil
		}
		return fileSnapshot{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{existed: true, data: data, perm: info.Mode().Perm()}, nil
}

func restoreFileSnapshot(path string, snap fileSnapshot) error {
	if !snap.existed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	tmpPath, err := writeTempFileSync(filepath.Dir(path), ".restore-*.tmp", snap.data, snap.perm)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// CertProviderAdd 添加或更新 sing-box 1.14+ 原生 certificate_provider 并原子生效。
func (s *Service) CertProviderAdd(ctx context.Context, p state.CertProvider) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	p.Tag = strings.TrimSpace(p.Tag)
	p.Type = strings.TrimSpace(p.Type)
	p.KeyType = strings.TrimSpace(p.KeyType)
	p.Challenge = strings.TrimSpace(p.Challenge)
	if p.Tag == "" {
		return nil, app.ValidationError("cert_provider_invalid", "certificate provider tag 不能为空", nil)
	}
	if strings.Contains(strings.ToLower(p.KeyType), "ed25519") {
		return nil, app.ValidationError("cert_ed25519_forbidden", "certificate provider 禁止使用 Ed25519", nil)
	}

	updated := false
	for i := range st.Certificates.Providers {
		if st.Certificates.Providers[i].Tag == p.Tag {
			st.Certificates.Providers[i] = p
			updated = true
			break
		}
	}
	if !updated {
		st.Certificates.Providers = append(st.Certificates.Providers, p)
	}
	return s.Apply(ctx, st)
}

// CertProviderDel 移除原生 certificate_provider（被启用协议绑定且未指定 force 时拦截）。
func (s *Service) CertProviderDel(ctx context.Context, tag string, force bool) (*ApplyResult, error) {
	return s.CertRemove(ctx, tag, force)
}

// CertProviderList 返回已配置的原生 certificate_provider 列表。
func (s *Service) CertProviderList(_ context.Context) ([]state.CertProvider, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	out := make([]state.CertProvider, len(st.Certificates.Providers))
	copy(out, st.Certificates.Providers)
	return out, nil
}

// CertImportLocal 导入本地证书；若已被启用协议引用则自动原子生效。
func (s *Service) CertImportLocal(ctx context.Context, opts cert.ImportLocalOptions) (*CertImportResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	info, err := s.deps.Cert.ImportLocal(st, opts)
	if err != nil {
		return nil, err
	}
	var applyRes *ApplyResult
	if hasActiveCertBinding(st, opts.Tag) {
		applyRes, err = s.Apply(ctx, st)
		if err != nil {
			return nil, err
		}
	} else if err := s.saveState(st); err != nil {
		return nil, err
	}
	return &CertImportResult{Info: info, Apply: applyRes}, nil
}

// CertImportRemote 从 HTTP/WebDAV/S3 导入托管证书；若已被启用协议引用则自动原子生效。
func (s *Service) CertImportRemote(ctx context.Context, opts cert.ImportRemoteOptions) (*CertImportResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	info, err := s.deps.Cert.ImportRemote(ctx, st, opts)
	if err != nil {
		return nil, err
	}
	var applyRes *ApplyResult
	if hasActiveCertBinding(st, opts.Tag) {
		applyRes, err = s.Apply(ctx, st)
		if err != nil {
			return nil, err
		}
	} else if err := s.saveState(st); err != nil {
		return nil, err
	}
	return &CertImportResult{Info: info, Apply: applyRes}, nil
}

// CertSync 增量同步单张或全部托管证书；更新后校验并重载受影响服务，按配置发送 Telegram 告警。
func (s *Service) CertSync(ctx context.Context, tag string, opts cert.SyncOptions) (*CertSyncReport, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}

	report := &CertSyncReport{}
	if strings.TrimSpace(tag) != "" {
		res, syncErr := s.deps.Cert.SyncOne(ctx, st, strings.TrimSpace(tag), opts)
		if res != nil {
			report.Results = append(report.Results, res)
		} else if syncErr != nil {
			// 目标 tag 不存在等前置错误直接返回，无需写入 state。
			return nil, syncErr
		}
	} else {
		report.Results = s.deps.Cert.SyncAll(ctx, st, opts)
	}

	// 即使部分同步失败也必须落盘 last_sync_at 与 last_error。
	if err := s.saveState(st); err != nil {
		return report, err
	}

	var reloadTags []string
	for _, r := range report.Results {
		if r != nil && r.Changed && r.NeedsReload {
			reloadTags = append(reloadTags, r.Tag)
		}
	}
	if len(reloadTags) > 0 {
		reloadRes, reloadErr := s.reloadServicesWithCheck(ctx, st, reloadTags...)
		if reloadErr != nil {
			s.dispatchCertAlerts(ctx, st, report)
			return report, reloadErr
		}
		report.Reloaded = true
		report.ReloadTargets = reloadRes.ReloadedTargets
	}

	s.dispatchCertAlerts(ctx, st, report)
	return report, nil
}

func (s *Service) dispatchCertAlerts(ctx context.Context, st *state.State, report *CertSyncReport) {
	if !st.Subscription.Telegram.Enabled || s.deps.TelegramClient == nil {
		return
	}
	tg, err := s.deps.TelegramClient(st.Subscription.Telegram)
	if err != nil {
		report.AlertErrors = append(report.AlertErrors, fmt.Sprintf("初始化 Telegram 客户端失败: %v", err))
		return
	}

	hostTag := st.Server.HostnameTag
	for _, r := range report.Results {
		if r == nil {
			continue
		}
		if r.Err == nil && !r.Changed {
			continue
		}
		msg := notify.FormatCertSyncAlert(hostTag, r.Tag, r.Changed, r.ErrorMessage)
		if msg == "" {
			continue
		}
		if err := tg.SendMessage(ctx, msg, ""); err != nil {
			report.AlertErrors = append(report.AlertErrors, fmt.Sprintf("发送证书 %s 同步通知失败: %v", r.Tag, err))
		} else {
			report.AlertsSent++
		}
	}

	statuses := s.deps.Cert.ListStatus(st)
	var expiring []notify.CertAlertItem
	for _, cs := range statuses {
		if !cs.Expired && !cs.ExpiringSoon {
			continue
		}
		notAfter := ""
		if !cs.NotAfter.IsZero() {
			notAfter = cs.NotAfter.UTC().Format(time.RFC3339)
		}
		expiring = append(expiring, notify.CertAlertItem{
			Tag:           cs.Tag,
			Domains:       cs.DNSNames,
			DaysRemaining: cs.DaysRemaining,
			NotAfter:      notAfter,
		})
	}
	if len(expiring) > 0 {
		msg := notify.FormatCertExpiringAlert(hostTag, expiring)
		if msg != "" {
			if err := tg.SendMessage(ctx, msg, ""); err != nil {
				report.AlertErrors = append(report.AlertErrors, fmt.Sprintf("发送证书到期预警失败: %v", err))
			} else {
				report.AlertsSent++
			}
		}
	}
}

// CertReload 对当前状态执行渲染与 sing-box check 预检，校验通过后重载受影响服务（传入非空 tags 时校验标签存在并仅重载关联服务）。
func (s *Service) CertReload(ctx context.Context, tags ...string) (*CertReloadResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	var filterTags []string
	for _, raw := range tags {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !certTagExists(st, trimmed) {
			return nil, app.NotFoundError("cert_not_found", fmt.Sprintf("未找到证书 %q", trimmed), nil)
		}
		filterTags = append(filterTags, trimmed)
	}
	return s.reloadServicesWithCheck(ctx, st, filterTags...)
}

func (s *Service) reloadServicesWithCheck(ctx context.Context, st *state.State, filterTags ...string) (*CertReloadResult, error) {
	res := &CertReloadResult{}
	rendered, err := s.renderServerConfig(st)
	if err != nil {
		return res, err
	}
	configPath := configPathOf(st)
	if err := os.MkdirAll(filepath.Dir(configPath), configDirMode); err != nil {
		return res, app.SystemError("cert_reload_mkdir_failed", "创建配置目录失败", err)
	}
	tmpPath, err := writeTempFileSync(filepath.Dir(configPath), ".cert-check-*.tmp", rendered, configFileMode)
	if err != nil {
		return res, app.SystemError("cert_reload_write_tmp_failed", "写入预检临时配置失败", err)
	}
	defer func() { _ = os.Remove(tmpPath) }()

	if s.deps.Core != nil {
		s.syncCoreBinaryPath(st)
		if err := s.deps.Core.Check(ctx, tmpPath); err != nil {
			return res, err
		}
		res.ConfigChecked = true
	}

	if s.deps.ServiceManager != nil {
		reloadSingBox := len(filterTags) == 0 || slices.ContainsFunc(filterTags, func(t string) bool {
			return hasActiveProtocolCertBinding(st, t)
		})
		if reloadSingBox {
			sbStatus, sErr := s.deps.ServiceManager.Status(ctx, sys.SingBoxServiceName)
			if sErr != nil {
				return res, app.SystemError("cert_reload_status_failed", fmt.Sprintf("查询 sing-box 状态失败: %v", sErr), sErr)
			}
			if sbStatus.Active {
				if err := s.deps.ServiceManager.Reload(ctx, sys.SingBoxServiceName); err != nil {
					if restartErr := s.deps.ServiceManager.Restart(ctx, sys.SingBoxServiceName); restartErr != nil {
						return res, app.SystemError("cert_reload_service_failed", fmt.Sprintf("重载 sing-box 失败: %v (restart: %v)", err, restartErr), err)
					}
				}
				res.ReloadedTargets = append(res.ReloadedTargets, sys.SingBoxServiceName)
			}
		}

		reloadSubServer := (len(filterTags) == 0 && st.Subscription.Server.Enabled && (st.Subscription.Server.TLSMode == "self_signed" || st.Subscription.Server.TLSMode == "cert_ref")) ||
			slices.ContainsFunc(filterTags, func(t string) bool {
				return hasActiveSubServerCertBinding(st, t)
			})
		if reloadSubServer {
			subStatus, sErr := s.deps.ServiceManager.Status(ctx, sys.SubServerServiceName)
			if sErr != nil {
				return res, app.SystemError("cert_reload_status_failed", fmt.Sprintf("查询 %s 状态失败: %v", sys.SubServerServiceName, sErr), sErr)
			}
			if subStatus.Active {
				if err := s.deps.ServiceManager.Restart(ctx, sys.SubServerServiceName); err != nil {
					return res, app.SystemError("cert_reload_sub_server_failed", fmt.Sprintf("重启 %s 失败: %v", sys.SubServerServiceName, err), err)
				}
				res.ReloadedTargets = append(res.ReloadedTargets, sys.SubServerServiceName)
			}
		}
	}
	return res, nil
}

// CertScheduleSet 配置证书定时同步周期并同步到 systemd timer / cron。
func (s *Service) CertScheduleSet(ctx context.Context, interval string, warnBeforeDays int) (*ScheduleResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	dur, err := parseScheduleInterval(interval)
	if err != nil {
		return nil, app.ValidationError("schedule_invalid_interval", fmt.Sprintf("无效定时周期 %q: %v", interval, err), err)
	}
	prevEnabled := st.Certificates.SyncSchedule.Enabled
	prevInterval := st.Certificates.SyncSchedule.Interval
	if warnBeforeDays > 0 {
		st.Certificates.SyncSchedule.WarnBeforeDays = warnBeforeDays
	} else if st.Certificates.SyncSchedule.WarnBeforeDays <= 0 {
		st.Certificates.SyncSchedule.WarnBeforeDays = cert.DefaultWarnBeforeDays
	}
	st.Certificates.SyncSchedule.Enabled = true
	st.Certificates.SyncSchedule.Interval = strings.TrimSpace(interval)

	if s.deps.ScheduleManager == nil {
		return nil, app.SystemError("schedule_manager_missing", "未配置定时任务管理器", nil)
	}
	statePath := ""
	if s.deps.Store != nil {
		statePath = s.deps.Store.Path()
	}
	execCmd := buildScheduleExec(s.selfBinaryPath(), statePath, "cert sync")
	if err := s.deps.ScheduleManager.SetSchedule(ctx, sys.CertSyncScheduleName, dur, execCmd); err != nil {
		return nil, app.SystemError("schedule_set_failed", fmt.Sprintf("写入证书同步定时任务失败: %v", err), err)
	}
	if err := s.saveState(st); err != nil {
		s.rollbackSchedule(ctx, sys.CertSyncScheduleName, prevEnabled, prevInterval, "cert sync")
		return nil, err
	}
	return &ScheduleResult{
		Name:     sys.CertSyncScheduleName,
		Enabled:  true,
		Interval: st.Certificates.SyncSchedule.Interval,
		Backend:  string(s.deps.ScheduleManager.Backend()),
	}, nil
}

// CertScheduleDisable 禁用证书定时同步任务。
func (s *Service) CertScheduleDisable(ctx context.Context) (*ScheduleResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.ScheduleManager == nil {
		return nil, app.SystemError("schedule_manager_missing", "未配置定时任务管理器", nil)
	}
	prevEnabled := st.Certificates.SyncSchedule.Enabled
	prevInterval := st.Certificates.SyncSchedule.Interval
	if err := s.deps.ScheduleManager.DisableSchedule(ctx, sys.CertSyncScheduleName); err != nil {
		return nil, app.SystemError("schedule_disable_failed", fmt.Sprintf("禁用证书同步定时任务失败: %v", err), err)
	}
	st.Certificates.SyncSchedule.Enabled = false
	if err := s.saveState(st); err != nil {
		s.rollbackSchedule(ctx, sys.CertSyncScheduleName, prevEnabled, prevInterval, "cert sync")
		return nil, err
	}
	return &ScheduleResult{
		Name:    sys.CertSyncScheduleName,
		Enabled: false,
		Backend: string(s.deps.ScheduleManager.Backend()),
	}, nil
}

func (s *Service) rollbackSchedule(ctx context.Context, name string, prevEnabled bool, prevInterval, subcommand string) {
	if s.deps.ScheduleManager == nil {
		return
	}
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	if prevEnabled {
		if prevDur, err := parseScheduleInterval(prevInterval); err == nil {
			statePath := ""
			if s.deps.Store != nil {
				statePath = s.deps.Store.Path()
			}
			execCmd := buildScheduleExec(s.selfBinaryPath(), statePath, subcommand)
			_ = s.deps.ScheduleManager.SetSchedule(rbCtx, name, prevDur, execCmd)
			return
		}
	}
	_ = s.deps.ScheduleManager.DisableSchedule(rbCtx, name)
}

// CertBind 将指定 TLS 协议或 sub-server 绑定到证书引用并原子生效（拦截 Hy2 绑定 Ed25519）。
func (s *Service) CertBind(ctx context.Context, target, tag string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	prevTLSMode := st.Subscription.Server.TLSMode
	if err := s.deps.Cert.Bind(st, target, tag); err != nil {
		return nil, err
	}
	return s.applyWithSubTLSModeCheck(ctx, st, prevTLSMode)
}

// CertSetDomain 校验托管证书覆盖指定域名 (SNI) 后更新 state.ManagedCert.Domain，并触发 Apply 刷新订阅缓存。
func (s *Service) CertSetDomain(ctx context.Context, tag, domain string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	trimmedTag := strings.TrimSpace(tag)
	trimmedDomain := strings.TrimSpace(domain)
	if trimmedTag == "" {
		return nil, app.ValidationError("cert_tag_empty", "证书标签不能为空", nil)
	}
	if trimmedDomain == "" {
		return nil, app.ValidationError("cert_domain_empty", "绑定域名 (SNI) 不能为空", nil)
	}
	var mc *state.ManagedCert
	for i := range st.Certificates.Managed {
		if st.Certificates.Managed[i].Tag == trimmedTag {
			mc = &st.Certificates.Managed[i]
			break
		}
	}
	if mc == nil {
		return nil, app.NotFoundError("cert_not_found", fmt.Sprintf("未找到托管证书 %q", trimmedTag), nil)
	}
	if strings.TrimSpace(mc.CertPath) == "" {
		return nil, app.ValidationError("cert_path_empty", fmt.Sprintf("托管证书 %q 缺少本地证书路径，无法校验域名", trimmedTag), nil)
	}
	leaf, err := cert.ParseLeafCertFile(mc.CertPath)
	if err != nil {
		return nil, err
	}
	if err := cert.VerifyCertDomain(leaf, trimmedDomain); err != nil {
		return nil, err
	}
	mc.Domain = trimmedDomain
	mc.CAIssued = !cert.IsSelfSignedCert(leaf)
	return s.Apply(ctx, st)
}

// CertRemove 安全移除托管证书或原生 provider 并原子生效。
func (s *Service) CertRemove(ctx context.Context, tag string, force bool) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.Cert == nil {
		return nil, app.SystemError("cert_manager_missing", "未配置证书管理器", nil)
	}
	prevTLSMode := st.Subscription.Server.TLSMode
	if err := s.deps.Cert.Remove(st, tag, force); err != nil {
		return nil, err
	}
	return s.applyWithSubTLSModeCheck(ctx, st, prevTLSMode)
}

func (s *Service) applyWithSubTLSModeCheck(ctx context.Context, st *state.State, prevTLSMode string) (*ApplyResult, error) {
	tlsModeChanged := st.Subscription.Server.TLSMode != prevTLSMode
	applyRes, err := s.ApplyWithOptions(ctx, st, ApplyOptions{
		SkipSubRefresh: tlsModeChanged && st.Subscription.Server.Enabled,
	})
	if err != nil {
		return applyRes, err
	}
	if tlsModeChanged && st.Subscription.Server.Enabled && s.deps.ServiceManager != nil {
		subStatus, sErr := s.deps.ServiceManager.Status(ctx, sys.SubServerServiceName)
		if sErr != nil {
			return applyRes, app.SystemError("sub_server_status_failed", fmt.Sprintf("查询 %s 状态失败: %v", sys.SubServerServiceName, sErr), sErr)
		}
		if subStatus.Active {
			if err := s.deps.ServiceManager.Restart(ctx, sys.SubServerServiceName); err != nil {
				return applyRes, app.SystemError("sub_server_restart_failed", fmt.Sprintf("TLS 模式变更后重启 %s 失败: %v", sys.SubServerServiceName, err), err)
			}
		}
	}
	return applyRes, nil
}

// 原生 Cloudflared 隧道

// CloudflaredSetOptions 描述 cloudflared 固定隧道配置项。
type CloudflaredSetOptions struct {
	Token        *string
	Domain       *string
	Protocol     *string
	PostQuantum  *bool
	CDNAddresses *[]string
	Enabled      *bool
}

// TunnelCloudflaredSet 更新 cloudflared 原生隧道配置并原子生效。
func (s *Service) TunnelCloudflaredSet(ctx context.Context, opts CloudflaredSetOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	cf := &st.Tunnel.Cloudflared
	if opts.Token != nil {
		cf.Token = strings.TrimSpace(*opts.Token)
	}
	if opts.Domain != nil {
		cf.Domain = strings.TrimSpace(*opts.Domain)
	}
	if opts.Protocol != nil {
		cf.Protocol = strings.TrimSpace(*opts.Protocol)
	}
	if opts.PostQuantum != nil {
		cf.PostQuantum = *opts.PostQuantum
	}
	if opts.CDNAddresses != nil {
		addrs, err := cleanCDNAddresses("tunnel.cloudflared.cdn_addresses", *opts.CDNAddresses)
		if err != nil {
			return nil, err
		}
		cf.CDNAddresses = addrs
	}
	if opts.Enabled != nil {
		cf.Enabled = *opts.Enabled
	}
	proto := strings.ToLower(strings.TrimSpace(cf.Protocol))
	switch proto {
	case "", "auto", "quic", "http2", "h2mux":
	default:
		return nil, app.ValidationError("cloudflared_invalid_protocol", fmt.Sprintf("tunnel.cloudflared.protocol %q 无效（可选: auto / quic / http2 / h2mux）", cf.Protocol), nil)
	}
	if cf.PostQuantum && (proto == "http2" || proto == "h2mux") {
		return nil, app.ValidationError("cloudflared_invalid_post_quantum", fmt.Sprintf("tunnel.cloudflared.post_quantum 与 protocol %q 互斥，仅支持 auto 或 quic", cf.Protocol), nil)
	}
	return s.Apply(ctx, st)
}

// TunnelCloudflaredEnable 启用原生 cloudflared 隧道并原子生效。
func (s *Service) TunnelCloudflaredEnable(ctx context.Context) (*ApplyResult, error) {
	on := true
	return s.TunnelCloudflaredSet(ctx, CloudflaredSetOptions{Enabled: &on})
}

// TunnelCloudflaredDisable 禁用原生 cloudflared 隧道并原子生效。
func (s *Service) TunnelCloudflaredDisable(ctx context.Context) (*ApplyResult, error) {
	off := false
	return s.TunnelCloudflaredSet(ctx, CloudflaredSetOptions{Enabled: &off})
}

// 双端分流、规则集、WARP 与外部出口

// RoutePresetInfo 描述客户端内置分流预设信息。
type RoutePresetInfo struct {
	Name        string                `json:"name"`
	Description string                `json:"description"`
	Groups      []routing.PresetGroup `json:"groups"`
}

// RoutePresetSetOptions 控制客户端分流预设更新。
type RoutePresetSetOptions struct {
	Preset      string
	BlockAds    *bool
	FinalPolicy *string
}

// RouteClientOptOptions 控制客户端分流独立开关。
type RouteClientOptOptions struct {
	BlockAds    *bool
	FinalPolicy *string
}

// RouteProfileResult 返回更新后的客户端分流档案。
type RouteProfileResult struct {
	Profile      state.ClientProfile `json:"profile"`
	SubRefreshed bool                `json:"sub_refreshed"`
	Warnings     []string            `json:"warnings,omitempty"`
}

// RulesetProviderOptions 描述规则集源与镜像切换参数。
type RulesetProviderOptions struct {
	Provider           *string
	Mirror             *string
	CustomMirrorPrefix *string
	SRSTemplate        *string
	MRSTemplate        *string
	CacheDir           *string
}

// RulesetStatusItem 描述单条规则集的解析地址与本地缓存状态。
type RulesetStatusItem struct {
	Name             string `json:"name"`
	Kind             string `json:"kind"`
	Provider         string `json:"provider"`
	Mirror           string `json:"mirror"`
	FallbackProvider string `json:"fallback_provider,omitempty"`
	SRSURL           string `json:"srs_url"`
	MRSURL           string `json:"mrs_url"`
	SRSCached        bool   `json:"srs_cached"`
	MRSCached        bool   `json:"mrs_cached"`
}

// RulesetListResult 汇总规则集配置与每项缓存状态。
type RulesetListResult struct {
	Config state.RulesetConfig `json:"config"`
	Items  []RulesetStatusItem `json:"items"`
}

// RouteRulesetSyncResult 汇总规则集缓存同步结果及是否触发服务端 Apply。
type RouteRulesetSyncResult struct {
	Report  *routing.SyncReport `json:"report"`
	Applied bool                `json:"applied"`
	Apply   *ApplyResult        `json:"apply,omitempty"`
}

// WARPImportOptions 描述手动导入 WARP/WireGuard 凭据参数。
type WARPImportOptions struct {
	PrivateKey string
	LocalV4    string
	LocalV6    string
	Endpoint   string
	Reserved   [3]int
}

// WARPResult 描述 WARP 注册或导入后的结果（不包含私钥明文）。
type WARPResult struct {
	Enabled  bool         `json:"enabled"`
	LocalV4  string       `json:"local_v4"`
	LocalV6  string       `json:"local_v6"`
	Endpoint string       `json:"endpoint"`
	Reserved [3]int       `json:"reserved"`
	Apply    *ApplyResult `json:"apply"`
}

// RoutePresetList 列出全部客户端内置分流预设。
func (s *Service) RoutePresetList() []RoutePresetInfo {
	return []RoutePresetInfo{
		{
			Name:        routing.PresetMinimal,
			Description: "极简分组：基础保护、国内直连与默认代理",
			Groups:      routing.PresetRules(routing.PresetMinimal, false),
		},
		{
			Name:        routing.PresetBalanced,
			Description: "标准默认：包含独立 AI、流媒体与 Telegram 分组",
			Groups:      routing.PresetRules(routing.PresetBalanced, false),
		},
		{
			Name:        routing.PresetFull,
			Description: "精细全分组：拆分 Netflix、Disney+、YouTube、游戏等单服务组",
			Groups:      routing.PresetRules(routing.PresetFull, false),
		},
	}
}

// RoutePresetSet 切换客户端分流预设并刷新订阅缓存。
func (s *Service) RoutePresetSet(ctx context.Context, opts RoutePresetSetOptions) (*RouteProfileResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if p := strings.ToLower(strings.TrimSpace(opts.Preset)); p != "" {
		if routing.PresetRules(p, false) == nil {
			return nil, app.ValidationError("route_invalid_preset", fmt.Sprintf("无效分流预设 %q（可选: minimal / balanced / full）", opts.Preset), nil)
		}
		st.Routing.ClientProfile.Preset = p
	}
	if opts.BlockAds != nil {
		st.Routing.ClientProfile.BlockAds = *opts.BlockAds
	}
	if opts.FinalPolicy != nil {
		fp := strings.ToLower(strings.TrimSpace(*opts.FinalPolicy))
		if fp != "proxy" && fp != "direct" {
			return nil, app.ValidationError("route_invalid_final", fmt.Sprintf("无效兜底策略 %q（可选: proxy / direct）", *opts.FinalPolicy), nil)
		}
		st.Routing.ClientProfile.FinalPolicy = fp
	}
	return s.saveClientProfileAndRefresh(ctx, st)
}

// RouteClientOptSet 设置客户端分流独立开关（去广告 / 兜底策略）并刷新订阅缓存。
func (s *Service) RouteClientOptSet(ctx context.Context, opts RouteClientOptOptions) (*RouteProfileResult, error) {
	return s.RoutePresetSet(ctx, RoutePresetSetOptions{
		BlockAds:    opts.BlockAds,
		FinalPolicy: opts.FinalPolicy,
	})
}

func (s *Service) saveClientProfileAndRefresh(ctx context.Context, st *state.State) (*RouteProfileResult, error) {
	if err := s.saveState(st); err != nil {
		return nil, err
	}
	res := &RouteProfileResult{Profile: st.Routing.ClientProfile}
	if s.deps.SubRefresher != nil {
		if err := s.deps.SubRefresher.Refresh(ctx, st); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("订阅缓存刷新失败: %v", err))
		} else {
			res.SubRefreshed = true
		}
	}
	return res, nil
}

// RouteRulesetSetProvider 更新规则集源/镜像/自定义模板并原子生效。
func (s *Service) RouteRulesetSetProvider(ctx context.Context, opts RulesetProviderOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	rs := &st.Routing.Ruleset
	if opts.Provider != nil {
		rs.Provider = strings.ToLower(strings.TrimSpace(*opts.Provider))
	}
	if opts.Mirror != nil {
		rs.Mirror = strings.ToLower(strings.TrimSpace(*opts.Mirror))
	}
	if opts.CustomMirrorPrefix != nil {
		rs.CustomMirrorPrefix = strings.TrimSpace(*opts.CustomMirrorPrefix)
	}
	if opts.SRSTemplate != nil {
		rs.CustomTemplates.SRS = strings.TrimSpace(*opts.SRSTemplate)
	}
	if opts.MRSTemplate != nil {
		rs.CustomTemplates.MRS = strings.TrimSpace(*opts.MRSTemplate)
	}
	if opts.CacheDir != nil {
		rs.CacheDir = strings.TrimSpace(*opts.CacheDir)
	}
	return s.Apply(ctx, st)
}

// RouteRulesetList 返回当前规则集配置及每项规则集的解析地址与本地缓存状态。
func (s *Service) RouteRulesetList(_ context.Context) (*RulesetListResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	cfg := st.Routing.Ruleset
	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		cacheDir = routing.DefaultCacheDir
	}
	baseURL := ResolveSubscriptionBaseURL(st)
	token := st.Subscription.Server.Token

	tags := routing.RequiredLogicalSets(st)
	items := make([]RulesetStatusItem, 0, len(tags))
	for _, tag := range tags {
		resolved, rErr := routing.ResolveRuleset(tag, cfg, baseURL, token)
		item := RulesetStatusItem{
			Name:      tag,
			Provider:  cfg.Provider,
			Mirror:    cfg.Mirror,
			SRSCached: routing.HasLocalCache(cacheDir, tag, routing.FormatSRS),
			MRSCached: routing.HasLocalCache(cacheDir, tag, routing.FormatMRS),
		}
		if rErr == nil {
			item.Kind = resolved.Kind
			item.Provider = resolved.Provider
			item.Mirror = resolved.Mirror
			item.FallbackProvider = resolved.FallbackProvider
			item.SRSURL = resolved.SRSURL
			item.MRSURL = resolved.MRSURL
		}
		items = append(items, item)
	}
	return &RulesetListResult{Config: cfg, Items: items}, nil
}

// RouteRulesetSync 同步本地规则集缓存；当服务端规则引用了规则集且有文件更新时自动触发 Apply。
func (s *Service) RouteRulesetSync(ctx context.Context, opts routing.SyncOptions) (*RouteRulesetSyncResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	report, syncErr := s.deps.SyncRulesets(ctx, st, opts)
	res := &RouteRulesetSyncResult{Report: report}
	if syncErr != nil {
		return res, app.SystemError("ruleset_sync_failed", fmt.Sprintf("同步规则集失败: %v", syncErr), syncErr)
	}
	if report != nil && report.Updated > 0 && serverUsesRuleSets(st) {
		applyRes, err := s.Apply(ctx, st)
		if err != nil {
			return res, err
		}
		res.Applied = true
		res.Apply = applyRes
	}
	return res, nil
}

// RouteRulesetScheduleSet 配置规则集定时自动刷新任务。
func (s *Service) RouteRulesetScheduleSet(ctx context.Context, interval string) (*ScheduleResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	dur, err := parseScheduleInterval(interval)
	if err != nil {
		return nil, app.ValidationError("schedule_invalid_interval", fmt.Sprintf("无效定时周期 %q: %v", interval, err), err)
	}
	if s.deps.ScheduleManager == nil {
		return nil, app.SystemError("schedule_manager_missing", "未配置定时任务管理器", nil)
	}
	statePath := ""
	if s.deps.Store != nil {
		statePath = s.deps.Store.Path()
	}
	prevEnabled := st.Routing.Ruleset.Schedule.Enabled
	prevInterval := st.Routing.Ruleset.Schedule.Interval
	execCmd := buildScheduleExec(s.selfBinaryPath(), statePath, "route ruleset sync")
	if err := s.deps.ScheduleManager.SetSchedule(ctx, sys.RulesetSyncScheduleName, dur, execCmd); err != nil {
		return nil, app.SystemError("schedule_set_failed", fmt.Sprintf("写入规则集同步定时任务失败: %v", err), err)
	}
	st.Routing.Ruleset.Schedule.Enabled = true
	st.Routing.Ruleset.Schedule.Interval = strings.TrimSpace(interval)
	if err := s.saveState(st); err != nil {
		s.rollbackSchedule(ctx, sys.RulesetSyncScheduleName, prevEnabled, prevInterval, "route ruleset sync")
		return nil, err
	}
	return &ScheduleResult{
		Name:     sys.RulesetSyncScheduleName,
		Enabled:  true,
		Interval: st.Routing.Ruleset.Schedule.Interval,
		Backend:  string(s.deps.ScheduleManager.Backend()),
	}, nil
}

// RouteRulesetScheduleDisable 禁用规则集定时刷新任务。
func (s *Service) RouteRulesetScheduleDisable(ctx context.Context) (*ScheduleResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if s.deps.ScheduleManager == nil {
		return nil, app.SystemError("schedule_manager_missing", "未配置定时任务管理器", nil)
	}
	prevEnabled := st.Routing.Ruleset.Schedule.Enabled
	prevInterval := st.Routing.Ruleset.Schedule.Interval
	if err := s.deps.ScheduleManager.DisableSchedule(ctx, sys.RulesetSyncScheduleName); err != nil {
		return nil, app.SystemError("schedule_disable_failed", fmt.Sprintf("禁用规则集同步定时任务失败: %v", err), err)
	}
	st.Routing.Ruleset.Schedule.Enabled = false
	if err := s.saveState(st); err != nil {
		s.rollbackSchedule(ctx, sys.RulesetSyncScheduleName, prevEnabled, prevInterval, "route ruleset sync")
		return nil, err
	}
	return &ScheduleResult{
		Name:    sys.RulesetSyncScheduleName,
		Enabled: false,
		Backend: string(s.deps.ScheduleManager.Backend()),
	}, nil
}

// RouteServerRuleAdd 添加或更新服务端出站分流规则并原子生效。
func (s *Service) RouteServerRuleAdd(ctx context.Context, rule state.ServerRule) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.AddServerRule(st, rule); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteServerRuleDel 删除服务端出站分流规则并原子生效。
func (s *Service) RouteServerRuleDel(ctx context.Context, id string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.DeleteServerRule(st, id); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteServerRuleList 列出服务端出站分流规则。
func (s *Service) RouteServerRuleList(_ context.Context) ([]state.ServerRule, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	return routing.ListServerRules(st), nil
}

// RouteServerRuleMove 调整服务端分流规则优先级并原子生效。
func (s *Service) RouteServerRuleMove(ctx context.Context, id string, index int) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.MoveServerRule(st, id, index); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteCustomRuleAdd 添加或更新用户高优先级自定义规则并原子生效。
func (s *Service) RouteCustomRuleAdd(ctx context.Context, rule state.CustomRule) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.AddCustomRule(st, rule); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteCustomRuleDel 删除用户自定义规则并原子生效。
func (s *Service) RouteCustomRuleDel(ctx context.Context, id string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.DeleteCustomRule(st, id); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteCustomRuleList 列出用户自定义规则。
func (s *Service) RouteCustomRuleList(_ context.Context) ([]state.CustomRule, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	return routing.ListCustomRules(st), nil
}

// RouteCustomRuleMove 调整用户自定义规则优先级并原子生效。
func (s *Service) RouteCustomRuleMove(ctx context.Context, id string, index int) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.MoveCustomRule(st, id, index); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteWARPRegister 向 Cloudflare WARP 注册新设备凭据并原子生效（失败不回退硬编码账户）。
func (s *Service) RouteWARPRegister(ctx context.Context, opts routing.WARPRegisterOptions) (*WARPResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	warpCfg, err := s.deps.RegisterWARP(ctx, opts)
	if err != nil {
		return nil, app.SystemError("warp_register_failed", fmt.Sprintf("WARP 注册失败: %v", err), err)
	}
	st.Routing.WARP = warpCfg
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	return &WARPResult{
		Enabled:  warpCfg.Enabled,
		LocalV4:  warpCfg.LocalV4,
		LocalV6:  warpCfg.LocalV6,
		Endpoint: warpCfg.Endpoint,
		Reserved: warpCfg.Reserved,
		Apply:    applyRes,
	}, nil
}

// RouteWARPImport 校验并导入自有/WARP+ WireGuard 凭据并原子生效。
func (s *Service) RouteWARPImport(ctx context.Context, opts WARPImportOptions) (*WARPResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	warpCfg, err := routing.ImportWARP(opts.PrivateKey, opts.LocalV4, opts.LocalV6, opts.Endpoint, opts.Reserved)
	if err != nil {
		return nil, app.ValidationError("warp_import_invalid", fmt.Sprintf("WARP 凭据校验失败: %v", err), err)
	}
	st.Routing.WARP = warpCfg
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	return &WARPResult{
		Enabled:  warpCfg.Enabled,
		LocalV4:  warpCfg.LocalV4,
		LocalV6:  warpCfg.LocalV6,
		Endpoint: warpCfg.Endpoint,
		Reserved: warpCfg.Reserved,
		Apply:    applyRes,
	}, nil
}

// RouteWARPEnable 启用已配置的 WARP 出口并原子生效。
func (s *Service) RouteWARPEnable(ctx context.Context) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Routing.WARP.Enabled = true
	return s.Apply(ctx, st)
}

// RouteWARPDisable 禁用 WARP 出口并原子生效。
func (s *Service) RouteWARPDisable(ctx context.Context) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Routing.WARP.Enabled = false
	return s.Apply(ctx, st)
}

// RouteOutboundAdd 添加或更新自定义外部出口并原子生效。
func (s *Service) RouteOutboundAdd(ctx context.Context, ob state.ExternalOutbound) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.AddExternalOutbound(st, ob); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteOutboundDel 删除自定义外部出口（若被规则引用则拒绝）并原子生效。
func (s *Service) RouteOutboundDel(ctx context.Context, tag string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if err := routing.DeleteExternalOutbound(st, tag); err != nil {
		return nil, mapRoutingError(err)
	}
	return s.Apply(ctx, st)
}

// RouteOutboundList 列出自定义外部出口。
func (s *Service) RouteOutboundList(_ context.Context) ([]state.ExternalOutbound, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	return routing.ListExternalOutbounds(st), nil
}

// RouteIPStrategySet 更新服务端出站 IP 策略（prefer_ipv4 / prefer_ipv6 / ipv4_only / ipv6_only）并原子生效。
func (s *Service) RouteIPStrategySet(ctx context.Context, strategy string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Routing.IPStrategy = strings.ToLower(strings.TrimSpace(strategy))
	return s.Apply(ctx, st)
}

// 内核与控制 API

// CoreInstallResult 汇总内核安装或升级结果。
type CoreInstallResult struct {
	Install   *core.InstallResult `json:"install"`
	Restarted bool                `json:"restarted"`
}

// CoreReloadResult 描述内核重载动作。
type CoreReloadResult struct {
	Action string `json:"action"`
}

// CoreAPIEnableOptions 描述 Control API 与 Dashboard 配置项。
type CoreAPIEnableOptions struct {
	Listen           string
	Secret           string
	DashboardEnabled *bool
}

// DashboardInfo 返回 Control API 与 Web Dashboard 接入信息（不泄露 secret 可选脱敏）。
type DashboardInfo struct {
	Enabled          bool   `json:"enabled"`
	Listen           string `json:"listen"`
	Secret           string `json:"secret,omitempty"`
	DashboardEnabled bool   `json:"dashboard_enabled"`
	BaseURL          string `json:"base_url,omitempty"`
	UIURL            string `json:"ui_url,omitempty"`
}

// CoreInstall 安装或切换指定版本 sing-box 内核并更新 state.json。
func (s *Service) CoreInstall(ctx context.Context, opts core.InstallOptions) (*CoreInstallResult, error) {
	return s.installCore(ctx, opts, false)
}

// CoreUpgrade 升级 sing-box 内核并在服务运行中自动重启探活。
func (s *Service) CoreUpgrade(ctx context.Context, opts core.InstallOptions) (*CoreInstallResult, error) {
	return s.installCore(ctx, opts, true)
}

func (s *Service) installCore(ctx context.Context, opts core.InstallOptions, restartIfActive bool) (*CoreInstallResult, error) {
	if s.deps.Core == nil {
		return nil, app.SystemError("core_manager_missing", "未配置内核管理器", nil)
	}
	st, err := s.loadState()
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			return nil, err
		}
		st = nil
	} else {
		s.syncCoreBinaryPath(st)
	}
	var oldVersion, oldBinaryPath string
	if st != nil {
		oldVersion = st.Core.Version
		oldBinaryPath = st.Core.BinaryPath
	}
	res, err := s.deps.Core.Install(ctx, opts)
	if err != nil {
		return nil, err
	}
	out := &CoreInstallResult{Install: res}
	if st != nil {
		st.Core.Version = res.Version
		if res.BinaryPath != "" {
			st.Core.BinaryPath = res.BinaryPath
		}
		s.syncCoreBinaryPath(st)
		if err := s.saveState(st); err != nil {
			return out, err
		}
	}
	if restartIfActive && s.deps.ServiceManager != nil {
		if status, sErr := s.deps.ServiceManager.Status(ctx, sys.SingBoxServiceName); sErr == nil && status.Active {
			rollbackCore := func(code, msg string, cause error) (*CoreInstallResult, error) {
				if res.BackupPath == "" {
					return out, app.SystemError(code, msg, cause)
				}
				rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
				defer cancel()
				var rbErrs []string
				targetPath := res.BinaryPath
				if targetPath == "" {
					targetPath = oldBinaryPath
				}
				if targetPath == "" {
					targetPath = core.DefaultBinaryPath
				}
				if err := restoreBinaryFromBackup(res.BackupPath, targetPath); err != nil {
					rbErrs = append(rbErrs, fmt.Sprintf("恢复旧内核二进制失败: %v", err))
				}
				if st != nil {
					st.Core.Version = oldVersion
					st.Core.BinaryPath = oldBinaryPath
					s.syncCoreBinaryPath(st)
					if err := s.saveState(st); err != nil {
						rbErrs = append(rbErrs, fmt.Sprintf("恢复旧 state.json 失败: %v", err))
					}
				}
				if err := s.deps.ServiceManager.Restart(rbCtx, sys.SingBoxServiceName); err != nil {
					rbErrs = append(rbErrs, fmt.Sprintf("重启旧内核服务失败: %v", err))
				}
				if len(rbErrs) > 0 {
					return out, app.SystemError(code, fmt.Sprintf("%s（回滚异常: %s）", msg, strings.Join(rbErrs, "; ")), cause)
				}
				return out, app.SystemError(code, fmt.Sprintf("%s（已自动回滚旧内核并重启服务）", msg), cause)
			}

			if err := s.deps.ServiceManager.Restart(ctx, sys.SingBoxServiceName); err != nil {
				return rollbackCore("core_restart_after_upgrade_failed", fmt.Sprintf("内核升级后重启服务失败: %v", err), err)
			}
			if st != nil {
				if err := s.probeServiceHealth(ctx, st); err != nil {
					return rollbackCore("core_probe_after_upgrade_failed", fmt.Sprintf("内核升级后探活失败: %v", err), err)
				}
			}
			out.Restarted = true
		}
	}
	return out, nil
}

func restoreBinaryFromBackup(backupPath, targetPath string) error {
	info, err := os.Stat(backupPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return err
	}
	perm := info.Mode().Perm()
	if perm == 0 {
		perm = 0o755
	}
	tmpPath, err := writeTempFileSync(filepath.Dir(targetPath), ".sing-box-restore-*.tmp", data, perm)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// CoreStart 启动 sing-box 服务并返回最新状态。
func (s *Service) CoreStart(ctx context.Context) (*sys.ServiceStatus, error) {
	return s.controlCoreService(ctx, "start")
}

// CoreStop 停止 sing-box 服务并返回最新状态。
func (s *Service) CoreStop(ctx context.Context) (*sys.ServiceStatus, error) {
	return s.controlCoreService(ctx, "stop")
}

// CoreRestart 重启 sing-box 服务并返回最新状态。
func (s *Service) CoreRestart(ctx context.Context) (*sys.ServiceStatus, error) {
	return s.controlCoreService(ctx, "restart")
}

func (s *Service) controlCoreService(ctx context.Context, action string) (*sys.ServiceStatus, error) {
	if s.deps.ServiceManager == nil {
		return nil, app.SystemError("service_manager_missing", "未配置服务管理器", nil)
	}
	var err error
	switch action {
	case "start":
		err = s.deps.ServiceManager.Start(ctx, sys.SingBoxServiceName)
	case "stop":
		err = s.deps.ServiceManager.Stop(ctx, sys.SingBoxServiceName)
	case "restart":
		err = s.deps.ServiceManager.Restart(ctx, sys.SingBoxServiceName)
	default:
		return nil, app.UsageError("invalid_service_action", fmt.Sprintf("不支持的服务动作 %q", action), nil)
	}
	if err != nil {
		return nil, app.SystemError("core_service_"+action+"_failed", fmt.Sprintf("sing-box %s 失败: %v", action, err), err)
	}
	st, sErr := s.deps.ServiceManager.Status(ctx, sys.SingBoxServiceName)
	if sErr != nil {
		return nil, app.SystemError("core_service_status_failed", fmt.Sprintf("查询 sing-box 状态失败: %v", sErr), sErr)
	}
	return &st, nil
}

// CoreReload 先尝试 Control API 热重载，不可用时回退至服务 reload。
func (s *Service) CoreReload(ctx context.Context) (*CoreReloadResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if st.Core.API.Enabled && s.deps.APIClient != nil {
		if api := s.deps.APIClient(st); api != nil {
			if apiErr := api.ReloadConfigs(ctx, configPathOf(st)); apiErr == nil {
				return &CoreReloadResult{Action: "api_reload"}, nil
			}
		}
	}
	if s.deps.ServiceManager == nil {
		return nil, app.SystemError("service_manager_missing", "未配置服务管理器且 Control API 不可用", nil)
	}
	if err := s.deps.ServiceManager.Reload(ctx, sys.SingBoxServiceName); err != nil {
		return nil, app.SystemError("core_reload_failed", fmt.Sprintf("重载 sing-box 服务失败: %v", err), err)
	}
	return &CoreReloadResult{Action: "service_reload"}, nil
}

// CoreCheck 执行 sing-box 零弃用静态配置校验。
func (s *Service) CoreCheck(ctx context.Context, configPath string) error {
	if s.deps.Core == nil {
		return app.SystemError("core_manager_missing", "未配置内核管理器", nil)
	}
	st, stErr := s.loadState()
	if stErr == nil {
		s.syncCoreBinaryPath(st)
	}
	target := strings.TrimSpace(configPath)
	if target == "" {
		if stErr == nil {
			target = configPathOf(st)
		} else {
			target = DefaultConfigPath
		}
	}
	return s.deps.Core.Check(ctx, target)
}

// CoreLogs 查询 sing-box 服务最近运行日志（非阻塞一次性快照）。
func (s *Service) CoreLogs(ctx context.Context, lines int) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.deps.ServiceManager == nil {
		return "", app.SystemError("service_manager_missing", "未配置服务管理器", nil)
	}
	out, err := s.deps.ServiceManager.Logs(ctx, sys.SingBoxServiceName, lines)
	if err != nil {
		return out, app.SystemError("core_logs_failed", fmt.Sprintf("读取 sing-box 日志失败: %v", err), err)
	}
	return out, nil
}

// StreamCoreLogs 实时流式输出 sing-box 服务运行日志直至 ctx 取消。
func (s *Service) StreamCoreLogs(ctx context.Context, lines int, stdout, stderr io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.deps.ServiceManager == nil {
		return app.SystemError("service_manager_missing", "未配置服务管理器", nil)
	}
	if err := s.deps.ServiceManager.StreamLogs(ctx, sys.SingBoxServiceName, lines, stdout, stderr); err != nil {
		return app.SystemError("core_logs_failed", fmt.Sprintf("流式读取 sing-box 日志失败: %v", err), err)
	}
	return nil
}

// CoreAPIEnable 开启原生 Control API（可选 Dashboard）并原子生效。
func (s *Service) CoreAPIEnable(ctx context.Context, opts CoreAPIEnableOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	listen := strings.TrimSpace(opts.Listen)
	if listen == "" {
		listen = strings.TrimSpace(st.Core.API.Listen)
	}
	if listen == "" {
		listen = defaultAPILocalListen
	}
	_, portStr, splitErr := net.SplitHostPort(listen)
	if splitErr != nil {
		return nil, app.ValidationError("invalid_listen", fmt.Sprintf("无效 Control API 监听地址 %q: %v", listen, splitErr), splitErr)
	}
	apiPort, convErr := strconv.Atoi(portStr)
	if convErr != nil {
		return nil, app.ValidationError("invalid_port", fmt.Sprintf("无效 Control API 端口 %q", portStr), convErr)
	}
	if err := validateTCPUDPPort(apiPort); err != nil {
		return nil, err
	}
	used := stateUsedPortsByNetwork(st, "core-api")
	if owner, exists := used["tcp"][apiPort]; exists {
		return nil, app.ValidationError("port_in_use", fmt.Sprintf("Control API 端口 %d/tcp 已被 %s 占用", apiPort, owner), nil)
	}
	prevPort := parseListenPort(st.Core.API.Listen)
	if !(st.Core.API.Enabled && prevPort == apiPort) {
		if !s.portAvailableFunc(nil)("tcp", apiPort) {
			return nil, app.ValidationError("port_in_use", fmt.Sprintf("宿主机端口 %d/tcp 当前已被其他进程占用", apiPort), nil)
		}
	}

	st.Core.API.Enabled = true
	st.Core.API.Listen = listen
	if secret := strings.TrimSpace(opts.Secret); secret != "" {
		st.Core.API.Secret = secret
	} else if strings.TrimSpace(st.Core.API.Secret) == "" {
		generated, genErr := state.RandomHex(16)
		if genErr != nil {
			return nil, app.SystemError("api_secret_gen_failed", "生成 Control API 密钥失败", genErr)
		}
		st.Core.API.Secret = generated
	}
	if opts.DashboardEnabled != nil {
		st.Core.API.DashboardEnabled = *opts.DashboardEnabled
	}
	return s.Apply(ctx, st)
}

// CoreAPIDisable 关闭原生 Control API 并原子生效。
func (s *Service) CoreAPIDisable(ctx context.Context) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Core.API.Enabled = false
	return s.Apply(ctx, st)
}

// CoreDashboardInfo 返回 Control API 与 Dashboard 访问信息。
func (s *Service) CoreDashboardInfo(_ context.Context) (*DashboardInfo, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	api := st.Core.API
	info := &DashboardInfo{
		Enabled:          api.Enabled,
		Listen:           api.Listen,
		Secret:           api.Secret,
		DashboardEnabled: api.DashboardEnabled,
	}
	if api.Enabled && strings.TrimSpace(api.Listen) != "" {
		info.BaseURL = "http://" + strings.TrimSpace(api.Listen)
		if api.DashboardEnabled {
			info.UIURL = info.BaseURL + "/ui/"
		}
	}
	return info, nil
}

// 订阅管理与外部推送

// SubServerActionResult 描述订阅服务配置变更与运行态动作结果。
type SubServerActionResult struct {
	Config         state.SubServerConfig `json:"config"`
	FirewallSynced bool                  `json:"firewall_synced"`
	ServiceAction  string                `json:"service_action"`
	SubRefreshed   bool                  `json:"sub_refreshed"`
	Warnings       []string              `json:"warnings,omitempty"`
}

// TelegramPushResult 描述 Telegram 订阅推送结果。
type TelegramPushResult struct {
	SentMessage   bool `json:"sent_message"`
	DocumentsSent int  `json:"documents_sent"`
}

// SubServerEnable 启用独立订阅服务，同步防火墙并启动守护进程。
func (s *Service) SubServerEnable(ctx context.Context) (*SubServerActionResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Subscription.Server.Enabled = true
	if strings.TrimSpace(st.Subscription.Server.Token) == "" {
		tok, genErr := state.RandomHex(32)
		if genErr != nil {
			return nil, app.SystemError("sub_token_gen_failed", "生成订阅令牌失败", genErr)
		}
		st.Subscription.Server.Token = tok
	}
	return s.applySubServerChange(ctx, st, "start")
}

// SubServerDisable 禁用独立订阅服务，同步防火墙并停止守护进程。
func (s *Service) SubServerDisable(ctx context.Context) (*SubServerActionResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Subscription.Server.Enabled = false
	return s.applySubServerChange(ctx, st, "stop")
}

// SubServerRotateToken 轮换 32 字节随机订阅令牌并刷新订阅服务缓存。
func (s *Service) SubServerRotateToken(ctx context.Context) (*SubServerActionResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	tok, err := state.RandomHex(32)
	if err != nil {
		return nil, app.SystemError("sub_token_gen_failed", "生成新订阅令牌失败", err)
	}
	st.Subscription.Server.Token = tok
	action := ""
	if st.Subscription.Server.Enabled {
		action = "restart_if_active"
	}
	return s.applySubServerChange(ctx, st, action)
}

// SubServerSetPort 修改订阅服务监听端口，联动防火墙与服务重启。
func (s *Service) SubServerSetPort(ctx context.Context, port int) (*SubServerActionResult, error) {
	if err := validateTCPUDPPort(port); err != nil {
		return nil, err
	}
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	used := stateUsedPortsByNetwork(st, "sub-server")
	if owner, exists := used["tcp"][port]; exists {
		return nil, app.ValidationError("port_in_use", fmt.Sprintf("订阅服务端口 %d/tcp 已被 %s 占用", port, owner), nil)
	}
	curPort := parseListenPort(st.Subscription.Server.Listen)
	if !(st.Subscription.Server.Enabled && port == curPort) {
		if !s.portAvailableFunc(nil)("tcp", port) {
			return nil, app.ValidationError("port_in_use", fmt.Sprintf("宿主机端口 %d/tcp 当前已被其他进程占用", port), nil)
		}
	}
	st.Subscription.Server.Listen = replaceListenPort(st.Subscription.Server.Listen, port)
	action := ""
	if st.Subscription.Server.Enabled {
		action = "restart_if_active"
	}
	return s.applySubServerChange(ctx, st, action)
}

func (s *Service) applySubServerChange(ctx context.Context, st *state.State, svcAction string) (*SubServerActionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var (
		oldState    *state.State
		hadOldState bool
	)
	if s.deps.Store != nil {
		if loaded, err := s.deps.Store.Load(); err == nil {
			oldState = loaded
			hadOldState = true
		} else if app.IsPermissionError(err) {
			return nil, app.PermissionError("permission_denied", fmt.Sprintf("无权读取旧 state.json: %v", err), err)
		} else if !errors.Is(err, state.ErrNotFound) {
			return nil, app.SystemError("sub_server_backup_state_failed", fmt.Sprintf("备份旧 state.json 失败: %v", err), err)
		}
	}

	if err := s.saveState(st); err != nil {
		return nil, err
	}
	res := &SubServerActionResult{
		Config:        st.Subscription.Server,
		ServiceAction: "skipped",
	}

	if s.deps.Firewall != nil {
		if err := s.deps.Firewall.Apply(ctx, sys.BuildFirewallPlan(st)); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("同步订阅端口防火墙失败: %v", err))
		} else {
			res.FirewallSynced = true
		}
	}

	rollbackSubState := func(code, msg string, cause error) (*SubServerActionResult, error) {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		var rbErrs []string
		if hadOldState && s.deps.Store != nil {
			if err := s.deps.Store.Save(oldState); err != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("还原旧 state.json 失败: %v", err))
			}
		} else if !hadOldState && s.deps.Store != nil {
			// 仅删除 state.json，保留空的 state.json.lock 避免并发进程出现 flock inode 分裂竞态。
			statePath := s.deps.Store.Path()
			if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				rbErrs = append(rbErrs, fmt.Sprintf("删除首次创建的 %s 失败: %v", statePath, err))
			}
		}
		if res.FirewallSynced && hadOldState && s.deps.Firewall != nil {
			if err := s.deps.Firewall.Apply(rbCtx, sys.BuildFirewallPlan(oldState)); err != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("恢复旧防火墙规则失败: %v", err))
			}
		}
		if len(rbErrs) > 0 {
			return res, app.SystemError(code, fmt.Sprintf("%s（回滚异常: %s）", msg, strings.Join(rbErrs, "; ")), cause)
		}
		return res, app.SystemError(code, fmt.Sprintf("%s（已回滚 state.json）", msg), cause)
	}

	if s.deps.ServiceManager != nil && svcAction != "" {
		switch svcAction {
		case "start":
			statePath := ""
			if s.deps.Store != nil {
				statePath = s.deps.Store.Path()
			}
			spec := sys.DefaultSubServerServiceSpec(s.selfBinaryPath(), statePath)
			if err := s.deps.ServiceManager.Install(ctx, spec); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("安装订阅服务单元失败: %v", err))
			}
			if err := s.deps.ServiceManager.Start(ctx, sys.SubServerServiceName); err != nil {
				return rollbackSubState("sub_server_start_failed", fmt.Sprintf("启动订阅服务失败: %v", err), err)
			}
			res.ServiceAction = "started"
		case "stop":
			if err := s.deps.ServiceManager.Stop(ctx, sys.SubServerServiceName); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("停止订阅服务失败: %v", err))
			} else {
				res.ServiceAction = "stopped"
			}
		case "restart_if_active":
			if status, sErr := s.deps.ServiceManager.Status(ctx, sys.SubServerServiceName); sErr == nil && status.Active {
				if err := s.deps.ServiceManager.Restart(ctx, sys.SubServerServiceName); err != nil {
					return rollbackSubState("sub_server_restart_failed", fmt.Sprintf("重启订阅服务失败: %v", err), err)
				}
				res.ServiceAction = "restarted"
			}
		}
	}

	if res.ServiceAction == "skipped" && s.deps.SubRefresher != nil {
		if err := s.deps.SubRefresher.Refresh(ctx, st); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("订阅缓存刷新失败: %v", err))
		} else {
			res.SubRefreshed = true
		}
	}
	return res, nil
}

// SubGitLabSet 保存并启用 GitLab 订阅推送配置，返回脱敏后的配置副本。
func (s *Service) SubGitLabSet(_ context.Context, cfg state.GitLabConfig) (*state.GitLabConfig, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	if cfg.BaseURL == "" {
		cfg.BaseURL = notify.DefaultGitLabBaseURL
	}
	cfg.ProjectID = strings.TrimSpace(cfg.ProjectID)
	cfg.Branch = strings.TrimSpace(cfg.Branch)
	if cfg.Branch == "" {
		cfg.Branch = "main"
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.Enabled = true

	// 提前校验配置合法性，避免落盘无效 token 或非法 URL。
	if _, err := s.deps.GitLabClient(cfg); err != nil {
		return nil, err
	}

	st.Subscription.GitLab = cfg
	if err := s.saveState(st); err != nil {
		return nil, err
	}
	redacted := cfg
	redacted.Token = state.RedactedValue
	return &redacted, nil
}

// SubGitLabDisable 禁用 GitLab 订阅推送。
func (s *Service) SubGitLabDisable(_ context.Context) error {
	st, err := s.loadState()
	if err != nil {
		return err
	}
	st.Subscription.GitLab.Enabled = false
	return s.saveState(st)
}

// GitLabPushOptions 控制 GitLab 推送后的 Raw 订阅直链与二维码输出选项。
type GitLabPushOptions struct {
	CommitMessage string `json:"commit_message,omitempty"`
	WithToken     bool   `json:"with_token,omitempty"`
	ShowQR        bool   `json:"show_qr,omitempty"`
}

// GitLabDirectLink 描述单个 GitLab 推送文件对应的 Raw 订阅直链与可选终端二维码。
type GitLabDirectLink struct {
	Path string `json:"path"`
	URL  string `json:"url"`
	QR   string `json:"qr,omitempty"`
}

// GitLabPushOutput 汇总 GitLab 推送结果及对应的 Raw 直链与二维码。
type GitLabPushOutput struct {
	Result *notify.GitLabPushResult `json:"result"`
	Links  []GitLabDirectLink       `json:"links,omitempty"`
}

// SubGitLabPush 渲染并推送订阅产物至 GitLab，并生成 Raw 订阅直链与可选二维码。
// 默认 opts.WithToken=false 时绝不在直链中嵌入明文 token。
func (s *Service) SubGitLabPush(ctx context.Context, opts GitLabPushOptions) (*GitLabPushOutput, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if !st.Subscription.GitLab.Enabled {
		return nil, app.ValidationError("gitlab_disabled", "GitLab 推送尚未启用", nil)
	}
	if s.deps.SubRenderer == nil {
		return nil, app.SystemError("sub_renderer_missing", "未配置订阅渲染器钩子 (SubRenderer)", nil)
	}
	bundle, err := s.deps.SubRenderer.RenderBundle(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("渲染订阅产物失败: %w", err)
	}
	files := bundle.Files
	if len(files) == 0 {
		if len(bundle.SingBoxJSON) > 0 {
			files = append(files, notify.GitLabFile{Path: "sing-box.json", Content: string(bundle.SingBoxJSON)})
		}
		if len(bundle.MihomoYAML) > 0 {
			files = append(files, notify.GitLabFile{Path: "mihomo.yaml", Content: string(bundle.MihomoYAML)})
		}
		if bundle.URIsBase64 != "" {
			files = append(files, notify.GitLabFile{Path: "sub.txt", Content: bundle.URIsBase64})
		} else if bundle.URIsText != "" {
			files = append(files, notify.GitLabFile{Path: "uris.txt", Content: bundle.URIsText})
		}
	}
	client, err := s.deps.GitLabClient(st.Subscription.GitLab)
	if err != nil {
		return nil, err
	}
	res, err := client.PushFiles(ctx, files, opts.CommitMessage)
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(files))
	if res != nil && len(res.FileLinks) > 0 {
		for _, fl := range res.FileLinks {
			paths = append(paths, fl.Path)
		}
	} else {
		for _, f := range files {
			paths = append(paths, f.Path)
		}
	}
	links, err := buildGitLabLinks(st.Subscription.GitLab, paths, opts.WithToken, opts.ShowQR)
	if err != nil {
		return nil, err
	}
	return &GitLabPushOutput{
		Result: res,
		Links:  links,
	}, nil
}

// BuildGitLabLinks 根据当前 state.json 的 GitLab 配置为指定仓库路径生成 Raw 直链与可选终端二维码。
func (s *Service) BuildGitLabLinks(_ context.Context, paths []string, withToken, showQR bool) ([]GitLabDirectLink, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	return buildGitLabLinks(st.Subscription.GitLab, paths, withToken, showQR)
}

func buildGitLabLinks(cfg state.GitLabConfig, paths []string, withToken, showQR bool) ([]GitLabDirectLink, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	links := make([]GitLabDirectLink, 0, len(paths))
	for _, p := range paths {
		rawURL, err := notify.BuildGitLabRawURL(cfg, p, withToken)
		if err != nil {
			return nil, err
		}
		item := GitLabDirectLink{
			Path: p,
			URL:  rawURL,
		}
		if showQR {
			qr, err := render.RenderQRCode(rawURL)
			if err != nil {
				return nil, fmt.Errorf("渲染 GitLab 直链二维码失败 (%s): %w", p, err)
			}
			item.QR = qr
		}
		links = append(links, item)
	}
	return links, nil
}

// SubTelegramSet 保存并启用 Telegram 推送配置，返回脱敏后的配置副本。
func (s *Service) SubTelegramSet(_ context.Context, cfg state.TelegramConfig) (*state.TelegramConfig, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	cfg.ChatID = strings.TrimSpace(cfg.ChatID)
	cfg.Enabled = true

	if _, err := s.deps.TelegramClient(cfg); err != nil {
		return nil, err
	}

	st.Subscription.Telegram = cfg
	if err := s.saveState(st); err != nil {
		return nil, err
	}
	redacted := cfg
	redacted.BotToken = state.RedactedValue
	return &redacted, nil
}

// SubTelegramDisable 禁用 Telegram 推送。
func (s *Service) SubTelegramDisable(_ context.Context) error {
	st, err := s.loadState()
	if err != nil {
		return err
	}
	st.Subscription.Telegram.Enabled = false
	return s.saveState(st)
}

// SubTelegramPush 通过注入的 SubRenderer 渲染订阅产物并推送至 Telegram。
func (s *Service) SubTelegramPush(ctx context.Context, message string) (*TelegramPushResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	if !st.Subscription.Telegram.Enabled {
		return nil, app.ValidationError("telegram_disabled", "Telegram 推送尚未启用", nil)
	}
	tg, err := s.deps.TelegramClient(st.Subscription.Telegram)
	if err != nil {
		return nil, err
	}

	out := &TelegramPushResult{}
	if strings.TrimSpace(message) != "" {
		if err := tg.SendMessage(ctx, message, ""); err != nil {
			return out, err
		}
		out.SentMessage = true
		return out, nil
	}

	if s.deps.SubRenderer == nil {
		return nil, app.SystemError("sub_renderer_missing", "未配置订阅渲染器钩子 (SubRenderer)", nil)
	}
	bundle, err := s.deps.SubRenderer.RenderBundle(ctx, st)
	if err != nil {
		return nil, fmt.Errorf("渲染订阅产物失败: %w", err)
	}
	summary := strings.TrimSpace(bundle.SummaryText)
	if summary == "" {
		summary = notify.FormatSubscriptionSummary(st.Server.HostnameTag, bundle.BaseURL, enabledProtocolNames(st))
	}
	if bundle.URIsText != "" {
		summary += "\n\n" + bundle.URIsText
	}
	if err := tg.SendMessage(ctx, summary, ""); err != nil {
		return out, err
	}
	out.SentMessage = true

	if len(bundle.SingBoxJSON) > 0 {
		if err := tg.SendDocument(ctx, "sing-box.json", bundle.SingBoxJSON, "sing-box 1.14+ 客户端配置"); err != nil {
			return out, err
		}
		out.DocumentsSent++
	}
	if len(bundle.MihomoYAML) > 0 {
		if err := tg.SendDocument(ctx, "mihomo.yaml", bundle.MihomoYAML, "Mihomo 客户端配置"); err != nil {
			return out, err
		}
		out.DocumentsSent++
	}
	return out, nil
}

// 内部辅助函数

func enabledProtocolNames(st *state.State) []string {
	if st == nil {
		return nil
	}
	var out []string
	p := st.Protocols
	if p.VLESSReality.Enabled {
		out = append(out, "vless_reality")
	}
	if p.Hysteria2.Enabled {
		out = append(out, "hysteria2")
	}
	if p.AnyTLS.Enabled {
		out = append(out, "anytls")
	}
	if p.TUICv5.Enabled {
		out = append(out, "tuic_v5")
	}
	if p.VMessWS.Enabled {
		out = append(out, "vmess_ws")
	}
	if p.Naive.Enabled {
		out = append(out, "naive")
	}
	if p.ShadowTLSSS2022.Enabled {
		out = append(out, "shadowtls_ss2022")
	}
	if p.VLESSHTTPUpgradeECH.Enabled {
		out = append(out, "vless_httpupgrade_ech")
	}
	return out
}

func certTagExists(st *state.State, tag string) bool {
	if st == nil || strings.TrimSpace(tag) == "" {
		return false
	}
	if tag == cert.SelfSignedRef {
		return true
	}
	for _, p := range st.Certificates.Providers {
		if p.Tag == tag {
			return true
		}
	}
	for _, m := range st.Certificates.Managed {
		if m.Tag == tag {
			return true
		}
	}
	return false
}

func hasActiveCertBinding(st *state.State, tag string) bool {
	return hasActiveProtocolCertBinding(st, tag) || hasActiveSubServerCertBinding(st, tag)
}

func hasActiveProtocolCertBinding(st *state.State, tag string) bool {
	if st == nil || strings.TrimSpace(tag) == "" {
		return false
	}
	matches := func(ref string) bool {
		if strings.TrimSpace(ref) == "" {
			ref = cert.SelfSignedRef
		}
		return ref == tag
	}
	p := st.Protocols
	return (p.Hysteria2.Enabled && matches(p.Hysteria2.CertRef)) ||
		(p.AnyTLS.Enabled && matches(p.AnyTLS.CertRef)) ||
		(p.TUICv5.Enabled && matches(p.TUICv5.CertRef)) ||
		(p.VMessWS.Enabled && p.VMessWS.TLS && matches(p.VMessWS.CertRef)) ||
		(p.Naive.Enabled && matches(p.Naive.CertRef)) ||
		(p.VLESSHTTPUpgradeECH.Enabled && matches(p.VLESSHTTPUpgradeECH.CertRef))
}

func hasActiveSubServerCertBinding(st *state.State, tag string) bool {
	if st == nil || strings.TrimSpace(tag) == "" || !st.Subscription.Server.Enabled {
		return false
	}
	srv := st.Subscription.Server
	if tag == cert.SelfSignedRef {
		return srv.TLSMode == "self_signed"
	}
	return srv.TLSMode == "cert_ref" && srv.CertRef == tag
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func serverUsesRuleSets(st *state.State) bool {
	if st == nil {
		return false
	}
	for _, r := range st.Routing.ServerRules {
		if r.Enabled && len(r.RuleSets) > 0 {
			return true
		}
	}
	for _, r := range st.Routing.CustomRules {
		if r.Enabled && (r.Scope == routing.ScopeServer || r.Scope == routing.ScopeBoth) && len(r.RuleSets) > 0 {
			return true
		}
	}
	return false
}

func validateTCPUDPPort(port int) error {
	if port < 1 || port > 65535 {
		return app.ValidationError("invalid_port", fmt.Sprintf("端口号必须在 1..65535 之间，当前为 %d", port), nil)
	}
	return nil
}

func formatPortRangeSpec(from, to int) string {
	if from == to {
		return strconv.Itoa(from)
	}
	return fmt.Sprintf("%d:%d", from, to)
}

func parseScheduleInterval(raw string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, errors.New("interval must not be empty")
	}
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		days, err := strconv.Atoi(numStr)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day interval %q", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("interval must be positive, got %s", raw)
	}
	return d, nil
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildScheduleExec(binaryPath, statePath, subcommand string) string {
	if strings.TrimSpace(statePath) != "" {
		return fmt.Sprintf("%s --state %s %s", posixSingleQuote(binaryPath), posixSingleQuote(statePath), subcommand)
	}
	return fmt.Sprintf("%s %s", posixSingleQuote(binaryPath), subcommand)
}

func mapRoutingError(err error) error {
	if errors.Is(err, routing.ErrRuleNotFound) {
		return app.NotFoundError("routing_not_found", err.Error(), err)
	}
	if errors.Is(err, routing.ErrInvalidRule) {
		return app.ValidationError("routing_invalid", err.Error(), err)
	}
	return err
}
