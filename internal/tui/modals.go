package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	defaultMenuMaxVisible = 10
	minMenuMaxVisible     = 5
	maxMenuMaxVisible     = 10
)

func menuMaxVisibleForHeight(height int) int {
	return min(max(height-16, minMenuMaxVisible), maxMenuMaxVisible)
}

func (a *activeForm) setHeight(height int) {
	if a == nil {
		return
	}
	a.menuMaxVisible = menuMaxVisibleForHeight(height)
	a.ensureMenuVisible()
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

func (a *activeForm) view(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	if a == nil {
		return ""
	}
	switch a.kind {
	case formKindActionMenu:
		return a.viewActionMenu(theme, zones, innerWidth)
	case formKindConfirm:
		return a.viewConfirm(theme, zones, innerWidth)
	default:
		return a.viewStandard(theme, zones, innerWidth)
	}
}

func (a *activeForm) modalChromeButtons(theme uiTheme, zones *hitRegistry) string {
	helpBtn := zones.mark("modal:help", theme.btnSecondary("帮助 F1"))
	cancelBtn := zones.mark("modal:cancel", theme.btnSecondary("取消 Esc"))
	return helpBtn + "  " + cancelBtn
}

func (a *activeForm) viewActionMenu(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	lines := make([]string, 0, len(a.menuItems)+6)
	if desc := strings.TrimSpace(a.menuDesc); desc != "" {
		lines = append(lines, theme.muted.Render(truncateVisual(desc, innerWidth)), "")
	}

	vis := a.maxVisible()
	total := len(a.menuItems)
	a.ensureMenuVisible()
	start := a.menuOffset
	end := min(start+vis, total)

	// 按全部菜单项标签最大视觉列宽统一补齐，与帮助页共用对齐原语。
	labels := make([]string, len(a.menuItems))
	for i, it := range a.menuItems {
		labels[i] = it.Label
	}
	labelColW := measureLabelColWidth(labels, 0, max(innerWidth/2, 16))

	if start > 0 {
		lines = append(lines, theme.muted.Render(fmt.Sprintf("  ↑ 上方还有 %d 项（滚轮或 ↑ 查看）", start)))
	}
	for idx := start; idx < end; idx++ {
		it := a.menuItems[idx]
		cursor := "  "
		if idx == a.menuCursor {
			cursor = "▸ "
		}
		numPrefix := "  "
		if idx < 9 {
			numPrefix = fmt.Sprintf("%d ", idx+1)
		}
		text := it.Label
		if strings.TrimSpace(it.Desc) != "" {
			text = alignTwoColumn(it.Label, "  —  ", it.Desc, labelColW)
		}
		rowText := padVisualRight(truncateVisual(cursor+numPrefix+text, innerWidth), innerWidth)
		var styled string
		if idx == a.menuCursor {
			styled = lipgloss.NewStyle().
				Foreground(theme.accentFg).
				Background(theme.accentColor).
				Bold(true).
				Render(rowText)
		} else {
			styled = theme.rowIdle.Render(rowText)
		}
		lines = append(lines, zones.mark(fmt.Sprintf("modal:menu:%d", idx), styled))
	}
	if end < total {
		lines = append(lines, theme.muted.Render(fmt.Sprintf("  ↓ 下方还有 %d 项（滚轮或 ↓ 查看）", total-end)))
	}

	lines = append(lines, "", theme.renderDivider(innerWidth), a.modalChromeButtons(theme, zones))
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
	lines = append(lines, yesBtn+"  "+noBtn, "", theme.renderDivider(innerWidth), a.modalChromeButtons(theme, zones))
	return strings.Join(lines, "\n")
}

func (a *activeForm) viewStandard(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	if a.form != nil {
		a.form.UpdateFieldPositions()
		if a.mouse != nil && a.mouse.getZones() != zones {
			a.mouse.setZones(zones)
			a.form.Update(nil)
		}
	}
	body := ""
	if a.form != nil {
		body = a.form.View()
	}
	return body + "\n\n" + theme.renderDivider(innerWidth) + "\n" + a.standardFormChromeButtons(theme, zones, innerWidth)
}

func (a *activeForm) standardFormChromeButtons(theme uiTheme, zones *hitRegistry, innerWidth int) string {
	submitLabel := "确认提交 Enter"
	showPrev := false
	if pos, ok := focusedFormPosition(a.form); ok {
		if pos.Group < pos.LastGroup {
			submitLabel = "下一步 Enter"
		}
		showPrev = pos.Group > pos.FirstGroup
	}
	btns := make([]string, 0, 4)
	btns = append(btns, zones.mark("modal:submit", theme.btnPrimary(submitLabel)))
	if showPrev {
		btns = append(btns, zones.mark("modal:prev", theme.btnSecondary("← 上一步")))
	}
	btns = append(btns,
		zones.mark("modal:help", theme.btnSecondary("帮助 F1")),
		zones.mark("modal:cancel", theme.btnSecondary("取消 Esc")),
	)
	return renderToolbarWrap(innerWidth, btns...)
}

// invokeModalCallback 解决 Bubble Tea 值接收者 Update 复制 Model 后，菜单/表单闭包捕获旧指针
// 导致嵌套弹窗（如停服/删除二次确认框）和 busy 状态写入过期副本的问题。
func (m *Model) invokeModalCallback(owner *Model, fn func() tea.Cmd) tea.Cmd {
	if fn == nil {
		return nil
	}
	if owner == nil || owner == m {
		return fn()
	}
	owner.form = nil
	prevBusy := owner.busy
	cmd := fn()
	if owner.form != nil {
		m.form = owner.form
		owner.form = nil
	}
	if !prevBusy && owner.busy && !m.busy {
		m.busy = owner.busy
		m.busyWrite = owner.busyWrite
		m.busyLabel = owner.busyLabel
		m.busySteps = owner.busySteps
		m.busyStepStates = owner.busyStepStates
		m.busyLogs = owner.busyLogs
		m.busyLogVP = owner.busyLogVP
		m.progressCh = owner.progressCh
		m.busyStartedAt = owner.busyStartedAt
		owner.busy = false
		owner.busyWrite = false
		owner.progressCh = nil
	}
	return cmd
}

func (m *Model) executeActionMenuItem(idx int) tea.Cmd {
	af := m.form
	if af == nil || idx < 0 || idx >= len(af.menuItems) {
		return nil
	}
	if m.busy && m.busyWrite {
		m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
		return m.clearNoticeLater()
	}
	af.menuCursor = idx
	val := af.menuItems[idx].Value
	owner := af.owner
	onSelect := af.menuSelect
	m.form = nil
	if onSelect == nil {
		return nil
	}
	return m.invokeModalCallback(owner, func() tea.Cmd {
		return onSelect(val)
	})
}

func (m *Model) executeConfirmYes() tea.Cmd {
	af := m.form
	if af == nil {
		return nil
	}
	if m.busy && m.busyWrite {
		m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
		return m.clearNoticeLater()
	}
	owner := af.owner
	onConfirm := af.confirmAction
	m.form = nil
	if onConfirm == nil {
		return nil
	}
	return m.invokeModalCallback(owner, onConfirm)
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
	case "modal:help":
		m.toggleHelp()
		return m, nil
	case "modal:cancel":
		m.form = nil
		return m, nil
	}

	switch af.kind {
	case formKindActionMenu:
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
		// huh/v2 中 Submit 仅绑定 Enter，Tab 在末字段被禁用，因此合成 Tab/Shift+Tab 安全切换字段。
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
