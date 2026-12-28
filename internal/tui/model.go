package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type viewTab int

const (
	viewDashboard viewTab = iota
	viewProtocols
	viewCerts
	viewRouting
	viewSubscription
	viewCore
	viewCount
)

var tabLabels = [viewCount]string{
	"仪表盘",
	"协议与端口",
	"证书中心",
	"分流与隧道",
	"订阅与通知",
	"内核与维护",
}

var tabShortLabels = [viewCount]string{
	"概览",
	"协议",
	"证书",
	"分流",
	"订阅",
	"内核",
}

type routeSubTab int

const (
	routeSubProfile routeSubTab = iota
	routeSubRulesets
	routeSubServerRules
	routeSubCustomRules
	routeSubOutbounds
	routeSubTunnelWARP
	routeSubCount
)

type subFormat int

const (
	subFmtSingBox subFormat = iota
	subFmtMihomo
	subFmtURI
	subFmtBase64
	subFmtQR
	subFmtCount
)

type subDeviceMode int

const (
	subModeDefault subDeviceMode = iota
	subModeAuto
	subModeIPv4Only
	subModeDualStack
	subModeCount
)

type coreSubTab int

const (
	coreSubService coreSubTab = iota
	coreSubLogs
	coreSubAPI
	coreSubState
	coreSubCount
)

const defaultCoreLogsLines = 120

const tuiPermissionHint = "权限不足：无法读取或写入系统配置，请按 q 退出后使用 sudo sbaio 运行"

func formatTUIError(prefix string, err error) string {
	if app.IsPermissionError(err) {
		return tuiPermissionHint
	}
	return fmt.Sprintf("%s: %v", prefix, err)
}

// Model 是 sing-box-aio Bubble Tea v2 顶层交互模型。
type Model struct {
	opts      Options
	statePath string
	buildInfo app.BuildInfo
	svc       *service.Service
	theme     uiTheme
	hasDarkBg bool

	width  int
	height int

	zones         *hitRegistry
	mouseEnabled  bool
	lastClickZone string
	lastClickAt   time.Time

	activeTab  viewTab
	showHelp   bool
	helpID     string
	helpScroll int
	pageScroll [viewCount]int
	lastKey    string

	inFlightReads  int
	inFlightWrites int
	busyLabel      string
	busySteps      []string
	busyStepStates []busyStepState
	busyLogs       []string
	busyLogVP      viewport.Model
	progressCh     <-chan service.ProgressEvent
	busyStartedAt  time.Time
	spinner        spinner.Model
	exePath        string

	notice      notice
	noticeSeq   int
	form        *activeForm
	initSuccess *initSuccessMsg

	// 只读业务状态快照（所有写操作均通过 svc 异步执行）。
	uninitialized bool
	loaded        bool
	loadErr       error
	status        *service.StatusReport
	rawState      *state.State
	protocols     []service.ProtocolSummary
	certs         []cert.CertStatus
	providers     []state.CertProvider
	presets       []service.RoutePresetInfo
	rulesets      *service.RulesetListResult
	serverRules   []state.ServerRule
	customRules   []state.CustomRule
	outbounds     []state.ExternalOutbound
	dashboard     *service.DashboardInfo
	doctorReport  *sys.DoctorReport

	// 各视图光标与子页状态。
	welcomeCursor int
	protoCursor   int
	certCursor    int

	routeSub    routeSubTab
	routeCursor int

	subFmt          subFormat
	subMode         subDeviceMode
	subViewport     viewport.Model
	subPreview      string
	subErr          string
	subRawMode      bool
	subQRModal      bool
	qrCacheKey      string
	qrCacheVal      string
	qrCacheErr      error
	gitlabLinks     []service.GitLabDirectLink
	gitlabPaths     []string
	gitlabWithToken bool
	gitlabShowQR    bool

	coreSub       coreSubTab
	coreLogsLines int
	logViewport   viewport.Model
	logContent    string
	logRawMode    bool
	coreOverride  viewport.Model
}

// NewModel 初始化 Bubble Tea v2 顶层模型。
func NewModel(opts Options) Model {
	if opts.StatePath == "" {
		opts.StatePath = state.DefaultStatePath
	}
	if opts.Service == nil {
		opts.Service = service.NewWiredService(opts.StatePath)
	}

	isDark := detectDefaultDarkBg()
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	th := newTheme(isDark)
	sp.Style = th.accent

	subVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(14))
	logVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(14))
	ovVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(12))
	busyLogVP := viewport.New(viewport.WithWidth(64), viewport.WithHeight(14))

	exePath := "-"
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		exePath = exe
	}

	return Model{
		opts:          opts,
		statePath:     opts.StatePath,
		buildInfo:     opts.BuildInfo,
		svc:           opts.Service,
		theme:         th,
		hasDarkBg:     isDark,
		width:         120,
		height:        36,
		zones:         newHitRegistry(),
		mouseEnabled:  true,
		activeTab:     viewDashboard,
		spinner:       sp,
		exePath:       exePath,
		coreLogsLines: defaultCoreLogsLines,
		subViewport:   subVP,
		logViewport:   logVP,
		coreOverride:  ovVP,
		busyLogVP:     busyLogVP,
	}
}

// Init 请求终端背景色探测并异步拉取初始状态快照（空闲时不启动 Spinner Tick）。
func (m Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.loadSnapshotCmd())
}

func (m *Model) applyTheme(isDark bool) {
	m.hasDarkBg = isDark
	m.theme = newTheme(isDark)
	m.spinner.Style = m.theme.accent
	if m.form != nil {
		m.form.setDarkBg(isDark)
	}
}

func (m Model) isBusy() bool {
	return m.inFlightReads > 0 || m.inFlightWrites > 0
}

func (m Model) isWriteBusy() bool {
	return m.inFlightWrites > 0
}

func (m *Model) beginWrite(label string, steps []string) tea.Cmd {
	alreadyBusy := m.isBusy()
	m.inFlightWrites++
	m.busyLabel = label
	m.busySteps = steps
	m.busyStepStates = make([]busyStepState, len(steps))
	for i, title := range steps {
		m.busyStepStates[i] = busyStepState{title: title, status: "pending"}
	}
	m.busyLogs = nil
	m.busyLogVP.SetContent("")
	m.busyLogVP.GotoTop()
	m.progressCh = nil
	m.busyStartedAt = time.Now()
	m.syncViewports()
	if alreadyBusy {
		if len(steps) > 0 {
			return m.scheduleBusyTick()
		}
		return nil
	}
	if len(steps) > 0 {
		return tea.Batch(m.spinner.Tick, m.scheduleBusyTick())
	}
	return m.spinner.Tick
}

func (m *Model) beginRead(label string) tea.Cmd {
	alreadyBusy := m.isBusy()
	m.inFlightReads++
	if m.inFlightWrites == 0 {
		m.busyLabel = label
		m.busySteps = nil
		m.busyStepStates = nil
		m.busyLogs = nil
		m.busyLogVP.SetContent("")
		m.progressCh = nil
		m.busyStartedAt = time.Now()
	}
	if alreadyBusy {
		return nil
	}
	return m.spinner.Tick
}

func (m *Model) beginRefresh() tea.Cmd {
	return m.beginRead("正在刷新状态...")
}

func (m *Model) finishWrite() {
	if m.inFlightWrites > 0 {
		m.inFlightWrites--
	}
	if m.inFlightWrites == 0 {
		m.busySteps = nil
		m.busyStepStates = nil
		m.busyLogs = nil
		m.busyLogVP.SetContent("")
		m.progressCh = nil
		if m.inFlightReads == 0 {
			m.busyLabel = ""
			m.busyStartedAt = time.Time{}
		} else {
			m.busyLabel = "正在刷新状态..."
		}
	}
}

func (m *Model) finishRead() {
	if m.inFlightReads > 0 {
		m.inFlightReads--
	}
	if m.inFlightReads == 0 && m.inFlightWrites == 0 {
		m.busyLabel = ""
		m.busySteps = nil
		m.busyStepStates = nil
		m.busyLogs = nil
		m.busyLogVP.SetContent("")
		m.progressCh = nil
		m.busyStartedAt = time.Time{}
	}
}

func (m *Model) scheduleBusyTick() tea.Cmd {
	started := m.busyStartedAt
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return busyTickMsg{startedAt: started}
	})
}

// Update 处理窗口尺寸、终端背景色、全局 F1 帮助、异步消息、表单交互与键盘导航。
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(msg.Width, 40)
		m.height = max(msg.Height, 16)
		m.syncViewports()
		m.clampPageScroll()
		return m, nil

	case tea.BackgroundColorMsg:
		m.applyTheme(msg.IsDark())
		return m, nil

	case spinner.TickMsg:
		// 仅在存在在途任务时续订 Spinner 帧，空闲彻底停转。
		if !m.isBusy() {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case busyTickMsg:
		if !m.isWriteBusy() || !msg.startedAt.Equal(m.busyStartedAt) {
			return m, nil
		}
		return m, m.scheduleBusyTick()

	case initProgressMsg:
		if !m.isWriteBusy() || m.progressCh == nil {
			return m, nil
		}
		m.applyProgressEvent(msg.event)
		return m, waitProgressCmd(m.progressCh)

	case initProgressClosedMsg:
		m.progressCh = nil
		return m, nil

	case clearNoticeMsg:
		if msg.seq == m.noticeSeq && !m.notice.persistent {
			m.notice = notice{}
			m.syncViewports()
		}
		return m, nil

	case snapshotMsg:
		m.finishRead()
		m.loaded = true
		if msg.err != nil {
			m.loadErr = msg.err
			if app.IsPermissionError(msg.err) {
				m.uninitialized = false
			}
			m.setNotice(noticeErr, formatTUIError("加载状态失败", msg.err))
			return m, m.clearNoticeLater()
		}
		m.loadErr = nil
		m.uninitialized = msg.uninitialized
		m.status = msg.status
		m.rawState = msg.rawState
		m.protocols = msg.protocols
		m.certs = msg.certs
		m.providers = msg.providers
		m.presets = msg.presets
		m.rulesets = msg.rulesets
		m.serverRules = msg.serverRules
		m.customRules = msg.customRules
		m.outbounds = msg.outbounds
		m.dashboard = msg.dashboard
		m.clampCursors()
		m.syncViewports()
		m.refreshSubPreview()
		m.refreshOverridePreview()
		return m, nil

	case actionDoneMsg:
		m.finishWrite()
		if msg.err != nil {
			var protoConflictErr *service.ProtoPortConflictError
			if errors.As(msg.err, &protoConflictErr) {
				m.setNotice(noticeWarn, "检测到协议端口冲突，请选择处理方式")
				return m, tea.Batch(m.clearNoticeLater(), m.openProtoPortConflictMenu(protoConflictErr))
			}
			m.setNotice(noticeErr, formatTUIError(msg.summary+" 失败", msg.err))
			return m, m.clearNoticeLater()
		}
		kind := msg.kind
		if kind == noticeNone {
			kind = noticeOK
		}
		if msg.persistent {
			m.setPersistentNotice(kind, msg.summary)
		} else {
			m.setNotice(kind, msg.summary)
		}
		var cmds []tea.Cmd
		if clearCmd := m.clearNoticeLater(); clearCmd != nil {
			cmds = append(cmds, clearCmd)
		}
		if msg.refresh {
			if tick := m.beginRefresh(); tick != nil {
				cmds = append(cmds, tick)
			}
			cmds = append(cmds, m.loadSnapshotCmd())
		}
		if len(cmds) == 0 {
			return m, nil
		}
		return m, tea.Batch(cmds...)

	case initSuccessMsg:
		m.finishWrite()
		if msg.Err != nil {
			var conflictErr *service.InitPortConflictError
			if errors.As(msg.Err, &conflictErr) {
				m.setNotice(noticeWarn, "检测到端口已被占用，请选择处理方式")
				return m, tea.Batch(m.clearNoticeLater(), m.openInitPortConflictMenu(msg.Opts, conflictErr.Conflicts))
			}
			m.setNotice(noticeErr, formatTUIError("初始化失败", msg.Err))
			return m, m.clearNoticeLater()
		}
		copied := msg
		m.initSuccess = &copied
		m.uninitialized = false
		m.setNotice(noticeOK, "部署完成，可直接扫码或复制订阅链接使用")
		cmds := []tea.Cmd{m.clearNoticeLater(), m.loadSnapshotCmd()}
		if tick := m.beginRefresh(); tick != nil {
			cmds = append(cmds, tick)
		}
		return m, tea.Batch(cmds...)

	case initPortConflictActionMsg:
		switch msg.action {
		case "use_suggested":
			next := msg.opts
			for _, c := range msg.conflicts {
				applyInitOptPort(&next, c.Target, c.SuggestedPort)
			}
			next.AutoResolvePorts = true
			return m, m.runInitCmdWithNotes(next, formatInitPortAdjustmentNotes(msg.conflicts))
		case "manual":
			return m, m.openInitPortEditForm(msg.opts, msg.conflicts)
		case "cancel":
			m.setNotice(noticeWarn, "已取消部署，未修改任何配置")
			return m, m.clearNoticeLater()
		default:
			return m, nil
		}

	case initPortManualSubmitMsg:
		return m, m.runInitCmd(msg.opts)

	case switchTabMsg:
		m.switchActiveTab(msg.tab)
		return m, nil

	case openProtoReadinessGuideMsg:
		return m, m.openProtocolReadinessGuide(msg.proto)

	case logsLoadedMsg:
		m.finishRead()
		if msg.err != nil {
			if app.IsPermissionError(msg.err) {
				m.logContent = tuiPermissionHint
			} else {
				m.logContent = fmt.Sprintf("读取日志失败: %v\n\n%s", msg.err, msg.content)
			}
			m.setNotice(noticeErr, formatTUIError("读取日志失败", msg.err))
		} else {
			if strings.TrimSpace(msg.content) == "" {
				m.logContent = "（暂无日志输出）"
			} else {
				m.logContent = msg.content
			}
			m.setNotice(noticeOK, "已刷新 sing-box 日志")
		}
		m.applyLogViewportContent()
		m.logViewport.GotoBottom()
		return m, m.clearNoticeLater()

	case stateExportedMsg:
		m.finishRead()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("导出状态失败", msg.err))
		} else {
			mode := "完整"
			if msg.redact {
				mode = "脱敏"
			}
			m.setNotice(noticeOK, fmt.Sprintf("已导出%s状态至 %s", mode, msg.path))
		}
		return m, m.clearNoticeLater()

	case gitlabPushedMsg:
		m.finishWrite()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("GitLab 推送失败", msg.err))
			return m, m.clearNoticeLater()
		}
		m.gitlabLinks = msg.links
		m.gitlabPaths = make([]string, 0, len(msg.links))
		for _, l := range msg.links {
			m.gitlabPaths = append(m.gitlabPaths, l.Path)
		}
		if m.gitlabShowQR {
			m.setGitLabQRPreview()
		}
		summary := fmt.Sprintf("GitLab 推送完成（commit=%s, branch=%s, 直链=%d）", orDash(msg.commitID), orDash(msg.branch), len(msg.links))
		kind := noticeOK
		if m.gitlabWithToken {
			summary += " · 警告: 已显示 private_token"
			kind = noticeWarn
		}
		m.setNotice(kind, summary)
		return m, m.clearNoticeLater()

	case gitlabLinksMsg:
		m.finishRead()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("生成 GitLab 直链失败", msg.err))
			return m, m.clearNoticeLater()
		}
		m.gitlabLinks = msg.links
		m.gitlabWithToken = msg.withToken
		m.gitlabShowQR = msg.showQR
		if m.gitlabShowQR {
			m.setGitLabQRPreview()
		} else {
			m.refreshSubPreview()
		}
		if m.gitlabWithToken {
			m.setNotice(noticeWarn, "已显示含 private_token 的 GitLab Raw 直链，请注意保密")
		} else {
			m.setNotice(noticeOK, "已切换为无明文 token 的 GitLab Raw 直链")
		}
		return m, m.clearNoticeLater()

	case doctorLoadedMsg:
		m.finishRead()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("网络体检失败", msg.err))
			return m, m.clearNoticeLater()
		}
		m.doctorReport = msg.report
		warnCount := 0
		if msg.report != nil {
			for _, adv := range msg.report.Advices {
				if strings.EqualFold(adv.Level, "warn") {
					warnCount++
				}
			}
		}
		if warnCount > 0 {
			m.setNotice(noticeWarn, fmt.Sprintf("网络体检完成：发现 %d 条风险警告，详见仪表盘卡片", warnCount))
		} else {
			m.setNotice(noticeOK, "网络体检完成（只读，未修改任何配置）")
		}
		return m, m.clearNoticeLater()

	case sniProbeLoadedMsg:
		m.finishRead()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("实测伪装域名失败", msg.err))
			return m, m.clearNoticeLater()
		}
		return m, m.openSNIProbeResultMenu(msg.protoDisplay, msg.results)

	case selfUpdateCheckedMsg:
		m.finishRead()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("检查 sing-box-aio 更新失败", msg.err))
			return m, m.clearNoticeLater()
		}
		return m, m.openSelfUpdateCheckResult(msg.res)

	case selfUpdateAppliedMsg:
		m.finishWrite()
		if msg.err != nil {
			m.setNotice(noticeErr, formatTUIError("更新 sing-box-aio 管理工具失败", msg.err))
			return m, m.clearNoticeLater()
		}
		return m, m.openSelfUpdateResultDialog(msg.res, msg.noRestartSub)
	}

	// 全局 F1 帮助与 F2/ctrl+g 鼠标切换必须在 m.form != nil 分支前拦截，确保草稿零丢失。
	if kp, ok := msg.(tea.KeyPressMsg); ok {
		key := kp.String()
		if key == "f1" {
			m.toggleHelp()
			return m, nil
		}
		if key == "f2" || key == "ctrl+g" {
			return m.toggleMouseMode()
		}
		if m.showHelp {
			return m.handleHelpKey(key)
		}
		if m.form == nil {
			m.lastKey = key
		}
	}

	if mc, ok := msg.(tea.MouseClickMsg); ok {
		return m.handleMouseClick(mc)
	}
	if mw, ok := msg.(tea.MouseWheelMsg); ok {
		return m.handleMouseWheel(mw)
	}

	// 弹窗表单打开时优先消费其余按键与消息。
	if m.form != nil {
		if kp, ok := msg.(tea.KeyPressMsg); ok && kp.String() == "ctrl+c" {
			return m, tea.Quit
		}
		cmd := m.updateForm(msg)
		return m, cmd
	}

	if kp, ok := msg.(tea.KeyPressMsg); ok {
		return m.handleKeyPress(kp)
	}

	return m, nil
}

func (m Model) handleHelpKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "f1":
		m.showHelp = false
	case "?", "q":
		// 仅在非输入态（无打开表单）允许 ? / q 关闭帮助浮层。
		if m.form == nil {
			m.showHelp = false
		}
	case "up", "k":
		if res := m.helpScrollMetrics(); res.scrollable {
			m.helpScroll = max(m.helpScroll-1, 0)
		}
	case "down", "j":
		if res := m.helpScrollMetrics(); res.scrollable {
			m.helpScroll = min(m.helpScroll+1, res.maxOffset)
		}
	case "pgup":
		if res := m.helpScrollMetrics(); res.scrollable {
			m.helpScroll = max(m.helpScroll-max(res.visibleLines-1, 3), 0)
		}
	case "pgdown":
		if res := m.helpScrollMetrics(); res.scrollable {
			m.helpScroll = min(m.helpScroll+max(res.visibleLines-1, 3), res.maxOffset)
		}
	case "left", "h":
		m.stepHelpPage(-1)
	case "right", "l":
		m.stepHelpPage(1)
	}
	return m, nil
}

func (m Model) isBusySafeKey(key string) bool {
	switch key {
	case "ctrl+c", "q", "?", "f1", "f2", "ctrl+g", "esc", "ctrl+t":
		return true
	case "1", "2", "3", "4", "5", "6", "tab", "shift+tab", "[", "]":
		return true
	case "h", "l", "left", "right", "j", "k", "up", "down", "pgup", "pgdown":
		return true
	case "w":
		return m.activeTab == viewSubscription || (m.activeTab == viewCore && m.coreSub == coreSubLogs)
	case "z":
		return m.activeTab == viewSubscription
	case "f", "c":
		return m.activeTab == viewSubscription || m.activeTab == viewDashboard
	case "L":
		return m.activeTab == viewCore
	default:
		return false
	}
}

func (m Model) handleKeyPress(kp tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := kp.String()

	// 全局紧急退出。
	if key == "ctrl+c" {
		return m, tea.Quit
	}

	// 初始化成功卡片确认后回到主管理面板。
	if m.initSuccess != nil {
		switch key {
		case "q":
			return m, tea.Quit
		case "?":
			m.toggleHelp()
			return m, nil
		case "ctrl+t":
			return m.toggleTheme()
		case "enter", "esc":
			m.initSuccess = nil
			m.activeTab = viewDashboard
			return m, nil
		case "s":
			m.initSuccess = nil
			m.activeTab = viewSubscription
			m.refreshSubPreview()
			return m, nil
		case "c":
			return m, m.copyInitSuccessSubURL()
		}
		return m, nil
	}

	// 全屏二维码浮层活跃时优先拦截按键，支持 c 复制与 Esc/Enter/z/q 零丢态关闭。
	if m.subQRModal {
		if key == "?" {
			m.toggleHelp()
			return m, nil
		}
		if key == "ctrl+t" {
			return m.toggleTheme()
		}
		return m.handleQRModalKey(key)
	}

	// 全局 busy 写锁：阻断并发写操作，放行只读导航、帮助与已完成写入后的快照刷新。
	if m.isWriteBusy() && !m.isBusySafeKey(key) {
		m.setNotice(noticeWarn, "当前操作正在进行中，请稍候…")
		return m, m.clearNoticeLater()
	}

	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.toggleHelp()
		return m, nil
	case "ctrl+t":
		return m.toggleTheme()
	case "esc":
		m.clearNotice()
		return m, nil
	case "1":
		m.switchActiveTab(viewDashboard)
		return m, nil
	case "2", "3", "4", "5", "6":
		if m.uninitialized {
			return m, nil
		}
		m.switchActiveTab(viewTab(key[0] - '1'))
		return m, nil
	case "tab", "]":
		if m.uninitialized {
			return m, nil
		}
		m.switchActiveTab((m.activeTab + 1) % viewCount)
		return m, nil
	case "shift+tab", "[":
		if m.uninitialized {
			return m, nil
		}
		m.switchActiveTab((m.activeTab - 1 + viewCount) % viewCount)
		return m, nil
	case "r":
		if m.inFlightReads > 0 {
			return m, nil
		}
		if m.activeTab == viewCore && m.coreSub == coreSubLogs {
			return m, m.loadCoreLogsCmd()
		}
		tick := m.beginRefresh()
		return m, tea.Batch(tick, m.loadSnapshotCmd())
	}

	if !m.hasEmbeddedViewportFocus() && !(m.activeTab == viewDashboard && m.uninitialized) {
		switch key {
		case "pgdown":
			if m.scrollPageBy(max(m.availBodyHeight()-3, 3)) {
				return m, nil
			}
		case "pgup":
			if m.scrollPageBy(-max(m.availBodyHeight()-3, 3)) {
				return m, nil
			}
		}
	}

	switch m.activeTab {
	case viewDashboard:
		return m.updateDashboard(key)
	case viewProtocols:
		return m.updateProtocols(key)
	case viewCerts:
		return m.updateCerts(key)
	case viewRouting:
		return m.updateRouting(key)
	case viewSubscription:
		return m.updateSubscription(kp, key)
	case viewCore:
		return m.updateCore(kp, key)
	default:
		return m, nil
	}
}

func (m Model) toggleTheme() (tea.Model, tea.Cmd) {
	m.applyTheme(!m.hasDarkBg)
	if m.hasDarkBg {
		m.setNotice(noticeOK, "已切换为深色主题")
	} else {
		m.setNotice(noticeOK, "已切换为浅色主题")
	}
	return m, m.clearNoticeLater()
}

// View 渲染 Bubble Tea v2 的 tea.View（启用 AltScreen、窗口标题与按需鼠标模式）。
func (m Model) View() tea.View {
	content := m.renderLayout()
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "sing-box-aio"
	if m.mouseEnabled {
		v.MouseMode = tea.MouseModeCellMotion
	} else {
		v.MouseMode = tea.MouseModeNone
	}
	return v
}

func (m Model) availBodyHeight() int {
	w := max(m.width, minTermWidth)
	chromeH := lipgloss.Height(m.renderHeader(w)) + 1 + lipgloss.Height(m.renderFooter(w))
	if m.notice.kind != noticeNone && strings.TrimSpace(m.notice.text) != "" {
		chromeH += lipgloss.Height(m.renderNoticeBanner(w))
	}
	return max(m.height-chromeH, 4)
}

func (m Model) renderLayout() string {
	ctx := m.layoutContext()
	w := ctx.termW
	cw := ctx.contentW

	// 全屏居中二维码浮层独占整个终端高度，确保 80x24 下完整容纳订阅二维码。
	if m.subQRModal && !m.showHelp && m.form == nil && m.initSuccess == nil {
		return m.zones.scanAndStrip(m.renderQRModalOverlay(w, ctx.termH))
	}

	header := m.renderHeader(w)
	tabs := m.renderTabBar(w)
	footer := m.renderFooter(w)

	var banner string
	if m.notice.kind != noticeNone && strings.TrimSpace(m.notice.text) != "" {
		banner = m.renderNoticeBanner(w)
	}

	headerH := lipgloss.Height(header)
	tabsH := lipgloss.Height(tabs)
	bannerH := 0
	if banner != "" {
		bannerH = lipgloss.Height(banner)
	}
	footerH := lipgloss.Height(footer)
	availH := max(m.height-headerH-tabsH-bannerH-footerH, 1)

	isModal := false
	var body string
	switch {
	case m.showHelp:
		isModal = true
		body = m.renderHelpOverlay(w)
	case m.form != nil:
		isModal = true
		body = m.renderFormOverlay(w)
	case m.initSuccess != nil:
		isModal = true
		body = m.renderInitSuccessCard(w)
	case m.isWriteBusy() && len(m.busySteps) > 0:
		body = m.renderBusyConsole(cw)
	default:
		body = m.renderActiveTabBody(cw)
	}

	// 严格视口高度预算：窄屏堆叠页面启用统一垂直滚动容器，确保底栏永远锚定可见。
	if !isModal {
		if m.isWriteBusy() && len(m.busySteps) > 0 {
			body = clampLinesCount(body, availH)
		} else if lipgloss.Height(body) > availH {
			res := sliceScrollWindow(body, m.pageScroll[m.activeTab], availH, scrollWindowOptions{
				singleBottomBar: true,
				maxWidth:        cw,
				mutedStyle:      m.theme.muted,
			})
			body = res.content
		}
	} else if lipgloss.Height(body) > availH {
		body = clampLinesCount(body, availH)
	}

	parts := []string{header, tabs}
	if banner != "" {
		parts = append(parts, banner)
	}
	parts = append(parts, body)

	// 将底栏稳定锚定在终端底部。
	upper := strings.Join(parts, "\n")
	upperLines := lipgloss.Height(upper)
	gap := m.height - upperLines - footerH
	if gap > 0 {
		upper += strings.Repeat("\n", gap)
	}
	return m.zones.scanAndStrip(upper + "\n" + footer)
}

func (m Model) renderHeader(w int) string {
	ver := formatVersionLabel(m.buildInfo.Version)
	brand := m.theme.title.Render("sing-box-aio") + " " + m.theme.muted.Render(ver)

	stateTag := m.theme.statusBadge("stop", "未初始化")
	if m.loadErr != nil && m.status == nil {
		if app.IsPermissionError(m.loadErr) {
			stateTag = m.theme.statusBadge("err", "权限不足")
		} else {
			stateTag = m.theme.statusBadge("err", "加载失败")
		}
	} else if m.loaded && !m.uninitialized && m.status != nil {
		if m.status.SingBoxService.Active {
			stateTag = m.theme.statusBadge("run", "运行中")
		} else {
			stateTag = m.theme.statusBadge("stop", "已停止")
		}
	}

	busyText := ""
	if m.isBusy() {
		busyText = " " + m.spinner.View() + " " + m.theme.accent.Render(m.busyLabel)
	}

	left := brand + "  " + stateTag + busyText
	right := m.theme.muted.Render(truncateVisual(m.statePath, max(w/3, 18)))
	space := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	line := m.theme.header.Render(truncateVisual(left+strings.Repeat(" ", space)+right, w))
	return line + "\n" + m.theme.renderDivider(w)
}

func (m Model) renderTabBar(w int) string {
	labels := tabLabels
	if w < 86 {
		labels = tabShortLabels
	}
	if m.uninitialized {
		first := m.zones.mark("tab:0", m.theme.tabActive.Render("1 "+labels[viewDashboard]))
		note := m.theme.muted.Render("初始化完成后解锁全部管理页面")
		return truncateVisual(first+"  "+note, w)
	}

	items := make([]string, 0, viewCount)
	for i := range viewCount {
		label := fmt.Sprintf("%d %s", i+1, labels[i])
		var pill string
		switch {
		case m.form != nil:
			pill = m.theme.tabDim.Render(label)
		case i == m.activeTab:
			pill = m.theme.tabActive.Render(label)
		default:
			pill = m.theme.tabIdle.Render(label)
		}
		items = append(items, m.zones.mark(fmt.Sprintf("tab:%d", i), pill))
	}
	return truncateVisual(strings.Join(items, " "), w)
}

const maxAlertNoticeLines = 3

func (m Model) renderNoticeBanner(w int) string {
	style := m.theme.okText
	prefix := "✓ "
	allowWrap := false
	switch m.notice.kind {
	case noticeWarn:
		style = m.theme.warnText
		prefix = "⚠ "
		allowWrap = true
	case noticeErr:
		style = m.theme.errText
		prefix = "✗ "
		allowWrap = true
	}

	raw := prefix + m.notice.text
	if m.notice.persistent {
		raw += " · Esc 关闭"
	}

	innerW := max(w-2, 20)
	if !allowWrap {
		msg := truncateVisual(raw, innerW)
		return style.Render(padVisualRight(" "+msg, w))
	}

	wrapped := wrapTextVisual(raw, innerW)
	lines := strings.Split(wrapped, "\n")
	if len(lines) > maxAlertNoticeLines {
		suffix := "…"
		if m.notice.persistent {
			suffix = "… · Esc 关闭"
		}
		lines = lines[:maxAlertNoticeLines]
		lastLine := strings.TrimRight(lines[maxAlertNoticeLines-1], " \t")
		lastBudget := max(innerW-lipgloss.Width(suffix), 0)
		if lipgloss.Width(lastLine) > lastBudget {
			trimmed := truncateVisual(lastLine, lastBudget)
			trimmed = strings.TrimSuffix(trimmed, "…")
			lastLine = strings.TrimRight(trimmed, " \t")
		}
		lines[maxAlertNoticeLines-1] = lastLine + suffix
	}
	for i, line := range lines {
		lines[i] = style.Render(padVisualRight(" "+line, w))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderFooter(w int) string {
	var text string
	switch {
	case m.showHelp:
		text = m.theme.hint("←/→", "翻页") + " · " +
			m.theme.hint("↑/↓", "滚动")
	case m.form != nil:
		text = m.formFooterHint()
	case m.initSuccess != nil:
		text = m.theme.hint("c", "复制链接") + " · " +
			m.theme.hint("Enter/Esc", "管理面板") + " · " +
			m.theme.hint("s", "全部格式")
	case m.uninitialized:
		text = m.theme.hint("↑/↓", "选择") + " · " +
			m.theme.hint("Enter", "开始部署") + " · " +
			m.theme.hint("d", "只读体检") + " · " +
			m.theme.hint("q", "退出")
	default:
		ctxHints := m.contextHints()
		global := m.theme.hint("1-6", "切页") + " · " +
			m.theme.hint("q", "退出")
		if ctxHints != "" {
			text = ctxHints + "  │  " + global
		} else {
			text = global
		}
	}

	right := m.renderFooterCapsules(w)
	rightW := lipgloss.Width(right)
	leftMax := max(w-rightW-2, 0)
	left := truncateVisual(text, leftMax)
	gap := max(w-lipgloss.Width(left)-rightW, 1)
	if left == "" {
		return m.theme.renderDivider(w) + "\n" + truncateVisual(right, w)
	}
	line := m.theme.footer.Render(left) + strings.Repeat(" ", gap) + right
	return m.theme.renderDivider(w) + "\n" + line
}

func (m Model) renderFooterCapsules(w int) string {
	mouseLabel := "鼠标:开 F2"
	if !m.mouseEnabled {
		mouseLabel = "划词模式 F2"
	}
	themeLabel := "主题 ^T"
	helpLabel := "帮助 F1"
	if w < 96 {
		mouseLabel = "鼠标 F2"
		if !m.mouseEnabled {
			mouseLabel = "划词 F2"
		}
		themeLabel = "^T"
		helpLabel = "F1"
	}
	mouseBtn := m.zones.mark("footer:mouse", m.theme.toolCapsule(mouseLabel, !m.mouseEnabled))
	themeBtn := m.zones.mark("footer:theme", m.theme.toolCapsule(themeLabel, false))
	helpBtn := m.zones.mark("footer:help", m.theme.toolCapsule(helpLabel, m.showHelp))
	return mouseBtn + " " + themeBtn + " " + helpBtn
}

func (m Model) contextHints() string {
	switch m.activeTab {
	case viewDashboard:
		return m.theme.hint("c", "复制链接") + " " + m.theme.hint("d", "体检") + " " + m.theme.hint("a", "更多操作") + " " + m.theme.hint("r", "刷新")
	case viewProtocols:
		return m.theme.hint("↑/↓", "选择") + " " + m.theme.hint("Space", "启停/配置") + " " + m.theme.hint("e", "编辑") + " " + m.theme.hint("a", "更多操作")
	case viewCerts:
		return m.theme.hint("↑/↓", "选择") + " " + m.theme.hint("a", "更多操作") + " " + m.theme.hint("Del", "删除")
	case viewRouting:
		return m.theme.hint("←/→", "子页") + " " + m.theme.hint("↑/↓", "选择") + " " + m.theme.hint("a", "更多操作")
	case viewSubscription:
		hints := m.theme.hint("←/→", "切格式") + " " + m.theme.hint("↑/↓", "滚动") + " " + m.theme.hint("w", "折行")
		if m.subFmt == subFmtQR {
			hints += " " + m.theme.hint("z/Enter", "放大二维码")
		} else {
			hints += " " + m.theme.hint("z", "放大二维码")
		}
		return hints + " " + m.theme.hint("c", "复制") + " " + m.theme.hint("a", "更多操作")
	case viewCore:
		hints := m.theme.hint("←/→", "子页") + " " + m.theme.hint("↑/↓", "滚动")
		if m.coreSub == coreSubLogs {
			hints += " " + m.theme.hint("w", "折行/原始")
		}
		return hints + " " + m.theme.hint("a", "更多操作")
	default:
		return ""
	}
}

func (m Model) renderFormOverlay(w int) string {
	availH := max(m.availBodyHeight(), 1)
	compact := availH <= modalCompactThreshold
	fw := formWidthForWindow(w)
	header := m.form.modalHeaderText(m.theme, fw)
	body := m.form.view(m.theme, m.zones, fw, availH)
	sep := "\n\n"
	if compact {
		sep = "\n"
	}
	content := header + sep + body
	modalStyle := modalStyleForHeight(m.theme, availH)
	box := m.zones.mark("modal:box", modalStyle.Width(fw+6).Render(content))
	return centerBlock(box, w, availH)
}

const (
	maxBusyLogs         = 200
	progressChanBufSize = 64
)

type busyConsoleLayout struct {
	topCardH     int
	mainH        int
	isWide       bool
	leftW        int
	rightW       int
	stepsInnerH  int
	logsInnerH   int
	stepsShowSub bool
}

func (m Model) busyConsoleMetrics(ctx layoutContext) busyConsoleLayout {
	cw := ctx.contentW
	topCardH := 5
	if !ctx.isWide {
		topCardH = 4
	}
	stepCount := max(len(m.busyStepStates), len(m.busySteps))
	mainH := max(ctx.bodyH-topCardH, 2*cardChromeLines+2)
	if ctx.isWide {
		leftW, rightW := splitWidths(cw, deployStepsRatio, 0, 0)
		innerH := max(mainH-cardChromeLines, 1)
		return busyConsoleLayout{
			topCardH:     topCardH,
			mainH:        mainH,
			isWide:       true,
			leftW:        leftW,
			rightW:       rightW,
			stepsInnerH:  innerH,
			logsInnerH:   innerH,
			stepsShowSub: stepCount > 0 && stepCount*2 <= innerH,
		}
	}

	stepsInnerH := max(stepCount, 1)
	maxStepsInner := max(mainH-2*cardChromeLines-2, 1)
	if stepsInnerH > maxStepsInner {
		stepsInnerH = maxStepsInner
	}
	logsInnerH := max(mainH-(stepsInnerH+cardChromeLines)-cardChromeLines, 1)
	return busyConsoleLayout{
		topCardH:     topCardH,
		mainH:        mainH,
		isWide:       false,
		leftW:        cw,
		rightW:       cw,
		stepsInnerH:  stepsInnerH,
		logsInnerH:   logsInnerH,
		stepsShowSub: false,
	}
}

func sendProgressNonBlocking(ch chan service.ProgressEvent, ev service.ProgressEvent) {
	select {
	case ch <- ev:
		return
	default:
	}
	// 缓冲满时丢弃最旧一条，保证后台部署 goroutine 永不被慢 UI 阻塞。
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- ev:
	default:
	}
}

func waitProgressCmd(ch <-chan service.ProgressEvent) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return initProgressClosedMsg{}
		}
		return initProgressMsg{event: ev}
	}
}

func (m *Model) applyProgressEvent(ev service.ProgressEvent) {
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}

	if ev.StepIndex >= 0 {
		for len(m.busyStepStates) <= ev.StepIndex {
			idx := len(m.busyStepStates)
			title := ev.StepTitle
			if idx < len(m.busySteps) && m.busySteps[idx] != "" {
				title = m.busySteps[idx]
			}
			m.busyStepStates = append(m.busyStepStates, busyStepState{
				title:  title,
				status: "pending",
			})
		}
		st := &m.busyStepStates[ev.StepIndex]
		if ev.StepTitle != "" {
			st.title = ev.StepTitle
		}
		switch ev.Status {
		case "running":
			st.status = "running"
			if st.startedAt.IsZero() {
				st.startedAt = ts
			}
			if msg := strings.TrimSpace(ev.Message); msg != "" {
				st.detail = msg
			}
		case "done", "warn", "error":
			st.status = ev.Status
			if !st.startedAt.IsZero() {
				st.elapsed = max(ts.Sub(st.startedAt), 0)
			}
			if msg := strings.TrimSpace(ev.Message); msg != "" {
				st.detail = msg
			}
		}
	}

	line := formatBusyLogLine(ev, ts)
	if line != "" {
		wasAtBottom := len(m.busyLogs) == 0 || m.busyLogVP.AtBottom()
		m.busyLogs = append(m.busyLogs, line)
		if len(m.busyLogs) > maxBusyLogs {
			m.busyLogs = m.busyLogs[len(m.busyLogs)-maxBusyLogs:]
		}
		wrapW := max(m.busyLogVP.Width(), 24)
		m.busyLogVP.SetContent(wrapTextVisual(strings.Join(m.busyLogs, "\n"), wrapW))
		if wasAtBottom {
			m.busyLogVP.GotoBottom()
		}
	}
}

func formatBusyLogLine(ev service.ProgressEvent, ts time.Time) string {
	clock := ts.Local().Format("15:04:05")
	msg := strings.TrimSpace(ev.Message)
	title := strings.TrimSpace(ev.StepTitle)
	sym := "·"
	switch ev.Status {
	case "running":
		sym = "▸"
	case "done":
		sym = "✓"
	case "warn":
		sym = "⚠"
	case "error":
		sym = "✗"
	}
	if ev.StepIndex >= 0 && ev.Status != "log" {
		if msg != "" {
			return fmt.Sprintf("[%s] %s %s：%s", clock, sym, title, msg)
		}
		return fmt.Sprintf("[%s] %s %s", clock, sym, title)
	}
	if msg == "" {
		return ""
	}
	return fmt.Sprintf("[%s] %s %s", clock, sym, msg)
}

func (m Model) busyStepList() []busyStepState {
	if len(m.busyStepStates) > 0 {
		return m.busyStepStates
	}
	out := make([]busyStepState, len(m.busySteps))
	for i, s := range m.busySteps {
		out[i] = busyStepState{title: s, status: "pending"}
	}
	return out
}

func (m Model) renderBusyConsole(cw int) string {
	ctx := m.layoutContext()
	bc := m.busyConsoleMetrics(ctx)
	steps := m.busyStepList()
	total := max(len(steps), 1)
	doneCount := 0
	runningTitle := ""
	for _, st := range steps {
		switch st.status {
		case "done", "warn":
			doneCount++
		case "running":
			if runningTitle == "" {
				runningTitle = st.title
			}
		}
	}
	pct := 0
	if len(steps) > 0 {
		pct = doneCount * 100 / total
	}

	elapsed := 0
	if !m.busyStartedAt.IsZero() {
		elapsed = int(time.Since(m.busyStartedAt).Seconds())
	}

	topInnerW := max(cw-cardHorizChrome, 20)
	titleLeft := fmt.Sprintf("%s %s", m.spinner.View(), m.theme.cardTitle.Render(m.busyLabel))
	elapsedRight := m.theme.muted.Render(fmt.Sprintf("已用时 %ds", elapsed))
	if !bc.isWide {
		elapsedRight = m.theme.muted.Render(fmt.Sprintf("%ds", elapsed))
	}
	topGap := max(topInnerW-lipgloss.Width(titleLeft)-lipgloss.Width(elapsedRight), 1)
	headerRow := truncateVisual(titleLeft+strings.Repeat(" ", topGap)+elapsedRight, topInnerW)

	progressSuffix := fmt.Sprintf("  %d/%d · %d%%", doneCount, len(steps), pct)
	if !bc.isWide {
		progressSuffix = fmt.Sprintf(" %d/%d · %d%% · 请勿关闭终端", doneCount, len(steps), pct)
	}
	barW := max(topInnerW-lipgloss.Width(progressSuffix)-1, 10)
	if !bc.isWide {
		barW = max(topInnerW-lipgloss.Width(progressSuffix), 8)
	}
	filled := 0
	if len(steps) > 0 {
		filled = barW * doneCount / total
	}
	if filled > barW {
		filled = barW
	}
	barStr := m.theme.accent.Render(strings.Repeat("█", filled)) +
		m.theme.muted.Render(strings.Repeat("░", barW-filled)) +
		m.theme.cardTitle.Render(progressSuffix)

	var topLines []string
	if bc.isWide {
		warnRow := m.theme.warnText.Render("⚠ 部署进行中，请勿关闭终端")
		if runningTitle != "" {
			warnRow += m.theme.muted.Render(" · 当前阶段：" + runningTitle)
		}
		topLines = []string{headerRow, barStr, truncateVisual(warnRow, topInnerW)}
	} else {
		topLines = []string{headerRow, truncateVisual(barStr, topInnerW)}
	}
	topCard := m.theme.renderCardSized("", strings.Join(topLines, "\n"), cw, bc.topCardH, true)

	// 左栏（宽屏 42%）/ 上卡（窄屏）：部署阶段进度。
	stepsInnerW := viewportContentWidth(bc.leftW)
	var stepLines []string
	for i, st := range steps {
		var icon string
		var badge string
		var titleStyle lipgloss.Style
		switch st.status {
		case "done":
			icon = m.theme.okText.Render("✓")
			titleStyle = m.theme.rowIdle
			badge = m.theme.okText.Render(formatStepDuration(st.elapsed, "完成"))
		case "running":
			icon = m.spinner.View()
			titleStyle = m.theme.accent
			dur := time.Duration(0)
			if !st.startedAt.IsZero() {
				dur = time.Since(st.startedAt)
			}
			badge = m.theme.accent.Render(formatStepDuration(dur, "进行中"))
		case "warn":
			icon = m.theme.warnText.Render("⚠")
			titleStyle = m.theme.warnText
			badge = m.theme.warnText.Render("警告")
		case "error":
			icon = m.theme.errText.Render("✗")
			titleStyle = m.theme.errText
			badge = m.theme.errText.Render("失败")
		default:
			icon = m.theme.muted.Render("○")
			titleStyle = m.theme.muted
			badge = m.theme.muted.Render("等待")
		}
		prefix := fmt.Sprintf("%s %d. ", icon, i+1)
		badgeW := lipgloss.Width(badge)
		prefixW := lipgloss.Width(prefix)
		titleMaxW := max(stepsInnerW-prefixW-badgeW-2, 8)
		titleTxt := titleStyle.Render(truncateVisual(st.title, titleMaxW))
		rowLeft := prefix + titleTxt
		rowGap := max(stepsInnerW-lipgloss.Width(rowLeft)-badgeW, 1)
		stepLines = append(stepLines, truncateVisual(rowLeft+strings.Repeat(" ", rowGap)+badge, stepsInnerW))

		if bc.stepsShowSub {
			subText := strings.TrimSpace(st.detail)
			if subText == "" {
				if st.status == "running" {
					subText = "正在执行…"
				} else {
					subText = "等待前置步骤完成"
				}
			}
			stepLines = append(stepLines, m.theme.muted.Render("   "+truncateVisual(subText, max(stepsInnerW-3, 8))))
		}
	}
	stepsBody := clampLinesCount(strings.Join(stepLines, "\n"), bc.stepsInnerH)

	// 右栏（宽屏 58%）/ 下卡（窄屏）：实时滚动日志。
	logsTitle := "实时部署日志"
	if len(m.busyLogs) > 0 {
		logsTitle = fmt.Sprintf("实时部署日志（%d 条）", len(m.busyLogs))
	}
	var logsBody string
	if len(m.busyLogs) == 0 {
		logsBody = centerBlock(m.theme.muted.Render("等待真实部署事件输出…"), viewportContentWidth(bc.rightW), bc.logsInnerH)
	} else {
		logsBody = clampLinesCount(m.busyLogVP.View(), bc.logsInnerH)
	}
	if pad := bc.logsInnerH - lipgloss.Height(logsBody); pad > 0 {
		logsBody += strings.Repeat("\n", pad)
	}

	stepsPane := paneSpec{title: "部署阶段进度", body: stepsBody, active: false}
	logsPane := paneSpec{title: logsTitle, body: logsBody, active: true}
	var splitBlock string
	if bc.isWide {
		splitBlock = renderSplitPanes(m.theme, cw, bc.mainH, deployStepsRatio, stepsPane, logsPane)
	} else {
		splitBlock = renderSplitPanes(m.theme, cw, 0, deployStepsRatio, stepsPane, logsPane)
	}
	return topCard + "\n" + splitBlock
}

func formatStepDuration(d time.Duration, fallback string) string {
	if d <= 0 {
		return fallback
	}
	if d < 100*time.Millisecond {
		return "<0.1s"
	}
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func (m Model) renderInitSuccessCard(w int) string {
	return m.renderDashboardInitSuccess(w)
}

func (m *Model) syncViewports() {
	ctx := m.layoutContext()

	// 订阅页：宽屏右栏 56%，窄屏上下堆叠并复用顶部卡片精确高度测量。
	subVPW := viewportContentWidth(ctx.contentW)
	subVPH := viewportBoxHeight(ctx.bodyH, subFormatBarRows)
	if ctx.isWide {
		_, rightW := splitWidths(ctx.contentW, subLeftRatio, 0, 0)
		subVPW = viewportContentWidth(rightW)
	} else {
		topH := m.measureSubTopCardHeight(ctx.contentW)
		remH := max(ctx.bodyH-topH, cardChromeLines+subFormatBarRows)
		subVPH = viewportBoxHeight(remH, subFormatBarRows)
	}
	m.subViewport.SetWidth(subVPW)
	m.subViewport.SetHeight(subVPH)
	if m.subPreview != "" {
		m.applySubViewportContent()
	}

	// 内核页面：由统一侧边栏/横排工作区原语计算精确右侧/下方宽高。
	coreMetrics := sidebarWorkspaceMetrics(ctx, coreSubLabels[:], "更多操作 a")
	m.logViewport.SetWidth(viewportContentWidth(coreMetrics.mainW))
	m.logViewport.SetHeight(viewportBoxHeight(coreMetrics.mainH, m.coreLogsBarRows(coreMetrics.mainW)))
	if m.logContent != "" {
		m.applyLogViewportContent()
	}

	// 配置与维护页 JSON 覆写预览（窄屏复用精确卡片高度测量）。
	ovW := viewportContentWidth(coreMetrics.mainW)
	ovH := viewportBoxHeight(max(coreMetrics.mainH-m.measureCoreStateCardHeight(coreMetrics.mainW), cardChromeLines+1), 0)
	if coreMetrics.mainW >= wideBreakpoint {
		_, rightW := splitWidths(coreMetrics.mainW, coreStateRatio, 0, 0)
		ovW = viewportContentWidth(rightW)
		ovH = viewportBoxHeight(coreMetrics.mainH, 0)
	}
	m.coreOverride.SetWidth(ovW)
	m.coreOverride.SetHeight(ovH)

	if m.form != nil {
		m.form.setWidth(m.width)
		m.form.setAvailHeight(m.availBodyHeight())
		m.form.syncStandardScroll(m.theme, m.zones, formWidthForWindow(m.width), m.availBodyHeight())
	}

	// 部署控制台实时日志视口尺寸与 renderBusyConsole 共享同一布局度量。
	bc := m.busyConsoleMetrics(ctx)
	newLogW := viewportContentWidth(bc.rightW)
	m.busyLogVP.SetWidth(newLogW)
	m.busyLogVP.SetHeight(bc.logsInnerH)
	if len(m.busyLogs) > 0 {
		m.busyLogVP.SetContent(wrapTextVisual(strings.Join(m.busyLogs, "\n"), max(newLogW, 24)))
	}
}

const (
	noticeOKDuration    = 3500 * time.Millisecond
	noticeAlertDuration = 8 * time.Second
)

func (m Model) renderActiveTabBody(cw int) string {
	switch m.activeTab {
	case viewDashboard:
		return m.renderDashboard(cw)
	case viewProtocols:
		return m.renderProtocols(cw)
	case viewCerts:
		return m.renderCerts(cw)
	case viewRouting:
		return m.renderRouting(cw)
	case viewSubscription:
		return m.renderSubscription(cw)
	case viewCore:
		return m.renderCore(cw)
	default:
		return ""
	}
}

func (m Model) hasEmbeddedViewportFocus() bool {
	return m.activeTab == viewSubscription ||
		(m.activeTab == viewCore && (m.coreSub == coreSubLogs || m.coreSub == coreSubState))
}

func (m Model) currentPageScrollBounds() (maxOff int, scrollable bool) {
	if m.showHelp || m.form != nil || m.initSuccess != nil || (m.isWriteBusy() && len(m.busySteps) > 0) {
		return 0, false
	}
	ctx := m.layoutContext()
	body := m.renderActiveTabBody(ctx.contentW)
	res := sliceScrollWindow(body, m.pageScroll[m.activeTab], ctx.bodyH, scrollWindowOptions{
		singleBottomBar: true,
		maxWidth:        ctx.contentW,
		mutedStyle:      m.theme.muted,
	})
	return res.maxOffset, res.scrollable
}

func (m *Model) scrollPageBy(delta int) bool {
	maxOff, scrollable := m.currentPageScrollBounds()
	if !scrollable {
		m.pageScroll[m.activeTab] = 0
		return false
	}
	cur := min(max(m.pageScroll[m.activeTab], 0), maxOff)
	m.pageScroll[m.activeTab] = min(max(cur+delta, 0), maxOff)
	return true
}

func (m *Model) clampPageScroll() {
	maxOff, scrollable := m.currentPageScrollBounds()
	if !scrollable {
		m.pageScroll[m.activeTab] = 0
		return
	}
	m.pageScroll[m.activeTab] = min(max(m.pageScroll[m.activeTab], 0), maxOff)
}

func (m *Model) effectiveCoreLogsLines() int {
	if m.coreLogsLines <= 0 {
		return defaultCoreLogsLines
	}
	return m.coreLogsLines
}

func (m *Model) loadCoreLogsCmd() tea.Cmd {
	lines := m.effectiveCoreLogsLines()
	tick := m.beginRead(fmt.Sprintf("正在读取最近 %d 行服务日志...", lines))
	svc := m.svc
	work := func() tea.Msg {
		content, err := svc.CoreLogs(context.Background(), lines)
		return logsLoadedMsg{content: content, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) switchActiveTab(target viewTab) {
	// 切换顶层 Tab 时清理上一页无关的瞬时成功提示，保留未读警告/错误告警与持久提示。
	if m.activeTab != target && m.notice.kind == noticeOK && !m.notice.persistent {
		m.clearNotice()
	}
	m.activeTab = target
	m.syncViewports()
	if m.activeTab == viewSubscription {
		m.refreshSubPreview()
	}
	if m.activeTab == viewCore {
		m.refreshOverridePreview()
	}
	m.clampPageScroll()
}

func (m *Model) clearNotice() {
	m.noticeSeq++
	m.notice = notice{}
	m.syncViewports()
}

func (m *Model) setNotice(kind noticeKind, text string) {
	m.noticeSeq++
	m.notice = notice{kind: kind, text: text}
	m.syncViewports()
}

func (m *Model) setPersistentNotice(kind noticeKind, text string) {
	m.noticeSeq++
	m.notice = notice{kind: kind, text: text, persistent: true}
	m.syncViewports()
}

func (m *Model) clearNoticeLater() tea.Cmd {
	if m.notice.persistent {
		return nil
	}
	seq := m.noticeSeq
	d := noticeAlertDuration
	if m.notice.kind == noticeOK {
		d = noticeOKDuration
	}
	return tea.Tick(d, func(time.Time) tea.Msg {
		return clearNoticeMsg{seq: seq}
	})
}

// joinActionWarnings 合并操作摘要与告警列表；存在告警时升级为持久 noticeWarn。
func joinActionWarnings(summary string, warnings []string) (text string, kind noticeKind, persistent bool) {
	seen := make(map[string]struct{}, len(warnings))
	cleaned := make([]string, 0, len(warnings))
	for _, w := range warnings {
		trimmed := strings.TrimSpace(w)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return summary, noticeOK, false
	}
	return fmt.Sprintf("%s（含 %d 条告警：%s）", summary, len(cleaned), strings.Join(cleaned, "；")), noticeWarn, true
}

// runApplyAction 执行返回 (*service.ApplyResult, error) 的写操作并自动透传 ApplyResult.Warnings。
func (m *Model) runApplyAction(label, summary string, refresh bool, fn func(context.Context) (*service.ApplyResult, error)) tea.Cmd {
	return m.runActionWarnings(label, summary, refresh, func(ctx context.Context) ([]string, error) {
		res, err := fn(ctx)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, nil
		}
		return res.Warnings, nil
	})
}

// runActionWarnings 执行返回 ([]string, error) 的写操作并自动透传告警切片。
func (m *Model) runActionWarnings(label, summary string, refresh bool, fn func(context.Context) ([]string, error)) tea.Cmd {
	tick := m.beginWrite(label, nil)
	work := func() tea.Msg {
		warnings, err := fn(context.Background())
		if err != nil {
			return actionDoneMsg{
				summary: summary,
				kind:    noticeErr,
				refresh: refresh,
				err:     err,
			}
		}
		text, kind, persistent := joinActionWarnings(summary, warnings)
		return actionDoneMsg{
			summary:    text,
			kind:       kind,
			refresh:    refresh,
			persistent: persistent,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) runAction(label, summary string, refresh bool, fn func(context.Context) error) tea.Cmd {
	tick := m.beginWrite(label, nil)
	work := func() tea.Msg {
		err := fn(context.Background())
		return actionDoneMsg{
			summary: summary,
			kind:    noticeOK,
			refresh: refresh,
			err:     err,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) runLongAction(label, summary string, steps []string, refresh bool, fn func(context.Context) error) tea.Cmd {
	tick := m.beginWrite(label, steps)
	work := func() tea.Msg {
		err := fn(context.Background())
		return actionDoneMsg{
			summary: summary,
			kind:    noticeOK,
			refresh: refresh,
			err:     err,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) runActionMsg(label string, refresh bool, fn func(context.Context) (string, noticeKind, error)) tea.Cmd {
	tick := m.beginWrite(label, nil)
	work := func() tea.Msg {
		summary, kind, err := fn(context.Background())
		return actionDoneMsg{
			summary: summary,
			kind:    kind,
			refresh: refresh,
			err:     err,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) loadSnapshotCmd() tea.Cmd {
	svc := m.svc
	statePath := m.statePath
	return func() tea.Msg {
		ctx := context.Background()
		msg := snapshotMsg{
			presets: svc.RoutePresetList(),
		}

		status, err := svc.Status(ctx)
		if err != nil {
			if app.IsPermissionError(err) {
				msg.uninitialized = false
				msg.err = err
				return msg
			}
			var appErr *app.AppError
			if errors.As(err, &appErr) && appErr.ExitCode == app.ExitNotFound {
				msg.uninitialized = true
				return msg
			}
			msg.err = err
			return msg
		}
		msg.status = status

		// 只读加载 state.json 供表单默认值与 internal/render 订阅预览使用。
		if st, loadErr := state.NewStore(statePath).Load(); loadErr == nil {
			msg.rawState = st
		} else if app.IsPermissionError(loadErr) {
			msg.uninitialized = false
			msg.err = loadErr
			return msg
		}

		if protos, pErr := svc.ProtoList(ctx); pErr == nil {
			msg.protocols = protos
		} else {
			msg.protocols = status.Protocols
		}
		if certs, cErr := svc.CertList(ctx); cErr == nil {
			msg.certs = certs
		} else {
			msg.certs = status.Certificates
		}
		if provs, prErr := svc.CertProviderList(ctx); prErr == nil {
			msg.providers = provs
		}
		if rs, rsErr := svc.RouteRulesetList(ctx); rsErr == nil {
			msg.rulesets = rs
		}
		if sr, srErr := svc.RouteServerRuleList(ctx); srErr == nil {
			msg.serverRules = sr
		}
		if cr, crErr := svc.RouteCustomRuleList(ctx); crErr == nil {
			msg.customRules = cr
		}
		if obs, obErr := svc.RouteOutboundList(ctx); obErr == nil {
			msg.outbounds = obs
		}
		if dash, dErr := svc.CoreDashboardInfo(ctx); dErr == nil {
			msg.dashboard = dash
		}
		return msg
	}
}

func (m *Model) clampCursors() {
	m.protoCursor = safeIndex(m.protoCursor, len(m.protocols))
	m.certCursor = safeIndex(m.certCursor, len(m.certs))
	m.routeCursor = safeIndex(m.routeCursor, m.routeListLen())
}
