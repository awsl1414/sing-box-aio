package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newInitCommand(opts *Options) *cobra.Command {
	var (
		version         string
		beta            bool
		skipCoreInstall bool
		sni             string
		hostnameTag     string
		vlessPort       int
		hy2Port         int
		anytlsPort      int
		subPort         int
		autoPorts       bool
		noSubServer     bool
		nat64DNS        string
		disableNAT64    bool
		enableKTLS      bool
		configPath      string
		force           bool
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "一键初始化（自动探测环境、生成安全证书、开启主力 3 协议并启动订阅服务）",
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
				HY2Port:          hy2Port,
				AnyTLSPort:       anytlsPort,
				SubPort:          subPort,
				AutoResolvePorts: autoPorts,
				DisableSubServer: noSubServer,
				NAT64DNS:         nat64DNS,
				DisableNAT64:     disableNAT64,
				ConfigPath:       configPath,
			}
			if cmd.Flags().Changed("enable-ktls") {
				v := enableKTLS
				initOpts.EnableKTLS = &v
			}
			if !opts.JSON {
				out := cmd.OutOrStdout()
				initOpts.OnProgress = func(ev service.ProgressEvent) {
					_, _ = fmt.Fprintln(out, formatCLIProgressLine(ev))
				}
			}
			res, err := opts.service().Init(cmd.Context(), initOpts)
			if err != nil {
				var conflictErr *service.InitPortConflictError
				if errors.As(err, &conflictErr) {
					return app.ValidationError("port_in_use", formatCLIInitPortConflicts(conflictErr.Conflicts), conflictErr)
				}
				return err
			}
			return writeOutput(cmd, opts, res, func(w io.Writer) error {
				return renderInitHumanSummary(w, opts.StatePath, res)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&version, "version", "", "指定安装的 sing-box 内核版本（默认自动安装最新稳定版）")
	f.BoolVar(&beta, "beta", false, "安装最新测试版 sing-box 内核")
	f.BoolVar(&skipCoreInstall, "skip-core-install", false, "跳过自动下载安装内核（默认会自动安装）")
	f.StringVar(&sni, "sni", "", "内置安全证书 SNI（ECDSA P-256，免域名即开即用）")
	f.StringVar(&hostnameTag, "hostname-tag", "", "服务器名称标签（留空自动使用系统主机名）")
	f.IntVar(&vlessPort, "vless-port", 0, "VLESS-Reality 监听端口（默认 443，若被占用将提示冲突并由你选择）")
	f.IntVar(&hy2Port, "hy2-port", 0, "Hysteria2 监听端口（UDP，留空自动分配随机高端口）")
	f.IntVar(&anytlsPort, "anytls-port", 0, "AnyTLS 监听端口（TCP，留空自动分配随机高端口）")
	f.IntVar(&subPort, "sub-port", 0, "内置订阅服务监听端口（留空自动分配随机高端口）")
	f.BoolVar(&autoPorts, "auto-ports", false, "遇到端口占用时显式授权自动分配空闲端口（默认遇冲突报错提示，不静默改配）")
	f.BoolVar(&noSubServer, "no-sub-server", false, "不开启内置订阅服务（默认自动开启）")
	f.StringVar(&nat64DNS, "nat64-dns", "", "纯 IPv6 兼容模式 (NAT64) 使用的 DNS64 地址（如 2a00:1098:2b::1）")
	f.BoolVar(&disableNAT64, "disable-nat64", false, "关闭纯 IPv6 自动兼容模式 (NAT64)（默认自动开启）")
	f.BoolVar(&enableKTLS, "enable-ktls", false, "开启内核级 TLS 加速（需 Linux 5.1+）")
	f.StringVar(&configPath, "config", "", "sing-box 服务端配置文件路径（默认 /etc/sing-box/config.json）")
	f.BoolVar(&force, "force", false, "强制覆盖现有配置重新初始化")
	return cmd
}

func formatCLIProgressLine(ev service.ProgressEvent) string {
	ts := ev.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	clock := ts.Local().Format("15:04:05")
	msg := strings.TrimSpace(ev.Message)

	if ev.StepIndex < 0 || ev.StepTotal <= 0 {
		if msg == "" {
			return fmt.Sprintf("         %s", clock)
		}
		return fmt.Sprintf("         %s  │ %s", clock, msg)
	}

	stepTag := fmt.Sprintf("[%d/%d]", ev.StepIndex+1, ev.StepTotal)
	title := strings.TrimSpace(ev.StepTitle)
	switch ev.Status {
	case "running":
		if msg != "" {
			return fmt.Sprintf("%s %s  ▸ %s… — %s", stepTag, clock, title, msg)
		}
		return fmt.Sprintf("%s %s  ▸ %s…", stepTag, clock, title)
	case "done":
		if msg != "" {
			return fmt.Sprintf("%s %s  ✓ %s：%s", stepTag, clock, title, msg)
		}
		return fmt.Sprintf("%s %s  ✓ %s", stepTag, clock, title)
	case "warn":
		if msg != "" {
			return fmt.Sprintf("%s %s  ⚠ %s：%s", stepTag, clock, title, msg)
		}
		return fmt.Sprintf("%s %s  ⚠ %s", stepTag, clock, title)
	case "error":
		if msg != "" {
			return fmt.Sprintf("%s %s  ✗ %s：%s", stepTag, clock, title, msg)
		}
		return fmt.Sprintf("%s %s  ✗ %s", stepTag, clock, title)
	default:
		if msg == "" {
			return fmt.Sprintf("         %s  │ %s", clock, title)
		}
		return fmt.Sprintf("         %s  │ %s", clock, msg)
	}
}

func renderInitHumanSummary(w io.Writer, fallbackStatePath string, res *service.InitResult) error {
	_, _ = fmt.Fprintln(w, "✓ 初始化完成")
	if addr := formatPublicAddressSummary(res.Host.PublicIPv4, res.Host.PublicIPv6); addr != "" {
		_, _ = fmt.Fprintf(w, "  公网地址:   %s\n", addr)
	}
	if geo := formatGeoSummary(res.Host.Geo.Country, res.Host.Geo.Region, res.Host.Geo.ASN, res.Host.Geo.Org); geo != "" {
		_, _ = fmt.Fprintf(w, "  公网归属地: %s\n", geo)
	}
	if res.Host.IPv6Only {
		_, _ = fmt.Fprintln(w, "  网络栈:     纯 IPv6（已自动开启 NAT64 兼容）")
	}
	if res.CoreVersion != "" {
		installNote := "已存在"
		if res.CoreInstalled {
			installNote = "新安装"
		}
		_, _ = fmt.Fprintf(w, "  内核版本:   %s（%s）\n", res.CoreVersion, installNote)
	}
	_, _ = fmt.Fprintf(w, "  服务状态:   sing-box %s · 内置订阅服务 %s\n",
		boolRunningLabel(res.SingBoxStarted), boolRunningLabel(res.SubServerStarted))
	_, _ = fmt.Fprintf(w, "  状态文件:   %s\n", res.StatePath)
	_, _ = fmt.Fprintf(w, "  配置文件:   %s\n", res.ConfigPath)

	statePath := strings.TrimSpace(res.StatePath)
	if statePath == "" {
		statePath = strings.TrimSpace(fallbackStatePath)
	}
	var st *state.State
	if statePath != "" {
		if loaded, err := state.NewStore(statePath).Load(); err == nil {
			st = loaded
		}
	}

	if len(res.EnabledProtocols) > 0 {
		_, _ = fmt.Fprintln(w, "  已启用协议:")
		for _, protoName := range res.EnabledProtocols {
			label := protocolFriendlyName(protoName)
			port := protocolPortFromState(st, protoName)
			if port > 0 {
				_, _ = fmt.Fprintf(w, "    - %s [%s] · 端口 %d\n", label, protoName, port)
			} else {
				_, _ = fmt.Fprintf(w, "    - %s [%s]\n", label, protoName)
			}
		}
	}

	if st != nil && (st.Subscription.Server.Enabled || res.SubServerStarted) {
		if subURL := service.ResolveSubscriptionURL(st); subURL != "" {
			_, _ = fmt.Fprintf(w, "  订阅链接:   %s\n", subURL)
		}
	}
	if len(res.SchedulesConfigured) > 0 {
		_, _ = fmt.Fprintf(w, "  定时任务:   %s\n", strings.Join(res.SchedulesConfigured, ", "))
	}

	if len(res.Warnings) > 0 {
		_, _ = fmt.Fprintln(w, "\n⚠ 注意事项:")
		for _, warn := range res.Warnings {
			_, _ = fmt.Fprintf(w, "  • %s\n", warn)
		}
	}

	_, _ = fmt.Fprintln(w, "\n下一步:")
	_, _ = fmt.Fprintln(w, "  1. sbaio sub show --format qr      终端扫码导入手机/电脑客户端")
	_, _ = fmt.Fprintln(w, "  2. sbaio sub show --format sbox    导出完整客户端配置（也可用 --format mihomo）")
	_, _ = fmt.Fprintln(w, "  3. sudo sbaio                      打开交互式图形管理面板")
	return nil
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
					coreVer = "未检测到"
				}
				svcLabel := boolRunningLabel(report.SingBoxService.Active)
				if svcState := strings.TrimSpace(report.SingBoxService.State); svcState != "" && svcState != "active" && svcState != "inactive" && svcState != "unknown" {
					svcLabel = fmt.Sprintf("%s（%s）", svcLabel, svcState)
				}
				_, _ = fmt.Fprintf(w, "sing-box 内核: %s | 服务: %s\n", coreVer, svcLabel)
				if report.CoreError != "" {
					_, _ = fmt.Fprintf(w, "  内核错误: %s\n", report.CoreError)
				}
				if report.API.Enabled {
					_, _ = fmt.Fprintf(w, "管理接口 (Control API): %s | 状态: %s | 监听: %s | 连接数: %d\n",
						boolEnabledLabel(true), boolAvailableLabel(report.API.Available), report.API.Listen, report.API.ConnectionCount)
				} else {
					_, _ = fmt.Fprintf(w, "管理接口 (Control API): %s\n", boolEnabledLabel(false))
				}
				_, _ = fmt.Fprintf(w, "防火墙后端:             %s\n", report.FirewallBackend)
				if geo := formatGeoSummary(report.GeoCountry, report.GeoRegion, report.GeoASN, report.GeoOrg); geo != "" {
					_, _ = fmt.Fprintf(w, "公网归属地:             %s\n", geo)
				}
				if report.NAT64Enabled {
					_, _ = fmt.Fprintf(w, "纯 IPv6 兼容 (NAT64):   %s（DNS64: %s）\n", boolEnabledLabel(true), report.NAT64DNS)
				} else {
					_, _ = fmt.Fprintf(w, "纯 IPv6 兼容 (NAT64):   %s\n", boolEnabledLabel(false))
				}
				_, _ = fmt.Fprintf(w, "内置订阅服务:           %s | 监听: %s | TLS: %s | GitLab: %s | Telegram: %s\n",
					boolEnabledLabel(report.Subscription.Enabled), report.Subscription.Listen, report.Subscription.TLSMode,
					boolEnabledLabel(report.Subscription.GitLabEnabled), boolEnabledLabel(report.Subscription.TelegramEnabled))
				_, _ = fmt.Fprintf(w, "隧道与出口:             Cloudflared %s | WARP %s | 外部出口: %d\n",
					boolEnabledLabel(report.CloudflaredOn), boolEnabledLabel(report.WARPEnabled), report.ExternalOutbound)

				if len(report.Protocols) > 0 {
					_, _ = fmt.Fprintln(w, "\n协议状态:")
					tw := newTabWriter(w)
					_, _ = fmt.Fprintln(tw, "  PROTOCOL\tSTATUS\tPORT\tCERT\tEXTRA")
					for _, p := range report.Protocols {
						extra := ""
						if len(p.HopPorts) > 0 {
							extra = "hop=" + strings.Join(p.HopPorts, ",")
						} else if len(p.ExtraPorts) > 0 {
							extra = fmt.Sprintf("extra=%v", p.ExtraPorts)
						}
						_, _ = fmt.Fprintf(tw, "  %s\t%s\t%d\t%s\t%s\n", p.Name, boolEnabledLabel(p.Enabled), p.Port, p.CertRef, extra)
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

func formatCLIInitPortConflicts(conflicts []service.InitPortConflict) string {
	var b strings.Builder
	b.WriteString("检测到初始化端口冲突，已中止且未修改任何配置：\n")
	var manualFlags []string
	for _, c := range conflicts {
		reasonText := "已被宿主机占用"
		if c.Reason == service.InitPortConflictInternal {
			reasonText = "与本批其他服务端口重复"
		}
		fmt.Fprintf(&b, "  • %s %d/%s %s（建议空闲端口 %d）\n", c.DisplayName, c.Port, c.Network, reasonText, c.SuggestedPort)
		if flag := initConflictFlagName(c.Target); flag != "" && c.SuggestedPort > 0 {
			manualFlags = append(manualFlags, fmt.Sprintf("%s %d", flag, c.SuggestedPort))
		}
	}
	b.WriteString("请选择处理方式：\n")
	if len(manualFlags) > 0 {
		fmt.Fprintf(&b, "  方案 1（手动指定空闲端口）：sudo sbaio init %s\n", strings.Join(manualFlags, " "))
	}
	b.WriteString("  方案 2（显式授权自动分配）：sudo sbaio init --auto-ports")
	return b.String()
}

func initConflictFlagName(target string) string {
	switch target {
	case "vless_reality":
		return "--vless-port"
	case "hysteria2":
		return "--hy2-port"
	case "anytls":
		return "--anytls-port"
	case "sub-server":
		return "--sub-port"
	default:
		return ""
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

func formatPublicAddressSummary(ipv4, ipv6 string) string {
	var parts []string
	if v4 := strings.TrimSpace(ipv4); v4 != "" {
		parts = append(parts, "IPv4 "+v4)
	}
	if v6 := strings.TrimSpace(ipv6); v6 != "" {
		parts = append(parts, "IPv6 "+v6)
	}
	return strings.Join(parts, " · ")
}

func protocolFriendlyName(name string) string {
	switch name {
	case "vless_reality":
		return "VLESS-Reality（推荐主力）"
	case "hysteria2":
		return "Hysteria-2（高速抗丢包）"
	case "anytls":
		return "AnyTLS（低特征直连）"
	case "tuic_v5":
		return "TUIC-v5"
	case "vmess_ws":
		return "VMess-WS(TLS)"
	case "naive":
		return "NaiveProxy"
	case "shadowtls_ss2022":
		return "ShadowTLS v3 + SS2022"
	case "vless_httpupgrade_ech":
		return "VLESS-HTTPUpgrade + ECH"
	default:
		return name
	}
}

func protocolPortFromState(st *state.State, name string) int {
	if st == nil {
		return 0
	}
	switch name {
	case "vless_reality":
		return st.Protocols.VLESSReality.Port
	case "hysteria2":
		return st.Protocols.Hysteria2.Port
	case "anytls":
		return st.Protocols.AnyTLS.Port
	case "tuic_v5":
		return st.Protocols.TUICv5.Port
	case "vmess_ws":
		return st.Protocols.VMessWS.Port
	case "naive":
		return st.Protocols.Naive.Port
	case "shadowtls_ss2022":
		return st.Protocols.ShadowTLSSS2022.Port
	case "vless_httpupgrade_ech":
		return st.Protocols.VLESSHTTPUpgradeECH.Port
	default:
		return 0
	}
}
