package tui

import (
	"fmt"
	"image/color"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

type uiTheme struct {
	isDark bool

	accentColor  color.Color
	accentFg     color.Color
	fgColor      color.Color
	mutedColor   color.Color
	borderColor  color.Color
	surfaceColor color.Color
	okColor      color.Color
	warnColor    color.Color
	errColor     color.Color

	accent     lipgloss.Style
	muted      lipgloss.Style
	title      lipgloss.Style
	header     lipgloss.Style
	divider    lipgloss.Style
	tabActive  lipgloss.Style
	tabIdle    lipgloss.Style
	tabDim     lipgloss.Style
	subActive  lipgloss.Style
	subIdle    lipgloss.Style
	card       lipgloss.Style
	cardActive lipgloss.Style
	cardTitle  lipgloss.Style
	footer     lipgloss.Style
	keyHint    lipgloss.Style
	keyDesc    lipgloss.Style
	rowActive  lipgloss.Style
	rowIdle    lipgloss.Style
	tableHead  lipgloss.Style
	okText     lipgloss.Style
	warnText   lipgloss.Style
	errText    lipgloss.Style
	infoText   lipgloss.Style
	bannerOK   lipgloss.Style
	bannerWarn lipgloss.Style
	bannerErr  lipgloss.Style
	badgeRun   lipgloss.Style
	badgeStop  lipgloss.Style
	badgeWarn  lipgloss.Style
	badgeErr   lipgloss.Style
	badgeInfo  lipgloss.Style
	modal      lipgloss.Style
}

// detectDefaultDarkBg 在启动期尚未收到 OSC 11 响应时从 COLORFGBG 推断极性；
// 未设置或无法解析时缺省返回 true（深色主题），适配主流深底 SSH 终端。
func detectDefaultDarkBg() bool {
	return detectDarkBgFromEnv(os.Getenv("COLORFGBG"))
}

func detectDarkBgFromEnv(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return true
	}
	parts := strings.Split(trimmed, ";")
	bgRaw := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(parts[i]); s != "" {
			bgRaw = s
			break
		}
	}
	if bgRaw == "" {
		return true
	}
	bg, err := strconv.Atoi(bgRaw)
	if err != nil {
		return true
	}
	// 标准 16 色 ANSI 索引：0..6 与 8 为深底，7 与 9..15 为浅底。
	return (bg >= 0 && bg <= 6) || bg == 8
}

func newTheme(isDark bool) uiTheme {
	lightDark := lipgloss.LightDark(isDark)

	accent := lightDark(lipgloss.Color("#0E7490"), lipgloss.Color("#22D3EE"))
	accentFg := lightDark(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F172A"))
	fg := lightDark(lipgloss.Color("#0F172A"), lipgloss.Color("#E2E8F0"))
	muted := lightDark(lipgloss.Color("#475569"), lipgloss.Color("#94A3B8"))
	tabIdleFg := lightDark(lipgloss.Color("#475569"), lipgloss.Color("#CBD5E1"))
	border := lightDark(lipgloss.Color("#94A3B8"), lipgloss.Color("#475569"))
	surface := lightDark(lipgloss.Color("#E2E8F0"), lipgloss.Color("#334155"))
	okColor := lightDark(lipgloss.Color("#047857"), lipgloss.Color("#34D399"))
	warnColor := lightDark(lipgloss.Color("#B45309"), lipgloss.Color("#FBBF24"))
	errColor := lightDark(lipgloss.Color("#B91C1C"), lipgloss.Color("#F87171"))
	infoColor := lightDark(lipgloss.Color("#0369A1"), lipgloss.Color("#60A5FA"))
	badgeFgOnSolid := lightDark(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F172A"))

	// header / footer / rowActive 严禁设置跨全行 Background，避免内层 \x1b[0m 冲掉外层背景形成黑条。
	return uiTheme{
		isDark:       isDark,
		accentColor:  accent,
		accentFg:     accentFg,
		fgColor:      fg,
		mutedColor:   muted,
		borderColor:  border,
		surfaceColor: surface,
		okColor:      okColor,
		warnColor:    warnColor,
		errColor:     errColor,

		accent:     lipgloss.NewStyle().Foreground(accent).Bold(true),
		muted:      lipgloss.NewStyle().Foreground(muted),
		title:      lipgloss.NewStyle().Foreground(accent).Bold(true),
		header:     lipgloss.NewStyle().Foreground(fg),
		divider:    lipgloss.NewStyle().Foreground(border),
		tabActive:  lipgloss.NewStyle().Foreground(accentFg).Background(accent).Bold(true).Padding(0, 1),
		tabIdle:    lipgloss.NewStyle().Foreground(tabIdleFg).Padding(0, 1),
		tabDim:     lipgloss.NewStyle().Foreground(border).Padding(0, 1),
		subActive:  lipgloss.NewStyle().Foreground(accent).Bold(true).Underline(true).Padding(0, 1),
		subIdle:    lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
		card:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1),
		cardActive: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1),
		cardTitle:  lipgloss.NewStyle().Foreground(accent).Bold(true),
		footer:     lipgloss.NewStyle().Foreground(muted),
		keyHint:    lipgloss.NewStyle().Foreground(accent).Bold(true),
		keyDesc:    lipgloss.NewStyle().Foreground(muted),
		rowActive:  lipgloss.NewStyle().Foreground(accent).Bold(true),
		rowIdle:    lipgloss.NewStyle().Foreground(fg),
		tableHead:  lipgloss.NewStyle().Foreground(muted).Bold(true),
		okText:     lipgloss.NewStyle().Foreground(okColor).Bold(true),
		warnText:   lipgloss.NewStyle().Foreground(warnColor).Bold(true),
		errText:    lipgloss.NewStyle().Foreground(errColor).Bold(true),
		infoText:   lipgloss.NewStyle().Foreground(infoColor).Bold(true),
		bannerOK:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(okColor).Foreground(okColor).Padding(0, 1),
		bannerWarn: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(warnColor).Foreground(warnColor).Padding(0, 1),
		bannerErr:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(errColor).Foreground(errColor).Padding(0, 1),
		badgeRun:   lipgloss.NewStyle().Foreground(badgeFgOnSolid).Background(okColor).Bold(true).Padding(0, 1),
		badgeStop:  lipgloss.NewStyle().Foreground(fg).Background(surface).Bold(true).Padding(0, 1),
		badgeWarn:  lipgloss.NewStyle().Foreground(badgeFgOnSolid).Background(warnColor).Bold(true).Padding(0, 1),
		badgeErr:   lipgloss.NewStyle().Foreground(badgeFgOnSolid).Background(errColor).Bold(true).Padding(0, 1),
		badgeInfo:  lipgloss.NewStyle().Foreground(accentFg).Background(accent).Bold(true).Padding(0, 1),
		modal:      lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(1, 2),
	}
}

// newHuhTheme 替代存在 LightDark(dark, light) 参数反转缺陷的 huh.ThemeCharm，
// 保持浅/深双终端表单与全局青色品牌色板一致且不产生荧光粉按钮。
func newHuhTheme(isDark bool) *huh.Styles {
	s := huh.ThemeBase(isDark)
	lightDark := lipgloss.LightDark(isDark)

	accent := lightDark(lipgloss.Color("#0E7490"), lipgloss.Color("#22D3EE"))
	accentFg := lightDark(lipgloss.Color("#FFFFFF"), lipgloss.Color("#0F172A"))
	fg := lightDark(lipgloss.Color("#0F172A"), lipgloss.Color("#E2E8F0"))
	muted := lightDark(lipgloss.Color("#475569"), lipgloss.Color("#94A3B8"))
	surface := lightDark(lipgloss.Color("#E2E8F0"), lipgloss.Color("#334155"))
	okColor := lightDark(lipgloss.Color("#047857"), lipgloss.Color("#34D399"))
	errColor := lightDark(lipgloss.Color("#B91C1C"), lipgloss.Color("#F87171"))
	blurredSelectedBg := lightDark(lipgloss.Color("#CFFAFE"), lipgloss.Color("#164E63"))
	blurredSelectedFg := lightDark(lipgloss.Color("#0E7490"), lipgloss.Color("#67E8F9"))
	blurredIdleBg := lightDark(lipgloss.Color("#F1F5F9"), lipgloss.Color("#1E293B"))
	blurredIdleFg := lightDark(lipgloss.Color("#64748B"), lipgloss.Color("#94A3B8"))

	s.Focused.Base = s.Focused.Base.BorderForeground(accent)
	s.Focused.Card = s.Focused.Base
	s.Focused.Title = s.Focused.Title.Foreground(accent).Bold(true)
	s.Focused.NoteTitle = s.Focused.NoteTitle.Foreground(accent).Bold(true).MarginBottom(1)
	s.Focused.Directory = s.Focused.Directory.Foreground(accent)
	s.Focused.Description = s.Focused.Description.Foreground(muted)
	s.Focused.ErrorIndicator = s.Focused.ErrorIndicator.Foreground(errColor)
	s.Focused.ErrorMessage = s.Focused.ErrorMessage.Foreground(errColor)

	s.Focused.SelectSelector = lipgloss.NewStyle().Foreground(accent).Bold(true).SetString("▸ ")
	s.Focused.NextIndicator = lipgloss.NewStyle().MarginLeft(1).Foreground(accent).SetString("→")
	s.Focused.PrevIndicator = lipgloss.NewStyle().MarginRight(1).Foreground(accent).SetString("←")
	s.Focused.Option = lipgloss.NewStyle().Foreground(fg)
	s.Focused.MultiSelectSelector = lipgloss.NewStyle().Foreground(accent).Bold(true).SetString("▸ ")
	s.Focused.SelectedOption = lipgloss.NewStyle().Foreground(okColor).Bold(true)
	s.Focused.SelectedPrefix = lipgloss.NewStyle().Foreground(okColor).Bold(true).SetString("✓ ")
	s.Focused.UnselectedOption = lipgloss.NewStyle().Foreground(fg)
	s.Focused.UnselectedPrefix = lipgloss.NewStyle().Foreground(muted).SetString("• ")

	btnBase := lipgloss.NewStyle().Padding(0, 2).MarginRight(2)
	s.Focused.FocusedButton = btnBase.Foreground(accentFg).Background(accent).Bold(true)
	s.Focused.Next = s.Focused.FocusedButton
	s.Focused.BlurredButton = btnBase.Foreground(fg).Background(surface)

	s.Focused.TextInput.Cursor = lipgloss.NewStyle().Foreground(accent)
	s.Focused.TextInput.CursorText = lipgloss.NewStyle().Foreground(fg)
	s.Focused.TextInput.Placeholder = lipgloss.NewStyle().Foreground(muted)
	s.Focused.TextInput.Prompt = lipgloss.NewStyle().Foreground(accent).Bold(true)
	s.Focused.TextInput.Text = lipgloss.NewStyle().Foreground(fg)

	s.Blurred = s.Focused
	s.Blurred.Base = s.Focused.Base.BorderStyle(lipgloss.HiddenBorder())
	s.Blurred.Card = s.Blurred.Base
	s.Blurred.Title = lipgloss.NewStyle().Foreground(muted)
	// 失焦确认框仅以克制浅青标记当前已选值，避免与当前焦点字段争夺视觉重心。
	s.Blurred.FocusedButton = btnBase.Foreground(blurredSelectedFg).Background(blurredSelectedBg).Bold(true)
	s.Blurred.BlurredButton = btnBase.Foreground(blurredIdleFg).Background(blurredIdleBg)
	s.Blurred.Next = s.Blurred.FocusedButton
	s.Blurred.NextIndicator = lipgloss.NewStyle()
	s.Blurred.PrevIndicator = lipgloss.NewStyle()

	s.Group.Title = s.Focused.Title
	s.Group.Description = s.Focused.Description
	return s
}

func (t uiTheme) renderDivider(width int) string {
	return t.divider.Render(strings.Repeat("─", max(width, 1)))
}

func (t uiTheme) statusBadge(kind, label string) string {
	switch kind {
	case "run":
		return t.badgeRun.Render(label)
	case "stop":
		return t.badgeStop.Render(label)
	case "warn":
		return t.badgeWarn.Render(label)
	case "err":
		return t.badgeErr.Render(label)
	default:
		return t.badgeInfo.Render(label)
	}
}

func (t uiTheme) renderCard(title, body string, width int, active bool) string {
	return t.renderCardSized(title, body, width, 0, active)
}

func (t uiTheme) renderCardSized(title, body string, width, minHeight int, active bool) string {
	style := t.card
	if active {
		style = t.cardActive
	}
	targetW := max(width, 16)
	innerWidth := max(targetW-cardHorizChrome, 10)
	var content strings.Builder
	if title != "" {
		content.WriteString(t.cardTitle.Render(title))
		content.WriteByte('\n')
	}
	content.WriteString(body)
	// lipgloss/v2 的 Width/Height 均包含边框与内边距，可直接传目标外框尺寸。
	s := style.Width(targetW).MaxWidth(targetW)
	if minHeight > 0 {
		s = s.Height(minHeight)
	}
	return s.Render(clampLinesWidth(content.String(), innerWidth))
}

func centerPadLabel(label string, minLabelW int) string {
	w := lipgloss.Width(label)
	if w >= minLabelW {
		return label
	}
	pad := minLabelW - w
	left := pad / 2
	right := pad - left
	return strings.Repeat(" ", left) + label + strings.Repeat(" ", right)
}

func (t uiTheme) btnPrimary(label string) string {
	return lipgloss.NewStyle().
		Foreground(t.accentFg).
		Background(t.accentColor).
		Bold(true).
		Padding(0, 1).
		Render(label)
}

func (t uiTheme) btnPrimaryWidth(label string, minLabelW int) string {
	return t.btnPrimary(centerPadLabel(label, minLabelW))
}

func (t uiTheme) btnSecondary(label string) string {
	return lipgloss.NewStyle().
		Foreground(t.fgColor).
		Background(t.surfaceColor).
		Padding(0, 1).
		Render(label)
}

func (t uiTheme) btnSecondaryWidth(label string, minLabelW int) string {
	return t.btnSecondary(centerPadLabel(label, minLabelW))
}

func (t uiTheme) renderSubTabBar(tabs []string, activeIdx int, rightAction string, width int) string {
	items := make([]string, 0, len(tabs))
	for i, raw := range tabs {
		if strings.Contains(raw, hitMarkerOpenPrefix) || strings.Contains(raw, "\x1b[") {
			items = append(items, raw)
			continue
		}
		if i == activeIdx {
			items = append(items, t.subActive.Render(raw))
		} else {
			items = append(items, t.subIdle.Render(raw))
		}
	}
	left := strings.Join(items, " ")
	if strings.TrimSpace(rightAction) == "" {
		return truncateVisual(left, width)
	}
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(rightAction)
	if leftW+2+rightW <= width {
		return left + strings.Repeat(" ", width-leftW-rightW) + rightAction
	}
	return truncateVisual(left, width) + "\n" + rightAction
}

func (t uiTheme) kv(key, val string) string {
	return fmt.Sprintf("%s %s", t.muted.Render(key+":"), val)
}

func (t uiTheme) hint(k, desc string) string {
	return t.keyHint.Render(k) + " " + t.keyDesc.Render(desc)
}

// formatVersionLabel 仅在版本号首字符为 ASCII 数字时补前缀 "v"，避免 dev-202d28c 或已带 v 前缀时重复拼接。
func formatVersionLabel(ver string) string {
	v := strings.TrimSpace(ver)
	if v == "" || v == "-" || strings.EqualFold(v, "dev") {
		return "dev"
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

// padVisualRight 按终端显示列宽右侧补齐空格，修正 CJK 中文字符在 %-Ns 中的对齐错位。
func padVisualRight(s string, width int) string {
	if width <= 0 {
		return s
	}
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func clampLinesWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if lipgloss.Width(line) > maxWidth {
			lines[i] = truncateVisual(line, maxWidth)
		}
	}
	return strings.Join(lines, "\n")
}

// truncateVisual 按显示列宽执行 ANSI-aware 截断：跳过 CSI/OSC 转义序列宽度统计，
// 截断时补省略号并在曾出现 ANSI 序列时追加 \x1b[0m，防止颜色泄漏到后续字符。
func truncateVisual(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxWidth {
		return s
	}
	if maxWidth <= 1 {
		return "…"
	}

	limit := maxWidth - 1
	var b strings.Builder
	visWidth := 0
	sawANSI := false
	truncated := false

	for i := 0; i < len(s); {
		if s[i] == '\x1b' {
			end := scanANSISequence(s, i)
			if end > i {
				b.WriteString(s[i:end])
				sawANSI = true
				i = end
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		rw := lipgloss.Width(s[i : i+size])
		if visWidth+rw > limit {
			truncated = true
			break
		}
		b.WriteRune(r)
		visWidth += rw
		i += size
	}

	if truncated {
		b.WriteRune('…')
		if sawANSI {
			b.WriteString("\x1b[0m")
		}
	}
	return b.String()
}

// scanANSISequence 返回从 start 处开始的 CSI 或 OSC 转义序列结束偏移（不含）。
func scanANSISequence(s string, start int) int {
	if start+1 >= len(s) || s[start] != '\x1b' {
		return start
	}
	switch s[start+1] {
	case '[':
		// CSI 序列：ESC [ [0x20-0x3F]* [0x40-0x7E]
		for j := start + 2; j < len(s); j++ {
			c := s[j]
			if c >= 0x40 && c <= 0x7E {
				return j + 1
			}
			if c < 0x20 || c > 0x3F {
				return j + 1
			}
		}
		return len(s)
	case ']':
		// OSC 序列：ESC ] ... (BEL | ESC \)
		for j := start + 2; j < len(s); j++ {
			if s[j] == '\x07' {
				return j + 1
			}
			if s[j] == '\x1b' && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2
			}
		}
		return len(s)
	default:
		return start + 2
	}
}

func formatBytes(n int64) string {
	const (
		kiB = 1024
		miB = 1024 * kiB
		giB = 1024 * miB
	)
	switch {
	case n >= giB:
		return fmt.Sprintf("%.2f GiB", float64(n)/giB)
	case n >= miB:
		return fmt.Sprintf("%.1f MiB", float64(n)/miB)
	case n >= kiB:
		return fmt.Sprintf("%.1f KiB", float64(n)/kiB)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func boolBadge(t uiTheme, on bool, onText, offText string) string {
	if on {
		return t.statusBadge("run", onText)
	}
	return t.statusBadge("stop", offText)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func safeIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func moveCursor(idx, delta, n int) int {
	if n <= 0 {
		return 0
	}
	next := idx + delta
	if next < 0 {
		return 0
	}
	if next >= n {
		return n - 1
	}
	return next
}
