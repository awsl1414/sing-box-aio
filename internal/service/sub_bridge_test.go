package service

import (
	"context"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestDefaultSubscriptionRendererAndWiredService(t *testing.T) {
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Subscription.Server.PublicURL = "https://sub.example.com"

	var r DefaultSubscriptionRenderer
	bundle, err := r.RenderBundle(context.Background(), st)
	if err != nil {
		t.Fatalf("RenderBundle failed: %v", err)
	}
	if len(bundle.SingBoxJSON) == 0 || len(bundle.MihomoYAML) == 0 {
		t.Fatalf("expected non-empty sing-box and mihomo payloads")
	}
	if bundle.URIsBase64 == "" || bundle.URIsText == "" {
		t.Fatalf("expected non-empty uri/base64 payloads")
	}
	if !strings.HasPrefix(bundle.BaseURL, "https://sub.example.com/sub/") {
		t.Fatalf("unexpected BaseURL: %q", bundle.BaseURL)
	}
	if len(bundle.Files) < 3 {
		t.Fatalf("expected >= 3 GitLab files, got %d", len(bundle.Files))
	}
	if _, err := r.RenderBundle(context.Background(), nil); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for nil state, got %d", app.ExitCodeOf(err))
	}

	wired := NewWiredService(env.store.Path())
	if wired == nil || wired.deps.SubRenderer == nil || wired.deps.SubRefresher == nil {
		t.Fatalf("NewWiredService did not wire default renderer and refresher")
	}
}

func TestSubServerReloadRefresher(t *testing.T) {
	mgr := newFakeServiceManager()
	refresher := subServerReloadRefresher{svcMgr: mgr}
	st, _ := state.DefaultState()

	// 未激活时跳过 reload
	st.Subscription.Server.Enabled = true
	if err := refresher.Refresh(context.Background(), st); err != nil {
		t.Fatalf("unexpected error when inactive: %v", err)
	}
	if len(mgr.actions) != 0 {
		t.Fatalf("expected no reload action when inactive, got %v", mgr.actions)
	}

	// 激活后触发 reload
	mgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{Name: sys.SubServerServiceName, Active: true, State: "active"}
	if err := refresher.Refresh(context.Background(), st); err != nil {
		t.Fatalf("unexpected error when active: %v", err)
	}
	if len(mgr.actions) != 1 || mgr.actions[0] != "reload:"+sys.SubServerServiceName {
		t.Fatalf("expected reload action, got %v", mgr.actions)
	}

	// 禁用时跳过
	mgr.actions = nil
	st.Subscription.Server.Enabled = false
	if err := refresher.Refresh(context.Background(), st); err != nil {
		t.Fatalf("unexpected error when disabled: %v", err)
	}
	if len(mgr.actions) != 0 {
		t.Fatalf("expected no action when disabled, got %v", mgr.actions)
	}
}

func TestSubServerSetTLS(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	// cert_ref 缺少标签
	if _, err := env.svc.SubServerSetTLS(ctx, "cert_ref", "", ""); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for empty cert_ref, got %d", app.ExitCodeOf(err))
	}
	// 无效模式
	if _, err := env.svc.SubServerSetTLS(ctx, "bogus", "", ""); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for invalid tls_mode, got %d", app.ExitCodeOf(err))
	}

	// 准备托管证书引用
	st, _ := env.store.Load()
	st.Certificates.Managed = append(st.Certificates.Managed, state.ManagedCert{
		Tag:        "edge-cert",
		SourceType: "local",
		Mode:       "copy",
		CertPath:   st.Certificates.SelfSigned.CertPath,
		KeyPath:    st.Certificates.SelfSigned.KeyPath,
	})
	_ = env.store.Save(st)

	res, err := env.svc.SubServerSetTLS(ctx, "cert_ref", "edge-cert", "https://sub.test")
	if err != nil {
		t.Fatalf("SubServerSetTLS cert_ref failed: %v", err)
	}
	if res.Config.TLSMode != "cert_ref" || res.Config.CertRef != "edge-cert" || res.Config.PublicURL != "https://sub.test" {
		t.Fatalf("unexpected subserver config: %+v", res.Config)
	}

	// 切回 behind_proxy 清空 cert_ref
	res, err = env.svc.SubServerSetTLS(ctx, "behind_proxy", "", "https://proxy.test")
	if err != nil {
		t.Fatalf("SubServerSetTLS behind_proxy failed: %v", err)
	}
	if res.Config.TLSMode != "behind_proxy" || res.Config.CertRef != "" {
		t.Fatalf("expected cert_ref cleared, got %+v", res.Config)
	}
}

func TestProtoSetAndResetAll(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()

	str := func(v string) *string { return &v }
	num := func(v int) *int { return &v }
	flag := func(v bool) *bool { return &v }

	// 固定初始 Hysteria2 跳跃段，避免随机高位区间与下方测试端口 48444 偶发重叠。
	initSt, _ := env.store.Load()
	initSt.Protocols.Hysteria2.HopPorts = []string{"20001:20050"}
	if err := env.store.Save(initSt); err != nil {
		t.Fatalf("pin hysteria2 hop_ports: %v", err)
	}

	// 覆盖 8 协议扩展字段
	cases := []struct {
		name string
		opts ProtoSetOptions
	}{
		{"vless_reality", ProtoSetOptions{Port: num(1443), SNI: str("www.apple.com"), UUID: str("11111111-1111-4111-8111-111111111111")}},
		{"hysteria2", ProtoSetOptions{Port: num(18444), ObfsType: str("gecko"), ObfsPassword: str("obfs-pw"), BBRProfile: str("standard"), HopIntervalMax: str("45s"), Password: str("hy2-pw")}},
		{"anytls", ProtoSetOptions{Port: num(28444), Password: str("anytls-pw")}},
		{"tuic_v5", ProtoSetOptions{Port: num(38444), UUID: str("22222222-2222-4222-8222-222222222222"), Password: str("tuic-pw")}},
		{"vmess_ws", ProtoSetOptions{Port: num(8081), Path: str("/vws"), TLS: flag(true), CDNHost: str("cdn.example.com"), CDNAddresses: &[]string{"1.1.1.1"}, UUID: str("33333333-3333-4333-8333-333333333333")}},
		{"naive", ProtoSetOptions{Port: num(48444), QUIC: flag(true), Username: str("alice"), Password: str("naive-pw")}},
		{"shadowtls_ss2022", ProtoSetOptions{Port: num(58444), SNI: str("www.microsoft.com"), SSMethod: str("2022-blake3-aes-128-gcm"), STLSPassword: str("stls-pw"), SSPassword: str("ss-pw")}},
		{"vless_httpupgrade_ech", ProtoSetOptions{Port: num(2083), Path: str("/ehu"), ECHEnabled: flag(true), CDNHost: str("ech.example.com"), CDNAddresses: &[]string{"cloudflare-ech.com"}, UUID: str("44444444-4444-4444-8444-444444444444")}},
	}
	for _, tc := range cases {
		if _, err := env.svc.ProtoSet(ctx, tc.name, tc.opts); err != nil {
			t.Fatalf("ProtoSet(%s) failed: %v", tc.name, err)
		}
	}

	st, _ := env.store.Load()
	if st.Protocols.VLESSReality.UUID != "11111111-1111-4111-8111-111111111111" ||
		st.Protocols.Naive.Username != "alice" ||
		st.Protocols.ShadowTLSSS2022.STLSPassword != "stls-pw" ||
		st.Protocols.ShadowTLSSS2022.SSPassword != "ss-pw" ||
		st.Protocols.Hysteria2.Password != "hy2-pw" {
		t.Fatalf("extended proto fields not persisted properly")
	}

	// 未知协议与非法端口
	if _, err := env.svc.ProtoSet(ctx, "unknown", ProtoSetOptions{}); app.ExitCodeOf(err) != app.ExitNotFound {
		t.Fatalf("expected ExitNotFound for unknown proto, got %d", app.ExitCodeOf(err))
	}
	if _, err := env.svc.ProtoSet(ctx, "anytls", ProtoSetOptions{Port: num(99999)}); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for invalid port, got %d", app.ExitCodeOf(err))
	}

	// 批量重置凭据
	prevUUID := st.Protocols.VLESSReality.UUID
	resetRes, err := env.svc.ProtoResetAll(ctx)
	if err != nil {
		t.Fatalf("ProtoResetAll failed: %v", err)
	}
	if len(resetRes.Protocols) != 8 {
		t.Fatalf("expected 8 protocols reset, got %d", len(resetRes.Protocols))
	}
	afterSt, _ := env.store.Load()
	if afterSt.Protocols.VLESSReality.UUID == prevUUID {
		t.Fatalf("expected VLESS Reality UUID to change after ProtoResetAll")
	}
}

func TestResolveSubscriptionURLWildcardFallback(t *testing.T) {
	st, _ := state.DefaultState()
	st.Subscription.Server.Token = "tok123"
	st.Subscription.Server.PublicURL = ""
	st.Subscription.Server.TLSMode = "none"
	st.Server.IPv4 = "203.0.113.5"
	st.Server.IPv6 = "2001:db8::5"
	st.Server.OutputIPMode = "v4"

	for _, listen := range []string{"0.0.0.0:39481", ":39481", "[::]:39481"} {
		st.Subscription.Server.Listen = listen
		if got := ResolveSubscriptionURL(st); got != "http://203.0.113.5:39481/sub/tok123" {
			t.Fatalf("listen=%s got %q, want http://203.0.113.5:39481/sub/tok123", listen, got)
		}
	}

	st.Server.OutputIPMode = "v6"
	st.Subscription.Server.TLSMode = "cert_ref"
	st.Subscription.Server.Listen = "0.0.0.0:39481"
	if got := ResolveSubscriptionURL(st); got != "https://[2001:db8::5]:39481/sub/tok123" {
		t.Fatalf("prefer v6 got %q, want https://[2001:db8::5]:39481/sub/tok123", got)
	}

	st.Subscription.Server.PublicURL = "https://sub.example.com/"
	if got := ResolveSubscriptionURL(st); got != "https://sub.example.com/sub/tok123" {
		t.Fatalf("explicit public_url got %q", got)
	}

	// OutputIPMode=auto 下回退首选公网 IP（双栈优先 v4，纯 v6 回落 v6）
	st.Subscription.Server.PublicURL = ""
	st.Subscription.Server.TLSMode = "none"
	st.Subscription.Server.Listen = ":45935"
	st.Server.OutputIPMode = state.OutputIPModeAuto
	if got := ResolveSubscriptionURL(st); got != "http://203.0.113.5:45935/sub/tok123" {
		t.Fatalf("auto dual-stack got %q, want http://203.0.113.5:45935/sub/tok123", got)
	}
	st.Server.IPv4 = ""
	if got := ResolveSubscriptionURL(st); got != "http://[2001:db8::5]:45935/sub/tok123" {
		t.Fatalf("auto v6-only got %q, want http://[2001:db8::5]:45935/sub/tok123", got)
	}
}

func TestDefaultSubscriptionRendererIncludesV4Artifacts(t *testing.T) {
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Server.IPv4 = "203.0.113.10"
	st.Server.IPv6 = "2001:db8::10"
	st.Server.OutputIPMode = state.OutputIPModeBoth
	st.Server.ClientIPv6 = state.ClientIPv6True
	st.Subscription.Server.PublicURL = "https://sub.example.com"

	var r DefaultSubscriptionRenderer
	bundle, err := r.RenderBundle(context.Background(), st)
	if err != nil {
		t.Fatalf("RenderBundle: %v", err)
	}
	byPath := make(map[string]string, len(bundle.Files))
	for _, f := range bundle.Files {
		byPath[f.Path] = f.Content
	}
	for _, name := range []string{"sing-box.json", "mihomo.yaml", "sub.txt", "links.txt", "sing-box-v4.json", "mihomo-v4.yaml", "sub-v4.txt", "links-v4.txt"} {
		if strings.TrimSpace(byPath[name]) == "" {
			t.Fatalf("expected non-empty bundle file %q, got keys=%v", name, len(byPath))
		}
	}
	if strings.Contains(byPath["links-v4.txt"], "2001:db8::10") || !strings.Contains(byPath["links-v4.txt"], "203.0.113.10") {
		t.Fatalf("links-v4.txt must be IPv4-only:\n%s", byPath["links-v4.txt"])
	}
	if !strings.Contains(byPath["mihomo-v4.yaml"], "ipv6: false") {
		t.Fatalf("mihomo-v4.yaml must disable ipv6:\n%s", byPath["mihomo-v4.yaml"])
	}
	if strings.Contains(byPath["sing-box-v4.json"], "fdfe:dcba:9876::1/126") {
		t.Fatalf("sing-box-v4.json must omit IPv6 TUN address")
	}
	if !strings.Contains(byPath["links.txt"], "2001:db8::10") {
		t.Fatalf("primary links.txt should keep dual-stack IPv6 node")
	}
}
