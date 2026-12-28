package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	hitMarkerOpenPrefix  = "\x1b[9991;"
	hitMarkerClosePrefix = "\x1b[9992;"
	hitMarkerSuffix      = "z"

	doubleClickWindow = 450 * time.Millisecond
	wheelScrollLines  = 3
	osc52FallbackHint = "若终端未启用 OSC 52，可按 F2 切至划词模式"
)

type hitRect struct {
	minX  int
	minY  int
	maxX  int
	maxY  int
	depth int
}

func (b hitRect) contains(x, y int) bool {
	return x >= b.minX && x <= b.maxX && y >= b.minY && y <= b.maxY
}

func (b hitRect) area() int {
	return (b.maxX - b.minX + 1) * (b.maxY - b.minY + 1)
}

type hitOpenEntry struct {
	id     string
	startX int
	depth  int
}

// hitRegistry 基于零宽私有 CSI 序列记录渲染后各个可点击控件的精确视觉包围盒。
// 全部方法均为 nil-safe，并通过读写锁保证 View() 与 Update() 在 -race 下零竞态。
type hitRegistry struct {
	mu      sync.RWMutex
	nextNum int
	idByNum map[int]string
	numByID map[string]int
	boxes   map[string]hitRect
}

func newHitRegistry() *hitRegistry {
	return &hitRegistry{
		idByNum: make(map[int]string),
		numByID: make(map[string]int),
		boxes:   make(map[string]hitRect),
	}
}

func (r *hitRegistry) numberFor(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.numByID == nil {
		r.numByID = make(map[string]int)
	}
	if r.idByNum == nil {
		r.idByNum = make(map[int]string)
	}
	if n, ok := r.numByID[id]; ok {
		return n
	}
	r.nextNum++
	n := r.nextNum
	r.numByID[id] = n
	r.idByNum[n] = id
	return n
}

// mark 在外层样式渲染完成后按行包裹零显示宽度私有 CSI 标记，
// 避免 JoinHorizontal 并排卡片或 lipgloss.Place 居中留白导致包围盒串区。
func (r *hitRegistry) mark(id, content string) string {
	if r == nil || id == "" || content == "" {
		return content
	}
	num := r.numberFor(id)
	open := hitMarkerOpenPrefix + strconv.Itoa(num) + hitMarkerSuffix
	close := hitMarkerClosePrefix + strconv.Itoa(num) + hitMarkerSuffix

	if !strings.ContainsRune(content, '\n') {
		return open + content + close
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if line == "" {
			continue
		}
		lines[i] = open + line + close
	}
	return strings.Join(lines, "\n")
}

// scanAndStrip 逐行计算精确视觉列号（CJK 宽字符计 2 列、忽略标准 ANSI 序列），
// 原子更新包围盒并彻底剥离全部私有标记；即使某行被截断缺少结束标记也能安全闭合。
func (r *hitRegistry) scanAndStrip(raw string) string {
	if r == nil {
		return raw
	}
	r.mu.RLock()
	idByNum := make(map[int]string, len(r.idByNum))
	for k, v := range r.idByNum {
		idByNum[k] = v
	}
	r.mu.RUnlock()

	lines := strings.Split(raw, "\n")
	outLines := make([]string, len(lines))
	newBoxes := make(map[string]hitRect)

	mergeRect := func(id string, rect hitRect) {
		if id == "" || rect.maxX < rect.minX || rect.maxY < rect.minY {
			return
		}
		if cur, ok := newBoxes[id]; ok {
			if rect.minX < cur.minX {
				cur.minX = rect.minX
			}
			if rect.minY < cur.minY {
				cur.minY = rect.minY
			}
			if rect.maxX > cur.maxX {
				cur.maxX = rect.maxX
			}
			if rect.maxY > cur.maxY {
				cur.maxY = rect.maxY
			}
			if rect.depth > cur.depth {
				cur.depth = rect.depth
			}
			newBoxes[id] = cur
			return
		}
		newBoxes[id] = rect
	}

	var buf strings.Builder
	stack := make([]hitOpenEntry, 0, 8)

	for y, line := range lines {
		buf.Reset()
		stack = stack[:0]
		x := 0

		for i := 0; i < len(line); {
			if line[i] == '\x1b' {
				if kind, num, end, ok := parseHitMarker(line, i); ok {
					id := idByNum[num]
					if kind == 1 {
						stack = append(stack, hitOpenEntry{id: id, startX: x, depth: len(stack)})
					} else if kind == 2 {
						match := -1
						for j := len(stack) - 1; j >= 0; j-- {
							if stack[j].id == id {
								match = j
								break
							}
						}
						if match >= 0 {
							// 闭合匹配标记及其内层未闭合标记，防止异常嵌套残留。
							for j := len(stack) - 1; j >= match; j-- {
								entry := stack[j]
								if x > entry.startX {
									mergeRect(entry.id, hitRect{
										minX:  entry.startX,
										minY:  y,
										maxX:  x - 1,
										maxY:  y,
										depth: entry.depth,
									})
								}
							}
							stack = stack[:match]
						}
					}
					i = end
					continue
				}
				end := scanANSISequence(line, i)
				if end > i {
					buf.WriteString(line[i:end])
					i = end
					continue
				}
			}
			_, size := utf8.DecodeRuneInString(line[i:])
			chunk := line[i : i+size]
			buf.WriteString(chunk)
			x += lipgloss.Width(chunk)
			i += size
		}

		// 行尾仍未闭合的标记（如 truncateVisual 截断丢失结束序列）安全自动闭合。
		for j := len(stack) - 1; j >= 0; j-- {
			entry := stack[j]
			if x > entry.startX {
				mergeRect(entry.id, hitRect{
					minX:  entry.startX,
					minY:  y,
					maxX:  x - 1,
					maxY:  y,
					depth: entry.depth,
				})
			}
		}

		outLines[y] = buf.String()
	}

	r.mu.Lock()
	r.boxes = newBoxes
	r.mu.Unlock()

	return strings.Join(outLines, "\n")
}

// parseHitMarker 解析位于 s[start:] 的私有标记序列。
// 返回 kind=1(open)/2(close)、数字编号、结束偏移（不含）和是否匹配。
func parseHitMarker(s string, start int) (kind int, num int, end int, ok bool) {
	var prefix string
	switch {
	case strings.HasPrefix(s[start:], hitMarkerOpenPrefix):
		kind = 1
		prefix = hitMarkerOpenPrefix
	case strings.HasPrefix(s[start:], hitMarkerClosePrefix):
		kind = 2
		prefix = hitMarkerClosePrefix
	default:
		return 0, 0, start, false
	}
	j := start + len(prefix)
	digitStart := j
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == digitStart || j >= len(s) || s[j] != hitMarkerSuffix[0] {
		return 0, 0, start, false
	}
	n, err := strconv.Atoi(s[digitStart:j])
	if err != nil {
		return 0, 0, start, false
	}
	return kind, n, j + 1, true
}

// hitAt 返回覆盖坐标 (x, y) 的区域中面积最小者；面积相同时优先最内层嵌套区域。
func (r *hitRegistry) hitAt(x, y int) (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	var (
		bestID    string
		bestArea  int
		bestDepth int
		found     bool
	)
	for id, b := range r.boxes {
		if !b.contains(x, y) {
			continue
		}
		a := b.area()
		if !found || a < bestArea || (a == bestArea && b.depth > bestDepth) {
			bestID = id
			bestArea = a
			bestDepth = b.depth
			found = true
		}
	}
	return bestID, found
}

func (r *hitRegistry) rectFor(id string) (hitRect, bool) {
	if r == nil {
		return hitRect{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.boxes[id]
	return b, ok
}

func (t uiTheme) uiButton(label string, primary bool) string {
	if primary {
		return t.btnPrimary(label)
	}
	return t.btnSecondary(label)
}

func (t uiTheme) toolCapsule(label string, active bool) string {
	return t.uiButton(label, active)
}

func (m *Model) recordClick(zone string, now time.Time) bool {
	if zone == "" {
		m.lastClickZone = ""
		m.lastClickAt = time.Time{}
		return false
	}
	if m.lastClickZone == zone && !m.lastClickAt.IsZero() && now.Sub(m.lastClickAt) <= doubleClickWindow {
		m.lastClickZone = ""
		m.lastClickAt = time.Time{}
		return true
	}
	m.lastClickZone = zone
	m.lastClickAt = now
	return false
}

func (m Model) toggleMouseMode() (tea.Model, tea.Cmd) {
	m.mouseEnabled = !m.mouseEnabled
	if m.mouseEnabled {
		m.setNotice(noticeOK, "已开启鼠标交互模式（点击/双击/滚轮；按 F2 或 ctrl+g 切换划词复制）")
	} else {
		m.setNotice(noticeOK, "已切换为自由划词模式，可直接使用终端拖拽复制（按 F2 恢复鼠标）")
	}
	return m, m.clearNoticeLater()
}

func (m *Model) copyToClipboard(text, what string) tea.Cmd {
	if strings.TrimSpace(text) == "" {
		m.setNotice(noticeWarn, "当前暂无可复制的"+what)
		return m.clearNoticeLater()
	}
	m.setNotice(noticeOK, fmt.Sprintf("已复制%s到剪贴板（%s）", what, osc52FallbackHint))
	return tea.Batch(tea.SetClipboard(text), m.clearNoticeLater())
}

func (m *Model) copyInitSuccessSubURL() tea.Cmd {
	if m.initSuccess == nil {
		return nil
	}
	return m.copyToClipboard(strings.TrimSpace(m.initSuccess.SubURL), "订阅链接")
}

func (m *Model) copySubscriptionFromSubView() tea.Cmd {
	subURL := strings.TrimSpace(m.subEndpointURL())
	hasPreview := m.subErr == "" && strings.TrimSpace(m.subPreview) != "" && !strings.HasPrefix(m.subPreview, "（")
	if (m.subFmt == subFmtURI || m.subFmt == subFmtBase64 || subURL == "") && hasPreview {
		return m.copyToClipboard(m.subPreview, "当前订阅内容")
	}
	if subURL != "" {
		return m.copyToClipboard(subURL, "订阅链接")
	}
	if hasPreview {
		return m.copyToClipboard(m.subPreview, "当前订阅内容")
	}
	m.setNotice(noticeWarn, "当前暂无可复制的订阅链接或内容")
	return m.clearNoticeLater()
}

func (m Model) handleFooterZone(zone string) (tea.Model, tea.Cmd, bool) {
	switch zone {
	case "footer:mouse":
		nm, cmd := m.toggleMouseMode()
		return nm, cmd, true
	case "footer:theme":
		nm, cmd := m.toggleTheme()
		return nm, cmd, true
	case "footer:help":
		m.toggleHelp()
		return m, nil, true
	default:
		return m, nil, false
	}
}

func parseIndexedZone(zone, prefix string) (int, bool) {
	if !strings.HasPrefix(zone, prefix) {
		return 0, false
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(zone, prefix))
	if err != nil || idx < 0 {
		return 0, false
	}
	return idx, true
}

// handleMouseClick 按严格层叠优先级分发左键单击与双击事件，杜绝点击穿透：
// showHelp > busy && len(busySteps)>0 > form != nil > initSuccess != nil > 正常页面。
func (m Model) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	zone, ok := m.zones.hitAt(msg.X, msg.Y)
	now := time.Now()

	// 底栏全局工具胶囊在任意层叠态均保持可用。
	if ok {
		if nm, cmd, handled := m.handleFooterZone(zone); handled {
			return nm, cmd
		}
	}

	// 帮助浮层优先。
	if m.showHelp {
		if idx, isHelpTab := parseIndexedZone(zone, "help:tab:"); isHelpTab {
			order := m.helpBrowseOrder()
			if idx >= 0 && idx < len(order) {
				m.helpID = order[idx]
				m.helpScroll = 0
			}
			return m, nil
		}
		switch zone {
		case "help:prev":
			m.stepHelpPage(-1)
		case "help:next":
			m.stepHelpPage(1)
		case "help:close":
			m.showHelp = false
		case "help:box":
			// 点击帮助卡片内部空白不关闭。
		default:
			if !ok {
				m.showHelp = false
			}
		}
		return m, nil
	}

	// 分步部署进度卡片阻断一切切页与写操作。
	if m.isWriteBusy() && len(m.busySteps) > 0 {
		return m, nil
	}

	// 统一弹窗（动作菜单 / 确认框 / 标准表单）。
	if m.form != nil {
		return m.handleFormMouseClick(zone, ok)
	}

	// 部署成功卡片。
	if m.initSuccess != nil {
		switch zone {
		case "success:copy":
			return m, m.copyInitSuccessSubURL()
		case "success:enter":
			m.initSuccess = nil
			m.activeTab = viewDashboard
			return m, nil
		case "success:sub":
			m.initSuccess = nil
			m.activeTab = viewSubscription
			m.refreshSubPreview()
			return m, nil
		}
		return m, nil
	}

	// 全屏二维码浮层。
	if m.subQRModal {
		return m.handleQRModalClick(zone, ok)
	}

	if !ok {
		m.recordClick("", now)
		return m, nil
	}

	// 顶栏标签点击（busyWrite 期间屏蔽切页防并发状态错乱）。
	if idx, isTab := parseIndexedZone(zone, "tab:"); isTab {
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		if idx >= 0 && idx < int(viewCount) {
			target := viewTab(idx)
			if m.uninitialized && target != viewDashboard {
				return m, nil
			}
			m.switchActiveTab(target)
		}
		return m, nil
	}

	isDouble := m.recordClick(zone, now)

	switch m.activeTab {
	case viewDashboard:
		return m.handleDashboardClick(zone)
	case viewProtocols:
		return m.handleProtocolsClick(zone, isDouble)
	case viewCerts:
		return m.handleCertsClick(zone, isDouble)
	case viewRouting:
		return m.handleRoutingClick(zone, isDouble)
	case viewSubscription:
		return m.handleSubscriptionClick(zone)
	case viewCore:
		return m.handleCoreClick(zone)
	default:
		return m, nil
	}
}

func (m Model) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	delta := 0
	switch msg.Button {
	case tea.MouseWheelUp:
		delta = -1
	case tea.MouseWheelDown:
		delta = 1
	default:
		return m, nil
	}

	// 帮助浮层：内容溢出时滚轮滚动正文，内容完整落入视口时保持滚轮翻页。
	if m.showHelp {
		if res := m.helpScrollMetrics(); res.scrollable {
			m.helpScroll = min(max(m.helpScroll+delta*wheelScrollLines, 0), res.maxOffset)
			return m, nil
		}
		m.stepHelpPage(delta)
		return m, nil
	}

	// 部署控制台活跃时滚轮回看实时部署日志。
	if m.isWriteBusy() && len(m.busySteps) > 0 {
		if delta < 0 {
			m.busyLogVP.ScrollUp(wheelScrollLines)
		} else {
			m.busyLogVP.ScrollDown(wheelScrollLines)
		}
		return m, nil
	}

	// 弹窗滚轮。
	if m.form != nil {
		return m.handleFormMouseWheel(delta)
	}

	// 部署成功卡片与全屏二维码浮层忽略滚轮。
	if m.initSuccess != nil || m.subQRModal {
		return m, nil
	}

	hoverZone, hoverOK := m.zones.hitAt(msg.X, msg.Y)

	switch m.activeTab {
	case viewDashboard:
		if m.uninitialized {
			m.welcomeCursor = moveCursor(m.welcomeCursor, delta, 2)
		} else {
			m.scrollPageBy(delta * wheelScrollLines)
		}
	case viewProtocols:
		if len(m.protocols) > 0 {
			m.protoCursor = moveCursor(m.protoCursor, delta, len(m.protocols))
		}
	case viewCerts:
		if len(m.certs) > 0 {
			m.certCursor = moveCursor(m.certCursor, delta, len(m.certs))
		}
	case viewRouting:
		if hoverOK && (hoverZone == "route:sidebar" || strings.HasPrefix(hoverZone, "route:sub:")) {
			m.routeSub = routeSubTab((int(m.routeSub) + delta + int(routeSubCount)) % int(routeSubCount))
			m.routeCursor = 0
			m.pageScroll[m.activeTab] = 0
			m.syncViewports()
			return m, nil
		}
		if n := m.routeListLen(); n > 0 {
			m.routeCursor = moveCursor(m.routeCursor, delta, n)
		} else {
			m.scrollPageBy(delta * wheelScrollLines)
		}
	case viewSubscription:
		ctx := m.layoutContext()
		if !ctx.isWide && ((delta < 0 && m.subViewport.AtTop()) || (delta > 0 && m.subViewport.AtBottom())) {
			if m.scrollPageBy(delta * wheelScrollLines) {
				return m, nil
			}
		}
		if delta < 0 {
			m.subViewport.ScrollUp(wheelScrollLines)
		} else {
			m.subViewport.ScrollDown(wheelScrollLines)
		}
	case viewCore:
		if hoverOK && (hoverZone == "core:sidebar" || strings.HasPrefix(hoverZone, "core:sub:")) {
			m.coreSub = coreSubTab((int(m.coreSub) + delta + int(coreSubCount)) % int(coreSubCount))
			m.pageScroll[m.activeTab] = 0
			m.syncViewports()
			if m.coreSub == coreSubLogs && m.logContent == "" {
				return m, m.loadCoreLogsCmd()
			}
			if m.coreSub == coreSubState {
				m.refreshOverridePreview()
			}
			return m, nil
		}
		if m.coreSub == coreSubLogs {
			ctx := m.layoutContext()
			if !ctx.isWide && ((delta < 0 && m.logViewport.AtTop()) || (delta > 0 && m.logViewport.AtBottom())) {
				if m.scrollPageBy(delta * wheelScrollLines) {
					return m, nil
				}
			}
			if delta < 0 {
				m.logViewport.ScrollUp(wheelScrollLines)
			} else {
				m.logViewport.ScrollDown(wheelScrollLines)
			}
		} else if m.coreSub == coreSubState {
			ctx := m.layoutContext()
			if !ctx.isWide && ((delta < 0 && m.coreOverride.AtTop()) || (delta > 0 && m.coreOverride.AtBottom())) {
				if m.scrollPageBy(delta * wheelScrollLines) {
					return m, nil
				}
			}
			if delta < 0 {
				m.coreOverride.ScrollUp(wheelScrollLines)
			} else {
				m.coreOverride.ScrollDown(wheelScrollLines)
			}
		} else {
			m.scrollPageBy(delta * wheelScrollLines)
		}
	}
	return m, nil
}

func (m Model) handleDashboardClick(zone string) (tea.Model, tea.Cmd) {
	if m.uninitialized {
		switch zone {
		case "welcome:express":
			m.welcomeCursor = 0
			if m.isWriteBusy() {
				m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
				return m, m.clearNoticeLater()
			}
			return m, m.runInitCmd(service.InitOptions{})
		case "welcome:custom":
			m.welcomeCursor = 1
			if m.isWriteBusy() {
				m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
				return m, m.clearNoticeLater()
			}
			return m, m.openInitForm()
		case "welcome:doctor":
			if m.isBusy() {
				return m, nil
			}
			return m, m.runDoctorCmd(sys.DoctorOptions{})
		case "welcome:menu":
			if m.isWriteBusy() {
				m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
				return m, m.clearNoticeLater()
			}
			return m, m.openWelcomeActionMenu()
		case "welcome:help":
			m.toggleHelp()
			return m, nil
		}
		return m, nil
	}

	switch zone {
	case "dash:copy":
		return m, m.copySubscriptionFromDashboard()
	case "dash:sub":
		m.switchActiveTab(viewSubscription)
		return m, nil
	case "dash:preset":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openQuickPresetMenu()
	case "dash:reload":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.reloadCoreCmd()
	case "dash:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openDashboardActionMenu()
	case "dash:doctor":
		if m.isBusy() {
			return m, nil
		}
		return m, m.runDoctorCmd(sys.DoctorOptions{})
	}
	return m, nil
}

func (m Model) handleProtocolsClick(zone string, isDouble bool) (tea.Model, tea.Cmd) {
	if idx, ok := parseIndexedZone(zone, "proto:row:"); ok {
		if idx < len(m.protocols) {
			m.protoCursor = idx
			if isDouble {
				if m.isWriteBusy() {
					m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
					return m, m.clearNoticeLater()
				}
				return m, m.openProtocolActionMenu(m.protocols[idx])
			}
		}
		return m, nil
	}
	switch zone {
	case "proto:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		if len(m.protocols) > 0 {
			return m, m.openProtocolActionMenu(m.protocols[safeIndex(m.protoCursor, len(m.protocols))])
		}
	case "proto:toggle":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.toggleSelectedProtocol()
	case "proto:edit":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		if len(m.protocols) > 0 {
			return m, m.openProtoEditForm(m.protocols[safeIndex(m.protoCursor, len(m.protocols))])
		}
	case "proto:randport":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		if len(m.protocols) > 0 {
			return m, m.randomPortSelectedProtocol(m.protocols[safeIndex(m.protoCursor, len(m.protocols))])
		}
	}
	return m, nil
}

func (m Model) handleCertsClick(zone string, isDouble bool) (tea.Model, tea.Cmd) {
	if idx, ok := parseIndexedZone(zone, "cert:row:"); ok {
		if idx < len(m.certs) {
			m.certCursor = idx
			if isDouble {
				if m.isWriteBusy() {
					m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
					return m, m.clearNoticeLater()
				}
				return m, m.openCertActionMenu()
			}
		}
		return m, nil
	}
	switch zone {
	case "cert:add":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCertAddMenu()
	case "cert:bind":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		selectedTag, _ := m.selectedCertTags()
		return m, m.openCertBindForm(selectedTag)
	case "cert:sync":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		_, managedTag := m.selectedCertTags()
		return m, m.openCertSyncForm(managedTag)
	case "cert:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCertActionMenu()
	}
	return m, nil
}

func (m Model) handleRoutingClick(zone string, isDouble bool) (tea.Model, tea.Cmd) {
	if idx, ok := parseIndexedZone(zone, "route:sub:"); ok {
		if idx < int(routeSubCount) {
			m.routeSub = routeSubTab(idx)
			m.routeCursor = 0
			m.pageScroll[m.activeTab] = 0
			m.syncViewports()
		}
		return m, nil
	}
	if strings.HasPrefix(zone, "route:preset:") {
		preset := strings.TrimPrefix(zone, "route:preset:")
		if preset != "" {
			if m.isWriteBusy() {
				m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
				return m, m.clearNoticeLater()
			}
			return m, m.runAction("正在切换分流档位...", "已切换分流档位为 "+displayRoutePreset(preset), true, func(ctx context.Context) error {
				_, err := m.svc.RoutePresetSet(ctx, service.RoutePresetSetOptions{Preset: preset})
				return err
			})
		}
		return m, nil
	}
	if idx, ok := parseIndexedZone(zone, "route:row:"); ok {
		if idx < m.routeListLen() {
			m.routeCursor = idx
			if isDouble {
				if m.isWriteBusy() {
					m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
					return m, m.clearNoticeLater()
				}
				return m, m.openRoutingActionMenu()
			}
		}
		return m, nil
	}
	switch zone {
	case "route:adblock":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.toggleRouteAdblock()
	case "route:final":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.toggleRouteFinalPolicy()
	case "route:ipmode":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openServerNetworkForm()
	case "route:rs:sync":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.runRulesetSync()
	case "route:rs:source":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openRulesetProviderForm()
	case "route:add":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openAddRouteItemForm()
	case "route:warp":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openWARPForm()
	case "route:tunnel":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCloudflaredForm()
	case "route:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openRoutingActionMenu()
	}
	return m, nil
}

func (m Model) handleSubscriptionClick(zone string) (tea.Model, tea.Cmd) {
	if idx, ok := parseIndexedZone(zone, "sub:fmt:"); ok {
		if idx < int(subFmtCount) {
			m.gitlabShowQR = false
			m.subFmt = subFormat(idx)
			m.refreshSubPreview()
		}
		return m, nil
	}
	switch zone {
	case "sub:copy":
		return m, m.copySubscriptionFromSubView()
	case "sub:mode":
		m.cycleSubDeviceMode()
		return m, nil
	case "sub:qr-zoom":
		return m, m.openQRModal()
	case "sub:preset":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openQuickPresetMenu()
	case "sub:push":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.pushSubscriptionFromSubView()
	case "sub:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openSubscriptionActionMenu()
	}
	return m, nil
}

func (m Model) handleCoreClick(zone string) (tea.Model, tea.Cmd) {
	if idx, ok := parseIndexedZone(zone, "core:sub:"); ok {
		if idx < int(coreSubCount) {
			m.coreSub = coreSubTab(idx)
			m.pageScroll[m.activeTab] = 0
			m.syncViewports()
			if m.coreSub == coreSubLogs && m.logContent == "" {
				return m, m.loadCoreLogsCmd()
			}
			if m.coreSub == coreSubState {
				m.refreshOverridePreview()
			}
		}
		return m, nil
	}
	if strings.HasPrefix(zone, "core:logs:lines:") {
		if n, err := strconv.Atoi(strings.TrimPrefix(zone, "core:logs:lines:")); err == nil && n > 0 {
			m.coreSub = coreSubLogs
			m.coreLogsLines = n
			m.pageScroll[m.activeTab] = 0
			m.syncViewports()
			return m, m.loadCoreLogsCmd()
		}
		return m, nil
	}
	switch zone {
	case "core:start":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.runAction("正在启动代理服务...", "代理服务已启动", true, func(ctx context.Context) error {
			_, err := m.svc.CoreStart(ctx)
			return err
		})
	case "core:reload":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.runAction("正在重载代理服务...", "代理服务已重载", true, func(ctx context.Context) error {
			_, err := m.svc.CoreReload(ctx)
			return err
		})
	case "core:restart":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.runAction("正在重启代理服务...", "代理服务已重启", true, func(ctx context.Context) error {
			_, err := m.svc.CoreRestart(ctx)
			return err
		})
	case "core:check":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.runAction("正在执行静态校验...", "配置静态校验通过（零弃用警告）", false, func(ctx context.Context) error {
			return m.svc.CoreCheck(ctx, "")
		})
	case "core:upgrade":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCoreInstallForm()
	case "core:check-update":
		return m, m.runSelfUpdateCheckCmd(selfupdate.CheckOptions{})
	case "core:version-switch":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCoreVersionSwitchForm()
	case "core:logs":
		m.coreSub = coreSubLogs
		m.pageScroll[m.activeTab] = 0
		m.syncViewports()
		return m, m.loadCoreLogsCmd()
	case "core:logs:wrap":
		m.logRawMode = !m.logRawMode
		m.applyLogViewportContent()
		return m, nil
	case "core:api":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCoreAPIForm()
	case "core:export":
		return m, m.openStateExportForm()
	case "core:override":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openOverrideEditForm()
	case "core:menu":
		if m.isWriteBusy() {
			m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
			return m, m.clearNoticeLater()
		}
		return m, m.openCoreActionMenu()
	}
	return m, nil
}
