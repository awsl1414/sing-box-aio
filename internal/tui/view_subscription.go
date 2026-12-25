package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var subFormatLabels = [subFmtCount]string{
	"Sing-box JSON",
	"Mihomo YAML",
	"分享 URI",
	"Base64 订阅",
	"终端 QR 二维码",
}

func (m Model) updateSubscription(kp tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "left", "h":
		m.gitlabShowQR = false
		m.subFmt = (m.subFmt - 1 + subFmtCount) % subFmtCount
		m.refreshSubPreview()
		return m, nil
	case "right", "l", "space", "enter":
		m.gitlabShowQR = false
		m.subFmt = (m.subFmt + 1) % subFmtCount
		m.refreshSubPreview()
		return m, nil
	case "j", "down", "k", "up", "pgdown", "pgup":
		var cmd tea.Cmd
		m.subViewport, cmd = m.subViewport.Update(kp)
		return m, cmd
	case "c":
		return m, m.copySubscriptionFromSubView()
	case "a":
		return m, m.openSubscriptionActionMenu()
	default:
		return m, nil
	}
}

func (m *Model) pushSubscriptionFromSubView() tea.Cmd {
	glOn := m.rawState != nil && m.rawState.Subscription.GitLab.Enabled
	tgOn := m.rawState != nil && m.rawState.Subscription.Telegram.Enabled
	if glOn && tgOn {
		return m.openActionMenu(
			"推送订阅",
			"选择要同步推送的远端通道",
			helpSubscription,
			[]actionItem{
				{Label: "推送至 GitLab 私有仓库", Desc: "提交最新订阅文件并更新直链", Value: "gitlab"},
				{Label: "推送至 Telegram 机器人", Desc: "发送当前订阅信息到绑定会话", Value: "telegram"},
			},
			func(choice string) tea.Cmd {
				switch choice {
				case "gitlab":
					return m.runGitLabPushCmd()
				case "telegram":
					return m.runAction("正在推送至 Telegram...", "Telegram 订阅推送完成", false, func(ctx context.Context) error {
						_, err := m.svc.SubTelegramPush(ctx, "")
						return err
					})
				default:
					return nil
				}
			},
		)
	}
	if glOn {
		return m.runGitLabPushCmd()
	}
	if tgOn {
		return m.runAction("正在推送至 Telegram...", "Telegram 订阅推送完成", false, func(ctx context.Context) error {
			_, err := m.svc.SubTelegramPush(ctx, "")
			return err
		})
	}
	m.setNotice(noticeWarn, "当前未启用 GitLab 或 Telegram 推送，请在「更多操作 a」中配置")
	return m.clearNoticeLater()
}

func (m *Model) openSubscriptionActionMenu() tea.Cmd {
	subToggleLabel := "启动订阅服务"
	subToggleDesc := "对外提供自动更新的订阅链接"
	subEnabled := false
	if m.rawState != nil && m.rawState.Subscription.Server.Enabled {
		subEnabled = true
		subToggleLabel = "停用订阅服务"
		subToggleDesc = "停用后订阅链接将暂时不可访问（需确认）"
	}
	tokenToggleLabel := "显示 GitLab 明文令牌直链"
	if m.gitlabWithToken {
		tokenToggleLabel = "隐藏 GitLab 明文令牌直链"
	}
	qrToggleLabel := "预览 GitLab 直链二维码"
	if m.gitlabShowQR {
		qrToggleLabel = "退出 GitLab 直链二维码预览"
	}
	items := []actionItem{
		{Label: "切换至终端二维码预览", Desc: "方便手机直接扫码导入", Value: "show_qr"},
		{Label: subToggleLabel, Desc: subToggleDesc, Value: "toggle_server"},
		{Label: "修改订阅服务端口", Desc: "自动同步防火墙并重启订阅服务", Value: "port"},
		{Label: "配置订阅加密与公网地址", Desc: "支持自签 HTTPS、绑定证书或反向代理", Value: "tls"},
		{Label: "轮换订阅令牌", Desc: "旧订阅链接将立即失效（需安全确认）", Value: "rotate_token"},
		{Label: "配置 GitLab 私有仓库推送", Desc: "自动备份并生成直链", Value: "gl_cfg"},
		{Label: "立即推送至 GitLab", Desc: "上传当前最新订阅文件", Value: "gl_push"},
		{Label: tokenToggleLabel, Desc: "切换是否在直链中包含访问令牌", Value: "gl_token"},
		{Label: qrToggleLabel, Desc: "切换 GitLab 直链二维码显示", Value: "gl_qr"},
		{Label: "配置 Telegram 机器人推送", Desc: "同时接收证书更新与到期提醒", Value: "tg_cfg"},
		{Label: "立即推送至 Telegram", Desc: "发送当前订阅信息", Value: "tg_push"},
	}

	return m.openActionMenu(
		"订阅与推送操作",
		"选择要执行的订阅管理或远端推送操作",
		helpSubscription,
		items,
		func(action string) tea.Cmd {
			switch action {
			case "show_qr":
				m.gitlabShowQR = false
				m.subFmt = subFmtQR
				m.refreshSubPreview()
				return nil
			case "toggle_server":
				if m.rawState == nil {
					return nil
				}
				if subEnabled {
					return m.openConfirmDialog(
						"确认停用内置订阅服务？",
						"停用后，客户端将无法通过当前订阅链接自动更新节点。",
						"确认停用",
						"取消",
						helpFormSubscription,
						false,
						func() tea.Cmd {
							return m.runAction("正在停止订阅服务...", "已停用内置订阅服务", true, func(ctx context.Context) error {
								_, err := m.svc.SubServerDisable(ctx)
								return err
							})
						},
					)
				}
				return m.runAction("正在启动订阅服务...", "已启用并启动订阅服务", true, func(ctx context.Context) error {
					_, err := m.svc.SubServerEnable(ctx)
					return err
				})
			case "port":
				return m.openSubPortForm()
			case "tls":
				return m.openSubTLSForm()
			case "rotate_token":
				return m.openConfirmDialog(
					"确认轮换订阅令牌？",
					"将生成全新的随机令牌，旧订阅链接会立即失效，所有客户端需重新导入。",
					"确认轮换",
					"取消",
					helpFormSubscription,
					false,
					func() tea.Cmd {
						return m.runAction("正在轮换订阅令牌...", "订阅令牌已轮换，请更新各客户端链接", true, func(ctx context.Context) error {
							_, err := m.svc.SubServerRotateToken(ctx)
							return err
						})
					},
				)
			case "gl_cfg":
				return m.openGitLabForm()
			case "gl_push":
				return m.runGitLabPushCmd()
			case "gl_token":
				return m.toggleGitLabTokenCmd()
			case "gl_qr":
				return m.toggleGitLabQRCmd()
			case "tg_cfg":
				return m.openTelegramForm()
			case "tg_push":
				return m.runAction("正在推送至 Telegram...", "Telegram 订阅推送完成", false, func(ctx context.Context) error {
					_, err := m.svc.SubTelegramPush(ctx, "")
					return err
				})
			default:
				return nil
			}
		},
	)
}

func (m *Model) runGitLabPushCmd() tea.Cmd {
	tick := m.beginBusy("正在推送至 GitLab…", []string{"渲染最新客户端订阅文件", "提交至 GitLab 私有仓库", "生成直链地址"})
	withToken := m.gitlabWithToken
	showQR := m.gitlabShowQR
	svc := m.svc
	work := func() tea.Msg {
		out, err := svc.SubGitLabPushWithOptions(context.Background(), service.GitLabPushOptions{
			CommitMessage: "chore: update subscription via sing-box-aio TUI",
			WithToken:     withToken,
			ShowQR:        showQR,
		})
		if err != nil {
			return gitlabPushedMsg{err: err}
		}
		var commitID, branch string
		if out.Result != nil {
			commitID = out.Result.CommitID
			branch = out.Result.Branch
		}
		return gitlabPushedMsg{
			commitID: commitID,
			branch:   branch,
			links:    out.Links,
		}
	}
	return tea.Batch(tick, work)
}

func (m *Model) toggleGitLabTokenCmd() tea.Cmd {
	if len(m.gitlabPaths) == 0 {
		m.gitlabWithToken = !m.gitlabWithToken
		stateText := "已隐藏"
		if m.gitlabWithToken {
			stateText = "已开启（请注意保密）"
		}
		m.setNotice(noticeWarn, "GitLab 直链明文令牌显示"+stateText+"，推送后生效")
		return m.clearNoticeLater()
	}
	nextToken := !m.gitlabWithToken
	showQR := m.gitlabShowQR
	paths := append([]string(nil), m.gitlabPaths...)
	m.busy = true
	m.busyWrite = false
	m.busyLabel = "正在更新 GitLab 直链..."
	m.busyStartedAt = time.Now()
	svc := m.svc
	work := func() tea.Msg {
		links, err := svc.BuildGitLabLinks(context.Background(), paths, nextToken, showQR)
		return gitlabLinksMsg{links: links, withToken: nextToken, showQR: showQR, err: err}
	}
	return tea.Batch(m.spinner.Tick, work)
}

func (m *Model) toggleGitLabQRCmd() tea.Cmd {
	if len(m.gitlabPaths) == 0 {
		m.gitlabShowQR = !m.gitlabShowQR
		stateText := "已关闭"
		if m.gitlabShowQR {
			stateText = "已开启"
		}
		m.setNotice(noticeWarn, "GitLab 直链二维码预览"+stateText+"，推送后生效")
		return m.clearNoticeLater()
	}
	withToken := m.gitlabWithToken
	nextQR := !m.gitlabShowQR
	paths := append([]string(nil), m.gitlabPaths...)
	m.busy = true
	m.busyWrite = false
	m.busyLabel = "正在生成 GitLab 直链二维码..."
	m.busyStartedAt = time.Now()
	svc := m.svc
	work := func() tea.Msg {
		links, err := svc.BuildGitLabLinks(context.Background(), paths, withToken, nextQR)
		return gitlabLinksMsg{links: links, withToken: withToken, showQR: nextQR, err: err}
	}
	return tea.Batch(m.spinner.Tick, work)
}

func (m *Model) openSubPortForm() tea.Cmd {
	portStr := "39481"
	if m.rawState != nil {
		if idx := strings.LastIndex(m.rawState.Subscription.Server.Listen, ":"); idx >= 0 {
			portStr = m.rawState.Subscription.Server.Listen[idx+1:]
		}
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "修改订阅服务监听端口",
			hint:   "提交后自动同步防火墙并重启订阅服务",
			helpID: helpFormSubscription,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				port, _ := strconv.Atoi(strings.TrimSpace(portStr))
				return m.runAction("正在更新订阅端口...", fmt.Sprintf("订阅端口已修改为 %d", port), true, func(ctx context.Context) error {
					_, err := m.svc.SubServerSetPort(ctx, port)
					return err
				})
			},
		},
		huh.NewGroup(huh.NewInput().Title("监听端口").Value(&portStr).Validate(validateRequiredPort)),
	)
	return m.openForm(af)
}

func (m *Model) openSubTLSForm() tea.Cmd {
	mode := "none"
	certRef := ""
	publicURL := ""
	if m.rawState != nil {
		if m.rawState.Subscription.Server.TLSMode != "" {
			mode = m.rawState.Subscription.Server.TLSMode
		}
		certRef = m.rawState.Subscription.Server.CertRef
		publicURL = m.rawState.Subscription.Server.PublicURL
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "配置订阅加密与公网地址",
			hint:   "支持自签 HTTPS、绑定已有证书或配合反向代理使用",
			helpID: helpFormSubscription,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				return m.runAction("正在更新订阅加密方式...", "订阅加密模式已更新为 "+mode, true, func(ctx context.Context) error {
					_, err := m.svc.SubServerSetTLSWithCertRef(ctx, mode, strings.TrimSpace(certRef), strings.TrimSpace(publicURL))
					return err
				})
			},
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("安全连接模式").Options(
				huh.NewOption("明文 HTTP (none)", "none"),
				huh.NewOption("内置安全证书 HTTPS (self_signed)", "self_signed"),
				huh.NewOption("绑定已有证书 (cert_ref)", "cert_ref"),
				huh.NewOption("反向代理后运行 (behind_proxy)", "behind_proxy"),
			).Value(&mode),
			huh.NewInput().Title("对外公网地址（选填）").Placeholder("https://sub.example.com").Value(&publicURL),
		),
		huh.NewGroup(
			huh.NewInput().Title("要绑定的证书标签").Placeholder("例如 acme-main 或托管证书标签").Value(&certRef),
		).WithHideFunc(func() bool {
			return mode != "cert_ref"
		}),
	)
	return m.openForm(af)
}

func (m *Model) openGitLabForm() tea.Cmd {
	enabled := true
	baseURL := "https://gitlab.com"
	projectID := ""
	branch := "main"
	token := ""
	alreadyConfigured := false
	if m.rawState != nil {
		gl := m.rawState.Subscription.GitLab
		alreadyConfigured = gl.Enabled
		if gl.BaseURL != "" {
			baseURL = gl.BaseURL
		}
		projectID = gl.ProjectID
		if gl.Branch != "" {
			branch = gl.Branch
		}
	}
	hint := "敏感令牌仅保存在本机受保护配置中"
	tokenTitle := "访问令牌 (Access Token)"
	if alreadyConfigured {
		hint = "修改配置时请重新输入 Token（留空无法保存）"
		tokenTitle = "访问令牌（修改配置时请重新输入）"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "配置 GitLab 私有仓库订阅推送",
			hint:   hint,
			helpID: helpFormSubscription,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				if !enabled {
					return m.runAction("正在停用 GitLab 推送...", "已停用 GitLab 推送", true, func(ctx context.Context) error {
						return m.svc.SubGitLabDisable(ctx)
					})
				}
				return m.runAction("正在保存 GitLab 配置...", "已启用 GitLab 订阅推送", true, func(ctx context.Context) error {
					_, err := m.svc.SubGitLabSet(ctx, state.GitLabConfig{
						BaseURL:   strings.TrimSpace(baseURL),
						ProjectID: strings.TrimSpace(projectID),
						Branch:    strings.TrimSpace(branch),
						Token:     strings.TrimSpace(token),
					})
					return err
				})
			},
		},
		huh.NewGroup(
			newConfirmField("启用 GitLab 自动推送", "启用", "不启用", &enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title("GitLab 服务地址").Value(&baseURL),
			huh.NewInput().Title("项目 ID (Project ID)").Value(&projectID),
			huh.NewInput().Title("目标分支").Value(&branch),
			huh.NewInput().Title(tokenTitle).EchoMode(huh.EchoModePassword).Value(&token),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) openTelegramForm() tea.Cmd {
	enabled := true
	botToken := ""
	chatID := ""
	alreadyConfigured := false
	if m.rawState != nil {
		alreadyConfigured = m.rawState.Subscription.Telegram.Enabled
		chatID = m.rawState.Subscription.Telegram.ChatID
	}
	hint := "启用后同时接收证书更新与到期预警通知"
	tokenTitle := "机器人令牌 (Bot Token)"
	if alreadyConfigured {
		hint = "修改配置时请重新输入 Token（留空无法保存）"
		tokenTitle = "机器人令牌（修改配置时请重新输入）"
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:  "配置 Telegram 机器人推送",
			hint:   hint,
			helpID: helpFormSubscription,
			width:  m.width,
			isDark: m.hasDarkBg,
			onSubmit: func() tea.Cmd {
				if !enabled {
					return m.runAction("正在停用 Telegram 推送...", "已停用 Telegram 推送", true, func(ctx context.Context) error {
						return m.svc.SubTelegramDisable(ctx)
					})
				}
				return m.runAction("正在保存 Telegram 配置...", "已启用 Telegram 推送", true, func(ctx context.Context) error {
					_, err := m.svc.SubTelegramSet(ctx, state.TelegramConfig{
						BotToken: strings.TrimSpace(botToken),
						ChatID:   strings.TrimSpace(chatID),
					})
					return err
				})
			},
		},
		huh.NewGroup(
			newConfirmField("启用 Telegram 推送", "启用", "不启用", &enabled),
		),
		huh.NewGroup(
			huh.NewInput().Title(tokenTitle).EchoMode(huh.EchoModePassword).Value(&botToken),
			huh.NewInput().Title("接收会话 ID (Chat ID)").Value(&chatID),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) refreshSubPreview() {
	m.subErr = ""
	if m.rawState == nil {
		m.subPreview = "（请先完成初始化以预览客户端订阅内容）"
		m.subViewport.SetContent(m.subPreview)
		return
	}

	opts := render.ClientRenderOptions{
		PublicBaseURL: service.ResolveSubscriptionBaseURL(m.rawState),
	}
	var (
		content string
		err     error
	)
	switch m.subFmt {
	case subFmtSingBox:
		var raw []byte
		raw, err = render.RenderClientSingBox(m.rawState, opts)
		content = string(raw)
	case subFmtMihomo:
		var raw []byte
		raw, err = render.RenderClientMihomo(m.rawState, opts)
		content = string(raw)
	case subFmtURI:
		var links []string
		links, err = render.RenderShareLinks(m.rawState, opts)
		if len(links) == 0 && err == nil {
			content = "（当前无已启用协议节点）"
		} else {
			content = strings.Join(links, "\n")
		}
	case subFmtBase64:
		content, err = render.RenderBase64Subscription(m.rawState, opts)
	case subFmtQR:
		target := m.subEndpointURL()
		if target == "" {
			links, lErr := render.RenderShareLinks(m.rawState, opts)
			if lErr != nil {
				err = lErr
			} else if len(links) > 0 {
				target = links[0]
			}
		}
		if err == nil {
			if target == "" {
				content = "（暂无可用于生成二维码的订阅地址或分享链接）"
			} else {
				var qr string
				qr, err = render.RenderQRCode(target)
				content = target + "\n\n" + qr
			}
		}
	}
	if err != nil {
		m.subErr = err.Error()
		m.subPreview = "渲染失败: " + err.Error()
	} else {
		m.subPreview = content
	}
	m.subViewport.SetContent(m.subPreview)
	m.subViewport.GotoTop()
}

func (m *Model) setGitLabQRPreview() {
	if len(m.gitlabLinks) == 0 {
		return
	}
	var b strings.Builder
	for i, l := range m.gitlabLinks {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(l.Path + ": " + l.URL)
		if l.QR != "" {
			b.WriteString("\n" + l.QR)
		}
	}
	m.subPreview = b.String()
	m.subViewport.SetContent(m.subPreview)
	m.subViewport.GotoTop()
}

func (m Model) subEndpointURL() string {
	return service.ResolveSubscriptionURL(m.rawState)
}

func (m Model) renderSubscription(w int) string {
	ctx := m.layoutContext()
	availH := ctx.bodyH
	isSplit := w >= wideBreakpoint
	leftW, rightW := w, w
	if isSplit {
		leftW, rightW = splitWidths(w, subLeftRatio, 0, 0)
	}
	leftInnerW := viewportContentWidth(leftW)
	rightInnerW := viewportContentWidth(rightW)

	subURL := orDash(m.subEndpointURL())
	var leftLines []string
	pushEnabled := false
	if m.status != nil {
		sub := m.status.Subscription
		pushEnabled = sub.GitLabEnabled || sub.TelegramEnabled
		svcBadge := m.theme.statusBadge("stop", "已禁用")
		if sub.Enabled {
			if sub.Service.Active {
				svcBadge = m.theme.statusBadge("run", "运行中")
			} else {
				svcBadge = m.theme.statusBadge("stop", "已停止")
			}
		}
		tierText := "-"
		if m.rawState != nil {
			tierText = displayRoutingTierSummary(
				m.rawState.Routing.ClientProfile.Preset,
				m.rawState.Routing.ClientProfile.BlockAds,
			)
		}
		leftLines = append(leftLines,
			m.theme.accent.Render(wrapTextVisual(subURL, leftInnerW)),
			"",
			m.theme.kv("服务状态", svcBadge),
			m.theme.kv("分流档位", m.theme.accent.Render(tierText)),
			m.theme.kv("监听地址", orDash(sub.Listen)),
			m.theme.kv("安全模式", displayTLSMode(sub.TLSMode)),
			m.theme.kv("远端推送", fmt.Sprintf("GitLab %s · Telegram %s",
				boolText(m.theme, sub.GitLabEnabled, "已启用", "已禁用"),
				boolText(m.theme, sub.TelegramEnabled, "已启用", "已禁用"),
			)),
		)
	} else {
		leftLines = append(leftLines, m.theme.muted.Render("未加载订阅状态"))
	}

	btns := []string{
		m.zones.mark("sub:copy", m.theme.btnPrimary("复制订阅链接 c")),
		m.zones.mark("sub:preset", m.theme.btnSecondary("切换分流档位")),
	}
	if pushEnabled {
		btns = append(btns, m.zones.mark("sub:push", m.theme.btnSecondary("推送订阅")))
	}
	btns = append(btns, m.zones.mark("sub:menu", m.theme.btnSecondary("更多操作 a")))
	subBtns := renderToolbarWrap(leftInnerW, btns...)
	leftLines = append(leftLines, "", subBtns)

	if len(m.gitlabLinks) > 0 {
		leftLines = append(leftLines, "", m.theme.renderDivider(max(leftInnerW, 18)), m.theme.tableHead.Render("GitLab Raw 订阅直链"))
		if m.gitlabWithToken {
			leftLines = append(leftLines, m.theme.warnText.Render("⚠ 含访问令牌，切勿外泄"))
		}
		for _, l := range m.gitlabLinks {
			leftLines = append(leftLines, wrapTextVisual(fmt.Sprintf("%s: %s", l.Path, l.URL), leftInnerW))
		}
	}

	// 宽屏左栏剩余高度足够时，将「手机扫码导入」与二维码优雅水平+垂直居中。
	if isSplit && subURL != "-" {
		headerUsed := lipgloss.Height(strings.Join(leftLines, "\n")) + 2 + cardChromeLines // 空行 + 分割线 + 卡片边框标题
		qrAreaH := max(availH-headerUsed, 0)
		if qr, err := render.RenderQRCode(subURL); err == nil && strings.TrimSpace(qr) != "" {
			qrTrim := strings.TrimRight(qr, "\n")
			qrBlock := lipgloss.JoinVertical(lipgloss.Center, m.theme.tableHead.Render("手机扫码导入"), qrTrim)
			if qrAreaH >= lipgloss.Height(qrBlock) && leftInnerW >= lipgloss.Width(qrBlock) {
				leftLines = append(leftLines, "", m.theme.renderDivider(max(leftInnerW, 18)), centerBlock(qrBlock, leftInnerW, qrAreaH))
			} else {
				leftLines = append(leftLines, "", m.theme.muted.Render("提示：当前空间较紧，点击右侧「终端 QR 二维码」查看。"))
			}
		}
	}

	fmtTabs := make([]string, 0, subFmtCount)
	for i := range subFmtCount {
		var pill string
		if i == m.subFmt {
			pill = m.theme.subActive.Render(subFormatLabels[i])
		} else {
			pill = m.theme.subIdle.Render(subFormatLabels[i])
		}
		fmtTabs = append(fmtTabs, m.zones.mark(fmt.Sprintf("sub:fmt:%d", i), pill))
	}
	fmtBar := truncateVisual(strings.Join(fmtTabs, " "), rightInnerW)

	previewTitle := fmt.Sprintf("订阅预览 — %s（%d%%）", subFormatLabels[m.subFmt], int(m.subViewport.ScrollPercent()*100))
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		previewTitle = fmt.Sprintf("GitLab Raw 直链二维码（%d%%）", int(m.subViewport.ScrollPercent()*100))
	}

	if isSplit {
		vpContent := clampLinesCount(m.subViewport.View(), viewportBoxHeight(availH, subFormatBarRows))
		return renderSplitPanes(m.theme, w, availH, subLeftRatio,
			paneSpec{title: "通用订阅链接与服务状态", body: strings.Join(leftLines, "\n")},
			paneSpec{title: previewTitle, body: fmtBar + "\n\n" + vpContent, active: true},
		)
	}

	// 窄屏上下堆叠，严格扣除顶部卡片高度以防底栏溢出。
	topCard := m.theme.renderCard("通用订阅链接与服务状态", strings.Join(leftLines, "\n"), w, false)
	remH := max(availH-lipgloss.Height(topCard), cardChromeLines+subFormatBarRows)
	vpContent := clampLinesCount(m.subViewport.View(), viewportBoxHeight(remH, subFormatBarRows))
	previewCard := m.theme.renderCardSized(previewTitle, fmtBar+"\n\n"+vpContent, w, remH, true)
	return topCard + "\n" + previewCard
}
