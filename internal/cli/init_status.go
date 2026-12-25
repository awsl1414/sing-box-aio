package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/service"
)

func newInitCommand(opts *Options) *cobra.Command {
	var (
		version         string
		beta            bool
		skipCoreInstall bool
		sni             string
		hostnameTag     string
		vlessPort       int
		subPort         int
		noSubServer     bool
		nat64DNS        string
		disableNAT64    bool
		enableKTLS      bool
		configPath      string
		force           bool
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "执行一键初始化（探测环境、生成自签证书、渲染校验并启动主力 3 协议）",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			initOpts := service.InitOptions{
				Force:            force,
				CoreVersion:      version,
				CoreBeta:         beta,
				SkipCoreInstall:  skipCoreInstall,
				SelfSignSNI:      sni,
				HostnameTag:      hostnameTag,
				VLESSPort:        vlessPort,
				SubPort:          subPort,
				DisableSubServer: noSubServer,
				NAT64DNS:         nat64DNS,
				DisableNAT64:     disableNAT64,
				ConfigPath:       configPath,
			}
			if cmd.Flags().Changed("enable-ktls") {
				v := enableKTLS
				initOpts.EnableKTLS = &v
			}
			res, err := opts.service().Init(cmd.Context(), initOpts)
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				_, _ = fmt.Fprintf(w, "初始化完成\n")
				_, _ = fmt.Fprintf(w, "  状态文件:   %s\n", res.StatePath)
				_, _ = fmt.Fprintf(w, "  配置文件:   %s\n", res.ConfigPath)
				if res.CoreVersion != "" {
					_, _ = fmt.Fprintf(w, "  内核版本:   %s (新安装=%v)\n", res.CoreVersion, res.CoreInstalled)
				}
				if len(res.EnabledProtocols) > 0 {
					_, _ = fmt.Fprintf(w, "  已启用协议: %s\n", strings.Join(res.EnabledProtocols, ", "))
				}
				if geo := formatGeoSummary(res.Host.Geo.Country, res.Host.Geo.Region, res.Host.Geo.ASN, res.Host.Geo.Org); geo != "" {
					_, _ = fmt.Fprintf(w, "  公网归属地: %s\n", geo)
				}
				if res.Host.IPv6Only {
					_, _ = fmt.Fprintf(w, "  网络栈:     纯 IPv6 (NAT64 自动适配)\n")
				}
				_, _ = fmt.Fprintf(w, "  服务状态:   sing-box=%v sub-server=%v\n", res.SingBoxStarted, res.SubServerStarted)
				if len(res.SchedulesConfigured) > 0 {
					_, _ = fmt.Fprintf(w, "  定时任务:   %s\n", strings.Join(res.SchedulesConfigured, ", "))
				}
				for _, warn := range res.Warnings {
					_, _ = fmt.Fprintf(w, "  警告:       %s\n", warn)
				}
				return nil
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&version, "version", "", "指定安装的 sing-box 内核版本")
	f.BoolVar(&beta, "beta", false, "安装最新测试版内核")
	f.BoolVar(&skipCoreInstall, "skip-core-install", false, "跳过内核下载安装")
	f.StringVar(&sni, "sni", "", "内置 ECDSA P-256 自签证书 SNI")
	f.StringVar(&hostnameTag, "hostname-tag", "", "节点名称主机前缀标签")
	f.IntVar(&vlessPort, "vless-port", 0, "VLESS-Reality 监听端口（默认 443，被占用时自动回退）")
	f.IntVar(&subPort, "sub-port", 0, "独立订阅服务监听端口")
	f.BoolVar(&noSubServer, "no-sub-server", false, "初始化时不启用独立订阅服务")
	f.StringVar(&nat64DNS, "nat64-dns", "", "纯 IPv6 NAT64 DNS64 解析器地址（如 2a00:1098:2b::1）")
	f.BoolVar(&disableNAT64, "disable-nat64", false, "禁用纯 IPv6 自动 NAT64 适配")
	f.BoolVar(&enableKTLS, "enable-ktls", false, "启用内核级 TLS 加速（需 Linux 5.1+）")
	f.StringVar(&configPath, "config", "", "sing-box 服务端配置文件路径（默认 /etc/sing-box/config.json）")
	f.BoolVar(&force, "force", false, "覆盖已有 state.json 重新初始化")
	return cmd
}

func newStatusCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "汇总内核、服务、API 连接、协议端口、证书到期预警、防火墙与订阅状态",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := opts.service().Status(cmd.Context())
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, report, func(w io.Writer) error {
				coreVer := report.CoreVersion
				if coreVer == "" {
					coreVer = "unknown"
				}
				svcState := report.SingBoxService.State
				if svcState == "" {
					svcState = "unknown"
				}
				_, _ = fmt.Fprintf(w, "sing-box 内核: %s | 服务: %s (active=%v)\n", coreVer, svcState, report.SingBoxService.Active)
				if report.CoreError != "" {
					_, _ = fmt.Fprintf(w, "  内核错误: %s\n", report.CoreError)
				}
				_, _ = fmt.Fprintf(w, "Control API:   enabled=%v available=%v listen=%s conns=%d\n",
					report.API.Enabled, report.API.Available, report.API.Listen, report.API.ConnectionCount)
				_, _ = fmt.Fprintf(w, "防火墙后端:    %s\n", report.FirewallBackend)
				if geo := formatGeoSummary(report.GeoCountry, report.GeoRegion, report.GeoASN, report.GeoOrg); geo != "" {
					_, _ = fmt.Fprintf(w, "公网归属地:    %s\n", geo)
				}
				if report.NAT64Enabled {
					_, _ = fmt.Fprintf(w, "NAT64 DNS64:   enabled=true dns=%s\n", report.NAT64DNS)
				} else {
					_, _ = fmt.Fprintf(w, "NAT64 DNS64:   enabled=false\n")
				}
				_, _ = fmt.Fprintf(w, "订阅服务:      enabled=%v listen=%s tls=%s gitlab=%v telegram=%v\n",
					report.Subscription.Enabled, report.Subscription.Listen, report.Subscription.TLSMode,
					report.Subscription.GitLabEnabled, report.Subscription.TelegramEnabled)
				_, _ = fmt.Fprintf(w, "隧道与出口:    cloudflared=%v warp=%v external_outbounds=%d\n",
					report.CloudflaredOn, report.WARPEnabled, report.ExternalOutbound)

				if len(report.Protocols) > 0 {
					_, _ = fmt.Fprintln(w, "\n协议状态:")
					tw := newTabWriter(w)
					_, _ = fmt.Fprintln(tw, "  PROTOCOL\tENABLED\tPORT\tCERT\tEXTRA")
					for _, p := range report.Protocols {
						extra := ""
						if len(p.HopPorts) > 0 {
							extra = "hop=" + strings.Join(p.HopPorts, ",")
						} else if len(p.ExtraPorts) > 0 {
							extra = fmt.Sprintf("extra=%v", p.ExtraPorts)
						}
						_, _ = fmt.Fprintf(tw, "  %s\t%v\t%d\t%s\t%s\n", p.Name, p.Enabled, p.Port, p.CertRef, extra)
					}
					_ = tw.Flush()
				}

				if len(report.ExpiringCerts) > 0 {
					_, _ = fmt.Fprintf(w, "\n证书到期预警 (%d 天阈值):\n", report.WarnBeforeDays)
					for _, c := range report.ExpiringCerts {
						stateLabel := "即将过期"
						if c.Expired {
							stateLabel = "已过期"
						}
						_, _ = fmt.Fprintf(w, "  ! %s (%s, 剩余 %d 天)\n", c.Tag, stateLabel, c.DaysRemaining)
					}
				}
				for _, warn := range report.Warnings {
					_, _ = fmt.Fprintf(w, "警告: %s\n", warn)
				}
				return nil
			})
		},
	}
}

func formatGeoSummary(country, region, asn, org string) string {
	var parts []string
	if c := strings.TrimSpace(country); c != "" {
		parts = append(parts, c)
	}
	if r := strings.TrimSpace(region); r != "" {
		parts = append(parts, r)
	}
	if a := strings.TrimSpace(asn); a != "" {
		parts = append(parts, a)
	}
	if o := strings.TrimSpace(org); o != "" {
		parts = append(parts, o)
	}
	return strings.Join(parts, " / ")
}
