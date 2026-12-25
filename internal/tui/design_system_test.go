package tui

import (
	"image/color"
	"regexp"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

var designANSIRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripDesignANSI(s string) string {
	return designANSIRe.ReplaceAllString(s, "")
}

func TestFormatVersionLabel(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"v0.1.0-rc.1", "v0.1.0-rc.1"},
		{"V1.2.3", "V1.2.3"},
		{"0.1.0", "v0.1.0"},
		{" 0.2.0-beta ", "v0.2.0-beta"},
		{"dev", "dev"},
		{"DEV", "dev"},
		{"-", "dev"},
		{"", "dev"},
		{"   ", "dev"},
	}
	for _, tc := range cases {
		if got := formatVersionLabel(tc.in); got != tc.want {
			t.Errorf("formatVersionLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectDarkBgFromEnv(t *testing.T) {
	cases := []struct {
		env  string
		want bool
	}{
		{"", false},
		{"invalid", false},
		{"15;0", true},
		{"0;15", false},
		{"0;default;7", false},
		{"15;default;8", true},
		{"7;2", true},
		{"0;9", false},
	}
	for _, tc := range cases {
		if got := detectDarkBgFromEnv(tc.env); got != tc.want {
			t.Errorf("detectDarkBgFromEnv(%q) = %v, want %v", tc.env, got, tc.want)
		}
	}
}

func TestAdaptiveThemeAndHuhTheme(t *testing.T) {
	light := newTheme(false)
	dark := newTheme(true)

	// header / footer / rowActive 严禁带背景色，根治浅色终端嵌套黑条。
	for name, st := range map[string]lipgloss.Style{
		"light.header":    light.header,
		"light.footer":    light.footer,
		"light.rowActive": light.rowActive,
		"light.tabIdle":   light.tabIdle,
		"dark.header":     dark.header,
		"dark.footer":     dark.footer,
		"dark.rowActive":  dark.rowActive,
		"dark.tabIdle":    dark.tabIdle,
	} {
		if bg := st.GetBackground(); bg != nil {
			if _, isNoColor := bg.(lipgloss.NoColor); !isNoColor {
				t.Errorf("%s must have transparent background, got %#v", name, bg)
			}
		}
	}

	// 验证 (light, dark) 极性差异。
	if colorToHex(light.accentColor) != "#0e7490" {
		t.Fatalf("light accent = %s, want #0e7490", colorToHex(light.accentColor))
	}
	if colorToHex(dark.accentColor) != "#22d3ee" {
		t.Fatalf("dark accent = %s, want #22d3ee", colorToHex(dark.accentColor))
	}

	// 验证自研 newHuhTheme 无荧光粉 #F780E2 且按钮配色符合品牌。
	for _, isDark := range []bool{false, true} {
		ht := newHuhTheme(isDark)
		rendered := ht.Focused.FocusedButton.Render("确认") + ht.Focused.BlurredButton.Render("取消")
		if strings.Contains(rendered, "247;128;226") || strings.Contains(strings.ToUpper(rendered), "F780E2") {
			t.Fatalf("newHuhTheme(%v) leaked fuchsia color: %q", isDark, rendered)
		}
		wantBg := "#0e7490"
		wantFg := "#ffffff"
		if isDark {
			wantBg = "#22d3ee"
			wantFg = "#0f172a"
		}
		if got := colorToHex(ht.Focused.FocusedButton.GetBackground()); got != wantBg {
			t.Fatalf("newHuhTheme(%v) focused button bg = %s, want %s", isDark, got, wantBg)
		}
		if got := colorToHex(ht.Focused.FocusedButton.GetForeground()); got != wantFg {
			t.Fatalf("newHuhTheme(%v) focused button fg = %s, want %s", isDark, got, wantFg)
		}
		if !ht.Focused.FocusedButton.GetBold() {
			t.Fatalf("newHuhTheme(%v) focused button should be bold", isDark)
		}
	}

	// 验证 Model 响应 BackgroundColorMsg 并同步已打开表单的主题极性。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		BuildInfo: mBuildInfo("v0.1.0-rc.1"),
		Service:   svc,
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	// 顶栏不应出现 vv0.1.0-rc.1。
	headText := stripDesignANSI(m.renderHeader(80))
	if strings.Contains(headText, "vv0.1.0-rc.1") || !strings.Contains(headText, "v0.1.0-rc.1") {
		t.Fatalf("unexpected header version formatting: %q", headText)
	}

	m.openConfirmDialog("测试确认", "检查动态主题", "确认", "取消", "", false, nil)
	m, _ = updateWithCmd(m, tea.BackgroundColorMsg{Color: color.RGBA{R: 0x10, G: 0x12, B: 0x18, A: 0xff}})
	if !m.hasDarkBg || !m.theme.isDark || m.form == nil || !*m.form.themeDark {
		t.Fatalf("expected BackgroundColorMsg dark to sync model, theme, and active form")
	}

	m, _ = updateWithCmd(m, tea.BackgroundColorMsg{Color: color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}})
	if m.hasDarkBg || m.theme.isDark || *m.form.themeDark {
		t.Fatalf("expected BackgroundColorMsg light to sync model, theme, and active form")
	}
	m.form = nil

	// ctrl+t 非输入态手动切换主题。
	prev := m.hasDarkBg
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.hasDarkBg == prev {
		t.Fatalf("expected ctrl+t to toggle theme polarity")
	}
}

func TestPadVisualRightAndTruncateVisual(t *testing.T) {
	padded := padVisualRight("中文", 10)
	if got := lipgloss.Width(padded); got != 10 {
		t.Fatalf("padVisualRight width = %d, want 10 (%q)", got, padded)
	}
	if unchanged := padVisualRight("已超长中文标签", 6); unchanged != "已超长中文标签" {
		t.Fatalf("padVisualRight should not truncate: %q", unchanged)
	}

	styled := "\x1b[36;1m你好世界测试超长文本\x1b[0m"
	trunc := truncateVisual(styled, 7)
	if !strings.HasSuffix(trunc, "\x1b[0m") {
		t.Fatalf("truncated ANSI string must reset style: %q", trunc)
	}
	if got := lipgloss.Width(trunc); got > 7 {
		t.Fatalf("truncateVisual width = %d > 7 (%q)", got, trunc)
	}
	if !strings.Contains(stripDesignANSI(trunc), "…") {
		t.Fatalf("expected ellipsis in truncated output: %q", trunc)
	}

	// OSC 8 超链接序列不应计入宽度。
	osc := "\x1b]8;;https://example.com\x07你好世界ABCDE\x1b]8;;\x07"
	truncOSC := truncateVisual(osc, 6)
	if got := lipgloss.Width(truncOSC); got > 6 {
		t.Fatalf("truncateVisual OSC width = %d > 6 (%q)", got, truncOSC)
	}

	// 80x24 窄终端底栏单行不溢出。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)
	for _, tab := range []viewTab{viewDashboard, viewProtocols, viewCerts, viewRouting, viewSubscription, viewCore} {
		m.activeTab = tab
		lines := strings.Split(m.renderFooter(80), "\n")
		if len(lines) != 2 {
			t.Fatalf("tab %d footer lines = %d, want 2 (divider + single line)", tab, len(lines))
		}
		if w := lipgloss.Width(lines[1]); w > 80 {
			t.Fatalf("tab %d footer width = %d > 80: %q", tab, w, stripDesignANSI(lines[1]))
		}
	}
}

func TestTriggerKeyBleedThroughDefense(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	val := ""
	input := huh.NewInput().Title("服务器名称").Value(&val)
	af := newActiveForm("初始化", "测试防透传", 100, nil, huh.NewGroup(input))
	m.openFormFromKey(af, "i")

	// 1. IsRepeat == true 的触发键必须丢弃。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i", IsRepeat: true})
	if val != "" {
		t.Fatalf("IsRepeat trigger key bled into input: %q", val)
	}

	// 2. 200ms 首帧窗口内首次非 repeat 触发键突刺必须丢弃。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i", IsRepeat: false})
	if val != "" {
		t.Fatalf("burst trigger key bled into input: %q", val)
	}

	// 3. 随后正常输入（含同名字符 'i' 与其他字符）必须全部放行。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'r', Text: "r"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 's', Text: "s"})
	if val != "iris" {
		t.Fatalf("normal typing after burst drop got %q, want %q", val, "iris")
	}

	// 4. 超过 200ms 后直接输入触发键也应放行。
	val2 := ""
	af2 := newActiveForm("初始化2", "", 100, nil, huh.NewGroup(huh.NewInput().Title("名称").Value(&val2)))
	m.openFormFromKey(af2, "i")
	m.form.openedAt = time.Now().Add(-300 * time.Millisecond)
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	if val2 != "i" {
		t.Fatalf("typing trigger key after 200ms got %q, want %q", val2, "i")
	}
}

func TestActionMenuConfirmDialogAndFormFooterIsolation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	// 动作菜单：无英文 huh 帮助，底栏隔离。
	picked := ""
	m.openActionMenu("快捷操作", "选择一项", "", []actionItem{
		{Label: "重启服务", Desc: "平滑重启", Value: "restart"},
		{Label: "查看日志", Desc: "最近输出", Value: "logs"},
	}, func(v string) tea.Cmd {
		picked = v
		return nil
	})
	view := stripDesignANSI(m.View().Content)
	if strings.Contains(view, "shift+tab back") || strings.Contains(view, "enter next") {
		t.Fatalf("huh English help leaked in action menu:\n%s", view)
	}
	footer := stripDesignANSI(m.renderFooter(100))
	for _, forbidden := range []string{"1-6", "tab 切换", "r 刷新", "? 帮助", "q 退出"} {
		if strings.Contains(footer, forbidden) {
			t.Fatalf("form footer leaked global hint %q: %q", forbidden, footer)
		}
	}
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("enter"))
	m = drainCmds(m, cmd, 8)
	if picked != "restart" {
		t.Fatalf("action menu picked = %q, want restart", picked)
	}

	// 安全确认框：危险操作默认 false，直接回车不触发 onConfirm。
	confirmedHit := false
	m.setNotice(noticeOK, "保留通知")
	m.openConfirmDialog("确认删除规则", "删除后立即生效", "确认删除", "取消", "", false, func() tea.Cmd {
		confirmedHit = true
		return nil
	})
	cView := stripDesignANSI(m.View().Content)
	if !strings.Contains(cView, "确认删除") || !strings.Contains(cView, "取消") {
		t.Fatalf("confirm dialog missing Chinese buttons:\n%s", cView)
	}
	m, cmd = updateWithCmd(m, keyMsg("enter"))
	m = drainCmds(m, cmd, 8)
	if confirmedHit {
		t.Fatalf("defaultYes=false confirm dialog should not execute onConfirm on enter")
	}

	// Esc 取消表单不抹掉原有通知。
	m.openConfirmDialog("二次测试", "", "确认", "取消", "", false, nil)
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.form != nil || m.notice.text != "保留通知" {
		t.Fatalf("expected esc to close form without wiping notice, form=%v notice=%q", m.form, m.notice.text)
	}
}

func TestGlobalF1HelpZeroStateLoss(t *testing.T) {
	registerHelpSpec(helpSpec{
		ID:       "test_custom_form",
		TabLabel: "向导",
		Title:    "测试表单帮助",
		Summary:  "这是一个专属上下文帮助说明。",
		Items:    []helpItem{{Key: "Enter", Desc: "继续下一步"}},
	})

	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	draft := ""
	af := newActiveFormWithOptions(activeFormOptions{
		title:  "配置向导",
		helpID: "test_custom_form",
		width:  100,
	}, huh.NewGroup(huh.NewInput().Title("名称").Value(&draft)))
	m.openFormFromKey(af, "e")

	// 输入草稿含 '?' 也应进入文本框。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'h', Text: "h"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'i', Text: "i"})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if draft != "hi?" {
		t.Fatalf("expected draft %q, got %q", "hi?", draft)
	}

	// 表单打开中途按 F1：不丢弃表单，显示专属帮助且不含内部代码路径。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyF1})
	if !m.showHelp || m.form == nil {
		t.Fatalf("F1 must open help without clearing active form")
	}
	helpText := stripDesignANSI(m.View().Content)
	if !strings.Contains(helpText, "测试表单帮助") {
		t.Fatalf("expected custom form help title, got:\n%s", helpText)
	}
	if strings.Contains(helpText, "internal/service.Service") {
		t.Fatalf("help overlay must not expose internal code paths:\n%s", helpText)
	}

	// ←/→ 翻页查看其他页帮助，且表单内 '?' 不关闭帮助。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.helpID == "test_custom_form" {
		t.Fatalf("expected right arrow to switch help page")
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.showHelp {
		t.Fatalf("pressing ? inside form help overlay must not dismiss help")
	}

	// Esc 关闭帮助后表单及草稿 100% 保留。
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp || m.form == nil || draft != "hi?" {
		t.Fatalf("help close corrupted form state: showHelp=%v form=%v draft=%q", m.showHelp, m.form != nil, draft)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: '!', Text: "!"})
	if draft != "hi?!" {
		t.Fatalf("expected continued typing after help close, got %q", draft)
	}
}

func TestBusySpinnerOnDemandWriteLockAndInitHook(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)

	// 1. 未初始化态隐藏 2-6 Tab 并锁定导航。
	tabBar := stripDesignANSI(m.renderTabBar(100))
	if strings.Contains(tabBar, "2 协议") || strings.Contains(tabBar, "6 内核") {
		t.Fatalf("uninitialized tab bar should hide tabs 2-6: %q", tabBar)
	}
	m, _ = updateWithCmd(m, keyMsg("2"))
	if m.activeTab != viewDashboard {
		t.Fatalf("uninitialized model should not switch to tab 2")
	}

	// 2. 空闲时 Spinner 停转。
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, spinner.TickMsg{})
	if cmd != nil {
		t.Fatalf("expected nil cmd on spinner.TickMsg when idle")
	}

	// 3. busy 状态下驱动 Spinner、渲染居中进度卡片并拦截并发写操作。
	m.beginBusy("正在执行一键初始化…", []string{"检测环境", "安装内核", "生成配置"})
	m, cmd = updateWithCmd(m, spinner.TickMsg{})
	if cmd == nil {
		t.Fatalf("expected non-nil spinner tick cmd while busy")
	}
	busyView := stripDesignANSI(m.View().Content)
	if !strings.Contains(busyView, "正在执行一键初始化…") || !strings.Contains(busyView, "请勿关闭终端") {
		t.Fatalf("busy overlay missing progress content:\n%s", busyView)
	}

	m, cmd = updateWithCmd(m, keyMsg("i"))
	if cmd == nil || m.form != nil || !strings.Contains(m.notice.text, "正在进行中") {
		t.Fatalf("expected busy lock to block mutating key 'i', form=%v notice=%q", m.form, m.notice.text)
	}
	// F1 帮助在 busy 状态下仍可用。
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyF1})
	if !m.showHelp {
		t.Fatalf("F1 help should remain available while busy")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))

	// 4. initSuccessMsg 展示闭环卡片并在 Enter 后返回仪表盘。
	m, _ = updateWithCmd(m, initSuccessMsg{
		Result: &service.InitResult{EnabledProtocols: []string{"vless_reality", "hysteria2", "anytls"}},
		SubURL: "https://example.com/sub/token123",
	})
	if m.initSuccess == nil || m.uninitialized {
		t.Fatalf("expected initSuccess populated and uninitialized cleared")
	}
	successView := stripDesignANSI(m.View().Content)
	if !strings.Contains(successView, "部署成功") || !strings.Contains(successView, "https://example.com/sub/token123") {
		t.Fatalf("init success card missing expected text:\n%s", successView)
	}
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if m.initSuccess != nil || m.activeTab != viewDashboard {
		t.Fatalf("expected Enter to dismiss initSuccess card and return to dashboard")
	}
}

func drainCmds(m Model, cmd tea.Cmd, maxSteps int) Model {
	queue := []tea.Cmd{}
	if cmd != nil {
		queue = append(queue, cmd)
	}
	for steps := 0; len(queue) > 0 && steps < maxSteps; steps++ {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		if msg == nil {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		var next tea.Cmd
		m, next = updateWithCmd(m, msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
	return m
}

func mBuildInfo(ver string) app.BuildInfo {
	return app.BuildInfo{Version: ver}
}

func colorToHex(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return "#" + strings.ToLower(
		hexByte(uint8(r>>8))+hexByte(uint8(g>>8))+hexByte(uint8(b>>8)),
	)
}

func hexByte(b uint8) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[b>>4], digits[b&0x0f]})
}
