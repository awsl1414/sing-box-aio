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
				{Key: "Enter / Space", Desc: "立即执行当前高亮的部署方式"},
				{Key: "d", Desc: "先做一次只读网络体检（不会改动任何配置）"},
				{Key: "a", Desc: "打开快捷菜单"},
				{Key: "Ctrl+T", Desc: "切换深色 / 浅色终端主题"},
				{Key: "F1 / ?", Desc: "随时查看或关闭当前页面帮助"},
				{Key: "Esc", Desc: "关闭弹窗或清除当前通知提示"},
				{Key: "q", Desc: "退出界面"},
			},
			Tips: []string{
				"部署前会检查宿主机端口占用；若出现冲突将弹出菜单由你选择使用建议端口、手动修改或取消，绝不静默改配。",
				"初始化后默认启用自适应 IP 模式（ClientIPv6=auto、OutputIPMode=auto）与双栈监听（:<port>），并在检测到外部 nftables policy drop 基链时持久告警。",
			},
		},
		{
			ID:       helpDashboard,
			TabLabel: "概览",
			Title:    "仪表盘概览",
			Summary:  "集中查看服务器环境、网络状况、运行状态、已启用协议、通用订阅链接、当前分流档位、ClientIPv6/OutputIPMode 与证书健康度。",
			Items: []helpItem{
				{Key: "↑/↓ (k/j)", Desc: "在内容超出终端高度时上下滚动页面"},
				{Key: "c / 点击复制", Desc: "复制通用订阅链接（仅本页/订阅/成功卡/QR 弹窗有效）"},
				{Key: "Enter / 按钮", Desc: "直达订阅与二维码页面"},
				{Key: "d / 网络体检", Desc: "执行只读网络与加速能力体检"},
				{Key: "切换分流档位", Desc: "直接弹出极简 / 均衡推荐 / 精细全分组切换"},
				{Key: "重载生效", Desc: "校验配置并热重载代理服务"},
				{Key: "a / 更多操作", Desc: "打开更多操作（指定目标体检/重部署向导）"},
				{Key: "r", Desc: "立即刷新当前运行状态"},
				{Key: "1-6", Desc: "快速切换各个管理页面"},
			},
			Tips: []string{
				"所有配置修改都会先自动检查合法性，出错时自动回滚，不会弄坏当前服务。",
				"若宿主机存在外部 nftables policy drop 基链，仪表盘与内核页会持续展示告警，按 Esc 清除顶部提示后仍可查阅。",
				"ClientIPv6 与 OutputIPMode 默认为 auto（自适应）；可在「4 分流与隧道」中调整全局默认值。",
			},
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
				{Key: "a / 更多操作", Desc: "重置凭据/全部重置（ProtoResetAll）、SNI 实测与跳跃端口"},
				{Key: "r", Desc: "刷新协议与端口状态"},
			},
			Tips: []string{
				"VLESS-Reality 需使用支持 TLSv1.3 + h2 的伪装域名；选中后按 a 可「实测推荐伪装域名 (SNI)」一键检测并应用。",
				"NaiveProxy 强依赖真实域名证书（不支持自签），无域名证书时会自动引导前往「3 证书中心」。",
				"Hysteria2 Brutal 带宽为客户端视角（客户端上传/下载会在服务端自动互换）；默认无混淆，gecko 混淆仅 sing-box 1.14+ 支持。",
				"启用协议时若遇端口占用，将弹出恢复菜单（建议空闲端口 / 手动修改 / 取消），不会静默改配。",
				"CDN 回退场景未指定独立地址时自动回退 Host；源站已由 CDN 代理时无需再钉扎源站地址。",
				"「更多操作 a」提供单项凭据重置及 ProtoResetAll 全部协议重置（均需安全二次确认）。",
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
			Tips: []string{
				"证书标签遵循 ValidateCertTag 规则：禁止空串、空白、路径穿越（../、/）及保留名 self_signed。",
				"导入/同步证书时会校验 NotAfter 与 NotBefore 生效时间；Hysteria2 采用 fail-closed 约束，证书缺失或失效时拒绝启动。",
				"ACME HTTP-01 自动签发时会自动放行 80/tcp 端口；S3 远端存储若桶名含点（.）自动启用 Path-Style 访问。",
				"删除 copy 模式证书仅清理托管副本；删除 reference 模式证书仅移除引用、绝不删除外部原文件。证书更新/绑定后关联的 sub-server 会自动重启。",
			},
		},
		{
			ID:       helpRouting,
			TabLabel: "分流",
			Title:    "分流与隧道",
			Summary:  "左侧「分流档位」与各子页直出高频操作（去广告/兜底/IP 策略、同步规则集、+ 新增、WARP/固定隧道）。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换子页（分流档位/规则集/规则/出口/隧道）"},
				{Key: "↑/↓ (k/j)", Desc: "在当前子页列表中移动光标"},
				{Key: "n", Desc: "在规则集/规则/出口等支持新增的子页快速新增"},
				{Key: "L1 胶囊按钮", Desc: "一键切换去广告/兜底、同步规则集、+ 新增规则或出口"},
				{Key: "Enter / a", Desc: "打开当前子页更多操作（调度/调序/启停/删除）"},
				{Key: "Delete/Backspace", Desc: "安全删除当前选中的规则或外部出口"},
			},
			Tips: []string{
				"自定义规则按作用域（both / server / client）严格限定可选出口：both 仅允许 direct/block/reject，server 追加 warp 与外部出口，client 追加 proxy 与策略组。",
				"单条规则内多个匹配条件采用 OR 语义（命中任一即生效），且优先级高于私网直连规则。",
				"Cloudflared 固定隧道需配合兼容的后端协议（如 vmess_ws / vless_httpupgrade_ech）；缺少兼容协议时会提示告警。",
				"全局 ClientIPv6（auto/true/false）决定客户端默认 TUN/DNS IPv6 策略；单次拉取订阅时可通过 ?ipv6= 覆盖。",
			},
		},
		{
			ID:       helpSubscription,
			TabLabel: "订阅",
			Title:    "订阅与通知",
			Summary:  "直显通用订阅链接、设备模式、当前分流档位、二维码与格式切换；支持一键切换设备模式（五处联动）、显式格式链接与推送。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换订阅格式（sing-box / Mihomo / URI / Base64）"},
				{Key: "v / 设备模式", Desc: "循环切换：默认 / 自适应 / 纯 IPv4 / 双栈"},
				{Key: "Space / Enter", Desc: "轮转右侧订阅预览格式"},
				{Key: "↑/↓ / 滚轮", Desc: "上下滚动订阅预览内容"},
				{Key: "w", Desc: "在分享 URI / Base64 子页切换软折行与原始单行"},
				{Key: "z / 放大二维码", Desc: "打开全屏居中二维码浮层（方便手机扫码）"},
				{Key: "c / 复制按钮", Desc: "复制订阅链接（URI/Base64 或无服务时复制内容）"},
				{Key: "切换分流档位", Desc: "直接切换极简/均衡推荐/精细全分组并刷新预览"},
				{Key: "推送订阅", Desc: "已启用 GitLab/TG 时直出，一键同步订阅"},
				{Key: "a / 更多操作", Desc: "全屏二维码、显式格式链接、GitLab 直链、端口/TLS"},
			},
			Tips: []string{
				"按 v 切换设备模式会同步更新：订阅链接查询参数、左侧居中二维码、全屏放大二维码、c 复制结果与右侧实时预览。",
				"自适应（auto）按请求源 IP 协议栈自动下发；若设备开启了 TUN/代理更新订阅，服务端会识别到代理出口 IP，固定双栈设备建议选「双栈」锁定或直连更新。",
				"客户端 IPv6 开关指引：Clash Verge Rev 在无公网 IPv6 设备建议关闭全局 IPv6（忘关时纯 IPv4 订阅也已内置国内裸 IPv6 防黑洞快失败兜底）；双栈设备保持开启即可；sing-box 客户端无需手动调整。",
				"订阅端点支持规范参数 ?ipv6=auto|true|false、?ip_mode=auto|v4|v6|both、?proto=<列表>、?format=<格式>；也支持 /singbox.json、/mihomo.yaml、/links.txt、/base64.txt 显式端点。",
				"在「分享 URI / Base64」子页或未启用订阅服务时，按钮显示「复制当前内容 c」；其余场景显示「复制订阅链接 c」。未启用订阅服务时二维码会自动回退首条节点分享 URI。",
				"GitLab 推送自动生成含 -v4 后缀的纯 IPv4 静态产物（sing-box-v4.json 等），可在「更多操作 a → 复制 GitLab 直链」获取。",
				"Telegram 推送留空附言时发送完整订阅摘要与配置文件；填写自定义附言时仅发送该文本消息。",
			},
		},
		{
			ID:       helpCore,
			TabLabel: "内核",
			Title:    "内核与维护",
			Summary:  "并列区分「sing-box 内核」与「sing-box-aio 管理工具」维护；停止态直出「启动服务」，防火墙风险持久可见。",
			Items: []helpItem{
				{Key: "←/→ (h/l)", Desc: "切换子页（服务/日志/管理接口/配置与维护）"},
				{Key: "↑/↓ (k/j)", Desc: "上下滚动日志或配置预览"},
				{Key: "r", Desc: "日志页刷新当前行数日志；其余子页刷新状态"},
				{Key: "w", Desc: "日志页切换「精简折行」与「原始单行」"},
				{Key: "升级内核", Desc: "CoreUpgrade 升级或切换（失败自动回滚）"},
				{Key: "检查更新 / 版本切换", Desc: "联网查版或切换 sing-box-aio 管理工具版本"},
				{Key: "Enter / a", Desc: "更多操作（sync-firewall/停服/导入/卸载）"},
			},
			Tips: []string{
				"CoreUpgrade 失败自动回滚内核、state.json 与服务；sync-firewall 与 nftables 告警持久可见（Esc 后仍保留）。",
				"日志页支持 120/300/500 行与 r 刷新；实时跟踪请执行：sbaio core logs -f。",
				"Uninstall --purge 删 state.json/.lock、copy 证书、dashboard/、cache.db 与日志；保留外部 CacheDir、reference 原文件与 BBR。",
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
			Summary:  "用于升级 sing-box 内核、切换 sing-box-aio 管理工具版本、配置管理接口、导入导出备份或执行安全卸载。",
			Items: []helpItem{
				{Key: "Tab / Enter", Desc: "移至下一项或确认执行"},
				{Key: "Shift+Tab", Desc: "返回上一项修改"},
				{Key: "↑/↓ · ←/→", Desc: "切换选项（卸载默认停在「取消卸载」）"},
				{Key: "F1", Desc: "随时查看帮助（保留输入）"},
				{Key: "Esc", Desc: "取消操作并返回内核页面"},
			},
			Tips: []string{
				"「检查更新」直接联网查询最新稳定版；「版本切换」支持切换指定版本号或预发布渠道。",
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
	globalHints := make([]string, 0, 4)
	for _, raw := range []string{
		"全局导航：1-6/Tab 切页 · r 刷新 · Ctrl+T 切换深浅主题 · Esc 关闭弹窗/提示 · q 退出",
		"鼠标交互：单击选行/切页/按钮 · 双击开菜单 · 滚轮滚动/翻页 · F2/ctrl+g 切换划词",
	} {
		for _, ln := range strings.Split(wrapTextVisual(raw, innerWidth), "\n") {
			globalHints = append(globalHints, m.theme.muted.Render(ln))
		}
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
		footer = append([]string{
			"",
			renderToolbar(prevBtn, nextBtn, closeBtn),
			m.theme.renderDivider(innerWidth),
		}, globalHints...)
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

	fixedBodyH := min(parts.bodyBudget, 20)
	sections := make([]string, 0, len(parts.header)+1+len(parts.footer))
	sections = append(sections, parts.header...)
	sections = append(sections, padLinesHeight(res.content, fixedBodyH))
	sections = append(sections, parts.footer...)

	modalStyle := modalStyleForHeight(m.theme, parts.availH)
	box := m.zones.mark("help:box", modalStyle.Width(parts.boxWidth).Render(strings.Join(sections, "\n")))
	return centerBlock(box, w, max(parts.availH, 1))
}
