package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func TestCertSyncSummaryAggregatesErrorsAndAlertErrors(t *testing.T) {
	t.Run("all success returns non-persistent ok", func(t *testing.T) {
		report := &service.CertSyncReport{
			Results: []*cert.SyncResult{
				{Tag: "c1", Changed: true},
				{Tag: "c2", Skipped: true},
			},
			Reloaded: true,
		}
		summary, kind, persistent, err := summarizeCertSyncReport(report, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if kind != noticeOK || persistent {
			t.Fatalf("expected non-persistent noticeOK, got kind=%v persistent=%v", kind, persistent)
		}
		for _, want := range []string{"更新 1 张", "跳过/未变更 1 张", "已重载生效"} {
			if !strings.Contains(summary, want) {
				t.Errorf("summary %q missing %q", summary, want)
			}
		}
	})

	t.Run("multiple failures and alert errors all preserved persistently", func(t *testing.T) {
		report := &service.CertSyncReport{
			Results: []*cert.SyncResult{
				{Tag: "ok-cert", Changed: true},
				{Tag: "skip-cert", Skipped: true},
				{Tag: "fail-a", Err: errors.New("boom-a"), ErrorMessage: "证书 A 拉取超时"},
				{Tag: "fail-b", Err: errors.New("NotBefore 超过 5 分钟偏移")},
			},
			AlertErrors: []string{"Telegram 发送失败", "Webhook HTTP 502"},
		}
		summary, kind, persistent, err := summarizeCertSyncReport(report, errors.New("reload failed"))
		if err != nil {
			t.Fatalf("expected aggregated err in summary instead of raw err, got %v", err)
		}
		if kind != noticeErr || !persistent {
			t.Fatalf("expected persistent noticeErr, got kind=%v persistent=%v", kind, persistent)
		}
		for _, want := range []string{
			"更新 1 张",
			"跳过/未变更 1 张",
			"失败 2 张",
			"fail-a: 证书 A 拉取超时",
			"fail-b: NotBefore 超过 5 分钟偏移",
			"Telegram 发送失败",
			"Webhook HTTP 502",
			"reload failed",
		} {
			if !strings.Contains(summary, want) {
				t.Errorf("summary missing %q:\n%s", want, summary)
			}
		}
	})

	t.Run("only alert errors upgrades to persistent warn", func(t *testing.T) {
		report := &service.CertSyncReport{
			Results: []*cert.SyncResult{
				{Tag: "ok-cert", Changed: true},
			},
			AlertErrors: []string{"Telegram 超时"},
		}
		summary, kind, persistent, err := summarizeCertSyncReport(report, nil)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if kind != noticeWarn || !persistent {
			t.Fatalf("expected persistent noticeWarn, got kind=%v persistent=%v", kind, persistent)
		}
		if !strings.Contains(summary, "Telegram 超时") {
			t.Errorf("summary missing alert error: %q", summary)
		}
	})

	t.Run("nil report with syncErr returns raw error", func(t *testing.T) {
		wantErr := errors.New("tag not found")
		_, kind, _, err := summarizeCertSyncReport(nil, wantErr)
		if !errors.Is(err, wantErr) || kind != noticeErr {
			t.Fatalf("expected raw err %v with noticeErr, got err=%v kind=%v", wantErr, err, kind)
		}
	})
}

func TestCertProviderAddOriginCAAndTagValidation(t *testing.T) {
	t.Run("cloudflare_origin_ca clears acme fields and keeps data_directory and rsa-4096", func(t *testing.T) {
		p := buildCertProvider(
			" cf-origin ",
			"cloudflare_origin_ca",
			"example.com, *.example.com",
			"rsa-4096",
			"http01",
			"admin@example.com",
			" /var/lib/sing-box/certs ",
			"cloudflare",
			"dns-tok",
			" origin-key ",
		)
		if p.Tag != "cf-origin" {
			t.Fatalf("Tag = %q", p.Tag)
		}
		if p.Challenge != "" || p.Email != "" || p.DNSProvider != "" || p.DNSAPIToken != "" {
			t.Fatalf("expected ACME fields cleared for cloudflare_origin_ca, got %+v", p)
		}
		if p.DataDirectory != "/var/lib/sing-box/certs" {
			t.Fatalf("DataDirectory = %q, want /var/lib/sing-box/certs", p.DataDirectory)
		}
		if p.KeyType != "rsa-4096" {
			t.Fatalf("KeyType = %q, want rsa-4096", p.KeyType)
		}
		if p.OriginCAKey != "origin-key" {
			t.Fatalf("OriginCAKey = %q, want origin-key", p.OriginCAKey)
		}
	})

	t.Run("acme http01 clears dns01 and origin ca fields", func(t *testing.T) {
		p := buildCertProvider(
			"acme-main",
			"acme",
			"example.com",
			"ecdsa-p256",
			"http01",
			"ops@example.com",
			"/data/acme",
			"cloudflare",
			"dns-tok",
			"origin-key",
		)
		if p.Challenge != "http01" || p.Email != "ops@example.com" || p.DataDirectory != "/data/acme" {
			t.Fatalf("unexpected ACME fields: %+v", p)
		}
		if p.DNSProvider != "" || p.DNSAPIToken != "" || p.OriginCAKey != "" {
			t.Fatalf("expected non-http01 fields cleared, got %+v", p)
		}
	})

	t.Run("form exposes rsa-4096 and DataDirectory under Origin CA", func(t *testing.T) {
		statePath, svc, _, _ := newTestFixture(t, true)
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
		m.openCertProviderAddForm()
		if m.form == nil {
			t.Fatal("expected form opened")
		}
		// Switch pType (group 0, field 1) to cloudflare_origin_ca.
		m, _ = clickZoneCenter(t, m, "form:select:0:1:1")
		out := stripDesignANSI(m.View().Content)
		for _, want := range []string{"rsa-4096", "证书数据目录", "Origin CA"} {
			if !strings.Contains(out, want) {
				t.Errorf("Origin CA provider form missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("validateCertTagInput rejects reserved and invalid tags", func(t *testing.T) {
		for _, bad := range []string{"", "self_signed", "SELF_SIGNED", "a/b", "..", "has space", "bad\\tag"} {
			if err := validateCertTagInput(bad); err == nil {
				t.Errorf("expected validateCertTagInput(%q) to fail", bad)
			}
		}
		for _, good := range []string{"acme-main", "cf_origin.1", "edge-tls"} {
			if err := validateCertTagInput(good); err != nil {
				t.Errorf("expected validateCertTagInput(%q) to pass, got %v", good, err)
			}
		}
	})
}

func TestConfirmCertRemoveDistinguishesEnabledAndBoundTargets(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	t.Run("only disabled bound targets does not trigger force remove", func(t *testing.T) {
		c := cert.CertStatus{
			Tag:            "ref-cert",
			Kind:           "managed",
			Mode:           "reference",
			BoundTargets:   []string{"anytls"},
			EnabledTargets: nil,
		}
		m.confirmCertRemove(c)
		if m.form == nil || m.form.kind != formKindConfirm {
			t.Fatal("expected confirm dialog")
		}
		if strings.Contains(m.form.title, "强制解除") || strings.Contains(m.form.confirmYes, "强制") {
			t.Fatalf("did not expect force remove for disabled-only binding: title=%q yes=%q", m.form.title, m.form.confirmYes)
		}
		for _, want := range []string{"保留外部原文件", "自动清理已禁用协议的残留引用", "sub-server"} {
			if !strings.Contains(m.form.confirmDesc, want) {
				t.Errorf("confirmDesc missing %q: %s", want, m.form.confirmDesc)
			}
		}
	})

	t.Run("enabled target triggers force remove and copy mode mentions file deletion", func(t *testing.T) {
		c := cert.CertStatus{
			Tag:            "copy-cert",
			Kind:           "managed",
			Mode:           "copy",
			BoundTargets:   []string{"hysteria2", "sub-server"},
			EnabledTargets: []string{"hysteria2"},
		}
		m.confirmCertRemove(c)
		if m.form == nil || m.form.kind != formKindConfirm {
			t.Fatal("expected confirm dialog")
		}
		if !strings.Contains(m.form.title, "强制解除") {
			t.Fatalf("expected force remove title, got %q", m.form.title)
		}
		for _, want := range []string{"将删除托管目录内证书文件", "自动清理已禁用协议的残留引用", "sub-server"} {
			if !strings.Contains(m.form.confirmDesc, want) {
				t.Errorf("confirmDesc missing %q: %s", want, m.form.confirmDesc)
			}
		}
	})
}

func TestCertContextAndDetailsForProviderAndManaged(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	providerCert := cert.CertStatus{
		Tag:          "acme-prod",
		Kind:         "provider",
		ProviderType: "acme",
		Domains:      []string{"example.com"},
	}
	ctxText := m.certContext(providerCert)
	if strings.Contains(ctxText, "剩余 0 天") {
		t.Fatalf("provider certContext must not show '剩余 0 天': %q", ctxText)
	}
	if !strings.Contains(ctxText, "托管自动签发/续期") {
		t.Fatalf("provider certContext missing '托管自动签发/续期': %q", ctxText)
	}

	notAfter := time.Date(2027, 6, 15, 12, 30, 0, 0, time.UTC)
	managedCert := cert.CertStatus{
		Tag:           "edge-copy",
		Kind:          "managed",
		SourceType:    "s3",
		Mode:          "copy",
		NotAfter:      notAfter,
		DaysRemaining: 120,
		KeyAlgorithm:  "ECDSA P-256",
	}
	m.certs = []cert.CertStatus{managedCert, providerCert}
	m.certCursor = 0
	out := stripDesignANSI(m.renderCerts(120))
	for _, want := range []string{"管理模式", "托管复制 (copy)", "精确过期时间", "2027-06-15"} {
		if !strings.Contains(out, want) {
			t.Errorf("certs detail view missing %q:\n%s", want, out)
		}
	}

	m.openCertBindForm("acme-prod")
	if m.form == nil || m.form.kind != formKindStandard {
		t.Fatal("expected cert bind form")
	}
	if !strings.Contains(m.form.hint, "sub-server") || !strings.Contains(m.form.hint, "Ed25519") {
		t.Errorf("cert bind hint missing sub-server/Ed25519 note: %q", m.form.hint)
	}
	bindView := stripDesignANSI(m.form.form.View())
	if !strings.Contains(bindView, "acme-prod（自动/acme）") || !strings.Contains(bindView, "edge-copy（托管/s3）") {
		t.Errorf("cert bind form should use select showing cert types:\n%s", bindView)
	}
}

func TestValidRuleOutboundOptionsAndCustomRuleAddForm(t *testing.T) {
	baseState, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState failed: %v", err)
	}
	baseState.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "ext-sg", Type: "socks", Server: "127.0.0.1", ServerPort: 1080},
	}

	for _, warpEnabled := range []bool{false, true} {
		for _, preset := range []string{routing.PresetMinimal, routing.PresetBalanced, routing.PresetFull} {
			for _, blockAds := range []bool{false, true} {
				st := baseState
				st.Routing.WARP.Enabled = warpEnabled
				st.Routing.ClientProfile.Preset = preset
				st.Routing.ClientProfile.BlockAds = blockAds
				for _, scope := range []string{routing.ScopeBoth, routing.ScopeServer, routing.ScopeClient} {
					opts := validRuleOutboundOptions(st, scope)
					if len(opts) == 0 {
						t.Fatalf("empty options for scope=%s warp=%v preset=%s ads=%v", scope, warpEnabled, preset, blockAds)
					}
					seen := make(map[string]bool, len(opts))
					for _, opt := range opts {
						if seen[opt.Value] {
							t.Errorf("duplicate option %q for scope=%s", opt.Value, scope)
						}
						seen[opt.Value] = true
						if !routing.IsValidOutbound(st, scope, opt.Value) {
							t.Errorf("option %q invalid for scope=%s warp=%v preset=%s ads=%v", opt.Value, scope, warpEnabled, preset, blockAds)
						}
					}
					if scope == routing.ScopeBoth {
						if seen[routing.OutboundProxy] || seen[routing.OutboundWARP] || seen["ext-sg"] {
							t.Errorf("both scope must only contain direct/block/reject, got %v", seen)
						}
					}
					if scope == routing.ScopeServer {
						if seen[routing.OutboundWARP] != warpEnabled {
							t.Errorf("server scope warp presence=%v, want %v", seen[routing.OutboundWARP], warpEnabled)
						}
						if !seen["ext-sg"] {
							t.Errorf("server scope missing external outbound ext-sg")
						}
					}
					if scope == routing.ScopeClient && !seen[routing.OutboundProxy] {
						t.Errorf("client scope missing proxy")
					}
				}
			}
		}
	}

	// Default submission of openCustomRuleAddForm must succeed (both + direct, not proxy!).
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)
	m.openCustomRuleAddForm()
	if m.form == nil {
		t.Fatal("expected custom rule form")
	}
	// Fill rule ID on group 0 and advance to group 1 (both outbound) to verify default group is visible.
	if m.form.onSubmit == nil {
		t.Fatal("expected onSubmit handler")
	}
	idField := m.form.form.GetFocusedField()
	if inp, ok := unwrapField(idField).(*huh.Input); ok {
		inp.Focus()
		_, _ = inp.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
		_, _ = inp.Update(tea.KeyPressMsg{Code: '1', Text: "1"})
	}
	if cmd := m.form.form.NextGroup(); cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	g1View := stripDesignANSI(m.form.form.View())
	if !strings.Contains(g1View, "双端合法出口") || strings.Contains(g1View, "proxy") || strings.Contains(g1View, "WARP (warp)") {
		t.Fatalf("expected both outbound group visible by default with only direct/block/reject:\n%s", g1View)
	}
	if !routing.IsValidOutbound(m.rawState, routing.ScopeBoth, routing.OutboundDirect) {
		t.Fatal("expected both + direct valid")
	}
	if cmd := m.form.onSubmit(&m); cmd == nil {
		t.Fatal("expected submit cmd")
	} else {
		// Verify Rule validation accepts ScopeBoth + OutboundDirect.
		cr := state.CustomRule{
			ID:       "r1",
			Scope:    routing.ScopeBoth,
			Outbound: routing.OutboundDirect,
			Domains:  []string{"example.com"},
			Enabled:  true,
		}
		if _, err := svc.RouteCustomRuleAdd(context.Background(), cr); err != nil {
			t.Fatalf("RouteCustomRuleAdd(both, direct) failed: %v", err)
		}
	}

	// Server rule form defaults to direct (never warp when WARP disabled) and contains reject.
	m.rawState.Routing.WARP.Enabled = false
	m.openServerRuleAddForm()
	if m.form == nil {
		t.Fatal("expected server rule form")
	}
	srView := stripDesignANSI(m.form.form.View())
	if !strings.Contains(srView, "直连 (direct)") || !strings.Contains(srView, "拒绝 (reject)") {
		t.Fatalf("server rule form missing select options:\n%s", srView)
	}
	if strings.Contains(srView, "WARP (warp)") {
		t.Fatalf("server rule form should hide warp when WARP disabled:\n%s", srView)
	}
}

func TestCloudflaredWarningsAndPostQuantumForceOff(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	// Neither vmess_ws nor vless_httpupgrade_ech enabled -> warning shown.
	m.rawState.Protocols.VMessWS.Enabled = false
	m.rawState.Protocols.VLESSHTTPUpgradeECH.Enabled = false
	m.rawState.Routing.WARP.Enabled = false
	m.rawState.Routing.WARP.PrivateKey = "test-priv-key"

	tunnelView := stripDesignANSI(m.renderRouteTunnelWARP(100, 30))
	// 100 列下按 workspaceWideBreakpoint 左右分栏，告警文案按右卡宽度完整折行；提取右卡正文后应完整包含。
	if !strings.Contains(extractRightPaneCompact(tunnelView), strings.ReplaceAll(cloudflaredBackendWarning, " ", "")) {
		t.Errorf("expected cloudflared backend warning in status card:\n%s", tunnelView)
	}
	if !strings.Contains(tunnelView, "已注册凭据") {
		t.Errorf("expected WARP credential readiness shown when disabled:\n%s", tunnelView)
	}

	m.openCloudflaredForm()
	if !strings.Contains(m.form.hint, cloudflaredBackendWarning) {
		t.Errorf("expected cloudflared backend warning in form hint: %q", m.form.hint)
	}

	// Enable tunnel in state to inspect protocol dropdown and post_quantum group hiding.
	m.rawState.Tunnel.Cloudflared.Enabled = true
	m.rawState.Tunnel.Cloudflared.Protocol = "http2"
	m.rawState.Tunnel.Cloudflared.PostQuantum = true
	m.rawState.Protocols.VMessWS.Enabled = true
	if !hasCloudflaredBackend(m.rawState) {
		t.Fatal("expected hasCloudflaredBackend true when vmess_ws enabled")
	}
	tunnelViewOK := stripDesignANSI(m.renderRouteTunnelWARP(100, 30))
	if strings.Contains(tunnelViewOK, cloudflaredBackendWarning) {
		t.Errorf("did not expect backend warning when vmess_ws enabled:\n%s", tunnelViewOK)
	}

	m.openCloudflaredForm()
	if cmd := m.form.form.NextGroup(); cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	cfView := stripDesignANSI(m.form.form.View())
	if !strings.Contains(cfView, "H2Mux") {
		t.Errorf("expected H2Mux option in cloudflared form:\n%s", cfView)
	}
	if !strings.Contains(cfView, "cloudflare-ech.com") {
		t.Errorf("expected cloudflare-ech.com default hint in cloudflared form:\n%s", cfView)
	}
	// For http2, advancing past group 1 should skip the hidden post_quantum group.
	if cmd := m.form.form.NextGroup(); cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	if m.form != nil && m.form.form != nil {
		afterView := stripDesignANSI(m.form.form.View())
		if strings.Contains(afterView, "启用抗量子加密") {
			t.Errorf("expected post_quantum hidden when protocol is http2:\n%s", afterView)
		}
	}

	// For quic, advancing past group 1 must show post_quantum group.
	m.rawState.Tunnel.Cloudflared.Protocol = "quic"
	m.openCloudflaredForm()
	if cmd := m.form.form.NextGroup(); cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	if cmd := m.form.form.NextGroup(); cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	if m.form == nil || m.form.form == nil || !strings.Contains(stripDesignANSI(m.form.form.View()), "启用抗量子加密") {
		t.Errorf("expected post_quantum group visible when protocol is quic")
	}

	// Submit helper must force PostQuantum=false for http2/h2mux and keep value for quic/auto.
	for _, tc := range []struct {
		proto string
		pq    bool
		want  bool
	}{
		{"http2", true, false},
		{"h2mux", true, false},
		{"quic", true, true},
		{"auto", true, true},
		{"quic", false, false},
	} {
		if got := cloudflaredPostQuantumForSubmit(tc.proto, tc.pq); got != tc.want {
			t.Errorf("cloudflaredPostQuantumForSubmit(%q, %v) = %v, want %v", tc.proto, tc.pq, got, tc.want)
		}
	}
}

func TestServerNetworkFormAutoModesAndWARPValidation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	m.rawState.Server.OutputIPMode = state.OutputIPModeAuto
	m.rawState.Server.ClientIPv6 = state.ClientIPv6Auto
	m.rawState.Routing.ClientProfile.Preset = routing.PresetBalanced
	m.rawState.Routing.IPStrategy = "prefer_ipv4"

	profView := stripDesignANSI(m.renderRouteProfile(100, 30))
	for _, want := range []string{"自适应 (auto)", "客户端网络策略"} {
		if !strings.Contains(profView, want) {
			t.Errorf("renderRouteProfile missing %q:\n%s", want, profView)
		}
	}

	ctx := m.routingContext()
	if strings.Contains(ctx, "当前档位: balanced") || strings.Contains(ctx, "IP 策略: prefer_ipv4") {
		t.Errorf("routingContext leaked raw enum: %q", ctx)
	}

	m.openServerNetworkForm()
	if m.form == nil {
		t.Fatal("expected server network form")
	}
	if !strings.Contains(m.form.hint, "?ipv6=") || !strings.Contains(m.form.hint, "?ip_mode=") {
		t.Errorf("server network hint missing URL override info: %q", m.form.hint)
	}
	netView := stripDesignANSI(m.form.form.View())
	for _, want := range []string{"自适应（IPv4 来访下发 v4", "自适应（按拉取订阅的来源协议栈自动开关", "始终开启", "始终关闭"} {
		if !strings.Contains(netView, want) {
			t.Errorf("server network form missing %q:\n%s", want, netView)
		}
	}

	// WARP manual import validation.
	if err := validateWARPManualImport("", "172.16.0.2/32", "", "engage.cloudflareclient.com:2408"); err == nil {
		t.Error("expected error for empty private key")
	}
	if err := validateWARPManualImport("priv", "", "", "engage.cloudflareclient.com:2408"); err == nil {
		t.Error("expected error when both LocalV4 and LocalV6 empty")
	}
	if err := validateWARPManualImport("priv", "172.16.0.2/32", "", "engage.cloudflareclient.com:0"); err == nil {
		t.Error("expected error for :0 endpoint port")
	}
	if err := validateWARPManualImport("priv", "172.16.0.2/32", "", "not-host-port"); err == nil {
		t.Error("expected error for invalid endpoint format")
	}
	if err := validateWARPManualImport("priv", "", "2606:4700::2/128", "engage.cloudflareclient.com:2408"); err != nil {
		t.Errorf("expected valid manual import with LocalV6 only, got %v", err)
	}
}
