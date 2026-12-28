package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newTunnelCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tunnel",
		Short: "管理原生内置 Cloudflare Tunnel（cloudflared inbound）",
	}
	cfCmd := &cobra.Command{
		Use:   "cloudflared",
		Short: "配置或启停原生 cloudflared 固定隧道",
	}

	var (
		token        string
		domain       string
		proto        string
		postQuantum  bool
		cdnAddresses []string
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "更新 cloudflared 固定隧道参数并原子生效",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var req service.CloudflaredSetOptions
			if f.Changed("token") {
				req.Token = &token
			}
			if f.Changed("domain") {
				req.Domain = &domain
			}
			if f.Changed("protocol") {
				req.Protocol = &proto
			}
			if f.Changed("post-quantum") {
				req.PostQuantum = &postQuantum
			}
			if f.Changed("cdn-addresses") {
				addrs := strSliceTrimmed(cdnAddresses)
				req.CDNAddresses = &addrs
			}
			res, err := opts.service().TunnelCloudflaredSet(cmd.Context(), req)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "更新 cloudflared 隧道参数", res)
		},
	}
	setCmd.Flags().StringVar(&token, "token", "", "Cloudflare Tunnel Token")
	setCmd.Flags().StringVar(&domain, "domain", "", "隧道绑定域名")
	setCmd.Flags().StringVar(&proto, "protocol", "", "隧道传输协议（auto / quic / http2）")
	setCmd.Flags().BoolVar(&postQuantum, "post-quantum", true, "启用抗量子加密")
	setCmd.Flags().StringSliceVar(&cdnAddresses, "cdn-addresses", nil, "CDN 优选地址列表（逗号分隔或重复传入，传空清空）")

	enableCmd := &cobra.Command{
		Use:   "enable",
		Short: "启用原生 cloudflared 固定隧道",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().TunnelCloudflaredEnable(cmd.Context())
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "启用 cloudflared 隧道", res)
		},
	}
	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用原生 cloudflared 固定隧道",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().TunnelCloudflaredDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "禁用 cloudflared 隧道", res)
		},
	}

	cfCmd.AddCommand(setCmd, enableCmd, disableCmd)
	cmd.AddCommand(cfCmd)
	return cmd
}

func newRouteCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "route",
		Short: "管理双端分流预设、规则集缓存、WARP、外部出口与 IP 策略",
	}
	cmd.AddCommand(newRoutePresetCommand(opts))
	cmd.AddCommand(newRouteRulesetCommand(opts))
	cmd.AddCommand(newRouteServerRuleCommand(opts))
	cmd.AddCommand(newRouteCustomRuleCommand(opts))
	cmd.AddCommand(newRouteClientOptCommand(opts))
	cmd.AddCommand(newRouteWARPCommand(opts))
	cmd.AddCommand(newRouteOutboundCommand(opts))
	cmd.AddCommand(newRouteIPStrategyCommand(opts))
	cmd.AddCommand(newRouteNAT64Command(opts))
	return cmd
}

func newRoutePresetCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "preset",
		Short: "查看或切换客户端分流预设",
	}
	cmd.AddCommand(markPrivilegeNone(&cobra.Command{
		Use:   "list",
		Short: "列出全部客户端分流预设",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list := opts.service().RoutePresetList()
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "PRESET\tDESCRIPTION")
				for _, p := range list {
					_, _ = fmt.Fprintf(tw, "%s\t%s\n", p.Name, p.Description)
				}
				return tw.Flush()
			})
		},
	}))
	cmd.AddCommand(&cobra.Command{
		Use:   "set <minimal|balanced|full>",
		Short: "切换客户端分流预设并刷新订阅缓存",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RoutePresetSet(cmd.Context(), service.RoutePresetSetOptions{Preset: args[0]})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已切换分流预设为 %s（block_ads=%v, final=%s）\n",
					res.Profile.Preset, res.Profile.BlockAds, res.Profile.FinalPolicy)
				return err
			})
		},
	})
	return cmd
}

func newRouteRulesetCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ruleset",
		Short: "管理双核同源规则集源、镜像加速、本地缓存同步与定时任务",
	}

	var (
		provider           string
		mirror             string
		customMirrorPrefix string
		srsTemplate        string
		mrsTemplate        string
		cacheDir           string
	)
	provCmd := &cobra.Command{
		Use:   "provider",
		Short: "配置规则集源与镜像加速",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var req service.RulesetProviderOptions
			if f.Changed("provider") {
				req.Provider = &provider
			}
			if f.Changed("mirror") {
				req.Mirror = &mirror
			}
			if f.Changed("custom-mirror-prefix") {
				req.CustomMirrorPrefix = &customMirrorPrefix
			}
			if f.Changed("srs-template") {
				req.SRSTemplate = &srsTemplate
			}
			if f.Changed("mrs-template") {
				req.MRSTemplate = &mrsTemplate
			}
			if f.Changed("cache-dir") {
				req.CacheDir = &cacheDir
			}
			res, err := opts.service().RouteRulesetSetProvider(cmd.Context(), req)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "更新规则集源配置", res)
		},
	}
	provCmd.Flags().StringVar(&provider, "provider", "", "规则集源（dustinwin / metacubex / custom）")
	provCmd.Flags().StringVar(&mirror, "mirror", "", "镜像加速（github / jsdelivr / self-hosted / custom_url）")
	provCmd.Flags().StringVar(&customMirrorPrefix, "custom-mirror-prefix", "", "自定义镜像前缀 URL")
	provCmd.Flags().StringVar(&srsTemplate, "srs-template", "", "自定义 .srs URL 模板（含 {tag}）")
	provCmd.Flags().StringVar(&mrsTemplate, "mrs-template", "", "自定义 .mrs URL 模板（含 {tag}）")
	provCmd.Flags().StringVar(&cacheDir, "cache-dir", "", "本地规则集缓存目录")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出当前规则集解析地址与本地缓存状态",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteRulesetList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "源: %s | 镜像: %s | 缓存目录: %s\n", res.Config.Provider, res.Config.Mirror, res.Config.CacheDir)
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "NAME\tKIND\tSRS_CACHED\tMRS_CACHED")
				for _, item := range res.Items {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%v\t%v\n", item.Name, item.Kind, item.SRSCached, item.MRSCached)
				}
				return tw.Flush()
			})
		},
	}

	var forceSync bool
	syncCmd := &cobra.Command{
		Use:   "sync",
		Short: "增量同步本地规则集缓存",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteRulesetSync(cmd.Context(), routing.SyncOptions{Force: forceSync})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				r := res.Report
				if r == nil {
					_, err := fmt.Fprintln(w, "规则集同步完成")
					return err
				}
				_, err := fmt.Fprintf(w, "规则集同步完成（总计=%d, 更新=%d, 未变更=%d, 失败=%d, 已应用=%v）\n",
					r.Total, r.Updated, r.NotModified, r.Failed, res.Applied)
				return err
			})
		},
	}
	syncCmd.Flags().BoolVar(&forceSync, "force", false, "强制重新下载忽略 ETag/SHA256")

	schedCmd := &cobra.Command{
		Use:   "schedule",
		Short: "管理规则集定时自动刷新任务",
	}
	var interval string
	schedSetCmd := &cobra.Command{
		Use:   "set",
		Short: "设置规则集自动刷新周期",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(interval) == "" {
				return app.UsageError("missing_interval", "必须通过 --interval 指定定时周期", nil)
			}
			res, err := opts.service().RouteRulesetScheduleSet(cmd.Context(), interval)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已设置规则集定时刷新：%s（后端=%s）\n", res.Interval, res.Backend)
				return err
			})
		},
	}
	schedSetCmd.Flags().StringVar(&interval, "interval", "", "刷新周期（如 12h、24h、1d）")

	schedDisableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用规则集定时刷新任务",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteRulesetScheduleDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "已禁用规则集定时刷新（后端=%s）\n", res.Backend)
				return err
			})
		},
	}
	schedCmd.AddCommand(schedSetCmd, schedDisableCmd)

	cmd.AddCommand(provCmd, listCmd, syncCmd, schedCmd)
	return cmd
}

func newRouteServerRuleCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server-rule",
		Short: "管理服务端出站分流规则",
	}

	var (
		id       string
		name     string
		outbound string
		rulesets []string
		domains  []string
		ipCIDRs  []string
		enabled  bool
	)
	addCmd := &cobra.Command{
		Use:   "add",
		Short: "添加或更新服务端出站分流规则",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteServerRuleAdd(cmd.Context(), state.ServerRule{
				ID:       id,
				Name:     name,
				Outbound: outbound,
				RuleSets: strSliceTrimmed(rulesets),
				Domains:  strSliceTrimmed(domains),
				IPCIDRs:  strSliceTrimmed(ipCIDRs),
				Enabled:  enabled,
			})
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("添加服务端规则 %s", id), res)
		},
	}
	addCmd.Flags().StringVar(&id, "id", "", "规则 ID")
	addCmd.Flags().StringVar(&name, "name", "", "规则名称")
	addCmd.Flags().StringVar(&outbound, "outbound", "", "目标出站标签（direct / warp / block / 自定义出口）")
	addCmd.Flags().StringSliceVar(&rulesets, "ruleset", nil, "逻辑规则集标签（逗号分隔或重复）")
	addCmd.Flags().StringSliceVar(&domains, "domain", nil, "匹配域名列表")
	addCmd.Flags().StringSliceVar(&ipCIDRs, "ip-cidr", nil, "匹配 IP CIDR 列表")
	addCmd.Flags().BoolVar(&enabled, "enabled", true, "是否启用规则")

	delCmd := &cobra.Command{
		Use:     "del <id>",
		Aliases: []string{"rm", "delete"},
		Short:   "删除服务端出站分流规则",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteServerRuleDel(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("删除服务端规则 %s", args[0]), res)
		},
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出服务端出站分流规则",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().RouteServerRuleList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				if len(list) == 0 {
					_, err := fmt.Fprintln(w, "（无服务端分流规则）")
					return err
				}
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "ID\tNAME\tOUTBOUND\tENABLED\tRULESETS\tDOMAINS\tIP_CIDRS")
				for _, r := range list {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\t%s\t%s\n",
						r.ID, r.Name, r.Outbound, r.Enabled,
						strings.Join(r.RuleSets, ","), strings.Join(r.Domains, ","), strings.Join(r.IPCIDRs, ","))
				}
				return tw.Flush()
			})
		},
	}

	moveCmd := &cobra.Command{
		Use:   "move <id> <index>",
		Short: "调整服务端出站分流规则优先级位置",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			idx, err := strconv.Atoi(args[1])
			if err != nil {
				return app.UsageError("invalid_index", fmt.Sprintf("索引必须是整数: %q", args[1]), err)
			}
			res, err := opts.service().RouteServerRuleMove(cmd.Context(), args[0], idx)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("移动服务端规则 %s -> %d", args[0], idx), res)
		},
	}

	cmd.AddCommand(addCmd, delCmd, listCmd, moveCmd)
	return cmd
}

func newRouteCustomRuleCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "custom-rule",
		Short: "管理高优先级用户自定义规则（支持 --scope server|client|both）",
	}

	var (
		id       string
		name     string
		scope    string
		outbound string
		rulesets []string
		domains  []string
		ipCIDRs  []string
		enabled  bool
	)
	addCmd := &cobra.Command{
		Use:   "add",
		Short: "添加或更新用户自定义规则",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteCustomRuleAdd(cmd.Context(), state.CustomRule{
				ID:       id,
				Name:     name,
				Scope:    scope,
				Outbound: outbound,
				RuleSets: strSliceTrimmed(rulesets),
				Domains:  strSliceTrimmed(domains),
				IPCIDRs:  strSliceTrimmed(ipCIDRs),
				Enabled:  enabled,
			})
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("添加自定义规则 %s (scope=%s)", id, scope), res)
		},
	}
	addCmd.Flags().StringVar(&id, "id", "", "规则 ID")
	addCmd.Flags().StringVar(&name, "name", "", "规则名称")
	addCmd.Flags().StringVar(&scope, "scope", "both", "作用域（server / client / both）")
	addCmd.Flags().StringVar(&outbound, "outbound", "", "目标出站标签")
	addCmd.Flags().StringSliceVar(&rulesets, "ruleset", nil, "逻辑规则集标签")
	addCmd.Flags().StringSliceVar(&domains, "domain", nil, "匹配域名列表")
	addCmd.Flags().StringSliceVar(&ipCIDRs, "ip-cidr", nil, "匹配 IP CIDR 列表")
	addCmd.Flags().BoolVar(&enabled, "enabled", true, "是否启用规则")

	delCmd := &cobra.Command{
		Use:     "del <id>",
		Aliases: []string{"rm", "delete"},
		Short:   "删除用户自定义规则",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteCustomRuleDel(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("删除自定义规则 %s", args[0]), res)
		},
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出用户自定义规则",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().RouteCustomRuleList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				if len(list) == 0 {
					_, err := fmt.Fprintln(w, "（无自定义规则）")
					return err
				}
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "ID\tNAME\tSCOPE\tOUTBOUND\tENABLED\tDOMAINS\tRULESETS")
				for _, r := range list {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%v\t%s\t%s\n",
						r.ID, r.Name, r.Scope, r.Outbound, r.Enabled,
						strings.Join(r.Domains, ","), strings.Join(r.RuleSets, ","))
				}
				return tw.Flush()
			})
		},
	}

	moveCmd := &cobra.Command{
		Use:   "move <id> <index>",
		Short: "调整用户自定义规则优先级位置",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			idx, err := strconv.Atoi(args[1])
			if err != nil {
				return app.UsageError("invalid_index", fmt.Sprintf("索引必须是整数: %q", args[1]), err)
			}
			res, err := opts.service().RouteCustomRuleMove(cmd.Context(), args[0], idx)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("移动自定义规则 %s -> %d", args[0], idx), res)
		},
	}

	cmd.AddCommand(addCmd, delCmd, listCmd, moveCmd)
	return cmd
}

type routeClientOptSetOutput struct {
	Profile  *state.ClientProfile         `json:"profile,omitempty"`
	Network  *service.ServerNetworkResult `json:"network,omitempty"`
	Warnings []string                     `json:"warnings,omitempty"`
}

func newRouteClientOptCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "client-opt",
		Short: "管理客户端分流独立开关",
	}

	var (
		blockAds     bool
		finalPolicy  string
		outputIPMode string
		clientIPv6   string
		applyNow     bool
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "设置去广告开关、默认兜底策略、双栈输出模式与客户端 IPv6 模式",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			svc := opts.service()
			hasProfile := f.Changed("block-ads") || f.Changed("final")
			hasNetwork := f.Changed("output-ip-mode") || f.Changed("client-ipv6")

			if !hasProfile && !hasNetwork {
				return app.UsageError("missing_flags", "请至少指定一个选项（--block-ads / --final / --output-ip-mode / --client-ipv6）", nil)
			}

			var (
				profRes *service.RouteProfileResult
				netRes  *service.ServerNetworkResult
				err     error
			)
			if hasProfile {
				var req service.RouteClientOptOptions
				if f.Changed("block-ads") {
					req.BlockAds = &blockAds
				}
				if f.Changed("final") {
					req.FinalPolicy = &finalPolicy
				}
				profRes, err = svc.RouteClientOptSet(cmd.Context(), req)
				if err != nil {
					return err
				}
			}
			if hasNetwork || applyNow {
				var netReq service.ServerNetworkOptions
				if f.Changed("output-ip-mode") {
					norm := state.NormalizeOutputIPMode(outputIPMode)
					if norm == "" {
						return app.UsageError("invalid_output_ip_mode", fmt.Sprintf("不支持的 --output-ip-mode 值 %q（支持 auto / v4 / v6 / both）", outputIPMode), nil)
					}
					netReq.OutputIPMode = &norm
				}
				if f.Changed("client-ipv6") {
					norm := state.NormalizeClientIPv6Mode(clientIPv6)
					if strings.TrimSpace(clientIPv6) == "" || norm == "" {
						return app.UsageError("invalid_client_ipv6", fmt.Sprintf("不支持的 --client-ipv6 值 %q（支持 auto / true / false）", clientIPv6), nil)
					}
					netReq.ClientIPv6 = &norm
				}
				netReq.Apply = applyNow
				netRes, err = svc.ServerNetworkSet(cmd.Context(), netReq)
				if err != nil {
					return err
				}
			}

			out := routeClientOptSetOutput{}
			if profRes != nil {
				p := profRes.Profile
				out.Profile = &p
				out.Warnings = append(out.Warnings, profRes.Warnings...)
			}
			if netRes != nil {
				out.Network = netRes
				out.Warnings = append(out.Warnings, netRes.Warnings...)
			}

			return writeOutput(cmd, opts, out, func(w io.Writer) error {
				switch {
				case out.Profile != nil && out.Network != nil:
					_, err := fmt.Fprintf(w, "客户端选项已更新（preset=%s, block_ads=%v, final=%s, output_ip_mode=%s, client_ipv6=%s）\n",
						out.Profile.Preset, out.Profile.BlockAds, out.Profile.FinalPolicy,
						out.Network.OutputIPMode, out.Network.ClientIPv6)
					if err != nil {
						return err
					}
				case out.Network != nil:
					_, err := fmt.Fprintf(w, "客户端网络选项已更新（output_ip_mode=%s, client_ipv6=%s）\n",
						out.Network.OutputIPMode, out.Network.ClientIPv6)
					if err != nil {
						return err
					}
				case out.Profile != nil:
					_, err := fmt.Fprintf(w, "客户端分流选项已更新（preset=%s, block_ads=%v, final=%s）\n",
						out.Profile.Preset, out.Profile.BlockAds, out.Profile.FinalPolicy)
					if err != nil {
						return err
					}
				}
				for _, warn := range out.Warnings {
					if _, err := fmt.Fprintf(w, "警告: %s\n", warn); err != nil {
						return err
					}
				}
				return nil
			})
		},
	}
	setCmd.Flags().BoolVar(&blockAds, "block-ads", false, "是否拦截广告")
	setCmd.Flags().StringVar(&finalPolicy, "final", "", "兜底策略（proxy / direct）")
	setCmd.Flags().StringVar(&outputIPMode, "output-ip-mode", "", "双栈节点输出模式（auto / v4 / v6 / both）")
	setCmd.Flags().StringVar(&clientIPv6, "client-ipv6", "", "客户端配置 IPv6 模式（auto / true / false）")
	setCmd.Flags().BoolVar(&applyNow, "apply", false, "同时触发服务端原子 Apply")
	cmd.AddCommand(setCmd)
	return cmd
}

func newRouteWARPCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "warp",
		Short: "管理 Cloudflare WARP WireGuard 出口",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "register",
		Short: "原生自动注册 Cloudflare WARP 设备凭据并原子生效",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteWARPRegister(cmd.Context(), routing.WARPRegisterOptions{})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "WARP 注册成功（v4=%s, v6=%s, endpoint=%s）\n", res.LocalV4, res.LocalV6, res.Endpoint)
				return err
			})
		},
	})

	var (
		privKey  string
		localV4  string
		localV6  string
		endpoint string
		reserved string
	)
	importCmd := &cobra.Command{
		Use:   "import",
		Short: "导入自有/WARP+ WireGuard 凭据并原子生效",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			resv, err := parseReservedTriplet(reserved)
			if err != nil {
				return app.UsageError("invalid_reserved", err.Error(), err)
			}
			res, err := opts.service().RouteWARPImport(cmd.Context(), service.WARPImportOptions{
				PrivateKey: privKey,
				LocalV4:    localV4,
				LocalV6:    localV6,
				Endpoint:   endpoint,
				Reserved:   resv,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, err := fmt.Fprintf(w, "WARP 凭据已导入（v4=%s, endpoint=%s）\n", res.LocalV4, res.Endpoint)
				return err
			})
		},
	}
	importCmd.Flags().StringVar(&privKey, "private-key", "", "WireGuard Base64 私钥")
	importCmd.Flags().StringVar(&localV4, "local-v4", "", "本地 IPv4 地址（CIDR）")
	importCmd.Flags().StringVar(&localV6, "local-v6", "", "本地 IPv6 地址（CIDR）")
	importCmd.Flags().StringVar(&endpoint, "endpoint", routing.DefaultWARPEndpoint, "WARP Endpoint 地址")
	importCmd.Flags().StringVar(&reserved, "reserved", "", "WireGuard reserved 三元组（如 1,2,3）")

	enableCmd := &cobra.Command{
		Use:   "enable",
		Short: "启用 WARP 出口",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteWARPEnable(cmd.Context())
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "启用 WARP 出口", res)
		},
	}
	disableCmd := &cobra.Command{
		Use:   "disable",
		Short: "禁用 WARP 出口",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteWARPDisable(cmd.Context())
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, "禁用 WARP 出口", res)
		},
	}

	cmd.AddCommand(importCmd, enableCmd, disableCmd)
	return cmd
}

func newRouteOutboundCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "outbound",
		Short: "管理自定义外部出口（SOCKS5 / HTTP / WireGuard / VLESS / Hysteria2 / AnyTLS / Shadowsocks）",
	}

	var (
		tag           string
		obType        string
		server        string
		port          int
		username      string
		password      string
		detour        string
		uuid          string
		method        string
		sni           string
		insecure      bool
		publicKey     string
		shortID       string
		flow          string
		obfsType      string
		obfsPassword  string
		privateKey    string
		peerPublicKey string
		localAddrs    []string
		allowedIPs    []string
		presharedKey  string
		mtu           int
		reserved      string
	)
	addCmd := &cobra.Command{
		Use:   "add",
		Short: "添加或更新外部出口（支持 --detour 链式落地）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			normType := strings.ToLower(strings.TrimSpace(obType))
			ob := state.ExternalOutbound{
				Tag:        tag,
				Type:       normType,
				Server:     server,
				ServerPort: port,
				Username:   username,
				Password:   password,
				Detour:     strings.TrimSpace(detour),
			}
			extOpts := map[string]any{}
			switch normType {
			case "wireguard":
				if pk := strings.TrimSpace(privateKey); pk != "" {
					extOpts["private_key"] = pk
				}
				if pub := strings.TrimSpace(peerPublicKey); pub != "" {
					extOpts["peer_public_key"] = pub
				}
				if addrs := strSliceTrimmed(localAddrs); len(addrs) > 0 {
					extOpts["local_address"] = addrs
				}
				if allowed := strSliceTrimmed(allowedIPs); len(allowed) > 0 {
					extOpts["allowed_ips"] = allowed
				}
				if psk := strings.TrimSpace(presharedKey); psk != "" {
					extOpts["pre_shared_key"] = psk
				}
				if f.Changed("mtu") {
					extOpts["mtu"] = mtu
				}
				if f.Changed("reserved") {
					resv, err := parseReservedTriplet(reserved)
					if err != nil {
						return app.UsageError("invalid_reserved", err.Error(), err)
					}
					extOpts["reserved"] = []int{resv[0], resv[1], resv[2]}
				}
			case "vless":
				if v := strings.TrimSpace(uuid); v != "" {
					extOpts["uuid"] = v
				}
				if v := strings.TrimSpace(flow); v != "" {
					extOpts["flow"] = v
				}
				tlsObj := map[string]any{}
				if v := strings.TrimSpace(sni); v != "" {
					tlsObj["server_name"] = v
				}
				if f.Changed("insecure") && insecure {
					tlsObj["insecure"] = true
				}
				if v := strings.TrimSpace(publicKey); v != "" {
					reality := map[string]any{
						"enabled":    true,
						"public_key": v,
					}
					if sid := strings.TrimSpace(shortID); sid != "" {
						reality["short_id"] = sid
					}
					tlsObj["reality"] = reality
				}
				if len(tlsObj) > 0 {
					tlsObj["enabled"] = true
					extOpts["tls"] = tlsObj
				}
			case "hysteria2":
				tlsObj := map[string]any{}
				if v := strings.TrimSpace(sni); v != "" {
					tlsObj["server_name"] = v
				}
				if f.Changed("insecure") && insecure {
					tlsObj["insecure"] = true
				}
				if len(tlsObj) > 0 {
					tlsObj["enabled"] = true
					extOpts["tls"] = tlsObj
				}
				if v := strings.TrimSpace(obfsType); v != "" {
					obfsObj := map[string]any{"type": v}
					if obfsPassword != "" {
						obfsObj["password"] = obfsPassword
					}
					extOpts["obfs"] = obfsObj
				}
			case "anytls":
				tlsObj := map[string]any{}
				if v := strings.TrimSpace(sni); v != "" {
					tlsObj["server_name"] = v
				}
				if f.Changed("insecure") && insecure {
					tlsObj["insecure"] = true
				}
				if len(tlsObj) > 0 {
					tlsObj["enabled"] = true
					extOpts["tls"] = tlsObj
				}
			case "shadowsocks":
				if v := strings.TrimSpace(method); v != "" {
					extOpts["method"] = v
				}
			}
			if len(extOpts) > 0 {
				ob.Options = extOpts
			}
			res, err := opts.service().RouteOutboundAdd(cmd.Context(), ob)
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("添加外部出口 %s", tag), res)
		},
	}
	addCmd.Flags().StringVar(&tag, "tag", "", "出口标签")
	addCmd.Flags().StringVar(&obType, "type", "", "出口类型（socks / http / wireguard / vless / hysteria2 / anytls / shadowsocks）")
	addCmd.Flags().StringVar(&server, "server", "", "服务器地址")
	addCmd.Flags().IntVar(&port, "port", 0, "服务器端口")
	addCmd.Flags().StringVar(&username, "username", "", "可选用户名（socks/http）")
	addCmd.Flags().StringVar(&password, "password", "", "密码（socks/http/hysteria2/anytls/shadowsocks）")
	addCmd.Flags().StringVar(&detour, "detour", "", "前置链式出口标签（如 warp 或其他外部出口 tag）")
	addCmd.Flags().StringVar(&uuid, "uuid", "", "VLESS UUID")
	addCmd.Flags().StringVar(&method, "method", "", "Shadowsocks 加密方法")
	addCmd.Flags().StringVar(&sni, "sni", "", "TLS SNI（vless/hysteria2/anytls）")
	addCmd.Flags().BoolVar(&insecure, "insecure", false, "跳过 TLS 证书校验（vless/hysteria2/anytls）")
	addCmd.Flags().StringVar(&publicKey, "public-key", "", "VLESS Reality 公钥")
	addCmd.Flags().StringVar(&shortID, "short-id", "", "VLESS Reality ShortID")
	addCmd.Flags().StringVar(&flow, "flow", "", "VLESS 流控（如 xtls-rprx-vision）")
	addCmd.Flags().StringVar(&obfsType, "obfs-type", "", "Hysteria2 混淆类型")
	addCmd.Flags().StringVar(&obfsPassword, "obfs-password", "", "Hysteria2 混淆密码")
	addCmd.Flags().StringVar(&privateKey, "private-key", "", "WireGuard 客户端 Base64 私钥")
	addCmd.Flags().StringVar(&peerPublicKey, "peer-public-key", "", "WireGuard Peer Base64 公钥")
	addCmd.Flags().StringSliceVar(&localAddrs, "local-address", nil, "WireGuard 本地 CIDR 地址（逗号分隔或重复传入）")
	addCmd.Flags().StringSliceVar(&allowedIPs, "allowed-ips", nil, "WireGuard Peer allowed_ips CIDR 列表（逗号分隔或重复传入）")
	addCmd.Flags().StringVar(&presharedKey, "preshared-key", "", "WireGuard 可选预共享密钥")
	addCmd.Flags().IntVar(&mtu, "mtu", 1280, "WireGuard MTU")
	addCmd.Flags().StringVar(&reserved, "reserved", "", "WireGuard reserved 三元组（如 0,0,0）")

	delCmd := &cobra.Command{
		Use:     "del <tag>",
		Aliases: []string{"rm", "delete"},
		Short:   "删除指定外部出口",
		Args:    exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteOutboundDel(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("删除外部出口 %s", args[0]), res)
		},
	}

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出自定义外部出口",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			list, err := opts.service().RouteOutboundList(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, list, func(w io.Writer) error {
				if len(list) == 0 {
					_, err := fmt.Fprintln(w, "（无自定义外部出口）")
					return err
				}
				tw := newTabWriter(w)
				_, _ = fmt.Fprintln(tw, "TAG\tTYPE\tSERVER\tPORT\tDETOUR")
				for _, ob := range list {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", ob.Tag, ob.Type, ob.Server, ob.ServerPort, ob.Detour)
				}
				return tw.Flush()
			})
		},
	}

	cmd.AddCommand(addCmd, delCmd, listCmd)
	return cmd
}

func newRouteIPStrategyCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "ip-strategy <prefer_ipv4|prefer_ipv6|ipv4_only|ipv6_only>",
		Short: "设置服务端出站 IP 策略并原子生效",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := opts.service().RouteIPStrategySet(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return writeApplyResult(cmd, opts, fmt.Sprintf("设置 IP 策略为 %s", args[0]), res)
		},
	}
}

func newRouteNAT64Command(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "nat64",
		Short: "管理纯 IPv6 兼容模式（NAT64 / DNS64）",
	}

	var (
		enable  bool
		disable bool
		dnsAddr string
	)
	setCmd := &cobra.Command{
		Use:   "set",
		Short: "开启或关闭纯 IPv6 兼容模式 (NAT64)，并可选指定 DNS64 解析地址",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if enable == disable {
				return app.UsageError("invalid_flags", "请明确指定 --enable 或 --disable 之一", nil)
			}
			res, err := opts.service().SetNAT64(cmd.Context(), enable, dnsAddr)
			if err != nil {
				return err
			}
			action := "关闭纯 IPv6 兼容模式 (NAT64)"
			if enable {
				action = "开启纯 IPv6 兼容模式 (NAT64)"
				if strings.TrimSpace(dnsAddr) != "" {
					action += "（DNS64: " + strings.TrimSpace(dnsAddr) + "）"
				}
			}
			return writeApplyResult(cmd, opts, action, res)
		},
	}
	setCmd.Flags().BoolVar(&enable, "enable", false, "开启纯 IPv6 兼容模式 (NAT64 / DNS64)")
	setCmd.Flags().BoolVar(&disable, "disable", false, "关闭纯 IPv6 兼容模式 (NAT64 / DNS64)")
	setCmd.Flags().StringVar(&dnsAddr, "dns", "", "自定义 DNS64 解析器 IP 或主机名")
	cmd.AddCommand(setCmd)
	return cmd
}

func parseReservedTriplet(raw string) ([3]int, error) {
	var out [3]int
	s := strings.TrimSpace(raw)
	if s == "" {
		return out, nil
	}
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return out, fmt.Errorf("reserved 必须是 3 个逗号分隔整数，如 1,2,3，当前为 %q", raw)
	}
	for i := 0; i < 3; i++ {
		v, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || v < 0 || v > 255 {
			return out, fmt.Errorf("reserved[%d] 必须是 0..255 的整数: %q", i, parts[i])
		}
		out[i] = v
	}
	return out, nil
}
