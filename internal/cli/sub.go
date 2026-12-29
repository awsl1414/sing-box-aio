package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/subserver"
)

func newSubCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sub",
		Short: "管理全本地化订阅渲染、独立订阅服务与 GitLab/Telegram 推送",
	}
	cmd.AddCommand(newSubShowCommand(opts))
	cmd.AddCommand(newSubServerManageCommand(opts))
	cmd.AddCommand(newSubGitLabCommand(opts))
	cmd.AddCommand(newSubTelegramCommand(opts))
	return cmd
}

func newSubShowCommand(opts *Options) *cobra.Command {
	var (
		format     string
		protos     []string
		publicURL  string
		clientIPv6 string
		ipMode     string
	)
	cmd := &cobra.Command{
		Use:   "show",
		Short: "本地渲染订阅内容（uri / sbox[sing-box] / mihomo[clash] / base64 / qr）",
		Long: "本地渲染订阅内容（支持 uri / sbox[sing-box] / mihomo[clash] / base64 / qr）。\n\n" +
			"在线订阅服务默认采用双栈监听（:<port>）与自适应模式（auto），\n" +
			"也支持通过查询参数按设备覆写：?ipv6=auto|true|false、?ip_mode=auto|v4|v6|both、?proto=<协议列表>。\n" +
			"客户端 IPv6 提示：Clash Verge Rev 在纯 IPv4 设备建议关闭全局 IPv6（忘关时纯 IPv4 订阅也已内置国内裸 IPv6 防黑洞快失败兜底）；双栈设备保持开启；sing-box 无需手动调整。",
		Example: "  sbaio sub show --format mihomo --ipv6 auto --ip-mode auto\n" +
			"  sbaio sub show --format sbox --ipv6 false --ip-mode v4\n" +
			"  sbaio sub show --format uri --proto vless_reality,hysteria2",
		Args: exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := opts.store().Load()
			if err != nil {
				return err
			}
			renderOpts := render.ClientRenderOptions{
				Protocols:     strSliceTrimmed(protos),
				PublicBaseURL: strings.TrimSpace(publicURL),
			}
			if cmd.Flags().Changed("ipv6") {
				norm := state.NormalizeClientIPv6Mode(clientIPv6)
				if strings.TrimSpace(clientIPv6) == "" || norm == "" {
					return app.UsageError("invalid_ipv6", fmt.Sprintf("无效的 --ipv6 值 %q（可选: auto / true / false）", clientIPv6), nil)
				}
				switch norm {
				case state.ClientIPv6True:
					v := true
					renderOpts.ClientIPv6 = &v
				case state.ClientIPv6False:
					v := false
					renderOpts.ClientIPv6 = &v
				case state.ClientIPv6Auto:
					v := strings.TrimSpace(st.Server.IPv6) != ""
					renderOpts.ClientIPv6 = &v
				}
			}
			if cmd.Flags().Changed("ip-mode") {
				norm := state.NormalizeOutputIPMode(ipMode)
				if norm == "" {
					return app.UsageError("invalid_ip_mode", fmt.Sprintf("无效的 --ip-mode 值 %q（可选: auto / v4 / v6 / both）", ipMode), nil)
				}
				renderOpts.OutputIPMode = norm
			}
			if renderOpts.PublicBaseURL == "" {
				renderOpts.PublicBaseURL = service.ResolveSubscriptionBaseURL(st)
			}

			fmtName := normalizeSubFormat(format)
			switch fmtName {
			case "uri":
				links, err := render.RenderShareLinks(st, renderOpts)
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, map[string]any{
					"format": "uri",
					"links":  links,
				}, func(w io.Writer) error {
					if len(links) == 0 {
						_, err := fmt.Fprintln(w, "（无已启用节点）")
						return err
					}
					_, err := fmt.Fprintln(w, strings.Join(links, "\n"))
					return err
				})
			case "sbox":
				raw, err := render.RenderClientSingBox(st, renderOpts)
				if err != nil {
					return err
				}
				if opts.JSON {
					var parsed map[string]any
					if err := json.Unmarshal(raw, &parsed); err != nil {
						return app.SystemError("decode_sbox_failed", err.Error(), err)
					}
					return app.WriteJSONOK(cmd.OutOrStdout(), map[string]any{
						"format": "sbox",
						"config": parsed,
					})
				}
				if _, err := cmd.OutOrStdout().Write(raw); err != nil {
					return err
				}
				if len(raw) > 0 && raw[len(raw)-1] != '\n' {
					_, err = fmt.Fprintln(cmd.OutOrStdout())
				}
				return err
			case "mihomo":
				raw, err := render.RenderClientMihomo(st, renderOpts)
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, map[string]any{
					"format": "mihomo",
					"yaml":   string(raw),
				}, func(w io.Writer) error {
					if _, err := w.Write(raw); err != nil {
						return err
					}
					if len(raw) > 0 && raw[len(raw)-1] != '\n' {
						_, err := fmt.Fprintln(w)
						return err
					}
					return nil
				})
			case "base64":
				b64, err := render.RenderBase64Subscription(st, renderOpts)
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, map[string]any{
					"format":  "base64",
					"content": b64,
				}, func(w io.Writer) error {
					_, err := fmt.Fprintln(w, b64)
					return err
				})
			case "qr":
				links, err := render.RenderShareLinks(st, renderOpts)
				if err != nil {
					return err
				}
				if len(links) == 0 {
					return app.ValidationError("no_enabled_nodes", "没有可渲染二维码的已启用节点", nil)
				}
				type qrItem struct {
					Link string `json:"link"`
					QR   string `json:"qr"`
				}
				items := make([]qrItem, 0, len(links))
				for _, l := range links {
					qr, err := render.RenderQRCode(l)
					if err != nil {
						return err
					}
					items = append(items, qrItem{Link: l, QR: qr})
				}
				return writeOutput(cmd, opts, map[string]any{
					"format": "qr",
					"items":  items,
				}, func(w io.Writer) error {
					for i, item := range items {
						if i > 0 {
							_, _ = fmt.Fprintln(w)
						}
						if _, err := fmt.Fprintf(w, "%s\n%s", item.Link, item.QR); err != nil {
							return err
						}
					}
					return nil
				})
			default:
				return app.UsageError("invalid_format", fmt.Sprintf("不支持的订阅格式 %q（可选: uri / sbox[sing-box] / mihomo[clash] / base64 / qr）", format), nil)
			}
		},
	}

	cmd.Flags().StringVar(&format, "format", "uri", "输出格式（uri / sbox[sing-box] / mihomo[clash] / base64 / qr）")
	cmd.Flags().StringSliceVar(&protos, "proto", nil, "仅输出指定协议（可重复或逗号分隔）")
	cmd.Flags().StringVar(&publicURL, "public-url", "", "覆盖 self-hosted 规则集对外基础 URL")
	cmd.Flags().StringVar(&clientIPv6, "ipv6", "", "覆盖本次输出的客户端 TUN/DNS IPv6 模式（auto / true / false；未指定时沿用状态配置）")
	cmd.Flags().StringVar(&ipMode, "ip-mode", "", "覆盖本次输出的节点 IP 输出模式（auto / v4 / v6 / both；未指定时沿用状态配置）")
	return cmd
}

func normalizeSubFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "sing-box", "singbox":
		return "sbox"
	case "clash":
		return "mihomo"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

func newSubServerManageCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "管理独立 HTTP/TLS 订阅守护服务",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "enable",
		Short: "启用独立订阅服务并同步防火墙",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubServerEnable(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已启用订阅服务（listen=%s, action=%s）\n", res.Config.Listen, res.ServiceAction)
				return err
			})
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "disable",
		Short: "禁用独立订阅服务",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubServerDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已禁用订阅服务（action=%s）\n", res.ServiceAction)
				return err
			})
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "rotate-token",
		Short: "轮换 32 字节随机订阅令牌",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubServerRotateToken(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已轮换订阅令牌（新令牌=%s）\n", res.Config.Token)
				return err
			})
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set-port <port>",
		Short: "修改订阅服务监听端口",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			port, err := strconv.Atoi(args[0])
			if err != nil {
				return app.UsageError("invalid_port", fmt.Sprintf("端口号必须是整数: %q", args[0]), err)
			}
			res, err := opts.service().SubServerSetPort(cmd.Context(), port)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已设置订阅服务监听地址为 %s\n", res.Config.Listen)
				return err
			})
		},
	})

	var (
		certRef   string
		publicURL string
	)
	setTLSCmd := &cobra.Command{
		Use:   "set-tls <none|self_signed|cert_ref|behind_proxy>",
		Short: "设置订阅服务 TLS 模式（支持 --cert-ref 与 --public-url）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubServerSetTLS(cmd.Context(), args[0], certRef, publicURL)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已设置订阅服务 TLS 模式为 %s（cert_ref=%s, public_url=%s）\n",
					res.Config.TLSMode, res.Config.CertRef, res.Config.PublicURL)
				return err
			})
		},
	}
	setTLSCmd.Flags().StringVar(&certRef, "cert-ref", "", "tls_mode=cert_ref 时引用的托管证书标签")
	setTLSCmd.Flags().StringVar(&publicURL, "public-url", "", "对外可达的公网基础 URL")
	cmd.AddCommand(setTLSCmd)

	return cmd
}

func newSubGitLabCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gitlab",
		Short: "配置并推送订阅至 GitLab 私有仓库",
	}

	var (
		baseURL   string
		projectID string
		branch    string
		token     string
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "保存并启用 GitLab 订阅推送配置",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubGitLabSet(cmd.Context(), state.GitLabConfig{
				BaseURL:   baseURL,
				ProjectID: projectID,
				Branch:    branch,
				Token:     token,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已启用 GitLab 推送（project=%s, branch=%s）\n", res.ProjectID, res.Branch)
				return err
			})
		},
	}
	setCmd.Flags().StringVar(&baseURL, "base-url", "", "GitLab 实例地址（默认 https://gitlab.com）")
	setCmd.Flags().StringVar(&projectID, "project-id", "", "GitLab 项目 ID 或 URL 编码路径")
	setCmd.Flags().StringVar(&branch, "branch", "main", "目标分支")
	setCmd.Flags().StringVar(&token, "token", "", "GitLab Project/Personal Access Token")

	var (
		commitMsg string
		withToken bool
		showQR    bool
	)
	pushCmd := &cobra.Command{
		Use:   "push",
		Short: "渲染并推送当前订阅产物至 GitLab 仓库并输出 Raw 订阅直链",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			out, err := opts.service().SubGitLabPush(cmd.Context(), service.GitLabPushOptions{
				CommitMessage: commitMsg,
				WithToken:     withToken,
				ShowQR:        showQR,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, out, func(w io.Writer) error {
				if out.Result != nil {
					_, _ = fmt.Fprintf(w, "已推送订阅至 GitLab（commit=%s, branch=%s）\n", out.Result.CommitID, out.Result.Branch)
				} else {
					_, _ = fmt.Fprintln(w, "已推送订阅至 GitLab")
				}
				if withToken {
					_, _ = fmt.Fprintln(w, "警告: 以下直链包含 GitLab private_token，请妥善保管勿外泄")
				}
				for _, link := range out.Links {
					_, _ = fmt.Fprintf(w, "  %s: %s\n", link.Path, link.URL)
					if link.QR != "" {
						_, _ = fmt.Fprintf(w, "%s\n", link.QR)
					}
				}
				return nil
			})
		},
	}
	pushCmd.Flags().StringVar(&commitMsg, "message", "chore: update subscriptions", "提交说明")
	pushCmd.Flags().BoolVar(&withToken, "with-token", false, "在 Raw 订阅直链中显式附带 private_token 鉴权参数")
	pushCmd.Flags().BoolVar(&showQR, "qr", false, "为 Raw 订阅直链输出终端二维码")

	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用 GitLab 订阅推送",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.service().SubGitLabDisable(cmd.Context()); err != nil {
				return err
			}
			return writeOutput(cmd, opts, map[string]any{"enabled": false}, func(w io.Writer) error {
				_, err := fmt.Fprintln(w, "已禁用 GitLab 订阅推送")
				return err
			})
		},
	}

	cmd.AddCommand(setCmd, pushCmd, disableCmd)
	return cmd
}

func newSubTelegramCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "telegram",
		Short: "配置并通过 Telegram Bot 推送订阅与告警",
	}

	var (
		botToken string
		chatID   string
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "保存并启用 Telegram Bot 推送配置",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubTelegramSet(cmd.Context(), state.TelegramConfig{
				BotToken: botToken,
				ChatID:   chatID,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已启用 Telegram 推送（chat_id=%s）\n", res.ChatID)
				return err
			})
		},
	}
	setCmd.Flags().StringVar(&botToken, "bot-token", "", "Telegram Bot Token")
	setCmd.Flags().StringVar(&chatID, "chat-id", "", "目标 Chat ID")

	var message string
	pushCmd := &cobra.Command{
		Use:   "push",
		Short: "推送订阅摘要/附件或自定义消息至 Telegram",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SubTelegramPush(cmd.Context(), message)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已推送至 Telegram（message=%v, documents=%d）\n", res.SentMessage, res.DocumentsSent)
				return err
			})
		},
	}
	pushCmd.Flags().StringVar(&message, "message", "", "发送指定文本消息（留空则发送全套订阅摘要与配置文件）")

	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用 Telegram 推送",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.service().SubTelegramDisable(cmd.Context()); err != nil {
				return err
			}
			return writeOutput(cmd, opts, map[string]any{"enabled": false}, func(w io.Writer) error {
				_, err := fmt.Fprintln(w, "已禁用 Telegram 推送")
				return err
			})
		},
	}

	cmd.AddCommand(setCmd, pushCmd, disableCmd)
	return cmd
}

func newSubServerCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "sub-server",
		Short: "启动独立常驻 HTTP/TLS 订阅与自托管规则集守护服务（支持 SIGHUP 热重载）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			reloadCh := make(chan os.Signal, 1)
			signal.Notify(reloadCh, syscall.SIGHUP)
			defer signal.Stop(reloadCh)

			return runSubServer(sigCtx, opts.store(), reloadCh, cmd.ErrOrStderr())
		},
	}
}

func runSubServer(ctx context.Context, store *state.Store, reloadCh <-chan os.Signal, errOut io.Writer) error {
	srv, err := subserver.New(store, cert.NewManager(), subserver.Options{})
	if err != nil {
		return app.SystemError("sub_server_init_failed", fmt.Sprintf("初始化订阅服务失败: %v", err), err)
	}

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case _, ok := <-reloadCh:
				if !ok {
					return
				}
				if rErr := srv.Reload(); rErr != nil {
					_, _ = fmt.Fprintf(errOut, "sub-server reload failed: %v\n", rErr)
				} else {
					_, _ = fmt.Fprintln(errOut, "sub-server reloaded state and certificates")
				}
			}
		}
	}()

	if err := srv.ListenAndServe(ctx); err != nil {
		return app.SystemError("sub_server_run_failed", fmt.Sprintf("订阅服务运行失败: %v", err), err)
	}
	return nil
}
