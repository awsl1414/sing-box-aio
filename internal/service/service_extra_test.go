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
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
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
