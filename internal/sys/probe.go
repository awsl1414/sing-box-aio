package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// InitSystem 表示宿主机 Init 服务管理器类型。
type InitSystem string

const (
	InitSystemd InitSystem = "systemd"
	InitOpenRC  InitSystem = "openrc"
	InitUnknown InitSystem = "unknown"
)

const (
	// DefaultNAT64DNS 是纯 IPv6 环境下默认使用的公共 DNS64 解析器地址。
	DefaultNAT64DNS = "2a00:1098:2b::1"

	defaultProbeTimeout    = 4 * time.Second
	defaultGeoProbeTimeout = 5 * time.Second
	maxIPResponseBytes     = 128
	maxGeoResponseBytes    = 16 * 1024
)

var (
	defaultIPv4Endpoints = []string{
		"https://api4.ipify.org",
		"https://ipv4.icanhazip.com",
		"https://4.ident.me",
	}
	defaultIPv6Endpoints = []string{
		"https://api6.ipify.org",
		"https://ipv6.icanhazip.com",
		"https://6.ident.me",
	}
	defaultGeoEndpoints = []string{
		"https://ipinfo.io/json",
		"https://ipapi.co/json/",
	}
)

// GeoInfo 描述公网出口 IP 归属地与自治系统信息。
type GeoInfo struct {
	IP          string `json:"ip,omitempty"`
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	ASN         string `json:"asn,omitempty"`
	Org         string `json:"org,omitempty"`
}

// HostInfo 汇总宿主机系统、内核、拥塞控制与公网 IP 探测结果。
type HostInfo struct {
	OSID              string     `json:"os_id"`
	OSName            string     `json:"os_name"`
	OSVersion         string     `json:"os_version"`
	Arch              string     `json:"arch"`
	InitSystem        InitSystem `json:"init_system"`
	KernelVersion     string     `json:"kernel_version"`
	KTLSSupported     bool       `json:"ktls_supported"`
	CongestionControl string     `json:"congestion_control"`
	BBREnabled        bool       `json:"bbr_enabled"`
	PublicIPv4        string     `json:"public_ipv4"`
	PublicIPv6        string     `json:"public_ipv6"`
	PreferOutputIP    string     `json:"prefer_output_ip"`
	IPv6Only          bool       `json:"ipv6_only,omitempty"`
	Geo               GeoInfo    `json:"geo,omitempty"`
}

// ProbeOptions 控制环境与公网 IP 探测行为，支持注入测试替身与根目录前缀。
type ProbeOptions struct {
	Runner        Runner
	RootDir       string
	HTTPClient    *http.Client
	IPv4Endpoints []string
	IPv6Endpoints []string
	GeoEndpoints  []string
	Arch          string
	SkipPublicIP  bool
	DetectGeo     bool
}

// ProbeHost 探测宿主机发行版、架构、Init、内核 kTLS、BBR 及公网双栈地址。
func ProbeHost(ctx context.Context, opts ProbeOptions) (HostInfo, error) {
	if err := ctx.Err(); err != nil {
		return HostInfo{}, err
	}

	runner := defaultRunner(opts.Runner)
	root := normalizeRootDir(opts.RootDir)

	arch := opts.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}

	info := HostInfo{
		Arch:           NormalizeArch(arch),
		InitSystem:     DetectInitSystem(root, runner),
		PreferOutputIP: "v4",
	}

	if data, err := os.ReadFile(filepath.Join(root, "etc/os-release")); err == nil {
		info.OSID, info.OSName, info.OSVersion = ParseOSRelease(string(data))
	} else if data, err := os.ReadFile(filepath.Join(root, "usr/lib/os-release")); err == nil {
		info.OSID, info.OSName, info.OSVersion = ParseOSRelease(string(data))
	}

	info.KernelVersion = readKernelVersion(ctx, root, runner)
	info.KTLSSupported = SupportsKTLS(info.KernelVersion)

	info.CongestionControl = readCongestionControl(ctx, root, runner)
	info.BBREnabled = strings.HasPrefix(strings.ToLower(info.CongestionControl), "bbr")

	if !opts.SkipPublicIP {
		info.PublicIPv4, info.PublicIPv6, info.PreferOutputIP = DetectPublicIPs(ctx, opts)
		info.IPv6Only = IsIPv6Only(info.PublicIPv4, info.PublicIPv6)
	}
	if opts.DetectGeo {
		// 归属地探测仅作为增强信息，网络异常时不阻断初始化流程。
		if geo, err := DetectPublicGeo(ctx, opts); err == nil {
			info.Geo = geo
		}
	}

	return info, ctx.Err()
}

// ParseOSRelease 解析 /etc/os-release 内容，优先使用 PRETTY_NAME 作为展示名。
func ParseOSRelease(content string) (id, name, version string) {
	var prettyName string
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = unquoteOSReleaseValue(strings.TrimSpace(v))
		switch k {
		case "ID":
			id = strings.ToLower(v)
		case "PRETTY_NAME":
			prettyName = v
		case "NAME":
			if name == "" {
				name = v
			}
		case "VERSION_ID":
			version = v
		}
	}
	if prettyName != "" {
		name = prettyName
	}
	return id, name, version
}

func unquoteOSReleaseValue(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		quote := s[0]
		s = s[1 : len(s)-1]
		if quote == '"' {
			s = strings.ReplaceAll(s, `\"`, `"`)
			s = strings.ReplaceAll(s, `\\`, `\`)
		}
	}
	return s
}

// NormalizeArch 将常见内核架构名归一化为 amd64 / arm64。
func NormalizeArch(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return strings.ToLower(strings.TrimSpace(arch))
	}
}

// ParseKernelVersion 从内核版本字符串提取主次版本号（如 "7.0.0-1017-oracle" -> 7, 0）。
func ParseKernelVersion(raw string) (major, minor int, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, false
	}

	readDigits := func(in string) (int, string, bool) {
		i := 0
		for i < len(in) && in[i] >= '0' && in[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, in, false
		}
		n, err := strconv.Atoi(in[:i])
		if err != nil {
			return 0, in, false
		}
		return n, in[i:], true
	}

	major, rest, ok := readDigits(s)
	if !ok {
		return 0, 0, false
	}
	if len(rest) == 0 || rest[0] != '.' {
		return major, 0, true
	}
	minor, _, ok = readDigits(rest[1:])
	if !ok {
		return major, 0, true
	}
	return major, minor, true
}

// SupportsKTLS 判断内核版本是否达到 Linux 5.1+ kTLS 最低要求。
func SupportsKTLS(kernelVersion string) bool {
	major, minor, ok := ParseKernelVersion(kernelVersion)
	if !ok {
		return false
	}
	return major > 5 || (major == 5 && minor >= 1)
}

// DetectInitSystem 探测 Init 系统；优先检查 rootDir 特征文件以避免受测试宿主机环境干扰。
func DetectInitSystem(rootDir string, runner Runner) InitSystem {
	root := normalizeRootDir(rootDir)

	if comm, err := os.ReadFile(filepath.Join(root, "proc/1/comm")); err == nil {
		switch strings.TrimSpace(string(comm)) {
		case "systemd":
			return InitSystemd
		case "openrc-init":
			return InitOpenRC
		}
	}

	if isDir(filepath.Join(root, "run/systemd/system")) {
		return InitSystemd
	}
	if isDir(filepath.Join(root, "run/openrc")) {
		return InitOpenRC
	}

	r := defaultRunner(runner)
	if _, err := r.LookPath("systemctl"); err == nil {
		return InitSystemd
	}
	if _, err := r.LookPath("rc-service"); err == nil {
		return InitOpenRC
	}
	return InitUnknown
}

// DetectPublicIPs 并发探测公网 IPv4/IPv6 并返回推荐的 prefer_output_ip。
func DetectPublicIPs(ctx context.Context, opts ProbeOptions) (ipv4, ipv6, prefer string) {
	v4Endpoints := opts.IPv4Endpoints
	if len(v4Endpoints) == 0 {
		v4Endpoints = defaultIPv4Endpoints
	}
	v6Endpoints := opts.IPv6Endpoints
	if len(v6Endpoints) == 0 {
		v6Endpoints = defaultIPv6Endpoints
	}

	v4Client := opts.HTTPClient
	v6Client := opts.HTTPClient
	if v4Client == nil {
		v4Client = newStackHTTPClient("tcp4", defaultProbeTimeout)
	}
	if v6Client == nil {
		v6Client = newStackHTTPClient("tcp6", defaultProbeTimeout)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ipv4 = fetchFirstValidIP(ctx, v4Client, v4Endpoints, false)
	}()
	go func() {
		defer wg.Done()
		ipv6 = fetchFirstValidIP(ctx, v6Client, v6Endpoints, true)
	}()
	wg.Wait()

	return ipv4, ipv6, DefaultPreferOutputIP(ipv4, ipv6)
}

// IsIPv6Only 判断探测结果是否为纯 IPv6 环境。
func IsIPv6Only(ipv4, ipv6 string) bool {
	return strings.TrimSpace(ipv4) == "" && strings.TrimSpace(ipv6) != ""
}

// DefaultPreferOutputIP 根据探测到的地址族给出默认输出优先级：仅 IPv6 可用时选 v6，其余默认 v4。
func DefaultPreferOutputIP(ipv4, ipv6 string) string {
	if IsIPv6Only(ipv4, ipv6) {
		return "v6"
	}
	return "v4"
}

// DetectPublicGeo 通过多源 JSON 接口探测公网 IP 归属地与 ASN，单源超时 5 秒并支持自动回退。
func DetectPublicGeo(ctx context.Context, opts ProbeOptions) (GeoInfo, error) {
	if err := ctx.Err(); err != nil {
		return GeoInfo{}, err
	}
	endpoints := opts.GeoEndpoints
	if len(endpoints) == 0 {
		endpoints = defaultGeoEndpoints
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultGeoProbeTimeout}
	}

	var lastErr error
	for _, endpoint := range endpoints {
		if err := ctx.Err(); err != nil {
			return GeoInfo{}, err
		}
		reqCtx, cancel := context.WithTimeout(ctx, defaultGeoProbeTimeout)
		geo, err := fetchSingleGeo(reqCtx, client, endpoint)
		cancel()
		if err == nil {
			return geo, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no geo endpoints configured")
	}
	return GeoInfo{}, fmt.Errorf("detect public geo: %w", lastErr)
}

func fetchSingleGeo(ctx context.Context, client *http.Client, endpoint string) (GeoInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GeoInfo{}, fmt.Errorf("build request for %s: %w", endpoint, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sing-box-aio")

	resp, err := client.Do(req)
	if err != nil {
		return GeoInfo{}, fmt.Errorf("request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return GeoInfo{}, fmt.Errorf("request %s: status %d", endpoint, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGeoResponseBytes))
	if err != nil {
		return GeoInfo{}, fmt.Errorf("read %s: %w", endpoint, err)
	}

	var payload struct {
		IP          string `json:"ip"`
		Country     string `json:"country"`
		CountryName string `json:"country_name"`
		CountryCode string `json:"country_code"`
		Region      string `json:"region"`
		City        string `json:"city"`
		ASN         string `json:"asn"`
		Org         string `json:"org"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return GeoInfo{}, fmt.Errorf("decode %s: %w", endpoint, err)
	}

	geo := GeoInfo{
		IP:          strings.TrimSpace(payload.IP),
		Country:     strings.TrimSpace(payload.CountryName),
		CountryCode: strings.ToUpper(strings.TrimSpace(payload.CountryCode)),
		Region:      strings.TrimSpace(payload.Region),
		City:        strings.TrimSpace(payload.City),
		ASN:         strings.TrimSpace(payload.ASN),
		Org:         strings.TrimSpace(payload.Org),
	}
	if rawCountry := strings.TrimSpace(payload.Country); rawCountry != "" {
		// ipinfo.io 仅返回两位 ISO 国家码字段 country。
		if isASCIIAlpha2(rawCountry) {
			if geo.CountryCode == "" {
				geo.CountryCode = strings.ToUpper(rawCountry)
			}
			if geo.Country == "" {
				geo.Country = strings.ToUpper(rawCountry)
			}
		} else if geo.Country == "" {
			geo.Country = rawCountry
		}
	}
	// ipinfo.io 将 ASN 与组织合并在 org 字段（例如 "AS13335 Cloudflare, Inc."）。
	if geo.ASN == "" && geo.Org != "" {
		if asn, org, ok := splitASNOrg(geo.Org); ok {
			geo.ASN = asn
			geo.Org = org
		}
	}
	if geo.IP == "" && geo.CountryCode == "" && geo.Country == "" && geo.ASN == "" && geo.Org == "" {
		return GeoInfo{}, fmt.Errorf("decode %s: empty geo payload", endpoint)
	}
	return geo, nil
}

func isASCIIAlpha2(s string) bool {
	if len(s) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

func splitASNOrg(raw string) (asn, org string, ok bool) {
	head, tail, hasSpace := strings.Cut(strings.TrimSpace(raw), " ")
	if len(head) <= 2 || !strings.HasPrefix(strings.ToUpper(head), "AS") {
		return "", "", false
	}
	for i := 2; i < len(head); i++ {
		if head[i] < '0' || head[i] > '9' {
			return "", "", false
		}
	}
	if !hasSpace {
		return strings.ToUpper(head), "", true
	}
	return strings.ToUpper(head), strings.TrimSpace(tail), true
}

func newStackHTTPClient(network string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2: true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func fetchFirstValidIP(ctx context.Context, client *http.Client, endpoints []string, wantV6 bool) string {
	for _, endpoint := range endpoints {
		if ctx.Err() != nil {
			return ""
		}
		reqCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
		ip := fetchSingleIP(reqCtx, client, endpoint, wantV6)
		cancel()
		if ip != "" {
			return ip
		}
	}
	return ""
}

func fetchSingleIP(ctx context.Context, client *http.Client, endpoint string, wantV6 bool) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIPResponseBytes))
	if err != nil {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(string(body)))
	if err != nil {
		return ""
	}
	if wantV6 {
		if !addr.Is6() || addr.Is4In6() {
			return ""
		}
	} else if !addr.Is4() {
		return ""
	}
	return addr.String()
}

func readKernelVersion(ctx context.Context, root string, runner Runner) string {
	if data, err := os.ReadFile(filepath.Join(root, "proc/sys/kernel/osrelease")); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	if out, err := runner.Run(ctx, "uname", "-r"); err == nil {
		return strings.TrimSpace(out)
	}
	return ""
}

func readCongestionControl(ctx context.Context, root string, runner Runner) string {
	if data, err := os.ReadFile(filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control")); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			return v
		}
	}
	if out, err := runner.Run(ctx, "sysctl", "-n", "net.ipv4.tcp_congestion_control"); err == nil {
		return strings.TrimSpace(out)
	}
	return ""
}

func normalizeRootDir(root string) string {
	if strings.TrimSpace(root) == "" {
		return "/"
	}
	return root
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
