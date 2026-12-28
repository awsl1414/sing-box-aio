package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func (m Model) updateProtocols(key string) (tea.Model, tea.Cmd) {
	if len(m.protocols) == 0 {
		return m, nil
	}
	switch key {
	case "j", "down":
		m.protoCursor = moveCursor(m.protoCursor, 1, len(m.protocols))
		return m, nil
	case "k", "up":
		m.protoCursor = moveCursor(m.protoCursor, -1, len(m.protocols))
		return m, nil
	case "space", "enter":
		return m, m.toggleSelectedProtocol()
	case "e":
		return m, m.openProtoEditForm(m.protocols[m.protoCursor])
	case "a":
		return m, m.openProtocolActionMenu(m.protocols[m.protoCursor])
	default:
		return m, nil
	}
}

func (m *Model) toggleSelectedProtocol() tea.Cmd {
	if len(m.protocols) == 0 {
		return nil
	}
	p := m.protocols[safeIndex(m.protoCursor, len(m.protocols))]
	if p.Enabled {
		return m.runAction("正在禁用 "+p.DisplayName+"...", "已禁用 "+p.DisplayName, true, func(ctx context.Context) error {
			_, err := m.svc.ProtoDisable(ctx, p.Name)
			return err
		})
	}
	if !p.Ready {
		return m.openProtocolReadinessGuide(p)
	}
	return m.runAction("正在启用 "+p.DisplayName+"...", "已启用 "+p.DisplayName, true, func(ctx context.Context) error {
		_, err := m.svc.ProtoEnable(ctx, p.Name, service.ProtoEnableOptions{})
		return err
	})
}

func (m *Model) openProtocolReadinessGuide(p service.ProtocolSummary) tea.Cmd {
	domainTags := protocol.DomainCertTags(m.rawState)
	if p.Name == "naive" && len(domainTags) == 0 {
		return m.openActionMenu(
			"启用 NaiveProxy 前需先配置真实域名证书",
			"NaiveProxy 强依赖真实域名证书（不支持内置自签证书）；Clash/Mihomo 需内核 >= 1.19.36",
			helpProtocols,
			[]actionItem{
				{
					Label: "前往「3 证书中心」配置 ACME 或导入域名证书",
					Desc:  "添加真实域名证书后即可返回启用",
					Value: "go_certs",
				},
				{
					Label: "暂不启用",
					Desc:  "返回协议列表",
					Value: "cancel",
				},
			},
			func(m *Model, choice string) tea.Cmd {
				if choice == "go_certs" {
					return func() tea.Msg {
						return switchTabMsg{tab: viewCerts}
					}
				}
				return nil
			},
		)
	}
	return m.openProtoEditFormWithMode(p, true)
}

func (m *Model) randomPortSelectedProtocol(p service.ProtocolSummary) tea.Cmd {
	preferCDN := m.isCDNProtocol(p.Name)
	return m.runActionMsg("正在为 "+p.DisplayName+" 分配随机空闲端口...", true, func(ctx context.Context) (string, noticeKind, error) {
		res, err := m.svc.PortSetRandom(ctx, p.Name, preferCDN)
		if err != nil {
			return "随机分配端口", noticeErr, err
		}
		summary := fmt.Sprintf("已为 %s 分配随机空闲端口 %d", p.DisplayName, res.Port)
		if len(res.Warnings) > 0 {
			return summary + " · " + strings.Join(res.Warnings, "; "), noticeWarn, nil
		}
		return summary, noticeOK, nil
	})
}

func (m Model) protocolContext(p service.ProtocolSummary) string {
	stateLabel := "已禁用"
	if p.Enabled {
		stateLabel = "已启用"
	} else if !p.Ready {
		stateLabel = "待配置"
	}
	parts := []string{
		fmt.Sprintf("当前: %s", p.DisplayName),
		stateLabel,
		fmt.Sprintf("端口 %d", p.Port),
	}
	if hop := service.FormatHopPorts(p.HopPorts); hop != "" {
		parts = append(parts, "跳跃 "+hop)
	}
	if extra := service.FormatExtraPorts(p.ExtraPorts); extra != "" {
		parts = append(parts, "复用 "+extra)
	}
	if ref := strings.TrimSpace(p.CertRef); ref != "" {
		parts = append(parts, "证书 "+displayCertRef(ref))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) openProtocolActionMenu(p service.ProtocolSummary) tea.Cmd {
	toggleLabel := "启用该协议"
	toggleDesc := "启动监听并自动放行防火墙端口"
	if p.Enabled {
		toggleLabel = "禁用该协议"
		toggleDesc = "停用监听并从订阅节点中移除"
	} else if !p.Ready {
		toggleLabel = "配置并启用"
		if p.Name == "naive" && len(protocol.DomainCertTags(m.rawState)) == 0 {
			toggleDesc = "需先前往证书中心配置真实域名证书"
		} else {
			toggleDesc = "补全前置条件后一步保存并启用"
		}
	}
	items := []actionItem{
		{Label: toggleLabel, Desc: toggleDesc, Value: "toggle"},
		{Label: "编辑端口与参数", Desc: "支持基础设置与可选展开进阶调优", Value: "edit"},
		{Label: "随机分配空闲端口", Desc: "自动避开本机已占用端口", Value: "random_port"},
		{Label: "重置连接凭据", Desc: "重新生成密码/密钥（需安全确认）", Value: "reset_cred"},
	}
	if p.Name == "vless_reality" {
		items = append([]actionItem{
			{Label: "实测推荐伪装域名 (SNI)", Desc: "本机并发检测 TLSv1.3 + h2 与握手延迟并一键应用", Value: "probe_sni"},
		}, items...)
	}
	if p.Name == "hysteria2" || p.Name == "tuic_v5" {
		items = append(items,
			actionItem{Label: "添加跳跃/复用端口", Desc: "增强 UDP 抗干扰能力", Value: "hop_add"},
			actionItem{Label: "移除跳跃/复用端口", Desc: "取消指定跳跃或复用端口", Value: "hop_del"},
		)
	}
	return m.openActionMenuWithContext(
		"更多操作 · "+p.DisplayName,
		m.protocolContext(p),
		"包含中低频调优与高危凭据重置（常用操作已直出）",
		helpProtocols,
		items,
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "toggle":
				if !p.Enabled && !p.Ready {
					return func() tea.Msg {
						return openProtoReadinessGuideMsg{proto: p}
					}
				}
				return m.toggleSelectedProtocol()
			case "edit":
				return m.openProtoEditForm(p)
			case "probe_sni":
				return m.runSNIProbeCmd(p)
			case "random_port":
				return m.randomPortSelectedProtocol(p)
			case "reset_cred":
				return m.openConfirmDialogWithContext(
					"确认重置 "+p.DisplayName+" 连接凭据？",
					m.protocolContext(p),
					"将重新生成该协议的密码或密钥，旧客户端需重新拉取订阅才能连接。",
					"确认重置",
					"取消",
					helpFormProtocol,
					false,
					func(m *Model) tea.Cmd {
						return m.runAction("正在重置 "+p.DisplayName+" 凭据...", "已重置 "+p.DisplayName+" 凭据", true, func(ctx context.Context) error {
							_, err := m.svc.ProtoResetUUID(ctx, p.Name)
							return err
						})
					},
				)
			case "hop_add":
				return m.openPortHopAddForm(p)
			case "hop_del":
				return m.openPortHopDelForm(p)
			default:
				return nil
			}
		},
	)
}

func (m *Model) runSNIProbeCmd(p service.ProtocolSummary) tea.Cmd {
	tick := m.beginRead("正在实测推荐伪装域名 (SNI)...")
	svc := m.svc
	display := p.DisplayName
	work := func() tea.Msg {
		results, err := svc.CheckRealitySNI(context.Background(), nil)
		return sniProbeLoadedMsg{protoDisplay: display, results: results, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) openSNIProbeResultMenu(protoDisplay string, results []sys.SNIProbeResult) tea.Cmd {
	if len(results) == 0 {
		m.setNotice(noticeWarn, "未返回任何 SNI 实测结果")
		return m.clearNoticeLater()
	}
	byHost := make(map[string]sys.SNIProbeResult, len(results))
	items := make([]actionItem, 0, len(results)+1)
	okCount := 0
	for _, r := range results {
		byHost[r.Host] = r
		tlsLabel := orDash(r.TLSVersion)
		alpnLabel := orDash(r.ALPN)
		if r.OK {
			okCount++
			items = append(items, actionItem{
				Label: fmt.Sprintf("%s — ✓ %dms · %s / %s", r.Host, r.HandshakeMS, tlsLabel, alpnLabel),
				Desc:  "点击立即应用为 VLESS-Reality 伪装域名并重载",
				Value: r.Host,
			})
		} else {
			desc := r.Note
			if strings.TrimSpace(desc) == "" {
				desc = "不满足 TLSv1.3 + h2，不建议选用"
			}
			items = append(items, actionItem{
				Label: fmt.Sprintf("%s — ✗ %dms · %s / %s", r.Host, r.HandshakeMS, tlsLabel, alpnLabel),
				Desc:  desc,
				Value: r.Host,
			})
		}
	}
	items = append(items, actionItem{
		Label: "暂不修改",
		Desc:  "关闭实测菜单并保留当前伪装域名",
		Value: "__cancel__",
	})
	desc := fmt.Sprintf("共检测 %d 个候选域名，合格 %d 个（合格项已按握手延迟升序排在前面）", len(results), okCount)
	if okCount == 0 {
		desc = "未检测到满足 TLSv1.3 + h2 的合格域名，请勿盲目切换"
	}
	return m.openActionMenu(
		"实测推荐伪装域名 (SNI) · "+protoDisplay,
		desc,
		helpProtocols,
		items,
		func(m *Model, choice string) tea.Cmd {
			if choice == "" || choice == "__cancel__" {
				return nil
			}
			r, ok := byHost[choice]
			if !ok {
				return nil
			}
			if !r.OK {
				reason := r.Note
				if strings.TrimSpace(reason) == "" {
					reason = "不满足 TLSv1.3 + h2"
				}
				host := r.Host
				return func() tea.Msg {
					return actionDoneMsg{
						summary: fmt.Sprintf("已跳过不合格域名 %s：%s", host, reason),
						kind:    noticeWarn,
						refresh: false,
					}
				}
			}
			host := r.Host
			return m.runActionMsg(
				"正在应用伪装域名 "+host+"...",
				true,
				func(ctx context.Context) (string, noticeKind, error) {
					res, err := m.svc.ProtoSet(ctx, "vless_reality", service.ProtoSetOptions{
						SNI: &host,
					})
					if err != nil {
						return "应用伪装域名 " + host, noticeErr, err
					}
					summary := fmt.Sprintf("已将 VLESS-Reality 伪装域名切换为 %s 并重载生效", host)
					if res != nil && len(res.Warnings) > 0 {
						return summary + " · " + strings.Join(res.Warnings, "; "), noticeWarn, nil
					}
					return summary, noticeOK, nil
				},
			)
		},
	)
}

func (m *Model) openProtoEditForm(p service.ProtocolSummary) tea.Cmd {
	return m.openProtoEditFormWithMode(p, false)
}

func (m *Model) certRefSelectOptions(includeSelfSigned bool, current string) []huh.Option[string] {
	var opts []huh.Option[string]
	seen := make(map[string]bool)
	add := func(label, val string) {
		if seen[val] {
			return
		}
		seen[val] = true
		opts = append(opts, huh.NewOption(label, val))
	}
	if includeSelfSigned {
		add("self_signed（内置自签，免域名）", "self_signed")
	}
	if m.rawState != nil {
		for _, cp := range m.rawState.Certificates.Providers {
			if tag := strings.TrimSpace(cp.Tag); tag != "" {
				add(fmt.Sprintf("%s（Provider: %s）", tag, cp.Type), tag)
			}
		}
		for _, mc := range m.rawState.Certificates.Managed {
			if tag := strings.TrimSpace(mc.Tag); tag != "" {
				add(fmt.Sprintf("%s（托管证书）", tag), tag)
			}
		}
	}
	if cur := strings.TrimSpace(current); cur != "" && !seen[cur] && (includeSelfSigned || cur != "self_signed") {
		add(cur+"（当前值）", cur)
	}
	if len(opts) == 0 {
		add("（暂无可选证书）", "")
	}
	return opts
}

func (m *Model) openProtoEditFormWithMode(p service.ProtocolSummary, enableOnSubmit bool) tea.Cmd {
	portStr := strconv.Itoa(p.Port)
	sni := ""
	certRef := p.CertRef
	path := ""
	cdnHost := ""
	cdnAddrs := ""
	obfsType := ""
	obfsPass := ""
	obfsMinStr := ""
	obfsMaxStr := ""
	hopMax := ""
	bbrProfile := ""
	upMbpsStr := "0"
	downMbpsStr := "0"
	ipMode := ""
	ssMethod := ""
	uuid := ""
	password := ""
	username := ""
	stlsPassword := ""
	ssPassword := ""
	tlsOn := false
	quicOn := false
	echOn := false
	showAdvanced := false

	if m.rawState != nil {
		pr := m.rawState.Protocols
		switch p.Name {
		case "vless_reality":
			sni = pr.VLESSReality.SNI
			uuid = pr.VLESSReality.UUID
			ipMode = pr.VLESSReality.IPMode
		case "hysteria2":
			password = pr.Hysteria2.Password
			obfsType = pr.Hysteria2.Obfs.Type
			obfsPass = pr.Hysteria2.Obfs.Password
			if pr.Hysteria2.Obfs.MinPacketSize > 0 {
				obfsMinStr = strconv.Itoa(pr.Hysteria2.Obfs.MinPacketSize)
			}
			if pr.Hysteria2.Obfs.MaxPacketSize > 0 {
				obfsMaxStr = strconv.Itoa(pr.Hysteria2.Obfs.MaxPacketSize)
			}
			hopMax = pr.Hysteria2.HopIntervalMax
			bbrProfile = pr.Hysteria2.BBRProfile
			upMbpsStr = strconv.Itoa(pr.Hysteria2.UpMbps)
			downMbpsStr = strconv.Itoa(pr.Hysteria2.DownMbps)
			ipMode = pr.Hysteria2.IPMode
		case "anytls":
			password = pr.AnyTLS.Password
			ipMode = pr.AnyTLS.IPMode
		case "tuic_v5":
			uuid = pr.TUICv5.UUID
			password = pr.TUICv5.Password
			ipMode = pr.TUICv5.IPMode
		case "vmess_ws":
			uuid = pr.VMessWS.UUID
			path = pr.VMessWS.Path
			tlsOn = pr.VMessWS.TLS
			cdnHost = pr.VMessWS.CDNHost
			cdnAddrs = strings.Join(pr.VMessWS.CDNAddresses, ",")
		case "naive":
			username = pr.Naive.Username
			password = pr.Naive.Password
			quicOn = pr.Naive.QUIC
		case "shadowtls_ss2022":
			sni = pr.ShadowTLSSS2022.SNI
			stlsPassword = pr.ShadowTLSSS2022.STLSPassword
			ssMethod = pr.ShadowTLSSS2022.SSMethod
			ssPassword = pr.ShadowTLSSS2022.SSPassword
			ipMode = pr.ShadowTLSSS2022.IPMode
		case "vless_httpupgrade_ech":
			uuid = pr.VLESSHTTPUpgradeECH.UUID
			path = pr.VLESSHTTPUpgradeECH.Path
			echOn = pr.VLESSHTTPUpgradeECH.ECHEnabled
			cdnHost = pr.VLESSHTTPUpgradeECH.CDNHost
			cdnAddrs = strings.Join(pr.VLESSHTTPUpgradeECH.CDNAddresses, ",")
		}
	}

	ipModeField := func() huh.Field {
		return huh.NewSelect[string]().Title("节点 IP 输出方式（覆盖全局）").Options(
			huh.NewOption("跟随全局设置", ""),
			huh.NewOption("仅 IPv4", "v4"),
			huh.NewOption("仅 IPv6", "v6"),
			huh.NewOption("双栈分离（同时生成 v4/v6 节点）", "both"),
		).Value(&ipMode)
	}

	basicFields := []huh.Field{
		huh.NewInput().Title("监听端口").Value(&portStr).Validate(validateRequiredPort),
	}
	var advancedFields []huh.Field

	switch p.Name {
	case "vless_reality":
		basicFields = append(basicFields,
			huh.NewInput().Title("伪装域名 (SNI)").Value(&sni).Validate(validateNonEmpty("伪装域名")),
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
		)
		advancedFields = append(advancedFields, ipModeField())
	case "hysteria2":
		basicFields = append(basicFields,
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewSelect[string]().Title("证书引用（自签或托管证书）").Options(m.certRefSelectOptions(true, certRef)...).Value(&certRef),
		)
		advancedFields = append(advancedFields,
			huh.NewSelect[string]().Title("流量混淆类型").Options(
				huh.NewOption("无混淆（全客户端通用，推荐）", ""),
				huh.NewOption("salamander（跨客户端混淆）", "salamander"),
				huh.NewOption("gecko（仅 sing-box 1.14+，Clash/Mihomo 不支持）", "gecko"),
			).Value(&obfsType),
			huh.NewInput().Title("混淆密码").EchoMode(huh.EchoModePassword).Value(&obfsPass),
			huh.NewInput().Title("gecko 最小包长（留空或 0 使用默认）").Value(&obfsMinStr).Validate(validateOptionalInt("gecko 最小包长", 0)),
			huh.NewInput().Title("gecko 最大包长（留空或 0 使用默认）").Value(&obfsMaxStr).Validate(validateOptionalInt("gecko 最大包长", 0)),
			huh.NewInput().Title("端口跳跃最大间隔（如 60s）").Value(&hopMax),
			huh.NewSelect[string]().Title("拥塞控制档位 (BBR)").Options(
				huh.NewOption("standard（均衡）", "standard"),
				huh.NewOption("aggressive（激进）", "aggressive"),
				huh.NewOption("conservative（保守）", "conservative"),
			).Value(&bbrProfile),
			huh.NewInput().Title("Brutal 上行带宽 Mbps（0 为关闭，勿超实测瓶颈）").Value(&upMbpsStr).Validate(validateOptionalInt("上行带宽", 0)),
			huh.NewInput().Title("Brutal 下行带宽 Mbps（0 为关闭，高丢包会增加流量消耗）").Value(&downMbpsStr).Validate(validateOptionalInt("下行带宽", 0)),
			ipModeField(),
		)
	case "anytls":
		basicFields = append(basicFields,
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewSelect[string]().Title("证书引用（自签或托管证书）").Options(m.certRefSelectOptions(true, certRef)...).Value(&certRef),
		)
		advancedFields = append(advancedFields, ipModeField())
	case "tuic_v5":
		basicFields = append(basicFields,
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewSelect[string]().Title("证书引用（自签或托管证书）").Options(m.certRefSelectOptions(true, certRef)...).Value(&certRef),
		)
		advancedFields = append(advancedFields, ipModeField())
	case "vmess_ws":
		if enableOnSubmit && !tlsOn && strings.TrimSpace(cdnHost) == "" {
			tlsOn = true
		}
		if enableOnSubmit && strings.TrimSpace(certRef) == "" {
			if tags := protocol.DomainCertTags(m.rawState); len(tags) > 0 {
				certRef = tags[0]
			} else {
				certRef = "self_signed"
			}
		}
		basicFields = append(basicFields,
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
			huh.NewInput().Title("WebSocket 路径").Value(&path),
			newConfirmField("启用 TLS 加密", "开启", "关闭", &tlsOn),
			huh.NewSelect[string]().Title("证书引用（启用 TLS 时必填）").Options(m.certRefSelectOptions(true, certRef)...).Value(&certRef),
			huh.NewInput().Title("CDN 伪装域名 (Host，直连 TLS 可留空)").Value(&cdnHost),
		)
		advancedFields = append(advancedFields,
			huh.NewInput().Title("CDN 优选地址（逗号分隔，留空清空）").Value(&cdnAddrs),
		)
	case "naive":
		if strings.TrimSpace(certRef) == "" || strings.TrimSpace(certRef) == "self_signed" {
			if tags := protocol.DomainCertTags(m.rawState); len(tags) > 0 {
				certRef = tags[0]
			}
		}
		basicFields = append(basicFields,
			huh.NewInput().Title("用户名").Value(&username),
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewSelect[string]().Title("真实域名证书（不支持自签）").Options(m.certRefSelectOptions(false, certRef)...).Value(&certRef),
		)
		advancedFields = append(advancedFields,
			newConfirmField("启用 QUIC (HTTP/3)", "开启", "关闭", &quicOn),
		)
	case "shadowtls_ss2022":
		basicFields = append(basicFields,
			huh.NewInput().Title("伪装域名 (SNI)").Value(&sni),
			huh.NewInput().Title("ShadowTLS 密码").EchoMode(huh.EchoModePassword).Value(&stlsPassword),
			huh.NewInput().Title("SS-2022 加密方法").Value(&ssMethod),
			huh.NewInput().Title("SS-2022 密码").EchoMode(huh.EchoModePassword).Value(&ssPassword),
		)
		advancedFields = append(advancedFields, ipModeField())
	case "vless_httpupgrade_ech":
		if enableOnSubmit && strings.TrimSpace(certRef) == "" {
			if tags := protocol.DomainCertTags(m.rawState); len(tags) > 0 {
				certRef = tags[0]
			} else {
				certRef = "self_signed"
			}
		}
		basicFields = append(basicFields,
			huh.NewInput().Title("用户 ID (UUID)").Value(&uuid),
			huh.NewInput().Title("HTTPUpgrade 路径").Value(&path),
			huh.NewSelect[string]().Title("证书引用（必填，不回退自签）").Options(m.certRefSelectOptions(true, certRef)...).Value(&certRef),
			huh.NewInput().Title("CDN 伪装域名 (Host，可选)").Value(&cdnHost),
		)
		advancedFields = append(advancedFields,
			newConfirmField("启用 ECH 加密客户端问候（完整需 sing-box 1.14+）", "开启", "关闭", &echOn),
			huh.NewInput().Title("CDN 优选地址（逗号分隔，留空清空）").Value(&cdnAddrs),
		)
	}

	if len(advancedFields) > 0 {
		basicFields = append(basicFields,
			newConfirmField("是否展开进阶调优参数？", "展开进阶", "保持默认", &showAdvanced),
		)
	}

	groups := []*huh.Group{newFormGroup(basicFields...).Title("基础参数")}
	if len(advancedFields) > 0 {
		groups = append(groups, newFormGroup(advancedFields...).Title("进阶调优参数").WithHideFunc(func() bool {
			return !showAdvanced
		}))
	}

	formTitle := "编辑协议参数 · " + p.DisplayName
	formHint := "提交后将自动检查配置合法性并同步防火墙端口，失败自动回滚"
	if enableOnSubmit {
		formTitle = "配置并启用 · " + p.DisplayName
		formHint = "补全前置参数后将一步保存、启用并校验重载，失败自动回滚"
	}

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   formTitle,
			context: m.protocolContext(p),
			hint:    formHint,
			helpID:  helpFormProtocol,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				port, _ := strconv.Atoi(strings.TrimSpace(portStr))
				opts := service.ProtoSetOptions{
					Port:   &port,
					Enable: enableOnSubmit,
				}
				switch p.Name {
				case "vless_reality":
					opts.SNI = &sni
					opts.UUID = &uuid
					opts.IPMode = &ipMode
				case "hysteria2":
					upVal, _ := strconv.Atoi(strings.TrimSpace(upMbpsStr))
					downVal, _ := strconv.Atoi(strings.TrimSpace(downMbpsStr))
					minPkt, _ := strconv.Atoi(strings.TrimSpace(obfsMinStr))
					maxPkt, _ := strconv.Atoi(strings.TrimSpace(obfsMaxStr))
					opts.Password = &password
					opts.CertRef = &certRef
					opts.ObfsType = &obfsType
					opts.ObfsPassword = &obfsPass
					opts.ObfsMinPacketSize = &minPkt
					opts.ObfsMaxPacketSize = &maxPkt
					opts.HopIntervalMax = &hopMax
					opts.BBRProfile = &bbrProfile
					opts.UpMbps = &upVal
					opts.DownMbps = &downVal
					opts.IPMode = &ipMode
				case "anytls":
					opts.Password = &password
					opts.CertRef = &certRef
					opts.IPMode = &ipMode
				case "tuic_v5":
					opts.UUID = &uuid
					opts.Password = &password
					opts.CertRef = &certRef
					opts.IPMode = &ipMode
				case "vmess_ws":
					addrList := splitCSV(cdnAddrs)
					opts.UUID = &uuid
					opts.Path = &path
					opts.TLS = &tlsOn
					opts.CertRef = &certRef
					opts.CDNHost = &cdnHost
					opts.CDNAddresses = &addrList
				case "naive":
					opts.Username = &username
					opts.Password = &password
					opts.CertRef = &certRef
					opts.QUIC = &quicOn
				case "shadowtls_ss2022":
					opts.SNI = &sni
					opts.STLSPassword = &stlsPassword
					opts.SSMethod = &ssMethod
					opts.SSPassword = &ssPassword
					opts.IPMode = &ipMode
				case "vless_httpupgrade_ech":
					addrList := splitCSV(cdnAddrs)
					opts.UUID = &uuid
					opts.Path = &path
					opts.CertRef = &certRef
					opts.ECHEnabled = &echOn
					opts.CDNHost = &cdnHost
					opts.CDNAddresses = &addrList
				}
				loadingMsg := "正在更新 " + p.DisplayName + "..."
				okMsg := "已更新 " + p.DisplayName + " 参数"
				errLabel := "更新 " + p.DisplayName
				if enableOnSubmit {
					loadingMsg = "正在配置并启用 " + p.DisplayName + "..."
					okMsg = "已配置并启用 " + p.DisplayName
					errLabel = "配置并启用 " + p.DisplayName
				}
				return m.runActionMsg(loadingMsg, true, func(ctx context.Context) (string, noticeKind, error) {
					res, err := m.svc.ProtoSet(ctx, p.Name, opts)
					if err != nil {
						return errLabel, noticeErr, err
					}
					if res != nil && len(res.Warnings) > 0 {
						return okMsg + " · " + strings.Join(res.Warnings, "; "), noticeWarn, nil
					}
					return okMsg, noticeOK, nil
				})
			},
		},
		groups...,
	)
	return m.openForm(af)
}

func (m *Model) openPortHopAddForm(p service.ProtocolSummary) tea.Cmd {
	spec := "20000:30000"
	title := "添加 Hysteria-2 UDP 端口跳跃区间"
	hint := "支持单端口（如 24443）或区间（如 20000:30000）"
	if p.Name == "tuic_v5" {
		spec = "38444"
		title = "添加 TUIC-v5 复用端口"
		hint = "仅支持单个 UDP 端口号"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   title,
			context: m.protocolContext(p),
			hint:    hint,
			helpID:  helpFormProtocol,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runAction("正在添加端口...", "已添加跳跃/复用端口 "+spec, true, func(ctx context.Context) error {
					_, err := m.svc.PortHopAdd(ctx, p.Name, spec)
					return err
				})
			},
		},
		newFormGroup(huh.NewInput().Title("端口或区间").Value(&spec).Validate(validateNonEmpty("端口区间"))),
	)
	return m.openForm(af)
}

func (m *Model) openPortHopDelForm(p service.ProtocolSummary) tea.Cmd {
	spec := ""
	if len(p.HopPorts) > 0 {
		spec = p.HopPorts[0]
	} else if len(p.ExtraPorts) > 0 {
		spec = strconv.Itoa(p.ExtraPorts[0])
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "移除跳跃/复用端口 · " + p.DisplayName,
			context: m.protocolContext(p),
			hint:    "输入要移除的端口或区间（将同步更新防火墙）",
			helpID:  helpFormProtocol,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runAction("正在移除端口...", "已移除跳跃/复用端口 "+spec, true, func(ctx context.Context) error {
					_, err := m.svc.PortHopDel(ctx, p.Name, spec)
					return err
				})
			},
		},
		newFormGroup(huh.NewInput().Title("端口或区间").Value(&spec).Validate(validateNonEmpty("端口区间"))),
	)
	return m.openForm(af)
}

func (m Model) renderProtocols(w int) string {
	ctx := m.layoutContext()
	if len(m.protocols) == 0 {
		empty := centerBlock(m.theme.muted.Render("暂无协议数据，请先完成初始化或按 r 刷新。"), viewportContentWidth(w), max(ctx.bodyH-cardChromeLines, 3))
		return m.theme.renderCardSized("协议与端口管理", empty, w, ctx.bodyH, true)
	}

	tableW := w
	if w >= wideBreakpoint {
		tableW, _ = splitWidths(w, protoLeftRatio, 0, 0)
	}
	tableInnerW := viewportContentWidth(tableW)

	// 根据实际数据动态计算协议名与证书列宽，避免宽屏下无谓截断长协议名。
	nameColW := 18
	certColW := 8
	for _, p := range m.protocols {
		if lw := lipgloss.Width(p.DisplayName); lw > nameColW {
			nameColW = lw
		}
		if cw := lipgloss.Width(displayCertRef(p.CertRef)); cw > certColW {
			certColW = cw
		}
	}
	const fixedCols = 2 + 8 + 1 + 1 + 4 + 1 + 5 + 1 + 7 + 1 // 前缀 + 徽章 + 分组(4) + 端口(5) + 传输层(7) + 列间距
	availFlex := max(tableInnerW-fixedCols, 18)
	if nameColW+certColW > availFlex {
		certColW = min(certColW, max(availFlex/3, 8))
		if nameColW > availFlex-certColW {
			nameColW = max(availFlex-certColW, 12)
		}
		if nameColW+certColW > availFlex {
			certColW = max(availFlex-nameColW, 6)
		}
	}
	showHopCol := availFlex-nameColW-certColW >= 11

	headStr := "  " +
		padVisualRight("状态", 8) + " " +
		padVisualRight("协议", nameColW) + " " +
		padVisualRight("分组", 4) + " " +
		padVisualRight("端口", 5) + " " +
		padVisualRight("传输", 7) + " " +
		padVisualRight("证书", certColW)
	if showHopCol {
		headStr += " 跳跃/复用"
	}
	lines := []string{m.theme.tableHead.Render(headStr)}

	for i, p := range m.protocols {
		prefix := "  "
		if i == m.protoCursor {
			prefix = "▸ "
		}
		badge := protocolStatusBadge(m.theme, p)
		hop := service.FormatPortValues(p.HopPorts, p.ExtraPorts)
		if hop == "" {
			hop = "-"
		}
		nameCell := padVisualRight(truncateVisual(p.DisplayName, nameColW), nameColW)
		groupCell := padVisualRight(displayProtocolGroup(p.Group), 4)
		portCell := padVisualRight(strconv.Itoa(p.Port), 5)
		transCell := padVisualRight(displayTransport(p.Transport), 7)
		certCell := padVisualRight(truncateVisual(displayCertRef(p.CertRef), certColW), certColW)

		rowText := prefix + padVisualRight(badge, 8) + " " + nameCell + " " + groupCell + " " + portCell + " " + transCell + " " + certCell
		if showHopCol {
			rowText += " " + hop
		}
		var styled string
		if i == m.protoCursor {
			styled = m.theme.rowActive.Render(rowText)
		} else {
			styled = m.theme.rowIdle.Render(rowText)
		}
		lines = append(lines, m.zones.mark(fmt.Sprintf("proto:row:%d", i), styled))
	}

	sel := m.protocols[safeIndex(m.protoCursor, len(m.protocols))]
	toggleLabel := "启停切换 Space"
	if !sel.Enabled && !sel.Ready {
		toggleLabel = "配置并启用 Space"
	}
	protoBtns := renderToolbarWrap(tableInnerW,
		m.zones.mark("proto:toggle", m.theme.btnPrimary(toggleLabel)),
		m.zones.mark("proto:edit", m.theme.btnSecondary("编辑参数 e")),
		m.zones.mark("proto:randport", m.theme.btnSecondary("换随机端口")),
		m.zones.mark("proto:menu", m.theme.btnSecondary("更多操作 a")),
	)
	footerBlock := strings.Join([]string{protoBtns, m.theme.muted.Render("提示：单击选中行 · 双击打开更多操作")}, "\n")
	leftBody := strings.Join(lines, "\n")
	if w >= wideBreakpoint {
		leftBody = pinBottomInCard(leftBody, footerBlock, ctx.bodyH, true)
	} else {
		leftBody = leftBody + "\n\n" + footerBlock
	}
	detailLines := []string{
		m.theme.kv("当前状态", protocolStatusBadge(m.theme, sel)),
		m.theme.kv("协议分组", displayProtocolGroup(sel.Group)),
		m.theme.kv("监听端口", strconv.Itoa(sel.Port)),
		m.theme.kv("传输层", displayTransport(sel.Transport)),
		m.theme.kv("证书绑定", displayCertRef(sel.CertRef)),
	}
	if len(sel.HopPorts) > 0 {
		detailLines = append(detailLines, m.theme.kv("跳跃端口", service.FormatHopPorts(sel.HopPorts)))
	} else if len(sel.ExtraPorts) > 0 {
		detailLines = append(detailLines, m.theme.kv("复用端口", service.FormatExtraPorts(sel.ExtraPorts)))
	}
	if m.rawState != nil {
		pr := m.rawState.Protocols
		switch sel.Name {
		case "vless_reality":
			detailLines = append(detailLines,
				m.theme.kv("伪装域名", orDash(pr.VLESSReality.SNI)),
				m.theme.kv("节点 IP 策略", displayIPMode(pr.VLESSReality.IPMode)),
			)
		case "hysteria2":
			brutal := "关闭（使用 BBR 拥塞档位）"
			if pr.Hysteria2.UpMbps > 0 && pr.Hysteria2.DownMbps > 0 {
				brutal = fmt.Sprintf("上行 %d Mbps / 下行 %d Mbps", pr.Hysteria2.UpMbps, pr.Hysteria2.DownMbps)
			}
			obfsLabel := orDash(pr.Hysteria2.Obfs.Type)
			if obfsLabel == "-" {
				obfsLabel = "无混淆"
			}
			detailLines = append(detailLines,
				m.theme.kv("流量混淆", obfsLabel),
				m.theme.kv("跳跃间隔", orDash(pr.Hysteria2.HopIntervalMax)),
				m.theme.kv("拥塞档位", orDash(pr.Hysteria2.BBRProfile)),
				m.theme.kv("Brutal 带宽", brutal),
				m.theme.kv("节点 IP 策略", displayIPMode(pr.Hysteria2.IPMode)),
			)
		case "anytls":
			detailLines = append(detailLines, m.theme.kv("节点 IP 策略", displayIPMode(pr.AnyTLS.IPMode)))
		case "tuic_v5":
			detailLines = append(detailLines, m.theme.kv("节点 IP 策略", displayIPMode(pr.TUICv5.IPMode)))
		case "vmess_ws":
			detailLines = append(detailLines,
				m.theme.kv("路径 / TLS", fmt.Sprintf("%s / %s", orDash(pr.VMessWS.Path), boolLabel(pr.VMessWS.TLS))),
				m.theme.kv("CDN 域名", orDash(pr.VMessWS.CDNHost)),
				m.theme.kv("CDN 优选地址", orDash(strings.Join(pr.VMessWS.CDNAddresses, ", "))),
			)
		case "naive":
			detailLines = append(detailLines, m.theme.kv("QUIC (H3)", boolText(m.theme, pr.Naive.QUIC, "已启用", "已禁用")))
		case "shadowtls_ss2022":
			detailLines = append(detailLines,
				m.theme.kv("伪装域名", orDash(pr.ShadowTLSSS2022.SNI)),
				m.theme.kv("加密方法", orDash(pr.ShadowTLSSS2022.SSMethod)),
				m.theme.kv("节点 IP 策略", displayIPMode(pr.ShadowTLSSS2022.IPMode)),
			)
		case "vless_httpupgrade_ech":
			detailLines = append(detailLines,
				m.theme.kv("路径 / ECH", fmt.Sprintf("%s / %s", orDash(pr.VLESSHTTPUpgradeECH.Path), boolLabel(pr.VLESSHTTPUpgradeECH.ECHEnabled))),
				m.theme.kv("CDN 域名", orDash(pr.VLESSHTTPUpgradeECH.CDNHost)),
				m.theme.kv("CDN 优选地址", orDash(strings.Join(pr.VLESSHTTPUpgradeECH.CDNAddresses, ", "))),
			)
		}
	}
	detailW := w
	if w >= wideBreakpoint {
		_, detailW = splitWidths(w, protoLeftRatio, 0, 0)
	}
	detailValW := max(viewportContentWidth(detailW)-12, 16)
	if len(sel.ClientSupport) > 0 {
		detailLines = append(detailLines, m.theme.kv("客户端兼容", wrapTextVisual(strings.Join(sel.ClientSupport, " / "), detailValW)))
	}
	if strings.TrimSpace(sel.CompatNote) != "" {
		detailLines = append(detailLines, m.theme.warnText.Render(wrapTextVisual("兼容提示："+sel.CompatNote, viewportContentWidth(detailW))))
	}
	detailInnerW := viewportContentWidth(detailW)
	if len(sel.Checks) > 0 {
		detailLines = append(detailLines, "", m.theme.tableHead.Render("启用条件"))
		for _, ck := range sel.Checks {
			if ck.Satisfied {
				wrapped := wrapTextVisual("✓ "+ck.Label, detailInnerW)
				detailLines = append(detailLines, m.theme.okText.Render("✓ ")+strings.TrimPrefix(wrapped, "✓ "))
			} else {
				line := "✗ " + ck.Label
				if strings.TrimSpace(ck.Detail) != "" {
					line += "：" + ck.Detail
				}
				wrapped := wrapTextVisual(line, detailInnerW)
				detailLines = append(detailLines, m.theme.warnText.Render("✗ ")+strings.TrimPrefix(wrapped, "✗ "))
			}
		}
	}
	detailBody := strings.Join(detailLines, "\n")

	return renderSplitPanes(m.theme, w, ctx.bodyH, protoLeftRatio,
		paneSpec{title: "协议与端口列表", body: leftBody, active: true},
		paneSpec{title: "协议详情 · " + sel.DisplayName, body: detailBody},
	)
}

func protocolStatusBadge(t uiTheme, p service.ProtocolSummary) string {
	if p.Enabled {
		return t.statusBadge("run", "已启用")
	}
	if p.Ready {
		return t.statusBadge("stop", "可启用")
	}
	return t.statusBadge("warn", "待配置")
}

func (m Model) isCDNProtocol(name string) bool {
	switch name {
	case "vless_httpupgrade_ech":
		return true
	case "vmess_ws":
		if m.rawState == nil {
			return false
		}
		return strings.TrimSpace(m.rawState.Protocols.VMessWS.CDNHost) != "" ||
			len(m.rawState.Protocols.VMessWS.CDNAddresses) > 0
	default:
		return false
	}
}
