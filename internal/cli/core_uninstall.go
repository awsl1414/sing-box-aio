package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

func newCoreCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "core",
		Short: "管理 sing-box 内核版本、服务生命周期、校验、日志与 Control API",
	}
	cmd.AddCommand(newCoreInstallUpgradeCommand(opts, false))
	cmd.AddCommand(newCoreInstallUpgradeCommand(opts, true))
	cmd.AddCommand(newCoreServiceActionCommand(opts, "start"))
	cmd.AddCommand(newCoreServiceActionCommand(opts, "stop"))
	cmd.AddCommand(newCoreServiceActionCommand(opts, "restart"))
	cmd.AddCommand(newCoreReloadCommand(opts))
	cmd.AddCommand(newCoreCheckCommand(opts))
	cmd.AddCommand(newCoreSyncFirewallCommand(opts))
	cmd.AddCommand(newCoreLogsCommand(opts))
	cmd.AddCommand(newCoreAPICommand(opts))
	return cmd
}

func newCoreInstallUpgradeCommand(opts *Options, upgrade bool) *cobra.Command {
	var (
		version string
		beta    bool
	)
	use := "install"
	short := "安装或切换指定版本 sing-box 内核"
	label := "安装"
	if upgrade {
		use = "upgrade"
		short = "升级 sing-box 内核并在运行中自动重启探活"
		label = "升级"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := core.InstallOptions{Version: version, Beta: beta}
			svc := opts.service()
			var (
				res *service.CoreInstallResult
				err error
			)
			if upgrade {
				res, err = svc.CoreUpgrade(cmd.Context(), req)
			} else {
				res, err = svc.CoreInstall(cmd.Context(), req)
			}
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				ver := ""
				path := ""
				if res.Install != nil {
					ver = res.Install.Version
					path = res.Install.BinaryPath
				}
				_, err := fmt.Fprintf(w, "内核%s完成（version=%s, path=%s, restarted=%v）\n", label, ver, path, res.Restarted)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&version, "version", "", "目标内核版本")
	cmd.Flags().BoolVar(&beta, "beta", false, "使用最新测试版")
	return cmd
}

func newCoreServiceActionCommand(opts *Options, action string) *cobra.Command {
	var short string
	switch action {
	case "start":
		short = "启动 sing-box 服务"
	case "stop":
		short = "停止 sing-box 服务"
	default:
		short = "重启 sing-box 服务"
	}
	return &cobra.Command{
		Use:   action,
		Short: short,
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := opts.service()
			var (
				res any
				err error
			)
			switch action {
			case "start":
				res, err = svc.CoreStart(cmd.Context())
			case "stop":
				res, err = svc.CoreStop(cmd.Context())
			default:
				res, err = svc.CoreRestart(cmd.Context())
			}
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "sing-box %s 完成\n", action)
				return err
			})
		},
	}
}

func newCoreReloadCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "reload",
		Short: "优先通过 Control API 热重载 sing-box 配置（失败回退服务 reload）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CoreReload(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "sing-box 重载完成（action=%s）\n", res.Action)
				return err
			})
		},
	}
}

func newCoreCheckCommand(opts *Options) *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "执行 sing-box 静态配置校验",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedPath := strings.TrimSpace(configPath)
			if resolvedPath == "" {
				if st, err := opts.store().Load(); err == nil && strings.TrimSpace(st.Core.ConfigPath) != "" {
					resolvedPath = strings.TrimSpace(st.Core.ConfigPath)
				} else {
					resolvedPath = service.DefaultConfigPath
				}
			}
			if err := opts.service().CoreCheck(cmd.Context(), resolvedPath); err != nil {
				return err
			}
			return writeOutput(cmd, opts, map[string]any{"valid": true, "config_path": resolvedPath}, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "配置校验通过 (%s)\n", resolvedPath)
				return err
			})
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "指定待校验配置文件路径")
	return cmd
}

func newCoreSyncFirewallCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "sync-firewall",
		Short: "按当前 state.json 同步自有防火墙规则（不重载或重启 sing-box）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().SyncFirewall(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				if !res.Synced {
					_, err := fmt.Fprintln(w, "未检测到可托管防火墙后端，已跳过规则同步")
					return err
				}
				if _, err := fmt.Fprintf(w, "防火墙规则同步完成（backend=%s, 放行=%d, UDP跳跃=%d）\n", res.Backend, res.AllowCount, res.UDPHopCount); err != nil {
					return err
				}
				for _, warn := range res.Warnings {
					if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
						return err
					}
				}
				return nil
			})
		},
	}
}

func newCoreLogsCommand(opts *Options) *cobra.Command {
	var (
		lines  int
		follow bool
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "查看 sing-box 服务运行日志",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if follow && opts.JSON {
				return app.UsageError("invalid_flag_combination", "--follow 不能与 --json 同时使用", nil)
			}
			if follow {
				return opts.service().StreamCoreLogs(cmd.Context(), lines, cmd.OutOrStdout(), cmd.ErrOrStderr())
			}
			out, err := opts.service().CoreLogs(cmd.Context(), lines)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, map[string]any{"logs": out}, func(w io.Writer) error {
				_, err := fmt.Fprint(w, out)
				if err == nil && len(out) > 0 && out[len(out)-1] != '\n' {
					_, err = fmt.Fprintln(w)
				}
				return err
			})
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "显示末尾日志行数")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "实时追踪日志输出")
	return cmd
}

func newCoreAPICommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "api",
		Short: "管理 sing-box 原生 Control API 与 Web Dashboard",
	}

	var (
		listen    string
		secret    string
		dashboard bool
	)
	enableCmd := &cobra.Command{
		Use:   "enable",
		Short: "启用原生 Control API（可选开启 Web Dashboard）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := service.CoreAPIEnableOptions{
				Listen: listen,
				Secret: secret,
			}
			if cmd.Flags().Changed("dashboard") {
				req.DashboardEnabled = &dashboard
			}
			res, err := opts.service().CoreAPIEnable(cmd.Context(), req)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "启用 Control API", res)
		},
	}
	enableCmd.Flags().StringVar(&listen, "listen", "", "API 监听地址（默认 127.0.0.1:9090）")
	enableCmd.Flags().StringVar(&secret, "secret", "", "API 鉴权密钥（留空自动生成）")
	enableCmd.Flags().BoolVar(&dashboard, "dashboard", false, "同时启用 Web Dashboard")

	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用原生 Control API",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().CoreAPIDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "禁用 Control API", res)
		},
	}

	dashCmd := &cobra.Command{
		Use:   "dashboard",
		Short: "查看 Control API 与 Web Dashboard 接入信息",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := opts.service().CoreDashboardInfo(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, info, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "管理接口 (Control API): %s | Web 面板: %s | 监听: %s\n",
					boolEnabledLabel(info.Enabled), boolEnabledLabel(info.DashboardEnabled), info.Listen)
				if info.BaseURL != "" {
					_, _ = fmt.Fprintf(w, "API URL: %s\n", info.BaseURL)
				}
				if info.UIURL != "" {
					_, _ = fmt.Fprintf(w, "UI URL:  %s\n", info.UIURL)
				}
				return nil
			})
		},
	}

	cmd.AddCommand(enableCmd, disableCmd, dashCmd)
	return cmd
}

func newUninstallCommand(opts *Options) *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "卸载托管服务、定时任务与专属防火墙规则（默认保留状态与证书）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !opts.Yes {
				if !opts.IsTTY() {
					return app.UsageError(
						"confirmation_required",
						"卸载属于危险操作，非交互环境下请显式传入 --yes / -y 确认",
						nil,
					)
				}
				prompt := "确认卸载 sing-box-aio 托管服务与防火墙规则？[y/N]: "
				if purge {
					prompt = "确认彻底卸载并删除 state.json、证书与缓存目录？[y/N]: "
				}
				_, _ = fmt.Fprint(cmd.ErrOrStderr(), prompt)
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				ans := strings.ToLower(strings.TrimSpace(line))
				if ans != "y" && ans != "yes" {
					return writeOutput(cmd, opts, map[string]any{"cancelled": true}, func(w io.Writer) error {
						_, err := fmt.Fprintln(w, "已取消卸载")
						return err
					})
				}
			}

			res, err := opts.service().Uninstall(cmd.Context(), service.UninstallOptions{Purge: purge})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "卸载完成（purge=%v, 防火墙清理=%v）\n", res.Purge, res.FirewallCleaned)
				if len(res.ServicesRemoved) > 0 {
					_, _ = fmt.Fprintf(w, "  已移除服务: %s\n", strings.Join(res.ServicesRemoved, ", "))
				}
				if len(res.Preserved) > 0 {
					_, _ = fmt.Fprintf(w, "  已保留路径: %s\n", strings.Join(res.Preserved, ", "))
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "彻底删除 state.json、托管证书目录与规则集缓存目录")
	return cmd
}
