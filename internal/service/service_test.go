package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/notify"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// 离线替身依赖实现

type fakeCore struct {
	mu           sync.Mutex
	version      core.SemVer
	versionErr   error
	checkErr     error
	checkCalls   []string
	installRes   *core.InstallResult
	installErr   error
	installCalls []core.InstallOptions
	onCheck      func(path string) error
}

func (f *fakeCore) Version(_ context.Context) (core.SemVer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.version, f.versionErr
}

func (f *fakeCore) Check(_ context.Context, configPath string) error {
	f.mu.Lock()
	f.checkCalls = append(f.checkCalls, configPath)
	fn := f.onCheck
	err := f.checkErr
	f.mu.Unlock()
	if fn != nil {
		return fn(configPath)
	}
	return err
}

func (f *fakeCore) Install(_ context.Context, opts core.InstallOptions) (*core.InstallResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installCalls = append(f.installCalls, opts)
	if f.installErr != nil {
		return nil, f.installErr
	}
	if f.installRes != nil {
		return f.installRes, nil
	}
	return &core.InstallResult{
		Version:    "1.14.11",
		TagName:    "v1.14.11",
		BinaryPath: "/usr/local/bin/sing-box",
	}, nil
}

type fakeServiceManager struct {
	mu           sync.Mutex
	backend      sys.InitSystem
	statuses     map[string]sys.ServiceStatus
	actions      []string
	installed    []sys.ServiceSpec
	removed      []string
	reloadErr    error
	restartErr   error
	startErr     error
	statusErr    error
	onStatus     func(name string) (sys.ServiceStatus, error)
	logsOut      string
	streamOut    string
	streamErr    error
	reloadAlways bool
	failCount    int
}

func newFakeServiceManager() *fakeServiceManager {
	return &fakeServiceManager{
		backend:  sys.InitSystemd,
		statuses: map[string]sys.ServiceStatus{},
	}
}

func (m *fakeServiceManager) Backend() sys.InitSystem { return m.backend }

func (m *fakeServiceManager) Install(_ context.Context, spec sys.ServiceSpec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.installed = append(m.installed, spec)
	m.actions = append(m.actions, "install:"+spec.Name)
	return nil
}

func (m *fakeServiceManager) Start(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "start:"+name)
	if m.startErr != nil {
		return m.startErr
	}
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: true, Enabled: true, State: "active", PID: 1234}
	return nil
}

func (m *fakeServiceManager) Stop(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "stop:"+name)
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: false, Enabled: true, State: "inactive"}
	return nil
}

func (m *fakeServiceManager) Restart(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "restart:"+name)
	if m.restartErr != nil {
		if m.reloadAlways || m.failCount == 0 {
			m.failCount++
			return m.restartErr
		}
	}
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: true, Enabled: true, State: "active", PID: 2345}
	return nil
}

func (m *fakeServiceManager) Reload(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "reload:"+name)
	if m.reloadErr != nil {
		return m.reloadErr
	}
	return nil
}

func (m *fakeServiceManager) Status(_ context.Context, name string) (sys.ServiceStatus, error) {
	m.mu.Lock()
	fn := m.onStatus
	sErr := m.statusErr
	st, ok := m.statuses[name]
	m.mu.Unlock()
	if fn != nil {
		return fn(name)
	}
	if sErr != nil {
		return sys.ServiceStatus{}, sErr
	}
	if ok {
		return st, nil
	}
	return sys.ServiceStatus{Name: name, Active: false, State: "inactive"}, nil
}

func (m *fakeServiceManager) Logs(_ context.Context, name string, _ int) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logsOut != "" {
		return m.logsOut, nil
	}
	return "log line for " + name + "\n", nil
}

func (m *fakeServiceManager) StreamLogs(_ context.Context, name string, _ int, stdout, _ io.Writer) error {
	m.mu.Lock()
	out := m.streamOut
	err := m.streamErr
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if out == "" {
		out = "stream line for " + name + "\n"
	}
	if stdout != nil {
		_, _ = io.WriteString(stdout, out)
	}
	return nil
}

func (m *fakeServiceManager) Remove(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removed = append(m.removed, name)
	m.actions = append(m.actions, "remove:"+name)
	delete(m.statuses, name)
	return nil
}

type fakeScheduleManager struct {
	mu        sync.Mutex
	backend   sys.InitSystem
	entries   map[string]string
	intervals map[string]time.Duration
	disabled  []string
}

func newFakeScheduleManager() *fakeScheduleManager {
	return &fakeScheduleManager{
		backend:   sys.InitSystemd,
		entries:   map[string]string{},
		intervals: map[string]time.Duration{},
	}
}

func (m *fakeScheduleManager) Backend() sys.InitSystem { return m.backend }

func (m *fakeScheduleManager) SetSchedule(_ context.Context, name string, interval time.Duration, execStart string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[name] = interval.String() + "|" + execStart
	m.intervals[name] = interval
	return nil
}

func (m *fakeScheduleManager) DisableSchedule(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, name)
	m.disabled = append(m.disabled, name)
	return nil
}

type fakeFirewall struct {
	mu      sync.Mutex
	backend sys.FirewallBackend
	plans   []sys.FirewallPlan
	cleaned int
	err     error
}

func newFakeFirewall() *fakeFirewall {
	return &fakeFirewall{backend: sys.FirewallNFTables}
}

func (f *fakeFirewall) Backend() sys.FirewallBackend { return f.backend }

func (f *fakeFirewall) Apply(_ context.Context, plan sys.FirewallPlan) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.plans = append(f.plans, plan)
	return nil
}

func (f *fakeFirewall) Cleanup(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleaned++
	return nil
}

type fakeSubRefresher struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (r *fakeSubRefresher) Refresh(_ context.Context, _ *state.State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.err
}

type fakeSubRenderer struct {
	bundle *SubscriptionBundle
	err    error
}

func (r *fakeSubRenderer) RenderBundle(_ context.Context, _ *state.State) (*SubscriptionBundle, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.bundle, nil
}

type fakeControlAPI struct {
	ver       *core.APIVersion
	verErr    error
	conns     *core.ConnectionsSnapshot
	connsErr  error
	reloadErr error
	reloaded  []string
}

func (a *fakeControlAPI) Version(_ context.Context) (*core.APIVersion, error) {
	return a.ver, a.verErr
}
func (a *fakeControlAPI) Connections(_ context.Context) (*core.ConnectionsSnapshot, error) {
	return a.conns, a.connsErr
}
func (a *fakeControlAPI) ReloadConfigs(_ context.Context, configPath string) error {
	a.reloaded = append(a.reloaded, configPath)
	return a.reloadErr
}
func (a *fakeControlAPI) Proxies(_ context.Context) (*core.ProxiesSnapshot, error) {
	return &core.ProxiesSnapshot{}, nil
}

type fakeGitLab struct {
	mu      sync.Mutex
	files   []notify.GitLabFile
	message string
	res     *notify.GitLabPushResult
	err     error
}

func (g *fakeGitLab) PushFiles(_ context.Context, files []notify.GitLabFile, commitMessage string) (*notify.GitLabPushResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files = files
	g.message = commitMessage
	if g.err != nil {
		return nil, g.err
	}
	return g.res, nil
}

type fakeTelegram struct {
	mu       sync.Mutex
	messages []string
	docs     []string
	err      error
}

func (t *fakeTelegram) SendMessage(_ context.Context, text, _ string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	t.messages = append(t.messages, text)
	return nil
}

func (t *fakeTelegram) SendDocument(_ context.Context, filename string, _ []byte, _ string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	t.docs = append(t.docs, filename)
	return nil
}

// 测试夹具

type testEnv struct {
	dir        string
	statePath  string
	configPath string
	certDir    string
	cacheDir   string
	store      *state.Store
	core       *fakeCore
	certMgr    *cert.Manager
	svcMgr     *fakeServiceManager
	schedMgr   *fakeScheduleManager
	fw         *fakeFirewall
	subRef     *fakeSubRefresher
	subRen     *fakeSubRenderer
	api        *fakeControlAPI
	gitlab     *fakeGitLab
	tg         *fakeTelegram
	svc        *Service
	fixedNow   time.Time
}

func newTestEnv(t *testing.T, initState bool) *testEnv {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	env := &testEnv{
		dir:        dir,
		statePath:  filepath.Join(dir, "etc", "state.json"),
		configPath: filepath.Join(dir, "etc", "config.json"),
		certDir:    filepath.Join(dir, "certs"),
		cacheDir:   filepath.Join(dir, "rulesets"),
		core: &fakeCore{
			version: core.SemVer{Major: 1, Minor: 14, Patch: 11},
		},
		svcMgr:   newFakeServiceManager(),
		schedMgr: newFakeScheduleManager(),
		fw:       newFakeFirewall(),
		subRef:   &fakeSubRefresher{},
		subRen:   &fakeSubRenderer{},
		api: &fakeControlAPI{
			ver:   &core.APIVersion{Version: "1.14.11"},
			conns: &core.ConnectionsSnapshot{Connections: []core.ConnectionInfo{{ID: "c1"}, {ID: "c2"}}, UploadTotal: 100, DownloadTotal: 200},
		},
		gitlab:   &fakeGitLab{res: &notify.GitLabPushResult{CommitID: "abc123", ShortID: "abc", Branch: "main"}},
		tg:       &fakeTelegram{},
		fixedNow: now,
	}
	env.store = state.NewStore(env.statePath)
	env.certMgr = &cert.Manager{
		ManagedDir: env.certDir,
		Now:        func() time.Time { return env.fixedNow },
	}
	env.svc = NewService(Deps{
		Store:           env.store,
		Core:            env.core,
		Cert:            env.certMgr,
		ServiceManager:  env.svcMgr,
		ScheduleManager: env.schedMgr,
		Firewall:        env.fw,
		SubRefresher:    env.subRef,
		SubRenderer:     env.subRen,
		APIClient: func(_ *state.State) ControlAPI {
			return env.api
		},
		GitLabClient: func(_ state.GitLabConfig) (GitLabPusher, error) {
			return env.gitlab, nil
		},
		TelegramClient: func(_ state.TelegramConfig) (TelegramSender, error) {
			return env.tg, nil
		},
		PortAvailable: func(_ string, _ int) bool { return true },
		HostProber: func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{
				OSID:              "debian",
				OSName:            "Debian 12",
				Arch:              "amd64",
				InitSystem:        sys.InitSystemd,
				KernelVersion:     "6.1.0",
				KTLSSupported:     true,
				CongestionControl: "bbr",
				BBREnabled:        true,
				PublicIPv4:        "203.0.113.10",
				PreferOutputIP:    "v4",
			}, nil
		},
		Now:            func() time.Time { return env.fixedNow },
		SelfBinaryPath: app.DefaultSelfBinaryPath,
		CertDir:        env.certDir,
	})
	env.svc.healthCheckDelay = 0

	if initState {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Server.IPv4 = "203.0.113.10"
		st.Server.HostnameTag = "test-vps"
		st.Core.ConfigPath = env.configPath
		st.Routing.Ruleset.CacheDir = env.cacheDir
		selfCertPath := filepath.Join(env.certDir, "self.pem")
		selfKeyPath := filepath.Join(env.certDir, "self.key")
		ss, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
			SNI:       "www.bing.com",
			ValidDays: 365,
			CertPath:  selfCertPath,
			KeyPath:   selfKeyPath,
			Now:       func() time.Time { return env.fixedNow },
		})
		if err != nil {
			t.Fatalf("GenerateSelfSigned: %v", err)
		}
		st.Certificates.SelfSigned = state.SelfSignedCertConfig{
			CertPath: ss.CertPath,
			KeyPath:  ss.KeyPath,
			SHA256:   ss.SHA256,
			SNI:      ss.SNI,
		}
		if err := env.store.Save(st); err != nil {
			t.Fatalf("save initial state: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(env.configPath), 0o755); err != nil {
			t.Fatalf("mkdir config dir: %v", err)
		}
		if err := os.WriteFile(env.configPath, []byte(`{"old":true}`+"\n"), 0o640); err != nil {
			t.Fatalf("seed config: %v", err)
		}
		env.svcMgr.statuses[sys.SingBoxServiceName] = sys.ServiceStatus{
			Name:    sys.SingBoxServiceName,
			Active:  true,
			Enabled: true,
			State:   "active",
			PID:     100,
		}
	}
	return env
}

func makeECDSACertFiles(t *testing.T, dir, prefix, domain string, validDays int, now time.Time) (certPath, keyPath string, certPEM, keyPEM []byte) {
	t.Helper()
	ss, err := cert.GenerateSelfSignedPEM(domain, validDays, now)
	if err != nil {
		t.Fatalf("GenerateSelfSignedPEM: %v", err)
	}
	certPath = filepath.Join(dir, prefix+".pem")
	keyPath = filepath.Join(dir, prefix+".key")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(certPath, ss.CertPEM, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, ss.KeyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath, ss.CertPEM, ss.KeyPEM
}

func makeEd25519CertFiles(t *testing.T, dir string, now time.Time) (certPath, keyPath string) {
	t.Helper()
	pub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "ed.example.com"},
		DNSNames:     []string{"ed.example.com"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, edPriv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(edPriv)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	certPath = filepath.Join(dir, "ed.pem")
	keyPath = filepath.Join(dir, "ed.key")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatalf("write ed cert: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("write ed key: %v", err)
	}
	return certPath, keyPath
}

// Apply 流水线与回滚测试

func TestApplyPipelineSuccess(t *testing.T) {
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "r1", Name: "ai-direct", Outbound: "direct", RuleSets: []string{"ai"}, Enabled: true},
	}

	res, err := env.svc.Apply(context.Background(), st)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !res.BackedUp || !res.FirewallSynced || !res.ServiceActive || !res.SubRefreshed {
		t.Fatalf("unexpected ApplyResult: %+v", res)
	}
	if res.ReloadAction != "reload" {
		t.Fatalf("expected reload action, got %q", res.ReloadAction)
	}
	if len(env.core.checkCalls) != 1 || !strings.HasPrefix(filepath.Base(env.core.checkCalls[0]), ".config-") || !strings.HasSuffix(env.core.checkCalls[0], ".tmp") {
		t.Fatalf("expected check on unique temp config file, got %v", env.core.checkCalls)
	}
	if _, err := os.Stat(env.core.checkCalls[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected temp config file cleaned up, stat err=%v", err)
	}
	if res.BackupPath == "" {
		t.Fatalf("expected non-empty BackupPath")
	}
	bakData, err := os.ReadFile(res.BackupPath)
	if err != nil || !strings.Contains(string(bakData), `"old":true`) {
		t.Fatalf("expected old config backed up, err=%v data=%s", err, string(bakData))
	}

	cfgData, err := os.ReadFile(env.configPath)
	if err != nil {
		t.Fatalf("read new config: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(cfgData, &parsed); err != nil {
		t.Fatalf("unmarshal rendered config: %v", err)
	}
	if parsed["$schema"] == nil {
		t.Fatalf("expected top-level $schema")
	}
	// 验证规则集 URL 与 routing.ResolveRuleset 同源（GitHub Releases 地址）。
	if !strings.Contains(string(cfgData), "releases/download/sing-box-ruleset/ai.srs") {
		t.Fatalf("expected resolved DustinWin release URL for ai.srs in rendered config")
	}
	if !strings.Contains(string(cfgData), filepath.Join(env.cacheDir, "ai.srs")) {
		t.Fatalf("expected initial_path pointing to cache dir in rendered config")
	}
	if len(env.fw.plans) != 1 {
		t.Fatalf("expected 1 firewall apply call, got %d", len(env.fw.plans))
	}
	if env.subRef.calls != 1 {
		t.Fatalf("expected SubRefresher called once, got %d", env.subRef.calls)
	}
}

func TestApplyCheckFailurePreservesLiveConfigAndState(t *testing.T) {
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	origPort := st.Protocols.VLESSReality.Port
	st.Protocols.VLESSReality.Port = 8443
	env.core.checkErr = app.ValidationError("core_check_deprecated", "deprecated warning detected", nil)

	_, err = env.svc.Apply(context.Background(), st)
	if err == nil {
		t.Fatalf("expected Apply error when check fails")
	}
	if app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation, got %d (%v)", app.ExitCodeOf(err), err)
	}
	if _, statErr := os.Stat(env.configPath + ".tmp"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected .tmp removed on failure, got err=%v", statErr)
	}
	cfgData, _ := os.ReadFile(env.configPath)
	if string(cfgData) != "{\"old\":true}\n" {
		t.Fatalf("live config must remain untouched, got %q", string(cfgData))
	}
	afterSt, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state after failure: %v", err)
	}
	if afterSt.Protocols.VLESSReality.Port != origPort {
		t.Fatalf("live state must remain untouched: got port %d, want %d", afterSt.Protocols.VLESSReality.Port, origPort)
	}
	if len(env.fw.plans) != 0 {
		t.Fatalf("firewall must not be modified on check failure")
	}
}

func TestApplyReloadFailureTriggersFullRollback(t *testing.T) {
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	origPort := st.Protocols.VLESSReality.Port
	st.Protocols.VLESSReality.Port = 9443

	env.svcMgr.reloadErr = errors.New("reload failed")
	env.svcMgr.restartErr = errors.New("restart failed")

	res, err := env.svc.Apply(context.Background(), st)
	if err == nil {
		t.Fatalf("expected Apply error on reload+restart failure")
	}
	if res == nil || !res.RolledBack {
		t.Fatalf("expected RolledBack=true, got %+v", res)
	}
	if app.AsAppError(err).Code != "apply_rollback" {
		t.Fatalf("expected apply_rollback code, got %s", app.AsAppError(err).Code)
	}

	cfgData, _ := os.ReadFile(env.configPath)
	if string(cfgData) != "{\"old\":true}\n" {
		t.Fatalf("expected config rolled back to old content, got %q", string(cfgData))
	}
	afterSt, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state after rollback: %v", err)
	}
	if afterSt.Protocols.VLESSReality.Port != origPort {
		t.Fatalf("expected state rolled back to port %d, got %d", origPort, afterSt.Protocols.VLESSReality.Port)
	}
	// 防火墙应先应用新计划，再在回滚时恢复旧计划（共 2 次）。
	if len(env.fw.plans) != 2 {
		t.Fatalf("expected 2 firewall plans (apply + rollback), got %d", len(env.fw.plans))
	}
}

func TestApplySubRefresherFailureIsNonFatal(t *testing.T) {
	env := newTestEnv(t, true)
	st, _ := env.store.Load()
	env.subRef.err = errors.New("sub cache offline")

	res, err := env.svc.Apply(context.Background(), st)
	if err != nil {
		t.Fatalf("expected non-fatal apply, got err: %v", err)
	}
	if res.SubRefreshed {
		t.Fatalf("expected SubRefreshed=false")
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("expected warning recorded when SubRefresher fails")
	}
}

// Init 与 Status 测试

func TestInitAndStatus(t *testing.T) {
	env := newTestEnv(t, false)
	env.core.versionErr = errors.New("not installed")
	env.core.installRes = &core.InstallResult{
		Version:    "1.14.11",
		TagName:    "v1.14.11",
		BinaryPath: "/usr/local/bin/sing-box",
	}

	initRes, err := env.svc.Init(context.Background(), InitOptions{
		ConfigPath:  env.configPath,
		HostnameTag: "sg-01",
		SelfSignSNI: "example.com",
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if !initRes.CoreInstalled || !initRes.SingBoxStarted || !initRes.SubServerStarted {
		t.Fatalf("unexpected InitResult: %+v", initRes)
	}
	if len(initRes.EnabledProtocols) != 3 {
		t.Fatalf("expected 3 primary protocols, got %v", initRes.EnabledProtocols)
	}
	if initRes.SelfSignedSHA256 == "" {
		t.Fatalf("expected non-empty self-signed sha256")
	}
	if len(env.schedMgr.entries) != 2 {
		t.Fatalf("expected 2 schedules configured, got %v", env.schedMgr.entries)
	}
	var foundSingBoxSpec *sys.ServiceSpec
	for i := range env.svcMgr.installed {
		if env.svcMgr.installed[i].Name == sys.SingBoxServiceName {
			foundSingBoxSpec = &env.svcMgr.installed[i]
			break
		}
	}
	if foundSingBoxSpec == nil {
		t.Fatalf("expected sing-box service spec installed")
	}
	if foundSingBoxSpec.WorkingDirectory != sys.DefaultSingBoxWorkingDir {
		t.Fatalf("sing-box WorkingDirectory = %q, want %q", foundSingBoxSpec.WorkingDirectory, sys.DefaultSingBoxWorkingDir)
	}
	wantPre := sys.FormatSyncFirewallExecStartPre("/usr/local/bin/sing-box-aio", env.statePath)
	if !slices.Contains(foundSingBoxSpec.ExecStartPre, wantPre) {
		t.Fatalf("sing-box ExecStartPre = %v, want to contain %q", foundSingBoxSpec.ExecStartPre, wantPre)
	}
	wantCacheDB := filepath.Join(env.dir, "cache.db")
	cfgBytes, err := os.ReadFile(env.configPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if !strings.Contains(string(cfgBytes), wantCacheDB) {
		t.Fatalf("expected rendered config.json to contain controlled cache_file.path %q, got:\n%s", wantCacheDB, cfgBytes)
	}

	// 再次不带 Force 执行 Init 应被拒绝。
	if _, err := env.svc.Init(context.Background(), InitOptions{ConfigPath: env.configPath}); err == nil {
		t.Fatalf("expected duplicate Init without Force to fail")
	}

	// 模拟自签证书 10 天后到期，验证 Status 捕获 14 天预警。
	env.fixedNow = env.fixedNow.Add((cert.DefaultSelfSignedValidDays - 10) * 24 * time.Hour)
	status, err := env.svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !status.API.Available || status.API.ConnectionCount != 2 {
		t.Fatalf("expected API available with 2 connections, got %+v", status.API)
	}
	if len(status.ExpiringCerts) == 0 {
		t.Fatalf("expected expiring cert warning in StatusReport")
	}
	if status.FirewallBackend != string(sys.FirewallNFTables) {
		t.Fatalf("expected nftables backend, got %q", status.FirewallBackend)
	}

	// Control API 不可达时 Status 仍应成功返回。
	env.api.verErr = errors.New("connection refused")
	env.api.connsErr = errors.New("connection refused")
	statusOffline, err := env.svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status should degrade gracefully when API offline: %v", err)
	}
	if statusOffline.API.Available || statusOffline.API.Error == "" {
		t.Fatalf("expected API marked unavailable with error, got %+v", statusOffline.API)
	}
}

// 协议与端口跳跃测试

func TestProtocolAndPortHopOperations(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	list, err := env.svc.ProtoList(ctx)
	if err != nil {
		t.Fatalf("ProtoList: %v", err)
	}
	if len(list) != 8 {
		t.Fatalf("expected 8 protocols, got %d", len(list))
	}

	if _, err := env.svc.ProtoEnable(ctx, "shadowtls_ss2022", ProtoEnableOptions{}); err != nil {
		t.Fatalf("ProtoEnable: %v", err)
	}
	if _, err := env.svc.PortSet(ctx, "vless_reality", 8443, PortSetOptions{}); err != nil {
		t.Fatalf("PortSet: %v", err)
	}
	newSNI := "www.icloud.com"
	if _, err := env.svc.ProtoSet(ctx, "vless_reality", ProtoSetOptions{SNI: &newSNI}); err != nil {
		t.Fatalf("ProtoSet: %v", err)
	}

	beforeSt, _ := env.store.Load()
	beforeSt.Protocols.Hysteria2.Port = 19999
	beforeSt.Protocols.Hysteria2.HopPorts = []string{"20001:20050"}
	if err := env.store.Save(beforeSt); err != nil {
		t.Fatalf("pin hysteria2 ports: %v", err)
	}
	oldUUID := beforeSt.Protocols.VLESSReality.UUID
	if _, err := env.svc.ProtoResetUUID(ctx, "vless_reality"); err != nil {
		t.Fatalf("ProtoResetUUID: %v", err)
	}
	afterSt, _ := env.store.Load()
	if afterSt.Protocols.VLESSReality.UUID == oldUUID {
		t.Fatalf("expected UUID rotated")
	}
	if afterSt.Protocols.VLESSReality.SNI != newSNI || afterSt.Protocols.VLESSReality.Port != 8443 {
		t.Fatalf("expected SNI and port updated")
	}

	if _, err := env.svc.PortHopAdd(ctx, "hysteria2", "30001:30050"); err != nil {
		t.Fatalf("PortHopAdd: %v", err)
	}
	hops, err := env.svc.PortHopList(ctx, "hysteria2")
	if err != nil {
		t.Fatalf("PortHopList: %v", err)
	}
	if len(hops.HopPorts) != 2 {
		t.Fatalf("expected 2 hop ranges, got %v", hops.HopPorts)
	}
	lastPlan := env.fw.plans[len(env.fw.plans)-1]
	foundHop := false
	for _, h := range lastPlan.UDPHops {
		if h.From == 30001 && h.To == 30050 {
			foundHop = true
		}
	}
	if !foundHop {
		t.Fatalf("expected UDP hop 30001:30050 in firewall plan: %+v", lastPlan.UDPHops)
	}

	if _, err := env.svc.PortHopDel(ctx, "hysteria2", "30001:30050"); err != nil {
		t.Fatalf("PortHopDel: %v", err)
	}
	if _, err := env.svc.ProtoDisable(ctx, "shadowtls_ss2022"); err != nil {
		t.Fatalf("ProtoDisable: %v", err)
	}
}

// 证书管理中心、同步与 Telegram 告警测试

func TestCertLifecycleSyncAndTelegramAlerts(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	// 准备远端 HTTP 证书服务器（模拟同一域名续期）。
	srcDir := t.TempDir()
	_, _, cert1PEM, key1PEM := makeECDSACertFiles(t, srcDir, "sync-c1", "sync.example.com", 10, env.fixedNow)
	_, _, cert2PEM, key2PEM := makeECDSACertFiles(t, srcDir, "sync-c2", "sync.example.com", 90, env.fixedNow)

	var (
		mu       sync.Mutex
		serveNew bool
		serve500 bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		isNew := serveNew
		is500 := serve500
		mu.Unlock()
		if is500 {
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/fullchain.pem" {
			if isNew {
				w.Header().Set("ETag", `"v2"`)
				_, _ = w.Write(cert2PEM)
			} else {
				w.Header().Set("ETag", `"v1"`)
				_, _ = w.Write(cert1PEM)
			}
			return
		}
		if r.URL.Path == "/privkey.pem" {
			if isNew {
				_, _ = w.Write(key2PEM)
			} else {
				_, _ = w.Write(key1PEM)
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// 启用 Telegram。
	if _, err := env.svc.SubTelegramSet(ctx, state.TelegramConfig{BotToken: "123456:TESTTOKEN", ChatID: "999"}); err != nil {
		t.Fatalf("SubTelegramSet: %v", err)
	}

	// 导入远端证书并绑定到 anytls。
	if _, err := env.svc.CertImportRemote(ctx, cert.ImportRemoteOptions{
		Tag:        "remote-main",
		SourceType: "http",
		Remote: state.ManagedCertRemote{
			CertKey:       srv.URL + "/fullchain.pem",
			KeyKey:        srv.URL + "/privkey.pem",
			AllowInsecure: true,
		},
	}); err != nil {
		t.Fatalf("CertImportRemote: %v", err)
	}
	if _, err := env.svc.CertBind(ctx, "anytls", "remote-main"); err != nil {
		t.Fatalf("CertBind: %v", err)
	}

	// 禁止 Hy2 绑定 Ed25519。
	edCert, edKey := makeEd25519CertFiles(t, srcDir, env.fixedNow)
	if _, err := env.svc.CertImportLocal(ctx, cert.ImportLocalOptions{
		Tag:      "ed-cert",
		CertPath: edCert,
		KeyPath:  edKey,
		Mode:     "copy",
	}); err != nil {
		t.Fatalf("CertImportLocal ed25519: %v", err)
	}
	if _, err := env.svc.CertBind(ctx, "hysteria2", "ed-cert"); err == nil {
		t.Fatalf("expected hysteria2 binding Ed25519 to be rejected")
	}

	// 远端更新证书：同步应重载并发送更新通知。
	mu.Lock()
	serveNew = true
	mu.Unlock()
	syncRep, err := env.svc.CertSync(ctx, "remote-main", cert.SyncOptions{})
	if err != nil {
		t.Fatalf("CertSync updated: %v", err)
	}
	if !syncRep.Reloaded || syncRep.AlertsSent == 0 {
		t.Fatalf("expected reloaded and alert sent, got %+v", syncRep)
	}

	// 远端故障：同步应保留旧证、写入 last_error 并发送失败告警。
	mu.Lock()
	serve500 = true
	mu.Unlock()
	failRep, err := env.svc.CertSync(ctx, "remote-main", cert.SyncOptions{Force: true})
	if err != nil {
		t.Fatalf("CertSync partial error should still persist and return report: %v", err)
	}
	if len(failRep.Results) != 1 || failRep.Results[0].ErrorMessage == "" {
		t.Fatalf("expected recorded sync error, got %+v", failRep)
	}
	stAfter, _ := env.store.Load()
	if stAfter.Certificates.Managed[0].LastError == "" {
		t.Fatalf("expected last_error persisted in state.json")
	}
	if len(env.tg.messages) < 2 {
		t.Fatalf("expected Telegram sync+failure alerts, got %v", env.tg.messages)
	}

	// Provider CRUD 与 Schedule。
	if _, err := env.svc.CertProviderAdd(ctx, state.CertProvider{
		Tag:       "acme-1",
		Type:      "acme",
		Domains:   []string{"a.example.com"},
		KeyType:   "ecdsa-p256",
		Challenge: "http01",
	}); err != nil {
		t.Fatalf("CertProviderAdd: %v", err)
	}
	providers, err := env.svc.CertProviderList(ctx)
	if err != nil || len(providers) != 1 {
		t.Fatalf("CertProviderList: %v len=%d", err, len(providers))
	}
	if _, err := env.svc.CertScheduleSet(ctx, "12h", 14); err != nil {
		t.Fatalf("CertScheduleSet: %v", err)
	}
	if _, ok := env.schedMgr.entries[sys.CertSyncScheduleName]; !ok {
		t.Fatalf("expected cert-sync schedule registered")
	}
	if _, err := env.svc.CertScheduleDisable(ctx); err != nil {
		t.Fatalf("CertScheduleDisable: %v", err)
	}
	if _, err := env.svc.CertProviderDel(ctx, "acme-1", false); err != nil {
		t.Fatalf("CertProviderDel: %v", err)
	}
	// 被启用协议绑定的证书在非 force 下应拒绝删除。
	if _, err := env.svc.CertRemove(ctx, "remote-main", false); err == nil {
		t.Fatalf("expected removing in-use cert to fail")
	}
}

// 分流、规则集同步、WARP、外部出口与隧道测试

func TestRoutingWARPOutboundsAndTunnel(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	// Cloudflared 固定隧道
	tok := "cf-token-123"
	dom := "cf.example.com"
	if _, err := env.svc.TunnelCloudflaredSet(ctx, CloudflaredSetOptions{Token: &tok, Domain: &dom}); err != nil {
		t.Fatalf("TunnelCloudflaredSet: %v", err)
	}
	if _, err := env.svc.TunnelCloudflaredEnable(ctx); err != nil {
		t.Fatalf("TunnelCloudflaredEnable: %v", err)
	}
	if _, err := env.svc.TunnelCloudflaredDisable(ctx); err != nil {
		t.Fatalf("TunnelCloudflaredDisable: %v", err)
	}

	// 客户端分流预设与独立开关
	if len(env.svc.RoutePresetList()) != 3 {
		t.Fatalf("expected 3 route presets")
	}
	blockAds := true
	if _, err := env.svc.RoutePresetSet(ctx, RoutePresetSetOptions{Preset: "full", BlockAds: &blockAds}); err != nil {
		t.Fatalf("RoutePresetSet: %v", err)
	}

	// WARP 导入 & 启停
	priv, _, err := routing.GenerateWARPKeyPair()
	if err != nil {
		t.Fatalf("GenerateWARPKeyPair: %v", err)
	}
	warpRes, err := env.svc.RouteWARPImport(ctx, WARPImportOptions{
		PrivateKey: priv,
		LocalV4:    "172.16.0.2/32",
		LocalV6:    "2606:4700:110::2/128",
		Endpoint:   routing.DefaultWARPEndpoint,
		Reserved:   [3]int{1, 2, 3},
	})
	if err != nil || !warpRes.Enabled {
		t.Fatalf("RouteWARPImport: res=%+v err=%v", warpRes, err)
	}

	// 外部出口
	if _, err := env.svc.RouteOutboundAdd(ctx, state.ExternalOutbound{
		Tag:        "ext-socks",
		Type:       "socks",
		Server:     "198.51.100.5",
		ServerPort: 1080,
	}); err != nil {
		t.Fatalf("RouteOutboundAdd: %v", err)
	}
	obs, err := env.svc.RouteOutboundList(ctx)
	if err != nil || len(obs) != 1 {
		t.Fatalf("RouteOutboundList: %v %v", obs, err)
	}

	// 服务端规则与自定义规则增删移动
	if _, err := env.svc.RouteServerRuleAdd(ctx, state.ServerRule{
		ID:       "s1",
		Name:     "openai-warp",
		Outbound: "warp",
		RuleSets: []string{"ai"},
		Enabled:  true,
	}); err != nil {
		t.Fatalf("RouteServerRuleAdd s1: %v", err)
	}
	if _, err := env.svc.RouteServerRuleAdd(ctx, state.ServerRule{
		ID:       "s2",
		Name:     "ext-rule",
		Outbound: "ext-socks",
		Domains:  []string{"example.org"},
		Enabled:  true,
	}); err != nil {
		t.Fatalf("RouteServerRuleAdd s2: %v", err)
	}
	if _, err := env.svc.RouteServerRuleMove(ctx, "s2", 0); err != nil {
		t.Fatalf("RouteServerRuleMove: %v", err)
	}
	if _, err := env.svc.RouteCustomRuleAdd(ctx, state.CustomRule{
		ID:       "c1",
		Name:     "custom-block",
		Scope:    "both",
		Outbound: "reject",
		Domains:  []string{"ads.example"},
		Enabled:  true,
	}); err != nil {
		t.Fatalf("RouteCustomRuleAdd: %v", err)
	}
	if _, err := env.svc.RouteIPStrategySet(ctx, "prefer_ipv6"); err != nil {
		t.Fatalf("RouteIPStrategySet: %v", err)
	}

	// 规则集同步（注入替身；因服务端规则引用 ai，Updated>0 时应触发 Apply）。
	env.svc.deps.SyncRulesets = func(_ context.Context, _ *state.State, _ routing.SyncOptions) (*routing.SyncReport, error) {
		return &routing.SyncReport{CacheDir: env.cacheDir, Total: 2, Updated: 1, NotModified: 1}, nil
	}
	rsSync, err := env.svc.RouteRulesetSync(ctx, routing.SyncOptions{})
	if err != nil || !rsSync.Applied {
		t.Fatalf("expected ruleset sync to trigger Apply, res=%+v err=%v", rsSync, err)
	}
	if _, err := env.svc.RouteRulesetScheduleSet(ctx, "1d"); err != nil {
		t.Fatalf("RouteRulesetScheduleSet: %v", err)
	}
	if _, err := env.svc.RouteRulesetList(ctx); err != nil {
		t.Fatalf("RouteRulesetList: %v", err)
	}
	if _, err := env.svc.RouteRulesetScheduleDisable(ctx); err != nil {
		t.Fatalf("RouteRulesetScheduleDisable: %v", err)
	}
	if _, err := env.svc.RouteServerRuleDel(ctx, "s2"); err != nil {
		t.Fatalf("RouteServerRuleDel: %v", err)
	}
	if _, err := env.svc.RouteOutboundDel(ctx, "ext-socks"); err != nil {
		t.Fatalf("RouteOutboundDel: %v", err)
	}
}

// 内核控制、订阅服务与推送测试

func TestCoreAndSubscriptionPush(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	if _, err := env.svc.CoreUpgrade(ctx, core.InstallOptions{Version: "1.14.12"}); err != nil {
		t.Fatalf("CoreUpgrade: %v", err)
	}
	if _, err := env.svc.CoreReload(ctx); err != nil {
		t.Fatalf("CoreReload: %v", err)
	}
	if len(env.api.reloaded) != 1 {
		t.Fatalf("expected Control API reload invoked first")
	}
	dashOn := true
	if _, err := env.svc.CoreAPIEnable(ctx, CoreAPIEnableOptions{Listen: "127.0.0.1:9091", DashboardEnabled: &dashOn}); err != nil {
		t.Fatalf("CoreAPIEnable: %v", err)
	}
	info, err := env.svc.CoreDashboardInfo(ctx)
	if err != nil || !info.DashboardEnabled || !strings.Contains(info.UIURL, "9091") {
		t.Fatalf("CoreDashboardInfo: %+v err=%v", info, err)
	}
	if logs, err := env.svc.CoreLogs(ctx, 20); err != nil || logs == "" {
		t.Fatalf("CoreLogs: %q err=%v", logs, err)
	}

	// SubServer 管理
	if _, err := env.svc.SubServerEnable(ctx); err != nil {
		t.Fatalf("SubServerEnable: %v", err)
	}
	rot, err := env.svc.SubServerRotateToken(ctx)
	if err != nil || len(rot.Config.Token) != 64 {
		t.Fatalf("SubServerRotateToken: %+v err=%v", rot, err)
	}
	if _, err := env.svc.SubServerSetPort(ctx, 45678); err != nil {
		t.Fatalf("SubServerSetPort: %v", err)
	}
	if _, err := env.svc.SubServerSetTLS(ctx, "behind_proxy", "", "https://sub.example.com"); err != nil {
		t.Fatalf("SubServerSetTLS: %v", err)
	}

	// GitLab & Telegram 推送钩子
	env.subRen.bundle = &SubscriptionBundle{
		BaseURL:     "https://sub.example.com",
		URIsText:    "vless://example",
		URIsBase64:  "dmxlc3M6Ly9leGFtcGxl",
		SingBoxJSON: []byte(`{"outbounds":[]}`),
		MihomoYAML:  []byte("proxies: []\n"),
	}
	glCfg, err := env.svc.SubGitLabSet(ctx, state.GitLabConfig{ProjectID: "123", Token: "glpat-secret"})
	if err != nil || glCfg.Token != state.RedactedValue {
		t.Fatalf("SubGitLabSet: %+v err=%v", glCfg, err)
	}
	glRes, err := env.svc.SubGitLabPush(ctx, GitLabPushOptions{CommitMessage: "update sub"})
	if err != nil || glRes.Result == nil || glRes.Result.CommitID != "abc123" || len(env.gitlab.files) != 3 {
		t.Fatalf("SubGitLabPush: %+v files=%d err=%v", glRes, len(env.gitlab.files), err)
	}

	tgCfg, err := env.svc.SubTelegramSet(ctx, state.TelegramConfig{BotToken: "123:tok", ChatID: "1"})
	if err != nil || tgCfg.BotToken != state.RedactedValue {
		t.Fatalf("SubTelegramSet: %+v err=%v", tgCfg, err)
	}
	tgRes, err := env.svc.SubTelegramPush(ctx, "")
	if err != nil || !tgRes.SentMessage || tgRes.DocumentsSent != 2 {
		t.Fatalf("SubTelegramPush: %+v err=%v", tgRes, err)
	}
}

// Uninstall 测试（保留 vs Purge）

func TestUninstallPreserveAndPurge(t *testing.T) {
	t.Run("preserve state and certs by default", func(t *testing.T) {
		env := newTestEnv(t, true)
		_ = os.MkdirAll(env.cacheDir, 0o755)
		_ = os.WriteFile(filepath.Join(env.cacheDir, "ai.srs"), []byte("srs"), 0o644)
		_ = os.WriteFile(env.configPath+".bak", []byte("{}"), 0o640)
		_ = os.WriteFile(env.configPath+".tmp", []byte("{}"), 0o640)

		res, err := env.svc.Uninstall(context.Background(), UninstallOptions{Purge: false})
		if err != nil {
			t.Fatalf("Uninstall preserve failed: %v", err)
		}
		if !res.FirewallCleaned || len(res.ServicesRemoved) != 2 || len(res.SchedulesRemoved) != 2 {
			t.Fatalf("unexpected UninstallResult: %+v", res)
		}
		if _, err := os.Stat(env.configPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected config.json deleted")
		}
		if _, err := os.Stat(env.statePath); err != nil {
			t.Fatalf("expected state.json preserved: %v", err)
		}
		if _, err := os.Stat(env.certDir); err != nil {
			t.Fatalf("expected certDir preserved: %v", err)
		}
		if _, err := os.Stat(env.cacheDir); err != nil {
			t.Fatalf("expected cacheDir preserved: %v", err)
		}
	})

	t.Run("purge deletes managed state lock certs rulesets and dashboard", func(t *testing.T) {
		root := t.TempDir()
		statePath := filepath.Join(root, "etc/sing-box-aio/state.json")
		configPath := filepath.Join(root, "etc/sing-box/config.json")
		certDir := filepath.Join(root, "etc/sing-box-aio/certs")
		cacheDir := filepath.Join(root, "var/lib/sing-box-aio/rulesets")
		dashboardDir := filepath.Join(root, "var/lib/sing-box-aio/dashboard")
		cacheDB := filepath.Join(root, "var/lib/sing-box-aio/cache.db")

		for _, dir := range []string{filepath.Dir(statePath), filepath.Dir(configPath), certDir, cacheDir, dashboardDir} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.WriteFile(configPath, []byte("{}"), 0o640)
		_ = os.WriteFile(filepath.Join(cacheDir, "ai.srs"), []byte("srs"), 0o644)
		_ = os.WriteFile(filepath.Join(dashboardDir, "index.html"), []byte("<html></html>"), 0o644)
		_ = os.WriteFile(cacheDB, []byte("db"), 0o644)
		_ = os.WriteFile(statePath+".bak", []byte("{}"), 0o600)
		_ = os.WriteFile(statePath+".tmp", []byte("{}"), 0o600)

		store := state.NewStore(statePath)
		st, err := state.DefaultState()
		if err != nil {
			t.Fatal(err)
		}
		st.Core.ConfigPath = configPath
		st.Routing.Ruleset.CacheDir = cacheDir
		st.Certificates.SelfSigned.CertPath = filepath.Join(certDir, "self.pem")
		st.Certificates.SelfSigned.KeyPath = filepath.Join(certDir, "self.key")
		_ = os.WriteFile(st.Certificates.SelfSigned.CertPath, []byte("c"), 0o644)
		_ = os.WriteFile(st.Certificates.SelfSigned.KeyPath, []byte("k"), 0o600)
		if err := store.Save(st); err != nil {
			t.Fatal(err)
		}

		svc := NewService(Deps{
			Store:           store,
			SysRootDir:      root,
			ServiceManager:  newFakeServiceManager(),
			ScheduleManager: newFakeScheduleManager(),
			Firewall:        newFakeFirewall(),
			CertDir:         certDir,
		})

		res, err := svc.Uninstall(context.Background(), UninstallOptions{Purge: true})
		if err != nil {
			t.Fatalf("Uninstall purge failed: %v", err)
		}
		if !res.Purge {
			t.Fatalf("expected Purge=true")
		}
		for _, path := range []string{
			configPath,
			statePath,
			statePath + ".lock",
			statePath + ".bak",
			statePath + ".tmp",
			cacheDB,
			certDir,
			cacheDir,
			dashboardDir,
			filepath.Dir(statePath),
			filepath.Dir(cacheDB),
			filepath.Dir(configPath),
		} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %s removed on purge, err=%v", path, err)
			}
		}
	})

	t.Run("purge preserves external CacheDir outside managed roots", func(t *testing.T) {
		root := t.TempDir()
		extCacheDir := filepath.Join(t.TempDir(), "shared-rules")
		if err := os.MkdirAll(extCacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(extCacheDir, "keep.srs")
		_ = os.WriteFile(sentinel, []byte("keep"), 0o644)

		statePath := filepath.Join(root, "etc/sing-box-aio/state.json")
		configPath := filepath.Join(root, "etc/sing-box/config.json")
		certDir := filepath.Join(root, "etc/sing-box-aio/certs")
		dashboardDir := filepath.Join(root, "var/lib/sing-box-aio/dashboard")
		_ = os.MkdirAll(filepath.Dir(configPath), 0o755)
		_ = os.MkdirAll(certDir, 0o755)
		_ = os.MkdirAll(dashboardDir, 0o755)

		store := state.NewStore(statePath)
		st, err := state.DefaultState()
		if err != nil {
			t.Fatal(err)
		}
		st.Core.ConfigPath = configPath
		st.Routing.Ruleset.CacheDir = extCacheDir
		if err := store.Save(st); err != nil {
			t.Fatal(err)
		}

		svc := NewService(Deps{
			Store:      store,
			SysRootDir: root,
			Firewall:   newFakeFirewall(),
			CertDir:    certDir,
		})
		res, err := svc.Uninstall(context.Background(), UninstallOptions{Purge: true})
		if err != nil {
			t.Fatalf("Uninstall purge failed: %v", err)
		}
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatalf("external CacheDir file must NOT be deleted: %v", err)
		}
		if !slices.Contains(res.Preserved, extCacheDir) {
			t.Fatalf("expected external CacheDir in Preserved, got %v", res.Preserved)
		}
		if _, err := os.Stat(dashboardDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected managed dashboardDir removed, err=%v", err)
		}
	})

	t.Run("purge guards external cert, keeps non-empty parent dir, preserves bbr sysctl, and uses FirewallCleanup", func(t *testing.T) {
		root := t.TempDir()
		extDir := t.TempDir()
		extCert := filepath.Join(extDir, "fullchain.pem")
		extKey := filepath.Join(extDir, "privkey.pem")
		_ = os.WriteFile(extCert, []byte("ext-cert"), 0o644)
		_ = os.WriteFile(extKey, []byte("ext-key"), 0o600)

		statePath := filepath.Join(root, "etc/sing-box-aio/state.json")
		configPath := filepath.Join(root, "etc/sing-box/config.json")
		certDir := filepath.Join(root, "etc/sing-box-aio/certs")
		cacheDir := filepath.Join(root, "var/lib/sing-box-aio/rulesets")
		cacheDB := filepath.Join(root, "var/lib/sing-box-aio/cache.db")
		bbrPath := filepath.Join(root, "etc/sysctl.d/99-sing-box-aio-bbr.conf")
		extraUserFile := filepath.Join(root, "etc/sing-box/user-notes.txt")

		for _, dir := range []string{filepath.Dir(statePath), filepath.Dir(configPath), certDir, cacheDir, filepath.Dir(bbrPath)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.WriteFile(configPath, []byte("{}"), 0o640)
		_ = os.WriteFile(cacheDB, []byte("db"), 0o644)
		_ = os.WriteFile(bbrPath, []byte("net.ipv4.tcp_congestion_control = bbr\n"), 0o644)
		_ = os.WriteFile(extraUserFile, []byte("keep me"), 0o644)

		store := state.NewStore(statePath)
		st, err := state.DefaultState()
		if err != nil {
			t.Fatal(err)
		}
		st.Core.ConfigPath = configPath
		st.Routing.Ruleset.CacheDir = cacheDir
		st.Certificates.SelfSigned.CertPath = extCert
		st.Certificates.SelfSigned.KeyPath = extKey
		if err := store.Save(st); err != nil {
			t.Fatal(err)
		}

		fw := newFakeFirewall()
		multiCleanupCalls := 0
		svc := NewService(Deps{
			Store:      store,
			SysRootDir: root,
			Firewall:   fw,
			FirewallCleanup: func(_ context.Context) error {
				multiCleanupCalls++
				return nil
			},
			CertDir: certDir,
		})

		res, err := svc.Uninstall(context.Background(), UninstallOptions{Purge: true})
		if err != nil {
			t.Fatalf("Uninstall purge failed: %v", err)
		}
		if multiCleanupCalls != 1 || fw.cleaned != 0 {
			t.Fatalf("expected FirewallCleanup called once instead of single backend, multi=%d single=%d", multiCleanupCalls, fw.cleaned)
		}
		if _, err := os.Stat(extCert); err != nil {
			t.Fatalf("external cert must NOT be deleted: %v", err)
		}
		if _, err := os.Stat(extKey); err != nil {
			t.Fatalf("external key must NOT be deleted: %v", err)
		}
		if _, err := os.Stat(bbrPath); err != nil {
			t.Fatalf("BBR sysctl conf must NOT be deleted: %v", err)
		}
		if _, err := os.Stat(extraUserFile); err != nil {
			t.Fatalf("user file in non-empty /etc/sing-box must NOT be deleted: %v", err)
		}
		if _, err := os.Stat(filepath.Dir(statePath)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected empty parent dir %s removed", filepath.Dir(statePath))
		}
		if _, err := os.Stat(filepath.Dir(cacheDB)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected empty parent dir %s removed", filepath.Dir(cacheDB))
		}
		for _, wantPreserved := range []string{extCert, extKey, bbrPath} {
			if !slices.Contains(res.Preserved, wantPreserved) {
				t.Fatalf("Preserved = %v, want to contain %q", res.Preserved, wantPreserved)
			}
		}
	})
}

func TestSyncFirewallDoesNotTouchServiceManager(t *testing.T) {
	env := newTestEnv(t, true)
	res, err := env.svc.SyncFirewall(context.Background())
	if err != nil {
		t.Fatalf("SyncFirewall failed: %v", err)
	}
	if !res.Synced || res.Backend != string(sys.FirewallNFTables) || res.AllowCount == 0 {
		t.Fatalf("unexpected FirewallSyncResult: %+v", res)
	}
	if len(env.fw.plans) != 1 {
		t.Fatalf("expected 1 firewall Apply call, got %d", len(env.fw.plans))
	}
	if len(env.svcMgr.actions) != 0 {
		t.Fatalf("SyncFirewall must NOT invoke ServiceManager, got actions=%v", env.svcMgr.actions)
	}

	// nil firewall gracefully skips
	envNoFW := newTestEnv(t, true)
	envNoFW.svc = NewService(Deps{Store: envNoFW.store, ServiceManager: envNoFW.svcMgr})
	resNoFW, err := envNoFW.svc.SyncFirewall(context.Background())
	if err != nil || resNoFW.Synced {
		t.Fatalf("expected skipped result with nil firewall, got res=%+v err=%v", resNoFW, err)
	}
}
