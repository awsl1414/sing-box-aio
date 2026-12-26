package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
)

const (
	helpWelcome          = "welcome"
	helpDashboard        = "dashboard"
	helpProtocols        = "protocols"
	helpCerts            = "certs"
	helpRouting          = "routing"
	helpSubscription     = "subscription"
	helpCore             = "core"
	helpFormDefault      = "form"
	helpFormInit         = "form_init"
	helpFormProtocol     = "form_protocol"
	helpFormCert         = "form_cert"
	helpFormRouting      = "form_routing"
	helpFormSubscription = "form_subscription"
	helpFormCore         = "form_core"
	helpActionMenu       = "action_menu"
	helpConfirmDialog    = "confirm_dialog"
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
			Summary:  "当前服务器尚未完成初始化。选择推荐的一键极速部署后，会自动安装程序、生成内置安全证书、开启主力 3 协议并启动订阅服务。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "在一键极速部署与自定义部署间切换"},
				{Key: "Enter", Desc: "立即执行当前高亮的部署方式"},
				{Key: "d", Desc: "先做一次只读网络体检（不会改动任何配置）"},
				{Key: "a", Desc: "打开快捷菜单"},
				{Key: "F1 / ?", Desc: "随时查看或关闭当前页面帮助"},
				{Key: "q", Desc: "退出界面"},
			},
			Tips: []string{"部署前会检查宿主机端口占用；若出现冲突将弹出菜单由你选择使用建议端口、手动修改或取消，绝不静默改配。"},
		},
		{
			ID:       helpDashboard,
			TabLabel: "概览",
			Title:    "仪表盘概览",
			Summary:  "集中查看服务器环境、网络状况、运行状态、已启用协议、通用订阅链接、当前分流档位与证书健康度。",
			Items: []helpItem{
				{Key: "c / 点击复制", Desc: "通过 OSC 52 一键复制通用订阅链接"},
				{Key: "Enter / 按钮", Desc: "直达订阅与二维码页面"},
				{Key: "d / 网络体检", Desc: "执行只读网络与加速能力体检"},
				{Key: "切换分流档位", Desc: "直接弹出极简 / 均衡推荐 / 精细全分组切换"},
				{Key: "重载生效", Desc: "校验配置并热重载代理服务"},
				{Key: "a / 更多操作", Desc: "打开更多操作（指定目标体检/重部署向导）"},
				{Key: "r", Desc: "立即刷新当前运行状态"},
				{Key: "1-6", Desc: "快速切换各个管理页面"},
			},
			Tips: []string{"所有配置修改都会先自动检查合法性，出错时自动回滚，不会弄坏当前服务。"},
		},
		{
			ID:       helpProtocols,
			TabLabel: "协议",
			Title:    "协议与端口",
			Summary:  "列表区分「已启用」「可启用」「待配置」三态，底部主按钮随所选协议动态切换，常用编辑与换随机端口一键直达。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "选择协议条目（右侧查看启用条件与客户端兼容）"},
				{Key: "Enter / Space", Desc: "启停已就绪协议，或引导配置并启用「待配置」协议"},
				{Key: "e / 编辑参数", Desc: "直接打开当前协议的基础与进阶参数表单"},
				{Key: "换随机端口", Desc: "端口被阻断或冲突时一键分配空闲端口"},
				{Key: "a / 更多操作", Desc: "收口重置凭据（需确认）与跳跃/复用端口"},
				{Key: "r", Desc: "刷新协议与端口状态"},
			},
			Tips: []string{
				"VLESS-Reality 需使用支持 TLSv1.3 + h2 的伪装域名；选中后按 a 可「实测推荐伪装域名 (SNI)」一键检测并应用。",
				"NaiveProxy 强依赖真实域名证书（不支持自签），无域名证书时会自动引导前往「3 证书中心」。",
				"Hysteria2 默认无混淆（全客户端通用）；gecko 混淆仅 sing-box 1.14+ 支持，Clash/Mihomo 订阅会自动跳过。",
			},
		},
		{
			ID:       helpCerts,
			TabLabel: "证书",
			Title:    "证书中心",
			Summary:  "统一管理内置安全证书、自动签发服务商与本地/远端导入证书，高频新增/绑定/同步已直出。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "选择证书条目"},
				{Key: "导入 / 签发证书", Desc: "打开添加子菜单（ACME / 本地 / 远端 / 自签）"},
				{Key: "绑定服务", Desc: "将所选证书绑定到协议或订阅服务"},
				{Key: "立即同步", Desc: "拉取远端托管证书更新并自动重载"},
				{Key: "Enter / a", Desc: "打开更多操作（重载校验/定时调度/删除等）"},
				{Key: "Delete/Backspace", Desc: "安全删除当前选中的证书（需二次确认）"},
			},
			Tips: []string{"内置安全证书免域名即可使用；未绑定证书删除仅确认一次。"},
		},
		{
			ID:       helpRouting,
			TabLabel: "分流",
			Title:    "分流与隧道",
			Summary:  "左侧「分流档位」与各子页直出高频操作（去广告/兜底/IP 策略、同步规则集、+ 新增、WARP/固定隧道）。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换子页（分流档位/规则集/规则/出口/隧道）"},
				{Key: "↑/↓ (k/j)", Desc: "在当前子页列表中移动光标"},
				{Key: "L1 胶囊按钮", Desc: "一键切换去广告/兜底、同步规则集、+ 新增规则或出口"},
				{Key: "Enter / a", Desc: "打开当前子页更多操作（调度/调序/启停/删除）"},
				{Key: "Delete/Backspace", Desc: "安全删除当前选中的规则或外部出口"},
			},
			Tips: []string{"删除规则或出口前会弹出确认框，默认选中「取消」，避免误删。"},
		},
		{
			ID:       helpSubscription,
			TabLabel: "订阅",
			Title:    "订阅与通知",
			Summary:  "直显通用订阅链接、当前分流档位（含去广告状态）、二维码与格式切换，支持一键切换档位与推送。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换订阅格式（含终端二维码）"},
				{Key: "Space / Enter", Desc: "轮转预览格式；二维码子页 Enter 全屏放大"},
				{Key: "↑/↓ / 滚轮", Desc: "上下滚动订阅预览内容"},
				{Key: "w", Desc: "在分享 URI / Base64 子页切换软折行与原始单行"},
				{Key: "z / 放大二维码", Desc: "打开全屏居中二维码浮层（方便手机扫码）"},
				{Key: "c / 复制订阅链接", Desc: "通过 OSC 52 一键复制原始未折行订阅链接或内容"},
				{Key: "切换分流档位", Desc: "直接切换极简/均衡推荐/精细全分组并刷新预览"},
				{Key: "推送订阅", Desc: "已启用 GitLab/TG 时直出，一键同步订阅"},
				{Key: "a / 更多操作", Desc: "启停订阅、端口/TLS、推送凭据与轮换令牌"},
			},
			Tips: []string{"停用订阅服务或轮换令牌前会先确认，避免旧链接意外失效。"},
		},
		{
			ID:       helpCore,
			TabLabel: "内核",
			Title:    "内核与维护",
			Summary:  "明确区分「sing-box 代理内核」与「sing-box-aio 管理工具自身」两类更新，并直出常用安全运维操作。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换子页（服务/日志/管理接口/配置与维护）"},
				{Key: "↑/↓ (k/j)", Desc: "上下滚动日志或配置预览"},
				{Key: "w", Desc: "在运行日志子页切换「精简折行」与「原始单行」"},
				{Key: "升级内核 / 更新自身", Desc: "分别升级 sing-box 内核或检查/更新 sing-box-aio 自身"},
				{Key: "L1 胶囊按钮", Desc: "重载配置、重启服务、校验、刷新日志、导出备份等"},
				{Key: "Enter / a", Desc: "打开更多操作（含停服/导入恢复/安全卸载）"},
				{Key: "r", Desc: "刷新服务与内核状态"},
			},
			Tips: []string{
				"更新 sing-box-aio 自身前会校验 SHA-256 并自检新二进制，失败自动回滚；完成后按 q 退出并重新运行 sbaio。",
				"停止服务、覆盖导入配置与卸载操作均位于「更多操作 a」并先弹安全确认框。",
			},
		},
		{
			ID:       helpFormDefault,
			TabLabel: "表单",
			Title:    "表单填写说明",
			Summary:  "正在填写设置表单。输入内容会实时保留，随时按 F1 查看或关闭帮助不会丢失已填内容。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项，在最后一项完成并提交"},
				{Key: "Shift+Tab", Desc: "返回上一项继续修改"},
				{Key: "↑/↓ · ←/→", Desc: "在下拉选择或中文开关按钮间切换"},
				{Key: "F1", Desc: "随时打开或关闭帮助（保留当前草稿）"},
				{Key: "Esc", Desc: "取消并关闭当前表单（不保存修改）"},
			},
			Tips: []string{"文本框中的 ? 会作为普通字符输入，打开帮助请按 F1。"},
		},
		{
			ID:       helpFormInit,
			TabLabel: "部署向导",
			Title:    "自定义部署向导说明",
			Summary:  "第 1 步仅包含最常用的基础设置，默认已为您填好推荐值；仅在选择「展开高级」时才会显示第 2 步进阶选项。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "进入下一项，最后一步完成并开始部署"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "←/→", Desc: "在中文按钮间切换（如 安装/跳过、开启/不开启）"},
				{Key: "F1", Desc: "随时查看或关闭帮助（保留已填内容）"},
				{Key: "Esc", Desc: "取消本次自定义部署"},
			},
			Tips: []string{"若不确定怎么填，按 Esc 返回选择「★ 一键极速部署（推荐）」即可；VLESS-Reality 默认优先 443，其余端口留空将自动分配随机高端口。如遇端口占用，系统会弹窗由你决定后续操作。"},
		},
		{
			ID:       helpFormProtocol,
			TabLabel: "协议表单",
			Title:    "协议参数编辑说明",
			Summary:  "基础设置包含端口、证书或伪装域名等必填项；仅在选择「展开进阶」时才会展示调优与优选地址选项。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或提交并自动检查生效"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "←/→ · ↑/↓", Desc: "切换下拉选项或中文开关"},
				{Key: "F1", Desc: "随时查看帮助（保留当前输入）"},
				{Key: "Esc", Desc: "放弃本次修改"},
			},
			Tips: []string{"提交后会自动校验端口占用与配置合法性，出错自动回滚。"},
		},
		{
			ID:       helpFormCert,
			TabLabel: "证书表单",
			Title:    "证书签发与导入说明",
			Summary:  "表单会根据您选择的证书类型或来源动态显示所需字段，未选中的方式不会干扰填写。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或提交执行"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "↑/↓ · ←/→", Desc: "切换类型、验证方式或开关"},
				{Key: "F1", Desc: "随时查看帮助（保留草稿）"},
				{Key: "Esc", Desc: "取消并返回证书中心"},
			},
			Tips: []string{"系统默认采用兼容性最好的 ECDSA P-256 或 RSA 算法，开箱可用。"},
		},
		{
			ID:       helpFormRouting,
			TabLabel: "分流表单",
			Title:    "分流与出口配置说明",
			Summary:  "添加外部出口或配置隧道时，系统只会显示当前所选类型必需的字段，避免无用选项干扰。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或提交生效"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "↑/↓ · ←/→", Desc: "切换协议类型、作用域或开关"},
				{Key: "F1", Desc: "随时查看帮助（保留草稿）"},
				{Key: "Esc", Desc: "取消并返回分流与隧道页面"},
			},
			Tips: []string{"TLS 证书校验默认开启，如无自签测试需求请保持「验证」。"},
		},
		{
			ID:       helpFormSubscription,
			TabLabel: "订阅表单",
			Title:    "订阅与推送配置说明",
			Summary:  "可调整订阅监听端口、安全连接方式以及远端自动推送服务。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或保存配置"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "←/→ · ↑/↓", Desc: "切换启用状态或加密方式"},
				{Key: "F1", Desc: "随时查看帮助（保留输入）"},
				{Key: "Esc", Desc: "取消并返回订阅页面"},
			},
			Tips: []string{"修改已启用的推送服务时，请重新输入访问令牌后再提交保存。"},
		},
		{
			ID:       helpFormCore,
			TabLabel: "维护表单",
			Title:    "内核与维护表单说明",
			Summary:  "用于升级 sing-box 内核、检查/更新 sing-box-aio 自身、配置管理接口、导入导出备份或执行安全卸载。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或确认执行"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "↑/↓ · ←/→", Desc: "切换选项（卸载默认停在「取消卸载」）"},
				{Key: "F1", Desc: "随时查看帮助（保留输入）"},
				{Key: "Esc", Desc: "取消操作并返回内核页面"},
			},
			Tips: []string{
				"更新 sing-box-aio 自身支持仅检查、更新到最新稳定版与切换到指定版本；更新成功后按 q 退出再运行 sbaio 生效。",
				"对外分享配置备份前建议开启脱敏导出，保护密钥与访问令牌。",
			},
		},
		{
			ID:       helpActionMenu,
			TabLabel: "菜单",
			Title:    "动作菜单说明",
			Summary:  "从当前页面或选中条目的可用操作列表中直接选择要执行的动作。",
			Items: []helpItem{
				{Key: "↑/↓ / 滚轮", Desc: "上下移动选择操作"},
				{Key: "Enter / 单击", Desc: "立即执行当前高亮或点击的操作"},
				{Key: "1-9", Desc: "按数字快捷键直接执行对应项"},
				{Key: "F1", Desc: "查看或关闭帮助（保留当前菜单）"},
				{Key: "Esc / 点外部", Desc: "关闭菜单返回上一页"},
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
	m.helpScroll = 0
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
	m.helpScroll = 0
}

type helpLayoutParts struct {
	boxWidth   int
	innerWidth int
	availH     int
	header     []string
	body       string
	footer     []string
	bodyBudget int
}

func (m Model) buildHelpLayout(w int) helpLayoutParts {
	activeID := m.helpID
	if activeID == "" {
		activeID = m.currentHelpID()
	}
	spec := lookupHelpSpec(activeID)
	availH := max(m.availBodyHeight(), 1)
	compact := availH <= modalCompactThreshold
	boxWidth := min(max(w-6, 52), 96)
	innerWidth := max(boxWidth-6, 40)

	// 顶部紧凑上下文页签条（支持直接单击跳转对应帮助页）。
	order := m.helpBrowseOrder()
	pills := make([]string, 0, len(order))
	for idx, id := range order {
		s := lookupHelpSpec(id)
		label := s.TabLabel
		if label == "" {
			label = s.Title
		}
		var pill string
		if id == activeID {
			pill = m.theme.tabActive.Render(label)
		} else {
			pill = m.theme.tabIdle.Render(label)
		}
		pills = append(pills, m.zones.mark(fmt.Sprintf("help:tab:%d", idx), pill))
	}
	navStrip := strings.Join(pills, " ")
	if lipgloss.Width(navStrip) > innerWidth {
		navStrip = truncateVisual(navStrip, innerWidth)
	}

	header := []string{
		m.theme.cardTitle.Render("快捷键与操作说明 · " + spec.Title),
		navStrip,
		m.theme.renderDivider(innerWidth),
	}

	// 当前页/表单大白话说明 + 与动作菜单共用的两列对齐原语。
	keys := make([]string, len(spec.Items))
	for i, it := range spec.Items {
		keys[i] = it.Key
	}
	keyColWidth := measureLabelColWidth(keys, 12, 20) + 2

	bodyLines := []string{
		m.theme.rowIdle.Render(wrapTextVisual(spec.Summary, innerWidth)),
		"",
	}
	for _, it := range spec.Items {
		descMax := max(innerWidth-keyColWidth-1, 16)
		keyCell := m.theme.keyHint.Render(padVisualRight(it.Key, keyColWidth))
		descCell := m.theme.rowIdle.Render(truncateVisual(it.Desc, descMax))
		bodyLines = append(bodyLines, keyCell+" "+descCell)
	}
	if len(spec.Tips) > 0 {
		bodyLines = append(bodyLines, "")
		for _, tip := range spec.Tips {
			wrappedTip := wrapTextVisual("• "+tip, innerWidth)
			bodyLines = append(bodyLines, m.theme.muted.Render(wrappedTip))
		}
	}

	// 底部固定翻页/关闭按钮行；紧凑屏将全局/鼠标提示收入滚动正文，确保按钮永不被裁切。
	prevBtn := m.zones.mark("help:prev", m.theme.btnSecondary("← 上一页"))
	nextBtn := m.zones.mark("help:next", m.theme.btnSecondary("下一页 →"))
	closeBtn := m.zones.mark("help:close", m.theme.btnPrimary("关闭 Esc"))
	globalHints := []string{
		m.theme.muted.Render(truncateVisual("全局导航：1-6 切页 · Tab/Shift+Tab 前后切 · r 刷新 · c 复制订阅 · q 退出", innerWidth)),
		m.theme.muted.Render(truncateVisual("鼠标交互：单击选行/切页/按钮 · 双击开菜单 · 滚轮滚动/翻页 · F2/ctrl+g 切换划词", innerWidth)),
	}

	var footer []string
	if compact {
		bodyLines = append(bodyLines, "")
		bodyLines = append(bodyLines, globalHints...)
		footer = []string{
			m.theme.renderDivider(innerWidth),
			renderToolbar(prevBtn, nextBtn, closeBtn),
		}
	} else {
		footer = []string{
			"",
			renderToolbar(prevBtn, nextBtn, closeBtn),
			m.theme.renderDivider(innerWidth),
			globalHints[0],
			globalHints[1],
		}
	}

	fixedChrome := modalVertChrome(availH) + len(header) + len(footer)
	bodyBudget := modalMaxBodyLines(availH, fixedChrome)

	return helpLayoutParts{
		boxWidth:   boxWidth,
		innerWidth: innerWidth,
		availH:     availH,
		header:     header,
		body:       strings.Join(bodyLines, "\n"),
		footer:     footer,
		bodyBudget: bodyBudget,
	}
}

func (m Model) helpScrollMetrics() scrollWindowResult {
	parts := m.buildHelpLayout(max(m.width, minTermWidth))
	return sliceScrollWindow(parts.body, m.helpScroll, parts.bodyBudget, scrollWindowOptions{
		reserveIndicators: true,
		topHint:           "  ↑ 上方还有内容（↑/k 或滚轮查看）",
		bottomHint:        "  ↓ 下方还有内容 (%d%%)",
		maxWidth:          parts.innerWidth,
		mutedStyle:        m.theme.muted,
	})
}

func (m Model) renderHelpOverlay(w int) string {
	parts := m.buildHelpLayout(w)
	res := sliceScrollWindow(parts.body, m.helpScroll, parts.bodyBudget, scrollWindowOptions{
		reserveIndicators: true,
		topHint:           "  ↑ 上方还有内容（↑/k 或滚轮查看）",
		bottomHint:        "  ↓ 下方还有内容 (%d%%)",
		maxWidth:          parts.innerWidth,
		mutedStyle:        m.theme.muted,
	})

	sections := make([]string, 0, len(parts.header)+1+len(parts.footer))
	sections = append(sections, parts.header...)
	sections = append(sections, res.content)
	sections = append(sections, parts.footer...)

	modalStyle := modalStyleForHeight(m.theme, parts.availH)
	box := m.zones.mark("help:box", modalStyle.Width(parts.boxWidth).Render(strings.Join(sections, "\n")))
	return centerBlock(box, w, max(parts.availH, 1))
}
