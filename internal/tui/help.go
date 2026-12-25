package tui

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	helpWelcome       = "welcome"
	helpDashboard     = "dashboard"
	helpProtocols     = "protocols"
	helpCerts         = "certs"
	helpRouting       = "routing"
	helpSubscription  = "subscription"
	helpCore          = "core"
	helpFormDefault   = "form"
	helpActionMenu    = "action_menu"
	helpConfirmDialog = "confirm_dialog"
)

type helpItem struct {
	Key  string
	Desc string
}

type helpSpec struct {
	ID       string
	TabLabel string
	Title    string
	Summary  string
	Items    []helpItem
	Tips     []string
}

var helpPageOrder = []string{
	helpDashboard,
	helpProtocols,
	helpCerts,
	helpRouting,
	helpSubscription,
	helpCore,
}

var helpRegistry = defaultHelpSpecs()

func defaultHelpSpecs() map[string]helpSpec {
	specs := []helpSpec{
		{
			ID:       helpWelcome,
			TabLabel: "引导",
			Title:    "首次部署引导",
			Summary:  "当前服务器尚未完成初始化。选择推荐方式后会自动安装程序、生成内置安全证书、启用主力协议并启动订阅服务。",
			Items: []helpItem{
				{Key: "Enter / i", Desc: "开始初始化向导（支持一键或自定义参数）"},
				{Key: "d", Desc: "先做一次只读网络体检（不会改动任何配置）"},
				{Key: "F1 / ?", Desc: "随时查看或关闭当前页面帮助"},
				{Key: "q", Desc: "退出界面"},
			},
			Tips: []string{"初始化完成后会自动解锁全部 6 个管理页面，并给出订阅链接与二维码。"},
		},
		{
			ID:       helpDashboard,
			TabLabel: "概览",
			Title:    "仪表盘概览",
			Summary:  "集中查看服务器环境、网络状况、运行状态、已启用协议、订阅服务与证书健康度。",
			Items: []helpItem{
				{Key: "Enter / a", Desc: "查看订阅二维码或打开快捷操作"},
				{Key: "r", Desc: "立即刷新当前运行状态"},
				{Key: "d", Desc: "执行只读网络体检"},
				{Key: "s", Desc: "平滑重载代理服务配置"},
				{Key: "i", Desc: "重新运行初始化向导"},
			},
			Tips: []string{"所有配置修改都会先自动检查合法性，出错时自动回滚，不会弄坏当前服务。"},
		},
		{
			ID:       helpProtocols,
			TabLabel: "协议",
			Title:    "协议与端口",
			Summary:  "按需开启或关闭代理协议、调整监听端口、重置连接凭据或管理跳跃端口。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "选择协议条目"},
				{Key: "Enter / Space", Desc: "开启或关闭当前选中的协议"},
				{Key: "e", Desc: "编辑当前协议端口与连接参数"},
				{Key: "R", Desc: "为当前协议随机分配空闲端口"},
				{Key: "u", Desc: "重置当前协议密码或密钥"},
			},
			Tips: []string{"端口变更会自动检测本机占用，避免与其他服务冲突。"},
		},
		{
			ID:       helpCerts,
			TabLabel: "证书",
			Title:    "证书中心",
			Summary:  "统一管理内置安全证书、自动申请证书与本地/远端导入证书，并查看到期预警与绑定关系。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "选择证书条目"},
				{Key: "g", Desc: "重新生成内置安全证书（免域名可用）"},
				{Key: "i / I", Desc: "从本地文件或远端地址导入证书"},
				{Key: "s / R", Desc: "同步托管证书或检查并重载生效"},
				{Key: "b / d", Desc: "绑定到协议，或删除不再使用的证书"},
			},
			Tips: []string{"内置安全证书已兼容现代客户端校验，开箱即可使用。"},
		},
		{
			ID:       helpRouting,
			TabLabel: "分流",
			Title:    "分流与隧道",
			Summary:  "切换客户端分流预设、管理规则集缓存、自定义分流规则、外部出口与网络隧道。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换顶部子页（预设/规则集/规则/出口/隧道）"},
				{Key: "↑/↓ (k/j)", Desc: "在当前子页列表中移动光标"},
				{Key: "p / a / f", Desc: "切换分流预设、去广告或兜底策略"},
				{Key: "s", Desc: "立即同步规则集本地缓存"},
				{Key: "n / d", Desc: "新增规则或出口，或删除当前选中项"},
			},
			Tips: []string{"分流预设与规则变更后会自动验证配置并平滑生效。"},
		},
		{
			ID:       helpSubscription,
			TabLabel: "订阅",
			Title:    "订阅与通知",
			Summary:  "查看通用订阅链接与二维码，切换客户端导出格式，并按需配置远端推送备份。",
			Items: []helpItem{
				{Key: "f / Space", Desc: "切换预览格式（多种客户端格式与二维码）"},
				{Key: "↑/↓ (k/j)", Desc: "上下滚动预览内容"},
				{Key: "e / p / t", Desc: "启停订阅服务、修改端口或轮换订阅令牌"},
				{Key: "g / G", Desc: "配置或推送到 GitLab 私有仓库"},
				{Key: "m / M", Desc: "配置或推送订阅信息到 Telegram"},
			},
			Tips: []string{"轮换令牌后旧订阅链接会立即失效，请同步更新各客户端。"},
		},
		{
			ID:       helpCore,
			TabLabel: "内核",
			Title:    "内核与维护",
			Summary:  "管理代理服务启停、查看运行日志、升级程序版本、导入导出配置或安全卸载。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换顶部子页（服务/日志/接口/配置）"},
				{Key: "s / x / R", Desc: "启动、停止或重启代理服务"},
				{Key: "c / L", Desc: "执行配置静态检查或刷新最新日志"},
				{Key: "u", Desc: "安装或升级代理程序内核"},
				{Key: "E / I / D", Desc: "导出配置、导入配置或安全卸载"},
			},
			Tips: []string{"分享配置文件前建议启用脱敏导出，避免泄露密钥与令牌。"},
		},
		{
			ID:       helpFormDefault,
			TabLabel: "表单",
			Title:    "表单填写说明",
			Summary:  "正在填写设置表单。输入内容会实时保留，随时按 F1 查看或关闭帮助不会丢失已填内容。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项，在最后一项完成并提交"},
				{Key: "Shift+Tab", Desc: "返回上一项继续修改"},
				{Key: "↑/↓ · ←/→", Desc: "在下拉选择或二选一开关间切换"},
				{Key: "F1", Desc: "随时打开或关闭帮助（保留当前草稿）"},
				{Key: "Esc", Desc: "取消并关闭当前表单（不保存修改）"},
			},
			Tips: []string{"输入法或文本框中的 ? 键会作为普通字符输入，打开帮助请使用 F1。"},
		},
		{
			ID:       helpActionMenu,
			TabLabel: "菜单",
			Title:    "动作菜单说明",
			Summary:  "从当前页面或选中条目的可用操作列表中直接选择要执行的动作。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "上下移动选择操作"},
				{Key: "Enter", Desc: "立即执行当前高亮的操作"},
				{Key: "F1", Desc: "查看或关闭帮助（保留当前菜单）"},
				{Key: "Esc", Desc: "关闭菜单返回上一页"},
			},
		},
		{
			ID:       helpConfirmDialog,
			TabLabel: "确认",
			Title:    "安全确认框说明",
			Summary:  "即将执行可能影响连接或数据的操作，请核对影响范围后再确认。",
			Items: []helpItem{
				{Key: "←/→", Desc: "在「确认」与「取消」按钮间切换"},
				{Key: "Enter", Desc: "执行当前高亮按钮"},
				{Key: "y / n", Desc: "快速选择确认或取消"},
				{Key: "Esc", Desc: "安全取消，不做任何改动"},
			},
			Tips: []string{"危险操作默认选中「取消」，避免误按回车造成断连或数据丢失。"},
		},
	}

	reg := make(map[string]helpSpec, len(specs))
	for _, s := range specs {
		reg[s.ID] = s
	}
	return reg
}

func registerHelpSpec(spec helpSpec) {
	if spec.ID == "" {
		return
	}
	helpRegistry[spec.ID] = spec
}

func lookupHelpSpec(id string) helpSpec {
	if spec, ok := helpRegistry[id]; ok {
		return spec
	}
	return helpRegistry[helpFormDefault]
}

func (m Model) currentHelpID() string {
	if m.form != nil {
		if m.form.helpID != "" {
			if _, ok := helpRegistry[m.form.helpID]; ok {
				return m.form.helpID
			}
		}
		switch m.form.kind {
		case formKindActionMenu:
			return helpActionMenu
		case formKindConfirm:
			return helpConfirmDialog
		default:
			return helpFormDefault
		}
	}
	if m.uninitialized && m.activeTab == viewDashboard {
		return helpWelcome
	}
	switch m.activeTab {
	case viewDashboard:
		return helpDashboard
	case viewProtocols:
		return helpProtocols
	case viewCerts:
		return helpCerts
	case viewRouting:
		return helpRouting
	case viewSubscription:
		return helpSubscription
	case viewCore:
		return helpCore
	default:
		return helpDashboard
	}
}

func (m *Model) toggleHelp() {
	if m.showHelp {
		m.showHelp = false
		return
	}
	m.helpID = m.currentHelpID()
	m.showHelp = true
}

func (m Model) helpBrowseOrder() []string {
	ctxID := m.currentHelpID()
	order := make([]string, 0, len(helpPageOrder)+2)
	if !slices.Contains(helpPageOrder, ctxID) {
		order = append(order, ctxID)
	}
	order = append(order, helpPageOrder...)
	return order
}

func (m *Model) stepHelpPage(delta int) {
	order := m.helpBrowseOrder()
	if len(order) == 0 {
		return
	}
	cur := slices.Index(order, m.helpID)
	if cur < 0 {
		cur = 0
	}
	next := (cur + delta + len(order)) % len(order)
	m.helpID = order[next]
}

func (m Model) renderHelpOverlay(w int) string {
	activeID := m.helpID
	if activeID == "" {
		activeID = m.currentHelpID()
	}
	spec := lookupHelpSpec(activeID)
	boxWidth := min(max(w-6, 52), 96)
	innerWidth := max(boxWidth-6, 40)

	// 1. 顶部紧凑上下文页签条。
	order := m.helpBrowseOrder()
	pills := make([]string, 0, len(order))
	for _, id := range order {
		s := lookupHelpSpec(id)
		label := s.TabLabel
		if label == "" {
			label = s.Title
		}
		if id == activeID {
			pills = append(pills, m.theme.tabActive.Render(label))
		} else {
			pills = append(pills, m.theme.tabIdle.Render(label))
		}
	}
	navStrip := strings.Join(pills, " ")
	if lipgloss.Width(navStrip) > innerWidth {
		navStrip = truncateVisual(navStrip, innerWidth)
	}

	// 2. 当前页/表单大白话说明 + padVisualRight 两列对齐操作表。
	keyColWidth := 14
	for _, it := range spec.Items {
		if kw := lipgloss.Width(it.Key); kw+2 > keyColWidth {
			keyColWidth = kw + 2
		}
	}
	keyColWidth = min(keyColWidth, 22)

	sections := []string{
		m.theme.cardTitle.Render("快捷键与操作说明 · " + spec.Title),
		navStrip,
		m.theme.renderDivider(innerWidth),
		m.theme.rowIdle.Render(spec.Summary),
		"",
	}

	for _, it := range spec.Items {
		keyCell := m.theme.keyHint.Render(padVisualRight(it.Key, keyColWidth))
		descMax := max(innerWidth-keyColWidth-1, 16)
		descCell := m.theme.rowIdle.Render(truncateVisual(it.Desc, descMax))
		sections = append(sections, keyCell+" "+descCell)
	}

	if len(spec.Tips) > 0 {
		sections = append(sections, "")
		for _, tip := range spec.Tips {
			sections = append(sections, m.theme.muted.Render("• "+truncateVisual(tip, max(innerWidth-2, 16))))
		}
	}

	// 3. 固定 2 行精简全局导航说明。
	sections = append(sections,
		"",
		m.theme.renderDivider(innerWidth),
		m.theme.muted.Render(truncateVisual("全局导航：1-6 切页 · Tab/Shift+Tab 前后切 · r 刷新 · q 退出", innerWidth)),
		m.theme.muted.Render(truncateVisual("帮助操作：F1（或非输入态 ?）随时帮助 · ←/→ 翻看其他页 · Esc 返回", innerWidth)),
	)

	box := m.theme.modal.Width(boxWidth).Render(strings.Join(sections, "\n"))
	return lipgloss.Place(w, max(m.height-8, 12), lipgloss.Center, lipgloss.Center, box)
}
