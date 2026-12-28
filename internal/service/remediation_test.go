package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type spyCertManager struct {
	CertManager
	mu         sync.Mutex
	boundCalls []string
}

func (m *spyCertManager) Bind(st *state.State, target, tag string) error {
	m.mu.Lock()
	m.boundCalls = append(m.boundCalls, target+"="+tag)
	m.mu.Unlock()
	if m.CertManager != nil {
		return m.CertManager.Bind(st, target, tag)
	}
	return nil
}

type failingSaveStore struct {
	StateStore
	loadErr error
	saveErr error
}

func (s *failingSaveStore) Load() (*state.State, error) {
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	return s.StateStore.Load()
}

func (s *failingSaveStore) Save(st *state.State) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	return s.StateStore.Save(st)
}

type ctxCapturingFW struct {
	*fakeFirewall
	mu           sync.Mutex
	applyCtxErrs []error
	cleanCtxErrs []error
	cleanCalls   int
}

func (f *ctxCapturingFW) Apply(ctx context.Context, plan sys.FirewallPlan) error {
	f.mu.Lock()
	f.applyCtxErrs = append(f.applyCtxErrs, ctx.Err())
	f.mu.Unlock()
	return f.fakeFirewall.Apply(ctx, plan)
}

func (f *ctxCapturingFW) Cleanup(ctx context.Context) error {
	f.mu.Lock()
	f.cleanCalls++
	f.cleanCtxErrs = append(f.cleanCtxErrs, ctx.Err())
	f.mu.Unlock()
	return f.fakeFirewall.Cleanup(ctx)
}

type ctxCapturingSvcMgr struct {
	*fakeServiceManager
	mu            sync.Mutex
	reloadCtxErrs []error
	restCtxErrs   []error
}

func (m *ctxCapturingSvcMgr) Reload(ctx context.Context, name string) error {
	m.mu.Lock()
	m.reloadCtxErrs = append(m.reloadCtxErrs, ctx.Err())
	m.mu.Unlock()
	return m.fakeServiceManager.Reload(ctx, name)
}

func (m *ctxCapturingSvcMgr) Restart(ctx context.Context, name string) error {
	m.mu.Lock()
	m.restCtxErrs = append(m.restCtxErrs, ctx.Err())
	m.mu.Unlock()
	return m.fakeServiceManager.Restart(ctx, name)
}

func TestStreamCoreLogsAndNFTDropChainWarning(t *testing.T) {
	env := newTestEnv(t, true)
	env.svcMgr.streamOut = "line-1\nline-2\n"
	var out, errBuf bytes.Buffer
	if err := env.svc.StreamCoreLogs(context.Background(), 10, &out, &errBuf); err != nil {
		t.Fatalf("StreamCoreLogs: %v", err)
	}
	if out.String() != "line-1\nline-2\n" {
		t.Fatalf("unexpected stream output: %q", out.String())
	}

	env.svcMgr.streamErr = errors.New("journal failed")
	if err := env.svc.StreamCoreLogs(context.Background(), 10, &out, &errBuf); err == nil {
		t.Fatalf("expected error from StreamCoreLogs")
	}

	nftJSON := `{"nftables":[{"chain":{"family":"inet","table":"filter","name":"input","hook":"input","policy":"drop"}}]}`
	env.svc.deps.SysRunner = doctorFakeRunner{
		outputs: map[string]string{
			"nft -j list ruleset": nftJSON,
		},
	}
	fwRes, err := env.svc.SyncFirewall(context.Background())
	if err != nil {
		t.Fatalf("SyncFirewall: %v", err)
	}
	if len(fwRes.Warnings) == 0 || !strings.Contains(fwRes.Warnings[0], "inet filter input") {
		t.Fatalf("expected NFT drop chain warning, got %v", fwRes.Warnings)
	}

	st, _ := env.store.Load()
	applyRes, err := env.svc.Apply(context.Background(), st)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(applyRes.Warnings) == 0 || !strings.Contains(applyRes.Warnings[0], "inet filter input") {
		t.Fatalf("expected NFT drop chain warning on Apply, got %v", applyRes.Warnings)
	}
}

func TestApplyDashboardExternalUIDir(t *testing.T) {
	env := newTestEnv(t, true)
	var capturedOpts render.ServerRenderOptions
	env.svc.deps.RenderServer = func(st *state.State, opts render.ServerRenderOptions) ([]byte, error) {
		capturedOpts = opts
		return render.RenderServerConfig(st, opts)
	}
	st, _ := env.store.Load()
	st.Core.API.Enabled = true
	st.Core.API.DashboardEnabled = true
	if _, err := env.svc.Apply(context.Background(), st); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if capturedOpts.ExternalUIDir != app.DefaultDashboardDir {
		t.Fatalf("ExternalUIDir = %q, want %q", capturedOpts.ExternalUIDir, app.DefaultDashboardDir)
	}
}

func TestApplyFirstRunAndCancelledCtxRollback(t *testing.T) {
	t.Run("first run removes state, lock, config and cleans firewall", func(t *testing.T) {
		env := newTestEnv(t, false)
		fw := &ctxCapturingFW{fakeFirewall: newFakeFirewall()}
		env.svc.deps.Firewall = fw
		env.svcMgr.statuses[sys.SingBoxServiceName] = sys.ServiceStatus{Name: sys.SingBoxServiceName, Active: true, State: "active"}
		env.svc.deps.HealthProbe = func(_ context.Context, _ *state.State) error {
			return errors.New("probe boom")
		}

		st, err := state.DefaultState()
		if err != nil {
			t.Fatal(err)
		}
		st.Core.ConfigPath = env.configPath
		ss, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
			SNI: "first.example.com", ValidDays: 30,
			CertPath: filepath.Join(env.certDir, "self.pem"),
			KeyPath:  filepath.Join(env.certDir, "self.key"),
		})
		if err != nil {
			t.Fatal(err)
		}
		st.Certificates.SelfSigned = state.SelfSignedCertConfig{
			CertPath: ss.CertPath, KeyPath: ss.KeyPath, SHA256: ss.SHA256, SNI: ss.SNI,
		}

		res, err := env.svc.Apply(context.Background(), st)
		if err == nil || !res.RolledBack {
			t.Fatalf("expected rollback on first-run probe failure, res=%+v err=%v", res, err)
		}
		for _, p := range []string{env.configPath, env.statePath} {
			if _, statErr := os.Stat(p); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("expected %s removed on first-run rollback, statErr=%v", p, statErr)
			}
		}
		// 保留空的 state.json.lock 避免并发进程出现 flock inode 分裂竞态。
		if _, statErr := os.Stat(env.statePath + ".lock"); statErr != nil {
			t.Fatalf("expected %s preserved on first-run rollback to avoid flock inode split, statErr=%v", env.statePath+".lock", statErr)
		}
		if fw.cleanCalls != 1 {
			t.Fatalf("expected firewall cleanup called once on first-run rollback, got %d", fw.cleanCalls)
		}
	})

	t.Run("cancelled caller ctx still executes rollback with live ctx", func(t *testing.T) {
		env := newTestEnv(t, true)
		fw := &ctxCapturingFW{fakeFirewall: newFakeFirewall()}
		sm := &ctxCapturingSvcMgr{fakeServiceManager: env.svcMgr}
		env.svc.deps.Firewall = fw
		env.svc.deps.ServiceManager = sm
		env.svc.deps.HealthProbe = func(_ context.Context, _ *state.State) error {
			return context.Canceled
		}
		st, _ := env.store.Load()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		res, err := env.svc.Apply(ctx, st)
		if err == nil || !res.RolledBack {
			t.Fatalf("expected rollback, res=%+v err=%v", res, err)
		}
		if len(fw.applyCtxErrs) < 2 || fw.applyCtxErrs[len(fw.applyCtxErrs)-1] != nil {
			t.Fatalf("expected rollback firewall Apply to use live ctx, got %v", fw.applyCtxErrs)
		}
		if len(sm.reloadCtxErrs) == 0 || sm.reloadCtxErrs[len(sm.reloadCtxErrs)-1] != nil {
			t.Fatalf("expected rollback Reload to use live ctx, got %v", sm.reloadCtxErrs)
		}
	})

	t.Run("probeServiceHealth catches async crash on settle poll", func(t *testing.T) {
		env := newTestEnv(t, true)
		env.svc.healthCheckDelay = time.Millisecond
		calls := 0
		env.svcMgr.onStatus = func(name string) (sys.ServiceStatus, error) {
			if name != sys.SingBoxServiceName {
				return sys.ServiceStatus{Name: name, Active: false, State: "inactive"}, nil
			}
			calls++
			// Call 1 (pre-reload check): active; Call 2 (poll 0): active; Call 3 (poll 1): crashed!
			if calls <= 2 {
				return sys.ServiceStatus{Name: name, Active: true, State: "active"}, nil
			}
			return sys.ServiceStatus{Name: name, Active: false, State: "failed"}, nil
		}
		st, _ := env.store.Load()
		res, err := env.svc.Apply(context.Background(), st)
		if err == nil || !res.RolledBack {
			t.Fatalf("expected async crash detected and rolled back, res=%+v err=%v", res, err)
		}
	})
}

func TestCertBindRemoveRestartOnTLSModeChangeAndSubServerNoSIGHUP(t *testing.T) {
	env := newTestEnv(t, true)
	ctx := context.Background()
	st, _ := env.store.Load()
	env.svcMgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{
		Name: sys.SubServerServiceName, Active: true, Enabled: true, State: "active",
	}
	st.Subscription.Server.Enabled = true
	st.Subscription.Server.TLSMode = "none"
	st.Certificates.Managed = append(st.Certificates.Managed, state.ManagedCert{
		Tag: "sub-tls", SourceType: "local", Mode: "copy",
		CertPath: st.Certificates.SelfSigned.CertPath,
		KeyPath:  st.Certificates.SelfSigned.KeyPath,
	})
	if err := env.store.Save(st); err != nil {
		t.Fatal(err)
	}

	env.svcMgr.actions = nil
	env.subRef.calls = 0
	if _, err := env.svc.CertBind(ctx, "sub-server", "sub-tls"); err != nil {
		t.Fatalf("CertBind sub-server: %v", err)
	}
	if !slices.Contains(env.svcMgr.actions, "restart:"+sys.SubServerServiceName) {
		t.Fatalf("expected sub-server restarted on TLSMode transition, actions=%v", env.svcMgr.actions)
	}
	if env.subRef.calls != 0 {
		t.Fatalf("expected no SIGHUP SubRefresher on TLSMode transition, got %d", env.subRef.calls)
	}

	// CertRemove (force) clearing sub-server cert_ref transitions TLSMode and restarts sub-server.
	env.svcMgr.actions = nil
	env.subRef.calls = 0
	if _, err := env.svc.CertRemove(ctx, "sub-tls", true); err != nil {
		t.Fatalf("CertRemove sub-tls: %v", err)
	}
	if !slices.Contains(env.svcMgr.actions, "restart:"+sys.SubServerServiceName) {
		t.Fatalf("expected sub-server restarted on CertRemove TLSMode transition, actions=%v", env.svcMgr.actions)
	}
	if env.subRef.calls != 0 {
		t.Fatalf("expected no SIGHUP SubRefresher on CertRemove TLSMode transition, got %d", env.subRef.calls)
	}

	// SubServerEnable (start) & SubServerRotateToken (restart) must NOT call SubRefresher.
	env.subRef.calls = 0
	resStart, err := env.svc.SubServerEnable(ctx)
	if err != nil || resStart.ServiceAction != "started" || env.subRef.calls != 0 {
		t.Fatalf("SubServerEnable should skip SubRefresher after start: res=%+v calls=%d err=%v", resStart, env.subRef.calls, err)
	}
	env.subRef.calls = 0
	resRot, err := env.svc.SubServerRotateToken(ctx)
	if err != nil || resRot.ServiceAction != "restarted" || env.subRef.calls != 0 {
		t.Fatalf("SubServerRotateToken should skip SubRefresher after restart: res=%+v calls=%d err=%v", resRot, env.subRef.calls, err)
	}
	// When sub-server is inactive, action is "skipped" and SubRefresher IS invoked.
	env.svcMgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{Name: sys.SubServerServiceName, Active: false, State: "inactive"}
	env.subRef.calls = 0
	resSkip, err := env.svc.SubServerRotateToken(ctx)
	if err != nil || resSkip.ServiceAction != "skipped" || env.subRef.calls != 1 {
		t.Fatalf("SubServerRotateToken should invoke SubRefresher when skipped: res=%+v calls=%d err=%v", resSkip, env.subRef.calls, err)
	}
}

func TestCertSelfSignRollbackReloadsAndCertSyncAlertsOnReloadErr(t *testing.T) {
	t.Run("CertSelfSign restores cert/key and reloads active sing-box with live ctx", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		origCert, _ := os.ReadFile(st.Certificates.SelfSigned.CertPath)
		origKey, _ := os.ReadFile(st.Certificates.SelfSigned.KeyPath)

		sm := &ctxCapturingSvcMgr{fakeServiceManager: env.svcMgr}
		env.svc.deps.ServiceManager = sm
		env.svc.deps.HealthProbe = func(_ context.Context, _ *state.State) error {
			return errors.New("apply failed")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := env.svc.CertSelfSign(ctx, CertSelfSignOptions{SNI: "fail.example.com"}); err == nil {
			t.Fatalf("expected CertSelfSign error")
		}
		gotCert, _ := os.ReadFile(st.Certificates.SelfSigned.CertPath)
		gotKey, _ := os.ReadFile(st.Certificates.SelfSigned.KeyPath)
		if !bytes.Equal(origCert, gotCert) || !bytes.Equal(origKey, gotKey) {
			t.Fatalf("expected original self-signed cert/key restored")
		}
		if len(sm.reloadCtxErrs) == 0 || sm.reloadCtxErrs[len(sm.reloadCtxErrs)-1] != nil {
			t.Fatalf("expected rollback reload with live ctx, got %v", sm.reloadCtxErrs)
		}
	})

	t.Run("reloadServicesWithCheck skips inactive sing-box and propagates sub-server restart error", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		st.Subscription.Server.Enabled = true
		st.Subscription.Server.TLSMode = "self_signed"
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}
		env.svcMgr.statuses[sys.SingBoxServiceName] = sys.ServiceStatus{Name: sys.SingBoxServiceName, Active: false, State: "inactive"}
		env.svcMgr.statuses[sys.SubServerServiceName] = sys.ServiceStatus{Name: sys.SubServerServiceName, Active: true, State: "active"}
		env.svcMgr.restartErr = errors.New("sub restart boom")
		env.svcMgr.reloadAlways = true
		env.svcMgr.actions = nil

		_, err := env.svc.CertReload(context.Background())
		if err == nil || !strings.Contains(err.Error(), "sub restart boom") {
			t.Fatalf("expected sub-server restart error propagated, got %v", err)
		}
		if slices.Contains(env.svcMgr.actions, "reload:"+sys.SingBoxServiceName) {
			t.Fatalf("inactive sing-box must NOT be reloaded, actions=%v", env.svcMgr.actions)
		}
	})

	t.Run("CertSync still dispatches Telegram alerts on reload error", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		st.Subscription.Telegram = state.TelegramConfig{Enabled: true, BotToken: "tok", ChatID: "123"}
		st.Protocols.AnyTLS.Enabled = true
		st.Protocols.AnyTLS.CertRef = "main-cert"
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}
		env.svc.deps.Cert = &fakeCertSyncMgr{
			CertManager: env.svc.deps.Cert,
			results:     []*cert.SyncResult{{Tag: "main-cert", Changed: true, NeedsReload: true}},
		}
		env.svcMgr.reloadErr = errors.New("reload boom")
		env.svcMgr.restartErr = errors.New("restart boom")
		env.svcMgr.reloadAlways = true

		rep, err := env.svc.CertSync(context.Background(), "", cert.SyncOptions{})
		if err == nil {
			t.Fatalf("expected reload error from CertSync")
		}
		if rep == nil || rep.AlertsSent == 0 || len(env.tg.messages) == 0 {
			t.Fatalf("expected Telegram alerts dispatched even on reload error, rep=%+v msgs=%v", rep, env.tg.messages)
		}
	})
}

func TestCoreInstallErrorsAndUpgradeRollback(t *testing.T) {
	t.Run("installCore returns non-ErrNotFound store errors", func(t *testing.T) {
		env := newTestEnv(t, true)
		env.svc.deps.Store = &failingSaveStore{
			StateStore: env.store,
			loadErr:    app.PermissionError("permission_denied", "no read", nil),
		}
		if _, err := env.svc.CoreInstall(context.Background(), core.InstallOptions{}); err == nil || app.ExitCodeOf(err) != app.ExitPermission {
			t.Fatalf("expected ExitPermission propagated, got %v", err)
		}
	})

	t.Run("CoreUpgrade restores backup binary on restart failure", func(t *testing.T) {
		env := newTestEnv(t, true)
		binDir := t.TempDir()
		binPath := filepath.Join(binDir, "sing-box")
		bakPath := binPath + ".bak"
		_ = os.WriteFile(binPath, []byte("new-bad-bin"), 0o755)
		_ = os.WriteFile(bakPath, []byte("old-good-bin"), 0o755)
		st, _ := env.store.Load()
		st.Core.Version = "1.14.10"
		st.Core.BinaryPath = binPath
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}
		env.core.installRes = &core.InstallResult{
			Version:    "1.14.12",
			BinaryPath: binPath,
			BackupPath: bakPath,
		}
		env.svcMgr.restartErr = errors.New("bad binary crash")

		_, err := env.svc.CoreUpgrade(context.Background(), core.InstallOptions{Version: "1.14.12"})
		if err == nil {
			t.Fatalf("expected CoreUpgrade error")
		}
		gotBin, _ := os.ReadFile(binPath)
		if string(gotBin) != "old-good-bin" {
			t.Fatalf("expected backup binary restored, got %q", string(gotBin))
		}
		afterSt, _ := env.store.Load()
		if afterSt.Core.Version != "1.14.10" {
			t.Fatalf("expected state version rolled back to 1.14.10, got %s", afterSt.Core.Version)
		}
		if len(env.svcMgr.actions) < 2 || env.svcMgr.actions[len(env.svcMgr.actions)-1] != "restart:"+sys.SingBoxServiceName {
			t.Fatalf("expected restart called for rollback, actions=%v", env.svcMgr.actions)
		}
	})
}

func TestScheduleQuotingAndRollback(t *testing.T) {
	execCmd := buildScheduleExec("/opt/my bin/sing-box'aio", "/etc/it's $HOME/state.json", "cert sync")
	if execCmd != "'/opt/my bin/sing-box'\\''aio' --state '/etc/it'\\''s $HOME/state.json' cert sync" {
		t.Fatalf("unexpected quoted execCmd: %s", execCmd)
	}

	env := newTestEnv(t, true)
	st, _ := env.store.Load()
	st.Certificates.SyncSchedule.Enabled = false
	st.Certificates.SyncSchedule.Interval = ""
	st.Routing.Ruleset.Schedule.Enabled = true
	st.Routing.Ruleset.Schedule.Interval = "6h"
	if err := env.store.Save(st); err != nil {
		t.Fatal(err)
	}
	env.svc.deps.Store = &failingSaveStore{
		StateStore: env.store,
		saveErr:    errors.New("disk full"),
	}
	if _, err := env.svc.CertScheduleSet(context.Background(), "12h", 14); err == nil {
		t.Fatalf("expected saveState error")
	}
	if !slices.Contains(env.schedMgr.disabled, sys.CertSyncScheduleName) {
		t.Fatalf("expected CertSyncSchedule disabled on rollback when previously disabled, disabled=%v", env.schedMgr.disabled)
	}
	if _, err := env.svc.RouteRulesetScheduleSet(context.Background(), "1d"); err == nil {
		t.Fatalf("expected saveState error")
	}
	if env.schedMgr.intervals[sys.RulesetSyncScheduleName] != 6*time.Hour {
		t.Fatalf("expected RulesetSyncSchedule restored to 6h on rollback, got %v", env.schedMgr.intervals[sys.RulesetSyncScheduleName])
	}
	if _, err := env.svc.RouteRulesetScheduleDisable(context.Background()); err == nil {
		t.Fatalf("expected saveState error on disable")
	}
	if env.schedMgr.intervals[sys.RulesetSyncScheduleName] != 6*time.Hour {
		t.Fatalf("expected RulesetSyncSchedule restored to 6h after failed disable, got %v", env.schedMgr.intervals[sys.RulesetSyncScheduleName])
	}
}

func TestProtoSetAllTLSCertBindAndPortConflicts(t *testing.T) {
	t.Run("ProtoSet routes all 6 TLS protocols through Cert.Bind", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		st.Certificates.Managed = append(st.Certificates.Managed, state.ManagedCert{
			Tag: "shared-tls", SourceType: "local", Mode: "copy",
			CertPath: st.Certificates.SelfSigned.CertPath,
			KeyPath:  st.Certificates.SelfSigned.KeyPath,
		})
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}
		spy := &spyCertManager{CertManager: env.certMgr}
		env.svc.deps.Cert = spy

		ref := "shared-tls"
		protos := []string{"hysteria2", "anytls", "tuic_v5", "vmess_ws", "naive", "vless_httpupgrade_ech"}
		for _, p := range protos {
			if _, err := env.svc.ProtoSet(context.Background(), p, ProtoSetOptions{CertRef: &ref}); err != nil {
				t.Fatalf("ProtoSet(%s) cert_ref: %v", p, err)
			}
		}
		for _, p := range protos {
			want := p + "=shared-tls"
			if !slices.Contains(spy.boundCalls, want) {
				t.Fatalf("expected Cert.Bind called with %q, got %v", want, spy.boundCalls)
			}
		}
	})

	t.Run("ProtoSet naive applies QUIC before checking UDP port conflicts", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		st.Protocols.Hysteria2.Enabled = true
		st.Protocols.Hysteria2.Port = 34567
		st.Protocols.Naive.Enabled = true
		st.Protocols.Naive.Port = 34567
		st.Protocols.Naive.QUIC = false
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}
		quicOn := true
		if _, err := env.svc.ProtoSet(context.Background(), "naive", ProtoSetOptions{QUIC: &quicOn}); err == nil || app.AsAppError(err).Code != "port_in_use" {
			t.Fatalf("expected port_in_use when enabling naive QUIC on hysteria2 UDP port, got %v", err)
		}
	})

	t.Run("PortHopAdd, SubServerSetPort, and CoreAPIEnable conflict checks", func(t *testing.T) {
		env := newTestEnv(t, true)
		st, _ := env.store.Load()
		st.Protocols.VLESSReality.Enabled = true
		st.Protocols.VLESSReality.Port = 443
		st.Protocols.Hysteria2.Enabled = true
		st.Protocols.Hysteria2.Port = 20000
		st.Protocols.Hysteria2.HopPorts = []string{"30000:30050"}
		st.Protocols.TUICv5.Enabled = true
		st.Protocols.TUICv5.Port = 21000
		if err := env.store.Save(st); err != nil {
			t.Fatal(err)
		}

		// Hysteria2 hop overlapping tuic_v5 port, main port, or existing hop range
		for _, bad := range []string{"20999:21001", "19999:20001", "30040:30060"} {
			if _, err := env.svc.PortHopAdd(context.Background(), "hysteria2", bad); err == nil {
				t.Fatalf("expected PortHopAdd hysteria2 %q conflict", bad)
			}
		}
		// TUIC extra_ports duplicating main port or overlapping hysteria2 hop range
		for _, bad := range []string{"21000", "30025"} {
			if _, err := env.svc.PortHopAdd(context.Background(), "tuic_v5", bad); err == nil {
				t.Fatalf("expected PortHopAdd tuic_v5 %q conflict", bad)
			}
		}
		// SubServerSetPort conflict with enabled TCP protocol
		if _, err := env.svc.SubServerSetPort(context.Background(), 443); err == nil || app.AsAppError(err).Code != "port_in_use" {
			t.Fatalf("expected SubServerSetPort 443 conflict, got %v", err)
		}
		// CoreAPIEnable invalid listen & port conflict
		if _, err := env.svc.CoreAPIEnable(context.Background(), CoreAPIEnableOptions{Listen: "not-a-listen"}); err == nil {
			t.Fatalf("expected CoreAPIEnable invalid listen error")
		}
		if _, err := env.svc.CoreAPIEnable(context.Background(), CoreAPIEnableOptions{Listen: "127.0.0.1:99999"}); err == nil {
			t.Fatalf("expected CoreAPIEnable out-of-range port error")
		}
		if _, err := env.svc.CoreAPIEnable(context.Background(), CoreAPIEnableOptions{Listen: "127.0.0.1:443"}); err == nil || app.AsAppError(err).Code != "port_in_use" {
			t.Fatalf("expected CoreAPIEnable port 443 conflict, got %v", err)
		}
	})
}

func TestDualStackListenPortConflictErrorAndStatusNFTWarnings(t *testing.T) {
	// 1. replaceListenPort 保留空 host（双栈 ":<port>"）与显式 host。
	cases := []struct {
		in   string
		port int
		want string
	}{
		{":45935", 50001, ":50001"},
		{"", 50002, ":50002"},
		{"0.0.0.0:45935", 50003, "0.0.0.0:50003"},
		{"127.0.0.1:45935", 50004, "127.0.0.1:50004"},
		{"[::1]:45935", 50005, "[::1]:50005"},
	}
	for _, tc := range cases {
		if got := replaceListenPort(tc.in, tc.port); got != tc.want {
			t.Errorf("replaceListenPort(%q, %d) = %q, want %q", tc.in, tc.port, got, tc.want)
		}
	}

	// 2. SubServerSetPort 在默认双栈监听 ":<port>" 下修改端口后继续保持双栈格式。
	env := newTestEnv(t, true)
	env.svc.deps.PortAvailable = func(string, int) bool { return true }
	st, _ := env.store.Load()
	st.Subscription.Server.Listen = ":45935"
	if err := env.store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	if _, err := env.svc.SubServerSetPort(context.Background(), 46000); err != nil {
		t.Fatalf("SubServerSetPort: %v", err)
	}
	st, _ = env.store.Load()
	if st.Subscription.Server.Listen != ":46000" {
		t.Fatalf("expected dual-stack listen :46000, got %q", st.Subscription.Server.Listen)
	}

	// 3. ProtoEnable 遇到冲突时返回 *ProtoPortConflictError（含 SuggestedPort 且兼容 app.AsAppError）。
	st.Protocols.AnyTLS.Enabled = false
	st.Protocols.AnyTLS.Port = 443
	if err := env.store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	_, err := env.svc.ProtoEnable(context.Background(), "anytls", ProtoEnableOptions{})
	if err == nil {
		t.Fatalf("expected ProtoEnable conflict error")
	}
	var conflict *ProtoPortConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("expected *ProtoPortConflictError, got %T: %v", err, err)
	}
	if conflict.Protocol != "anytls" || conflict.Network != "tcp" || conflict.Port != 443 || conflict.Owner != "vless_reality" || conflict.SuggestedPort <= 0 {
		t.Fatalf("unexpected ProtoPortConflictError fields: %+v", conflict)
	}
	if appErr := app.AsAppError(err); appErr == nil || appErr.Code != "port_in_use" {
		t.Fatalf("expected app error code port_in_use, got %+v", appErr)
	}

	// 4. Service.Status() 在 nftables 后端注入外部 drop 基链告警，且报错 / SysRunner==nil 安全静默。
	nftJSON := `{"nftables":[{"chain":{"family":"inet","table":"filter","name":"input","hook":"input","policy":"drop"}}]}`
	env.svc.deps.Firewall = &fakeFirewall{backend: sys.FirewallNFTables}
	env.svc.deps.SysRunner = doctorFakeRunner{
		outputs: map[string]string{
			"nft -j list ruleset": nftJSON,
		},
	}
	rep, err := env.svc.Status(context.Background())
	if err != nil {
		t.Fatalf("Status with nft drop chain: %v", err)
	}
	foundNFTWarn := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "policy drop") && strings.Contains(w, "inet filter input") {
			foundNFTWarn = true
			break
		}
	}
	if !foundNFTWarn {
		t.Fatalf("expected nftables policy drop warning in Status.Warnings, got %v", rep.Warnings)
	}

	env.svc.deps.SysRunner = doctorFakeRunner{}
	if rep, err := env.svc.Status(context.Background()); err != nil {
		t.Fatalf("Status must stay non-fatal when nft command fails: %v", err)
	} else {
		for _, w := range rep.Warnings {
			if strings.Contains(w, "policy drop") {
				t.Fatalf("unexpected policy drop warning on nft error: %v", rep.Warnings)
			}
		}
	}

	env.svc.deps.SysRunner = nil
	if _, err := env.svc.Status(context.Background()); err != nil {
		t.Fatalf("Status must stay non-fatal when SysRunner is nil: %v", err)
	}
}
