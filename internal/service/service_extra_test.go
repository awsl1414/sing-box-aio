package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestApplyEdgeCasesRollback(t *testing.T) {
	t.Run("firewall failure triggers rollback and deletes new config when no old config", func(t *testing.T) {
		env := newTestEnv(t, true)
		if err := os.Remove(env.configPath); err != nil {
			t.Fatalf("remove seeded config: %v", err)
		}
		st, _ := env.store.Load()
		st.Protocols.AnyTLS.Port = 38888
		env.fw.err = errors.New("nft failed")

		res, err := env.svc.Apply(context.Background(), st)
		if err == nil {
			t.Fatalf("expected error on firewall apply failure")
		}
		if res == nil || !res.RolledBack {
			t.Fatalf("expected RolledBack=true, got %+v", res)
		}
		if _, statErr := os.Stat(env.configPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected newly created config removed on rollback, err=%v", statErr)
		}
		afterSt, _ := env.store.Load()
		if afterSt.Protocols.AnyTLS.Port == 38888 {
			t.Fatalf("expected state rolled back after firewall failure")
		}
	})

	t.Run("health probe failure triggers full rollback", func(t *testing.T) {
		env := newTestEnv(t, true)
		env.svc.deps.HealthProbe = func(_ context.Context, _ *state.State) error {
			return errors.New("process crashed")
		}
		st, _ := env.store.Load()
		origPort := st.Protocols.AnyTLS.Port
		st.Protocols.AnyTLS.Port = 39999

		res, err := env.svc.Apply(context.Background(), st)
		if err == nil || !res.RolledBack {
			t.Fatalf("expected rollback on probe failure, res=%+v err=%v", res, err)
		}
		cfgData, _ := os.ReadFile(env.configPath)
		if !strings.Contains(string(cfgData), `"old":true`) {
			t.Fatalf("expected old config restored, got %s", string(cfgData))
		}
		afterSt, _ := env.store.Load()
		if afterSt.Protocols.AnyTLS.Port != origPort {
			t.Fatalf("expected state rolled back to %d, got %d", origPort, afterSt.Protocols.AnyTLS.Port)
		}
	})

	t.Run("nil state and validation failure return ExitValidation", func(t *testing.T) {
		env := newTestEnv(t, true)
		if _, err := env.svc.Apply(context.Background(), nil); app.ExitCodeOf(err) != app.ExitValidation {
			t.Fatalf("expected ExitValidation for nil state, got %d", app.ExitCodeOf(err))
		}
		st, _ := env.store.Load()
		st.Server.PreferOutputIP = "invalid"
		if _, err := env.svc.Apply(context.Background(), st); app.ExitCodeOf(err) != app.ExitValidation {
			t.Fatalf("expected ExitValidation for invalid state, got %d", app.ExitCodeOf(err))
		}
	})
}

func TestCertSelfSignInspectReloadAndTUICHops(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	// 自签轮换与体检
	ssRes, err := env.svc.CertSelfSign(ctx, CertSelfSignOptions{SNI: "rotate.example.com", ValidDays: 180})
	if err != nil || ssRes.Cert.SNI != "rotate.example.com" {
		t.Fatalf("CertSelfSign: res=%+v err=%v", ssRes, err)
	}
	info, err := env.svc.CertInspect(ctx, "self_signed")
	if err != nil || info.KeyAlgorithm != "ECDSA-P256" {
		t.Fatalf("CertInspect: info=%+v err=%v", info, err)
	}
	list, err := env.svc.CertList(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("CertList: len=%d err=%v", len(list), err)
	}
	reloadRes, err := env.svc.CertReload(ctx)
	if err != nil || !reloadRes.ConfigChecked || len(reloadRes.ReloadedTargets) == 0 {
		t.Fatalf("CertReload: res=%+v err=%v", reloadRes, err)
	}

	// TUIC extra_ports 增查删
	if _, err := env.svc.ProtoEnable(ctx, "tuic_v5"); err != nil {
		t.Fatalf("ProtoEnable tuic_v5: %v", err)
	}
	if _, err := env.svc.PortHopAdd(ctx, "tuic_v5", "40001"); err != nil {
		t.Fatalf("PortHopAdd tuic_v5: %v", err)
	}
	if _, err := env.svc.PortHopAdd(ctx, "tuic_v5", "40001:40005"); err == nil {
		t.Fatalf("expected range error for tuic_v5 extra_ports")
	}
	hops, err := env.svc.PortHopList(ctx, "tuic_v5")
	if err != nil || len(hops.ExtraPorts) != 1 || hops.ExtraPorts[0] != 40001 {
		t.Fatalf("PortHopList tuic_v5: %+v err=%v", hops, err)
	}
	if _, err := env.svc.PortHopDel(ctx, "tuic_v5", "40001"); err != nil {
		t.Fatalf("PortHopDel tuic_v5: %v", err)
	}
}

func TestRemainingRoutesCoreSubAndDefaultService(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	// 仅客户端规则集同步时不应触发服务端 Apply。
	env.svc.deps.SyncRulesets = func(_ context.Context, _ *state.State, _ routing.SyncOptions) (*routing.SyncReport, error) {
		return &routing.SyncReport{CacheDir: env.cacheDir, Total: 1, Updated: 1}, nil
	}
	rsRes, err := env.svc.RouteRulesetSync(ctx, routing.SyncOptions{})
	if err != nil || rsRes.Applied {
		t.Fatalf("expected Applied=false when server has no ruleset rules, res=%+v err=%v", rsRes, err)
	}

	// Ruleset provider & custom rules CRUD/Move
	provider := routing.ProviderMetaCubeX
	mirror := routing.MirrorJSDelivr
	if _, err := env.svc.RouteRulesetSetProvider(ctx, RulesetProviderOptions{Provider: &provider, Mirror: &mirror}); err != nil {
		t.Fatalf("RouteRulesetSetProvider: %v", err)
	}
	if _, err := env.svc.RouteCustomRuleAdd(ctx, state.CustomRule{ID: "c1", Name: "r1", Scope: "client", Outbound: "direct", Domains: []string{"a.test"}, Enabled: true}); err != nil {
		t.Fatalf("RouteCustomRuleAdd c1: %v", err)
	}
	if _, err := env.svc.RouteCustomRuleAdd(ctx, state.CustomRule{ID: "c2", Name: "r2", Scope: "client", Outbound: "direct", Domains: []string{"b.test"}, Enabled: true}); err != nil {
		t.Fatalf("RouteCustomRuleAdd c2: %v", err)
	}
	if _, err := env.svc.RouteCustomRuleMove(ctx, "c2", 0); err != nil {
		t.Fatalf("RouteCustomRuleMove: %v", err)
	}
	if list, err := env.svc.RouteCustomRuleList(ctx); err != nil || len(list) != 2 || list[0].ID != "c2" {
		t.Fatalf("RouteCustomRuleList: %+v err=%v", list, err)
	}
	if _, err := env.svc.RouteCustomRuleDel(ctx, "c2"); err != nil {
		t.Fatalf("RouteCustomRuleDel: %v", err)
	}

	// WARP register / disable / enable
	priv, _, _ := routing.GenerateWARPKeyPair()
	env.svc.deps.RegisterWARP = func(_ context.Context, _ routing.WARPRegisterOptions) (state.WARPConfig, error) {
		return state.WARPConfig{
			Enabled:    true,
			PrivateKey: priv,
			LocalV4:    "172.16.0.2/32",
			Endpoint:   routing.DefaultWARPEndpoint,
		}, nil
	}
	if _, err := env.svc.RouteWARPRegister(ctx, routing.WARPRegisterOptions{}); err != nil {
		t.Fatalf("RouteWARPRegister: %v", err)
	}
	if _, err := env.svc.RouteWARPDisable(ctx); err != nil {
		t.Fatalf("RouteWARPDisable: %v", err)
	}
	if _, err := env.svc.RouteWARPEnable(ctx); err != nil {
		t.Fatalf("RouteWARPEnable: %v", err)
	}

	// Core 生命周期与 Check/APIDisable
	if err := env.svc.CoreCheck(ctx, ""); err != nil {
		t.Fatalf("CoreCheck: %v", err)
	}
	if st, err := env.svc.CoreStop(ctx); err != nil || st.Active {
		t.Fatalf("CoreStop: %+v err=%v", st, err)
	}
	if st, err := env.svc.CoreStart(ctx); err != nil || !st.Active {
		t.Fatalf("CoreStart: %+v err=%v", st, err)
	}
	if st, err := env.svc.CoreRestart(ctx); err != nil || !st.Active {
		t.Fatalf("CoreRestart: %+v err=%v", st, err)
	}
	if _, err := env.svc.CoreAPIDisable(ctx); err != nil {
		t.Fatalf("CoreAPIDisable: %v", err)
	}

	// SubServer / GitLab / Telegram Disable
	if _, err := env.svc.SubServerDisable(ctx); err != nil {
		t.Fatalf("SubServerDisable: %v", err)
	}
	if err := env.svc.SubGitLabDisable(ctx); err != nil {
		t.Fatalf("SubGitLabDisable: %v", err)
	}
	if err := env.svc.SubTelegramDisable(ctx); err != nil {
		t.Fatalf("SubTelegramDisable: %v", err)
	}

	// NewDefaultService 冒烟（不 panic）
	defSvc := NewDefaultService(filepath.Join(t.TempDir(), "state.json"))
	if defSvc == nil {
		t.Fatalf("NewDefaultService returned nil")
	}

	// parseScheduleInterval 表驱动
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"12h", 12 * time.Hour, false},
		{"30m", 30 * time.Minute, false},
		{"2d", 48 * time.Hour, false},
		{"0d", 0, true},
		{"", 0, true},
		{"-5m", 0, true},
		{"bad", 0, true},
	}
	for _, tc := range cases {
		got, err := parseScheduleInterval(tc.in)
		if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
			t.Fatalf("parseScheduleInterval(%q) = (%v, %v), want (%v, err=%v)", tc.in, got, err, tc.want, tc.wantErr)
		}
	}

	// isSafeDirToRemove 保护关键系统目录
	for _, danger := range []string{"/", "/etc", "/var/lib", "/tmp", os.TempDir()} {
		if isSafeDirToRemove(danger) {
			t.Fatalf("expected %q to be protected", danger)
		}
	}
	if !isSafeDirToRemove(env.cacheDir) {
		t.Fatalf("expected %q to be removable", env.cacheDir)
	}
}

type fakeECHCore struct {
	*fakeCore
	calls   int
	lastSNI string
	err     error
}

func (f *fakeECHCore) GenerateECHKeypair(_ context.Context, serverName ...string) (string, string, error) {
	f.calls++
	if len(serverName) > 0 {
		f.lastSNI = serverName[0]
	}
	if f.err != nil {
		return "", "", f.err
	}
	return "-----BEGIN ECH KEYS-----\nFAKEKEY\n-----END ECH KEYS-----",
		"-----BEGIN ECH CONFIGS-----\nFAKECFG\n-----END ECH CONFIGS-----", nil
}

func TestBatch5BServiceRegressions(t *testing.T) {
	t.Run("Init persists PubKeySHA256 and falls back when port 443 is busy", func(t *testing.T) {
		env := newTestEnv(t, false)
		res, err := env.svc.Init(context.Background(), InitOptions{
			ConfigPath:      env.configPath,
			SelfSignSNI:     "init.example.com",
			SkipCoreInstall: true,
			PortAvailable: func(_ string, port int) bool {
				return port != 443 && port != 14443
			},
		})
		if err != nil {
			t.Fatalf("Init failed: %v", err)
		}
		st, err := env.store.Load()
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if len(st.Certificates.SelfSigned.PubKeySHA256) != 44 {
			t.Fatalf("expected 44-char base64 PubKeySHA256, got %q", st.Certificates.SelfSigned.PubKeySHA256)
		}
		if st.Protocols.VLESSReality.Port != 14444 {
			t.Fatalf("expected fallback port 14444, got %d", st.Protocols.VLESSReality.Port)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "14444") {
			t.Fatalf("expected port fallback warning, got %v", res.Warnings)
		}

		// 显式指定端口不受探测影响
		env2 := newTestEnv(t, false)
		if _, err := env2.svc.Init(context.Background(), InitOptions{
			ConfigPath:      env2.configPath,
			VLESSPort:       24443,
			SkipCoreInstall: true,
			PortAvailable:   func(string, int) bool { return false },
		}); err != nil {
			t.Fatalf("Init explicit VLESSPort failed: %v", err)
		}
		st2, _ := env2.store.Load()
		if st2.Protocols.VLESSReality.Port != 24443 {
			t.Fatalf("expected explicit port 24443, got %d", st2.Protocols.VLESSReality.Port)
		}
	})

	t.Run("CertSelfSign persists PubKeySHA256 and rolls back files on Apply failure", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		origCert, err := os.ReadFile(st.Certificates.SelfSigned.CertPath)
		if err != nil {
			t.Fatalf("read orig cert: %v", err)
		}
		origKey, err := os.ReadFile(st.Certificates.SelfSigned.KeyPath)
		if err != nil {
			t.Fatalf("read orig key: %v", err)
		}

		// 正常路径落盘 PubKeySHA256
		ssRes, err := env.svc.CertSelfSign(context.Background(), CertSelfSignOptions{SNI: "ok.example.com", ValidDays: 90})
		if err != nil {
			t.Fatalf("CertSelfSign ok failed: %v", err)
		}
		afterOK, _ := env.store.Load()
		if afterOK.Certificates.SelfSigned.PubKeySHA256 != ssRes.Cert.PubKeySHA256 || len(ssRes.Cert.PubKeySHA256) != 44 {
			t.Fatalf("PubKeySHA256 mismatch: state=%q res=%q", afterOK.Certificates.SelfSigned.PubKeySHA256, ssRes.Cert.PubKeySHA256)
		}

		// 失败路径原子回滚证书文件与 state.json
		okCert, _ := os.ReadFile(afterOK.Certificates.SelfSigned.CertPath)
		okKey, _ := os.ReadFile(afterOK.Certificates.SelfSigned.KeyPath)
		env.core.checkErr = errors.New("check rejected")
		if _, err := env.svc.CertSelfSign(context.Background(), CertSelfSignOptions{SNI: "fail.example.com", ValidDays: 90}); err == nil {
			t.Fatalf("expected CertSelfSign error when Apply fails")
		}
		gotCert, _ := os.ReadFile(afterOK.Certificates.SelfSigned.CertPath)
		gotKey, _ := os.ReadFile(afterOK.Certificates.SelfSigned.KeyPath)
		if string(gotCert) != string(okCert) || string(gotKey) != string(okKey) {
			t.Fatalf("expected self-signed cert/key files rolled back on Apply failure (orig len=%d/%d)", len(origCert), len(origKey))
		}
		afterFail, _ := env.store.Load()
		if afterFail.Certificates.SelfSigned.SNI != "ok.example.com" {
			t.Fatalf("expected state SNI rolled back to ok.example.com, got %q", afterFail.Certificates.SelfSigned.SNI)
		}
	})

	t.Run("CertReloadTag and cert_ref sub-server binding", func(t *testing.T) {
		env := newTestEnv(t, true)
		ctx := context.Background()
		if _, err := env.svc.CertReloadTag(ctx, "missing-tag"); app.ExitCodeOf(err) != app.ExitNotFound {
			t.Fatalf("expected ExitNotFound for unknown tag, got %d (%v)", app.ExitCodeOf(err), err)
		}

		st, _ := env.store.Load()
		st.Certificates.Managed = append(st.Certificates.Managed, state.ManagedCert{
			Tag:        "sub-only-cert",
			SourceType: "local",
			Mode:       "copy",
			CertPath:   st.Certificates.SelfSigned.CertPath,
			KeyPath:    st.Certificates.SelfSigned.KeyPath,
		})
		st.Subscription.Server.Enabled = true
		st.Subscription.Server.TLSMode = "cert_ref"
		st.Subscription.Server.CertRef = "sub-only-cert"
		if err := env.store.Save(st); err != nil {
			t.Fatalf("save state: %v", err)
		}
		if !hasActiveCertBinding(st, "sub-only-cert") {
			t.Fatalf("expected hasActiveCertBinding true for enabled sub-server cert_ref")
		}
		if hasActiveCertBinding(st, "other-cert") {
			t.Fatalf("expected hasActiveCertBinding false for unbound cert")
		}

		env.svcMgr.actions = nil
		res, err := env.svc.CertReloadTag(ctx, "sub-only-cert")
		if err != nil {
			t.Fatalf("CertReloadTag sub-only-cert failed: %v", err)
		}
		if len(res.ReloadedTargets) != 1 || res.ReloadedTargets[0] != sys.SubServerServiceName {
			t.Fatalf("expected only sub-server restarted, got %v (actions=%v)", res.ReloadedTargets, env.svcMgr.actions)
		}

		// CertReload 全量重载同样覆盖 cert_ref sub-server
		resAll, err := env.svc.CertReload(ctx)
		if err != nil {
			t.Fatalf("CertReload failed: %v", err)
		}
		foundSub := false
		for _, tgt := range resAll.ReloadedTargets {
			if tgt == sys.SubServerServiceName {
				foundSub = true
			}
		}
		if !foundSub {
			t.Fatalf("expected CertReload to include sub-server for cert_ref, got %v", resAll.ReloadedTargets)
		}

		// CertSync 只更新未绑定 sub-server 的证书时不应重启 sub-server
		env.svc.deps.Cert = &fakeCertSyncMgr{
			CertManager: env.svc.deps.Cert,
			results: []*cert.SyncResult{
				{Tag: "other-managed", Changed: true, NeedsReload: true},
			},
		}
		env.svcMgr.actions = nil
		syncRep, err := env.svc.CertSync(ctx, "", cert.SyncOptions{})
		if err != nil {
			t.Fatalf("CertSync failed: %v", err)
		}
		for _, tgt := range syncRep.ReloadTargets {
			if tgt == sys.SubServerServiceName {
				t.Fatalf("sub-server should not restart for unrelated cert tag, got %v", syncRep.ReloadTargets)
			}
		}
	})

	t.Run("TunnelCloudflaredSet rejects post_quantum with http2 and h2mux", func(t *testing.T) {
		env := newTestEnv(t, true)
		pq := true
		for _, proto := range []string{"http2", "h2mux"} {
			p := proto
			if _, err := env.svc.TunnelCloudflaredSet(context.Background(), CloudflaredSetOptions{
				Protocol:    &p,
				PostQuantum: &pq,
			}); app.ExitCodeOf(err) != app.ExitValidation {
				t.Fatalf("expected ExitValidation for post_quantum + %s, got %d (%v)", proto, app.ExitCodeOf(err), err)
			}
		}
	})

	t.Run("ProtoSet and ProtoSetExtended auto-generate ECH keypair", func(t *testing.T) {
		env := newTestEnv(t, true)
		echCore := &fakeECHCore{fakeCore: env.core}
		env.svc.deps.Core = echCore

		on := true
		host := "ech.example.com"
		if _, err := env.svc.ProtoSet(context.Background(), "vless_httpupgrade_ech", ProtoSetOptions{
			ECHEnabled: &on,
			CDNHost:    &host,
		}); err != nil {
			t.Fatalf("ProtoSet ECH failed: %v", err)
		}
		if echCore.calls != 1 || echCore.lastSNI != "ech.example.com" {
			t.Fatalf("expected 1 ECH keygen call with ech.example.com, got calls=%d sni=%q", echCore.calls, echCore.lastSNI)
		}
		st, _ := env.store.Load()
		if !strings.Contains(st.Protocols.VLESSHTTPUpgradeECH.ECHKey, "BEGIN ECH KEYS") ||
			!strings.Contains(st.Protocols.VLESSHTTPUpgradeECH.ECHConfig, "BEGIN ECH CONFIGS") {
			t.Fatalf("ECH key/config not persisted: %+v", st.Protocols.VLESSHTTPUpgradeECH)
		}

		// 已有密钥时不重复生成
		if _, err := env.svc.ProtoSetExtended(context.Background(), "vless_httpupgrade_ech", ProtoSetExtendedOptions{
			ProtoSetOptions: ProtoSetOptions{ECHEnabled: &on},
		}); err != nil {
			t.Fatalf("ProtoSetExtended ECH failed: %v", err)
		}
		if echCore.calls != 1 {
			t.Fatalf("expected no regeneration when ECHKey already present, got calls=%d", echCore.calls)
		}
	})

	t.Run("CoreCheck syncs BinaryPath from state", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		customBin := "/opt/sing-box/sing-box"
		st.Core.BinaryPath = customBin
		_ = env.store.Save(st)

		mgr := core.NewManager("/usr/local/bin/sing-box")
		mgr.Runner = fakeCoreRunnerFunc(func(_ context.Context, name string, _ ...string) ([]byte, []byte, error) {
			if name != customBin {
				return nil, nil, errors.New("wrong binary: " + name)
			}
			return nil, nil, nil
		})
		env.svc.deps.Core = mgr
		if err := env.svc.CoreCheck(context.Background(), ""); err != nil {
			t.Fatalf("CoreCheck did not sync BinaryPath: %v", err)
		}
	})

	t.Run("applySubServerChange rolls back state on start/restart failure", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		origListen := st.Subscription.Server.Listen
		env.svcMgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{Name: sys.SubServerServiceName, Active: true, State: "active"}
		env.svcMgr.restartErr = errors.New("restart boom")
		env.svcMgr.reloadAlways = true

		if _, err := env.svc.SubServerSetPort(context.Background(), 49999); err == nil {
			t.Fatalf("expected error on sub-server restart failure")
		}
		after, _ := env.store.Load()
		if after.Subscription.Server.Listen != origListen {
			t.Fatalf("expected listen rolled back to %q, got %q", origListen, after.Subscription.Server.Listen)
		}
	})
}

type fakeCertSyncMgr struct {
	CertManager
	results []*cert.SyncResult
}

func (f *fakeCertSyncMgr) SyncAll(context.Context, *state.State, cert.SyncOptions) []*cert.SyncResult {
	return f.results
}

type fakeCoreRunnerFunc func(ctx context.Context, name string, args ...string) ([]byte, []byte, error)

func (f fakeCoreRunnerFunc) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	return f(ctx, name, args...)
}
