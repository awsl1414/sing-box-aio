package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/render"
)

func buildOversizedPayload(prefix string, lines int) string {
	out := make([]string, lines)
	for i := range lines {
		out[i] = fmt.Sprintf(`%s-%03d: {"server":"example.com","port":%d,"note":"超长内容回归验证"}`, prefix, i+1, 1000+i)
	}
	return strings.Join(out, "\n")
}

func TestAllViewsFitHeightAndKeepFooterVisible(t *testing.T) {
	sizes := []struct {
		w, h int
	}{
		{80, 24},
		{100, 30},
		{120, 36},
		{160, 44},
		{220, 52},
	}

	statePath, svc, _, _ := newTestFixture(t, true)

	for _, sz := range sizes {
		for _, withNotice := range []bool{false, true} {
			m := NewModel(Options{StatePath: statePath, Service: svc})
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			m = loadSnapshot(t, m)

			if withNotice {
				m.setNotice(noticeWarn, "测试通知横幅：检查高度预算扣除后底栏仍可见")
			}

			// 准备超长订阅预览与超长日志，验证永不把底栏挤出屏幕。
			m.subPreview = buildOversizedPayload("sub", 120)
			m.subViewport.SetContent(m.subPreview)
			m.logContent = buildOversizedPayload("log", 120)
			m.logViewport.SetContent(m.logContent)
			m.coreOverride.SetContent(buildOversizedPayload("override", 120))

			assertFits := func(name string) {
				t.Helper()
				view := m.View()
				assertNoHitMarkerResidue(t, name, view.Content)
				clean := stripDesignANSI(view.Content)
				lines := strings.Split(clean, "\n")
				if len(lines) != sz.h {
					t.Errorf("%s @ %dx%d notice=%v: rendered %d lines, want exact height %d", name, sz.w, sz.h, withNotice, len(lines), sz.h)
				}
				lastLine := lines[len(lines)-1]
				hasHelp := strings.Contains(lastLine, "F1") || strings.Contains(lastLine, "帮助")
				hasMouse := strings.Contains(lastLine, "F2") || strings.Contains(lastLine, "鼠标") || strings.Contains(lastLine, "划词")
				if !hasHelp || !hasMouse {
					t.Errorf("%s @ %dx%d notice=%v: footer missing from last line: %q", name, sz.w, sz.h, withNotice, lastLine)
				}
			}

			for tab := range viewCount {
				m.activeTab = tab
				m.syncViewports()
				if tab == viewRouting {
					for sub := range routeSubCount {
						m.routeSub = sub
						assertFits(fmt.Sprintf("tab:%d/route:%d", tab, sub))
					}
					continue
				}
				if tab == viewCore {
					for sub := range coreSubCount {
						m.coreSub = sub
						assertFits(fmt.Sprintf("tab:%d/core:%d", tab, sub))
					}
					continue
				}
				assertFits(fmt.Sprintf("tab:%d", tab))
			}
		}
	}
}

func TestFullViewportFlushAndEqualHeightSplits(t *testing.T) {
	sizes := []struct {
		w, h int
	}{
		{120, 36},
		{160, 44},
		{220, 52},
	}

	statePath, svc, _, _ := newTestFixture(t, true)

	for _, sz := range sizes {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)

		checkFlush := func(name string, requireEqualBottom bool, requirePresetZones bool) {
			t.Helper()
			view := m.View()
			assertNoHitMarkerResidue(t, name, view.Content)
			lines := strings.Split(stripDesignANSI(view.Content), "\n")
			if len(lines) != sz.h {
				t.Fatalf("%s @ %dx%d: lines=%d want %d", name, sz.w, sz.h, len(lines), sz.h)
			}

			// 顶栏分割线铺满全宽。
			if divW := lipgloss.Width(lines[1]); divW != sz.w {
				t.Errorf("%s @ %dx%d: header divider width = %d, want %d", name, sz.w, sz.h, divW, sz.w)
			}

			// 首行工作区边框紧接主标签栏（第 3 行），底边框紧贴底栏分割线（倒数第 3 行），
			// 且左右边缘无缝齐平（无 35 列左右大空白断层）。
			topLine := lines[3]
			botLine := lines[sz.h-3]
			if !strings.Contains(topLine, "╭") {
				t.Errorf("%s @ %dx%d: row 3 missing top card border: %q", name, sz.w, sz.h, topLine)
			}
			if !strings.Contains(botLine, "╰") {
				t.Errorf("%s @ %dx%d: row %d missing full-height bottom border (workspace did not fill bodyH): %q", name, sz.w, sz.h, sz.h-3, botLine)
			}
			topLeftPad := len(topLine) - len(strings.TrimLeft(topLine, " "))
			topSpan := lipgloss.Width(strings.TrimRight(topLine, " "))
			if topLeftPad > 2 || sz.w-topSpan > 2 {
				t.Errorf("%s @ %dx%d: top workspace not flush (leftPad=%d span=%d want ~%d)", name, sz.w, sz.h, topLeftPad, topSpan, sz.w)
			}
			botLeftPad := len(botLine) - len(strings.TrimLeft(botLine, " "))
			botSpan := lipgloss.Width(strings.TrimRight(botLine, " "))
			if botLeftPad > 2 || sz.w-botSpan > 2 {
				t.Errorf("%s @ %dx%d: bottom workspace not flush (leftPad=%d span=%d want ~%d)", name, sz.w, sz.h, botLeftPad, botSpan, sz.w)
			}

			if requireEqualBottom {
				foundTopPair := false
				for _, line := range lines[3 : sz.h-3] {
					if strings.Count(line, "╭") >= 2 {
						foundTopPair = true
						break
					}
				}
				if !foundTopPair {
					t.Errorf("%s @ %dx%d: expected 2+ side-by-side top borders in workspace", name, sz.w, sz.h)
				}
				if cnt := strings.Count(botLine, "╰"); cnt < 2 {
					t.Errorf("%s @ %dx%d: expected 2+ equal-height bottom borders, got %d: %q", name, sz.w, sz.h, cnt, botLine)
				}
			}

			if requirePresetZones {
				if _, ok := m.zones.rectFor("route:preset:balanced"); !ok {
					t.Errorf("%s @ %dx%d: missing clickable route:preset:balanced zone", name, sz.w, sz.h)
				}
			}
		}

		m.activeTab = viewDashboard
		checkFlush("dashboard", true, false)

		m.activeTab = viewProtocols
		checkFlush("protocols", true, false)
		// 宽屏协议表不应将长协议名无谓截断为 `…`。
		protoClean := stripDesignANSI(m.View().Content)
		if strings.Contains(protoClean, "VLESS-HTTPUpgrade + E…") || strings.Contains(protoClean, "VLESS-HTTPUpgrade + E...") {
			t.Errorf("protocols @ %dx%d truncated long protocol name:\n%s", sz.w, sz.h, protoClean)
		}

		m.activeTab = viewCerts
		checkFlush("certs", true, false)

		// 侧边栏工作区（主工作区宽 sz.w - sidebarWidth - paneGap）仅在 mainW >= wideBreakpoint(112) 时强制双栏等高齐平。
		sidebarSplits := sz.w-sidebarWidth-paneGap >= wideBreakpoint
		m.activeTab = viewRouting
		m.routeSub = routeSubProfile
		if sidebarSplits {
			checkFlush("routing/profile", true, true)
		}
		m.routeSub = routeSubTunnelWARP
		if sidebarSplits {
			checkFlush("routing/warp-tunnel", true, false)
		}

		m.activeTab = viewSubscription
		m.syncViewports()
		checkFlush("subscription", true, false)

		m.activeTab = viewCore
		m.coreSub = coreSubService
		if sidebarSplits {
			checkFlush("core/service", true, false)
		}
		m.coreSub = coreSubState
		m.syncViewports()
		checkFlush("core/state", sidebarSplits, false)
	}
}

func TestSidebarWorkspaceResponsiveAndMouseZones(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)

	// 宽屏（100/120/220）呈现左侧竖排侧边栏，所有 route:sub:* / core:sub:* 精准命中。
	for _, sz := range []struct{ w, h int }{{100, 30}, {120, 36}, {220, 52}} {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)

		m.activeTab = viewRouting
		out := stripDesignANSI(m.View().Content)
		if !strings.Contains(out, "分流导航") {
			t.Errorf("routing @ %dx%d should render vertical sidebar '分流导航'", sz.w, sz.h)
		}
		for i := range routeSubCount {
			z := fmt.Sprintf("route:sub:%d", i)
			rect, ok := m.zones.rectFor(z)
			if !ok {
				t.Fatalf("routing @ %dx%d missing sidebar zone %s", sz.w, sz.h, z)
			}
			if rect.maxX >= sidebarWidth {
				t.Errorf("routing @ %dx%d zone %s leaked outside sidebar width %d: %+v", sz.w, sz.h, z, sidebarWidth, rect)
			}
			m, _ = clickZoneCenter(t, m, z)
			if m.routeSub != i {
				t.Errorf("routing @ %dx%d click %s got routeSub=%d", sz.w, sz.h, z, m.routeSub)
			}
		}
		// 侧边栏滚轮切换子页。
		sbRect, ok := m.zones.rectFor("route:sidebar")
		if !ok {
			t.Fatalf("routing @ %dx%d missing route:sidebar zone", sz.w, sz.h)
		}
		m.routeSub = routeSubProfile
		m, _ = updateWithCmd(m, tea.MouseWheelMsg{X: sbRect.minX + 1, Y: sbRect.maxY - 1, Button: tea.MouseWheelDown})
		if m.routeSub != routeSubRulesets {
			t.Errorf("routing @ %dx%d sidebar wheel down got routeSub=%d, want %d", sz.w, sz.h, m.routeSub, routeSubRulesets)
		}

		m.activeTab = viewCore
		out = stripDesignANSI(m.View().Content)
		if !strings.Contains(out, "内核导航") {
			t.Errorf("core @ %dx%d should render vertical sidebar '内核导航'", sz.w, sz.h)
		}
		for i := range coreSubCount {
			z := fmt.Sprintf("core:sub:%d", i)
			m, _ = clickZoneCenter(t, m, z)
			if m.coreSub != i {
				t.Errorf("core @ %dx%d click %s got coreSub=%d", sz.w, sz.h, z, m.coreSub)
			}
		}
	}

	// 窄屏（80x24）自动切换为顶部横排二级标签条，且所有热区依然 100% 可命中。
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	m.activeTab = viewRouting
	out := stripDesignANSI(m.View().Content)
	if strings.Contains(out, "分流导航") {
		t.Errorf("routing @ 80x24 should switch to horizontal sub-tab bar instead of vertical sidebar")
	}
	for i := range routeSubCount {
		z := fmt.Sprintf("route:sub:%d", i)
		m, _ = clickZoneCenter(t, m, z)
		if m.routeSub != i {
			t.Errorf("routing @ 80x24 click %s got routeSub=%d", z, m.routeSub)
		}
	}

	m.activeTab = viewCore
	out = stripDesignANSI(m.View().Content)
	if strings.Contains(out, "内核导航") {
		t.Errorf("core @ 80x24 should switch to horizontal sub-tab bar instead of vertical sidebar")
	}
	for i := range coreSubCount {
		z := fmt.Sprintf("core:sub:%d", i)
		m, _ = clickZoneCenter(t, m, z)
		if m.coreSub != i {
			t.Errorf("core @ 80x24 click %s got coreSub=%d", z, m.coreSub)
		}
	}
}

func TestSubscriptionFullURLAndCenteredQR(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)

	for _, sz := range []struct{ w, h int }{{160, 44}, {220, 52}} {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)
		m.activeTab = viewSubscription
		m.syncViewports()

		subURL := m.subEndpointURL()
		if subURL == "" {
			t.Fatal("fixture subscription URL should not be empty")
		}
		clean := stripDesignANSI(m.View().Content)
		// 将左栏软折行后的 URL 片段拼接校验，确保完整 URL 零截断（无 ... / …）。
		var leftJoined strings.Builder
		for _, line := range strings.Split(clean, "\n") {
			firstBorder := strings.IndexRune(line, '│')
			if firstBorder < 0 {
				continue
			}
			rest := line[firstBorder+len("│"):]
			secondBorder := strings.IndexRune(rest, '│')
			if secondBorder < 0 {
				continue
			}
			inner := strings.TrimSpace(rest[:secondBorder])
			if strings.HasPrefix(inner, "http://") || strings.HasPrefix(inner, "https://") || leftJoined.Len() > 0 {
				if inner == "" {
					break
				}
				leftJoined.WriteString(inner)
			}
		}
		if !strings.Contains(leftJoined.String(), subURL) || strings.Contains(leftJoined.String(), "…") || strings.Contains(leftJoined.String(), "...") {
			t.Errorf("subscription @ %dx%d should display full URL %q without truncation (got %q)", sz.w, sz.h, subURL, leftJoined.String())
		}
		if sz.w >= 200 && !strings.Contains(clean, subURL) {
			t.Errorf("subscription @ %dx%d should fit full URL on a single line without wrapping:\n%s", sz.w, sz.h, clean)
		}
		if strings.Count(clean, "通用订阅链接") != 1 {
			t.Errorf("subscription @ %dx%d should not duplicate '通用订阅链接' inside card body (count=%d)", sz.w, sz.h, strings.Count(clean, "通用订阅链接"))
		}
		if !strings.Contains(clean, "手机扫码导入") {
			t.Fatalf("subscription @ %dx%d should embed QR code in left panel", sz.w, sz.h)
		}

		qrRaw, err := render.RenderQRCode(subURL)
		if err != nil {
			t.Fatalf("RenderQRCode failed: %v", err)
		}
		qrFirstLine := strings.Split(strings.TrimRight(qrRaw, "\n"), "\n")[0]
		foundQR := false
		for _, line := range strings.Split(clean, "\n") {
			if strings.Contains(line, qrFirstLine) {
				// 截取左栏内框：位于最左侧 '│' 与中缝左侧 '│' 之间。
				firstBorder := strings.IndexRune(line, '│')
				rest := line[firstBorder+len("│"):]
				secondBorder := strings.IndexRune(rest, '│')
				if firstBorder < 0 || secondBorder < 0 {
					continue
				}
				inner := rest[:secondBorder]
				idx := strings.Index(inner, qrFirstLine)
				if idx < 0 {
					continue
				}
				leftGap := lipgloss.Width(inner[:idx])
				rightGap := lipgloss.Width(inner[idx+len(qrFirstLine):])
				diff := leftGap - rightGap
				if diff < 0 {
					diff = -diff
				}
				if diff > 2 {
					t.Errorf("subscription @ %dx%d QR not symmetrically centered in left pane: leftGap=%d rightGap=%d", sz.w, sz.h, leftGap, rightGap)
				}
				foundQR = true
				break
			}
		}
		if !foundQR {
			t.Errorf("subscription @ %dx%d could not locate rendered QR row inside left pane", sz.w, sz.h)
		}
	}
}

func TestActionMenuAlignedDescriptionsAndNoDuplicateSubtitle(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	m.openActionMenu(
		"证书中心操作",
		"选择要执行的证书管理操作",
		helpCerts,
		[]actionItem{
			{Label: "短项", Desc: "描述一", Value: "a"},
			{Label: "中等长度操作项", Desc: "描述二", Value: "b"},
			{Label: "添加自动签发服务商 (Provider)", Desc: "描述三", Value: "c"},
		},
		nil,
	)

	out := stripDesignANSI(m.View().Content)
	if strings.Contains(out, "使用 ↑/↓ 或滚轮选择") {
		t.Errorf("action menu should not render redundant duplicate hint subtitle:\n%s", out)
	}
	if strings.Count(out, "选择要执行的证书管理操作") != 1 {
		t.Errorf("action menu description should appear exactly once:\n%s", out)
	}
	if strings.Contains(out, "[ 帮助 F1 ]") || strings.Contains(out, "[ 取消 Esc ]") {
		t.Errorf("modal footer buttons should use unified capsules without raw brackets:\n%s", out)
	}
	if !strings.Contains(out, "帮助 F1") || !strings.Contains(out, "取消 Esc") {
		t.Errorf("modal footer buttons missing:\n%s", out)
	}

	var dashCols []int
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "  —  ") {
			col := leadingVisualColumn(line, "—")
			dashCols = append(dashCols, col)
		}
	}
	if len(dashCols) != 3 {
		t.Fatalf("expected 3 aligned description lines, got %d:\n%s", len(dashCols), out)
	}
	for i := 1; i < len(dashCols); i++ {
		if dashCols[i] != dashCols[0] {
			t.Errorf("action menu '—' separators misaligned: %v\n%s", dashCols, out)
		}
	}
}

func TestLocalizedLabelsAcrossViews(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 48})
	m = loadSnapshot(t, m)

	// 协议页：主力 / 扩展 / 内置自签 / 禁止裸英文 primary / extension。
	m.activeTab = viewProtocols
	protoOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(protoOut, "主力") {
		t.Errorf("protocols view missing localized '主力':\n%s", protoOut)
	}
	if strings.Contains(protoOut, " primary ") || strings.Contains(protoOut, " extension ") {
		t.Errorf("protocols view leaked raw group enum:\n%s", protoOut)
	}
	if strings.Contains(protoOut, "self_signed") {
		t.Errorf("protocols view should display '内置自签' instead of raw 'self_signed':\n%s", protoOut)
	}

	// 辅助函数单测确保集中式中文语义映射完整。
	if got := displayProtocolGroup("extension"); got != "扩展" {
		t.Errorf("displayProtocolGroup(extension) = %q", got)
	}
	if got := displayTransport("both"); got != "TCP+UDP" {
		t.Errorf("displayTransport(both) = %q", got)
	}
	if got := displayCertRef("self_signed"); got != "内置自签" {
		t.Errorf("displayCertRef(self_signed) = %q", got)
	}
	if got := displayIPStrategy("prefer_ipv4"); got != "IPv4 优先" {
		t.Errorf("displayIPStrategy(prefer_ipv4) = %q", got)
	}
	if got := displayTLSMode("none"); got != "无 TLS (HTTP)" {
		t.Errorf("displayTLSMode(none) = %q", got)
	}
	if got := displayRoutePreset("balanced"); got != "均衡推荐 (balanced)" {
		t.Errorf("displayRoutePreset(balanced) = %q", got)
	}
	if got := displayRoutePolicy("direct"); got != "直连 (direct)" {
		t.Errorf("displayRoutePolicy(direct) = %q", got)
	}

	// 分流预设页：应出现中文化预设标签与 IP 策略。
	m.activeTab = viewRouting
	m.routeSub = routeSubProfile
	routeOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(routeOut, "均衡推荐 (balanced)") {
		t.Errorf("routing profile view missing localized preset:\n%s", routeOut)
	}
	if !strings.Contains(routeOut, "IPv4 优先") {
		t.Errorf("routing profile view missing localized IP strategy:\n%s", routeOut)
	}

	// 订阅页：安全模式中文化。
	m.activeTab = viewSubscription
	m.syncViewports()
	subOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(subOut, "无 TLS (HTTP)") && !strings.Contains(subOut, "内置自签 HTTPS") && !strings.Contains(subOut, "绑定证书 HTTPS") && !strings.Contains(subOut, "反代后端") {
		t.Errorf("subscription view missing localized TLS mode:\n%s", subOut)
	}
}

func TestToolbarWrapPrimitive(t *testing.T) {
	reg := newHitRegistry()
	th := newTheme(true)

	b1 := reg.mark("btn:1", th.btnPrimary("复制订阅链接 c"))
	b2 := reg.mark("btn:2", th.btnSecondary("切换分流档位"))
	b3 := reg.mark("btn:3", th.btnSecondary("更多操作 a"))

	wrapped := renderToolbarWrap(30, "", b1, "  ", b2, b3)
	lines := strings.Split(wrapped, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected renderToolbarWrap to wrap at maxW=30, got %d line(s)", len(lines))
	}
	clean := reg.scanAndStrip(wrapped)
	assertNoHitMarkerResidue(t, "renderToolbarWrap", clean)
	for _, want := range []string{"复制订阅链接 c", "切换分流档位", "更多操作 a"} {
		if !strings.Contains(clean, want) {
			t.Errorf("wrapped toolbar truncated or dropped button %q:\n%s", want, clean)
		}
	}
	for _, id := range []string{"btn:1", "btn:2", "btn:3"} {
		if _, ok := reg.rectFor(id); !ok {
			t.Errorf("missing hit rect after renderToolbarWrap for %s", id)
		}
	}
	if got := renderToolbarWrap(30, "", "   "); got != "" {
		t.Errorf("empty buttons should return empty string, got %q", got)
	}
	single := renderToolbarWrap(0, b1, b2)
	if strings.Contains(single, "\n") {
		t.Errorf("maxW<=0 should keep buttons on a single line: %q", single)
	}
}

func TestFeatureHierarchyVisibilityAndNarrowWrap(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// 仪表盘直显分流档位与订阅链接。
	m.activeTab = viewDashboard
	dashOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(dashOut, "分流档位") || !strings.Contains(dashOut, "均衡推荐 (balanced)") {
		t.Errorf("dashboard should display active routing tier:\n%s", dashOut)
	}
	if !strings.Contains(dashOut, "通用链接:") {
		t.Errorf("dashboard should display universal subscription URL label:\n%s", dashOut)
	}

	// 协议页动态主按钮文案（已启用/可启用 vs 待配置）。
	m.activeTab = viewProtocols
	m.protoCursor = 0
	if m.protocols[0].Enabled || m.protocols[0].Ready {
		out := stripDesignANSI(m.View().Content)
		if !strings.Contains(out, "启停切换 Space") {
			t.Errorf("enabled/ready protocol should show '启停切换 Space':\n%s", out)
		}
	}
	unconfiguredIdx := -1
	for i, p := range m.protocols {
		if !p.Enabled && !p.Ready {
			unconfiguredIdx = i
			break
		}
	}
	if unconfiguredIdx >= 0 {
		m.protoCursor = unconfiguredIdx
		out := stripDesignANSI(m.View().Content)
		if !strings.Contains(out, "配置并启用 Space") {
			t.Errorf("unconfigured protocol should show '配置并启用 Space':\n%s", out)
		}
	}

	// 分流导航首项已更名为「分流档位」，不再出现「分流预设」。
	m.activeTab = viewRouting
	routeOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(routeOut, "分流档位") || strings.Contains(routeOut, "分流预设") {
		t.Errorf("routing sidebar should rename '分流预设' to '分流档位':\n%s", routeOut)
	}

	// 订阅页直显分流档位，且仅在启用 GitLab/Telegram 时展示 sub:push。
	m.activeTab = viewSubscription
	m.syncViewports()
	subOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(subOut, "分流档位") || !strings.Contains(subOut, "均衡推荐 (balanced)") {
		t.Errorf("subscription view should display active routing tier:\n%s", subOut)
	}
	if _, ok := m.zones.rectFor("sub:push"); ok {
		t.Errorf("sub:push should stay hidden when neither GitLab nor Telegram is enabled")
	}
	m.status.Subscription.TelegramEnabled = true
	if m.rawState != nil {
		m.rawState.Subscription.Telegram.Enabled = true
	}
	_ = m.View()
	if _, ok := m.zones.rectFor("sub:push"); !ok {
		t.Errorf("sub:push should appear when Telegram push is enabled")
	}

	// 80x24 窄屏下全部新增 L1 按钮自动折行不溢出且底栏可见。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, tc := range []struct {
		name string
		tab  viewTab
		rsub routeSubTab
		csub coreSubTab
	}{
		{"dashboard", viewDashboard, 0, 0},
		{"protocols", viewProtocols, 0, 0},
		{"certs", viewCerts, 0, 0},
		{"routing/profile", viewRouting, routeSubProfile, 0},
		{"routing/rulesets", viewRouting, routeSubRulesets, 0},
		{"routing/warp", viewRouting, routeSubTunnelWARP, 0},
		{"subscription", viewSubscription, 0, 0},
		{"core/service", viewCore, 0, coreSubService},
		{"core/logs", viewCore, 0, coreSubLogs},
	} {
		m.activeTab = tc.tab
		m.routeSub = tc.rsub
		m.coreSub = tc.csub
		m.syncViewports()
		v := m.View()
		assertNoHitMarkerResidue(t, "narrow/"+tc.name, v.Content)
		lines := strings.Split(stripDesignANSI(v.Content), "\n")
		if len(lines) != 24 {
			t.Errorf("%s @ 80x24: lines=%d want 24", tc.name, len(lines))
		}
		last := lines[len(lines)-1]
		if !strings.Contains(last, "F1") || !strings.Contains(last, "F2") || !strings.Contains(last, "^T") {
			t.Errorf("%s @ 80x24: footer missing compact key hints: %q", tc.name, last)
		}
	}
}

func TestPrintViewportSnapshots(t *testing.T) {
	if os.Getenv("SBAIO_PRINT_SNAPSHOTS") != "1" {
		t.Skip("set SBAIO_PRINT_SNAPSHOTS=1 to dump visual frames")
	}

	statePath, svc, _, _ := newTestFixture(t, true)
	for _, sz := range []struct{ w, h int }{{100, 30}, {220, 52}} {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)
		m.logContent = buildOversizedPayload("log", 80)
		m.logViewport.SetContent(m.logContent)
		m.refreshOverridePreview()

		cases := []struct {
			name string
			tab  viewTab
			rsub routeSubTab
			csub coreSubTab
		}{
			{"dashboard", viewDashboard, 0, 0},
			{"protocols", viewProtocols, 0, 0},
			{"certs", viewCerts, 0, 0},
			{"routing/profile", viewRouting, routeSubProfile, 0},
			{"routing/warp", viewRouting, routeSubTunnelWARP, 0},
			{"subscription", viewSubscription, 0, 0},
			{"core/service", viewCore, 0, coreSubService},
			{"core/logs", viewCore, 0, coreSubLogs},
		}
		for _, tc := range cases {
			m.activeTab = tc.tab
			m.routeSub = tc.rsub
			m.coreSub = tc.csub
			m.syncViewports()
			if tc.tab == viewSubscription {
				m.refreshSubPreview()
			}
			clean := stripDesignANSI(m.View().Content)
			fmt.Printf("\n=== SNAPSHOT %s @ %dx%d ===\n%s\n=== END %s ===\n", tc.name, sz.w, sz.h, clean, tc.name)
		}
	}
}
