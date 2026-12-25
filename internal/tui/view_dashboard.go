package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func (m Model) updateDashboard(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "i":
		return m, m.openInitForm()
	case "d":
		if m.busy {
			return m, nil
		}
		return m, m.runDoctorCmd(sys.DoctorOptions{})
	case "D":
		if m.busy {
			return m, nil
		}
		return m, m.openDoctorForm()
	case "enter":
		if m.uninitialized {
			return m, m.openInitForm()
		}
		return m, nil
	case "s":
		if m.uninitialized || m.busy {
			return m, nil
		}
		return m, m.runAction("正在重载 sing-box...", "sing-box 已重载", true, func(ctx context.Context) error {
			_, err := m.svc.CoreReload(ctx)
			return err
		})
	default:
		return m, nil
	}
}

func (m *Model) runDoctorCmd(opts sys.DoctorOptions) tea.Cmd {
	m.busy = true
	m.busyLabel = "正在执行只读网络体检..."
	svc := m.svc
	return func() tea.Msg {
		report, err := svc.Doctor(context.Background(), opts)
		return doctorLoadedMsg{report: report, err: err}
	}
}

func (m *Model) openDoctorForm() tea.Cmd {
	peer := ""
	portStr := "443"
	countStr := "10"
	af := newActiveForm(
		"只读网络体检 (Doctor)",
		"严格只读，不修改宿主机状态；Peer 留空时仅检查内核网络能力",
		m.width,
		func() tea.Cmd {
			port, _ := strconv.Atoi(strings.TrimSpace(portStr))
			count, _ := strconv.Atoi(strings.TrimSpace(countStr))
			return m.runDoctorCmd(sys.DoctorOptions{
				Peer:     strings.TrimSpace(peer),
				PeerPort: port,
				Count:    count,
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("对端主机名或 IP (可选)").Placeholder("如 1.1.1.1 或 example.com").Value(&peer),
			huh.NewInput().Title("TCP 探测端口").Placeholder("443").Value(&portStr).Validate(validateOptionalPort),
			huh.NewInput().Title("探测次数 (1-50)").Placeholder("10").Value(&countStr).Validate(validateOptionalInt("探测次数", 1)),
		),
	)
	return m.openForm(af)
}

func (m *Model) openInitForm() tea.Cmd {
	hostname := ""
	sni := "www.bing.com"
	subPort := "39481"
	nat64DNS := ""
	disableNAT64 := false
	force := m.uninitialized == false
	skipCore := false
	disableSub := false

	af := newActiveForm(
		"一键初始化 sing-box-aio",
		"将探测宿主机环境、生成 ECDSA P-256 自签证书并启用默认主力 3 协议",
		m.width,
		func() tea.Cmd {
			opts := service.InitOptions{
				Force:            force,
				HostnameTag:      strings.TrimSpace(hostname),
				SelfSignSNI:      strings.TrimSpace(sni),
				DisableSubServer: disableSub,
				NAT64DNS:         strings.TrimSpace(nat64DNS),
				DisableNAT64:     disableNAT64,
				SkipCoreInstall:  skipCore,
			}
			if p, err := strconv.Atoi(strings.TrimSpace(subPort)); err == nil && p > 0 {
				opts.SubPort = p
			}
			return m.runAction("正在初始化...", "初始化完成", true, func(ctx context.Context) error {
				_, err := m.svc.Init(ctx, opts)
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("节点主机标签 (HostnameTag)").Placeholder("留空使用系统主机名").Value(&hostname),
			huh.NewInput().Title("自签证书 SNI").Placeholder("www.bing.com").Value(&sni),
			huh.NewInput().Title("订阅服务端口").Placeholder("39481").Value(&subPort).Validate(validateOptionalPort),
			huh.NewInput().Title("自定义 DNS64 地址 (可选)").Placeholder("纯 IPv6 默认 2a00:1098:2b::1").Value(&nat64DNS),
			huh.NewConfirm().Title("禁用纯 IPv6 自动 NAT64").Value(&disableNAT64),
			huh.NewConfirm().Title("跳过内核下载安装").Value(&skipCore),
			huh.NewConfirm().Title("禁用内置订阅服务").Value(&disableSub),
			huh.NewConfirm().Title("覆盖已有 state.json (Force)").Value(&force),
		),
	)
	return m.openForm(af)
}

func (m Model) renderDashboard(w int) string {
	if !m.loaded {
		return m.theme.renderCard("加载中", m.spinner.View()+" 正在采集宿主机、内核、协议与证书状态...", w, true)
	}
	if m.uninitialized || m.status == nil {
		body := strings.Join([]string{
			m.theme.warnText.Render("未检测到初始化状态文件: " + m.statePath),
			"",
			"请按 " + m.theme.keyHint.Render("i") + " 或 " + m.theme.keyHint.Render("Enter") + " 启动一键初始化向导。",
			"按 " + m.theme.keyHint.Render("d") + " / " + m.theme.keyHint.Render("D") + " 可在不初始化的情况下执行只读网络体检。",
			"初始化将探测 OS/架构/双栈 IP/kTLS，生成 ECDSA P-256 自签证书，并默认启用主力 3 协议（VLESS-Reality / Hysteria-2 / AnyTLS）。",
		}, "\n")
		out := m.theme.renderCard("尚未初始化", body, w, true)
		if m.doctorReport != nil {
			out += "\n" + m.renderDoctorCard(w)
		}
		return out
	}

	st := m.status
	var sections []string

	// 14 天证书到期预警横幅。
	if len(st.ExpiringCerts) > 0 {
		items := make([]string, 0, len(st.ExpiringCerts))
		for _, c := range st.ExpiringCerts {
			if c.Expired {
				items = append(items, fmt.Sprintf("%s(已过期)", c.Tag))
			} else {
				items = append(items, fmt.Sprintf("%s(剩%d天)", c.Tag, c.DaysRemaining))
			}
		}
		warnMsg := fmt.Sprintf("⚠ 证书到期预警（阈值 %d 天）: %s  —  按 3 进入证书中心处理", st.WarnBeforeDays, strings.Join(items, ", "))
		sections = append(sections, m.theme.bannerWarn.Width(max(w-2, 20)).Render(truncateVisual(warnMsg, max(w-6, 20))))
	}

	// 顶部双列卡片：宿主机环境 + 内核与 API。
	geoText := formatGeoText(st.GeoCountry, st.GeoRegion, st.GeoASN, st.GeoOrg)
	nat64Text := m.theme.muted.Render("关闭")
	if st.NAT64Enabled {
		dnsLabel := orDash(st.NAT64DNS)
		nat64Text = m.theme.okText.Render("已启用") + " (" + dnsLabel + ")"
	}
	hostBody := strings.Join([]string{
		m.theme.kv("OS", fmt.Sprintf("%s %s", orDash(st.Host.OSName), st.Host.OSVersion)),
		m.theme.kv("架构/Init", fmt.Sprintf("%s / %s", orDash(st.Host.Arch), orDash(string(st.Host.InitSystem)))),
		m.theme.kv("IPv4", orDash(st.Host.PublicIPv4)),
		m.theme.kv("IPv6", orDash(st.Host.PublicIPv6)),
		m.theme.kv("归属地", orDash(geoText)),
		m.theme.kv("NAT64", nat64Text),
		m.theme.kv("kTLS", boolText(m.theme, st.Host.KTLSSupported, "支持", "不支持")),
		m.theme.kv("防火墙", orDash(st.FirewallBackend)),
	}, "\n")

	svcBadge := m.theme.statusBadge("stop", orDash(st.SingBoxService.State))
	if st.SingBoxService.Active {
		svcBadge = m.theme.statusBadge("run", "RUNNING")
	} else if st.SingBoxService.State == "unknown" {
		svcBadge = m.theme.statusBadge("warn", "UNKNOWN")
	}
	apiLine := m.theme.statusBadge("stop", "OFF")
	if st.API.Enabled {
		if st.API.Available {
			apiLine = fmt.Sprintf("%s %d 连接 (↓%s ↑%s)", m.theme.statusBadge("run", "UP"), st.API.ConnectionCount, formatBytes(st.API.DownloadTotal), formatBytes(st.API.UploadTotal))
		} else {
			apiLine = m.theme.statusBadge("warn", "UNREACHABLE") + " " + truncateVisual(orDash(st.API.Error), 26)
		}
	}
	coreVer := orDash(st.CoreVersion)
	if st.CoreError != "" {
		coreVer += " " + m.theme.warnText.Render("(异常)")
	}
	coreBody := strings.Join([]string{
		m.theme.kv("sing-box", coreVer),
		m.theme.kv("服务状态", svcBadge),
		m.theme.kv("Control API", apiLine),
		m.theme.kv("Cloudflared", boolText(m.theme, st.CloudflaredOn, "已启用", "关闭")),
		m.theme.kv("WARP 出口", boolText(m.theme, st.WARPEnabled, "已启用", "关闭")),
		m.theme.kv("外部出口数", fmt.Sprintf("%d", st.ExternalOutbound)),
	}, "\n")

	if w >= 88 {
		half := (w - 1) / 2
		row := lipgloss.JoinHorizontal(lipgloss.Top,
			m.theme.renderCard("宿主机环境", hostBody, half, false),
			" ",
			m.theme.renderCard("内核与 Control API", coreBody, w-half-1, false),
		)
		sections = append(sections, row)
	} else {
		sections = append(sections, m.theme.renderCard("宿主机环境", hostBody, w, false))
		sections = append(sections, m.theme.renderCard("内核与 Control API", coreBody, w, false))
	}

	// 已启用协议与端口总览。
	enabledCount := 0
	var protoLines []string
	for _, p := range st.Protocols {
		if !p.Enabled {
			continue
		}
		enabledCount++
		extra := ""
		if len(p.HopPorts) > 0 {
			extra = " · 跳跃:" + strings.Join(p.HopPorts, ",")
		} else if len(p.ExtraPorts) > 0 {
			extra = fmt.Sprintf(" · 额外:%v", p.ExtraPorts)
		}
		protoLines = append(protoLines, fmt.Sprintf("%s %-20s 端口:%-5d 传输:%s%s",
			m.theme.statusBadge("run", "ON"),
			p.DisplayName,
			p.Port,
			p.Transport,
			extra,
		))
	}
	if len(protoLines) == 0 {
		protoLines = append(protoLines, m.theme.muted.Render("当前无已启用协议 — 按 2 进入协议管理"))
	}
	protoTitle := fmt.Sprintf("已启用协议与端口 (%d/%d)", enabledCount, len(st.Protocols))
	sections = append(sections, m.theme.renderCard(protoTitle, strings.Join(protoLines, "\n"), w, false))

	// 订阅服务 + 证书健康概要。
	subSvc := m.theme.statusBadge("stop", "OFF")
	if st.Subscription.Enabled {
		if st.Subscription.Service.Active {
			subSvc = m.theme.statusBadge("run", "RUNNING")
		} else {
			subSvc = m.theme.statusBadge("warn", orDash(st.Subscription.Service.State))
		}
	}
	subBody := strings.Join([]string{
		m.theme.kv("sub-server", subSvc),
		m.theme.kv("监听/TLS", fmt.Sprintf("%s (%s)", orDash(st.Subscription.Listen), orDash(st.Subscription.TLSMode))),
		m.theme.kv("对外地址", orDash(st.Subscription.PublicURL)),
		m.theme.kv("GitLab/TG", fmt.Sprintf("GitLab:%s · Telegram:%s", boolText(m.theme, st.Subscription.GitLabEnabled, "ON", "OFF"), boolText(m.theme, st.Subscription.TelegramEnabled, "ON", "OFF"))),
	}, "\n")

	certOK, certWarn, certErr := 0, 0, 0
	for _, c := range st.Certificates {
		switch {
		case c.Expired || c.InspectError != "":
			certErr++
		case c.ExpiringSoon || c.LastError != "":
			certWarn++
		default:
			certOK++
		}
	}
	certBody := strings.Join([]string{
		m.theme.kv("证书总数", fmt.Sprintf("%d", len(st.Certificates))),
		m.theme.kv("健康状态", fmt.Sprintf("%s %d  %s %d  %s %d",
			m.theme.okText.Render("正常"), certOK,
			m.theme.warnText.Render("预警"), certWarn,
			m.theme.errText.Render("异常"), certErr,
		)),
		m.theme.kv("预警阈值", fmt.Sprintf("到期前 %d 天", st.WarnBeforeDays)),
	}, "\n")

	if w >= 88 {
		half := (w - 1) / 2
		row := lipgloss.JoinHorizontal(lipgloss.Top,
			m.theme.renderCard("订阅服务", subBody, half, false),
			" ",
			m.theme.renderCard("证书健康", certBody, w-half-1, false),
		)
		sections = append(sections, row)
	} else {
		sections = append(sections, m.theme.renderCard("订阅服务", subBody, w, false))
		sections = append(sections, m.theme.renderCard("证书健康", certBody, w, false))
	}

	if len(st.Warnings) > 0 {
		sections = append(sections, m.theme.renderCard("系统提示", strings.Join(st.Warnings, "\n"), w, false))
	}

	if m.doctorReport != nil {
		sections = append(sections, m.renderDoctorCard(w))
	}

	return strings.Join(sections, "\n")
}

func (m Model) renderDoctorCard(w int) string {
	r := m.doctorReport
	if r == nil {
		return ""
	}
	k := r.Kernel
	lines := []string{
		m.theme.kv("内核能力", fmt.Sprintf("kernel=%s · bbr=%v(%s) · fq=%v(%s) · kTLS=%v · tcp_brutal=%v",
			orDash(k.KernelVersion), k.BBREnabled, orDash(k.CongestionControl),
			k.FQEnabled, orDash(k.DefaultQdisc), k.SupportsKTLS, k.TCPBrutalAvailable)),
	}
	if r.IPv4 != nil {
		lines = append(lines, m.theme.kv("IPv4 ("+r.IPv4.Target+")", formatDoctorStack(r.IPv4)))
	}
	if r.IPv6 != nil {
		lines = append(lines, m.theme.kv("IPv6 ("+r.IPv6.Target+")", formatDoctorStack(r.IPv6)))
	}
	if len(r.Advices) == 0 {
		lines = append(lines, m.theme.okText.Render("[INFO] 当前内核与已探测链路未发现明显风险。"))
	} else {
		for _, adv := range r.Advices {
			tag := strings.ToUpper(strings.TrimSpace(adv.Level))
			line := fmt.Sprintf("[%s] %s", tag, adv.Message)
			switch tag {
			case "WARN":
				lines = append(lines, m.theme.warnText.Render(line))
			case "RECOMMEND":
				lines = append(lines, m.theme.accent.Render(line))
			default:
				lines = append(lines, m.theme.muted.Render(line))
			}
		}
	}
	return m.theme.renderCard("网络诊断体检 (Doctor · 只读)", strings.Join(lines, "\n"), w, false)
}

func formatDoctorStack(s *sys.StackProbeSummary) string {
	if s == nil {
		return "-"
	}
	var parts []string
	if s.ICMP.Available {
		parts = append(parts, fmt.Sprintf("ICMP loss=%.1f%% avg=%.1fms", s.ICMP.LossPercent, s.ICMP.AvgMs))
	} else if s.ICMP.Error != "" {
		parts = append(parts, "ICMP 不可用")
	}
	if s.TCP.Available {
		parts = append(parts, fmt.Sprintf("TCP loss=%.1f%% p90=%.1fms syn_retrans~=%d", s.TCP.LossPercent, s.TCP.P90Ms, s.TCP.SuspectedSYNRetrans))
	} else if s.TCP.Error != "" {
		parts = append(parts, "TCP 不可用")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " · ")
}

func boolText(t theme, on bool, onText, offText string) string {
	if on {
		return t.okText.Render(onText)
	}
	return t.muted.Render(offText)
}

func formatGeoText(country, region, asn, org string) string {
	var parts []string
	if c := strings.TrimSpace(country); c != "" {
		parts = append(parts, c)
	}
	if r := strings.TrimSpace(region); r != "" {
		parts = append(parts, r)
	}
	if a := strings.TrimSpace(asn); a != "" {
		parts = append(parts, a)
	}
	if o := strings.TrimSpace(org); o != "" {
		parts = append(parts, o)
	}
	return strings.Join(parts, " / ")
}
