package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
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
		{120, 36},
		{220, 55},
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
				if len(lines) > sz.h {
					t.Errorf("%s @ %dx%d notice=%v: rendered %d lines > height %d", name, sz.w, sz.h, withNotice, len(lines), sz.h)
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

func TestWideCanvasCapAndEqualHeightSplits(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 220, Height: 55})
	m = loadSnapshot(t, m)

	checkWideSplit := func(name string, requirePresetZones bool) {
		t.Helper()
		view := m.View()
		assertNoHitMarkerResidue(t, name, view.Content)
		lines := strings.Split(stripDesignANSI(view.Content), "\n")

		// 顶栏分割线铺满全宽 220。
		if divW := lipgloss.Width(lines[1]); divW != 220 {
			t.Errorf("%s: header divider width = %d, want 220", name, divW)
		}

		// 查找包含两对左右并排卡片边框的行（至少 2 个 '╭' 与 2 个 '╰'），
		// 验证：1) 居中画布限制在 168 列内；2) 左右卡片底边框处于同一行（等高对齐）。
		foundTopPair := false
		foundBottomPair := false
		for _, line := range lines {
			trimmed := strings.TrimRight(line, " ")
			if strings.Count(trimmed, "╭") >= 2 {
				foundTopPair = true
				leftPad := len(line) - len(strings.TrimLeft(line, " "))
				contentSpan := lipgloss.Width(strings.TrimSpace(trimmed))
				if contentSpan > maxContentWidth {
					t.Errorf("%s: split top card span = %d > maxContentWidth %d", name, contentSpan, maxContentWidth)
				}
				if leftPad < 20 {
					t.Errorf("%s: expected centered canvas margin >= 20 at width 220, got leftPad=%d", name, leftPad)
				}
			}
			if strings.Count(trimmed, "╰") >= 2 {
				foundBottomPair = true
			}
		}
		if !foundTopPair {
			t.Errorf("%s @ 220x55: expected side-by-side split cards (2+ '╭' on same line)", name)
		}
		if !foundBottomPair {
			t.Errorf("%s @ 220x55: expected equal-height bottom borders (2+ '╰' on same line)", name)
		}

		if requirePresetZones {
			if _, ok := m.zones.rectFor("route:preset:balanced"); !ok {
				t.Errorf("%s: missing clickable route:preset:balanced zone", name)
			}
		}
	}

	m.activeTab = viewDashboard
	checkWideSplit("dashboard", false)

	m.activeTab = viewProtocols
	checkWideSplit("protocols", false)

	m.activeTab = viewCerts
	checkWideSplit("certs", false)

	m.activeTab = viewRouting
	m.routeSub = routeSubProfile
	checkWideSplit("routing/profile", true)

	// 验证分流子标签条与右侧「快捷操作」按钮拉开间距，不再紧挨作第 7 个子标签。
	subTabLine := stripDesignANSI(strings.Split(m.View().Content, "\n")[3])
	if !strings.Contains(subTabLine, "快捷操作") {
		t.Errorf("routing sub-tab bar missing right action button: %q", subTabLine)
	}
	idxWarp := strings.Index(subTabLine, "WARP/隧道")
	idxBtn := strings.Index(subTabLine, "快捷操作")
	if idxWarp < 0 || idxBtn < 0 || lipgloss.Width(subTabLine[idxWarp+len("WARP/隧道"):idxBtn]) < 4 {
		t.Errorf("routing action button not separated from sub-tabs: %q", subTabLine)
	}

	m.routeSub = routeSubTunnelWARP
	checkWideSplit("routing/warp-tunnel", false)

	m.activeTab = viewSubscription
	m.syncViewports()
	checkWideSplit("subscription", false)
	// 220x55 下订阅页左栏空间充足，应直接内嵌二维码。
	subOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(subOut, "手机扫码导入") {
		t.Errorf("subscription @ 220x55 should embed QR code in left panel")
	}

	m.activeTab = viewCore
	m.coreSub = coreSubService
	checkWideSplit("core/service", false)
	m.coreSub = coreSubState
	checkWideSplit("core/state", false)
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
