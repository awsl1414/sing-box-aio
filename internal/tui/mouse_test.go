package tui

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
)

var hitMarkerResidueRe = regexp.MustCompile(`\x1b\[999[12];\d+z`)

func assertNoHitMarkerResidue(t *testing.T, label, s string) {
	t.Helper()
	if hitMarkerResidueRe.MatchString(s) {
		t.Fatalf("%s leaked private hit marker sequence: %q", label, hitMarkerResidueRe.FindString(s))
	}
}

func clickZoneCenter(t *testing.T, m Model, zoneID string) (Model, tea.Cmd) {
	t.Helper()
	view := m.View()
	assertNoHitMarkerResidue(t, "View("+zoneID+")", view.Content)
	rect, ok := m.zones.rectFor(zoneID)
	if !ok {
		t.Fatalf("zone %q not found in last rendered view (width=%d height=%d tab=%d)", zoneID, m.width, m.height, m.activeTab)
	}
	cx := (rect.minX + rect.maxX) / 2
	cy := (rect.minY + rect.maxY) / 2
	return updateWithCmd(m, tea.MouseClickMsg{X: cx, Y: cy, Button: tea.MouseLeft})
}

func cmdProducesClipboard(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	msg := cmd()
	if msg == nil {
		return false
	}
	if strings.Contains(fmt.Sprintf("%T", msg), "Clipboard") {
		return true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if cmdProducesClipboard(sub) {
				return true
			}
		}
	}
	return false
}

func TestHitRegistryWidthStripNestingAndNilSafe(t *testing.T) {
	// nil-safe 检查。
	var nilReg *hitRegistry
	if got := nilReg.mark("a", "中文"); got != "中文" {
		t.Fatalf("nil mark = %q, want 中文", got)
	}
	if got := nilReg.scanAndStrip("hello"); got != "hello" {
		t.Fatalf("nil scanAndStrip = %q, want hello", got)
	}
	if id, ok := nilReg.hitAt(0, 0); ok || id != "" {
		t.Fatalf("nil hitAt = (%q, %v), want empty/false", id, ok)
	}
	if _, ok := nilReg.rectFor("a"); ok {
		t.Fatal("nil rectFor should return false")
	}

	// 零显示宽度断言（含 CJK 与 ANSI 样式）。
	reg := newHitRegistry()
	styled := lipgloss.NewStyle().Bold(true).Render("中文按钮")
	marked := reg.mark("btn", styled)
	if got, want := lipgloss.Width(marked), lipgloss.Width(styled); got != want {
		t.Fatalf("lipgloss.Width(marked) = %d, want %d", got, want)
	}
	if got, want := lipgloss.Width(reg.mark("id", "中文按钮")), lipgloss.Width("中文按钮"); got != want {
		t.Fatalf("lipgloss.Width(mark(中文按钮)) = %d, want %d", got, want)
	}

	// CJK 坐标、居中放置、并排卡片不串区、截断行无残留且安全闭合。
	leftCard := reg.mark("card:left", "左卡AB")
	rightCard := reg.mark("card:right", "右卡CD")
	joined := lipgloss.JoinHorizontal(lipgloss.Top, leftCard, "  ", rightCard)

	btn := reg.mark("inner:btn", "[确认]")
	outer := reg.mark("outer:box", "  "+btn+"  ")
	placed := lipgloss.Place(40, 5, lipgloss.Center, lipgloss.Center, outer)

	truncLine := truncateVisual(reg.mark("trunc:row", "这是一段会被截断的长中文按钮文案"), 14)
	raw := joined + "\n" + placed + "\n" + truncLine

	clean := reg.scanAndStrip(raw)
	assertNoHitMarkerResidue(t, "scanAndStrip", clean)

	leftRect, ok := reg.rectFor("card:left")
	if !ok || leftRect.minX != 0 || leftRect.maxX != 5 || leftRect.minY != 0 {
		t.Fatalf("unexpected left card rect: %+v ok=%v", leftRect, ok)
	}
	rightRect, ok := reg.rectFor("card:right")
	if !ok || rightRect.minX != 8 || rightRect.maxX != 13 || rightRect.minY != 0 {
		t.Fatalf("unexpected right card rect: %+v ok=%v", rightRect, ok)
	}

	btnRect, ok := reg.rectFor("inner:btn")
	if !ok {
		t.Fatal("inner:btn rect missing")
	}
	if gotID, hit := reg.hitAt(btnRect.minX, btnRect.minY); !hit || gotID != "inner:btn" {
		t.Fatalf("hit inner:btn = (%q, %v), want inner:btn", gotID, hit)
	}
	outerRect, ok := reg.rectFor("outer:box")
	if !ok {
		t.Fatal("outer:box rect missing")
	}
	if gotID, hit := reg.hitAt(outerRect.minX, outerRect.minY); !hit || gotID != "outer:box" {
		t.Fatalf("hit outer padding = (%q, %v), want outer:box", gotID, hit)
	}
	if _, ok := reg.rectFor("trunc:row"); !ok {
		t.Fatal("truncated row should auto-close and record its hitbox")
	}

	// 并发 -race 安全验证。
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				s := reg.mark(fmt.Sprintf("g:%d:%d", id, i%5), "并发按钮")
				out := reg.scanAndStrip(s)
				assertNoHitMarkerResidue(t, "race", out)
				_, _ = reg.hitAt(1, 0)
			}
		}(g)
	}
	wg.Wait()
}

func TestMouseModeToggleAndFormDraftPreservation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	// 默认开启 CellMotion。
	if got := m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Fatalf("default MouseMode = %v, want MouseModeCellMotion", got)
	}

	// Enter 绝不误触发鼠标模式切换。
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if !m.mouseEnabled || m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("Enter key must never toggle mouse mode")
	}

	// 打开表单并输入草稿，分别通过 F2、ctrl+g 与点击 footer:mouse 切换，草稿零丢失。
	draft := ""
	af := newActiveFormWithOptions(activeFormOptions{
		title: "鼠标模式切换测试",
		width: 100,
	}, newFormGroup(huh.NewInput().Title("名称").Value(&draft)))
	m.openFormFromKey(af, "e")
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'b', Text: "b"})

	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyF2})
	if m.mouseEnabled || m.View().MouseMode != tea.MouseModeNone || m.form == nil || draft != "ab" {
		t.Fatalf("F2 toggle failed: mouse=%v form=%v draft=%q", m.mouseEnabled, m.form != nil, draft)
	}

	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if !m.mouseEnabled || m.View().MouseMode != tea.MouseModeCellMotion || m.form == nil || draft != "ab" {
		t.Fatalf("ctrl+g toggle failed: mouse=%v form=%v draft=%q", m.mouseEnabled, m.form != nil, draft)
	}

	m, _ = clickZoneCenter(t, m, "footer:mouse")
	if m.mouseEnabled || m.View().MouseMode != tea.MouseModeNone || m.form == nil || draft != "ab" {
		t.Fatalf("footer:mouse click failed: mouse=%v form=%v draft=%q", m.mouseEnabled, m.form != nil, draft)
	}

	// 80 列窄终端下底栏右侧 3 个工具胶囊均完整渲染且可命中。
	m.form = nil
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	v80 := m.View()
	assertNoHitMarkerResidue(t, "footer-80", v80.Content)
	for _, z := range []string{"footer:mouse", "footer:theme", "footer:help"} {
		rect, ok := m.zones.rectFor(z)
		if !ok || rect.maxX >= 80 {
			t.Fatalf("narrow footer capsule %q clipped or missing: rect=%+v ok=%v", z, rect, ok)
		}
	}
}

func TestGlobalViewsMouseClickDoubleClickAndWheel(t *testing.T) {
	// 未初始化欢迎页：滚轮、单击医生/菜单/自定义/极速部署、屏蔽 tab:1。
	uninitPath, uninitSvc, _, _ := newTestFixture(t, false)
	mu := NewModel(Options{StatePath: uninitPath, Service: uninitSvc})
	mu, _ = updateWithCmd(mu, tea.WindowSizeMsg{Width: 100, Height: 34})
	mu = loadSnapshot(t, mu)

	mu, _ = updateWithCmd(mu, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if mu.welcomeCursor != 1 {
		t.Fatalf("welcome wheel down cursor = %d, want 1", mu.welcomeCursor)
	}
	mu, _ = clickZoneCenter(t, mu, "welcome:menu")
	if mu.form == nil || mu.form.kind != formKindActionMenu {
		t.Fatal("welcome:menu should open action menu")
	}
	mu, _ = clickZoneCenter(t, mu, "modal:cancel")
	if mu.form != nil {
		t.Fatal("modal:cancel should close welcome menu")
	}
	mu, _ = clickZoneCenter(t, mu, "welcome:custom")
	if mu.form == nil || mu.form.helpID != helpFormInit {
		t.Fatalf("welcome:custom should open init form, form=%v", mu.form)
	}
	mu.form = nil
	var docCmd tea.Cmd
	mu, docCmd = clickZoneCenter(t, mu, "welcome:doctor")
	if docCmd == nil || !mu.isBusy() {
		t.Fatal("welcome:doctor should trigger doctor command")
	}
	mu.finishWrite()
	var initCmd tea.Cmd
	mu, initCmd = clickZoneCenter(t, mu, "welcome:express")
	if initCmd == nil || !mu.isBusy() || len(mu.busySteps) < 4 {
		t.Fatal("welcome:express should trigger instant deploy")
	}
	mu.finishWrite()

	// 已初始化全 6 视图。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// 仪表盘按钮。
	m, _ = clickZoneCenter(t, m, "dash:menu")
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("dash:menu should open dashboard action menu")
	}
	m.form = nil
	m, _ = clickZoneCenter(t, m, "dash:sub")
	if m.activeTab != viewSubscription {
		t.Fatalf("dash:sub should switch to subscription tab, got %d", m.activeTab)
	}

	// 顶栏切至协议页：单击选中、双击打开菜单、滚轮移动光标、点击按钮。
	m, _ = clickZoneCenter(t, m, "tab:1")
	if m.activeTab != viewProtocols {
		t.Fatalf("tab:1 should switch to protocols, got %d", m.activeTab)
	}
	if len(m.protocols) >= 2 {
		m, _ = clickZoneCenter(t, m, "proto:row:1")
		if m.protoCursor != 1 || m.form != nil {
			t.Fatalf("single click proto:row:1 should select without opening menu: cursor=%d form=%v", m.protoCursor, m.form)
		}
		m, _ = clickZoneCenter(t, m, "proto:row:1")
		if m.form == nil || m.form.kind != formKindActionMenu {
			t.Fatal("double click proto:row:1 within 450ms should open action menu")
		}
		m.form = nil
		m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
		if m.protoCursor != 0 {
			t.Fatalf("proto wheel up cursor = %d, want 0", m.protoCursor)
		}
	}
	m, _ = clickZoneCenter(t, m, "proto:menu")
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("proto:menu should open protocol action menu")
	}
	m.form = nil

	// 证书中心。
	m, _ = clickZoneCenter(t, m, "tab:2")
	if m.activeTab != viewCerts {
		t.Fatalf("tab:2 should switch to certs, got %d", m.activeTab)
	}
	if len(m.certs) > 0 {
		m, _ = clickZoneCenter(t, m, "cert:row:0")
		m, _ = clickZoneCenter(t, m, "cert:row:0")
		if m.form == nil || m.form.kind != formKindActionMenu {
			t.Fatal("double click cert:row:0 should open cert action menu")
		}
		m.form = nil
	}
	m, _ = clickZoneCenter(t, m, "cert:menu")
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("cert:menu should open cert action menu")
	}
	m.form = nil

	// 分流与隧道：6 个子标签 + 按钮 + 列表行双击。
	m, _ = clickZoneCenter(t, m, "tab:3")
	if m.activeTab != viewRouting {
		t.Fatalf("tab:3 should switch to routing, got %d", m.activeTab)
	}
	for i := range int(routeSubCount) {
		m, _ = clickZoneCenter(t, m, fmt.Sprintf("route:sub:%d", i))
		if int(m.routeSub) != i || m.routeCursor != 0 {
			t.Fatalf("click route:sub:%d got sub=%d cursor=%d", i, m.routeSub, m.routeCursor)
		}
	}
	m, _ = clickZoneCenter(t, m, "route:menu")
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("route:menu should open routing action menu")
	}
	m.form = nil

	// 订阅页：5 个格式标签 + 滚轮滚动视口 + 菜单按钮。
	m, _ = clickZoneCenter(t, m, "tab:4")
	if m.activeTab != viewSubscription {
		t.Fatalf("tab:4 should switch to subscription, got %d", m.activeTab)
	}
	for i := range int(subFmtCount) {
		m, _ = clickZoneCenter(t, m, fmt.Sprintf("sub:fmt:%d", i))
		if int(m.subFmt) != i {
			t.Fatalf("click sub:fmt:%d got fmt=%d", i, m.subFmt)
		}
	}
	m, _ = clickZoneCenter(t, m, "sub:fmt:0")
	longLines := make([]string, 60)
	for i := range longLines {
		longLines[i] = fmt.Sprintf("line %02d payload", i)
	}
	m.subViewport.SetContent(strings.Join(longLines, "\n"))
	m.subViewport.GotoTop()
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.subViewport.YOffset() != wheelScrollLines {
		t.Fatalf("subViewport wheel down YOffset = %d, want %d", m.subViewport.YOffset(), wheelScrollLines)
	}
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.subViewport.YOffset() != 0 {
		t.Fatalf("subViewport wheel up YOffset = %d, want 0", m.subViewport.YOffset())
	}

	// 内核与维护：4 个子标签 + 日志/覆写滚轮滚动。
	m, _ = clickZoneCenter(t, m, "tab:5")
	if m.activeTab != viewCore {
		t.Fatalf("tab:5 should switch to core, got %d", m.activeTab)
	}
	m.logContent = strings.Join(longLines, "\n")
	m.logViewport.SetContent(m.logContent)
	m.logViewport.GotoTop()
	m, _ = clickZoneCenter(t, m, "core:sub:1")
	if m.coreSub != coreSubLogs {
		t.Fatalf("click core:sub:1 got coreSub=%d", m.coreSub)
	}
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.logViewport.YOffset() != wheelScrollLines {
		t.Fatalf("logViewport wheel down YOffset = %d, want %d", m.logViewport.YOffset(), wheelScrollLines)
	}
	m, _ = clickZoneCenter(t, m, "core:sub:3")
	if m.coreSub != coreSubState {
		t.Fatalf("click core:sub:3 got coreSub=%d", m.coreSub)
	}
	m.coreOverride.SetContent(strings.Join(longLines, "\n"))
	m.coreOverride.GotoTop()
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.coreOverride.YOffset() != wheelScrollLines {
		t.Fatalf("coreOverride wheel down YOffset = %d, want %d", m.coreOverride.YOffset(), wheelScrollLines)
	}

	// 帮助浮层：点击按钮翻页、滚轮翻页、点击外部关闭。
	m, _ = clickZoneCenter(t, m, "footer:help")
	if !m.showHelp {
		t.Fatal("footer:help should open help overlay")
	}
	origHelpID := m.helpID
	m, _ = clickZoneCenter(t, m, "help:next")
	if m.helpID == origHelpID {
		t.Fatal("help:next should advance help page")
	}
	m, _ = clickZoneCenter(t, m, "help:prev")
	if m.helpID != origHelpID {
		t.Fatal("help:prev should return to original help page")
	}
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.helpID == origHelpID {
		t.Fatal("wheel down on help overlay should advance page")
	}
	m, _ = clickZoneCenter(t, m, "help:close")
	if m.showHelp {
		t.Fatal("help:close should close help overlay")
	}
	m, _ = clickZoneCenter(t, m, "footer:help")
	_ = m.View()
	m, _ = updateWithCmd(m, tea.MouseClickMsg{X: 0, Y: 10, Button: tea.MouseLeft})
	if m.showHelp {
		t.Fatal("clicking outside help:box should close help overlay")
	}
}

func TestClickableModalsAndStackingIsolation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 34})
	m = loadSnapshot(t, m)

	// 动作菜单：长菜单滚轮、单击执行、点外部关闭、帮助零丢失、主题切换。
	// 动态容量上限提升至 18，使用 24 项确保在 100x34 下触发滚动窗口。
	longItems := make([]actionItem, 24)
	for i := range longItems {
		longItems[i] = actionItem{Label: fmt.Sprintf("操作 %d", i+1), Desc: "描述文案", Value: fmt.Sprintf("act_%d", i+1)}
	}
	picked := ""
	m.openActionMenu("长菜单", "支持滚动窗口", "", longItems, func(m *Model, v string) tea.Cmd {
		picked = v
		return nil
	})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	menuView := m.View().Content
	assertNoHitMarkerResidue(t, "action-menu", menuView)
	if !strings.Contains(stripDesignANSI(menuView), "下方还有") {
		t.Fatalf("expected long action menu scroll indicator:\n%s", stripDesignANSI(menuView))
	}
	// 弹窗打开时点击顶栏 tab:2 必须被屏蔽。
	m, _ = clickZoneCenter(t, m, "tab:2")
	if m.activeTab != viewDashboard || m.form == nil {
		t.Fatal("clicking tab:2 while action menu is open must be blocked")
	}
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.form.menuCursor != 1 {
		t.Fatalf("menu wheel down cursor = %d, want 1", m.form.menuCursor)
	}
	m, _ = clickZoneCenter(t, m, "footer:help")
	if !m.showHelp || m.form == nil {
		t.Fatal("footer:help should open help without losing active menu")
	}
	m, _ = clickZoneCenter(t, m, "help:close")
	m, _ = clickZoneCenter(t, m, "modal:menu:1")
	if picked != "act_2" || m.form != nil {
		t.Fatalf("clicking modal:menu:1 got picked=%q form=%v", picked, m.form)
	}

	// 点外部空白遮罩取消菜单。
	m.openActionMenu("外部关闭测试", "", "", longItems[:2], func(m *Model, v string) tea.Cmd {
		picked = v
		return nil
	})
	_ = m.View()
	m, _ = updateWithCmd(m, tea.MouseClickMsg{X: 0, Y: 10, Button: tea.MouseLeft})
	if m.form != nil {
		t.Fatal("clicking outside modal:box should close action menu")
	}

	// 安全确认框：左对齐双按钮、高危默认取消、busyWrite 写锁防连点重复触发。
	confirmed := 0
	m.openConfirmDialog("高危操作确认", "此操作不可撤销", "确认删除", "取消", "", false, func(m *Model) tea.Cmd {
		confirmed++
		return nil
	})
	if m.form.confirmValue {
		t.Fatal("defaultYes=false confirm dialog should default to false (Negative)")
	}
	// 写锁生效时点确认不得执行。
	m.beginWrite("test", nil)
	m, _ = clickZoneCenter(t, m, "modal:confirm:yes")
	if confirmed != 0 || m.form == nil {
		t.Fatalf("busyWrite must block modal:confirm:yes: confirmed=%d form=%v", confirmed, m.form)
	}
	// 解除写锁后正常点击确认。
	m.finishWrite()
	m, _ = clickZoneCenter(t, m, "modal:confirm:yes")
	if confirmed != 1 || m.form != nil {
		t.Fatalf("modal:confirm:yes should run once: confirmed=%d form=%v", confirmed, m.form)
	}
	// 点击 Negative 不触发回调。
	m.openConfirmDialog("取消测试", "", "确认", "取消", "", false, func(m *Model) tea.Cmd {
		confirmed++
		return nil
	})
	m, _ = clickZoneCenter(t, m, "modal:confirm:no")
	if confirmed != 1 || m.form != nil {
		t.Fatalf("modal:confirm:no must not execute callback: confirmed=%d", confirmed)
	}

	// 标准 huh 表单：点内部不误关，末字段滚轮下不误提交。
	submitted := false
	fieldVal := "abc"
	af := newActiveFormWithOptions(activeFormOptions{
		title: "单字段表单",
		width: 100,
		onSubmit: func(m *Model) tea.Cmd {
			submitted = true
			return nil
		},
	}, newFormGroup(huh.NewInput().Title("值").Value(&fieldVal)))
	m.openForm(af)
	m, _ = clickZoneCenter(t, m, "modal:box")
	if m.form == nil {
		t.Fatal("clicking inside standard form modal:box must not close form")
	}
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if submitted || m.form == nil {
		t.Fatal("mouse wheel down on last field of standard form must NOT submit")
	}
	m, _ = clickZoneCenter(t, m, "modal:cancel")
	if m.form != nil || submitted {
		t.Fatal("modal:cancel on standard form should dismiss without submitting")
	}

	// 分步部署进度卡片期间阻断 tab 点击与滚轮，仅放行底栏工具胶囊。
	m.beginWrite("正在部署…", []string{"步骤 1", "步骤 2"})
	m, _ = clickZoneCenter(t, m, "tab:3")
	if m.activeTab != viewDashboard {
		t.Fatalf("busy overlay must block tab:3 click, got tab=%d", m.activeTab)
	}
	m, _ = clickZoneCenter(t, m, "footer:mouse")
	if m.mouseEnabled {
		t.Fatal("footer:mouse must remain clickable during busy overlay")
	}
	m.finishWrite()

	// busyWrite（无步骤）期间也必须屏蔽顶栏 tab 点击。
	m.beginWrite("test", nil)
	m, _ = clickZoneCenter(t, m, "tab:2")
	if m.activeTab != viewDashboard {
		t.Fatalf("busyWrite must block tab:2 click, got tab=%d", m.activeTab)
	}
	m.finishWrite()
}

func TestOSC52ClipboardCopy(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 110, Height: 36})
	m = loadSnapshot(t, m)

	// 部署成功卡片：点击复制与按 c。
	m.initSuccess = &initSuccessMsg{
		Result: &service.InitResult{EnabledProtocols: []string{"vless_reality"}},
		SubURL: "https://example.com/sub/test-token",
	}
	// 弹窗打开时点击顶栏 tab 必须被屏蔽。
	m, _ = clickZoneCenter(t, m, "tab:3")
	if m.activeTab != viewDashboard || m.initSuccess == nil {
		t.Fatal("clicking tab:3 while initSuccess card is open must be blocked")
	}
	var cmd tea.Cmd
	m, cmd = clickZoneCenter(t, m, "success:copy")
	if !cmdProducesClipboard(cmd) {
		t.Fatal("success:copy click must return OSC 52 SetClipboard cmd")
	}
	if !strings.Contains(m.notice.text, "F2") {
		t.Fatalf("copy notice should mention F2 fallback, got %q", m.notice.text)
	}
	m.notice = notice{}
	m, cmd = updateWithCmd(m, keyMsg("c"))
	if !cmdProducesClipboard(cmd) || !strings.Contains(m.notice.text, "订阅链接") {
		t.Fatalf("'c' on initSuccess card failed: clip=%v notice=%q", cmdProducesClipboard(cmd), m.notice.text)
	}
	m, _ = clickZoneCenter(t, m, "success:sub")
	if m.initSuccess != nil || m.activeTab != viewSubscription {
		t.Fatalf("success:sub should switch to subscription view, initSuccess=%v tab=%d", m.initSuccess, m.activeTab)
	}

	// 订阅页：JSON 格式下优先复制对外订阅 URL；URI 格式下复制当前内容。
	m.subFmt = subFmtSingBox
	m.refreshSubPreview()
	m, cmd = clickZoneCenter(t, m, "sub:copy")
	if !cmdProducesClipboard(cmd) || !strings.Contains(m.notice.text, "F2") {
		t.Fatalf("sub:copy failed: clip=%v notice=%q", cmdProducesClipboard(cmd), m.notice.text)
	}
	if m.subEndpointURL() != "" && !strings.Contains(m.notice.text, "订阅链接") {
		t.Fatalf("expected URL copy notice on sing-box format, got %q", m.notice.text)
	}

	m.subFmt = subFmtURI
	m.refreshSubPreview()
	m, cmd = updateWithCmd(m, keyMsg("c"))
	if !cmdProducesClipboard(cmd) || !strings.Contains(m.notice.text, "当前订阅内容") {
		t.Fatalf("expected content copy notice on URI format, clip=%v notice=%q", cmdProducesClipboard(cmd), m.notice.text)
	}
}

func TestL1QuickActionZonesAndSafetyIsolation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)

	for _, sz := range []struct{ w, h int }{{120, 36}, {220, 52}} {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)

		assertZonesPresent := func(label string, ids ...string) {
			t.Helper()
			v := m.View()
			assertNoHitMarkerResidue(t, fmt.Sprintf("%s@%dx%d", label, sz.w, sz.h), v.Content)
			for _, id := range ids {
				rect, ok := m.zones.rectFor(id)
				if !ok {
					t.Errorf("%s @ %dx%d missing L1 zone %q", label, sz.w, sz.h, id)
					continue
				}
				if rect.maxX >= sz.w || rect.maxY >= sz.h {
					t.Errorf("%s @ %dx%d zone %q out of bounds: %+v", label, sz.w, sz.h, id, rect)
				}
			}
		}

		// 仪表盘。
		m.activeTab = viewDashboard
		assertZonesPresent("dashboard", "dash:copy", "dash:sub", "dash:preset", "dash:reload", "dash:doctor", "dash:menu")
		var cmd tea.Cmd
		m, cmd = clickZoneCenter(t, m, "dash:copy")
		if !cmdProducesClipboard(cmd) {
			t.Errorf("dash:copy @ %dx%d must trigger OSC 52 clipboard", sz.w, sz.h)
		}
		m, _ = clickZoneCenter(t, m, "dash:preset")
		if m.form == nil || m.form.kind != formKindActionMenu || !strings.Contains(m.form.title, "分流档位") {
			t.Errorf("dash:preset @ %dx%d should open preset menu, form=%v", sz.w, sz.h, m.form)
		}
		m.form = nil
		m, cmd = clickZoneCenter(t, m, "dash:reload")
		if cmd == nil || !m.isBusy() {
			t.Errorf("dash:reload @ %dx%d should trigger reload action", sz.w, sz.h)
		}
		m.finishWrite()

		// 确认快捷键 d 与 c 在已初始化仪表盘同样可用。
		m, cmd = updateWithCmd(m, keyMsg("c"))
		if !cmdProducesClipboard(cmd) {
			t.Errorf("key 'c' on dashboard @ %dx%d should copy link", sz.w, sz.h)
		}
		m, cmd = updateWithCmd(m, keyMsg("d"))
		if cmd == nil || !m.isBusy() {
			t.Errorf("key 'd' on dashboard @ %dx%d should trigger doctor", sz.w, sz.h)
		}
		m.finishWrite()

		// 协议与端口。
		m.activeTab = viewProtocols
		assertZonesPresent("protocols", "proto:toggle", "proto:edit", "proto:randport", "proto:menu")
		m, _ = clickZoneCenter(t, m, "proto:edit")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("proto:edit @ %dx%d should open protocol edit form", sz.w, sz.h)
		}
		m.form = nil
		m, cmd = clickZoneCenter(t, m, "proto:randport")
		if cmd == nil || !m.isBusy() {
			t.Errorf("proto:randport @ %dx%d should trigger random port action", sz.w, sz.h)
		}
		m.finishWrite()

		// 证书中心。
		m.activeTab = viewCerts
		assertZonesPresent("certs", "cert:add", "cert:bind", "cert:sync", "cert:menu")
		m, _ = clickZoneCenter(t, m, "cert:add")
		if m.form == nil || m.form.kind != formKindActionMenu || !strings.Contains(m.form.title, "导入 / 签发证书") {
			t.Errorf("cert:add @ %dx%d should open add submenu", sz.w, sz.h)
		}
		m.form = nil
		m, _ = clickZoneCenter(t, m, "cert:bind")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("cert:bind @ %dx%d should open bind form", sz.w, sz.h)
		}
		m.form = nil
		m, _ = clickZoneCenter(t, m, "cert:sync")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("cert:sync @ %dx%d should open sync form", sz.w, sz.h)
		}
		m.form = nil

		// 分流与隧道。
		m.activeTab = viewRouting
		m.routeSub = routeSubProfile
		assertZonesPresent("routing/profile", "route:adblock", "route:final", "route:ipmode", "route:menu")
		m, cmd = clickZoneCenter(t, m, "route:adblock")
		if cmd == nil || !m.isBusy() {
			t.Errorf("route:adblock @ %dx%d should toggle adblock", sz.w, sz.h)
		}
		m.finishWrite()
		m, cmd = clickZoneCenter(t, m, "route:final")
		if cmd == nil || !m.isBusy() {
			t.Errorf("route:final @ %dx%d should toggle final policy", sz.w, sz.h)
		}
		m.finishWrite()
		m, _ = clickZoneCenter(t, m, "route:ipmode")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("route:ipmode @ %dx%d should open IP mode form", sz.w, sz.h)
		}
		m.form = nil

		m.routeSub = routeSubRulesets
		assertZonesPresent("routing/rulesets", "route:rs:sync", "route:rs:source", "route:menu")
		m, cmd = clickZoneCenter(t, m, "route:rs:sync")
		if cmd == nil || !m.isBusy() {
			t.Errorf("route:rs:sync @ %dx%d should sync rulesets", sz.w, sz.h)
		}
		m.finishWrite()
		m, _ = clickZoneCenter(t, m, "route:rs:source")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("route:rs:source @ %dx%d should open source form", sz.w, sz.h)
		}
		m.form = nil

		for _, sub := range []routeSubTab{routeSubServerRules, routeSubCustomRules, routeSubOutbounds} {
			m.routeSub = sub
			assertZonesPresent(fmt.Sprintf("routing/sub:%d", sub), "route:add", "route:menu")
			m, _ = clickZoneCenter(t, m, "route:add")
			if m.form == nil || m.form.kind != formKindStandard {
				t.Errorf("route:add on sub %d @ %dx%d should open add form", sub, sz.w, sz.h)
			}
			m.form = nil
		}

		m.routeSub = routeSubTunnelWARP
		assertZonesPresent("routing/warp", "route:warp", "route:tunnel", "route:menu")
		m, _ = clickZoneCenter(t, m, "route:warp")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("route:warp @ %dx%d should open WARP form", sz.w, sz.h)
		}
		m.form = nil
		m, _ = clickZoneCenter(t, m, "route:tunnel")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("route:tunnel @ %dx%d should open tunnel form", sz.w, sz.h)
		}
		m.form = nil

		// 订阅与通知：点击 sub:preset 弹出三档选择，切换后刷新预览。
		m.activeTab = viewSubscription
		m.syncViewports()
		assertZonesPresent("subscription", "sub:copy", "sub:preset", "sub:menu")
		m, _ = clickZoneCenter(t, m, "sub:preset")
		if m.form == nil || m.form.kind != formKindActionMenu || len(m.form.menuItems) != 3 {
			t.Fatalf("sub:preset @ %dx%d should open 3-tier preset menu, form=%v", sz.w, sz.h, m.form)
		}
		m, cmd = clickZoneCenter(t, m, "modal:menu:0")
		m = drainCmds(m, cmd, 8)
		if m.rawState == nil || m.rawState.Routing.ClientProfile.Preset != "minimal" {
			t.Errorf("selecting minimal tier via sub:preset @ %dx%d did not persist preset", sz.w, sz.h)
		}

		// 内核与维护：按子页直出安全 L1，停服/卸载留 L3 二次确认。
		m.activeTab = viewCore
		m.coreSub = coreSubService
		assertZonesPresent("core/service", "core:reload", "core:restart", "core:check", "core:upgrade", "core:menu")
		for _, zid := range []string{"core:reload", "core:restart", "core:check"} {
			m, cmd = clickZoneCenter(t, m, zid)
			if cmd == nil || !m.isBusy() {
				t.Errorf("%s @ %dx%d should trigger action", zid, sz.w, sz.h)
			}
			m.finishWrite()
		}
		m, _ = clickZoneCenter(t, m, "core:upgrade")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("core:upgrade @ %dx%d should open install/upgrade form", sz.w, sz.h)
		}
		m.form = nil

		m.coreSub = coreSubLogs
		m.syncViewports()
		assertZonesPresent("core/logs", "core:logs", "core:menu")
		m, cmd = clickZoneCenter(t, m, "core:logs")
		if cmd == nil || !m.isBusy() {
			t.Errorf("core:logs @ %dx%d should fetch logs", sz.w, sz.h)
		}
		m.finishWrite()

		m.coreSub = coreSubAPI
		assertZonesPresent("core/api", "core:api", "core:menu")
		m, _ = clickZoneCenter(t, m, "core:api")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("core:api @ %dx%d should open API form", sz.w, sz.h)
		}
		m.form = nil

		m.coreSub = coreSubState
		m.syncViewports()
		assertZonesPresent("core/state", "core:export", "core:override", "core:menu")
		m, _ = clickZoneCenter(t, m, "core:export")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("core:export @ %dx%d should open export form", sz.w, sz.h)
		}
		m.form = nil
		m, _ = clickZoneCenter(t, m, "core:override")
		if m.form == nil || m.form.kind != formKindStandard {
			t.Errorf("core:override @ %dx%d should open override form", sz.w, sz.h)
		}
		m.form = nil

		// 确认 L3 停服操作必须弹出默认取消的二次确认框，绝不绕过。
		m, _ = clickZoneCenter(t, m, "core:menu")
		if m.form == nil || m.form.kind != formKindActionMenu {
			t.Fatalf("core:menu @ %dx%d should open core menu", sz.w, sz.h)
		}
		stopIdx := -1
		for i, it := range m.form.menuItems {
			if it.Value == "stop" {
				stopIdx = i
				break
			}
		}
		if stopIdx < 0 {
			t.Fatalf("core menu missing 'stop' action")
		}
		m, _ = clickZoneCenter(t, m, fmt.Sprintf("modal:menu:%d", stopIdx))
		if m.form == nil || m.form.kind != formKindConfirm || m.form.confirmValue {
			t.Fatalf("stopping service must show default-cancel confirm dialog, form=%+v", m.form)
		}
		m.form = nil
	}
}
