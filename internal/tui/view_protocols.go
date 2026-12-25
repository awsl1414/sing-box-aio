package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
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
		p := m.protocols[m.protoCursor]
		if p.Enabled {
			return m, m.runAction("正在禁用 "+p.Name+"...", "已禁用 "+p.DisplayName, true, func(ctx context.Context) error {
				_, err := m.svc.ProtoDisable(ctx, p.Name)
				return err
			})
		}
		return m, m.runAction("正在启用 "+p.Name+"...", "已启用 "+p.DisplayName, true, func(ctx context.Context) error {
			_, err := m.svc.ProtoEnable(ctx, p.Name)
			return err
		})
	case "e":
		return m, m.openProtoEditForm(m.protocols[m.protoCursor])
	case "R":
		p := m.protocols[m.protoCursor]
		preferCDN := m.isCDNProtocol(p.Name)
		return m, m.runActionMsg("正在为 "+p.Name+" 分配随机空闲端口...", true, func(ctx context.Context) (string, noticeKind, error) {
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
	case "u":
		p := m.protocols[m.protoCursor]
		confirm := false
		af := newActiveForm(
			"重置协议凭据: "+p.DisplayName,
			"将重新生成该协议的 UUID/密码/密钥并原子 Apply",
			m.width,
			func() tea.Cmd {
				if !confirm {
					return nil
				}
				return m.runAction("正在重置 "+p.Name+"...", "已重置 "+p.DisplayName+" 凭据", true, func(ctx context.Context) error {
					_, err := m.svc.ProtoResetUUID(ctx, p.Name)
					return err
				})
			},
			huh.NewGroup(
				huh.NewConfirm().Title("确认重置凭据？旧客户端需重新拉取订阅").Value(&confirm),
			),
		)
		return m, m.openForm(af)
	case "h":
		p := m.protocols[m.protoCursor]
		if p.Name != "hysteria2" && p.Name != "tuic_v5" {
			m.setNotice(noticeWarn, "仅 hysteria2 与 tuic_v5 支持 UDP 跳跃/复用端口")
			return m, m.clearNoticeLater()
		}
		return m, m.openPortHopAddForm(p)
	case "H":
		p := m.protocols[m.protoCursor]
		if p.Name != "hysteria2" && p.Name != "tuic_v5" {
			m.setNotice(noticeWarn, "仅 hysteria2 与 tuic_v5 支持 UDP 跳跃/复用端口")
			return m, m.clearNoticeLater()
		}
		return m, m.openPortHopDelForm(p)
	default:
		return m, nil
	}
}

func (m *Model) openProtoEditForm(p service.ProtocolSummary) tea.Cmd {
	portStr := strconv.Itoa(p.Port)
	sni := ""
	certRef := p.CertRef
	path := ""
	cdnHost := ""
	cdnAddr := ""
	obfsType := ""
	obfsPass := ""
	hopMax := ""
	bbrProfile := ""
	ssMethod := ""
	uuid := ""
	password := ""
	username := ""
	stlsPassword := ""
	ssPassword := ""
	tlsOn := false
	quicOn := false
	echOn := false

	if m.rawState != nil {
		pr := m.rawState.Protocols
		switch p.Name {
		case "vless_reality":
			sni = pr.VLESSReality.SNI
			uuid = pr.VLESSReality.UUID
		case "hysteria2":
			password = pr.Hysteria2.Password
			obfsType = pr.Hysteria2.Obfs.Type
			obfsPass = pr.Hysteria2.Obfs.Password
			hopMax = pr.Hysteria2.HopIntervalMax
			bbrProfile = pr.Hysteria2.BBRProfile
		case "anytls":
			password = pr.AnyTLS.Password
		case "tuic_v5":
			uuid = pr.TUICv5.UUID
			password = pr.TUICv5.Password
		case "vmess_ws":
			uuid = pr.VMessWS.UUID
			path = pr.VMessWS.Path
			tlsOn = pr.VMessWS.TLS
			cdnHost = pr.VMessWS.CDNHost
			cdnAddr = pr.VMessWS.CDNAddress
		case "naive":
			username = pr.Naive.Username
			password = pr.Naive.Password
			quicOn = pr.Naive.QUIC
		case "shadowtls_ss2022":
			sni = pr.ShadowTLSSS2022.SNI
			stlsPassword = pr.ShadowTLSSS2022.STLSPassword
			ssMethod = pr.ShadowTLSSS2022.SSMethod
			ssPassword = pr.ShadowTLSSS2022.SSPassword
		case "vless_httpupgrade_ech":
			uuid = pr.VLESSHTTPUpgradeECH.UUID
			path = pr.VLESSHTTPUpgradeECH.Path
			echOn = pr.VLESSHTTPUpgradeECH.ECHEnabled
			cdnHost = pr.VLESSHTTPUpgradeECH.CDNHost
			cdnAddr = pr.VLESSHTTPUpgradeECH.CDNAddress
		}
	}

	fields := []huh.Field{
		huh.NewInput().Title("监听端口").Value(&portStr).Validate(validateRequiredPort),
	}
	switch p.Name {
	case "vless_reality":
		fields = append(fields,
			huh.NewInput().Title("伪装 SNI").Value(&sni).Validate(validateNonEmpty("SNI")),
			huh.NewInput().Title("UUID").Value(&uuid),
		)
	case "hysteria2":
		fields = append(fields,
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewInput().Title("证书引用 (self_signed / tag)").Value(&certRef),
			huh.NewSelect[string]().Title("混淆类型").Options(
				huh.NewOption("无混淆", ""),
				huh.NewOption("gecko (推荐)", "gecko"),
				huh.NewOption("salamander", "salamander"),
			).Value(&obfsType),
			huh.NewInput().Title("混淆密码").EchoMode(huh.EchoModePassword).Value(&obfsPass),
			huh.NewInput().Title("跳跃最大间隔 (如 60s)").Value(&hopMax),
			huh.NewSelect[string]().Title("BBR 配置档").Options(
				huh.NewOption("standard", "standard"),
				huh.NewOption("aggressive", "aggressive"),
				huh.NewOption("conservative", "conservative"),
			).Value(&bbrProfile),
		)
	case "anytls":
		fields = append(fields,
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewInput().Title("证书引用 (self_signed / tag)").Value(&certRef),
		)
	case "tuic_v5":
		fields = append(fields,
			huh.NewInput().Title("UUID").Value(&uuid),
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewInput().Title("证书引用 (self_signed / tag)").Value(&certRef),
		)
	case "vmess_ws":
		fields = append(fields,
			huh.NewInput().Title("UUID").Value(&uuid),
			huh.NewInput().Title("WS 路径").Value(&path),
			huh.NewConfirm().Title("启用 TLS").Value(&tlsOn),
			huh.NewInput().Title("证书引用").Value(&certRef),
			huh.NewInput().Title("CDN Host").Value(&cdnHost),
			huh.NewInput().Title("CDN 优选地址").Value(&cdnAddr),
		)
	case "naive":
		fields = append(fields,
			huh.NewInput().Title("用户名").Value(&username),
			huh.NewInput().Title("认证密码").EchoMode(huh.EchoModePassword).Value(&password),
			huh.NewInput().Title("证书引用").Value(&certRef),
			huh.NewConfirm().Title("启用 QUIC (H3)").Value(&quicOn),
		)
	case "shadowtls_ss2022":
		fields = append(fields,
			huh.NewInput().Title("伪装 SNI").Value(&sni),
			huh.NewInput().Title("ShadowTLS 密码").EchoMode(huh.EchoModePassword).Value(&stlsPassword),
			huh.NewInput().Title("SS-2022 加密方法").Value(&ssMethod),
			huh.NewInput().Title("SS-2022 密码").EchoMode(huh.EchoModePassword).Value(&ssPassword),
		)
	case "vless_httpupgrade_ech":
		fields = append(fields,
			huh.NewInput().Title("UUID").Value(&uuid),
			huh.NewInput().Title("HTTPUpgrade 路径").Value(&path),
			huh.NewInput().Title("证书引用").Value(&certRef),
			huh.NewConfirm().Title("启用 ECH").Value(&echOn),
			huh.NewInput().Title("CDN Host").Value(&cdnHost),
			huh.NewInput().Title("CDN 优选地址").Value(&cdnAddr),
		)
	}

	af := newActiveForm(
		"编辑协议参数: "+p.DisplayName,
		"提交后将通过 atomic Apply 流水线预检并同步防火墙",
		m.width,
		func() tea.Cmd {
			port, _ := strconv.Atoi(strings.TrimSpace(portStr))
			opts := service.ProtoSetExtendedOptions{
				ProtoSetOptions: service.ProtoSetOptions{Port: &port},
			}
			switch p.Name {
			case "vless_reality":
				opts.SNI = &sni
				opts.UUID = &uuid
			case "hysteria2":
				opts.Password = &password
				opts.CertRef = &certRef
				opts.ObfsType = &obfsType
				opts.ObfsPassword = &obfsPass
				opts.HopIntervalMax = &hopMax
				opts.BBRProfile = &bbrProfile
			case "anytls":
				opts.Password = &password
				opts.CertRef = &certRef
			case "tuic_v5":
				opts.UUID = &uuid
				opts.Password = &password
				opts.CertRef = &certRef
			case "vmess_ws":
				opts.UUID = &uuid
				opts.Path = &path
				opts.TLS = &tlsOn
				opts.CertRef = &certRef
				opts.CDNHost = &cdnHost
				opts.CDNAddress = &cdnAddr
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
			case "vless_httpupgrade_ech":
				opts.UUID = &uuid
				opts.Path = &path
				opts.CertRef = &certRef
				opts.ECHEnabled = &echOn
				opts.CDNHost = &cdnHost
				opts.CDNAddress = &cdnAddr
			}
			return m.runActionMsg("正在更新 "+p.Name+"...", true, func(ctx context.Context) (string, noticeKind, error) {
				res, err := m.svc.ProtoSetExtended(ctx, p.Name, opts)
				if err != nil {
					return "更新 " + p.DisplayName, noticeErr, err
				}
				summary := "已更新 " + p.DisplayName + " 参数"
				if res != nil && len(res.Warnings) > 0 {
					return summary + " · " + strings.Join(res.Warnings, "; "), noticeWarn, nil
				}
				return summary, noticeOK, nil
			})
		},
		huh.NewGroup(fields...),
	)
	return m.openForm(af)
}

func (m *Model) openPortHopAddForm(p service.ProtocolSummary) tea.Cmd {
	spec := "20000:30000"
	title := "添加 Hysteria-2 UDP 端口跳跃区间"
	hint := "支持单端口 (如 24443) 或区间 (如 20000:30000)"
	if p.Name == "tuic_v5" {
		spec = "38444"
		title = "添加 TUIC-v5 额外复用端口"
		hint = "仅支持单个 UDP 端口号"
	}
	af := newActiveForm(
		title,
		hint,
		m.width,
		func() tea.Cmd {
			return m.runAction("正在添加端口...", "已添加跳跃/复用端口 "+spec, true, func(ctx context.Context) error {
				_, err := m.svc.PortHopAdd(ctx, p.Name, spec)
				return err
			})
		},
		huh.NewGroup(huh.NewInput().Title("端口 / 区间").Value(&spec).Validate(validateNonEmpty("端口区间"))),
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
	af := newActiveForm(
		"移除跳跃/复用端口: "+p.DisplayName,
		"输入要移除的端口或区间（将同步更新防火墙）",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在移除端口...", "已移除跳跃/复用端口 "+spec, true, func(ctx context.Context) error {
				_, err := m.svc.PortHopDel(ctx, p.Name, spec)
				return err
			})
		},
		huh.NewGroup(huh.NewInput().Title("端口 / 区间").Value(&spec).Validate(validateNonEmpty("端口区间"))),
	)
	return m.openForm(af)
}

func (m Model) renderProtocols(w int) string {
	if len(m.protocols) == 0 {
		return m.theme.renderCard("协议与端口管理", m.theme.muted.Render("暂无协议数据，请先初始化或按 r 刷新。"), w, true)
	}

	head := m.theme.tableHead.Render(fmt.Sprintf("  %-4s %-22s %-10s %-6s %-8s %-14s %s", "状态", "协议", "分组", "端口", "传输", "证书", "跳跃/复用"))
	lines := []string{head}
	for i, p := range m.protocols {
		prefix := "  "
		if i == m.protoCursor {
			prefix = "▸ "
		}
		badge := boolBadge(m.theme, p.Enabled, "ON ", "OFF")
		hop := "-"
		if len(p.HopPorts) > 0 {
			hop = strings.Join(p.HopPorts, ",")
		} else if len(p.ExtraPorts) > 0 {
			strs := make([]string, len(p.ExtraPorts))
			for j, ep := range p.ExtraPorts {
				strs[j] = strconv.Itoa(ep)
			}
			hop = strings.Join(strs, ",")
		}
		rowText := fmt.Sprintf("%s%s %-22s %-10s %-6d %-8s %-14s %s",
			prefix,
			badge,
			truncateVisual(p.DisplayName, 22),
			p.Group,
			p.Port,
			p.Transport,
			truncateVisual(orDash(p.CertRef), 14),
			hop,
		)
		if i == m.protoCursor {
			lines = append(lines, m.theme.rowActive.Render(rowText))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(rowText))
		}
	}

	listCard := m.theme.renderCard("8 大入站代理协议（单进程按需开关）", strings.Join(lines, "\n"), w, true)
	sel := m.protocols[safeIndex(m.protoCursor, len(m.protocols))]
	detailLines := []string{
		m.theme.kv("协议标识", sel.Name),
		m.theme.kv("当前状态", boolText(m.theme, sel.Enabled, "已启用", "已禁用")),
		m.theme.kv("主端口", strconv.Itoa(sel.Port)),
		m.theme.kv("证书绑定", orDash(sel.CertRef)),
	}
	if m.rawState != nil {
		pr := m.rawState.Protocols
		switch sel.Name {
		case "vless_reality":
			detailLines = append(detailLines,
				m.theme.kv("伪装 SNI", orDash(pr.VLESSReality.SNI)),
				m.theme.kv("ShortID", orDash(pr.VLESSReality.ShortID)),
			)
		case "hysteria2":
			detailLines = append(detailLines,
				m.theme.kv("混淆", fmt.Sprintf("%s", orDash(pr.Hysteria2.Obfs.Type))),
				m.theme.kv("跳跃间隔", orDash(pr.Hysteria2.HopIntervalMax)),
				m.theme.kv("BBR Profile", orDash(pr.Hysteria2.BBRProfile)),
			)
		case "vmess_ws":
			detailLines = append(detailLines,
				m.theme.kv("路径/TLS", fmt.Sprintf("%s / %v", orDash(pr.VMessWS.Path), pr.VMessWS.TLS)),
				m.theme.kv("CDN", fmt.Sprintf("host=%s addr=%s", orDash(pr.VMessWS.CDNHost), orDash(pr.VMessWS.CDNAddress))),
			)
		case "naive":
			detailLines = append(detailLines, m.theme.kv("QUIC (H3)", boolText(m.theme, pr.Naive.QUIC, "开启", "关闭")))
		case "shadowtls_ss2022":
			detailLines = append(detailLines,
				m.theme.kv("伪装 SNI", orDash(pr.ShadowTLSSS2022.SNI)),
				m.theme.kv("加密方法", orDash(pr.ShadowTLSSS2022.SSMethod)),
			)
		case "vless_httpupgrade_ech":
			detailLines = append(detailLines,
				m.theme.kv("路径/ECH", fmt.Sprintf("%s / %v", orDash(pr.VLESSHTTPUpgradeECH.Path), pr.VLESSHTTPUpgradeECH.ECHEnabled)),
				m.theme.kv("CDN", fmt.Sprintf("host=%s addr=%s", orDash(pr.VLESSHTTPUpgradeECH.CDNHost), orDash(pr.VLESSHTTPUpgradeECH.CDNAddress))),
			)
		}
	}
	detailCard := m.theme.renderCard("当前选中详情: "+sel.DisplayName, strings.Join(detailLines, "\n"), w, false)
	return listCard + "\n" + detailCard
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
			strings.TrimSpace(m.rawState.Protocols.VMessWS.CDNAddress) != ""
	default:
		return false
	}
}
