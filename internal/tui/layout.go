package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// 全局布局断点与结构常量：全应用唯一事实源，禁止各视图硬编码零散魔数。
const (
	minTermWidth     = 40
	minTermHeight    = 16
	maxContentWidth  = 168
	wideBreakpoint   = 112
	paneGap          = 1
	cardBorderLines  = 2
	cardTitleLines   = 1
	cardChromeLines  = cardBorderLines + cardTitleLines
	cardHorizChrome  = 4 // 左右边框 2 + Padding(0,1) 2
	subBarLinesWide  = 1
	subBarLinesTight = 2
	subBarWrapWidth  = 64
	toolbarGap       = "  "
	defaultMinLeftW  = 22
	defaultMinRightW = 22
	subLeftRatio     = 0.42
	protoLeftRatio   = 0.58
	certLeftRatio    = 0.58
	coreStateRatio   = 0.48
	dashTopRatio     = 0.50
	dashBottomRatio  = 0.55
	routeProfRatio   = 0.48
	routeRSListRatio = 0.58
	routeListRatio   = 0.56
	routeTunnelRatio = 0.50
	coreDetailRatio  = 0.52
	subFormatBarRows = 2 // 格式标签行 + 空行
)

// layoutContext 汇总当前帧的终端、画布与可用高度预算，供所有视图与 viewport 共享。
type layoutContext struct {
	termW    int
	termH    int
	contentW int
	bodyH    int
	isWide   bool
}

func (m Model) layoutContext() layoutContext {
	termW := max(m.width, minTermWidth)
	termH := max(m.height, minTermHeight)
	cw := contentWidth(termW)
	return layoutContext{
		termW:    termW,
		termH:    termH,
		contentW: cw,
		bodyH:    m.availBodyHeight(),
		isWide:   cw >= wideBreakpoint,
	}
}

func contentWidth(w int) int {
	if w < minTermWidth {
		return minTermWidth
	}
	return min(w, maxContentWidth)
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

// paneSpec 描述双栏/堆叠布局中的单张语义卡片。
type paneSpec struct {
	title  string
	body   string
	active bool
}

// renderSplitPanes 是全应用统一的自适应分栏原语：
// 宽屏（totalW >= wideBreakpoint）自动等高左右并排，窄屏自动上下堆叠。
func renderSplitPanes(t uiTheme, totalW, minH int, leftRatio float64, left, right paneSpec) string {
	if totalW >= wideBreakpoint {
		leftW, rightW := splitWidths(totalW, leftRatio, 0, 0)
		leftNat := lipgloss.Height(t.renderCard(left.title, left.body, leftW, left.active))
		rightNat := lipgloss.Height(t.renderCard(right.title, right.body, rightW, right.active))
		targetH := max(max(leftNat, rightNat), minH)
		return joinSplit(
			t.renderCardSized(left.title, left.body, leftW, targetH, left.active),
			t.renderCardSized(right.title, right.body, rightW, targetH, right.active),
		)
	}
	return t.renderCard(left.title, left.body, totalW, left.active) + "\n" +
		t.renderCard(right.title, right.body, totalW, right.active)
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

// viewportBoxHeight 根据可用高度与额外卡片内头部行数计算滚动视口高度。
func viewportBoxHeight(availH, extraChromeLines int) int {
	return max(availH-cardChromeLines-extraChromeLines, 2)
}

func viewportContentWidth(paneW int) int {
	return max(paneW-cardHorizChrome, 24)
}

func estimatedSubBarLines(contentW int) int {
	if contentW < subBarWrapWidth {
		return subBarLinesTight
	}
	return subBarLinesWide
}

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
	case "v4":
		return "仅 IPv4"
	case "v6":
		return "仅 IPv6"
	case "both":
		return "双栈分离"
	default:
		return mode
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
