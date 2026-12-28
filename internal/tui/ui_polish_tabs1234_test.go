package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func extractRightPaneCompact(rendered string) string {
	var b strings.Builder
	for _, line := range strings.Split(rendered, "\n") {
		parts := strings.Split(line, "│")
		// 左右并排双栏正文形如: │ left │ │ right │ -> parts 长度 >= 5，右侧正文位于 parts[len(parts)-2]。
		var cell string
		if len(parts) >= 5 {
			cell = parts[len(parts)-2]
		} else if len(parts) >= 3 {
			cell = parts[len(parts)-2]
		}
		b.WriteString(strings.ReplaceAll(strings.TrimSpace(cell), " ", ""))
	}
	return b.String()
}

func findLineIndex(rendered, needle string) int {
	for i, line := range strings.Split(rendered, "\n") {
		if strings.Contains(line, needle) {
			return i
		}
	}
	return -1
}

func findSidebarLineIndex(rendered, needle string) int {
	for i, line := range strings.Split(rendered, "\n") {
		parts := strings.Split(line, "│")
		if len(parts) < 3 {
			continue
		}
		if strings.Contains(parts[1], needle) {
			return i
		}
	}
	return -1
}

func visualOffsetOf(line, needle string) int {
	idx := strings.Index(line, needle)
	if idx < 0 {
		return -1
	}
	return lipgloss.Width(line[:idx])
}

func TestDashboardURLSingleLineAndStableProtocolColumns(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m = loadSnapshot(t, m)

	longURL := "https://sub.very-long-example-domain.invalid/api/v1/universal/token-abcdefghijklmnopqrstuvwxyz0123456789/config"
	m.status.Subscription.PublicURL = longURL

	// [T1-1] 在 height=32 与 height=34（跨越原 ctx.bodyH==28 临界点）下，通用链接始终单行显示且不折行跳变。
	for _, h := range []int{32, 34} {
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: h})
		m.activeTab = viewDashboard
		out := stripDesignANSI(m.renderDashboard(m.layoutContext().contentW))
		urlLine := findLineIndex(out, "通用链接:")
		pushLine := findLineIndex(out, "远端推送:")
		if urlLine < 0 || pushLine < 0 {
			t.Fatalf("height=%d missing expected labels (url=%d push=%d):\n%s", h, urlLine, pushLine, out)
		}
		if pushLine-urlLine != 1 {
			t.Errorf("height=%d expected single-line universal URL before 远端推送 (urlLine=%d pushLine=%d):\n%s", h, urlLine, pushLine, out)
		}
	}

	// [T1-3] 启停一个长名称协议时，其余已启用协议的端口/传输列位置保持完全一致。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m.status.Protocols = []service.ProtocolSummary{
		{Name: "anytls", DisplayName: "AnyTLS", Port: 8443, Transport: "tcp", Enabled: true},
		{Name: "vless_httpupgrade_ech", DisplayName: "VLESS-HTTPUpgrade+ECH", Port: 2053, Transport: "httpupgrade", Enabled: false},
	}
	outDisabled := stripDesignANSI(m.renderDashboard(m.layoutContext().contentW))
	portLineOff := findLineIndex(outDisabled, "AnyTLS")
	if portLineOff < 0 {
		t.Fatalf("missing AnyTLS row:\n%s", outDisabled)
	}
	linesOff := strings.Split(outDisabled, "\n")
	portColOff := visualOffsetOf(linesOff[portLineOff], "端口: 8443")
	transColOff := visualOffsetOf(linesOff[portLineOff], "传输:")

	m.status.Protocols[1].Enabled = true
	outEnabled := stripDesignANSI(m.renderDashboard(m.layoutContext().contentW))
	portLineOn := findLineIndex(outEnabled, "AnyTLS")
	if portLineOn < 0 {
		t.Fatalf("missing AnyTLS row after enable:\n%s", outEnabled)
	}
	linesOn := strings.Split(outEnabled, "\n")
	portColOn := visualOffsetOf(linesOn[portLineOn], "端口: 8443")
	transColOn := visualOffsetOf(linesOn[portLineOn], "传输:")

	if portColOff != portColOn || transColOff != transColOn {
		t.Errorf("dashboard protocol columns shifted on toggle: port %d->%d trans %d->%d", portColOff, portColOn, transColOff, transColOn)
	}
}

func TestProtocolsButtonStabilityAndDetailHeightLock(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m = loadSnapshot(t, m)
	m.activeTab = viewProtocols

	m.protocols = []service.ProtocolSummary{
		{Name: "vless_reality", DisplayName: "VLESS-Reality", Group: "main", Port: 443, Transport: "tcp", Enabled: true, Ready: true},
		{
			Name: "naive", DisplayName: "NaiveProxy", Group: "extra", Port: 9443, Transport: "quic", Enabled: false, Ready: false,
			Checks: []protocol.ReadinessCheck{
				{Satisfied: false, Label: "需要真实域名证书", Detail: "请先在证书中心添加 ACME / Origin CA 或导入真实域名证书后再启用该协议"},
				{Satisfied: false, Label: "客户端内核要求", Detail: "Clash/Mihomo 客户端需升级至 1.19.36 及以上版本以支持原生 NaiveProxy"},
				{Satisfied: true, Label: "端口可用性检查通过"},
				{Satisfied: true, Label: "配置文件权限校验通过"},
				{Satisfied: true, Label: "防火墙规则支持检查通过"},
				{Satisfied: false, Label: "额外长检查项说明一", Detail: "用于验证极端长检测项在紧凑终端高度下的底边裁剪保护是否稳定生效"},
				{Satisfied: false, Label: "额外长检查项说明二", Detail: "确保右侧协议详情卡片不会突破 ctx.bodyH 或触发外层滚动条闪动"},
				{Satisfied: false, Label: "额外长检查项说明三", Detail: "即使包含多行折行描述，左右卡片总高度仍保持 100% 恒定"},
			},
		},
	}

	// [T2-1] 游标在已启用（启停切换 Space）与待配置（配置并启用 Space）协议间移动，右侧按钮 X 偏移完全一致。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m.protoCursor = 0
	out0 := m.renderProtocols(m.layoutContext().contentW)
	m.zones.scanAndStrip(out0)
	rects0 := map[string]hitRect{}
	for _, z := range []string{"proto:toggle", "proto:edit", "proto:randport", "proto:menu"} {
		r, ok := m.zones.rectFor(z)
		if !ok {
			t.Fatalf("cursor=0 missing zone %s", z)
		}
		rects0[z] = r
	}

	m.protoCursor = 1
	out1 := m.renderProtocols(m.layoutContext().contentW)
	m.zones.scanAndStrip(out1)
	for _, z := range []string{"proto:toggle", "proto:edit", "proto:randport", "proto:menu"} {
		r, ok := m.zones.rectFor(z)
		if !ok {
			t.Fatalf("cursor=1 missing zone %s", z)
		}
		if r != rects0[z] {
			t.Errorf("zone %s shifted when moving cursor: %+v -> %+v", z, rects0[z], r)
		}
	}

	// [T2-2] 在 120×24..120×36 下移动游标，左右卡片高度恒等于 ctx.bodyH 且极端长检测项有底边提示。
	for _, h := range []int{24, 28, 30, 36} {
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: h})
		wantH := m.layoutContext().bodyH
		m.protoCursor = 0
		h0 := lipgloss.Height(m.renderProtocols(m.layoutContext().contentW))
		m.protoCursor = 1
		raw1 := stripDesignANSI(m.renderProtocols(m.layoutContext().contentW))
		h1 := lipgloss.Height(raw1)
		if h0 != wantH || h1 != wantH {
			t.Errorf("height=%d proto render height mismatch: cursor0=%d cursor1=%d want=%d", h, h0, h1, wantH)
		}
		if h == 24 && !strings.Contains(raw1, "另有") {
			t.Errorf("height=24 expected overflow bottom protection note for long checks:\n%s", raw1)
		}
	}
}

func TestCertsSchedulePinnedAcrossCursorMoves(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m = loadSnapshot(t, m)
	m.activeTab = viewCerts

	future := time.Now().Add(90 * 24 * time.Hour)
	m.certs = []cert.CertStatus{
		{Tag: "self_signed", Kind: "self_signed", KeyAlgorithm: "ECDSA P-256", NotAfter: future, DaysRemaining: 90, SHA256: "AA:BB:CC"},
		{Tag: "acme-main", Kind: "provider", ProviderType: "acme", KeyAlgorithm: "ECDSA P-256", Domains: []string{"example.com"}},
		{
			Tag: "edge-managed", Kind: "managed", SourceType: "s3", Mode: "copy", CAIssued: true,
			KeyAlgorithm: "ECDSA P-256", NotAfter: future, DaysRemaining: 90,
			Domain:       "very-long-subdomain.example.org",
			Domains:      []string{"*.very-long-subdomain.example.org", "alt-one.very-long-subdomain.example.org", "alt-two.very-long-subdomain.example.org"},
			CertPath:     "/etc/sing-box-aio/certs/managed/edge-managed/fullchain.pem",
			SHA256:       "11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44",
			LastSyncAt:   "2026-12-28 10:00:00 CST",
			LastError:    "远端同步超时：连接对象存储网关失败，将在下次调度周期自动重试",
			InspectError: "备用域名列表过长，请在证书中心确认绑定域名 (SNI)",
		},
	}

	// [T3-1] 宽屏下在 self_signed / provider / 长域名托管证书间移动游标，「定时同步与到期预警」行号 0 跳变。
	for _, h := range []int{24, 36} {
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: h})
		anchorLine := -1
		for i := range m.certs {
			m.certCursor = i
			out := stripDesignANSI(m.renderCerts(m.layoutContext().contentW))
			idx := findLineIndex(out, "定时同步与到期预警")
			if idx < 0 {
				t.Fatalf("height=%d cursor=%d missing 定时同步与到期预警:\n%s", h, i, out)
			}
			if anchorLine < 0 {
				anchorLine = idx
			} else if idx != anchorLine {
				t.Errorf("height=%d cursor=%d 定时同步与到期预警 jumped from line %d to %d", h, i, anchorLine, idx)
			}
		}
	}
}

func TestRoutingTabs120x36SplitHeightsSidebarAndWarnings(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	m.activeTab = viewRouting

	// 准备非空列表以确保全部 6 个子页都进入左右分栏路径。
	m.serverRules = []state.ServerRule{{ID: "sr-1", Name: "直连内网", Outbound: "direct", Enabled: true}}
	m.customRules = []state.CustomRule{{ID: "cr-1", Name: "走代理", Scope: routing.ScopeBoth, Outbound: "proxy", Enabled: true}}
	m.outbounds = []state.ExternalOutbound{{Tag: "hk-socks", Type: "socks", Server: "198.51.100.10", ServerPort: 1080}}
	m.rawState.Protocols.VMessWS.Enabled = false
	m.rawState.Protocols.VLESSHTTPUpgradeECH.Enabled = false

	ctx := m.layoutContext()
	metrics := sidebarWorkspaceMetrics(ctx, routeSubLabels[:], "更多操作 a")
	if metrics.mainW < workspaceWideBreakpoint {
		t.Fatalf("expected 120-col mainW=%d >= workspaceWideBreakpoint=%d", metrics.mainW, workspaceWideBreakpoint)
	}

	// [G-5] + [T4-1] 120×36 下切换全部 6 个子页：侧栏「更多操作 a」行号恒定、6 个子页全部左右分栏且右侧高度均等于 mainH。
	menuLine := -1
	for sub := range routeSubCount {
		m.routeSub = sub
		m.routeCursor = 0
		out := stripDesignANSI(m.renderRouting(ctx.contentW))
		lines := strings.Split(out, "\n")
		if len(lines) != metrics.mainH {
			t.Errorf("sub=%d rendered height=%d, want mainH=%d", sub, len(lines), metrics.mainH)
		}
		foundMenu := findSidebarLineIndex(out, "更多操作 a")
		if foundMenu < 0 {
			t.Fatalf("sub=%d missing sidebar 更多操作 a:\n%s", sub, out)
		}
		if menuLine < 0 {
			menuLine = foundMenu
		} else if foundMenu != menuLine {
			t.Errorf("sub=%d sidebar 更多操作 a jumped from line %d to %d", sub, menuLine, foundMenu)
		}
		// 确认主体区域出现双栏并排（左侧侧边栏 + 中间左卡 + 右侧右卡 -> 至少 3 个边框段）。
		midLine := lines[len(lines)/2]
		if got := strings.Count(midLine, "│"); got < 6 {
			t.Errorf("sub=%d expected sidebar + split panes (6 vertical borders on mid row, got %d): %q", sub, got, midLine)
		}
		if sub == routeSubTunnelWARP {
			// [T4-4] 120×36 下 cloudflaredBackendWarning 完整展示无截断。
			if !strings.Contains(extractRightPaneCompact(out), strings.ReplaceAll(cloudflaredBackendWarning, " ", "")) {
				t.Errorf("120x36 tunnel view truncated cloudflaredBackendWarning:\n%s", out)
			}
		}
	}

	// [T4-1] 缺失 rawState / rulesets 时，侧栏「更多操作 a」行号依然 100% 恒定。
	mNil := m
	mNil.rawState = nil
	mNil.rulesets = nil
	nilMenuLine := -1
	for sub := range routeSubCount {
		mNil.routeSub = sub
		out := stripDesignANSI(mNil.renderRouting(ctx.contentW))
		idx := findSidebarLineIndex(out, "更多操作 a")
		if idx < 0 {
			t.Fatalf("nil-state sub=%d missing 更多操作 a", sub)
		}
		if nilMenuLine < 0 {
			nilMenuLine = idx
		} else if idx != nilMenuLine {
			t.Errorf("nil-state sub=%d sidebar 更多操作 a jumped from line %d to %d", sub, nilMenuLine, idx)
		}
	}

	// [T4-4] 非空与空列表的新增按钮文案统一为 "+ 新增 n"。
	for _, sub := range []routeSubTab{routeSubServerRules, routeSubCustomRules, routeSubOutbounds} {
		m.routeSub = sub
		nonEmpty := stripDesignANSI(m.renderRouting(ctx.contentW))
		if !strings.Contains(nonEmpty, "+ 新增 n") {
			t.Errorf("sub=%d non-empty list missing '+ 新增 n':\n%s", sub, nonEmpty)
		}
	}
	m.serverRules = nil
	m.customRules = nil
	m.outbounds = nil
	for _, sub := range []routeSubTab{routeSubServerRules, routeSubCustomRules, routeSubOutbounds} {
		m.routeSub = sub
		empty := stripDesignANSI(m.renderRouting(ctx.contentW))
		if !strings.Contains(empty, "+ 新增 n") {
			t.Errorf("sub=%d empty list missing '+ 新增 n':\n%s", sub, empty)
		}
	}

	// [T4-2] 宽屏下即使传入 h < 30 也不触发 compactPresets；窄屏则依据 m.height < 30。
	m.routeSub = routeSubProfile
	m.height = 36
	wideLowH := stripDesignANSI(m.renderRouteProfile(97, 24))
	if !strings.Contains(wideLowH, "包含分流组") {
		t.Errorf("wide profile pane should not collapse to compactPresets when h<30:\n%s", wideLowH)
	}
	narrowTallTerm := stripDesignANSI(m.renderRouteProfile(70, 20))
	if !strings.Contains(narrowTallTerm, "包含分流组") {
		t.Errorf("narrow profile pane should follow m.height>=30 instead of shrunk h=20:\n%s", narrowTallTerm)
	}
	m.height = 24
	narrowShortTerm := stripDesignANSI(m.renderRouteProfile(70, 24))
	if strings.Contains(narrowShortTerm, "包含分流组") {
		t.Errorf("narrow profile pane should use compactPresets when m.height<30:\n%s", narrowShortTerm)
	}

	// [T4-3] 规则集数量超过左卡可视行数时，围绕 m.routeCursor 视窗裁剪并显示滚动指示。
	m.height = 28
	m.routeSub = routeSubRulesets
	items := make([]service.RulesetStatusItem, 18)
	for i := range items {
		items[i] = service.RulesetStatusItem{Name: fmt.Sprintf("rs-%02d", i+1), Kind: "domain", Provider: "dustinwin", SRSCached: true, MRSCached: i%2 == 0}
	}
	m.rulesets = &service.RulesetListResult{Items: items}
	m.routeCursor = 15
	rsOut := stripDesignANSI(m.renderRouteRulesets(97, 16))
	if !strings.Contains(rsOut, "/ 共 18") {
		t.Errorf("expected ruleset scroll indicator '/ 共 18':\n%s", rsOut)
	}
	if !strings.Contains(rsOut, "rs-16") {
		t.Errorf("expected active cursor item rs-16 visible inside cropped window:\n%s", rsOut)
	}
	if strings.Contains(rsOut, "rs-01") {
		t.Errorf("expected out-of-window item rs-01 cropped out:\n%s", rsOut)
	}
	if gotH := lipgloss.Height(rsOut); gotH != 16 {
		t.Errorf("ruleset split height = %d, want 16", gotH)
	}
}
