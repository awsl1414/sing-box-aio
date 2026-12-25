package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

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
	case "p":
		return m, m.openRoutePresetForm()
	case "a":
		if m.rawState == nil {
			return m, nil
		}
		next := !m.rawState.Routing.ClientProfile.BlockAds
		return m, m.runAction("正在切换去广告...", fmt.Sprintf("去广告已切换为 %v", next), true, func(ctx context.Context) error {
			_, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{BlockAds: &next})
			return err
		})
	case "f":
		if m.rawState == nil {
			return m, nil
		}
		next := "direct"
		if m.rawState.Routing.ClientProfile.FinalPolicy == "direct" {
			next = "proxy"
		}
		return m, m.runAction("正在切换兜底策略...", "兜底策略已切换为 "+next, true, func(ctx context.Context) error {
			_, err := m.svc.RouteClientOptSet(ctx, service.RouteClientOptOptions{FinalPolicy: &next})
			return err
		})
	case "v":
		if m.rawState == nil {
			return m, nil
		}
		cur := true
		if m.rawState.Server.ClientIPv6 != nil {
			cur = *m.rawState.Server.ClientIPv6
		}
		next := !cur
		return m, m.runAction("正在切换客户端 IPv6...", fmt.Sprintf("client_ipv6 已切换为 %v", next), true, func(ctx context.Context) error {
			_, err := m.svc.ServerNetworkSet(ctx, service.ServerNetworkOptions{ClientIPv6: &next})
			return err
		})
	case "V":
		return m, m.openServerNetworkForm()
	case "m":
		return m, m.openRulesetProviderForm()
	case "s":
		return m, m.runAction("正在同步规则集缓存...", "规则集缓存同步完成", true, func(ctx context.Context) error {
			_, err := m.svc.RouteRulesetSync(ctx, routing.SyncOptions{})
			return err
		})
	case "t":
		return m, m.openRulesetScheduleForm()
	case "o":
		return m, m.openIPStrategyForm()
	case "N":
		return m, m.openNAT64Form()
	case "w":
		return m, m.openWARPForm()
	case "W":
		return m, m.toggleWARP()
	case "c":
		return m, m.openCloudflaredForm()
	case "C":
		return m, m.toggleCloudflared()
	case "n":
		switch m.routeSub {
		case routeSubServerRules:
			return m, m.openServerRuleAddForm()
		case routeSubCustomRules:
			return m, m.openCustomRuleAddForm()
		case routeSubOutbounds:
			return m, m.openOutboundAddForm()
		default:
			m.setNotice(noticeWarn, "请先用 h/l 切换到服务端规则、自定义规则或外部出口子页后按 n 新增")
			return m, m.clearNoticeLater()
		}
	case "d":
		return m, m.deleteSelectedRouteItem()
	case "K":
		return m, m.moveSelectedRouteItem(-1)
	case "J":
		return m, m.moveSelectedRouteItem(1)
	default:
		return m, nil
	}
}

func (m *Model) openRoutePresetForm() tea.Cmd {
	preset := routing.PresetBalanced
	if m.rawState != nil && m.rawState.Routing.ClientProfile.Preset != "" {
		preset = m.rawState.Routing.ClientProfile.Preset
	}
	af := newActiveForm(
		"切换客户端分流预设",
		"minimal / balanced / full，保存后自动刷新订阅缓存",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在切换预设...", "已切换分流预设为 "+preset, true, func(ctx context.Context) error {
				_, err := m.svc.RoutePresetSet(ctx, service.RoutePresetSetOptions{Preset: preset})
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("分流预设").Options(
				huh.NewOption("minimal (极简)", routing.PresetMinimal),
				huh.NewOption("balanced (标准默认含 AI/流媒体)", routing.PresetBalanced),
				huh.NewOption("full (精细全分组)", routing.PresetFull),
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
	af := newActiveForm(
		"规则集源与镜像配置",
		"Sing-box .srs 与 Mihomo .mrs 保持同源无漂移",
		m.width,
		func() tea.Cmd {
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
		huh.NewGroup(
			huh.NewSelect[string]().Title("规则集 Provider").Options(
				huh.NewOption("dustinwin (精选聚合)", "dustinwin"),
				huh.NewOption("metacubex (细粒度全量)", "metacubex"),
				huh.NewOption("custom (自定义模板)", "custom"),
			).Value(&provider),
			huh.NewSelect[string]().Title("镜像源").Options(
				huh.NewOption("github (直连)", "github"),
				huh.NewOption("jsdelivr (CDN)", "jsdelivr"),
				huh.NewOption("self-hosted (本机 sub-server)", "self-hosted"),
				huh.NewOption("custom_url (自定义前缀)", "custom_url"),
			).Value(&mirror),
			huh.NewInput().Title("自定义镜像前缀").Value(&customPrefix),
			huh.NewInput().Title("自定义 SRS 模板 ({tag})").Value(&srsTpl),
			huh.NewInput().Title("自定义 MRS 模板 ({tag})").Value(&mrsTpl),
		),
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
	af := newActiveForm(
		"规则集定时自动刷新",
		"自动同步至 systemd timer 或 Alpine cron",
		m.width,
		func() tea.Cmd {
			if !enabled {
				return m.runAction("正在禁用规则集定时任务...", "已禁用规则集定时刷新", true, func(ctx context.Context) error {
					_, err := m.svc.RouteRulesetScheduleDisable(ctx)
					return err
				})
			}
			return m.runAction("正在配置规则集定时任务...", "已更新规则集刷新周期 "+interval, true, func(ctx context.Context) error {
				_, err := m.svc.RouteRulesetScheduleSet(ctx, interval)
				return err
			})
		},
		huh.NewGroup(
			huh.NewConfirm().Title("启用规则集自动刷新").Value(&enabled),
			huh.NewInput().Title("刷新周期 (如 12h / 24h / 7d)").Value(&interval).Validate(validateInterval),
		),
	)
	return m.openForm(af)
}

func (m *Model) openIPStrategyForm() tea.Cmd {
	strategy := "prefer_ipv4"
	if m.rawState != nil && m.rawState.Routing.IPStrategy != "" {
		strategy = m.rawState.Routing.IPStrategy
	}
	af := newActiveForm(
		"服务端出站 IP 优先策略",
		"使用 sing-box 1.14 route.rules resolve 规则生效",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在更新 IP 策略...", "IP 策略已更新为 "+strategy, true, func(ctx context.Context) error {
				_, err := m.svc.RouteIPStrategySet(ctx, strategy)
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("IP 策略").Options(
				huh.NewOption("prefer_ipv4", "prefer_ipv4"),
				huh.NewOption("prefer_ipv6", "prefer_ipv6"),
				huh.NewOption("ipv4_only", "ipv4_only"),
				huh.NewOption("ipv6_only", "ipv6_only"),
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
	af := newActiveForm(
		"配置纯 IPv6 NAT64 / DNS64",
		"启用后在 sing-box dns.servers 注入 dns-nat64 并设为默认解析器",
		m.width,
		func() tea.Cmd {
			label := "已禁用 NAT64"
			if enabled {
				label = "已启用 NAT64"
				if strings.TrimSpace(dns) != "" {
					label += " (" + strings.TrimSpace(dns) + ")"
				}
			}
			return m.runAction("正在更新 NAT64 配置...", label, true, func(ctx context.Context) error {
				_, err := m.svc.SetNAT64(ctx, enabled, strings.TrimSpace(dns))
				return err
			})
		},
		huh.NewGroup(
			huh.NewConfirm().Title("启用 NAT64 DNS64 适配").Value(&enabled),
			huh.NewInput().Title("DNS64 解析器地址 (留空使用默认 2a00:1098:2b::1)").Value(&dns),
		),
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
	af := newActiveForm(
		"添加服务端出站规则",
		"至少填写规则集、域名或 IP CIDR 之一",
		m.width,
		func() tea.Cmd {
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
		huh.NewGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称").Value(&name),
			huh.NewInput().Title("目标出口 (direct/warp/block/外部tag)").Value(&outbound).Validate(validateNonEmpty("出口")),
			huh.NewInput().Title("规则集 (逗号分隔)").Value(&rulesets),
			huh.NewInput().Title("域名 (逗号分隔)").Value(&domains),
			huh.NewInput().Title("IP CIDR (逗号分隔)").Value(&cidrs),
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
	af := newActiveForm(
		"添加高优先级自定义规则",
		"按 server / client / both 作用域优先于预设生效",
		m.width,
		func() tea.Cmd {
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
		huh.NewGroup(
			huh.NewInput().Title("规则 ID").Value(&id).Validate(validateNonEmpty("规则 ID")),
			huh.NewInput().Title("规则名称").Value(&name),
			huh.NewSelect[string]().Title("作用域").Options(
				huh.NewOption("both (双端)", routing.ScopeBoth),
				huh.NewOption("server (服务端)", routing.ScopeServer),
				huh.NewOption("client (客户端)", routing.ScopeClient),
			).Value(&scope),
			huh.NewInput().Title("目标出口").Value(&outbound).Validate(validateNonEmpty("出口")),
			huh.NewInput().Title("规则集 (逗号分隔)").Value(&rulesets),
			huh.NewInput().Title("域名 (逗号分隔)").Value(&domains),
			huh.NewInput().Title("IP CIDR (逗号分隔)").Value(&cidrs),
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
	af := newActiveForm(
		"配置双栈输出模式与客户端 IPv6",
		"output_ip_mode=both 在双栈机器上输出独立 v4/v6 节点；v4/v6 时联动 prefer_output_ip",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在更新双栈输出配置...", fmt.Sprintf("已更新 output_ip_mode=%s client_ipv6=%v", orDash(outputMode), clientIPv6), true, func(ctx context.Context) error {
				_, err := m.svc.ServerNetworkSet(ctx, service.ServerNetworkOptions{
					OutputIPMode: &outputMode,
					ClientIPv6:   &clientIPv6,
					Apply:        applyNow,
				})
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("输出 IP 模式 (output_ip_mode)").Options(
				huh.NewOption("跟随 prefer_output_ip (默认)", ""),
				huh.NewOption("仅 IPv4 (v4)", "v4"),
				huh.NewOption("仅 IPv6 (v6)", "v6"),
				huh.NewOption("双栈分离 (both)", "both"),
			).Value(&outputMode),
			huh.NewConfirm().Title("启用客户端配置 IPv6 (client_ipv6)").Value(&clientIPv6),
			huh.NewConfirm().Title("同时触发服务端原子 Apply").Value(&applyNow),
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
	insecure := false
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
	af := newActiveForm(
		"添加外部自定义出口",
		"支持 socks/http/wireguard/vless/hysteria2/anytls/shadowsocks 及无环 detour 链式落地",
		m.width,
		func() tea.Cmd {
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
				if insecure {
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
				if insecure {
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
				if insecure {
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
		huh.NewGroup(
			huh.NewInput().Title("出口 Tag").Value(&tag).Validate(validateNonEmpty("Tag")),
			huh.NewSelect[string]().Title("出口类型").Options(
				huh.NewOption("socks", "socks"),
				huh.NewOption("http", "http"),
				huh.NewOption("wireguard", "wireguard"),
				huh.NewOption("vless", "vless"),
				huh.NewOption("hysteria2", "hysteria2"),
				huh.NewOption("anytls", "anytls"),
				huh.NewOption("shadowsocks", "shadowsocks"),
			).Value(&obType),
			huh.NewInput().Title("服务器地址").Value(&server).Validate(validateNonEmpty("服务器")),
			huh.NewInput().Title("端口").Value(&portStr).Validate(validateRequiredPort),
			huh.NewInput().Title("Detour 前置出口 tag (可选)").Value(&detour),
			huh.NewInput().Title("用户名 (socks/http 可选)").Value(&user),
			huh.NewInput().Title("密码 (socks/http/hy2/anytls/ss)").EchoMode(huh.EchoModePassword).Value(&pass),
			huh.NewInput().Title("UUID (仅 vless)").Value(&uuid),
			huh.NewInput().Title("SS 加密方法 (仅 shadowsocks)").Value(&method),
			huh.NewInput().Title("TLS SNI (vless/hy2/anytls)").Value(&sni),
			huh.NewConfirm().Title("跳过 TLS 校验 insecure (vless/hy2/anytls)").Value(&insecure),
			huh.NewInput().Title("Reality public_key (仅 vless)").Value(&publicKey),
			huh.NewInput().Title("Reality short_id (仅 vless)").Value(&shortID),
			huh.NewInput().Title("Flow (仅 vless, 如 xtls-rprx-vision)").Value(&flow),
			huh.NewInput().Title("混淆类型 obfs_type (仅 hysteria2)").Value(&obfsType),
			huh.NewInput().Title("混淆密码 obfs_password (仅 hysteria2)").EchoMode(huh.EchoModePassword).Value(&obfsPass),
			huh.NewInput().Title("WireGuard private_key (仅 wireguard)").EchoMode(huh.EchoModePassword).Value(&wgPrivKey),
			huh.NewInput().Title("WireGuard peer_public_key (仅 wireguard)").Value(&wgPeerPubKey),
			huh.NewInput().Title("WireGuard local_address (CIDR 逗号分隔)").Placeholder("172.16.0.2/32,fd00::2/128").Value(&wgLocalAddrs),
			huh.NewInput().Title("WireGuard allowed_ips (可选, 默认全路由)").Placeholder("0.0.0.0/0,::/0").Value(&wgAllowedIPs),
			huh.NewInput().Title("WireGuard preshared_key (可选)").EchoMode(huh.EchoModePassword).Value(&wgPSK),
			huh.NewInput().Title("WireGuard mtu (可选)").Value(&wgMTU).Validate(validateOptionalInt("MTU", 1)),
			huh.NewInput().Title("WireGuard reserved (可选, 如 0,0,0)").Value(&wgReserved),
		),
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

	af := newActiveForm(
		"WARP-WireGuard 出口配置",
		"支持自动注册新设备或手动导入自有/WARP+ 凭据（严禁硬编码回退）",
		m.width,
		func() tea.Cmd {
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
		huh.NewGroup(
			huh.NewSelect[string]().Title("操作方式").Options(
				huh.NewOption("向 Cloudflare 自动注册新设备", "register"),
				huh.NewOption("手动导入 WireGuard 凭据", "import"),
			).Value(&mode),
			huh.NewInput().Title("PrivateKey (仅导入模式)").EchoMode(huh.EchoModePassword).Value(&privKey),
			huh.NewInput().Title("Local IPv4 (仅导入模式)").Value(&localV4),
			huh.NewInput().Title("Local IPv6 (仅导入模式)").Value(&localV6),
			huh.NewInput().Title("Endpoint").Value(&endpoint),
			huh.NewInput().Title("Reserved (3 个整数逗号分隔)").Value(&reserved),
		),
	)
	return m.openForm(af)
}

func (m *Model) toggleWARP() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	if m.rawState.Routing.WARP.Enabled {
		return m.runAction("正在禁用 WARP...", "已禁用 WARP 出口", true, func(ctx context.Context) error {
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
	af := newActiveForm(
		"原生 Cloudflared 固定隧道配置",
		"使用 sing-box 1.14 内置 cloudflared inbound，零外部二进制",
		m.width,
		func() tea.Cmd {
			addrList := splitCSV(cdnAddrs)
			return m.runAction("正在保存 Cloudflared 配置...", "Cloudflared 配置已更新", true, func(ctx context.Context) error {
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
		huh.NewGroup(
			huh.NewConfirm().Title("启用 Cloudflared 固定隧道").Value(&enabled),
			huh.NewInput().Title("Tunnel Token").EchoMode(huh.EchoModePassword).Value(&token),
			huh.NewInput().Title("绑定域名").Value(&domain),
			huh.NewSelect[string]().Title("传输协议").Options(
				huh.NewOption("auto", "auto"),
				huh.NewOption("quic", "quic"),
				huh.NewOption("http2", "http2"),
			).Value(&proto),
			huh.NewConfirm().Title("启用抗量子 (Post-Quantum)").Value(&pq),
			huh.NewInput().Title("CDN 优选地址 (兼容旧字段)").Value(&cdnAddr),
			huh.NewInput().Title("CDN 多优选地址 (逗号分隔，留空清空)").Value(&cdnAddrs),
		),
	)
	return m.openForm(af)
}

func (m *Model) toggleCloudflared() tea.Cmd {
	if m.rawState == nil {
		return nil
	}
	if m.rawState.Tunnel.Cloudflared.Enabled {
		return m.runAction("正在禁用 Cloudflared...", "已禁用 Cloudflared 隧道", true, func(ctx context.Context) error {
			_, err := m.svc.TunnelCloudflaredDisable(ctx)
			return err
		})
	}
	return m.runAction("正在启用 Cloudflared...", "已启用 Cloudflared 隧道", true, func(ctx context.Context) error {
		_, err := m.svc.TunnelCloudflaredEnable(ctx)
		return err
	})
}

func (m *Model) deleteSelectedRouteItem() tea.Cmd {
	switch m.routeSub {
	case routeSubServerRules:
		if len(m.serverRules) == 0 {
			return nil
		}
		id := m.serverRules[safeIndex(m.routeCursor, len(m.serverRules))].ID
		return m.runAction("正在删除规则...", "已删除服务端规则 "+id, true, func(ctx context.Context) error {
			_, err := m.svc.RouteServerRuleDel(ctx, id)
			return err
		})
	case routeSubCustomRules:
		if len(m.customRules) == 0 {
			return nil
		}
		id := m.customRules[safeIndex(m.routeCursor, len(m.customRules))].ID
		return m.runAction("正在删除自定义规则...", "已删除自定义规则 "+id, true, func(ctx context.Context) error {
			_, err := m.svc.RouteCustomRuleDel(ctx, id)
			return err
		})
	case routeSubOutbounds:
		if len(m.outbounds) == 0 {
			return nil
		}
		tag := m.outbounds[safeIndex(m.routeCursor, len(m.outbounds))].Tag
		return m.runAction("正在删除外部出口...", "已删除外部出口 "+tag, true, func(ctx context.Context) error {
			_, err := m.svc.RouteOutboundDel(ctx, tag)
			return err
		})
	default:
		return nil
	}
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
		if i == m.routeSub {
			tabs = append(tabs, m.theme.subActive.Render(routeSubLabels[i]))
		} else {
			tabs = append(tabs, m.theme.subIdle.Render(routeSubLabels[i]))
		}
	}
	subBar := strings.Join(tabs, " ")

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
			outputMode = orDash(m.rawState.Server.PreferOutputIP) + " (default)"
		}
		if m.rawState.Server.ClientIPv6 != nil {
			clientIPv6 = *m.rawState.Server.ClientIPv6
		}
	}
	nat64Line := boolText(m.theme, nat64On, "开启", "关闭")
	if nat64On {
		nat64Line += " (" + nat64DNS + ")"
	}
	lines := []string{
		m.theme.kv("当前预设", m.theme.accent.Render(preset)),
		m.theme.kv("去广告 (block_ads)", boolText(m.theme, blockAds, "开启", "关闭")),
		m.theme.kv("兜底策略 (final)", finalPolicy),
		m.theme.kv("双栈输出 (output_ip_mode)", outputMode),
		m.theme.kv("客户端 IPv6 (client_ipv6)", boolText(m.theme, clientIPv6, "开启", "关闭")),
		m.theme.kv("服务端 IP 策略", ipStrat),
		m.theme.kv("NAT64 DNS64", nat64Line),
		"",
		m.theme.tableHead.Render("可用预设档位:"),
	}
	for _, p := range m.presets {
		marker := "  "
		if p.Name == preset {
			marker = "● "
		}
		lines = append(lines, fmt.Sprintf("%s%-10s %s (%d 组)", marker, p.Name, p.Description, len(p.Groups)))
	}
	lines = append(lines, "", m.theme.muted.Render("快捷键: p 切换预设 · v 切换 client_ipv6 · V 配置双栈输出 · a 去广告 · f 兜底 · o IP 策略 · N NAT64"))
	return m.theme.renderCard("客户端分流档案与 IP 策略", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteRulesets(w int) string {
	if m.rulesets == nil {
		return m.theme.renderCard("统一规则集中心", m.theme.muted.Render("暂无规则集信息，请按 r 刷新。"), w, true)
	}
	cfg := m.rulesets.Config
	meta := strings.Join([]string{
		m.theme.kv("Provider", orDash(cfg.Provider)),
		m.theme.kv("镜像", orDash(cfg.Mirror)),
		m.theme.kv("缓存目录", orDash(cfg.CacheDir)),
		m.theme.kv("自动刷新", fmt.Sprintf("%s (%s)", boolText(m.theme, cfg.Schedule.Enabled, "ON", "OFF"), orDash(cfg.Schedule.Interval))),
	}, "\n")

	lines := []string{m.theme.tableHead.Render(fmt.Sprintf("  %-18s %-8s %-10s %-7s %-7s %s", "逻辑名", "类型", "源", "SRS", "MRS", "回退源"))}
	for i, it := range m.rulesets.Items {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		srs := boolBadge(m.theme, it.SRSCached, "CACHED", "MISS  ")
		mrs := boolBadge(m.theme, it.MRSCached, "CACHED", "MISS  ")
		row := fmt.Sprintf("%s%-18s %-8s %-10s %s %s %s", prefix, truncateVisual(it.Name, 18), orDash(it.Kind), orDash(it.Provider), srs, mrs, orDash(it.FallbackProvider))
		if i == m.routeCursor {
			lines = append(lines, m.theme.rowActive.Render(row))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(row))
		}
	}
	return m.theme.renderCard("规则集配置 (m 切换源/镜像 · s 立即同步 · t 调度)", meta, w, false) + "\n" +
		m.theme.renderCard("规则集本地缓存状态", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteServerRules(w int) string {
	if len(m.serverRules) == 0 {
		return m.theme.renderCard("服务端出站分流规则", m.theme.muted.Render("暂无规则 — 按 n 新增规则，K/J 调整顺序，d 删除。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render(fmt.Sprintf("  %-14s %-16s %-12s %s", "ID", "名称", "出口", "匹配条件"))}
	for i, r := range m.serverRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("rs=%v dom=%v ip=%v", r.RuleSets, r.Domains, r.IPCIDRs)
		row := fmt.Sprintf("%s%-14s %-16s %-12s %s", prefix, truncateVisual(r.ID, 14), truncateVisual(orDash(r.Name), 16), r.Outbound, cond)
		if i == m.routeCursor {
			lines = append(lines, m.theme.rowActive.Render(row))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(row))
		}
	}
	return m.theme.renderCard("服务端出站分流规则 (n 新增 · K/J 排序 · d 删除)", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteCustomRules(w int) string {
	if len(m.customRules) == 0 {
		return m.theme.renderCard("用户高优先级自定义规则", m.theme.muted.Render("暂无自定义规则 — 按 n 新增，K/J 排序，d 删除。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render(fmt.Sprintf("  %-14s %-8s %-12s %s", "ID", "作用域", "出口", "匹配条件"))}
	for i, r := range m.customRules {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		cond := fmt.Sprintf("rs=%v dom=%v ip=%v", r.RuleSets, r.Domains, r.IPCIDRs)
		row := fmt.Sprintf("%s%-14s %-8s %-12s %s", prefix, truncateVisual(r.ID, 14), r.Scope, r.Outbound, cond)
		if i == m.routeCursor {
			lines = append(lines, m.theme.rowActive.Render(row))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(row))
		}
	}
	return m.theme.renderCard("用户高优先级自定义规则 (n 新增 · K/J 排序 · d 删除)", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteOutbounds(w int) string {
	if len(m.outbounds) == 0 {
		return m.theme.renderCard("自定义外部出口", m.theme.muted.Render("暂无外部出口 — 按 n 添加 socks/http/wireguard/vless/hysteria2/anytls/shadowsocks 出口（支持 detour）。"), w, true)
	}
	lines := []string{m.theme.tableHead.Render(fmt.Sprintf("  %-14s %-11s %-22s %-6s %s", "Tag", "类型", "地址", "端口", "Detour"))}
	for i, ob := range m.outbounds {
		prefix := "  "
		if i == m.routeCursor {
			prefix = "▸ "
		}
		row := fmt.Sprintf("%s%-14s %-11s %-22s %-6d %s", prefix, truncateVisual(ob.Tag, 14), ob.Type, truncateVisual(ob.Server, 22), ob.ServerPort, orDash(ob.Detour))
		if i == m.routeCursor {
			lines = append(lines, m.theme.rowActive.Render(row))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(row))
		}
	}
	return m.theme.renderCard("自定义外部出口 (n 新增 · d 删除)", strings.Join(lines, "\n"), w, true)
}

func (m Model) renderRouteTunnelWARP(w int) string {
	warpBody := m.theme.muted.Render("未加载 WARP 状态")
	cfBody := m.theme.muted.Render("未加载 Cloudflared 状态")
	if m.rawState != nil {
		wp := m.rawState.Routing.WARP
		warpBody = strings.Join([]string{
			m.theme.kv("状态", boolBadge(m.theme, wp.Enabled, "ON", "OFF")),
			m.theme.kv("Endpoint", orDash(wp.Endpoint)),
			m.theme.kv("Local v4 / v6", fmt.Sprintf("%s / %s", orDash(wp.LocalV4), orDash(wp.LocalV6))),
			m.theme.kv("Reserved", fmt.Sprintf("%v", wp.Reserved)),
			m.theme.muted.Render("快捷键: w 注册/导入 · W 启停"),
		}, "\n")
		cf := m.rawState.Tunnel.Cloudflared
		cfBody = strings.Join([]string{
			m.theme.kv("状态", boolBadge(m.theme, cf.Enabled, "ON", "OFF")),
			m.theme.kv("绑定域名", orDash(cf.Domain)),
			m.theme.kv("协议/抗量子", fmt.Sprintf("%s / %v", orDash(cf.Protocol), cf.PostQuantum)),
			m.theme.kv("CDN 优选地址", orDash(cf.CDNAddress)),
			m.theme.kv("CDN 多优选", orDash(strings.Join(cf.CDNAddresses, ", "))),
			m.theme.muted.Render("快捷键: c 配置 · C 启停"),
		}, "\n")
	}
	return m.theme.renderCard("WARP-WireGuard 出口", warpBody, w, true) + "\n" +
		m.theme.renderCard("原生 Cloudflared 固定隧道", cfBody, w, false)
}
