package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
)

func TestTab6SymmetricDualCardsAndNoLegacyWording(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "v0.2.0"},
	})
	m = loadSnapshot(t, m)
	if m.status != nil {
		m.status.CoreVersion = "1.14.11"
	}
	m.activeTab = viewCore
	m.coreSub = coreSubService

	for _, sz := range []struct{ w, h int }{{160, 45}, {80, 24}} {
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		out := stripDesignANSI(m.View().Content)
		for _, want := range []string{
			"sing-box 代理内核与服务",
			"sing-box-aio 管理工具与版本",
			"1.14.11",
			"v0.2.0",
			"升级内核",
			"检查更新",
			"版本切换",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("@%dx%d Tab 6 missing %q:\n%s", sz.w, sz.h, want, out)
			}
		}
		if strings.Contains(out, "更新自身") {
			t.Errorf("@%dx%d Tab 6 still contains legacy term '更新自身'", sz.w, sz.h)
		}
		for _, zid := range []string{"core:reload", "core:restart", "core:check", "core:upgrade", "core:check-update", "core:version-switch"} {
			if _, ok := m.zones.rectFor(zid); !ok {
				t.Errorf("@%dx%d missing zone %q", sz.w, sz.h, zid)
			}
		}
	}

	// 全仓 internal/tui/ 源码零「更新自身」残留。
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read internal/tui dir: %v", err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_test.go") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(".", ent.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", ent.Name(), err)
		}
		if strings.Contains(string(raw), "更新自身") {
			t.Errorf("file %s still contains legacy term '更新自身'", ent.Name())
		}
	}
}

func TestDirectCheckUpdateFlowNoBlindChoiceForm(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "v0.2.0"},
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	m.activeTab = viewCore
	m.coreSub = coreSubService
	_ = m.View()

	var cmd tea.Cmd
	m, cmd = clickZoneCenter(t, m, "core:check-update")
	if cmd == nil || !m.isBusy() {
		t.Fatalf("clicking core:check-update should immediately start async check (busy=%v cmdNil=%v)", m.isBusy(), cmd == nil)
	}
	if m.form != nil {
		t.Fatalf("clicking core:check-update must not open blind choice form before checking")
	}
	if !strings.Contains(m.busyLabel, "检查 sing-box-aio 最新版本") {
		t.Fatalf("unexpected busyLabel: %q", m.busyLabel)
	}

	// 模拟有新版本返回。
	m, _ = updateWithCmd(m, selfUpdateCheckedMsg{
		res: &selfupdate.CheckResult{
			CurrentVersion:  "v0.2.0",
			LatestVersion:   "v0.3.0",
			UpdateAvailable: true,
			AssetName:       "sing-box-aio-linux-arm64",
			PublishedAt:     "2026-12-26T10:00:00Z",
		},
	})
	out := stripDesignANSI(m.View().Content)
	for _, want := range []string{"v0.2.0", "v0.3.0", "2026-12-26", "立即更新至 v0.3.0", "切换指定版本或预发布"} {
		if !strings.Contains(out, want) {
			t.Errorf("update-available modal missing %q:\n%s", want, out)
		}
	}

	// 模拟已是最新版本返回。
	m.form = nil
	m, _ = updateWithCmd(m, selfUpdateCheckedMsg{
		res: &selfupdate.CheckResult{
			CurrentVersion:  "v0.2.0",
			LatestVersion:   "v0.2.0",
			UpdateAvailable: false,
			AssetName:       "sing-box-aio-linux-arm64",
		},
	})
	upToDateOut := stripDesignANSI(m.View().Content)
	for _, want := range []string{"v0.2.0", "已是最新", "强制重新校验安装", "切换指定版本或预发布"} {
		if !strings.Contains(upToDateOut, want) {
			t.Errorf("up-to-date modal missing %q:\n%s", want, upToDateOut)
		}
	}
}

func TestSinglePointShortcutHintContract(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "v0.2.0"},
	})
	m = loadSnapshot(t, m)

	assertSingleHint := func(name string, w, h int, wantHelpToken string) {
		t.Helper()
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: w, Height: h})
		clean := stripDesignANSI(m.View().Content)
		if got := strings.Count(clean, wantHelpToken); got != 1 {
			t.Errorf("%s @%dx%d: %q count = %d, want 1\n%s", name, w, h, wantHelpToken, got, clean)
		}
		footer := stripDesignANSI(m.renderFooter(w))
		if strings.Contains(footer, "F1/?") || strings.Contains(footer, "F1 帮助") || strings.Contains(footer, "Esc 取消") {
			t.Errorf("%s @%dx%d: footer repeated F1/Esc hint: %q", name, w, h, footer)
		}
	}

	for _, sz := range []struct {
		w, h      int
		helpToken string
	}{
		{160, 45, "帮助 F1"},
		{80, 24, "F1"},
	} {
		// 一级页面
		m.form = nil
		m.uninitialized = false
		for tab := viewDashboard; tab < viewCount; tab++ {
			m.activeTab = tab
			assertSingleHint("tab", sz.w, sz.h, sz.helpToken)
		}

		// 未初始化欢迎页
		m.uninitialized = true
		m.activeTab = viewDashboard
		assertSingleHint("welcome", sz.w, sz.h, sz.helpToken)
		m.uninitialized = false

		// 标准表单
		m.activeTab = viewCore
		m.openCoreInstallForm()
		assertSingleHint("form", sz.w, sz.h, sz.helpToken)

		// 动作菜单
		m.openCoreActionMenu()
		assertSingleHint("menu", sz.w, sz.h, sz.helpToken)

		// 安全确认框
		m.openConfirmDialogWithContext("确认停止服务？", "当前内核: 1.14.11 · 服务状态: 运行中", "连接将中断", "确认停止", "取消", helpFormCore, false, nil)
		assertSingleHint("confirm", sz.w, sz.h, sz.helpToken)
	}
}

func TestCoreInstallAndVersionSwitchDynamicSubmitButton(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "v0.2.0"},
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// openCoreInstallForm: 默认最新稳定版 -> 确认提交 Enter；切到指定版本 -> 下一步 Enter。
	m.openCoreInstallForm()
	out := stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "确认提交 Enter") || strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreInstallForm default (upgrade) should show '确认提交 Enter' only:\n%s", out)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyDown}) // beta
	out = stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "确认提交 Enter") || strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreInstallForm beta should show '确认提交 Enter' only:\n%s", out)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyDown}) // pin
	out = stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreInstallForm pin should switch to '下一步 Enter':\n%s", out)
	}

	// openCoreVersionSwitchForm: 默认最新稳定版 -> 确认提交 Enter；切到指定版本 -> 下一步 Enter。
	m.openCoreVersionSwitchForm()
	out = stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "确认提交 Enter") || strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreVersionSwitchForm default (latest) should show '确认提交 Enter' only:\n%s", out)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyDown}) // prerelease
	out = stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "确认提交 Enter") || strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreVersionSwitchForm prerelease should show '确认提交 Enter' only:\n%s", out)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: tea.KeyDown}) // pin
	out = stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "下一步 Enter") {
		t.Fatalf("openCoreVersionSwitchForm pin should switch to '下一步 Enter':\n%s", out)
	}
}

func TestSecondaryModalsContextSummaryCoverageAnd80x24Borders(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		Service:   svc,
		BuildInfo: app.BuildInfo{Version: "v0.2.0"},
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)
	if m.status != nil {
		m.status.CoreVersion = "1.14.11"
	}

	testCert := cert.CertStatus{
		Tag:           "acme-main",
		Kind:          "managed",
		Domain:        "node.example.com",
		DaysRemaining: 62,
		BoundTargets:  []string{"hysteria2", "anytls"},
	}
	m.certs = append(m.certs, testCert)

	cases := []struct {
		name     string
		open     func()
		wantCtx  string
		wantText string
	}{
		{"core-install", func() { m.openCoreInstallForm() }, "1.14.11", "最低要求"},
		{"core-version-switch", func() { m.openCoreVersionSwitchForm() }, "v0.2.0", "订阅服务"},
		{"proto-edit", func() { m.openProtoEditForm(m.protocols[0]) }, m.protocols[0].DisplayName, "端口"},
		{"cert-set-domain", func() { m.openCertSetDomainForm(testCert.Tag, testCert.Domain) }, "acme-main", "62 天"},
		{"cert-bind", func() { m.openCertBindForm(testCert.Tag) }, "acme-main", "已绑定 2 项"},
		{"route-preset", func() { m.openQuickPresetMenu() }, "当前档位", "IP 策略"},
		{"server-network", func() { m.openServerNetworkForm() }, "当前输出模式", "客户端 IPv6"},
		{"sub-tls", func() { m.openSubTLSForm() }, "当前监听", "TLS:"},
		{"confirm-cert-remove", func() { m.confirmCertRemove(testCert) }, "acme-main", "已绑定 2 项"},
		{"confirm-stop-core", func() {
			m.openConfirmDialogWithContext("确认停止 sing-box 代理服务？", m.coreStopContext(), "连接将中断", "确认停止", "取消", helpFormCore, false, nil)
		}, "1.14.11", "服务状态"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m.form = nil
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
			tc.open()
			if m.form == nil || strings.TrimSpace(m.form.context) == "" {
				t.Fatalf("%s: expected non-empty form.context", tc.name)
			}
			out := stripDesignANSI(m.View().Content)
			if !strings.Contains(out, "▏") || !strings.Contains(out, tc.wantCtx) || !strings.Contains(out, tc.wantText) {
				t.Errorf("%s: missing expected context bar (%q / %q):\n%s", tc.name, tc.wantCtx, tc.wantText, out)
			}

			// 80x24 下带现状摘要条的弹窗必须完整封边、固定 24 行且不截断底边框。
			m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
			small := stripDesignANSI(m.View().Content)
			lines := strings.Split(small, "\n")
			if len(lines) != 24 {
				t.Errorf("%s @80x24: lines=%d want 24", tc.name, len(lines))
			}
			if !strings.Contains(small, "╭") || !strings.Contains(small, "╰") {
				t.Errorf("%s @80x24: missing rounded modal borders:\n%s", tc.name, small)
			}
		})
	}
}
