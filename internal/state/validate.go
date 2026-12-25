package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

var (
	// ErrNotFound 表示目标 state.json 文件不存在。
	ErrNotFound = errors.New("state file not found")

	// ErrValidation 表示状态内容未通过结构或合规校验。
	ErrValidation = errors.New("state validation failed")

	// ErrUnsupportedSchemaVersion 表示遇到不支持或高于当前二进制的状态 schema 版本。
	ErrUnsupportedSchemaVersion = fmt.Errorf("%w: unsupported schema version", ErrValidation)
)

// Migrate 在反序列化前执行状态版本迁移，保留既有字段并拒绝未来版本。
func Migrate(raw []byte) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("%w: invalid json: %v", ErrValidation, err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("%w: state must be a JSON object", ErrValidation)
	}

	version := 0
	if rawVer, ok := envelope["schema_version"]; ok && len(rawVer) > 0 {
		if err := json.Unmarshal(rawVer, &version); err != nil {
			return nil, fmt.Errorf("%w: invalid schema_version: %v", ErrValidation, err)
		}
	}

	switch {
	case version < 0 || version > CurrentSchemaVersion:
		return nil, fmt.Errorf("%w: got %d, max supported %d", ErrUnsupportedSchemaVersion, version, CurrentSchemaVersion)
	case version == 0:
		verBytes, err := json.Marshal(CurrentSchemaVersion)
		if err != nil {
			return nil, fmt.Errorf("marshal migrated schema_version: %w", err)
		}
		envelope["schema_version"] = verBytes
		migrated, err := json.Marshal(envelope)
		if err != nil {
			return nil, fmt.Errorf("marshal migrated state: %w", err)
		}
		return migrated, nil
	default:
		return raw, nil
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

	if s.Server.PreferOutputIP != "v4" && s.Server.PreferOutputIP != "v6" {
		return fmt.Errorf("%w: server.prefer_output_ip must be \"v4\" or \"v6\", got %q", ErrValidation, s.Server.PreferOutputIP)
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
	providerTags := make(map[string]CertProvider, len(s.Certificates.Providers))
	for i, p := range s.Certificates.Providers {
		if strings.TrimSpace(p.Tag) == "" {
			return fmt.Errorf("%w: certificates.providers[%d].tag must not be empty", ErrValidation, i)
		}
		if _, dup := providerTags[p.Tag]; dup {
			return fmt.Errorf("%w: duplicate certificate provider tag %q", ErrValidation, p.Tag)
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
		providerTags[p.Tag] = p
	}

	managedTags := make(map[string]struct{}, len(s.Certificates.Managed))
	for i, m := range s.Certificates.Managed {
		if strings.TrimSpace(m.Tag) == "" {
			return fmt.Errorf("%w: certificates.managed[%d].tag must not be empty", ErrValidation, i)
		}
		if _, dup := managedTags[m.Tag]; dup {
			return fmt.Errorf("%w: duplicate managed certificate tag %q", ErrValidation, m.Tag)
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
		managedTags[m.Tag] = struct{}{}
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
	switch p.Hysteria2.BBRProfile {
	case "", "standard", "conservative", "aggressive":
	default:
		return fmt.Errorf("%w: protocols.hysteria2.bbr_profile %q is invalid", ErrValidation, p.Hysteria2.BBRProfile)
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
	for i, ob := range r.ExternalOutbounds {
		obType := strings.ToLower(strings.TrimSpace(ob.Type))
		switch obType {
		case "":
		case "wireguard":
			if err := ValidateExternalOutboundWireGuard(ob); err != nil {
				return fmt.Errorf("%w: routing.external_outbounds[%d]: %v", ErrValidation, i, err)
			}
		case "dns":
			return fmt.Errorf("%w: routing.external_outbounds[%d].type \"dns\" is forbidden (removed legacy outbound)", ErrValidation, i)
		case "socks", "http":
		default:
			return fmt.Errorf("%w: routing.external_outbounds[%d].type %q is unsupported (allowed: socks, http, wireguard)", ErrValidation, i, ob.Type)
		}
	}
	for i, cr := range r.CustomRules {
		switch cr.Scope {
		case "server", "client", "both":
		default:
			return fmt.Errorf("%w: routing.custom_rules[%d].scope %q is invalid", ErrValidation, i, cr.Scope)
		}
	}
	return nil
}

func (s *State) validateSubscription() error {
	srv := s.Subscription.Server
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

func validatePort(field string, enabled bool, port int) error {
	if enabled && (port < 1 || port > 65535) {
		return fmt.Errorf("%w: %s must be between 1 and 65535 when enabled, got %d", ErrValidation, field, port)
	}
	if !enabled && (port < 0 || port > 65535) {
		return fmt.Errorf("%w: %s must be between 0 and 65535, got %d", ErrValidation, field, port)
	}
	return nil
}

// ValidateExternalOutboundWireGuard 校验自定义外部 WireGuard 出口的必填参数与 CIDR 地址。
func ValidateExternalOutboundWireGuard(ob ExternalOutbound) error {
	server := strings.TrimSpace(ob.Server)
	if server == "" || !isValidIPOrHost(server) {
		return fmt.Errorf("%w: wireguard outbound %q requires valid server", ErrValidation, ob.Tag)
	}
	if ob.ServerPort < 1 || ob.ServerPort > 65535 {
		return fmt.Errorf("%w: wireguard outbound %q requires server_port between 1 and 65535, got %d", ErrValidation, ob.Tag, ob.ServerPort)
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
