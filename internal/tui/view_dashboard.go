package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func (m Model) updateDashboard(key string) (tea.Model, tea.Cmd) {
	if m.uninitialized {
		switch key {
		case "up", "k":
			m.welcomeCursor = moveCursor(m.welcomeCursor, -1, 2)
			return m, nil
		case "down", "j":
			m.welcomeCursor = moveCursor(m.welcomeCursor, 1, 2)
			return m, nil
		case "enter", "space":
			if m.welcomeCursor == 0 {
				return m, m.runInitCmd(service.InitOptions{})
			}
			return m, m.openInitForm()
		case "d":
			if m.isBusy() {
				return m, nil
			}
			return m, m.runDoctorCmd(sys.DoctorOptions{})
		case "a":
			return m, m.openWelcomeActionMenu()
		default:
			return m, nil
		}
	}

	switch key {
	case "up", "k":
		m.scrollPageBy(-1)
		return m, nil
	case "down", "j":
		m.scrollPageBy(1)
		return m, nil
	case "enter":
		m.switchActiveTab(viewSubscription)
		return m, nil
	case "c":
		return m, m.copySubscriptionFromDashboard()
	case "d":
		if m.isBusy() {
			return m, nil
		}
		return m, m.runDoctorCmd(sys.DoctorOptions{})
	case "a":
		return m, m.openDashboardActionMenu()
	default:
		return m, nil
	}
}

func (m *Model) openWelcomeActionMenu() tea.Cmd {
	return m.openActionMenu(
		"首次部署快捷操作",
		"推荐直接选择一键极速部署，全自动完成安装与配置",
		helpWelcome,
		[]actionItem{
			{Label: "★ 一键极速部署（推荐）", Desc: "全自动零配置，约 30 秒完成", Value: "quick_init"},
			{Label: "⚙ 自定义参数部署（进阶）", Desc: "可调整服务器名称、端口与高级选项", Value: "custom_init"},
			{Label: "只读网络体检", Desc: "检测网络与加速能力（不改动配置）", Value: "doctor"},
			{Label: "指定目标网络体检", Desc: "对指定域名或 IP 进行连通探测", Value: "doctor_form"},
		},
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "quick_init":
				return m.runInitCmd(service.InitOptions{})
			case "custom_init":
				return m.openInitForm()
			case "doctor":
				return m.runDoctorCmd(sys.DoctorOptions{})
			case "doctor_form":
				return m.openDoctorForm()
			default:
				return nil
			}
		},
	)
}

func (m *Model) copySubscriptionFromDashboard() tea.Cmd {
	subURL := strings.TrimSpace(m.subEndpointURL())
	if subURL == "" && m.status != nil {
		subURL = strings.TrimSpace(m.status.Subscription.PublicURL)
	}
	return m.copyToClipboard(subURL, "订阅链接")
}

func (m *Model) reloadCoreCmd() tea.Cmd {
	return m.runAction("正在重载代理服务...", "代理服务已平滑重载", true, func(ctx context.Context) error {
		_, err := m.svc.CoreReload(ctx)
		return err
	})
}

func (m *Model) openDashboardActionMenu() tea.Cmd {
	return m.openActionMenu(
		"仪表盘更多操作",
		"中低频操作与排查工具（常用操作已在首页直出）",
		helpDashboard,
		[]actionItem{
			{Label: "查看订阅与二维码", Desc: "直达订阅页复制链接或扫码导入", Value: "sub"},
			{Label: "切换分流档位", Desc: "极简 / 均衡推荐 / 精细全分组", Value: "preset"},
			{Label: "平滑重载服务", Desc: "校验配置并热重载代理服务", Value: "reload"},
			{Label: "只读网络体检", Desc: "检查系统加速能力与当前网络状况", Value: "doctor"},
			{Label: "指定目标网络体检", Desc: "填写目标地址与端口执行连通探测", Value: "doctor_form"},
			{Label: "重新部署向导", Desc: "打开自定义部署表单（可选覆盖配置）", Value: "reinit"},
		},
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "sub":
				m.switchActiveTab(viewSubscription)
				return nil
			case "preset":
				return m.openQuickPresetMenu()
			case "reload":
				return m.reloadCoreCmd()
			case "doctor":
				return m.runDoctorCmd(sys.DoctorOptions{})
			case "doctor_form":
				return m.openDoctorForm()
			case "reinit":
				return m.openInitForm()
			default:
				return nil
			}
		},
	)
}

func (m *Model) runDoctorCmd(opts sys.DoctorOptions) tea.Cmd {
	tick := m.beginRead("正在执行只读网络体检...")
	svc := m.svc
	work := func() tea.Msg {
		report, err := svc.Doctor(context.Background(), opts)
		return doctorLoadedMsg{report: report, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) openDoctorForm() tea.Cmd {
	peer := ""
	portStr := "443"
	countStr := "10"
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "指定目标网络体检",
			hint:   "严格只读，不会修改任何配置；对端地址留空时仅检查本机网络能力",
			helpID: helpFormDefault,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				port, _ := strconv.Atoi(strings.TrimSpace(portStr))
				count, _ := strconv.Atoi(strings.TrimSpace(countStr))
				return m.runDoctorCmd(sys.DoctorOptions{
					Peer:     strings.TrimSpace(peer),
					PeerPort: port,
					Count:    count,
				})
			},
		},
		newFormGroup(
			huh.NewInput().Title("对端域名或 IP（可选）").Placeholder("例如 1.1.1.1 或 example.com").Value(&peer),
			huh.NewInput().Title("检测端口").Placeholder("443").Value(&portStr).Validate(validateOptionalPort),
			huh.NewInput().Title("探测次数（1–50）").Placeholder("10").Value(&countStr).Validate(validateOptionalIntRange("探测次数", 1, 50)),
		),
	)
	return m.openForm(af)
}

func (m *Model) runInitCmd(opts service.InitOptions) tea.Cmd {
	return m.runInitCmdWithNotes(opts, nil)
}

func initProgressLabel(opts service.InitOptions) string {
	if opts.Force {
		return "正在执行重新部署…"
	}
	if strings.TrimSpace(opts.HostnameTag) != "" ||
		strings.TrimSpace(opts.SelfSignSNI) != "" ||
		opts.VLESSPort > 0 || opts.HY2Port > 0 || opts.AnyTLSPort > 0 || opts.SubPort > 0 ||
		opts.DisableSubServer || opts.DisableNAT64 || strings.TrimSpace(opts.NAT64DNS) != "" ||
		opts.SkipCoreInstall || strings.TrimSpace(opts.CoreVersion) != "" || opts.CoreBeta ||
		(opts.EnableKTLS != nil && *opts.EnableKTLS) || strings.TrimSpace(opts.ConfigPath) != "" {
		return "正在执行自定义部署…"
	}
	return "正在执行一键部署…"
}

func (m *Model) runInitCmdWithNotes(opts service.InitOptions, preWarnings []string) tea.Cmd {
	steps := make([]string, len(service.InitProgressSteps))
	copy(steps, service.InitProgressSteps[:])
	tick := m.beginWrite(initProgressLabel(opts), steps)
	ch := make(chan service.ProgressEvent, progressChanBufSize)
	m.progressCh = ch
	svc := m.svc
	fallbackStatePath := m.statePath
	notes := append([]string(nil), preWarnings...)
	work := func() tea.Msg {
		defer close(ch)
		runOpts := opts
		runOpts.OnProgress = func(ev service.ProgressEvent) {
			sendProgressNonBlocking(ch, ev)
		}
		res, err := svc.Init(context.Background(), runOpts)
		if err != nil {
			return initSuccessMsg{Opts: opts, Err: err}
		}
		if res != nil && len(notes) > 0 {
			res.Warnings = append(notes, res.Warnings...)
		}
		out := initSuccessMsg{Opts: opts, Result: res}
		sp := fallbackStatePath
		if res != nil && strings.TrimSpace(res.StatePath) != "" {
			sp = res.StatePath
		}
		if st, loadErr := state.NewStore(sp).Load(); loadErr == nil && st != nil {
			if st.Subscription.Server.Enabled || (res != nil && res.SubServerStarted) {
				out.SubURL = service.ResolveSubscriptionURL(st)
				if out.SubURL != "" {
					if qr, qrErr := render.RenderQRCode(out.SubURL); qrErr == nil {
						out.QRCode = qr
					}
				}
			}
		} else if app.IsPermissionError(loadErr) {
			out.Err = loadErr
			return out
		}
		return out
	}
	return tea.Batch(tick, waitProgressCmd(ch), work)
}

func (m *Model) openInitForm() tea.Cmd {
	hostname := ""
	autoInstallCore := true
	enableSubServer := true
	showAdvanced := false

	sni := cert.DefaultSelfSignedSNI
	vlessPort := ""
	hy2Port := ""
	anytlsPort := ""
	subPort := ""
	enableNAT64 := true
	nat64DNS := ""
	coreVersion := ""
	coreBeta := false
	enableKTLS := false
	configPath := ""
	forceOverwrite := false

	groups := []*huh.Group{
		newFormGroup(
			huh.NewInput().
				Title("给这台服务器起个名字（可选）").
				Placeholder("留空自动使用系统主机名").
				Value(&hostname),
			newConfirmField("自动下载并安装 sing-box 程序", "安装", "跳过", &autoInstallCore),
			newConfirmField("开启手机/电脑订阅链接服务", "开启", "不开启", &enableSubServer),
			newConfirmField("是否调整高级选项？（伪装域名 / 监听端口 / 内核 / IPv6 兼容）", "展开高级", "直接开始", &showAdvanced),
		).Title("第 1 步 · 基础设置"),
		newFormGroup(
			huh.NewInput().
				Title("伪装域名（一般无需修改）").
				Placeholder(cert.DefaultSelfSignedSNI).
				Value(&sni),
			huh.NewInput().
				Title("VLESS-Reality 端口（TCP）").
				Placeholder("留空默认 443").
				Value(&vlessPort).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title("Hysteria2 端口（UDP）").
				Placeholder("留空自动分配随机高端口").
				Value(&hy2Port).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title("AnyTLS 端口（TCP）").
				Placeholder("留空自动分配随机高端口").
				Value(&anytlsPort).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title("订阅服务端口（TCP）").
				Placeholder("留空自动分配随机高端口").
				Value(&subPort).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title("指定 sing-box 内核版本（选填）").
				Placeholder("留空安装最新稳定版，如 1.14.0").
				Value(&coreVersion),
			newConfirmField("允许安装预发布测试版 (beta)", "允许 beta", "仅稳定版", &coreBeta),
			newConfirmField("启用内核 kTLS 高速传输（默认关闭）", "启用", "默认关闭", &enableKTLS),
			huh.NewInput().
				Title("自定义配置文件路径（选填）").
				Placeholder("留空使用默认路径").
				Value(&configPath),
			newConfirmField("纯 IPv6 服务器自动开启兼容模式 (NAT64)", "开启", "关闭", &enableNAT64),
		).Title("第 2 步 · 高级选项").WithHideFunc(func() bool {
			return !showAdvanced
		}),
		newFormGroup(
			huh.NewInput().
				Title("自定义 DNS64 地址（选填）").
				Placeholder("留空使用默认 " + sys.DefaultNAT64DNS).
				Value(&nat64DNS),
		).Title("第 2 步 · IPv6 兼容解析器").WithHideFunc(func() bool {
			return !showAdvanced || !enableNAT64
		}),
	}

	// 仅在已初始化态展示覆盖选项，未初始化态彻底隐藏；默认安全取消，禁止默认覆盖。
	if !m.uninitialized {
		groups = append(groups, newFormGroup(
			newConfirmField("覆盖现有配置重新部署（默认取消以保护现有节点）", "覆盖部署", "保留取消", &forceOverwrite),
		).Title("重新部署确认"))
	}

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "自定义参数部署（进阶）",
			hint:   "所有选项均已填入推荐默认值，按 Tab/Enter 逐项确认，随时按 F1 查看帮助",
			helpID: helpFormInit,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if !m.uninitialized && !forceOverwrite {
					m.setNotice(noticeOK, "已取消重新部署，保留现有配置")
					return m.clearNoticeLater()
				}
				ktlsVal := enableKTLS
				opts := service.InitOptions{
					Force:            !m.uninitialized && forceOverwrite,
					HostnameTag:      strings.TrimSpace(hostname),
					SelfSignSNI:      strings.TrimSpace(sni),
					CoreVersion:      strings.TrimSpace(coreVersion),
					CoreBeta:         coreBeta,
					ConfigPath:       strings.TrimSpace(configPath),
					DisableSubServer: !enableSubServer,
					NAT64DNS:         strings.TrimSpace(nat64DNS),
					DisableNAT64:     !enableNAT64,
					EnableKTLS:       &ktlsVal,
					SkipCoreInstall:  !autoInstallCore,
				}
				if p, err := strconv.Atoi(strings.TrimSpace(vlessPort)); err == nil && p > 0 {
					opts.VLESSPort = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(hy2Port)); err == nil && p > 0 {
					opts.HY2Port = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(anytlsPort)); err == nil && p > 0 {
					opts.AnyTLSPort = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(subPort)); err == nil && p > 0 {
					opts.SubPort = p
				}
				return m.runInitCmd(opts)
			},
		},
		groups...,
	)
	return m.openForm(af)
}

func (m *Model) openInitPortConflictMenu(opts service.InitOptions, conflicts []service.InitPortConflict) tea.Cmd {
	lines := make([]string, 0, len(conflicts))
	for _, c := range conflicts {
		reasonText := "被占用"
		if c.Reason == service.InitPortConflictInternal {
			reasonText = "与本批其他服务端口重复"
		}
		lines = append(lines, fmt.Sprintf("%s %d/%s %s（建议 %d）", c.DisplayName, c.Port, c.Network, reasonText, c.SuggestedPort))
	}
	desc := strings.Join(lines, "\n") + "\n未修改任何配置，请选择处理方式："

	return m.openActionMenu(
		"检测到端口已被占用",
		desc,
		helpFormInit,
		[]actionItem{
			{
				Label: "使用建议空闲端口并继续部署",
				Desc:  "仅调整上述冲突端口（其余端口保持不变），并记录变更提醒",
				Value: "use_suggested",
			},
			{
				Label: "手动指定端口",
				Desc:  "打开 4 端口修改表单（冲突项已预填建议空闲端口）",
				Value: "manual",
			},
			{
				Label: "取消部署（先自行处理端口占用）",
				Desc:  "安全返回，不做任何宿主机修改",
				Value: "cancel",
			},
		},
		func(m *Model, action string) tea.Cmd {
			// 通过 Msg 回到 Model.Update 的最新值副本上执行，避免闭包捕获旧的模型指针。
			return func() tea.Msg {
				return initPortConflictActionMsg{
					action:    action,
					opts:      opts,
					conflicts: append([]service.InitPortConflict(nil), conflicts...),
				}
			}
		},
	)
}

func formatInitPortAdjustmentNotes(conflicts []service.InitPortConflict) []string {
	notes := make([]string, 0, len(conflicts))
	for _, c := range conflicts {
		reasonText := "已被宿主机其他服务占用"
		if c.Reason == service.InitPortConflictInternal {
			reasonText = "与本次初始化中的其他服务端口重复"
		}
		notes = append(notes, fmt.Sprintf("经你授权，%s (%s) 端口 %d %s，已改用空闲端口 %d", c.DisplayName, strings.ToUpper(c.Network), c.Port, reasonText, c.SuggestedPort))
	}
	return notes
}

func (m *Model) openInitPortEditForm(opts service.InitOptions, conflicts []service.InitPortConflict) tea.Cmd {
	conflictMap := make(map[string]service.InitPortConflict, len(conflicts))
	for _, c := range conflicts {
		conflictMap[c.Target] = c
	}

	initialPort := func(target string, cur int, def string) string {
		if c, ok := conflictMap[target]; ok && c.SuggestedPort > 0 {
			return strconv.Itoa(c.SuggestedPort)
		}
		if cur > 0 {
			return strconv.Itoa(cur)
		}
		return def
	}
	fieldTitle := func(target, base string) string {
		if c, ok := conflictMap[target]; ok {
			return fmt.Sprintf("%s（原 %d 冲突，已预填建议 %d）", base, c.Port, c.SuggestedPort)
		}
		return base
	}

	vlessStr := initialPort("vless_reality", opts.VLESSPort, "443")
	hy2Str := initialPort("hysteria2", opts.HY2Port, "")
	anytlsStr := initialPort("anytls", opts.AnyTLSPort, "")
	subStr := initialPort("sub-server", opts.SubPort, "")

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "手动指定部署端口",
			hint:   "冲突项已预填实测空闲端口，可按需修改后按 Enter 重新检测并部署",
			helpID: helpFormInit,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				next := opts
				next.AutoResolvePorts = false
				if p, err := strconv.Atoi(strings.TrimSpace(vlessStr)); err == nil && p > 0 {
					next.VLESSPort = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(hy2Str)); err == nil && p > 0 {
					next.HY2Port = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(anytlsStr)); err == nil && p > 0 {
					next.AnyTLSPort = p
				}
				if p, err := strconv.Atoi(strings.TrimSpace(subStr)); err == nil && p > 0 {
					next.SubPort = p
				}
				return func() tea.Msg {
					return initPortManualSubmitMsg{opts: next}
				}
			},
		},
		newFormGroup(
			huh.NewInput().
				Title(fieldTitle("vless_reality", "VLESS-Reality 端口（TCP）")).
				Placeholder("留空默认 443").
				Value(&vlessStr).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title(fieldTitle("hysteria2", "Hysteria2 端口（UDP）")).
				Placeholder("留空自动分配随机高端口").
				Value(&hy2Str).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title(fieldTitle("anytls", "AnyTLS 端口（TCP）")).
				Placeholder("留空自动分配随机高端口").
				Value(&anytlsStr).
				Validate(validateOptionalPort),
			huh.NewInput().
				Title(fieldTitle("sub-server", "订阅服务端口（TCP）")).
				Placeholder("留空自动分配随机高端口").
				Value(&subStr).
				Validate(validateOptionalPort),
		),
	)
	return m.openForm(af)
}

func applyInitOptPort(opts *service.InitOptions, target string, port int) {
	if opts == nil || port <= 0 {
		return
	}
	switch target {
	case "vless_reality":
		opts.VLESSPort = port
	case "hysteria2":
		opts.HY2Port = port
	case "anytls":
		opts.AnyTLSPort = port
	case "sub-server":
		opts.SubPort = port
	}
}

func (m Model) renderDashboard(w int) string {
	if !m.loaded {
		return m.theme.renderCard("正在加载", m.spinner.View()+" 正在采集服务器环境、服务与证书状态...", w, true)
	}
	if m.loadErr != nil && m.status == nil {
		if app.IsPermissionError(m.loadErr) {
			return m.theme.renderCard("权限不足", tuiPermissionHint, w, false)
		}
		return m.theme.renderCard("加载状态失败", formatTUIError("无法加载系统状态", m.loadErr)+"\n\n按 r 重试 · 按 q 退出", w, false)
	}
	if m.uninitialized || m.status == nil {
		return m.renderWelcomeOnboarding(w)
	}

	st := m.status
	ctx := m.layoutContext()
	var topBanners []string
	var bottomCards []string

	// 证书到期预警横幅。
	if len(st.ExpiringCerts) > 0 {
		items := make([]string, 0, len(st.ExpiringCerts))
		for _, c := range st.ExpiringCerts {
			if c.Expired {
				items = append(items, fmt.Sprintf("%s（已过期）", c.Tag))
			} else {
				items = append(items, fmt.Sprintf("%s（剩%d天）", c.Tag, c.DaysRemaining))
			}
		}
		warnMsg := fmt.Sprintf("⚠ 证书到期预警（阈值 %d 天）: %s  —  按 3 进入证书中心处理", st.WarnBeforeDays, strings.Join(items, "、"))
		topBanners = append(topBanners, m.theme.bannerWarn.Width(max(w, 20)).Render(truncateVisual(warnMsg, max(w-cardHorizChrome, 20))))
	}

	if len(st.Warnings) > 0 {
		warnWrapW := max(w-cardHorizChrome, 20)
		warnLines := make([]string, 0, len(st.Warnings)+1)
		warnLines = append(warnLines, "⚠ 宿主机与防火墙告警（持久显示）")
		for _, warn := range st.Warnings {
			warnLines = append(warnLines, wrapTextVisual("• "+warn, warnWrapW))
		}
		topBanners = append(topBanners, m.theme.bannerWarn.Width(max(w, 20)).Render(strings.Join(warnLines, "\n")))
	}
	if m.doctorReport != nil {
		bottomCards = append(bottomCards, m.renderDoctorCard(w))
	}

	// 服务器环境 + 服务与运行状态。
	geoText := formatGeoText(st.GeoCountry, st.GeoRegion, st.GeoASN, st.GeoOrg)
	nat64Text := m.theme.muted.Render("已禁用")
	if st.NAT64Enabled {
		dnsLabel := orDash(st.NAT64DNS)
		nat64Text = m.theme.okText.Render("已启用") + " (" + dnsLabel + ")"
	}
	ktlsEnabled := m.rawState != nil && m.rawState.Server.KTLSEnabled
	fwText := orDash(st.FirewallBackend)
	if hasNFTDropWarning(st.Warnings) {
		fwText += " " + m.theme.warnText.Render("⚠ 存在 policy drop 链")
	}
	hostBody := strings.Join([]string{
		m.theme.kv("系统", formatOSDisplay(st.Host.OSName, st.Host.OSVersion)),
		m.theme.kv("IPv4", orDash(st.Host.PublicIPv4)),
		m.theme.kv("IPv6", orDash(st.Host.PublicIPv6)),
		m.theme.kv("归属地", orDash(geoText)),
		m.theme.kv("IPv6 兼容", nat64Text),
		m.theme.kv("高速传输", formatKTLSStatus(m.theme, st.Host.KTLSSupported, ktlsEnabled)),
		m.theme.kv("防火墙", fwText),
	}, "\n")

	svcBadge := m.theme.statusBadge("stop", "已停止")
	if st.SingBoxService.Active {
		svcBadge = m.theme.statusBadge("run", "运行中")
	} else if st.SingBoxService.State == "unknown" {
		svcBadge = m.theme.statusBadge("warn", "未知")
	}
	apiLine := m.theme.statusBadge("stop", "已禁用")
	if st.API.Enabled {
		if st.API.Available {
			apiLine = fmt.Sprintf("%s %d 连接 (↓%s ↑%s)", m.theme.statusBadge("run", "正常"), st.API.ConnectionCount, formatBytes(st.API.DownloadTotal), formatBytes(st.API.UploadTotal))
		} else {
			apiLine = m.theme.statusBadge("warn", "异常") + " " + truncateVisual(orDash(st.API.Error), 24)
		}
	}
	coreVer := orDash(st.CoreVersion)
	if st.CoreError != "" {
		coreVer += " " + m.theme.warnText.Render("（异常）")
	}
	coreBody := strings.Join([]string{
		m.theme.kv("内核版本", coreVer),
		m.theme.kv("服务状态", svcBadge),
		m.theme.kv("管理接口", apiLine),
		m.theme.kv("固定隧道", boolText(m.theme, st.CloudflaredOn, "已启用", "已禁用")),
		m.theme.kv("WARP 出口", boolText(m.theme, st.WARPEnabled, "已启用", "已禁用")),
		m.theme.kv("外部出口", fmt.Sprintf("%d 个", st.ExternalOutbound)),
	}, "\n")

	leftBotW, rightBotW := w, w
	if w >= wideBreakpoint {
		leftBotW, rightBotW = splitWidths(w, dashBottomRatio, 0, 0)
	}
	leftBotInnerW := viewportContentWidth(leftBotW)
	rightBotInnerW := viewportContentWidth(rightBotW)

	// 已启用协议与端口（列宽随实际宽度自适应展开，宽屏不无谓截断）。
	enabledCount := 0
	var enabledProtos []service.ProtocolSummary
	protoNameW := 16
	portColW := 10
	for _, p := range st.Protocols {
		if !p.Enabled {
			continue
		}
		enabledCount++
		enabledProtos = append(enabledProtos, p)
		if lw := lipgloss.Width(p.DisplayName); lw > protoNameW {
			protoNameW = lw
		}
		if pw := lipgloss.Width(fmt.Sprintf("端口: %d", p.Port)); pw > portColW {
			portColW = pw
		}
	}
	maxNameAllowed := max(leftBotInnerW-30, 14)
	if protoNameW > maxNameAllowed {
		protoNameW = maxNameAllowed
	}
	var protoLines []string
	for _, p := range enabledProtos {
		extra := ""
		if ex := p.PortExtrasLabel(true); ex != "" {
			extra = " · " + ex
		}
		line := fmt.Sprintf("%s %s  %s · %s%s",
			m.theme.statusBadge("run", "已启用"),
			padVisualRight(truncateVisual(p.DisplayName, protoNameW), protoNameW),
			padVisualRight(fmt.Sprintf("端口: %d", p.Port), portColW),
			"传输: "+displayTransport(p.Transport),
			extra,
		)
		protoLines = append(protoLines, line)
	}
	if len(protoLines) == 0 {
		protoLines = append(protoLines, m.theme.muted.Render("当前暂无已启用协议 — 按 2 进入协议与端口管理"))
	}
	protoTitle := fmt.Sprintf("已启用协议与端口 (%d/%d)", enabledCount, len(st.Protocols))

	// 订阅服务 + 证书健康概要。
	subSvc := m.theme.statusBadge("stop", "已停止")
	if !st.Subscription.Enabled {
		subSvc = m.theme.statusBadge("stop", "已禁用")
	} else if st.Subscription.Service.Active {
		subSvc = m.theme.statusBadge("run", "运行中")
	} else if st.Subscription.Service.State != "" && st.Subscription.Service.State != "inactive" {
		subSvc = m.theme.statusBadge("warn", "异常")
	}
	subAddrVal := strings.TrimSpace(m.subEndpointURL())
	if subAddrVal == "" {
		subAddrVal = strings.TrimSpace(st.Subscription.PublicURL)
	}
	subURLDisplay := orDash(subAddrVal)
	if subAddrVal != "" {
		urlMaxW := max(rightBotInnerW-10, 20)
		// 高度紧凑（如 100×30 且带证书预警横幅）时单行截断，避免长 URL 折行挤掉底边与按钮（完整链接在「5 订阅与通知」展示）。
		if ctx.bodyH >= 28 {
			subURLDisplay = wrapTextVisual(subAddrVal, urlMaxW)
		} else {
			subURLDisplay = truncateVisual(subAddrVal, urlMaxW)
		}
	}
	tierText := "-"
	outputModeText := "-"
	clientIPv6Text := "-"
	if m.rawState != nil {
		tierText = displayRoutingTierSummary(
			m.rawState.Routing.ClientProfile.Preset,
			m.rawState.Routing.ClientProfile.BlockAds,
		)
		outputModeText = formatDashboardOutputIPMode(m.rawState.Server.OutputIPMode)
		clientIPv6Text = formatDashboardClientIPv6(m.rawState.Server.ClientIPv6)
	}
	subBody := strings.Join([]string{
		m.theme.kv("订阅服务", subSvc),
		m.theme.kv("分流档位", m.theme.accent.Render(tierText)),
		m.theme.kv("客户端网络", fmt.Sprintf("输出 %s · IPv6 %s", outputModeText, clientIPv6Text)),
		m.theme.kv("设备覆盖", m.theme.muted.Render("支持按设备 ?ipv6= / ?ip_mode= 覆盖")),
		m.theme.kv("监听/安全", fmt.Sprintf("%s (%s)", orDash(st.Subscription.Listen), displayTLSMode(st.Subscription.TLSMode))),
		m.theme.kv("通用链接", subURLDisplay),
		m.theme.kv("远端推送", fmt.Sprintf("GitLab %s · Telegram %s", boolText(m.theme, st.Subscription.GitLabEnabled, "已启用", "已禁用"), boolText(m.theme, st.Subscription.TelegramEnabled, "已启用", "已禁用"))),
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
		m.theme.kv("证书总数", fmt.Sprintf("%d 张", len(st.Certificates))),
		m.theme.kv("健康统计", fmt.Sprintf("%s %d  %s %d  %s %d",
			m.theme.statusBadge("run", "正常"), certOK,
			m.theme.statusBadge("warn", "预警"), certWarn,
			m.theme.statusBadge("err", "异常"), certErr,
		)),
		m.theme.kv("预警阈值", fmt.Sprintf("到期前 %d 天", st.WarnBeforeDays)),
	}, "\n")

	rightSubCert := subBody + "\n" + m.theme.renderDivider(rightBotInnerW) + "\n" + certBody

	// 窄屏堆叠下将 6 个快捷操作紧凑编排在摘要与明细之间，轻滚即可触达且不压缩明细底边框。
	if w < wideBreakpoint {
		compactBar := renderToolbarWrap(max(w-2, 24),
			m.zones.mark("dash:copy", m.theme.btnPrimary("复制订阅链接 c")),
			m.zones.mark("dash:sub", m.theme.btnSecondary("订阅与二维码")),
			m.zones.mark("dash:preset", m.theme.btnSecondary("切换分流档位")),
			m.zones.mark("dash:reload", m.theme.btnSecondary("重载生效")),
			m.zones.mark("dash:doctor", m.theme.btnSecondary("网络体检 d")),
			m.zones.mark("dash:menu", m.theme.btnSecondary("更多操作 a")),
		)
		row1 := renderSplitPanes(m.theme, w, 0, dashTopRatio,
			paneSpec{title: "服务器环境", body: hostBody},
			paneSpec{title: "服务与运行状态", body: coreBody},
		)
		row2 := renderSplitPanes(m.theme, w, 0, dashBottomRatio,
			paneSpec{title: protoTitle, body: strings.Join(protoLines, "\n"), active: true},
			paneSpec{title: "订阅服务与证书健康", body: rightSubCert},
		)
		sections := make([]string, 0, len(topBanners)+3+len(bottomCards))
		sections = append(sections, topBanners...)
		sections = append(sections, row1, compactBar, row2)
		sections = append(sections, bottomCards...)
		return strings.Join(sections, "\n")
	}

	actionBar := renderToolbarWrap(leftBotInnerW,
		m.zones.mark("dash:copy", m.theme.btnPrimary("复制订阅链接 c")),
		m.zones.mark("dash:sub", m.theme.btnSecondary("订阅与二维码")),
		m.zones.mark("dash:preset", m.theme.btnSecondary("切换分流档位")),
		m.zones.mark("dash:reload", m.theme.btnSecondary("重载生效")),
		m.zones.mark("dash:doctor", m.theme.btnSecondary("网络体检 d")),
		m.zones.mark("dash:menu", m.theme.btnSecondary("更多操作 a")),
	)

	// 计算可选横幅与底部卡片占用的高度，将剩余垂直空间均衡分配给 2x2 主网格。
	optH := 0
	for _, b := range topBanners {
		optH += lipgloss.Height(b)
	}
	for _, c := range bottomCards {
		optH += lipgloss.Height(c)
	}
	gridH := max(ctx.bodyH-optH, 0)

	row1Nat := lipgloss.Height(renderSplitPanes(m.theme, w, 0, dashTopRatio,
		paneSpec{title: "服务器环境", body: hostBody},
		paneSpec{title: "服务与运行状态", body: coreBody},
	))
	row2Nat := lipgloss.Height(renderSplitPanes(m.theme, w, 0, dashBottomRatio,
		paneSpec{title: protoTitle, body: strings.Join(protoLines, "\n") + "\n\n" + actionBar, active: true},
		paneSpec{title: "订阅服务与证书健康", body: rightSubCert},
	))
	row1H, row2H := row1Nat, row2Nat
	if gridH > row1Nat+row2Nat {
		// 上半区按自然内容高度紧凑贴合，将剩余垂直空间优先留给下半区协议列表、订阅证书与快捷操作条。
		row1H = row1Nat
		row2H = max(gridH-row1H, row2Nat)
	}

	leftProtoBody := pinBottomInCard(strings.Join(protoLines, "\n"), actionBar, row2H, true)
	row1 := renderSplitPanes(m.theme, w, row1H, dashTopRatio,
		paneSpec{title: "服务器环境", body: hostBody},
		paneSpec{title: "服务与运行状态", body: coreBody},
	)
	row2 := renderSplitPanes(m.theme, w, row2H, dashBottomRatio,
		paneSpec{title: protoTitle, body: leftProtoBody, active: true},
		paneSpec{title: "订阅服务与证书健康", body: rightSubCert},
	)

	sections := make([]string, 0, len(topBanners)+2+len(bottomCards))
	sections = append(sections, topBanners...)
	sections = append(sections, row1, row2)
	sections = append(sections, bottomCards...)
	return strings.Join(sections, "\n")
}

func (m Model) renderWelcomeOnboarding(w int) string {
	boxWidth := min(max(w-6, 50), 82)
	innerWidth := max(boxWidth-6, 40)

	sysSummary := "部署时自动识别系统并匹配安装方式"
	netSummary := "部署时自动检测公网 IPv4 / IPv6 网络"
	accelSummary := "部署时自动检测内核高速传输能力"
	if m.doctorReport != nil {
		k := m.doctorReport.Kernel
		if strings.TrimSpace(k.KernelVersion) != "" {
			sysSummary = "当前内核版本 " + k.KernelVersion
		}
		if k.SupportsKTLS {
			accelSummary = "支持高速传输加速 (kTLS / BBR)"
		} else if k.BBREnabled {
			accelSummary = "已开启 BBR 拥塞控制加速"
		} else {
			accelSummary = "常规传输模式（可在体检详情查看建议）"
		}
		netParts := []string{}
		if m.doctorReport.IPv4 != nil {
			netParts = append(netParts, "IPv4 就绪")
		}
		if m.doctorReport.IPv6 != nil {
			netParts = append(netParts, "IPv6 就绪")
		}
		if len(netParts) > 0 {
			netSummary = strings.Join(netParts, " / ")
		}
	}

	optionLines := make([]string, 0, 4)
	choices := []struct {
		label string
		desc  string
	}{
		{
			label: "★ 一键极速部署（推荐，全自动零配置）",
			desc:  "自动安装程序、生成内置安全证书、启用主力 3 协议并启动订阅服务",
		},
		{
			label: "⚙ 自定义参数部署（进阶）",
			desc:  "两步向导：可按需修改服务器名称、伪装域名、监听端口等选项",
		},
	}
	for i, c := range choices {
		prefix := "  "
		style := m.theme.rowIdle
		if i == m.welcomeCursor {
			prefix = "▸ "
			style = m.theme.rowActive
		}
		labelLine := padVisualRight(truncateVisual(prefix+c.label, innerWidth), innerWidth)
		descLine := padVisualRight("    "+truncateVisual(c.desc, max(innerWidth-4, 20)), innerWidth)
		zoneID := "welcome:express"
		if i == 1 {
			zoneID = "welcome:custom"
		}
		block := style.Render(labelLine) + "\n" + m.theme.muted.Render(descLine)
		optionLines = append(optionLines, m.zones.mark(zoneID, block))
	}

	lines := []string{
		m.theme.cardTitle.Render("欢迎使用 sing-box-aio"),
		m.theme.muted.Render("无需记忆复杂参数，约 30 秒即可完成部署并获得扫码订阅链接。"),
		"",
		m.theme.tableHead.Render("环境预检摘要"),
		m.theme.kv("系统", truncateVisual(sysSummary, max(innerWidth-8, 20))),
		m.theme.kv("公网网络", truncateVisual(netSummary, max(innerWidth-12, 20))),
		m.theme.kv("加速能力", truncateVisual(accelSummary, max(innerWidth-12, 20))),
		m.theme.kv("端口检测", "部署前检查宿主机端口占用，遇冲突由你自主选择处理方式"),
		"",
		m.theme.renderDivider(innerWidth),
		m.theme.tableHead.Render("请选择部署方式（默认已选中推荐项，直接按 Enter 或单击即可开始）："),
		"",
	}
	lines = append(lines, optionLines...)
	welcomeBtns := renderToolbar(
		m.zones.mark("welcome:doctor", m.theme.btnSecondary("只读网络体检 d")),
		m.zones.mark("welcome:menu", m.theme.btnSecondary("快捷菜单 a")),
		m.zones.mark("welcome:help", m.theme.btnSecondary("查看帮助")),
	)
	lines = append(lines,
		"",
		welcomeBtns,
	)

	card := m.theme.modal.Width(boxWidth).Render(strings.Join(lines, "\n"))
	placed := centerBlock(card, w, max(m.availBodyHeight(), 14))
	if m.doctorReport != nil {
		return placed + "\n" + m.renderDoctorCard(w)
	}
	return placed
}

func (m Model) renderDashboardInitSuccess(w int) string {
	res := m.initSuccess
	subURL := strings.TrimSpace(res.SubURL)
	qr := strings.TrimRight(res.QRCode, "\n")
	hasQR := strings.TrimSpace(qr) != ""
	qrW := 0
	qrH := 0
	if hasQR {
		qrW = lipgloss.Width(qr)
		qrH = lipgloss.Height(qr)
	}

	boxWidth := min(max(w-6, 52), 104)
	if needed := lipgloss.Width(subURL) + 8; subURL != "" && needed > boxWidth {
		boxWidth = min(needed, max(w-2, 52))
	}
	innerWidth := max(boxWidth-6, 40)

	headerLines := []string{
		m.theme.okText.Render("✓ 部署成功 · 立即连接"),
		m.theme.muted.Render("已自动完成配置校验并启动服务，现在可以直接导入客户端使用。"),
		"",
	}

	var infoLines []string
	if res.Result != nil && len(res.Result.EnabledProtocols) > 0 {
		infoLines = append(infoLines, m.theme.tableHead.Render("已启用主力协议"))
		for _, protoName := range res.Result.EnabledProtocols {
			label := displayBindTarget(protoName)
			port := m.resolveProtocolPort(protoName)
			if port > 0 {
				infoLines = append(infoLines, fmt.Sprintf("  • %s  %s",
					padVisualRight(label, 28),
					m.theme.accent.Render(fmt.Sprintf("端口 %d", port)),
				))
			} else {
				infoLines = append(infoLines, "  • "+label)
			}
		}
		infoLines = append(infoLines, "")
	}

	warnMaxW := innerWidth
	canSideBySide := hasQR && w >= 100 && innerWidth >= qrW+48 && m.availBodyHeight() >= qrH+13
	if canSideBySide {
		warnMaxW = max(innerWidth-qrW-4, 36)
	}

	if res.Result != nil && len(res.Result.Warnings) > 0 {
		warnLines := []string{"⚠ 部署注意事项与告警"}
		for _, warn := range res.Result.Warnings {
			warnLines = append(warnLines, "• "+warn)
		}
		infoLines = append(infoLines, m.theme.bannerWarn.Width(warnMaxW).Render(strings.Join(warnLines, "\n")), "")
	}

	guideLines := []string{
		m.theme.tableHead.Render("客户端导入 3 步指引"),
		m.theme.muted.Render("支持 Shadowrocket / sing-box / Mihomo / v2rayN"),
		m.theme.rowIdle.Render("  1. 复制通用订阅链接（或使用手机扫描二维码）"),
		m.theme.rowIdle.Render("  2. 打开客户端 → 新增订阅 / 扫码导入"),
		m.theme.rowIdle.Render("  3. 更新订阅并选择延迟最低的节点即可连接"),
	}

	copyBtn := m.zones.mark("success:copy", m.theme.btnPrimary("复制订阅链接 c"))
	enterBtn := m.zones.mark("success:enter", m.theme.btnSecondary("进入主管理面板 Enter"))
	subBtn := m.zones.mark("success:sub", m.theme.btnSecondary("查看全部订阅格式 s"))
	btnRow := renderToolbarWrap(innerWidth, copyBtn, enterBtn, subBtn)

	var lines []string
	lines = append(lines, headerLines...)

	if canSideBySide {
		leftCol := strings.Join(append(infoLines, guideLines...), "\n")
		leftColW := max(innerWidth-qrW-3, 36)
		leftCol = lipgloss.NewStyle().Width(leftColW).MaxWidth(leftColW).Render(clampLinesWidth(leftCol, leftColW))
		rightCol := m.theme.tableHead.Render("手机扫码导入") + "\n" + qr
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, leftCol, "   ", rightCol), "")
		if subURL != "" {
			lines = append(lines,
				m.theme.tableHead.Render("通用订阅链接（复制后直接导入客户端）"),
				m.theme.accent.Render(subURL),
				"",
			)
		}
	} else {
		lines = append(lines, infoLines...)
		if subURL != "" {
			lines = append(lines,
				m.theme.tableHead.Render("通用订阅链接（复制后直接导入客户端）"),
				m.theme.accent.Render(subURL),
				"",
			)
		}
		if hasQR {
			usedLines := lipgloss.Height(strings.Join(lines, "\n")) + len(guideLines) + 6
			if m.availBodyHeight() >= usedLines+qrH+1 {
				lines = append(lines, m.theme.tableHead.Render("手机扫码导入"), qr, "")
			} else {
				lines = append(lines, m.theme.warnText.Render("提示：当前终端高度不足以完整显示二维码，按 s 可进入订阅页查看。"), "")
			}
		}
		lines = append(lines, guideLines...)
	}

	lines = append(lines, "", m.theme.renderDivider(innerWidth), btnRow)
	box := m.theme.modal.Width(boxWidth).Render(strings.Join(lines, "\n"))
	return centerBlock(box, w, max(m.availBodyHeight(), 12))
}

func (m Model) resolveProtocolPort(name string) int {
	for _, p := range m.protocols {
		if p.Name == name && p.Port > 0 {
			return p.Port
		}
	}
	if m.rawState != nil {
		pr := m.rawState.Protocols
		switch name {
		case "vless_reality":
			return pr.VLESSReality.Port
		case "hysteria2":
			return pr.Hysteria2.Port
		case "anytls":
			return pr.AnyTLS.Port
		case "tuic_v5":
			return pr.TUICv5.Port
		case "vmess_ws":
			return pr.VMessWS.Port
		case "naive":
			return pr.Naive.Port
		case "shadowtls_ss2022":
			return pr.ShadowTLSSS2022.Port
		case "vless_httpupgrade_ech":
			return pr.VLESSHTTPUpgradeECH.Port
		}
	}
	return 0
}

func validateOptionalIntRange(label string, minVal, maxVal int) func(string) error {
	return func(s string) error {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return nil
		}
		v, err := strconv.Atoi(trimmed)
		if err != nil || v < minVal || v > maxVal {
			return fmt.Errorf("%s必须为 %d–%d 的整数", label, minVal, maxVal)
		}
		return nil
	}
}

func formatDashboardOutputIPMode(mode string) string {
	switch state.NormalizeOutputIPMode(mode) {
	case state.OutputIPModeAuto, "":
		return "自适应 (auto)"
	case state.OutputIPModeV4:
		return "仅 IPv4 (v4)"
	case state.OutputIPModeV6:
		return "仅 IPv6 (v6)"
	case state.OutputIPModeBoth:
		return "双栈分离 (both)"
	default:
		return mode
	}
}

func formatDashboardClientIPv6(mode string) string {
	switch state.NormalizeClientIPv6Mode(mode) {
	case state.ClientIPv6Auto:
		return "自适应 (auto)"
	case state.ClientIPv6True:
		return "启用 (true)"
	case state.ClientIPv6False:
		return "禁用 (false)"
	default:
		return mode
	}
}

func formatKTLSStatus(t uiTheme, supported, enabled bool) string {
	if !supported {
		return t.muted.Render("内核不支持")
	}
	if enabled {
		return t.okText.Render("内核支持（已启用）")
	}
	return t.muted.Render("内核支持（默认关闭）")
}

func hasNFTDropWarning(warnings []string) bool {
	for _, w := range warnings {
		lw := strings.ToLower(w)
		if strings.Contains(lw, "nftables") || strings.Contains(lw, "policy drop") {
			return true
		}
	}
	return false
}

func (m Model) renderDoctorCard(w int) string {
	r := m.doctorReport
	if r == nil {
		return ""
	}
	k := r.Kernel
	lines := []string{
		m.theme.kv("内核能力", fmt.Sprintf("内核: %s · BBR: %s (%s) · fq: %s (%s) · kTLS: %s · Brutal: %s",
			orDash(k.KernelVersion),
			boolLabel(k.BBREnabled), orDash(k.CongestionControl),
			boolLabel(k.FQEnabled), orDash(k.DefaultQdisc),
			boolLabel(k.SupportsKTLS), boolLabel(k.TCPBrutalAvailable))),
	}
	if r.IPv4 != nil {
		lines = append(lines, m.theme.kv("IPv4 ("+r.IPv4.Target+")", formatDoctorStack(r.IPv4)))
	}
	if r.IPv6 != nil {
		lines = append(lines, m.theme.kv("IPv6 ("+r.IPv6.Target+")", formatDoctorStack(r.IPv6)))
	}
	if len(r.Advices) == 0 {
		lines = append(lines, m.theme.okText.Render("[正常] 当前内核与已探测链路未发现明显风险。"))
	} else {
		for _, adv := range r.Advices {
			tag := strings.ToUpper(strings.TrimSpace(adv.Level))
			switch tag {
			case "WARN":
				lines = append(lines, m.theme.warnText.Render("[预警] "+adv.Message))
			case "RECOMMEND":
				lines = append(lines, m.theme.accent.Render("[建议] "+adv.Message))
			default:
				lines = append(lines, m.theme.muted.Render("[提示] "+adv.Message))
			}
		}
	}
	return m.theme.renderCard("网络诊断体检（只读，未修改任何配置）", strings.Join(lines, "\n"), w, false)
}

func formatDoctorStack(s *sys.StackProbeSummary) string {
	if s == nil {
		return "-"
	}
	var parts []string
	if s.ICMP.Available {
		parts = append(parts, fmt.Sprintf("ICMP 丢包: %.1f%% · 平均: %.1fms", s.ICMP.LossPercent, s.ICMP.AvgMs))
	} else if s.ICMP.Error != "" {
		parts = append(parts, "ICMP 不可用")
	}
	if s.TCP.Available {
		parts = append(parts, fmt.Sprintf("TCP 丢包: %.1f%% · P90: %.1fms · 疑似重传: %d", s.TCP.LossPercent, s.TCP.P90Ms, s.TCP.SuspectedSYNRetrans))
	} else if s.TCP.Error != "" {
		parts = append(parts, "TCP 不可用")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " · ")
}

func boolLabel(on bool) string {
	if on {
		return "已开启"
	}
	return "未开启"
}

func boolText(t uiTheme, on bool, onText, offText string) string {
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
