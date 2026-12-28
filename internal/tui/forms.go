package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

const triggerBurstWindow = 200 * time.Millisecond

type formKind int

const (
	formKindStandard formKind = iota
	formKindActionMenu
	formKindConfirm
)

// actionItem 描述动作菜单中的一项中文操作。
type actionItem struct {
	Label  string
	Desc   string
	Value  string
	Group  string
	Danger bool
}

type activeFormOptions struct {
	title    string
	context  string
	hint     string
	helpID   string
	kind     formKind
	width    int
	isDark   bool
	onSubmit func(*Model) tea.Cmd
}

type activeForm struct {
	title    string
	context  string
	hint     string
	helpID   string
	kind     formKind
	form     *huh.Form
	onSubmit func(*Model) tea.Cmd

	// 自研轻量可点击动作菜单状态（formKindActionMenu）。
	menuItems      []actionItem
	menuDesc       string
	menuCursor     int
	menuOffset     int
	menuMaxVisible int
	menuSelect     func(*Model, string) tea.Cmd

	// 自研轻量可点击安全确认框状态（formKindConfirm）。
	confirmDesc   string
	confirmYes    string
	confirmNo     string
	confirmValue  bool
	confirmAction func(*Model) tea.Cmd

	// 共享极性指针供 huh.ThemeFunc 动态读取，规避 Confirm.WithTheme 仅首次生效限制。
	themeDark *bool

	// 共享表单鼠标热区状态，通过 formMouseTheme 注入全部分组与字段。
	mouse *formMouseState

	// 标准长表单滚动视口与焦点自动跟随状态（formKindStandard）。
	scrollOffset  int
	followFocus   bool
	lastFocusKey  formFieldKey
	hasLastFocus  bool
	lastSelectRow int
	lastAvailH    int
	lastFormTotal int
	lastFormVis   int

	triggerKey    string
	openedAt      time.Time
	sawNonTrigger bool
	burstDropped  bool
}

func newActiveForm(title, hint string, width int, onSubmit func(*Model) tea.Cmd, groups ...*huh.Group) *activeForm {
	return newActiveFormWithOptions(activeFormOptions{
		title:    title,
		hint:     hint,
		helpID:   helpFormDefault,
		kind:     formKindStandard,
		width:    width,
		isDark:   detectDefaultDarkBg(),
		onSubmit: onSubmit,
	}, groups...)
}

func formWidthForWindow(width int) int {
	return min(max(width-12, 46), 90)
}

func newActiveFormWithOptions(opts activeFormOptions, groups ...*huh.Group) *activeForm {
	fw := formWidthForWindow(opts.width)
	themeDark := new(bool)
	*themeDark = opts.isDark
	mouse := newFormMouseState()

	f := huh.NewForm(groups...).
		WithWidth(fw).
		WithShowHelp(false).
		WithShowErrors(true).
		WithTheme(formMouseTheme{
			inner: huh.ThemeFunc(func(bool) *huh.Styles {
				return newHuhTheme(*themeDark)
			}),
			mouse: mouse,
		})

	helpID := opts.helpID
	if helpID == "" {
		switch opts.kind {
		case formKindActionMenu:
			helpID = helpActionMenu
		case formKindConfirm:
			helpID = helpConfirmDialog
		default:
			helpID = helpFormDefault
		}
	}

	return &activeForm{
		title:       opts.title,
		context:     strings.TrimSpace(opts.context),
		hint:        opts.hint,
		helpID:      helpID,
		kind:        opts.kind,
		form:        f,
		onSubmit:    opts.onSubmit,
		themeDark:   themeDark,
		mouse:       mouse,
		followFocus: true,
	}
}

func (a *activeForm) setWidth(width int) {
	if a == nil || a.form == nil {
		return
	}
	a.form.WithWidth(formWidthForWindow(width))
}

func (a *activeForm) setDarkBg(isDark bool) {
	if a == nil {
		return
	}
	if a.themeDark == nil {
		a.themeDark = new(bool)
	}
	*a.themeDark = isDark
}

func (a *activeForm) init() tea.Cmd {
	if a == nil || a.form == nil {
		return nil
	}
	return a.form.Init()
}

func (m *Model) openForm(af *activeForm) tea.Cmd {
	return m.openFormFromKey(af, m.lastKey)
}

func (m *Model) openFormFromKey(af *activeForm, triggerKey string) tea.Cmd {
	if af == nil {
		return nil
	}
	af.setDarkBg(m.hasDarkBg)
	af.setWidth(m.width)
	af.setAvailHeight(m.availBodyHeight())
	af.resetScroll()
	if af.mouse != nil {
		af.mouse.setZones(m.zones)
	}
	if af.form != nil {
		af.form.UpdateFieldPositions()
	}
	af.triggerKey = triggerKey
	af.openedAt = time.Now()
	af.sawNonTrigger = false
	af.burstDropped = false
	m.form = af
	cmd := af.init()
	af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
	return cmd
}

// openActionMenu 打开统一中文动作菜单（自研可点击列表，支持鼠标单击/滚轮、1-9 快选与 Esc 取消）。
func (m *Model) openActionMenu(title, desc, helpID string, items []actionItem, onSelect func(*Model, string) tea.Cmd) tea.Cmd {
	return m.openActionMenuWithContext(title, "", desc, helpID, items, onSelect)
}

// openActionMenuWithContext 打开顶部带现状摘要条的动作菜单。
func (m *Model) openActionMenuWithContext(title, contextText, desc, helpID string, items []actionItem, onSelect func(*Model, string) tea.Cmd) tea.Cmd {
	if len(items) == 0 {
		m.setNotice(noticeWarn, "当前没有可执行的操作")
		return nil
	}
	if helpID == "" {
		helpID = helpActionMenu
	}
	themeDark := new(bool)
	*themeDark = m.hasDarkBg
	copied := append([]actionItem(nil), items...)
	af := &activeForm{
		title:          title,
		context:        strings.TrimSpace(contextText),
		helpID:         helpID,
		kind:           formKindActionMenu,
		menuItems:      copied,
		menuDesc:       strings.TrimSpace(desc),
		menuMaxVisible: menuMaxVisibleForHeight(m.height),
		menuSelect:     onSelect,
		themeDark:      themeDark,
	}
	return m.openForm(af)
}

// newConfirmField 统一构造左对齐确认字段，规避 huh.NewConfirm 默认按单字段标题宽度居中导致的阶梯错位。
func newConfirmField(title, affirmative, negative string, value *bool) *huh.Confirm {
	if strings.TrimSpace(affirmative) == "" {
		affirmative = "确认"
	}
	if strings.TrimSpace(negative) == "" {
		negative = "取消"
	}
	return huh.NewConfirm().
		Title(title).
		Affirmative(affirmative).
		Negative(negative).
		Value(value).
		WithButtonAlignment(lipgloss.Left)
}

// openConfirmDialog 打开统一中文安全确认框（自研可点击左对齐双按钮），危险操作请传 defaultYes=false。
func (m *Model) openConfirmDialog(title, desc, affirmativeLabel, negativeLabel, helpID string, defaultYes bool, onConfirm func(*Model) tea.Cmd) tea.Cmd {
	return m.openConfirmDialogWithContext(title, "", desc, affirmativeLabel, negativeLabel, helpID, defaultYes, onConfirm)
}

// openConfirmDialogWithContext 打开顶部带现状摘要条的安全确认框，危险操作请传 defaultYes=false。
func (m *Model) openConfirmDialogWithContext(title, contextText, desc, affirmativeLabel, negativeLabel, helpID string, defaultYes bool, onConfirm func(*Model) tea.Cmd) tea.Cmd {
	if helpID == "" {
		helpID = helpConfirmDialog
	}
	if strings.TrimSpace(affirmativeLabel) == "" {
		affirmativeLabel = "确认"
	}
	if strings.TrimSpace(negativeLabel) == "" {
		negativeLabel = "取消"
	}
	themeDark := new(bool)
	*themeDark = m.hasDarkBg
	af := &activeForm{
		title:         title,
		context:       strings.TrimSpace(contextText),
		helpID:        helpID,
		kind:          formKindConfirm,
		confirmDesc:   desc,
		confirmYes:    affirmativeLabel,
		confirmNo:     negativeLabel,
		confirmValue:  defaultYes,
		confirmAction: onConfirm,
		themeDark:     themeDark,
	}
	return m.openForm(af)
}

func (m *Model) shouldDropTriggerBleed(kp tea.KeyPressMsg) bool {
	af := m.form
	if af == nil || af.triggerKey == "" {
		return false
	}
	keyStr := kp.String()
	// 直接丢弃与触发键相同的自动连发事件（Kitty/macOS/Windows 终端）。
	if kp.Key().IsRepeat && keyStr == af.triggerKey {
		return true
	}
	// 在无 IsRepeat 的 SSH 终端下，200ms 首帧窗口内仅丢弃一次同触发键可打印文本突刺。
	if !af.sawNonTrigger {
		if time.Since(af.openedAt) < triggerBurstWindow && keyStr == af.triggerKey && len(kp.Key().Text) > 0 && !af.burstDropped {
			af.burstDropped = true
			return true
		}
		af.sawNonTrigger = true
	}
	return false
}

func (m *Model) updateForm(msg tea.Msg) tea.Cmd {
	if m.form == nil {
		return nil
	}
	if kp, ok := msg.(tea.KeyPressMsg); ok {
		if m.shouldDropTriggerBleed(kp) {
			return nil
		}
		switch m.form.kind {
		case formKindActionMenu:
			return m.updateActionMenuKey(kp)
		case formKindConfirm:
			return m.updateConfirmKey(kp)
		default:
			if kp.String() == "esc" {
				m.form = nil
				return nil
			}
		}
	}
	if m.form.form == nil {
		return nil
	}
	if _, isKey := msg.(tea.KeyPressMsg); isKey {
		m.form.followFocus = true
	}
	updated, cmd := m.form.form.Update(msg)
	if f, ok := updated.(*huh.Form); ok {
		m.form.form = f
	}
	switch m.form.form.State {
	case huh.StateCompleted:
		submit := m.form.onSubmit
		m.form = nil
		if submit != nil {
			return submit(m)
		}
		return cmd
	case huh.StateAborted:
		m.form = nil
		return cmd
	default:
		m.form.form.UpdateFieldPositions()
		m.form.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
		return cmd
	}
}

func (m Model) formFooterHint() string {
	if m.form == nil {
		return ""
	}
	switch m.form.kind {
	case formKindActionMenu:
		return m.theme.hint("↑/↓/滚轮", "移动") + " · " +
			m.theme.hint("1-9/点击", "直达")
	case formKindConfirm:
		return m.theme.hint("←/→/点击", "切换") + " · " +
			m.theme.hint("y/n", "快捷确认") + " · " +
			m.theme.hint("Enter", "提交")
	}

	if m.form.form != nil {
		switch unwrapField(m.form.form.GetFocusedField()).(type) {
		case *huh.Confirm:
			return m.theme.hint("←/→/点击", "切换选项") + " · " +
				m.theme.hint("Tab/Shift+Tab", "切字段") + " · " +
				m.theme.hint("Enter", "确认")
		case *huh.Input, *huh.Text:
			return m.theme.hint("Tab/Shift+Tab", "切字段") + " · " +
				m.theme.hint("点击", "聚焦") + " · " +
				m.theme.hint("Enter", "确认")
		}
	}
	return m.theme.hint("↑/↓/点击", "选择") + " · " +
		m.theme.hint("Tab/Shift+Tab", "切字段") + " · " +
		m.theme.hint("Enter", "确认")
}

func validateNonEmpty(label string) func(string) error {
	return func(s string) error {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("%s不能为空", label)
		}
		return nil
	}
}

func validateOptionalPort(s string) error {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	p, err := strconv.Atoi(trimmed)
	if err != nil || p < 1 || p > 65535 {
		return errors.New("端口必须为 1..65535 的整数")
	}
	return nil
}

func validateRequiredPort(s string) error {
	trimmed := strings.TrimSpace(s)
	p, err := strconv.Atoi(trimmed)
	if err != nil || p < 1 || p > 65535 {
		return errors.New("端口必须为 1..65535 的整数")
	}
	return nil
}

func validateOptionalInt(label string, minVal int) func(string) error {
	return func(s string) error {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return nil
		}
		v, err := strconv.Atoi(trimmed)
		if err != nil || v < minVal {
			return fmt.Errorf("%s必须为 >= %d 的整数", label, minVal)
		}
		return nil
	}
}

func validateInterval(s string) error {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	if trimmed == "" {
		return errors.New("周期不能为空（例如 12h / 24h / 7d）")
	}
	if strings.HasSuffix(trimmed, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(trimmed, "d"))
		if err != nil || n <= 0 {
			return errors.New("无效天数周期，例如 1d / 7d")
		}
		return nil
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d <= 0 {
		return errors.New("无效时长，例如 6h / 12h / 24h")
	}
	return nil
}

func validateJSONObject(s string) error {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	if err := dec.Decode(&obj); err != nil {
		return fmt.Errorf("JSON 对象解析失败: %w", err)
	}
	if obj == nil {
		return errors.New("JSON 覆写必须为对象（{}），不能为 null")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("JSON 覆写不能包含多余的尾随内容")
	}
	return nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseReservedTriple(raw string) ([3]int, error) {
	var out [3]int
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out, nil
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) != 3 {
		return out, errors.New("reserved 必须为 3 个逗号分隔整数（如 0,0,0）")
	}
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 || v > 255 {
			return out, errors.New("reserved 元素必须为 0..255 的整数")
		}
		out[i] = v
	}
	return out, nil
}
