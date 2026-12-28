package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/notify"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// 测试用离线替身依赖与 Service 装配

type cliFakeCore struct {
	mu      sync.Mutex
	version core.SemVer
	checked []string
}

func (f *cliFakeCore) Version(_ context.Context) (core.SemVer, error) {
	return f.version, nil
}
func (f *cliFakeCore) Check(_ context.Context, configPath string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, configPath)
	return nil
}
func (f *cliFakeCore) Install(_ context.Context, opts core.InstallOptions) (*core.InstallResult, error) {
	ver := opts.Version
	if ver == "" {
		ver = "1.14.11"
	}
	return &core.InstallResult{Version: ver, TagName: "v" + ver, BinaryPath: "/usr/local/bin/sing-box"}, nil
}

type cliFakeSvcMgr struct {
	mu       sync.Mutex
	statuses map[string]sys.ServiceStatus
	removed  []string
	actions  []string
}

func newCLIFakeSvcMgr() *cliFakeSvcMgr {
	return &cliFakeSvcMgr{
		statuses: map[string]sys.ServiceStatus{
			sys.SingBoxServiceName:   {Name: sys.SingBoxServiceName, Active: true, Enabled: true, State: "active"},
			sys.SubServerServiceName: {Name: sys.SubServerServiceName, Active: true, Enabled: true, State: "active"},
		},
	}
}
func (m *cliFakeSvcMgr) Backend() sys.InitSystem                            { return sys.InitSystemd }
func (m *cliFakeSvcMgr) Install(_ context.Context, _ sys.ServiceSpec) error { return nil }
func (m *cliFakeSvcMgr) Start(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "start:"+name)
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: true, Enabled: true, State: "active"}
	return nil
}
func (m *cliFakeSvcMgr) Stop(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "stop:"+name)
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: false, Enabled: true, State: "inactive"}
	return nil
}
func (m *cliFakeSvcMgr) Restart(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "restart:"+name)
	m.statuses[name] = sys.ServiceStatus{Name: name, Active: true, Enabled: true, State: "active"}
	return nil
}
func (m *cliFakeSvcMgr) Reload(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions = append(m.actions, "reload:"+name)
	return nil
}
func (m *cliFakeSvcMgr) Status(_ context.Context, name string) (sys.ServiceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, ok := m.statuses[name]; ok {
		return st, nil
	}
	return sys.ServiceStatus{Name: name, State: "inactive"}, nil
}
func (m *cliFakeSvcMgr) Remove(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.removed = append(m.removed, name)
	delete(m.statuses, name)
	return nil
}
func (m *cliFakeSvcMgr) Logs(_ context.Context, name string, lines int) (string, error) {
	return fmt.Sprintf("fake logs for %s (lines=%d)\n", name, lines), nil
}
func (m *cliFakeSvcMgr) StreamLogs(_ context.Context, name string, lines int, stdout, _ io.Writer) error {
	_, err := fmt.Fprintf(stdout, "stream logs for %s (lines=%d)\n", name, lines)
	return err
}

type cliFakeSchedMgr struct {
	mu       sync.Mutex
	enabled  map[string]time.Duration
	disabled []string
}

func (m *cliFakeSchedMgr) Backend() sys.InitSystem { return sys.InitSystemd }
func (m *cliFakeSchedMgr) SetSchedule(_ context.Context, name string, interval time.Duration, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.enabled == nil {
		m.enabled = map[string]time.Duration{}
	}
	m.enabled[name] = interval
	return nil
}
func (m *cliFakeSchedMgr) DisableSchedule(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.disabled = append(m.disabled, name)
	return nil
}

type cliFakeFirewall struct {
	cleaned bool
	applied int
}

func (f *cliFakeFirewall) Backend() sys.FirewallBackend                      { return sys.FirewallNFTables }
func (f *cliFakeFirewall) Apply(_ context.Context, _ sys.FirewallPlan) error { f.applied++; return nil }
func (f *cliFakeFirewall) Cleanup(_ context.Context) error                   { f.cleaned = true; return nil }

type cliFakeGitLab struct{}

func (cliFakeGitLab) PushFiles(_ context.Context, files []notify.GitLabFile, _ string) (*notify.GitLabPushResult, error) {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	return &notify.GitLabPushResult{Branch: "main", CommitID: "deadbeef", ShortID: "deadbeef", Updated: paths}, nil
}

type cliFakeTelegram struct {
	msgs int
	docs int
}

func (t *cliFakeTelegram) SendMessage(_ context.Context, _, _ string) error {
	t.msgs++
	return nil
}
func (t *cliFakeTelegram) SendDocument(_ context.Context, _ string, _ []byte, _ string) error {
	t.docs++
	return nil
}

type cliTestEnv struct {
	dir       string
	statePath string
	cfgPath   string
	certDir   string
	cacheDir  string
	coreMgr   *cliFakeCore
	svcMgr    *cliFakeSvcMgr
	schedMgr  *cliFakeSchedMgr
	fw        *cliFakeFirewall
	tg        *cliFakeTelegram
	svc       *service.Service
}

func newCLITestEnv(t *testing.T, seed bool) *cliTestEnv {
	t.Helper()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cfgPath := filepath.Join(dir, "config.json")
	certDir := filepath.Join(dir, "certs")
	cacheDir := filepath.Join(dir, "rulesets")
	if err := os.MkdirAll(certDir, 0o700); err != nil {
		t.Fatalf("mkdir certDir: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatalf("mkdir cacheDir: %v", err)
	}

	certMgr := cert.NewManager()
	certMgr.ManagedDir = certDir

	svcMgr := newCLIFakeSvcMgr()
	schedMgr := &cliFakeSchedMgr{}
	fw := &cliFakeFirewall{}
	tg := &cliFakeTelegram{}

	if seed {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Core.ConfigPath = cfgPath
		st.Server.IPv4 = "203.0.113.10"
		st.Server.HostnameTag = "test-vps"
		st.Routing.Ruleset.CacheDir = cacheDir
		ss, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
			SNI:       "www.bing.com",
			ValidDays: 365,
			CertPath:  filepath.Join(certDir, "self.pem"),
			KeyPath:   filepath.Join(certDir, "self.key"),
		})
		if err != nil {
			t.Fatalf("GenerateSelfSigned: %v", err)
		}
		st.Certificates.SelfSigned.CertPath = ss.CertPath
		st.Certificates.SelfSigned.KeyPath = ss.KeyPath
		st.Certificates.SelfSigned.SHA256 = ss.SHA256
		if err := state.NewStore(statePath).Save(st); err != nil {
			t.Fatalf("save state: %v", err)
		}
	}

	coreMgr := &cliFakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 11}}
	svc := service.NewService(service.Deps{
		Store:           state.NewStore(statePath),
		Core:            coreMgr,
		Cert:            certMgr,
		ServiceManager:  svcMgr,
		ScheduleManager: schedMgr,
		Firewall:        fw,
		SubRenderer:     service.DefaultSubscriptionRenderer{},
		GitLabClient:    func(_ state.GitLabConfig) (service.GitLabPusher, error) { return cliFakeGitLab{}, nil },
		TelegramClient:  func(_ state.TelegramConfig) (service.TelegramSender, error) { return tg, nil },
		PortAvailable:   func(_ string, _ int) bool { return true },
		HostProber: func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{Arch: "amd64", PublicIPv4: "203.0.113.10", PreferOutputIP: "v4", KTLSSupported: true}, nil
		},
		SyncRulesets: func(_ context.Context, _ *state.State, _ routing.SyncOptions) (*routing.SyncReport, error) {
			return &routing.SyncReport{CacheDir: cacheDir, Total: 2, Updated: 1, NotModified: 1}, nil
		},
		RegisterWARP: func(_ context.Context, _ routing.WARPRegisterOptions) (state.WARPConfig, error) {
			priv, _, err := routing.GenerateWARPKeyPair()
			if err != nil {
				return state.WARPConfig{}, err
			}
			return state.WARPConfig{
				Enabled:    true,
				PrivateKey: priv,
				LocalV4:    "172.16.0.2/32",
				LocalV6:    "2606:4700:110::2/128",
				Endpoint:   routing.DefaultWARPEndpoint,
			}, nil
		},
		CertDir:        certDir,
		SelfBinaryPath: "/usr/local/bin/sing-box-aio",
	})

	return &cliTestEnv{
		dir:       dir,
		statePath: statePath,
		cfgPath:   cfgPath,
		certDir:   certDir,
		cacheDir:  cacheDir,
		coreMgr:   coreMgr,
		svcMgr:    svcMgr,
		schedMgr:  schedMgr,
		fw:        fw,
		tg:        tg,
		svc:       svc,
	}
}

func (e *cliTestEnv) exec(args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	opts := &Options{
		BuildInfo:      app.BuildInfo{Version: "1.0.0-test", Commit: "abc", BuildDate: "2026-12-25", GoVersion: "go1.26"},
		StatePath:      e.statePath,
		IsTTY:          func() bool { return false },
		ServiceFactory: func(_ string) *service.Service { return e.svc },
	}
	code := Execute(context.Background(), opts, args, &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func mustOK(t *testing.T, code int, out, errOut string, args ...string) {
	t.Helper()
	if code != app.ExitOK {
		t.Fatalf("cmd %v failed: code=%d stdout=%s stderr=%s", args, code, out, errOut)
	}
}

func TestRootHelpListsAllCommands(t *testing.T) {
	env := newCLITestEnv(t, false)
	code, out, errOut := env.exec("--help")
	mustOK(t, code, out, errOut, "--help")
	expected := []string{
		"init", "status", "proto", "port", "cert", "tunnel", "route",
		"sub", "sub-server", "core", "state", "uninstall", "version", "completion",
	}
	for _, cmd := range expected {
		if !strings.Contains(out, cmd) {
			t.Fatalf("help output missing top-level command %q:\n%s", cmd, out)
		}
	}
}

func TestInitAndStatus(t *testing.T) {
	env := newCLITestEnv(t, false)
	code, out, errOut := env.exec(
		"init", "--skip-core-install", "--config", env.cfgPath, "--sni", "init.example.com",
		"--hostname-tag", "hk-01", "--sub-port", "40080", "--enable-ktls=true", "--json",
	)
	mustOK(t, code, out, errOut, "init")
	envJSON := decodeEnvelope(t, []byte(out))
	if !envJSON.OK {
		t.Fatalf("init json not ok: %+v", envJSON)
	}

	code, out, errOut = env.exec("status")
	mustOK(t, code, out, errOut, "status")
	if !strings.Contains(out, "vless_reality") || !strings.Contains(out, "nftables") {
		t.Fatalf("unexpected status text:\n%s", out)
	}

	code, out, errOut = env.exec("status", "--json")
	mustOK(t, code, out, errOut, "status --json")
	if !decodeEnvelope(t, []byte(out)).OK {
		t.Fatalf("status json not ok: %s", out)
	}
}

func TestProtoAndPortCommands(t *testing.T) {
	env := newCLITestEnv(t, true)

	code, out, errOut := env.exec("proto", "list")
	mustOK(t, code, out, errOut, "proto list")
	if !strings.Contains(out, "hysteria2") || !strings.Contains(out, "shadowtls_ss2022") {
		t.Fatalf("proto list missing expected entries:\n%s", out)
	}

	code, out, errOut = env.exec("proto", "enable", "tuic_v5", "--json")
	mustOK(t, code, out, errOut, "proto enable tuic_v5")
	code, out, errOut = env.exec("proto", "disable", "tuic_v5")
	mustOK(t, code, out, errOut, "proto disable tuic_v5")

	// 覆盖 8 协议可调参数 flags
	code, out, errOut = env.exec("proto", "set", "hysteria2",
		"--port", "18445", "--password", "pw1", "--obfs-type", "gecko", "--obfs-password", "opw",
		"--bbr-profile", "standard", "--hop-interval-max", "60s", "--cert-ref", "self_signed", "--json")
	mustOK(t, code, out, errOut, "proto set hysteria2")

	code, out, errOut = env.exec("proto", "set", "naive",
		"--username", "bob", "--password", "npw", "--quic=true", "--port", "18446")
	mustOK(t, code, out, errOut, "proto set naive")

	code, out, errOut = env.exec("proto", "set", "shadowtls_ss2022",
		"--sni", "www.microsoft.com", "--stls-password", "stls1", "--ss-method", "2022-blake3-aes-128-gcm", "--ss-password", "ss1")
	mustOK(t, code, out, errOut, "proto set shadowtls_ss2022")

	code, out, errOut = env.exec("proto", "set", "vmess_ws",
		"--uuid", "55555555-5555-4555-8555-555555555555", "--path", "/ws2", "--tls=true",
		"--cdn-host", "cdn.test", "--cdn-addresses", "1.1.1.1")
	mustOK(t, code, out, errOut, "proto set vmess_ws")

	code, out, errOut = env.exec("proto", "set", "vless_httpupgrade_ech", "--ech-enabled=true", "--path", "/hu2")
	mustOK(t, code, out, errOut, "proto set vless_httpupgrade_ech")

	code, out, errOut = env.exec("proto", "reset-uuid", "--proto", "vless_reality", "--json")
	mustOK(t, code, out, errOut, "proto reset-uuid --proto")
	code, out, errOut = env.exec("proto", "reset-uuid", "--json")
	mustOK(t, code, out, errOut, "proto reset-uuid all")

	// 未知协议返回 ExitNotFound
	code, out, _ = env.exec("proto", "enable", "no_such_proto", "--json")
	if code != app.ExitNotFound {
		t.Fatalf("expected ExitNotFound, got %d (%s)", code, out)
	}

	// 端口设置与 UDP 跳跃/复用管理
	code, out, errOut = env.exec("port", "set", "anytls", "28445")
	mustOK(t, code, out, errOut, "port set")
	code, out, _ = env.exec("port", "set", "anytls", "notaport")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for bad port, got %d", code)
	}
	code, out, errOut = env.exec("port", "hop", "add", "hysteria2", "20000:20010")
	mustOK(t, code, out, errOut, "port hop add")
	code, out, errOut = env.exec("port", "hop", "list", "hysteria2")
	mustOK(t, code, out, errOut, "port hop list")
	if !strings.Contains(out, "20000-20010") {
		t.Fatalf("expected hop range in output: %s", out)
	}
	code, out, errOut = env.exec("port", "hop", "del", "hysteria2", "20000:20010")
	mustOK(t, code, out, errOut, "port hop del")
}

func TestCertCommands(t *testing.T) {
	env := newCLITestEnv(t, true)

	code, out, errOut := env.exec("cert", "list")
	mustOK(t, code, out, errOut, "cert list")
	if !strings.Contains(out, "self_signed") {
		t.Fatalf("cert list missing self_signed:\n%s", out)
	}

	code, out, errOut = env.exec("cert", "inspect", "self_signed", "--json")
	mustOK(t, code, out, errOut, "cert inspect")

	code, out, errOut = env.exec("cert", "self-sign", "--sni", "renewed.example.com", "--valid-days", "90")
	mustOK(t, code, out, errOut, "cert self-sign")

	code, out, errOut = env.exec("cert", "provider", "add", "acme-main", "--type", "acme", "--domain", "example.com", "--key-type", "ecdsa-p256", "--challenge", "http01")
	mustOK(t, code, out, errOut, "cert provider add")
	code, out, errOut = env.exec("cert", "provider", "list")
	mustOK(t, code, out, errOut, "cert provider list")
	if !strings.Contains(out, "acme-main") {
		t.Fatalf("provider list missing acme-main:\n%s", out)
	}
	code, out, errOut = env.exec("cert", "provider", "del", "acme-main")
	mustOK(t, code, out, errOut, "cert provider del")

	// 导入本地证书
	srcDir := t.TempDir()
	ss, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
		SNI:       "local.example.com",
		ValidDays: 180,
		CertPath:  filepath.Join(srcDir, "fullchain.pem"),
		KeyPath:   filepath.Join(srcDir, "privkey.pem"),
	})
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	code, out, errOut = env.exec("cert", "import", "local", "local-cert", "--cert", ss.CertPath, "--key", ss.KeyPath, "--mode", "copy")
	mustOK(t, code, out, errOut, "cert import local")

	// 绑定、sync、reload、schedule、rm
	code, out, errOut = env.exec("cert", "bind", "anytls", "local-cert")
	mustOK(t, code, out, errOut, "cert bind")
	code, out, errOut = env.exec("cert", "sync", "--tag", "local-cert", "--force", "--json")
	mustOK(t, code, out, errOut, "cert sync")
	code, out, errOut = env.exec("cert", "reload", "--tag", "local-cert")
	mustOK(t, code, out, errOut, "cert reload")
	code, out, errOut = env.exec("cert", "schedule", "set", "--interval", "12h", "--warn-before-days", "14")
	mustOK(t, code, out, errOut, "cert schedule set")
	code, out, errOut = env.exec("cert", "schedule", "disable")
	mustOK(t, code, out, errOut, "cert schedule disable")
	code, out, errOut = env.exec("cert", "rm", "local-cert", "--force")
	mustOK(t, code, out, errOut, "cert rm --force")

	// 远端导入命令参数校验：http/webdav/s3 默认均拒绝明文 HTTP 并提示 --allow-insecure。
	for _, sub := range []string{"http", "webdav", "s3"} {
		args := []string{
			"cert", "import", sub, "bad-" + sub,
			"--endpoint", "http://100.113.199.8:9000",
			"--cert-key", "/c.pem",
			"--key-key", "/k.pem",
			"--json",
		}
		if sub == "s3" {
			args = append(args, "--bucket", "certs", "--access-key", "ak", "--secret-key", "sk")
		}
		code, out, _ = env.exec(args...)
		if code != app.ExitValidation {
			t.Fatalf("cert import %s insecure http exit code = %d, want %d (%s)", sub, code, app.ExitValidation, out)
		}
		if !strings.Contains(out, "--allow-insecure") {
			t.Fatalf("cert import %s insecure http error missing --allow-insecure:\n%s", sub, out)
		}
	}
	// 非法参数退出码（缺少 --endpoint / --bucket）。
	code, out, _ = env.exec("cert", "import", "s3", "missing-ep", "--bucket", "certs", "--cert-key", "c.pem", "--key-key", "k.pem", "--access-key", "ak", "--secret-key", "sk", "--json")
	if code != app.ExitValidation {
		t.Fatalf("expected ExitValidation for missing s3 endpoint, got %d (%s)", code, out)
	}
	code, out, _ = env.exec("cert", "import", "s3", "missing-bucket", "--endpoint", "https://rustfs.llz.asia", "--cert-key", "c.pem", "--key-key", "k.pem", "--access-key", "ak", "--secret-key", "sk", "--json")
	if code != app.ExitValidation {
		t.Fatalf("expected ExitValidation for missing s3 bucket, got %d (%s)", code, out)
	}

	// 验证 http/webdav/s3/local flag 注册对等与默认值。
	root := NewRootCommand(&Options{
		StatePath:      env.statePath,
		ServiceFactory: func(_ string) *service.Service { return env.svc },
	})
	for _, sub := range []string{"local", "http", "webdav", "s3"} {
		cmd, _, err := root.Find([]string{"cert", "import", sub})
		if err != nil {
			t.Fatalf("find cert import %s: %v", sub, err)
		}
		if dFlag := cmd.Flags().Lookup("domain"); dFlag == nil || dFlag.DefValue != "" {
			t.Errorf("cert import %s missing --domain (default empty), got %v", sub, dFlag)
		}
		if sub == "local" {
			continue
		}
		flag := cmd.Flags().Lookup("allow-insecure")
		if flag == nil || flag.DefValue != "false" {
			t.Errorf("cert import %s missing --allow-insecure (default false), got %v", sub, flag)
		}
		psFlag := cmd.Flags().Lookup("path-style")
		if sub == "s3" {
			if psFlag == nil || psFlag.DefValue != "false" {
				t.Errorf("cert import s3 missing --path-style (default false), got %v", psFlag)
			}
		} else if psFlag != nil {
			t.Errorf("cert import %s should not expose --path-style", sub)
		}
	}

	// 测试 cert import local --domain 及 cert set-domain（合法、域名不匹配退出码 3、不存在退出码 4）。
	code, out, errOut = env.exec("cert", "import", "local", "dom-cert", "--cert", ss.CertPath, "--key", ss.KeyPath, "--mode", "copy", "--domain", "local.example.com")
	mustOK(t, code, out, errOut, "cert import local --domain")
	code, out, errOut = env.exec("cert", "set-domain", "dom-cert", "local.example.com", "--json")
	mustOK(t, code, out, errOut, "cert set-domain valid")
	code, out, _ = env.exec("cert", "set-domain", "dom-cert", "mismatch.example.org", "--json")
	if code != app.ExitValidation {
		t.Fatalf("cert set-domain mismatch exit code = %d, want %d (%s)", code, app.ExitValidation, out)
	}
	code, out, _ = env.exec("cert", "set-domain", "no-such-cert", "local.example.com", "--json")
	if code != app.ExitNotFound {
		t.Fatalf("cert set-domain missing exit code = %d, want %d (%s)", code, app.ExitNotFound, out)
	}

	// 测试 cert import s3 --domain 透传校验（通过本地伪造 S3 端点）。
	s3CertBytes, _ := os.ReadFile(ss.CertPath)
	s3KeyBytes, _ := os.ReadFile(ss.KeyPath)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/certs/fullchain.pem":
			_, _ = w.Write(s3CertBytes)
		case "/certs/privkey.pem":
			_, _ = w.Write(s3KeyBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s3Srv.Close()
	code, out, errOut = env.exec(
		"cert", "import", "s3", "s3-dom-cert",
		"--endpoint", s3Srv.URL,
		"--bucket", "certs",
		"--cert-key", "fullchain.pem",
		"--key-key", "privkey.pem",
		"--access-key", "ak",
		"--secret-key", "sk",
		"--allow-insecure",
		"--domain", "local.example.com",
		"--json",
	)
	mustOK(t, code, out, errOut, "cert import s3 --domain")
	stAfterS3, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state after s3 import: %v", err)
	}
	var foundS3 bool
	for _, mc := range stAfterS3.Certificates.Managed {
		if mc.Tag == "s3-dom-cert" {
			foundS3 = true
			if mc.Domain != "local.example.com" {
				t.Fatalf("s3-dom-cert Domain = %q, want local.example.com", mc.Domain)
			}
		}
	}
	if !foundS3 {
		t.Fatalf("s3-dom-cert not persisted in state")
	}
	code, out, _ = env.exec(
		"cert", "import", "s3", "s3-bad-dom",
		"--endpoint", s3Srv.URL,
		"--bucket", "certs",
		"--cert-key", "fullchain.pem",
		"--key-key", "privkey.pem",
		"--access-key", "ak",
		"--secret-key", "sk",
		"--allow-insecure",
		"--domain", "wrong.example.org",
		"--json",
	)
	if code != app.ExitValidation {
		t.Fatalf("cert import s3 mismatched --domain exit code = %d, want %d (%s)", code, app.ExitValidation, out)
	}

	// 使用 --allow-insecure（及 s3 --path-style）从本地 HTTP 替身导入 s3/http/webdav 并持久化至 state.json。
	var s3Paths []string
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s3Paths = append(s3Paths, r.URL.Path)
		w.Header().Set("ETag", `"cli-v1"`)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		switch r.URL.Path {
		case "/certs/fullchain.pem", "/fullchain.pem":
			data, _ := os.ReadFile(ss.CertPath)
			_, _ = w.Write(data)
		case "/certs/privkey.pem", "/privkey.pem":
			data, _ := os.ReadFile(ss.KeyPath)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer localSrv.Close()

	importCases := []struct {
		tag           string
		args          []string
		wantPathStyle bool
	}{
		{
			tag: "lan-s3",
			args: []string{
				"cert", "import", "s3", "lan-s3",
				"--endpoint", localSrv.URL,
				"--bucket", "certs",
				"--region", "auto",
				"--cert-key", "fullchain.pem",
				"--key-key", "privkey.pem",
				"--access-key", "ak",
				"--secret-key", "sk",
				"--allow-insecure",
				"--path-style",
				"--json",
			},
			wantPathStyle: true,
		},
		{
			tag: "lan-http",
			args: []string{
				"cert", "import", "http", "lan-http",
				"--endpoint", localSrv.URL,
				"--cert-key", "fullchain.pem",
				"--key-key", "privkey.pem",
				"--allow-insecure",
				"--json",
			},
			wantPathStyle: false,
		},
		{
			tag: "lan-webdav",
			args: []string{
				"cert", "import", "webdav", "lan-webdav",
				"--endpoint", localSrv.URL,
				"--cert-key", "fullchain.pem",
				"--key-key", "privkey.pem",
				"--access-key", "user",
				"--secret-key", "pass",
				"--allow-insecure",
				"--json",
			},
			wantPathStyle: false,
		},
	}

	for _, tc := range importCases {
		code, out, errOut = env.exec(tc.args...)
		mustOK(t, code, out, errOut, tc.args...)
		var payload map[string]any
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatalf("%s returned invalid JSON: %v\n%s", tc.tag, err, out)
		}
		code, out, errOut = env.exec("cert", "sync", "--tag", tc.tag, "--json")
		mustOK(t, code, out, errOut, "cert sync", tc.tag)
	}

	stAfter, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	for _, tc := range importCases {
		var found *state.ManagedCert
		for i := range stAfter.Certificates.Managed {
			if stAfter.Certificates.Managed[i].Tag == tc.tag {
				found = &stAfter.Certificates.Managed[i]
				break
			}
		}
		if found == nil || found.Remote == nil || !found.Remote.AllowInsecure || found.Remote.PathStyle != tc.wantPathStyle {
			t.Fatalf("tag %s unexpected persisted remote flags: %+v", tc.tag, found)
		}
		code, out, errOut = env.exec("cert", "rm", tc.tag, "--force")
		mustOK(t, code, out, errOut, "cert rm", tc.tag)
	}
	if len(s3Paths) == 0 || s3Paths[0] != "/certs/fullchain.pem" {
		t.Errorf("expected path-style request /certs/fullchain.pem, got %v", s3Paths)
	}
}

func TestTunnelAndRouteCommands(t *testing.T) {
	env := newCLITestEnv(t, true)

	// Cloudflared 固定隧道
	code, out, errOut := env.exec("tunnel", "cloudflared", "set", "--token", "cf-tok", "--domain", "cf.example.com", "--protocol", "auto", "--post-quantum=true", "--cdn-addresses", "cloudflare-ech.com")
	mustOK(t, code, out, errOut, "tunnel cloudflared set")
	code, out, errOut = env.exec("tunnel", "cloudflared", "enable")
	mustOK(t, code, out, errOut, "tunnel cloudflared enable")
	code, out, errOut = env.exec("tunnel", "cloudflared", "disable")
	mustOK(t, code, out, errOut, "tunnel cloudflared disable")

	// 客户端分流预设与独立开关
	code, out, errOut = env.exec("route", "preset", "list")
	mustOK(t, code, out, errOut, "route preset list")
	code, out, errOut = env.exec("route", "preset", "set", "full", "--json")
	mustOK(t, code, out, errOut, "route preset set")
	code, out, errOut = env.exec("route", "client-opt", "set", "--block-ads=true", "--final", "direct")
	mustOK(t, code, out, errOut, "route client-opt set")

	// 规则集源、同步与定时刷新
	code, out, errOut = env.exec("route", "ruleset", "provider", "--provider", "metacubex", "--mirror", "jsdelivr")
	mustOK(t, code, out, errOut, "route ruleset provider")
	code, out, errOut = env.exec("route", "ruleset", "list")
	mustOK(t, code, out, errOut, "route ruleset list")
	code, out, errOut = env.exec("route", "ruleset", "sync", "--force")
	mustOK(t, code, out, errOut, "route ruleset sync")
	code, out, errOut = env.exec("route", "ruleset", "schedule", "set", "--interval", "24h")
	mustOK(t, code, out, errOut, "route ruleset schedule set")
	code, out, errOut = env.exec("route", "ruleset", "schedule", "disable")
	mustOK(t, code, out, errOut, "route ruleset schedule disable")

	// 外部出口
	code, out, errOut = env.exec("route", "outbound", "add", "--tag", "hk-socks", "--type", "socks", "--server", "198.51.100.5", "--port", "1080")
	mustOK(t, code, out, errOut, "route outbound add")
	code, out, errOut = env.exec("route", "outbound", "list")
	mustOK(t, code, out, errOut, "route outbound list")
	if !strings.Contains(out, "hk-socks") {
		t.Fatalf("outbound list missing hk-socks:\n%s", out)
	}

	// 服务端分流规则与自定义规则
	code, out, errOut = env.exec("route", "server-rule", "add", "--id", "s1", "--name", "r1", "--outbound", "hk-socks", "--domain", "a.example")
	mustOK(t, code, out, errOut, "server-rule add")
	code, out, errOut = env.exec("route", "server-rule", "add", "--id", "s2", "--name", "r2", "--outbound", "direct", "--domain", "b.example")
	mustOK(t, code, out, errOut, "server-rule add s2")
	code, out, errOut = env.exec("route", "server-rule", "move", "s2", "0")
	mustOK(t, code, out, errOut, "server-rule move")
	code, out, errOut = env.exec("route", "server-rule", "list")
	mustOK(t, code, out, errOut, "server-rule list")
	code, out, errOut = env.exec("route", "server-rule", "del", "s1")
	mustOK(t, code, out, errOut, "server-rule del")

	code, out, errOut = env.exec("route", "custom-rule", "add", "--id", "c1", "--scope", "both", "--outbound", "direct", "--domain", "corp.internal")
	mustOK(t, code, out, errOut, "custom-rule add")
	code, out, errOut = env.exec("route", "custom-rule", "list")
	mustOK(t, code, out, errOut, "custom-rule list")
	if !strings.Contains(out, "both") {
		t.Fatalf("custom-rule list missing scope=both:\n%s", out)
	}
	code, out, errOut = env.exec("route", "custom-rule", "move", "c1", "0")
	mustOK(t, code, out, errOut, "custom-rule move")
	code, out, errOut = env.exec("route", "custom-rule", "del", "c1")
	mustOK(t, code, out, errOut, "custom-rule del")

	code, out, errOut = env.exec("route", "outbound", "del", "hk-socks")
	mustOK(t, code, out, errOut, "route outbound del")

	// WARP 与出站 IP 策略
	code, out, errOut = env.exec("route", "warp", "register", "--json")
	mustOK(t, code, out, errOut, "route warp register")
	code, out, errOut = env.exec("route", "warp", "disable")
	mustOK(t, code, out, errOut, "route warp disable")
	code, out, errOut = env.exec("route", "warp", "enable")
	mustOK(t, code, out, errOut, "route warp enable")

	priv, _, _ := routing.GenerateWARPKeyPair()
	code, out, errOut = env.exec("route", "warp", "import", "--private-key", priv, "--local-v4", "172.16.0.9/32", "--reserved", "1,2,3")
	mustOK(t, code, out, errOut, "route warp import")
	code, out, errOut = env.exec("route", "ip-strategy", "prefer_ipv6")
	mustOK(t, code, out, errOut, "route ip-strategy")
}

func TestSubShowAllFormatsAndIntegrations(t *testing.T) {
	env := newCLITestEnv(t, true)

	code, out, errOut := env.exec("sub", "show", "--format", "uri")
	mustOK(t, code, out, errOut, "sub show uri")
	if !strings.Contains(out, "vless://") || !strings.Contains(out, "hysteria2://") {
		t.Fatalf("uri output missing protocols:\n%s", out)
	}
	code, out, errOut = env.exec("sub", "show", "--format", "sbox", "--json")
	mustOK(t, code, out, errOut, "sub show sbox --json")
	if !strings.Contains(out, `"$schema"`) {
		t.Fatalf("sbox output missing $schema:\n%s", out)
	}
	code, out, errOut = env.exec("sub", "show", "--format", "mihomo")
	mustOK(t, code, out, errOut, "sub show mihomo")
	if !strings.Contains(out, "proxies:") || !strings.Contains(out, "rule-providers:") || !strings.Contains(out, "fake-ip-range: 198.18.0.1/16") {
		t.Fatalf("mihomo output unexpected:\n%s", out)
	}
	// 单次 --ipv6=false 覆写仅作用于本次输出，不修改 state.json。
	code, out, errOut = env.exec("sub", "show", "--format", "mihomo", "--ipv6=false")
	mustOK(t, code, out, errOut, "sub show mihomo --ipv6=false")
	if !strings.Contains(out, "ipv6: false") {
		t.Fatalf("mihomo --ipv6=false missing ipv6: false:\n%s", out)
	}
	code, out, errOut = env.exec("sub", "show", "--format", "sbox", "--ipv6=false", "--ip-mode=v4")
	mustOK(t, code, out, errOut, "sub show sbox --ipv6=false --ip-mode=v4")
	if strings.Contains(out, "fdfe:dcba:9876::1/126") || !strings.Contains(out, `"rcode": "NOERROR"`) {
		t.Fatalf("sbox --ipv6=false unexpected:\n%s", out)
	}
	code, out, errOut = env.exec("sub", "show", "--format", "mihomo", "--ipv6=auto", "--ip-mode=auto")
	mustOK(t, code, out, errOut, "sub show mihomo --ipv6=auto --ip-mode=auto")
	// 非法 --ipv6 与 --ip-mode 返回 ExitUsage
	code, _, _ = env.exec("sub", "show", "--format", "mihomo", "--ipv6=maybe")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for invalid --ipv6, got %d", code)
	}
	code, _, _ = env.exec("sub", "show", "--format", "mihomo", "--ip-mode=dual")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for invalid --ip-mode, got %d", code)
	}
	code, out, errOut = env.exec("sub", "show", "--format", "base64")
	mustOK(t, code, out, errOut, "sub show base64")
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil || !strings.Contains(string(decoded), "vless://") {
		t.Fatalf("invalid base64 subscription: %v (%s)", err, string(decoded))
	}
	// 二维码输出与协议过滤
	code, out, errOut = env.exec("sub", "show", "--format", "qr", "--proto", "vless_reality")
	mustOK(t, code, out, errOut, "sub show qr")
	if !strings.ContainsAny(out, "▀▄█") {
		t.Fatalf("qr output missing UTF-8 block chars:\n%s", out)
	}
	// 非法格式返回 ExitUsage
	code, _, _ = env.exec("sub", "show", "--format", "xml")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for invalid format, got %d", code)
	}

	// 独立订阅服务子命令
	code, out, errOut = env.exec("sub", "server", "enable")
	mustOK(t, code, out, errOut, "sub server enable")
	code, out, errOut = env.exec("sub", "server", "set-port", "41234")
	mustOK(t, code, out, errOut, "sub server set-port")
	code, out, errOut = env.exec("sub", "server", "rotate-token", "--json")
	mustOK(t, code, out, errOut, "sub server rotate-token")
	code, out, errOut = env.exec("sub", "server", "set-tls", "behind_proxy", "--public-url", "https://sub.example.com")
	mustOK(t, code, out, errOut, "sub server set-tls")
	code, out, errOut = env.exec("sub", "server", "disable")
	mustOK(t, code, out, errOut, "sub server disable")

	// GitLab 与 Telegram 推送
	code, out, errOut = env.exec("sub", "gitlab", "set", "--project-id", "12345", "--branch", "main", "--token", "glpat-test-token")
	mustOK(t, code, out, errOut, "sub gitlab set")
	code, out, errOut = env.exec("sub", "gitlab", "push", "--message", "test push", "--json")
	mustOK(t, code, out, errOut, "sub gitlab push")
	if !strings.Contains(out, "deadbeef") {
		t.Fatalf("gitlab push missing commit id: %s", out)
	}
	code, out, errOut = env.exec("sub", "gitlab", "disable")
	mustOK(t, code, out, errOut, "sub gitlab disable")

	code, out, errOut = env.exec("sub", "telegram", "set", "--bot-token", "123:abc", "--chat-id", "999")
	mustOK(t, code, out, errOut, "sub telegram set")
	code, out, errOut = env.exec("sub", "telegram", "push", "--json")
	mustOK(t, code, out, errOut, "sub telegram push")
	if env.tg.msgs != 1 || env.tg.docs != 2 {
		t.Fatalf("expected 1 msg and 2 docs, got msgs=%d docs=%d", env.tg.msgs, env.tg.docs)
	}
	code, out, errOut = env.exec("sub", "telegram", "disable")
	mustOK(t, code, out, errOut, "sub telegram disable")
}

func TestCoreAndUninstallAndOverrideEdit(t *testing.T) {
	env := newCLITestEnv(t, true)

	// 内核生命周期与 Control API 子命令
	code, out, errOut := env.exec("core", "install", "--version", "1.14.11")
	mustOK(t, code, out, errOut, "core install")
	code, out, errOut = env.exec("core", "upgrade", "--version", "1.14.12")
	mustOK(t, code, out, errOut, "core upgrade")
	code, out, errOut = env.exec("core", "start")
	mustOK(t, code, out, errOut, "core start")
	code, out, errOut = env.exec("core", "stop")
	mustOK(t, code, out, errOut, "core stop")
	code, out, errOut = env.exec("core", "restart")
	mustOK(t, code, out, errOut, "core restart")
	code, out, errOut = env.exec("core", "reload")
	mustOK(t, code, out, errOut, "core reload")
	code, out, errOut = env.exec("core", "check")
	mustOK(t, code, out, errOut, "core check")
	code, out, errOut = env.exec("core", "sync-firewall")
	mustOK(t, code, out, errOut, "core sync-firewall")
	if !strings.Contains(out, "防火墙规则同步完成") || env.fw.applied == 0 {
		t.Fatalf("unexpected sync-firewall output=%q applied=%d", out, env.fw.applied)
	}
	code, out, errOut = env.exec("core", "sync-firewall", "--json")
	mustOK(t, code, out, errOut, "core sync-firewall --json")
	var fwEnv app.JSONResponse
	if err := json.Unmarshal([]byte(out), &fwEnv); err != nil || !fwEnv.OK {
		t.Fatalf("sync-firewall json not ok: %s (err=%v)", out, err)
	}
	code, out, errOut = env.exec("core", "logs", "-n", "20")
	mustOK(t, code, out, errOut, "core logs")
	if !strings.Contains(out, "lines=20") {
		t.Fatalf("unexpected logs output: %s", out)
	}
	code, out, errOut = env.exec("core", "api", "enable", "--listen", "127.0.0.1:9099", "--dashboard=true")
	mustOK(t, code, out, errOut, "core api enable")
	code, out, errOut = env.exec("core", "api", "dashboard", "--json")
	mustOK(t, code, out, errOut, "core api dashboard")
	var dashEnv app.JSONResponse
	_ = json.Unmarshal([]byte(out), &dashEnv)
	if !dashEnv.OK {
		t.Fatalf("dashboard json not ok: %s", out)
	}
	code, out, errOut = env.exec("core", "api", "disable")
	mustOK(t, code, out, errOut, "core api disable")

	// 非 TTY 下 state override edit 必须以 ExitUsage 拒绝
	code, out, _ = env.exec("state", "override", "edit", "--json")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for non-TTY override edit, got %d (%s)", code, out)
	}

	// 非 TTY 下卸载未传 --yes 时必须拒绝且不移除任何服务
	code, out, _ = env.exec("uninstall", "--json")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for uninstall without --yes, got %d (%s)", code, out)
	}
	if len(env.svcMgr.removed) != 0 || env.fw.cleaned {
		t.Fatalf("uninstall ran without --yes!")
	}

	// 传 --yes 执行默认卸载（保留 state.json）
	code, out, errOut = env.exec("uninstall", "--yes", "--json")
	mustOK(t, code, out, errOut, "uninstall --yes")
	if !env.fw.cleaned || len(env.svcMgr.removed) != 2 {
		t.Fatalf("expected firewall cleaned and 2 services removed")
	}
	if _, err := os.Stat(env.statePath); err != nil {
		t.Fatalf("expected state preserved without --purge: %v", err)
	}

	// 传 --purge --yes 彻底删除 state.json
	code, out, errOut = env.exec("uninstall", "--purge", "--yes")
	mustOK(t, code, out, errOut, "uninstall --purge --yes")
	if _, err := os.Stat(env.statePath); !os.IsNotExist(err) {
		t.Fatalf("expected state removed with --purge, err=%v", err)
	}
}

func TestSubServerDaemonLifecycleAndSIGHUP(t *testing.T) {
	env := newCLITestEnv(t, true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	store := state.NewStore(env.statePath)
	st, err := store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Subscription.Server.Enabled = true
	st.Subscription.Server.Listen = addr
	st.Subscription.Server.TLSMode = "none"
	oldToken := st.Subscription.Server.Token
	if err := store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reloadCh := make(chan os.Signal, 1)
	var errBuf bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- runSubServer(ctx, store, reloadCh, &errBuf)
	}()

	// 等待监听就绪
	client := &http.Client{Timeout: 2 * time.Second}
	urlOld := "http://" + addr + "/sub/" + oldToken + "/links.txt"
	ready := false
	for i := 0; i < 40; i++ {
		resp, reqErr := client.Get(urlOld)
		if reqErr == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "vless://") {
				ready = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !ready {
		cancel()
		t.Fatalf("sub-server did not become ready at %s (err=%v)", urlOld, <-done)
	}

	// 更新令牌并发送 SIGHUP 触发热重载
	newToken, _ := state.RandomHex(32)
	st.Subscription.Server.Token = newToken
	if err := store.Save(st); err != nil {
		t.Fatalf("save updated state: %v", err)
	}
	reloadCh <- syscall.SIGHUP

	urlNew := "http://" + addr + "/sub/" + newToken + "/links.txt"
	reloaded := false
	for i := 0; i < 40; i++ {
		resp, reqErr := client.Get(urlNew)
		if reqErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				reloaded = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !reloaded {
		cancel()
		t.Fatalf("sub-server did not reload new token (stderr=%s)", errBuf.String())
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("expected graceful shutdown nil error, got %v", err)
	}
}

func TestBatch5BCLIRegressions(t *testing.T) {
	env := newCLITestEnv(t, true)

	// state import 默认经由 Service.Apply 渲染校验生效；--no-apply 跳过校验。
	exportPath := filepath.Join(t.TempDir(), "state-export.json")
	code, out, errOut := env.exec("state", "export", "--output", exportPath)
	mustOK(t, code, out, errOut, "state export")

	prevChecks := len(env.coreMgr.checked)
	code, out, errOut = env.exec("state", "import", exportPath, "--json")
	mustOK(t, code, out, errOut, "state import apply")
	if len(env.coreMgr.checked) <= prevChecks {
		t.Fatalf("expected state import to trigger Service.Apply core check")
	}

	prevChecks = len(env.coreMgr.checked)
	code, out, errOut = env.exec("state", "import", exportPath, "--no-apply", "--json")
	mustOK(t, code, out, errOut, "state import --no-apply")
	if len(env.coreMgr.checked) != prevChecks {
		t.Fatalf("expected --no-apply to skip core check")
	}

	// state override set / clear 默认经由 Service.Apply 生效。
	prevChecks = len(env.coreMgr.checked)
	code, out, errOut = env.exec("state", "override", "set", `{"log":{"level":"debug"}}`, "--json")
	mustOK(t, code, out, errOut, "state override set apply")
	if len(env.coreMgr.checked) <= prevChecks {
		t.Fatalf("expected state override set to trigger Service.Apply")
	}
	cfgBytes, err := os.ReadFile(env.cfgPath)
	if err != nil || !strings.Contains(string(cfgBytes), `"debug"`) {
		t.Fatalf("expected override applied to config.json, err=%v cfg=%s", err, string(cfgBytes))
	}

	prevChecks = len(env.coreMgr.checked)
	code, out, errOut = env.exec("state", "override", "clear", "--json")
	mustOK(t, code, out, errOut, "state override clear apply")
	if len(env.coreMgr.checked) <= prevChecks {
		t.Fatalf("expected state override clear to trigger Service.Apply")
	}

	// cert provider add 透传 DNS-01 / Origin CA 字段。
	code, out, errOut = env.exec(
		"cert", "provider", "add", "dns-acme",
		"--type", "acme",
		"--domain", "sub.example.com",
		"--key-type", "rsa-2048",
		"--challenge", "dns01",
		"--email", "admin@example.com",
		"--data-dir", "/var/lib/sing-box/acme",
		"--dns-provider", "cloudflare",
		"--dns-api-token", "cf-dns-tok",
		"--origin-ca-key", "origin-key-123",
	)
	mustOK(t, code, out, errOut, "cert provider add dns01 fields")
	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	found := false
	for _, p := range st.Certificates.Providers {
		if p.Tag == "dns-acme" {
			found = true
			if p.Email != "admin@example.com" || p.DataDirectory != "/var/lib/sing-box/acme" ||
				p.DNSProvider != "cloudflare" || p.DNSAPIToken != "cf-dns-tok" || p.OriginCAKey != "origin-key-123" ||
				p.KeyType != "rsa-2048" {
				t.Fatalf("unexpected persisted provider fields: %+v", p)
			}
		}
	}
	if !found {
		t.Fatalf("dns-acme provider not persisted")
	}

	// cert reload --tag 不存在返回 ExitNotFound。
	code, out, _ = env.exec("cert", "reload", "--tag", "nonexistent-cert", "--json")
	if code != app.ExitNotFound {
		t.Fatalf("expected ExitNotFound for nonexistent cert reload tag, got %d (%s)", code, out)
	}

	// core check --json 未传 --config 时回填实际 config_path。
	code, out, errOut = env.exec("core", "check", "--json")
	mustOK(t, code, out, errOut, "core check --json")
	var checkResp struct {
		OK   bool `json:"ok"`
		Data struct {
			Valid      bool   `json:"valid"`
			ConfigPath string `json:"config_path"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &checkResp); err != nil {
		t.Fatalf("decode core check json: %v", err)
	}
	if !checkResp.OK || !checkResp.Data.Valid || checkResp.Data.ConfigPath != env.cfgPath {
		t.Fatalf("unexpected core check response: %+v (want %s)", checkResp, env.cfgPath)
	}

	// init --vless-port 设置自定义 VLESS-Reality 端口。
	initEnv := newCLITestEnv(t, false)
	code, out, errOut = initEnv.exec("init", "--skip-core-install", "--vless-port", "18443", "--config", initEnv.cfgPath, "--json")
	mustOK(t, code, out, errOut, "init --vless-port")
	initSt, err := state.NewStore(initEnv.statePath).Load()
	if err != nil {
		t.Fatalf("load init state: %v", err)
	}
	if initSt.Protocols.VLESSReality.Port != 18443 {
		t.Fatalf("expected vless_reality port 18443, got %d", initSt.Protocols.VLESSReality.Port)
	}
}
