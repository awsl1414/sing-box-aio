package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func TestLiveModelModalCallbacks(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// 1. Dashboard action menu "sub" switches live Model.activeTab to viewSubscription.
	m.openDashboardActionMenu()
	if m.form == nil {
		t.Fatalf("expected dashboard action menu open")
	}
	subIdx := -1
	for i, it := range m.form.menuItems {
		if it.Value == "sub" {
			subIdx = i
			break
		}
	}
	if subIdx < 0 {
		t.Fatalf("missing 'sub' item in dashboard action menu")
	}
	m, _ = updateWithCmd(m, keyMsg("1")) // 'sub' is first item
	if m.activeTab != viewSubscription {
		t.Fatalf("expected activeTab=viewSubscription after dashboard menu 'sub', got %d", m.activeTab)
	}

	// 2. Core action menu "logs" switches live Model.coreSub to coreSubLogs.
	m.switchActiveTab(viewCore)
	m.openCoreActionMenu()
	if m.form == nil || m.form.menuItems[0].Value != "logs" {
		t.Fatalf("expected 'logs' as first item in core action menu")
	}
	m, _ = updateWithCmd(m, keyMsg("1"))
	if m.coreSub != coreSubLogs {
		t.Fatalf("expected coreSub=coreSubLogs after core menu 'logs', got %d", m.coreSub)
	}

	// 3. Subscription action menu "show_qr" switches live Model.subFmt to subFmtQR.
	m.switchActiveTab(viewSubscription)
	m.openSubscriptionActionMenu()
	if m.form == nil {
		t.Fatalf("expected subscription action menu open")
	}
	qrIdx := -1
	for i, it := range m.form.menuItems {
		if it.Value == "show_qr" {
			qrIdx = i
			break
		}
	}
	if qrIdx < 0 {
		t.Fatalf("missing 'show_qr' item in subscription action menu")
	}
	m.form.menuCursor = qrIdx
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if m.subFmt != subFmtQR {
		t.Fatalf("expected subFmt=subFmtQR after subscription menu 'show_qr', got %d", m.subFmt)
	}

	// 4. Form onSubmit calling setNotice updates live Model.notice directly.
	var dummy string
	af := newActiveForm("notice test", "", 100, func(m *Model) tea.Cmd {
		m.setNotice(noticeErr, "live notice applied")
		return nil
	}, newFormGroup(huh.NewInput().Title("Field").Value(&dummy)))
	m.openForm(af)
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if m.notice.kind != noticeErr || m.notice.text != "live notice applied" {
		t.Fatalf("expected live notice updated by form onSubmit, got %+v", m.notice)
	}
}

func TestSubmitStandardFormValidatesUnvisitedFields(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	val1 := "ok"
	val2 := "" // unvisited second field is empty (invalid!)
	submitted := false
	af := newActiveForm("validation test", "", 100, func(m *Model) tea.Cmd {
		submitted = true
		return nil
	}, newFormGroup(
		huh.NewInput().Title("First").Value(&val1).Validate(validateNonEmpty("First")),
		huh.NewInput().Title("Second").Value(&val2).Validate(validateNonEmpty("Second")),
	))
	m.openForm(af)

	// Directly click submit without ever visiting Second field.
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if submitted {
		t.Fatalf("submitStandardForm must block submission when unvisited field is invalid")
	}
	if m.form == nil {
		t.Fatalf("form must remain open when unvisited field fails validation")
	}
	pos, ok := focusedFormPosition(m.form.form)
	if !ok || pos.Field != 1 {
		t.Fatalf("expected focus moved to first failing field (index 1), got ok=%v pos=%+v", ok, pos)
	}

	// Type valid text into focused Second field and submit again -> should now succeed.
	for _, r := range "valid" {
		m, _ = updateWithCmd(m, keyMsg(string(r)))
	}
	m, _ = clickZoneCenter(t, m, "modal:submit")
	if !submitted || m.form != nil {
		t.Fatalf("expected submission to succeed once all fields valid (submitted=%v formNil=%v)", submitted, m.form == nil)
	}
}

func TestInFlightReadsWritesIsolationAndSpinnerTick(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})

	// runAction starts a write AND emits spinner.Tick when idle.
	writeCmd := m.runAction("writing...", "done", false, func(context.Context) error { return nil })
	if !m.isWriteBusy() || !m.isBusy() || m.inFlightWrites != 1 || m.inFlightReads != 0 {
		t.Fatalf("expected 1 in-flight write, got reads=%d writes=%d", m.inFlightReads, m.inFlightWrites)
	}
	if writeCmd == nil {
		t.Fatalf("expected non-nil cmd (spinner.Tick + work) from runAction")
	}
	if _, ok := findSpinnerTick(writeCmd); !ok {
		t.Fatalf("expected spinner.TickMsg produced by runAction cmd")
	}

	// Start concurrent read; completing read MUST NOT unlock active write.
	readCmd := m.beginRefresh()
	if readCmd != nil {
		// already busy, so no duplicate tick chain spawned
		t.Fatalf("expected nil tick cmd when already busy, got non-nil")
	}
	if m.inFlightReads != 1 || m.inFlightWrites != 1 {
		t.Fatalf("expected reads=1 writes=1, got reads=%d writes=%d", m.inFlightReads, m.inFlightWrites)
	}
	m, _ = updateWithCmd(m, snapshotMsg{})
	if !m.isWriteBusy() || m.inFlightWrites != 1 || m.inFlightReads != 0 {
		t.Fatalf("read completion must NOT unlock active write: reads=%d writes=%d", m.inFlightReads, m.inFlightWrites)
	}

	// Completing write clears busy state completely.
	m, _ = updateWithCmd(m, actionDoneMsg{summary: "done"})
	if m.isWriteBusy() || m.isBusy() {
		t.Fatalf("expected idle after write completion: reads=%d writes=%d", m.inFlightReads, m.inFlightWrites)
	}

	// runActionMsg also emits spinner.Tick from idle.
	msgCmd := m.runActionMsg("msg write...", false, func(context.Context) (string, noticeKind, error) {
		return "ok", noticeOK, nil
	})
	if _, ok := findSpinnerTick(msgCmd); !ok {
		t.Fatalf("expected spinner.TickMsg produced by runActionMsg cmd")
	}
	m.finishWrite()
}

func findSpinnerTick(cmd tea.Cmd) (spinner.TickMsg, bool) {
	if cmd == nil {
		return spinner.TickMsg{}, false
	}
	msg := cmd()
	switch v := msg.(type) {
	case spinner.TickMsg:
		return v, true
	case tea.BatchMsg:
		for _, sub := range v {
			if tick, ok := findSpinnerTick(sub); ok {
				return tick, true
			}
		}
	}
	return spinner.TickMsg{}, false
}

func TestNarrowViewportHeightMatchesTopCard(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 76, Height: 24})
	m = loadSnapshot(t, m)

	ctx := m.layoutContext()
	if ctx.isWide {
		t.Fatalf("expected narrow layout at width 76")
	}

	// Subscription narrow stacked height must match rendered top card height.
	wantSubH := viewportBoxHeight(max(ctx.bodyH-m.measureSubTopCardHeight(ctx.contentW), cardChromeLines+subFormatBarRows), subFormatBarRows)
	if m.subViewport.Height() != wantSubH {
		t.Fatalf("subViewport.Height()=%d, want %d", m.subViewport.Height(), wantSubH)
	}

	// Core state narrow stacked height must match rendered meta card height.
	m.switchActiveTab(viewCore)
	m.coreSub = coreSubState
	m.pageScroll[m.activeTab] = 4
	m, _ = updateWithCmd(m, keyMsg("right"))
	if m.pageScroll[m.activeTab] != 0 {
		t.Fatalf("expected pageScroll reset on keyboard coreSub switch, got %d", m.pageScroll[m.activeTab])
	}
	coreMetrics := sidebarWorkspaceMetrics(m.layoutContext(), coreSubLabels[:], "更多操作 a")
	wantOvH := viewportBoxHeight(max(coreMetrics.mainH-m.measureCoreStateCardHeight(coreMetrics.mainW), cardChromeLines+1), 0)
	if m.coreOverride.Height() != wantOvH {
		t.Fatalf("coreOverride.Height()=%d, want %d", m.coreOverride.Height(), wantOvH)
	}
}

func TestAtomicExportPermissionsOverwrite0644(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "sub", "export.json")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(outPath, []byte("old"), 0o644); err != nil {
		t.Fatalf("seed 0644 file: %v", err)
	}

	// Plaintext export MUST tighten permissions to 0o600 even when overwriting 0o644.
	if err := writeExportFileAtomic(outPath, []byte(`{"secret":"top"}`), app.PrivateFileMode); err != nil {
		t.Fatalf("writeExportFileAtomic plaintext: %v", err)
	}
	fi, err := os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Mode().Perm() != app.PrivateFileMode {
		t.Fatalf("plaintext export perm = %o, want %o", fi.Mode().Perm(), app.PrivateFileMode)
	}

	// Redacted export uses 0o644.
	if err := writeExportFileAtomic(outPath, []byte(`{"secret":"***"}`), app.PublicCertMode); err != nil {
		t.Fatalf("writeExportFileAtomic redacted: %v", err)
	}
	fi, err = os.Stat(outPath)
	if err != nil {
		t.Fatalf("stat redacted: %v", err)
	}
	if fi.Mode().Perm() != app.PublicCertMode {
		t.Fatalf("redacted export perm = %o, want %o", fi.Mode().Perm(), app.PublicCertMode)
	}
}

func TestValidateJSONObjectRejectsNullAndOverrideUsesFreshState(t *testing.T) {
	if err := validateJSONObject("null"); err == nil {
		t.Fatalf("expected validateJSONObject(\"null\") to fail")
	}
	if err := validateJSONObject(`{"a":1} trailing`); err == nil {
		t.Fatalf("expected validateJSONObject with trailing tokens to fail")
	}
	if err := validateJSONObject(`{"log":{"level":"warn"}}`); err != nil {
		t.Fatalf("expected valid object accepted, got %v", err)
	}
	if _, err := parseStrictJSONOverride("null"); err == nil {
		t.Fatalf("expected parseStrictJSONOverride(\"null\") to fail")
	}

	// Verify openOverrideEditForm loads fresh state from disk instead of overwriting from stale rawState.
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// Simulate concurrent disk update to Server.HostnameTag.
	diskSt, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("load disk state: %v", err)
	}
	diskSt.Server.HostnameTag = "concurrent-update-host"
	if err := state.NewStore(statePath).Save(diskSt); err != nil {
		t.Fatalf("save disk state: %v", err)
	}

	// Open override edit form and submit (using stale m.rawState in memory).
	m.openOverrideEditForm()
	if m.form == nil {
		t.Fatalf("expected override edit form open")
	}
	m.form.onSubmit(&m)
	// Execute the queued runAction work command? Call directly by inspecting Apply after updating via onSubmit:
	// Instead, trigger through submitStandardForm to get tea.Cmd and run work.
	m.openOverrideEditForm()
	cmd := m.submitStandardForm()
	if cmd == nil {
		t.Fatalf("expected non-nil cmd from override submit")
	}
	runActionWorkOnly(t, cmd)

	reloaded, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if reloaded.Server.HostnameTag != "concurrent-update-host" {
		t.Fatalf("override edit overwrote concurrent disk change: got %q, want %q", reloaded.Server.HostnameTag, "concurrent-update-host")
	}
}

func runActionWorkOnly(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			m2 := sub()
			if done, ok := m2.(actionDoneMsg); ok {
				if done.err != nil {
					t.Fatalf("action failed: %v", done.err)
				}
			}
		}
	}
}

func TestTUIParityMenusAndPureExePath(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 36})
	m = loadSnapshot(t, m)

	// exePath cached at NewModel time.
	if m.exePath == "" || m.coreBinaryPath() != m.exePath {
		t.Fatalf("expected cached exePath, got exePath=%q coreBinaryPath=%q", m.exePath, m.coreBinaryPath())
	}

	// Core action menu exposes sync_firewall.
	m.openCoreActionMenu()
	foundFW := false
	for _, it := range m.form.menuItems {
		if it.Value == "sync_firewall" {
			foundFW = true
		}
	}
	if !foundFW {
		t.Fatalf("expected sync_firewall in core action menu")
	}

	// Routing rulesets action menu exposes rs_sync_force.
	m.switchActiveTab(viewRouting)
	m.routeSub = routeSubRulesets
	m.openRoutingActionMenu()
	foundForce := false
	for _, it := range m.form.menuItems {
		if it.Value == "rs_sync_force" {
			foundForce = true
		}
	}
	if !foundForce {
		t.Fatalf("expected rs_sync_force in routing rulesets action menu")
	}

	// Hysteria2 edit form exposes gecko packet size inputs.
	var hy2SummaryFound bool
	for _, p := range m.protocols {
		if p.Name == "hysteria2" {
			m.openProtoEditForm(p)
			hy2SummaryFound = true
			break
		}
	}
	if !hy2SummaryFound {
		t.Fatalf("hysteria2 protocol not found")
	}
	// Expand advanced group by inspecting fields registered in formMouseState across conditional groups.
	foundMin, foundMax := false, false
	for g := 1; g <= 3; g++ {
		for _, cf := range m.form.mouse.groupFields(g) {
			view := cf.inner.View()
			if strings.Contains(view, "gecko 最小包长") {
				foundMin = true
			}
			if strings.Contains(view, "gecko 最大包长") {
				foundMax = true
			}
		}
	}
	if !foundMin || !foundMax {
		t.Fatalf("expected gecko min/max packet size fields in hysteria2 edit form (min=%v max=%v)", foundMin, foundMax)
	}
}
