package tui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
)

// TestNoRawHuhGroupCalls 与 TestNoRawHuhConfirmCalls 并列，确保未来所有表单均通过
// newFormGroup 自动获得原生鼠标点击支持。
func TestNoRawHuhGroupCalls(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			allowHere := name == "form_mouse.go" && fn.Name != nil && fn.Name.Name == "newFormGroup"
			if allowHere {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if ok && ident.Name == "huh" && sel.Sel.Name == "NewGroup" {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: raw huh.NewGroup() call forbidden; use newFormGroup()", pos.Filename, pos.Line)
				}
				return true
			})
		}
	}
}

func TestConfirmButtonsLeftAlignedWithMouseZones(t *testing.T) {
	type confirmSpec struct {
		title string
		aff   string
		neg   string
		val   bool
	}
	for _, width := range []int{80, 120} {
		for _, isDark := range []bool{false, true} {
			specs := []confirmSpec{
				{title: "短标题", aff: "安装", neg: "跳过", val: true},
				{title: "开启手机/电脑订阅链接服务", aff: "开启", neg: "不开启", val: true},
				{title: "是否调整高级选项？（伪装域名 / 订阅端口 / IPv6 兼容）", aff: "展开高级", neg: "直接开始", val: false},
			}
			fields := make([]huh.Field, 0, len(specs))
			for i := range specs {
				fields = append(fields, newConfirmField(specs[i].title, specs[i].aff, specs[i].neg, &specs[i].val))
			}
			m := NewModel(Options{StatePath: "/tmp/nonexistent-state.json"})
			m.width = width
			m.height = 36
			m.applyTheme(isDark)
			af := newActiveFormWithOptions(activeFormOptions{
				title:  "对齐测试",
				width:  width,
				isDark: isDark,
			}, newFormGroup(fields...))
			m.openForm(af)

			rawView := m.View().Content
			assertNoHitMarkerResidue(t, "confirmView", rawView)
			rendered := stripDesignANSI(rawView)
			lines := strings.Split(rendered, "\n")

			var btnCols []int
			for i, sp := range specs {
				titleCol := -1
				btnCol := -1
				for _, line := range lines {
					if titleCol < 0 {
						if c := leadingVisualColumn(line, sp.title); c >= 0 {
							titleCol = c
						}
					}
					if btnCol < 0 && strings.Contains(line, sp.aff) && strings.Contains(line, sp.neg) {
						btnCol = leadingVisualColumn(line, sp.aff)
					}
				}
				if titleCol < 0 || btnCol < 0 {
					t.Fatalf("width=%d dark=%v field=%d: missing title/buttons in:\n%s", width, isDark, i, rendered)
				}
				if btnCol != titleCol+2 {
					t.Errorf("width=%d dark=%v field=%d: titleCol=%d btnTextCol=%d (want %d)", width, isDark, i, titleCol, btnCol, titleCol+2)
				}
				btnCols = append(btnCols, btnCol)

				yesRect, okYes := m.zones.rectFor("form:confirm:0:" + strconv.Itoa(i) + ":yes")
				noRect, okNo := m.zones.rectFor("form:confirm:0:" + strconv.Itoa(i) + ":no")
				if !okYes || !okNo {
					t.Fatalf("width=%d dark=%v field=%d: missing confirm button zones (yes=%v no=%v)", width, isDark, i, okYes, okNo)
				}
				if noRect.minX <= yesRect.maxX {
					t.Errorf("confirm button zones overlap: yes=%+v no=%+v", yesRect, noRect)
				}
				// Verify MarginRight(2) gap between capsules is NOT swallowed.
				if noRect.minX-yesRect.maxX < 2 {
					t.Errorf("expected visual gap between yes/no capsules: yes=%+v no=%+v", yesRect, noRect)
				}
			}
			for i := 1; i < len(btnCols); i++ {
				if btnCols[i] != btnCols[0] {
					t.Errorf("width=%d dark=%v: button columns misaligned: %v", width, isDark, btnCols)
				}
			}
		}
	}
}

func TestInitFormFullMouseInteraction(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m.width = 120
	m.height = 42
	m.loaded = true
	m.uninitialized = true

	var cmd tea.Cmd
	m, cmd = clickZoneCenter(t, m, "welcome:custom")
	_ = cmd
	if m.form == nil || m.form.kind != formKindStandard {
		t.Fatalf("expected standard init form open, got %+v", m.form)
	}

	// 初始状态下 showAdvanced=false，非末步应显示「确认提交 Enter」，无「← 上一步」。
	view := m.View().Content
	assertNoHitMarkerResidue(t, "initFormStep1", view)
	if !strings.Contains(view, "确认提交 Enter") {
		t.Fatalf("expected primary submit button '确认提交 Enter' when advanced hidden:\n%s", stripDesignANSI(view))
	}
	if _, hasPrev := m.zones.rectFor("modal:prev"); hasPrev {
		t.Fatal("step 1 should not render modal:prev button")
	}

	// 点击第 2 个 Confirm 字段的 [ 跳过 ]（form:confirm:0:1:no），应切换为 false 且不误提交。
	m, _ = clickZoneCenter(t, m, "form:confirm:0:1:no")
	if m.form == nil {
		t.Fatal("clicking confirm :no unexpectedly closed/submitted the form")
	}
	if val, ok := unwrapField(m.form.form.GetFocusedField()).GetValue().(bool); !ok || val {
		t.Fatalf("expected autoInstallCore flipped to false, got %#v", unwrapField(m.form.form.GetFocusedField()).GetValue())
	}

	// 再次点击已选中的 [ 跳过 ]，不应推进或误提交表单。
	m, _ = clickZoneCenter(t, m, "form:confirm:0:1:no")
	if m.form == nil {
		t.Fatal("clicking already-selected confirm :no unexpectedly closed/submitted the form")
	}
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 0 || pos.Field != 1 {
		t.Fatalf("clicking already-selected confirm :no should stay on (0,1), got %+v", pos)
	}

	// 点击第 4 个 Confirm 字段的 [ 展开高级 ]（form:confirm:0:3:yes），应翻为 true 且按钮切为「下一步 Enter」。
	m, _ = clickZoneCenter(t, m, "form:confirm:0:3:yes")
	if m.form == nil {
		t.Fatal("clicking confirm :yes unexpectedly closed/submitted the form")
	}
	if val, ok := unwrapField(m.form.form.GetFocusedField()).GetValue().(bool); !ok || !val {
		t.Fatalf("expected showAdvanced flipped to true, got %#v", unwrapField(m.form.form.GetFocusedField()).GetValue())
	}
	view = m.View().Content
	if !strings.Contains(view, "下一步 Enter") {
		t.Fatalf("expected primary button to update to '下一步 Enter' after expanding advanced:\n%s", stripDesignANSI(view))
	}

	// 点击第 1 个文本输入框（form:field:0:0），焦点应切回输入框并可输入服务器名称。
	m, _ = clickZoneCenter(t, m, "form:field:0:0")
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 0 || pos.Field != 0 {
		t.Fatalf("expected focus on input (0,0), got %+v", pos)
	}
	if _, ok := unwrapField(m.form.form.GetFocusedField()).(*huh.Input); !ok {
		t.Fatalf("expected focused field to be *huh.Input, got %T", unwrapField(m.form.form.GetFocusedField()))
	}
	for _, r := range "hk-node" {
		m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got, _ := unwrapField(m.form.form.GetFocusedField()).GetValue().(string); got != "hk-node" {
		t.Fatalf("expected typed hostname 'hk-node', got %q", got)
	}

	// 点击 [ 下一步 Enter ]（modal:submit），应平滑进入第 2 步且出现 [ ← 上一步 ]。
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if m.form == nil {
		t.Fatal("clicking modal:submit on step 1 with advanced enabled should move to step 2, not close form")
	}
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 1 {
		t.Fatalf("expected to advance to group 1, got %+v", pos)
	}
	view = m.View().Content
	if !strings.Contains(view, "← 上一步") {
		t.Fatalf("expected '← 上一步' button on step 2:\n%s", stripDesignANSI(view))
	}

	// 点击 [ ← 上一步 ]（modal:prev），应安全回到第 1 步且保留已填服务器名称。
	m, _ = clickZoneCenter(t, m, "modal:prev")
	if m.form == nil {
		t.Fatal("clicking modal:prev unexpectedly closed form")
	}
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 0 {
		t.Fatalf("expected to return to group 0, got %+v", pos)
	}
	m, _ = clickZoneCenter(t, m, "form:field:0:0")
	if got, _ := unwrapField(m.form.form.GetFocusedField()).GetValue().(string); got != "hk-node" {
		t.Fatalf("expected hostname draft 'hk-node' preserved after PrevGroup, got %q", got)
	}

	// 点击 [ 帮助 F1 ]（modal:help），应打开表单专属帮助且草稿零丢失。
	m, _ = clickZoneCenter(t, m, "modal:help")
	if !m.showHelp || m.helpID != helpFormInit {
		t.Fatalf("expected form init help overlay open, got showHelp=%v helpID=%q", m.showHelp, m.helpID)
	}
	// 点击帮助浮层顶部页签胶囊切换帮助页，再关闭帮助。
	m, _ = clickZoneCenter(t, m, "help:tab:1")
	if m.helpID == helpFormInit {
		t.Fatal("clicking help:tab:1 should switch help page")
	}
	m, _ = clickZoneCenter(t, m, "help:close")
	if m.showHelp || m.form == nil {
		t.Fatalf("closing help should return cleanly to init form: showHelp=%v form=%v", m.showHelp, m.form != nil)
	}

	// 点击 [ 取消 Esc ]（modal:cancel），应安全关闭表单。
	m, _ = clickZoneCenter(t, m, "modal:cancel")
	if m.form != nil {
		t.Fatal("clicking modal:cancel should close the form")
	}
}

func TestFormSelectMouseClickAndValidationSubmit(t *testing.T) {
	// 1. 验证真实协议编辑表单中 Select 逐行点击选中（不误提交）与非法端口提交拦截。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m.width = 120
	m.height = 42
	m.loaded = true
	m.activeTab = viewProtocols
	m.protocols = []service.ProtocolSummary{
		{Name: "vless_reality", DisplayName: "VLESS-Reality", Port: 443, Enabled: true, Ready: true},
		{Name: "vmess_ws", DisplayName: "VMess-WS", Port: 10080, Enabled: false, Ready: true},
	}
	m.protoCursor = 1
	m.openProtoEditForm(m.protocols[1])

	// 输入非法端口 99999，然后直接点击 [ 确认提交 Enter ]，必须拦截并显示校验错误而非关闭表单。
	m, _ = clickZoneCenter(t, m, "form:field:0:0")
	for range 6 {
		m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	for _, r := range "99999" {
		m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if m.form == nil {
		t.Fatal("expected invalid port submission to be blocked and keep form open")
	}
	errView := stripDesignANSI(m.View().Content)
	if !strings.Contains(errView, "1..65535") {
		t.Fatalf("expected port validation error visible after clicking modal:submit:\n%s", errView)
	}

	// 2. 验证含 *huh.Select[string] 的真实表单（如规则集源表单 / 分流预设表单）直接点击非首项。
	var chosen string
	submitted := false
	choice := "preset_a"
	portVal := "443"
	af := newActiveFormWithOptions(activeFormOptions{
		title:  "Select 与提交校验测试",
		width:  100,
		isDark: true,
		onSubmit: func() tea.Cmd {
			submitted = true
			chosen = choice
			return nil
		},
	}, newFormGroup(
		huh.NewSelect[string]().Title("选择预设").Options(
			huh.NewOption("极简模式", "preset_a"),
			huh.NewOption("均衡推荐", "preset_b"),
			huh.NewOption("精细全分组", "preset_c"),
		).Value(&choice),
		huh.NewInput().Title("监听端口").Value(&portVal).Validate(validateRequiredPort),
	))
	m.openForm(af)

	// 直接点击第 3 个选项（rowIdx=2），应立即选中 preset_c 且不误提交。
	m, _ = clickZoneCenter(t, m, "form:select:0:0:2")
	if m.form == nil || submitted {
		t.Fatalf("clicking select option should not submit form (form=%v submitted=%v)", m.form != nil, submitted)
	}
	if choice != "preset_c" {
		t.Fatalf("expected choice=preset_c after clicking row 2, got %q", choice)
	}

	// 再点回第 2 个选项（rowIdx=1），应精确切换为 preset_b 且不误提交。
	m, _ = clickZoneCenter(t, m, "form:select:0:0:1")
	if m.form == nil || submitted {
		t.Fatalf("clicking select row 1 should not submit form (form=%v submitted=%v)", m.form != nil, submitted)
	}
	if choice != "preset_b" {
		t.Fatalf("expected choice=preset_b after clicking row 1, got %q", choice)
	}

	// 点击 [ 确认提交 Enter ]，合法参数应成功提交并保存选中值。
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if m.form != nil || !submitted || chosen != "preset_b" {
		t.Fatalf("expected clean submit with chosen=preset_b, got form=%v submitted=%v chosen=%q", m.form != nil, submitted, chosen)
	}

	// 3. 验证未聚焦的真实业务表单 Select[string]（openCertProviderAddForm 第 2 项签发类型）直接点击切换，不误提交。
	m.activeTab = viewCerts
	m.openCertProviderAddForm()
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 0 || pos.Field != 0 {
		t.Fatalf("expected cert provider form starting on field 0, got %+v", pos)
	}
	m, _ = clickZoneCenter(t, m, "form:select:0:1:1")
	if m.form == nil {
		t.Fatal("clicking unfocused Select option unexpectedly closed cert provider form")
	}
	if pos, _ := focusedFormPosition(m.form.form); pos.Group != 0 || pos.Field != 1 {
		t.Fatalf("expected focus moved to cert provider Select (0,1), got %+v", pos)
	}
	if got, _ := unwrapField(m.form.form.GetFocusedField()).GetValue().(string); got != "cloudflare_origin_ca" {
		t.Fatalf("expected clicked Select value cloudflare_origin_ca, got %q", got)
	}
}

func TestWelcomeHelpCapsuleClickable(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m.width = 120
	m.height = 36
	m.loaded = true
	m.uninitialized = true

	view := stripDesignANSI(m.View().Content)
	if strings.Contains(view, "按 d 可先执行只读网络体检") {
		t.Fatalf("welcome screen should replace redundant bare-text hint with clickable capsules:\n%s", view)
	}
	m, _ = clickZoneCenter(t, m, "welcome:help")
	if !m.showHelp || m.helpID != helpWelcome {
		t.Fatalf("expected welcome help overlay open after clicking welcome:help, got showHelp=%v helpID=%q", m.showHelp, m.helpID)
	}
}
