package tui

import (
	"context"
	"fmt"
	"net"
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

var subFormatCompactLabels = [subFmtCount]string{
	"sing-box",
	"Mihomo",
	"URI",
	"Base64",
	"二维码",
}

var subDeviceModeQueries = [subModeCount]string{
	"",
	"?ipv6=auto&ip_mode=auto",
	"?ipv6=false&ip_mode=v4",
	"?ipv6=true&ip_mode=both",
}

var subDeviceModeLabels = [subModeCount]string{
	"默认",
	"自适应",
	"纯 IPv4",
	"双栈",
}

var defaultGitLabArtifactPaths = []string{
	"sing-box.json",
	"mihomo.yaml",
	"sub.txt",
	"links.txt",
	"sing-box-v4.json",
	"mihomo-v4.yaml",
	"sub-v4.txt",
	"links-v4.txt",
}

func (m Model) subModeLabel() string {
	if m.subMode >= 0 && m.subMode < subModeCount {
		return subDeviceModeLabels[m.subMode]
	}
	return subDeviceModeLabels[subModeDefault]
}

func (m Model) subModeQuery() string {
	if m.subMode >= 0 && m.subMode < subModeCount {
		return subDeviceModeQueries[m.subMode]
	}
	return ""
}

func (m Model) subRenderOptions() render.ClientRenderOptions {
	opts := render.ClientRenderOptions{
		PublicBaseURL: service.ResolveSubscriptionBaseURL(m.rawState),
	}
	switch m.subMode {
	case subModeAuto:
		opts.ClientIPv6 = nil
		opts.OutputIPMode = state.OutputIPModeAuto
	case subModeIPv4Only:
		v := false
		opts.ClientIPv6 = &v
		opts.OutputIPMode = state.OutputIPModeV4
	case subModeDualStack:
		v := true
		opts.ClientIPv6 = &v
		opts.OutputIPMode = state.OutputIPModeBoth
	default:
		opts.ClientIPv6 = nil
		opts.OutputIPMode = ""
	}
	return opts
}

func (m *Model) cycleSubDeviceMode() {
	m.subMode = (m.subMode + 1) % subModeCount
	m.gitlabShowQR = false
	m.refreshSubPreview()
	m.syncViewports()
}

func (m Model) subCopyButtonLabel() string {
	hasPreview := strings.TrimSpace(m.subPreview) != "" && m.subErr == ""
	hasURL := strings.TrimSpace(m.subEndpointURL()) != ""
	if ((m.subFmt == subFmtURI || m.subFmt == subFmtBase64) && hasPreview) || !hasURL {
		return "复制当前内容 c"
	}
	return "复制订阅链接 c"
}

func displaySubListenAddr(listen string) string {
	trimmed := strings.TrimSpace(listen)
	if trimmed == "" {
		return "-"
	}
	if host, port, err := net.SplitHostPort(trimmed); err == nil && strings.TrimSpace(host) == "" && strings.TrimSpace(port) != "" {
		return fmt.Sprintf(":%s（双栈 IPv4/IPv6）", strings.TrimSpace(port))
	}
	return trimmed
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
	case "v":
		m.cycleSubDeviceMode()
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
					return m.openTelegramPushForm()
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
		return m.openTelegramPushForm()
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
	return fmt.Sprintf("当前监听: %s · TLS: %s · GitLab: %s · TG: %s", displaySubListenAddr(listen), displayTLSMode(tlsMode), glState, tgState)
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
	subBaseURL := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	items := []actionItem{
		{Group: "订阅服务", Label: "切换至终端二维码预览", Desc: "方便手机直接扫码导入", Value: "show_qr"},
		{Group: "订阅服务", Label: "切换设备模式", Desc: fmt.Sprintf("当前：%s（按 v 可循环切换）", m.subModeLabel()), Value: "cycle_mode"},
	}
	if subBaseURL != "" {
		items = append(items,
			actionItem{Group: "订阅服务", Label: "复制显式格式订阅链接", Desc: "复制 /singbox.json、/mihomo.yaml 等直链（含当前设备模式）", Value: "copy_explicit"},
		)
	}
	items = append(items,
		actionItem{Group: "订阅服务", Label: "修改订阅服务端口", Desc: "自动同步防火墙并重启订阅服务", Value: "port"},
		actionItem{Group: "订阅服务", Label: "配置订阅加密与公网地址", Desc: "支持自签 HTTPS、绑定托管证书或反向代理", Value: "tls"},
		actionItem{Group: "远端推送", Label: "配置 GitLab 私有仓库推送", Desc: "自动备份并生成直链", Value: "gl_cfg"},
	)
	if glEnabled {
		items = append(items,
			actionItem{Group: "远端推送", Label: "立即推送至 GitLab", Desc: "上传当前最新订阅文件", Value: "gl_push"},
			actionItem{Group: "远端推送", Label: "复制 GitLab 直链", Desc: "复制 Raw 订阅直链（含 -v4 纯 IPv4 产物）", Value: "gl_copy"},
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
			case "cycle_mode":
				m.cycleSubDeviceMode()
				return nil
			case "copy_explicit":
				return m.openExplicitFormatCopyMenu()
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
							return m.runActionWarnings("正在停止订阅服务...", "已停用内置订阅服务", true, func(ctx context.Context) ([]string, error) {
								res, err := m.svc.SubServerDisable(ctx)
								if err != nil || res == nil {
									return nil, err
								}
								return res.Warnings, nil
							})
						},
					)
				}
				return m.runActionWarnings("正在启动订阅服务...", "已启用并启动订阅服务", true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.SubServerEnable(ctx)
					if err != nil || res == nil {
						return nil, err
					}
					return res.Warnings, nil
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
						return m.runActionWarnings("正在轮换订阅令牌...", "订阅令牌已轮换，请更新各客户端链接", true, func(ctx context.Context) ([]string, error) {
							res, err := m.svc.SubServerRotateToken(ctx)
							if err != nil || res == nil {
								return nil, err
							}
							return res.Warnings, nil
						})
					},
				)
			case "gl_cfg":
				return m.openGitLabForm()
			case "gl_push":
				return m.runGitLabPushCmd()
			case "gl_copy":
				return m.openGitLabCopyMenu()
			case "gl_token":
				return m.toggleGitLabTokenCmd()
			case "gl_qr":
				return m.toggleGitLabQRCmd()
			case "tg_cfg":
				return m.openTelegramForm()
			case "tg_push":
				return m.openTelegramPushForm()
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

func (m *Model) openExplicitFormatCopyMenu() tea.Cmd {
	base := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	if base == "" {
		m.setNotice(noticeWarn, "当前未启用订阅服务或无可用订阅地址")
		return m.clearNoticeLater()
	}
	query := m.subModeQuery()
	suffixNote := "默认"
	if query != "" {
		suffixNote = m.subModeLabel() + " (" + query + ")"
	}
	specs := []struct {
		label string
		path  string
		what  string
	}{
		{"sing-box 配置 (/singbox.json)", "/singbox.json", "sing-box 订阅链接"},
		{"Mihomo 配置 (/mihomo.yaml)", "/mihomo.yaml", "Mihomo 订阅链接"},
		{"分享 URI 列表 (/links.txt)", "/links.txt", "分享 URI 订阅链接"},
		{"Base64 订阅 (/base64.txt)", "/base64.txt", "Base64 订阅链接"},
	}
	items := make([]actionItem, 0, len(specs))
	urlByVal := make(map[string]struct{ url, what string }, len(specs))
	for _, sp := range specs {
		full := base + sp.path + query
		items = append(items, actionItem{Label: sp.label, Desc: full, Value: sp.path})
		urlByVal[sp.path] = struct{ url, what string }{url: full, what: sp.what}
	}
	return m.openActionMenuWithContext(
		"复制显式格式订阅链接",
		"当前设备模式: "+suffixNote,
		"选择要复制的显式格式端点链接（自动附带当前设备模式参数）",
		helpSubscription,
		items,
		func(m *Model, choice string) tea.Cmd {
			if target, ok := urlByVal[choice]; ok {
				return m.copyToClipboard(target.url, target.what)
			}
			return nil
		},
	)
}

func (m *Model) openGitLabCopyMenu() tea.Cmd {
	links := m.gitlabLinks
	if len(links) == 0 && m.svc != nil {
		paths := m.gitlabPaths
		if len(paths) == 0 {
			paths = defaultGitLabArtifactPaths
		}
		built, err := m.svc.BuildGitLabLinks(context.Background(), paths, m.gitlabWithToken, false)
		if err != nil {
			m.setNotice(noticeErr, formatTUIError("生成 GitLab 直链失败", err))
			return m.clearNoticeLater()
		}
		links = built
	}
	if len(links) == 0 {
		m.setNotice(noticeWarn, "当前暂无可复制的 GitLab 直链，请先完成 GitLab 配置或推送")
		return m.clearNoticeLater()
	}
	items := make([]actionItem, 0, len(links))
	byPath := make(map[string]string, len(links))
	for _, l := range links {
		if strings.TrimSpace(l.URL) == "" {
			continue
		}
		group := "主产物"
		if strings.Contains(l.Path, "-v4.") {
			group = "纯 IPv4 产物"
		}
		items = append(items, actionItem{
			Group: group,
			Label: l.Path,
			Desc:  l.URL,
			Value: l.Path,
		})
		byPath[l.Path] = l.URL
	}
	if len(items) == 0 {
		m.setNotice(noticeWarn, "当前暂无可复制的 GitLab 直链")
		return m.clearNoticeLater()
	}
	ctxText := "无明文令牌链接"
	if m.gitlabWithToken {
		ctxText = "⚠ 含访问令牌链接，请注意保密"
	}
	return m.openActionMenuWithContext(
		"复制 GitLab Raw 订阅直链",
		ctxText,
		"选择要复制的 GitLab 产物直链（含 -v4 纯 IPv4 版本）",
		helpSubscription,
		items,
		func(m *Model, choice string) tea.Cmd {
			if u, ok := byPath[choice]; ok {
				return m.copyToClipboard(u, "GitLab 直链 ("+choice+")")
			}
			return nil
		},
	)
}

func (m *Model) openTelegramPushForm() tea.Cmd {
	customMsg := ""
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "推送订阅至 Telegram",
			context: m.subContext(),
			hint:    "留空则发送全套订阅摘要、节点链接与 sing-box/Mihomo 配置文件；填写自定义附言时仅发送该文本消息",
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				msg := strings.TrimSpace(customMsg)
				summary := "Telegram 订阅推送完成（已发送全套订阅摘要与配置文件）"
				if msg != "" {
					summary = "Telegram 自定义消息推送完成"
				}
				return m.runAction("正在推送至 Telegram...", summary, false, func(ctx context.Context) error {
					_, err := m.svc.SubTelegramPush(ctx, msg)
					return err
				})
			},
		},
		newFormGroup(
			huh.NewText().Title("自定义附言（选填）").Placeholder("留空发送完整订阅摘要与配置文件；填写后仅发送这段文本").Value(&customMsg),
		),
	)
	return m.openForm(af)
}

func (m *Model) openSubPortForm() tea.Cmd {
	portStr := "39481"
	if m.rawState != nil {
		listen := strings.TrimSpace(m.rawState.Subscription.Server.Listen)
		if _, p, err := net.SplitHostPort(listen); err == nil && strings.TrimSpace(p) != "" {
			portStr = strings.TrimSpace(p)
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
				return m.runActionWarnings("正在更新订阅端口...", fmt.Sprintf("订阅端口已修改为 %d", port), true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.SubServerSetPort(ctx, port)
					if err != nil || res == nil {
						return nil, err
					}
					return res.Warnings, nil
				})
			},
		},
		newFormGroup(huh.NewInput().Title("监听端口").Value(&portStr).Validate(validateRequiredPort)),
	)
	return m.openForm(af)
}

func (m *Model) managedCertOptionsForSub() []huh.Option[string] {
	var opts []huh.Option[string]
	for _, c := range m.certs {
		if c.Kind != "managed" || strings.TrimSpace(c.Tag) == "" {
			continue
		}
		label := c.Tag
		if strings.TrimSpace(c.Domain) != "" {
			label = fmt.Sprintf("%s（%s）", c.Tag, c.Domain)
		}
		opts = append(opts, huh.NewOption(label, c.Tag))
	}
	return opts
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
	managedOpts := m.managedCertOptionsForSub()
	var certRefGroup *huh.Group
	if len(managedOpts) > 0 {
		found := false
		for _, o := range managedOpts {
			if o.Value == certRef {
				found = true
				break
			}
		}
		if !found {
			certRef = managedOpts[0].Value
		}
		certRefGroup = newFormGroup(
			huh.NewSelect[string]().
				Title("选择要绑定的托管证书").
				Description("仅列出托管证书；订阅服务不支持绑定原生 ACME / Origin CA Provider").
				Options(managedOpts...).
				Value(&certRef),
		).WithHideFunc(func() bool {
			return mode != "cert_ref"
		})
	} else {
		certRefGroup = newFormGroup(
			huh.NewNote().
				Title("暂无可用托管证书").
				Description("订阅服务不支持绑定原生 ACME / Origin CA Provider。请先在「3 证书中心」导入或签发托管证书后再选择 cert_ref。"),
		).WithHideFunc(func() bool {
			return mode != "cert_ref"
		})
	}

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "配置订阅加密与公网地址",
			context: m.subContext(),
			hint:    "支持自签 HTTPS、绑定托管证书或反向代理（订阅服务不支持绑定原生 Provider）",
			helpID:  helpFormSubscription,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if mode == "cert_ref" && len(managedOpts) == 0 {
					m.setNotice(noticeWarn, "暂无可用托管证书，请先在「3 证书中心」导入或签发托管证书")
					return m.clearNoticeLater()
				}
				selectedRef := strings.TrimSpace(certRef)
				if mode != "cert_ref" {
					selectedRef = ""
				}
				return m.runActionWarnings("正在更新订阅加密方式...", "订阅加密模式已更新为 "+displayTLSMode(mode), true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.SubServerSetTLS(ctx, mode, selectedRef, strings.TrimSpace(publicURL))
					if err != nil || res == nil {
						return nil, err
					}
					return res.Warnings, nil
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("安全连接模式").Options(
				huh.NewOption("明文 HTTP (none)", "none"),
				huh.NewOption("内置安全证书 HTTPS (self_signed)", "self_signed"),
				huh.NewOption("绑定已有托管证书 (cert_ref)", "cert_ref"),
				huh.NewOption("反向代理后运行 (behind_proxy)", "behind_proxy"),
			).Value(&mode),
			huh.NewInput().Title("对外公网地址（选填）").Placeholder("https://sub.example.com").Value(&publicURL),
		),
		certRefGroup,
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

// subQRMinVersion 计算 4 个设备模式订阅 URL 中所需的最大 QR 版本号，
// 使切换设备模式时二维码矩阵与外框保持 0 列 0 行跳变。
func (m Model) subQRMinVersion() int {
	base := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	if base == "" {
		return 0
	}
	maxVer := 0
	for _, q := range subDeviceModeQueries {
		v, err := render.QRVersionForContent(base + q)
		if err == nil && v > maxVer {
			maxVer = v
		}
	}
	return maxVer
}

func (m Model) subQRKeyFor(target string, fallbackURI bool) (minVer int, key string) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return 0, ""
	}
	if !fallbackURI {
		minVer = m.subQRMinVersion()
	}
	return minVer, fmt.Sprintf("v%d:%s", minVer, trimmed)
}

func (m Model) subReservedURLRows(leftInnerW int) int {
	base := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	if base == "" {
		return 1
	}
	maxRows := 1
	for _, q := range subDeviceModeQueries {
		rows := len(strings.Split(wrapTextVisual(base+q, leftInnerW), "\n"))
		if rows > maxRows {
			maxRows = rows
		}
	}
	return min(maxRows, 3)
}

func (m *Model) cacheQRFor(target string, minVer int) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return "", nil
	}
	key := fmt.Sprintf("v%d:%s", minVer, trimmed)
	if m.qrCacheKey == key {
		return m.qrCacheVal, m.qrCacheErr
	}
	qr, err := render.RenderQRCodeWithVersion(trimmed, minVer)
	m.qrCacheKey = key
	m.qrCacheVal = qr
	m.qrCacheErr = err
	return qr, err
}

// resolveSubQRTarget 统一解析订阅二维码目标：优先使用带设备模式参数的订阅 URL，
// 当订阅服务未启用/无订阅地址时自动回退至首条节点分享 URI。
func (m Model) resolveSubQRTarget() (target string, fallbackURI bool, err error) {
	if subURL := strings.TrimSpace(m.subEndpointURL()); subURL != "" {
		return subURL, false, nil
	}
	if m.rawState == nil {
		return "", false, nil
	}
	links, lErr := render.RenderShareLinks(m.rawState, m.subRenderOptions())
	if lErr != nil {
		return "", false, lErr
	}
	if len(links) > 0 && strings.TrimSpace(links[0]) != "" {
		return strings.TrimSpace(links[0]), true, nil
	}
	return "", false, nil
}

func (m *Model) refreshSubPreview() {
	m.subErr = ""
	if m.rawState == nil {
		m.subPreview = "（请先完成初始化以预览客户端订阅内容）"
		m.applySubViewportContent()
		return
	}
	opts := m.subRenderOptions()
	qrTarget, qrFallback, qrTargetErr := m.resolveSubQRTarget()
	qrMinVer, _ := m.subQRKeyFor(qrTarget, qrFallback)
	if qrTargetErr == nil && qrTarget != "" {
		_, _ = m.cacheQRFor(qrTarget, qrMinVer)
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
		if qrTargetErr != nil {
			err = qrTargetErr
		} else if qrTarget == "" {
			content = "（暂无可用于生成二维码的订阅地址或分享链接）"
		} else {
			var qr string
			qr, err = m.cacheQRFor(qrTarget, qrMinVer)
			content = qrTarget + "\n\n" + qr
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
	hadContent := m.subViewport.TotalLineCount() > 0
	wasAtBottom := hadContent && m.subViewport.AtBottom()
	wasAtTop := !hadContent || m.subViewport.AtTop()
	prevOffset := m.subViewport.YOffset()
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		m.subViewport.SetContent(m.subPreview)
	} else {
		m.subViewport.SetContent(formatSubPreview(m.subPreview, m.subFmt, !m.subRawMode, m.subViewport.Width()))
	}
	switch {
	case wasAtTop:
		m.subViewport.GotoTop()
	case wasAtBottom:
		m.subViewport.GotoBottom()
	default:
		m.subViewport.SetYOffset(prevOffset)
	}
}

func (m Model) qrModalTarget() (title, target, qr string, err error) {
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		for _, l := range m.gitlabLinks {
			if strings.TrimSpace(l.URL) == "" {
				continue
			}
			q := l.QR
			if strings.TrimSpace(q) == "" && m.qrCacheKey == fmt.Sprintf("v0:%s", strings.TrimSpace(l.URL)) {
				q = m.qrCacheVal
				err = m.qrCacheErr
			}
			return "GitLab 直链二维码 · " + l.Path, l.URL, strings.TrimRight(q, "\n"), err
		}
	}
	var fallbackURI bool
	target, fallbackURI, err = m.resolveSubQRTarget()
	title = "订阅二维码（全屏扫码）"
	if fallbackURI {
		title = "节点分享二维码（全屏扫码）"
	}
	if target == "" || err != nil {
		return title, target, "", err
	}
	if _, key := m.subQRKeyFor(target, fallbackURI); m.qrCacheKey == key {
		return title, target, strings.TrimRight(m.qrCacheVal, "\n"), m.qrCacheErr
	}
	return title, target, "", nil
}

func (m *Model) openQRModal() tea.Cmd {
	if m.gitlabShowQR && len(m.gitlabLinks) > 0 {
		for _, l := range m.gitlabLinks {
			u := strings.TrimSpace(l.URL)
			if u == "" {
				continue
			}
			if strings.TrimSpace(l.QR) == "" {
				if _, err := m.cacheQRFor(u, 0); err != nil {
					m.setNotice(noticeErr, formatTUIError("生成二维码失败", err))
					return m.clearNoticeLater()
				}
			}
			m.subQRModal = true
			return nil
		}
	}
	target, fallbackURI, lErr := m.resolveSubQRTarget()
	if lErr != nil {
		m.setNotice(noticeErr, formatTUIError("生成二维码失败", lErr))
		return m.clearNoticeLater()
	}
	if target == "" {
		m.setNotice(noticeWarn, "当前暂无可用于生成二维码的订阅链接或分享链接")
		return m.clearNoticeLater()
	}
	minVer, _ := m.subQRKeyFor(target, fallbackURI)
	qr, err := m.cacheQRFor(target, minVer)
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
	bannerLines := strings.Split(m.renderNoticeBanner(w), "\n")
	if len(bannerLines) == 0 {
		return rendered
	}
	replaceN := min(len(bannerLines), len(lines))
	copy(lines[len(lines)-replaceN:], bannerLines[len(bannerLines)-replaceN:])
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
	base := strings.TrimSpace(service.ResolveSubscriptionURL(m.rawState))
	if base == "" {
		return ""
	}
	return base + m.subModeQuery()
}

func (m Model) subTopCardLines(leftW int) []string {
	leftInnerW := viewportContentWidth(leftW)
	subURL := orDash(m.subEndpointURL())
	var leftLines []string
	pushEnabled := false
	reservedURLRows := m.subReservedURLRows(leftInnerW)
	urlBlock := m.theme.accent.Render(padLinesHeight(wrapTextVisual(subURL, leftInnerW), reservedURLRows))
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
		leftLines = append(leftLines, urlBlock)
		if reservedURLRows < 3 {
			leftLines = append(leftLines, "")
		}
		leftLines = append(leftLines,
			m.theme.kv("服务状态", fmt.Sprintf("%s · 模式 %s", svcBadge, m.theme.accent.Render(m.subModeLabel()))),
			m.theme.kv("分流档位", m.theme.accent.Render(tierText)),
			m.theme.kv("监听地址", displaySubListenAddr(sub.Listen)),
			m.theme.kv("安全模式", fmt.Sprintf("%s · GL %s · TG %s",
				displayTLSMode(sub.TLSMode),
				boolText(m.theme, sub.GitLabEnabled, "开", "关"),
				boolText(m.theme, sub.TelegramEnabled, "开", "关"),
			)),
		)
		if m.rawState != nil {
			leftLines = append(leftLines,
				m.theme.kv("全局 IP", fmt.Sprintf("v6 %s · 输出 %s",
					displayClientIPv6Mode(m.rawState.Server.ClientIPv6),
					displayOutputIPMode(m.rawState.Server.OutputIPMode),
				)),
			)
		}
	} else {
		leftLines = append(leftLines,
			m.theme.muted.Render("未加载订阅状态"),
			m.theme.kv("设备模式", m.theme.accent.Render(m.subModeLabel())),
		)
	}

	btns := []string{
		m.zones.mark("sub:copy", m.theme.btnPrimaryWidth(m.subCopyButtonLabel(), 14)),
		m.zones.mark("sub:mode", m.theme.btnSecondaryWidth("模式:"+m.subModeLabel()+" v", 15)),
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

	leftLines := m.subTopCardLines(leftW)
	qrTarget, qrFallback, qrErr := m.resolveSubQRTarget()
	qrHeading := "手机扫码导入"
	if qrFallback {
		qrHeading = "节点分享二维码"
	}

	// 宽屏下若右侧已是终端 QR 子页，左栏改为展示扫码指引，杜绝双栏重复渲染相同二维码。
	if isSplit && qrErr == nil && qrTarget != "" {
		if m.subFmt == subFmtQR && !m.gitlabShowQR {
			guideLines := []string{
				m.theme.renderDivider(max(leftInnerW, 18)),
				m.theme.tableHead.Render("手机扫码导入指引"),
				wrapTextVisual("• 支持客户端：sing-box、Clash Verge / Mihomo、Shadowrocket、v2rayN 等", leftInnerW),
				wrapTextVisual("• 右侧已展示完整"+qrHeading+"，可直接用相机或客户端扫码导入", leftInnerW),
				wrapTextVisual("• 按 z 或 Enter 可打开全屏居中二维码，扫码更清晰", leftInnerW),
				wrapTextVisual("• 按 v 可切换设备模式（默认 / 自适应 / 纯 IPv4 / 双栈）", leftInnerW),
				wrapTextVisual("• 按 c 可一键复制原始完整订阅链接或当前内容", leftInnerW),
			}
			leftLines = append(leftLines, "", strings.Join(guideLines, "\n"))
		} else {
			headerUsed := lipgloss.Height(strings.Join(leftLines, "\n")) + 2 + cardChromeLines // 空行 + 分割线 + 卡片边框标题
			qrAreaH := max(availH-headerUsed, 0)
			_, qrKey := m.subQRKeyFor(qrTarget, qrFallback)
			if m.qrCacheKey == qrKey && m.qrCacheErr == nil && strings.TrimSpace(m.qrCacheVal) != "" {
				qrTrim := strings.TrimRight(m.qrCacheVal, "\n")
				qrBlock := lipgloss.JoinVertical(lipgloss.Center, m.theme.tableHead.Render(qrHeading), qrTrim)
				if qrAreaH >= lipgloss.Height(qrBlock) && leftInnerW >= lipgloss.Width(qrBlock) {
					leftLines = append(leftLines, "", m.theme.renderDivider(max(leftInnerW, 18)), centerBlock(qrBlock, leftInnerW, qrAreaH))
				} else {
					leftLines = append(leftLines, "", m.theme.muted.Render(wrapTextVisual("提示：当前空间较紧，按 z 放大「"+qrHeading+"」或切换右侧「终端 QR 二维码」查看。", leftInnerW)))
				}
			}
		}
	}

	tabLabels := subFormatLabels
	if rightInnerW < 71 {
		tabLabels = subFormatCompactLabels
	}
	fmtTabs := make([]string, 0, subFmtCount)
	for i := range subFmtCount {
		var pill string
		if i == m.subFmt {
			pill = m.theme.subActive.Render(tabLabels[i])
		} else {
			pill = m.theme.subIdle.Render(tabLabels[i])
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
