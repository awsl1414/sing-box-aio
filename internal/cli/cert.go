package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newCertCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cert",
		Short: "统一证书管理中心（看板、体检、自签、Provider、多源导入、同步、定时与绑定）",
	}
	cmd.AddCommand(newCertListCommand(opts))
	cmd.AddCommand(newCertInspectCommand(opts))
	cmd.AddCommand(newCertSelfSignCommand(opts))
	cmd.AddCommand(newCertProviderCommand(opts))
	cmd.AddCommand(newCertImportCommand(opts))
	cmd.AddCommand(newCertSyncCommand(opts))
	cmd.AddCommand(newCertReloadCommand(opts))
	cmd.AddCommand(newCertScheduleCommand(opts))
	cmd.AddCommand(newCertBindCommand(opts))
	cmd.AddCommand(newCertSetDomainCommand(opts))
	cmd.AddCommand(newCertRmCommand(opts))
	return cmd
}

func newCertListCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "查看全部证书看板状态",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().CertList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				if len(list) == 0 {
					_, err := fmt.Fprintln(w, "（无证书记录）")
					return err
				}
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "TAG\tKIND\tSOURCE\tALG\tDAYS\tBOUND\tERROR")
				for _, c := range list {
					src := c.SourceType
					if src == "" {
						src = c.ProviderType
					}
					errMsg := c.LastError
					if errMsg == "" {
						errMsg = c.InspectError
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n",
						c.Tag, c.Kind, src, c.KeyAlgorithm, c.DaysRemaining,
						strings.Join(c.BoundTargets, ","), errMsg)
				}
				return tw.Flush()
			})
		},
	}
}

func newCertInspectCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <tag>",
		Short: "体检指定证书的算法、域名与有效期",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := opts.service().CertInspect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, info, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "证书: %s\n", args[0])
				_, _ = fmt.Fprintf(w, "  算法:     %s\n", info.KeyAlgorithm)
				_, _ = fmt.Fprintf(w, "  域名:     %s\n", strings.Join(info.DNSNames, ", "))
				_, _ = fmt.Fprintf(w, "  SHA256:   %s\n", info.CertSHA256)
				_, _ = fmt.Fprintf(w, "  到期时间: %s\n", info.NotAfter.UTC().Format("2006-01-02 15:04:05 UTC"))
				return nil
			})
		},
	}
}

func newCertSelfSignCommand(opts *Options) *cobra.Command {
	var (
		sni       string
		validDays int
	)
	cmd := &cobra.Command{
		Use:   "self-sign",
		Short: "重新生成内置 ECDSA P-256 自签证书并原子生效",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertSelfSign(cmd.Context(), service.CertSelfSignOptions{
				SNI:       sni,
				ValidDays: validDays,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已重新签发自签证书（SNI=%s, SHA256=%s）\n", res.Cert.SNI, res.Cert.SHA256)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&sni, "sni", "", "自签证书 SNI")
	cmd.Flags().IntVar(&validDays, "valid-days", 0, "有效天数（默认使用系统配置）")
	return cmd
}

func newCertProviderCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "provider",
		Short: "管理 sing-box 1.14+ 原生 certificate_providers",
	}

	var (
		provType    string
		domains     []string
		keyType     string
		challenge   string
		email       string
		dataDir     string
		dnsProvider string
		dnsAPIToken string
		originCAKey string
	)
	addCmd := &cobra.Command{
		Use:   "add <tag>",
		Short: "添加或更新原生 certificate_provider（acme / cloudflare_origin_ca）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(provType) == "" {
				return app.UsageError("missing_provider_type", "必须指定 --type（acme / cloudflare_origin_ca）", nil)
			}
			provChallenge := ""
			if strings.ToLower(strings.TrimSpace(provType)) == "acme" {
				provChallenge = challenge
			}
			res, err := opts.service().CertProviderAdd(cmd.Context(), state.CertProvider{
				Tag:           args[0],
				Type:          provType,
				Domains:       strSliceTrimmed(domains),
				KeyType:       keyType,
				Challenge:     provChallenge,
				Email:         strings.TrimSpace(email),
				DataDirectory: strings.TrimSpace(dataDir),
				DNSProvider:   strings.TrimSpace(dnsProvider),
				DNSAPIToken:   strings.TrimSpace(dnsAPIToken),
				OriginCAKey:   strings.TrimSpace(originCAKey),
			})
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("配置 certificate_provider %s", args[0]), res)
		},
	}
	addCmd.Flags().StringVar(&provType, "type", "", "Provider 类型（acme / cloudflare_origin_ca）")
	addCmd.Flags().StringSliceVar(&domains, "domain", nil, "域名列表（可重复或逗号分隔）")
	addCmd.Flags().StringVar(&keyType, "key-type", "ecdsa-p256", "密钥算法（禁止 Ed25519）")
	addCmd.Flags().StringVar(&challenge, "challenge", "http01", "ACME 验证方式（http01 / dns01）")
	addCmd.Flags().StringVar(&email, "email", "", "ACME 账户邮箱")
	addCmd.Flags().StringVar(&dataDir, "data-dir", "", "ACME 证书持久化目录（data_directory）")
	addCmd.Flags().StringVar(&dnsProvider, "dns-provider", "", "ACME DNS-01 服务商（如 cloudflare）")
	addCmd.Flags().StringVar(&dnsAPIToken, "dns-api-token", "", "ACME DNS-01 API Token")
	addCmd.Flags().StringVar(&originCAKey, "origin-ca-key", "", "Cloudflare Origin CA API Key")

	var forceDel bool
	delCmd := &cobra.Command{
		Use:     "del <tag>",
		Aliases: []string{"rm", "delete"},
		Short:   "移除指定原生 certificate_provider",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertProviderDel(cmd.Context(), args[0], forceDel)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("移除 certificate_provider %s", args[0]), res)
		},
	}
	delCmd.Flags().BoolVar(&forceDel, "force", false, "强制移除（即使被协议绑定）")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出已配置的原生 certificate_provider",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().CertProviderList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				if len(list) == 0 {
					_, err := fmt.Fprintln(w, "（无原生 certificate_provider）")
					return err
				}
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "TAG\tTYPE\tKEY_TYPE\tCHALLENGE\tDOMAINS")
				for _, p := range list {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
						p.Tag, p.Type, p.KeyType, p.Challenge, strings.Join(p.Domains, ","))
				}
				return tw.Flush()
			})
		},
	}

	cmd.AddCommand(addCmd, delCmd, listCmd)
	return cmd
}

func newCertImportCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "import",
		Short: "从本地文件或网络源（HTTP/WebDAV/S3）导入托管证书",
	}

	// 本地文件导入
	{
		var (
			certPath string
			keyPath  string
			mode     string
			domain   string
			force    bool
		)
		localCmd := &cobra.Command{
			Use:   "local <tag>",
			Short: "导入本地 PEM 证书文件（支持 copy / reference）",
			Args:  exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				res, err := opts.service().CertImportLocal(cmd.Context(), cert.ImportLocalOptions{
					Tag:      args[0],
					CertPath: certPath,
					KeyPath:  keyPath,
					Mode:     mode,
					Domain:   domain,
					Force:    force,
				})
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, res, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "已导入本地证书 %s（算法=%s, SHA256=%s）\n", args[0], res.Info.KeyAlgorithm, res.Info.CertSHA256)
					return err
				})
			},
		}
		localCmd.Flags().StringVar(&certPath, "cert", "", "证书 PEM 文件路径")
		localCmd.Flags().StringVar(&keyPath, "key", "", "私钥 PEM 文件路径")
		localCmd.Flags().StringVar(&mode, "mode", "copy", "导入模式（copy / reference）")
		localCmd.Flags().StringVar(&domain, "domain", "", "显式绑定服务域名 (SNI)，通配符证书如 *.example.com 建议填写本机子域名")
		localCmd.Flags().BoolVar(&force, "force", false, "跳过降级覆盖保护")
		cmd.AddCommand(localCmd)
	}

	// 远端导入源：HTTP / WebDAV / S3
	for _, srcType := range []string{"http", "webdav", "s3"} {
		st := srcType
		var (
			endpoint      string
			bucket        string
			region        string
			certKey       string
			keyKey        string
			accessKey     string
			secretKey     string
			pathStyle     bool
			allowInsecure bool
			domain        string
			force         bool
		)
		rcmd := &cobra.Command{
			Use:   st + " <tag>",
			Short: fmt.Sprintf("从 %s 远端拉取并导入托管证书", strings.ToUpper(st)),
			Args:  exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				res, err := opts.service().CertImportRemote(cmd.Context(), cert.ImportRemoteOptions{
					Tag:        args[0],
					SourceType: st,
					Remote: state.ManagedCertRemote{
						Endpoint:      endpoint,
						Bucket:        bucket,
						Region:        region,
						CertKey:       certKey,
						KeyKey:        keyKey,
						AccessKey:     accessKey,
						SecretKey:     secretKey,
						PathStyle:     pathStyle,
						AllowInsecure: allowInsecure,
					},
					Domain: domain,
					Force:  force,
				})
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, res, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "已从 %s 导入证书 %s（算法=%s, SHA256=%s）\n",
						strings.ToUpper(st), args[0], res.Info.KeyAlgorithm, res.Info.CertSHA256)
					return err
				})
			},
		}
		rcmd.Flags().StringVar(&endpoint, "endpoint", "", "远端基础 URL")
		rcmd.Flags().StringVar(&certKey, "cert-key", "", "远端证书路径或对象键")
		rcmd.Flags().StringVar(&keyKey, "key-key", "", "远端私钥路径或对象键")
		rcmd.Flags().StringVar(&accessKey, "access-key", "", "鉴权用户名 / AccessKey / Token 名称")
		rcmd.Flags().StringVar(&secretKey, "secret-key", "", "鉴权密码 / SecretKey / Bearer Token")
		rcmd.Flags().BoolVar(&allowInsecure, "allow-insecure", false, "显式允许明文 HTTP 拉取（仅限 Tailscale/WireGuard 等受信任内网）")
		rcmd.Flags().StringVar(&domain, "domain", "", "显式绑定服务域名 (SNI)，通配符证书如 *.example.com 建议填写本机子域名")
		if st == "s3" {
			rcmd.Flags().StringVar(&bucket, "bucket", "", "S3 存储桶名称")
			rcmd.Flags().StringVar(&region, "region", "auto", "S3 区域（如 auto / us-east-1）")
			rcmd.Flags().BoolVar(&pathStyle, "path-style", false, "强制使用 S3 路径风格 /<bucket>/<key>（自定义域名/MinIO/RustFS/R2 已默认启用）")
		}
		rcmd.Flags().BoolVar(&force, "force", false, "跳过降级覆盖保护")
		cmd.AddCommand(rcmd)
	}

	return cmd
}

func newCertSyncCommand(opts *Options) *cobra.Command {
	var (
		tag   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "增量同步单个或全部托管证书并自动重载受影响服务",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := opts.service().CertSync(cmd.Context(), tag, cert.SyncOptions{Force: force})
			if err != nil {
				return err
			}
			failedCount := 0
			for _, r := range report.Results {
				if r != nil && strings.TrimSpace(r.ErrorMessage) != "" {
					failedCount++
				}
			}
			if failedCount > 0 {
				partErr := app.SystemError(
					"cert_sync_partial_failed",
					fmt.Sprintf("证书同步部分失败（失败 %d/%d）", failedCount, len(report.Results)),
					nil,
				)
				if opts.JSON {
					return &jsonErrorWithData{appErr: partErr, data: report}
				}
				w := cmd.OutOrStdout()
				_, _ = fmt.Fprintf(w, "证书同步完成（数量=%d, 失败=%d, 已重载=%v, 告警已发=%d）\n",
					len(report.Results), failedCount, report.Reloaded, report.AlertsSent)
				for _, r := range report.Results {
					if r == nil {
						continue
					}
					status := "unchanged"
					if r.ErrorMessage != "" {
						status = "error: " + r.ErrorMessage
					} else if r.Changed {
						status = "updated"
					}
					_, _ = fmt.Fprintf(w, "  - %s: %s\n", r.Tag, status)
				}
				return partErr
			}
			return writeOutput(cmd, opts, report, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "证书同步完成（数量=%d, 已重载=%v, 告警已发=%d）\n",
					len(report.Results), report.Reloaded, report.AlertsSent)
				for _, r := range report.Results {
					if r == nil {
						continue
					}
					status := "unchanged"
					if r.ErrorMessage != "" {
						status = "error: " + r.ErrorMessage
					} else if r.Changed {
						status = "updated"
					}
					_, _ = fmt.Fprintf(w, "  - %s: %s\n", r.Tag, status)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&tag, "tag", "", "仅同步指定证书标签")
	cmd.Flags().BoolVar(&force, "force", false, "强制跳过 ETag/SHA256 增量判断")
	return cmd
}

func newCertReloadCommand(opts *Options) *cobra.Command {
	var tag string
	cmd := &cobra.Command{
		Use:   "reload",
		Short: "执行配置静态预检并平滑重载使用证书的服务（供外部续期回调使用）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertReload(cmd.Context(), tag)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"tag":              strings.TrimSpace(tag),
				"config_checked":   res.ConfigChecked,
				"reloaded_targets": res.ReloadedTargets,
			}
			return writeOutput(cmd, opts, payload, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "证书热重载完成（预检=%v, 目标=%s）\n",
					res.ConfigChecked, strings.Join(res.ReloadedTargets, ", "))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&tag, "tag", "", "触发重载的证书标签（用于日志关联）")
	return cmd
}

func newCertScheduleCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schedule",
		Short: "管理证书定时自动同步任务",
	}

	var (
		interval       string
		warnBeforeDays int
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "设置证书定时同步周期（如 12h / 1d）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(interval) == "" {
				return app.UsageError("missing_interval", "必须通过 --interval 指定定时周期", nil)
			}
			res, err := opts.service().CertScheduleSet(cmd.Context(), interval, warnBeforeDays)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已设置证书定时同步：%s（后端=%s）\n", res.Interval, res.Backend)
				return err
			})
		},
	}
	setCmd.Flags().StringVar(&interval, "interval", "", "同步周期（如 6h、12h、1d）")
	setCmd.Flags().IntVar(&warnBeforeDays, "warn-before-days", 0, "到期预警提前天数")

	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用证书定时同步任务",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertScheduleDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已禁用证书定时同步（后端=%s）\n", res.Backend)
				return err
			})
		},
	}

	cmd.AddCommand(setCmd, disableCmd)
	return cmd
}

func newCertBindCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "bind <proto|sub-server> <tag>",
		Short: "将协议或 sub-server 绑定到指定证书引用并原子生效",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertBind(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("绑定证书 %s -> %s", args[0], args[1]), res)
		},
	}
}

func newCertSetDomainCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "set-domain <tag> <domain>",
		Short: "为托管证书绑定服务域名 (SNI) 并刷新订阅缓存",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertSetDomain(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("设置托管证书 %s 绑定域名 (SNI) -> %s", args[0], args[1]), res)
		},
	}
}

func newCertRmCommand(opts *Options) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:     "del <tag>",
		Aliases: []string{"rm", "delete", "remove"},
		Short:   "安全移除托管证书或原生 provider",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CertRemove(cmd.Context(), args[0], force)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("移除证书 %s", args[0]), res)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "强制移除（即使仍被协议或订阅服务绑定）")
	return cmd
}
