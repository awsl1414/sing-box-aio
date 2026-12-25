package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

type theme struct {
	accent     lipgloss.Style
	muted      lipgloss.Style
	title      lipgloss.Style
	header     lipgloss.Style
	tabActive  lipgloss.Style
	tabIdle    lipgloss.Style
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

func newTheme() theme {
	cyan := lipgloss.Color("#22D3EE")
	teal := lipgloss.Color("#0D9488")
	green := lipgloss.Color("#34D399")
	amber := lipgloss.Color("#FBBF24")
	red := lipgloss.Color("#F87171")
	blue := lipgloss.Color("#60A5FA")
	fg := lipgloss.Color("#E2E8F0")
	dim := lipgloss.Color("#94A3B8")
	border := lipgloss.Color("#334155")
	darkBg := lipgloss.Color("#0F172A")
	altBg := lipgloss.Color("#1E293B")

	return theme{
		accent:     lipgloss.NewStyle().Foreground(cyan).Bold(true),
		muted:      lipgloss.NewStyle().Foreground(dim),
		title:      lipgloss.NewStyle().Foreground(cyan).Bold(true),
		header:     lipgloss.NewStyle().Background(darkBg).Foreground(fg).Padding(0, 1),
		tabActive:  lipgloss.NewStyle().Foreground(darkBg).Background(cyan).Bold(true).Padding(0, 1),
		tabIdle:    lipgloss.NewStyle().Foreground(dim).Background(altBg).Padding(0, 1),
		subActive:  lipgloss.NewStyle().Foreground(cyan).Bold(true).Underline(true).Padding(0, 1),
		subIdle:    lipgloss.NewStyle().Foreground(dim).Padding(0, 1),
		card:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1),
		cardActive: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cyan).Padding(0, 1),
		cardTitle:  lipgloss.NewStyle().Foreground(cyan).Bold(true),
		footer:     lipgloss.NewStyle().Background(darkBg).Foreground(dim).Padding(0, 1),
		keyHint:    lipgloss.NewStyle().Foreground(cyan).Bold(true),
		keyDesc:    lipgloss.NewStyle().Foreground(dim),
		rowActive:  lipgloss.NewStyle().Background(altBg).Foreground(fg).Bold(true),
		rowIdle:    lipgloss.NewStyle().Foreground(fg),
		tableHead:  lipgloss.NewStyle().Foreground(dim).Bold(true),
		okText:     lipgloss.NewStyle().Foreground(green).Bold(true),
		warnText:   lipgloss.NewStyle().Foreground(amber).Bold(true),
		errText:    lipgloss.NewStyle().Foreground(red).Bold(true),
		infoText:   lipgloss.NewStyle().Foreground(blue).Bold(true),
		bannerOK:   lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(green).Foreground(green).Padding(0, 1),
		bannerWarn: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(amber).Foreground(amber).Padding(0, 1),
		bannerErr:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(red).Foreground(red).Padding(0, 1),
		badgeRun:   lipgloss.NewStyle().Foreground(darkBg).Background(green).Bold(true).Padding(0, 1),
		badgeStop:  lipgloss.NewStyle().Foreground(darkBg).Background(dim).Bold(true).Padding(0, 1),
		badgeWarn:  lipgloss.NewStyle().Foreground(darkBg).Background(amber).Bold(true).Padding(0, 1),
		badgeErr:   lipgloss.NewStyle().Foreground(darkBg).Background(red).Bold(true).Padding(0, 1),
		badgeInfo:  lipgloss.NewStyle().Foreground(darkBg).Background(teal).Bold(true).Padding(0, 1),
		modal:      lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(cyan).Padding(1, 2),
	}
}

func (t theme) statusBadge(kind, label string) string {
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

func (t theme) renderCard(title, body string, width int, active bool) string {
	style := t.card
	if active {
		style = t.cardActive
	}
	innerWidth := max(width-4, 10)
	var content strings.Builder
	if title != "" {
		content.WriteString(t.cardTitle.Render(title))
		content.WriteByte('\n')
	}
	content.WriteString(body)
	return style.Width(max(width-2, 14)).MaxWidth(max(width, 16)).Render(clampLinesWidth(content.String(), innerWidth))
}

func (t theme) kv(key, val string) string {
	return fmt.Sprintf("%s %s", t.muted.Render(key+":"), val)
}

func (t theme) hint(k, desc string) string {
	return t.keyHint.Render(k) + " " + t.keyDesc.Render(desc)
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

// truncateVisual 按显示列宽截断纯文本，避免破坏 UTF-8 多字节字符；含 ANSI 序列时直接返回以免切断转义码。
func truncateVisual(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if strings.ContainsRune(s, '\x1b') {
		return s
	}
	if lipgloss.Width(s) <= maxWidth {
		return s
	}
	if maxWidth <= 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if w+rw > maxWidth-1 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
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

func boolBadge(t theme, on bool, onText, offText string) string {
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
