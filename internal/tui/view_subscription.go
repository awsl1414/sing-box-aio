package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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
	case "right", "l", "space":
		m.gitlabShowQR = false
		m.subFmt = (m.subFmt + 1) % subFmtCount
		m.refreshSubPreview()
		return m, nil
	case "enter":
		if m.subFmt == subFmtQR || (m.gitlabShowQR && len(m.gitlabLinks) > 0) {
			return m, m.openQRModal()
		}
		m.gitlabShowQR = false
		m.subFmt = (m.subFmt + 1) % subFmtCount
		m.refreshSubPreview()
		return m, nil
	case "w":
		if m.subFmt == subFmtURI || m.subFmt == subFmtBase64 {
			m.subRawMode = !m.subRawMode
			m.applySubViewportContent()
		}
		return m, nil
	case "z":
		return m, m.openQRModal()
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
			func(m *Model, choice string) tea.Cmd {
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

func (m Model) subContext() string {
	listen := "-"
	tlsMode := "none"
	glState := "关"
	tgState := "关"
	if m.rawState != nil {
		listen = orDash(m.rawState.Subscription.Server.Listen)
		if m.rawState.Subscription.Server.TLSMode != "" {
			tlsMode = m.rawState.Subscription.Server.TLSMode
		}
		if m.rawState.Subscription.GitLab.Enabled {
			glState = "开"
		}
		if m.rawState.Subscription.Telegram.Enabled {
			tgState = "开"
		}
	}
	return fmt.Sprintf("当前监听: %s · TLS: %s · GitLab: %s · TG: %s", listen, tlsMode, glState, tgState)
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
	glEnabled := m.rawState != nil && m.rawState.Subscription.GitLab.Enabled
	tokenToggleLabel := "显示 GitLab 明文令牌直链"
	if m.gitlabWithToken {
		tokenToggleLabel = "隐藏 GitLab 明文令牌直链"
	}
	qrToggleLabel := "预览 GitLab 直链二维码"
	if m.gitlabShowQR {
		qrToggleLabel = "退出 GitLab 直链二维码预览"
	}
	items := []actionItem{
		{Group: "订阅服务", Label: "切换至终端二维码预览", Desc: "方便手机直接扫码导入", Value: "show_qr"},
		{Group: "订阅服务", Label: "修改订阅服务端口", Desc: "自动同步防火墙并重启订阅服务", Value: "port"},
		{Group: "订阅服务", Label: "配置订阅加密与公网地址", Desc: "支持自签 HTTPS、绑定证书或反向代理", Value: "tls"},
		{Group: "远端推送", Label: "配置 GitLab 私有仓库推送", Desc: "自动备份并生成直链", Value: "gl_cfg"},
	}
	if glEnabled {
		items = append(items,
			actionItem{Group: "远端推送", Label: "立即推送至 GitLab", Desc: "上传当前最新订阅文件", Value: "gl_push"},
			actionItem{Group: "远端推送", Label: tokenToggleLabel, Desc: "切换是否在直链中包含访问令牌", Value: "gl_token"},
			actionItem{Group: "远端推送", Label: qrToggleLabel, Desc: "切换 GitLab 直链二维码显示", Value: "gl_qr"},
		)
	}
	items = append(items,
		actionItem{Group: "远端推送", Label: "配置 Telegram 机器人推送", Desc: "同时接收证书更新与到期提醒", Value: "tg_cfg"},
		actionItem{Group: "远端推送", Label: "立即推送至 Telegram", Desc: "发送当前订阅信息", Value: "tg_push"},
	)
	if subEnabled {
		items = append(items,
			actionItem{Group: "高危操作", Label: subToggleLabel, Desc: subToggleDesc, Value: "toggle_server", Danger: true},
		)
	} else {
		items = append([]actionItem{{Group: "订阅服务", Label: subToggleLabel, Desc: subToggleDesc, Value: "toggle_server"}}, items...)
	}
	items = append(items,
		actionItem{Group: "高危操作", Label: "轮换订阅令牌", Desc: "旧订阅链接将立即失效（需安全确认）", Value: "rotate_token", Danger: true},
	)

	return m.openActionMenuWithContext(
		"订阅与推送操作",
		m.subContext(),
		"选择要执行的订阅管理或远端推送操作",
		helpSubscription,
		items,
		func(m *Model, action string) tea.Cmd {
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
					return m.openConfirmDialogWithContext(
						"确认停用内置订阅服务？",
						m.subContext(),
						"停用后，客户端将无法通过当前订阅链接自动更新节点。",
						"确认停用",
						"取消",
						helpFormSubscription,
						false,
						func(m *Model) tea.Cmd {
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
				return m.openConfirmDialogWithContext(
					"确认轮换订阅令牌？",
					m.subContext(),
					"将生成全新的随机令牌，旧订阅链接会立即失效，所有客户端需重新导入。",
					"确认轮换",
					"取消",
					helpFormSubscription,
					false,
					func(m *Model) tea.Cmd {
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
	tick := m.beginWrite("正在推送至 GitLab…", []string{"渲染最新客户端订阅文件", "提交至 GitLab 私有仓库", "生成直链地址"})
	withToken := m.gitlabWithToken
	showQR := m.gitlabShowQR
	svc := m.svc
	work := func() tea.Msg {
		out, err := svc.SubGitLabPush(context.Background(), service.GitLabPushOptions{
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
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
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
	tick := m.beginRead("正在更新 GitLab 直链...")
	svc := m.svc
	work := func() tea.Msg {
		links, err := svc.BuildGitLabLinks(context.Background(), paths, nextToken, showQR)
		return gitlabLinksMsg{links: links, withToken: nextToken, showQR: showQR, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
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
	tick := m.beginRead("正在生成 GitLab 直链二维码...")
	svc := m.svc
	work := func() tea.Msg {
		links, err := svc.BuildGitLabLinks(context.Background(), paths, withToken, nextQR)
		return gitlabLinksMsg{links: links, withToken: withToken, showQR: nextQR, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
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
			title:   "修改订阅服务监听端口",
			context: m.subContext(),
			hint:    "提交后自动同步防火墙并重启订阅服务",
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				port, _ := strconv.Atoi(strings.TrimSpace(portStr))
				return m.runAction("正在更新订阅端口...", fmt.Sprintf("订阅端口已修改为 %d", port), true, func(ctx context.Context) error {
					_, err := m.svc.SubServerSetPort(ctx, port)
					return err
				})
			},
		},
		newFormGroup(huh.NewInput().Title("监听端口").Value(&portStr).Validate(validateRequiredPort)),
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
			title:   "配置订阅加密与公网地址",
			context: m.subContext(),
			hint:    "支持自签 HTTPS、绑定已有证书或配合反向代理使用",
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runAction("正在更新订阅加密方式...", "订阅加密模式已更新为 "+mode, true, func(ctx context.Context) error {
					_, err := m.svc.SubServerSetTLS(ctx, mode, strings.TrimSpace(certRef), strings.TrimSpace(publicURL))
					return err
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("安全连接模式").Options(
				huh.NewOption("明文 HTTP (none)", "none"),
				huh.NewOption("内置安全证书 HTTPS (self_signed)", "self_signed"),
				huh.NewOption("绑定已有证书 (cert_ref)", "cert_ref"),
				huh.NewOption("反向代理后运行 (behind_proxy)", "behind_proxy"),
			).Value(&mode),
			huh.NewInput().Title("对外公网地址（选填）").Placeholder("https://sub.example.com").Value(&publicURL),
		),
		newFormGroup(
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
			title:   "配置 GitLab 私有仓库订阅推送",
			context: m.subContext(),
			hint:    hint,
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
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
		newFormGroup(
			newConfirmField("启用 GitLab 自动推送", "启用", "不启用", &enabled),
		),
		newFormGroup(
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
			title:   "配置 Telegram 机器人推送",
			context: m.subContext(),
			hint:    hint,
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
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
		newFormGroup(
			newConfirmField("启用 Telegram 推送", "启用", "不启用", &enabled),
		),
		newFormGroup(
			huh.NewInput().Title(tokenTitle).EchoMode(huh.EchoModePassword).Value(&botToken),
			huh.NewInput().Title("接收会话 ID (Chat ID)").Value(&chatID),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) cacheQRFor(target string) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", nil
	}
	if m.qrCacheKey == trimmed {
		return m.qrCacheVal, m.qrCacheErr
	}
	qr, err := render.RenderQRCode(trimmed)
	m.qrCacheKey = trimmed
	m.qrCacheVal = qr
	m.qrCacheErr = err
	return qr, err
}

func (m *Model) refreshSubPreview() {
	m.subErr = ""
	if m.rawState == nil {
		m.subPreview = "（请先完成初始化以预览客户端订阅内容）"
		m.applySubViewportContent()
		return
	}
	// 预先缓存当前订阅 URL 二维码，避免 View() 每帧重复编码。
	if subURL := strings.TrimSpace(m.subEndpointURL()); subURL != "" {
		_, _ = m.cacheQRFor(subURL)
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
				qr, err = m.cacheQRFor(target)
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
	m.applySubViewportContent()
	m.subViewport.GotoTop()
}

// unescapeYAMLUnicode 仅在 TUI 预览层把 yaml.v3 对非 BMP/非 ASCII 字符的 \UXXXXXXXX / \uXXXX 转义
// 安全还原为可打印字符（如 🚀/🤖/🎯），保留字面反斜杠（\\）与控制字符不变。
func unescapeYAMLUnicode(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == '\\' {
				b.WriteString(`\\`)
				i += 2
				continue
			}
			hexLen := 0
			switch next {
			case 'U':
				hexLen = 8
			case 'u':
				hexLen = 4
			}
			if hexLen > 0 && i+2+hexLen <= len(s) {
				hexPart := s[i+2 : i+2+hexLen]
				if val, err := strconv.ParseUint(hexPart, 16, 32); err == nil {
					r := rune(val)
					if r > 0x7f && utf8.ValidRune(r) && unicode.IsPrint(r) {
						b.WriteRune(r)
						i += 2 + hexLen
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isQRMatrixLine(line string) bool {
	return strings.ContainsAny(line, "▀▄█")
}

// formatSubPreview 仅负责 TUI 视口展示格式化，不修改 m.subPreview，确保按 c 始终复制原始完整内容。
func formatSubPreview(raw string, fmtType subFormat, wrap bool, wrapWidth int) string {
	if raw == "" {
		return raw
	}
	switch fmtType {
	case subFmtMihomo:
		return unescapeYAMLUnicode(raw)
	case subFmtURI, subFmtBase64:
		if wrap && wrapWidth > 0 {
			return wrapTextVisual(raw, wrapWidth)
		}
		return raw
	case subFmtQR:
		if wrapWidth <= 0 {
			return raw
		}
		lines := strings.Split(raw, "\n")
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			if isQRMatrixLine(l) {
				out = append(out, l)
			} else {
				out = append(out, wrapTextVisual(l, wrapWidth))
			}
		}
		return strings.Join(out, "\n")
	default:
		return raw
	}
}

func (m *Model) applySubViewportContent() {
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		m.subViewport.SetContent(m.subPreview)
		return
	}
	m.subViewport.SetContent(formatSubPreview(m.subPreview, m.subFmt, !m.subRawMode, m.subViewport.Width()))
}

func (m Model) qrModalTarget() (title, target, qr string, err error) {
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		for _, l := range m.gitlabLinks {
			if strings.TrimSpace(l.URL) == "" {
				continue
			}
			q := l.QR
			if strings.TrimSpace(q) == "" && m.qrCacheKey == strings.TrimSpace(l.URL) {
				q = m.qrCacheVal
				err = m.qrCacheErr
			}
			return "GitLab 直链二维码 · " + l.Path, l.URL, strings.TrimRight(q, "\n"), err
		}
	}
	target = strings.TrimSpace(m.subEndpointURL())
	if target == "" && m.rawState != nil {
		opts := render.ClientRenderOptions{
			PublicBaseURL: service.ResolveSubscriptionBaseURL(m.rawState),
		}
		if links, lErr := render.RenderShareLinks(m.rawState, opts); lErr == nil && len(links) > 0 {
			target = strings.TrimSpace(links[0])
		} else if lErr != nil {
			err = lErr
		}
	}
	if target == "" || err != nil {
		return "订阅二维码（全屏扫码）", target, "", err
	}
	if m.qrCacheKey == target {
		return "订阅二维码（全屏扫码）", target, strings.TrimRight(m.qrCacheVal, "\n"), m.qrCacheErr
	}
	return "订阅二维码（全屏扫码）", target, "", nil
}

func (m *Model) openQRModal() tea.Cmd {
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		for _, l := range m.gitlabLinks {
			u := strings.TrimSpace(l.URL)
			if u == "" {
				continue
			}
			if strings.TrimSpace(l.QR) == "" {
				if _, err := m.cacheQRFor(u); err != nil {
					m.setNotice(noticeErr, formatTUIError("生成二维码失败", err))
					return m.clearNoticeLater()
				}
			}
			m.subQRModal = true
			return nil
		}
	}
	target := strings.TrimSpace(m.subEndpointURL())
	if target == "" && m.rawState != nil {
		opts := render.ClientRenderOptions{
			PublicBaseURL: service.ResolveSubscriptionBaseURL(m.rawState),
		}
		if links, lErr := render.RenderShareLinks(m.rawState, opts); lErr == nil && len(links) > 0 {
			target = strings.TrimSpace(links[0])
		} else if lErr != nil {
			m.setNotice(noticeErr, formatTUIError("生成二维码失败", lErr))
			return m.clearNoticeLater()
		}
	}
	if target == "" {
		m.setNotice(noticeWarn, "当前暂无可用于生成二维码的订阅链接或分享链接")
		return m.clearNoticeLater()
	}
	qr, err := m.cacheQRFor(target)
	if err != nil {
		m.setNotice(noticeErr, formatTUIError("生成二维码失败", err))
		return m.clearNoticeLater()
	}
	if strings.TrimSpace(qr) == "" {
		m.setNotice(noticeWarn, "当前暂无可用于生成二维码的订阅链接或分享链接")
		return m.clearNoticeLater()
	}
	m.subQRModal = true
	return nil
}

func (m Model) handleQRModalKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "enter", "z", "q":
		m.subQRModal = false
		return m, nil
	case "c":
		_, target, _, _ := m.qrModalTarget()
		if target != "" {
			return m, m.copyToClipboard(target, "订阅链接")
		}
		return m, nil
	default:
		return m, nil
	}
}

func (m Model) handleQRModalClick(zone string, hit bool) (tea.Model, tea.Cmd) {
	switch zone {
	case "qr:copy":
		_, target, _, _ := m.qrModalTarget()
		if target != "" {
			return m, m.copyToClipboard(target, "订阅链接")
		}
		return m, nil
	case "qr:close":
		m.subQRModal = false
		return m, nil
	case "qr:box":
		return m, nil
	default:
		if !hit {
			m.subQRModal = false
		}
		return m, nil
	}
}

func (m Model) renderQRModalOverlay(w, h int) string {
	title, target, qr, err := m.qrModalTarget()
	hintLine := m.theme.hint("c", "复制链接") + " · " + m.theme.hint("Esc/Enter/z", "关闭返回")
	if m.notice.kind != noticeNone && strings.TrimSpace(m.notice.text) != "" {
		hintLine = m.renderNoticeBanner(max(w-4, 20))
	}

	if err != nil || strings.TrimSpace(qr) == "" {
		msg := "暂无可用于生成二维码的订阅链接。"
		if err != nil {
			msg = "二维码生成失败：" + err.Error()
		}
		btns := renderToolbarWrap(max(w-10, 20),
			m.zones.mark("qr:close", m.theme.btnPrimary("关闭 Esc")),
		)
		content := m.theme.cardTitle.Render("◆ "+title) + "\n\n" + wrapTextVisual(msg, max(w-10, 20)) + "\n\n" + btns
		box := m.zones.mark("qr:box", m.theme.modal.Width(min(max(w-4, 30), 68)).Render(content))
		return centerBlock(box, w, h)
	}

	qrLines := strings.Split(qr, "\n")
	qrH := len(qrLines)
	qrW := lipgloss.Width(qr)

	// 标准带框居中模式：高度与宽度充足时显示标题、URL 与按钮。
	if qrH+7 <= h && qrW+6 <= w {
		btns := renderToolbarWrap(max(w-10, 20),
			m.zones.mark("qr:copy", m.theme.btnPrimary("复制链接 c")),
			m.zones.mark("qr:close", m.theme.btnSecondary("关闭 Esc")),
		)
		urlMaxW := max(min(w-10, 72), qrW)
		urlLine := m.theme.accent.Render(wrapTextVisual(target, urlMaxW))
		inner := lipgloss.JoinVertical(lipgloss.Center,
			m.theme.cardTitle.Render("◆ "+title),
			"",
			qr,
			"",
			urlLine,
			"",
			btns,
		)
		style := modalStyleForHeight(m.theme, h)
		box := m.zones.mark("qr:box", style.Render(inner))
		return m.overlayQRNotice(centerBlock(box, w, h), w)
	}

	// 紧凑带框模式（典型如 80x24 下的 Version 4 QR，18 行 QR + 标题 + 按钮 + 上下边框 = 22~24 行）。
	if qrH+4 <= h && qrW+6 <= w {
		actionRow := lipgloss.JoinHorizontal(lipgloss.Center,
			m.zones.mark("qr:copy", m.theme.btnPrimary("复制 c")),
			"  ",
			m.zones.mark("qr:close", m.theme.btnSecondary("关闭 Esc")),
		)
		inner := lipgloss.JoinVertical(lipgloss.Center,
			m.theme.cardTitle.Render("◆ "+title),
			qr,
			actionRow,
		)
		box := m.zones.mark("qr:box", m.theme.modal.Padding(0, 2).Render(inner))
		return m.overlayQRNotice(centerBlock(box, w, h), w)
	}

	// 极紧凑无外框全屏模式（例如 80x24 下 101 字符 Version 6 URL 产生 22 行 QR，留 1 行提示确保零裁切）。
	if qrH+1 <= h && qrW <= w {
		bottom := truncateVisual(hintLine, w)
		block := lipgloss.JoinVertical(lipgloss.Center, qr, bottom)
		return centerBlock(m.zones.mark("qr:box", block), w, h)
	}

	// 终端实在过矮/过窄无法完整容纳二维码时，给出清晰最小推荐尺寸与复制按钮。
	recH := qrH + 4
	recW := qrW + 6
	warnLines := []string{
		m.theme.cardTitle.Render("◆ " + title),
		"",
		m.theme.warnText.Render(wrapTextVisual(fmt.Sprintf("当前终端（%d×%d）空间不足以完整显示此二维码。", w, h), max(w-10, 20))),
		wrapTextVisual(fmt.Sprintf("建议将终端调整至至少 %d 列 × %d 行后再扫码，或直接复制订阅链接手动导入。", recW, recH), max(w-10, 20)),
		"",
		m.theme.accent.Render(wrapTextVisual(target, max(w-10, 20))),
		"",
		renderToolbarWrap(max(w-10, 20),
			m.zones.mark("qr:copy", m.theme.btnPrimary("复制链接 c")),
			m.zones.mark("qr:close", m.theme.btnSecondary("关闭 Esc")),
		),
	}
	boxW := min(max(w-4, 30), 68)
	box := m.zones.mark("qr:box", modalStyleForHeight(m.theme, h).Width(boxW).Render(strings.Join(warnLines, "\n")))
	out := centerBlock(box, w, h)
	return m.overlayQRNotice(out, w)
}

func (m Model) overlayQRNotice(rendered string, w int) string {
	if m.notice.kind == noticeNone || strings.TrimSpace(m.notice.text) == "" {
		return rendered
	}
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 {
		return rendered
	}
	lines[len(lines)-1] = m.renderNoticeBanner(w)
	return strings.Join(lines, "\n")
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
		b.WriteString(l.Path)
		b.WriteString(": ")
		b.WriteString(l.URL)
		if l.QR != "" {
			b.WriteByte('\n')
			b.WriteString(l.QR)
		}
	}
	m.subPreview = b.String()
	m.applySubViewportContent()
	m.subViewport.GotoTop()
}

func (m Model) subEndpointURL() string {
	return service.ResolveSubscriptionURL(m.rawState)
}

func (m Model) subTopCardLines(leftW int) []string {
	leftInnerW := viewportContentWidth(leftW)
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
		m.zones.mark("sub:qr-zoom", m.theme.btnSecondary("放大二维码 z")),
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
	return leftLines
}

func (m Model) renderSubTopCard(w int) string {
	return m.theme.renderCard("通用订阅链接与服务状态", strings.Join(m.subTopCardLines(w), "\n"), w, false)
}

func (m Model) measureSubTopCardHeight(w int) int {
	return lipgloss.Height(m.renderSubTopCard(w))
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
	leftLines := m.subTopCardLines(leftW)

	// 宽屏下若右侧已是终端 QR 子页，左栏改为展示扫码指引，杜绝双栏重复渲染相同二维码。
	if isSplit && subURL != "-" {
		if m.subFmt == subFmtQR && !m.gitlabShowQR {
			guideLines := []string{
				m.theme.renderDivider(max(leftInnerW, 18)),
				m.theme.tableHead.Render("手机扫码导入指引"),
				wrapTextVisual("• 支持客户端：sing-box、Clash Verge / Mihomo、Shadowrocket、v2rayN 等", leftInnerW),
				wrapTextVisual("• 右侧已展示完整订阅二维码，可直接用相机或客户端扫码导入", leftInnerW),
				wrapTextVisual("• 按 z 或 Enter 可打开全屏居中二维码，扫码更清晰", leftInnerW),
				wrapTextVisual("• 按 c 可一键复制原始完整订阅链接", leftInnerW),
			}
			leftLines = append(leftLines, "", strings.Join(guideLines, "\n"))
		} else {
			headerUsed := lipgloss.Height(strings.Join(leftLines, "\n")) + 2 + cardChromeLines // 空行 + 分割线 + 卡片边框标题
			qrAreaH := max(availH-headerUsed, 0)
			if m.qrCacheKey == subURL && m.qrCacheErr == nil && strings.TrimSpace(m.qrCacheVal) != "" {
				qrTrim := strings.TrimRight(m.qrCacheVal, "\n")
				qrBlock := lipgloss.JoinVertical(lipgloss.Center, m.theme.tableHead.Render("手机扫码导入"), qrTrim)
				if qrAreaH >= lipgloss.Height(qrBlock) && leftInnerW >= lipgloss.Width(qrBlock) {
					leftLines = append(leftLines, "", m.theme.renderDivider(max(leftInnerW, 18)), centerBlock(qrBlock, leftInnerW, qrAreaH))
				} else {
					leftLines = append(leftLines, "", m.theme.muted.Render(wrapTextVisual("提示：当前空间较紧，按 z 放大二维码或切换右侧「终端 QR 二维码」查看。", leftInnerW)))
				}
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

	pct := int(m.subViewport.ScrollPercent() * 100)
	previewTitle := fmt.Sprintf("订阅预览 — %s（%d%%）", subFormatLabels[m.subFmt], pct)
	switch {
	case m.gitlabShowQR && len(m.gitlabLinks) > 0:
		previewTitle = fmt.Sprintf("GitLab Raw 直链二维码（z/Enter 放大 · %d%%）", pct)
	case m.subFmt == subFmtURI || m.subFmt == subFmtBase64:
		if m.subRawMode {
			previewTitle = fmt.Sprintf("订阅预览 — %s（原始单行 · w 折行 · %d%%）", subFormatLabels[m.subFmt], pct)
		} else {
			previewTitle = fmt.Sprintf("订阅预览 — %s（软折行 · w 单行 · %d%%）", subFormatLabels[m.subFmt], pct)
		}
	case m.subFmt == subFmtQR:
		previewTitle = fmt.Sprintf("订阅预览 — %s（z/Enter 放大 · %d%%）", subFormatLabels[m.subFmt], pct)
	}

	if isSplit {
		vpContent := clampLinesCount(m.subViewport.View(), viewportBoxHeight(availH, subFormatBarRows))
		return renderSplitPanes(m.theme, w, availH, subLeftRatio,
			paneSpec{title: "通用订阅链接与服务状态", body: strings.Join(leftLines, "\n")},
			paneSpec{title: previewTitle, body: fmtBar + "\n\n" + vpContent, active: true},
		)
	}

	// 窄屏上下堆叠，严格扣除顶部卡片高度以防底栏溢出。
	topCard := m.renderSubTopCard(w)
	remH := max(availH-lipgloss.Height(topCard), cardChromeLines+subFormatBarRows)
	vpContent := clampLinesCount(m.subViewport.View(), viewportBoxHeight(remH, subFormatBarRows))
	previewCard := m.theme.renderCardSized(previewTitle, fmtBar+"\n\n"+vpContent, w, remH, true)
	return topCard + "\n" + previewCard
}
