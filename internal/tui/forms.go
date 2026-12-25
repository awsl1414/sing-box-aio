package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

type activeForm struct {
	title    string
	hint     string
	form     *huh.Form
	onSubmit func() tea.Cmd
}

func newActiveForm(title, hint string, width int, onSubmit func() tea.Cmd, groups ...*huh.Group) *activeForm {
	fw := min(max(width-12, 48), 90)
	f := huh.NewForm(groups...).
		WithWidth(fw).
		WithShowHelp(true).
		WithShowErrors(true).
		WithTheme(huh.ThemeFunc(huh.ThemeCharm))
	return &activeForm{
		title:    title,
		hint:     hint,
		form:     f,
		onSubmit: onSubmit,
	}
}

func (a *activeForm) init() tea.Cmd {
	if a == nil || a.form == nil {
		return nil
	}
	return a.form.Init()
}

func (m *Model) openForm(af *activeForm) tea.Cmd {
	if af == nil {
		return nil
	}
	m.form = af
	return af.init()
}

func (m *Model) updateForm(msg tea.Msg) tea.Cmd {
	if m.form == nil {
		return nil
	}
	if kp, ok := msg.(tea.KeyPressMsg); ok {
		if kp.String() == "esc" {
			m.form = nil
			m.setNotice(noticeNone, "")
			return nil
		}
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
			return submit()
		}
		return cmd
	case huh.StateAborted:
		m.form = nil
		return cmd
	default:
		return cmd
	}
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
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return fmt.Errorf("JSON 对象解析失败: %w", err)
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
