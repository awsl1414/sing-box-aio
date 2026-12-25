package service

import (
	"context"
	"errors"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestInitDefaultsKTLSOffUnlessExplicitlyEnabled(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.svc.deps.HostProber = func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
		return sys.HostInfo{
			Arch:           "amd64",
			PublicIPv4:     "203.0.113.10",
			PreferOutputIP: "v4",
			KTLSSupported:  true,
		}, nil
	}

	if _, err := env.svc.Init(ctx, InitOptions{SkipCoreInstall: true, ConfigPath: env.configPath, PortAvailable: func(string, int) bool { return true }}); err != nil {
		t.Fatalf("Init default failed: %v", err)
	}
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("Load state: %v", err)
	}
	if st.Server.KTLSEnabled {
		t.Fatalf("Init must keep KTLSEnabled=false by default even when host supports kTLS")
	}

	// 显式传 EnableKTLS=true 且宿主机支持时才开启。
	wantOn := true
	if _, err := env.svc.Init(ctx, InitOptions{Force: true, SkipCoreInstall: true, ConfigPath: env.configPath, EnableKTLS: &wantOn, PortAvailable: func(string, int) bool { return true }}); err != nil {
		t.Fatalf("Init with explicit EnableKTLS failed: %v", err)
	}
	st, _ = env.store.Load()
	if !st.Server.KTLSEnabled {
		t.Fatalf("Init with explicit EnableKTLS=true on kTLS-capable host should enable KTLSEnabled")
	}
}

func TestProtocolReadinessGateAndSetEnable(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)
	env.svc.deps.PortAvailable = func(string, int) bool { return true }

	// 1. 未配置的 3 个协议直接启用必须返回 protocol_not_ready 且不落盘 enabled=true。
	for _, name := range []string{"naive", "vmess_ws", "vless_httpupgrade_ech"} {
		_, err := env.svc.ProtoEnable(ctx, name)
		if err == nil {
			t.Fatalf("expected ProtoEnable(%s) to fail when not ready", name)
		}
		appErr := app.AsAppError(err)
		if appErr.Code != "protocol_not_ready" || appErr.ExitCode != app.ExitValidation {
			t.Fatalf("ProtoEnable(%s) err = (%s, %d), want (protocol_not_ready, %d)", name, appErr.Code, appErr.ExitCode, app.ExitValidation)
		}
		var rErr *ProtocolReadinessError
		if !errors.As(err, &rErr) {
			t.Fatalf("ProtoEnable(%s) error must wrap *ProtocolReadinessError", name)
		}
		if rErr.Report.Ready || len(rErr.Report.MissingItems) == 0 {
			t.Fatalf("unexpected readiness report: %+v", rErr.Report)
		}
	}

	st, _ := env.store.Load()
	if st.Protocols.Naive.Enabled || st.Protocols.VMessWS.Enabled || st.Protocols.VLESSHTTPUpgradeECH.Enabled {
		t.Fatalf("failed ProtoEnable must not flip Enabled to true")
	}

	// 2. ProtoList 返回就绪度与三态信息。
	list, err := env.svc.ProtoList(ctx)
	if err != nil {
		t.Fatalf("ProtoList: %v", err)
	}
	byName := map[string]ProtocolSummary{}
	for _, item := range list {
		byName[item.Name] = item
	}
	if !byName["tuic_v5"].Ready || byName["tuic_v5"].ReadinessStatus != string(protocol.ReadinessReady) {
		t.Fatalf("tuic_v5 should be ready: %+v", byName["tuic_v5"])
	}
	if byName["naive"].Ready || !byName["naive"].NeedsDomainCert || byName["naive"].ReadinessStatus != string(protocol.ReadinessNeedsConfig) {
		t.Fatalf("naive should be needs_config and needs_domain_cert: %+v", byName["naive"])
	}

	// 3. ProtoSetExtended 带 Enable=true 但条件仍不满足时拒绝且不保存。
	badTLS := true
	emptyCert := ""
	if _, err := env.svc.ProtoSetExtended(ctx, "vmess_ws", ProtoSetExtendedOptions{
		ProtoSetOptions: ProtoSetOptions{TLS: &badTLS, CertRef: &emptyCert},
		Enable:          true,
	}); err == nil || app.AsAppError(err).Code != "protocol_not_ready" {
		t.Fatalf("expected ProtoSetExtended(vmess_ws, Enable=true) without cert to return protocol_not_ready, got %v", err)
	}

	// 4. ProtoSetExtended 一步配置并启用 vmess_ws 成功。
	cdnHost := "example.com"
	certRef := "self_signed"
	if _, err := env.svc.ProtoSetExtended(ctx, "vmess_ws", ProtoSetExtendedOptions{
		ProtoSetOptions: ProtoSetOptions{TLS: &badTLS, CertRef: &certRef, CDNHost: &cdnHost},
		Enable:          true,
	}); err != nil {
		t.Fatalf("ProtoSetExtended(vmess_ws, Enable=true) failed: %v", err)
	}
	st, _ = env.store.Load()
	if !st.Protocols.VMessWS.Enabled || !st.Protocols.VMessWS.TLS || st.Protocols.VMessWS.CDNHost != "example.com" {
		t.Fatalf("expected vmess_ws configured and enabled, got %+v", st.Protocols.VMessWS)
	}
}
