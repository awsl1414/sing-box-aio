package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

func newProtoCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proto",
		Short: "管理 8 大入站代理协议（启停、参数配置与凭据重置）",
	}
	cmd.AddCommand(newProtoListCommand(opts))
	cmd.AddCommand(newProtoToggleCommand(opts, true))
	cmd.AddCommand(newProtoToggleCommand(opts, false))
	cmd.AddCommand(newProtoSetCommand(opts))
	cmd.AddCommand(newProtoResetUUIDCommand(opts))
	cmd.AddCommand(newProtoCheckSNICommand(opts))
	return cmd
}

func newProtoListCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出全部 8 个注册协议的状态与端口",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().ProtoList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "NAME\tDISPLAY\tGROUP\tSTATUS\tPORT\tCERT\tEXTRA")
				for _, p := range list {
					var extras []string
					if ex := p.PortExtrasLabel(true); ex != "" {
						extras = append(extras, ex)
					}
					if !p.Enabled && !p.Ready && len(p.MissingItems) > 0 {
						extras = append(extras, "待配置: "+p.MissingItems[0])
					} else if p.CompatNote != "" {
						extras = append(extras, p.CompatNote)
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n",
						p.Name, p.DisplayName, p.Group, protoStatusLabel(p), p.Port, p.CertRef, strings.Join(extras, " | "))
				}
				return tw.Flush()
			})
		},
	}
}

func protoStatusLabel(p service.ProtocolSummary) string {
	if p.Enabled {
		return "已启用"
	}
	if p.Ready {
		return "可启用"
	}
	return "待配置"
}

func newProtoToggleCommand(opts *Options, enable bool) *cobra.Command {
	use := "disable <name>"
	short := "禁用指定协议并原子生效"
	action := "禁用协议"
	if enable {
		use = "enable <name>"
		short = "启用指定协议并原子生效"
		action = "启用协议"
	}
	var (
		randomPort bool
		preferCDN  bool
		force      bool
	)
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := opts.service()
			var (
				res *service.ApplyResult
				err error
			)
			if enable {
				if preferCDN && !randomPort {
					return app.UsageError("invalid_flag_combination", "--cdn-port 需要配合 --random-port 使用", nil)
				}
				res, err = svc.ProtoEnable(cmd.Context(), args[0], service.ProtoEnableOptions{
					Force:      force,
					RandomPort: randomPort,
					PreferCDN:  preferCDN,
				})
			} else {
				res, err = svc.ProtoDisable(cmd.Context(), args[0])
			}
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("%s %s", action, args[0]), res)
		},
	}
	if enable {
		cmd.Flags().BoolVar(&randomPort, "random-port", false, "原端口被占用时自动分配随机空闲端口")
		cmd.Flags().BoolVar(&preferCDN, "cdn-port", false, "配合 --random-port 优先挑选 Cloudflare CDN 标准端口")
		cmd.Flags().BoolVar(&force, "force", false, "跳过宿主机实时端口占用检测")
	}
	return cmd
}

func newProtoSetCommand(opts *Options) *cobra.Command {
	var (
		port              int
		sni               string
		uuid              string
		password          string
		path              string
		certRef           string
		obfsType          string
		obfsPassword      string
		obfsMinPacketSize int
		obfsMaxPacketSize int
		bbrProfile        string
		upMbps            int
		downMbps          int
		ipMode            string
		hopIntervalMax    string
		enableTLS         bool
		cdnHost           string
		cdnAddresses      []string
		username          string
		enableQUIC        bool
		stlsPassword      string
		ssMethod          string
		ssPassword        string
		echEnabled        bool
		enableNow         bool
	)

	cmd := &cobra.Command{
		Use:   "set <name>",
		Short: "修改指定协议参数并原子生效",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var req service.ProtoSetOptions
			if f.Changed("port") {
				req.Port = &port
			}
			if f.Changed("sni") {
				req.SNI = &sni
			}
			if f.Changed("uuid") {
				req.UUID = &uuid
			}
			if f.Changed("password") {
				req.Password = &password
			}
			if f.Changed("path") {
				req.Path = &path
			}
			if f.Changed("cert-ref") {
				req.CertRef = &certRef
			}
			if f.Changed("obfs-type") {
				req.ObfsType = &obfsType
			}
			if f.Changed("obfs-password") {
				req.ObfsPassword = &obfsPassword
			}
			if f.Changed("obfs-min-packet-size") {
				req.ObfsMinPacketSize = &obfsMinPacketSize
			}
			if f.Changed("obfs-max-packet-size") {
				req.ObfsMaxPacketSize = &obfsMaxPacketSize
			}
			if f.Changed("bbr-profile") {
				req.BBRProfile = &bbrProfile
			}
			if f.Changed("up-mbps") {
				req.UpMbps = &upMbps
			}
			if f.Changed("down-mbps") {
				req.DownMbps = &downMbps
			}
			if f.Changed("ip-mode") {
				req.IPMode = &ipMode
			}
			if f.Changed("hop-interval-max") {
				req.HopIntervalMax = &hopIntervalMax
			}
			if f.Changed("tls") {
				req.TLS = &enableTLS
			}
			if f.Changed("cdn-host") {
				req.CDNHost = &cdnHost
			}
			if f.Changed("cdn-addresses") {
				addrs := strSliceTrimmed(cdnAddresses)
				req.CDNAddresses = &addrs
			}
			if f.Changed("username") {
				req.Username = &username
			}
			if f.Changed("quic") {
				req.QUIC = &enableQUIC
			}
			if f.Changed("stls-password") {
				req.STLSPassword = &stlsPassword
			}
			if f.Changed("ss-method") {
				req.SSMethod = &ssMethod
			}
			if f.Changed("ss-password") {
				req.SSPassword = &ssPassword
			}
			if f.Changed("ech-enabled") {
				req.ECHEnabled = &echEnabled
			}
			req.Enable = enableNow

			res, err := opts.service().ProtoSet(cmd.Context(), args[0], req)
			if err != nil {
				return err
			}
			action := fmt.Sprintf("更新协议 %s", args[0])
			if enableNow {
				action = fmt.Sprintf("配置并启用协议 %s", args[0])
			}
			return writeApplyResult(cmd, opts, action, res)
		},
	}

	f := cmd.Flags()
	f.IntVar(&port, "port", 0, "监听端口")
	f.StringVar(&sni, "sni", "", "伪装 SNI（vless_reality / shadowtls_ss2022）")
	f.StringVar(&uuid, "uuid", "", "UUID 凭据")
	f.StringVar(&password, "password", "", "密码凭据")
	f.StringVar(&path, "path", "", "传输路径（vmess_ws / vless_httpupgrade_ech）")
	f.StringVar(&certRef, "cert-ref", "", "绑定证书引用标签")
	f.StringVar(&obfsType, "obfs-type", "", "Hysteria2 混淆类型（无混淆留空 / salamander / gecko 仅 sing-box 1.14+）")
	f.StringVar(&obfsPassword, "obfs-password", "", "Hysteria2 混淆密码")
	f.IntVar(&obfsMinPacketSize, "obfs-min-packet-size", 0, "Hysteria2 gecko 最小包长")
	f.IntVar(&obfsMaxPacketSize, "obfs-max-packet-size", 0, "Hysteria2 gecko 最大包长")
	f.StringVar(&bbrProfile, "bbr-profile", "", "Hysteria2 BBR 策略（standard / conservative / aggressive）")
	f.IntVar(&upMbps, "up-mbps", 0, "Hysteria2 Brutal 上行带宽 Mbps（0 关闭并恢复 bbr_profile）")
	f.IntVar(&downMbps, "down-mbps", 0, "Hysteria2 Brutal 下行带宽 Mbps（0 关闭并恢复 bbr_profile）")
	f.StringVar(&ipMode, "ip-mode", "", "直连协议输出栈覆写（空 / v4 / v6 / both）")
	f.StringVar(&hopIntervalMax, "hop-interval-max", "", "Hysteria2 端口跳跃最大间隔（如 60s）")
	f.BoolVar(&enableTLS, "tls", false, "VMess-WS 是否启用 TLS")
	f.StringVar(&cdnHost, "cdn-host", "", "CDN Host / SNI 覆写")
	f.StringSliceVar(&cdnAddresses, "cdn-addresses", nil, "CDN 优选地址列表（逗号分隔或重复传入，传空清空）")
	f.StringVar(&username, "username", "", "NaiveProxy 用户名")
	f.BoolVar(&enableQUIC, "quic", false, "NaiveProxy 是否启用 QUIC")
	f.StringVar(&stlsPassword, "stls-password", "", "ShadowTLS v3 密码")
	f.StringVar(&ssMethod, "ss-method", "", "Shadowsocks 2022 加密方法")
	f.StringVar(&ssPassword, "ss-password", "", "Shadowsocks 2022 密码")
	f.BoolVar(&echEnabled, "ech-enabled", false, "VLESS-HTTPUpgrade 是否启用 ECH")
	f.BoolVar(&enableNow, "enable", false, "参数校验通过后一步启用并生效")
	return cmd
}

func newProtoResetUUIDCommand(opts *Options) *cobra.Command {
	var protoName string
	cmd := &cobra.Command{
		Use:   "reset-uuid",
		Short: "重置单个或全部协议的 UUID/密钥/密码凭据并原子生效",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc := opts.service()
			if strings.TrimSpace(protoName) != "" {
				res, err := svc.ProtoResetUUID(cmd.Context(), protoName)
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, res, func(w io.Writer) error {
					_, err := fmt.Fprintf(w, "已重置协议 %s 的凭据\n", res.Protocol)
					return err
				})
			}
			res, err := svc.ProtoResetAll(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已重置全部协议凭据 (%d): %s\n", len(res.Protocols), strings.Join(res.Protocols, ", "))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&protoName, "proto", "", "仅重置指定协议凭据")
	return cmd
}

func newProtoCheckSNICommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check-sni [domain...]",
		Short: "只读实测候选域名对 Reality 的支持情况（TLS 1.3 + h2 + 延迟排名）",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			results, err := opts.service().CheckRealitySNI(cmd.Context(), args)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, results, func(w io.Writer) error {
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "域名\t结论\tTLS\tALPN\t延迟(ms)\t说明")
				fastestOK := ""
				for _, r := range results {
					verdict := "不合格"
					if r.OK {
						verdict = "推荐"
						if fastestOK == "" {
							fastestOK = r.Host
						}
					}
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n",
						r.Host, verdict, emptyDash(r.TLSVersion), emptyDash(r.ALPN), r.HandshakeMS, emptyDash(r.Note))
				}
				if err := tw.Flush(); err != nil {
					return err
				}
				if fastestOK != "" {
					_, _ = fmt.Fprintf(w, "\n推荐应用命令：\n  sudo sbaio proto set vless_reality --sni %s\n", fastestOK)
				} else {
					_, _ = fmt.Fprintln(w, "\n提示：未发现满足 TLSv1.3 + h2 的合格域名，可传入其他海外域名重试（如 sbaio proto check-sni www.nvidia.com）。")
				}
				return nil
			})
		},
	}
	return markPrivilegeNone(cmd)
}

func newPortCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "port",
		Short: "管理协议监听端口与 UDP 多端口跳跃/复用",
	}
	cmd.AddCommand(newPortSetCommand(opts))
	cmd.AddCommand(newPortHopCommand(opts))
	return cmd
}

func newPortSetCommand(opts *Options) *cobra.Command {
	var (
		randomPort bool
		preferCDN  bool
		force      bool
	)
	cmd := &cobra.Command{
		Use:   "set <proto> [port]",
		Short: "修改指定协议监听端口并联动防火墙生效（支持 --random 与 --cdn-port）",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
				return app.UsageError("invalid_args", err.Error(), err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			proto := args[0]
			if randomPort {
				if len(args) > 1 {
					return app.UsageError("conflicting_args", "使用 --random 时不能同时指定端口号", nil)
				}
				if force {
					return app.UsageError("invalid_flag_combination", "--force 不能与 --random 同时使用", nil)
				}
				res, err := opts.service().PortSetRandom(cmd.Context(), proto, preferCDN)
				if err != nil {
					return err
				}
				return writeOutput(cmd, opts, res, func(w io.Writer) error {
					if res.Apply != nil {
						fwState := "未同步"
						if res.Apply.FirewallSynced {
							fwState = "已同步"
						}
						if _, err := fmt.Fprintf(w, "设置随机端口 %s -> %d 已生效（配置=%s, 重载=%s, 防火墙=%s）\n",
							res.Protocol, res.Port, res.Apply.ConfigPath, res.Apply.ReloadAction, fwState); err != nil {
							return err
						}
						for _, warn := range res.Apply.Warnings {
							if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
								return err
							}
						}
					} else {
						if _, err := fmt.Fprintf(w, "设置随机端口 %s -> %d 完成\n", res.Protocol, res.Port); err != nil {
							return err
						}
					}
					for _, warn := range res.Warnings {
						if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
							return err
						}
					}
					return nil
				})
			}
			if preferCDN {
				return app.UsageError("invalid_flag_combination", "--cdn-port 需要配合 --random 使用", nil)
			}
			if len(args) < 2 {
				return app.UsageError("missing_port", "请指定端口号，或使用 --random 自动分配空闲端口", nil)
			}
			port, err := strconv.Atoi(args[1])
			if err != nil {
				return app.UsageError("invalid_port", fmt.Sprintf("端口号必须是整数: %q", args[1]), err)
			}
			res, err := opts.service().PortSet(cmd.Context(), proto, port, service.PortSetOptions{Force: force})
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("设置端口 %s -> %d", proto, port), res)
		},
	}
	cmd.Flags().BoolVar(&randomPort, "random", false, "自动分配未被占用的随机空闲端口")
	cmd.Flags().BoolVar(&preferCDN, "cdn-port", false, "配合 --random 优先从 Cloudflare CDN 标准端口池挑选")
	cmd.Flags().BoolVar(&force, "force", false, "跳过宿主机实时端口占用检测")
	return cmd
}

func newPortHopCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hop",
		Short: "管理 Hysteria2 UDP 跳跃端口段或 TUIC-v5 复用端口",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "add <proto> <port-or-range>",
		Short: "添加 UDP 跳跃端口/区间或复用端口",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().PortHopAdd(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("添加跳跃端口 %s %s", args[0], args[1]), res)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:     "del <proto> <port-or-range>",
		Aliases: []string{"rm", "delete"},
		Short:   "移除 UDP 跳跃端口/区间或复用端口",
		Args:    exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().PortHopDel(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("移除跳跃端口 %s %s", args[0], args[1]), res)
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "list <proto>",
		Short: "列出指定协议的 UDP 跳跃/复用端口",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().PortHopList(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "协议: %s (主端口: %d)\n", res.Protocol, res.TargetPort)
				if label := service.FormatProtocolPortExtras(res.HopPorts, res.ExtraPorts, false); label != "" {
					_, _ = fmt.Fprintln(w, label)
				} else {
					_, _ = fmt.Fprintln(w, "（无跳跃/复用端口）")
				}
				return nil
			})
		},
	})
	return cmd
}
