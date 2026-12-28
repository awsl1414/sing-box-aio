package tui

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

type formFieldKey struct {
	group int
	field int
}

// formMouseState 在单个 activeForm 的全部分组与字段间共享渲染热区注册表与下拉框当前高亮行。
// 全部方法均为 nil-safe，并通过互斥锁保证 -race 下安全。
type formMouseState struct {
	mu              sync.RWMutex
	zones           *hitRegistry
	selectActiveRow map[formFieldKey]int
	fields          map[formFieldKey]*clickableField
}

func newFormMouseState() *formMouseState {
	return &formMouseState{
		selectActiveRow: make(map[formFieldKey]int),
		fields:          make(map[formFieldKey]*clickableField),
	}
}

func (s *formMouseState) registerField(p huh.FieldPosition, cf *clickableField) {
	if s == nil || cf == nil {
		return
	}
	s.mu.Lock()
	if s.fields == nil {
		s.fields = make(map[formFieldKey]*clickableField)
	}
	s.fields[formFieldKey{group: p.Group, field: p.Field}] = cf
	s.mu.Unlock()
}

func (s *formMouseState) groupFields(group int) []*clickableField {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	var out []*clickableField
	for k, cf := range s.fields {
		if k.group == group && cf != nil {
			out = append(out, cf)
		}
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].pos.Field < out[j].pos.Field
	})
	return out
}

func (s *formMouseState) setZones(z *hitRegistry) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.zones = z
	s.mu.Unlock()
}

func (s *formMouseState) getZones() *hitRegistry {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	z := s.zones
	s.mu.RUnlock()
	return z
}

func (s *formMouseState) setSelectActiveRow(group, field, row int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.selectActiveRow == nil {
		s.selectActiveRow = make(map[formFieldKey]int)
	}
	s.selectActiveRow[formFieldKey{group: group, field: field}] = row
	s.mu.Unlock()
}

func (s *formMouseState) getSelectActiveRow(group, field int) (int, bool) {
	if s == nil {
		return 0, false
	}
	s.mu.RLock()
	row, ok := s.selectActiveRow[formFieldKey{group: group, field: field}]
	s.mu.RUnlock()
	return row, ok
}

// formMouseTheme 利用 huh.Form.WithTheme 同步遍历全部 Group/Field 的契约注入共享 *formMouseState，
// 规避 huh.Group.selector 未导出导致的无法统一挂载问题。
type formMouseTheme struct {
	inner huh.Theme
	mouse *formMouseState
}

func (t formMouseTheme) Theme(isDark bool) *huh.Styles {
	if t.inner == nil {
		return newHuhTheme(isDark)
	}
	return t.inner.Theme(isDark)
}

// clickableField 实现完整 huh.Field 接口，为全站所有表单字段提供零宽私有 CSI 鼠标热区标注。
type clickableField struct {
	inner huh.Field
	mouse *formMouseState
	pos   huh.FieldPosition
}

// newFormGroup 统一构造可点击表单分组，将每个传入字段包装为 *clickableField。
func newFormGroup(fields ...huh.Field) *huh.Group {
	wrapped := make([]huh.Field, len(fields))
	for i, f := range fields {
		if f == nil {
			continue
		}
		if _, ok := f.(*clickableField); ok {
			wrapped[i] = f
			continue
		}
		wrapped[i] = &clickableField{inner: f}
	}
	return huh.NewGroup(wrapped...)
}

func unwrapField(f huh.Field) huh.Field {
	for {
		cf, ok := f.(*clickableField)
		if !ok || cf == nil {
			return f
		}
		f = cf.inner
	}
}

func focusedFormPosition(f *huh.Form) (huh.FieldPosition, bool) {
	if f == nil {
		return huh.FieldPosition{}, false
	}
	cf, ok := f.GetFocusedField().(*clickableField)
	if !ok || cf == nil {
		return huh.FieldPosition{}, false
	}
	return cf.pos, true
}

func (cf *clickableField) Init() tea.Cmd {
	return cf.inner.Init()
}

func (cf *clickableField) Update(msg tea.Msg) (huh.Model, tea.Cmd) {
	updated, cmd := cf.inner.Update(msg)
	if f, ok := updated.(huh.Field); ok {
		cf.inner = f
	}
	// 必须返回装饰器本身，防止 huh.Group.Update 写回 selector 时丢失包装。
	return cf, cmd
}

func (cf *clickableField) View() string {
	rendered := cf.inner.View()
	if rendered == "" {
		return rendered
	}
	if inner, ok := cf.inner.(*huh.Confirm); ok {
		rendered = decorateBlurredConfirmButtons(rendered, inner)
	}
	zones := cf.mouse.getZones()
	if zones == nil {
		return rendered
	}
	switch inner := cf.inner.(type) {
	case *huh.Confirm:
		rendered = cf.markConfirmButtons(zones, rendered, inner)
	case *huh.Select[string]:
		rendered = cf.markSelectOptions(zones, rendered, inner)
	}
	return zones.mark(fmt.Sprintf("form:field:%d:%d", cf.pos.Group, cf.pos.Field), rendered)
}

func (cf *clickableField) Blur() tea.Cmd {
	return cf.inner.Blur()
}

func (cf *clickableField) Focus() tea.Cmd {
	return cf.inner.Focus()
}

func (cf *clickableField) Error() error {
	return cf.inner.Error()
}

func (cf *clickableField) Run() error {
	return cf.inner.Run()
}

func (cf *clickableField) RunAccessible(w io.Writer, r io.Reader) error {
	return cf.inner.RunAccessible(w, r)
}

func (cf *clickableField) Skip() bool {
	return cf.inner.Skip()
}

func (cf *clickableField) Zoom() bool {
	return cf.inner.Zoom()
}

func (cf *clickableField) KeyBinds() []key.Binding {
	return cf.inner.KeyBinds()
}

func (cf *clickableField) WithTheme(t huh.Theme) huh.Field {
	if mt, ok := t.(formMouseTheme); ok {
		cf.mouse = mt.mouse
		t = mt.inner
	}
	cf.inner = cf.inner.WithTheme(t)
	return cf
}

func (cf *clickableField) WithKeyMap(k *huh.KeyMap) huh.Field {
	cf.inner = cf.inner.WithKeyMap(k)
	return cf
}

func (cf *clickableField) WithWidth(w int) huh.Field {
	cf.inner = cf.inner.WithWidth(w)
	return cf
}

func (cf *clickableField) WithHeight(h int) huh.Field {
	cf.inner = cf.inner.WithHeight(h)
	return cf
}

func (cf *clickableField) WithPosition(p huh.FieldPosition) huh.Field {
	cf.pos = p
	cf.mouse.registerField(p, cf)
	cf.inner = cf.inner.WithPosition(p)
	return cf
}

func (cf *clickableField) GetKey() string {
	return cf.inner.GetKey()
}

func (cf *clickableField) GetValue() any {
	return cf.inner.GetValue()
}

// markConfirmButtons 在不改动任何 ANSI 样式与 MarginRight(2) 排版间距的前提下，
// 按视觉列区间为 Confirm 的肯定/否定按钮胶囊分别写入零宽热区标记。
func (cf *clickableField) markConfirmButtons(zones *hitRegistry, rendered string, inner *huh.Confirm) string {
	var aff, neg string
	for _, b := range inner.KeyBinds() {
		h := b.Help()
		if h.Key == "y" {
			aff = h.Desc
		} else if h.Key == "n" && b.Enabled() {
			neg = h.Desc
		}
	}
	if aff == "" {
		return rendered
	}

	lines := strings.Split(rendered, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		plain := stripANSICodes(lines[i])
		affByteIdx := strings.Index(plain, aff)
		if affByteIdx < 0 {
			continue
		}
		var negByteIdx = -1
		if neg != "" {
			afterAff := affByteIdx + len(aff)
			rel := strings.Index(plain[afterAff:], neg)
			if rel < 0 {
				continue
			}
			negByteIdx = afterAff + rel
		}

		affStartCol := lipgloss.Width(plain[:affByteIdx])
		affEndCol := affStartCol + lipgloss.Width(aff)
		frameCol := confirmLeftFrameCols(plain, affStartCol)

		yesMin := max(affStartCol-2, frameCol)
		yesMax := affEndCol + 2
		yesID := fmt.Sprintf("form:confirm:%d:%d:yes", cf.pos.Group, cf.pos.Field)

		line := lines[i]
		if negByteIdx >= 0 {
			negStartCol := lipgloss.Width(plain[:negByteIdx])
			negEndCol := negStartCol + lipgloss.Width(neg)
			if yesMax > negStartCol {
				yesMax = negStartCol
			}
			noMin := max(negStartCol-2, yesMax)
			noMax := min(negEndCol+2, lipgloss.Width(plain))
			noID := fmt.Sprintf("form:confirm:%d:%d:no", cf.pos.Group, cf.pos.Field)
			// 先包右侧按钮再包左侧按钮，避免列区间互相影响。
			line = wrapVisualColsWithZone(zones, noID, line, noMin, noMax)
		}
		lines[i] = wrapVisualColsWithZone(zones, yesID, line, yesMin, yesMax)
		return strings.Join(lines, "\n")
	}
	return rendered
}

// decorateBlurredConfirmButtons 在失焦态确认框（HiddenBorder 无左侧 ┃ 竖线）按钮内部前导空白中
// 写入非纯色选中标识 ● / ○，确保低色深与色觉障碍环境下仍可辨识且标签列宽零偏移。
func decorateBlurredConfirmButtons(rendered string, inner *huh.Confirm) string {
	var aff, neg string
	for _, b := range inner.KeyBinds() {
		h := b.Help()
		if h.Key == "y" {
			aff = h.Desc
		} else if h.Key == "n" && b.Enabled() {
			neg = h.Desc
		}
	}
	if aff == "" {
		return rendered
	}
	yesVal, _ := inner.GetValue().(bool)
	lines := strings.Split(rendered, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		plain := stripANSICodes(lines[i])
		if !strings.HasPrefix(plain, "  ") || strings.HasPrefix(plain, "┃ ") || strings.HasPrefix(plain, "│ ") {
			continue
		}
		affByteIdx := strings.Index(plain, aff)
		if affByteIdx < 0 {
			continue
		}
		negByteIdx := -1
		if neg != "" {
			afterAff := affByteIdx + len(aff)
			rel := strings.Index(plain[afterAff:], neg)
			if rel < 0 {
				continue
			}
			negByteIdx = afterAff + rel
		}
		line := lines[i]
		if negByteIdx >= 2 && plain[negByteIdx-2:negByteIdx] == "  " {
			negStartCol := lipgloss.Width(plain[:negByteIdx])
			negGlyph := "○ "
			if !yesVal {
				negGlyph = "● "
			}
			line = replaceVisualSpacesAt(line, negStartCol-2, negGlyph)
		}
		if affByteIdx >= 2 && plain[affByteIdx-2:affByteIdx] == "  " {
			affStartCol := lipgloss.Width(plain[:affByteIdx])
			yesGlyph := "○ "
			if yesVal {
				yesGlyph = "● "
			}
			line = replaceVisualSpacesAt(line, affStartCol-2, yesGlyph)
		}
		lines[i] = line
		return strings.Join(lines, "\n")
	}
	return rendered
}

// replaceVisualSpacesAt 在保留全部 ANSI 转义序列的前提下，将指定起始视觉列起的连续 ASCII 空格替换为等宽符号串。
func replaceVisualSpacesAt(line string, startCol int, replacement string) string {
	repW := lipgloss.Width(replacement)
	if repW <= 0 || startCol < 0 {
		return line
	}
	var out strings.Builder
	col := 0
	replaced := false
	for i := 0; i < len(line); {
		if line[i] == '\x1b' {
			end := scanANSISequence(line, i)
			if end > i {
				out.WriteString(line[i:end])
				i = end
				continue
			}
		}
		if !replaced && col == startCol && i+repW <= len(line) && strings.Trim(line[i:i+repW], " ") == "" {
			out.WriteString(replacement)
			col += repW
			i += repW
			replaced = true
			continue
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		out.WriteString(line[i : i+size])
		col += lipgloss.Width(line[i : i+size])
		i += size
	}
	return out.String()
}

func confirmLeftFrameCols(plain string, labelStartCol int) int {
	// huh.ThemeBase 的 Base 边框 + PaddingLeft(1) 共占 2 列（如 "│ " 或 "  "）。
	if labelStartCol >= 2 && (strings.HasPrefix(plain, "│ ") || strings.HasPrefix(plain, "┃ ") || strings.HasPrefix(plain, "  ")) {
		return 2
	}
	return 0
}

// markSelectOptions 识别 Select 渲染中的 "▸ " 光标行及其相邻选项行，逐行标注热区并记录当前高亮行。
func (cf *clickableField) markSelectOptions(zones *hitRegistry, rendered string, inner *huh.Select[string]) string {
	if inner.GetFiltering() {
		return rendered
	}
	lines := strings.Split(rendered, "\n")
	plainLines := make([]string, len(lines))
	activeIdx := -1
	prefixCol := 0
	for i, line := range lines {
		plain := stripANSICodes(line)
		plainLines[i] = plain
		if activeIdx < 0 {
			if byteIdx := strings.Index(plain, "▸ "); byteIdx >= 0 {
				activeIdx = i
				prefixCol = lipgloss.Width(plain[:byteIdx])
			}
		}
	}
	if activeIdx < 0 {
		return rendered
	}

	optStart := activeIdx
	for optStart > 0 && isSelectOptionLine(plainLines[optStart-1], prefixCol) {
		optStart--
	}
	optEnd := activeIdx
	for optEnd+1 < len(lines) && isSelectOptionLine(plainLines[optEnd+1], prefixCol) {
		optEnd++
	}

	cf.mouse.setSelectActiveRow(cf.pos.Group, cf.pos.Field, activeIdx-optStart)

	for i := optStart; i <= optEnd; i++ {
		rowIdx := i - optStart
		id := fmt.Sprintf("form:select:%d:%d:%d", cf.pos.Group, cf.pos.Field, rowIdx)
		lines[i] = zones.mark(id, lines[i])
	}
	return strings.Join(lines, "\n")
}

func isSelectOptionLine(plain string, prefixCol int) bool {
	if byteOff, ok := visualColByteOffset(plain, prefixCol); ok {
		rest := plain[byteOff:]
		if strings.HasPrefix(rest, "▸ ") {
			return true
		}
		if strings.HasPrefix(rest, "  ") && len(rest) > 2 {
			r, _ := utf8.DecodeRuneInString(rest[2:])
			return !unicode.IsSpace(r)
		}
	}
	return false
}

func visualColByteOffset(s string, targetCol int) (int, bool) {
	col := 0
	for i := 0; i < len(s); {
		if col == targetCol {
			return i, true
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		w := lipgloss.Width(s[i : i+size])
		if col+w > targetCol {
			return i, false
		}
		col += w
		i += size
	}
	if col == targetCol {
		return len(s), true
	}
	return len(s), false
}

func stripANSICodes(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\x1b' {
			end := scanANSISequence(s, i)
			if end > i {
				i = end
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

func wrapVisualColsWithZone(zones *hitRegistry, id, line string, startCol, endCol int) string {
	if zones == nil || id == "" || endCol <= startCol {
		return line
	}
	num := zones.numberFor(id)
	open := hitMarkerOpenPrefix + strconv.Itoa(num) + hitMarkerSuffix
	closeMark := hitMarkerClosePrefix + strconv.Itoa(num) + hitMarkerSuffix

	var b strings.Builder
	b.Grow(len(line) + len(open) + len(closeMark))
	col := 0
	opened := false
	closed := false

	for i := 0; i < len(line); {
		if line[i] == '\x1b' {
			end := scanANSISequence(line, i)
			if end > i {
				b.WriteString(line[i:end])
				i = end
				continue
			}
		}
		if !opened && col >= startCol {
			b.WriteString(open)
			opened = true
		}
		_, size := utf8.DecodeRuneInString(line[i:])
		chunk := line[i : i+size]
		b.WriteString(chunk)
		col += lipgloss.Width(chunk)
		i += size
		if opened && !closed && col >= endCol {
			b.WriteString(closeMark)
			closed = true
		}
	}
	if opened && !closed {
		b.WriteString(closeMark)
	}
	return b.String()
}

type formZoneKind int

const (
	formZoneField formZoneKind = iota
	formZoneConfirm
	formZoneSelect
)

type parsedFormZone struct {
	kind       formZoneKind
	group      int
	field      int
	confirmYes bool
	selectRow  int
}

func parseFormZone(zone string) (parsedFormZone, bool) {
	switch {
	case strings.HasPrefix(zone, "form:confirm:"):
		parts := strings.Split(strings.TrimPrefix(zone, "form:confirm:"), ":")
		if len(parts) != 3 {
			return parsedFormZone{}, false
		}
		g, err1 := strconv.Atoi(parts[0])
		f, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || g < 0 || f < 0 {
			return parsedFormZone{}, false
		}
		switch parts[2] {
		case "yes":
			return parsedFormZone{kind: formZoneConfirm, group: g, field: f, confirmYes: true}, true
		case "no":
			return parsedFormZone{kind: formZoneConfirm, group: g, field: f, confirmYes: false}, true
		default:
			return parsedFormZone{}, false
		}
	case strings.HasPrefix(zone, "form:select:"):
		parts := strings.Split(strings.TrimPrefix(zone, "form:select:"), ":")
		if len(parts) != 3 {
			return parsedFormZone{}, false
		}
		g, err1 := strconv.Atoi(parts[0])
		f, err2 := strconv.Atoi(parts[1])
		row, err3 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil || err3 != nil || g < 0 || f < 0 || row < 0 {
			return parsedFormZone{}, false
		}
		return parsedFormZone{kind: formZoneSelect, group: g, field: f, selectRow: row}, true
	case strings.HasPrefix(zone, "form:field:"):
		parts := strings.Split(strings.TrimPrefix(zone, "form:field:"), ":")
		if len(parts) != 2 {
			return parsedFormZone{}, false
		}
		g, err1 := strconv.Atoi(parts[0])
		f, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || g < 0 || f < 0 {
			return parsedFormZone{}, false
		}
		return parsedFormZone{kind: formZoneField, group: g, field: f}, true
	default:
		return parsedFormZone{}, false
	}
}

// focusFormField 在当前分组内通过有界 NextField/PrevField 安全切换焦点，严禁越组或死循环。
func focusFormField(f *huh.Form, targetGroup, targetField int) bool {
	if f == nil {
		return false
	}
	for range 64 {
		cur, ok := focusedFormPosition(f)
		if !ok || cur.Group != targetGroup {
			return false
		}
		if cur.Field == targetField {
			return true
		}
		prevField := cur.Field
		if cur.Field < targetField {
			if cur.Field >= cur.LastField {
				return false
			}
			f.NextField()
		} else {
			if cur.Field <= cur.FirstField {
				return false
			}
			f.PrevField()
		}
		after, ok := focusedFormPosition(f)
		if !ok || after.Group != targetGroup || after.Field == prevField {
			return false
		}
	}
	return false
}

func sendFormKey(f *huh.Form, kp tea.KeyPressMsg) tea.Cmd {
	if f == nil {
		return nil
	}
	_, cmd := f.Update(kp)
	return cmd
}

func (m *Model) handleStandardFormZoneClick(zone string) (tea.Cmd, bool) {
	af := m.form
	if af == nil || af.form == nil {
		return nil, false
	}
	z, ok := parseFormZone(zone)
	if !ok {
		return nil, false
	}
	if !focusFormField(af.form, z.group, z.field) {
		return nil, true
	}

	switch z.kind {
	case formZoneField:
		return nil, true
	case formZoneConfirm:
		inner := unwrapField(af.form.GetFocusedField())
		cur, isBool := inner.GetValue().(bool)
		if !isBool {
			return nil, true
		}
		// 仅通过 Left/Right 翻转布尔值，严禁发送会触发 NextField 误提交的 y/n。
		if z.confirmYes && !cur {
			return sendFormKey(af.form, tea.KeyPressMsg{Code: tea.KeyLeft}), true
		}
		if !z.confirmYes && cur {
			return sendFormKey(af.form, tea.KeyPressMsg{Code: tea.KeyRight}), true
		}
		return nil, true
	case formZoneSelect:
		activeRow, hasRow := af.mouse.getSelectActiveRow(z.group, z.field)
		if !hasRow {
			return nil, true
		}
		delta := z.selectRow - activeRow
		if delta == 0 {
			return nil, true
		}
		code := tea.KeyDown
		steps := delta
		if delta < 0 {
			code = tea.KeyUp
			steps = -delta
		}
		var cmds []tea.Cmd
		for range steps {
			if cmd := sendFormKey(af.form, tea.KeyPressMsg{Code: code}); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return tea.Batch(cmds...), true
	default:
		return nil, false
	}
}

func (m *Model) submitStandardForm() tea.Cmd {
	af := m.form
	if af == nil || af.form == nil {
		return nil
	}
	af.form.UpdateFieldPositions()

	// huh.Form.NextGroup 仅检查已有 Errors()，且不会校验未聚焦字段；
	// 遍历当前分组全部字段触发 Blur() 校验，若任一字段报错则聚焦首个出错字段并中止提交。
	if curPos, ok := focusedFormPosition(af.form); ok {
		groupFields := af.mouse.groupFields(curPos.Group)
		var (
			firstErrField *clickableField
			firstErrPos   int
		)
		for _, cf := range groupFields {
			if cf == nil || cf.Skip() {
				continue
			}
			cf.Blur()
			if cf.Error() != nil && firstErrField == nil {
				firstErrField = cf
				firstErrPos = cf.pos.Field
			}
		}
		if firstErrField != nil {
			focusFormField(af.form, curPos.Group, firstErrPos)
			firstErrField.Focus()
			af.followFocus = true
			af.form.Update(nil)
			af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
			return nil
		}
	} else if focused := af.form.GetFocusedField(); focused != nil {
		focused.Blur()
		if focused.Error() != nil {
			focused.Focus()
			af.form.Update(nil)
			af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
			return nil
		}
	}
	if len(af.form.Errors()) > 0 {
		if focused := af.form.GetFocusedField(); focused != nil {
			focused.Focus()
		}
		af.form.Update(nil)
		af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
		return nil
	}
	cmd := af.form.NextGroup()
	if af.form.State == huh.StateCompleted {
		submit := af.onSubmit
		m.form = nil
		if submit != nil {
			return submit(m)
		}
		return cmd
	}
	af.form.UpdateFieldPositions()
	af.resetScroll()
	if focused := af.form.GetFocusedField(); focused != nil {
		focused.Focus()
	}
	af.form.Update(nil)
	af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
	return cmd
}

func (m *Model) prevStandardFormGroup() tea.Cmd {
	af := m.form
	if af == nil || af.form == nil {
		return nil
	}
	cmd := af.form.PrevGroup()
	af.form.UpdateFieldPositions()
	af.resetScroll()
	if focused := af.form.GetFocusedField(); focused != nil {
		focused.Focus()
	}
	af.form.Update(nil)
	af.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
	return cmd
}
