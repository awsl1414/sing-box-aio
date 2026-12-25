package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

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
	case "f", "space", "enter":
		m.gitlabShowQR = false
		m.subFmt = (m.subFmt + 1) % subFmtCount
		m.refreshSubPreview()
		return m, nil
	case "j", "down", "k", "up", "pgdown", "pgup":
		var cmd tea.Cmd
		m.subViewport, cmd = m.subViewport.Update(kp)
		return m, cmd
	case "e":
		if m.rawState == nil {
			return m, nil
		}
		if m.rawState.Subscription.Server.Enabled {
			return m, m.runAction("正在停止订阅服务...", "已禁用并停止订阅服务", true, func(ctx context.Context) error {
				_, err := m.svc.SubServerDisable(ctx)
				return err
			})
		}
		return m, m.runAction("正在启动订阅服务...", "已启用并启动订阅服务", true, func(ctx context.Context) error {
			_, err := m.svc.SubServerEnable(ctx)
			return err
		})
	case "t":
		confirm := false
		af := newActiveForm(
			"轮换订阅令牌 (Token)",
			"将生成新的 32 字节随机令牌，旧订阅链接立即失效",
			m.width,
			func() tea.Cmd {
				if !confirm {
					return nil
				}
				return m.runAction("正在轮换 Token...", "订阅令牌已轮换", true, func(ctx context.Context) error {
					_, err := m.svc.SubServerRotateToken(ctx)
					return err
				})
			},
			huh.NewGroup(huh.NewConfirm().Title("确认轮换订阅 Token？").Value(&confirm)),
		)
		return m, m.openForm(af)
	case "p":
		return m, m.openSubPortForm()
	case "T":
		return m, m.openSubTLSForm()
	case "g":
		return m, m.openGitLabForm()
	case "G":
		m.busy = true
		m.busyLabel = "正在推送至 GitLab..."
		withToken := m.gitlabWithToken
		showQR := m.gitlabShowQR
		return m, func() tea.Msg {
			out, err := m.svc.SubGitLabPushWithOptions(context.Background(), service.GitLabPushOptions{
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
	case "v":
		if len(m.gitlabPaths) == 0 {
			m.gitlabWithToken = !m.gitlabWithToken
			m.setNotice(noticeWarn, fmt.Sprintf("GitLab 直链 token 显示已设为 %v（推送后生效）", m.gitlabWithToken))
			return m, m.clearNoticeLater()
		}
		nextToken := !m.gitlabWithToken
		showQR := m.gitlabShowQR
		paths := append([]string(nil), m.gitlabPaths...)
		m.busy = true
		m.busyLabel = "正在更新 GitLab 直链..."
		return m, func() tea.Msg {
			links, err := m.svc.BuildGitLabLinks(context.Background(), paths, nextToken, showQR)
			return gitlabLinksMsg{links: links, withToken: nextToken, showQR: showQR, err: err}
		}
	case "Q":
		if len(m.gitlabPaths) == 0 {
			m.gitlabShowQR = !m.gitlabShowQR
			m.setNotice(noticeWarn, fmt.Sprintf("GitLab 直链二维码已设为 %v（推送后生效）", m.gitlabShowQR))
			return m, m.clearNoticeLater()
		}
		withToken := m.gitlabWithToken
		nextQR := !m.gitlabShowQR
		paths := append([]string(nil), m.gitlabPaths...)
		m.busy = true
		m.busyLabel = "正在生成 GitLab 直链二维码..."
		return m, func() tea.Msg {
			links, err := m.svc.BuildGitLabLinks(context.Background(), paths, withToken, nextQR)
			return gitlabLinksMsg{links: links, withToken: withToken, showQR: nextQR, err: err}
		}
	case "m":
		return m, m.openTelegramForm()
	case "M":
		return m, m.runAction("正在推送至 Telegram...", "Telegram 订阅推送完成", false, func(ctx context.Context) error {
			_, err := m.svc.SubTelegramPush(ctx, "")
			return err
		})
	default:
		return m, nil
	}
}

func (m *Model) openSubPortForm() tea.Cmd {
	portStr := "39481"
	if m.rawState != nil {
		if idx := strings.LastIndex(m.rawState.Subscription.Server.Listen, ":"); idx >= 0 {
			portStr = m.rawState.Subscription.Server.Listen[idx+1:]
		}
	}
	af := newActiveForm(
		"修改订阅服务监听端口",
		"提交后自动同步防火墙并重启订阅服务",
		m.width,
		func() tea.Cmd {
			port, _ := strconv.Atoi(strings.TrimSpace(portStr))
			return m.runAction("正在更新订阅端口...", fmt.Sprintf("订阅端口已修改为 %d", port), true, func(ctx context.Context) error {
				_, err := m.svc.SubServerSetPort(ctx, port)
				return err
			})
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
	af := newActiveForm(
		"配置订阅服务 TLS 与公网地址",
		"支持内置 TLS、cert_ref 绑定证书或反向代理 (behind_proxy)",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在更新订阅 TLS...", "订阅 TLS 模式已更新为 "+mode, true, func(ctx context.Context) error {
				_, err := m.svc.SubServerSetTLSWithCertRef(ctx, mode, strings.TrimSpace(certRef), strings.TrimSpace(publicURL))
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("TLS 模式").Options(
				huh.NewOption("none (明文 HTTP)", "none"),
				huh.NewOption("self_signed (内置自签 HTTPS)", "self_signed"),
				huh.NewOption("cert_ref (绑定证书)", "cert_ref"),
				huh.NewOption("behind_proxy (反向代理)", "behind_proxy"),
			).Value(&mode),
			huh.NewInput().Title("证书引用 cert_ref (tls_mode=cert_ref 时必填)").Placeholder("provider 或 managed tag").Value(&certRef),
			huh.NewInput().Title("对外公网 URL (可选)").Placeholder("https://sub.example.com").Value(&publicURL),
		),
	)
	return m.openForm(af)
}

func (m *Model) openGitLabForm() tea.Cmd {
	enabled := true
	baseURL := "https://gitlab.com"
	projectID := ""
	branch := "main"
	token := ""
	if m.rawState != nil {
		gl := m.rawState.Subscription.GitLab
		if gl.BaseURL != "" {
			baseURL = gl.BaseURL
		}
		projectID = gl.ProjectID
		if gl.Branch != "" {
			branch = gl.Branch
		}
	}
	af := newActiveForm(
		"配置 GitLab 私有仓库订阅推送",
		"敏感 Token 仅写入 0600 的 state.json",
		m.width,
		func() tea.Cmd {
			if !enabled {
				return m.runAction("正在禁用 GitLab...", "已禁用 GitLab 推送", true, func(ctx context.Context) error {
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
		huh.NewGroup(
			huh.NewConfirm().Title("启用 GitLab 推送").Value(&enabled),
			huh.NewInput().Title("GitLab Base URL").Value(&baseURL),
			huh.NewInput().Title("Project ID").Value(&projectID),
			huh.NewInput().Title("分支").Value(&branch),
			huh.NewInput().Title("Access Token").EchoMode(huh.EchoModePassword).Value(&token),
		),
	)
	return m.openForm(af)
}

func (m *Model) openTelegramForm() tea.Cmd {
	enabled := true
	botToken := ""
	chatID := ""
	if m.rawState != nil {
		chatID = m.rawState.Subscription.Telegram.ChatID
	}
	af := newActiveForm(
		"配置 Telegram Bot 订阅与告警推送",
		"启用后同时用于证书更新与到期预警通知",
		m.width,
		func() tea.Cmd {
			if !enabled {
				return m.runAction("正在禁用 Telegram...", "已禁用 Telegram 推送", true, func(ctx context.Context) error {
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
		huh.NewGroup(
			huh.NewConfirm().Title("启用 Telegram 推送").Value(&enabled),
			huh.NewInput().Title("Bot Token").EchoMode(huh.EchoModePassword).Value(&botToken),
			huh.NewInput().Title("Chat ID").Value(&chatID),
		),
	)
	return m.openForm(af)
}

func (m *Model) refreshSubPreview() {
	m.subErr = ""
	if m.rawState == nil {
		m.subPreview = "（请先初始化或加载 state.json 以预览客户端订阅内容）"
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
	statusLine := m.theme.muted.Render("未加载订阅状态")
	if m.status != nil {
		sub := m.status.Subscription
		svcBadge := boolBadge(m.theme, sub.Enabled && sub.Service.Active, "RUNNING", "OFF")
		statusLine = strings.Join([]string{
			fmt.Sprintf("sub-server: %s  ·  监听: %s  ·  TLS: %s", svcBadge, orDash(sub.Listen), orDash(sub.TLSMode)),
			fmt.Sprintf("订阅地址: %s", truncateVisual(orDash(m.subEndpointURL()), max(w-18, 20))),
			fmt.Sprintf("外部推送: GitLab %s (g 配置 / G 推送 / v token=%v / Q qr=%v)  ·  Telegram %s (m 配置 / M 推送)",
				boolText(m.theme, sub.GitLabEnabled, "ON", "OFF"),
				m.gitlabWithToken,
				m.gitlabShowQR,
				boolText(m.theme, sub.TelegramEnabled, "ON", "OFF"),
			),
		}, "\n")
	}

	fmtTabs := make([]string, 0, subFmtCount)
	for i := range subFmtCount {
		if i == m.subFmt {
			fmtTabs = append(fmtTabs, m.theme.subActive.Render(subFormatLabels[i]))
		} else {
			fmtTabs = append(fmtTabs, m.theme.subIdle.Render(subFormatLabels[i]))
		}
	}

	topCard := m.theme.renderCard("订阅服务与外部推送", statusLine, w, false)
	parts := []string{topCard}
	if len(m.gitlabLinks) > 0 {
		glLines := make([]string, 0, len(m.gitlabLinks)+1)
		if m.gitlabWithToken {
			glLines = append(glLines, m.theme.warnText.Render("⚠ 当前直链含 GitLab private_token，切勿外泄（按 v 隐藏）"))
		}
		for _, l := range m.gitlabLinks {
			glLines = append(glLines, fmt.Sprintf("%s: %s", l.Path, truncateVisual(l.URL, max(w-18, 20))))
		}
		parts = append(parts, m.theme.renderCard("GitLab Raw 订阅直链 (v 切换 token · Q 切换二维码)", strings.Join(glLines, "\n"), w, false))
	}
	previewTitle := fmt.Sprintf("本地只读订阅预览 — %s (%d%%)", subFormatLabels[m.subFmt], int(m.subViewport.ScrollPercent()*100))
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		previewTitle = fmt.Sprintf("GitLab Raw 直链二维码 (%d%%)", int(m.subViewport.ScrollPercent()*100))
	}
	parts = append(parts, m.theme.renderCard(previewTitle, strings.Join(fmtTabs, " ")+"\n\n"+m.subViewport.View(), w, true))
	return strings.Join(parts, "\n")
}
