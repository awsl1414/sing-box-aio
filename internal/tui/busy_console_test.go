package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
)

func TestBusyConsoleProgressUpdatesAndLogCap(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	ch := make(chan service.ProgressEvent, 8)
	defer close(ch)
	m.beginWrite("正在执行一键部署…", service.InitProgressSteps[:])
	m.progressCh = ch

	// 初始态：全部 6 步为 ○ 等待中，进度 0/6 · 0%。
	initial := stripDesignANSI(m.View().Content)
	for _, want := range []string{"0/6 · 0%", "○ 1. 检查端口可用性", "等待真实部署事件输出"} {
		if !strings.Contains(initial, want) {
			t.Fatalf("initial busy console missing %q:\n%s", want, initial)
		}
	}

	now := time.Now()
	// 推送阶段 0 running -> done、阶段 1 running、阶段 2 warn、阶段 3 error。
	for _, ev := range []service.ProgressEvent{
		{StepIndex: 0, StepTotal: 6, StepTitle: service.InitProgressSteps[0], Status: "running", Message: "待检测 443/tcp", Timestamp: now},
		{StepIndex: 0, StepTotal: 6, StepTitle: service.InitProgressSteps[0], Status: "done", Message: "全部端口可用", Timestamp: now.Add(200 * time.Millisecond)},
		{StepIndex: 1, StepTotal: 6, StepTitle: service.InitProgressSteps[1], Status: "running", Message: "探测公网网络", Timestamp: now.Add(300 * time.Millisecond)},
		{StepIndex: -1, StepTotal: 6, Status: "log", Message: "系统: Ubuntu 26.04 (amd64)", Timestamp: now.Add(400 * time.Millisecond)},
		{StepIndex: 2, StepTotal: 6, StepTitle: service.InitProgressSteps[2], Status: "warn", Message: "跳过安装", Timestamp: now.Add(500 * time.Millisecond)},
		{StepIndex: 3, StepTotal: 6, StepTitle: service.InitProgressSteps[3], Status: "error", Message: "证书生成失败", Timestamp: now.Add(600 * time.Millisecond)},
	} {
		var cmd tea.Cmd
		m, cmd = updateWithCmd(m, initProgressMsg{event: ev})
		if cmd == nil {
			t.Fatalf("expected waitProgressCmd chained after initProgressMsg")
		}
	}

	view := stripDesignANSI(m.View().Content)
	for _, want := range []string{
		"2/6 · 33%",
		"✓ 1. 检查端口可用性",
		"0.2s",
		"⚠ 3. 安装与校验 sing-box 内核",
		"✗ 4. 生成内置安全证书与协议凭据",
		"○ 5. 渲染服务端配置并静态校验",
		"Ubuntu 26.04 (amd64)",
		"全部端口可用",
		"请勿关闭终端",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("updated busy console missing %q:\n%s", want, view)
		}
	}

	// 验证日志环形上限 200 条。
	for i := range 240 {
		m, _ = updateWithCmd(m, initProgressMsg{
			event: service.ProgressEvent{
				StepIndex: -1,
				StepTotal: 6,
				Status:    "log",
				Message:   fmt.Sprintf("live-line-%03d", i+1),
				Timestamp: now.Add(time.Duration(i) * time.Millisecond),
			},
		})
	}
	if len(m.busyLogs) != maxBusyLogs {
		t.Fatalf("expected busyLogs capped at %d, got %d", maxBusyLogs, len(m.busyLogs))
	}
	if !strings.Contains(m.busyLogs[0], "live-line-041") || !strings.Contains(m.busyLogs[len(m.busyLogs)-1], "live-line-240") {
		t.Fatalf("unexpected ring bounds: first=%q last=%q", m.busyLogs[0], m.busyLogs[len(m.busyLogs)-1])
	}

	// 鼠标滚轮上滚回看日志。
	beforeOff := m.busyLogVP.YOffset()
	m, _ = updateWithCmd(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.busyLogVP.YOffset() >= beforeOff {
		t.Fatalf("expected mouse wheel up to scroll busyLogVP upward: before=%d after=%d", beforeOff, m.busyLogVP.YOffset())
	}

	// 部署完成后，部署控制台状态应被清理（仅允许只读快照刷新处于 busyWrite=false），迟到的进度消息应被安全忽略。
	m, _ = updateWithCmd(m, initSuccessMsg{Result: &service.InitResult{EnabledProtocols: []string{"vless_reality"}}})
	if m.isWriteBusy() || len(m.busySteps) != 0 || m.progressCh != nil || len(m.busyLogs) != 0 {
		t.Fatalf("expected deploy console state cleared on initSuccessMsg, busyWrite=%v steps=%d ch=%v logs=%d", m.isWriteBusy(), len(m.busySteps), m.progressCh != nil, len(m.busyLogs))
	}
	var staleCmd tea.Cmd
	m, staleCmd = updateWithCmd(m, initProgressMsg{
		event: service.ProgressEvent{StepIndex: -1, Status: "log", Message: "stale-after-finish"},
	})
	if staleCmd != nil || len(m.busyLogs) != 0 || m.isWriteBusy() || len(m.busySteps) != 0 {
		t.Fatalf("stale initProgressMsg should be ignored after completion")
	}
}

func TestBusyConsoleBridgeNoRaceNoLeak(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	initCmd := m.runInitCmd(service.InitOptions{
		ConfigPath:      tmpCfg,
		SkipCoreInstall: true,
		PortAvailable:   func(string, int) bool { return true },
	})
	if initCmd == nil || m.progressCh == nil {
		t.Fatalf("expected non-nil initCmd and progressCh")
	}

	msg := initCmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("expected tea.BatchMsg, got %T", msg)
	}

	doneCh := make(chan initSuccessMsg, 1)
	var waitFn tea.Cmd
	var workFn tea.Cmd
	for _, c := range batch {
		if c == nil {
			continue
		}
		// 仅并发执行 work 与 waitProgressCmd（跳过无限 tick）。
		if workFn == nil {
			waitFn = c
		}
		workFn = c
	}
	_ = waitFn
	if len(batch) < 3 {
		t.Fatalf("expected tick + waitProgress + work in BatchMsg, got %d", len(batch))
	}
	waitCmd := batch[1]
	workCmd := batch[2]

	go func() {
		res := workCmd()
		if out, ok := res.(initSuccessMsg); ok {
			doneCh <- out
		} else {
			t.Errorf("workCmd returned %T, want initSuccessMsg", res)
		}
	}()

	var seenProgress int
	var sawClosed bool
	for !sawClosed {
		evMsg := waitCmd()
		switch ev := evMsg.(type) {
		case initProgressMsg:
			seenProgress++
			m, waitCmd = updateWithCmd(m, ev)
			if waitCmd == nil {
				sawClosed = true
			}
		case initProgressClosedMsg:
			sawClosed = true
		default:
			t.Fatalf("unexpected msg from waitProgressCmd: %T", evMsg)
		}
	}

	if seenProgress < 6 {
		t.Fatalf("expected at least 6 streamed progress events, got %d", seenProgress)
	}

	select {
	case out := <-doneCh:
		if out.Err != nil {
			t.Fatalf("init work returned error: %v", out.Err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for init work completion")
	}
}

func TestBusyConsoleFullViewportFlushSizes(t *testing.T) {
	sizes := []struct {
		w, h int
	}{
		{80, 24},
		{120, 36},
		{220, 52},
	}

	statePath, svc, _, _ := newTestFixture(t, false)
	for _, sz := range sizes {
		for _, withNotice := range []bool{false, true} {
			m := NewModel(Options{StatePath: statePath, Service: svc})
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			m.beginWrite("正在执行一键部署…", service.InitProgressSteps[:])
			ch := make(chan service.ProgressEvent, 4)
			defer close(ch)
			m.progressCh = ch
			if withNotice {
				m.setNotice(noticeWarn, "测试横幅：部署控制台高度与底栏校验")
			}

			now := time.Now()
			m.applyProgressEvent(service.ProgressEvent{
				StepIndex: 0, StepTotal: 6, StepTitle: service.InitProgressSteps[0],
				Status: "done", Message: "443/tcp, 18443/udp, 28443/tcp, 39481/tcp 均可用", Timestamp: now,
			})
			m.applyProgressEvent(service.ProgressEvent{
				StepIndex: 1, StepTotal: 6, StepTitle: service.InitProgressSteps[1],
				Status: "running", Message: "正在探测公网 IP 与防火墙后端", Timestamp: now,
			})
			m.applyProgressEvent(service.ProgressEvent{
				StepIndex: -1, StepTotal: 6, Status: "log",
				Message: "检测到 Ubuntu 26.04 (amd64) · 防火墙=nftables", Timestamp: now,
			})

			view := m.View()
			name := fmt.Sprintf("busy-console@%dx%d/notice=%v", sz.w, sz.h, withNotice)
			assertNoHitMarkerResidue(t, name, view.Content)

			clean := stripDesignANSI(view.Content)
			lines := strings.Split(clean, "\n")
			if len(lines) != sz.h {
				t.Errorf("%s: lines=%d, want exact height %d\n%s", name, len(lines), sz.h, clean)
			}

			// 顶栏分割线与顶部总览卡片必须全宽齐平（误差 <= 2 列）。
			headerDivW := lipgloss.Width(lines[1])
			if absInt(headerDivW-sz.w) > 2 {
				t.Errorf("%s: header divider width=%d, want ~%d", name, headerDivW, sz.w)
			}
			// 通知条复用底栏上方分割线槽位，1 行通知不顶动主体起始行（恒为第 3 行）。
			bodyStart := 3
			if bodyStart < len(lines) {
				topCardW := lipgloss.Width(lines[bodyStart])
				if absInt(topCardW-sz.w) > 2 {
					t.Errorf("%s: top overview card width=%d, want ~%d (%q)", name, topCardW, sz.w, lines[bodyStart])
				}
			}
			// 下方分栏/堆叠边框全宽齐平。
			bodyEnd := sz.h - 3
			if bodyEnd > bodyStart && bodyEnd < len(lines) {
				botW := lipgloss.Width(lines[bodyEnd])
				if absInt(botW-sz.w) > 2 {
					t.Errorf("%s: lower pane bottom border width=%d, want ~%d (%q)", name, botW, sz.w, lines[bodyEnd])
				}
			}

			// 底栏必须可见。
			lastLine := lines[len(lines)-1]
			hasHelp := strings.Contains(lastLine, "F1") || strings.Contains(lastLine, "帮助")
			hasMouse := strings.Contains(lastLine, "F2") || strings.Contains(lastLine, "鼠标") || strings.Contains(lastLine, "划词")
			if !hasHelp || !hasMouse {
				t.Errorf("%s: footer missing on last line: %q", name, lastLine)
			}
		}
	}
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
