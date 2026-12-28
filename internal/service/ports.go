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
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	InitPortConflictHostInUse = "host_in_use"
	InitPortConflictInternal  = "internal_conflict"
)

// InitPortConflict 描述初始化阶段检测到的单个端口冲突及其建议空闲端口。
type InitPortConflict struct {
	Target        string `json:"target"`         // vless_reality / hysteria2 / anytls / sub-server
	DisplayName   string `json:"display_name"`   // 面向用户的中文名称
	Network       string `json:"network"`        // tcp / udp
	Port          int    `json:"port"`           // 冲突端口
	SuggestedPort int    `json:"suggested_port"` // 已实测空闲的建议端口
	Reason        string `json:"reason"`         // host_in_use / internal_conflict
}

// InitPortConflictError 承载初始化阶段发现的全部端口冲突明细，供 CLI/TUI 通过 errors.As 提取。
type InitPortConflictError struct {
	Conflicts []InitPortConflict
}

// Error 返回简洁的中文端口冲突摘要。
func (e *InitPortConflictError) Error() string {
	if e == nil || len(e.Conflicts) == 0 {
		return "检测到端口冲突"
	}
	return formatInitPortConflictsMessage(e.Conflicts)
}

type initPortCandidate struct {
	target      string
	displayName string
	network     string
	port        int
}

// CheckInitPorts 只读预检初始化拟启用的全部端口（不修改 state.json，不安装或启动服务）。
func (s *Service) CheckInitPorts(_ context.Context, opts InitOptions) ([]InitPortConflict, error) {
	st, err := state.DefaultState()
	if err != nil {
		return nil, app.SystemError("init_default_state_failed", fmt.Sprintf("生成默认状态失败: %v", err), err)
	}
	portAvail := s.portAvailableFunc(opts.PortAvailable)
	if err := resolveInitPorts(st, opts, portAvail); err != nil {
		return nil, err
	}
	return detectInitPortConflicts(st, portAvail)
}

func resolveInitPorts(st *state.State, opts InitOptions, portAvail func(network string, port int) bool) error {
	if err := applyInitPortOptions(st, opts); err != nil {
		return err
	}

	reserved := map[string]map[int]struct{}{
		"tcp": {},
		"udp": {},
	}
	// VLESS-Reality 默认 443 为固定优先端口，必须纳入保留集合以免其他随机默认端口撞车。
	if st.Protocols.VLESSReality.Port > 0 {
		reserved["tcp"][st.Protocols.VLESSReality.Port] = struct{}{}
	}
	if opts.HY2Port > 0 {
		reserved["udp"][opts.HY2Port] = struct{}{}
	}
	if opts.AnyTLSPort > 0 {
		reserved["tcp"][opts.AnyTLSPort] = struct{}{}
	}
	subPort := parseListenPort(st.Subscription.Server.Listen)
	if st.Subscription.Server.Enabled && opts.SubPort > 0 && subPort > 0 {
		reserved["tcp"][opts.SubPort] = struct{}{}
	}

	// 未显式指定的随机默认端口在初始化时直接探测并重抽空闲端口，避免无意义的假冲突。
	ensureAutoPort := func(network string, current int, apply func(int)) {
		if current > 0 {
			if _, taken := reserved[network][current]; !taken && portAvail(network, current) {
				reserved[network][current] = struct{}{}
				return
			}
		}
		if p := pickRandomFreeHighPort(network, portAvail, reserved[network]); p > 0 {
			apply(p)
			reserved[network][p] = struct{}{}
		}
	}
	if opts.HY2Port == 0 {
		ensureAutoPort("udp", st.Protocols.Hysteria2.Port, func(p int) {
			st.Protocols.Hysteria2.Port = p
		})
	}
	if opts.AnyTLSPort == 0 {
		ensureAutoPort("tcp", st.Protocols.AnyTLS.Port, func(p int) {
			st.Protocols.AnyTLS.Port = p
		})
	}
	if st.Subscription.Server.Enabled && opts.SubPort == 0 {
		ensureAutoPort("tcp", subPort, func(p int) {
			st.Subscription.Server.Listen = replaceListenPort(st.Subscription.Server.Listen, p)
		})
	}
	if err := ensureHysteria2HopPortsNoOverlap(st); err != nil {
		return app.SystemError("init_hop_ports_failed", fmt.Sprintf("生成 Hysteria2 跳跃端口段失败: %v", err), err)
	}
	return nil
}

func parseListenPort(listen string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 {
		return 0
	}
	return port
}

func ensureHysteria2HopPortsNoOverlap(st *state.State) error {
	if st == nil {
		return nil
	}
	hy2Port := st.Protocols.Hysteria2.Port
	tuicPort := st.Protocols.TUICv5.Port
	overlaps := len(st.Protocols.Hysteria2.HopPorts) == 0
	for _, spec := range st.Protocols.Hysteria2.HopPorts {
		if from, to, err := sys.ParsePortRange(spec); err == nil {
			if (hy2Port > 0 && hy2Port >= from && hy2Port <= to) ||
				(tuicPort > 0 && tuicPort >= from && tuicPort <= to) {
				overlaps = true
				break
			}
		}
	}
	if !overlaps {
		return nil
	}
	hopRange, err := state.RandomHopPortRange(hy2Port, tuicPort)
	if err != nil {
		return err
	}
	st.Protocols.Hysteria2.HopPorts = []string{hopRange}
	return nil
}

func applyInitPortOptions(st *state.State, opts InitOptions) error {
	if opts.VLESSPort < 0 || opts.VLESSPort > 65535 {
		return app.ValidationError("invalid_port", fmt.Sprintf("VLESS-Reality 端口无效: %d", opts.VLESSPort), nil)
	}
	if opts.HY2Port < 0 || opts.HY2Port > 65535 {
		return app.ValidationError("invalid_port", fmt.Sprintf("Hysteria2 端口无效: %d", opts.HY2Port), nil)
	}
	if opts.AnyTLSPort < 0 || opts.AnyTLSPort > 65535 {
		return app.ValidationError("invalid_port", fmt.Sprintf("AnyTLS 端口无效: %d", opts.AnyTLSPort), nil)
	}
	if opts.SubPort < 0 || opts.SubPort > 65535 {
		return app.ValidationError("invalid_port", fmt.Sprintf("订阅服务端口无效: %d", opts.SubPort), nil)
	}
	if opts.VLESSPort > 0 {
		st.Protocols.VLESSReality.Port = opts.VLESSPort
	}
	if opts.HY2Port > 0 {
		st.Protocols.Hysteria2.Port = opts.HY2Port
	}
	if opts.AnyTLSPort > 0 {
		st.Protocols.AnyTLS.Port = opts.AnyTLSPort
	}
	if opts.SubPort > 0 {
		st.Subscription.Server.Listen = replaceListenPort(st.Subscription.Server.Listen, opts.SubPort)
	}
	if opts.DisableSubServer {
		st.Subscription.Server.Enabled = false
	}
	return nil
}

func replaceListenPort(listen string, port int) string {
	host := ""
	if h, _, err := net.SplitHostPort(strings.TrimSpace(listen)); err == nil && strings.TrimSpace(h) != "" {
		host = h
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func buildInitPortCandidates(st *state.State) []initPortCandidate {
	if st == nil {
		return nil
	}
	candidates := []initPortCandidate{
		{target: "vless_reality", displayName: "VLESS-Reality", network: "tcp", port: st.Protocols.VLESSReality.Port},
		{target: "hysteria2", displayName: "Hysteria2", network: "udp", port: st.Protocols.Hysteria2.Port},
		{target: "anytls", displayName: "AnyTLS", network: "tcp", port: st.Protocols.AnyTLS.Port},
	}
	if st.Subscription.Server.Enabled {
		if _, portStr, err := net.SplitHostPort(strings.TrimSpace(st.Subscription.Server.Listen)); err == nil {
			if port, convErr := strconv.Atoi(portStr); convErr == nil && port > 0 {
				candidates = append(candidates, initPortCandidate{
					target:      "sub-server",
					displayName: "内置订阅服务",
					network:     "tcp",
					port:        port,
				})
			}
		}
	}
	return candidates
}

func detectInitPortConflicts(st *state.State, portAvail func(network string, port int) bool) ([]InitPortConflict, error) {
	candidates := buildInitPortCandidates(st)
	reserved := map[string]map[int]struct{}{
		"tcp": {},
		"udp": {},
	}
	for _, c := range candidates {
		if c.port > 0 {
			reserved[c.network][c.port] = struct{}{}
		}
	}

	seen := map[string]map[int]string{
		"tcp": {},
		"udp": {},
	}
	var conflicts []InitPortConflict
	for _, c := range candidates {
		reason := ""
		if _, exists := seen[c.network][c.port]; exists {
			reason = InitPortConflictInternal
		} else {
			seen[c.network][c.port] = c.target
			if !portAvail(c.network, c.port) {
				reason = InitPortConflictHostInUse
			}
		}
		if reason == "" {
			continue
		}
		suggested := suggestInitFreePort(c.network, portAvail, reserved[c.network])
		if suggested == 0 {
			return nil, app.SystemError("no_available_port", fmt.Sprintf("%s 端口 %d/%s 冲突且未找到可用空闲端口", c.displayName, c.port, c.network), nil)
		}
		reserved[c.network][suggested] = struct{}{}
		conflicts = append(conflicts, InitPortConflict{
			Target:        c.target,
			DisplayName:   c.displayName,
			Network:       c.network,
			Port:          c.port,
			SuggestedPort: suggested,
			Reason:        reason,
		})
	}
	return conflicts, nil
}

func pickRandomFreeHighPort(network string, portAvail func(string, int) bool, reserved map[int]struct{}) int {
	span := state.RandomPortMax - state.RandomPortMin + 1
	usable := func(p int, skipReserved bool) bool {
		if _, skip := reserved[p]; skip {
			return false
		}
		if skipReserved && state.IsReservedPort(p) {
			return false
		}
		return portAvail(network, p)
	}
	// 先做多轮独立随机采样，避免宿主机存在少量占用段时建议端口向区间边界聚集。
	for range 64 {
		p := state.RandomPortMin + cryptoRandIntn(span)
		if usable(p, true) {
			return p
		}
	}
	startOffset := cryptoRandIntn(span)
	for _, skipReserved := range []bool{true, false} {
		for i := range span {
			p := state.RandomPortMin + (startOffset+i)%span
			if usable(p, skipReserved) {
				return p
			}
		}
	}
	return 0
}

func suggestInitFreePort(network string, portAvail func(string, int) bool, reserved map[int]struct{}) int {
	if p := pickRandomFreeHighPort(network, portAvail, reserved); p > 0 {
		return p
	}
	for p := 1024; p <= 65535; p++ {
		if _, skip := reserved[p]; skip {
			continue
		}
		if portAvail(network, p) {
			return p
		}
	}
	return 0
}

func applyInitPortConflictResolutions(st *state.State, conflicts []InitPortConflict) ([]string, error) {
	var warnings []string
	hy2Changed := false
	for _, c := range conflicts {
		switch c.Target {
		case "vless_reality":
			st.Protocols.VLESSReality.Port = c.SuggestedPort
		case "hysteria2":
			st.Protocols.Hysteria2.Port = c.SuggestedPort
			hy2Changed = true
		case "anytls":
			st.Protocols.AnyTLS.Port = c.SuggestedPort
		case "sub-server":
			st.Subscription.Server.Listen = replaceListenPort(st.Subscription.Server.Listen, c.SuggestedPort)
		}
		reasonText := "已被宿主机其他服务占用"
		if c.Reason == InitPortConflictInternal {
			reasonText = "与本次初始化中的其他服务端口重复"
		}
		warnings = append(warnings, fmt.Sprintf("经你授权，%s (%s) 端口 %d %s，已改用空闲端口 %d", c.DisplayName, c.networkLabel(), c.Port, reasonText, c.SuggestedPort))
	}
	if hy2Changed {
		if err := ensureHysteria2HopPortsNoOverlap(st); err != nil {
			return nil, app.SystemError("init_hop_ports_failed", fmt.Sprintf("重算 Hysteria2 跳跃端口段失败: %v", err), err)
		}
	}
	return warnings, nil
}

func (c InitPortConflict) networkLabel() string {
	return strings.ToUpper(c.Network)
}

func formatInitPortConflictsMessage(conflicts []InitPortConflict) string {
	parts := make([]string, 0, len(conflicts))
	for _, c := range conflicts {
		reasonText := "已被宿主机占用"
		if c.Reason == InitPortConflictInternal {
			reasonText = "与本批其他服务端口重复"
		}
		parts = append(parts, fmt.Sprintf("%s %d/%s %s（建议空闲端口 %d）", c.DisplayName, c.Port, c.Network, reasonText, c.SuggestedPort))
	}
	return fmt.Sprintf("检测到初始化端口冲突：%s", strings.Join(parts, "；"))
}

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
	if excludeProto != "core-api" && st.Core.API.Enabled {
		if port := parseListenPort(st.Core.API.Listen); port > 0 {
			add("tcp", port, "core-api")
		}
	}
	return used
}

// stateUDPPortRangeOwner 检查 [from, to] 是否与任意已启用 UDP 主端口、extra_ports 或 hysteria2.hop_ports 重叠。
// skipExactHop 为非空时跳过完全相等的已有 hop 区间（用于幂等重复添加）。
func stateUDPPortRangeOwner(st *state.State, excludeProto string, from, to int, skipExactHop string) (string, bool) {
	if st == nil || from > to {
		return "", false
	}
	overlaps := func(a, b int) bool {
		return from <= b && a <= to
	}
	if excludeProto != "hysteria2" && st.Protocols.Hysteria2.Enabled {
		if st.Protocols.Hysteria2.Port > 0 && overlaps(st.Protocols.Hysteria2.Port, st.Protocols.Hysteria2.Port) {
			return "hysteria2", true
		}
	}
	// 当检查 hysteria2 自身的 hop_ports 时（excludeProto == ""），仍需检查所有 hop_ports 与主端口。
	if st.Protocols.Hysteria2.Enabled && excludeProto != "hysteria2" {
		for _, spec := range st.Protocols.Hysteria2.HopPorts {
			hf, ht, err := sys.ParsePortRange(spec)
			if err != nil {
				continue
			}
			if skipExactHop != "" && formatPortRangeSpec(hf, ht) == skipExactHop {
				continue
			}
			if overlaps(hf, ht) {
				return "hysteria2 (hop " + formatPortRangeSpec(hf, ht) + ")", true
			}
		}
	}
	if excludeProto != "tuic_v5" && st.Protocols.TUICv5.Enabled {
		if st.Protocols.TUICv5.Port > 0 && overlaps(st.Protocols.TUICv5.Port, st.Protocols.TUICv5.Port) {
			return "tuic_v5", true
		}
		for _, ep := range st.Protocols.TUICv5.ExtraPorts {
			if ep > 0 && overlaps(ep, ep) {
				return "tuic_v5 (extra)", true
			}
		}
	}
	if excludeProto != "naive" && st.Protocols.Naive.Enabled && st.Protocols.Naive.QUIC {
		if st.Protocols.Naive.Port > 0 && overlaps(st.Protocols.Naive.Port, st.Protocols.Naive.Port) {
			return "naive", true
		}
	}
	return "", false
}

// ProtoPortConflictError 描述启用协议时检测到的端口冲突明细与建议空闲端口。
type ProtoPortConflictError struct {
	Protocol      string
	Network       string
	Port          int
	Owner         string
	SuggestedPort int
	Err           *app.AppError
}

// Error 返回简洁的中文端口冲突摘要。
func (e *ProtoPortConflictError) Error() string {
	if e == nil {
		return "协议端口冲突"
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Owner != "" {
		return fmt.Sprintf("端口 %d/%s 已被 %s 占用", e.Port, e.Network, e.Owner)
	}
	return fmt.Sprintf("端口 %d/%s 已被占用", e.Port, e.Network)
}

// Unwrap 暴露底层 *app.AppError，确保 app.AsAppError(err).Code == "port_in_use" 等契约继续成立。
func (e *ProtoPortConflictError) Unwrap() error {
	if e == nil || e.Err == nil {
		return nil
	}
	return e.Err
}

// checkPortConflict 同时检查 state.json 同传输层冲突与宿主机实时端口占用；
// 当 exemptHostSelf 为 true 时仅跳过宿主机占用检测（用于已启用协议维持自身原端口）。
func (s *Service) checkPortConflict(st *state.State, proto string, port int, force, exemptHostSelf bool) error {
	conflict, err := s.detectPortConflictWithFlag(st, proto, port, force, exemptHostSelf, "--random")
	if err != nil {
		return err
	}
	if conflict != nil {
		return conflict.Err
	}
	return nil
}

func (s *Service) detectPortConflictWithFlag(st *state.State, proto string, port int, force, exemptHostSelf bool, randomFlag string) (*ProtoPortConflictError, error) {
	if strings.TrimSpace(randomFlag) == "" {
		randomFlag = "--random"
	}
	if err := validateTCPUDPPort(port); err != nil {
		return nil, err
	}
	nets, ok := protocolNetworks(st, proto)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	used := stateUsedPortsByNetwork(st, proto)
	for _, netName := range nets {
		if owner, exists := used[netName][port]; exists {
			return &ProtoPortConflictError{
				Protocol: proto,
				Network:  netName,
				Port:     port,
				Owner:    owner,
				Err: app.ValidationError(
					"port_in_use",
					fmt.Sprintf("端口 %d/%s 已被 %s 占用，请更换端口或使用 %s 分配空闲端口", port, netName, owner, randomFlag),
					nil,
				),
			}, nil
		}
		if netName == "udp" {
			if owner, conflict := stateUDPPortRangeOwner(st, proto, port, port, ""); conflict {
				return &ProtoPortConflictError{
					Protocol: proto,
					Network:  netName,
					Port:     port,
					Owner:    owner,
					Err: app.ValidationError(
						"port_in_use",
						fmt.Sprintf("端口 %d/udp 已被 %s 占用，请更换端口或使用 %s 分配空闲端口", port, owner, randomFlag),
						nil,
					),
				}, nil
			}
		}
	}
	if force || exemptHostSelf {
		return nil, nil
	}
	availFn := s.portAvailableFunc(nil)
	for _, netName := range nets {
		if !availFn(netName, port) {
			return &ProtoPortConflictError{
				Protocol: proto,
				Network:  netName,
				Port:     port,
				Owner:    "宿主机其他进程",
				Err: app.ValidationError(
					"port_in_use",
					fmt.Sprintf("宿主机端口 %d/%s 当前已被其他进程占用（可使用 %s 自动分配或 --force 跳过检测）", port, netName, randomFlag),
					nil,
				),
			}, nil
		}
	}
	return nil, nil
}

func cdnRecommendedPorts(st *state.State, proto string) ([]int, bool) {
	if st == nil {
		return nil, false
	}
	switch proto {
	case "vmess_ws":
		cfg := st.Protocols.VMessWS
		if strings.TrimSpace(cfg.CDNHost) == "" && len(cfg.CDNAddresses) == 0 {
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
			if netName == "udp" {
				if _, conflict := stateUDPPortRangeOwner(st, proto, port, port, ""); conflict {
					return false
				}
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

	span := state.RandomPortMax - state.RandomPortMin + 1
	startOffset := cryptoRandIntn(span)
	for i := 0; i < span; i++ {
		port := state.RandomPortMin + (startOffset+i)%span
		if isFree(port) {
			return port, nil
		}
	}
	return 0, app.SystemError("no_available_port", fmt.Sprintf("未在 %d..%d 找到可供 %s (%s) 使用的空闲端口", state.RandomPortMin, state.RandomPortMax, proto, strings.Join(nets, "/")), nil)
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

// PortSet 修改指定协议监听端口，执行 state 与宿主机实时 TCP/UDP 冲突检查并原子生效。
func (s *Service) PortSet(ctx context.Context, proto string, port int, opts PortSetOptions) (*ApplyResult, error) {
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

// ProtocolReadinessError 承载未满足启用前置条件时的完整就绪度报告，供 CLI/TUI 通过 errors.As 提取。
type ProtocolReadinessError struct {
	Report protocol.ReadinessReport
}

// Error 返回简洁的中文未就绪摘要与缺失项。
func (e *ProtocolReadinessError) Error() string {
	if e == nil {
		return "协议尚未满足启用条件"
	}
	name := e.Report.DisplayName
	if strings.TrimSpace(name) == "" {
		name = e.Report.Protocol
	}
	if len(e.Report.MissingItems) == 0 {
		return fmt.Sprintf("协议 %s 尚未满足启用条件", name)
	}
	return fmt.Sprintf("协议 %s 尚未满足启用条件：%s", name, strings.Join(e.Report.MissingItems, "；"))
}

func checkProtocolReadiness(st *state.State, proto string) error {
	report := protocol.CheckReadiness(st, proto)
	if report.Ready {
		return nil
	}
	rErr := &ProtocolReadinessError{Report: report}
	return app.ValidationError("protocol_not_ready", rErr.Error(), rErr)
}

func setProtocolEnabledState(st *state.State, proto string, enabled bool) error {
	switch proto {
	case "vless_reality":
		st.Protocols.VLESSReality.Enabled = enabled
	case "hysteria2":
		st.Protocols.Hysteria2.Enabled = enabled
	case "anytls":
		st.Protocols.AnyTLS.Enabled = enabled
	case "tuic_v5":
		st.Protocols.TUICv5.Enabled = enabled
	case "vmess_ws":
		st.Protocols.VMessWS.Enabled = enabled
	case "naive":
		st.Protocols.Naive.Enabled = enabled
	case "shadowtls_ss2022":
		st.Protocols.ShadowTLSSS2022.Enabled = enabled
	case "vless_httpupgrade_ech":
		st.Protocols.VLESSHTTPUpgradeECH.Enabled = enabled
	default:
		return app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", proto), nil)
	}
	return nil
}

// ProtoEnable 启用指定协议并检查就绪度与端口冲突（支持 Force 跳过宿主机占用检测或 RandomPort 自动换端口）。
func (s *Service) ProtoEnable(ctx context.Context, name string, opts ProtoEnableOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	proto := strings.TrimSpace(strings.ToLower(name))
	curPort, wasEnabled, ok := protocolPortAndEnabled(st, proto)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", name), nil)
	}
	if err := checkProtocolReadiness(st, proto); err != nil {
		return nil, err
	}

	var extraWarnings []string
	conflict, checkErr := s.detectPortConflictWithFlag(st, proto, curPort, opts.Force, wasEnabled, "--random-port")
	if checkErr != nil {
		return nil, checkErr
	}
	if conflict != nil {
		if !opts.RandomPort {
			if suggested, allocErr := s.allocateRandomPortForState(st, proto, opts.PreferCDN); allocErr == nil && suggested > 0 {
				conflict.SuggestedPort = suggested
				if conflict.Err != nil {
					conflict.Err = app.ValidationError(
						conflict.Err.Code,
						fmt.Sprintf("%s（建议空闲端口 %d）", conflict.Err.Message, suggested),
						conflict.Err.Unwrap(),
					)
				}
			}
			return nil, conflict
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

	if err := setProtocolEnabledState(st, proto, true); err != nil {
		return nil, err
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

// FormatPortRange 将内部冒号区间（如 "48996:57192"）转换为人类可读短横线格式（"48996-57192"）。
// 仅用于展示层，底层 state.json 与 sing-box 客户端配置仍保持冒号格式。
func FormatPortRange(spec string) string {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return ""
	}
	return strings.ReplaceAll(trimmed, ":", "-")
}

// FormatHopPorts 将跳跃端口区间切片统一格式化为逗号空格分隔的可读区间串。
func FormatHopPorts(hopPorts []string) string {
	if len(hopPorts) == 0 {
		return ""
	}
	parts := make([]string, 0, len(hopPorts))
	for _, spec := range hopPorts {
		if formatted := FormatPortRange(spec); formatted != "" {
			parts = append(parts, formatted)
		}
	}
	return strings.Join(parts, ", ")
}

// FormatExtraPorts 将复用端口整数切片统一格式化为逗号空格分隔字符串（不含 Go 切片方括号）。
func FormatExtraPorts(extraPorts []int) string {
	if len(extraPorts) == 0 {
		return ""
	}
	parts := make([]string, len(extraPorts))
	for i, p := range extraPorts {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

// FormatPortValues 返回无标签前缀的跳跃/复用端口值串（如 "48996-57192" 或 "41941, 17535"）。
func FormatPortValues(hopPorts []string, extraPorts []int) string {
	if h := FormatHopPorts(hopPorts); h != "" {
		return h
	}
	return FormatExtraPorts(extraPorts)
}

// FormatProtocolPortExtras 是 CLI 与 TUI 共享的跳跃/复用端口唯一权威格式化入口。
// compact=true 返回紧凑行内格式（"跳跃: ..." / "复用: ..."），否则返回详情格式（"跳跃端口: ..." / "复用端口: ..."）。
func FormatProtocolPortExtras(hopPorts []string, extraPorts []int, compact bool) string {
	if h := FormatHopPorts(hopPorts); h != "" {
		if compact {
			return "跳跃: " + h
		}
		return "跳跃端口: " + h
	}
	if e := FormatExtraPorts(extraPorts); e != "" {
		if compact {
			return "复用: " + e
		}
		return "复用端口: " + e
	}
	return ""
}

// PortExtrasLabel 返回当前协议摘要的统一跳跃/复用端口展示文案。
func (p ProtocolSummary) PortExtrasLabel(compact bool) string {
	return FormatProtocolPortExtras(p.HopPorts, p.ExtraPorts, compact)
}
