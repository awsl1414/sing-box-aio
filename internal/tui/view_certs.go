package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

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
	case "g":
		return m, m.openSelfSignForm()
	case "p":
		return m, m.openCertProviderAddForm()
	case "P":
		return m, m.openCertProviderDelForm()
	case "i":
		return m, m.openCertImportLocalForm()
	case "I":
		return m, m.openCertImportRemoteForm()
	case "s":
		tag := ""
		if len(m.certs) > 0 && m.certs[safeIndex(m.certCursor, len(m.certs))].Kind == "managed" {
			tag = m.certs[safeIndex(m.certCursor, len(m.certs))].Tag
		}
		return m, m.openCertSyncForm(tag)
	case "R":
		return m, m.runAction("正在校验并重载证书...", "证书预检与服务重载完成", true, func(ctx context.Context) error {
			_, err := m.svc.CertReload(ctx)
			return err
		})
	case "t":
		return m, m.openCertScheduleForm()
	case "b":
		tag := "self_signed"
		if len(m.certs) > 0 {
			tag = m.certs[safeIndex(m.certCursor, len(m.certs))].Tag
		}
		return m, m.openCertBindForm(tag)
	case "d":
		if len(m.certs) == 0 {
			return m, nil
		}
		c := m.certs[safeIndex(m.certCursor, len(m.certs))]
		if c.Kind == "self_signed" {
			m.setNotice(noticeWarn, "内置自签证书不可删除，可使用 g 重新生成")
			return m, m.clearNoticeLater()
		}
		return m, m.openCertRemoveForm(c.Tag)
	default:
		return m, nil
	}
}

func (m *Model) openSelfSignForm() tea.Cmd {
	sni := cert.DefaultSelfSignedSNI
	if m.rawState != nil && strings.TrimSpace(m.rawState.Certificates.SelfSigned.SNI) != "" {
		sni = m.rawState.Certificates.SelfSigned.SNI
	}
	daysStr := strconv.Itoa(cert.DefaultSelfSignedValidDays)
	af := newActiveForm(
		"重新生成 ECDSA P-256 自签证书",
		"禁止 Ed25519，自动同步指纹并原子 Apply",
		m.width,
		func() tea.Cmd {
			days, _ := strconv.Atoi(strings.TrimSpace(daysStr))
			return m.runAction("正在生成自签证书...", "已重新生成自签证书并生效", true, func(ctx context.Context) error {
				_, err := m.svc.CertSelfSign(ctx, service.CertSelfSignOptions{
					SNI:       strings.TrimSpace(sni),
					ValidDays: days,
				})
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("证书 SNI").Value(&sni).Validate(validateNonEmpty("SNI")),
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

	af := newActiveForm(
		"添加原生 Certificate Provider (1.14+)",
		"key_type 仅允许 ECDSA P-256/P-384 或 RSA（严禁 Ed25519）",
		m.width,
		func() tea.Cmd {
			p := state.CertProvider{
				Tag:           strings.TrimSpace(tag),
				Type:          pType,
				Domains:       splitCSV(domains),
				KeyType:       keyType,
				Challenge:     challenge,
				Email:         strings.TrimSpace(email),
				DataDirectory: strings.TrimSpace(dataDir),
				DNSProvider:   strings.TrimSpace(dnsProvider),
				DNSAPIToken:   strings.TrimSpace(dnsAPIToken),
				OriginCAKey:   strings.TrimSpace(originCAKey),
			}
			return m.runAction("正在添加 Provider...", "已保存 Provider "+p.Tag, true, func(ctx context.Context) error {
				_, err := m.svc.CertProviderAdd(ctx, p)
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("Tag").Value(&tag).Validate(validateNonEmpty("Tag")),
			huh.NewSelect[string]().Title("类型").Options(
				huh.NewOption("ACME 自动签发", "acme"),
				huh.NewOption("Cloudflare Origin CA", "cloudflare_origin_ca"),
			).Value(&pType),
			huh.NewInput().Title("域名列表 (逗号分隔)").Placeholder("example.com,*.example.com").Value(&domains).Validate(validateNonEmpty("域名")),
			huh.NewSelect[string]().Title("公钥算法").Options(
				huh.NewOption("ecdsa-p256 (推荐)", "ecdsa-p256"),
				huh.NewOption("ecdsa-p384", "ecdsa-p384"),
				huh.NewOption("rsa-2048", "rsa-2048"),
			).Value(&keyType),
			huh.NewSelect[string]().Title("验证方式").Options(
				huh.NewOption("http01", "http01"),
				huh.NewOption("dns01", "dns01"),
			).Value(&challenge),
		),
		huh.NewGroup(
			huh.NewInput().Title("ACME Email (可选)").Value(&email),
			huh.NewInput().Title("ACME 数据目录 data_directory (可选)").Value(&dataDir),
			huh.NewInput().Title("DNS-01 Provider (如 cloudflare，可选)").Value(&dnsProvider),
			huh.NewInput().Title("DNS-01 API Token (可选)").EchoMode(huh.EchoModePassword).Value(&dnsAPIToken),
			huh.NewInput().Title("Origin CA Key (cloudflare_origin_ca 可选)").EchoMode(huh.EchoModePassword).Value(&originCAKey),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertProviderDelForm() tea.Cmd {
	if len(m.providers) == 0 {
		m.setNotice(noticeWarn, "当前无原生 Certificate Provider")
		return m.clearNoticeLater()
	}
	tag := m.providers[0].Tag
	force := false
	opts := make([]huh.Option[string], 0, len(m.providers))
	for _, p := range m.providers {
		opts = append(opts, huh.NewOption(fmt.Sprintf("%s (%s)", p.Tag, p.Type), p.Tag))
	}
	af := newActiveForm(
		"删除原生 Certificate Provider",
		"被启用协议引用且未勾选强制删除时将被安全拦截",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在删除 Provider...", "已删除 Provider "+tag, true, func(ctx context.Context) error {
				_, err := m.svc.CertProviderDel(ctx, tag, force)
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("选择 Provider").Options(opts...).Value(&tag),
			huh.NewConfirm().Title("强制删除 (Force)").Value(&force),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertImportLocalForm() tea.Cmd {
	tag := ""
	certPath := ""
	keyPath := ""
	mode := "copy"
	force := false

	af := newActiveForm(
		"导入本地证书",
		"支持 copy 托管复制或 reference 原地引用外部续期路径",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在导入本地证书...", "已导入证书 "+tag, true, func(ctx context.Context) error {
				_, err := m.svc.CertImportLocal(ctx, cert.ImportLocalOptions{
					Tag:      strings.TrimSpace(tag),
					CertPath: strings.TrimSpace(certPath),
					KeyPath:  strings.TrimSpace(keyPath),
					Mode:     mode,
					Force:    force,
				})
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("证书 Tag").Value(&tag).Validate(validateNonEmpty("Tag")),
			huh.NewInput().Title("Cert PEM 路径").Value(&certPath).Validate(validateNonEmpty("证书路径")),
			huh.NewInput().Title("Key PEM 路径").Value(&keyPath).Validate(validateNonEmpty("私钥路径")),
			huh.NewSelect[string]().Title("导入模式").Options(
				huh.NewOption("托管复制 (copy)", "copy"),
				huh.NewOption("原地引用 (reference)", "reference"),
			).Value(&mode),
			huh.NewConfirm().Title("强制覆盖 (Force)").Value(&force),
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
	force := false

	af := newActiveForm(
		"导入远端托管证书 (HTTP / WebDAV / S3)",
		"默认强制 HTTPS；凭据仅落盘于 0600 权限的 state.json",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在拉取远端证书...", "已导入远端证书 "+tag, true, func(ctx context.Context) error {
				_, err := m.svc.CertImportRemote(ctx, cert.ImportRemoteOptions{
					Tag:        strings.TrimSpace(tag),
					SourceType: sourceType,
					Remote: state.ManagedCertRemote{
						Endpoint:  strings.TrimSpace(endpoint),
						Bucket:    strings.TrimSpace(bucket),
						Region:    strings.TrimSpace(region),
						CertKey:   strings.TrimSpace(certKey),
						KeyKey:    strings.TrimSpace(keyKey),
						AccessKey: strings.TrimSpace(accessKey),
						SecretKey: strings.TrimSpace(secretKey),
					},
					Force: force,
				})
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("证书 Tag").Value(&tag).Validate(validateNonEmpty("Tag")),
			huh.NewSelect[string]().Title("源类型").Options(
				huh.NewOption("HTTP(S)", "http"),
				huh.NewOption("WebDAV", "webdav"),
				huh.NewOption("S3 兼容 (R2/MinIO/OSS)", "s3"),
			).Value(&sourceType),
			huh.NewInput().Title("Endpoint URL").Placeholder("https://...").Value(&endpoint).Validate(validateNonEmpty("Endpoint")),
			huh.NewInput().Title("Bucket (S3 可选)").Value(&bucket),
			huh.NewInput().Title("Region (S3 可选)").Value(&region),
		),
		huh.NewGroup(
			huh.NewInput().Title("Cert 对象键/路径").Value(&certKey).Validate(validateNonEmpty("Cert Key")),
			huh.NewInput().Title("Key 对象键/路径").Value(&keyKey).Validate(validateNonEmpty("Key Key")),
			huh.NewInput().Title("AccessKey / 用户名").Value(&accessKey),
			huh.NewInput().Title("SecretKey / 密码 / Token").EchoMode(huh.EchoModePassword).Value(&secretKey),
			huh.NewConfirm().Title("强制覆盖 (Force)").Value(&force),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertSyncForm(defaultTag string) tea.Cmd {
	tag := defaultTag
	force := false
	af := newActiveForm(
		"同步托管证书",
		"Tag 留空将同步全部托管证书，有更新时自动预检并重载受影响服务",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在同步证书...", "证书同步完成", true, func(ctx context.Context) error {
				report, err := m.svc.CertSync(ctx, strings.TrimSpace(tag), cert.SyncOptions{Force: force})
				if err != nil {
					return err
				}
				if report != nil {
					for _, r := range report.Results {
						if r != nil && r.Err != nil {
							return fmt.Errorf("证书 %s 同步异常: %v", r.Tag, r.ErrorMessage)
						}
					}
				}
				return nil
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("指定 Tag (留空同步全部)").Value(&tag),
			huh.NewConfirm().Title("强制重拉并覆盖 (Force)").Value(&force),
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
	af := newActiveForm(
		"证书定时同步周期配置",
		"自动同步至 systemd timer 或 Alpine cron",
		m.width,
		func() tea.Cmd {
			if !enabled {
				return m.runAction("正在禁用定时同步...", "已禁用证书定时同步", true, func(ctx context.Context) error {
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
		huh.NewGroup(
			huh.NewConfirm().Title("启用定时同步").Value(&enabled),
			huh.NewInput().Title("同步周期 (如 6h / 12h / 1d)").Value(&interval).Validate(validateInterval),
			huh.NewInput().Title("到期预警天数").Value(&warnDays).Validate(validateOptionalInt("预警天数", 1)),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertBindForm(defaultTag string) tea.Cmd {
	target := "hysteria2"
	tag := defaultTag
	af := newActiveForm(
		"绑定证书至协议或订阅服务",
		"Hysteria-2 绑定时会自动拦截 Ed25519 公钥证书",
		m.width,
		func() tea.Cmd {
			return m.runAction("正在绑定证书...", fmt.Sprintf("已将 %s 绑定到 %s", target, tag), true, func(ctx context.Context) error {
				_, err := m.svc.CertBind(ctx, target, strings.TrimSpace(tag))
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("目标协议/服务").Options(
				huh.NewOption("hysteria2", "hysteria2"),
				huh.NewOption("anytls", "anytls"),
				huh.NewOption("tuic_v5", "tuic_v5"),
				huh.NewOption("vmess_ws", "vmess_ws"),
				huh.NewOption("naive", "naive"),
				huh.NewOption("vless_httpupgrade_ech", "vless_httpupgrade_ech"),
				huh.NewOption("sub-server", "sub-server"),
			).Value(&target),
			huh.NewInput().Title("证书引用 (self_signed / provider 或 managed tag)").Value(&tag).Validate(validateNonEmpty("证书引用")),
		),
	)
	return m.openForm(af)
}

func (m *Model) openCertRemoveForm(tag string) tea.Cmd {
	confirm := false
	force := false
	af := newActiveForm(
		"删除证书: "+tag,
		"若证书仍被启用协议绑定且未勾选 Force，将被安全拒绝",
		m.width,
		func() tea.Cmd {
			if !confirm {
				return nil
			}
			return m.runAction("正在删除证书...", "已移除证书 "+tag, true, func(ctx context.Context) error {
				_, err := m.svc.CertRemove(ctx, tag, force)
				return err
			})
		},
		huh.NewGroup(
			huh.NewConfirm().Title("确认删除证书 "+tag+"？").Value(&confirm),
			huh.NewConfirm().Title("强制移除 (Force)").Value(&force),
		),
	)
	return m.openForm(af)
}

func (m Model) renderCerts(w int) string {
	var sections []string

	if m.rawState != nil {
		sc := m.rawState.Certificates.SyncSchedule
		schedInfo := fmt.Sprintf("定时同步: %s  ·  周期: %s  ·  预警阈值: %d 天  ·  原生 Provider 数: %d",
			boolText(m.theme, sc.Enabled, "ON", "OFF"),
			orDash(sc.Interval),
			sc.WarnBeforeDays,
			len(m.providers),
		)
		sections = append(sections, m.theme.renderCard("调度与概况", schedInfo, w, false))
	}

	if len(m.certs) == 0 {
		sections = append(sections, m.theme.renderCard("统一证书看板", m.theme.muted.Render("暂无证书记录，按 g 生成自签、p 添加 Provider 或 i/I 导入证书。"), w, true))
		return strings.Join(sections, "\n")
	}

	head := m.theme.tableHead.Render(fmt.Sprintf("  %-6s %-18s %-12s %-12s %-8s %s", "状态", "Tag", "类型", "算法", "剩余", "绑定目标"))
	lines := []string{head}
	for i, c := range m.certs {
		prefix := "  "
		if i == m.certCursor {
			prefix = "▸ "
		}
		badge := m.theme.statusBadge("run", "OK  ")
		switch {
		case c.Expired || c.InspectError != "":
			badge = m.theme.statusBadge("err", "ERR ")
		case c.ExpiringSoon || c.LastError != "":
			badge = m.theme.statusBadge("warn", "WARN")
		}
		kindLabel := c.Kind
		if c.Kind == "managed" && c.SourceType != "" {
			kindLabel = c.SourceType
		} else if c.Kind == "provider" && c.ProviderType != "" {
			kindLabel = c.ProviderType
		}
		days := fmt.Sprintf("%dd", c.DaysRemaining)
		if c.NotAfter.IsZero() {
			days = "-"
		}
		bound := "-"
		if len(c.BoundTargets) > 0 {
			bound = strings.Join(c.BoundTargets, ",")
		}
		row := fmt.Sprintf("%s%s %-18s %-12s %-12s %-8s %s",
			prefix,
			badge,
			truncateVisual(c.Tag, 18),
			truncateVisual(kindLabel, 12),
			truncateVisual(orDash(c.KeyAlgorithm), 12),
			days,
			bound,
		)
		if i == m.certCursor {
			lines = append(lines, m.theme.rowActive.Render(row))
		} else {
			lines = append(lines, m.theme.rowIdle.Render(row))
		}
	}
	sections = append(sections, m.theme.renderCard("统一证书看板", strings.Join(lines, "\n"), w, true))

	sel := m.certs[safeIndex(m.certCursor, len(m.certs))]
	detail := []string{
		m.theme.kv("Tag / 类型", fmt.Sprintf("%s (%s)", sel.Tag, sel.Kind)),
		m.theme.kv("证书路径", orDash(sel.CertPath)),
		m.theme.kv("域名 SAN", orDash(strings.Join(append(sel.Domains, sel.DNSNames...), ", "))),
		m.theme.kv("SHA-256", truncateVisual(orDash(sel.SHA256), 44)),
		m.theme.kv("最后同步", orDash(sel.LastSyncAt)),
	}
	if sel.LastError != "" {
		detail = append(detail, m.theme.kv("同步错误", m.theme.errText.Render(sel.LastError)))
	}
	if sel.InspectError != "" {
		detail = append(detail, m.theme.kv("体检错误", m.theme.errText.Render(sel.InspectError)))
	}
	sections = append(sections, m.theme.renderCard("选中证书详情: "+sel.Tag, strings.Join(detail, "\n"), w, false))

	return strings.Join(sections, "\n")
}
