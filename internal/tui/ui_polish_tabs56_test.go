package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

func leftPaneInner(line string) string {
	idx := strings.Index(line, "│")
	if idx < 0 {
		return ""
	}
	rest := line[idx+len("│"):]
	end := strings.Index(rest, "│")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func findFirstLeftPaneLine(lines []string, match func(inner string) bool) int {
	for i := 4; i < len(lines)-2; i++ {
		if match(leftPaneInner(lines[i])) {
			return i
		}
	}
	return -1
}

func measureEmbeddedQRDims(lines []string) (width, height int) {
	inQR := false
	for _, line := range lines {
		inner := leftPaneInner(line)
		if !strings.ContainsAny(inner, "▀▄█") {
			if inQR {
				break
			}
			continue
		}
		inQR = true
		height++
		trimmed := strings.TrimSpace(inner)
		if w := lipgloss.Width(trimmed); w > width {
			width = w
		}
	}
	return width, height
}

func TestTab5ZeroJitterAcrossDeviceModes(t *testing.T) {
	for _, sz := range []struct {
		w, h        int
		wantCompact bool
	}{
		{160, 44, false},
		{120, 36, false},
	} {
		t.Run(fmt.Sprintf("%dx%d", sz.w, sz.h), func(t *testing.T) {
			statePath, svc, _, _ := newTestFixture(t, true)
			m := NewModel(Options{StatePath: statePath, Service: svc})
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
			m = loadSnapshot(t, m)
			m.rawState.Server.IPv4 = "203.0.113.10"
			m.rawState.Server.IPv6 = "2001:db8::10"
			m.rawState.Subscription.Server.Listen = ":45935"
			m.status.Subscription.Listen = ":45935"
			m.switchActiveTab(viewSubscription)
			m.subFmt = subFmtSingBox
			m.refreshSubPreview()

			baseURL := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
			if baseURL == "" {
				t.Fatal("expected non-empty base subscription URL")
			}

			type snapshot struct {
				mode        subDeviceMode
				svcRow      int
				tierRow     int
				listenRow   int
				btnRow      int
				dividerRow  int
				qrHeadRow   int
				qrZoomRect  hitRect
				modeBtnRect hitRect
				qrW, qrH    int
			}
			snaps := make([]snapshot, 0, subModeCount)

			for step := range subModeCount {
				clean := stripDesignANSI(m.View().Content)
				lines := strings.Split(clean, "\n")

				if strings.Contains(clean, "模式 默认（") || strings.Contains(clean, "（?ipv6=") {
					t.Fatalf("step %d: 服务状态行不应重复拼接设备模式查询参数", step)
				}

				qrZoomRect, ok := m.zones.rectFor("sub:qr-zoom")
				if !ok {
					t.Fatalf("step %d: missing sub:qr-zoom zone", step)
				}
				modeBtnRect, ok := m.zones.rectFor("sub:mode")
				if !ok {
					t.Fatalf("step %d: missing sub:mode zone", step)
				}
				// 在左侧卡片内部查找首个水平分割线（位于服务状态下方、二维码上方）。
				dividerRow := findFirstLeftPaneLine(lines, func(inner string) bool {
					return strings.Contains(inner, "──────")
				})
				qrHeadRow := findFirstLeftPaneLine(lines, func(inner string) bool {
					return strings.TrimSpace(inner) == "手机扫码导入"
				})
				qrW, qrH := measureEmbeddedQRDims(lines)
				sn := snapshot{
					mode:        m.subMode,
					svcRow:      findFirstLeftPaneLine(lines, func(inner string) bool { return strings.Contains(inner, "服务状态:") }),
					tierRow:     findFirstLeftPaneLine(lines, func(inner string) bool { return strings.Contains(inner, "分流档位:") }),
					listenRow:   findFirstLeftPaneLine(lines, func(inner string) bool { return strings.Contains(inner, "监听地址:") }),
					btnRow:      qrZoomRect.minY,
					dividerRow:  dividerRow,
					qrHeadRow:   qrHeadRow,
					qrZoomRect:  qrZoomRect,
					modeBtnRect: modeBtnRect,
					qrW:         qrW,
					qrH:         qrH,
				}
				if sn.svcRow < 0 || sn.tierRow < 0 || sn.listenRow < 0 {
					t.Fatalf("step %d: missing expected anchor row: %+v\n%s", step, sn, clean)
				}
				if sz.w >= 160 && (sn.dividerRow < 0 || sn.qrHeadRow < 0 || sn.qrW == 0 || sn.qrH == 0) {
					t.Fatalf("step %d: expected embedded QR at %dx%d, got %+v\n%s", step, sz.w, sz.h, sn, clean)
				}
				if sn.qrHeadRow >= 0 && (sn.qrW == 0 || sn.qrH == 0) {
					t.Fatalf("step %d: embedded QR heading visible but QR dims are %dx%d", step, sn.qrW, sn.qrH)
				}
				snaps = append(snaps, sn)

				// 验证右侧 4 个格式子页标签全部完整可见、无截断且均可点击。
				wantTabs := subFormatLabels
				if sz.wantCompact {
					wantTabs = subFormatCompactLabels
				}
				for i := range subFmtCount {
					if _, ok := m.zones.rectFor(fmt.Sprintf("sub:fmt:%d", i)); !ok {
						t.Fatalf("step %d: missing sub:fmt:%d zone", step, i)
					}
					if !strings.Contains(clean, wantTabs[i]) {
						t.Fatalf("step %d: missing format tab label %q\n%s", step, wantTabs[i], clean)
					}
				}
				if strings.Contains(clean, "终端 QR") {
					t.Fatalf("step %d: redundant 终端 QR tab should be removed", step)
				}

				m, _ = updateWithCmd(m, keyMsg("v"))
			}

			base := snaps[0]
			for i := 1; i < len(snaps); i++ {
				cur := snaps[i]
				if cur.svcRow != base.svcRow {
					t.Errorf("mode %d: 服务状态 row %d != %d", cur.mode, cur.svcRow, base.svcRow)
				}
				if cur.tierRow != base.tierRow {
					t.Errorf("mode %d: 分流档位 row %d != %d", cur.mode, cur.tierRow, base.tierRow)
				}
				if cur.listenRow != base.listenRow {
					t.Errorf("mode %d: 监听地址 row %d != %d", cur.mode, cur.listenRow, base.listenRow)
				}
				if cur.btnRow != base.btnRow {
					t.Errorf("mode %d: 按钮行 row %d != %d", cur.mode, cur.btnRow, base.btnRow)
				}
				if cur.dividerRow != base.dividerRow {
					t.Errorf("mode %d: 分割线 row %d != %d", cur.mode, cur.dividerRow, base.dividerRow)
				}
				if cur.qrHeadRow != base.qrHeadRow {
					t.Errorf("mode %d: 手机扫码导入 row %d != %d", cur.mode, cur.qrHeadRow, base.qrHeadRow)
				}
				if cur.qrZoomRect != base.qrZoomRect {
					t.Errorf("mode %d: sub:qr-zoom rect %+v != %+v", cur.mode, cur.qrZoomRect, base.qrZoomRect)
				}
				if (cur.modeBtnRect.maxX - cur.modeBtnRect.minX) != (base.modeBtnRect.maxX - base.modeBtnRect.minX) {
					t.Errorf("mode %d: sub:mode width %d != %d", cur.mode, cur.modeBtnRect.maxX-cur.modeBtnRect.minX+1, base.modeBtnRect.maxX-base.modeBtnRect.minX+1)
				}
				if cur.qrW != base.qrW || cur.qrH != base.qrH {
					t.Errorf("mode %d: embedded QR dims %dx%d != %dx%d", cur.mode, cur.qrW, cur.qrH, base.qrW, base.qrH)
				}
			}
		})
	}
}

func TestTab6WorkspaceSplitHeightsLogAnchorAndVersionFormat(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "dev-202d28c"},
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	m.switchActiveTab(viewCore)

	ctx := m.layoutContext()
	metrics := sidebarWorkspaceMetrics(ctx, coreSubLabels[:], "更多操作 a")
	if metrics.mainW < workspaceWideBreakpoint {
		t.Fatalf("expected 120-col mainW=%d >= workspaceWideBreakpoint=%d", metrics.mainW, workspaceWideBreakpoint)
	}

	// 4 个子页全部严格填满 mainH，彻底消除高度暴跳。
	for _, tc := range []struct {
		name      string
		sub       coreSubTab
		wantSplit bool
	}{
		{"service", coreSubService, true},
		{"logs", coreSubLogs, false},
		{"api", coreSubAPI, true},
		{"state", coreSubState, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.coreSub = tc.sub
			m.syncViewports()
			rendered := stripDesignANSI(m.renderCore(ctx.contentW))
			lines := strings.Split(rendered, "\n")
			if len(lines) != metrics.mainH {
				t.Fatalf("%s rendered height = %d, want mainH = %d", tc.name, len(lines), metrics.mainH)
			}
			if tc.wantSplit {
				if cnt := strings.Count(lines[0], "╭"); cnt < 3 {
					t.Errorf("%s @120x36 expected sidebar + 2 split cards (3 top corners), got %d: %q", tc.name, cnt, lines[0])
				}
				if cnt := strings.Count(lines[len(lines)-1], "╰"); cnt < 3 {
					t.Errorf("%s @120x36 expected sidebar + 2 equal-height bottom corners, got %d: %q", tc.name, cnt, lines[len(lines)-1])
				}
			}
			if tc.sub == coreSubService {
				if strings.Contains(rendered, "vdev-202d28c") {
					t.Errorf("core service pane must not render double prefix vdev-202d28c")
				}
				if !strings.Contains(rendered, "dev-202d28c") {
					t.Errorf("core service pane missing formatted version dev-202d28c")
				}
			}
		})
	}

	// 日志滚至底部后连续两次按 w 切换折行，保持 AtBottom() == true。
	m.coreSub = coreSubLogs
	var logLines []string
	for i := 1; i <= 80; i++ {
		logLines = append(logLines, fmt.Sprintf("2026-12-28T10:00:%02dZ host sing-box[123]: INFO connection %d established to example.com:443 via proxy outbound with very long diagnostic payload for wrapping test", i%60, i))
	}
	m.logContent = strings.Join(logLines, "\n")
	m.logRawMode = false
	m.syncViewports()
	m.logViewport.GotoBottom()
	if !m.logViewport.AtBottom() {
		t.Fatal("precondition failed: expected logViewport at bottom before pressing w")
	}

	for i := range 2 {
		m, _ = updateWithCmd(m, keyMsg("w"))
		if !m.logViewport.AtBottom() {
			t.Fatalf("after pressing w #%d (logRawMode=%v), logViewport should remain AtBottom()", i+1, m.logRawMode)
		}
	}
}

func TestHelpOverlayFixedHeightAcrossPages(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	m.activeTab = viewDashboard
	m.toggleHelp()

	var baseBox hitRect
	var baseNext hitRect
	for step := range 5 {
		_ = m.View()
		boxRect, ok := m.zones.rectFor("help:box")
		if !ok {
			t.Fatalf("step %d (%s): missing help:box zone", step, m.helpID)
		}
		nextRect, ok := m.zones.rectFor("help:next")
		if !ok {
			t.Fatalf("step %d (%s): missing help:next zone", step, m.helpID)
		}
		if step == 0 {
			baseBox = boxRect
			baseNext = nextRect
		} else {
			if (boxRect.maxY - boxRect.minY) != (baseBox.maxY - baseBox.minY) {
				t.Errorf("step %d (%s): help:box height %d != %d", step, m.helpID, boxRect.maxY-boxRect.minY+1, baseBox.maxY-baseBox.minY+1)
			}
			if nextRect.minY != baseNext.minY || nextRect.maxY != baseNext.maxY {
				t.Errorf("step %d (%s): help:next Y range [%d,%d] != [%d,%d]", step, m.helpID, nextRect.minY, nextRect.maxY, baseNext.minY, baseNext.maxY)
			}
		}
		m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
}
