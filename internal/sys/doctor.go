package sys

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDoctorCount  = 10
	maxDoctorCount      = 50
	defaultPeerPort     = 443
	defaultTCPTimeout   = 3 * time.Second
	synRetransThreshold = 1000 * time.Millisecond

	ipv6HighLossThresholdPercent = 10.0
	ipv4HighRTTThresholdMs       = 200.0
)

var (
	pingStatsRe  = regexp.MustCompile(`(?m)(\d+)\s+packets transmitted,\s+(\d+)\s+(?:packets\s+)?received,(?:[^,\n]*,)?\s*(\d+(?:\.\d+)?)%\s+packet loss`)
	pingRTTRe    = regexp.MustCompile(`(?m)(?:rtt|round-trip)\s+min/avg/max(?:/(?:mdev|stddev|std-dev))?\s*=\s*([0-9.]+)/([0-9.]+)/([0-9.]+)(?:/([0-9.]+))?\s*ms`)
	pingSampleRe = regexp.MustCompile(`(?m)time[=<]\s*([0-9.]+)\s*ms`)
)

// DialContextFunc 定义可注入的 TCP 拨号函数签名，便于离线确定性测试。
type DialContextFunc func(ctx context.Context, network, address string) (net.Conn, error)

type KernelNetworkInfo struct {
	KernelVersion       string   `json:"kernel_version,omitempty"`
	CongestionControl   string   `json:"congestion_control,omitempty"`
	BBREnabled          bool     `json:"bbr_enabled"`
	DefaultQdisc        string   `json:"default_qdisc,omitempty"`
	FQEnabled           bool     `json:"fq_enabled"`
	RmemMax             int64    `json:"rmem_max,omitempty"`
	WmemMax             int64    `json:"wmem_max,omitempty"`
	SupportsKTLS        bool     `json:"supports_ktls"`
	TLSModuleLoaded     bool     `json:"tls_module_loaded"`
	TCPBrutalAvailable  bool     `json:"tcp_brutal_available"`
	AvailableCongestion []string `json:"available_congestion,omitempty"`
}

type ICMPProbeResult struct {
	Target      string  `json:"target"`
	Family      string  `json:"family"`
	Available   bool    `json:"available"`
	Transmitted int     `json:"transmitted"`
	Received    int     `json:"received"`
	LossPercent float64 `json:"loss_percent"`
	MinMs       float64 `json:"min_ms"`
	AvgMs       float64 `json:"avg_ms"`
	MaxMs       float64 `json:"max_ms"`
	JitterMs    float64 `json:"jitter_ms"`
	Error       string  `json:"error,omitempty"`
}

// TCPProbeResult 描述连续 TCP 建连延迟与疑似 SYN 重传统计结果。
type TCPProbeResult struct {
	Addr                string  `json:"addr"`
	Family              string  `json:"family"`
	Available           bool    `json:"available"`
	Attempts            int     `json:"attempts"`
	Succeeded           int     `json:"succeeded"`
	Failed              int     `json:"failed"`
	LossPercent         float64 `json:"loss_percent"`
	SuspectedSYNRetrans int     `json:"suspected_syn_retrans"`
	MinMs               float64 `json:"min_ms"`
	AvgMs               float64 `json:"avg_ms"`
	P90Ms               float64 `json:"p90_ms"`
	MaxMs               float64 `json:"max_ms"`
	Error               string  `json:"error,omitempty"`
}

// StackProbeSummary 汇总单个地址族（v4 或 v6）的 ICMP 与 TCP 探测结果。
type StackProbeSummary struct {
	Target string          `json:"target"`
	ICMP   ICMPProbeResult `json:"icmp"`
	TCP    TCPProbeResult  `json:"tcp"`
}

type DoctorAdvice struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type DoctorOptions struct {
	RootDir     string
	Runner      Runner
	DialContext DialContextFunc
	Peer        string
	PeerV4      string
	PeerV6      string
	PeerPort    int
	Count       int
	TCPTimeout  time.Duration
	SkipIPv4    bool
	SkipIPv6    bool
	SkipICMP    bool
	SkipTCP     bool
}

type DoctorReport struct {
	Kernel   KernelNetworkInfo  `json:"kernel"`
	Peer     string             `json:"peer,omitempty"`
	PeerPort int                `json:"peer_port"`
	IPv4     *StackProbeSummary `json:"ipv4,omitempty"`
	IPv6     *StackProbeSummary `json:"ipv6,omitempty"`
	Advices  []DoctorAdvice     `json:"advices"`
}

// InspectKernelNetwork 严格只读地检查内核版本、拥塞控制、队列算法、缓冲上限以及 kTLS/tcp_brutal 能力。
func InspectKernelNetwork(ctx context.Context, rootDir string, runner Runner) KernelNetworkInfo {
	inspectCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	root := normalizeRootDir(rootDir)
	r := defaultRunner(runner)

	info := KernelNetworkInfo{
		KernelVersion:     readKernelVersion(inspectCtx, root, r),
		CongestionControl: readCongestionControl(inspectCtx, root, r),
		DefaultQdisc:      readSysctlValue(inspectCtx, root, r, "proc/sys/net/core/default_qdisc", "net.core.default_qdisc"),
	}
	info.SupportsKTLS = SupportsKTLS(info.KernelVersion)
	info.BBREnabled = strings.HasPrefix(strings.ToLower(info.CongestionControl), "bbr")
	info.FQEnabled = strings.EqualFold(info.DefaultQdisc, "fq")

	if raw := readSysctlValue(inspectCtx, root, r, "proc/sys/net/core/rmem_max", "net.core.rmem_max"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			info.RmemMax = n
		}
	}
	if raw := readSysctlValue(inspectCtx, root, r, "proc/sys/net/core/wmem_max", "net.core.wmem_max"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			info.WmemMax = n
		}
	}

	if raw := readSysctlValue(inspectCtx, root, r, "proc/sys/net/ipv4/tcp_available_congestion_control", "net.ipv4.tcp_available_congestion_control"); raw != "" {
		info.AvailableCongestion = strings.Fields(raw)
		for _, cc := range info.AvailableCongestion {
			if strings.EqualFold(cc, "brutal") {
				info.TCPBrutalAvailable = true
				break
			}
		}
	}

	if modData, err := os.ReadFile(filepath.Join(root, "proc/modules")); err == nil {
		for _, line := range strings.Split(string(modData), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			switch strings.ToLower(fields[0]) {
			case "tls":
				info.TLSModuleLoaded = true
			case "brutal", "tcp_brutal":
				info.TCPBrutalAvailable = true
			}
		}
	}

	if !info.TLSModuleLoaded && isDir(filepath.Join(root, "sys/module/tls")) {
		info.TLSModuleLoaded = true
	}

	if !info.TLSModuleLoaded && info.KernelVersion != "" {
		builtinPath := filepath.Join(root, "lib/modules", info.KernelVersion, "modules.builtin")
		if builtinData, err := os.ReadFile(builtinPath); err == nil {
			for _, line := range strings.Split(string(builtinData), "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					continue
				}
				if filepath.Base(trimmed) == "tls.ko" {
					info.TLSModuleLoaded = true
					break
				}
			}
		}
	}

	return info
}

// ProbeICMP 对目标地址执行指定地址族（"v4" 或 "v6"）的 ICMP 探测；缺失命令或权限时优雅降级。
func ProbeICMP(ctx context.Context, runner Runner, target string, family string, count int) ICMPProbeResult {
	return probeICMPWithOS(ctx, runner, runtime.GOOS, target, family, count)
}

func probeICMPWithOS(ctx context.Context, runner Runner, goos string, target string, family string, count int) ICMPProbeResult {
	normFamily, ok := normalizeFamily(family)
	trimmedTarget := strings.TrimSpace(target)
	res := ICMPProbeResult{
		Target: trimmedTarget,
		Family: normFamily,
	}
	if !ok {
		res.Family = strings.TrimSpace(family)
		res.Error = fmt.Sprintf("unsupported address family: %q", family)
		return res
	}
	if trimmedTarget == "" {
		res.Error = "empty target"
		return res
	}
	if strings.HasPrefix(trimmedTarget, "-") {
		res.Error = fmt.Sprintf("invalid target %q: must not start with '-'", trimmedTarget)
		return res
	}
	if err := ctx.Err(); err != nil {
		res.Error = err.Error()
		return res
	}

	count = normalizeDoctorCount(count)
	r := defaultRunner(runner)

	cmdName, args, err := selectPingCommand(r, goos, normFamily, trimmedTarget, count)
	if err != nil {
		res.Error = err.Error()
		return res
	}

	cmdTimeout := max(5*time.Second, time.Duration(count)*2*time.Second+3*time.Second)
	runCtx, cancel := context.WithTimeout(ctx, cmdTimeout)
	out, runErr := r.Run(runCtx, cmdName, args...)
	runCtxErr := runCtx.Err()
	cancel()

	// 100% 丢包时 ping 会返回非零退出码，但 stdout 仍包含完整统计摘要，必须优先解析。
	if parsed, ok := parsePingOutput(out); ok {
		parsed.Target = trimmedTarget
		parsed.Family = normFamily
		parsed.Available = true
		return parsed
	}

	// BusyBox ping 默认不支持浮点 -i 0.2，检测到选项错误时去掉 -i 0.2 并放宽超时重试一次。
	if runErr != nil && ctx.Err() == nil && isPingIntervalUnsupported(runErr, out) {
		if retryArgs, removed := removeFlagWithValue(args, "-i"); removed {
			cmdTimeout = max(10*time.Second, time.Duration(count)*2*time.Second+5*time.Second)
			retryCtx, retryCancel := context.WithTimeout(ctx, cmdTimeout)
			out, runErr = r.Run(retryCtx, cmdName, retryArgs...)
			runCtxErr = retryCtx.Err()
			retryCancel()
			if parsed, ok := parsePingOutput(out); ok {
				parsed.Target = trimmedTarget
				parsed.Family = normFamily
				parsed.Available = true
				return parsed
			}
		}
	}

	if runErr != nil {
		if errors.Is(runCtxErr, context.DeadlineExceeded) {
			res.Error = fmt.Sprintf("%s timed out after %s", cmdName, cmdTimeout)
		} else {
			res.Error = classifyPingError(runErr, out)
		}
		return res
	}

	res.Error = fmt.Sprintf("unable to parse %s output", cmdName)
	return res
}

func isPingIntervalUnsupported(err error, out string) bool {
	combined := strings.ToLower(err.Error() + " " + out)
	return strings.Contains(combined, "invalid option") ||
		strings.Contains(combined, "unrecognized option") ||
		strings.Contains(combined, "illegal option") ||
		strings.Contains(combined, "bad interval") ||
		strings.Contains(combined, "invalid argument") ||
		strings.Contains(combined, "busybox") ||
		strings.Contains(combined, "usage: ping")
}

func removeFlagWithValue(args []string, flag string) ([]string, bool) {
	out := make([]string, 0, len(args))
	removed := false
	for i := 0; i < len(args); i++ {
		if args[i] == flag && i+1 < len(args) {
			i++
			removed = true
			continue
		}
		out = append(out, args[i])
	}
	return out, removed
}

func selectPingCommand(runner Runner, goos, family, target string, count int) (string, []string, error) {
	countStr := strconv.Itoa(count)
	if goos == "darwin" {
		if family == "v6" {
			// macOS ping6 不接受毫秒级 -W 参数，挂起防护交由外层 context 超时承担。
			if _, err := runner.LookPath("ping6"); err == nil {
				return "ping6", []string{"-c", countStr, "-i", "0.2", target}, nil
			}
			if _, err := runner.LookPath("ping"); err == nil {
				return "ping", []string{"-6", "-c", countStr, "-i", "0.2", "-W", "2", target}, nil
			}
			return "", nil, errors.New("ping6/ping command not found")
		}
		if _, err := runner.LookPath("ping"); err != nil {
			return "", nil, errors.New("ping command not found")
		}
		return "ping", []string{"-c", countStr, "-i", "0.2", "-W", "2000", target}, nil
	}

	if _, err := runner.LookPath("ping"); err != nil {
		return "", nil, errors.New("ping command not found")
	}
	flag := "-4"
	if family == "v6" {
		flag = "-6"
	}
	return "ping", []string{flag, "-c", countStr, "-i", "0.2", "-W", "2", target}, nil
}

func parsePingOutput(out string) (ICMPProbeResult, bool) {
	statsMatch := pingStatsRe.FindStringSubmatch(out)
	if len(statsMatch) < 4 {
		return ICMPProbeResult{}, false
	}

	tx, err := strconv.Atoi(statsMatch[1])
	if err != nil {
		return ICMPProbeResult{}, false
	}
	rx, err := strconv.Atoi(statsMatch[2])
	if err != nil {
		return ICMPProbeResult{}, false
	}
	loss, err := strconv.ParseFloat(statsMatch[3], 64)
	if err != nil {
		if tx > 0 {
			loss = float64(tx-rx) * 100 / float64(tx)
		}
	}
	if loss < 0 {
		loss = 0
	} else if loss > 100 {
		loss = 100
	}

	res := ICMPProbeResult{
		Transmitted: tx,
		Received:    rx,
		LossPercent: loss,
	}

	if rttMatch := pingRTTRe.FindStringSubmatch(out); len(rttMatch) >= 4 {
		res.MinMs, _ = strconv.ParseFloat(rttMatch[1], 64)
		res.AvgMs, _ = strconv.ParseFloat(rttMatch[2], 64)
		res.MaxMs, _ = strconv.ParseFloat(rttMatch[3], 64)
		if len(rttMatch) >= 5 && rttMatch[4] != "" {
			res.JitterMs, _ = strconv.ParseFloat(rttMatch[4], 64)
		}
	}

	if res.JitterMs == 0 && rx >= 2 {
		matches := pingSampleRe.FindAllStringSubmatch(out, -1)
		if len(matches) >= 2 {
			samples := make([]float64, 0, len(matches))
			for _, m := range matches {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil {
					samples = append(samples, v)
				}
			}
			if len(samples) >= 2 {
				var sumDiff float64
				for i := 1; i < len(samples); i++ {
					sumDiff += math.Abs(samples[i] - samples[i-1])
				}
				res.JitterMs = sumDiff / float64(len(samples)-1)
			}
		}
	}

	return res, true
}

func classifyPingError(err error, out string) string {
	combined := strings.ToLower(err.Error() + " " + out)
	switch {
	case strings.Contains(combined, "operation not permitted"),
		strings.Contains(combined, "permission denied"),
		strings.Contains(combined, "cap_net_raw"):
		return fmt.Sprintf("icmp permission denied: %v", err)
	case strings.Contains(combined, "cannot assign requested address"),
		strings.Contains(combined, "network is unreachable"),
		strings.Contains(combined, "no route to host"),
		strings.Contains(combined, "address family not supported"):
		return fmt.Sprintf("address family unreachable: %v", err)
	default:
		return err.Error()
	}
}

// ProbeTCPConnect 使用纯 Go net.Dialer 顺序执行多次 TCP 建连并立即关闭，统计丢包率、P90 与疑似 SYN 重传次数。
func ProbeTCPConnect(ctx context.Context, addr string, family string, count int, timeout time.Duration) TCPProbeResult {
	if timeout <= 0 {
		timeout = defaultTCPTimeout
	}
	dialer := &net.Dialer{Timeout: timeout}
	return probeTCPConnectWithDialer(ctx, dialer.DialContext, time.Now, addr, family, count, timeout)
}

func probeTCPConnectWithDialer(ctx context.Context, dialContext DialContextFunc, now func() time.Time, addr string, family string, count int, timeout time.Duration) TCPProbeResult {
	normFamily, ok := normalizeFamily(family)
	trimmedAddr := strings.TrimSpace(addr)
	res := TCPProbeResult{
		Addr:   trimmedAddr,
		Family: normFamily,
	}
	if !ok {
		res.Family = strings.TrimSpace(family)
		res.Error = fmt.Sprintf("unsupported address family: %q", family)
		return res
	}
	if trimmedAddr == "" {
		res.Error = "empty target address"
		return res
	}
	if dialContext == nil {
		res.Error = "nil dial context"
		return res
	}
	if now == nil {
		now = time.Now
	}
	if timeout <= 0 {
		timeout = defaultTCPTimeout
	}
	count = normalizeDoctorCount(count)
	network := "tcp4"
	if normFamily == "v6" {
		network = "tcp6"
	}

	samples := make([]float64, 0, count)
	var lastErr error
	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			break
		}

		res.Attempts++
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		start := now()
		conn, err := dialContext(attemptCtx, network, trimmedAddr)
		elapsed := now().Sub(start)
		cancel()

		if err != nil {
			res.Failed++
			lastErr = err
			continue
		}
		_ = conn.Close()

		res.Succeeded++
		if elapsed >= synRetransThreshold {
			res.SuspectedSYNRetrans++
		}
		ms := float64(elapsed.Nanoseconds()) / 1e6
		if ms < 0 {
			ms = 0
		}
		samples = append(samples, ms)
	}

	if res.Attempts > 0 {
		res.LossPercent = float64(res.Failed) * 100 / float64(res.Attempts)
	}

	if len(samples) == 0 {
		if lastErr != nil {
			res.Error = lastErr.Error()
		} else {
			res.Error = "no successful tcp connections"
		}
		return res
	}

	res.Available = true
	slices.Sort(samples)
	res.MinMs = samples[0]
	res.MaxMs = samples[len(samples)-1]
	var sum float64
	for _, s := range samples {
		sum += s
	}
	res.AvgMs = sum / float64(len(samples))
	// nearest-rank P90（10 个样本时取排序后第 9 位），可敏感捕获 >=10% 的尾部 SYN 重传。
	idx := int(math.Ceil(0.90*float64(len(samples)))) - 1
	if idx < 0 {
		idx = 0
	} else if idx >= len(samples) {
		idx = len(samples) - 1
	}
	res.P90Ms = samples[idx]

	return res
}

// RunNetworkDoctor 执行只读内核体检与双栈 ICMP/TCP 探测，并输出防止负优化的规则化建议。
func RunNetworkDoctor(ctx context.Context, opts DoctorOptions) DoctorReport {
	peerPort := opts.PeerPort
	if peerPort <= 0 {
		peerPort = defaultPeerPort
	}
	count := normalizeDoctorCount(opts.Count)
	timeout := opts.TCPTimeout
	if timeout <= 0 {
		timeout = defaultTCPTimeout
	}
	dialContext := opts.DialContext
	if dialContext == nil {
		dialer := &net.Dialer{Timeout: timeout}
		dialContext = dialer.DialContext
	}
	runner := defaultRunner(opts.Runner)

	report := DoctorReport{
		Kernel:   InspectKernelNetwork(ctx, opts.RootDir, runner),
		Peer:     strings.TrimSpace(opts.Peer),
		PeerPort: peerPort,
	}

	v4Target, v6Target := resolveDoctorTargets(report.Peer, opts.PeerV4, opts.PeerV6)

	if !opts.SkipIPv4 && v4Target != "" {
		report.IPv4 = runStackProbe(ctx, runner, dialContext, v4Target, "v4", peerPort, count, timeout, opts.SkipICMP, opts.SkipTCP)
	}
	if !opts.SkipIPv6 && v6Target != "" {
		report.IPv6 = runStackProbe(ctx, runner, dialContext, v6Target, "v6", peerPort, count, timeout, opts.SkipICMP, opts.SkipTCP)
	}

	report.Advices = buildDoctorAdvices(report)
	return report
}

func runStackProbe(
	ctx context.Context,
	runner Runner,
	dialContext DialContextFunc,
	target string,
	family string,
	port int,
	count int,
	timeout time.Duration,
	skipICMP bool,
	skipTCP bool,
) *StackProbeSummary {
	summary := &StackProbeSummary{Target: target}
	if !skipICMP {
		summary.ICMP = ProbeICMP(ctx, runner, target, family, count)
	}
	if !skipTCP {
		addr := net.JoinHostPort(target, strconv.Itoa(port))
		summary.TCP = probeTCPConnectWithDialer(ctx, dialContext, time.Now, addr, family, count, timeout)
	}
	return summary
}

func resolveDoctorTargets(peer, peerV4, peerV6 string) (v4, v6 string) {
	v4 = strings.TrimSpace(peerV4)
	v6 = strings.TrimSpace(peerV6)
	p := strings.TrimSpace(peer)
	if p == "" {
		return v4, v6
	}
	if addr, err := netip.ParseAddr(p); err == nil {
		if addr.Is4() {
			if v4 == "" {
				v4 = addr.String()
			}
			return v4, v6
		}
		if addr.Is6() && !addr.Is4In6() {
			if v6 == "" {
				v6 = addr.String()
			}
			return v4, v6
		}
	}
	if v4 == "" {
		v4 = p
	}
	if v6 == "" {
		v6 = p
	}
	return v4, v6
}

func buildDoctorAdvices(report DoctorReport) []DoctorAdvice {
	advices := make([]DoctorAdvice, 0)

	if shouldWarnIPv6Unstable(report.IPv4, report.IPv6) {
		reasons := ipv6UnstableReasons(report.IPv4, report.IPv6)
		advices = append(advices, DoctorAdvice{
			Level: "warn",
			Code:  "ipv6_unstable_avoid_single_urltest",
			Message: fmt.Sprintf(
				"检测到 IPv6 链路不稳定（%s）：请勿将 output_ip_mode 设为纯 v6 或把 v6 混入单一 urltest；建议改用 output_ip_mode=both（分栈隔离），或启用 Cloudflare 优选边缘 cdn_addresses，并保守评估 Hysteria-2 Brutal。",
				strings.Join(reasons, "；"),
			),
		})
	}

	if shouldRecommendCDNForIPv4(report.IPv4) {
		advices = append(advices, DoctorAdvice{
			Level:   "recommend",
			Code:    "ipv4_high_rtt_loss_use_cdn",
			Message: fmt.Sprintf("检测到 IPv4 延迟偏高且存在丢包（%s）：建议实测并配置 Cloudflare 优选边缘列表 cdn_addresses 以规避绕路劣化。", ipv4LossSummary(report.IPv4)),
		})
	}

	if !report.Kernel.BBREnabled || !report.Kernel.FQEnabled {
		cc := report.Kernel.CongestionControl
		if cc == "" {
			cc = "unknown"
		}
		qdisc := report.Kernel.DefaultQdisc
		if qdisc == "" {
			qdisc = "unknown"
		}
		advices = append(advices, DoctorAdvice{
			Level:   "recommend",
			Code:    "enable_bbr_fq",
			Message: fmt.Sprintf("当前拥塞控制为 %s、默认队列算法为 %s，未同时启用 BBR + fq；建议开启 BBR + fq 以提升弱网吞吐稳定性。", cc, qdisc),
		})
	}

	if !report.Kernel.TCPBrutalAvailable {
		advices = append(advices, DoctorAdvice{
			Level:   "info",
			Code:    "no_tcp_brutal_prefer_hy2",
			Message: "系统未检测到 tcp_brutal 内核模块；抗高丢包场景建议优先使用零内核依赖的 Hysteria-2。",
		})
	}

	return advices
}

func shouldWarnIPv6Unstable(v4, v6 *StackProbeSummary) bool {
	if v6 == nil {
		return false
	}
	if v6.ICMP.Available && v6.ICMP.Transmitted > 0 && v6.ICMP.LossPercent >= ipv6HighLossThresholdPercent {
		return true
	}
	if v6.TCP.Attempts > 0 && v6.TCP.LossPercent >= ipv6HighLossThresholdPercent {
		return true
	}
	if v4 != nil && v6TCPP90SignificantlyHigher(v6.TCP, v4.TCP) {
		return true
	}
	return false
}

func v6TCPP90SignificantlyHigher(v6TCP, v4TCP TCPProbeResult) bool {
	if !v6TCP.Available || v6TCP.Succeeded == 0 || !v4TCP.Available || v4TCP.Succeeded == 0 {
		return false
	}
	if v6TCP.P90Ms >= v4TCP.P90Ms*1.5 && v6TCP.P90Ms-v4TCP.P90Ms >= 100 {
		return true
	}
	if v6TCP.SuspectedSYNRetrans > v4TCP.SuspectedSYNRetrans && v6TCP.P90Ms > v4TCP.P90Ms {
		return true
	}
	return false
}

func ipv6UnstableReasons(v4, v6 *StackProbeSummary) []string {
	reasons := make([]string, 0, 3)
	if v6.ICMP.Available && v6.ICMP.Transmitted > 0 && v6.ICMP.LossPercent >= ipv6HighLossThresholdPercent {
		reasons = append(reasons, fmt.Sprintf("ICMP 丢包 %.1f%%", v6.ICMP.LossPercent))
	}
	if v6.TCP.Attempts > 0 && v6.TCP.LossPercent >= ipv6HighLossThresholdPercent {
		reasons = append(reasons, fmt.Sprintf("TCP 建连失败率 %.1f%%", v6.TCP.LossPercent))
	}
	if v4 != nil && v6TCPP90SignificantlyHigher(v6.TCP, v4.TCP) {
		reasons = append(reasons, fmt.Sprintf("TCP P90 %.0fms 显著高于 IPv4 %.0fms（疑似 SYN 重传 %d 次）", v6.TCP.P90Ms, v4.TCP.P90Ms, v6.TCP.SuspectedSYNRetrans))
	}
	return reasons
}

func shouldRecommendCDNForIPv4(v4 *StackProbeSummary) bool {
	if v4 == nil {
		return false
	}
	icmpHit := v4.ICMP.Available && v4.ICMP.Received > 0 && v4.ICMP.AvgMs > ipv4HighRTTThresholdMs && v4.ICMP.LossPercent > 0
	tcpHit := v4.TCP.Available && v4.TCP.Succeeded > 0 && v4.TCP.AvgMs > ipv4HighRTTThresholdMs && v4.TCP.LossPercent > 0
	return icmpHit || tcpHit
}

func ipv4LossSummary(v4 *StackProbeSummary) string {
	parts := make([]string, 0, 2)
	if v4.ICMP.Available && v4.ICMP.Received > 0 && v4.ICMP.AvgMs > ipv4HighRTTThresholdMs && v4.ICMP.LossPercent > 0 {
		parts = append(parts, fmt.Sprintf("ICMP 均值 %.0fms / 丢包 %.1f%%", v4.ICMP.AvgMs, v4.ICMP.LossPercent))
	}
	if v4.TCP.Available && v4.TCP.Succeeded > 0 && v4.TCP.AvgMs > ipv4HighRTTThresholdMs && v4.TCP.LossPercent > 0 {
		parts = append(parts, fmt.Sprintf("TCP 均值 %.0fms / 丢包 %.1f%%", v4.TCP.AvgMs, v4.TCP.LossPercent))
	}
	return strings.Join(parts, "，")
}

func readSysctlValue(ctx context.Context, root string, runner Runner, procRelPath, sysctlKey string) string {
	if data, err := os.ReadFile(filepath.Join(root, procRelPath)); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	if out, err := runner.Run(ctx, "sysctl", "-n", sysctlKey); err == nil {
		return strings.TrimSpace(out)
	}
	return ""
}

func normalizeFamily(family string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(family)) {
	case "v4", "ipv4", "4":
		return "v4", true
	case "v6", "ipv6", "6":
		return "v6", true
	default:
		return "", false
	}
}

func normalizeDoctorCount(count int) int {
	if count <= 0 {
		return defaultDoctorCount
	}
	if count > maxDoctorCount {
		return maxDoctorCount
	}
	return count
}
