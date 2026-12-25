package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var routeSubLabels = [routeSubCount]string{
	"分流预设",
	"规则集",
	"服务端规则",
	"自定义规则",
	"外部出口",
	"WARP/隧道",
}

func (m Model) routeListLen() int {
	switch m.routeSub {
	case routeSubRulesets:
		if m.rulesets != nil {
			return len(m.rulesets.Items)
		}
	case routeSubServerRules:
		return len(m.serverRules)
	case routeSubCustomRules:
		return len(m.customRules)
	case routeSubOutbounds:
		return len(m.outbounds)
	}
	return 0
}

func (m Model) updateRouting(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "h", "left":
		m.routeSub = (m.routeSub - 1 + routeSubCount) % routeSubCount
		m.routeCursor = 0
		return m, nil
	case "l", "right":
		m.routeSub = (m.routeSub + 1) % routeSubCount
		m.routeCursor = 0
		return m, nil
	case "j", "down":
		m.routeCursor = moveCursor(m.routeCursor, 1, m.routeListLen())
		return m, nil
	case "k", "up":
		m.routeCursor = moveCursor(m.routeCursor, -1, m.routeListLen())
		return m, nil
	case "enter", "a":
		return m, m.openRoutingActionMenu()
	case "backspace", "delete":
		return m, m.confirmDeleteSelectedRouteItem()
	default:
		return m, nil
	}
}

func (m *Model) openRoutingActionMenu() tea.Cmd {
	var items []actionItem
	switch m.routeSub {
	case routeSubProfile:
		adLabel := "开启去广告"
		if m.rawState != nil && m.rawState.Routing.ClientProfile.BlockAds {
			adLabel = "关闭去广告"
		}
		finalLabel := "兜底改为直连"
		if m.rawState != nil && m.rawState.Routing.ClientProfile.FinalPolicy == "direct" {
			finalLabel = "兜底改为代理"
		}
		items = []actionItem{
			{Label: "切换分流预设", Desc: "极简 / 标准平衡 / 精细全分组", Value: "preset"},
			{Label: adLabel, Desc: "自动拦截常见广告域名", Value: "toggle_ads"},
			{Label: finalLabel, Desc: "切换未命中规则的默认走向", Value: "toggle_final"},
			{Label: "设置双栈输出与客户端 IPv6", Desc: "控制仅 v4 / 仅 v6 / 双栈分离节点", Value: "network"},
			{Label: "设置服务端出站 IP 策略", Desc: "偏好 IPv4 或 IPv6 解析出口", Value: "ip_strategy"},
			{Label: "设置纯 IPv6 兼容模式 (NAT64)", Desc: "帮助纯 IPv6 服务器访问 IPv4 网站", Value: "nat64"},
		}
	case routeSubRulesets:
		items = []actionItem{
			{Label: "立即同步规则集缓存", Desc: "更新本地规则文件", Value: "rs_sync"},
			{Label: "切换规则集源与镜像", Desc: "调整源仓库或 CDN 镜像", Value: "rs_provider"},
			{Label: "设置规则集自动刷新周期", Desc: "配置定时更新任务", Value: "rs_schedule"},
		}
	case routeSubServerRules:
		items = []actionItem{
			{Label: "新增服务端规则", Desc: "控制服务器内部出站分流", Value: "sr_add"},
		}
		if len(m.serverRules) > 0 {
			if len(m.serverRules) > 1 {
				items = append(items,
					actionItem{Label: "上移当前规则优先级", Desc: "让选中规则更早匹配", Value: "move_up"},
					actionItem{Label: "下移当前规则优先级", Desc: "让选中规则靠后匹配", Value: "move_down"},
				)
			}
			items = append(items, actionItem{Label: "删除当前服务端规则", Desc: "需安全确认", Value: "delete"})
		}
	case routeSubCustomRules:
		items = []actionItem{
			{Label: "新增自定义规则", Desc: "优先级高于内置预设", Value: "cr_add"},
		}
		if len(m.customRules) > 0 {
			if len(m.customRules) > 1 {
				items = append(items,
					actionItem{Label: "上移当前规则优先级", Desc: "让选中规则更早匹配", Value: "move_up"},
					actionItem{Label: "下移当前规则优先级", Desc: "让选中规则靠后匹配", Value: "move_down"},
				)
			}
			items = append(items, actionItem{Label: "删除当前自定义规则", Desc: "需安全确认", Value: "delete"})
		}
	case routeSubOutbounds:
		items = []actionItem{
			{Label: "添加外部出口", Desc: "仅显示所选协议必需字段", Value: "ob_add"},
		}
		if len(m.outbounds) > 0 {
			items = append(items, actionItem{Label: "删除当前外部出口", Desc: "需安全确认", Value: "delete"})
		}
	case routeSubTunnelWARP:
		warpToggle := "启用 WARP 出口"
		if m.rawState != nil && m.rawState.Routing.WARP.Enabled {
			warpToggle = "停用 WARP 出口"
		}
		cfToggle := "启用固定隧道"
		if m.rawState != nil && m.rawState.Tunnel.Cloudflared.Enabled {
			cfToggle = "停用固定隧道"
		}
		items = []actionItem{
			{Label: "配置 / 注册 WARP 出口", Desc: "自动注册设备或手动导入凭据", Value: "warp_cfg"},
			{Label: warpToggle, Desc: "快速开启或关闭 WARP 出站", Value: "warp_toggle"},
			{Label: "配置 Cloudflare 固定隧道", Desc: "内置支持，无需额外程序", Value: "cf_cfg"},
			{Label: cfToggle, Desc: "快速开启或关闭固定隧道", Value: "cf_toggle"},
		}
	}

	return m.openActionMenu(
		"分流与隧道 · "+routeSubLabels[m.routeSub],
		"选择要执行的分流或隧道操作",
		helpRouting,
		items,
		func(action string) tea.Cmd {
			switch action {
			case "preset":
				return m.openRoutePresetForm()
			case "toggle_ads":
				if m.rawState == nil {
					return nil
				}
				next := !m.rawState.Routing.ClientProfile.BlockAds
				label := "已关闭去广告"
				if next {
					label = "已开启去广告"
				}
				return m.runAction("正在切换去广告...", label, true, func(ctx context.Context) error {
					_, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{BlockAds: &next})
					return err
				})
			case "toggle_final":
				if m.rawState == nil {
					return nil
				}
				next := "direct"
				label := "兜底策略已切换为直连"
				if m.rawState.Routing.ClientProfile.FinalPolicy == "direct" {
					next = "proxy"
					label = "兜底策略已切换为代理"
				}
				return m.runAction("正在切换兜底策略...", label, true, func(ctx context.Context) error {
					_, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{FinalPolicy: &next})
					return err
				})
			case "network":
				return m.openServerNetworkForm()
			case "ip_strategy":
				return m.openIPStrategyForm()
			case "nat64":
				return m.openNAT64Form()
			case "rs_sync":
				return m.runLongAction(
					"正在同步规则集缓存…",
					"规则集缓存同步完成",
					[]string{"连接所选规则集镜像源", "下载并校验最新规则集文件", "刷新本地缓存状态"},
					true,
					func(ctx context.Context) error {
						_, err := m.svc.RouteRulesetSync(ctx, routing.SyncOptions{})
						return err
					},
				)
			case "rs_provider":
				return m.openRulesetProviderForm()
			case "rs_schedule":
				return m.openRulesetScheduleForm()
			case "sr_add":
				return m.openServerRuleAddForm()
			case "cr_add":
				return m.openCustomRuleAddForm()
			case "ob_add":
				return m.openOutboundAddForm()
			case "move_up":
				return m.moveSelectedRouteItem(-1)
			case "move_down":
				return m.moveSelectedRouteItem(1)
			case "delete":
				return m.confirmDeleteSelectedRouteItem()
			case "warp_cfg":
				return m.openWARPForm()
			case "warp_toggle":
				return m.toggleWARP()
			case "cf_cfg":
				return m.openCloudflaredForm()
			case "cf_toggle":
				return m.toggleCloudflared()
			default:
				return nil
			}
		},
	)
}

func (m *Model) confirmDeleteSelectedRouteItem() tea.Cmd {
	switch m.routeSub {
	case routeSubServerRules:
		if len(m.serverRules) == 0 {
			return nil
		}
		id := m.serverRules[safeIndex(m.routeCursor, len(m.serverRules))].ID
		return m.openConfirmDialog(
			"确认删除服务端规则 "+id+"？",
			"删除后会立即重新校验并应用服务端分流配置。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func() tea.Cmd {
				return m.runAction("正在删除服务端规则...", "已删除服务端规则 "+id, true, func(ctx context.Context) error {
					_, err := m.svc.RouteServerRuleDel(ctx, id)
					return err
				})
			},
		)
	case routeSubCustomRules:
		if len(m.customRules) == 0 {
			return nil
		}
		id := m.customRules[safeIndex(m.routeCursor, len(m.customRules))].ID
		return m.openConfirmDialog(
			"确认删除自定义规则 "+id+"？",
			"删除后会立即重新校验并生效。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func() tea.Cmd {
				return m.runAction("正在删除自定义规则...", "已删除自定义规则 "+id, true, func(ctx context.Context) error {
					_, err := m.svc.RouteCustomRuleDel(ctx, id)
					return err
				})
			},
		)
	case routeSubOutbounds:
		if len(m.outbounds) == 0 {
			return nil
		}
		tag := m.outbounds[safeIndex(m.routeCursor, len(m.outbounds))].Tag
		return m.openConfirmDialog(
			"确认删除外部出口 "+tag+"？",
			"删除后，引用该出口的规则可能无法正常工作。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func() tea.Cmd {
				return m.runAction("正在删除外部出口...", "已删除外部出口 "+tag, true, func(ctx context.Context) error {
					_, err := m.svc.RouteOutboundDel(ctx, tag)
					return err
				})
			},
		)
	default:
		return nil
	}
}

func (m *Model) openRoutePresetForm() tea.Cmd {
	preset := routing.PresetBalanced
	if m.rawState != nil && m.rawState.Routing.ClientProfile.Preset != "" {
		preset = m.rawState.Routing.ClientProfile.Preset
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "切换客户端分流预设",
			hint:   "保存后自动刷新订阅分流规则",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				return m.runAction("正在切换预设...", "已切换分流预设为 "+preset, true, func(ctx context.Context) error {
					_, err := m.svc.RoutePresetSet(ctx, service.RoutePresetSetOptions{Preset: preset})
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("分流预设").Options(
				huh.NewOption("极简（minimal）", routing.PresetMinimal),
				huh.NewOption("标准平衡（balanced · 含 AI / 流媒体）", routing.PresetBalanced),
				huh.NewOption("精细全分组（full）", routing.PresetFull),
			).Value(&preset),
		),
	)
	return m.openForm(af)
}

func (m *Model) openRulesetProviderForm() tea.Cmd {
	provider := "dustinwin"
	mirror := "github"
	customPrefix := ""
	srsTpl := ""
	mrsTpl := ""
	if m.rawState != nil {
		rs := m.rawState.Routing.Ruleset
		if rs.Provider != "" {
			provider = rs.Provider
		}
		if rs.Mirror != "" {
			mirror = rs.Mirror
		}
		customPrefix = rs.CustomMirrorPrefix
		srsTpl = rs.CustomTemplates.SRS
		mrsTpl = rs.CustomTemplates.MRS
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "规则集源与镜像配置",
			hint:   "Sing-box 与 Mihomo 保持同源规则集，避免分流行为不一致",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				return m.runAction("正在更新规则集源...", fmt.Sprintf("已切换规则集为 %s / %s", provider, mirror), true, func(ctx context.Context) error {
					_, err := m.svc.RouteRulesetSetProvider(ctx, service.RulesetProviderOptions{
						Provider:           &provider,
						Mirror:             &mirror,
						CustomMirrorPrefix: &customPrefix,
						SRSTemplate:        &srsTpl,
						MRSTemplate:        &mrsTpl,
					})
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("规则集源").Options(
				huh.NewOption("dustinwin（精选聚合）", "dustinwin"),
				huh.NewOption("metacubex（细粒度全量）", "metacubex"),
				huh.NewOption("custom（自定义模板）", "custom"),
			).Value(&provider),
			huh.NewSelect[string]().Title("下载镜像").Options(
				huh.NewOption("GitHub 直连", "github"),
				huh.NewOption("jsDelivr CDN", "jsdelivr"),
				huh.NewOption("本机订阅服务托管", "self-hosted"),
				huh.NewOption("自定义镜像前缀", "custom_url"),
			).Value(&mirror),
		),
		huh.NewGroup(
			huh.NewInput().Title("自定义镜像前缀").Value(&customPrefix),
		).WithHideFunc(func() bool {
			return mirror != "custom_url"
		}),
		huh.NewGroup(
			huh.NewInput().Title("自定义 SRS 模板 ({tag})").Value(&srsTpl),
			huh.NewInput().Title("自定义 MRS 模板 ({tag})").Value(&mrsTpl),
		).WithHideFunc(func() bool {
			return provider != "custom"
		}),
	)
	return m.openForm(af)
}

func (m *Model) openRulesetScheduleForm() tea.Cmd {
	enabled := true
	interval := "24h"
	if m.rawState != nil {
		sc := m.rawState.Routing.Ruleset.Schedule
		enabled = sc.Enabled
		if sc.Interval != "" {
			interval = sc.Interval
		}
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "规则集自动刷新周期",
			hint:   "自动写入系统定时器定期更新本地缓存",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				if !enabled {
					return m.runAction("正在关闭自动刷新...", "已禁用规则集定时刷新", true, func(ctx context.Context) error {
						_, err := m.svc.RouteRulesetScheduleDisable(ctx)
						return err
					})
				}
				return m.runAction("正在设置自动刷新...", "已更新规则集刷新周期 "+interval, true, func(ctx context.Context) error {
					_, err := m.svc.RouteRulesetScheduleSet(ctx, interval)
					return err
				})
			},
		},
		huh.NewGroup(
			newConfirmField("启用规则集自动刷新", "开启", "禁用", &enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title("刷新周期（如 12h / 24h / 7d）").Value(&interval).Validate(validateInterval),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) openIPStrategyForm() tea.Cmd {
	strategy := "prefer_ipv4"
	if m.rawState != nil && m.rawState.Routing.IPStrategy != "" {
		strategy = m.rawState.Routing.IPStrategy
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "服务端出站 IP 优先策略",
			hint:   "控制服务器访问外部网站时的地址偏好",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				return m.runAction("正在更新 IP 策略...", "IP 策略已更新为 "+strategy, true, func(ctx context.Context) error {
					_, err := m.svc.RouteIPStrategySet(ctx, strategy)
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("出站 IP 偏好").Options(
				huh.NewOption("优先 IPv4", "prefer_ipv4"),
				huh.NewOption("优先 IPv6", "prefer_ipv6"),
				huh.NewOption("仅使用 IPv4", "ipv4_only"),
				huh.NewOption("仅使用 IPv6", "ipv6_only"),
			).Value(&strategy),
		),
	)
	return m.openForm(af)
}

func (m *Model) openNAT64Form() tea.Cmd {
	enabled := false
	dns := ""
	if m.rawState != nil {
		enabled = m.rawState.Server.NAT64Enabled
		dns = m.rawState.Server.NAT64DNS
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "纯 IPv6 兼容模式 (NAT64 / DNS64)",
			hint:   "帮助纯 IPv6 服务器正常访问仅支持 IPv4 的目标网站",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				label := "已关闭纯 IPv6 兼容模式"
				if enabled {
					label = "已开启纯 IPv6 兼容模式"
					if strings.TrimSpace(dns) != "" {
						label += " (" + strings.TrimSpace(dns) + ")"
					}
				}
				return m.runAction("正在更新兼容模式...", label, true, func(ctx context.Context) error {
					_, err := m.svc.SetNAT64(ctx, enabled, strings.TrimSpace(dns))
					return err
				})
			},
		},
		huh.NewGroup(
			newConfirmField("开启纯 IPv6 兼容模式 (NAT64)", "开启", "关闭", &enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title("自定义 DNS64 地址（留空使用默认 2a00:1098:2b::1）").Value(&dns),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) openServerRuleAddForm() tea.Cmd {
	id := ""
	name := ""
	outbound := "warp"
	rulesets := ""
	domains := ""
	cidrs := ""
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "添加服务端出站规则",
			hint:   "至少填写规则集、域名或 IP 网段中的一项",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				rule := state.ServerRule{
					ID:       strings.TrimSpace(id),
					Name:     strings.TrimSpace(name),
					Outbound: strings.TrimSpace(outbound),
					RuleSets: splitCSV(rulesets),
					Domains:  splitCSV(domains),
					IPCIDRs:  splitCSV(cidrs),
					Enabled:  true,
				}
				return m.runAction("正在添加服务端规则...", "已添加服务端规则 "+rule.ID, true, func(ctx context.Context) error {
					_, err := m.svc.RouteServerRuleAdd(ctx, rule)
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称（选填）").Value(&name),
			huh.NewInput().Title("目标出口（direct / warp / block / 外部出口标签）").Value(&outbound).Validate(validateNonEmpty("目标出口")),
			huh.NewInput().Title("规则集（逗号分隔）").Value(&rulesets),
			huh.NewInput().Title("域名（逗号分隔）").Value(&domains),
			huh.NewInput().Title("IP 网段（逗号分隔）").Value(&cidrs),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCustomRuleAddForm() tea.Cmd {
	id := ""
	name := ""
	scope := routing.ScopeBoth
	outbound := "proxy"
	rulesets := ""
	domains := ""
	cidrs := ""
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "添加高优先级自定义规则",
			hint:   "将优先于默认分流预设生效",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				rule := state.CustomRule{
					ID:       strings.TrimSpace(id),
					Name:     strings.TrimSpace(name),
					Scope:    scope,
					Outbound: strings.TrimSpace(outbound),
					RuleSets: splitCSV(rulesets),
					Domains:  splitCSV(domains),
					IPCIDRs:  splitCSV(cidrs),
					Enabled:  true,
				}
				return m.runAction("正在添加自定义规则...", "已添加自定义规则 "+rule.ID, true, func(ctx context.Context) error {
					_, err := m.svc.RouteCustomRuleAdd(ctx, rule)
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称（选填）").Value(&name),
			huh.NewSelect[string]().Title("生效范围").Options(
				huh.NewOption("服务端与客户端均生效", routing.ScopeBoth),
				huh.NewOption("仅服务端生效", routing.ScopeServer),
				huh.NewOption("仅客户端生效", routing.ScopeClient),
			).Value(&scope),
			huh.NewInput().Title("目标出口").Value(&outbound).Validate(validateNonEmpty("目标出口")),
			huh.NewInput().Title("规则集（逗号分隔）").Value(&rulesets),
			huh.NewInput().Title("域名（逗号分隔）").Value(&domains),
			huh.NewInput().Title("IP 网段（逗号分隔）").Value(&cidrs),
		),
	)
	return m.openForm(af)
}

func (m *Model) openServerNetworkForm() tea.Cmd {
	outputMode := ""
	clientIPv6 := true
	applyNow := false
	if m.rawState != nil {
		outputMode = m.rawState.Server.OutputIPMode
		if m.rawState.Server.ClientIPv6 != nil {
			clientIPv6 = *m.rawState.Server.ClientIPv6
		}
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "节点 IP 输出方式与客户端 IPv6",
			hint:   "双栈分离会在支持 IPv4 与 IPv6 的服务器上分别生成两份节点",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				return m.runAction("正在更新网络输出配置...", "已更新节点 IP 输出方式与客户端 IPv6 设置", true, func(ctx context.Context) error {
					_, err := m.svc.ServerNetworkSet(ctx, service.ServerNetworkOptions{
						OutputIPMode: &outputMode,
						ClientIPv6:   &clientIPv6,
						Apply:        applyNow,
					})
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("节点 IP 输出方式").Options(
				huh.NewOption("跟随系统默认偏好", ""),
				huh.NewOption("仅 IPv4", "v4"),
				huh.NewOption("仅 IPv6", "v6"),
				huh.NewOption("双栈分离（同时生成 v4 与 v6）", "both"),
			).Value(&outputMode),
			newConfirmField("客户端启用 IPv6", "启用", "禁用", &clientIPv6),
			newConfirmField("保存后立即重载服务端配置？", "立即重载", "稍后生效", &applyNow),
		),
	)
	return m.openForm(af)
}

func (m *Model) openOutboundAddForm() tea.Cmd {
	tag := ""
	obType := "socks"
	server := ""
	portStr := "1080"
	detour := ""
	user := ""
	pass := ""
	uuid := ""
	method := ""
	sni := ""
	verifyTLS := true
	publicKey := ""
	shortID := ""
	flow := ""
	obfsType := ""
	obfsPass := ""
	wgPrivKey := ""
	wgPeerPubKey := ""
	wgLocalAddrs := ""
	wgAllowedIPs := ""
	wgPSK := ""
	wgMTU := "1280"
	wgReserved := "0,0,0"

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "添加外部自定义出口",
			hint:   "选择出口类型后，仅会展示该协议必需的参数",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				port, _ := strconv.Atoi(strings.TrimSpace(portStr))
				ob := state.ExternalOutbound{
					Tag:        strings.TrimSpace(tag),
					Type:       obType,
					Server:     strings.TrimSpace(server),
					ServerPort: port,
					Username:   strings.TrimSpace(user),
					Password:   pass,
					Detour:     strings.TrimSpace(detour),
				}
				opts := map[string]any{}
				switch obType {
				case "wireguard":
					if pk := strings.TrimSpace(wgPrivKey); pk != "" {
						opts["private_key"] = pk
					}
					if pub := strings.TrimSpace(wgPeerPubKey); pub != "" {
						opts["peer_public_key"] = pub
					}
					if addrs := splitCSV(wgLocalAddrs); len(addrs) > 0 {
						opts["local_address"] = addrs
					}
					if allowed := splitCSV(wgAllowedIPs); len(allowed) > 0 {
						opts["allowed_ips"] = allowed
					}
					if psk := strings.TrimSpace(wgPSK); psk != "" {
						opts["preshared_key"] = psk
					}
					if mtuVal, err := strconv.Atoi(strings.TrimSpace(wgMTU)); err == nil && mtuVal > 0 {
						opts["mtu"] = mtuVal
					}
					if resTriple, err := parseReservedTriple(wgReserved); err == nil {
						opts["reserved"] = []int{resTriple[0], resTriple[1], resTriple[2]}
					} else {
						m.setNotice(noticeErr, err.Error())
						return m.clearNoticeLater()
					}
				case "vless":
					if v := strings.TrimSpace(uuid); v != "" {
						opts["uuid"] = v
					}
					if v := strings.TrimSpace(flow); v != "" {
						opts["flow"] = v
					}
					if v := strings.TrimSpace(sni); v != "" {
						opts["sni"] = v
					}
					if !verifyTLS {
						opts["insecure"] = true
					}
					if v := strings.TrimSpace(publicKey); v != "" {
						opts["reality_public_key"] = v
					}
					if v := strings.TrimSpace(shortID); v != "" {
						opts["reality_short_id"] = v
					}
				case "hysteria2":
					if v := strings.TrimSpace(sni); v != "" {
						opts["sni"] = v
					}
					if !verifyTLS {
						opts["insecure"] = true
					}
					if v := strings.TrimSpace(obfsType); v != "" {
						opts["obfs_type"] = v
					}
					if obfsPass != "" {
						opts["obfs_password"] = obfsPass
					}
				case "anytls":
					if v := strings.TrimSpace(sni); v != "" {
						opts["sni"] = v
					}
					if !verifyTLS {
						opts["insecure"] = true
					}
				case "shadowsocks":
					if v := strings.TrimSpace(method); v != "" {
						opts["method"] = v
					}
				}
				if len(opts) > 0 {
					ob.Options = opts
				}
				return m.runAction("正在添加外部出口...", "已添加外部出口 "+ob.Tag, true, func(ctx context.Context) error {
					_, err := m.svc.RouteOutboundAdd(ctx, ob)
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewInput().Title("出口名称标签").Value(&tag).Validate(validateNonEmpty("出口标签")),
			huh.NewSelect[string]().Title("出口协议类型").Options(
				huh.NewOption("SOCKS5", "socks"),
				huh.NewOption("HTTP", "http"),
				huh.NewOption("WireGuard", "wireguard"),
				huh.NewOption("VLESS", "vless"),
				huh.NewOption("Hysteria-2", "hysteria2"),
				huh.NewOption("AnyTLS", "anytls"),
				huh.NewOption("Shadowsocks", "shadowsocks"),
			).Value(&obType),
			huh.NewInput().Title("服务器地址").Value(&server).Validate(validateNonEmpty("服务器地址")),
			huh.NewInput().Title("端口").Value(&portStr).Validate(validateRequiredPort),
			huh.NewInput().Title("前置出口标签（选填，用于链式转发）").Value(&detour),
		).Title("第 1 步 · 基础连接信息"),
		huh.NewGroup(
			huh.NewInput().Title("用户名（选填）").Value(&user),
			huh.NewInput().Title("密码（选填）").EchoMode(huh.EchoModePassword).Value(&pass),
		).Title("第 2 步 · SOCKS/HTTP 认证").WithHideFunc(func() bool {
			return obType != "socks" && obType != "http"
		}),
		huh.NewGroup(
			huh.NewInput().Title("私钥 (Private Key)").EchoMode(huh.EchoModePassword).Value(&wgPrivKey),
			huh.NewInput().Title("对端公钥 (Peer Public Key)").Value(&wgPeerPubKey),
			huh.NewInput().Title("本地内网地址（CIDR 逗号分隔）").Placeholder("172.16.0.2/32,fd00::2/128").Value(&wgLocalAddrs),
			huh.NewInput().Title("允许路由网段（选填，默认全路由）").Placeholder("0.0.0.0/0,::/0").Value(&wgAllowedIPs),
			huh.NewInput().Title("预共享密钥（选填）").EchoMode(huh.EchoModePassword).Value(&wgPSK),
			huh.NewInput().Title("MTU（选填）").Value(&wgMTU).Validate(validateOptionalInt("MTU", 1)),
			huh.NewInput().Title("Reserved（选填，如 0,0,0）").Value(&wgReserved),
		).Title("第 2 步 · WireGuard 参数").WithHideFunc(func() bool {
			return obType != "wireguard"
		}),
		huh.NewGroup(
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
			huh.NewInput().Title("流控 Flow（选填，如 xtls-rprx-vision）").Value(&flow),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
			huh.NewInput().Title("Reality 公钥（选填）").Value(&publicKey),
			huh.NewInput().Title("Reality Short ID（选填）").Value(&shortID),
		).Title("第 2 步 · VLESS 参数").WithHideFunc(func() bool {
			return obType != "vless"
		}),
		huh.NewGroup(
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&pass),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
			huh.NewInput().Title("混淆类型（选填）").Value(&obfsType),
			huh.NewInput().Title("混淆密码（选填）").EchoMode(huh.EchoModePassword).Value(&obfsPass),
		).Title("第 2 步 · Hysteria-2 参数").WithHideFunc(func() bool {
			return obType != "hysteria2"
		}),
		huh.NewGroup(
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&pass),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
		).Title("第 2 步 · AnyTLS 参数").WithHideFunc(func() bool {
			return obType != "anytls"
		}),
		huh.NewGroup(
			huh.NewInput().Title("加密方法").Value(&method),
			huh.NewInput().Title("连接密码").EchoMode(huh.EchoModePassword).Value(&pass),
		).Title("第 2 步 · Shadowsocks 参数").WithHideFunc(func() bool {
			return obType != "shadowsocks"
		}),
	)
	return m.openForm(af)
}

func (m *Model) openWARPForm() tea.Cmd {
	mode := "register"
	privKey := ""
	localV4 := ""
	localV6 := ""
	endpoint := "162.159.192.1:2408"
	reserved := "0,0,0"

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "WARP 出口配置",
			hint:   "自动注册免输入；仅手动导入时才会显示凭据输入框",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				if mode == "register" {
					return m.runAction("正在注册 WARP 设备...", "WARP 设备注册并生效完成", true, func(ctx context.Context) error {
						_, err := m.svc.RouteWARPRegister(ctx, routing.WARPRegisterOptions{})
						return err
					})
				}
				resTriple, err := parseReservedTriple(reserved)
				if err != nil {
					m.setNotice(noticeErr, err.Error())
					return m.clearNoticeLater()
				}
				return m.runAction("正在导入 WARP 凭据...", "WARP 凭据已导入并生效", true, func(ctx context.Context) error {
					_, err := m.svc.RouteWARPImport(ctx, service.WARPImportOptions{
						PrivateKey: strings.TrimSpace(privKey),
						LocalV4:    strings.TrimSpace(localV4),
						LocalV6:    strings.TrimSpace(localV6),
						Endpoint:   strings.TrimSpace(endpoint),
						Reserved:   resTriple,
					})
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("操作方式").Options(
				huh.NewOption("自动注册新设备（推荐）", "register"),
				huh.NewOption("手动导入自有凭据", "import"),
			).Value(&mode),
		),
		huh.NewGroup(
			huh.NewInput().Title("私钥 (Private Key)").EchoMode(huh.EchoModePassword).Value(&privKey),
			huh.NewInput().Title("本地 IPv4 地址").Value(&localV4),
			huh.NewInput().Title("本地 IPv6 地址").Value(&localV6),
			huh.NewInput().Title("接入地址 (Endpoint)").Value(&endpoint),
			huh.NewInput().Title("Reserved（3 个逗号分隔整数）").Value(&reserved),
		).Title("手动导入凭据").WithHideFunc(func() bool {
			return mode != "import"
		}),
	)
	return m.openForm(af)
}

func (m *Model) toggleWARP() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	if m.rawState.Routing.WARP.Enabled {
		return m.runAction("正在停用 WARP...", "已停用 WARP 出口", true, func(ctx context.Context) error {
			_, err := m.svc.RouteWARPDisable(ctx)
			return err
		})
	}
	return m.runAction("正在启用 WARP...", "已启用 WARP 出口", true, func(ctx context.Context) error {
		_, err := m.svc.RouteWARPEnable(ctx)
		return err
	})
}

func (m *Model) openCloudflaredForm() tea.Cmd {
	enabled := false
	token := ""
	domain := ""
	proto := "auto"
	pq := true
	cdnAddr := "cloudflare-ech.com"
	cdnAddrs := ""
	if m.rawState != nil {
		cf := m.rawState.Tunnel.Cloudflared
		enabled = cf.Enabled
		token = cf.Token
		domain = cf.Domain
		if cf.Protocol != "" {
			proto = cf.Protocol
		}
		pq = cf.PostQuantum
		if cf.CDNAddress != "" {
			cdnAddr = cf.CDNAddress
		}
		cdnAddrs = strings.Join(cf.CDNAddresses, ",")
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "Cloudflare 固定隧道配置",
			hint:   "内置原生支持，无需安装额外二进制程序",
			helpID: helpFormRouting,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				addrList := splitCSV(cdnAddrs)
				return m.runAction("正在保存固定隧道配置...", "固定隧道配置已更新", true, func(ctx context.Context) error {
					_, err := m.svc.TunnelCloudflaredSet(ctx, service.CloudflaredSetOptions{
						Enabled:      &enabled,
						Token:        &token,
						Domain:       &domain,
						Protocol:     &proto,
						PostQuantum:  &pq,
						CDNAddress:   &cdnAddr,
						CDNAddresses: &addrList,
					})
					return err
				})
			},
		},
		huh.NewGroup(
			newConfirmField("启用 Cloudflare 固定隧道", "开启", "关闭", &enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title("隧道令牌 (Tunnel Token)").EchoMode(huh.EchoModePassword).Value(&token),
			huh.NewInput().Title("绑定域名").Value(&domain),
			huh.NewSelect[string]().Title("传输协议").Options(
				huh.NewOption("自动选择", "auto"),
				huh.NewOption("QUIC", "quic"),
				huh.NewOption("HTTP/2", "http2"),
			).Value(&proto),
			newConfirmField("启用抗量子加密", "开启", "关闭", &pq),
			huh.NewInput().Title("CDN 优选地址（单地址）").Value(&cdnAddr),
			huh.NewInput().Title("CDN 多优选地址（逗号分隔，留空清空）").Value(&cdnAddrs),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) toggleCloudflared() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	if m.rawState.Tunnel.Cloudflared.Enabled {
		return m.runAction("正在停用固定隧道...", "已停用固定隧道", true, func(ctx context.Context) error {
			_, err := m.svc.TunnelCloudflaredDisable(ctx)
			return err
		})
	}
	return m.runAction("正在启用固定隧道...", "已启用固定隧道", true, func(ctx context.Context) error {
		_, err := m.svc.TunnelCloudflaredEnable(ctx)
		return err
	})
}

func (m *Model) moveSelectedRouteItem(delta int) tea.Cmd {
	switch m.routeSub {
	case routeSubServerRules:
		if len(m.serverRules) < 2 {
			return nil
		}
		idx := safeIndex(m.routeCursor, len(m.serverRules))
		next := moveCursor(idx, delta, len(m.serverRules))
		if next == idx {
			return nil
		}
		id := m.serverRules[idx].ID
		m.routeCursor = next
		return m.runAction("正在调整优先级...", "已调整服务端规则顺序", true, func(ctx context.Context) error {
			_, err := m.svc.RouteServerRuleMove(ctx, id, next)
			return err
		})
	case routeSubCustomRules:
		if len(m.customRules) < 2 {
			return nil
		}
		idx := safeIndex(m.routeCursor, len(m.customRules))
		next := moveCursor(idx, delta, len(m.customRules))
		if next == idx {
			return nil
		}
		id := m.customRules[idx].ID
		m.routeCursor = next
		return m.runAction("正在调整优先级...", "已调整自定义规则顺序", true, func(ctx context.Context) error {
			_, err := m.svc.RouteCustomRuleMove(ctx, id, next)
			return err
		})
	default:
		return nil
	}
}

func (m Model) renderRouting(w int) string {
	tabs := make([]string, 0, routeSubCount)
	for i := range routeSubCount {
		var pill string
		if i == m.routeSub {
			pill = m.theme.subActive.Render(routeSubLabels[i])
		} else {
			pill = m.theme.subIdle.Render(routeSubLabels[i])
		}
		tabs = append(tabs, m.zones.mark(fmt.Sprintf("route:sub:%d", i), pill))
	}
	menuBtn := m.zones.mark("route:menu", m.theme.uiButton("[ 快捷操作 (a) ]", false))
	tabsLine := strings.Join(tabs, " ")
	var subBar string
	if lipgloss.Width(tabsLine)+2+lipgloss.Width(menuBtn) <= w {
		subBar = tabsLine + "  " + menuBtn
	} else {
		subBar = truncateVisual(tabsLine, w) + "\n" + menuBtn
	}

	var body string
	switch m.routeSub {
	case routeSubProfile:
		body = m.renderRouteProfile(w)
	case routeSubRulesets:
		body = m.renderRouteRulesets(w)
	case routeSubServerRules:
		body = m.renderRouteServerRules(w)
	case routeSubCustomRules:
		body = m.renderRouteCustomRules(w)
	case routeSubOutbounds:
		body = m.renderRouteOutbounds(w)
	case routeSubTunnelWARP:
		body = m.renderRouteTunnelWARP(w)
	}
	return subBar + "\n" + body
}

func (m Model) renderRouteProfile(w int) string {
	preset, finalPolicy, ipStrat, nat64DNS, outputMode := "-", "-", "-", "-", "-"
	blockAds, nat64On, clientIPv6 := false, false, true
	if m.rawState != nil {
		preset = orDash(m.rawState.Routing.ClientProfile.Preset)
		blockAds = m.rawState.Routing.ClientProfile.BlockAds
		finalPolicy = orDash(m.rawState.Routing.ClientProfile.FinalPolicy)
		ipStrat = orDash(m.rawState.Routing.IPStrategy)
		nat64On = m.rawState.Server.NAT64Enabled
		nat64DNS = orDash(m.rawState.Server.NAT64DNS)
		if m.rawState.Server.OutputIPMode != "" {
			outputMode = m.rawState.Server.OutputIPMode
		} else {
			outputMode = orDash(m.rawState.Server.PreferOutputIP) + "（跟随默认）"
		}
		if m.rawState.Server.ClientIPv6 != nil {
			clientIPv6 = *m.rawState.Server.ClientIPv6
		}
	}
	nat64Line := boolText(m.theme, nat64On, "已启用", "已禁用")
	if nat64On {
		nat64Line += " (" + nat64DNS + ")"
	}
	lines := []string{
		m.theme.kv("当前预设", m.theme.accent.Render(preset)),
		m.theme.kv("去广告", boolText(m.theme, blockAds, "已启用", "已禁用")),
		m.theme.kv("兜底策略", finalPolicyLabel(finalPolicy)),
		m.theme.kv("节点 IP 输出方式", outputMode),
		m.theme.kv("客户端启用 IPv6", boolText(m.theme, clientIPv6, "已启用", "已禁用")),
		m.theme.kv("服务端 IP 偏好", ipStrat),
		m.theme.kv("纯 IPv6 兼容模式", nat64Line),
		"",
		m.theme.tableHead.Render("可用预设档位:"),
	}
	for _, p := range m.presets {
		marker := "  "
		if p.Name == preset {
			marker = "● "
		}
		lines = append(lines, marker+padVisualRight(p.Name, 12)+" "+p.Description+fmt.Sprintf("（%d 组）", len(p.Groups)))
	}
	lines = append(lines, "", m.theme.muted.Render("按 Enter 或 a 打开分流预设与网络策略操作菜单"))
	return m.theme.renderCard("客户端分流档案与网络策略", strings.Join(lines, "\n"), w, true)
}

func finalPolicyLabel(v string) string {
	switch v {
	case "direct":
		return "直连 (direct)"
	case "proxy":
		return "代理 (proxy)"
	default:
		return orDash(v)
	}
}

func (m Model) renderRouteRulesets(w int) string {
	if m.rulesets == nil {
		return m.theme.renderCard("规则集中心", m.theme.muted.Render("暂无规则集信息，请按 r 刷新。"), w, true)
	}
	cfg := m.rulesets.Config
	meta := strings.Join([]string{
		m.theme.kv("规则集源", orDash(cfg.Provider)),
		m.theme.kv("下载镜像", orDash(cfg.Mirror)),
		m.theme.kv("缓存目录", orDash(cfg.CacheDir)),
		m.theme.kv("自动刷新", fmt.Sprintf("%s（%s）", boolText(m.theme, cfg.Schedule.Enabled, "已启用", "已禁用"), orDash(cfg.Schedule.Interval))),
	}, "\n")

	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("规则集名", 18) + " " +
		padVisualRight("类型", 8) + " " +
		padVisualRight("来源", 12) + " " +
		padVisualRight("SRS 缓存", 9) + " " +
		padVisualRight("MRS 缓存", 9) + " " +
		"回退源")}
	for i, it := range m.rulesets.Items {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		srs := boolBadge(m.theme, it.SRSCached, "已缓存", "未缓存")
		mrs := boolBadge(m.theme, it.MRSCached, "已缓存", "未缓存")
		row := prefix +
			padVisualRight(truncateVisual(it.Name, 18), 18) + " " +
			padVisualRight(orDash(it.Kind), 8) + " " +
			padVisualRight(orDash(it.Provider), 12) + " " +
			padVisualRight(srs, 9) + " " +
			padVisualRight(mrs, 9) + " " +
			orDash(it.FallbackProvider)
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	return m.theme.renderCard("规则集设置（单击切子页/选行 · 双击/a 同步或切换镜像源）", meta, w, false) + "\n" +
		m.theme.renderCard("规则集本地缓存状态", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteServerRules(w int) string {
	if len(m.serverRules) == 0 {
		return m.theme.renderCard("服务端出站分流规则", m.theme.muted.Render("暂无服务端规则 — 按 Enter 或 a 新增规则。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("ID", 14) + " " +
		padVisualRight("名称", 16) + " " +
		padVisualRight("出口", 12) + " " +
		"匹配条件")}
	for i, r := range m.serverRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("规则集=%v 域名=%v IP=%v", r.RuleSets, r.Domains, r.IPCIDRs)
		row := prefix +
			padVisualRight(truncateVisual(r.ID, 14), 14) + " " +
			padVisualRight(truncateVisual(orDash(r.Name), 16), 16) + " " +
			padVisualRight(truncateVisual(r.Outbound, 12), 12) + " " +
			cond
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	return m.theme.renderCard("服务端出站分流规则（双击/a 新增与排序 · Del 安全删除）", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteCustomRules(w int) string {
	if len(m.customRules) == 0 {
		return m.theme.renderCard("高优先级自定义规则", m.theme.muted.Render("暂无自定义规则 — 按 Enter 或 a 新增规则。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("ID", 14) + " " +
		padVisualRight("范围", 8) + " " +
		padVisualRight("出口", 12) + " " +
		"匹配条件")}
	for i, r := range m.customRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("规则集=%v 域名=%v IP=%v", r.RuleSets, r.Domains, r.IPCIDRs)
		row := prefix +
			padVisualRight(truncateVisual(r.ID, 14), 14) + " " +
			padVisualRight(r.Scope, 8) + " " +
			padVisualRight(truncateVisual(r.Outbound, 12), 12) + " " +
			cond
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	return m.theme.renderCard("高优先级自定义规则（双击/a 新增与排序 · Del 安全删除）", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteOutbounds(w int) string {
	if len(m.outbounds) == 0 {
		return m.theme.renderCard("外部自定义出口", m.theme.muted.Render("暂无外部出口 — 按 Enter 或 a 添加 SOCKS / WireGuard / VLESS 等出口。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("标签", 14) + " " +
		padVisualRight("类型", 12) + " " +
		padVisualRight("服务器地址", 22) + " " +
		padVisualRight("端口", 6) + " " +
		"前置出口")}
	for i, ob := range m.outbounds {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		row := prefix +
			padVisualRight(truncateVisual(ob.Tag, 14), 14) + " " +
			padVisualRight(ob.Type, 12) + " " +
			padVisualRight(truncateVisual(ob.Server, 22), 22) + " " +
			padVisualRight(strconv.Itoa(ob.ServerPort), 6) + " " +
			orDash(ob.Detour)
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	return m.theme.renderCard("外部自定义出口（双击/a 新增 · Del 安全删除）", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteTunnelWARP(w int) string {
	warpBody := m.theme.muted.Render("未加载 WARP 状态")
	cfBody := m.theme.muted.Render("未加载固定隧道状态")
	if m.rawState != nil {
		wp := m.rawState.Routing.WARP
		warpBody = strings.Join([]string{
			m.theme.kv("状态", boolBadge(m.theme, wp.Enabled, "已启用", "已禁用")),
			m.theme.kv("接入地址", orDash(wp.Endpoint)),
			m.theme.kv("本地 IPv4 / IPv6", fmt.Sprintf("%s / %s", orDash(wp.LocalV4), orDash(wp.LocalV6))),
			m.theme.kv("Reserved", fmt.Sprintf("%v", wp.Reserved)),
		}, "\n")
		cf := m.rawState.Tunnel.Cloudflared
		cfBody = strings.Join([]string{
			m.theme.kv("状态", boolBadge(m.theme, cf.Enabled, "已启用", "已禁用")),
			m.theme.kv("绑定域名", orDash(cf.Domain)),
			m.theme.kv("协议 / 抗量子", fmt.Sprintf("%s / %s", orDash(cf.Protocol), boolLabel(cf.PostQuantum))),
			m.theme.kv("CDN 优选地址", orDash(cf.CDNAddress)),
			m.theme.kv("CDN 多优选", orDash(strings.Join(cf.CDNAddresses, ", "))),
		}, "\n")
	}
	return m.theme.renderCard("WARP 出口（按 Enter/a 注册、导入或启停）", warpBody, w, true) + "\n" +
		m.theme.renderCard("Cloudflare 固定隧道（按 Enter/a 配置或启停）", cfBody, w, false)
}
