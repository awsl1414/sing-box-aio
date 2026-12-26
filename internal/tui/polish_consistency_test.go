package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

func TestNoThemeAliasResidue(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		src := string(data)
		if strings.Contains(src, "type theme = uiTheme") || strings.Contains(src, "type theme ") {
			t.Errorf("%s still contains legacy theme alias declaration", name)
		}
		if strings.Contains(src, "t theme,") || strings.Contains(src, "t theme)") {
			t.Errorf("%s still references removed theme alias", name)
		}
	}
}

func TestBlurredConfirmHasNonColorIndicators(t *testing.T) {
	first := "val"
	yesVal := true
	noVal := false
	af := newActiveFormWithOptions(activeFormOptions{
		title:  "确认失焦标识",
		width:  100,
		isDark: true,
	}, newFormGroup(
		huh.NewInput().Title("焦点输入框").Value(&first),
		newConfirmField("默认选是", "展开进阶", "保持默认", &yesVal),
		newConfirmField("默认选否", "启用", "关闭", &noVal),
	))
	af.init()
	rendered := stripDesignANSI(af.form.View())
	if !strings.Contains(rendered, "● 展开进阶") || !strings.Contains(rendered, "○ 保持默认") {
		t.Errorf("expected ●/○ indicators on blurred confirm (yes=true):\n%s", rendered)
	}
	if !strings.Contains(rendered, "○ 启用") || !strings.Contains(rendered, "● 关闭") {
		t.Errorf("expected ○/● indicators on blurred confirm (yes=false):\n%s", rendered)
	}
}

func TestDashboardBreakpoint100x30AndCompactTopAt160x45(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = loadSnapshot(t, m)
	m.activeTab = viewDashboard

	if wideBreakpoint <= 100 {
		t.Fatalf("wideBreakpoint=%d must be > 100 so 100x30 stays single-column", wideBreakpoint)
	}
	dash100 := stripDesignANSI(m.View().Content)
	// 单列模式下「服务器环境」与「服务与运行状态」不应同行并排出现。
	for _, line := range strings.Split(dash100, "\n") {
		if strings.Contains(line, "服务器环境") && strings.Contains(line, "服务与运行状态") {
			t.Fatalf("dashboard @ 100x30 should stack single-column, not split side-by-side:\n%s", dash100)
		}
	}

	// 160x45 宽屏：上半区卡片紧凑贴合内容，不再强占 gridH/2 形成巨大空框。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	dash160 := stripDesignANSI(m.View().Content)
	lines160 := strings.Split(dash160, "\n")
	topStart, botStart := -1, -1
	for i, line := range lines160 {
		if topStart < 0 && strings.Contains(line, "服务器环境") {
			topStart = i
		}
		if strings.Contains(line, "已启用协议与端口") {
			botStart = i
			break
		}
	}
	if topStart < 0 || botStart <= topStart {
		t.Fatalf("160x45 dashboard missing top/bottom sections:\n%s", dash160)
	}
	// 上半区自然高度约 10 行（含上下边框），旧 gridH/2 实现在 160x45 下约 18~20 行。
	if topSpan := botStart - topStart; topSpan > 12 {
		t.Fatalf("160x45 dashboard top section too tall (%d lines > 12), indicates bloated blank box:\n%s", topSpan, dash160)
	}
}

func TestActionMenuCapacityGroupsAlignmentAndConfirmDedup(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m = loadSnapshot(t, m)

	items := make([]actionItem, 0, 12)
	for i := 1; i <= 12; i++ {
		grp := "常规运维"
		danger := false
		if i > 6 && i <= 10 {
			grp = "配置管理"
		} else if i > 10 {
			grp = "高危操作"
			danger = true
		}
		items = append(items, actionItem{
			Group:  grp,
			Label:  "操作项" + string(rune('A'+i-1)),
			Desc:   "说明",
			Value:  "v",
			Danger: danger,
		})
	}
	m.openActionMenu("测试长菜单", "12 项分组与高危标红", helpCore, items, nil)
	bigOut := stripDesignANSI(m.View().Content)
	if strings.Contains(bigOut, "下方还有") || strings.Contains(bigOut, "上方还有") {
		t.Fatalf("160x45 should show all 12 items without scrolling:\n%s", bigOut)
	}
	for _, g := range []string{"常规运维", "配置管理", "高危操作", "10 操作项J", "12 操作项L"} {
		if !strings.Contains(bigOut, g) {
			t.Errorf("160x45 action menu missing %q:\n%s", g, bigOut)
		}
	}

	// 80x24 下完整封边，滚动到中部仍保留圆角底边框与底部按钮。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	for range 6 {
		m.form.moveMenuCursor(1)
	}
	smallOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(smallOut, "╭") || !strings.Contains(smallOut, "╰") || !strings.Contains(smallOut, "取消 Esc") {
		t.Fatalf("80x24 scrolled action menu clipped border or footer:\n%s", smallOut)
	}

	// 确认弹窗不得重复渲染第二个「取消 Esc」或「帮助 F1」按钮。
	m.openConfirmDialog("确认停服？", "连接将中断", "确认停止", "取消", helpFormCore, false, nil)
	confirmOut := stripDesignANSI(m.View().Content)
	if strings.Contains(confirmOut, "取消 Esc") || strings.Contains(confirmOut, "帮助 F1") {
		t.Fatalf("confirm dialog must not render duplicate '取消 Esc' or '帮助 F1' button:\n%s", confirmOut)
	}
	if !strings.Contains(confirmOut, "确认停止") || !strings.Contains(confirmOut, "←/→ 切换 · y/n 快捷确认") {
		t.Fatalf("confirm dialog missing expected buttons or hint:\n%s", confirmOut)
	}
}

func TestActionMenuDynamicStateFiltering(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m = loadSnapshot(t, m)

	menuValues := func() map[string]bool {
		vals := make(map[string]bool)
		if m.form == nil {
			return vals
		}
		for _, it := range m.form.menuItems {
			vals[it.Value] = true
		}
		return vals
	}

	// Tab 6 运行中：列 reload/restart/stop，隐藏 start。
	m.status.SingBoxService.Active = true
	m.openCoreActionMenu()
	vals := menuValues()
	if !vals["reload"] || !vals["restart"] || !vals["stop"] || vals["start"] {
		t.Errorf("core running menu unexpected items: %+v", vals)
	}
	m.form = nil

	// Tab 6 已停止：列 start，隐藏 reload/stop。
	m.status.SingBoxService.Active = false
	m.openCoreActionMenu()
	vals = menuValues()
	if !vals["start"] || vals["reload"] || vals["stop"] {
		t.Errorf("core stopped menu unexpected items: %+v", vals)
	}
	m.form = nil

	// Tab 3：0 Provider 时隐藏 provider_del；仅剩内置自签时隐藏 sync 与 remove。
	m.providers = nil
	if m.rawState != nil {
		m.rawState.Certificates.Providers = nil
	}
	m.certs = []cert.CertStatus{{Tag: "self_signed", Kind: "self_signed"}}
	m.certCursor = 0
	m.openCertActionMenu()
	vals = menuValues()
	if vals["provider_del"] || vals["sync"] || vals["remove"] {
		t.Errorf("certs empty-provider self-signed menu unexpected items: %+v", vals)
	}
	m.form = nil

	// Tab 5：GitLab 未启用时隐藏推送/明文直链/二维码，仅保留配置入口。
	m.rawState.Subscription.GitLab.Enabled = false
	m.openSubscriptionActionMenu()
	vals = menuValues()
	if !vals["gl_cfg"] || vals["gl_push"] || vals["gl_token"] || vals["gl_qr"] {
		t.Errorf("subscription gitlab-disabled menu unexpected items: %+v", vals)
	}
	m.form = nil

	// Tab 5：GitLab 启用时显示完整 GitLab 动作。
	m.rawState.Subscription.GitLab.Enabled = true
	m.openSubscriptionActionMenu()
	vals = menuValues()
	if !vals["gl_cfg"] || !vals["gl_push"] || !vals["gl_token"] || !vals["gl_qr"] {
		t.Errorf("subscription gitlab-enabled menu missing items: %+v", vals)
	}
}

func TestPortFormattingOSDedupReservedAndBindTargets(t *testing.T) {
	if got := service.FormatProtocolPortExtras([]string{"48996:57192"}, nil, true); got != "跳跃: 48996-57192" {
		t.Errorf("compact hop = %q", got)
	}
	if got := service.FormatProtocolPortExtras([]string{"48996:57192"}, nil, false); got != "跳跃端口: 48996-57192" {
		t.Errorf("detail hop = %q", got)
	}
	if got := service.FormatProtocolPortExtras(nil, []int{41941, 17535}, true); got != "复用: 41941, 17535" {
		t.Errorf("compact extra = %q", got)
	}
	if got := service.FormatProtocolPortExtras(nil, []int{41941, 17535}, false); got != "复用端口: 41941, 17535" {
		t.Errorf("detail extra = %q", got)
	}
	if got := service.FormatPortValues([]string{"20000:30000"}, nil); got != "20000-30000" {
		t.Errorf("FormatPortValues hop = %q", got)
	}
	if got := service.FormatPortValues(nil, []int{41941, 17535}); got != "41941, 17535" {
		t.Errorf("FormatPortValues extra = %q", got)
	}

	if got := formatOSDisplay("Ubuntu 26.04.1 LTS", "26.04"); got != "Ubuntu 26.04.1 LTS" {
		t.Errorf("formatOSDisplay dedup = %q", got)
	}
	if got := formatOSDisplay("Debian GNU/Linux", "12"); got != "Debian GNU/Linux 12" {
		t.Errorf("formatOSDisplay append = %q", got)
	}

	if got := formatReservedTriple([3]int{0, 0, 0}); got != "默认 (0, 0, 0)" {
		t.Errorf("formatReservedTriple zero = %q", got)
	}
	if got := formatReservedTriple([3]int{12, 34, 56}); got != "12, 34, 56" {
		t.Errorf("formatReservedTriple nonzero = %q", got)
	}

	if got := displayBindTarget("tuic_v5"); got != "TUIC-v5" {
		t.Errorf("displayBindTarget(tuic_v5) = %q", got)
	}
	if got := displayBindTarget("sub-server"); got != "订阅服务" {
		t.Errorf("displayBindTarget(sub-server) = %q", got)
	}
	if got := formatBindTargets([]string{"hysteria2", "sub-server", "vless_httpupgrade_ech"}, ", "); got != "Hysteria-2, 订阅服务, VLESS-HTTPUpgrade + ECH" {
		t.Errorf("formatBindTargets = %q", got)
	}
}

func TestProtocolCertRefUsesSelectForAllTLSCertProtos(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m = loadSnapshot(t, m)

	for _, name := range []string{"hysteria2", "anytls", "tuic_v5"} {
		found := -1
		for i, p := range m.protocols {
			if p.Name == name {
				found = i
				break
			}
		}
		if found < 0 {
			t.Fatalf("protocol %s not found", name)
		}
		m.protoCursor = found
		m.openProtoEditForm(m.protocols[found])
		if m.form == nil {
			t.Fatalf("%s edit form did not open", name)
		}
		out := stripDesignANSI(m.form.form.View())
		if !strings.Contains(out, "证书引用（自签或托管证书）") || !strings.Contains(out, "self_signed（内置自签，免域名）") {
			t.Errorf("%s edit form should use certRef select dropdown:\n%s", name, out)
		}
		m.form = nil
	}
}

func TestNarrowFooterTab5HintsAndRoutingPolish(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = loadSnapshot(t, m)

	// 80x24 底栏保留 F2 / ^T / F1 提示且全部完整可命中。
	m.activeTab = viewSubscription
	rawSub := m.View().Content
	assertNoHitMarkerResidue(t, "sub-80x24", rawSub)
	subOut := stripDesignANSI(rawSub)
	for _, want := range []string{"F2", "^T", "F1"} {
		if !strings.Contains(subOut, want) {
			t.Errorf("80x24 footer missing key hint %q:\n%s", want, subOut)
		}
	}
	// 宽屏下完整展示 Tab 5 新增底栏提示。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	subWideHints := stripDesignANSI(m.contextHints())
	for _, want := range []string{"↑/↓", "滚动", "w", "折行", "z", "放大二维码"} {
		if !strings.Contains(subWideHints, want) {
			t.Errorf("Tab 5 contextHints missing %q: %q", want, subWideHints)
		}
	}

	// Tab 2 右卡底部不再重复渲染键盘提示。
	m.activeTab = viewProtocols
	protoOut := stripDesignANSI(m.View().Content)
	if strings.Contains(protoOut, "按 Space 切换启停或配置启用") {
		t.Errorf("Tab 2 detail card should not duplicate footer keyboard hint:\n%s", protoOut)
	}

	// Tab 4 窄屏：单行短子标签 + 「下方档位卡」。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m.activeTab = viewRouting
	m.routeSub = routeSubProfile
	routeNarrow := stripDesignANSI(m.View().Content)
	if !strings.Contains(routeNarrow, "下方档位卡") {
		t.Errorf("Tab 4 narrow should say '下方档位卡':\n%s", routeNarrow)
	}
	foundSingleRow := false
	for _, line := range strings.Split(routeNarrow, "\n") {
		if strings.Contains(line, "档位") && strings.Contains(line, "隧道") && strings.Contains(line, "更多操作 a") {
			foundSingleRow = true
			break
		}
	}
	if !foundSingleRow {
		t.Errorf("Tab 4 narrow short sub-tabs and '更多操作 a' should fit on one single row:\n%s", routeNarrow)
	}

	// Tab 4 宽屏：动态恢复「右侧档位卡」。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	routeWide := stripDesignANSI(m.View().Content)
	if !strings.Contains(routeWide, "右侧档位卡") {
		t.Errorf("Tab 4 wide should say '右侧档位卡':\n%s", routeWide)
	}

	// Tab 4 空态卡片：按钮紧贴引导说明，且按 n 键直达新增表单。
	m.serverRules = nil
	m.routeSub = routeSubServerRules
	emptyOut := stripDesignANSI(m.View().Content)
	lines := strings.Split(emptyOut, "\n")
	msgLine, btnLine := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "暂无服务端规则") {
			msgLine = i
		}
		if strings.Contains(line, "+ 新增 n") {
			btnLine = i
		}
	}
	if msgLine < 0 || btnLine < 0 || btnLine-msgLine > 3 {
		t.Fatalf("empty state button should sit directly under guidance (msgLine=%d btnLine=%d):\n%s", msgLine, btnLine, emptyOut)
	}
	m, _ = updateWithCmd(m, keyMsg("n"))
	if m.form == nil {
		t.Fatal("pressing 'n' in Tab 4 empty server rules should open add form")
	}
}

func TestDashboardDoctorCardUsesColonStyle(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m = loadSnapshot(t, m)
	m.activeTab = viewDashboard

	// 确保即使无真实探测结果，渲染出的卡片也遵循冒号键值风格且宽屏无溢出。
	m.status.Host.OSName = "Ubuntu 26.04.1 LTS"
	m.status.Host.OSVersion = "26.04"
	out := stripDesignANSI(m.View().Content)
	if strings.Contains(out, "Ubuntu 26.04.1 LTS 26.04") {
		t.Errorf("dashboard should deduplicate OS version:\n%s", out)
	}
	if strings.Contains(out, "额外:") {
		t.Errorf("dashboard should not contain legacy '额外:' label:\n%s", out)
	}
	// 验证 160 列视图每行不超宽。
	for i, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > 160 {
			t.Errorf("line %d exceeded 160 cols (got %d): %q", i, w, line)
		}
	}
}
