package tui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type fakeCore struct {
	version  core.SemVer
	checkErr error
}

func (f *fakeCore) Version(context.Context) (core.SemVer, error) { return f.version, nil }
func (f *fakeCore) Check(context.Context, string) error          { return f.checkErr }
func (f *fakeCore) Install(context.Context, core.InstallOptions) (*core.InstallResult, error) {
	return &core.InstallResult{Version: f.version.String(), BinaryPath: "/usr/local/bin/sing-box"}, nil
}

type fakeAPI struct {
	conns int
}

func (f *fakeAPI) Version(context.Context) (*core.APIVersion, error) {
	return &core.APIVersion{Version: "1.14.11"}, nil
}
func (f *fakeAPI) Connections(context.Context) (*core.ConnectionsSnapshot, error) {
	list := make([]core.ConnectionInfo, f.conns)
	return &core.ConnectionsSnapshot{Connections: list, DownloadTotal: 2048, UploadTotal: 1024}, nil
}
func (f *fakeAPI) ReloadConfigs(context.Context, string) error { return nil }
func (f *fakeAPI) Proxies(context.Context) (*core.ProxiesSnapshot, error) {
	return &core.ProxiesSnapshot{}, nil
}

type fakeSvcMgr struct {
	active     bool
	logs       string
	removed    []string
	restarted  int
	reloadHits int
}

func (f *fakeSvcMgr) Backend() sys.InitSystem                        { return sys.InitSystemd }
func (f *fakeSvcMgr) Install(context.Context, sys.ServiceSpec) error { return nil }
func (f *fakeSvcMgr) Start(context.Context, string) error            { f.active = true; return nil }
func (f *fakeSvcMgr) Stop(context.Context, string) error             { f.active = false; return nil }
func (f *fakeSvcMgr) Restart(context.Context, string) error {
	f.restarted++
	f.active = true
	return nil
}
func (f *fakeSvcMgr) Reload(context.Context, string) error { f.reloadHits++; return nil }
func (f *fakeSvcMgr) Status(_ context.Context, name string) (sys.ServiceStatus, error) {
	st := "inactive"
	if f.active {
		st = "active"
	}
	return sys.ServiceStatus{Name: name, Active: f.active, Enabled: true, State: st}, nil
}
func (f *fakeSvcMgr) Logs(context.Context, string, int) (string, error) { return f.logs, nil }
func (f *fakeSvcMgr) StreamLogs(_ context.Context, _ string, _ int, stdout, _ io.Writer) error {
	_, err := fmt.Fprint(stdout, f.logs)
	return err
}
func (f *fakeSvcMgr) Remove(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	return nil
}

type fakeCertMgr struct {
	statuses           []cert.CertStatus
	mu                 sync.Mutex
	lastRemoteOpts     cert.ImportRemoteOptions
	remoteImportCalled int
}

func (f *fakeCertMgr) ResolveCertRef(st *state.State, ref string) (*cert.ResolvedCert, error) {
	return &cert.ResolvedCert{
		Ref:      ref,
		Kind:     "self_signed",
		CertPath: st.Certificates.SelfSigned.CertPath,
		KeyPath:  st.Certificates.SelfSigned.KeyPath,
	}, nil
}
func (f *fakeCertMgr) InspectTag(*state.State, string) (*cert.CertInfo, error) {
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) ListStatus(*state.State) []cert.CertStatus { return f.statuses }
func (f *fakeCertMgr) ImportLocal(*state.State, cert.ImportLocalOptions) (*cert.CertInfo, error) {
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) ImportRemote(_ context.Context, _ *state.State, opts cert.ImportRemoteOptions) (*cert.CertInfo, error) {
	f.mu.Lock()
	f.lastRemoteOpts = opts
	f.remoteImportCalled++
	f.mu.Unlock()
	return &cert.CertInfo{}, nil
}
func (f *fakeCertMgr) SyncOne(context.Context, *state.State, string, cert.SyncOptions) (*cert.SyncResult, error) {
	return &cert.SyncResult{Tag: "managed-1", Skipped: true}, nil
}
func (f *fakeCertMgr) SyncAll(context.Context, *state.State, cert.SyncOptions) []*cert.SyncResult {
	return nil
}
func (f *fakeCertMgr) Bind(*state.State, string, string) error { return nil }
func (f *fakeCertMgr) Remove(*state.State, string, bool) error { return nil }

type fakeFirewall struct{}

func (fakeFirewall) Backend() sys.FirewallBackend                  { return sys.FirewallNFTables }
func (fakeFirewall) Apply(context.Context, sys.FirewallPlan) error { return nil }
func (fakeFirewall) Cleanup(context.Context) error                 { return nil }

func newTestFixture(t *testing.T, initialized bool) (string, *service.Service, *fakeCore, *fakeSvcMgr) {
	t.Helper()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cfgPath := filepath.Join(dir, "config.json")

	if initialized {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Core.ConfigPath = cfgPath
		st.Core.Version = "1.14.11"
		st.Core.API.Enabled = true
		st.Core.API.Listen = "127.0.0.1:9090"
		st.Core.API.DashboardEnabled = true
		st.Server.IPv4 = "203.0.113.10"
		st.Server.HostnameTag = "hk-edge-01"
		st.Server.KTLSEnabled = true
		st.Certificates.SelfSigned.CertPath = filepath.Join(dir, "self.pem")
		st.Certificates.SelfSigned.KeyPath = filepath.Join(dir, "self.key")
		st.Certificates.SelfSigned.SHA256 = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
		st.Subscription.Server.PublicURL = "https://sub.example.com"
		if err := state.NewStore(statePath).Save(st); err != nil {
			t.Fatalf("Save state: %v", err)
		}
	}

	fc := &fakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 11}}
	sm := &fakeSvcMgr{active: true, logs: "2026-12-25 INFO sing-box started\n2026-12-25 INFO inbound ready"}
	cm := &fakeCertMgr{
		statuses: []cert.CertStatus{
			{
				Tag:           "self_signed",
				Kind:          "self_signed",
				KeyAlgorithm:  "ECDSA P-256",
				NotAfter:      time.Now().Add(9 * 24 * time.Hour),
				DaysRemaining: 9,
				ExpiringSoon:  true,
				BoundTargets:  []string{"hysteria2", "anytls"},
			},
		},
	}

	svc := service.NewService(service.Deps{
		Store:          state.NewStore(statePath),
		Core:           fc,
		Cert:           cm,
		ServiceManager: sm,
		Firewall:       fakeFirewall{},
		APIClient:      func(*state.State) service.ControlAPI { return &fakeAPI{conns: 7} },
		HostProber: func(context.Context, sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{
				OSName:        "Debian",
				OSVersion:     "12",
				Arch:          "amd64",
				InitSystem:    sys.InitSystemd,
				KTLSSupported: true,
				PublicIPv4:    "203.0.113.10",
			}, nil
		},
		CertDir: dir,
	})
	return statePath, svc, fc, sm
}

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEsc}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "delete":
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "f1":
		return tea.KeyPressMsg{Code: tea.KeyF1}
	default:
		r := []rune(s)
		return tea.KeyPressMsg{Code: r[0], Text: s}
	}
}

func updateWithCmd(m tea.Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func loadSnapshot(t *testing.T, m Model) Model {
	t.Helper()
	cmd := m.loadSnapshotCmd()
	if cmd == nil {
		t.Fatal("expected non-nil snapshot cmd")
	}
	msg := cmd()
	next, _ := updateWithCmd(m, msg)
	return next
}

func TestModelDashboardAndNavigation(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		BuildInfo: app.BuildInfo{Version: "0.9.0-test"},
		Service:   svc,
	})

	if initCmd := m.Init(); initCmd == nil {
		t.Fatal("expected Init() to return batch command")
	}

	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	v := m.View()
	if !v.AltScreen {
		t.Fatal("expected AltScreen enabled on tea.View")
	}
	out := stripDesignANSI(v.Content)
	for _, want := range []string{"sing-box-aio", "运行中", "Debian 12", "203.0.113.10", "1.14.11", "7 连接", "证书到期预警", "self_signed", "VLESS-Reality"} {
		if !strings.Contains(out, want) {
			t.Errorf("dashboard view missing %q\nview:\n%s", want, out)
		}
	}
	for _, forbidden := range []string{"RUNNING", "STOPPED", "INIT?"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("dashboard should use Chinese status badges, found %q", forbidden)
		}
	}

	// 验证 Enter 在已初始化仪表盘跳转订阅页。
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if m.activeTab != viewSubscription {
		t.Fatalf("expected Enter on dashboard to open subscription tab, got %d", m.activeTab)
	}

	// 验证全部 6 个视图及 tab / shift+tab 切换无 panic。
	for _, k := range []string{"1", "2", "3", "4", "5", "6", "1", "tab", "shift+tab"} {
		m, _ = updateWithCmd(m, keyMsg(k))
		if m.View().Content == "" {
			t.Fatalf("empty view after pressing %q", k)
		}
	}

	// 窄终端布局不应 panic。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 50, Height: 18})
	if !strings.Contains(stripDesignANSI(m.View().Content), "sing-box-aio") {
		t.Fatal("narrow view missing brand header")
	}

	// 帮助浮层开关。
	m, _ = updateWithCmd(m, keyMsg("?"))
	if !strings.Contains(stripDesignANSI(m.View().Content), "快捷键与操作说明") {
		t.Fatal("help overlay did not open")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp {
		t.Fatal("help overlay did not close on esc")
	}

	// q 触发退出命令。
	_, quitCmd := updateWithCmd(m, keyMsg("q"))
	if quitCmd == nil {
		t.Fatal("expected quit cmd on pressing q")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg, got %T", quitCmd())
	}
}

func TestWelcomeOnboardingInstantDeployAndSuccessCard(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, false)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 110, Height: 48})
	m = loadSnapshot(t, m)

	if !m.uninitialized {
		t.Fatal("expected model to enter uninitialized state")
	}

	welcome := stripDesignANSI(m.View().Content)
	for _, want := range []string{
		"欢迎使用 sing-box-aio",
		"一键极速部署（推荐，全自动零配置）",
		"自定义参数部署（进阶）",
		"端口检测",
		"由你自主选择",
	} {
		if !strings.Contains(welcome, want) {
			t.Fatalf("welcome view missing %q:\n%s", want, welcome)
		}
	}
	if strings.Contains(welcome, "自动避让") {
		t.Fatalf("welcome view should not claim silent auto-avoidance:\n%s", welcome)
	}
	for _, jargon := range []string{"InitSystem", "Arch", "NAT64", "state.json"} {
		if strings.Contains(welcome, jargon) {
			t.Fatalf("welcome view leaked internal jargon %q:\n%s", jargon, welcome)
		}
	}

	// 选择第 2 项打开自定义参数部署表单，验证全正向文案且无 Force。
	m, _ = updateWithCmd(m, keyMsg("down"))
	if m.welcomeCursor != 1 {
		t.Fatalf("expected welcomeCursor=1, got %d", m.welcomeCursor)
	}
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if m.form == nil {
		t.Fatal("expected custom init form opened")
	}
	if m.form.helpID != helpFormInit {
		t.Fatalf("expected init form helpID=%q, got %q", helpFormInit, m.form.helpID)
	}
	formView := stripDesignANSI(m.form.form.View())
	for _, want := range []string{"给这台服务器起个名字", "自动下载并安装 sing-box 程序", "开启手机/电脑订阅链接服务", "是否调整高级选项"} {
		if !strings.Contains(formView, want) {
			t.Fatalf("custom init form missing %q:\n%s", want, formView)
		}
	}
	for _, forbidden := range []string{"HostnameTag", "禁用纯 IPv6", "跳过内核下载", "禁用内置订阅", "覆盖现有配置", "Force"} {
		if strings.Contains(formView, forbidden) {
			t.Fatalf("uninitialized custom init form leaked forbidden text %q:\n%s", forbidden, formView)
		}
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))

	// 回到第 1 项并按 Enter 触发一键极速部署（带居中分步进度卡片）。
	m, _ = updateWithCmd(m, keyMsg("up"))
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("enter"))
	if !m.isBusy() || len(m.busySteps) < 4 || cmd == nil {
		t.Fatalf("expected busy progress steps on instant deploy, busy=%v steps=%v", m.isBusy(), m.busySteps)
	}
	busyView := stripDesignANSI(m.View().Content)
	if !strings.Contains(busyView, "正在执行一键部署") {
		t.Fatalf("expected busy overlay while initializing:\n%s", busyView)
	}
	m.finishWrite()

	// 使用临时配置路径执行真实 runInitCmd 闭环（避免 macOS 非 root 写入 /etc/sing-box）。
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	initCmd := m.runInitCmd(service.InitOptions{
		ConfigPath:    tmpCfg,
		PortAvailable: func(string, int) bool { return true },
	})
	initMsg := runInitWorkOnly(t, initCmd)
	var afterInitCmd tea.Cmd
	m, afterInitCmd = updateWithCmd(m, initMsg)
	_ = afterInitCmd
	m = loadSnapshot(t, m)
	if m.initSuccess == nil || m.uninitialized {
		t.Fatalf("expected initSuccess populated and uninitialized cleared, initSuccess=%v uninit=%v notice=%q", m.initSuccess != nil, m.uninitialized, m.notice.text)
	}
	if m.initSuccess.SubURL == "" || m.initSuccess.QRCode == "" {
		t.Fatalf("expected SubURL and QRCode populated, url=%q qrLen=%d", m.initSuccess.SubURL, len(m.initSuccess.QRCode))
	}

	// 验证仅在显式授权改端口且存在 Warnings 时展示客观端口调整提醒，不再声称静默避让。
	m.initSuccess.Result.Warnings = append(m.initSuccess.Result.Warnings, "经你授权，VLESS-Reality (TCP) 端口 443 已被宿主机其他服务占用，已改用空闲端口 14443")
	successView := stripDesignANSI(m.View().Content)
	for _, want := range []string{
		"部署成功 · 立即连接",
		"VLESS-Reality-Vision",
		"Hysteria-2",
		"AnyTLS",
		"端口",
		"部署注意事项与告警",
		"经你授权",
		"14443",
		"通用订阅链接",
		m.initSuccess.SubURL,
		"Shadowrocket",
		"Enter",
		"查看全部订阅格式",
	} {
		if !strings.Contains(successView, want) {
			t.Fatalf("init success card missing %q:\n%s", want, successView)
		}
	}
	if strings.Contains(successView, "自动避让") {
		t.Fatalf("init success card should not claim silent auto-avoidance:\n%s", successView)
	}
	if !strings.ContainsAny(successView, "█▀▄") {
		t.Fatalf("expected QR code block chars on tall terminal:\n%s", successView)
	}

	// 终端高度不足时优雅降级提示按 s 查看二维码。
	mShort := m
	mShort.height = 22
	shortSuccess := stripDesignANSI(mShort.renderDashboardInitSuccess(100))
	if !strings.Contains(shortSuccess, "按 s") {
		t.Fatalf("expected short terminal QR fallback hint:\n%s", shortSuccess)
	}

	// 按 s 直接跳转到订阅页。
	m, _ = updateWithCmd(m, keyMsg("s"))
	if m.initSuccess != nil || m.activeTab != viewSubscription {
		t.Fatalf("expected 's' on initSuccess card to open subscription tab, initSuccess=%v tab=%d", m.initSuccess, m.activeTab)
	}

	// 已初始化状态下再次打开自定义部署表单应包含覆盖选项。
	m.openInitForm()
	if m.form == nil || len(m.form.form.View()) == 0 {
		t.Fatal("expected re-init form opened")
	}
	m.form = nil
}

func TestDualThemeRenderingLightAndDark(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{
		StatePath: statePath,
		BuildInfo: app.BuildInfo{Version: "v0.1.0-rc.1"},
		Service:   svc,
	})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 100, Height: 34})
	m = loadSnapshot(t, m)

	themes := []struct {
		name string
		bg   color.Color
		dark bool
	}{
		{"light", color.RGBA{R: 255, G: 255, B: 255, A: 255}, false},
		{"dark", color.RGBA{R: 15, G: 15, B: 20, A: 255}, true},
	}

	for _, tc := range themes {
		m, _ = updateWithCmd(m, tea.BackgroundColorMsg{Color: tc.bg})
		if m.hasDarkBg != tc.dark {
			t.Fatalf("%s theme mismatch: hasDarkBg=%v", tc.name, m.hasDarkBg)
		}
		for _, tab := range []viewTab{viewDashboard, viewProtocols, viewCerts, viewRouting, viewSubscription, viewCore} {
			m.activeTab = tab
			raw := m.View().Content
			clean := stripDesignANSI(raw)
			if strings.Contains(clean, "vv0.1.0-rc.1") || !strings.Contains(clean, "v0.1.0-rc.1") {
				t.Fatalf("%s tab %d header version malformed", tc.name, tab)
			}
			if strings.Contains(raw, "247;128;226") || strings.Contains(strings.ToUpper(raw), "F780E2") {
				t.Fatalf("%s tab %d leaked fuchsia color", tc.name, tab)
			}
			for name, st := range map[string]lipgloss.Style{
				"header":    m.theme.header,
				"footer":    m.theme.footer,
				"rowActive": m.theme.rowActive,
			} {
				if bg := st.GetBackground(); bg != nil {
					if _, isNoColor := bg.(lipgloss.NoColor); !isNoColor {
						t.Fatalf("%s %s must have transparent background, got %#v", tc.name, name, bg)
					}
				}
			}
		}
	}
}

func findActionDoneMsg(cmd tea.Cmd) (actionDoneMsg, bool) {
	if cmd == nil {
		return actionDoneMsg{}, false
	}
	msg := cmd()
	switch v := msg.(type) {
	case actionDoneMsg:
		return v, true
	case tea.BatchMsg:
		for _, sub := range v {
			if done, ok := findActionDoneMsg(sub); ok {
				return done, true
			}
		}
	}
	return actionDoneMsg{}, false
}

func TestModelProtocolToggleActionMenuAndTriggerDefense(t *testing.T) {
	statePath, svc, fc, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m = loadSnapshot(t, m)

	m, _ = updateWithCmd(m, keyMsg("2"))
	out := stripDesignANSI(m.View().Content)
	if !strings.Contains(out, "Hysteria-2") || !strings.Contains(out, "已启用") {
		t.Fatalf("protocols view missing expected content:\n%s", out)
	}

	// Space 启停协议。
	var cmd tea.Cmd
	m, cmd = updateWithCmd(m, keyMsg("space"))
	if cmd == nil {
		t.Fatal("expected async cmd for protocol toggle")
	}
	done, ok := findActionDoneMsg(cmd)
	if !ok {
		t.Fatalf("expected actionDoneMsg in protocol toggle cmd")
	}
	if done.err != nil {
		t.Fatalf("unexpected protocol toggle error: %v", done.err)
	}
	m, _ = updateWithCmd(m, done)
	st, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("reload state: %v", err)
	}
	if st.Protocols.VLESSReality.Enabled {
		t.Fatal("expected vless_reality disabled after toggle")
	}

	// 模拟 core check 失败并验证错误横幅。
	fc.checkErr = errors.New("deprecated field detected")
	m, cmd = updateWithCmd(m, keyMsg("space"))
	doneErr, ok := findActionDoneMsg(cmd)
	if !ok {
		t.Fatalf("expected actionDoneMsg in failed protocol toggle cmd")
	}
	m, _ = updateWithCmd(m, doneErr)
	if m.notice.kind != noticeErr || !strings.Contains(stripDesignANSI(m.View().Content), "deprecated field detected") {
		t.Fatalf("expected error detail in banner, kind=%v text=%q", m.notice.kind, m.notice.text)
	}

	// 按 'e' 打开编辑表单，触发键 'e' 在 200ms 内重复发送不得写入输入框，并验证 F1 帮助零丢失。
	m, _ = updateWithCmd(m, keyMsg("e"))
	if m.form == nil || m.form.helpID != helpFormProtocol {
		t.Fatalf("expected protocol edit form with helpID=%q", helpFormProtocol)
	}
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'e', Text: "e", IsRepeat: true})
	m, _ = updateWithCmd(m, tea.KeyPressMsg{Code: 'e', Text: "e"})
	m, _ = updateWithCmd(m, keyMsg("f1"))
	if !m.showHelp || m.form == nil {
		t.Fatal("expected F1 to show help without losing form")
	}
	helpOut := stripDesignANSI(m.View().Content)
	if !strings.Contains(helpOut, "协议参数编辑说明") {
		t.Fatalf("expected protocol form help, got:\n%s", helpOut)
	}
	m, _ = updateWithCmd(m, keyMsg("right"))
	if m.helpID == helpFormProtocol {
		t.Fatal("expected right arrow to switch help spec")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.showHelp || m.form == nil {
		t.Fatal("expected esc to close help while preserving form")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))

	// 按 'a' 打开动作菜单，验证不再响应冲突旧键 'h'。
	m, _ = updateWithCmd(m, keyMsg("h"))
	if m.form != nil {
		t.Fatal("legacy hotkey 'h' should not open port hop form")
	}
	m, _ = updateWithCmd(m, keyMsg("a"))
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("expected 'a' to open protocol action menu")
	}
	if !strings.Contains(stripDesignANSI(m.View().Content), "重置连接凭据") {
		t.Fatal("protocol action menu missing credential reset entry")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
}

func TestModelRoutingSubscriptionCertsAndCoreMenus(t *testing.T) {
	statePath, svc, _, sm := newTestFixture(t, true)
	st, err := state.NewStore(statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "sr-1", Name: "ai-warp", Outbound: "warp", Domains: []string{"openai.com"}, Enabled: true},
	}
	st.Subscription.GitLab.Enabled = true
	st.Subscription.GitLab.ProjectID = "123"
	st.Subscription.Telegram.Enabled = true
	st.Subscription.Telegram.ChatID = "456"
	if err := state.NewStore(statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 42})
	m = loadSnapshot(t, m)

	// 证书中心：中文徽章与删除确认。
	m, _ = updateWithCmd(m, keyMsg("3"))
	certView := stripDesignANSI(m.View().Content)
	if !strings.Contains(certView, "ECDSA P-256") || !strings.Contains(certView, "预警") {
		t.Fatalf("certs view missing expected Chinese badge:\n%s", certView)
	}
	m.openCertProviderAddForm()
	if m.form == nil {
		t.Fatal("expected cert provider form")
	}
	cpView := stripDesignANSI(m.form.form.View())
	if !strings.Contains(cpView, "ecdsa-p256") || !strings.Contains(cpView, "rsa-2048") {
		t.Fatalf("cert provider form missing expected options:\n%s", cpView)
	}
	m.form = nil

	// 远端证书导入表单：对等暴露 allow_insecure 与 S3 path_style 确认开关，默认均为安全值，
	// 并在真实鼠标点击切换 + 提交后完整透传至 service/cert 层。
	cmSpy := &fakeCertMgr{}
	svcSpy := service.NewService(service.Deps{
		Store:          state.NewStore(statePath),
		Core:           &fakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 0}},
		Cert:           cmSpy,
		ServiceManager: &fakeSvcMgr{},
		Firewall:       fakeFirewall{},
		CertDir:        t.TempDir(),
	})
	mSpy := NewModel(Options{StatePath: statePath, Service: svcSpy})
	mSpy, _ = updateWithCmd(mSpy, tea.WindowSizeMsg{Width: 120, Height: 42})
	mSpy.activeTab = viewCerts
	mSpy.openCertImportRemoteForm()
	if mSpy.form == nil {
		t.Fatal("expected cert import remote form")
	}
	remoteView := stripDesignANSI(mSpy.form.form.View())
	if !strings.Contains(remoteView, "允许内网明文 HTTP 传输") || !strings.Contains(remoteView, "禁止（强制 HTTPS）") {
		t.Fatalf("cert import remote form missing allow_insecure confirm field:\n%s", remoteView)
	}
	for _, r := range "rustfs-lan" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	_ = mSpy.View()
	mSpy, _ = clickZoneCenter(t, mSpy, "form:select:0:1:2")
	if mSpy.form == nil {
		t.Fatal("clicking S3 source option unexpectedly closed form")
	}
	if got, _ := unwrapField(mSpy.form.form.GetFocusedField()).GetValue().(string); got != "s3" {
		t.Fatalf("expected sourceType=s3 after clicking S3 option, got %q", got)
	}
	if cmd := mSpy.form.form.NextField(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	for _, r := range "http://100.113.199.8:9000" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	_ = mSpy.View()
	mSpy, _ = clickZoneCenter(t, mSpy, "form:confirm:0:3:yes")
	if cmd := mSpy.form.form.NextGroup(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	s3View := stripDesignANSI(mSpy.form.form.View())
	if !strings.Contains(s3View, "S3 强制路径风格 (Path-Style)") || !strings.Contains(s3View, "自动") {
		t.Fatalf("cert import remote form missing S3 path_style confirm field:\n%s", s3View)
	}
	for _, r := range "certs" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	_ = mSpy.View()
	mSpy, _ = clickZoneCenter(t, mSpy, "form:confirm:1:2:yes")
	if cmd := mSpy.form.form.NextGroup(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	for _, r := range "fullchain.pem" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	if cmd := mSpy.form.form.NextField(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	for _, r := range "privkey.pem" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	if cmd := mSpy.form.form.NextField(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	if cmd := mSpy.form.form.NextField(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	if cmd := mSpy.form.form.NextField(); cmd != nil {
		mSpy, _ = updateWithCmd(mSpy, cmd())
	}
	for _, r := range "node1.llz.asia" {
		mSpy, _ = updateWithCmd(mSpy, keyMsg(string(r)))
	}
	_ = mSpy.View()
	_, submitCmd := clickZoneCenter(t, mSpy, "modal:submit")
	if submitCmd == nil {
		t.Fatal("expected non-nil submitCmd after clicking modal:submit")
	}
	if msg := submitCmd(); msg != nil {
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				if c != nil {
					if res := c(); res != nil {
						if _, isDone := res.(actionDoneMsg); isDone {
							break
						}
					}
				}
			}
		}
	}
	cmSpy.mu.Lock()
	called := cmSpy.remoteImportCalled
	gotRemote := cmSpy.lastRemoteOpts
	cmSpy.mu.Unlock()
	if called != 1 {
		t.Fatalf("expected ImportRemote called once, got %d", called)
	}
	if gotRemote.Tag != "rustfs-lan" || gotRemote.SourceType != "s3" {
		t.Fatalf("unexpected ImportRemote tag/sourceType: %+v", gotRemote)
	}
	if !gotRemote.Remote.AllowInsecure || !gotRemote.Remote.PathStyle {
		t.Fatalf("expected AllowInsecure=true and PathStyle=true forwarded, got %+v", gotRemote.Remote)
	}
	if gotRemote.Remote.Endpoint != "http://100.113.199.8:9000" || gotRemote.Remote.Bucket != "certs" {
		t.Fatalf("unexpected endpoint/bucket forwarded: %+v", gotRemote.Remote)
	}
	if gotRemote.Domain != "node1.llz.asia" {
		t.Fatalf("expected Domain=node1.llz.asia forwarded, got %q", gotRemote.Domain)
	}

	// 本地导入表单与操作菜单均对等暴露绑定域名 (SNI) 入口。
	mSpy.form = nil
	mSpy.openCertImportLocalForm()
	if !strings.Contains(stripDesignANSI(mSpy.form.form.View()), "绑定域名 (SNI") {
		t.Fatalf("cert import local form missing Domain input field")
	}
	mSpy.form = nil
	mSpy.certs = []cert.CertStatus{{Tag: "le-managed", Kind: "managed", Domain: "node1.llz.asia", CAIssued: true}}
	mSpy.certCursor = 0
	mSpy.openCertActionMenu()
	if !strings.Contains(stripDesignANSI(mSpy.View().Content), "设置绑定域名 (SNI)") {
		t.Fatalf("cert action menu missing set-domain entry for managed cert")
	}
	mSpy.form = nil
	mSpy.certs = []cert.CertStatus{{Tag: "self_signed", Kind: "self_signed"}}
	mSpy.openCertActionMenu()
	if strings.Contains(stripDesignANSI(mSpy.View().Content), "设置绑定域名 (SNI)") {
		t.Fatalf("cert action menu must not show set-domain entry for self_signed cert")
	}
	mSpy.form = nil

	// 未绑定证书删除仅确认一次且默认取消；绑定证书提示绑定目标。
	m.confirmCertRemove(cert.CertStatus{Tag: "custom-free", Kind: "managed"})
	if m.form == nil || m.form.kind != formKindConfirm {
		t.Fatal("expected single confirm dialog for unbound cert")
	}
	if strings.Contains(stripDesignANSI(m.form.view(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())), "强制移除") {
		t.Fatal("unbound cert delete should not ask Force")
	}
	m.form = nil
	m.confirmCertRemove(cert.CertStatus{Tag: "custom-used", Kind: "managed", BoundTargets: []string{"hysteria2"}})
	if !strings.Contains(stripDesignANSI(m.form.view(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())), "Hysteria-2") {
		t.Fatal("bound cert delete should display friendly bound targets")
	}
	m.form = nil

	// 分流视图：旧 'd' 不直接删除，Delete 弹出默认取消确认框；外部出口表单使用 WithHideFunc。
	m, _ = updateWithCmd(m, keyMsg("4"))
	m, _ = updateWithCmd(m, keyMsg("l"))
	if !strings.Contains(stripDesignANSI(m.View().Content), "规则集本地缓存状态") {
		t.Fatal("routing rulesets subtab did not render")
	}
	m, _ = updateWithCmd(m, keyMsg("l"))
	m, _ = updateWithCmd(m, keyMsg("d"))
	if m.form != nil || len(m.serverRules) != 1 {
		t.Fatal("legacy 'd' key must not delete server rule")
	}
	m, _ = updateWithCmd(m, keyMsg("delete"))
	if m.form == nil || m.form.kind != formKindConfirm {
		t.Fatal("Delete key should open confirm dialog")
	}
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if len(m.serverRules) != 1 {
		t.Fatal("confirm dialog defaulting to cancel must not delete rule")
	}

	m.openOutboundAddForm()
	obView := stripDesignANSI(m.form.form.View())
	if !strings.Contains(obView, "SOCKS5") || !strings.Contains(obView, "WireGuard") {
		t.Fatalf("outbound form missing protocol selector:\n%s", obView)
	}
	// 默认选中 socks 时应隐藏 WireGuard / VLESS 等字段（仅展示当前基础组）。
	if strings.Contains(obView, "peer_public_key") {
		t.Fatalf("outbound form should hide wireguard fields when socks selected:\n%s", obView)
	}
	m.form = nil

	// 订阅视图：←/→ 循环切换 4 种订阅格式，按 z 打开居中二维码弹窗，GitLab/Telegram 提示重新输入 Token。
	m, _ = updateWithCmd(m, keyMsg("5"))
	if !strings.Contains(m.subPreview, "$schema") {
		t.Fatal("subscription sing-box preview missing $schema")
	}
	m, _ = updateWithCmd(m, keyMsg("right"))
	if !strings.Contains(m.subPreview, "rule-providers") {
		t.Fatal("subscription mihomo preview missing rule-providers")
	}
	m, _ = updateWithCmd(m, keyMsg("right"))
	if !strings.Contains(m.subPreview, "vless://") {
		t.Fatal("subscription URI preview missing vless://")
	}
	m, _ = updateWithCmd(m, keyMsg("right"))
	if m.subFmt != subFmtBase64 {
		t.Fatalf("expected base64 format, got %d", m.subFmt)
	}
	m, _ = updateWithCmd(m, keyMsg("right"))
	if m.subFmt != subFmtSingBox {
		t.Fatalf("expected wrap back to sing-box format, got %d", m.subFmt)
	}
	m, _ = updateWithCmd(m, keyMsg("z"))
	if !m.subQRModal || !strings.ContainsAny(stripDesignANSI(m.View().Content), "█▀▄") {
		t.Fatal("subscription QR modal missing block chars")
	}
	m, _ = updateWithCmd(m, keyMsg("z"))
	m.openGitLabForm()
	if !strings.Contains(m.form.hint, "重新输入 Token") {
		t.Fatalf("GitLab edit form should prompt to re-enter token, got hint=%q", m.form.hint)
	}
	m.form = nil
	m.openTelegramForm()
	if !strings.Contains(m.form.hint, "重新输入 Token") {
		t.Fatalf("Telegram edit form should prompt to re-enter token, got hint=%q", m.form.hint)
	}
	m.form = nil

	// 内核与维护视图：旧 'x' 不直接停服；卸载提供 3 项单选且默认取消。
	m, _ = updateWithCmd(m, keyMsg("6"))
	m, _ = updateWithCmd(m, keyMsg("x"))
	if !sm.active {
		t.Fatal("legacy 'x' key must not stop sing-box directly")
	}
	m, _ = updateWithCmd(m, keyMsg("a"))
	if m.form == nil || m.form.kind != formKindActionMenu {
		t.Fatal("expected 'a' to open core action menu")
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	m.openUninstallForm()
	unView := stripDesignANSI(m.form.form.View())
	for _, want := range []string{"取消卸载", "仅卸载服务（保留配置与证书）", "彻底卸载并清空全部数据"} {
		if !strings.Contains(unView, want) {
			t.Fatalf("uninstall selector missing %q:\n%s", want, unView)
		}
	}
	m, _ = updateWithCmd(m, keyMsg("enter"))
	if len(sm.removed) != 0 {
		t.Fatalf("default uninstall option must cancel, removed=%v", sm.removed)
	}
}

func TestNoLegacyCharmV1Imports(t *testing.T) {
	prefix := "github\\.com/" + "charmbracelet/"
	re := regexp.MustCompile(prefix + `(bubbletea|bubbles|lipgloss|huh)\b`)

	goModPath := filepath.Join("..", "..", "go.mod")
	modBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	if re.Match(modBytes) {
		t.Fatalf("go.mod contains forbidden legacy Charm v1 module reference")
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read internal/tui: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		if re.Match(data) {
			t.Fatalf("%s imports forbidden legacy Charm v1 package", e.Name())
		}
	}
}

func runInitWorkOnly(t *testing.T, cmd tea.Cmd) initSuccessMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected non-nil init cmd")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		if out, ok := msg.(initSuccessMsg); ok {
			return out
		}
		t.Fatalf("expected BatchMsg or initSuccessMsg, got %T", msg)
	}
	// BatchMsg 内仅最后一项为真实初始化任务，其余为 Spinner/计时器 Tick。
	for i := len(batch) - 1; i >= 0; i-- {
		if batch[i] == nil {
			continue
		}
		res := batch[i]()
		switch res.(type) {
		case spinner.TickMsg, busyTickMsg, clearNoticeMsg:
			continue
		}
		if out, ok := res.(initSuccessMsg); ok {
			return out
		}
	}
	t.Fatal("initSuccessMsg not found in BatchMsg")
	return initSuccessMsg{}
}

type permDeniedStore struct {
	path string
}

func (p permDeniedStore) Path() string                { return p.path }
func (p permDeniedStore) Load() (*state.State, error) { return nil, os.ErrPermission }
func (p permDeniedStore) Save(_ *state.State) error   { return os.ErrPermission }

func TestTUIPermissionErrorDefenseInDepth(t *testing.T) {
	t.Run("snapshot permission error never falls back to welcome onboarding", func(t *testing.T) {
		statePath := filepath.Join(t.TempDir(), "state.json")
		svc := service.NewService(service.Deps{
			Store: permDeniedStore{path: statePath},
		})
		m := NewModel(Options{
			StatePath: statePath,
			BuildInfo: app.BuildInfo{Version: "0.9.0-test"},
			Service:   svc,
		})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 120, Height: 40})

		cmd := m.loadSnapshotCmd()
		if cmd == nil {
			t.Fatal("expected non-nil snapshot cmd")
		}
		rawMsg := cmd()
		snap, ok := rawMsg.(snapshotMsg)
		if !ok {
			t.Fatalf("expected snapshotMsg, got %T", rawMsg)
		}
		if snap.uninitialized {
			t.Fatalf("permission error must never set uninitialized=true")
		}
		if !app.IsPermissionError(snap.err) {
			t.Fatalf("expected permission error, got %v", snap.err)
		}

		m, _ = updateWithCmd(m, snap)
		if m.uninitialized {
			t.Fatalf("model.uninitialized must stay false on permission error")
		}

		view := m.View().Content
		if strings.Contains(view, "欢迎使用 sing-box-aio") {
			t.Fatalf("permission error must not render welcome onboarding:\n%s", view)
		}
		if !strings.Contains(view, "权限不足") || !strings.Contains(view, "sudo sbaio") {
			t.Fatalf("expected clear Chinese sudo permission hint in view:\n%s", view)
		}
		if strings.Contains(strings.ToLower(view), "permission denied") {
			t.Fatalf("view leaked raw English permission denied error:\n%s", view)
		}
	})

	t.Run("async errors translate permission denial to Chinese guidance", func(t *testing.T) {
		statePath, svc, _, _ := newTestFixture(t, true)
		base := NewModel(Options{
			StatePath: statePath,
			BuildInfo: app.BuildInfo{Version: "0.9.0-test"},
			Service:   svc,
		})
		permErr := app.PermissionError("permission_denied", "permission denied", os.ErrPermission)

		msgs := []tea.Msg{
			actionDoneMsg{summary: "重载服务", err: os.ErrPermission},
			initSuccessMsg{Err: permErr},
			logsLoadedMsg{content: "ignored", err: os.ErrPermission},
			stateExportedMsg{path: "/etc/sing-box-aio/export.json", err: os.ErrPermission},
			gitlabPushedMsg{err: os.ErrPermission},
			gitlabLinksMsg{err: os.ErrPermission},
			doctorLoadedMsg{err: os.ErrPermission},
		}
		for _, msg := range msgs {
			m := base
			m, _ = updateWithCmd(m, msg)
			if m.notice.kind != noticeErr {
				t.Fatalf("msg %T: notice kind = %v, want noticeErr", msg, m.notice.kind)
			}
			if !strings.Contains(m.notice.text, "权限不足") || !strings.Contains(m.notice.text, "sudo sbaio") {
				t.Fatalf("msg %T: notice text = %q, want Chinese sudo hint", msg, m.notice.text)
			}
			if strings.Contains(strings.ToLower(m.notice.text), "permission denied") {
				t.Fatalf("msg %T: notice leaked raw English error: %q", msg, m.notice.text)
			}
		}
	})
}

func TestInitPortConflictInteractiveFlow(t *testing.T) {
	newConflictModel := func(t *testing.T) (Model, string, string) {
		t.Helper()
		statePath, svc, _, _ := newTestFixture(t, false)
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		m := NewModel(Options{
			StatePath: statePath,
			BuildInfo: app.BuildInfo{Version: "0.9.0-test"},
			Service:   svc,
		})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 110, Height: 38})
		m = loadSnapshot(t, m)
		return m, statePath, cfgPath
	}

	busy443 := func(network string, port int) bool {
		return !(network == "tcp" && port == 443)
	}

	t.Run("conflict opens clickable menu and path 1 uses suggested port", func(t *testing.T) {
		m, statePath, cfgPath := newConflictModel(t)
		initCmd := m.runInitCmd(service.InitOptions{
			ConfigPath:      cfgPath,
			SkipCoreInstall: true,
			PortAvailable:   busy443,
		})
		msg := runInitWorkOnly(t, initCmd)
		if msg.Err == nil {
			t.Fatal("expected InitPortConflictError on busy 443")
		}
		var conflictErr *service.InitPortConflictError
		if !errors.As(msg.Err, &conflictErr) || len(conflictErr.Conflicts) != 1 {
			t.Fatalf("expected *InitPortConflictError, got %v", msg.Err)
		}
		suggested := conflictErr.Conflicts[0].SuggestedPort
		if suggested < state.RandomPortMin || suggested > state.RandomPortMax {
			t.Fatalf("expected suggested port in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, suggested)
		}
		if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
			t.Fatalf("state.json must not exist before user decision, statErr=%v", statErr)
		}

		var cmd tea.Cmd
		m, cmd = updateWithCmd(m, msg)
		_ = cmd
		if m.form == nil || m.form.kind != formKindActionMenu || m.form.title != "检测到端口已被占用" {
			t.Fatalf("expected conflict action menu opened, got form=%+v", m.form)
		}
		menuView := stripDesignANSI(m.View().Content)
		for _, want := range []string{
			"检测到端口已被占用",
			"VLESS-Reality 443/tcp",
			strconv.Itoa(suggested),
			"使用建议空闲端口并继续部署",
			"手动指定端口",
			"取消部署（先自行处理端口占用）",
		} {
			if !strings.Contains(menuView, want) {
				t.Fatalf("conflict menu missing %q:\n%s", want, menuView)
			}
		}

		// 选择第 1 项（使用建议空闲端口并继续部署）。
		m, cmd = updateWithCmd(m, keyMsg("enter"))
		if cmd == nil {
			t.Fatal("expected action msg cmd after selecting use_suggested")
		}
		m, cmd = updateWithCmd(m, cmd())
		if !m.isBusy() || cmd == nil {
			t.Fatalf("expected busy progress and runInitCmd after use_suggested action, busy=%v cmd=%v", m.isBusy(), cmd)
		}
		retryMsg := runInitWorkOnly(t, cmd)
		if retryMsg.Err != nil {
			t.Fatalf("retry init with suggested port failed: %v", retryMsg.Err)
		}
		m, _ = updateWithCmd(m, retryMsg)
		if m.initSuccess == nil {
			t.Fatal("expected initSuccess card after retry init")
		}
		st, err := state.NewStore(statePath).Load()
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if st.Protocols.VLESSReality.Port != suggested {
			t.Fatalf("expected vless port %d, got %d", suggested, st.Protocols.VLESSReality.Port)
		}
		if len(m.initSuccess.Result.Warnings) == 0 || !strings.Contains(m.initSuccess.Result.Warnings[0], "经你授权") {
			t.Fatalf("expected explicit authorization warning, got %v", m.initSuccess.Result.Warnings)
		}
	})

	t.Run("path 2 opens prefilled 4-port edit form and retries", func(t *testing.T) {
		m, statePath, cfgPath := newConflictModel(t)
		initCmd := m.runInitCmd(service.InitOptions{
			ConfigPath:      cfgPath,
			SkipCoreInstall: true,
			PortAvailable:   busy443,
		})
		msg := runInitWorkOnly(t, initCmd)
		var conflictErr *service.InitPortConflictError
		if !errors.As(msg.Err, &conflictErr) || len(conflictErr.Conflicts) != 1 {
			t.Fatalf("expected *InitPortConflictError, got %v", msg.Err)
		}
		suggested := conflictErr.Conflicts[0].SuggestedPort
		if suggested < state.RandomPortMin || suggested > state.RandomPortMax {
			t.Fatalf("expected suggested port in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, suggested)
		}
		m, _ = updateWithCmd(m, msg)

		// 移动光标到第 2 项「手动指定端口」并回车。
		m, _ = updateWithCmd(m, keyMsg("down"))
		var cmd tea.Cmd
		m, cmd = updateWithCmd(m, keyMsg("enter"))
		if cmd == nil {
			t.Fatal("expected action msg cmd after selecting manual")
		}
		m, _ = updateWithCmd(m, cmd())
		if m.form == nil || m.form.kind != formKindStandard || m.form.title != "手动指定部署端口" {
			t.Fatalf("expected manual port edit form opened, got form=%+v", m.form)
		}
		formView := stripDesignANSI(m.form.form.View())
		for _, want := range []string{"VLESS-Reality 端口", strconv.Itoa(suggested), "Hysteria2 端口", "AnyTLS 端口", "订阅服务端口"} {
			if !strings.Contains(formView, want) {
				t.Fatalf("manual port edit form missing %q:\n%s", want, formView)
			}
		}

		// 提交预填表单（冲突项已预填随机建议高端口），验证重试成功且落盘。
		if m.form.onSubmit == nil {
			t.Fatal("expected non-nil onSubmit on manual port edit form")
		}
		submitCmd := m.form.onSubmit(&m)
		m.form = nil
		m, cmd = updateWithCmd(m, submitCmd())
		retryMsg := runInitWorkOnly(t, cmd)
		if retryMsg.Err != nil {
			t.Fatalf("manual port retry init failed: %v", retryMsg.Err)
		}
		m, _ = updateWithCmd(m, retryMsg)
		st, err := state.NewStore(statePath).Load()
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if st.Protocols.VLESSReality.Port != suggested {
			t.Fatalf("expected vless port %d after manual form submit, got %d", suggested, st.Protocols.VLESSReality.Port)
		}
	})

	t.Run("path 3 cancels cleanly with zero side effects", func(t *testing.T) {
		m, statePath, cfgPath := newConflictModel(t)
		initCmd := m.runInitCmd(service.InitOptions{
			ConfigPath:      cfgPath,
			SkipCoreInstall: true,
			PortAvailable:   busy443,
		})
		msg := runInitWorkOnly(t, initCmd)
		m, _ = updateWithCmd(m, msg)

		// 直接按数字快捷键 3 取消部署。
		var cmd tea.Cmd
		m, cmd = updateWithCmd(m, keyMsg("3"))
		if cmd == nil {
			t.Fatal("expected action msg cmd after selecting cancel")
		}
		m, _ = updateWithCmd(m, cmd())
		if m.form != nil {
			t.Fatal("expected conflict menu closed after cancel")
		}
		if !strings.Contains(m.notice.text, "已取消部署") {
			t.Fatalf("expected cancel notice, got %q", m.notice.text)
		}
		if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
			t.Fatalf("state.json must not exist after cancel, statErr=%v", statErr)
		}
	})
}
