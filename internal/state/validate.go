package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound                 = errors.New("state file not found")
	ErrValidation               = errors.New("state validation failed")
	ErrUnsupportedSchemaVersion = fmt.Errorf("%w: unsupported schema version", ErrValidation)

	certTagRegexp = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

	reservedOutboundTags = map[string]struct{}{
		"direct":  {},
		"block":   {},
		"reject":  {},
		"proxy":   {},
		"warp":    {},
		"dns-out": {},
	}
)

// ValidateCertTag 校验证书 Provider 或托管证书标签格式，拒绝空串、路径穿越、空白及保留名 self_signed。
func ValidateCertTag(tag string) error {
	if tag == "" {
		return fmt.Errorf("%w: certificate tag must not be empty", ErrValidation)
	}
	if tag == "." || tag == ".." {
		return fmt.Errorf("%w: certificate tag %q is invalid", ErrValidation, tag)
	}
	if strings.EqualFold(tag, "self_signed") {
		return fmt.Errorf("%w: certificate tag %q is reserved", ErrValidation, tag)
	}
	if strings.ContainsAny(tag, `/\`) || strings.ContainsAny(tag, " \t\r\n") {
		return fmt.Errorf("%w: certificate tag %q must not contain path separators or whitespace", ErrValidation, tag)
	}
	if !certTagRegexp.MatchString(tag) {
		return fmt.Errorf("%w: certificate tag %q must match %s", ErrValidation, tag, certTagRegexp.String())
	}
	return nil
}

// Migrate 在反序列化前校验 schema_version，要求严格等于 CurrentSchemaVersion（禁止隐式迁移）。
func Migrate(raw []byte) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("%w: invalid json: %v", ErrValidation, err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("%w: state must be a JSON object", ErrValidation)
	}

	rawVer, ok := envelope["schema_version"]
	if !ok || len(rawVer) == 0 {
		return nil, fmt.Errorf("%w: missing schema_version, expected %d", ErrUnsupportedSchemaVersion, CurrentSchemaVersion)
	}
	var version int
	if err := json.Unmarshal(rawVer, &version); err != nil {
		return nil, fmt.Errorf("%w: invalid schema_version: %v", ErrValidation, err)
	}
	if version != CurrentSchemaVersion {
		return nil, fmt.Errorf("%w: got %d, expected %d", ErrUnsupportedSchemaVersion, version, CurrentSchemaVersion)
	}
	return raw, nil
}

// NormalizeOutputIPMode 将节点 IP 输出模式归一化为合法常量；空串或非法值返回空串。
func NormalizeOutputIPMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case OutputIPModeAuto:
		return OutputIPModeAuto
	case OutputIPModeV4:
		return OutputIPModeV4
	case OutputIPModeV6:
		return OutputIPModeV6
	case OutputIPModeBoth:
		return OutputIPModeBoth
	default:
		return ""
	}
}

// NormalizeClientIPv6Mode 将客户端 IPv6 三态配置归一化为 "auto" / "true" / "false"；
// 空串归一化为 "auto"，非法值返回空串。
func NormalizeClientIPv6Mode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ClientIPv6Auto:
		return ClientIPv6Auto
	case ClientIPv6True:
		return ClientIPv6True
	case ClientIPv6False:
		return ClientIPv6False
	default:
		return ""
	}
}

// Validate 校验状态关键字段与 sing-box 1.14+ 安全合规约束。
func (s *State) Validate() error {
	if s == nil {
		return fmt.Errorf("%w: state is nil", ErrValidation)
	}
	if s.SchemaVersion != CurrentSchemaVersion {
		return fmt.Errorf("%w: schema_version must be %d, got %d", ErrUnsupportedSchemaVersion, CurrentSchemaVersion, s.SchemaVersion)
	}

	if NormalizeOutputIPMode(s.Server.OutputIPMode) == "" {
		return fmt.Errorf("%w: server.output_ip_mode must be \"auto\", \"v4\", \"v6\", or \"both\", got %q", ErrValidation, s.Server.OutputIPMode)
	}
	if NormalizeClientIPv6Mode(s.Server.ClientIPv6) == "" {
		return fmt.Errorf("%w: server.client_ipv6 must be \"auto\", \"true\", or \"false\", got %q", ErrValidation, s.Server.ClientIPv6)
	}
	if nat64DNS := strings.TrimSpace(s.Server.NAT64DNS); nat64DNS != "" && !isValidIPOrHost(nat64DNS) {
		return fmt.Errorf("%w: server.nat64_dns %q must be a valid IP address or hostname", ErrValidation, s.Server.NAT64DNS)
	}

	if err := s.validateCertificates(); err != nil {
		return err
	}
	if err := s.validateProtocols(); err != nil {
		return err
	}
	if err := s.validateTunnel(); err != nil {
		return err
	}
	if err := s.validateRouting(); err != nil {
		return err
	}
	if err := s.validateSubscription(); err != nil {
		return err
	}
	return nil
}

func (s *State) validateCertificates() error {
	seenTags := make(map[string]string, len(s.Certificates.Providers)+len(s.Certificates.Managed))
	for i, p := range s.Certificates.Providers {
		if err := ValidateCertTag(p.Tag); err != nil {
			return fmt.Errorf("%w: certificates.providers[%d].tag: %v", ErrValidation, i, err)
		}
		if prev, dup := seenTags[p.Tag]; dup {
			return fmt.Errorf("%w: duplicate certificate tag %q (already used by %s)", ErrValidation, p.Tag, prev)
		}
		switch p.Type {
		case "acme", "cloudflare_origin_ca":
		default:
			return fmt.Errorf("%w: certificates.providers[%d].type %q is invalid", ErrValidation, i, p.Type)
		}
		kt := strings.ToLower(strings.TrimSpace(p.KeyType))
		// sing-box 1.14 Hysteria2 默认 Chrome QUIC 拟态下使用 Ed25519 会握手失败。
		if strings.Contains(kt, "ed25519") {
			return fmt.Errorf("%w: certificates.providers[%d].key_type %q is forbidden (ed25519 is disallowed)", ErrValidation, i, p.KeyType)
		}
		switch kt {
		case "", "ecdsa-p256", "ecdsa-p384", "rsa-2048", "rsa-4096":
		default:
			return fmt.Errorf("%w: certificates.providers[%d].key_type %q is invalid", ErrValidation, i, p.KeyType)
		}
		if p.Type == "acme" {
			switch p.Challenge {
			case "", "http01", "dns01":
			default:
				return fmt.Errorf("%w: certificates.providers[%d].challenge %q is invalid", ErrValidation, i, p.Challenge)
			}
		}
		seenTags[p.Tag] = fmt.Sprintf("certificates.providers[%d]", i)
	}

	for i, m := range s.Certificates.Managed {
		if err := ValidateCertTag(m.Tag); err != nil {
			return fmt.Errorf("%w: certificates.managed[%d].tag: %v", ErrValidation, i, err)
		}
		if prev, dup := seenTags[m.Tag]; dup {
			return fmt.Errorf("%w: duplicate certificate tag %q (already used by %s)", ErrValidation, m.Tag, prev)
		}
		switch m.SourceType {
		case "local", "http", "webdav", "s3":
		default:
			return fmt.Errorf("%w: certificates.managed[%d].source_type %q is invalid", ErrValidation, i, m.SourceType)
		}
		switch m.Mode {
		case "", "reference", "copy":
		default:
			return fmt.Errorf("%w: certificates.managed[%d].mode %q is invalid", ErrValidation, i, m.Mode)
		}
		if m.Mode == "reference" {
			if err := validateReferenceCertPath(fmt.Sprintf("certificates.managed[%d].cert_path", i), m.CertPath); err != nil {
				return err
			}
			if err := validateReferenceCertPath(fmt.Sprintf("certificates.managed[%d].key_path", i), m.KeyPath); err != nil {
				return err
			}
		}
		seenTags[m.Tag] = fmt.Sprintf("certificates.managed[%d]", i)
	}

	if s.Certificates.SyncSchedule.Enabled {
		if err := validateScheduleInterval("certificates.sync_schedule.interval", s.Certificates.SyncSchedule.Interval); err != nil {
			return err
		}
	}
	return nil
}

func validateReferenceCertPath(field, p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("%w: %s must not be empty when mode is \"reference\"", ErrValidation, field)
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%w: %s %q must be an absolute path", ErrValidation, field, p)
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return fmt.Errorf("%w: %s %q must not contain \"..\"", ErrValidation, field, p)
		}
	}
	return nil
}

func (s *State) validateProtocols() error {
	p := s.Protocols
	checks := []struct {
		name    string
		enabled bool
		port    int
	}{
		{"vless_reality", p.VLESSReality.Enabled, p.VLESSReality.Port},
		{"hysteria2", p.Hysteria2.Enabled, p.Hysteria2.Port},
		{"anytls", p.AnyTLS.Enabled, p.AnyTLS.Port},
		{"tuic_v5", p.TUICv5.Enabled, p.TUICv5.Port},
		{"vmess_ws", p.VMessWS.Enabled, p.VMessWS.Port},
		{"naive", p.Naive.Enabled, p.Naive.Port},
		{"shadowtls_ss2022", p.ShadowTLSSS2022.Enabled, p.ShadowTLSSS2022.Port},
		{"vless_httpupgrade_ech", p.VLESSHTTPUpgradeECH.Enabled, p.VLESSHTTPUpgradeECH.Port},
	}
	for _, c := range checks {
		if err := validatePort("protocols."+c.name+".port", c.enabled, c.port); err != nil {
			return err
		}
	}

	switch p.Hysteria2.Obfs.Type {
	case "", "gecko", "salamander":
	default:
		return fmt.Errorf("%w: protocols.hysteria2.obfs.type %q is invalid", ErrValidation, p.Hysteria2.Obfs.Type)
	}
	if p.Hysteria2.Obfs.MinPacketSize < 0 || p.Hysteria2.Obfs.MaxPacketSize < 0 {
		return fmt.Errorf("%w: protocols.hysteria2.obfs packet sizes must be non-negative (min=%d, max=%d)",
			ErrValidation, p.Hysteria2.Obfs.MinPacketSize, p.Hysteria2.Obfs.MaxPacketSize)
	}
	if p.Hysteria2.Obfs.MinPacketSize > 0 && p.Hysteria2.Obfs.MaxPacketSize > 0 &&
		p.Hysteria2.Obfs.MinPacketSize > p.Hysteria2.Obfs.MaxPacketSize {
		return fmt.Errorf("%w: protocols.hysteria2.obfs.min_packet_size (%d) must be <= max_packet_size (%d)",
			ErrValidation, p.Hysteria2.Obfs.MinPacketSize, p.Hysteria2.Obfs.MaxPacketSize)
	}
	for i, spec := range p.Hysteria2.HopPorts {
		if err := validateHopPortRange(fmt.Sprintf("protocols.hysteria2.hop_ports[%d]", i), spec); err != nil {
			return err
		}
	}
	if strings.TrimSpace(p.Hysteria2.HopIntervalMax) != "" {
		if err := validatePositiveDuration("protocols.hysteria2.hop_interval_max", p.Hysteria2.HopIntervalMax); err != nil {
			return err
		}
	}
	switch p.Hysteria2.BBRProfile {
	case "", "standard", "conservative", "aggressive":
	default:
		return fmt.Errorf("%w: protocols.hysteria2.bbr_profile %q is invalid", ErrValidation, p.Hysteria2.BBRProfile)
	}
	if err := validateHysteria2Bandwidth(p.Hysteria2.UpMbps, p.Hysteria2.DownMbps); err != nil {
		return err
	}

	if p.ShadowTLSSS2022.Enabled {
		switch strings.TrimSpace(p.ShadowTLSSS2022.SSMethod) {
		case "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		default:
			return fmt.Errorf("%w: protocols.shadowtls_ss2022.ss_method %q is invalid", ErrValidation, p.ShadowTLSSS2022.SSMethod)
		}
	}

	ipModeChecks := []struct {
		field string
		mode  string
	}{
		{"protocols.vless_reality.ip_mode", p.VLESSReality.IPMode},
		{"protocols.hysteria2.ip_mode", p.Hysteria2.IPMode},
		{"protocols.anytls.ip_mode", p.AnyTLS.IPMode},
		{"protocols.tuic_v5.ip_mode", p.TUICv5.IPMode},
		{"protocols.shadowtls_ss2022.ip_mode", p.ShadowTLSSS2022.IPMode},
	}
	for _, mc := range ipModeChecks {
		if err := validateIPMode(mc.field, mc.mode); err != nil {
			return err
		}
	}

	if err := validateCDNAddresses("protocols.vmess_ws.cdn_addresses", p.VMessWS.CDNAddresses); err != nil {
		return err
	}
	if err := validateCDNAddresses("protocols.vless_httpupgrade_ech.cdn_addresses", p.VLESSHTTPUpgradeECH.CDNAddresses); err != nil {
		return err
	}

	for i, ep := range p.TUICv5.ExtraPorts {
		if err := validatePort(fmt.Sprintf("protocols.tuic_v5.extra_ports[%d]", i), true, ep); err != nil {
			return err
		}
	}
	return nil
}

func (s *State) validateTunnel() error {
	cf := s.Tunnel.Cloudflared
	if err := validateCDNAddresses("tunnel.cloudflared.cdn_addresses", cf.CDNAddresses); err != nil {
		return err
	}
	if !cf.Enabled {
		return nil
	}
	proto := strings.ToLower(strings.TrimSpace(cf.Protocol))
	switch proto {
	case "", "auto", "quic", "http2", "h2mux":
	default:
		return fmt.Errorf("%w: tunnel.cloudflared.protocol %q is invalid", ErrValidation, cf.Protocol)
	}
	if cf.PostQuantum && (proto == "http2" || proto == "h2mux") {
		return fmt.Errorf("%w: tunnel.cloudflared.post_quantum is only compatible with protocol \"auto\" or \"quic\", got %q", ErrValidation, cf.Protocol)
	}
	return nil
}

func (s *State) validateRouting() error {
	r := s.Routing
	switch r.IPStrategy {
	case "", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only":
	default:
		return fmt.Errorf("%w: routing.ip_strategy %q is invalid", ErrValidation, r.IPStrategy)
	}
	switch r.Ruleset.Provider {
	case "", "dustinwin", "metacubex", "custom":
	default:
		return fmt.Errorf("%w: routing.ruleset.provider %q is invalid", ErrValidation, r.Ruleset.Provider)
	}
	switch r.Ruleset.Mirror {
	case "", "github", "jsdelivr", "self-hosted", "custom_url":
	default:
		return fmt.Errorf("%w: routing.ruleset.mirror %q is invalid", ErrValidation, r.Ruleset.Mirror)
	}
	switch r.ClientProfile.Preset {
	case "", "minimal", "balanced", "full":
	default:
		return fmt.Errorf("%w: routing.client_profile.preset %q is invalid", ErrValidation, r.ClientProfile.Preset)
	}
	switch r.ClientProfile.FinalPolicy {
	case "", "proxy", "direct":
	default:
		return fmt.Errorf("%w: routing.client_profile.final_policy %q is invalid", ErrValidation, r.ClientProfile.FinalPolicy)
	}
	if r.Ruleset.Schedule.Enabled {
		if err := validateScheduleInterval("routing.ruleset.schedule.interval", r.Ruleset.Schedule.Interval); err != nil {
			return err
		}
	}
	if r.WARP.Enabled {
		if strings.TrimSpace(r.WARP.PrivateKey) == "" {
			return fmt.Errorf("%w: routing.warp.private_key must not be empty when WARP is enabled", ErrValidation)
		}
		if err := validateHostPort("routing.warp.endpoint", r.WARP.Endpoint); err != nil {
			return err
		}
		localV4 := strings.TrimSpace(r.WARP.LocalV4)
		if localV4 == "" {
			return fmt.Errorf("%w: routing.warp.local_v4 must not be empty when WARP is enabled", ErrValidation)
		}
		if prefix, err := netip.ParsePrefix(localV4); err != nil || !prefix.Addr().Is4() {
			return fmt.Errorf("%w: routing.warp.local_v4 %q must be a valid IPv4 CIDR", ErrValidation, r.WARP.LocalV4)
		}
		if localV6 := strings.TrimSpace(r.WARP.LocalV6); localV6 != "" {
			if prefix, err := netip.ParsePrefix(localV6); err != nil || !prefix.Addr().Is6() {
				return fmt.Errorf("%w: routing.warp.local_v6 %q must be a valid IPv6 CIDR", ErrValidation, r.WARP.LocalV6)
			}
		}
	}
	for i, ob := range r.ExternalOutbounds {
		if err := ValidateExternalOutbound(ob); err != nil {
			return fmt.Errorf("%w: routing.external_outbounds[%d]: %v", ErrValidation, i, err)
		}
	}
	if err := ValidateExternalOutboundDetours(r.ExternalOutbounds, r.WARP.Enabled); err != nil {
		return err
	}
	for i, sr := range r.ServerRules {
		if err := validateIPCIDRs(fmt.Sprintf("routing.server_rules[%d].ip_cidrs", i), sr.IPCIDRs); err != nil {
			return err
		}
	}
	for i, cr := range r.CustomRules {
		switch cr.Scope {
		case "server", "client", "both":
		default:
			return fmt.Errorf("%w: routing.custom_rules[%d].scope %q is invalid", ErrValidation, i, cr.Scope)
		}
		if err := validateIPCIDRs(fmt.Sprintf("routing.custom_rules[%d].ip_cidrs", i), cr.IPCIDRs); err != nil {
			return err
		}
	}
	return nil
}

func (s *State) validateSubscription() error {
	srv := s.Subscription.Server
	if strings.TrimSpace(srv.Listen) != "" {
		if err := validateHostPort("subscription.server.listen", srv.Listen); err != nil {
			return err
		}
	}
	switch srv.TLSMode {
	case "", "none", "self_signed", "cert_ref", "behind_proxy":
	default:
		return fmt.Errorf("%w: subscription.server.tls_mode %q is invalid", ErrValidation, srv.TLSMode)
	}
	if srv.Enabled && srv.TLSMode == "cert_ref" && strings.TrimSpace(srv.CertRef) == "" {
		return fmt.Errorf("%w: subscription.server.cert_ref must not be empty when tls_mode is \"cert_ref\" and sub-server is enabled", ErrValidation)
	}
	return nil
}

func validatePositiveDuration(field, raw string) error {
	s := strings.TrimSpace(raw)
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return fmt.Errorf("%w: %s %q must be a positive duration", ErrValidation, field, raw)
	}
	return nil
}

func validateScheduleInterval(field, raw string) error {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasSuffix(s, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || days <= 0 {
			return fmt.Errorf("%w: %s %q must be a positive duration", ErrValidation, field, raw)
		}
		return nil
	}
	return validatePositiveDuration(field, raw)
}

func validateHopPortRange(field, spec string) error {
	s := strings.TrimSpace(spec)
	if s == "" {
		return fmt.Errorf("%w: %s must not be empty", ErrValidation, field)
	}
	hasColon := strings.Contains(s, ":")
	hasDash := strings.Contains(s, "-")
	if hasColon && hasDash {
		return fmt.Errorf("%w: %s %q must not mix ':' and '-'", ErrValidation, field, spec)
	}
	var sep string
	switch {
	case hasColon:
		sep = ":"
	case hasDash:
		sep = "-"
	}
	if sep == "" {
		p, err := strconv.Atoi(s)
		if err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("%w: %s %q must be a valid port or port range (1..65535)", ErrValidation, field, spec)
		}
		return nil
	}
	left, right, _ := strings.Cut(s, sep)
	if strings.Contains(right, sep) {
		return fmt.Errorf("%w: %s %q is not a valid port range", ErrValidation, field, spec)
	}
	start, err1 := strconv.Atoi(strings.TrimSpace(left))
	end, err2 := strconv.Atoi(strings.TrimSpace(right))
	if err1 != nil || err2 != nil || start < 1 || start > 65535 || end < 1 || end > 65535 || start > end {
		return fmt.Errorf("%w: %s %q must be a valid port range (1..65535, start <= end)", ErrValidation, field, spec)
	}
	return nil
}

func validateHostPort(field, raw string) error {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: %s %q must be host:port: %v", ErrValidation, field, raw, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%w: %s %q port must be between 1 and 65535", ErrValidation, field, raw)
	}
	if host != "" && !isValidIPOrHost(host) {
		return fmt.Errorf("%w: %s %q has invalid host %q", ErrValidation, field, raw, host)
	}
	return nil
}

func validateIPCIDRs(field string, cidrs []string) error {
	for i, c := range cidrs {
		s := strings.TrimSpace(c)
		if s == "" {
			return fmt.Errorf("%w: %s[%d] must not be empty", ErrValidation, field, i)
		}
		if _, err := netip.ParsePrefix(s); err != nil {
			return fmt.Errorf("%w: %s[%d] %q is not a valid CIDR", ErrValidation, field, i, c)
		}
	}
	return nil
}

func validatePort(field string, enabled bool, port int) error {
	if enabled && (port < 1 || port > 65535) {
		return fmt.Errorf("%w: %s must be between 1 and 65535 when enabled, got %d", ErrValidation, field, port)
	}
	if !enabled && (port < 0 || port > 65535) {
		return fmt.Errorf("%w: %s must be between 0 and 65535, got %d", ErrValidation, field, port)
	}
	return nil
}

func validateIPMode(field, mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "v4", "v6", "both":
		return nil
	default:
		return fmt.Errorf("%w: %s must be \"v4\", \"v6\", or \"both\", got %q", ErrValidation, field, mode)
	}
}

func validateCDNAddresses(field string, addrs []string) error {
	for i, addr := range addrs {
		if addr == "" || strings.TrimSpace(addr) == "" {
			return fmt.Errorf("%w: %s[%d] must not be empty", ErrValidation, field, i)
		}
		if strings.ContainsAny(addr, " \t\r\n") {
			return fmt.Errorf("%w: %s[%d] %q must not contain whitespace", ErrValidation, field, i, addr)
		}
	}
	return nil
}

func validateHysteria2Bandwidth(upMbps, downMbps int) error {
	if upMbps < 0 || downMbps < 0 {
		return fmt.Errorf("%w: protocols.hysteria2 up_mbps (%d) and down_mbps (%d) must be non-negative", ErrValidation, upMbps, downMbps)
	}
	if (upMbps > 0) != (downMbps > 0) {
		return fmt.Errorf("%w: protocols.hysteria2 up_mbps (%d) and down_mbps (%d) must both be 0 or both be > 0", ErrValidation, upMbps, downMbps)
	}
	return nil
}

// ValidateExternalOutbound 校验外部出口类型、禁止已弃用选项键及其协议必填字段。
func ValidateExternalOutbound(ob ExternalOutbound) error {
	if err := rejectDeprecatedOutboundOptionKeys(ob.Tag, ob.Options, "options"); err != nil {
		return err
	}
	obType := strings.ToLower(strings.TrimSpace(ob.Type))
	switch obType {
	case "":
		return fmt.Errorf("%w: external outbound %q type must not be empty", ErrValidation, ob.Tag)
	case "dns":
		return fmt.Errorf("%w: type \"dns\" is forbidden (removed legacy outbound)", ErrValidation)
	case "socks", "http":
		return validateExternalEndpoint(ob, obType)
	case "wireguard":
		return ValidateExternalOutboundWireGuard(ob)
	case "vless":
		if err := validateExternalEndpoint(ob, obType); err != nil {
			return err
		}
		if _, ok := nonEmptyOptionString(ob.Options, "uuid"); !ok {
			return fmt.Errorf("%w: vless outbound %q requires non-empty options.uuid", ErrValidation, ob.Tag)
		}
		return nil
	case "hysteria2", "anytls":
		if err := validateExternalEndpoint(ob, obType); err != nil {
			return err
		}
		if strings.TrimSpace(ob.Password) == "" {
			return fmt.Errorf("%w: %s outbound %q requires non-empty password", ErrValidation, obType, ob.Tag)
		}
		return nil
	case "shadowsocks":
		if err := validateExternalEndpoint(ob, obType); err != nil {
			return err
		}
		if _, ok := nonEmptyOptionString(ob.Options, "method"); !ok {
			return fmt.Errorf("%w: shadowsocks outbound %q requires non-empty options.method", ErrValidation, ob.Tag)
		}
		if strings.TrimSpace(ob.Password) == "" {
			return fmt.Errorf("%w: shadowsocks outbound %q requires non-empty password", ErrValidation, ob.Tag)
		}
		return nil
	default:
		return fmt.Errorf("%w: type %q is unsupported (allowed: socks, http, wireguard, vless, hysteria2, anytls, shadowsocks)", ErrValidation, ob.Type)
	}
}

func rejectDeprecatedOutboundOptionKeys(tag string, raw any, path string) error {
	switch tv := raw.(type) {
	case map[string]any:
		for k, v := range tv {
			childPath := path + "." + k
			switch k {
			case "domain_strategy", "certificate_sha256":
				return fmt.Errorf("%w: 外部出口 %q 包含已弃用选项键 %s（%s）", ErrValidation, tag, k, childPath)
			}
			if err := rejectDeprecatedOutboundOptionKeys(tag, v, childPath); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range tv {
			if err := rejectDeprecatedOutboundOptionKeys(tag, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateExternalEndpoint(ob ExternalOutbound, obType string) error {
	server := strings.TrimSpace(ob.Server)
	if server == "" || !isValidIPOrHost(server) {
		return fmt.Errorf("%w: %s outbound %q requires valid server", ErrValidation, obType, ob.Tag)
	}
	if ob.ServerPort < 1 || ob.ServerPort > 65535 {
		return fmt.Errorf("%w: %s outbound %q requires server_port between 1 and 65535, got %d", ErrValidation, obType, ob.Tag, ob.ServerPort)
	}
	return nil
}

// ValidateExternalOutboundDetours 校验外部出口 detour 目标存在性、禁止自引用与任意长度环路。
func ValidateExternalOutboundDetours(outbounds []ExternalOutbound, warpEnabled bool) error {
	byTag := make(map[string]ExternalOutbound, len(outbounds))
	for i, ob := range outbounds {
		tag := strings.TrimSpace(ob.Tag)
		if tag == "" {
			return fmt.Errorf("%w: routing.external_outbounds[%d]: tag must not be empty", ErrValidation, i)
		}
		if _, reserved := reservedOutboundTags[strings.ToLower(tag)]; reserved {
			return fmt.Errorf("%w: routing.external_outbounds[%d]: tag %q is reserved", ErrValidation, i, tag)
		}
		if _, dup := byTag[tag]; dup {
			return fmt.Errorf("%w: routing.external_outbounds[%d]: duplicate tag %q", ErrValidation, i, tag)
		}
		byTag[tag] = ob
	}

	for i, ob := range outbounds {
		tag := strings.TrimSpace(ob.Tag)
		detour := strings.TrimSpace(ob.Detour)
		if detour == "" {
			continue
		}
		if tag != "" && detour == tag {
			return fmt.Errorf("%w: routing.external_outbounds[%d] %q cannot detour to itself", ErrValidation, i, tag)
		}
		if detour == "warp" {
			if !warpEnabled {
				return fmt.Errorf("%w: routing.external_outbounds[%d] %q detour targets \"warp\" while WARP is disabled", ErrValidation, i, tag)
			}
			continue
		}
		if _, exists := byTag[detour]; !exists {
			return fmt.Errorf("%w: routing.external_outbounds[%d] %q detour target %q does not exist", ErrValidation, i, tag, detour)
		}
	}

	// 三色 DFS 检出任意长度 detour 环路：0 未访问，1 当前栈中，2 已完成。
	color := make(map[string]int, len(byTag))
	var stack []string
	var visit func(tag string) error
	visit = func(tag string) error {
		color[tag] = 1
		stack = append(stack, tag)
		next := strings.TrimSpace(byTag[tag].Detour)
		if next != "" && next != "warp" {
			if _, ok := byTag[next]; ok {
				switch color[next] {
				case 1:
					cycleStart := 0
					for idx, item := range stack {
						if item == next {
							cycleStart = idx
							break
						}
					}
					cycle := append(append([]string(nil), stack[cycleStart:]...), next)
					return fmt.Errorf("%w: external outbound detour cycle detected: %s", ErrValidation, strings.Join(cycle, " -> "))
				case 0:
					if err := visit(next); err != nil {
						return err
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[tag] = 2
		return nil
	}

	for _, ob := range outbounds {
		tag := strings.TrimSpace(ob.Tag)
		if tag == "" || color[tag] != 0 {
			continue
		}
		if err := visit(tag); err != nil {
			return err
		}
	}
	return nil
}

// ValidateExternalOutboundWireGuard 校验自定义外部 WireGuard 出口的必填参数与 CIDR 地址。
func ValidateExternalOutboundWireGuard(ob ExternalOutbound) error {
	if err := validateExternalEndpoint(ob, "wireguard"); err != nil {
		return err
	}
	if len(ob.Options) == 0 {
		return fmt.Errorf("%w: wireguard outbound %q requires options with private_key, peer_public_key, and local_address", ErrValidation, ob.Tag)
	}
	if _, ok := nonEmptyOptionString(ob.Options, "private_key"); !ok {
		return fmt.Errorf("%w: wireguard outbound %q requires non-empty options.private_key", ErrValidation, ob.Tag)
	}
	if _, ok := nonEmptyOptionString(ob.Options, "peer_public_key"); !ok {
		return fmt.Errorf("%w: wireguard outbound %q requires non-empty options.peer_public_key", ErrValidation, ob.Tag)
	}
	rawAddrs, ok := ob.Options["local_address"]
	if !ok {
		return fmt.Errorf("%w: wireguard outbound %q requires options.local_address", ErrValidation, ob.Tag)
	}
	if _, err := ParseWireGuardLocalAddresses(rawAddrs); err != nil {
		return fmt.Errorf("%w: wireguard outbound %q has invalid options.local_address: %v", ErrValidation, ob.Tag, err)
	}
	if rawAllowed, ok := ob.Options["allowed_ips"]; ok && rawAllowed != nil {
		if _, err := ParseWireGuardLocalAddresses(rawAllowed); err != nil {
			return fmt.Errorf("%w: wireguard outbound %q has invalid options.allowed_ips: %v", ErrValidation, ob.Tag, err)
		}
	}
	return nil
}

// ParseWireGuardLocalAddresses 解析并校验 WireGuard local_address（支持 string、[]string 与 []any）。
func ParseWireGuardLocalAddresses(raw any) ([]string, error) {
	var candidates []string
	switch v := raw.(type) {
	case string:
		if s := strings.TrimSpace(v); s != "" {
			candidates = append(candidates, s)
		}
	case []string:
		for _, item := range v {
			candidates = append(candidates, strings.TrimSpace(item))
		}
	case []any:
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("entry[%d] must be a string CIDR", i)
			}
			candidates = append(candidates, strings.TrimSpace(s))
		}
	default:
		return nil, fmt.Errorf("must be a CIDR string or list of CIDR strings")
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("must contain at least one valid CIDR")
	}
	out := make([]string, 0, len(candidates))
	for i, c := range candidates {
		prefix, err := netip.ParsePrefix(c)
		if err != nil {
			return nil, fmt.Errorf("entry[%d] %q is not a valid CIDR", i, c)
		}
		out = append(out, prefix.String())
	}
	return out, nil
}

func nonEmptyOptionString(opts map[string]any, key string) (string, bool) {
	raw, ok := opts[key]
	if !ok {
		return "", false
	}
	s, ok := raw.(string)
	if !ok {
		return "", false
	}
	trimmed := strings.TrimSpace(s)
	return trimmed, trimmed != ""
}

func isValidIPOrHost(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	if len(s) > 253 || strings.ContainsAny(s, ":/\\ \t\r\n?#") {
		return false
	}
	labels := strings.Split(s, ".")
	allDigits := true
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			switch {
			case ch >= '0' && ch <= '9':
			case (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '-':
				allDigits = false
			default:
				return false
			}
		}
	}
	// 全数字且未通过 netip.ParseAddr 校验的字符串属于非法 IPv4（如 999.999.999.999）。
	return !allDigits
}
