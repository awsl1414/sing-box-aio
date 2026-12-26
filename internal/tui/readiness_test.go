package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestProtocolReadinessBadgesDetailsAndGuidance(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{Service: svc, StatePath: statePath})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	// 切换到协议页。
	m, _ = updateWithCmd(m, keyMsg("2"))
	if m.activeTab != viewProtocols {
		t.Fatalf("expected viewProtocols, got %d", m.activeTab)
	}
	rendered := stripDesignANSI(m.renderProtocols(120))
	for _, want := range []string{"已启用", "可启用", "待配置", "启用条件", "客户端兼容"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("protocols view missing %q:\n%s", want, rendered)
		}
	}

	// 找到 naive（无真实域名证书）并按 Space，应弹出前往证书中心的引导菜单并可跳转到 viewCerts。
	naiveIdx := -1
	vmessIdx := -1
	for i, p := range m.protocols {
		if p.Name == "naive" {
			naiveIdx = i
		}
		if p.Name == "vmess_ws" {
			vmessIdx = i
		}
	}
	if naiveIdx < 0 || vmessIdx < 0 {
		t.Fatalf("missing naive or vmess_ws in protocol list")
	}

	m.protoCursor = naiveIdx
	naiveRendered := stripDesignANSI(m.renderProtocols(120))
	if !strings.Contains(naiveRendered, "✗") || !strings.Contains(naiveRendered, "真实域名证书") {
		t.Fatalf("naive detail card missing unsatisfied checklist:\n%s", naiveRendered)
	}
	m, _ = updateWithCmd(m, keyMsg("space"))
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatalf("expected action menu when toggling unconfigured naive without domain certs, got %+v", m.form)
	}
	if !strings.Contains(m.form.title, "真实域名证书") {
		t.Fatalf("unexpected naive guidance title: %q", m.form.title)
	}
	if !strings.Contains(m.form.menuDesc, ">= 1.19.36") {
		t.Fatalf("unexpected naive guidance desc: %q", m.form.menuDesc)
	}
	// 选第 1 项跳转到证书中心（通过 switchTabMsg 更新当前 Model）。
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("enter"))
	if cmd != nil {
		m, _ = updateWithCmd(m, cmd())
	}
	if m.activeTab != viewCerts {
		t.Fatalf("expected naive guidance option 1 to navigate to viewCerts, got %d", m.activeTab)
	}

	// 切回协议页，找到 vmess_ws 并按 Space，应弹出「配置并启用 · VMess-WS(TLS)」表单。
	m, _ = updateWithCmd(m, keyMsg("2"))
	m.protoCursor = vmessIdx
	m, _ = updateWithCmd(m, keyMsg("space"))
	if m.form == nil || m.form.kind != formKindStandard {
		t.Fatalf("expected standard configure-and-enable form for vmess_ws, got %+v", m.form)
	}
	if !strings.Contains(m.form.title, "配置并启用") || !strings.Contains(m.form.title, "VMess-WS(TLS)") {
		t.Fatalf("unexpected vmess_ws form title: %q", m.form.title)
	}
}
