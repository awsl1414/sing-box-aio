package tui

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const cloudflaredBackendWarning = "需同时启用 VMess-WS 或 VLESS-HTTPUpgrade+ECH 才会输出客户端隧道节点"

// validRuleOutboundOptions 严格对齐 routing.IsValidOutbound，生成指定作用域下的合法出口选项。
func validRuleOutboundOptions(st *state.State, scope string) []huh.Option[string] {
	opts := []huh.Option[string]{
		huh.NewOption("直连 (direct)", routing.OutboundDirect),
		huh.NewOption("拦截 (block)", routing.OutboundBlock),
		huh.NewOption("拒绝 (reject)", routing.OutboundReject),
	}
	seen := map[string]bool{
		routing.OutboundDirect: true,
		routing.OutboundBlock:  true,
		routing.OutboundReject: true,
	}
	switch scope {
	case routing.ScopeServer:
		if st != nil && st.Routing.WARP.Enabled {
			opts = append(opts, huh.NewOption("WARP (warp)", routing.OutboundWARP))
			seen[routing.OutboundWARP] = true
		}
		if st != nil {
			for _, ob := range st.Routing.ExternalOutbounds {
				tag := strings.TrimSpace(ob.Tag)
				if tag == "" || seen[tag] {
					continue
				}
				seen[tag] = true
				opts = append(opts, huh.NewOption(fmt.Sprintf("%s（外部出口）", tag), tag))
			}
		}
	case routing.ScopeClient:
		opts = append(opts, huh.NewOption("代理 (proxy)", routing.OutboundProxy))
		seen[routing.OutboundProxy] = true
		preset := routing.PresetBalanced
		blockAds := false
		if st != nil {
			if st.Routing.ClientProfile.Preset != "" {
				preset = st.Routing.ClientProfile.Preset
			}
			blockAds = st.Routing.ClientProfile.BlockAds
		}
		for _, g := range routing.PresetRules(preset, blockAds) {
			if g.Action == "fakeip_filter" || g.Name == "private" {
				continue
			}
			ob := strings.TrimSpace(g.Outbound)
			if ob == "" || seen[ob] {
				continue
			}
			seen[ob] = true
			opts = append(opts, huh.NewOption(ob, ob))
		}
	}
	return opts
}

func hasCloudflaredBackend(st *state.State) bool {
	return st != nil && (st.Protocols.VMessWS.Enabled || st.Protocols.VLESSHTTPUpgradeECH.Enabled)
}

func cloudflaredPostQuantumForSubmit(proto string, pq bool) bool {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "http2", "h2mux":
		return false
	default:
		return pq
	}
}

func validateWARPEndpointInput(raw string) error {
	ep := strings.TrimSpace(raw)
	if ep == "" {
		return fmt.Errorf("接入地址 (Endpoint) 不能为空")
	}
	host, portStr, err := net.SplitHostPort(ep)
	if err != nil {
		return fmt.Errorf("接入地址必须为 host:port 格式")
	}
	if strings.TrimSpace(host) == "" {
		return fmt.Errorf("接入地址主机名不能为空")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("接入地址端口必须为 1..65535 的整数（不可为 0）")
	}
	return nil
}

func validateWARPManualImport(privKey, localV4, localV6, endpoint string) error {
	if strings.TrimSpace(privKey) == "" {
		return fmt.Errorf("WARP 私钥不能为空")
	}
	if strings.TrimSpace(localV4) == "" && strings.TrimSpace(localV6) == "" {
		return fmt.Errorf("至少填写一个本地 IP（LocalV4 或 LocalV6）")
	}
	if err := validateWARPEndpointInput(endpoint); err != nil {
		return err
	}
	return nil
}

var routeSubLabels = [routeSubCount]string{
	"分流档位",
	"规则集",
	"服务端规则",
	"自定义规则",
	"外部出口",
	"WARP/隧道",
}

var routeSubShortLabels = [routeSubCount]string{
	"档位",
	"规则集",
	"服务端",
	"自定义",
	"出口",
	"隧道",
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
		m.pageScroll[m.activeTab] = 0
		m.syncViewports()
		return m, nil
	case "l", "right":
		m.routeSub = (m.routeSub + 1) % routeSubCount
		m.routeCursor = 0
		m.pageScroll[m.activeTab] = 0
		m.syncViewports()
		return m, nil
	case "j", "down":
		m.routeCursor = moveCursor(m.routeCursor, 1, m.routeListLen())
		return m, nil
	case "k", "up":
		m.routeCursor = moveCursor(m.routeCursor, -1, m.routeListLen())
		return m, nil
	case "enter", "a":
		return m, m.openRoutingActionMenu()
	case "n":
		if m.routeSub == routeSubServerRules || m.routeSub == routeSubCustomRules || m.routeSub == routeSubOutbounds {
			return m, m.openAddRouteItemForm()
		}
		return m, nil
	case "backspace", "delete":
		return m, m.confirmDeleteSelectedRouteItem()
	default:
		return m, nil
	}
}

func (m *Model) toggleRouteAdblock() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	next := !m.rawState.Routing.ClientProfile.BlockAds
	label := "已关闭去广告"
	if next {
		label = "已开启去广告"
	}
	return m.runActionWarnings("正在切换去广告...", label, true, func(ctx context.Context) ([]string, error) {
		res, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{BlockAds: &next})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, nil
		}
		return res.Warnings, nil
	})
}

func (m *Model) toggleRouteFinalPolicy() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	next := "direct"
	label := "兜底策略已切换为直连"
	if m.rawState.Routing.ClientProfile.FinalPolicy == "direct" {
		next = "proxy"
		label = "兜底策略已切换为代理"
	}
	return m.runActionWarnings("正在切换兜底策略...", label, true, func(ctx context.Context) ([]string, error) {
		res, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{FinalPolicy: &next})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, nil
		}
		return res.Warnings, nil
	})
}

func (m *Model) runRulesetSync() tea.Cmd {
	return m.runRulesetSyncWithOptions(routing.SyncOptions{})
}

func (m *Model) runRulesetSyncWithOptions(opts routing.SyncOptions) tea.Cmd {
	label := "正在同步规则集缓存…"
	done := "规则集缓存同步完成"
	if opts.Force {
		label = "正在强制重新同步规则集缓存…"
		done = "规则集缓存强制同步完成"
	}
	tick := m.beginWrite(label, []string{"连接所选规则集镜像源", "下载并校验最新规则集文件", "刷新本地缓存状态"})
	work := func() tea.Msg {
		res, err := m.svc.RouteRulesetSync(context.Background(), opts)
		if err != nil {
			return actionDoneMsg{summary: done, kind: noticeErr, refresh: true, err: err}
		}
		var warnings []string
		if res != nil && res.Apply != nil {
			warnings = res.Apply.Warnings
		}
		text, kind, persistent := joinActionWarnings(done, warnings)
		return actionDoneMsg{
			summary:    text,
			kind:       kind,
			refresh:    true,
			persistent: persistent,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) openAddRouteItemForm() tea.Cmd {
	switch m.routeSub {
	case routeSubServerRules:
		return m.openServerRuleAddForm()
	case routeSubCustomRules:
		return m.openCustomRuleAddForm()
	case routeSubOutbounds:
		return m.openOutboundAddForm()
	default:
		return nil
	}
}

// openQuickPresetMenu 弹出三档分流档位直选菜单（仪表盘与订阅页共用），切换后自动刷新快照与订阅预览。
func (m *Model) openQuickPresetMenu() tea.Cmd {
	current := ""
	if m.rawState != nil {
		current = strings.TrimSpace(m.rawState.Routing.ClientProfile.Preset)
	}
	markCurrent := func(name, desc string) string {
		if name == current {
			return desc + "（当前生效）"
		}
		return desc
	}
	items := []actionItem{
		{Label: displayRoutePreset(routing.PresetMinimal), Desc: markCurrent(routing.PresetMinimal, "轻量直连/代理基础分组"), Value: routing.PresetMinimal},
		{Label: displayRoutePreset(routing.PresetBalanced), Desc: markCurrent(routing.PresetBalanced, "推荐：含 AI / 流媒体常用分组"), Value: routing.PresetBalanced},
		{Label: displayRoutePreset(routing.PresetFull), Desc: markCurrent(routing.PresetFull, "精细分应用与地区全分组"), Value: routing.PresetFull},
	}
	return m.openActionMenuWithContext(
		"切换分流档位",
		m.routingContext(),
		"选择客户端订阅分流档位（切换后立即生效并自动刷新预览）",
		helpRouting,
		items,
		func(m *Model, preset string) tea.Cmd {
			return m.runActionWarnings("正在切换分流档位...", "已切换分流档位为 "+displayRoutePreset(preset), true, func(ctx context.Context) ([]string, error) {
				res, err := m.svc.RoutePresetSet(ctx, service.RoutePresetSetOptions{Preset: preset})
				if err != nil {
					return nil, err
				}
				if res == nil {
					return nil, nil
				}
				return res.Warnings, nil
			})
		},
	)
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
			{Label: "切换分流档位", Desc: "极简 / 均衡推荐 / 精细全分组", Value: "preset"},
			{Label: adLabel, Desc: "自动拦截常见广告域名", Value: "toggle_ads"},
			{Label: finalLabel, Desc: "切换未命中规则的默认走向", Value: "toggle_final"},
			{Label: "客户端网络策略", Desc: "全局默认节点 IP 输出与客户端 IPv6（支持 auto 自适应）", Value: "network"},
			{Label: "服务端出站 IP 偏好", Desc: "控制服务器访问外部网站时的地址偏好", Value: "ip_strategy"},
			{Label: "设置纯 IPv6 兼容模式 (NAT64)", Desc: "帮助纯 IPv6 服务器访问 IPv4 网站", Value: "nat64"},
		}
	case routeSubRulesets:
		items = []actionItem{
			{Label: "立即同步规则集缓存", Desc: "更新本地规则文件", Value: "rs_sync"},
			{Label: "强制重新同步规则集", Desc: "跳过缓存校验全量拉取", Value: "rs_sync_force"},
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
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "preset":
				return m.openQuickPresetMenu()
			case "toggle_ads":
				return m.toggleRouteAdblock()
			case "toggle_final":
				return m.toggleRouteFinalPolicy()
			case "network":
				return m.openServerNetworkForm()
			case "ip_strategy":
				return m.openIPStrategyForm()
			case "nat64":
				return m.openNAT64Form()
			case "rs_sync":
				return m.runRulesetSync()
			case "rs_sync_force":
				return m.runRulesetSyncWithOptions(routing.SyncOptions{Force: true})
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

func (m Model) routingContext() string {
	preset := routing.PresetBalanced
	ipStrat := "prefer_ipv4"
	warpState := "关闭"
	cfState := "关闭"
	if m.rawState != nil {
		if m.rawState.Routing.ClientProfile.Preset != "" {
			preset = m.rawState.Routing.ClientProfile.Preset
		}
		if m.rawState.Routing.IPStrategy != "" {
			ipStrat = m.rawState.Routing.IPStrategy
		}
		if m.rawState.Routing.WARP.Enabled {
			warpState = "开启"
		}
		if m.rawState.Tunnel.Cloudflared.Enabled {
			cfState = "开启"
		}
	}
	return fmt.Sprintf("当前档位: %s · IP 策略: %s · WARP: %s · 隧道: %s",
		displayRoutePreset(preset),
		displayIPStrategy(ipStrat),
		warpState,
		cfState,
	)
}

func (m *Model) confirmDeleteSelectedRouteItem() tea.Cmd {
	switch m.routeSub {
	case routeSubServerRules:
		if len(m.serverRules) == 0 {
			return nil
		}
		r := m.serverRules[safeIndex(m.routeCursor, len(m.serverRules))]
		id := r.ID
		return m.openConfirmDialogWithContext(
			"确认删除服务端规则 "+id+"？",
			fmt.Sprintf("待删规则: %s · 目标出口: %s · 当前共 %d 条", id, orDash(r.Outbound), len(m.serverRules)),
			"删除后会立即重新校验并应用服务端分流配置。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func(m *Model) tea.Cmd {
				return m.runApplyAction("正在删除服务端规则...", "已删除服务端规则 "+id, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteServerRuleDel(ctx, id)
				})
			},
		)
	case routeSubCustomRules:
		if len(m.customRules) == 0 {
			return nil
		}
		r := m.customRules[safeIndex(m.routeCursor, len(m.customRules))]
		id := r.ID
		return m.openConfirmDialogWithContext(
			"确认删除自定义规则 "+id+"？",
			fmt.Sprintf("待删规则: %s · 范围: %s · 出口: %s", id, orDash(r.Scope), orDash(r.Outbound)),
			"删除后会立即重新校验并生效。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func(m *Model) tea.Cmd {
				return m.runApplyAction("正在删除自定义规则...", "已删除自定义规则 "+id, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteCustomRuleDel(ctx, id)
				})
			},
		)
	case routeSubOutbounds:
		if len(m.outbounds) == 0 {
			return nil
		}
		ob := m.outbounds[safeIndex(m.routeCursor, len(m.outbounds))]
		tag := ob.Tag
		return m.openConfirmDialogWithContext(
			"确认删除外部出口 "+tag+"？",
			fmt.Sprintf("待删出口: %s · 类型: %s · 地址: %s:%d", tag, orDash(ob.Type), orDash(ob.Server), ob.ServerPort),
			"删除后，引用该出口的规则可能无法正常工作。",
			"确认删除",
			"取消",
			helpFormRouting,
			false,
			func(m *Model) tea.Cmd {
				return m.runApplyAction("正在删除外部出口...", "已删除外部出口 "+tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteOutboundDel(ctx, tag)
				})
			},
		)
	default:
		return nil
	}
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
			title:   "规则集源与镜像配置",
			context: fmt.Sprintf("当前规则集源: %s · 镜像: %s", provider, mirror),
			hint:    "Sing-box 与 Mihomo 保持同源规则集，避免分流行为不一致",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runApplyAction("正在更新规则集源...", fmt.Sprintf("已切换规则集为 %s / %s", provider, mirror), true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteRulesetSetProvider(ctx, service.RulesetProviderOptions{
						Provider:           &provider,
						Mirror:             &mirror,
						CustomMirrorPrefix: &customPrefix,
						SRSTemplate:        &srsTpl,
						MRSTemplate:        &mrsTpl,
					})
				})
			},
		},
		newFormGroup(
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
		newFormGroup(
			huh.NewInput().Title("自定义镜像前缀").Value(&customPrefix),
		).WithHideFunc(func() bool {
			return mirror != "custom_url"
		}),
		newFormGroup(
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
	schedState := "已禁用"
	if m.rawState != nil && m.rawState.Routing.Ruleset.Schedule.Enabled {
		schedState = "已启用"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "规则集自动刷新周期",
			context: fmt.Sprintf("当前定时刷新: %s · 周期: %s", schedState, interval),
			hint:    "自动写入系统定时器定期更新本地缓存",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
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
		newFormGroup(
			newConfirmField("启用规则集自动刷新", "开启", "禁用", &enabled),
		),
		newFormGroup(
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
			title:   "服务端出站 IP 优先策略",
			context: m.routingContext(),
			hint:    "控制服务器访问外部网站时的地址偏好",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runApplyAction("正在更新 IP 策略...", "IP 策略已更新为 "+displayIPStrategy(strategy), true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteIPStrategySet(ctx, strategy)
				})
			},
		},
		newFormGroup(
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
	natState := "已关闭"
	if enabled {
		natState = "已开启"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "纯 IPv6 兼容模式 (NAT64 / DNS64)",
			context: fmt.Sprintf("当前 NAT64: %s · DNS64: %s", natState, orDash(dns)),
			hint:    "帮助纯 IPv6 服务器正常访问仅支持 IPv4 的目标网站",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				label := "已关闭纯 IPv6 兼容模式"
				if enabled {
					label = "已开启纯 IPv6 兼容模式"
					if strings.TrimSpace(dns) != "" {
						label += " (" + strings.TrimSpace(dns) + ")"
					}
				}
				return m.runApplyAction("正在更新兼容模式...", label, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.SetNAT64(ctx, enabled, strings.TrimSpace(dns))
				})
			},
		},
		newFormGroup(
			newConfirmField("开启纯 IPv6 兼容模式 (NAT64)", "开启", "关闭", &enabled),
		),
		newFormGroup(
			huh.NewInput().Title("自定义 DNS64 地址（留空使用默认 "+sys.DefaultNAT64DNS+"）").Value(&dns),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) openServerRuleAddForm() tea.Cmd {
	id := ""
	name := ""
	outbound := routing.OutboundDirect
	rulesets := ""
	domains := ""
	cidrs := ""
	serverOpts := validRuleOutboundOptions(m.rawState, routing.ScopeServer)
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "添加服务端出站规则",
			context: fmt.Sprintf("当前已有服务端规则 %d 条 · %s", len(m.serverRules), m.routingContext()),
			hint:    "多条件（规则集 / 域名 / IP 网段）按 OR 语义匹配；服务端规则优先于内建私网 ip_is_private",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				rule := state.ServerRule{
					ID:       strings.TrimSpace(id),
					Name:     strings.TrimSpace(name),
					Outbound: strings.TrimSpace(outbound),
					RuleSets: splitCSV(rulesets),
					Domains:  splitCSV(domains),
					IPCIDRs:  splitCSV(cidrs),
					Enabled:  true,
				}
				return m.runApplyAction("正在添加服务端规则...", "已添加服务端规则 "+rule.ID, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteServerRuleAdd(ctx, rule)
				})
			},
		},
		newFormGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称（选填）").Value(&name),
			huh.NewSelect[string]().Title("目标出口").Options(serverOpts...).Value(&outbound),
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
	outboundBoth := routing.OutboundDirect
	outboundServer := routing.OutboundDirect
	outboundClient := routing.OutboundProxy
	rulesets := ""
	domains := ""
	cidrs := ""
	bothOpts := validRuleOutboundOptions(m.rawState, routing.ScopeBoth)
	serverOpts := validRuleOutboundOptions(m.rawState, routing.ScopeServer)
	clientOpts := validRuleOutboundOptions(m.rawState, routing.ScopeClient)
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "添加高优先级自定义规则",
			context: fmt.Sprintf("当前已有自定义规则 %d 条 · %s", len(m.customRules), m.routingContext()),
			hint:    "多条件（规则集 / 域名 / IP 网段）按 OR 语义匹配；客户端/双端自定义域名自动同步至客户端 DNS 分流；服务端规则优先于内建私网 ip_is_private",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				selectedOutbound := outboundBoth
				switch scope {
				case routing.ScopeServer:
					selectedOutbound = outboundServer
				case routing.ScopeClient:
					selectedOutbound = outboundClient
				}
				rule := state.CustomRule{
					ID:       strings.TrimSpace(id),
					Name:     strings.TrimSpace(name),
					Scope:    scope,
					Outbound: strings.TrimSpace(selectedOutbound),
					RuleSets: splitCSV(rulesets),
					Domains:  splitCSV(domains),
					IPCIDRs:  splitCSV(cidrs),
					Enabled:  true,
				}
				return m.runApplyAction("正在添加自定义规则...", "已添加自定义规则 "+rule.ID, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteCustomRuleAdd(ctx, rule)
				})
			},
		},
		newFormGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称（选填）").Value(&name),
			huh.NewSelect[string]().Title("生效范围").Options(
				huh.NewOption("服务端与客户端均生效", routing.ScopeBoth),
				huh.NewOption("仅服务端生效", routing.ScopeServer),
				huh.NewOption("仅客户端生效", routing.ScopeClient),
			).Value(&scope),
		).Title("第 1 步 · 规则范围"),
		newFormGroup(
			huh.NewSelect[string]().Title("目标出口（双端合法出口）").Options(bothOpts...).Value(&outboundBoth),
		).Title("第 2 步 · 目标出口").WithHideFunc(func() bool {
			return scope != routing.ScopeBoth
		}),
		newFormGroup(
			huh.NewSelect[string]().Title("目标出口（服务端合法出口）").Options(serverOpts...).Value(&outboundServer),
		).Title("第 2 步 · 目标出口").WithHideFunc(func() bool {
			return scope != routing.ScopeServer
		}),
		newFormGroup(
			huh.NewSelect[string]().Title("目标出口（客户端合法出口）").Options(clientOpts...).Value(&outboundClient),
		).Title("第 2 步 · 目标出口").WithHideFunc(func() bool {
			return scope != routing.ScopeClient
		}),
		newFormGroup(
			huh.NewInput().Title("规则集（逗号分隔）").Value(&rulesets),
			huh.NewInput().Title("域名（逗号分隔）").Value(&domains),
			huh.NewInput().Title("IP 网段（逗号分隔）").Value(&cidrs),
		).Title("第 3 步 · 匹配条件（OR 语义）"),
	)
	return m.openForm(af)
}

func (m *Model) openServerNetworkForm() tea.Cmd {
	outputMode := state.OutputIPModeAuto
	clientIPv6 := state.ClientIPv6Auto
	applyNow := false
	if m.rawState != nil {
		if norm := state.NormalizeOutputIPMode(m.rawState.Server.OutputIPMode); norm != "" {
			outputMode = norm
		}
		if norm := state.NormalizeClientIPv6Mode(m.rawState.Server.ClientIPv6); norm != "" {
			clientIPv6 = norm
		}
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "客户端网络策略",
			context: fmt.Sprintf("当前输出模式: %s · 客户端 IPv6: %s", displayOutputIPMode(outputMode), displayClientIPv6Mode(clientIPv6)),
			hint:    "此处为全局默认策略；单设备仍可通过订阅 URL 参数 ?ipv6=true|false|auto、?ip_mode=v4|v6|both|auto 显式锁定",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runActionWarnings("正在更新客户端网络策略...", "已更新节点 IP 输出方式与客户端 IPv6 设置", true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.ServerNetworkSet(ctx, service.ServerNetworkOptions{
						OutputIPMode: &outputMode,
						ClientIPv6:   &clientIPv6,
						Apply:        applyNow,
					})
					if err != nil {
						return nil, err
					}
					if res == nil {
						return nil, nil
					}
					warnings := append([]string(nil), res.Warnings...)
					if res.Apply != nil {
						warnings = append(warnings, res.Apply.Warnings...)
					}
					return warnings, nil
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("节点输出 IP 模式").Options(
				huh.NewOption("自适应（IPv4 来访下发 v4，IPv6 来访下发双栈）", state.OutputIPModeAuto),
				huh.NewOption("仅 IPv4", state.OutputIPModeV4),
				huh.NewOption("仅 IPv6", state.OutputIPModeV6),
				huh.NewOption("双栈分离（同时生成 v4 与 v6）", state.OutputIPModeBoth),
			).Value(&outputMode),
			huh.NewSelect[string]().Title("客户端 TUN/DNS IPv6").Options(
				huh.NewOption("自适应（按拉取订阅的来源协议栈自动开关，保护纯 IPv4 设备防黑洞）", state.ClientIPv6Auto),
				huh.NewOption("始终开启", state.ClientIPv6True),
				huh.NewOption("始终关闭", state.ClientIPv6False),
			).Value(&clientIPv6),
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
	upMbpsStr := ""
	downMbpsStr := ""
	wgPrivKey := ""
	wgPeerPubKey := ""
	wgLocalAddrs := ""
	wgAllowedIPs := ""
	wgPSK := ""
	wgMTU := "1280"
	wgReserved := "0,0,0"

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "添加外部自定义出口",
			context: fmt.Sprintf("当前外部出口 %d 个 · %s", len(m.outbounds), m.routingContext()),
			hint:    "选择出口类型后，仅会展示该协议必需的参数",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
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
						opts["pre_shared_key"] = psk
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
					tlsObj := map[string]any{}
					if v := strings.TrimSpace(sni); v != "" {
						tlsObj["server_name"] = v
					}
					if !verifyTLS {
						tlsObj["insecure"] = true
					}
					if v := strings.TrimSpace(publicKey); v != "" {
						reality := map[string]any{
							"enabled":    true,
							"public_key": v,
						}
						if sid := strings.TrimSpace(shortID); sid != "" {
							reality["short_id"] = sid
						}
						tlsObj["reality"] = reality
					}
					if len(tlsObj) > 0 {
						tlsObj["enabled"] = true
						opts["tls"] = tlsObj
					}
				case "hysteria2":
					tlsObj := map[string]any{}
					if v := strings.TrimSpace(sni); v != "" {
						tlsObj["server_name"] = v
					}
					if !verifyTLS {
						tlsObj["insecure"] = true
					}
					if len(tlsObj) > 0 {
						tlsObj["enabled"] = true
						opts["tls"] = tlsObj
					}
					if v := strings.TrimSpace(obfsType); v != "" {
						obfsObj := map[string]any{"type": v}
						if obfsPass != "" {
							obfsObj["password"] = obfsPass
						}
						opts["obfs"] = obfsObj
					}
					if up, err := strconv.Atoi(strings.TrimSpace(upMbpsStr)); err == nil && up > 0 {
						opts["up_mbps"] = up
					}
					if down, err := strconv.Atoi(strings.TrimSpace(downMbpsStr)); err == nil && down > 0 {
						opts["down_mbps"] = down
					}
				case "anytls":
					tlsObj := map[string]any{}
					if v := strings.TrimSpace(sni); v != "" {
						tlsObj["server_name"] = v
					}
					if !verifyTLS {
						tlsObj["insecure"] = true
					}
					if len(tlsObj) > 0 {
						tlsObj["enabled"] = true
						opts["tls"] = tlsObj
					}
				case "shadowsocks":
					if v := strings.TrimSpace(method); v != "" {
						opts["method"] = v
					}
				}
				if len(opts) > 0 {
					ob.Options = opts
				}
				return m.runApplyAction("正在添加外部出口...", "已添加外部出口 "+ob.Tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.RouteOutboundAdd(ctx, ob)
				})
			},
		},
		newFormGroup(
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
		newFormGroup(
			huh.NewInput().Title("用户名（选填）").Value(&user),
			huh.NewInput().Title("密码（选填）").EchoMode(huh.EchoModePassword).Value(&pass),
		).Title("第 2 步 · SOCKS/HTTP 认证").WithHideFunc(func() bool {
			return obType != "socks" && obType != "http"
		}),
		newFormGroup(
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
		newFormGroup(
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
			huh.NewInput().Title("流控 Flow（选填，如 xtls-rprx-vision）").Value(&flow),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
			huh.NewInput().Title("Reality 公钥（选填）").Value(&publicKey),
			huh.NewInput().Title("Reality Short ID（选填）").Value(&shortID),
		).Title("第 2 步 · VLESS 参数").WithHideFunc(func() bool {
			return obType != "vless"
		}),
		newFormGroup(
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&pass),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
			huh.NewInput().Title("混淆类型（选填）").Value(&obfsType),
			huh.NewInput().Title("混淆密码（选填）").EchoMode(huh.EchoModePassword).Value(&obfsPass),
			huh.NewInput().Title("上行带宽 up_mbps（选填）").Placeholder("留空不限制").Value(&upMbpsStr).Validate(validateOptionalInt("上行带宽 (Mbps)", 1)),
			huh.NewInput().Title("下行带宽 down_mbps（选填）").Placeholder("留空不限制").Value(&downMbpsStr).Validate(validateOptionalInt("下行带宽 (Mbps)", 1)),
		).Title("第 2 步 · Hysteria-2 参数").WithHideFunc(func() bool {
			return obType != "hysteria2"
		}),
		newFormGroup(
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&pass),
			huh.NewInput().Title("TLS 域名 (SNI)").Value(&sni),
			newConfirmField("验证 TLS 证书", "验证", "跳过校验", &verifyTLS),
		).Title("第 2 步 · AnyTLS 参数").WithHideFunc(func() bool {
			return obType != "anytls"
		}),
		newFormGroup(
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
	endpoint := routing.DefaultWARPEndpoint
	reserved := "0,0,0"

	warpState := "已禁用"
	if m.rawState != nil && m.rawState.Routing.WARP.Enabled {
		warpState = "已启用"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "WARP 出口配置",
			context: fmt.Sprintf("当前 WARP: %s · %s", warpState, m.routingContext()),
			hint:    "自动注册免输入；仅手动导入时才会显示凭据输入框",
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if mode == "register" {
					return m.runActionWarnings("正在注册 WARP 设备...", "WARP 设备注册并生效完成", true, func(ctx context.Context) ([]string, error) {
						res, err := m.svc.RouteWARPRegister(ctx, routing.WARPRegisterOptions{})
						if err != nil {
							return nil, err
						}
						if res != nil && res.Apply != nil {
							return res.Apply.Warnings, nil
						}
						return nil, nil
					})
				}
				if err := validateWARPManualImport(privKey, localV4, localV6, endpoint); err != nil {
					m.setNotice(noticeErr, err.Error())
					return m.clearNoticeLater()
				}
				resTriple, err := parseReservedTriple(reserved)
				if err != nil {
					m.setNotice(noticeErr, err.Error())
					return m.clearNoticeLater()
				}
				return m.runActionWarnings("正在导入 WARP 凭据...", "WARP 凭据已导入并生效", true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.RouteWARPImport(ctx, service.WARPImportOptions{
						PrivateKey: strings.TrimSpace(privKey),
						LocalV4:    strings.TrimSpace(localV4),
						LocalV6:    strings.TrimSpace(localV6),
						Endpoint:   strings.TrimSpace(endpoint),
						Reserved:   resTriple,
					})
					if err != nil {
						return nil, err
					}
					if res != nil && res.Apply != nil {
						return res.Apply.Warnings, nil
					}
					return nil, nil
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("操作方式").Options(
				huh.NewOption("自动注册新设备（推荐）", "register"),
				huh.NewOption("手动导入自有凭据", "import"),
			).Value(&mode),
		),
		newFormGroup(
			huh.NewInput().Title("私钥 (Private Key，必填)").EchoMode(huh.EchoModePassword).Value(&privKey).Validate(validateNonEmpty("WARP 私钥")),
			huh.NewInput().Title("本地 IPv4 地址（与 IPv6 至少填一项）").Value(&localV4),
			huh.NewInput().Title("本地 IPv6 地址（与 IPv4 至少填一项）").Value(&localV6),
			huh.NewInput().Title("接入地址 (Endpoint，host:port 端口 > 0)").Value(&endpoint).Validate(validateWARPEndpointInput),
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
		return m.runApplyAction("正在停用 WARP...", "已停用 WARP 出口", true, func(ctx context.Context) (*service.ApplyResult, error) {
			return m.svc.RouteWARPDisable(ctx)
		})
	}
	return m.runApplyAction("正在启用 WARP...", "已启用 WARP 出口", true, func(ctx context.Context) (*service.ApplyResult, error) {
		return m.svc.RouteWARPEnable(ctx)
	})
}

func (m *Model) openCloudflaredForm() tea.Cmd {
	enabled := false
	token := ""
	domain := ""
	proto := "auto"
	pq := true
	cdnAddrs := "cloudflare-ech.com"
	if m.rawState != nil {
		cf := m.rawState.Tunnel.Cloudflared
		enabled = cf.Enabled
		token = cf.Token
		domain = cf.Domain
		if cf.Protocol != "" {
			proto = cf.Protocol
		}
		pq = cf.PostQuantum
		if len(cf.CDNAddresses) > 0 {
			cdnAddrs = strings.Join(cf.CDNAddresses, ",")
		} else {
			cdnAddrs = ""
		}
	}
	cfState := "已禁用"
	if enabled {
		cfState = "已启用"
	}
	cfHint := "内置原生支持，无需安装额外二进制程序；抗量子加密仅支持 auto / quic"
	if !hasCloudflaredBackend(m.rawState) {
		cfHint = "⚠ " + cloudflaredBackendWarning
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "Cloudflare 固定隧道配置",
			context: fmt.Sprintf("当前隧道: %s · 域名: %s · 协议: %s", cfState, orDash(domain), proto),
			hint:    cfHint,
			helpID:  helpFormRouting,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				addrList := splitCSV(cdnAddrs)
				effectivePQ := cloudflaredPostQuantumForSubmit(proto, pq)
				return m.runApplyAction("正在保存固定隧道配置...", "固定隧道配置已更新", true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.TunnelCloudflaredSet(ctx, service.CloudflaredSetOptions{
						Enabled:      &enabled,
						Token:        &token,
						Domain:       &domain,
						Protocol:     &proto,
						PostQuantum:  &effectivePQ,
						CDNAddresses: &addrList,
					})
				})
			},
		},
		newFormGroup(
			newConfirmField("启用 Cloudflare 固定隧道", "开启", "关闭", &enabled),
		),
		newFormGroup(
			huh.NewInput().Title("隧道令牌 (Tunnel Token)").EchoMode(huh.EchoModePassword).Value(&token),
			huh.NewInput().Title("绑定域名").Value(&domain),
			huh.NewSelect[string]().Title("传输协议").Options(
				huh.NewOption("自动选择 (auto)", "auto"),
				huh.NewOption("QUIC", "quic"),
				huh.NewOption("HTTP/2", "http2"),
				huh.NewOption("H2Mux", "h2mux"),
			).Value(&proto),
			huh.NewInput().Title("CDN 优选地址（逗号分隔，留空默认使用 cloudflare-ech.com）").Value(&cdnAddrs),
		).WithHideFunc(func() bool {
			return !enabled
		}),
		newFormGroup(
			newConfirmField("启用抗量子加密（仅 auto / quic 支持）", "开启", "关闭", &pq),
		).WithHideFunc(func() bool {
			return !enabled || proto == "http2" || proto == "h2mux"
		}),
	)
	return m.openForm(af)
}

func (m *Model) toggleCloudflared() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	if m.rawState.Tunnel.Cloudflared.Enabled {
		return m.runApplyAction("正在停用固定隧道...", "已停用固定隧道", true, func(ctx context.Context) (*service.ApplyResult, error) {
			return m.svc.TunnelCloudflaredDisable(ctx)
		})
	}
	return m.runApplyAction("正在启用固定隧道...", "已启用固定隧道", true, func(ctx context.Context) (*service.ApplyResult, error) {
		return m.svc.TunnelCloudflaredEnable(ctx)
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
		return m.runApplyAction("正在调整优先级...", "已调整服务端规则顺序", true, func(ctx context.Context) (*service.ApplyResult, error) {
			return m.svc.RouteServerRuleMove(ctx, id, next)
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
		return m.runApplyAction("正在调整优先级...", "已调整自定义规则顺序", true, func(ctx context.Context) (*service.ApplyResult, error) {
			return m.svc.RouteCustomRuleMove(ctx, id, next)
		})
	default:
		return nil
	}
}

// renderRouteSplitPanes 在二级侧边栏工作区内使用 workspaceWideBreakpoint (88) 触发左右分栏，
// 确保标准 120 列终端（mainW=97）下全部 6 个子页稳定左右并排并填满 mainH。
func renderRouteSplitPanes(t uiTheme, totalW, targetH int, leftRatio float64, left, right paneSpec) string {
	if totalW >= workspaceWideBreakpoint {
		leftW, rightW := splitWidths(totalW, leftRatio, 0, 0)
		leftBody := left.body
		rightBody := right.body
		var h int
		if targetH > 0 {
			h = targetH
			leftBody = clampLinesCount(leftBody, paneBodyMaxLines(left.title, h))
			rightBody = clampLinesCount(rightBody, paneBodyMaxLines(right.title, h))
		} else {
			leftNat := lipgloss.Height(t.renderCard(left.title, leftBody, leftW, left.active))
			rightNat := lipgloss.Height(t.renderCard(right.title, rightBody, rightW, right.active))
			h = max(leftNat, rightNat)
		}
		return joinSplit(
			t.renderCardSized(left.title, leftBody, leftW, h, left.active),
			t.renderCardSized(right.title, rightBody, rightW, h, right.active),
		)
	}
	return t.renderCard(left.title, left.body, totalW, left.active) + "\n" +
		t.renderCard(right.title, right.body, totalW, right.active)
}

func (m Model) renderRouting(w int) string {
	ctx := m.layoutContext()
	ctx.contentW = w
	ctx.useSidebar = w >= sidebarBreakpoint
	menuBtn := m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a"))
	summary := []string{
		fmt.Sprintf("子页 %d/%d", int(m.routeSub)+1, int(routeSubCount)),
	}
	switch m.routeSub {
	case routeSubProfile:
		if m.rawState != nil && strings.TrimSpace(m.rawState.Routing.ClientProfile.Preset) != "" {
			summary = append(summary, "档位 "+displayRoutePreset(m.rawState.Routing.ClientProfile.Preset))
		} else {
			summary = append(summary, "档位 -")
		}
	case routeSubRulesets:
		if m.rulesets != nil {
			summary = append(summary, fmt.Sprintf("规则集 %d 项", len(m.rulesets.Items)))
		} else {
			summary = append(summary, "规则集 -")
		}
	case routeSubServerRules:
		summary = append(summary, fmt.Sprintf("规则 %d 条", len(m.serverRules)))
	case routeSubCustomRules:
		summary = append(summary, fmt.Sprintf("规则 %d 条", len(m.customRules)))
	case routeSubOutbounds:
		summary = append(summary, fmt.Sprintf("出口 %d 个", len(m.outbounds)))
	case routeSubTunnelWARP:
		warpText := "关"
		if m.rawState != nil && m.rawState.Routing.WARP.Enabled {
			warpText = "开"
		}
		cfText := "关"
		if m.rawState != nil && m.rawState.Tunnel.Cloudflared.Enabled {
			cfText = "开"
		}
		summary = append(summary, fmt.Sprintf("WARP:%s 隧道:%s", warpText, cfText))
	default:
		summary = append(summary, "-")
	}

	labels := routeSubLabels[:]
	if !ctx.useSidebar {
		labels = routeSubShortLabels[:]
	}
	return renderSidebarWorkspace(
		m.theme,
		m.zones,
		ctx,
		sidebarSpec{
			title:       "分流导航",
			labels:      labels,
			activeIdx:   int(m.routeSub),
			zonePrefix:  "route:sub:",
			sidebarZone: "route:sidebar",
			actionBtn:   menuBtn,
			actionLabel: "更多操作 a",
			summary:     summary,
		},
		func(mainW, mainH int) string {
			switch m.routeSub {
			case routeSubProfile:
				return m.renderRouteProfile(mainW, mainH)
			case routeSubRulesets:
				return m.renderRouteRulesets(mainW, mainH)
			case routeSubServerRules:
				return m.renderRouteServerRules(mainW, mainH)
			case routeSubCustomRules:
				return m.renderRouteCustomRules(mainW, mainH)
			case routeSubOutbounds:
				return m.renderRouteOutbounds(mainW, mainH)
			case routeSubTunnelWARP:
				return m.renderRouteTunnelWARP(mainW, mainH)
			default:
				return ""
			}
		},
	)
}

func (m Model) renderRouteProfile(w, h int) string {
	preset, finalPolicy, ipStrat, nat64DNS, outputMode, clientIPv6Text := "-", "-", "-", "-", "-", "-"
	blockAds, nat64On := false, false
	if m.rawState != nil {
		preset = orDash(m.rawState.Routing.ClientProfile.Preset)
		blockAds = m.rawState.Routing.ClientProfile.BlockAds
		finalPolicy = orDash(m.rawState.Routing.ClientProfile.FinalPolicy)
		ipStrat = orDash(m.rawState.Routing.IPStrategy)
		nat64On = m.rawState.Server.NAT64Enabled
		nat64DNS = orDash(m.rawState.Server.NAT64DNS)
		outputMode = displayOutputIPMode(m.rawState.Server.OutputIPMode)
		clientIPv6Text = displayClientIPv6Mode(m.rawState.Server.ClientIPv6)
	}
	nat64Line := boolText(m.theme, nat64On, "已启用", "已禁用")
	if nat64On {
		nat64Line += " (" + nat64DNS + ")"
	}
	leftW := w
	if w >= workspaceWideBreakpoint {
		leftW, _ = splitWidths(w, routeProfRatio, 0, 0)
	}
	leftInnerW := viewportContentWidth(leftW)
	leftLines := []string{
		m.theme.kv("当前档位", m.theme.accent.Render(displayRoutePreset(preset))),
		m.theme.kv("去广告", boolText(m.theme, blockAds, "已启用", "已禁用")),
		m.theme.kv("兜底策略", displayRoutePolicy(finalPolicy)),
		m.theme.kv("节点 IP 输出方式", outputMode),
		m.theme.kv("客户端启用 IPv6", clientIPv6Text),
		m.theme.kv("服务端出站 IP 偏好", displayIPStrategy(ipStrat)),
		m.theme.kv("纯 IPv6 兼容模式", nat64Line),
	}
	adBtnLabel := "去广告: 关"
	if blockAds {
		adBtnLabel = "去广告: 开"
	}
	profBtns := renderToolbarWrap(leftInnerW,
		m.zones.mark("route:adblock", m.theme.btnPrimary(adBtnLabel)),
		m.zones.mark("route:final", m.theme.btnSecondary("切兜底策略")),
		m.zones.mark("route:ipmode", m.theme.btnSecondary("客户端网络策略")),
	)
	dirWord := "下方"
	if w >= workspaceWideBreakpoint {
		dirWord = "右侧"
	}
	hintLine := m.theme.muted.Render(fmt.Sprintf("提示：可直接点击%s档位卡切换，或按 a 查看更多操作", dirWord))
	footerBlock := profBtns + "\n" + hintLine
	leftBody := strings.Join(leftLines, "\n")
	if w >= workspaceWideBreakpoint {
		leftBody = pinBottomInCard(leftBody, footerBlock, h, true)
	} else {
		leftBody = leftBody + "\n\n" + footerBlock
	}

	rightW := w
	if w >= workspaceWideBreakpoint {
		_, rightW = splitWidths(w, routeProfRatio, 0, 0)
	}
	rightCardW := max(rightW-cardHorizChrome, 24)
	rightInnerW := max(rightCardW-cardHorizChrome, 20)
	var rightLines []string
	if len(m.presets) == 0 {
		rightLines = append(rightLines, centerBlock(m.theme.muted.Render("暂无可用预设信息"), viewportContentWidth(rightW), max(h-cardChromeLines, 3)))
	} else {
		compactPresets := w < workspaceWideBreakpoint && m.height < 30
		for idx, p := range m.presets {
			active := p.Name == preset
			badge := m.theme.statusBadge("stop", "点击切换")
			if active {
				badge = m.theme.statusBadge("run", "当前生效")
			}
			desc := wrapTextVisual(p.Description, rightInnerW)
			var cardInner string
			if compactPresets {
				prefix := "  "
				if active {
					prefix = "▸ "
				}
				row := m.theme.rowActive.Render(prefix+displayRoutePreset(p.Name)) + "  " + badge + "  " + m.theme.muted.Render(fmt.Sprintf("%d 组", len(p.Groups))) + "\n" +
					m.theme.muted.Render("  "+desc)
				rightLines = append(rightLines, m.zones.mark("route:preset:"+p.Name, row))
				continue
			}
			cardInner = m.theme.rowActive.Render(displayRoutePreset(p.Name)) + "  " + badge + "\n" +
				m.theme.muted.Render(desc) + "\n" +
				m.theme.kv("包含分流组", fmt.Sprintf("%d 组", len(p.Groups)))
			box := m.theme.renderCard("", cardInner, rightCardW, active)
			rightLines = append(rightLines, m.zones.mark("route:preset:"+p.Name, box))
			if idx < len(m.presets)-1 {
				rightLines = append(rightLines, "")
			}
		}
	}

	return renderRouteSplitPanes(m.theme, w, h, routeProfRatio,
		paneSpec{title: "当前生效分流与网络策略", body: leftBody, active: true},
		paneSpec{title: "可用预设档位对比", body: strings.Join(rightLines, "\n")},
	)
}

func (m Model) renderRouteRulesets(w, h int) string {
	if m.rulesets == nil {
		empty := centerBlock(m.theme.muted.Render("暂无规则集信息，请按 r 刷新。"), viewportContentWidth(w), max(h-cardChromeLines, 3))
		return m.theme.renderCardSized("规则集中心", empty, w, h, true)
	}
	leftW, rightW := w, w
	if w >= workspaceWideBreakpoint {
		leftW, rightW = splitWidths(w, routeRSListRatio, 0, 0)
	}
	leftInnerW := viewportContentWidth(leftW)
	rightInnerW := viewportContentWidth(rightW)

	nameColW := 14
	for _, it := range m.rulesets.Items {
		if lw := lipgloss.Width(it.Name); lw > nameColW {
			nameColW = lw
		}
	}
	const fixedCols = 2 + 1 + 7 + 1 + 11 + 1 + 7 + 1 + 7 + 1
	availFlex := max(leftInnerW-fixedCols, 12)
	if nameColW > availFlex {
		nameColW = availFlex
	}
	showFallback := availFlex-nameColW >= 10

	cfg := m.rulesets.Config
	metaLines := []string{
		m.theme.kv("规则集源", orDash(cfg.Provider)),
		m.theme.kv("下载镜像", orDash(cfg.Mirror)),
		m.theme.kv("缓存目录", wrapTextVisual(orDash(cfg.CacheDir), max(rightInnerW-12, 16))),
		m.theme.kv("自动刷新", fmt.Sprintf("%s（%s）", boolText(m.theme, cfg.Schedule.Enabled, "已启用", "已禁用"), orDash(cfg.Schedule.Interval))),
	}

	rsBtns := renderToolbarWrap(leftInnerW,
		m.zones.mark("route:rs:sync", m.theme.btnPrimary("立即同步规则集")),
		m.zones.mark("route:rs:source", m.theme.btnSecondary("切换源/镜像")),
	)
	head := "  " +
		padVisualRight("规则集名", nameColW) + " " +
		padVisualRight("类型", 7) + " " +
		padVisualRight("来源", 11) + " " +
		padVisualRight("SRS", 7) + " " +
		padVisualRight("MRS", 7)
	if showFallback {
		head += " 回退源"
	}
	lines := []string{m.theme.tableHead.Render(head)}
	totalItems := len(m.rulesets.Items)
	startIdx, endIdx := 0, totalItems
	showScrollHint := false
	if w >= workspaceWideBreakpoint && totalItems > 0 {
		innerH := max(h-cardChromeLines, 3)
		btnH := lipgloss.Height(rsBtns)
		listBudget := max(innerH-btnH-2, 1)
		if totalItems > listBudget {
			visRows := max(listBudget-1, 1)
			cur := safeIndex(m.routeCursor, totalItems)
			startIdx = cur - visRows/2
			if startIdx < 0 {
				startIdx = 0
			}
			endIdx = startIdx + visRows
			if endIdx > totalItems {
				endIdx = totalItems
				startIdx = max(endIdx-visRows, 0)
			}
			showScrollHint = true
		}
	}
	for i := startIdx; i < endIdx; i++ {
		it := m.rulesets.Items[i]
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		srs := boolBadge(m.theme, it.SRSCached, "就绪", "缺失")
		mrs := boolBadge(m.theme, it.MRSCached, "就绪", "缺失")
		row := prefix +
			padVisualRight(truncateVisual(it.Name, nameColW), nameColW) + " " +
			padVisualRight(orDash(it.Kind), 7) + " " +
			padVisualRight(orDash(it.Provider), 11) + " " +
			padVisualRight(srs, 7) + " " +
			padVisualRight(mrs, 7)
		if showFallback {
			row += " " + orDash(it.FallbackProvider)
		}
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	if showScrollHint {
		lines = append(lines, m.theme.muted.Render(fmt.Sprintf("显示 %d–%d / 共 %d", startIdx+1, endIdx, totalItems)))
	}
	if len(m.rulesets.Items) > 0 {
		sel := m.rulesets.Items[safeIndex(m.routeCursor, len(m.rulesets.Items))]
		metaLines = append(metaLines,
			"",
			m.theme.renderDivider(max(rightInnerW, 18)),
			m.theme.tableHead.Render("当前选中规则集 · "+sel.Name),
			m.theme.kv("类型 / 来源", fmt.Sprintf("%s / %s", orDash(sel.Kind), orDash(sel.Provider))),
			m.theme.kv("回退源", orDash(sel.FallbackProvider)),
			m.theme.kv("SRS / MRS 缓存", fmt.Sprintf("%s / %s", boolLabel(sel.SRSCached), boolLabel(sel.MRSCached))),
		)
	}
	leftBody := strings.Join(lines, "\n")
	if w >= workspaceWideBreakpoint {
		leftBody = pinBottomInCard(leftBody, rsBtns, h, true)
	} else {
		leftBody = leftBody + "\n\n" + rsBtns
	}
	hintLine := m.theme.muted.Render("提示：按 a 可配置规则集自动刷新周期")
	metaBody := strings.Join(metaLines, "\n")
	if w >= workspaceWideBreakpoint {
		metaBody = pinBottomInCard(metaBody, hintLine, h, true)
	} else {
		metaBody = metaBody + "\n\n" + hintLine
	}

	return renderRouteSplitPanes(m.theme, w, h, routeRSListRatio,
		paneSpec{title: "规则集本地缓存状态", body: leftBody, active: true},
		paneSpec{title: "规则集源与同步调度配置", body: metaBody},
	)
}

func (m Model) renderRouteServerRules(w, h int) string {
	leftW := w
	if w >= workspaceWideBreakpoint {
		leftW, _ = splitWidths(w, routeListRatio, 0, 0)
	}
	ruleBtns := renderToolbarWrap(viewportContentWidth(leftW),
		m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
		m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
	)
	if len(m.serverRules) == 0 {
		emptyBtns := renderToolbarWrap(viewportContentWidth(w),
			m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
			m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
		)
		block := m.theme.muted.Render("暂无服务端规则 — 按 n 或点击「+ 新增 n」添加。") + "\n\n" + centerBlock(emptyBtns, viewportContentWidth(w), 0)
		emptyBody := centerBlock(block, viewportContentWidth(w), max(h-cardChromeLines, 3))
		return m.theme.renderCardSized("服务端出站分流规则", emptyBody, w, h, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("ID", 14) + " " +
		padVisualRight("名称", 14) + " " +
		padVisualRight("出口", 10) + " " +
		"条件摘要")}
	for i, r := range m.serverRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("规则集%d/域名%d/IP%d", len(r.RuleSets), len(r.Domains), len(r.IPCIDRs))
		row := prefix +
			padVisualRight(truncateVisual(r.ID, 14), 14) + " " +
			padVisualRight(truncateVisual(orDash(r.Name), 14), 14) + " " +
			padVisualRight(truncateVisual(r.Outbound, 10), 10) + " " +
			cond
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	leftBody := strings.Join(lines, "\n")
	if w >= workspaceWideBreakpoint {
		leftBody = pinBottomInCard(leftBody, ruleBtns, h, true)
	} else {
		leftBody = leftBody + "\n\n" + ruleBtns
	}
	idx := safeIndex(m.routeCursor, len(m.serverRules))
	sel := m.serverRules[idx]
	detail := []string{
		m.theme.kv("优先级序号", fmt.Sprintf("#%d / 共 %d 条", idx+1, len(m.serverRules))),
		m.theme.kv("规则 ID / 名称", fmt.Sprintf("%s / %s", sel.ID, orDash(sel.Name))),
		m.theme.kv("状态", boolBadge(m.theme, sel.Enabled, "已启用", "已禁用")),
		m.theme.kv("目标出口", sel.Outbound),
		m.theme.kv("规则集", orDash(strings.Join(sel.RuleSets, ", "))),
		m.theme.kv("域名匹配", orDash(strings.Join(sel.Domains, ", "))),
		m.theme.kv("IP 网段", orDash(strings.Join(sel.IPCIDRs, ", "))),
		"",
		m.theme.muted.Render("提示：按 a 上移/下移优先级 · 按 Del 安全删除"),
	}
	return renderRouteSplitPanes(m.theme, w, h, routeListRatio,
		paneSpec{title: "服务端出站分流规则", body: leftBody, active: true},
		paneSpec{title: "规则详情 · " + sel.ID, body: strings.Join(detail, "\n")},
	)
}

func (m Model) renderRouteCustomRules(w, h int) string {
	leftW := w
	if w >= workspaceWideBreakpoint {
		leftW, _ = splitWidths(w, routeListRatio, 0, 0)
	}
	ruleBtns := renderToolbarWrap(viewportContentWidth(leftW),
		m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
		m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
	)
	if len(m.customRules) == 0 {
		emptyBtns := renderToolbarWrap(viewportContentWidth(w),
			m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
			m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
		)
		block := m.theme.muted.Render("暂无自定义规则 — 按 n 或点击「+ 新增 n」添加。") + "\n\n" + centerBlock(emptyBtns, viewportContentWidth(w), 0)
		emptyBody := centerBlock(block, viewportContentWidth(w), max(h-cardChromeLines, 3))
		return m.theme.renderCardSized("高优先级自定义规则", emptyBody, w, h, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("ID", 14) + " " +
		padVisualRight("范围", 12) + " " +
		padVisualRight("出口", 10) + " " +
		"条件摘要")}
	for i, r := range m.customRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("规则集%d/域名%d/IP%d", len(r.RuleSets), len(r.Domains), len(r.IPCIDRs))
		row := prefix +
			padVisualRight(truncateVisual(r.ID, 14), 14) + " " +
			padVisualRight(displayRuleScope(r.Scope), 12) + " " +
			padVisualRight(truncateVisual(r.Outbound, 10), 10) + " " +
			cond
		var styled string
		if i == m.routeCursor {
			styled = m.theme.rowActive.Render(row)
		} else {
			styled = m.theme.rowIdle.Render(row)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("route:row:%d", i), styled))
	}
	leftBody := strings.Join(lines, "\n")
	if w >= workspaceWideBreakpoint {
		leftBody = pinBottomInCard(leftBody, ruleBtns, h, true)
	} else {
		leftBody = leftBody + "\n\n" + ruleBtns
	}
	idx := safeIndex(m.routeCursor, len(m.customRules))
	sel := m.customRules[idx]
	detail := []string{
		m.theme.kv("优先级序号", fmt.Sprintf("#%d / 共 %d 条（优先于档位）", idx+1, len(m.customRules))),
		m.theme.kv("规则 ID / 名称", fmt.Sprintf("%s / %s", sel.ID, orDash(sel.Name))),
		m.theme.kv("生效范围", displayRuleScope(sel.Scope)),
		m.theme.kv("状态", boolBadge(m.theme, sel.Enabled, "已启用", "已禁用")),
		m.theme.kv("目标出口", sel.Outbound),
		m.theme.kv("规则集", orDash(strings.Join(sel.RuleSets, ", "))),
		m.theme.kv("域名匹配", orDash(strings.Join(sel.Domains, ", "))),
		m.theme.kv("IP 网段", orDash(strings.Join(sel.IPCIDRs, ", "))),
		"",
		m.theme.muted.Render("提示：按 a 上移/下移优先级 · 按 Del 安全删除"),
	}
	return renderRouteSplitPanes(m.theme, w, h, routeListRatio,
		paneSpec{title: "高优先级自定义规则", body: leftBody, active: true},
		paneSpec{title: "规则详情 · " + sel.ID, body: strings.Join(detail, "\n")},
	)
}

func (m Model) renderRouteOutbounds(w, h int) string {
	leftW := w
	if w >= workspaceWideBreakpoint {
		leftW, _ = splitWidths(w, routeListRatio, 0, 0)
	}
	obBtns := renderToolbarWrap(viewportContentWidth(leftW),
		m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
		m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
	)
	if len(m.outbounds) == 0 {
		emptyBtns := renderToolbarWrap(viewportContentWidth(w),
			m.zones.mark("route:add", m.theme.btnPrimary("+ 新增 n")),
			m.zones.mark("route:menu", m.theme.btnSecondary("更多操作 a")),
		)
		block := m.theme.muted.Render("暂无外部出口 — 按 n 或点击「+ 新增 n」添加 SOCKS / WireGuard / VLESS 等出口。") + "\n\n" + centerBlock(emptyBtns, viewportContentWidth(w), 0)
		emptyBody := centerBlock(block, viewportContentWidth(w), max(h-cardChromeLines, 3))
		return m.theme.renderCardSized("外部自定义出口", emptyBody, w, h, true)
	}
	lines := []string{m.theme.tableHead.Render("  " +
		padVisualRight("标签", 14) + " " +
		padVisualRight("类型", 11) + " " +
		padVisualRight("服务器地址", 20) + " " +
		padVisualRight("端口", 6) + " " +
		"前置")}
	for i, ob := range m.outbounds {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		row := prefix +
			padVisualRight(truncateVisual(ob.Tag, 14), 14) + " " +
			padVisualRight(ob.Type, 11) + " " +
			padVisualRight(truncateVisual(ob.Server, 20), 20) + " " +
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
	leftBody := strings.Join(lines, "\n")
	if w >= workspaceWideBreakpoint {
		leftBody = pinBottomInCard(leftBody, obBtns, h, true)
	} else {
		leftBody = leftBody + "\n\n" + obBtns
	}
	sel := m.outbounds[safeIndex(m.routeCursor, len(m.outbounds))]
	detail := []string{
		m.theme.kv("出口标签", sel.Tag),
		m.theme.kv("协议类型", sel.Type),
		m.theme.kv("服务器地址", fmt.Sprintf("%s:%d", sel.Server, sel.ServerPort)),
		m.theme.kv("前置出口 (Detour)", orDash(sel.Detour)),
		m.theme.kv("认证用户", orDash(sel.Username)),
		m.theme.kv("扩展选项数量", fmt.Sprintf("%d 项", len(sel.Options))),
		"",
		m.theme.muted.Render("提示：按 Del 安全删除（凭据不会明文展示）"),
	}
	return renderRouteSplitPanes(m.theme, w, h, routeListRatio,
		paneSpec{title: "外部自定义出口", body: leftBody, active: true},
		paneSpec{title: "出口详情 · " + sel.Tag, body: strings.Join(detail, "\n")},
	)
}

func (m Model) renderRouteTunnelWARP(w, h int) string {
	leftW, rightW := w, w
	if w >= workspaceWideBreakpoint {
		leftW, rightW = splitWidths(w, routeTunnelRatio, 0, 0)
	}
	warpBody := m.theme.muted.Render("未加载 WARP 状态")
	cfBody := m.theme.muted.Render("未加载固定隧道状态")
	if m.rawState != nil {
		wp := m.rawState.Routing.WARP
		credState := "未注册"
		if strings.TrimSpace(wp.PrivateKey) != "" {
			credState = "已注册凭据"
		}
		warpBody = strings.Join([]string{
			m.theme.kv("状态", boolBadge(m.theme, wp.Enabled, "已启用", "已禁用")),
			m.theme.kv("凭据状态", credState),
			m.theme.kv("接入地址", orDash(wp.Endpoint)),
			m.theme.kv("本地 IPv4 / IPv6", fmt.Sprintf("%s / %s", orDash(wp.LocalV4), orDash(wp.LocalV6))),
			m.theme.kv("Reserved", formatReservedTriple(wp.Reserved)),
			m.theme.muted.Render("启停可在「更多操作 a」切换"),
		}, "\n")
		cf := m.rawState.Tunnel.Cloudflared
		cfLines := []string{
			m.theme.kv("状态", boolBadge(m.theme, cf.Enabled, "已启用", "已禁用")),
			m.theme.kv("绑定域名", orDash(cf.Domain)),
			m.theme.kv("协议 / 抗量子", fmt.Sprintf("%s / %s", orDash(cf.Protocol), boolLabel(cf.PostQuantum))),
			m.theme.kv("CDN 优选地址", orDash(strings.Join(cf.CDNAddresses, ", "))),
		}
		if !hasCloudflaredBackend(m.rawState) {
			warnWrapped := wrapTextVisual("⚠ "+cloudflaredBackendWarning, viewportContentWidth(rightW))
			cfLines = append(cfLines, m.theme.warnText.Render(warnWrapped))
		}
		cfLines = append(cfLines, m.theme.muted.Render("启停可在「更多操作 a」切换"))
		cfBody = strings.Join(cfLines, "\n")
	}
	warpBtn := renderToolbarWrap(viewportContentWidth(leftW), m.zones.mark("route:warp", m.theme.btnPrimary("配置 WARP")))
	cfBtn := renderToolbarWrap(viewportContentWidth(rightW), m.zones.mark("route:tunnel", m.theme.btnSecondary("配置固定隧道")))
	if w >= workspaceWideBreakpoint {
		warpBody = pinBottomInCard(warpBody, warpBtn, h, true)
		cfBody = pinBottomInCard(cfBody, cfBtn, h, true)
	} else {
		warpBody = warpBody + "\n\n" + warpBtn
		cfBody = cfBody + "\n\n" + cfBtn
	}
	return renderRouteSplitPanes(m.theme, w, h, routeTunnelRatio,
		paneSpec{title: "WARP 出口", body: warpBody, active: true},
		paneSpec{title: "Cloudflare 固定隧道", body: cfBody},
	)
}
