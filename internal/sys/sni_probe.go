package sys

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultSNIProbeTimeout 是单次 Reality SNI TLS 握手探测的默认超时时间。
	DefaultSNIProbeTimeout = 3 * time.Second

	maxSNIProbeConcurrency = 16
)

// DefaultRealitySNICandidates 是经纯国内无代理实测的 Reality 伪装域名候选池。
var DefaultRealitySNICandidates = []string{
	"learn.microsoft.com",
	"www.nvidia.com",
	"www.icloud.com",
	"addons.mozilla.org",
	"www.amd.com",
	"www.oracle.com",
	"www.sony.co.jp",
	"music.apple.com",
}

// SNIProbeResult 描述单个 Reality 伪装域名在本机出口下的 TLS 1.3 + h2 实测结果。
type SNIProbeResult struct {
	Host        string `json:"host"`
	OK          bool   `json:"ok"`
	TLSVersion  string `json:"tls_version"`
	ALPN        string `json:"alpn"`
	HandshakeMS int64  `json:"handshake_ms"`
	ResolvedIP  string `json:"resolved_ip,omitempty"`
	Note        string `json:"note,omitempty"`
}

// SNITLSDialFunc 定义可注入的 TLS 拨号函数，便于离线单元测试替代公网握手。
type SNITLSDialFunc func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error)

type tlsConnectionStater interface {
	ConnectionState() tls.ConnectionState
}

// ProbeRealitySNI 使用标准库 tls.Dialer 对单个候选域名执行 TLS 1.3 + h2 握手探测。
func ProbeRealitySNI(ctx context.Context, host string, timeout time.Duration) SNIProbeResult {
	return ProbeRealitySNIWithDialer(ctx, host, timeout, defaultSNITLSDial)
}

func defaultSNITLSDial(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{},
		Config:    cfg,
	}
	return dialer.DialContext(ctx, network, addr)
}

// ProbeRealitySNIWithDialer 使用注入的 TLS 拨号函数探测单个候选域名。
func ProbeRealitySNIWithDialer(ctx context.Context, host string, timeout time.Duration, dial SNITLSDialFunc) SNIProbeResult {
	rawHost := strings.TrimSpace(host)
	res := SNIProbeResult{
		Host: rawHost,
	}
	if rawHost == "" {
		res.Note = "域名为空"
		return res
	}
	if dial == nil {
		dial = defaultSNITLSDial
	}
	if timeout <= 0 {
		timeout = DefaultSNIProbeTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}

	serverName, dialAddr := normalizeSNITarget(rawHost)
	res.Host = rawHost

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cfg := &tls.Config{
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
	}

	start := time.Now()
	conn, err := dial(probeCtx, "tcp", dialAddr, cfg)
	res.HandshakeMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Note = classifySNIProbeError(probeCtx, err)
		return res
	}
	defer func() { _ = conn.Close() }()

	if addr := conn.RemoteAddr(); addr != nil {
		if ip, _, splitErr := net.SplitHostPort(addr.String()); splitErr == nil {
			res.ResolvedIP = ip
		} else {
			res.ResolvedIP = addr.String()
		}
	}

	stater, ok := conn.(tlsConnectionStater)
	if !ok {
		res.Note = "无法读取 TLS 握手状态"
		return res
	}

	cs := stater.ConnectionState()
	res.TLSVersion = formatTLSVersion(cs.Version)
	res.ALPN = cs.NegotiatedProtocol

	if cs.Version != tls.VersionTLS13 {
		if cs.Version == tls.VersionTLS12 {
			res.Note = "仅支持 TLS 1.2，不满足 Reality 要求的 TLS 1.3"
		} else if res.TLSVersion != "" {
			res.Note = fmt.Sprintf("仅支持 %s，不满足 Reality 要求的 TLS 1.3", res.TLSVersion)
		} else {
			res.Note = "未协商到 TLS 1.3，不满足 Reality 要求"
		}
		return res
	}

	if cs.NegotiatedProtocol != "h2" {
		if cs.NegotiatedProtocol != "" {
			res.Note = fmt.Sprintf("仅协商 %s，不支持 h2（不建议用于 Reality）", cs.NegotiatedProtocol)
		} else {
			res.Note = "未协商 ALPN h2（不建议用于 Reality）"
		}
		return res
	}

	res.OK = true
	res.Note = "支持 TLS 1.3 与 h2"
	return res
}

// ProbeRealitySNIs 并发探测全部候选域名，按合格优先 + 握手延迟升序返回。
func ProbeRealitySNIs(ctx context.Context, hosts []string, timeout time.Duration) []SNIProbeResult {
	return ProbeRealitySNIsWithDialer(ctx, hosts, timeout, defaultSNITLSDial)
}

// ProbeRealitySNIsWithDialer 使用注入的 TLS 拨号函数并发探测多个候选域名并排序返回。
func ProbeRealitySNIsWithDialer(ctx context.Context, hosts []string, timeout time.Duration, dial SNITLSDialFunc) []SNIProbeResult {
	cleaned := normalizeSNICandidates(hosts)
	if len(cleaned) == 0 {
		return []SNIProbeResult{}
	}
	if timeout <= 0 {
		timeout = DefaultSNIProbeTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}

	results := make([]SNIProbeResult, len(cleaned))
	sem := make(chan struct{}, min(len(cleaned), maxSNIProbeConcurrency))
	var wg sync.WaitGroup

	for i, h := range cleaned {
		wg.Add(1)
		go func(idx int, host string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = ProbeRealitySNIWithDialer(ctx, host, timeout, dial)
		}(i, h)
	}
	wg.Wait()

	sortSNIProbeResults(results)
	return results
}

func sortSNIProbeResults(results []SNIProbeResult) {
	sort.Slice(results, func(i, j int) bool {
		if results[i].OK != results[j].OK {
			return results[i].OK
		}
		if results[i].HandshakeMS != results[j].HandshakeMS {
			return results[i].HandshakeMS < results[j].HandshakeMS
		}
		return results[i].Host < results[j].Host
	})
}

func normalizeSNICandidates(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	seen := make(map[string]struct{}, len(hosts))
	for _, raw := range hosts {
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		key := strings.ToLower(h)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, h)
	}
	return out
}

func normalizeSNITarget(host string) (serverName, dialAddr string) {
	if h, p, err := net.SplitHostPort(host); err == nil && h != "" && p != "" {
		return h, net.JoinHostPort(h, p)
	}
	return host, net.JoinHostPort(host, "443")
}

func classifySNIProbeError(ctx context.Context, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "连接超时"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "连接超时"
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return "探测已取消"
	}
	return fmt.Sprintf("连接失败：%s", err.Error())
}

func formatTLSVersion(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLSv1.3"
	case tls.VersionTLS12:
		return "TLSv1.2"
	case tls.VersionTLS11:
		return "TLSv1.1"
	case tls.VersionTLS10:
		return "TLSv1.0"
	default:
		if v == 0 {
			return ""
		}
		return fmt.Sprintf("0x%04x", v)
	}
}
