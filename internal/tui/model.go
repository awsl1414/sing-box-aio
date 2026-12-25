package tui

import (
	"context"
	"errors"
	"fmt"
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

type coreSubTab int

const (
	coreSubService coreSubTab = iota
	coreSubLogs
	coreSubAPI
	coreSubState
	coreSubCount
)

// Model 是 sing-box-aio Bubble Tea v2 顶层交互模型。
type Model struct {
	opts      Options
	statePath string
	buildInfo app.BuildInfo
	svc       *service.Service
	theme     theme

	width  int
	height int

	activeTab viewTab
	showHelp  bool
	busy      bool
	busyLabel string
	spinner   spinner.Model
	notice    notice
	noticeSeq int
	form      *activeForm

	// 只读业务状态快照（所有写操作均通过 svc 异步执行）。
	uninitialized bool
	loaded        bool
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
	protoCursor int
	certCursor  int

	routeSub    routeSubTab
	routeCursor int

	subFmt          subFormat
	subViewport     viewport.Model
	subPreview      string
	subErr          string
	gitlabLinks     []service.GitLabDirectLink
	gitlabPaths     []string
	gitlabWithToken bool
	gitlabShowQR    bool

	coreSub      coreSubTab
	logViewport  viewport.Model
	logContent   string
	coreOverride viewport.Model
}

// NewModel 初始化 Bubble Tea v2 顶层模型。
func NewModel(opts Options) Model {
	if opts.StatePath == "" {
		opts.StatePath = state.DefaultStatePath
	}
	if opts.Service == nil {
		opts.Service = service.NewWiredService(opts.StatePath)
	}

	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	th := newTheme()
	sp.Style = th.accent

	subVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(14))
	logVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(14))
	ovVP := viewport.New(viewport.WithWidth(80), viewport.WithHeight(12))

	return Model{
		opts:         opts,
		statePath:    opts.StatePath,
		buildInfo:    opts.BuildInfo,
		svc:          opts.Service,
		theme:        th,
		width:        120,
		height:       36,
		activeTab:    viewDashboard,
		spinner:      sp,
		subViewport:  subVP,
		logViewport:  logVP,
		coreOverride: ovVP,
	}
}

// Init 启动加载动画并异步拉取初始状态快照。
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.loadSnapshotCmd())
}

// Update 处理窗口尺寸、异步消息、表单交互与键盘导航。
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(msg.Width, 40)
		m.height = max(msg.Height, 16)
		m.syncViewports()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case clearNoticeMsg:
		if msg.seq == m.noticeSeq {
			m.notice = notice{}
		}
		return m, nil

	case snapshotMsg:
		m.busy = false
		m.busyLabel = ""
		m.loaded = true
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("加载状态失败: %v", msg.err))
			return m, m.clearNoticeLater()
		}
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
		m.refreshSubPreview()
		m.refreshOverridePreview()
		return m, nil

	case actionDoneMsg:
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("%s 失败: %v", msg.summary, msg.err))
			return m, m.clearNoticeLater()
		}
		kind := msg.kind
		if kind == noticeNone {
			kind = noticeOK
		}
		m.setNotice(kind, msg.summary)
		cmds := []tea.Cmd{m.clearNoticeLater()}
		if msg.refresh {
			m.busy = true
			m.busyLabel = "正在刷新状态..."
			cmds = append(cmds, m.loadSnapshotCmd())
		}
		return m, tea.Batch(cmds...)

	case logsLoadedMsg:
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.logContent = fmt.Sprintf("读取日志失败: %v\n\n%s", msg.err, msg.content)
			m.setNotice(noticeErr, fmt.Sprintf("读取日志失败: %v", msg.err))
		} else {
			if strings.TrimSpace(msg.content) == "" {
				m.logContent = "（暂无日志输出）"
			} else {
				m.logContent = msg.content
			}
			m.setNotice(noticeOK, "已刷新 sing-box 日志")
		}
		m.logViewport.SetContent(m.logContent)
		m.logViewport.GotoBottom()
		return m, m.clearNoticeLater()

	case stateExportedMsg:
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("导出状态失败: %v", msg.err))
		} else {
			mode := "完整"
			if msg.redact {
				mode = "脱敏"
			}
			m.setNotice(noticeOK, fmt.Sprintf("已导出%s状态至 %s", mode, msg.path))
		}
		return m, m.clearNoticeLater()

	case gitlabPushedMsg:
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("GitLab 推送失败: %v", msg.err))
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
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("生成 GitLab 直链失败: %v", msg.err))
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
		m.busy = false
		m.busyLabel = ""
		if msg.err != nil {
			m.setNotice(noticeErr, fmt.Sprintf("网络体检失败: %v", msg.err))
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
	}

	// 弹窗表单打开时优先消费全部按键与消息。
	if m.form != nil {
		cmd := m.updateForm(msg)
		return m, cmd
	}

	if kp, ok := msg.(tea.KeyPressMsg); ok {
		return m.handleKeyPress(kp)
	}

	return m, nil
}

func (m Model) handleKeyPress(kp tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := kp.String()

	// 全局紧急退出。
	if key == "ctrl+c" {
		return m, tea.Quit
	}

	if m.showHelp {
		if key == "?" || key == "esc" || key == "q" {
			m.showHelp = false
		}
		return m, nil
	}

	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.showHelp = !m.showHelp
		return m, nil
	case "esc":
		m.setNotice(noticeNone, "")
		return m, nil
	case "1":
		m.activeTab = viewDashboard
		return m, nil
	case "2":
		m.activeTab = viewProtocols
		return m, nil
	case "3":
		m.activeTab = viewCerts
		return m, nil
	case "4":
		m.activeTab = viewRouting
		return m, nil
	case "5":
		m.activeTab = viewSubscription
		m.refreshSubPreview()
		return m, nil
	case "6":
		m.activeTab = viewCore
		m.refreshOverridePreview()
		return m, nil
	case "tab", "]":
		m.activeTab = (m.activeTab + 1) % viewCount
		if m.activeTab == viewSubscription {
			m.refreshSubPreview()
		}
		if m.activeTab == viewCore {
			m.refreshOverridePreview()
		}
		return m, nil
	case "shift+tab", "[":
		m.activeTab = (m.activeTab - 1 + viewCount) % viewCount
		if m.activeTab == viewSubscription {
			m.refreshSubPreview()
		}
		if m.activeTab == viewCore {
			m.refreshOverridePreview()
		}
		return m, nil
	case "r":
		if m.busy {
			return m, nil
		}
		m.busy = true
		m.busyLabel = "正在刷新状态..."
		return m, m.loadSnapshotCmd()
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

// View 渲染 Bubble Tea v2 的 tea.View（启用 AltScreen 与窗口标题）。
func (m Model) View() tea.View {
	content := m.renderLayout()
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "sing-box-aio"
	return v
}

func (m Model) renderLayout() string {
	w := max(m.width, 40)
	header := m.renderHeader(w)
	tabs := m.renderTabBar(w)
	footer := m.renderFooter(w)

	var banner string
	if m.notice.kind != noticeNone && strings.TrimSpace(m.notice.text) != "" {
		banner = m.renderNoticeBanner(w)
	}

	var body string
	switch {
	case m.form != nil:
		body = m.renderFormOverlay(w)
	case m.showHelp:
		body = m.renderHelpOverlay(w)
	default:
		switch m.activeTab {
		case viewDashboard:
			body = m.renderDashboard(w)
		case viewProtocols:
			body = m.renderProtocols(w)
		case viewCerts:
			body = m.renderCerts(w)
		case viewRouting:
			body = m.renderRouting(w)
		case viewSubscription:
			body = m.renderSubscription(w)
		case viewCore:
			body = m.renderCore(w)
		}
	}

	parts := []string{header, tabs}
	if banner != "" {
		parts = append(parts, banner)
	}
	parts = append(parts, body)

	// 将底栏稳定锚定在终端底部。
	upper := strings.Join(parts, "\n")
	upperLines := lipgloss.Height(upper)
	footerLines := lipgloss.Height(footer)
	gap := m.height - upperLines - footerLines
	if gap > 0 {
		upper += strings.Repeat("\n", gap)
	}
	return upper + "\n" + footer
}

func (m Model) renderHeader(w int) string {
	ver := orDash(m.buildInfo.Version)
	brand := m.theme.title.Render("sing-box-aio") + " " + m.theme.muted.Render("v"+ver)

	stateTag := m.theme.statusBadge("stop", "INIT?")
	if m.loaded && !m.uninitialized && m.status != nil {
		if m.status.SingBoxService.Active {
			stateTag = m.theme.statusBadge("run", "RUNNING")
		} else {
			stateTag = m.theme.statusBadge("stop", "STOPPED")
		}
	}

	busyText := ""
	if m.busy {
		busyText = " " + m.spinner.View() + " " + m.theme.accent.Render(m.busyLabel)
	}

	left := brand + "  " + stateTag + busyText
	right := m.theme.muted.Render(truncateVisual(m.statePath, max(w/3, 18)))
	space := max(w-lipgloss.Width(left)-lipgloss.Width(right)-2, 1)
	line := left + strings.Repeat(" ", space) + right
	return m.theme.header.Width(w).Render(line)
}

func (m Model) renderTabBar(w int) string {
	labels := tabLabels
	if w < 86 {
		labels = tabShortLabels
	}
	items := make([]string, 0, viewCount)
	for i := range viewCount {
		label := fmt.Sprintf("%d %s", i+1, labels[i])
		if i == m.activeTab {
			items = append(items, m.theme.tabActive.Render(label))
		} else {
			items = append(items, m.theme.tabIdle.Render(label))
		}
	}
	return strings.Join(items, " ")
}

func (m Model) renderNoticeBanner(w int) string {
	style := m.theme.bannerOK
	prefix := "✓ "
	switch m.notice.kind {
	case noticeWarn:
		style = m.theme.bannerWarn
		prefix = "⚠ "
	case noticeErr:
		style = m.theme.bannerErr
		prefix = "✗ "
	}
	msg := truncateVisual(prefix+m.notice.text, max(w-6, 20))
	return style.Width(max(w-2, 20)).Render(msg)
}

func (m Model) renderFooter(w int) string {
	ctxHints := m.contextHints()
	global := m.theme.hint("1-6/tab", "切换") + " " +
		m.theme.hint("r", "刷新") + " " +
		m.theme.hint("?", "帮助") + " " +
		m.theme.hint("q", "退出")
	var text string
	if ctxHints != "" {
		text = ctxHints + "  │  " + global
	} else {
		text = global
	}
	return m.theme.footer.Width(w).Render(clampLinesWidth(text, max(w-2, 20)))
}

func (m Model) contextHints() string {
	if m.form != nil {
		return m.theme.hint("enter", "提交") + " " + m.theme.hint("tab", "下一项") + " " + m.theme.hint("esc", "取消")
	}
	switch m.activeTab {
	case viewDashboard:
		if m.uninitialized {
			return m.theme.hint("i", "初始化") + " " + m.theme.hint("d/D", "体检/带Peer体检")
		}
		return m.theme.hint("enter/i", "重初始化") + " " + m.theme.hint("s", "重载") + " " + m.theme.hint("d/D", "体检/带Peer体检")
	case viewProtocols:
		return m.theme.hint("j/k", "选择") + " " + m.theme.hint("space/enter", "启停") + " " + m.theme.hint("e", "编辑") + " " + m.theme.hint("R", "随机端口") + " " + m.theme.hint("u", "重置凭据") + " " + m.theme.hint("h/H", "跳跃端口+/-")
	case viewCerts:
		return m.theme.hint("j/k", "选择") + " " + m.theme.hint("g", "自签") + " " + m.theme.hint("p/P", "Prov+/-") + " " + m.theme.hint("i/I", "导入") + " " + m.theme.hint("s", "Sync") + " " + m.theme.hint("R", "Reload") + " " + m.theme.hint("b", "绑定") + " " + m.theme.hint("d", "删除")
	case viewRouting:
		return m.theme.hint("h/l", "子页") + " " + m.theme.hint("j/k", "选择") + " " + m.theme.hint("p", "预设") + " " + m.theme.hint("v/V", "IPv6/双栈") + " " + m.theme.hint("a", "去广告") + " " + m.theme.hint("f", "兜底") + " " + m.theme.hint("N", "NAT64") + " " + m.theme.hint("s", "同步")
	case viewSubscription:
		return m.theme.hint("f", "格式") + " " + m.theme.hint("j/k", "滚动") + " " + m.theme.hint("e", "启停") + " " + m.theme.hint("t", "轮换Token") + " " + m.theme.hint("p", "端口") + " " + m.theme.hint("g/G", "GitLab") + " " + m.theme.hint("v/Q", "直链Token/QR") + " " + m.theme.hint("m/M", "TG")
	case viewCore:
		return m.theme.hint("h/l", "子页") + " " + m.theme.hint("s/x/R", "启/停/重") + " " + m.theme.hint("c", "check") + " " + m.theme.hint("L", "日志") + " " + m.theme.hint("u", "升级") + " " + m.theme.hint("D", "卸载")
	default:
		return ""
	}
}

func (m Model) renderFormOverlay(w int) string {
	header := m.theme.cardTitle.Render("◆ " + m.form.title)
	sub := ""
	if m.form.hint != "" {
		sub = "\n" + m.theme.muted.Render(m.form.hint)
	}
	content := header + sub + "\n\n" + m.form.form.View()
	box := m.theme.modal.Width(min(max(w-6, 52), 96)).Render(content)
	return lipgloss.Place(w, max(m.height-8, 12), lipgloss.Center, lipgloss.Center, box)
}

func (m Model) renderHelpOverlay(w int) string {
	lines := []string{
		m.theme.cardTitle.Render("快捷键与操作说明"),
		"",
		m.theme.kv("全局导航", "1-6 直达视图 · tab/shift+tab 或 ]/[ 前后切换 · r 刷新 · ? 帮助 · q/ctrl+c 退出"),
		m.theme.kv("仪表盘 (1)", "i 一键初始化向导 · s 重载 sing-box 配置 · d 只读网络体检 · D 指定 Peer 体检"),
		m.theme.kv("协议端口 (2)", "j/k 选择 · space/enter 启停 · e 编辑参数/IP栈/Brutal/CDN多优选 · R 随机空闲端口 · u 重置 UUID/密钥 · h/H 跳跃端口+/-"),
		m.theme.kv("证书中心 (3)", "j/k 选择 · g 重新生成 P-256 自签 · p 添加 Provider · P 删除 Provider · i 本地导入 · I 远端导入 · s Sync 全部 · R Reload · t 定时周期 · b 绑定 · d 删除"),
		m.theme.kv("分流隧道 (4)", "h/l 切换子页 · p 预设 · v/V 切换 client_ipv6 / 配置 output_ip_mode · a 去广告开关 · f 兜底策略 · N NAT64/DNS64 · m 源/镜像 · s 同步规则集 · t 规则集调度 · n 新增(7类出口含detour) · d 删除 · K/J 排序 · w WARP · c Cloudflared(含多优选) · o IP 策略"),
		m.theme.kv("订阅通知 (5)", "f/space 切换格式 (Sing-box/Mihomo/URI/Base64/QR) · j/k 滚动 · e 启停 sub-server · t 轮换 Token · p 改端口 · T 改 TLS · g/G GitLab 配置/推送 · v 切换直链 Token · Q 切换直链 QR · m/M TG 配置/推送"),
		m.theme.kv("内核维护 (6)", "h/l 子页 · s 启动 · x 停止 · R 重启 · o 重载 · c check · L 刷新日志 · u 安装/升级 · A API 配置 · E 导出状态 · I 导入状态 · O 编辑覆写 · D 安全卸载"),
		"",
		m.theme.muted.Render("按 Esc、? 或 q 关闭帮助面板。所有写操作均通过 internal/service.Service 原子执行。"),
	}
	box := m.theme.modal.Width(min(max(w-6, 52), 104)).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(w, max(m.height-8, 12), lipgloss.Center, lipgloss.Center, box)
}

func (m *Model) syncViewports() {
	vpW := max(m.width-6, 32)
	vpH := max(m.height-14, 6)
	m.subViewport.SetWidth(vpW)
	m.subViewport.SetHeight(vpH)
	m.logViewport.SetWidth(vpW)
	m.logViewport.SetHeight(vpH)
	m.coreOverride.SetWidth(vpW)
	m.coreOverride.SetHeight(max(m.height-15, 6))
}

func (m *Model) setNotice(kind noticeKind, text string) {
	m.noticeSeq++
	m.notice = notice{kind: kind, text: text}
}

func (m *Model) clearNoticeLater() tea.Cmd {
	seq := m.noticeSeq
	return tea.Tick(8*time.Second, func(time.Time) tea.Msg {
		return clearNoticeMsg{seq: seq}
	})
}

func (m *Model) runAction(label, summary string, refresh bool, fn func(context.Context) error) tea.Cmd {
	m.busy = true
	m.busyLabel = label
	return func() tea.Msg {
		err := fn(context.Background())
		return actionDoneMsg{
			summary: summary,
			kind:    noticeOK,
			refresh: refresh,
			err:     err,
		}
	}
}

func (m *Model) runActionMsg(label string, refresh bool, fn func(context.Context) (string, noticeKind, error)) tea.Cmd {
	m.busy = true
	m.busyLabel = label
	return func() tea.Msg {
		summary, kind, err := fn(context.Background())
		return actionDoneMsg{
			summary: summary,
			kind:    kind,
			refresh: refresh,
			err:     err,
		}
	}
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
