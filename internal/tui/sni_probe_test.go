package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestProtocolsVLESSRealitySNIProbeMenuAndApply(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cfgPath := filepath.Join(dir, "config.json")

	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Core.ConfigPath = cfgPath
	st.Core.Version = "1.14.11"
	st.Server.IPv4 = "203.0.113.10"
	st.Certificates.SelfSigned.CertPath = filepath.Join(dir, "self.pem")
	st.Certificates.SelfSigned.KeyPath = filepath.Join(dir, "self.key")
	st.Protocols.VLESSReality.SNI = "www.nvidia.com"
	if err := state.NewStore(statePath).Save(st); err != nil {
		t.Fatalf("Save state: %v", err)
	}

	probed := false
	svc := service.NewService(service.Deps{
		Store:          state.NewStore(statePath),
		Core:           &fakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 11}},
		Cert:           &fakeCertMgr{statuses: []cert.CertStatus{{Tag: "self_signed", Kind: "self_signed"}}},
		ServiceManager: &fakeSvcMgr{active: true},
		Firewall:       fakeFirewall{},
		APIClient:      func(*state.State) service.ControlAPI { return &fakeAPI{conns: 1} },
		HostProber: func(context.Context, sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{OSName: "Debian", Arch: "amd64", PublicIPv4: "203.0.113.10"}, nil
		},
		SNIProber: func(_ context.Context, _ []string) []sys.SNIProbeResult {
			probed = true
			return []sys.SNIProbeResult{
				{
					Host:        "learn.microsoft.com",
					OK:          true,
					TLSVersion:  "TLSv1.3",
					ALPN:        "h2",
					HandshakeMS: 24,
					Note:        "支持 TLS 1.3 与 h2",
				},
				{
					Host:        "apple.com",
					OK:          false,
					TLSVersion:  "TLSv1.3",
					ALPN:        "http/1.1",
					HandshakeMS: 19,
					Note:        "仅协商 http/1.1，不支持 h2（不建议用于 Reality）",
				},
			}
		},
	})

	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, m.loadSnapshotCmd()())
	m.activeTab = viewProtocols
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// Locate vless_reality row.
	realityIdx := -1
	for i, p := range m.protocols {
		if p.Name == "vless_reality" {
			realityIdx = i
			break
		}
	}
	if realityIdx < 0 {
		t.Fatal("vless_reality not found in protocols list")
	}

	// Open action menu on vless_reality and verify probe item is present.
	m.protoCursor = realityIdx
	_ = m.openProtocolActionMenu(m.protocols[realityIdx])
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("expected action menu for vless_reality")
	}
	probeIdx := -1
	for i, it := range m.form.menuItems {
		if it.Value == "probe_sni" && strings.Contains(it.Label, "实测推荐伪装域名 (SNI)") {
			probeIdx = i
			break
		}
	}
	if probeIdx < 0 {
		t.Fatalf("expected 实测推荐伪装域名 (SNI) action in menu, got %+v", m.form.menuItems)
	}

	// Verify non-reality protocol does NOT show SNI probe item.
	for _, p := range m.protocols {
		if p.Name == "hysteria2" {
			m.form = nil
			_ = m.openProtocolActionMenu(p)
			for _, it := range m.form.menuItems {
				if it.Value == "probe_sni" {
					t.Fatal("hysteria2 action menu must not show Reality SNI probe")
				}
			}
			break
		}
	}

	// Trigger probe from vless_reality action menu.
	m.form = nil
	_ = m.openProtocolActionMenu(m.protocols[realityIdx])
	cmd := m.executeActionMenuItem(probeIdx)
	if cmd == nil {
		t.Fatal("expected async probe command")
	}
	probeMsg := extractBatchMsg(t, cmd, func(msg tea.Msg) bool {
		_, ok := msg.(sniProbeLoadedMsg)
		return ok
	})
	if !probed {
		t.Fatal("expected offline SNIProber to be called")
	}

	// Handle loaded results -> clickable result menu.
	m, _ = updateWithCmd(m, probeMsg)
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("expected SNI probe result menu")
	}
	if len(m.form.menuItems) != 3 {
		t.Fatalf("expected 3 menu items (2 results + cancel), got %+v", m.form.menuItems)
	}
	if m.form.menuItems[0].Label != "learn.microsoft.com — ✓ 24ms · TLSv1.3 / h2" {
		t.Fatalf("unexpected passing item label: %q", m.form.menuItems[0].Label)
	}
	if !strings.Contains(m.form.menuItems[1].Label, "apple.com — ✗ 19ms · TLSv1.3 / http/1.1") {
		t.Fatalf("unexpected failing item label: %q", m.form.menuItems[1].Label)
	}

	// Clicking unqualified item must NOT update state.json.
	skipCmd := m.executeActionMenuItem(1)
	if skipCmd == nil {
		t.Fatal("expected warning notice command for unqualified click")
	}
	skipMsg := extractBatchMsg(t, skipCmd, func(msg tea.Msg) bool {
		_, ok := msg.(actionDoneMsg)
		return ok
	})
	m, _ = updateWithCmd(m, skipMsg)
	if m.notice.kind != noticeWarn || !strings.Contains(m.notice.text, "apple.com") {
		t.Fatalf("expected warning notice for unqualified host, got %+v", m.notice)
	}
	afterSkip, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("Load state after skip: %v", err)
	}
	if afterSkip.Protocols.VLESSReality.SNI != "www.nvidia.com" {
		t.Fatalf("unqualified click must not change SNI, got %q", afterSkip.Protocols.VLESSReality.SNI)
	}

	// Reopen result menu and click qualified item -> updates state.json & reloads.
	m, _ = updateWithCmd(m, probeMsg)
	applyCmd := m.executeActionMenuItem(0)
	if applyCmd == nil {
		t.Fatal("expected apply command for qualified SNI")
	}
	doneMsg := extractBatchMsg(t, applyCmd, func(msg tea.Msg) bool {
		_, ok := msg.(actionDoneMsg)
		return ok
	})
	m, _ = updateWithCmd(m, doneMsg)
	if m.notice.kind != noticeOK || !strings.Contains(m.notice.text, "learn.microsoft.com") {
		t.Fatalf("expected OK notice applying learn.microsoft.com, got %+v", m.notice)
	}
	afterApply, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("Load state after apply: %v", err)
	}
	if afterApply.Protocols.VLESSReality.SNI != "learn.microsoft.com" {
		t.Fatalf("SNI = %q, want learn.microsoft.com", afterApply.Protocols.VLESSReality.SNI)
	}
}

func extractBatchMsg(t *testing.T, cmd tea.Cmd, match func(tea.Msg) bool) tea.Msg {
	t.Helper()
	var found tea.Msg
	var walk func(c tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil || found != nil {
			return
		}
		msg := c()
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				walk(sub)
			}
			return
		}
		if match(msg) {
			found = msg
		}
	}
	walk(cmd)
	if found == nil {
		t.Fatal("expected matching message from command batch")
	}
	return found
}
