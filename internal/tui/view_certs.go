package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func (m Model) updateCerts(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "j", "down":
		m.certCursor = moveCursor(m.certCursor, 1, len(m.certs))
		return m, nil
	case "k", "up":
		m.certCursor = moveCursor(m.certCursor, -1, len(m.certs))
		return m, nil
	case "enter", "a":
		return m, m.openCertActionMenu()
	case "backspace", "delete":
		if len(m.certs) == 0 {
			return m, nil
		}
		return m, m.confirmCertRemove(m.certs[safeIndex(m.certCursor, len(m.certs))])
	default:
		return m, nil
	}
}

func validateCertTagInput(s string) error {
	trimmed := strings.TrimSpace(s)
	if err := state.ValidateCertTag(trimmed); err != nil {
		switch {
		case trimmed == "":
			return fmt.Errorf("证书标签不能为空")
		case strings.EqualFold(trimmed, "self_signed"):
			return fmt.Errorf("标签 self_signed 为系统保留名，请更换其他标签")
		case trimmed == "." || trimmed == ".." || strings.ContainsAny(trimmed, `/\`):
			return fmt.Errorf("证书标签不能包含路径分隔符或 . / ..")
		case strings.ContainsAny(trimmed, " \t\r\n"):
			return fmt.Errorf("证书标签不能包含空白字符")
		default:
			return fmt.Errorf("证书标签格式无效（仅支持字母、数字、点、下划线、连字符）: %v", err)
		}
	}
	return nil
}

func certExpiryLabel(c cert.CertStatus) string {
	if c.NotAfter.IsZero() && (c.Kind == "provider" || c.DaysRemaining == 0) {
		return "托管自动签发/续期"
	}
	return fmt.Sprintf("剩余 %d 天", c.DaysRemaining)
}

func certModeLabel(c cert.CertStatus) string {
	switch c.Kind {
	case "self_signed":
		return "内置托管"
	case "provider":
		return "原生自动托管"
	case "managed":
		if strings.EqualFold(strings.TrimSpace(c.Mode), "reference") {
			return "外部引用 (reference)"
		}
		return "托管复制 (copy)"
	default:
		return orDash(c.Mode)
	}
}

func certNotAfterLabel(c cert.CertStatus) string {
	if c.NotAfter.IsZero() {
		if c.Kind == "provider" {
			return "托管自动签发/续期"
		}
		return "-"
	}
	return c.NotAfter.Local().Format("2006-01-02 15:04:05 MST")
}

func buildCertProvider(tag, pType, domains, keyType, challenge, email, dataDir, dnsProvider, dnsAPIToken, originCAKey string) state.CertProvider {
	p := state.CertProvider{
		Tag:           strings.TrimSpace(tag),
		Type:          pType,
		Domains:       splitCSV(domains),
		KeyType:       keyType,
		DataDirectory: strings.TrimSpace(dataDir),
	}
	if pType == "acme" {
		p.Challenge = challenge
		p.Email = strings.TrimSpace(email)
		if challenge == "dns01" {
			p.DNSProvider = strings.TrimSpace(dnsProvider)
			p.DNSAPIToken = strings.TrimSpace(dnsAPIToken)
		}
	} else if pType == "cloudflare_origin_ca" {
		p.OriginCAKey = strings.TrimSpace(originCAKey)
	}
	return p
}

func summarizeCertSyncReport(report *service.CertSyncReport, syncErr error) (summary string, kind noticeKind, persistent bool, err error) {
	if report == nil {
		if syncErr != nil {
			return "托管证书同步", noticeErr, false, syncErr
		}
		return "托管证书同步完成", noticeOK, false, nil
	}

	var updated, skipped int
	var failMsgs []string
	for _, r := range report.Results {
		if r == nil {
			continue
		}
		errMsg := strings.TrimSpace(r.ErrorMessage)
		if errMsg == "" && r.Err != nil {
			errMsg = r.Err.Error()
		}
		if r.Err != nil || errMsg != "" {
			if errMsg == "" {
				errMsg = "未知错误"
			}
			failMsgs = append(failMsgs, fmt.Sprintf("%s: %s", orDash(r.Tag), errMsg))
			continue
		}
		if r.Changed {
			updated++
		} else {
			skipped++
		}
	}

	var alertErrs []string
	for _, ae := range report.AlertErrors {
		if trimmed := strings.TrimSpace(ae); trimmed != "" {
			alertErrs = append(alertErrs, trimmed)
		}
	}

	header := fmt.Sprintf("托管证书同步：更新 %d 张 · 跳过/未变更 %d 张", updated, skipped)
	if len(failMsgs) > 0 {
		header += fmt.Sprintf(" · 失败 %d 张", len(failMsgs))
	}
	if report.Reloaded {
		header += " · 已重载生效"
	}

	lines := []string{header}
	if syncErr != nil {
		lines = append(lines, formatTUIError("重载/落盘异常", syncErr))
	}
	if len(failMsgs) > 0 {
		lines = append(lines, "失败明细："+strings.Join(failMsgs, "；"))
	}
	if len(alertErrs) > 0 {
		lines = append(lines, "告警发送失败："+strings.Join(alertErrs, "；"))
	}

	if syncErr != nil || len(failMsgs) > 0 {
		return strings.Join(lines, "\n"), noticeErr, true, nil
	}
	if len(alertErrs) > 0 {
		return strings.Join(lines, "\n"), noticeWarn, true, nil
	}
	return header, noticeOK, false, nil
}

func (m Model) certContext(c cert.CertStatus) string {
	domain := strings.TrimSpace(c.Domain)
	if domain == "" && len(c.Domains) > 0 {
		domain = c.Domains[0]
	}
	if domain == "" && len(c.DNSNames) > 0 {
		domain = c.DNSNames[0]
	}
	if domain == "" {
		domain = "-"
	}
	return fmt.Sprintf("当前证书: %s · 域名 %s · %s · 已绑定 %d 项",
		orDash(c.Tag),
		domain,
		certExpiryLabel(c),
		len(c.BoundTargets),
	)
}

func (m Model) certOverviewContext() string {
	managed := 0
	for _, c := range m.certs {
		if c.Kind == "managed" {
			managed++
		}
	}
	return fmt.Sprintf("当前证书: %d 张 · 托管 %d 张 · 签发服务商 %d 个",
		len(m.certs),
		managed,
		len(m.providers),
	)
}

func (m Model) findCertByTag(tag string) (cert.CertStatus, bool) {
	for _, c := range m.certs {
		if c.Tag == tag {
			return c, true
		}
	}
	return cert.CertStatus{}, false
}

func (m *Model) openCertAddMenu() tea.Cmd {
	return m.openActionMenuWithContext(
		"导入 / 签发证书",
		m.certOverviewContext(),
		"选择新增证书的方式（ECDSA P-256 / RSA）",
		helpCerts,
		[]actionItem{
			{Label: "添加自动签发服务商 (ACME / Origin CA)", Desc: "申请并自动续期真实域名证书", Value: "provider_add"},
			{Label: "导入本地证书文件", Desc: "支持托管复制或原地引用", Value: "import_local"},
			{Label: "导入远端托管证书", Desc: "支持 HTTP / WebDAV / S3", Value: "import_remote"},
			{Label: "重新生成内置安全证书", Desc: "免域名即可使用（ECDSA P-256）", Value: "self_sign"},
		},
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "provider_add":
				return m.openCertProviderAddForm()
			case "import_local":
				return m.openCertImportLocalForm()
			case "import_remote":
				return m.openCertImportRemoteForm()
			case "self_sign":
				return m.openSelfSignForm()
			default:
				return nil
			}
		},
	)
}

func (m *Model) selectedCertTags() (selectedTag, managedTag string) {
	selectedTag = "self_signed"
	if len(m.certs) > 0 {
		sel := m.certs[safeIndex(m.certCursor, len(m.certs))]
		selectedTag = sel.Tag
		if sel.Kind == "managed" {
			managedTag = sel.Tag
		}
	}
	return selectedTag, managedTag
}

func (m *Model) openCertActionMenu() tea.Cmd {
	selectedTag, managedTag := m.selectedCertTags()
	hasSelected := len(m.certs) > 0
	var selCert cert.CertStatus
	if hasSelected {
		selCert = m.certs[safeIndex(m.certCursor, len(m.certs))]
	}

	hasProviders := len(m.providers) > 0 || (m.rawState != nil && len(m.rawState.Certificates.Providers) > 0)
	hasManaged := false
	for _, c := range m.certs {
		if c.Kind == "managed" {
			hasManaged = true
			break
		}
	}

	items := []actionItem{
		{Group: "常用操作", Label: "绑定证书至协议或订阅服务", Desc: "将所选证书应用到指定服务", Value: "bind"},
		{Group: "常用操作", Label: "校验并重载证书生效", Desc: "执行安全预检并热重载", Value: "reload"},
		{Group: "常用操作", Label: "重新生成内置安全证书", Desc: "免域名即可使用（ECDSA P-256）", Value: "self_sign"},
		{Group: "导入与签发", Label: "导入本地证书文件", Desc: "支持托管复制或原地引用", Value: "import_local"},
		{Group: "导入与签发", Label: "导入远端托管证书", Desc: "支持 HTTP / WebDAV / S3", Value: "import_remote"},
		{Group: "导入与签发", Label: "添加自动签发服务商 (Provider)", Desc: "ACME 自动签发或 Cloudflare Origin CA", Value: "provider_add"},
	}
	if hasManaged {
		items = append(items, actionItem{Group: "导入与签发", Label: "同步托管证书", Desc: "拉取更新并自动重载服务", Value: "sync"})
	}
	items = append(items, actionItem{Group: "导入与签发", Label: "设置定时同步与预警周期", Desc: "自动同步证书并配置到期提醒", Value: "schedule"})
	if hasSelected && selCert.Kind == "managed" {
		items = append(items, actionItem{
			Group: "导入与签发",
			Label: "设置绑定域名 (SNI)",
			Desc:  "为托管证书 " + selCert.Tag + " 显式绑定本机服务域名",
			Value: "set_domain",
		})
	}
	if hasProviders {
		items = append(items, actionItem{Group: "高危操作", Label: "删除自动签发服务商", Desc: "移除已配置的 Provider", Value: "provider_del", Danger: true})
	}
	if hasSelected && selCert.Kind != "self_signed" {
		items = append(items, actionItem{
			Group:  "高危操作",
			Label:  "删除当前选中证书",
			Desc:   "移除 " + selCert.Tag + "（需二次确认）",
			Value:  "remove",
			Danger: true,
		})
	}

	menuCtx := m.certOverviewContext()
	if hasSelected {
		menuCtx = m.certContext(selCert)
	}
	return m.openActionMenuWithContext(
		"证书中心操作",
		menuCtx,
		"选择要执行的证书管理操作",
		helpCerts,
		items,
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "self_sign":
				return m.openSelfSignForm()
			case "bind":
				return m.openCertBindForm(selectedTag)
			case "set_domain":
				return m.openCertSetDomainForm(selCert.Tag, selCert.Domain)
			case "import_local":
				return m.openCertImportLocalForm()
			case "import_remote":
				return m.openCertImportRemoteForm()
			case "sync":
				return m.openCertSyncForm(managedTag)
			case "reload":
				return m.runAction("正在校验并重载证书...", "证书预检与服务重载完成", true, func(ctx context.Context) error {
					_, err := m.svc.CertReload(ctx)
					return err
				})
			case "provider_add":
				return m.openCertProviderAddForm()
			case "provider_del":
				return m.openCertProviderDelForm()
			case "schedule":
				return m.openCertScheduleForm()
			case "remove":
				return m.confirmCertRemove(selCert)
			default:
				return nil
			}
		},
	)
}

func (m *Model) confirmCertRemove(c cert.CertStatus) tea.Cmd {
	if c.Kind == "self_signed" {
		m.setNotice(noticeWarn, "内置安全证书不可删除，请在操作菜单中选择「重新生成内置安全证书」")
		return m.clearNoticeLater()
	}

	var notes []string
	if c.Kind == "managed" {
		if strings.EqualFold(strings.TrimSpace(c.Mode), "reference") {
			notes = append(notes, "外部引用 (reference) 模式：保留外部原文件")
		} else {
			notes = append(notes, "托管复制 (copy) 模式：将删除托管目录内证书文件")
		}
	}
	notes = append(notes, "自动清理已禁用协议的残留引用")
	notes = append(notes, "若影响 sub-server 证书或 TLS 模式，将自动重启订阅服务")
	impact := strings.Join(notes, "；")

	if len(c.EnabledTargets) > 0 {
		return m.openConfirmDialogWithContext(
			"强制解除绑定并删除证书 "+c.Tag+"？",
			m.certContext(c),
			"该证书当前正被以下已启用服务使用："+formatBindTargets(c.EnabledTargets, "、")+"。确认后将强制解绑并删除。影响："+impact+"。",
			"强制解除并删除",
			"取消",
			helpFormCert,
			false,
			func(m *Model) tea.Cmd {
				return m.runApplyAction("正在强制删除证书...", "已移除证书 "+c.Tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CertRemove(ctx, c.Tag, true)
				})
			},
		)
	}
	desc := "该证书未被任何已启用服务绑定，删除后不会中断当前在线连接。影响：" + impact + "。"
	if len(c.BoundTargets) > 0 {
		desc = "该证书仅被已禁用协议引用（" + formatBindTargets(c.BoundTargets, "、") + "），无需强制解绑。影响：" + impact + "。"
	}
	return m.openConfirmDialogWithContext(
		"确认删除证书 "+c.Tag+"？",
		m.certContext(c),
		desc,
		"确认删除",
		"取消",
		helpFormCert,
		false,
		func(m *Model) tea.Cmd {
			return m.runApplyAction("正在删除证书...", "已移除证书 "+c.Tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
				return m.svc.CertRemove(ctx, c.Tag, false)
			})
		},
	)
}

func (m *Model) openSelfSignForm() tea.Cmd {
	sni := cert.DefaultSelfSignedSNI
	if m.rawState != nil && strings.TrimSpace(m.rawState.Certificates.SelfSigned.SNI) != "" {
		sni = m.rawState.Certificates.SelfSigned.SNI
	}
	daysStr := strconv.Itoa(cert.DefaultSelfSignedValidDays)
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "重新生成内置安全证书（ECDSA P-256）",
			context: m.certOverviewContext(),
			hint:    "免域名即开即用，会自动同步指纹并热重载生效",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				days, _ := strconv.Atoi(strings.TrimSpace(daysStr))
				return m.runActionWarnings("正在生成内置安全证书...", "已重新生成内置安全证书并生效", true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.CertSelfSign(ctx, service.CertSelfSignOptions{
						SNI:       strings.TrimSpace(sni),
						ValidDays: days,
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
			huh.NewInput().Title("证书伪装域名 (SNI)").Value(&sni).Validate(validateNonEmpty("伪装域名")),
			huh.NewInput().Title("有效天数").Value(&daysStr).Validate(validateOptionalInt("有效天数", 1)),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertProviderAddForm() tea.Cmd {
	tag := "acme-main"
	pType := "acme"
	domains := ""
	keyType := "ecdsa-p256"
	challenge := "http01"
	email := ""
	dataDir := ""
	dnsProvider := ""
	dnsAPIToken := ""
	originCAKey := ""

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "添加自动签发服务商 (Provider)",
			context: m.certOverviewContext(),
			hint:    "根据所选类型与验证方式动态显示所需字段；公钥算法仅支持 ECDSA / RSA",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				p := buildCertProvider(tag, pType, domains, keyType, challenge, email, dataDir, dnsProvider, dnsAPIToken, originCAKey)
				return m.runApplyAction("正在添加签发服务商...", "已保存 Provider "+p.Tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CertProviderAdd(ctx, p)
				})
			},
		},
		newFormGroup(
			huh.NewInput().Title("名称标签").Value(&tag).Validate(validateCertTagInput),
			huh.NewSelect[string]().Title("签发类型").Options(
				huh.NewOption("ACME 自动签发（Let's Encrypt 等）", "acme"),
				huh.NewOption("Cloudflare Origin CA", "cloudflare_origin_ca"),
			).Value(&pType),
			huh.NewInput().Title("域名列表（逗号分隔）").Placeholder("example.com,*.example.com").Value(&domains).Validate(validateNonEmpty("域名")),
			huh.NewSelect[string]().Title("公钥算法").Options(
				huh.NewOption("ecdsa-p256（推荐）", "ecdsa-p256"),
				huh.NewOption("ecdsa-p384", "ecdsa-p384"),
				huh.NewOption("rsa-2048", "rsa-2048"),
				huh.NewOption("rsa-4096", "rsa-4096"),
			).Value(&keyType),
			huh.NewInput().Title("证书数据目录（选填，ACME 与 Origin CA 均支持）").Value(&dataDir),
		).Title("第 1 步 · 基础信息"),
		newFormGroup(
			huh.NewSelect[string]().Title("域名验证方式").Options(
				huh.NewOption("HTTP-01（需开放 80 端口；绑定启用协议时托管防火墙自动放行 TCP 80）", "http01"),
				huh.NewOption("DNS-01（支持泛域名）", "dns01"),
			).Value(&challenge),
			huh.NewInput().Title("ACME 联系邮箱（选填）").Value(&email),
		).Title("ACME 专属设置").WithHideFunc(func() bool {
			return pType != "acme"
		}),
		newFormGroup(
			huh.NewInput().Title("DNS-01 服务商（如 cloudflare）").Value(&dnsProvider),
			huh.NewInput().Title("DNS-01 API Token").EchoMode(huh.EchoModePassword).Value(&dnsAPIToken),
		).Title("DNS-01 验证凭据").WithHideFunc(func() bool {
			return pType != "acme" || challenge != "dns01"
		}),
		newFormGroup(
			huh.NewInput().Title("Cloudflare Origin CA Key").EchoMode(huh.EchoModePassword).Value(&originCAKey),
		).Title("Origin CA 专属凭据").WithHideFunc(func() bool {
			return pType != "cloudflare_origin_ca"
		}),
	)
	return m.openForm(af)
}

func (m *Model) openCertProviderDelForm() tea.Cmd {
	if len(m.providers) == 0 {
		m.setNotice(noticeWarn, "当前暂无已配置的自动签发服务商")
		return m.clearNoticeLater()
	}
	tag := m.providers[0].Tag
	force := false
	opts := make([]huh.Option[string], 0, len(m.providers))
	for _, p := range m.providers {
		opts = append(opts, huh.NewOption(fmt.Sprintf("%s (%s)", p.Tag, p.Type), p.Tag))
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "删除自动签发服务商",
			context: m.certOverviewContext(),
			hint:    "若仍被启用协议引用且未选择强制移除，系统会安全拦截",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runApplyAction("正在删除签发服务商...", "已删除 Provider "+tag, true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CertProviderDel(ctx, tag, force)
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("选择要删除的服务商").Options(opts...).Value(&tag),
			newConfirmField("若仍被引用，是否强制移除？", "强制移除", "安全取消", &force),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertImportLocalForm() tea.Cmd {
	tag := ""
	certPath := ""
	keyPath := ""
	mode := "copy"
	domain := ""
	force := false

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "导入本地证书文件",
			context: m.certOverviewContext(),
			hint:    "支持托管复制或原地引用；未来生效时间（NotBefore 超过 5 分钟偏移）的证书会被拒绝",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runActionWarnings("正在导入本地证书...", "已导入证书 "+tag, true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.CertImportLocal(ctx, cert.ImportLocalOptions{
						Tag:      strings.TrimSpace(tag),
						CertPath: strings.TrimSpace(certPath),
						KeyPath:  strings.TrimSpace(keyPath),
						Mode:     mode,
						Domain:   strings.TrimSpace(domain),
						Force:    force,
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
			huh.NewInput().Title("证书名称标签").Value(&tag).Validate(validateCertTagInput),
			huh.NewInput().Title("证书文件 (PEM) 路径").Value(&certPath).Validate(validateNonEmpty("证书路径")),
			huh.NewInput().Title("私钥文件 (KEY) 路径").Value(&keyPath).Validate(validateNonEmpty("私钥路径")),
			huh.NewSelect[string]().Title("导入模式").Options(
				huh.NewOption("托管复制（推荐）", "copy"),
				huh.NewOption("原地引用（外部自动续期）", "reference"),
			).Value(&mode),
			huh.NewInput().Title("绑定域名 (SNI，通配符证书必填本机域名，可选)").Placeholder("node.example.com").Value(&domain),
			newConfirmField("允许覆盖或绕过降级保护（新证书过期时间早于现有证书时）", "允许覆盖", "安全保护", &force),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertImportRemoteForm() tea.Cmd {
	tag := ""
	sourceType := "http"
	endpoint := ""
	bucket := ""
	region := "auto"
	certKey := ""
	keyKey := ""
	accessKey := ""
	secretKey := ""
	pathStyle := false
	allowInsecure := false
	domain := ""
	force := false

	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "导入远端托管证书",
			context: m.certOverviewContext(),
			hint:    "默认要求 HTTPS 传输；未来生效时间（NotBefore 超过 5 分钟偏移）的证书会被拒绝",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runActionWarnings("正在拉取远端证书...", "已导入远端证书 "+tag, true, func(ctx context.Context) ([]string, error) {
					res, err := m.svc.CertImportRemote(ctx, cert.ImportRemoteOptions{
						Tag:        strings.TrimSpace(tag),
						SourceType: sourceType,
						Remote: state.ManagedCertRemote{
							Endpoint:      strings.TrimSpace(endpoint),
							Bucket:        strings.TrimSpace(bucket),
							Region:        strings.TrimSpace(region),
							CertKey:       strings.TrimSpace(certKey),
							KeyKey:        strings.TrimSpace(keyKey),
							AccessKey:     strings.TrimSpace(accessKey),
							SecretKey:     strings.TrimSpace(secretKey),
							PathStyle:     pathStyle,
							AllowInsecure: allowInsecure,
						},
						Domain: strings.TrimSpace(domain),
						Force:  force,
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
			huh.NewInput().Title("证书名称标签").Value(&tag).Validate(validateCertTagInput),
			huh.NewSelect[string]().Title("远端源类型").Options(
				huh.NewOption("HTTP(S)", "http"),
				huh.NewOption("WebDAV", "webdav"),
				huh.NewOption("S3 兼容（R2 / MinIO / OSS）", "s3"),
			).Value(&sourceType),
			huh.NewInput().Title("服务地址 (Endpoint URL)").Placeholder("https://...").Value(&endpoint).Validate(validateNonEmpty("服务地址")),
			newConfirmField("允许内网明文 HTTP 传输？（仅限 Tailscale/WireGuard 内网）", "允许", "禁止（强制 HTTPS）", &allowInsecure),
		).Title("第 1 步 · 远端来源"),
		newFormGroup(
			huh.NewInput().Title("存储桶 (Bucket)").Value(&bucket),
			huh.NewInput().Title("区域 (Region)").Value(&region),
			newConfirmField("S3 强制路径风格 (Path-Style)（含点号 HTTPS 桶名已自动切换）", "开启", "自动", &pathStyle),
		).Title("S3 存储配置").WithHideFunc(func() bool {
			return sourceType != "s3"
		}),
		newFormGroup(
			huh.NewInput().Title("证书文件路径 / 对象键").Value(&certKey).Validate(validateNonEmpty("证书路径")),
			huh.NewInput().Title("私钥文件路径 / 对象键").Value(&keyKey).Validate(validateNonEmpty("私钥路径")),
			huh.NewInput().Title("用户名 / AccessKey（选填）").Value(&accessKey),
			huh.NewInput().Title("密码 / Token / SecretKey（选填）").EchoMode(huh.EchoModePassword).Value(&secretKey),
			huh.NewInput().Title("绑定域名 (SNI，通配符证书必填本机域名，可选)").Placeholder("node.example.com").Value(&domain),
			newConfirmField("允许覆盖或绕过降级保护（新证书过期时间早于现有证书时）", "允许覆盖", "安全保护", &force),
		).Title("第 2 步 · 路径与凭据"),
	)
	return m.openForm(af)
}

func (m *Model) openCertSyncForm(defaultTag string) tea.Cmd {
	tag := defaultTag
	force := false
	syncCtx := m.certOverviewContext()
	if c, ok := m.findCertByTag(defaultTag); ok {
		syncCtx = m.certContext(c)
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "同步托管证书",
			context: syncCtx,
			hint:    "留空同步全部托管证书；未来生效时间（NotBefore 超过 5 分钟偏移）会被拒绝",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				tick := m.beginWrite("正在同步托管证书…", []string{"拉取远端最新证书与私钥", "校验算法与有效期", "平滑重载受影响服务"})
				work := func() tea.Msg {
					report, err := m.svc.CertSync(context.Background(), strings.TrimSpace(tag), cert.SyncOptions{Force: force})
					summary, kind, persistent, outErr := summarizeCertSyncReport(report, err)
					return actionDoneMsg{
						summary:    summary,
						kind:       kind,
						refresh:    true,
						persistent: persistent,
						err:        outErr,
					}
				}
				if tick != nil {
					return tea.Batch(tick, work)
				}
				return work
			},
		},
		newFormGroup(
			huh.NewInput().Title("指定证书标签（留空同步全部）").Value(&tag),
			newConfirmField("允许覆盖或绕过降级保护（新证书过期时间早于现有证书时）", "允许覆盖", "按需更新", &force),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertScheduleForm() tea.Cmd {
	enabled := true
	interval := "12h"
	warnDays := strconv.Itoa(cert.DefaultWarnBeforeDays)
	if m.rawState != nil {
		sc := m.rawState.Certificates.SyncSchedule
		enabled = sc.Enabled
		if sc.Interval != "" {
			interval = sc.Interval
		}
		if sc.WarnBeforeDays > 0 {
			warnDays = strconv.Itoa(sc.WarnBeforeDays)
		}
	}
	schedCtx := "当前定时同步: 未加载"
	if m.rawState != nil {
		sc := m.rawState.Certificates.SyncSchedule
		st := "已禁用"
		if sc.Enabled {
			st = "已启用"
		}
		schedCtx = fmt.Sprintf("当前定时同步: %s · 周期 %s · 预警 %d 天", st, orDash(sc.Interval), sc.WarnBeforeDays)
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "证书定时同步与预警设置",
			context: schedCtx,
			hint:    "自动写入系统定时器，到期前将在仪表盘醒目提醒",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if !enabled {
					return m.runAction("正在关闭定时同步...", "已禁用证书定时同步", true, func(ctx context.Context) error {
						_, err := m.svc.CertScheduleDisable(ctx)
						return err
					})
				}
				wd, _ := strconv.Atoi(strings.TrimSpace(warnDays))
				return m.runAction("正在设置定时同步...", "已更新证书定时同步周期 "+interval, true, func(ctx context.Context) error {
					_, err := m.svc.CertScheduleSet(ctx, interval, wd)
					return err
				})
			},
		},
		newFormGroup(
			newConfirmField("启用证书定时自动同步", "开启", "禁用", &enabled),
		),
		newFormGroup(
			huh.NewInput().Title("同步周期（如 6h / 12h / 1d）").Value(&interval).Validate(validateInterval),
			huh.NewInput().Title("到期预警阈值（天）").Value(&warnDays).Validate(validateOptionalInt("预警天数", 1)),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func (m *Model) openCertSetDomainForm(tag, currentDomain string) tea.Cmd {
	domain := strings.TrimSpace(currentDomain)
	domainCtx := fmt.Sprintf("当前证书: %s · 域名 %s", orDash(tag), orDash(strings.TrimSpace(currentDomain)))
	if c, ok := m.findCertByTag(tag); ok {
		domainCtx = m.certContext(c)
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "设置托管证书绑定域名 (SNI)",
			context: domainCtx,
			hint:    "校验通过后自动刷新客户端订阅（通配符证书如 *.example.com 请填本机子域名）",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				trimmed := strings.TrimSpace(domain)
				return m.runApplyAction("正在校验并绑定域名...", fmt.Sprintf("已为证书 %s 绑定域名 %s", tag, trimmed), true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CertSetDomain(ctx, tag, trimmed)
				})
			},
		},
		newFormGroup(
			huh.NewInput().Title("绑定域名 (SNI)").Placeholder("node.example.com").Value(&domain).Validate(validateNonEmpty("绑定域名")),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertBindForm(defaultTag string) tea.Cmd {
	target := "hysteria2"
	var certOpts []huh.Option[string]
	seen := make(map[string]bool, len(m.certs)+1)
	for _, c := range m.certs {
		if strings.TrimSpace(c.Tag) == "" || seen[c.Tag] {
			continue
		}
		seen[c.Tag] = true
		certOpts = append(certOpts, huh.NewOption(fmt.Sprintf("%s（%s）", c.Tag, certKindLabel(c)), c.Tag))
	}
	if !seen["self_signed"] {
		certOpts = append([]huh.Option[string]{huh.NewOption("self_signed（内置安全证书）", "self_signed")}, certOpts...)
		seen["self_signed"] = true
	}
	tag := strings.TrimSpace(defaultTag)
	if !seen[tag] && len(certOpts) > 0 {
		tag = certOpts[0].Value
	}

	bindCtx := m.certOverviewContext()
	if c, ok := m.findCertByTag(defaultTag); ok {
		bindCtx = m.certContext(c)
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "绑定证书至协议或订阅服务",
			context: bindCtx,
			hint:    "sub-server 不可绑定原生 ACME / Origin CA Provider；TLS 模式变化时会自动重启订阅服务；不可读或 Ed25519 证书在 Hysteria-2 下会被 fail-closed 拦截",
			helpID:  helpFormCert,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				return m.runApplyAction("正在绑定证书...", fmt.Sprintf("已将 %s 绑定到 %s", target, tag), true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CertBind(ctx, target, strings.TrimSpace(tag))
				})
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("目标协议或服务").Options(
				huh.NewOption("Hysteria-2", "hysteria2"),
				huh.NewOption("AnyTLS", "anytls"),
				huh.NewOption("TUIC-v5", "tuic_v5"),
				huh.NewOption("VMess-WS", "vmess_ws"),
				huh.NewOption("NaiveProxy", "naive"),
				huh.NewOption("VLESS-HTTPUpgrade + ECH", "vless_httpupgrade_ech"),
				huh.NewOption("内置订阅服务 (sub-server)", "sub-server"),
			).Value(&target),
			huh.NewSelect[string]().Title("选择证书（展示现有证书及类型）").Options(certOpts...).Value(&tag),
		),
	)
	return m.openForm(af)
}

func (m Model) renderCerts(w int) string {
	ctx := m.layoutContext()
	leftW, rightW := w, w
	if w >= wideBreakpoint {
		leftW, rightW = splitWidths(w, certLeftRatio, 0, 0)
	}
	leftInnerW := viewportContentWidth(leftW)
	rightInnerW := viewportContentWidth(rightW)

	// 定时同步与预警概况（整合至右栏，避免顶部出现超宽 1 行细条）。
	schedLines := []string{m.theme.tableHead.Render("定时同步与到期预警")}
	if m.rawState != nil {
		sc := m.rawState.Certificates.SyncSchedule
		schedLines = append(schedLines,
			m.theme.kv("自动同步", boolBadge(m.theme, sc.Enabled, "已启用", "已禁用")),
			m.theme.kv("同步周期", orDash(sc.Interval)),
			m.theme.kv("预警阈值", fmt.Sprintf("到期前 %d 天", sc.WarnBeforeDays)),
			m.theme.kv("签发服务商", fmt.Sprintf("%d 个", len(m.providers))),
		)
	} else {
		schedLines = append(schedLines, m.theme.muted.Render("未加载调度配置，按 r 刷新"))
	}

	certBtns := renderToolbarWrap(leftInnerW,
		m.zones.mark("cert:add", m.theme.btnPrimary("导入 / 签发证书")),
		m.zones.mark("cert:bind", m.theme.btnSecondary("绑定服务")),
		m.zones.mark("cert:sync", m.theme.btnSecondary("立即同步")),
		m.zones.mark("cert:menu", m.theme.btnSecondary("更多操作 a")),
	)

	// 左栏：证书列表 + 自动签发服务商摘要 + 底部操作栏。
	var listLines []string
	if len(m.certs) == 0 {
		listLines = append(listLines, m.theme.muted.Render("暂无证书记录 — 点击「导入 / 签发证书」或按 a 添加。"))
	} else {
		tagColW := 14
		kindColW := 12
		algColW := 10
		for _, c := range m.certs {
			if lw := lipgloss.Width(c.Tag); lw > tagColW {
				tagColW = lw
			}
			if kw := lipgloss.Width(certKindLabel(c)); kw > kindColW {
				kindColW = kw
			}
			if aw := lipgloss.Width(orDash(c.KeyAlgorithm)); aw > algColW {
				algColW = aw
			}
		}
		const fixedCols = 2 + 7 + 1 + 1 + 1 + 1 + 7 + 1 // 前缀 + 徽章 + 列间距 + 到期天数
		availFlex := max(leftInnerW-fixedCols, 24)
		if tagColW+kindColW+algColW > availFlex {
			tagColW = min(tagColW, max(availFlex/3, 10))
			kindColW = min(kindColW, max(availFlex/3, 10))
			algColW = min(algColW, max(availFlex-tagColW-kindColW, 8))
		}
		showBoundCol := availFlex-tagColW-kindColW-algColW >= 10

		head := "  " +
			padVisualRight("状态", 7) + " " +
			padVisualRight("标签", tagColW) + " " +
			padVisualRight("类型", kindColW) + " " +
			padVisualRight("算法", algColW) + " " +
			padVisualRight("剩余", 7)
		if showBoundCol {
			head += " 绑定目标"
		}
		listLines = append(listLines, m.theme.tableHead.Render(head))
		for i, c := range m.certs {
			prefix := "  "
			if i == m.certCursor {
				prefix = "▸ "
			}
			badge := m.theme.statusBadge("run", "正常")
			switch {
			case c.Expired || c.InspectError != "":
				badge = m.theme.statusBadge("err", "异常")
			case c.ExpiringSoon || c.LastError != "":
				badge = m.theme.statusBadge("warn", "预警")
			}
			days := fmt.Sprintf("%d天", c.DaysRemaining)
			if c.NotAfter.IsZero() {
				days = "-"
			}
			row := prefix +
				padVisualRight(badge, 7) + " " +
				padVisualRight(truncateVisual(c.Tag, tagColW), tagColW) + " " +
				padVisualRight(truncateVisual(certKindLabel(c), kindColW), kindColW) + " " +
				padVisualRight(truncateVisual(orDash(c.KeyAlgorithm), algColW), algColW) + " " +
				padVisualRight(days, 7)
			if showBoundCol {
				bound := formatBindTargets(c.BoundTargets, ", ")
				row += " " + bound
			}
			var styled string
			if i == m.certCursor {
				styled = m.theme.rowActive.Render(row)
			} else {
				styled = m.theme.rowIdle.Render(row)
			}
			listLines = append(listLines, m.zones.mark(fmt.Sprintf("cert:row:%d", i), styled))
		}
	}

	// 自动签发服务商 (Providers) 摘要。
	listLines = append(listLines, "", m.theme.renderDivider(max(leftInnerW, 18)))
	listLines = append(listLines, m.theme.tableHead.Render(fmt.Sprintf("自动签发服务商 (Providers · %d)", len(m.providers))))
	if len(m.providers) == 0 {
		listLines = append(listLines, m.theme.muted.Render("暂无自动签发服务商（点击「导入 / 签发证书」添加 ACME / Origin CA）"))
	} else {
		for _, p := range m.providers {
			doms := orDash(strings.Join(p.Domains, ", "))
			listLines = append(listLines, fmt.Sprintf("  • %s  (%s)  %s", p.Tag, p.Type, wrapTextVisual(doms, max(leftInnerW-24, 16))))
		}
	}
	footerBlock := strings.Join([]string{certBtns, m.theme.muted.Render("提示：单击选中 · 双击打开更多操作 · Del 安全删除")}, "\n")
	leftBody := strings.Join(listLines, "\n")
	if w >= wideBreakpoint {
		leftBody = pinBottomInCard(leftBody, footerBlock, ctx.bodyH, true)
	} else {
		leftBody = leftBody + "\n\n" + footerBlock
	}

	// 右栏：当前选中证书详情 + 调度概况（充分利用宽屏宽度完整展示路径与指纹）。
	rightTitle := "调度与到期预警"
	var rightLines []string
	valMaxW := max(rightInnerW-12, 16)
	if len(m.certs) > 0 {
		sel := m.certs[safeIndex(m.certCursor, len(m.certs))]
		rightTitle = "证书详情 · " + sel.Tag
		domainsVal := orDash(strings.Join(append(append([]string(nil), sel.Domains...), sel.DNSNames...), ", "))
		rightLines = append(rightLines,
			m.theme.kv("标签 / 类型", fmt.Sprintf("%s（%s）", sel.Tag, certKindLabel(sel))),
			m.theme.kv("管理模式", certModeLabel(sel)),
			m.theme.kv("公钥算法", orDash(sel.KeyAlgorithm)),
			m.theme.kv("精确过期时间", certNotAfterLabel(sel)),
			m.theme.kv("绑定目标", wrapTextVisual(formatBindTargets(sel.BoundTargets, ", "), valMaxW)),
			m.theme.kv("证书路径", wrapTextVisual(orDash(sel.CertPath), valMaxW)),
			m.theme.kv("覆盖域名", wrapTextVisual(domainsVal, valMaxW)),
			m.theme.kv("绑定 SNI", wrapTextVisual(orDash(sel.Domain), valMaxW)),
			m.theme.kv("签发来源", certIssuerLabel(sel)),
			m.theme.kv("指纹摘要", wrapTextVisual(orDash(sel.SHA256), valMaxW)),
			m.theme.kv("最后同步", orDash(sel.LastSyncAt)),
		)
		if sel.LastError != "" {
			rightLines = append(rightLines, m.theme.kv("同步错误", m.theme.errText.Render(wrapTextVisual(sel.LastError, valMaxW))))
		}
		if sel.InspectError != "" {
			rightLines = append(rightLines, m.theme.kv("体检错误", m.theme.errText.Render(wrapTextVisual(sel.InspectError, valMaxW))))
		}
	}

	var rightBody string
	if w >= wideBreakpoint {
		schedBlock := m.theme.renderDivider(max(rightInnerW, 18)) + "\n" + strings.Join(schedLines, "\n")
		schedH := lipgloss.Height(schedBlock)
		detailBudget := max(ctx.bodyH-cardChromeLines-schedH-1, 4)
		certDetailBody := ""
		if len(rightLines) > 0 {
			certDetailBody = clampLinesCount(strings.Join(rightLines, "\n"), detailBudget)
		} else {
			certDetailBody = m.theme.muted.Render("暂无证书记录")
		}
		rightBody = pinBottomInCard(certDetailBody, schedBlock, ctx.bodyH, true)
	} else {
		if len(rightLines) > 0 {
			rightLines = append(rightLines, "", m.theme.renderDivider(max(rightInnerW, 18)))
		}
		rightLines = append(rightLines, schedLines...)
		rightBody = strings.Join(rightLines, "\n")
	}

	return renderSplitPanes(m.theme, w, ctx.bodyH, certLeftRatio,
		paneSpec{title: "统一证书看板", body: leftBody, active: true},
		paneSpec{title: rightTitle, body: rightBody},
	)
}

func certIssuerLabel(c cert.CertStatus) string {
	switch c.Kind {
	case "self_signed":
		return "内置自签（钉扎指纹）"
	case "provider":
		return "原生自动签发 (CA)"
	case "managed":
		if c.CAIssued {
			return "外部 CA（零钉扎支持续期）"
		}
		return "自签托管（钉扎指纹）"
	default:
		return "-"
	}
}

func certKindLabel(c cert.CertStatus) string {
	switch c.Kind {
	case "self_signed":
		return "内置安全证书"
	case "managed":
		if c.SourceType != "" {
			return "托管/" + c.SourceType
		}
		return "托管证书"
	case "provider":
		if c.ProviderType != "" {
			return "自动/" + c.ProviderType
		}
		return "自动签发"
	default:
		return orDash(c.Kind)
	}
}
