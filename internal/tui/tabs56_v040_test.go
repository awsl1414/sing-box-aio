package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func TestTab5DeviceModeCycleAndFiveWaySync(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 44})
	m = loadSnapshot(t, m)

	// Enable dual-stack listen annotation & dual-stack server IPs to verify query + preview sync.
	m.rawState.Server.IPv4 = "203.0.113.10"
	m.rawState.Server.IPv6 = "2001:db8::10"
	m.rawState.Subscription.Server.Listen = ":45935"
	m.status.Subscription.Listen = ":45935"

	m.switchActiveTab(viewSubscription)
	baseURL := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	if baseURL == "" {
		t.Fatal("expected non-empty base subscription URL")
	}

	cases := []struct {
		mode      subDeviceMode
		label     string
		wantQuery string
		wantIPv6  *bool
		wantMode  string
	}{
		{subModeDefault, "默认", "", nil, ""},
		{subModeAuto, "自适应", "?ipv6=auto&ip_mode=auto", nil, state.OutputIPModeAuto},
		{subModeIPv4Only, "纯 IPv4", "?ipv6=false&ip_mode=v4", boolPtrForTest(false), state.OutputIPModeV4},
		{subModeDualStack, "双栈", "?ipv6=true&ip_mode=both", boolPtrForTest(true), state.OutputIPModeBoth},
	}

	for i, tc := range cases {
		if m.subMode != tc.mode {
			t.Fatalf("step %d: subMode=%d, want %d", i, m.subMode, tc.mode)
		}
		if gotURL := m.subEndpointURL(); gotURL != baseURL+tc.wantQuery {
			t.Fatalf("step %d: subEndpointURL()=%q, want %q", i, gotURL, baseURL+tc.wantQuery)
		}
		opts := m.subRenderOptions()
		if tc.wantIPv6 == nil {
			if opts.ClientIPv6 != nil {
				t.Fatalf("step %d: expected ClientIPv6=nil, got %v", i, *opts.ClientIPv6)
			}
		} else {
			if opts.ClientIPv6 == nil || *opts.ClientIPv6 != *tc.wantIPv6 {
				t.Fatalf("step %d: ClientIPv6=%v, want %v", i, opts.ClientIPv6, *tc.wantIPv6)
			}
		}
		if opts.OutputIPMode != tc.wantMode {
			t.Fatalf("step %d: OutputIPMode=%q, want %q", i, opts.OutputIPMode, tc.wantMode)
		}
		wantQRKey := fmt.Sprintf("v%d:%s", m.subQRMinVersion(), baseURL+tc.wantQuery)
		if m.qrCacheKey != wantQRKey {
			t.Fatalf("step %d: qrCacheKey=%q, want %q", i, m.qrCacheKey, wantQRKey)
		}
		// Copy button label matches format + URL presence.
		m.subFmt = subFmtSingBox
		if got := m.subCopyButtonLabel(); got != "复制订阅链接 c" {
			t.Fatalf("step %d singbox copy label=%q, want 复制订阅链接 c", i, got)
		}
		m.subFmt = subFmtURI
		if got := m.subCopyButtonLabel(); got != "复制当前内容 c" {
			t.Fatalf("step %d uri copy label=%q, want 复制当前内容 c", i, got)
		}
		m.subFmt = subFmtBase64
		if got := m.subCopyButtonLabel(); got != "复制当前内容 c" {
			t.Fatalf("step %d base64 copy label=%q, want 复制当前内容 c", i, got)
		}
		m.subFmt = subFmtSingBox

		// Verify rendered left card shows mode label + dual-stack listen annotation + global IP policy.
		rendered := stripDesignANSI(m.View().Content)
		if !strings.Contains(rendered, "模式:"+tc.label) {
			t.Fatalf("step %d: missing mode button label %q", i, "模式:"+tc.label)
		}
		if !strings.Contains(rendered, ":45935（双栈 IPv4/IPv6）") {
			t.Fatalf("step %d: missing dual-stack listen annotation", i)
		}
		if !strings.Contains(rendered, "全局 IP") {
			t.Fatalf("step %d: missing global IP policy row", i)
		}

		// Verify clipboard copy uses mode-scoped URL.
		cmd := m.copySubscriptionFromSubView()
		if !cmdProducesClipboard(cmd) {
			t.Fatalf("step %d: expected clipboard cmd", i)
		}

		// Verify QR modal target matches subEndpointURL().
		_, qrTarget, _, _ := m.qrModalTarget()
		if qrTarget != baseURL+tc.wantQuery {
			t.Fatalf("step %d: qrModalTarget=%q, want %q", i, qrTarget, baseURL+tc.wantQuery)
		}

		// Cycle with 'v' key.
		m, _ = updateWithCmd(m, keyMsg("v"))
	}
	if m.subMode != subModeDefault {
		t.Fatalf("expected wrap-around to subModeDefault, got %d", m.subMode)
	}

	// Clicking sub:mode button also cycles mode.
	_ = m.View()
	m, _ = clickZoneCenter(t, m, "sub:mode")
	if m.subMode != subModeAuto {
		t.Fatalf("clicking sub:mode should advance to subModeAuto, got %d", m.subMode)
	}
}

func TestTab5NoSubServerQRFallbackPortFormTLSFilterAndContext(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 44})
	m = loadSnapshot(t, m)

	// No sub-server URL: embedded QR & QR modal should fall back to first share URI.
	m.rawState.Subscription.Server.PublicURL = ""
	m.rawState.Subscription.Server.Listen = ""
	m.rawState.Subscription.Server.Token = ""
	m.rawState.Subscription.Server.TLSMode = "self_signed"
	m.rawState.Protocols.VLESSReality.Enabled = true
	m.switchActiveTab(viewSubscription)

	if m.subCopyButtonLabel() != "复制当前内容 c" {
		t.Fatalf("expected 复制当前内容 c when subURL is empty, got %q", m.subCopyButtonLabel())
	}
	qrTarget, fallback, err := m.resolveSubQRTarget()
	if err != nil {
		t.Fatalf("resolveSubQRTarget err: %v", err)
	}
	if !fallback || qrTarget == "" {
		t.Fatalf("expected fallback share URI QR target, got target=%q fallback=%v", qrTarget, fallback)
	}
	rendered := stripDesignANSI(m.View().Content)
	if !strings.Contains(rendered, "节点分享二维码") {
		t.Fatalf("expected left embedded QR heading 节点分享二维码 when sub-server disabled")
	}
	title, modalTarget, _, _ := m.qrModalTarget()
	if !strings.Contains(title, "节点分享二维码") || modalTarget != qrTarget {
		t.Fatalf("qrModalTarget mismatch: title=%q target=%q want=%q", title, modalTarget, qrTarget)
	}

	// subContext() uses Chinese displayTLSMode().
	if ctx := m.subContext(); !strings.Contains(ctx, "内置自签 HTTPS") || strings.Contains(ctx, "self_signed") {
		t.Fatalf("expected Chinese tlsMode in subContext(), got %q", ctx)
	}

	// openSubPortForm() parses ":45935" with net.SplitHostPort.
	m.rawState.Subscription.Server.Listen = ":45935"
	m.openSubPortForm()
	if m.form == nil {
		t.Fatal("expected sub port form")
	}
	portView := stripDesignANSI(m.View().Content)
	if !strings.Contains(portView, "45935") {
		t.Fatalf("expected openSubPortForm to extract port 45935 from ':45935', got:\n%s", portView)
	}
	m.form = nil

	// openSubTLSForm() only includes managed certs (excludes self_signed & provider).
	m.certs = []cert.CertStatus{
		{Tag: "self_signed", Kind: "self_signed"},
		{Tag: "acme-prov", Kind: "provider", ProviderType: "acme"},
		{Tag: "managed-edge", Kind: "managed", Domain: "sub.example.com"},
	}
	opts := m.managedCertOptionsForSub()
	if len(opts) != 1 || opts[0].Value != "managed-edge" {
		t.Fatalf("expected only managed-edge cert option, got %+v", opts)
	}
	m.openSubTLSForm()
	if m.form == nil || !strings.Contains(m.form.hint, "不支持绑定原生 Provider") {
		t.Fatalf("expected Provider restriction hint in openSubTLSForm")
	}
}

func TestTab5ExplicitFormatAndGitLabCopyMenusAndTelegramForm(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	m.switchActiveTab(viewSubscription)
	m.subMode = subModeIPv4Only

	m.openExplicitFormatCopyMenu()
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("expected explicit format copy menu")
	}
	for _, want := range []string{"/singbox.json?ipv6=false&ip_mode=v4", "/mihomo.yaml?ipv6=false&ip_mode=v4", "/links.txt?ipv6=false&ip_mode=v4", "/base64.txt?ipv6=false&ip_mode=v4"} {
		found := false
		for _, it := range m.form.menuItems {
			if strings.Contains(it.Desc, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing explicit format URL containing %q", want)
		}
	}
	m.form = nil

	// GitLab copy menu includes -v4 artifacts.
	m.gitlabLinks = []service.GitLabDirectLink{
		{Path: "sing-box.json", URL: "https://gitlab.example.com/raw/sing-box.json"},
		{Path: "sing-box-v4.json", URL: "https://gitlab.example.com/raw/sing-box-v4.json"},
	}
	m.openGitLabCopyMenu()
	if m.form == nil || m.form.kind != formKindActionMenu || len(m.form.menuItems) != 2 {
		t.Fatalf("expected GitLab copy menu with 2 items, got %+v", m.form)
	}
	m.form = nil

	// Telegram push form explains empty vs custom message.
	m.openTelegramPushForm()
	if m.form == nil || !strings.Contains(m.form.hint, "留空则发送全套订阅摘要") || !strings.Contains(m.form.hint, "仅发送该文本消息") {
		t.Fatalf("unexpected Telegram push form hint: %+v", m.form)
	}
}

func TestTab6StoppedStateUninstallLogsFirewallAndVersionPlaceholder(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 140, Height: 38})
	m = loadSnapshot(t, m)

	// Stopped state renders 启动服务 (core:start) instead of reload/restart,
	// and firewall warnings remain visible after dismissing notice banner.
	m.status.SingBoxService.Active = false
	m.status.FirewallBackend = "nftables"
	m.status.Warnings = []string{"检测到外部 nftables inet filter input 链 policy drop"}
	m.switchActiveTab(viewCore)
	m.coreSub = coreSubService
	rendered := stripDesignANSI(m.View().Content)
	if !strings.Contains(rendered, "启动服务") {
		t.Fatalf("stopped state should render 启动服务:\n%s", rendered)
	}
	if _, ok := m.zones.rectFor("core:start"); !ok {
		t.Fatal("expected core:start zone in stopped state")
	}
	if _, ok := m.zones.rectFor("core:reload"); ok {
		t.Fatal("did not expect core:reload zone in stopped state")
	}
	if _, ok := m.zones.rectFor("core:restart"); ok {
		t.Fatal("did not expect core:restart zone in stopped state")
	}
	if !strings.Contains(rendered, "nftables") || !strings.Contains(rendered, "policy drop") {
		t.Fatalf("expected persistent firewall warning in core service card:\n%s", rendered)
	}

	// Uninstall --purge confirm text covers deleted and preserved items.
	m.openUninstallForm()
	if m.form == nil {
		t.Fatal("expected uninstall form")
	}
	// Simulate picking purge via summary helper & confirm dialog check.
	summary := formatUninstallSummary("彻底卸载完成", &service.UninstallResult{
		Purge:           true,
		ServicesRemoved: []string{"sing-box"},
		FirewallCleaned: true,
		FilesRemoved:    []string{"/etc/sing-box-aio/state.json"},
		DirsRemoved:     []string{"/var/lib/sing-box-aio/dashboard"},
		Preserved:       []string{"/etc/sysctl.d/99-bbr.conf"},
	})
	for _, want := range []string{"服务 1 项", "防火墙规则", "文件 1 个", "目录 1 个", "99-bbr.conf"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("uninstall summary missing %q: %q", want, summary)
		}
	}
	m.form = nil

	// CoreInstall form hint mentions auto-rollback.
	m.openCoreInstallForm()
	if m.form == nil || !strings.Contains(m.form.hint, "自动回滚") {
		t.Fatalf("expected auto-rollback hint in openCoreInstallForm, got %+v", m.form)
	}
	m.form = nil

	// Export form shows current working directory.
	cwd, _ := os.Getwd()
	m.openStateExportForm()
	if m.form == nil || (cwd != "" && !strings.Contains(m.form.hint, cwd)) {
		t.Fatalf("expected cwd %q in export form hint, got %+v", cwd, m.form)
	}
	m.form = nil

	// Version switch form drops stale v0.2.1 placeholder.
	m.openCoreVersionSwitchForm()
	if strings.Contains(stripDesignANSI(m.View().Content), "v0.2.1") {
		t.Fatal("openCoreVersionSwitchForm should not contain stale v0.2.1 placeholder")
	}
	m.form = nil

	// Logs subpage shows CLI follow hint and line count selector.
	m.coreSub = coreSubLogs
	m.syncViewports()
	logsView := stripDesignANSI(m.View().Content)
	if !strings.Contains(logsView, "sbaio core logs -f") {
		t.Fatalf("logs subpage missing CLI follow hint:\n%s", logsView)
	}
	for _, n := range []string{"120行", "300行", "500行"} {
		if !strings.Contains(logsView, n) {
			t.Fatalf("logs subpage missing line option %q", n)
		}
	}
	m, cmd := clickZoneCenter(t, m, "core:logs:lines:300")
	if m.coreLogsLines != 300 {
		t.Fatalf("clicking core:logs:lines:300 set coreLogsLines=%d, want 300", m.coreLogsLines)
	}
	if _, ok := extractLogsLoadedMsg(t, cmd); !ok {
		t.Fatal("clicking core:logs:lines:300 should trigger logsLoadedMsg")
	}
}

func TestTab6UninstallPurgeConfirmCopy(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// Drive openUninstallForm -> select "purge" -> submit -> inspect confirmDesc.
	cmd := m.openUninstallForm()
	if m.form == nil {
		t.Fatal("expected uninstall form")
	}
	m = drainCmds(m, cmd, 4)
	// Move select from cancel -> keep -> purge and submit.
	var stepCmd tea.Cmd
	m, stepCmd = updateWithCmd(m, keyMsg("down"))
	m = drainCmds(m, stepCmd, 4)
	m, stepCmd = updateWithCmd(m, keyMsg("down"))
	m = drainCmds(m, stepCmd, 4)
	m, stepCmd = updateWithCmd(m, keyMsg("enter"))
	m = drainCmds(m, stepCmd, 8)
	if m.form == nil || m.form.kind != formKindConfirm {
		t.Fatalf("expected purge confirm dialog, got %+v", m.form)
	}
	for _, want := range []string{"state.json.lock", "dashboard/", "cache.db", "copy", "CacheDir", "reference", "BBR"} {
		if !strings.Contains(m.form.confirmDesc, want) {
			t.Fatalf("purge confirmDesc missing %q:\n%s", want, m.form.confirmDesc)
		}
	}
}

func TestHelpSpecsV040Alignment(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// Global footer must NOT claim 'c 复制订阅' is global, and must include Ctrl+T and Esc.
	m.helpID = helpDashboard
	m.showHelp = true
	helpRendered := stripDesignANSI(m.renderHelpOverlay(120))
	if strings.Contains(helpRendered, "c 复制订阅") {
		t.Fatalf("global help footer must not claim 'c 复制订阅' is global:\n%s", helpRendered)
	}
	for _, want := range []string{"Ctrl+T", "Esc", "鼠标交互"} {
		if !strings.Contains(helpRendered, want) {
			t.Fatalf("global help footer missing %q:\n%s", want, helpRendered)
		}
	}

	required := map[string][]string{
		helpWelcome:      {"Space", "↑/↓ (k/j)", "nftables", "ClientIPv6", "OutputIPMode"},
		helpDashboard:    {"↑/↓ (k/j)", "nftables", "ClientIPv6", "OutputIPMode"},
		helpProtocols:    {"Brutal", "ProtoResetAll", "CDN", "端口占用"},
		helpCerts:        {"ValidateCertTag", "NotBefore", "fail-closed", "Path-Style", "copy", "reference", "sub-server"},
		helpRouting:      {"n", "both", "server", "client", "OR", "Cloudflared", "ClientIPv6", "?ipv6="},
		helpSubscription: {"v", "设备模式", "?ipv6=", "?ip_mode=", "?proto=", "?format=", "/singbox.json", "复制当前内容", "-v4", "Clash Verge Rev", "防黑洞"},
		helpCore:         {"sync-firewall", "nftables", "CoreUpgrade", "Uninstall --purge", "dashboard/", "r", "sbaio core logs -f"},
	}

	for id, kws := range required {
		spec := lookupHelpSpec(id)
		var buf strings.Builder
		buf.WriteString(spec.Summary)
		for _, it := range spec.Items {
			buf.WriteByte('\n')
			buf.WriteString(it.Key)
			buf.WriteByte(' ')
			buf.WriteString(it.Desc)
		}
		for _, tip := range spec.Tips {
			buf.WriteByte('\n')
			buf.WriteString(tip)
		}
		all := buf.String()
		for _, kw := range kws {
			if !strings.Contains(all, kw) {
				t.Errorf("help spec %q missing keyword %q", id, kw)
			}
		}
	}
}

func TestW3PolishRegressions(t *testing.T) {
	// P2-3: overlayQRNotice 遇多行持久告警时严格保持总行数不溢出。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)
	m.setPersistentNotice(noticeWarn, strings.Repeat("检测到外部 nftables policy drop 基链风险，请放行入站端口。", 4))
	base := strings.Repeat("line\n", 19) + "line"
	out := m.overlayQRNotice(base, 80)
	if got, want := len(strings.Split(out, "\n")), len(strings.Split(base, "\n")); got != want {
		t.Fatalf("overlayQRNotice line count = %d, want %d (overflow!)", got, want)
	}

	// P2-4: subCopyButtonLabel 在 URI/Base64 预览为空但有订阅 URL 时回退「复制订阅链接 c」。
	m.subFmt = subFmtURI
	m.subPreview = ""
	m.subErr = ""
	if got := m.subCopyButtonLabel(); got != "复制订阅链接 c" {
		t.Fatalf("empty preview with subURL label = %q, want 复制订阅链接 c", got)
	}
	m.subPreview = "vless://example"
	if got := m.subCopyButtonLabel(); got != "复制当前内容 c" {
		t.Fatalf("non-empty URI preview label = %q, want 复制当前内容 c", got)
	}

	// P2-2: syncViewports 日志高度与 coreLogsBarRows 保持精确同步。
	m.activeTab = viewCore
	m.coreSub = coreSubLogs
	m.syncViewports()
	ctx := m.layoutContext()
	coreMetrics := sidebarWorkspaceMetrics(ctx, coreSubLabels[:], "更多操作 a")
	wantH := viewportBoxHeight(coreMetrics.mainH, m.coreLogsBarRows(coreMetrics.mainW))
	if gotH := m.logViewport.Height(); gotH != wantH {
		t.Fatalf("logViewport.Height() = %d, want %d", gotH, wantH)
	}
}

func boolPtrForTest(v bool) *bool { return &v }
