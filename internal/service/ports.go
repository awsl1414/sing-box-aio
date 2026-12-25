package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	randomPortMin = 10000
	randomPortMax = 60000
)

var (
	cloudflareTLSPorts  = []int{443, 2053, 2083, 2087, 2096, 8443}
	cloudflareHTTPPorts = []int{80, 8080, 8880, 2052, 2082, 2086, 2095}
)

// PortSetOptions 控制端口变更的可选校验策略。
type PortSetOptions struct {
	Force bool
}

// ProtoEnableOptions 控制协议启用时的端口冲突处理策略。
type ProtoEnableOptions struct {
	Force      bool
	RandomPort bool
	PreferCDN  bool
}

// PortSetResult 汇总随机空闲端口分配与原子应用结果。
type PortSetResult struct {
	Protocol string       `json:"protocol"`
	Port     int          `json:"port"`
	Apply    *ApplyResult `json:"apply,omitempty"`
	Warnings []string     `json:"warnings,omitempty"`
}

func (s *Service) portAvailableFunc(override func(network string, port int) bool) func(network string, port int) bool {
	if override != nil {
		return override
	}
	if s.deps.PortAvailable != nil {
		return s.deps.PortAvailable
	}
	return defaultPortAvailable
}

func defaultPortAvailable(network string, port int) bool {
	if port < 1 || port > 65535 {
		return false
	}
	netName := strings.ToLower(strings.TrimSpace(network))
	addr := fmt.Sprintf(":%d", port)
	if strings.HasPrefix(netName, "udp") {
		pc, err := net.ListenPacket(netName, addr)
		if err != nil {
			return false
		}
		_ = pc.Close()
		return true
	}
	ln, err := net.Listen(netName, addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func protocolNetworks(st *state.State, proto string) ([]string, bool) {
	switch proto {
	case "vless_reality", "anytls", "vmess_ws", "shadowtls_ss2022", "vless_httpupgrade_ech":
		return []string{"tcp"}, true
	case "hysteria2", "tuic_v5":
		return []string{"udp"}, true
	case "naive":
		if st != nil && st.Protocols.Naive.QUIC {
			return []string{"tcp", "udp"}, true
		}
		return []string{"tcp"}, true
	default:
		return nil, false
	}
}

func protocolPortAndEnabled(st *state.State, proto string) (port int, enabled bool, ok bool) {
	if st == nil {
		return 0, false, false
	}
	p := st.Protocols
	switch proto {
	case "vless_reality":
		return p.VLESSReality.Port, p.VLESSReality.Enabled, true
	case "hysteria2":
		return p.Hysteria2.Port, p.Hysteria2.Enabled, true
	case "anytls":
		return p.AnyTLS.Port, p.AnyTLS.Enabled, true
	case "tuic_v5":
		return p.TUICv5.Port, p.TUICv5.Enabled, true
	case "vmess_ws":
		return p.VMessWS.Port, p.VMessWS.Enabled, true
	case "naive":
		return p.Naive.Port, p.Naive.Enabled, true
	case "shadowtls_ss2022":
		return p.ShadowTLSSS2022.Port, p.ShadowTLSSS2022.Enabled, true
	case "vless_httpupgrade_ech":
		return p.VLESSHTTPUpgradeECH.Port, p.VLESSHTTPUpgradeECH.Enabled, true
	default:
		return 0, false, false
	}
}

func setProtocolPort(st *state.State, proto string, port int) error {
	switch proto {
	case "vless_reality":
		st.Protocols.VLESSReality.Port = port
	case "hysteria2":
		st.Protocols.Hysteria2.Port = port
	case "anytls":
		st.Protocols.AnyTLS.Port = port
	case "tuic_v5":
		st.Protocols.TUICv5.Port = port
	case "vmess_ws":
		st.Protocols.VMessWS.Port = port
	case "naive":
		st.Protocols.Naive.Port = port
	case "shadowtls_ss2022":
		st.Protocols.ShadowTLSSS2022.Port = port
	case "vless_httpupgrade_ech":
		st.Protocols.VLESSHTTPUpgradeECH.Port = port
	default:
		return app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	return nil
}

func stateUsedPortsByNetwork(st *state.State, excludeProto string) map[string]map[int]string {
	used := map[string]map[int]string{
		"tcp": {},
		"udp": {},
	}
	if st == nil {
		return used
	}
	add := func(netName string, port int, owner string) {
		if port > 0 {
			used[netName][port] = owner
		}
	}
	allProtos := []string{
		"vless_reality",
		"hysteria2",
		"anytls",
		"tuic_v5",
		"vmess_ws",
		"naive",
		"shadowtls_ss2022",
		"vless_httpupgrade_ech",
	}
	for _, name := range allProtos {
		if name == excludeProto {
			continue
		}
		port, enabled, ok := protocolPortAndEnabled(st, name)
		if !ok || !enabled {
			continue
		}
		nets, _ := protocolNetworks(st, name)
		for _, n := range nets {
			add(n, port, name)
		}
		if name == "tuic_v5" {
			for _, ep := range st.Protocols.TUICv5.ExtraPorts {
				add("udp", ep, name)
			}
		}
	}
	if st.Subscription.Server.Enabled {
		if _, portStr, err := net.SplitHostPort(strings.TrimSpace(st.Subscription.Server.Listen)); err == nil {
			if port, err := strconv.Atoi(portStr); err == nil && port > 0 {
				add("tcp", port, "sub-server")
			}
		}
	}
	return used
}

// checkPortConflict 同时检查 state.json 同传输层冲突与宿主机实时端口占用；
// 当 exemptHostSelf 为 true 时仅跳过宿主机占用检测（用于已启用协议维持自身原端口）。
func (s *Service) checkPortConflict(st *state.State, proto string, port int, force, exemptHostSelf bool) error {
	return s.checkPortConflictWithFlag(st, proto, port, force, exemptHostSelf, "--random")
}

func (s *Service) checkPortConflictWithFlag(st *state.State, proto string, port int, force, exemptHostSelf bool, randomFlag string) error {
	if strings.TrimSpace(randomFlag) == "" {
		randomFlag = "--random"
	}
	if err := validateTCPUDPPort(port); err != nil {
		return err
	}
	nets, ok := protocolNetworks(st, proto)
	if !ok {
		return app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	used := stateUsedPortsByNetwork(st, proto)
	for _, netName := range nets {
		if owner, exists := used[netName][port]; exists {
			return app.ValidationError(
				"port_in_use",
				fmt.Sprintf("端口 %d/%s 已被 %s 占用，请更换端口或使用 %s 分配空闲端口", port, netName, owner, randomFlag),
				nil,
			)
		}
	}
	if force || exemptHostSelf {
		return nil
	}
	availFn := s.portAvailableFunc(nil)
	for _, netName := range nets {
		if !availFn(netName, port) {
			return app.ValidationError(
				"port_in_use",
				fmt.Sprintf("宿主机端口 %d/%s 当前已被其他进程占用（可使用 %s 自动分配或 --force 跳过检测）", port, netName, randomFlag),
				nil,
			)
		}
	}
	return nil
}

func cdnRecommendedPorts(st *state.State, proto string) ([]int, bool) {
	if st == nil {
		return nil, false
	}
	switch proto {
	case "vmess_ws":
		cfg := st.Protocols.VMessWS
		if strings.TrimSpace(cfg.CDNHost) == "" && strings.TrimSpace(cfg.CDNAddress) == "" && len(cfg.CDNAddresses) == 0 {
			return nil, false
		}
		if cfg.TLS {
			return cloudflareTLSPorts, true
		}
		return cloudflareHTTPPorts, true
	case "vless_httpupgrade_ech":
		return cloudflareTLSPorts, true
	default:
		return nil, false
	}
}

func cdnPortWarning(st *state.State, proto string, port int) string {
	allowed, needCheck := cdnRecommendedPorts(st, proto)
	if !needCheck || slices.Contains(allowed, port) {
		return ""
	}
	parts := make([]string, len(allowed))
	for i, p := range allowed {
		parts[i] = strconv.Itoa(p)
	}
	mode := "HTTPS/TLS"
	if proto == "vmess_ws" && !st.Protocols.VMessWS.TLS {
		mode = "HTTP"
	}
	return fmt.Sprintf("协议 %s 当前端口 %d 不在 Cloudflare %s 标准端口列表中，推荐使用: %s", proto, port, mode, strings.Join(parts, ", "))
}

func preferredCDNCandidates(st *state.State, proto string) []int {
	if proto == "vmess_ws" && st != nil && !st.Protocols.VMessWS.TLS {
		return slices.Clone(cloudflareHTTPPorts)
	}
	return slices.Clone(cloudflareTLSPorts)
}

func (s *Service) allocateRandomPortForState(st *state.State, proto string, preferCDN bool) (int, error) {
	nets, ok := protocolNetworks(st, proto)
	if !ok {
		return 0, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	used := stateUsedPortsByNetwork(st, proto)
	availFn := s.portAvailableFunc(nil)

	isFree := func(port int) bool {
		for _, netName := range nets {
			if _, taken := used[netName][port]; taken {
				return false
			}
		}
		for _, netName := range nets {
			if !availFn(netName, port) {
				return false
			}
		}
		return true
	}

	if preferCDN {
		pool := preferredCDNCandidates(st, proto)
		shuffleInts(pool)
		for _, port := range pool {
			if isFree(port) {
				return port, nil
			}
		}
	}

	span := randomPortMax - randomPortMin + 1
	startOffset := cryptoRandIntn(span)
	for i := 0; i < span; i++ {
		port := randomPortMin + (startOffset+i)%span
		if isFree(port) {
			return port, nil
		}
	}
	return 0, app.SystemError("no_available_port", fmt.Sprintf("未在 %d..%d 找到可供 %s (%s) 使用的空闲端口", randomPortMin, randomPortMax, proto, strings.Join(nets, "/")), nil)
}

func cryptoRandIntn(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func shuffleInts(items []int) {
	for i := len(items) - 1; i > 0; i-- {
		j := cryptoRandIntn(i + 1)
		items[i], items[j] = items[j], items[i]
	}
}

// AllocateRandomPort 为指定协议在安全高位端口（或 preferCDN 时的 Cloudflare 标准端口池）分配一个未占用的空闲端口。
func (s *Service) AllocateRandomPort(_ context.Context, proto string, preferCDN bool) (int, error) {
	st, err := s.loadState()
	if err != nil {
		return 0, err
	}
	return s.allocateRandomPortForState(st, strings.TrimSpace(strings.ToLower(proto)), preferCDN)
}

// PortSetRandom 为指定协议自动分配随机空闲端口并原子生效（含 CDN 非标准端口非阻断提示）。
func (s *Service) PortSetRandom(ctx context.Context, proto string, preferCDN bool) (*PortSetResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	normalized := strings.TrimSpace(strings.ToLower(proto))
	port, err := s.allocateRandomPortForState(st, normalized, preferCDN)
	if err != nil {
		return nil, err
	}
	if err := setProtocolPort(st, normalized, port); err != nil {
		return nil, err
	}
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	var warnings []string
	if warn := cdnPortWarning(st, normalized, port); warn != "" {
		warnings = append(warnings, warn)
		applyRes.Warnings = append(applyRes.Warnings, warn)
	}
	return &PortSetResult{
		Protocol: normalized,
		Port:     port,
		Apply:    applyRes,
		Warnings: warnings,
	}, nil
}

// PortSetWithOptions 修改指定协议监听端口，执行 state 与宿主机实时 TCP/UDP 冲突检查并原子生效。
func (s *Service) PortSetWithOptions(ctx context.Context, proto string, port int, opts PortSetOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	normalized := strings.TrimSpace(strings.ToLower(proto))
	oldPort, wasEnabled, ok := protocolPortAndEnabled(st, normalized)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	exemptHostSelf := wasEnabled && port == oldPort
	if err := s.checkPortConflict(st, normalized, port, opts.Force, exemptHostSelf); err != nil {
		return nil, err
	}
	if err := setProtocolPort(st, normalized, port); err != nil {
		return nil, err
	}
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	if warn := cdnPortWarning(st, normalized, port); warn != "" {
		applyRes.Warnings = append(applyRes.Warnings, warn)
	}
	return applyRes, nil
}

// ProtoEnableWithOptions 启用指定协议并检查端口冲突（支持 Force 跳过宿主机占用检测或 RandomPort 自动换端口）。
func (s *Service) ProtoEnableWithOptions(ctx context.Context, name string, opts ProtoEnableOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	proto := strings.TrimSpace(strings.ToLower(name))
	curPort, wasEnabled, ok := protocolPortAndEnabled(st, proto)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", name), nil)
	}

	var extraWarnings []string
	if checkErr := s.checkPortConflictWithFlag(st, proto, curPort, opts.Force, wasEnabled, "--random-port"); checkErr != nil {
		if !opts.RandomPort {
			return nil, checkErr
		}
		newPort, allocErr := s.allocateRandomPortForState(st, proto, opts.PreferCDN)
		if allocErr != nil {
			return nil, allocErr
		}
		if err := setProtocolPort(st, proto, newPort); err != nil {
			return nil, err
		}
		extraWarnings = append(extraWarnings, fmt.Sprintf("原端口 %d 已被占用，%s 自动改用随机空闲端口 %d", curPort, proto, newPort))
		curPort = newPort
	}

	switch proto {
	case "vless_reality":
		st.Protocols.VLESSReality.Enabled = true
	case "hysteria2":
		st.Protocols.Hysteria2.Enabled = true
	case "anytls":
		st.Protocols.AnyTLS.Enabled = true
	case "tuic_v5":
		st.Protocols.TUICv5.Enabled = true
	case "vmess_ws":
		st.Protocols.VMessWS.Enabled = true
	case "naive":
		st.Protocols.Naive.Enabled = true
	case "shadowtls_ss2022":
		st.Protocols.ShadowTLSSS2022.Enabled = true
	case "vless_httpupgrade_ech":
		st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	}

	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	applyRes.Warnings = append(applyRes.Warnings, extraWarnings...)
	if warn := cdnPortWarning(st, proto, curPort); warn != "" {
		applyRes.Warnings = append(applyRes.Warnings, warn)
	}
	return applyRes, nil
}

// SetNAT64 运行时启停纯 IPv6 NAT64 DNS64 适配并原子生效。
func (s *Service) SetNAT64(ctx context.Context, enabled bool, dns string) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	st.Server.NAT64Enabled = enabled
	trimmedDNS := strings.TrimSpace(dns)
	if trimmedDNS != "" {
		st.Server.NAT64DNS = trimmedDNS
	} else if enabled && strings.TrimSpace(st.Server.NAT64DNS) == "" {
		st.Server.NAT64DNS = sys.DefaultNAT64DNS
	}
	return s.Apply(ctx, st)
}
