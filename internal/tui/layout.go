package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var protoDisplayRegistry = protocol.NewRegistry()

// 全局布局断点与结构常量：全应用唯一事实源，禁止各视图硬编码零散魔数。
const (
	minTermWidth            = 40
	minTermHeight           = 16
	sidebarBreakpoint       = 100
	sidebarWidth            = 22
	wideBreakpoint          = 112
	workspaceWideBreakpoint = 88
	paneGap                 = 1
	cardBorderLines         = 2
	cardTitleLines          = 1
	cardChromeLines         = cardBorderLines + cardTitleLines
	cardHorizChrome         = 4 // 左右边框 2 + Padding(0,1) 2
	toolbarGap              = "  "
	defaultMinLeftW         = 22
	defaultMinRightW        = 22
	subLeftRatio            = 0.44
	protoLeftRatio          = 0.58
	certLeftRatio           = 0.56
	coreStateRatio          = 0.46
	dashTopRatio            = 0.50
	dashBottomRatio         = 0.50
	routeProfRatio          = 0.46
	routeRSListRatio        = 0.56
	routeListRatio          = 0.54
	routeTunnelRatio        = 0.50
	coreDetailRatio         = 0.52
	deployStepsRatio        = 0.42
	subFormatBarRows        = 2 // 格式标签行 + 空行
)

// layoutContext 汇总当前帧的终端、画布与可用高度预算，供所有视图与 viewport 共享。
type layoutContext struct {
	termW      int
	termH      int
	contentW   int
	bodyH      int
	isWide     bool
	useSidebar bool
}

func (m Model) layoutContext() layoutContext {
	termW := max(m.width, minTermWidth)
	termH := max(m.height, minTermHeight)
	cw := contentWidth(termW)
	return layoutContext{
		termW:      termW,
		termH:      termH,
		contentW:   cw,
		bodyH:      m.availBodyHeight(),
		isWide:     cw >= wideBreakpoint,
		useSidebar: cw >= sidebarBreakpoint,
	}
}

func contentWidth(w int) int {
	return max(w, minTermWidth)
}

func splitWidths(totalW int, leftRatio float64, minLeft, minRight int) (leftW, rightW int) {
	avail := max(totalW-paneGap, 20)
	if minLeft <= 0 {
		minLeft = defaultMinLeftW
	}
	if minRight <= 0 {
		minRight = defaultMinRightW
	}
	leftW = int(float64(avail) * leftRatio)
	if avail >= minLeft+minRight {
		leftW = min(max(leftW, minLeft), avail-minRight)
	} else {
		leftW = avail / 2
	}
	return leftW, avail - leftW
}

func joinSplit(left, right string) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", paneGap), right)
}

// centerBlock 将内容块在指定宽高中居中（height <= 0 时仅水平居中）。
// 供二维码、空状态卡片、部署成功页与浮层弹窗复用。
func centerBlock(content string, width, height int) string {
	w := max(width, lipgloss.Width(content))
	if height > 0 {
		h := max(height, lipgloss.Height(content))
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, content)
	}
	return lipgloss.PlaceHorizontal(w, lipgloss.Center, content)
}

// paneSpec 描述双栏/堆叠布局中的单张语义卡片。
type paneSpec struct {
	title  string
	body   string
	active bool
}

func paneBodyMaxLines(title string, cardH int) int {
	chrome := cardBorderLines
	if title != "" {
		chrome = cardChromeLines
	}
	return max(cardH-chrome, 1)
}

// renderSplitPanesAt 是全应用统一的自适应分栏原语：
// totalW >= breakpoint 时自动等高左右并排，targetH > 0 时严格锁定总高度并安全裁齐超出正文；
// 否则自动上下堆叠。
func renderSplitPanesAt(t uiTheme, totalW, targetH, breakpoint int, leftRatio float64, left, right paneSpec) string {
	if totalW >= breakpoint {
		leftW, rightW := splitWidths(totalW, leftRatio, 0, 0)
		leftBody := left.body
		rightBody := right.body
		var h int
		if targetH > 0 {
			h = targetH
			leftBody = clampLinesCount(leftBody, paneBodyMaxLines(left.title, h))
			rightBody = clampLinesCount(rightBody, paneBodyMaxLines(right.title, h))
		} else {
			leftNat := lipgloss.Height(t.renderCard(left.title, leftBody, leftW, left.active))
			rightNat := lipgloss.Height(t.renderCard(right.title, rightBody, rightW, right.active))
			h = max(leftNat, rightNat)
		}
		return joinSplit(
			t.renderCardSized(left.title, leftBody, leftW, h, left.active),
			t.renderCardSized(right.title, rightBody, rightW, h, right.active),
		)
	}
	return t.renderCard(left.title, left.body, totalW, left.active) + "\n" +
		t.renderCard(right.title, right.body, totalW, right.active)
}

// renderSplitPanes 使用 wideBreakpoint（112）在一级全幅页面进行自适应左右分栏。
func renderSplitPanes(t uiTheme, totalW, targetH int, leftRatio float64, left, right paneSpec) string {
	return renderSplitPanesAt(t, totalW, targetH, wideBreakpoint, leftRatio, left, right)
}

// renderWorkspaceSplitPanes 使用 workspaceWideBreakpoint（88）在侧边栏右侧主工作区进行自适应左右分栏。
func renderWorkspaceSplitPanes(t uiTheme, totalW, targetH int, leftRatio float64, left, right paneSpec) string {
	return renderSplitPanesAt(t, totalW, targetH, workspaceWideBreakpoint, leftRatio, left, right)
}

// sidebarSpec 描述二级导航工作区（宽屏左侧竖排侧边栏 / 窄屏顶部横排标签条）。
type sidebarSpec struct {
	title       string
	labels      []string
	activeIdx   int
	zonePrefix  string
	sidebarZone string
	actionBtn   string
	actionLabel string
	summary     []string
}

// workspaceMetrics 记录二级导航扣除后的右侧/下方主工作区精确尺寸，供渲染与 syncViewports 共用。
type workspaceMetrics struct {
	useSidebar bool
	barHeight  int
	mainW      int
	mainH      int
}

func estimateSubBarHeight(labels []string, actionLabel string, width int) int {
	leftW := 0
	for i, lbl := range labels {
		if i > 0 {
			leftW++
		}
		// subActive / subIdle 使用 Padding(0, 1)，每项额外占用 2 列。
		leftW += lipgloss.Width(lbl) + 2
	}
	if strings.TrimSpace(actionLabel) == "" {
		return 1
	}
	// btnPrimary / btnSecondary 使用 Padding(0, 1)。
	rightW := lipgloss.Width(actionLabel) + 2
	if leftW+2+rightW <= width {
		return 1
	}
	return 2
}

func sidebarWorkspaceMetrics(ctx layoutContext, labels []string, actionLabel string) workspaceMetrics {
	if ctx.useSidebar {
		mainW := max(ctx.contentW-sidebarWidth-paneGap, 24)
		return workspaceMetrics{
			useSidebar: true,
			barHeight:  0,
			mainW:      mainW,
			mainH:      ctx.bodyH,
		}
	}
	barH := estimateSubBarHeight(labels, actionLabel, ctx.contentW)
	return workspaceMetrics{
		useSidebar: false,
		barHeight:  barH,
		mainW:      ctx.contentW,
		mainH:      max(ctx.bodyH-barH, cardChromeLines+1),
	}
}

// renderSidebarWorkspace 是全应用统一的二级导航原语：
// 宽屏（w >= sidebarBreakpoint）渲染「左侧竖排全高导航栏 + 右侧全高主工作区」，
// 窄屏（w < sidebarBreakpoint）自动切换为「顶部紧凑横排二级标签条 + 下方主工作区」。
func renderSidebarWorkspace(
	t uiTheme,
	zones *hitRegistry,
	ctx layoutContext,
	spec sidebarSpec,
	mainFn func(mainW, mainH int) string,
) string {
	metrics := sidebarWorkspaceMetrics(ctx, spec.labels, spec.actionLabel)
	if !metrics.useSidebar {
		subBar := renderSubTabRow(t, spec.labels, spec.activeIdx, spec.zonePrefix, zones, spec.actionBtn, ctx.contentW)
		actualBarH := lipgloss.Height(subBar)
		mainH := max(ctx.bodyH-actualBarH, cardChromeLines+1)
		mainBody := mainFn(ctx.contentW, mainH)
		return renderPageFrame(subBar, mainBody)
	}

	innerW := max(sidebarWidth-cardHorizChrome, 12)
	topLines := make([]string, 0, len(spec.labels))
	for i, lbl := range spec.labels {
		var row string
		if i == spec.activeIdx {
			txt := padVisualRight(truncateVisual("▸ "+lbl, innerW), innerW)
			row = lipgloss.NewStyle().
				Foreground(t.accentFg).
				Background(t.accentColor).
				Bold(true).
				Render(txt)
		} else {
			txt := padVisualRight(truncateVisual("  "+lbl, innerW), innerW)
			row = t.rowIdle.Render(txt)
		}
		if zones != nil && spec.zonePrefix != "" {
			row = zones.mark(fmt.Sprintf("%s%d", spec.zonePrefix, i), row)
		}
		topLines = append(topLines, row)
	}

	bottomLines := make([]string, 0, len(spec.summary)+3)
	if strings.TrimSpace(spec.actionBtn) != "" || len(spec.summary) > 0 {
		bottomLines = append(bottomLines, t.renderDivider(innerW))
		if strings.TrimSpace(spec.actionBtn) != "" {
			bottomLines = append(bottomLines, spec.actionBtn)
		}
		if len(spec.summary) > 0 {
			for _, s := range spec.summary {
				bottomLines = append(bottomLines, t.muted.Render(truncateVisual(s, innerW)))
			}
		}
	}

	chromeLines := cardBorderLines
	if spec.title != "" {
		chromeLines = cardChromeLines
	}
	innerH := max(ctx.bodyH-chromeLines, len(topLines)+len(bottomLines))
	spacerH := max(innerH-len(topLines)-len(bottomLines), 0)
	var sideLines []string
	sideLines = append(sideLines, topLines...)
	for range spacerH {
		sideLines = append(sideLines, "")
	}
	sideLines = append(sideLines, bottomLines...)
	sideContent := clampLinesCount(strings.Join(sideLines, "\n"), max(ctx.bodyH-chromeLines, 1))

	sidebar := t.renderCardSized(spec.title, sideContent, sidebarWidth, ctx.bodyH, false)
	if zones != nil && spec.sidebarZone != "" {
		sidebar = zones.mark(spec.sidebarZone, sidebar)
	}

	mainBody := mainFn(metrics.mainW, metrics.mainH)
	return joinSplit(sidebar, mainBody)
}

// renderSubTabRow 统一生成带鼠标热区与右对齐动作按钮的二级子导航栏。
func renderSubTabRow(t uiTheme, labels []string, activeIdx int, zonePrefix string, zones *hitRegistry, rightAction string, width int) string {
	items := make([]string, 0, len(labels))
	for i, lbl := range labels {
		var pill string
		if i == activeIdx {
			pill = t.subActive.Render(lbl)
		} else {
			pill = t.subIdle.Render(lbl)
		}
		if zones != nil && zonePrefix != "" {
			pill = zones.mark(fmt.Sprintf("%s%d", zonePrefix, i), pill)
		}
		items = append(items, pill)
	}
	return t.renderSubTabBar(items, activeIdx, rightAction, width)
}

// renderPageFrame 统一组装二级子导航栏与主内容区。
func renderPageFrame(subTabBar, body string) string {
	if strings.TrimSpace(subTabBar) == "" {
		return body
	}
	return subTabBar + "\n" + body
}

// renderToolbar 以统一间距横向排列胶囊按钮。
func renderToolbar(btns ...string) string {
	kept := make([]string, 0, len(btns))
	for _, b := range btns {
		if strings.TrimSpace(b) != "" {
			kept = append(kept, b)
		}
	}
	return strings.Join(kept, toolbarGap)
}

// renderToolbarWrap 按视觉列宽以按钮为原子单位自动折行排列 L1 胶囊按钮，
// 避免窄屏截断按钮文字或拆断私有 CSI 鼠标热区标记。
func renderToolbarWrap(maxW int, btns ...string) string {
	kept := make([]string, 0, len(btns))
	for _, b := range btns {
		if strings.TrimSpace(b) != "" {
			kept = append(kept, b)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	if maxW <= 0 {
		return strings.Join(kept, toolbarGap)
	}
	gapW := lipgloss.Width(toolbarGap)
	var lines []string
	cur := ""
	curW := 0
	for _, b := range kept {
		bw := lipgloss.Width(b)
		if cur == "" {
			cur = b
			curW = bw
			continue
		}
		if curW+gapW+bw > maxW {
			lines = append(lines, cur)
			cur = b
			curW = bw
			continue
		}
		cur += toolbarGap + b
		curW += gapW + bw
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return strings.Join(lines, "\n")
}

// displayRoutingTierSummary 汇总当前客户端分流档位与去广告状态（仪表盘与订阅页共用）。
func displayRoutingTierSummary(preset string, blockAds bool) string {
	ad := "关"
	if blockAds {
		ad = "开"
	}
	return fmt.Sprintf("%s · 去广告:%s", displayRoutePreset(preset), ad)
}

// viewportBoxHeight 根据可用高度与额外卡片内头部行数计算滚动视口高度。
func viewportBoxHeight(availH, extraChromeLines int) int {
	return max(availH-cardChromeLines-extraChromeLines, 2)
}

func viewportContentWidth(paneW int) int {
	return max(paneW-cardHorizChrome, 24)
}

// wrapTextVisual 按终端显示列宽智能软折行（ANSI 安全、CJK 双列安全），
// 优先在英文词边界与 URL 自然分隔符处折行，并遵循中文避头尾标点规则避免孤立标点成行；
// 对超长连续串（Base64/Hex/Token）平滑硬折行且绝不突破容器宽度。
func wrapTextVisual(s string, maxWidth int) string {
	if maxWidth <= 0 || s == "" {
		return s
	}
	inLines := strings.Split(s, "\n")
	out := make([]string, 0, len(inLines))
	for _, line := range inLines {
		if lipgloss.Width(line) <= maxWidth {
			out = append(out, line)
			continue
		}
		out = append(out, wrapLineVisual(line, maxWidth)...)
	}
	return strings.Join(out, "\n")
}

type wrapToken struct {
	text string
	isWS bool
}

func readANSISequence(s string, i int) int {
	if i+1 >= len(s) || s[i] != '\x1b' || s[i+1] != '[' {
		return i
	}
	j := i + 2
	for j < len(s) {
		b := s[j]
		j++
		if b >= 0x40 && b <= 0x7e {
			return j
		}
	}
	return len(s)
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') ||
		r == '-' || r == '_' || r == '.' || r == '+' || r == '\''
}

func isKinsokuLineStart(r rune) bool {
	switch r {
	case '。', '，', '、', '；', '：', '！', '？',
		'）', '】', '》', '」', '”', '’', '』', '〕', '〉',
		')', ']', '}', '!':
		return true
	default:
		return false
	}
}

func isKinsokuLineEnd(r rune) bool {
	switch r {
	case '（', '【', '《', '「', '“', '‘', '『', '〔', '〈':
		return true
	default:
		return false
	}
}

func isTrailingBreakDelim(r rune) bool {
	switch r {
	case '/', ',', ':', ';', '=', '@':
		return true
	default:
		return false
	}
}

func isLeadingBreakDelim(r rune) bool {
	switch r {
	case '?', '&', '#':
		return true
	default:
		return false
	}
}

func tokenizeWrapLine(line string) []wrapToken {
	raw := make([]wrapToken, 0, 16)
	var pendingANSI strings.Builder
	var cur strings.Builder

	flush := func(isWS bool) {
		if cur.Len() == 0 {
			return
		}
		raw = append(raw, wrapToken{text: cur.String(), isWS: isWS})
		cur.Reset()
	}

	i := 0
	for i < len(line) {
		if line[i] == '\x1b' {
			if end := readANSISequence(line, i); end > i {
				pendingANSI.WriteString(line[i:end])
				i = end
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		if pendingANSI.Len() > 0 {
			cur.WriteString(pendingANSI.String())
			pendingANSI.Reset()
		}

		// 空白序列作为独立 token，保留行首缩进、便于折行处丢弃冗余空白。
		if r == ' ' || r == '\t' {
			flush(false)
			for i < len(line) {
				nr, nsize := utf8.DecodeRuneInString(line[i:])
				if nr != ' ' && nr != '\t' {
					break
				}
				cur.WriteString(line[i : i+nsize])
				i += nsize
			}
			flush(true)
			continue
		}

		// URL 协议头分隔符 "://" 与前导词保持一体。
		if r == ':' && strings.HasPrefix(line[i:], "://") {
			cur.WriteString("://")
			i += 3
			flush(false)
			continue
		}

		if isLeadingBreakDelim(r) {
			flush(false)
			cur.WriteRune(r)
			i += size
			continue
		}

		if isASCIIWordRune(r) {
			cur.WriteRune(r)
			i += size
			for i < len(line) {
				if line[i] == '\x1b' {
					if end := readANSISequence(line, i); end > i {
						cur.WriteString(line[i:end])
						i = end
						continue
					}
				}
				nr, nsize := utf8.DecodeRuneInString(line[i:])
				if nr == ':' && strings.HasPrefix(line[i:], "://") {
					cur.WriteString("://")
					i += 3
					break
				}
				if isASCIIWordRune(nr) {
					cur.WriteRune(nr)
					i += nsize
					continue
				}
				if isTrailingBreakDelim(nr) || isKinsokuLineStart(nr) {
					cur.WriteRune(nr)
					i += nsize
					if isTrailingBreakDelim(nr) {
						break
					}
					continue
				}
				break
			}
			flush(false)
			continue
		}

		cur.WriteRune(r)
		i += size
		// 避尾开括号暂不 flush，使其与下一字符/单词保持同行。
		if !isKinsokuLineEnd(r) {
			flush(false)
		}
	}

	if pendingANSI.Len() > 0 {
		if cur.Len() > 0 {
			cur.WriteString(pendingANSI.String())
			flush(false)
		} else if len(raw) > 0 {
			raw[len(raw)-1].text += pendingANSI.String()
		} else {
			raw = append(raw, wrapToken{text: pendingANSI.String()})
		}
	} else {
		flush(false)
	}

	// 二次归并中文避头标点到前一非空白 token，并把避尾开括号归并到后一非空白 token。
	merged := make([]wrapToken, 0, len(raw))
	for idx := 0; idx < len(raw); idx++ {
		tok := raw[idx]
		if !tok.isWS && tok.text != "" {
			first, _ := utf8.DecodeRuneInString(stripLeadingANSI(tok.text))
			if isKinsokuLineStart(first) && len(merged) > 0 && !merged[len(merged)-1].isWS {
				merged[len(merged)-1].text += tok.text
				continue
			}
		}
		merged = append(merged, tok)
	}
	return merged
}

func stripLeadingANSI(s string) string {
	i := 0
	for i < len(s) && s[i] == '\x1b' {
		end := readANSISequence(s, i)
		if end == i {
			break
		}
		i = end
	}
	return s[i:]
}

func wrapLineVisual(line string, maxWidth int) []string {
	tokens := tokenizeWrapLine(line)
	var (
		out      []string
		b        strings.Builder
		curW     int
		wrapped  bool
		lastIsWS bool
	)

	flush := func() {
		s := strings.TrimRight(b.String(), " \t")
		out = append(out, s)
		b.Reset()
		curW = 0
		lastIsWS = false
		wrapped = true
	}

	emitHard := func(s string) {
		var pendingANSI strings.Builder
		for i := 0; i < len(s); {
			if s[i] == '\x1b' {
				if end := readANSISequence(s, i); end > i {
					pendingANSI.WriteString(s[i:end])
					i = end
					continue
				}
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			chunk := s[i : i+size]
			rw := lipgloss.Width(chunk)
			if curW > 0 && curW+rw > maxWidth {
				flush()
			}
			if pendingANSI.Len() > 0 {
				b.WriteString(pendingANSI.String())
				pendingANSI.Reset()
			}
			b.WriteRune(r)
			curW += rw
			lastIsWS = r == ' ' || r == '\t'
			i += size
		}
		if pendingANSI.Len() > 0 {
			b.WriteString(pendingANSI.String())
		}
	}

	for _, tok := range tokens {
		tw := lipgloss.Width(tok.text)
		if curW == 0 && wrapped && tok.isWS {
			continue
		}
		if curW > 0 && curW+tw > maxWidth {
			if tok.isWS {
				flush()
				continue
			}
			// 完整词或避头合并单元能装进整行时整块下移，避免断词和孤立标点。
			if tw <= maxWidth {
				flush()
			} else {
				// 超长连续串（Base64/Hex/长 token）：剩余空间过窄时先换行再硬折行。
				if maxWidth-curW < 4 && curW >= maxWidth/2 {
					flush()
				}
				emitHard(tok.text)
				continue
			}
		}
		if tw > maxWidth {
			emitHard(tok.text)
			continue
		}
		b.WriteString(tok.text)
		curW += tw
		lastIsWS = tok.isWS
	}

	if b.Len() > 0 || len(out) == 0 {
		s := b.String()
		if wrapped && lastIsWS {
			s = strings.TrimRight(s, " \t")
		}
		out = append(out, s)
	}
	return out
}

// clampLinesCount 将渲染文本限制在 maxLines 行以内，防止溢出遮挡底栏。
func clampLinesCount(s string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[:maxLines], "\n")
}

// padLinesHeight 将文本规范化为精确 targetLines 行（不足补空行，超出用 clampLinesCount 裁齐）。
func padLinesHeight(s string, targetLines int) string {
	if targetLines <= 0 {
		return ""
	}
	clamped := clampLinesCount(s, targetLines)
	lines := strings.Split(clamped, "\n")
	if len(lines) < targetLines {
		return clamped + strings.Repeat("\n", targetLines-len(lines))
	}
	return clamped
}

// scrollWindowOptions 控制统一垂直滚动视口的行为（页面堆叠态、长表单、帮助浮层共用）。
type scrollWindowOptions struct {
	reserveIndicators bool   // true 时在溢出期间预留上下提示槽位，避免浮层滚动时高度跳动
	singleBottomBar   bool   // true 时仅在底部固定 1 行滚动状态条（用于一级页面堆叠态）
	topHint           string // 上方仍有内容时的提示文案
	bottomHint        string // 下方仍有内容时的提示模板（可包含 %d 百分比）
	maxWidth          int    // 提示行最大视觉列宽
	mutedStyle        lipgloss.Style
}

type scrollWindowResult struct {
	content      string
	offset       int
	visibleLines int
	totalLines   int
	maxOffset    int
	scrollable   bool
}

// sliceScrollWindow 是全应用统一的垂直滚动裁剪原语。
// 依赖 hitRegistry.mark 逐行插入零宽标记的不变量，按行切片后绝不会撕裂热区标记，
// 且滚出视口的行不会进入 scanAndStrip，天然避免错点不可见控件。
func sliceScrollWindow(content string, offset, availH int, opts scrollWindowOptions) scrollWindowResult {
	if availH <= 0 {
		return scrollWindowResult{}
	}
	lines := strings.Split(content, "\n")
	total := len(lines)
	if total <= availH {
		return scrollWindowResult{
			content:      content,
			offset:       0,
			visibleLines: total,
			totalLines:   total,
			maxOffset:    0,
			scrollable:   false,
		}
	}

	if opts.singleBottomBar {
		visH := max(availH-1, 1)
		maxOff := max(total-visH, 0)
		off := min(max(offset, 0), maxOff)
		end := min(off+visH, total)
		pct := end * 100 / total
		var bar string
		switch {
		case off == 0:
			bar = fmt.Sprintf("  ↓ 下方还有内容 · PgDn/滚轮 滚动 (%d%%)", pct)
		case end >= total:
			bar = fmt.Sprintf("  ↑ 已到底部 · PgUp/滚轮 返回 (%d%%)", pct)
		default:
			bar = fmt.Sprintf("  ↑/↓ 滚动页面 · PgUp/PgDn (%d%%)", pct)
		}
		if opts.maxWidth > 0 {
			bar = truncateVisual(bar, opts.maxWidth)
		}
		sliced := make([]string, 0, visH+1)
		sliced = append(sliced, lines[off:end]...)
		sliced = append(sliced, opts.mutedStyle.Render(bar))
		return scrollWindowResult{
			content:      strings.Join(sliced, "\n"),
			offset:       off,
			visibleLines: visH,
			totalLines:   total,
			maxOffset:    maxOff,
			scrollable:   true,
		}
	}

	// 浮层模式（长表单 / 帮助页）：溢出时预留上下提示槽位，极矮屏保底至少 1 行正文。
	indLines := 2
	if availH <= 2 {
		indLines = max(availH-1, 0)
	}
	visH := max(availH-indLines, 1)
	maxOff := max(total-visH, 0)
	off := min(max(offset, 0), maxOff)
	end := min(off+visH, total)
	pct := end * 100 / total

	topHint := opts.topHint
	if topHint == "" {
		topHint = "  ↑ 上方还有内容"
	}
	botHint := opts.bottomHint
	if botHint == "" {
		botHint = fmt.Sprintf("  ↓ 下方还有内容 (%d%%)", pct)
	} else if strings.Contains(botHint, "%d") {
		botHint = fmt.Sprintf(botHint, pct)
	}
	if opts.maxWidth > 0 {
		topHint = truncateVisual(topHint, opts.maxWidth)
		botHint = truncateVisual(botHint, opts.maxWidth)
	}

	out := make([]string, 0, visH+indLines)
	if indLines >= 2 {
		if off > 0 {
			out = append(out, opts.mutedStyle.Render(topHint))
		} else {
			out = append(out, "")
		}
	}
	out = append(out, lines[off:end]...)
	if indLines >= 1 {
		if end < total {
			out = append(out, opts.mutedStyle.Render(botHint))
		} else if off > 0 && indLines == 1 {
			out = append(out, opts.mutedStyle.Render(topHint))
		} else if opts.reserveIndicators {
			out = append(out, opts.mutedStyle.Render("  ✓ 已到底部 (100%)"))
		}
	}
	return scrollWindowResult{
		content:      strings.Join(out, "\n"),
		offset:       off,
		visibleLines: visH,
		totalLines:   total,
		maxOffset:    maxOff,
		scrollable:   true,
	}
}

// pinBottomInCard 按实际渲染行数将底部内容贴合卡片内框底边，防止折行元素导致总高度溢出 1~2 行。
func pinBottomInCard(topBody, bottomBody string, cardH int, hasTitle bool) string {
	chrome := cardBorderLines
	if hasTitle {
		chrome = cardChromeLines
	}
	innerH := max(cardH-chrome, 2)
	topH := 0
	if topBody != "" {
		topH = lipgloss.Height(topBody)
	}
	botH := 0
	if bottomBody != "" {
		botH = lipgloss.Height(bottomBody)
	}
	spacer := max(innerH-topH-botH, 0)
	if topBody == "" {
		return bottomBody
	}
	if bottomBody == "" {
		return topBody
	}
	return topBody + strings.Repeat("\n", spacer+1) + bottomBody
}

// measureLabelColWidth 计算两列清单左侧标签列显示宽度，并约束在 [minW, maxW]。
func measureLabelColWidth(labels []string, minW, maxW int) int {
	colW := minW
	for _, l := range labels {
		if lw := lipgloss.Width(l); lw > colW {
			colW = lw
		}
	}
	if maxW > 0 && colW > maxW {
		colW = maxW
	}
	return colW
}

// alignTwoColumn 使用显示列宽对齐两列文案（动作菜单与帮助页共用）。
func alignTwoColumn(label, sep, desc string, colW int) string {
	return padVisualRight(truncateVisual(label, colW), colW) + sep + desc
}

// 集中式中文语义映射表：统一消除各视图中的裸英文枚举。

func displayProtocolGroup(g string) string {
	switch strings.ToLower(strings.TrimSpace(g)) {
	case "primary":
		return "主力"
	case "extension":
		return "扩展"
	default:
		return orDash(g)
	}
}

func displayCertRef(ref string) string {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "-"
	}
	if trimmed == "self_signed" {
		return "内置自签"
	}
	return trimmed
}

func displayTransport(tr string) string {
	switch strings.ToLower(strings.TrimSpace(tr)) {
	case "both":
		return "TCP+UDP"
	case "tcp":
		return "TCP"
	case "udp":
		return "UDP"
	default:
		return orDash(tr)
	}
}

func displayIPMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		return "跟随全局"
	case state.OutputIPModeAuto:
		return "自适应 (auto)"
	case state.OutputIPModeV4:
		return "仅 IPv4"
	case state.OutputIPModeV6:
		return "仅 IPv6"
	case state.OutputIPModeBoth:
		return "双栈分离"
	default:
		return mode
	}
}

func displayOutputIPMode(raw string) string {
	switch state.NormalizeOutputIPMode(raw) {
	case state.OutputIPModeAuto:
		return "自适应 (auto)"
	case state.OutputIPModeV4:
		return "仅 IPv4 (v4)"
	case state.OutputIPModeV6:
		return "仅 IPv6 (v6)"
	case state.OutputIPModeBoth:
		return "双栈分离 (both)"
	default:
		if strings.TrimSpace(raw) == "" {
			return "自适应 (auto)"
		}
		return raw
	}
}

func displayClientIPv6Mode(raw string) string {
	switch state.NormalizeClientIPv6Mode(raw) {
	case state.ClientIPv6Auto:
		return "自适应 (auto)"
	case state.ClientIPv6True:
		return "启用 (true)"
	case state.ClientIPv6False:
		return "禁用 (false)"
	default:
		return orDash(raw)
	}
}

func displayIPStrategy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "prefer_ipv4":
		return "IPv4 优先"
	case "prefer_ipv6":
		return "IPv6 优先"
	case "ipv4_only":
		return "仅 IPv4"
	case "ipv6_only":
		return "仅 IPv6"
	default:
		return orDash(s)
	}
}

func displayRoutePreset(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "minimal":
		return "极简 (minimal)"
	case "balanced":
		return "均衡推荐 (balanced)"
	case "full":
		return "精细全分组 (full)"
	default:
		return orDash(p)
	}
}

func displayRoutePolicy(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "direct":
		return "直连 (direct)"
	case "proxy":
		return "代理 (proxy)"
	default:
		return orDash(v)
	}
}

func displayTLSMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "none":
		return "无 TLS (HTTP)"
	case "self_signed":
		return "内置自签 HTTPS"
	case "cert_ref":
		return "绑定证书 HTTPS"
	case "behind_proxy":
		return "反代后端"
	default:
		return orDash(mode)
	}
}

func displayRuleScope(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "both":
		return "双向 (both)"
	case "server":
		return "服务端"
	case "client":
		return "客户端"
	default:
		return orDash(s)
	}
}

// displayBindTarget 复用协议注册表唯一真相源，将内部绑定目标键映射为用户友好的显示名称。
func displayBindTarget(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "-"
	}
	if trimmed == "sub-server" {
		return "订阅服务"
	}
	if d, ok := protoDisplayRegistry.Get(trimmed); ok && strings.TrimSpace(d.DisplayName) != "" {
		return d.DisplayName
	}
	return trimmed
}

func formatBindTargets(targets []string, sep string) string {
	if len(targets) == 0 {
		return "-"
	}
	labels := make([]string, 0, len(targets))
	for _, id := range targets {
		if t := strings.TrimSpace(id); t != "" {
			labels = append(labels, displayBindTarget(t))
		}
	}
	if len(labels) == 0 {
		return "-"
	}
	return strings.Join(labels, sep)
}

// formatOSDisplay 避免 "Ubuntu 26.04.1 LTS" 与 "26.04" 拼接出重复版本号。
func formatOSDisplay(name, version string) string {
	n := strings.TrimSpace(name)
	v := strings.TrimSpace(version)
	if n == "" {
		return orDash(v)
	}
	if v == "" || strings.Contains(strings.ToLower(n), strings.ToLower(v)) {
		return n
	}
	return n + " " + v
}

// formatReservedTriple 将 WireGuard Reserved 三元组渲染为可读格式，全零时标明默认值。
func formatReservedTriple(r [3]int) string {
	if r[0] == 0 && r[1] == 0 && r[2] == 0 {
		return "默认 (0, 0, 0)"
	}
	return fmt.Sprintf("%d, %d, %d", r[0], r[1], r[2])
}
