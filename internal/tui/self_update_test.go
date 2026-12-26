package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

func TestCoreMenuDistinguishesKernelAndSelfUpdate(t *testing.T) {
	m := NewModel(Options{
		BuildInfo: app.BuildInfo{Version: "v0.1.0"},
		Service:   service.NewService(service.Deps{}),
	})
	m.width = 120
	m.height = 40
	m.activeTab = viewCore
	m.coreSub = coreSubService

	_ = m.openCoreActionMenu()
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatalf("expected action menu open, got %+v", m.form)
	}
	var foundKernel, foundCheck, foundSwitch bool
	for _, it := range m.form.menuItems {
		if it.Value == "install" && strings.Contains(it.Label, "sing-box") && strings.Contains(it.Label, "内核") {
			foundKernel = true
		}
		if it.Value == "check_update" && strings.Contains(it.Label, "sing-box-aio") && strings.Contains(it.Label, "检查") {
			foundCheck = true
		}
		if it.Value == "version_switch" && strings.Contains(it.Label, "sing-box-aio") && strings.Contains(it.Label, "切换") {
			foundSwitch = true
		}
	}
	if !foundKernel || !foundCheck || !foundSwitch {
		t.Fatalf("core menu must clearly distinguish kernel (%v), check_update (%v), version_switch (%v)", foundKernel, foundCheck, foundSwitch)
	}

	// 打开版本切换表单并支持 Esc 取消。
	m.form = nil
	_ = m.openCoreVersionSwitchForm()
	if m.form == nil || m.form.kind != formKindStandard {
		t.Fatalf("expected version-switch form open, got %+v", m.form)
	}
	if !strings.Contains(m.form.title, "sing-box-aio") {
		t.Fatalf("unexpected form title: %q", m.form.title)
	}
	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m2 := updated.(Model)
	if m2.form != nil {
		t.Fatal("expected Esc to close version-switch form")
	}

	// 验证检查结果与更新结果弹窗包含关键信息。
	updated, _ = m2.Update(selfUpdateCheckedMsg{
		res: &selfupdate.CheckResult{
			CurrentVersion:  "v0.1.0",
			LatestVersion:   "v0.1.1",
			UpdateAvailable: true,
			AssetName:       "sing-box-aio-linux-amd64",
		},
	})
	m3 := updated.(Model)
	if m3.form == nil || !strings.Contains(m3.form.title, "新版本") || !strings.Contains(m3.form.menuDesc, "v0.1.1") || !strings.Contains(m3.form.context, "v0.1.0") {
		t.Fatalf("unexpected check result modal: %+v", m3.form)
	}
	m3.form = nil

	updated, _ = m3.Update(selfUpdateAppliedMsg{
		res: &selfupdate.UpdateResult{
			PreviousVersion:     "v0.1.0",
			TargetVersion:       "v0.1.1",
			Updated:             true,
			SubServiceWasActive: true,
			SubServiceRestarted: true,
		},
	})
	m4 := updated.(Model)
	if m4.form == nil || !strings.Contains(m4.form.menuDesc, "按 q 退出后重新运行 sbaio") || !strings.Contains(m4.form.context, "已自动重启") {
		t.Fatalf("unexpected apply result modal: %+v", m4.form)
	}

	// 验证 View() 渲染后暴露 core:check-update、core:version-switch 与 core:upgrade 点击区。
	m4.form = nil
	_ = m4.View()
	if _, ok := m4.zones.rectFor("core:check-update"); !ok {
		t.Fatal("expected core:check-update zone in Tab 6 core view")
	}
	if _, ok := m4.zones.rectFor("core:version-switch"); !ok {
		t.Fatal("expected core:version-switch zone in Tab 6 core view")
	}
	if _, ok := m4.zones.rectFor("core:upgrade"); !ok {
		t.Fatal("expected core:upgrade zone in Tab 6 core view")
	}
	_ = context.Background()
}
