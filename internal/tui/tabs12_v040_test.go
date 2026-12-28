package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func TestInitFormInitializedDefaultsCancelAndCLIOptions(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 140, Height: 42})
	m = loadSnapshot(t, m)
	if m.uninitialized {
		t.Fatal("expected initialized fixture")
	}

	m.openInitForm()
	if m.form == nil {
		t.Fatal("expected init form opened")
	}
	// 验证进阶分组包含与 CLI init 对等的 4 个选项。
	advTexts := ""
	for _, cf := range m.form.mouse.groupFields(1) {
		advTexts += cf.inner.View() + "\n"
	}
	for _, want := range []string{"内核版本", "beta", "kTLS", "配置文件路径"} {
		if !strings.Contains(advTexts, want) {
			t.Errorf("init form advanced group missing %q:\n%s", want, advTexts)
		}
	}

	// 直接调用 onSubmit：因默认 forceOverwrite=false，应安全取消且不调用 svc.Init。
	cmd := m.form.onSubmit(&m)
	m.form = nil
	if cmd != nil {
		// 仅允许 clearNoticeLater 计时器，不得返回开始初始化的 batch/busy 状态。
		if m.isBusy() {
			t.Fatal("canceling re-init must not enter busy write state")
		}
	}
	if m.notice.kind != noticeOK || !strings.Contains(m.notice.text, "已取消重新部署") {
		t.Fatalf("expected safe cancel notice, got kind=%v text=%q", m.notice.kind, m.notice.text)
	}

	// 验证部署进度文案按场景区分。
	if got := initProgressLabel(service.InitOptions{}); got != "正在执行一键部署…" {
		t.Errorf("express deploy label = %q", got)
	}
	if got := initProgressLabel(service.InitOptions{HostnameTag: "hk-1"}); got != "正在执行自定义部署…" {
		t.Errorf("custom deploy label = %q", got)
	}
	if got := initProgressLabel(service.InitOptions{Force: true}); got != "正在执行重新部署…" {
		t.Errorf("re-deploy label = %q", got)
	}
}

func TestDashboardWarningsNetworkAndKTLSStates(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 140, Height: 44})
	m = loadSnapshot(t, m)

	// 1. nftables policy drop 告警持久展示。
	m.status.FirewallBackend = "nftables"
	m.status.Warnings = []string{"检测到 nftables 存在外部 inet filter input policy drop 链，请确认已放行代理端口"}
	m.rawState.Server.OutputIPMode = state.OutputIPModeAuto
	m.rawState.Server.ClientIPv6 = state.ClientIPv6Auto
	m.status.Host.KTLSSupported = true
	m.rawState.Server.KTLSEnabled = false

	outOff := stripDesignANSI(m.renderDashboard(130))
	for _, want := range []string{
		"宿主机与防火墙告警",
		"policy drop",
		"自适应 (auto)",
		"?ipv6=",
		"?ip_mode=",
		"内核支持（默认关闭）",
	} {
		if !strings.Contains(outOff, want) {
			t.Errorf("dashboard (kTLS default off) missing %q:\n%s", want, outOff)
		}
	}

	// 2. kTLS 已启用。
	m.rawState.Server.KTLSEnabled = true
	outOn := stripDesignANSI(m.renderDashboard(130))
	if !strings.Contains(outOn, "内核支持（已启用）") {
		t.Errorf("dashboard (kTLS enabled) missing enabled label:\n%s", outOn)
	}

	// 3. kTLS 内核不支持。
	m.status.Host.KTLSSupported = false
	outNo := stripDesignANSI(m.renderDashboard(130))
	if !strings.Contains(outNo, "内核不支持") {
		t.Errorf("dashboard (kTLS unsupported) missing unsupported label:\n%s", outNo)
	}

	// 4. 显式 OutputIPMode / ClientIPv6 展示。
	m.rawState.Server.OutputIPMode = state.OutputIPModeBoth
	m.rawState.Server.ClientIPv6 = state.ClientIPv6False
	outExplicit := stripDesignANSI(m.renderDashboard(130))
	for _, want := range []string{"双栈分离 (both)", "禁用 (false)"} {
		if !strings.Contains(outExplicit, want) {
			t.Errorf("dashboard (explicit net mode) missing %q:\n%s", want, outExplicit)
		}
	}
}

func TestDashboardInitSuccessUsesProtocolRegistryAndWideWarningHeader(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 140, Height: 48})
	m = loadSnapshot(t, m)

	reg := protocol.NewRegistry()
	var names []string
	for _, d := range reg.List() {
		names = append(names, d.Name)
	}
	m.initSuccess = &initSuccessMsg{
		Result: &service.InitResult{
			EnabledProtocols: names,
			Warnings:         []string{"nftables 存在外部 drop 链"},
		},
	}
	out := stripDesignANSI(m.renderDashboardInitSuccess(130))
	if !strings.Contains(out, "⚠ 部署注意事项与告警") {
		t.Errorf("expected widened warning header:\n%s", out)
	}
	for _, d := range reg.List() {
		if !strings.Contains(out, d.DisplayName) {
			t.Errorf("init success card missing registry DisplayName %q for %s:\n%s", d.DisplayName, d.Name, out)
		}
	}
}

func TestDoctorFormCountRangeValidation(t *testing.T) {
	v := validateOptionalIntRange("探测次数", 1, 50)
	for _, okVal := range []string{"", "1", "10", "50"} {
		if err := v(okVal); err != nil {
			t.Errorf("expected %q accepted, got %v", okVal, err)
		}
	}
	for _, badVal := range []string{"0", "-1", "51", "999", "abc"} {
		if err := v(badVal); err == nil {
			t.Errorf("expected %q rejected", badVal)
		}
	}
}

func TestProtoPortConflictErrorOpensRecoveryMenu(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 140, Height: 42})
	m = loadSnapshot(t, m)
	m.activeTab = viewProtocols

	conflictErr := &service.ProtoPortConflictError{
		Protocol:      "hysteria2",
		Network:       "udp",
		Port:          8443,
		Owner:         "caddy",
		SuggestedPort: 28443,
		Err:           app.ValidationError("port_in_use", "端口 8443/udp 已被 caddy 占用", nil),
	}
	m, _ = updateWithCmd(m, actionDoneMsg{
		summary: "启用 Hysteria-2",
		kind:    noticeErr,
		err:     conflictErr,
	})
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatalf("expected conflict recovery action menu, got form=%v", m.form)
	}
	if !strings.Contains(m.form.menuDesc, "8443") || !strings.Contains(m.form.menuDesc, "caddy") || !strings.Contains(m.form.menuDesc, "28443") {
		t.Fatalf("conflict menu description missing details: %q", m.form.menuDesc)
	}
	if len(m.form.menuItems) != 3 {
		t.Fatalf("expected 3 recovery choices, got %d", len(m.form.menuItems))
	}
	if !strings.Contains(m.form.menuItems[0].Label, "建议端口 28443") {
		t.Errorf("unexpected random option label: %q", m.form.menuItems[0].Label)
	}

	// 验证选择“手动修改端口”打开对应协议编辑表单。
	manualCmd := m.form.menuSelect(&m, "manual")
	_ = manualCmd
	if m.form == nil || !strings.Contains(m.form.title, "Hysteria-2") {
		t.Fatalf("expected hysteria2 edit form on manual choice, got form=%v", m.form)
	}
	m.form = nil

	// 验证选择“使用随机空闲端口”触发写操作（并最终返回 actionDoneMsg，不崩且透传告警）。
	m.openProtoPortConflictMenu(conflictErr)
	randCmd := m.form.menuSelect(&m, "random")
	if randCmd == nil {
		t.Fatal("expected random port enable cmd")
	}
	if !m.isBusy() {
		t.Fatal("expected busy state while enabling with random port")
	}
	m.finishWrite()
}

func TestHysteria2BrutalGeckoAndDetail(t *testing.T) {
	// 1. 成对校验与 gecko 包长区间校验。
	if msg := validateHysteria2FormParams(0, 0, "gecko", 0, 0); msg != "" {
		t.Errorf("unexpected error for disabled brutal: %s", msg)
	}
	if msg := validateHysteria2FormParams(100, 200, "gecko", 64, 128); msg != "" {
		t.Errorf("unexpected error for valid brutal+gecko: %s", msg)
	}
	if msg := validateHysteria2FormParams(100, 0, "", 0, 0); msg == "" {
		t.Error("expected error when only upMbps > 0")
	}
	if msg := validateHysteria2FormParams(0, 200, "", 0, 0); msg == "" {
		t.Error("expected error when only downMbps > 0")
	}
	if msg := validateHysteria2FormParams(0, 0, "gecko", 200, 100); msg == "" {
		t.Error("expected error when gecko min > max")
	}

	// 2. 表单文案与详情展示。
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 46})
	m = loadSnapshot(t, m)

	hy2Idx := -1
	for i, p := range m.protocols {
		if p.Name == "hysteria2" {
			hy2Idx = i
			break
		}
	}
	if hy2Idx < 0 {
		t.Fatal("hysteria2 not found")
	}
	m.protoCursor = hy2Idx
	m.rawState.Protocols.Hysteria2.Obfs.Type = "gecko"
	m.rawState.Protocols.Hysteria2.Obfs.MinPacketSize = 64
	m.rawState.Protocols.Hysteria2.Obfs.MaxPacketSize = 256
	m.rawState.Protocols.Hysteria2.UpMbps = 50
	m.rawState.Protocols.Hysteria2.DownMbps = 300

	detailOut := stripDesignANSI(m.renderProtocols(150))
	detailFlat := strings.NewReplacer("│", "", " ", "", "\n", "").Replace(detailOut)
	for _, want := range []string{"64–256字节", "客户端上行50Mbps", "客户端下行300Mbps", "服务端自动互换"} {
		if !strings.Contains(detailFlat, want) {
			t.Errorf("hysteria2 detail pane missing %q:\n%s", want, detailOut)
		}
	}

	m.openProtoEditForm(m.protocols[hy2Idx])
	advView := ""
	for _, cf := range m.form.mouse.groupFields(1) {
		advView += cf.inner.View() + "\n"
	}
	for _, want := range []string{"客户端上行带宽 Mbps", "服务端自动互换为下行", "客户端下行带宽 Mbps", "服务端自动互换为上行"} {
		if !strings.Contains(advView, want) {
			t.Errorf("hysteria2 edit form missing %q:\n%s", want, advView)
		}
	}
}

func TestProtocolsECHLabelSS2022SelectCDNAndResetAll(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 46})
	m = loadSnapshot(t, m)

	find := func(name string) int {
		for i, p := range m.protocols {
			if p.Name == name {
				return i
			}
		}
		t.Fatalf("protocol %s not found", name)
		return -1
	}

	// 1. vless_httpupgrade_ech 修正矛盾证书标签 + CDN 提示。
	echIdx := find("vless_httpupgrade_ech")
	m.protoCursor = echIdx
	echDetail := stripDesignANSI(m.renderProtocols(150))
	if !strings.Contains(echDetail, "自动回退使用 CDN 域名") || !strings.Contains(echDetail, "省略源站证书钉扎") {
		t.Errorf("ECH detail missing CDN fallback note:\n%s", echDetail)
	}
	m.openProtoEditForm(m.protocols[echIdx])
	echForm := stripDesignANSI(m.form.form.View())
	if strings.Contains(echForm, "不回退自签") {
		t.Errorf("ECH form still contains contradictory label:\n%s", echForm)
	}
	if !strings.Contains(echForm, "可选 self_signed 或真实域名证书") {
		t.Errorf("ECH form missing clarified cert label:\n%s", echForm)
	}

	// 2. shadowtls_ss2022 加密方法为下拉选择。
	stlsIdx := find("shadowtls_ss2022")
	m.openProtoEditForm(m.protocols[stlsIdx])
	stlsForm := ""
	for _, cf := range m.form.mouse.groupFields(0) {
		stlsForm += cf.inner.View() + "\n"
	}
	for _, want := range []string{"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305"} {
		if !strings.Contains(stlsForm, want) {
			t.Errorf("shadowtls_ss2022 form missing SS-2022 select option %q:\n%s", want, stlsForm)
		}
	}

	// 3. vmess_ws 详情提示 + 证书组按 TLS 条件显隐。
	vmIdx := find("vmess_ws")
	m.protoCursor = vmIdx
	m.rawState.Protocols.VMessWS.TLS = false
	vmDetail := stripDesignANSI(m.renderProtocols(150))
	if !strings.Contains(vmDetail, "自动回退使用 CDN 域名") || !strings.Contains(vmDetail, "省略源站证书钉扎") {
		t.Errorf("vmess_ws detail missing CDN fallback note:\n%s", vmDetail)
	}
	m.openProtoEditForm(m.protocols[vmIdx])
	vmBasic := ""
	for _, cf := range m.form.mouse.groupFields(0) {
		vmBasic += cf.inner.View() + "\n"
	}
	if strings.Contains(vmBasic, "证书引用") {
		t.Errorf("vmess_ws certRef should be in its own conditional group, not group 0:\n%s", vmBasic)
	}

	// 4. 更多操作菜单含 ProtoResetAll（危险、默认取消）与自定义 SNI 探测入口。
	m.openProtocolActionMenu(m.protocols[find("vless_reality")])
	foundResetAll := false
	foundCustomSNI := false
	for _, it := range m.form.menuItems {
		if it.Value == "reset_all" && it.Danger {
			foundResetAll = true
		}
		if it.Value == "probe_sni_custom" {
			foundCustomSNI = true
		}
	}
	if !foundCustomSNI {
		t.Fatal("expected probe_sni_custom option in vless_reality action menu")
	}
	if !foundResetAll {
		t.Fatal("expected danger reset_all option in protocol action menu")
	}
	m.form.menuSelect(&m, "reset_all")
	if m.form == nil || m.form.kind != formKindConfirm || m.form.confirmValue {
		t.Fatalf("expected reset_all confirm dialog defaulting to false, got %+v", m.form)
	}

	// 5. 自定义 SNI 探测域名解析。
	domains := splitProbeDomains("learn.microsoft.com, www.cloudflare.com；apple.com")
	if len(domains) != 3 || domains[0] != "learn.microsoft.com" || domains[1] != "www.cloudflare.com" || domains[2] != "apple.com" {
		t.Fatalf("unexpected splitProbeDomains: %v", domains)
	}
	if got := splitProbeDomains("   "); got != nil {
		t.Fatalf("expected nil for blank domains, got %v", got)
	}

	// 6. runApplyAction 透传 ApplyResult.Warnings 为持久告警。
	m.form = nil
	cmd := m.runApplyAction("测试执行...", "操作完成", false, func(ctx context.Context) (*service.ApplyResult, error) {
		return &service.ApplyResult{Warnings: []string{"防火墙同步存在 nftables drop 风险"}}, nil
	})
	m = drainCmds(m, cmd, 5)
	if m.notice.kind != noticeWarn || !m.notice.persistent || !strings.Contains(m.notice.text, "nftables drop 风险") {
		t.Fatalf("expected persistent warning notice, got %+v", m.notice)
	}
}
