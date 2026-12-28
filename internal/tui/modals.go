package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

const (
	defaultMenuMaxVisible = 12
	minMenuMaxVisible     = 1
	maxMenuMaxVisible     = 18
	modalCompactThreshold = 22
)

func modalStyleForHeight(theme uiTheme, availH int) lipgloss.Style {
	if availH <= modalCompactThreshold {
		return theme.modal.Padding(0, 2)
	}
	return theme.modal
}

func modalVertChrome(availH int) int {
	if availH <= modalCompactThreshold {
		return 2 // 上下圆角边框各 1 行（Padding(0,2)）
	}
	return 4 // 上下圆角边框各 1 行 + Padding(1,2) 各 1 行
}

// modalMaxBodyLines 是全应用模态框（动作菜单、标准表单、F1 帮助浮层）的唯一高度预算原语，
// 替代分散的 h-N 魔数，保证任何终端高度下圆角边框与底部操作按钮均完整可见。
func modalMaxBodyLines(availH, fixedChromeLines int) int {
	return max(availH-fixedChromeLines, 1)
}

func (a *activeForm) modalContextText(theme uiTheme, innerWidth int) string {
	ctx := strings.ReplaceAll(strings.TrimSpace(a.context), "\n", " · ")
	if ctx == "" {
		return ""
	}
	maxW := max(innerWidth-2, 16)
	return theme.accent.Render("▏") + " " + theme.muted.Render(truncateVisual(ctx, maxW))
}

func (a *activeForm) modalHeaderText(theme uiTheme, innerWidth int) string {
	header := theme.cardTitle.Render("◆ " + a.title)
	if ctxLine := a.modalContextText(theme, innerWidth); ctxLine != "" {
		header += "\n" + ctxLine
	}
	if a.hint != "" && !(a.kind == formKindActionMenu && strings.TrimSpace(a.menuDesc) != "") {
		header += "\n" + theme.muted.Render(truncateVisual(a.hint, max(innerWidth, 16)))
	}
	return header
}

func (a *activeForm) modalHeaderChromeLines(availH int) int {
	lines := max(lipgloss.Height(a.title), 1)
	if strings.TrimSpace(a.context) != "" {
		lines++ // 现状摘要条固定单行截断
	}
	if a.hint != "" && !(a.kind == formKindActionMenu && strings.TrimSpace(a.menuDesc) != "") {
		lines += lipgloss.Height(a.hint)
	}
	if availH > modalCompactThreshold {
		lines++ // 标题区与主体之间的空行
	}
	return lines
}

func (a *activeForm) menuFixedChromeLines(availH int) int {
	compact := availH <= modalCompactThreshold
	chrome := modalVertChrome(availH) + a.modalHeaderChromeLines(availH)
	if strings.TrimSpace(a.menuDesc) != "" {
		chrome++
		if !compact {
			chrome++
		}
	}
	if !compact {
		chrome++ // 分隔线上方空行
	}
	chrome += 2 // 分隔线 + 底部按钮栏
	return chrome
}

func countMenuGroupHeaders(items []actionItem) int {
	count := 0
	prev := ""
	for i, it := range items {
		g := strings.TrimSpace(it.Group)
		if g != "" && (i == 0 || g != prev) {
			count++
		}
		prev = g
	}
	return count
}

func menuMaxVisibleForAvailHeight(availH int, a *activeForm) int {
	fixed := modalVertChrome(availH) + 1 + 1 + 2 // 无 *activeForm 时的最小结构估算
	if a != nil {
		fixed = a.menuFixedChromeLines(availH)
	} else if availH > modalCompactThreshold {
		fixed += 3
	}
	bodyBudget := modalMaxBodyLines(availH, fixed)
	total := 0
	groupHeaders := 0
	if a != nil {
		total = len(a.menuItems)
		groupHeaders = countMenuGroupHeaders(a.menuItems)
	}
	if total > 0 && total+groupHeaders <= bodyBudget {
		return min(total, maxMenuMaxVisible)
	}
	// 需要滚动时预留最多 2 行给 ↑/↓ 提示及分组小标题行数（极矮屏保底至少 1 项可见）。
	reserved := 2
	if bodyBudget <= 2 {
		reserved = max(bodyBudget-1, 0)
	}
	usable := max(bodyBudget-reserved-groupHeaders, minMenuMaxVisible)
	return min(usable, maxMenuMaxVisible)
}

func menuMaxVisibleForHeight(height int) int {
	return menuMaxVisibleForAvailHeight(max(height-5, 1), nil)
}

func (a *activeForm) resetScroll() {
	if a == nil {
		return
	}
	a.scrollOffset = 0
	a.followFocus = true
	a.hasLastFocus = false
	a.lastFormTotal = 0
	a.lastFormVis = 0
}

func (a *activeForm) setAvailHeight(availH int) {
	if a == nil {
		return
	}
	if a.lastAvailH != availH {
		a.lastAvailH = availH
		a.followFocus = true
	}
	a.menuMaxVisible = menuMaxVisibleForAvailHeight(availH, a)
	a.ensureMenuVisible()
}

func (a *activeForm) isScrollable() bool {
	return a != nil && a.lastFormVis > 0 && a.lastFormTotal > a.lastFormVis
}

func (a *activeForm) scrollBy(delta int) {
	if a == nil || !a.isScrollable() {
		return
	}
	maxOff := max(a.lastFormTotal-a.lastFormVis, 0)
	a.scrollOffset = min(max(a.scrollOffset+delta, 0), maxOff)
	a.followFocus = false
}

func (a *activeForm) maxVisible() int {
	if a == nil || a.menuMaxVisible <= 0 {
		return defaultMenuMaxVisible
	}
	return a.menuMaxVisible
}

func (a *activeForm) ensureMenuVisible() {
	if a == nil || len(a.menuItems) == 0 {
		return
	}
	a.menuCursor = safeIndex(a.menuCursor, len(a.menuItems))
	vis := a.maxVisible()
	if a.menuCursor < a.menuOffset {
		a.menuOffset = a.menuCursor
	}
	if a.menuCursor >= a.menuOffset+vis {
		a.menuOffset = a.menuCursor - vis + 1
	}
	maxOffset := max(len(a.menuItems)-vis, 0)
	if a.menuOffset > maxOffset {
		a.menuOffset = maxOffset
	}
	if a.menuOffset < 0 {
		a.menuOffset = 0
	}
}

func (a *activeForm) moveMenuCursor(delta int) {
	if a == nil || len(a.menuItems) == 0 {
		return
	}
	a.menuCursor = moveCursor(a.menuCursor, delta, len(a.menuItems))
	a.ensureMenuVisible()
}

func (a *activeForm) view(theme uiTheme, zones *hitRegistry, innerWidth, availH int) string {
	if a == nil {
		return ""
	}
	switch a.kind {
	case formKindActionMenu:
		return a.viewActionMenu(theme, zones, innerWidth, availH)
	case formKindConfirm:
		return a.viewConfirm(theme, zones, innerWidth)
	default:
		return a.viewStandard(theme, zones, innerWidth, availH)
	}
}

func (a *activeForm) modalChromeButtons(theme uiTheme, zones *hitRegistry) string {
	confirmBtn := zones.mark("modal:menu:submit", theme.btnPrimary("确认 Enter"))
	cancelBtn := zones.mark("modal:cancel", theme.btnSecondary("取消 Esc"))
	return confirmBtn + "  " + cancelBtn
}

func (a *activeForm) buildActionMenuVisualLines(theme uiTheme, zones *hitRegistry, innerWidth int) (visLines []string, itemLineIdx []int, itemHeaderIdx []int) {
	total := len(a.menuItems)
	labels := make([]string, total)
	for i, it := range a.menuItems {
		labels[i] = it.Label
	}
	labelColW := measureLabelColWidth(labels, 0, max(innerWidth/2, 16))

	visLines = make([]string, 0, total+countMenuGroupHeaders(a.menuItems))
	itemLineIdx = make([]int, total)
	itemHeaderIdx = make([]int, total)

	twoDigitNum := total > 9
	prevGroup := ""
	for idx, it := range a.menuItems {
		headerIdx := -1
		if g := strings.TrimSpace(it.Group); g != "" && (idx == 0 || g != prevGroup) {
			headerIdx = len(visLines)
			visLines = append(visLines, theme.tableHead.Render("  "+g))
		}
		prevGroup = strings.TrimSpace(it.Group)

		cursor := "  "
		if idx == a.menuCursor {
			cursor = "▸ "
		}
		numPrefix := fmt.Sprintf("%d ", idx+1)
		if twoDigitNum {
			numPrefix = fmt.Sprintf("%2d ", idx+1)
		}
		text := it.Label
		if strings.TrimSpace(it.Desc) != "" {
			text = alignTwoColumn(it.Label, "  —  ", it.Desc, labelColW)
		}
		rowText := padVisualRight(truncateVisual(cursor+numPrefix+text, innerWidth), innerWidth)
		var styled string
		switch {
		case idx == a.menuCursor && it.Danger:
			styled = lipgloss.NewStyle().
				Foreground(theme.accentFg).
				Background(theme.errColor).
				Bold(true).
				Render(rowText)
		case idx == a.menuCursor:
			styled = lipgloss.NewStyle().
				Foreground(theme.accentFg).
				Background(theme.accentColor).
				Bold(true).
				Render(rowText)
		case it.Danger:
			styled = theme.errText.Render(rowText)
		default:
			styled = theme.rowIdle.Render(rowText)
		}
		itemHeaderIdx[idx] = headerIdx
		itemLineIdx[idx] = len(visLines)
		visLines = append(visLines, zones.mark(fmt.Sprintf("modal:menu:%d", idx), styled))
	}
	return visLines, itemLineIdx, itemHeaderIdx
}

func (a *activeForm) viewActionMenu(theme uiTheme, zones *hitRegistry, innerWidth, availH int) string {
	compact := availH <= modalCompactThreshold
	fixed := a.menuFixedChromeLines(availH)
	bodyBudget := modalMaxBodyLines(availH, fixed)
	total := len(a.menuItems)

	lines := make([]string, 0, bodyBudget+6)
	if desc := strings.TrimSpace(a.menuDesc); desc != "" {
		lines = append(lines, theme.muted.Render(truncateVisual(desc, innerWidth)))
		if !compact {
			lines = append(lines, "")
		}
	}

	visLines, itemLineIdx, itemHeaderIdx := a.buildActionMenuVisualLines(theme, zones, innerWidth)
	if len(visLines) <= bodyBudget {
		lines = append(lines, visLines...)
	} else {
		// 溢出时固定预留顶部与底部指示位，避免分组标题与指示行动态增删导致弹窗跳变。
		indLines := 2
		if bodyBudget <= 2 {
			indLines = max(bodyBudget-1, 0)
		}
		listH := max(bodyBudget-indLines, 1)
		maxStart := max(len(visLines)-listH, 0)

		cursor := safeIndex(a.menuCursor, total)
		focusBot := itemLineIdx[cursor]
		focusTop := focusBot
		if itemHeaderIdx[cursor] >= 0 {
			focusTop = itemHeaderIdx[cursor]
		}

		start := 0
		if a.menuOffset > 0 && a.menuOffset < total {
			start = itemLineIdx[a.menuOffset]
			if itemHeaderIdx[a.menuOffset] >= 0 {
				start = itemHeaderIdx[a.menuOffset]
			}
		}
		if listH >= 2 && focusTop < start {
			start = focusTop
		} else if focusBot < start {
			start = focusBot
		}
		if focusBot >= start+listH {
			start = focusBot - listH + 1
		}
		start = min(max(start, 0), maxStart)
		end := min(start+listH, len(visLines))

		aboveItems := 0
		belowItems := 0
		for _, li := range itemLineIdx {
			if li < start {
				aboveItems++
			} else if li >= end {
				belowItems++
			}
		}

		topHint := ""
		if start > 0 {
			if aboveItems > 0 {
				topHint = theme.muted.Render(truncateVisual(fmt.Sprintf("  ↑ 上方还有 %d 项（滚轮或 ↑ 查看）", aboveItems), innerWidth))
			} else {
				topHint = theme.muted.Render(truncateVisual("  ↑ 上方还有分组标题（↑ 查看）", innerWidth))
			}
		}
		botHint := ""
		if end < len(visLines) {
			if belowItems > 0 {
				botHint = theme.muted.Render(truncateVisual(fmt.Sprintf("  ↓ 下方还有 %d 项（滚轮或 ↓ 查看）", belowItems), innerWidth))
			} else {
				botHint = theme.muted.Render(truncateVisual("  ↓ 下方还有内容（↓ 查看）", innerWidth))
			}
		}

		if indLines >= 2 {
			lines = append(lines, topHint)
		}
		lines = append(lines, visLines[start:end]...)
		if indLines >= 1 {
			if end < len(visLines) {
				lines = append(lines, botHint)
			} else if start > 0 && indLines == 1 {
				lines = append(lines, topHint)
			} else {
				lines = append(lines, "")
			}
		}
	}

	if !compact {
		lines = append(lines, "")
	}
	lines = append(lines, theme.renderDivider(innerWidth), a.modalChromeButtons(theme, zones))
	return strings.Join(lines, "\n")
}

func (a *activeForm) viewConfirm(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	lines := make([]string, 0, 6)
	if desc := strings.TrimSpace(a.confirmDesc); desc != "" {
		lines = append(lines, theme.muted.Render(clampLinesWidth(desc, innerWidth)), "")
	}

	aff := a.confirmYes
	if strings.TrimSpace(aff) == "" {
		aff = "确认"
	}
	neg := a.confirmNo
	if strings.TrimSpace(neg) == "" {
		neg = "取消"
	}

	yesBtn := zones.mark("modal:confirm:yes", theme.uiButton(" "+aff+" ", a.confirmValue))
	noBtn := zones.mark("modal:confirm:no", theme.uiButton(" "+neg+" ", !a.confirmValue))
	confirmFooter := theme.muted.Render("←/→ 切换 · y/n 快捷确认")
	lines = append(lines, yesBtn+"  "+noBtn, "", theme.renderDivider(innerWidth), confirmFooter)
	return strings.Join(lines, "\n")
}

// findFocusedFormLineRange 优先通过当前聚焦字段的私有 CSI 热区编号定位精确行区间，
// 缺失热区时回退检测 huh 聚焦左竖线 "┃"，并优先锁定 Select 高亮行 "▸ "。
func findFocusedFormLineRange(lines []string, zones *hitRegistry, form *huh.Form) (start, end, anchor int, found bool) {
	if len(lines) == 0 || form == nil {
		return 0, 0, 0, false
	}
	start, end, anchor = -1, -1, -1
	if zones != nil {
		if pos, ok := focusedFormPosition(form); ok {
			num := zones.numberFor(fmt.Sprintf("form:field:%d:%d", pos.Group, pos.Field))
			openMark := fmt.Sprintf("%s%d%s", hitMarkerOpenPrefix, num, hitMarkerSuffix)
			for i, line := range lines {
				if strings.Contains(line, openMark) {
					if start < 0 {
						start = i
					}
					end = i
					if anchor < 0 && strings.Contains(stripANSICodes(line), "▸ ") {
						anchor = i
					}
				}
			}
			if start >= 0 {
				if anchor < 0 {
					anchor = start
				}
				return start, end, anchor, true
			}
		}
	}
	for i, line := range lines {
		plain := stripANSICodes(line)
		if strings.Contains(plain, "┃") {
			if start < 0 {
				start = i
			}
			end = i
			if anchor < 0 && strings.Contains(plain, "▸ ") {
				anchor = i
			}
		}
	}
	if start >= 0 {
		if anchor < 0 {
			anchor = start
		}
		return start, end, anchor, true
	}
	return 0, 0, 0, false
}

// syncStandardScroll 在 Update 阶段预计算标准表单滚动窗口与焦点跟随状态，保持 View() 纯函数无副作用。
func (a *activeForm) syncStandardScroll(theme uiTheme, zones *hitRegistry, innerWidth, availH int) {
	if a == nil || a.kind != formKindStandard || a.form == nil {
		return
	}
	a.form.UpdateFieldPositions()
	if a.mouse != nil && a.mouse.getZones() != zones {
		a.mouse.setZones(zones)
		a.form.Update(nil)
	}
	compact := availH <= modalCompactThreshold
	btns := a.standardFormChromeButtons(theme, zones, innerWidth)
	btnsH := lipgloss.Height(btns)
	fixedChrome := modalVertChrome(availH) + a.modalHeaderChromeLines(availH) + 1 + btnsH
	if !compact {
		fixedChrome++
	}
	bodyBudget := modalMaxBodyLines(availH, fixedChrome)
	rawBody := a.form.View()
	lines := strings.Split(rawBody, "\n")
	total := len(lines)

	if total <= bodyBudget {
		a.scrollOffset = 0
		a.lastFormTotal = total
		a.lastFormVis = total
		return
	}

	indLines := 2
	if bodyBudget <= 2 {
		indLines = max(bodyBudget-1, 0)
	}
	visH := max(bodyBudget-indLines, 1)
	maxOff := max(total-visH, 0)

	focusChanged := false
	if pos, ok := focusedFormPosition(a.form); ok {
		fk := formFieldKey{group: pos.Group, field: pos.Field}
		selRow, _ := a.mouse.getSelectActiveRow(pos.Group, pos.Field)
		if !a.hasLastFocus || a.lastFocusKey != fk || a.lastSelectRow != selRow {
			a.hasLastFocus = true
			a.lastFocusKey = fk
			a.lastSelectRow = selRow
			focusChanged = true
		}
	}

	offset := a.scrollOffset
	if a.followFocus || focusChanged {
		if fStart, fEnd, anchor, ok := findFocusedFormLineRange(lines, zones, a.form); ok {
			if fEnd-fStart+1 <= visH {
				if fStart < offset {
					offset = fStart
				} else if fEnd >= offset+visH {
					offset = fEnd - visH + 1
				}
			} else {
				if anchor < offset {
					offset = anchor
				} else if anchor >= offset+visH {
					offset = anchor - visH + 1
				}
			}
		}
	}
	offset = min(max(offset, 0), maxOff)
	res := sliceScrollWindow(rawBody, offset, bodyBudget, scrollWindowOptions{
		reserveIndicators: true,
		topHint:           "  ↑ 上方还有内容（滚轮或 Shift+Tab 查看）",
		bottomHint:        "  ↓ 下方还有内容 (%d%%)",
		maxWidth:          innerWidth,
		mutedStyle:        theme.muted,
	})
	a.scrollOffset = res.offset
	a.lastFormTotal = res.totalLines
	a.lastFormVis = res.visibleLines
}

func (a *activeForm) viewStandard(theme uiTheme, zones *hitRegistry, innerWidth, availH int) string {
	compact := availH <= modalCompactThreshold
	btns := a.standardFormChromeButtons(theme, zones, innerWidth)
	btnsH := lipgloss.Height(btns)

	fixedChrome := modalVertChrome(availH) + a.modalHeaderChromeLines(availH) + 1 + btnsH
	if !compact {
		fixedChrome++ // 分隔线上方空行
	}
	bodyBudget := modalMaxBodyLines(availH, fixedChrome)

	rawBody := ""
	if a.form != nil {
		rawBody = a.form.View()
	}
	lines := strings.Split(rawBody, "\n")
	total := len(lines)

	var body string
	if total <= bodyBudget {
		body = rawBody
	} else {
		res := sliceScrollWindow(rawBody, a.scrollOffset, bodyBudget, scrollWindowOptions{
			reserveIndicators: true,
			topHint:           "  ↑ 上方还有内容（滚轮或 Shift+Tab 查看）",
			bottomHint:        "  ↓ 下方还有内容 (%d%%)",
			maxWidth:          innerWidth,
			mutedStyle:        theme.muted,
		})
		body = res.content
	}

	sep := "\n"
	if !compact {
		sep = "\n\n"
	}
	return body + sep + theme.renderDivider(innerWidth) + "\n" + btns
}

// isLastVisibleStep 实时评估 WithHideFunc 隐藏状态，判断当前分组是否已是最后一个可见步骤。
func (a *activeForm) isLastVisibleStep() bool {
	if a == nil || a.form == nil {
		return true
	}
	if pos, ok := focusedFormPosition(a.form); ok {
		return pos.Group >= pos.LastGroup
	}
	return true
}

func (a *activeForm) standardFormChromeButtons(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	submitLabel := "确认提交 Enter"
	if !a.isLastVisibleStep() {
		submitLabel = "下一步 Enter"
	}
	showPrev := false
	if pos, ok := focusedFormPosition(a.form); ok {
		showPrev = pos.Group > pos.FirstGroup
	}
	btns := make([]string, 0, 3)
	btns = append(btns, zones.mark("modal:submit", theme.btnPrimary(submitLabel)))
	if showPrev {
		btns = append(btns, zones.mark("modal:prev", theme.btnSecondary("← 上一步")))
	}
	btns = append(btns, zones.mark("modal:cancel", theme.btnSecondary("取消 Esc")))
	return renderToolbarWrap(innerWidth, btns...)
}

func (m *Model) executeActionMenuItem(idx int) tea.Cmd {
	af := m.form
	if af == nil || idx < 0 || idx >= len(af.menuItems) {
		return nil
	}
	if m.isWriteBusy() {
		m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
		return m.clearNoticeLater()
	}
	af.menuCursor = idx
	val := af.menuItems[idx].Value
	onSelect := af.menuSelect
	m.form = nil
	if onSelect == nil {
		return nil
	}
	return onSelect(m, val)
}

func (m *Model) executeConfirmYes() tea.Cmd {
	af := m.form
	if af == nil {
		return nil
	}
	if m.isWriteBusy() {
		m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
		return m.clearNoticeLater()
	}
	onConfirm := af.confirmAction
	m.form = nil
	if onConfirm == nil {
		return nil
	}
	return onConfirm(m)
}

func (m *Model) updateActionMenuKey(kp tea.KeyPressMsg) tea.Cmd {
	af := m.form
	if af == nil {
		return nil
	}
	key := kp.String()
	switch key {
	case "esc", "q":
		m.form = nil
		return nil
	case "up", "k":
		af.moveMenuCursor(-1)
		return nil
	case "down", "j":
		af.moveMenuCursor(1)
		return nil
	case "enter", "space":
		return m.executeActionMenuItem(af.menuCursor)
	}
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(af.menuItems) {
			return m.executeActionMenuItem(idx)
		}
	}
	return nil
}

func (m *Model) updateConfirmKey(kp tea.KeyPressMsg) tea.Cmd {
	af := m.form
	if af == nil {
		return nil
	}
	switch kp.String() {
	case "esc":
		m.form = nil
		return nil
	case "left", "h":
		af.confirmValue = true
		return nil
	case "right", "l":
		af.confirmValue = false
		return nil
	case "tab", "shift+tab":
		af.confirmValue = !af.confirmValue
		return nil
	case "y", "Y":
		af.confirmValue = true
		return nil
	case "n", "N":
		af.confirmValue = false
		return nil
	case "enter", "space":
		if af.confirmValue {
			return m.executeConfirmYes()
		}
		m.form = nil
		return nil
	}
	return nil
}

func (m Model) handleFormMouseClick(zone string, hit bool) (tea.Model, tea.Cmd) {
	af := m.form
	if af == nil {
		return m, nil
	}
	switch zone {
	case "modal:cancel":
		m.form = nil
		return m, nil
	}

	switch af.kind {
	case formKindActionMenu:
		if zone == "modal:menu:submit" {
			return m, m.executeActionMenuItem(af.menuCursor)
		}
		if idx, isMenu := parseIndexedZone(zone, "modal:menu:"); isMenu {
			return m, m.executeActionMenuItem(idx)
		}
		if !hit {
			m.form = nil
		}
		return m, nil
	case formKindConfirm:
		switch zone {
		case "modal:confirm:yes":
			return m, m.executeConfirmYes()
		case "modal:confirm:no":
			m.form = nil
			return m, nil
		case "modal:box":
			return m, nil
		default:
			if !hit {
				m.form = nil
			}
			return m, nil
		}
	default:
		switch zone {
		case "modal:submit":
			return m, m.submitStandardForm()
		case "modal:prev":
			return m, m.prevStandardFormGroup()
		}
		if cmd, handled := m.handleStandardFormZoneClick(zone); handled {
			return m, cmd
		}
		// 标准表单仅在点击弹窗外部空白遮罩时取消；点击弹窗内部或被屏蔽的顶栏 tab 不误关。
		if !hit {
			m.form = nil
		}
		return m, nil
	}
}

func (m Model) handleFormMouseWheel(delta int) (tea.Model, tea.Cmd) {
	af := m.form
	if af == nil {
		return m, nil
	}
	switch af.kind {
	case formKindActionMenu:
		af.moveMenuCursor(delta)
		return m, nil
	case formKindConfirm:
		return m, nil
	default:
		if af.isScrollable() {
			af.scrollBy(delta * wheelScrollLines)
			return m, nil
		}
		// 表单未溢出时，huh/v2 中 Submit 仅绑定 Enter，Tab 在末字段被禁用，因此合成 Tab/Shift+Tab 安全切换字段。
		var synth tea.KeyPressMsg
		if delta > 0 {
			synth = tea.KeyPressMsg{Code: tea.KeyTab}
		} else {
			synth = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
		}
		cmd := m.updateForm(synth)
		return m, cmd
	}
}
