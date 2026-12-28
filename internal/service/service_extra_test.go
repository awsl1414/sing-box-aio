package service

import (
	"context"
	"errors"
	"fmt"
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
		st.Server.OutputIPMode = "invalid"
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

	// TUIC extra_ports 增查删（固定 Hysteria2 跳跃段避免与 40001 偶发重叠）
	pinSt, _ := env.store.Load()
	pinSt.Protocols.Hysteria2.HopPorts = []string{"20001:20050"}
	if err := env.store.Save(pinSt); err != nil {
		t.Fatalf("pin hysteria2 hop_ports: %v", err)
	}
	if _, err := env.svc.ProtoEnable(ctx, "tuic_v5", ProtoEnableOptions{}); err != nil {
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

	// 规则集源切换与自定义规则增删改移动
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

	// WARP 注册、禁用与重新启用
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

	// SubServer / GitLab / Telegram 禁用
	if _, err := env.svc.SubServerDisable(ctx); err != nil {
		t.Fatalf("SubServerDisable: %v", err)
	}
	if err := env.svc.SubGitLabDisable(ctx); err != nil {
		t.Fatalf("SubGitLabDisable: %v", err)
	}
	if err := env.svc.SubTelegramDisable(ctx); err != nil {
		t.Fatalf("SubTelegramDisable: %v", err)
	}

	// NewWiredService 冒烟（不 panic）
	defSvc := NewWiredService(filepath.Join(t.TempDir(), "state.json"))
	if defSvc == nil {
		t.Fatalf("NewWiredService returned nil")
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

	// isManagedPurgeDir 仅放行受管子目录，保护系统目录与外部路径
	for _, danger := range []string{"/", "/etc", "/var/lib", "/tmp", os.TempDir(), env.cacheDir} {
		if env.svc.isManagedPurgeDir(danger, env.certDir) {
			t.Fatalf("expected %q to be protected", danger)
		}
	}
	if !env.svc.isManagedPurgeDir(env.certDir, env.certDir) {
		t.Fatalf("expected %q to be removable", env.certDir)
	}
	if !env.svc.isManagedPurgeDir(app.DefaultRulesetCacheDir, env.certDir) {
		t.Fatalf("expected %q to be removable", app.DefaultRulesetCacheDir)
	}
	if !env.svc.isManagedPurgeDir(app.DefaultDashboardDir, env.certDir) {
		t.Fatalf("expected %q to be removable", app.DefaultDashboardDir)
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
	t.Run("Init rejects occupied or colliding ports without side effects and honors explicit AutoResolvePorts", func(t *testing.T) {
		// 默认 AutoResolvePorts=false 且 443 被占用：返回 port_in_use + *InitPortConflictError，且不写 state.json。
		// 建议端口必须为 10000..60000 范围内的真随机高端口，不再固定顺序回退至 14443。
		env := newTestEnv(t, false)
		portAvail := func(network string, port int) bool {
			return !(network == "tcp" && port == 443)
		}
		suggestedSet := make(map[int]struct{})
		for range 12 {
			checked, err := env.svc.CheckInitPorts(context.Background(), InitOptions{
				PortAvailable: portAvail,
			})
			if err != nil {
				t.Fatalf("CheckInitPorts failed: %v", err)
			}
			if len(checked) != 1 || checked[0].Target != "vless_reality" || checked[0].Port != 443 || checked[0].Reason != InitPortConflictHostInUse {
				t.Fatalf("unexpected CheckInitPorts result: %+v", checked)
			}
			sp := checked[0].SuggestedPort
			if sp < state.RandomPortMin || sp > state.RandomPortMax || state.IsReservedPort(sp) {
				t.Fatalf("expected SuggestedPort in non-reserved %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, sp)
			}
			suggestedSet[sp] = struct{}{}
		}
		if len(suggestedSet) < 2 {
			t.Fatalf("expected random SuggestedPort values across repeated checks, got %v", suggestedSet)
		}

		_, err := env.svc.Init(context.Background(), InitOptions{
			ConfigPath:      env.configPath,
			SelfSignSNI:     "init.example.com",
			SkipCoreInstall: true,
			PortAvailable:   portAvail,
		})
		if err == nil {
			t.Fatal("expected Init to fail with port_in_use when 443 is busy and AutoResolvePorts is false")
		}
		if gotCode := app.AsAppError(err).Code; gotCode != "port_in_use" {
			t.Fatalf("expected error code port_in_use, got %q (%v)", gotCode, err)
		}
		if gotExit := app.ExitCodeOf(err); gotExit != app.ExitValidation {
			t.Fatalf("expected ExitValidation (%d), got %d", app.ExitValidation, gotExit)
		}
		var conflictErr *InitPortConflictError
		if !errors.As(err, &conflictErr) || len(conflictErr.Conflicts) != 1 {
			t.Fatalf("expected *InitPortConflictError with 1 conflict, got %v (%+v)", err, conflictErr)
		}
		suggested := conflictErr.Conflicts[0].SuggestedPort
		if suggested < state.RandomPortMin || suggested > state.RandomPortMax {
			t.Fatalf("expected random SuggestedPort in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, suggested)
		}
		if _, statErr := os.Stat(env.store.Path()); !os.IsNotExist(statErr) {
			t.Fatalf("expected state.json NOT to be created on conflict, statErr=%v", statErr)
		}

		// 未显式指定 hysteria2 / anytls / sub-server 时，即便随机高端口偶遇被占区间也应自动重抽避开，不报假冲突。
		envAuto := newTestEnv(t, false)
		autoRes, err := envAuto.svc.Init(context.Background(), InitOptions{
			ConfigPath:      envAuto.configPath,
			SkipCoreInstall: true,
			PortAvailable: func(network string, port int) bool {
				return !(port >= 15000 && port <= 25000)
			},
		})
		if err != nil {
			t.Fatalf("expected unspecified random defaults to dodge busy range 15000..25000, got %v", err)
		}
		if len(autoRes.Warnings) != 0 {
			t.Fatalf("expected zero conflict warnings when auto-picking free random ports, got %v", autoRes.Warnings)
		}
		autoSt, err := envAuto.store.Load()
		if err != nil {
			t.Fatalf("load auto state: %v", err)
		}
		for name, p := range map[string]int{
			"hysteria2": autoSt.Protocols.Hysteria2.Port,
			"anytls":    autoSt.Protocols.AnyTLS.Port,
			"sub":       parseListenPort(autoSt.Subscription.Server.Listen),
		} {
			if p >= 15000 && p <= 25000 {
				t.Fatalf("%s picked busy port %d", name, p)
			}
		}

		// 显式指定被占用端口（hysteria2 / anytls / sub-server）必须全部严格拦截。
		envMulti := newTestEnv(t, false)
		_, err = envMulti.svc.Init(context.Background(), InitOptions{
			ConfigPath:      envMulti.configPath,
			HY2Port:         18443,
			AnyTLSPort:      28443,
			SubPort:         39481,
			SkipCoreInstall: true,
			PortAvailable: func(network string, port int) bool {
				if network == "udp" && port == 18443 {
					return false
				}
				if network == "tcp" && (port == 28443 || port == 39481) {
					return false
				}
				return true
			},
		})
		var multiErr *InitPortConflictError
		if !errors.As(err, &multiErr) || len(multiErr.Conflicts) != 3 {
			t.Fatalf("expected 3 conflicts (hysteria2, anytls, sub-server), got err=%v conflicts=%+v", err, multiErr)
		}
		for _, c := range multiErr.Conflicts {
			if c.SuggestedPort < state.RandomPortMin || c.SuggestedPort > state.RandomPortMax {
				t.Fatalf("expected random SuggestedPort for %s, got %d", c.Target, c.SuggestedPort)
			}
		}
		if _, statErr := os.Stat(envMulti.store.Path()); !os.IsNotExist(statErr) {
			t.Fatalf("expected state.json NOT to be created on multi-port conflict, statErr=%v", statErr)
		}

		// 内部同传输层互撞（VLESSPort == AnyTLSPort）必须标记 internal_conflict 并给出互不重叠的建议端口。
		envCollide := newTestEnv(t, false)
		_, err = envCollide.svc.Init(context.Background(), InitOptions{
			ConfigPath:      envCollide.configPath,
			VLESSPort:       25555,
			AnyTLSPort:      25555,
			SkipCoreInstall: true,
			PortAvailable:   func(string, int) bool { return true },
		})
		var collideErr *InitPortConflictError
		if !errors.As(err, &collideErr) || len(collideErr.Conflicts) != 1 || collideErr.Conflicts[0].Reason != InitPortConflictInternal {
			t.Fatalf("expected internal_conflict for colliding TCP ports, got err=%v conflicts=%+v", err, collideErr)
		}
		if collideErr.Conflicts[0].SuggestedPort == 25555 || collideErr.Conflicts[0].SuggestedPort < state.RandomPortMin || collideErr.Conflicts[0].SuggestedPort > state.RandomPortMax {
			t.Fatalf("expected distinct free random SuggestedPort, got %+v", collideErr.Conflicts[0])
		}

		// 显式传入被占用端口且 AutoResolvePorts=false 同样拦截。
		envBusyExplicit := newTestEnv(t, false)
		if _, err := envBusyExplicit.svc.Init(context.Background(), InitOptions{
			ConfigPath:      envBusyExplicit.configPath,
			VLESSPort:       24443,
			SkipCoreInstall: true,
			PortAvailable:   func(string, int) bool { return false },
		}); err == nil || app.AsAppError(err).Code != "port_in_use" && app.AsAppError(err).Code != "no_available_port" {
			t.Fatalf("expected occupied explicit VLESSPort to fail, got %v", err)
		}

		// 显式授权 AutoResolvePorts=true 时按随机建议端口成功初始化，确保 HopPorts 不覆盖 HY2 端口，并记录 Warnings。
		res, err := env.svc.Init(context.Background(), InitOptions{
			ConfigPath:       env.configPath,
			SelfSignSNI:      "init.example.com",
			HY2Port:          31234,
			SkipCoreInstall:  true,
			AutoResolvePorts: true,
			PortAvailable: func(network string, port int) bool {
				return !(network == "tcp" && port == 443) && !(network == "udp" && port == 31234)
			},
		})
		if err != nil {
			t.Fatalf("Init with AutoResolvePorts=true failed: %v", err)
		}
		st, err := env.store.Load()
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if len(st.Certificates.SelfSigned.PubKeySHA256) != 44 {
			t.Fatalf("expected 44-char base64 PubKeySHA256, got %q", st.Certificates.SelfSigned.PubKeySHA256)
		}
		if st.Protocols.VLESSReality.Port < state.RandomPortMin || st.Protocols.VLESSReality.Port > state.RandomPortMax {
			t.Fatalf("expected resolved VLESS port in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, st.Protocols.VLESSReality.Port)
		}
		if st.Protocols.Hysteria2.Port < state.RandomPortMin || st.Protocols.Hysteria2.Port > state.RandomPortMax || st.Protocols.Hysteria2.Port == 31234 {
			t.Fatalf("expected resolved HY2 port free and in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, st.Protocols.Hysteria2.Port)
		}
		for _, spec := range st.Protocols.Hysteria2.HopPorts {
			from, to, parseErr := sys.ParsePortRange(spec)
			if parseErr != nil {
				t.Fatalf("invalid hop range %q: %v", spec, parseErr)
			}
			if st.Protocols.Hysteria2.Port >= from && st.Protocols.Hysteria2.Port <= to {
				t.Fatalf("resolved HY2 port %d overlaps hop range %q", st.Protocols.Hysteria2.Port, spec)
			}
		}
		wantPortStr := fmt.Sprintf("%d", st.Protocols.VLESSReality.Port)
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], wantPortStr) || !strings.Contains(res.Warnings[0], "授权") {
			t.Fatalf("expected explicit port adjustment warning containing %s, got %v", wantPortStr, res.Warnings)
		}

		// 显式指定全部空闲端口直接成功且无冲突警告。
		env2 := newTestEnv(t, false)
		res2, err := env2.svc.Init(context.Background(), InitOptions{
			ConfigPath:      env2.configPath,
			VLESSPort:       24443,
			HY2Port:         24444,
			AnyTLSPort:      24445,
			SubPort:         40446,
			SkipCoreInstall: true,
			PortAvailable:   func(string, int) bool { return true },
		})
		if err != nil {
			t.Fatalf("Init explicit free ports failed: %v", err)
		}
		if len(res2.Warnings) != 0 {
			t.Fatalf("expected no port warnings for free explicit ports, got %v", res2.Warnings)
		}
		st2, _ := env2.store.Load()
		if st2.Protocols.VLESSReality.Port != 24443 ||
			st2.Protocols.Hysteria2.Port != 24444 ||
			st2.Protocols.AnyTLS.Port != 24445 ||
			st2.Subscription.Server.Listen != "0.0.0.0:40446" {
			t.Fatalf("explicit ports not persisted properly: vless=%d hy2=%d anytls=%d sub=%s",
				st2.Protocols.VLESSReality.Port, st2.Protocols.Hysteria2.Port, st2.Protocols.AnyTLS.Port, st2.Subscription.Server.Listen)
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

	t.Run("CertReload with tag and cert_ref sub-server binding", func(t *testing.T) {
		env := newTestEnv(t, true)
		ctx := context.Background()
		if _, err := env.svc.CertReload(ctx, "missing-tag"); app.ExitCodeOf(err) != app.ExitNotFound {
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

		env.svcMgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{
			Name:    sys.SubServerServiceName,
			Active:  true,
			Enabled: true,
			State:   "active",
			PID:     200,
		}
		env.svcMgr.actions = nil
		res, err := env.svc.CertReload(ctx, "sub-only-cert")
		if err != nil {
			t.Fatalf("CertReload sub-only-cert failed: %v", err)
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

	t.Run("ProtoSet auto-generates ECH keypair", func(t *testing.T) {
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
		if _, err := env.svc.ProtoSet(context.Background(), "vless_httpupgrade_ech", ProtoSetOptions{
			ECHEnabled: &on,
		}); err != nil {
			t.Fatalf("ProtoSet ECH (existing key) failed: %v", err)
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
