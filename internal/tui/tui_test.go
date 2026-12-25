package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type fakeCore struct {
	version  core.SemVer
	checkErr error
}

func (f *fakeCore) Version(context.Context) (core.SemVer, error) { return f.version, nil }
func (f *fakeCore) Check(context.Context, string) error          { return f.checkErr }
func (f *fakeCore) Install(context.Context, core.InstallOptions) (*core.InstallResult, error) {
	return &core.InstallResult{Version: f.version.String(), BinaryPath: "/usr/local/bin/sing-box"}, nil
}

type fakeAPI struct {
	conns int
}

func (f *fakeAPI) Version(context.Context) (*core.APIVersion, error) {
	return &core.APIVersion{Version: "1.14.11"}, nil
}
func (f *fakeAPI) Connections(context.Context) (*core.ConnectionsSnapshot, error) {
	list := make([]core.ConnectionInfo, f.conns)
	return &core.ConnectionsSnapshot{Connections: list, DownloadTotal: 2048, UploadTotal: 1024}, nil
}
func (f *fakeAPI) ReloadConfigs(context.Context, string) error { return nil }
func (f *fakeAPI) Proxies(context.Context) (*core.ProxiesSnapshot, error) {
	return &core.ProxiesSnapshot{}, nil
}

type fakeSvcMgr struct {
	active     bool
	logs       string
	removed    []string
	restarted  int
	reloadHits int
}

func (f *fakeSvcMgr) Backend() sys.InitSystem                        { return sys.InitSystemd }
func (f *fakeSvcMgr) Install(context.Context, sys.ServiceSpec) error { return nil }
func (f *fakeSvcMgr) Start(context.Context, string) error            { f.active = true; return nil }
func (f *fakeSvcMgr) Stop(context.Context, string) error             { f.active = false; return nil }
func (f *fakeSvcMgr) Restart(context.Context, string) error {
	f.restarted++
	f.active = true
	return nil
}
func (f *fakeSvcMgr) Reload(context.Context, string) error { f.reloadHits++; return nil }
func (f *fakeSvcMgr) Status(_ context.Context, name string) (sys.ServiceStatus, error) {
	st := "inactive"
	if f.active {
		st = "active"
	}
	return sys.ServiceStatus{Name: name, Active: f.active, Enabled: true, State: st}, nil
}
func (f *fakeSvcMgr) Logs(context.Context, string, int, bool) (string, error) { return f.logs, nil }
func (f *fakeSvcMgr) Remove(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	return nil
}

type fakeCertMgr struct {
	statuses []cert.CertStatus
}

func (f *fakeCertMgr) ResolveCertRef(st *state.State, ref string) (*cert.ResolvedCert, error) {
	return &cert.ResolvedCert{
		Ref:      ref,
		Kind:     "self_signed",
		CertPath: st.Certificates.SelfSigned.CertPath,
		KeyPath:  st.Certificates.SelfSigned.KeyPath,
	}, nil
}
func (f *fakeCertMgr) InspectTag(*state.State, string) (*cert.CertInfo, error) {
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) ListStatus(*state.State) []cert.CertStatus { return f.statuses }
func (f *fakeCertMgr) ImportLocal(*state.State, cert.ImportLocalOptions) (*cert.CertInfo, error) {
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) ImportRemote(context.Context, *state.State, cert.ImportRemoteOptions) (*cert.CertInfo, error) {
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) SyncOne(context.Context, *state.State, string, cert.SyncOptions) (*cert.SyncResult, error) {
	return &cert.SyncResult{Tag: "managed-1", Skipped: true}, nil
}
func (f *fakeCertMgr) SyncAll(context.Context, *state.State, cert.SyncOptions) []*cert.SyncResult {
	return nil
}
func (f *fakeCertMgr) Bind(*state.State, string, string) error { return nil }
func (f *fakeCertMgr) Remove(*state.State, string, bool) error { return nil }

type fakeFirewall struct{}

func (fakeFirewall) Backend() sys.FirewallBackend                  { return sys.FirewallNFTables }
func (fakeFirewall) Apply(context.Context, sys.FirewallPlan) error { return nil }
func (fakeFirewall) Cleanup(context.Context) error                 { return nil }

func newTestFixture(t *testing.T, initialized bool) (string, *service.Service, *fakeCore, *fakeSvcMgr) {
	t.Helper()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cfgPath := filepath.Join(dir, "config.json")

	if initialized {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Core.ConfigPath = cfgPath
		st.Core.Version = "1.14.11"
		st.Core.API.Enabled = true
		st.Core.API.Listen = "127.0.0.1:9090"
		st.Core.API.DashboardEnabled = true
		st.Server.IPv4 = "203.0.113.10"
		st.Server.HostnameTag = "hk-edge-01"
		st.Server.KTLSEnabled = true
		st.Certificates.SelfSigned.CertPath = filepath.Join(dir, "self.pem")
		st.Certificates.SelfSigned.KeyPath = filepath.Join(dir, "self.key")
		st.Certificates.SelfSigned.SHA256 = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
		st.Subscription.Server.PublicURL = "https://sub.example.com"
		if err := state.NewStore(statePath).Save(st); err != nil {
			t.Fatalf("Save state: %v", err)
		}
	}

	fc := &fakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 11}}
	sm := &fakeSvcMgr{active: true, logs: "2026-12-25 INFO sing-box started\n2026-12-25 INFO inbound ready"}
	cm := &fakeCertMgr{
		statuses: []cert.CertStatus{
			{
				Tag:           "self_signed",
				Kind:          "self_signed",
				KeyAlgorithm:  "ECDSA P-256",
				NotAfter:      time.Now().Add(9 * 24 * time.Hour),
				DaysRemaining: 9,
				ExpiringSoon:  true,
				BoundTargets:  []string{"hysteria2", "anytls"},
			},
		},
	}

	svc := service.NewService(service.Deps{
		Store:          state.NewStore(statePath),
		Core:           fc,
		Cert:           cm,
		ServiceManager: sm,
		Firewall:       fakeFirewall{},
		APIClient:      func(*state.State) service.ControlAPI { return &fakeAPI{conns: 7} },
		HostProber: func(context.Context, sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{
				OSName:        "Debian",
				OSVersion:     "12",
				Arch:          "amd64",
				InitSystem:    sys.InitSystemd,
				KTLSSupported: true,
			}, nil
		},
		CertDir: dir,
	})
	return statePath, svc, fc, sm
}

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	default:
		r := []rune(s)
		return tea.KeyPressMsg{Code: r[0], Text: s}
	}
}

func updateWithCmd(m tea.Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func loadSnapshot(t *testing.T, m Model) Model {
	t.Helper()
	cmd := m.loadSnapshotCmd()
	if cmd == nil {
		t.Fatal("expected non-nil snapshot cmd")
	}
	msg := cmd()
	next, _ := updateWithCmd(m, msg)
	return next
}

func TestModelDashboardAndNavigation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		BuildInfo: app.BuildInfo{Version: "0.9.0-test"},
		Service:   svc,
	})

	if initCmd := m.Init(); initCmd == nil {
		t.Fatal("expected Init() to return batch command")
	}

	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	v := m.View()
	if !v.AltScreen {
		t.Fatal("expected AltScreen enabled on tea.View")
	}
	out := v.Content
	for _, want := range []string{"sing-box-aio", "RUNNING", "Debian 12", "203.0.113.10", "1.14.11", "7 连接", "证书到期预警", "self_signed", "VLESS-Reality"} {
		if !strings.Contains(out, want) {
			t.Errorf("dashboard view missing %q\nview:\n%s", want, out)
		}
	}

	// 验证全部 6 个视图及 tab / shift+tab 切换无 panic。
	for _, k := range []string{"2", "3", "4", "5", "6", "1", "tab", "shift+tab"} {
		m, _ = updateWithCmd(m, keyMsg(k))
		if m.View().Content == "" {
			t.Fatalf("empty view after pressing %q", k)
		}
	}

	// 窄终端布局不应 panic。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 50, Height: 18})
	if !strings.Contains(m.View().Content, "sing-box-aio") {
		t.Fatal("narrow view missing brand header")
	}

	// 帮助浮层开关。
	m, _ = updateWithCmd(m, keyMsg("?"))
	if !strings.Contains(m.View().Content, "快捷键与操作说明") {
		t.Fatal("help overlay did not open")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp {
		t.Fatal("help overlay did not close on esc")
	}

	// q 触发退出命令。
	_, quitCmd := updateWithCmd(m, keyMsg("q"))
	if quitCmd == nil {
		t.Fatal("expected quit cmd on pressing q")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", quitCmd())
	}
}

func TestModelUninitializedDashboard(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	if !m.uninitialized {
		t.Fatal("expected model to enter uninitialized state")
	}
	if !strings.Contains(m.View().Content, "尚未初始化") {
		t.Fatalf("expected uninitialized notice in view, got:\n%s", m.View().Content)
	}
}

func TestModelProtocolToggleAndErrorBanner(t *testing.T) {
	statePath, svc, fc, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	m, _ = updateWithCmd(m, keyMsg("2"))
	if !strings.Contains(m.View().Content, "Hysteria-2") {
		t.Fatal("protocols view missing Hysteria-2")
	}

	// 移动光标并禁用第一个已启用协议（VLESS-Reality）。
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("space"))
	if cmd == nil {
		t.Fatal("expected async cmd for protocol toggle")
	}
	msg := cmd()
	done, ok := msg.(actionDoneMsg)
	if !ok {
		t.Fatalf("expected actionDoneMsg, got %T", msg)
	}
	if done.err != nil {
		t.Fatalf("unexpected protocol toggle error: %v", done.err)
	}
	m, _ = updateWithCmd(m, done)
	if m.notice.kind != noticeOK {
		t.Fatalf("expected noticeOK, got %v (%s)", m.notice.kind, m.notice.text)
	}

	st, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if st.Protocols.VLESSReality.Enabled {
		t.Fatal("expected vless_reality to be disabled after toggle")
	}

	// 模拟 core check 失败并验证错误横幅显示且不崩溃。
	fc.checkErr = errors.New("deprecated field detected")
	m, cmd = updateWithCmd(m, keyMsg("space"))
	if cmd == nil {
		t.Fatal("expected async cmd for re-enable")
	}
	errMsg := cmd()
	m, _ = updateWithCmd(m, errMsg)
	if m.notice.kind != noticeErr {
		t.Fatalf("expected noticeErr, got %v", m.notice.kind)
	}
	if !strings.Contains(m.View().Content, "deprecated field detected") {
		t.Fatalf("expected error detail in banner, got:\n%s", m.View().Content)
	}
}

func TestModelRoutingSubscriptionAndCoreViews(t *testing.T) {
	statePath, svc, _, sm := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	// 证书中心。
	m, _ = updateWithCmd(m, keyMsg("3"))
	if !strings.Contains(m.View().Content, "ECDSA P-256") {
		t.Fatal("certs view missing ECDSA P-256")
	}

	// 分流视图：子页切换与去广告/兜底开关。
	m, _ = updateWithCmd(m, keyMsg("4"))
	if !strings.Contains(m.View().Content, "balanced") {
		t.Fatal("routing view missing preset balanced")
	}
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("a"))
	if cmd == nil {
		t.Fatal("expected block_ads toggle cmd")
	}
	if done := cmd().(actionDoneMsg); done.err != nil {
		t.Fatalf("block_ads toggle failed: %v", done.err)
	}
	m, _ = updateWithCmd(m, keyMsg("l"))
	if !strings.Contains(m.View().Content, "规则集本地缓存状态") {
		t.Fatal("routing rulesets subtab did not render")
	}

	// 订阅视图：循环切换 5 种格式（Sing-box JSON / Mihomo YAML / URI / Base64 / QR）。
	m, _ = updateWithCmd(m, keyMsg("5"))
	if !strings.Contains(m.subPreview, "$schema") || !strings.Contains(m.View().Content, "$schema") {
		t.Fatal("subscription sing-box preview missing $schema")
	}
	m, _ = updateWithCmd(m, keyMsg("f"))
	if !strings.Contains(m.View().Content, "mixed-port") || !strings.Contains(m.subPreview, "rule-providers") {
		t.Fatalf("subscription mihomo preview missing mixed-port/rule-providers, err=%s", m.subErr)
	}
	m, _ = updateWithCmd(m, keyMsg("f"))
	if !strings.Contains(m.View().Content, "vless://") {
		t.Fatal("subscription URI preview missing vless://")
	}
	m, _ = updateWithCmd(m, keyMsg("f"))
	if m.subFmt != subFmtBase64 || m.subErr != "" {
		t.Fatalf("unexpected base64 preview state: fmt=%d err=%s", m.subFmt, m.subErr)
	}
	m, _ = updateWithCmd(m, keyMsg("f"))
	if !strings.ContainsAny(m.View().Content, "█▀▄") {
		t.Fatal("subscription QR preview missing UTF-8 block chars")
	}

	// 内核与维护视图：加载日志与卸载确认弹窗取消。
	m, _ = updateWithCmd(m, keyMsg("6"))
	m, cmd = updateWithCmd(m, keyMsg("L"))
	if cmd == nil {
		t.Fatal("expected log fetch cmd")
	}
	m, _ = updateWithCmd(m, cmd())
	if !strings.Contains(m.View().Content, "inbound ready") {
		t.Fatal("core logs view missing fetched log lines")
	}
	m, _ = updateWithCmd(m, keyMsg("D"))
	if m.form == nil || !strings.Contains(m.View().Content, "安全卸载") {
		t.Fatal("expected uninstall confirmation form overlay")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.form != nil {
		t.Fatal("expected esc to dismiss uninstall form")
	}
	if len(sm.removed) != 0 {
		t.Fatalf("uninstall should not run when cancelled, removed=%v", sm.removed)
	}
}

func TestNoLegacyCharmV1Imports(t *testing.T) {
	prefix := "github\\.com/" + "charmbracelet/"
	re := regexp.MustCompile(prefix + `(bubbletea|bubbles|lipgloss|huh)\b`)

	goModPath := filepath.Join("..", "..", "go.mod")
	modBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if re.Match(modBytes) {
		t.Fatalf("go.mod contains forbidden legacy Charm v1 module reference")
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read internal/tui: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if re.Match(data) {
			t.Fatalf("%s imports forbidden legacy Charm v1 package", e.Name())
		}
	}
}

func TestBatch5BTUIRegressions(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	// 1. CertProvider 选项为 rsa-2048，且包含 DNS-01 / Origin CA 字段。
	m.openCertProviderAddForm()
	if m.form == nil {
		t.Fatal("expected cert provider form open")
	}
	certFormView := m.form.form.View()
	if strings.Contains(certFormView, "rsa2048") || !strings.Contains(certFormView, "rsa-2048") {
		t.Fatalf("expected rsa-2048 option without rsa2048, got:\n%s", certFormView)
	}
	m.form = nil

	// 2. 外部出口表单支持 wireguard 选项及其关键参数。
	m.openOutboundAddForm()
	if m.form == nil {
		t.Fatal("expected outbound form open")
	}
	obView := m.form.form.View()
	for _, want := range []string{"wireguard", "private_key", "peer_public_key", "local_address"} {
		if !strings.Contains(obView, want) {
			t.Fatalf("outbound form missing %q, got:\n%s", want, obView)
		}
	}
	m.form = nil

	// 3. 订阅 TLS 表单包含 cert_ref。
	m.openSubTLSForm()
	if m.form == nil {
		t.Fatal("expected sub tls form open")
	}
	if !strings.Contains(m.form.form.View(), "cert_ref") {
		t.Fatalf("sub tls form missing cert_ref input, got:\n%s", m.form.form.View())
	}
	m.form = nil

	// 4. 协议编辑表单包含凭据字段（以 vless_reality 与 shadowtls_ss2022 为例）。
	for _, p := range m.protocols {
		if p.Name == "vless_reality" {
			m.openProtoEditForm(p)
			if !strings.Contains(m.form.form.View(), "UUID") {
				t.Fatalf("vless_reality edit form missing UUID field:\n%s", m.form.form.View())
			}
			m.form = nil
		}
		if p.Name == "shadowtls_ss2022" {
			m.openProtoEditForm(p)
			view := m.form.form.View()
			if !strings.Contains(view, "ShadowTLS 密码") || !strings.Contains(view, "SS-2022 密码") {
				t.Fatalf("shadowtls_ss2022 edit form missing password fields:\n%s", view)
			}
			m.form = nil
		}
	}

	// 5. subEndpointURL 在 public_url 为空且 listen 为通配地址时回退到宿主机公网 IP。
	m.rawState.Subscription.Server.PublicURL = ""
	m.rawState.Subscription.Server.Listen = "0.0.0.0:39481"
	m.rawState.Subscription.Server.TLSMode = "none"
	m.rawState.Subscription.Server.Token = "abc"
	m.rawState.Server.IPv4 = "203.0.113.10"
	m.rawState.Server.PreferOutputIP = "v4"
	if got := m.subEndpointURL(); got != "http://203.0.113.10:39481/sub/abc" {
		t.Fatalf("subEndpointURL() = %q, want http://203.0.113.10:39481/sub/abc", got)
	}

	// 6. NewModel 在未传入 Service 时正常默认装配 NewWiredService。
	defaultModel := NewModel(Options{StatePath: statePath})
	if defaultModel.svc == nil {
		t.Fatal("expected NewModel default svc wired")
	}
}

func TestBatch7BTUIGeoNAT64RandomPortAndGitLabLinks(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	st, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Server.GeoCountry = "US"
	st.Server.GeoRegion = "California"
	st.Server.GeoASN = "AS13335"
	st.Server.GeoOrg = "Cloudflare"
	st.Server.NAT64Enabled = true
	st.Server.NAT64DNS = sys.DefaultNAT64DNS
	if err := state.NewStore(statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	m := NewModel(Options{StatePath: statePath, Service: svc})
	m.width = 120
	m.height = 40
	m = loadSnapshot(t, m)

	ansiRe := regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	clean := func(s string) string { return ansiRe.ReplaceAllString(s, "") }

	// 1. 仪表盘展示归属地与 NAT64 状态
	dashView := clean(m.renderDashboard(120))
	for _, want := range []string{"US", "AS13335", "NAT64", sys.DefaultNAT64DNS} {
		if !strings.Contains(dashView, want) {
			t.Fatalf("dashboard missing %q:\n%s", want, dashView)
		}
	}

	// 2. 分流视图展示 NAT64 并支持打开 NAT64 表单 (N)
	m.activeTab = viewRouting
	m.routeSub = routeSubProfile
	routeView := clean(m.renderRouting(120))
	if !strings.Contains(routeView, "NAT64") || !strings.Contains(routeView, sys.DefaultNAT64DNS) {
		t.Fatalf("routing profile missing NAT64 info:\n%s", routeView)
	}
	m2, cmd := m.updateRouting("N")
	m = m2.(Model)
	if m.form == nil || cmd == nil {
		t.Fatalf("expected N hotkey to open NAT64 form")
	}
	if !strings.Contains(m.form.form.View(), "DNS64") {
		t.Fatalf("NAT64 form missing DNS64 field:\n%s", m.form.form.View())
	}
	m.form = nil

	// 3. 协议视图 R 键触发随机空闲端口分配
	m.activeTab = viewProtocols
	m.protoCursor = 0
	m2, cmd = m.updateProtocols("R")
	m = m2.(Model)
	if cmd == nil {
		t.Fatalf("expected R hotkey in protocols view to return command")
	}
	m, _ = updateWithCmd(m, cmd())
	if !strings.Contains(m.notice.text, "随机空闲端口") {
		t.Fatalf("expected random port notice, got kind=%v text=%q", m.notice.kind, m.notice.text)
	}

	// 4. 订阅视图显示 GitLab Raw 直链与 token/QR 提示
	m.activeTab = viewSubscription
	m, _ = updateWithCmd(m, gitlabPushedMsg{
		commitID: "deadbeef",
		branch:   "main",
		links: []service.GitLabDirectLink{
			{Path: "sing-box.json", URL: "https://gitlab.example.com/api/v4/projects/1/repository/files/sing-box.json/raw?ref=main"},
		},
	})
	subView := clean(m.renderSubscription(120))
	if !strings.Contains(subView, "GitLab Raw 订阅直链") || !strings.Contains(subView, "sing-box.json") {
		t.Fatalf("subscription view missing GitLab direct links:\n%s", subView)
	}
}

func TestBatch9BTUIDoctorAndPoorNetWiring(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	st, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Server.OutputIPMode = "both"
	ipv6False := false
	st.Server.ClientIPv6 = &ipv6False
	st.Protocols.Hysteria2.UpMbps = 60
	st.Protocols.Hysteria2.DownMbps = 220
	st.Protocols.Hysteria2.IPMode = "both"
	st.Protocols.VMessWS.CDNAddresses = []string{"edge1.example.com", "edge2.example.com"}
	st.Tunnel.Cloudflared.CDNAddresses = []string{"cf1.example.com", "cf2.example.com"}
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "hop-hy2", Type: "hysteria2", Server: "2.2.2.2", ServerPort: 443, Password: "pw"},
		{Tag: "exit-vless", Type: "vless", Server: "1.1.1.1", ServerPort: 443, Detour: "hop-hy2", Options: map[string]any{"uuid": "u-1"}},
	}
	if err := state.NewStore(statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	m := NewModel(Options{StatePath: statePath, Service: svc})
	m.width = 120
	m.height = 44
	m = loadSnapshot(t, m)

	ansiRe := regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	clean := func(s string) string { return ansiRe.ReplaceAllString(s, "") }

	// 1. 仪表盘 d 一键只读体检 + 渲染摘要卡片 + D 打开自定义体检表单
	m.activeTab = viewDashboard
	m2, cmd := m.updateDashboard("d")
	m = m2.(Model)
	if cmd == nil {
		t.Fatalf("expected d hotkey on dashboard to trigger doctor cmd")
	}
	m, _ = updateWithCmd(m, cmd())
	if m.doctorReport == nil {
		t.Fatalf("expected doctorReport populated after d hotkey")
	}
	dashView := clean(m.renderDashboard(120))
	if !strings.Contains(dashView, "网络诊断体检") || !strings.Contains(dashView, "bbr=") {
		t.Fatalf("dashboard missing doctor summary card:\n%s", dashView)
	}
	m2, cmd = m.updateDashboard("D")
	m = m2.(Model)
	if m.form == nil || cmd == nil || !strings.Contains(m.form.title, "Doctor") {
		t.Fatalf("expected D hotkey to open Doctor form")
	}
	m.form = nil

	// 2. 协议详情与编辑表单覆盖 Hy2 Brutal / ip_mode / cdn_addresses
	m.activeTab = viewProtocols
	hy2Idx := -1
	vmessIdx := -1
	for i, p := range m.protocols {
		if p.Name == "hysteria2" {
			hy2Idx = i
		}
		if p.Name == "vmess_ws" {
			vmessIdx = i
		}
	}
	if hy2Idx < 0 || vmessIdx < 0 {
		t.Fatalf("expected hysteria2 and vmess_ws in protocol list")
	}
	m.protoCursor = hy2Idx
	protoView := clean(m.renderProtocols(120))
	for _, want := range []string{"60Mbps", "220Mbps", "both"} {
		if !strings.Contains(protoView, want) {
			t.Fatalf("hysteria2 detail missing %q:\n%s", want, protoView)
		}
	}
	m2, _ = m.updateProtocols("e")
	m = m2.(Model)
	if m.form == nil || !strings.Contains(m.form.form.View(), "Brutal") {
		t.Fatalf("expected hysteria2 edit form to expose Brutal fields")
	}
	m.form = nil

	m.protoCursor = vmessIdx
	protoView = clean(m.renderProtocols(120))
	if !strings.Contains(protoView, "edge1.example.com") {
		t.Fatalf("vmess_ws detail missing cdn_addresses:\n%s", protoView)
	}
	m2, _ = m.updateProtocols("e")
	m = m2.(Model)
	if m.form == nil || !strings.Contains(m.form.form.View(), "多优选") {
		t.Fatalf("expected vmess_ws edit form to expose cdn_addresses field")
	}
	m.form = nil

	// 3. 分流档案显示 output_ip_mode/client_ipv6，v 快速切换，V 打开双栈配置表单
	m.activeTab = viewRouting
	m.routeSub = routeSubProfile
	routeView := clean(m.renderRouting(120))
	if !strings.Contains(routeView, "output_ip_mode") || !strings.Contains(routeView, "client_ipv6") {
		t.Fatalf("routing profile missing dual-stack fields:\n%s", routeView)
	}
	m2, cmd = m.updateRouting("v")
	m = m2.(Model)
	if cmd == nil {
		t.Fatalf("expected v hotkey to toggle client_ipv6")
	}
	m, _ = updateWithCmd(m, cmd())
	reloaded, _ := state.NewStore(statePath).Load()
	if reloaded.Server.ClientIPv6 == nil || !*reloaded.Server.ClientIPv6 {
		t.Fatalf("expected client_ipv6 toggled to true, got %v", reloaded.Server.ClientIPv6)
	}
	m2, _ = m.updateRouting("V")
	m = m2.(Model)
	if m.form == nil || !strings.Contains(m.form.form.View(), "output_ip_mode") {
		t.Fatalf("expected V hotkey to open dual-stack output form")
	}
	m.form = nil

	// 4. 外部出口列表展示 Detour 且新增表单支持扩展类型与 detour
	m.routeSub = routeSubOutbounds
	obView := clean(m.renderRouting(120))
	if !strings.Contains(obView, "Detour") || !strings.Contains(obView, "hop-hy2") {
		t.Fatalf("outbounds table missing Detour column:\n%s", obView)
	}
	m2, _ = m.updateRouting("n")
	m = m2.(Model)
	if m.form == nil || !strings.Contains(m.form.form.View(), "Detour") {
		t.Fatalf("expected outbound add form to expose Detour field")
	}
	m.form = nil

	// 5. Cloudflared 详情与表单展示 cdn_addresses
	m.routeSub = routeSubTunnelWARP
	cfView := clean(m.renderRouting(120))
	if !strings.Contains(cfView, "cf1.example.com") {
		t.Fatalf("cloudflared card missing cdn_addresses:\n%s", cfView)
	}
	m2, _ = m.updateRouting("c")
	m = m2.(Model)
	if m.form == nil || !strings.Contains(m.form.form.View(), "多优选") {
		t.Fatalf("expected cloudflared form to expose cdn_addresses field")
	}
}
