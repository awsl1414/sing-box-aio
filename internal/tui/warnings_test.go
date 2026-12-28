package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
)

func extractActionDoneMsg(t *testing.T, cmd tea.Cmd) actionDoneMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected non-nil cmd")
	}
	msg := cmd()
	switch v := msg.(type) {
	case actionDoneMsg:
		return v
	case tea.BatchMsg:
		for _, sub := range v {
			if sub == nil {
				continue
			}
			if done, ok := sub().(actionDoneMsg); ok {
				return done
			}
		}
	}
	t.Fatalf("did not find actionDoneMsg in cmd output")
	return actionDoneMsg{}
}

func extractLogsLoadedMsg(t *testing.T, cmd tea.Cmd) (logsLoadedMsg, bool) {
	t.Helper()
	if cmd == nil {
		return logsLoadedMsg{}, false
	}
	msg := cmd()
	switch v := msg.(type) {
	case logsLoadedMsg:
		return v, true
	case tea.BatchMsg:
		for _, sub := range v {
			if sub == nil {
				continue
			}
			if lm, ok := sub().(logsLoadedMsg); ok {
				return lm, true
			}
		}
	}
	return logsLoadedMsg{}, false
}

func TestJoinActionWarnings(t *testing.T) {
	cases := []struct {
		name           string
		summary        string
		warnings       []string
		wantText       string
		wantKind       noticeKind
		wantPersistent bool
	}{
		{
			name:           "no warnings",
			summary:        "配置已生效",
			warnings:       nil,
			wantText:       "配置已生效",
			wantKind:       noticeOK,
			wantPersistent: false,
		},
		{
			name:           "only blanks",
			summary:        "配置已生效",
			warnings:       []string{"", "   ", "\t\n"},
			wantText:       "配置已生效",
			wantKind:       noticeOK,
			wantPersistent: false,
		},
		{
			name:           "single warning",
			summary:        "协议已启用",
			warnings:       []string{"检测到 nftables input policy drop"},
			wantText:       "协议已启用（含 1 条告警：检测到 nftables input policy drop）",
			wantKind:       noticeWarn,
			wantPersistent: true,
		},
		{
			name:           "multiple warnings dedup and trim",
			summary:        "配置已应用",
			warnings:       []string{" 告警 A ", "", "告警 B", "告警 A", "  ", "告警 B "},
			wantText:       "配置已应用（含 2 条告警：告警 A；告警 B）",
			wantKind:       noticeWarn,
			wantPersistent: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotText, gotKind, gotPersistent := joinActionWarnings(tc.summary, tc.warnings)
			if gotText != tc.wantText || gotKind != tc.wantKind || gotPersistent != tc.wantPersistent {
				t.Fatalf("got (%q, %v, %v), want (%q, %v, %v)",
					gotText, gotKind, gotPersistent, tc.wantText, tc.wantKind, tc.wantPersistent)
			}
		})
	}
}

func TestPersistentNoticeLifecycleAndEscDismiss(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// 普通 notice 返回定时清除 Cmd。
	m.setNotice(noticeWarn, "普通告警")
	if m.notice.persistent {
		t.Fatal("expected non-persistent notice")
	}
	if cmd := m.clearNoticeLater(); cmd == nil {
		t.Fatal("expected non-nil timer cmd for non-persistent notice")
	}

	// 持久 notice 的 clearNoticeLater 返回 nil，且旧的 clearNoticeMsg 不能误清。
	m.setPersistentNotice(noticeWarn, "nftables policy drop 风险")
	seq := m.noticeSeq
	if !m.notice.persistent {
		t.Fatal("expected persistent notice")
	}
	if cmd := m.clearNoticeLater(); cmd != nil {
		t.Fatal("expected nil cmd from clearNoticeLater for persistent notice")
	}
	m, _ = updateWithCmd(m, clearNoticeMsg{seq: seq})
	if m.notice.kind != noticeWarn || !m.notice.persistent {
		t.Fatalf("clearNoticeMsg must not dismiss persistent notice, got %+v", m.notice)
	}

	// 切换 Tab 也不应清掉持久告警。
	m.switchActiveTab(viewCore)
	if m.notice.kind != noticeWarn || !m.notice.persistent {
		t.Fatalf("switchActiveTab must preserve persistent notice, got %+v", m.notice)
	}

	// 用户按 Esc 可清除持久告警。
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.notice.kind != noticeNone || m.notice.text != "" || m.notice.persistent {
		t.Fatalf("Esc must dismiss persistent notice, got %+v", m.notice)
	}
}

func TestRunApplyActionAndRunActionWarnings(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// runApplyAction: 成功无告警 -> noticeOK, persistent=false。
	cmd := m.runApplyAction("应用中...", "已应用配置", false, func(context.Context) (*service.ApplyResult, error) {
		return &service.ApplyResult{}, nil
	})
	if !m.isWriteBusy() {
		t.Fatal("expected write lock active")
	}
	if _, ok := findSpinnerTick(cmd); !ok {
		t.Fatal("expected spinner.TickMsg from runApplyAction")
	}
	done := extractActionDoneMsg(t, cmd)
	if done.kind != noticeOK || done.persistent || done.summary != "已应用配置" {
		t.Fatalf("unexpected done msg: %+v", done)
	}
	var clearCmd tea.Cmd
	m, clearCmd = updateWithCmd(m, done)
	if m.isWriteBusy() {
		t.Fatal("expected write lock cleared")
	}
	if clearCmd == nil {
		t.Fatal("expected clear timer for non-persistent noticeOK")
	}

	// runApplyAction: 成功带告警 -> 升级为 noticeWarn + persistent=true，不自动清除。
	cmd = m.runApplyAction("应用中...", "已应用配置", false, func(context.Context) (*service.ApplyResult, error) {
		return &service.ApplyResult{
			Warnings: []string{"存在外部 nftables policy drop 基链", "端口 443 未放行"},
		}, nil
	})
	done = extractActionDoneMsg(t, cmd)
	if done.kind != noticeWarn || !done.persistent {
		t.Fatalf("expected persistent noticeWarn, got %+v", done)
	}
	if !strings.Contains(done.summary, "nftables policy drop") || !strings.Contains(done.summary, "含 2 条告警") {
		t.Fatalf("unexpected warning summary: %q", done.summary)
	}
	m, clearCmd = updateWithCmd(m, done)
	if clearCmd != nil {
		t.Fatal("expected nil clear cmd for persistent warning")
	}
	if !m.notice.persistent || m.notice.kind != noticeWarn {
		t.Fatalf("expected model notice persistent warn, got %+v", m.notice)
	}

	// runApplyAction: nil result 安全视为无告警。
	cmd = m.runApplyAction("应用中...", "已完成", false, func(context.Context) (*service.ApplyResult, error) {
		return nil, nil
	})
	done = extractActionDoneMsg(t, cmd)
	if done.kind != noticeOK || done.persistent {
		t.Fatalf("expected noticeOK for nil ApplyResult, got %+v", done)
	}
	m, _ = updateWithCmd(m, done)

	// runActionWarnings: 错误路径 -> noticeErr，不保留 persistent。
	boom := errors.New("模拟失败")
	cmd = m.runActionWarnings("执行中...", "操作名称", false, func(context.Context) ([]string, error) {
		return []string{"应忽略"}, boom
	})
	done = extractActionDoneMsg(t, cmd)
	if done.err == nil || done.kind != noticeErr || done.persistent {
		t.Fatalf("expected non-persistent error msg, got %+v", done)
	}
	m, clearCmd = updateWithCmd(m, done)
	if m.notice.kind != noticeErr || m.notice.persistent || !strings.Contains(m.notice.text, "模拟失败") {
		t.Fatalf("unexpected error notice: %+v", m.notice)
	}
	if clearCmd == nil {
		t.Fatal("expected clear timer for error notice")
	}
}

func TestRenderNoticeBannerWrapAndLayoutHeightBudget(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	longWarn := "检测到宿主机存在外部 nftables inet filter input 链且默认策略为 policy drop，可能阻断新启用协议端口入站流量，请检查对应防火墙放行规则以免节点失联或握手超时。"

	for _, sz := range []struct {
		name   string
		width  int
		height int
	}{
		{"narrow-80x24", 80, 24},
		{"wide-120x36", 120, 36},
	} {
		t.Run(sz.name, func(t *testing.T) {
			m := NewModel(Options{StatePath: statePath, Service: svc})
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.width, Height: sz.height})
			m = loadSnapshot(t, m)

			// 多行告警：最多 3 行，保留关键 policy drop 词与 Esc 关闭提示，且整屏高度不溢出。
			m.setPersistentNotice(noticeWarn, longWarn)
			banner := m.renderNoticeBanner(sz.width)
			bh := lipgloss.Height(banner)
			if bh < 2 || bh > maxAlertNoticeLines {
				t.Fatalf("expected wrapped banner height in [2, %d], got %d:\n%s", maxAlertNoticeLines, bh, stripDesignANSI(banner))
			}
			cleanBanner := stripDesignANSI(banner)
			if !strings.Contains(cleanBanner, "policy drop") {
				t.Fatalf("expected banner to retain 'policy drop': %q", cleanBanner)
			}
			if !strings.Contains(cleanBanner, "Esc 关闭") {
				t.Fatalf("expected persistent banner to retain 'Esc 关闭': %q", cleanBanner)
			}
			if strings.Contains(cleanBanner, "……") {
				t.Fatalf("expected no double ellipsis in truncated banner: %q", cleanBanner)
			}

			layout := stripDesignANSI(m.renderLayout())
			if lh := lipgloss.Height(layout); lh != sz.height {
				t.Fatalf("renderLayout height=%d, want exact terminal height %d", lh, sz.height)
			}
			if !strings.Contains(layout, "F1") {
				t.Fatalf("footer appears pushed out of viewport at %dx%d", sz.width, sz.height)
			}

			// 极长错误告警同样封顶 3 行。
			m.setNotice(noticeErr, strings.Repeat("严重配置错误：", 30))
			errBanner := m.renderNoticeBanner(sz.width)
			if eh := lipgloss.Height(errBanner); eh != maxAlertNoticeLines {
				t.Fatalf("expected err banner capped at %d lines, got %d", maxAlertNoticeLines, eh)
			}
			if lh := lipgloss.Height(stripDesignANSI(m.renderLayout())); lh != sz.height {
				t.Fatalf("renderLayout height with err banner=%d, want %d", lh, sz.height)
			}

			// noticeOK 始终保持单行截断。
			m.setNotice(noticeOK, strings.Repeat("操作完成提示信息很长很长", 10))
			if oh := lipgloss.Height(m.renderNoticeBanner(sz.width)); oh != 1 {
				t.Fatalf("expected noticeOK strictly 1 line, got %d", oh)
			}
		})
	}
}

func TestFixedNoticeSlotZeroJump(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	findBodyTopY := func(view string) int {
		for y, line := range strings.Split(stripDesignANSI(view), "\n") {
			if strings.Contains(line, "╭") {
				return y
			}
		}
		return -1
	}

	for _, sz := range []struct {
		name   string
		width  int
		height int
	}{
		{"narrow-80x24", 80, 24},
		{"wide-120x36", 120, 36},
	} {
		t.Run(sz.name, func(t *testing.T) {
			m := NewModel(Options{StatePath: statePath, Service: svc})
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.width, Height: sz.height})
			m = loadSnapshot(t, m)

			baseH := m.availBodyHeight()
			baseView := stripDesignANSI(m.View().Content)
			baseY := findBodyTopY(baseView)
			if baseY != 3 {
				t.Fatalf("expected base workspace top border at row 3 (header 2 + tab 1), got %d", baseY)
			}
			baseLines := strings.Split(baseView, "\n")
			if !strings.Contains(baseLines[sz.height-2], "───") {
				t.Fatalf("expected footer divider in notice slot when noticeNone, got %q", baseLines[sz.height-2])
			}

			// 触发 1 行成功通知：原地替换底栏分割线槽位，availBodyHeight 与主体顶边 Y 坐标 0 跳变。
			m.setNotice(noticeOK, "已复制订阅链接")
			if gotH := m.availBodyHeight(); gotH != baseH {
				t.Fatalf("1-line notice changed availBodyHeight: %d -> %d", baseH, gotH)
			}
			noticeView := stripDesignANSI(m.View().Content)
			if gotY := findBodyTopY(noticeView); gotY != baseY {
				t.Fatalf("1-line notice shifted workspace top Y: %d -> %d", baseY, gotY)
			}
			noticeLines := strings.Split(noticeView, "\n")
			if !strings.Contains(noticeLines[sz.height-2], "已复制订阅链接") {
				t.Fatalf("expected 1-line notice in footer divider slot (row %d), got %q", sz.height-2, noticeLines[sz.height-2])
			}

			// 自动清除后恢复分割线，仍保持 0 跳变。
			m.clearNotice()
			if gotH := m.availBodyHeight(); gotH != baseH {
				t.Fatalf("clearing notice changed availBodyHeight: %d -> %d", baseH, gotH)
			}
			clearedView := stripDesignANSI(m.View().Content)
			if gotY := findBodyTopY(clearedView); gotY != baseY {
				t.Fatalf("clearing notice shifted workspace top Y: %d -> %d", baseY, gotY)
			}
			if !strings.Contains(strings.Split(clearedView, "\n")[sz.height-2], "───") {
				t.Fatalf("expected footer divider restored after clearing notice")
			}

			// 2-3 行长告警仍按实际高度安全扣减，不溢出底栏。
			longWarn := "检测到宿主机存在外部 nftables inet filter input 链且默认策略为 policy drop，可能阻断新启用协议端口入站流量。"
			m.setPersistentNotice(noticeWarn, longWarn)
			bh := m.noticeBannerHeight()
			if bh < 2 || bh > maxAlertNoticeLines {
				t.Fatalf("expected multi-line warn height in [2, %d], got %d", maxAlertNoticeLines, bh)
			}
			if gotH := m.availBodyHeight(); gotH != baseH-(bh-1) {
				t.Fatalf("multi-line warn availBodyHeight = %d, want %d", gotH, baseH-(bh-1))
			}
			layout := stripDesignANSI(m.View().Content)
			if lh := lipgloss.Height(layout); lh != sz.height {
				t.Fatalf("layout height with multi-line warn = %d, want %d", lh, sz.height)
			}
		})
	}
}

func TestSharedModelFieldsAndCoreLogsRefreshKey(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// Shared fields defaults.
	if m.subMode != subModeDefault {
		t.Fatalf("expected default subMode=%d, got %d", subModeDefault, m.subMode)
	}
	if subModeCount != 4 {
		t.Fatalf("expected subModeCount=4, got %d", subModeCount)
	}
	if m.coreLogsLines != 120 || m.effectiveCoreLogsLines() != 120 {
		t.Fatalf("expected default coreLogsLines=120, got %d / %d", m.coreLogsLines, m.effectiveCoreLogsLines())
	}
	m.coreLogsLines = 0
	if got := m.effectiveCoreLogsLines(); got != 120 {
		t.Fatalf("effectiveCoreLogsLines(0)=%d, want 120", got)
	}

	// Self-update error copy must not use forbidden literal wording "自身".
	m, _ = updateWithCmd(m, selfUpdateAppliedMsg{err: errors.New("network")})
	if strings.Contains(m.notice.text, "自身") {
		t.Fatalf("forbidden literal wording '自身' in selfUpdateAppliedMsg notice: %q", m.notice.text)
	}
	if !strings.Contains(m.notice.text, "管理工具") {
		t.Fatalf("expected professional wording '管理工具', got %q", m.notice.text)
	}

	// Pressing 'r' in viewCore + coreSubLogs refreshes logs (logsLoadedMsg), not full snapshot.
	m.switchActiveTab(viewCore)
	m.coreSub = coreSubLogs
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("r"))
	if cmd == nil {
		t.Fatal("expected non-nil cmd when pressing r in coreSubLogs")
	}
	if !strings.Contains(m.busyLabel, "日志") {
		t.Fatalf("expected log refresh busyLabel, got %q", m.busyLabel)
	}
	lm, ok := extractLogsLoadedMsg(t, cmd)
	if !ok {
		t.Fatalf("expected logsLoadedMsg when pressing r in coreSubLogs")
	}
	m, _ = updateWithCmd(m, lm)
	if m.inFlightReads != 0 {
		t.Fatalf("expected inFlightReads=0 after logsLoadedMsg, got %d", m.inFlightReads)
	}
}
