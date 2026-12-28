package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func newDoctorCommand(opts *Options) *cobra.Command {
	var (
		peer  string
		port  int
		count int
	)

	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "只读检查内核网络能力并执行双栈 ICMP/TCP 建连 P90 诊断",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			if port < 1 || port > 65535 {
				return app.UsageError("invalid_port", fmt.Sprintf("端口无效: %d（必须为 1..65535）", port), nil)
			}
			if count < 1 || count > 50 {
				return app.UsageError("invalid_count", fmt.Sprintf("探测次数无效: %d（必须为 1..50）", count), nil)
			}
			report, err := opts.service().Doctor(cmd.Context(), sys.DoctorOptions{
				Peer:     strings.TrimSpace(peer),
				PeerPort: port,
				Count:    count,
			})
			if err != nil {
				return err
			}
			return writeOutput(cmd, opts, report, func(w io.Writer) error {
				return renderDoctorReport(w, report)
			})
		},
	}

	cmd.Flags().StringVar(&peer, "peer", "", "可选对端主机名或 IP（用于双栈 ICMP/TCP 探测）")
	cmd.Flags().IntVar(&port, "port", 443, "TCP 建连探测端口")
	cmd.Flags().IntVar(&count, "count", 10, "每个地址族 ICMP/TCP 探测次数（最大 50）")
	return markPrivilegeNone(cmd)
}

func renderDoctorReport(w io.Writer, report *sys.DoctorReport) error {
	if report == nil {
		_, err := fmt.Fprintln(w, "（无诊断结果）")
		return err
	}
	k := report.Kernel
	if _, err := fmt.Fprintf(w, "内核能力（只读检查）:\n"); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(w, "  kernel=%s  bbr=%v (%s)  fq=%v (%s)  kTLS=%v (tls_mod=%v)  tcp_brutal=%v\n",
		emptyDash(k.KernelVersion), k.BBREnabled, emptyDash(k.CongestionControl),
		k.FQEnabled, emptyDash(k.DefaultQdisc),
		k.SupportsKTLS, k.TLSModuleLoaded, k.TCPBrutalAvailable)
	if k.RmemMax > 0 || k.WmemMax > 0 {
		_, _ = fmt.Fprintf(w, "  rmem_max=%d  wmem_max=%d\n", k.RmemMax, k.WmemMax)
	}

	if report.IPv4 != nil || report.IPv6 != nil {
		_, _ = fmt.Fprintf(w, "\n双栈链路探测（peer=%s, port=%d）:\n", emptyDash(report.Peer), report.PeerPort)
		if report.IPv4 != nil {
			renderStackProbeSummary(w, "IPv4", report.IPv4)
		}
		if report.IPv6 != nil {
			renderStackProbeSummary(w, "IPv6", report.IPv6)
		}
	}

	_, _ = fmt.Fprintln(w, "\n诊断建议:")
	if len(report.Advices) == 0 {
		_, err := fmt.Fprintln(w, "  [INFO] 当前内核与已探测链路未发现明显风险。")
		return err
	}
	for _, adv := range report.Advices {
		tag := strings.ToUpper(strings.TrimSpace(adv.Level))
		if tag == "" {
			tag = "INFO"
		}
		if _, err := fmt.Fprintf(w, "  [%s] %s\n", tag, adv.Message); err != nil {
			return err
		}
	}
	return nil
}

func renderStackProbeSummary(w io.Writer, label string, s *sys.StackProbeSummary) {
	if s == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "  %s (%s):\n", label, s.Target)
	if s.ICMP.Available {
		_, _ = fmt.Fprintf(w, "    ICMP: tx=%d rx=%d loss=%.1f%% min=%.1fms avg=%.1fms max=%.1fms jitter=%.1fms\n",
			s.ICMP.Transmitted, s.ICMP.Received, s.ICMP.LossPercent,
			s.ICMP.MinMs, s.ICMP.AvgMs, s.ICMP.MaxMs, s.ICMP.JitterMs)
	} else if s.ICMP.Error != "" {
		_, _ = fmt.Fprintf(w, "    ICMP: 不可用 (%s)\n", s.ICMP.Error)
	}
	if s.TCP.Available {
		_, _ = fmt.Fprintf(w, "    TCP:  ok=%d/%d loss=%.1f%% min=%.1fms avg=%.1fms p90=%.1fms max=%.1fms syn_retrans~=%d\n",
			s.TCP.Succeeded, s.TCP.Attempts, s.TCP.LossPercent,
			s.TCP.MinMs, s.TCP.AvgMs, s.TCP.P90Ms, s.TCP.MaxMs, s.TCP.SuspectedSYNRetrans)
	} else if s.TCP.Error != "" {
		_, _ = fmt.Fprintf(w, "    TCP:  不可用 (%s)\n", s.TCP.Error)
	}
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
