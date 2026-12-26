package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

func TestSliceScrollWindowUnit(t *testing.T) {
	style := newTheme(true).muted

	// 内容完整落入视口时不启用滚动、不附加提示行。
	fit := sliceScrollWindow("a\nb\nc", 0, 5, scrollWindowOptions{singleBottomBar: true, mutedStyle: style})
	if fit.scrollable || fit.maxOffset != 0 || fit.content != "a\nb\nc" {
		t.Fatalf("unexpected fit result: %+v", fit)
	}

	// 单底栏模式：顶部、中部、底部。
	ten := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10"
	top := sliceScrollWindow(ten, 0, 5, scrollWindowOptions{singleBottomBar: true, mutedStyle: style})
	if !top.scrollable || top.visibleLines != 4 || top.maxOffset != 6 {
		t.Fatalf("unexpected top singleBottomBar metrics: %+v", top)
	}
	if !strings.Contains(stripDesignANSI(top.content), "下方还有内容") {
		t.Fatalf("expected down hint at top: %q", stripDesignANSI(top.content))
	}
	mid := sliceScrollWindow(ten, 3, 5, scrollWindowOptions{singleBottomBar: true, mutedStyle: style})
	if !strings.Contains(stripDesignANSI(mid.content), "滚动页面") {
		t.Fatalf("expected scroll hint at mid: %q", stripDesignANSI(mid.content))
	}
	bot := sliceScrollWindow(ten, 99, 5, scrollWindowOptions{singleBottomBar: true, mutedStyle: style})
	if bot.offset != 6 || !strings.Contains(stripDesignANSI(bot.content), "已到底部") || !strings.Contains(bot.content, "l10") {
		t.Fatalf("unexpected bottom result: %+v %q", bot, stripDesignANSI(bot.content))
	}

	// 浮层预留提示槽位模式。
	mRes := sliceScrollWindow(ten, 3, 6, scrollWindowOptions{reserveIndicators: true, mutedStyle: style})
	if !mRes.scrollable || mRes.visibleLines != 4 || lipgloss.Height(mRes.content) != 6 {
		t.Fatalf("unexpected reserved indicator height: %+v h=%d", mRes, lipgloss.Height(mRes.content))
	}
	plain := stripDesignANSI(mRes.content)
	if !strings.Contains(plain, "↑ 上方还有内容") || !strings.Contains(plain, "↓ 下方还有内容") {
		t.Fatalf("expected both top and bottom hints in middle: %q", plain)
	}

	// 极矮屏 availH=1/2 安全不崩溃。
	for _, h := range []int{1, 2} {
		r := sliceScrollWindow(ten, 0, h, scrollWindowOptions{reserveIndicators: true, mutedStyle: style})
		if lipgloss.Height(r.content) != h {
			t.Fatalf("availH=%d rendered %d lines", h, lipgloss.Height(r.content))
		}
	}
}

func TestNarrow80x24AllTabsScrollAndBottomBorders(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	// 仪表盘：初始顶部显示上方摘要卡与滚动提示，滚动后全部 6 个快捷按钮与底卡底边框完整可见。
	m.activeTab = viewDashboard
	m.pageScroll[viewDashboard] = 0
	topRaw := m.View().Content
	assertNoHitMarkerResidue(t, "dash-80x24-top", topRaw)
	topLines := strings.Split(stripDesignANSI(topRaw), "\n")
	if len(topLines) != 24 {
		t.Fatalf("dashboard 80x24 lines = %d, want 24", len(topLines))
	}
	if maxOff, ok := m.currentPageScrollBounds(); !ok || maxOff <= 0 {
		t.Fatalf("expected dashboard to be scrollable at 80x24, maxOff=%d ok=%v", maxOff, ok)
	}
	if !strings.Contains(stripDesignANSI(topRaw), "下方还有内容") {
		t.Fatalf("expected dashboard scroll hint at 80x24:\n%s", stripDesignANSI(topRaw))
	}

	// 滚到最底部：检查全部底卡完整底边框与已启用协议/订阅卡片内容。
	for range 40 {
		m, _ = updateWithCmd(m, keyMsg("down"))
	}
	botRaw := m.View().Content
	assertNoHitMarkerResidue(t, "dash-80x24-bottom", botRaw)
	botClean := stripDesignANSI(botRaw)
	if !strings.Contains(botClean, "订阅服务与证书健康") || !strings.Contains(botClean, "╰") {
		t.Fatalf("expected bottom card and border after scrolling dashboard:\n%s", botClean)
	}
	if !strings.Contains(botClean, "已到底部") {
		t.Fatalf("expected bottom indicator on dashboard:\n%s", botClean)
	}

	// 验证滚到快捷按钮区域后，全部 6 个快捷按钮均可见且热区准确可点击。
	m.pageScroll[viewDashboard] = 0
	foundAllBtns := false
	dashZones := []string{"dash:copy", "dash:sub", "dash:preset", "dash:reload", "dash:doctor", "dash:menu"}
	for range 30 {
		_ = m.View()
		allVisible := true
		for _, id := range dashZones {
			if _, ok := m.zones.rectFor(id); !ok {
				allVisible = false
				break
			}
		}
		if allVisible {
			foundAllBtns = true
			break
		}
		m, _ = updateWithCmd(m, keyMsg("down"))
	}
	if !foundAllBtns {
		t.Fatalf("could not scroll dashboard at 80x24 to reveal all 6 quick action buttons together:\n%s", stripDesignANSI(m.View().Content))
	}
	// 点击滚入可视区的 dash:sub 应精确切到订阅页。
	m, _ = clickZoneCenter(t, m, "dash:sub")
	if m.activeTab != viewSubscription {
		t.Fatalf("clicking scrolled dash:sub got tab=%d, want viewSubscription", m.activeTab)
	}

	// 校验 6 个一级页面在 80x24 下滚动到底后均保留完整底边框。
	for tab := range viewCount {
		m.switchActiveTab(tab)
		if tab == viewCore {
			m.coreSub = coreSubService
		}
		if tab == viewRouting {
			m.routeSub = routeSubProfile
		}
		m.pageScroll[tab] = 0
		if maxOff, scrollable := m.currentPageScrollBounds(); scrollable {
			m.pageScroll[tab] = maxOff
		}
		raw := m.View().Content
		assertNoHitMarkerResidue(t, fmt.Sprintf("tab-%d-80x24", tab), raw)
		clean := stripDesignANSI(raw)
		lines := strings.Split(clean, "\n")
		if len(lines) != 24 {
			t.Errorf("tab %d @ 80x24 lines = %d, want 24", tab, len(lines))
		}
		// 末行前倒数第 3/4 行（考虑可能存在的 1 行滚动条）内必须有卡片底边框 ╰。
		hasBottomBorder := false
		for i := max(len(lines)-5, 0); i < len(lines)-2; i++ {
			if strings.Contains(lines[i], "╰") && strings.Contains(lines[i], "╯") {
				hasBottomBorder = true
				break
			}
		}
		if !hasBottomBorder {
			t.Errorf("tab %d @ 80x24 bottom border missing when scrolled to end:\n%s", tab, clean)
		}
	}

	// 宽屏 160x45 下不应出现多余滚动提示条。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	for tab := range viewCount {
		m.switchActiveTab(tab)
		clean := stripDesignANSI(m.View().Content)
		if strings.Contains(clean, "下方还有内容") || strings.Contains(clean, "滚动页面") {
			t.Errorf("tab %d @ 160x45 should not show page scroll indicator:\n%s", tab, clean)
		}
	}
}

func TestLongFormScrollFocusFollowAndPinnedFooterAt80x24(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	// 构造 6 字段长表单（模拟 VMess-WS 编辑 / S3 导入等窄屏溢出表单）。
	port := "443"
	uuid := "11111111-1111-1111-1111-111111111111"
	path := "/ws"
	tlsOn := true
	certRef := "self_signed"
	cdnHost := "cdn.example.com"
	af := newActiveFormWithOptions(activeFormOptions{
		title:  "编辑协议参数 · VMess-WS(TLS)",
		hint:   "基础必填项",
		helpID: helpFormProtocol,
		width:  80,
		isDark: true,
	}, newFormGroup(
		huh.NewInput().Title("监听端口").Value(&port),
		huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
		huh.NewInput().Title("WebSocket 路径").Value(&path),
		newConfirmField("启用 TLS 加密", "开启", "关闭", &tlsOn),
		huh.NewSelect[string]().Title("证书引用").Options(
			huh.NewOption("内置自签", "self_signed"),
			huh.NewOption("s3-main", "s3-main"),
		).Value(&certRef),
		huh.NewInput().Title("CDN 伪装域名").Value(&cdnHost),
	))
	m.openForm(af)

	assertChrome := func(step string) string {
		t.Helper()
		raw := m.View().Content
		assertNoHitMarkerResidue(t, step, raw)
		clean := stripDesignANSI(raw)
		if !strings.Contains(clean, "编辑协议参数 · VMess-WS(TLS)") {
			t.Errorf("%s: missing form title:\n%s", step, clean)
		}
		for _, btn := range []string{"确认提交 Enter", "帮助 F1", "取消 Esc"} {
			if !strings.Contains(clean, btn) {
				t.Errorf("%s: missing pinned button %q:\n%s", step, btn, clean)
			}
		}
		if !strings.Contains(clean, "╭") || !strings.Contains(clean, "╰") {
			t.Errorf("%s: missing modal rounded border:\n%s", step, clean)
		}
		return clean
	}

	initial := assertChrome("initial")
	if !strings.Contains(initial, "下方还有内容") {
		t.Fatalf("expected overflow indicator on long form at 80x24:\n%s", initial)
	}
	if !strings.Contains(initial, "┃") {
		t.Fatalf("expected focus cursor ┃ on initial form view:\n%s", initial)
	}
	// 滚出视口的底部字段热区不应存在。
	if _, ok := m.zones.rectFor("form:field:0:5"); ok {
		t.Errorf("scrolled-out field form:field:0:5 should not have an active hitbox initially")
	}

	// 连续 Tab 5 次聚焦到最后一个字段（CDN 伪装域名），应自动跟随滚入可视区且保留底栏与光标。
	for i := range 5 {
		m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyTab})
		m, _ = updateWithCmd(m, huh.NextField())
		cur := assertChrome(fmt.Sprintf("tab-%d", i+1))
		if !strings.Contains(cur, "┃") {
			t.Errorf("tab-%d: focus cursor ┃ scrolled out of view:\n%s", i+1, cur)
		}
	}
	lastView := stripDesignANSI(m.View().Content)
	if !strings.Contains(lastView, "CDN 伪装域名") {
		t.Fatalf("expected last field 'CDN 伪装域名' auto-scrolled into view:\n%s", lastView)
	}
	if !strings.Contains(lastView, "↑ 上方还有内容") {
		t.Fatalf("expected top overflow indicator after scrolling down:\n%s", lastView)
	}
	if _, ok := m.zones.rectFor("form:field:0:5"); !ok {
		t.Errorf("focused field form:field:0:5 should have an active hitbox after scrolling into view")
	}
	if _, ok := m.zones.rectFor("form:field:0:0"); ok {
		t.Errorf("scrolled-out top field form:field:0:0 should not have an active hitbox")
	}

	// 鼠标滚轮回看顶部不应丢失底部按钮栏。
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.form.followFocus {
		t.Errorf("mouse wheel scrolling on overflowing form should disable followFocus")
	}
	assertChrome("after-wheel-up")
}

func TestTwelveItemActionMenuAndHelpOverlayFullBordersAt80x24(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	items := make([]actionItem, 12)
	for i := range items {
		items[i] = actionItem{
			Label: fmt.Sprintf("维护操作 %02d", i+1),
			Desc:  "示例操作说明",
			Value: fmt.Sprintf("op_%d", i+1),
		}
	}

	for _, withNotice := range []bool{false, true} {
		if withNotice {
			m.setNotice(noticeWarn, "测试告警：单行通知与菜单共存")
		} else {
			m.clearNotice()
		}
		m.openActionMenu("内核与维护操作", "选择要执行的维护操作", helpCore, items, nil)

		checkMenu := func(pos string) string {
			t.Helper()
			raw := m.View().Content
			assertNoHitMarkerResidue(t, pos, raw)
			clean := stripDesignANSI(raw)
			lines := strings.Split(clean, "\n")
			if len(lines) != 24 {
				t.Errorf("%s notice=%v: lines=%d want 24", pos, withNotice, len(lines))
			}
			if !strings.Contains(clean, "╭") || !strings.Contains(clean, "╰") {
				t.Errorf("%s notice=%v: missing rounded modal borders:\n%s", pos, withNotice, clean)
			}
			if !strings.Contains(clean, "帮助 F1") || !strings.Contains(clean, "取消 Esc") {
				t.Errorf("%s notice=%v: missing modal bottom buttons:\n%s", pos, withNotice, clean)
			}
			return clean
		}

		// 顶部状态。
		checkMenu("menu-top")
		// 中部状态。
		for range 6 {
			m, _ = updateWithCmd(m, keyMsg("down"))
		}
		checkMenu("menu-mid")
		// 底部状态。
		for range 6 {
			m, _ = updateWithCmd(m, keyMsg("down"))
		}
		bot := checkMenu("menu-bottom")
		if !strings.Contains(bot, "维护操作 12") {
			t.Errorf("menu-bottom notice=%v: missing last item 12:\n%s", withNotice, bot)
		}
		m.form = nil
	}

	// L1 仪表盘 F1 帮助浮层：80x24 完整封边 + 固定翻页/关闭按钮 + 可滚动揭示尾部说明。
	m.clearNotice()
	m.activeTab = viewDashboard
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyF1})
	helpTop := stripDesignANSI(m.View().Content)
	for _, want := range []string{"╭", "╰", "← 上一页", "下一页 →", "关闭 Esc"} {
		if !strings.Contains(helpTop, want) {
			t.Errorf("L1 help @ 80x24 missing %q:\n%s", want, helpTop)
		}
	}
	if res := m.helpScrollMetrics(); res.scrollable {
		for range res.maxOffset + 2 {
			m, _ = updateWithCmd(m, keyMsg("down"))
		}
		helpBot := stripDesignANSI(m.View().Content)
		if !strings.Contains(helpBot, "鼠标交互") || !strings.Contains(helpBot, "关闭 Esc") || !strings.Contains(helpBot, "╰") {
			t.Errorf("L1 help scrolled bottom missing lower hints/border:\n%s", helpBot)
		}
		// 滚轮向上回滚正文而非翻页。
		origID := m.helpID
		m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
		if m.helpID != origID {
			t.Errorf("scrollable help overlay wheel should scroll body, not flip helpID from %q to %q", origID, m.helpID)
		}
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp {
		t.Fatal("esc should close L1 help")
	}

	// L2 表单内 F1 帮助浮层：80x24 完整封边且关闭后零丢态恢复原表单草稿。
	draft := ""
	af := newActiveFormWithOptions(activeFormOptions{
		title:  "表单帮助零丢态测试",
		helpID: helpFormProtocol,
		width:  80,
		isDark: true,
	}, newFormGroup(huh.NewInput().Title("域名").Value(&draft)))
	m.openForm(af)
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyF1})
	if !m.showHelp || m.form == nil {
		t.Fatal("F1 inside form must keep form active")
	}
	l2Help := stripDesignANSI(m.View().Content)
	for _, want := range []string{"╭", "╰", "← 上一页", "下一页 →", "关闭 Esc"} {
		if !strings.Contains(l2Help, want) {
			t.Errorf("L2 help @ 80x24 missing %q:\n%s", want, l2Help)
		}
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp || m.form == nil || draft != "ab" {
		t.Fatalf("closing L2 help corrupted form state: showHelp=%v form=%v draft=%q", m.showHelp, m.form != nil, draft)
	}
}

func TestSingleLineNoticeAndTabSwitchClear(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	// 单行无边框通知恒占 1 行高度。
	for _, tc := range []struct {
		kind noticeKind
		text string
	}{
		{noticeOK, "已刷新 sing-box 日志"},
		{noticeWarn, "端口冲突提醒"},
		{noticeErr, "配置校验失败"},
	} {
		m.setNotice(tc.kind, tc.text)
		rendered := m.renderNoticeBanner(80)
		if h := lipgloss.Height(rendered); h != 1 {
			t.Errorf("notice kind=%v height=%d, want 1: %q", tc.kind, h, stripDesignANSI(rendered))
		}
		clean := stripDesignANSI(rendered)
		if strings.Contains(clean, "╭") || strings.Contains(clean, "╰") {
			t.Errorf("notice kind=%v should be borderless single line: %q", tc.kind, clean)
		}
	}

	// 切换顶层 Tab 自动清除旧 noticeOK。
	m.activeTab = viewCore
	m.setNotice(noticeOK, "已刷新 sing-box 日志")
	m, _ = updateWithCmd(m, keyMsg("5"))
	if m.activeTab != viewSubscription {
		t.Fatalf("expected switch to tab 5, got %d", m.activeTab)
	}
	if m.notice.kind != noticeNone || m.notice.text != "" {
		t.Fatalf("switching tabs must clear stale noticeOK, got %+v", m.notice)
	}

	// 切换顶层 Tab 保留未读 noticeWarn 与 noticeErr。
	m.setNotice(noticeWarn, "发现风险警告")
	m, _ = updateWithCmd(m, keyMsg("2"))
	if m.notice.kind != noticeWarn || m.notice.text != "发现风险警告" {
		t.Fatalf("switching tabs must preserve noticeWarn, got %+v", m.notice)
	}
	m.setNotice(noticeErr, "权限不足")
	m, _ = updateWithCmd(m, keyMsg("3"))
	if m.notice.kind != noticeErr || m.notice.text != "权限不足" {
		t.Fatalf("switching tabs must preserve noticeErr, got %+v", m.notice)
	}

	// 鼠标点击顶栏切换同样清理 noticeOK。
	m.setNotice(noticeOK, "操作成功")
	_ = m.View()
	m, _ = clickZoneCenter(t, m, "tab:0")
	if m.activeTab != viewDashboard || m.notice.kind != noticeNone {
		t.Fatalf("tab click must clear noticeOK, tab=%d notice=%+v", m.activeTab, m.notice)
	}

	// noticeOK 使用 3.5s 自动消退时长，告警/错误保持 8s。
	if noticeOKDuration.Milliseconds() != 3500 {
		t.Fatalf("noticeOKDuration = %v, want 3.5s", noticeOKDuration)
	}
	if noticeAlertDuration.Milliseconds() != 8000 {
		t.Fatalf("noticeAlertDuration = %v, want 8s", noticeAlertDuration)
	}
}
