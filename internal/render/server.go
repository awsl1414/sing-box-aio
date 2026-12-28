package render

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	SingBoxSchemaURL = "https://sing-box.sagernet.org/schema.json"

	// DefaultHTTPClientTag 是用于拉取远程 .srs 规则集的显式 HTTP 客户端标签。
	DefaultHTTPClientTag = "http-client-direct"

	// DefaultWARPEndpointTag 是 WARP WireGuard 顶层 endpoint 的默认标签（与 routing.OutboundWARP 精确一致）。
	DefaultWARPEndpointTag = "warp"

	// DefaultWARPPeerPublicKey 是 Cloudflare WARP 服务端官方 WireGuard 公钥（非用户账户凭据）。
	DefaultWARPPeerPublicKey = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="

	// DefaultRulesetCacheDir 是服务端规则集本地缓存目录（用于 rule_set.initial_path）。
	DefaultRulesetCacheDir = app.DefaultRulesetCacheDir

	DefaultDashboardDir = app.DefaultDashboardDir

	// DefaultCacheDBPath 是服务端 SQLite 缓存库的默认绝对路径，避免 sing-box 在 / 下生成 /cache.db。
	DefaultCacheDBPath = app.DefaultCacheDBPath
)

// ServerRenderOptions 控制服务端配置渲染的可注入外部依赖与覆写项。
type ServerRenderOptions struct {
	Registry          *protocol.Registry
	CertResolver      protocol.CertResolver
	ExternalUIDir     string
	CacheFilePath     string
	ECHKeyPath        string
	ECHKeys           []string
	RuleSetURLs       map[string]string
	WARPPeerPublicKey string
}

type stateCertResolver struct {
	st *state.State
}

func (r stateCertResolver) Resolve(certRef string) (protocol.ResolvedCert, error) {
	ref := strings.TrimSpace(certRef)
	if ref == "" || ref == "self_signed" {
		ss := r.st.Certificates.SelfSigned
		if strings.TrimSpace(ss.CertPath) == "" || strings.TrimSpace(ss.KeyPath) == "" {
			return protocol.ResolvedCert{}, app.ValidationError("cert_self_signed_missing", "self_signed certificate paths are empty", nil)
		}
		return protocol.ResolvedCert{
			CertPath: ss.CertPath,
			KeyPath:  ss.KeyPath,
			SNI:      ss.SNI,
		}, nil
	}
	for _, p := range r.st.Certificates.Providers {
		if p.Tag == ref {
			sni := ""
			if len(p.Domains) > 0 {
				sni = p.Domains[0]
			}
			return protocol.ResolvedCert{
				ProviderTag: p.Tag,
				SNI:         sni,
			}, nil
		}
	}
	for _, m := range r.st.Certificates.Managed {
		if m.Tag == ref {
			if strings.TrimSpace(m.CertPath) == "" || strings.TrimSpace(m.KeyPath) == "" {
				return protocol.ResolvedCert{}, app.ValidationError("cert_managed_missing", fmt.Sprintf("managed certificate %q paths are empty", ref), nil)
			}
			return protocol.ResolvedCert{
				CertPath: m.CertPath,
				KeyPath:  m.KeyPath,
				SNI:      strings.TrimSpace(m.Domain),
			}, nil
		}
	}
	return protocol.ResolvedCert{}, app.NotFoundError("cert_ref_not_found", fmt.Sprintf("certificate reference %q not found", ref), nil)
}

// RenderServerConfig 从单一事实状态单向渲染符合 sing-box >= 1.14（前瞻兼容 1.15）
// 零弃用规范的服务端 config.json，并按 RFC 7396 深度合并 state.CustomOverride。
func RenderServerConfig(st *state.State, opts ServerRenderOptions) ([]byte, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "state must not be nil", nil)
	}
	if err := st.Validate(); err != nil {
		return nil, app.ValidationError("state_invalid", fmt.Sprintf("validate state: %v", err), err)
	}

	reg := opts.Registry
	if reg == nil {
		reg = protocol.NewRegistry()
	}
	resolver := opts.CertResolver
	if resolver == nil {
		resolver = stateCertResolver{st: st}
	}

	providers, err := buildCertificateProviders(st)
	if err != nil {
		return nil, err
	}

	inbounds, err := buildServerInbounds(st, reg, resolver, opts)
	if err != nil {
		return nil, err
	}

	endpoints, err := buildEndpoints(st, opts)
	if err != nil {
		return nil, err
	}

	outbounds, err := buildOutbounds(st)
	if err != nil {
		return nil, err
	}

	dnsServers := []map[string]any{
		{
			"type": "local",
			"tag":  "dns-local",
		},
	}
	dnsFinal := "dns-local"
	isNAT64 := st.Server.NAT64Enabled || sys.IsIPv6Only(st.Server.IPv4, st.Server.IPv6)
	if isNAT64 {
		nat64DNS := strings.TrimSpace(st.Server.NAT64DNS)
		if nat64DNS == "" {
			nat64DNS = sys.DefaultNAT64DNS
		}
		dnsServers = append(dnsServers, map[string]any{
			"type":   "udp",
			"tag":    "dns-nat64",
			"server": nat64DNS,
		})
		dnsFinal = "dns-nat64"
	}

	effectiveStrategy := strings.TrimSpace(st.Routing.IPStrategy)
	if isNAT64 {
		switch effectiveStrategy {
		case "", "prefer_ipv4", "ipv4_only":
			effectiveStrategy = "ipv6_only"
		}
	}

	route, err := buildRoute(st, opts, dnsFinal, effectiveStrategy)
	if err != nil {
		return nil, err
	}
	experimental := buildExperimental(st, opts)

	cfg := map[string]any{
		"$schema": SingBoxSchemaURL,
		"log": map[string]any{
			"level":     "info",
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers":    dnsServers,
			"final":      dnsFinal,
			"optimistic": true,
		},
		"http_clients": []map[string]any{
			{
				// sing-box 1.14.11 run 拒绝指向空 direct 出站的 detour，省略即走默认直连拨号。
				"tag": DefaultHTTPClientTag,
			},
		},
		"inbounds":     inbounds,
		"outbounds":    outbounds,
		"route":        route,
		"experimental": experimental,
	}
	if len(providers) > 0 {
		cfg["certificate_providers"] = providers
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}

	if len(st.CustomOverride) > 0 {
		normalizedCfg, err := normalizeJSONMap(cfg)
		if err != nil {
			return nil, fmt.Errorf("normalize server config before merge: %w", err)
		}
		normalizedPatch, err := normalizeJSONMap(st.CustomOverride)
		if err != nil {
			return nil, app.ValidationError("override_invalid", fmt.Sprintf("normalize custom_override: %v", err), err)
		}
		cfg = ApplyMergePatch(normalizedCfg, normalizedPatch)
	}

	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal server config: %w", err)
	}
	return append(out, '\n'), nil
}

func normalizeJSONMap(in map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func buildCertificateProviders(st *state.State) ([]map[string]any, error) {
	if len(st.Certificates.Providers) == 0 {
		return nil, nil
	}
	out := make([]map[string]any, 0, len(st.Certificates.Providers))
	for _, p := range st.Certificates.Providers {
		kt := strings.ToLower(strings.TrimSpace(p.KeyType))
		if strings.Contains(kt, "ed25519") {
			return nil, app.ValidationError("cert_ed25519_forbidden", fmt.Sprintf("certificate provider %q uses forbidden ed25519 key type", p.Tag), nil)
		}
		provider := map[string]any{
			"tag":    p.Tag,
			"domain": p.Domains,
		}
		switch p.Type {
		case "acme":
			provider["type"] = "acme"
			if mapped := mapACMEKeyType(kt); mapped != "" {
				provider["key_type"] = mapped
			}
			if email := strings.TrimSpace(p.Email); email != "" {
				provider["email"] = email
			}
			if dataDir := strings.TrimSpace(p.DataDirectory); dataDir != "" {
				provider["data_directory"] = dataDir
			}
			if p.Challenge == "dns01" {
				provider["disable_http_challenge"] = true
				if dnsProvider := strings.TrimSpace(p.DNSProvider); dnsProvider != "" {
					dns01 := map[string]any{
						"provider": dnsProvider,
					}
					if dnsToken := strings.TrimSpace(p.DNSAPIToken); dnsToken != "" {
						dns01["api_token"] = dnsToken
					}
					provider["dns01_challenge"] = dns01
				}
			}
		case "cloudflare_origin_ca":
			// sing-box 1.14 官方注册名为 cloudflare-origin-ca（连字符）。
			provider["type"] = "cloudflare-origin-ca"
			if strings.HasPrefix(kt, "rsa") {
				provider["request_type"] = "origin-rsa"
			} else {
				provider["request_type"] = "origin-ecc"
			}
			if key := strings.TrimSpace(p.OriginCAKey); key != "" {
				provider["origin_ca_key"] = key
			}
			if dataDir := strings.TrimSpace(p.DataDirectory); dataDir != "" {
				provider["data_directory"] = dataDir
			}
		default:
			return nil, app.ValidationError("cert_provider_invalid", fmt.Sprintf("unsupported certificate provider type %q", p.Type), nil)
		}
		out = append(out, provider)
	}
	return out, nil
}

func mapACMEKeyType(kt string) string {
	switch kt {
	case "ecdsa-p256":
		return "p256"
	case "ecdsa-p384":
		return "p384"
	case "rsa-2048":
		return "rsa2048"
	case "rsa-4096":
		return "rsa4096"
	default:
		return ""
	}
}

func buildServerInbounds(st *state.State, reg *protocol.Registry, resolver protocol.CertResolver, opts ServerRenderOptions) ([]map[string]any, error) {
	inbounds := make([]map[string]any, 0, 8)
	for _, d := range reg.List() {
		validateSt := st
		if d.Name == "vless_httpupgrade_ech" &&
			st.Protocols.VLESSHTTPUpgradeECH.Enabled &&
			st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled &&
			strings.TrimSpace(st.Protocols.VLESSHTTPUpgradeECH.ECHKey) == "" &&
			(strings.TrimSpace(opts.ECHKeyPath) != "" || len(opts.ECHKeys) > 0) {
			cp := *st
			cp.Protocols.VLESSHTTPUpgradeECH.ECHKey = "external-ech-key"
			validateSt = &cp
		}
		if err := d.Validate(validateSt); err != nil {
			return nil, err
		}
		built, err := d.BuildServerInbounds(st, resolver)
		if err != nil {
			return nil, err
		}
		for _, in := range built {
			if tlsObj, ok := in["tls"].(map[string]any); ok {
				if echObj, ok := tlsObj["ech"].(map[string]any); ok && echObj["enabled"] == true {
					switch {
					case strings.TrimSpace(opts.ECHKeyPath) != "":
						echObj["key_path"] = strings.TrimSpace(opts.ECHKeyPath)
					case len(opts.ECHKeys) > 0:
						echObj["key"] = opts.ECHKeys
					case strings.TrimSpace(st.Protocols.VLESSHTTPUpgradeECH.ECHKey) != "":
						echObj["key"] = parseECHKeyLines(st.Protocols.VLESSHTTPUpgradeECH.ECHKey)
					default:
						return nil, app.ValidationError("ech_key_missing", "vless_httpupgrade_ech has ech_enabled=true but no ECH key or key_path is configured", nil)
					}
				}
			}
			inbounds = append(inbounds, in)
		}
	}

	if st.Tunnel.Cloudflared.Enabled {
		cf := st.Tunnel.Cloudflared
		if strings.TrimSpace(cf.Token) == "" {
			return nil, app.ValidationError("cloudflared_missing_token", "tunnel.cloudflared.token must not be empty when enabled", nil)
		}
		proto := strings.ToLower(strings.TrimSpace(cf.Protocol))
		if proto == "" {
			proto = "auto"
		}
		if cf.PostQuantum && (proto == "http2" || proto == "h2mux") {
			return nil, app.ValidationError("cloudflared_invalid_post_quantum", fmt.Sprintf("tunnel.cloudflared.post_quantum is only compatible with protocol \"auto\" or \"quic\", got %q", cf.Protocol), nil)
		}
		inbounds = append(inbounds, map[string]any{
			"type":         "cloudflared",
			"tag":          "cloudflared-in",
			"token":        cf.Token,
			"protocol":     proto,
			"post_quantum": cf.PostQuantum,
		})
	}

	return inbounds, nil
}

func buildEndpoints(st *state.State, opts ServerRenderOptions) ([]map[string]any, error) {
	var endpoints []map[string]any
	seenTags := make(map[string]struct{})

	warp := st.Routing.WARP
	if warp.Enabled {
		if strings.TrimSpace(warp.PrivateKey) == "" {
			return nil, app.ValidationError("warp_missing_private_key", "routing.warp.private_key must not be empty when WARP is enabled (hardcoded fallback accounts are forbidden)", nil)
		}
		var addrs []string
		if strings.TrimSpace(warp.LocalV4) != "" {
			addrs = append(addrs, normalizePrefix(warp.LocalV4, "/32"))
		}
		if strings.TrimSpace(warp.LocalV6) != "" {
			addrs = append(addrs, normalizePrefix(warp.LocalV6, "/128"))
		}
		if len(addrs) == 0 {
			return nil, app.ValidationError("warp_missing_address", "routing.warp requires at least one of local_v4 or local_v6 when enabled", nil)
		}

		host, port, err := splitHostPortDefault(warp.Endpoint, "162.159.192.1", 2408)
		if err != nil {
			return nil, app.ValidationError("warp_invalid_endpoint", fmt.Sprintf("invalid routing.warp.endpoint %q: %v", warp.Endpoint, err), err)
		}
		peerPub := strings.TrimSpace(opts.WARPPeerPublicKey)
		if peerPub == "" {
			peerPub = DefaultWARPPeerPublicKey
		}

		peer := map[string]any{
			"address":     host,
			"port":        port,
			"public_key":  peerPub,
			"allowed_ips": []string{"0.0.0.0/0", "::/0"},
		}
		if warp.Reserved != [3]int{0, 0, 0} {
			peer["reserved"] = []int{warp.Reserved[0], warp.Reserved[1], warp.Reserved[2]}
		}

		endpoints = append(endpoints, map[string]any{
			"type":        "wireguard",
			"tag":         DefaultWARPEndpointTag,
			"address":     addrs,
			"private_key": warp.PrivateKey,
			"mtu":         1280,
			"peers":       []map[string]any{peer},
		})
		seenTags[DefaultWARPEndpointTag] = struct{}{}
	}

	for i, ext := range st.Routing.ExternalOutbounds {
		if strings.ToLower(strings.TrimSpace(ext.Type)) != "wireguard" {
			continue
		}
		if strings.TrimSpace(ext.Tag) == "" {
			return nil, app.ValidationError("external_outbound_invalid", fmt.Sprintf("routing.external_outbounds[%d] requires non-empty tag", i), nil)
		}
		if err := state.ValidateExternalOutboundWireGuard(ext); err != nil {
			return nil, app.ValidationError("external_wireguard_invalid", fmt.Sprintf("routing.external_outbounds[%d]: %v", i, err), err)
		}
		tag := strings.TrimSpace(ext.Tag)
		if _, dup := seenTags[tag]; dup {
			return nil, app.ValidationError("endpoint_duplicate_tag", fmt.Sprintf("duplicate wireguard endpoint tag %q", tag), nil)
		}
		localAddrs, err := state.ParseWireGuardLocalAddresses(ext.Options["local_address"])
		if err != nil {
			return nil, app.ValidationError("external_wireguard_invalid", fmt.Sprintf("routing.external_outbounds[%d] local_address: %v", i, err), err)
		}
		allowedIPs := []string{"0.0.0.0/0", "::/0"}
		if rawAllowed, ok := ext.Options["allowed_ips"]; ok && rawAllowed != nil {
			parsedAllowed, err := state.ParseWireGuardLocalAddresses(rawAllowed)
			if err != nil {
				return nil, app.ValidationError("external_wireguard_invalid", fmt.Sprintf("routing.external_outbounds[%d] allowed_ips: %v", i, err), err)
			}
			allowedIPs = parsedAllowed
		}
		privKey := strings.TrimSpace(ext.Options["private_key"].(string))
		peerPubKey := strings.TrimSpace(ext.Options["peer_public_key"].(string))

		mtu := 1280
		if rawMTU, ok := ext.Options["mtu"]; ok && rawMTU != nil {
			parsedMTU, ok := parseOptionInt(rawMTU)
			if !ok || parsedMTU <= 0 {
				return nil, app.ValidationError("external_wireguard_invalid", fmt.Sprintf("routing.external_outbounds[%d] invalid mtu %v", i, rawMTU), nil)
			}
			mtu = parsedMTU
		}

		peer := map[string]any{
			"address":     strings.TrimSpace(ext.Server),
			"port":        ext.ServerPort,
			"public_key":  peerPubKey,
			"allowed_ips": allowedIPs,
		}
		if psk := readOptionalPresharedKey(ext.Options); psk != "" {
			peer["pre_shared_key"] = psk
		}
		if reserved, hasReserved, err := parseOptionReserved(ext.Options["reserved"]); err != nil {
			return nil, app.ValidationError("external_wireguard_invalid", fmt.Sprintf("routing.external_outbounds[%d] reserved: %v", i, err), err)
		} else if hasReserved {
			peer["reserved"] = reserved
		}

		ep := map[string]any{
			"type":        "wireguard",
			"tag":         tag,
			"address":     localAddrs,
			"private_key": privKey,
			"mtu":         mtu,
			"peers":       []map[string]any{peer},
		}
		if detour := strings.TrimSpace(ext.Detour); detour != "" {
			ep["detour"] = detour
		}
		endpoints = append(endpoints, ep)
		seenTags[tag] = struct{}{}
	}

	return endpoints, nil
}

func readOptionalPresharedKey(opts map[string]any) string {
	if raw, ok := opts["pre_shared_key"]; ok {
		if s, ok := raw.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func parseOptionInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		if v != float64(int(v)) {
			return 0, false
		}
		return int(v), true
	default:
		return 0, false
	}
}

func parseOptionReserved(raw any) ([]int, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	var vals []int
	switch v := raw.(type) {
	case [3]int:
		vals = []int{v[0], v[1], v[2]}
	case []int:
		vals = v
	case []any:
		vals = make([]int, len(v))
		for i, item := range v {
			n, ok := parseOptionInt(item)
			if !ok {
				return nil, false, fmt.Errorf("entry[%d] must be an integer", i)
			}
			vals[i] = n
		}
	default:
		return nil, false, fmt.Errorf("must be a 3-element integer array")
	}
	if len(vals) != 3 {
		return nil, false, fmt.Errorf("must contain exactly 3 integers, got %d", len(vals))
	}
	allZero := true
	for i, n := range vals {
		if n < 0 || n > 255 {
			return nil, false, fmt.Errorf("entry[%d] %d out of range [0, 255]", i, n)
		}
		if n != 0 {
			allZero = false
		}
	}
	if allZero {
		return nil, false, nil
	}
	return vals, true, nil
}

func normalizePrefix(addr, defaultMask string) string {
	trimmed := strings.TrimSpace(addr)
	if strings.Contains(trimmed, "/") {
		return trimmed
	}
	return trimmed + defaultMask
}

func splitHostPortDefault(raw, defaultHost string, defaultPort int) (string, int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultHost, defaultPort, nil
	}
	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("invalid port %q", portStr)
	}
	return host, port, nil
}

func buildOutbounds(st *state.State) ([]map[string]any, error) {
	outbounds := []map[string]any{
		{
			"type": "direct",
			"tag":  "direct",
		},
	}
	reserved := map[string]struct{}{
		"direct":  {},
		"block":   {},
		"warp":    {},
		"dns-out": {},
	}
	for i, ext := range st.Routing.ExternalOutbounds {
		tag := strings.TrimSpace(ext.Tag)
		obType := strings.ToLower(strings.TrimSpace(ext.Type))
		if tag == "" || obType == "" {
			return nil, app.ValidationError("external_outbound_invalid", fmt.Sprintf("routing.external_outbounds[%d] requires non-empty tag and type", i), nil)
		}
		if _, isReserved := reserved[strings.ToLower(tag)]; isReserved {
			return nil, app.ValidationError("external_outbound_reserved", fmt.Sprintf("routing.external_outbounds[%d] tag %q is reserved", i, tag), nil)
		}
		if obType == "dns" {
			return nil, app.ValidationError("external_outbound_forbidden", fmt.Sprintf("routing.external_outbounds[%d] cannot use removed legacy type \"dns\"", i), nil)
		}
		if obType == "wireguard" {
			// sing-box 1.14+ 要求 WireGuard 必须放在顶层 endpoints，绝不写入 outbounds。
			continue
		}
		if err := state.ValidateExternalOutbound(ext); err != nil {
			return nil, app.ValidationError("external_outbound_invalid", fmt.Sprintf("routing.external_outbounds[%d]: %v", i, err), err)
		}

		ob := map[string]any{
			"type": obType,
			"tag":  tag,
		}
		if server := strings.TrimSpace(ext.Server); server != "" {
			ob["server"] = server
		}
		if ext.ServerPort > 0 {
			ob["server_port"] = ext.ServerPort
		}
		if detour := strings.TrimSpace(ext.Detour); detour != "" {
			ob["detour"] = detour
		}

		switch obType {
		case "socks", "http":
			if ext.Username != "" {
				ob["username"] = ext.Username
			}
			if ext.Password != "" {
				ob["password"] = ext.Password
			}
			for k, v := range ext.Options {
				switch k {
				case "type", "tag", "server", "server_port", "detour":
					continue
				}
				ob[k] = v
			}
		case "vless":
			ob["uuid"] = readOptionString(ext.Options, "uuid")
			if flow := readOptionString(ext.Options, "flow"); flow != "" {
				ob["flow"] = flow
			}
			if pe := readOptionString(ext.Options, "packet_encoding"); pe != "" {
				ob["packet_encoding"] = pe
			}
			if tr, ok := ext.Options["transport"].(map[string]any); ok {
				ob["transport"] = tr
			}
			if tlsObj, ok := buildExternalOutboundTLS(ext.Options, false); ok {
				ob["tls"] = tlsObj
			}
		case "hysteria2":
			ob["password"] = strings.TrimSpace(ext.Password)
			if up, ok := parseOptionInt(ext.Options["up_mbps"]); ok && up > 0 {
				ob["up_mbps"] = up
			}
			if down, ok := parseOptionInt(ext.Options["down_mbps"]); ok && down > 0 {
				ob["down_mbps"] = down
			}
			if obfsMap, ok := ext.Options["obfs"].(map[string]any); ok {
				ob["obfs"] = obfsMap
			}
			if tlsObj, ok := buildExternalOutboundTLS(ext.Options, true); ok {
				ob["tls"] = tlsObj
			}
		case "anytls":
			ob["password"] = strings.TrimSpace(ext.Password)
			if tlsObj, ok := buildExternalOutboundTLS(ext.Options, true); ok {
				ob["tls"] = tlsObj
			}
		case "shadowsocks":
			ob["method"] = readOptionString(ext.Options, "method")
			ob["password"] = strings.TrimSpace(ext.Password)
			if plugin := readOptionString(ext.Options, "plugin"); plugin != "" {
				ob["plugin"] = plugin
			}
			if pluginOpts := readOptionString(ext.Options, "plugin_opts"); pluginOpts != "" {
				ob["plugin_opts"] = pluginOpts
			}
		}

		outbounds = append(outbounds, ob)
	}
	return outbounds, nil
}

func readOptionString(opts map[string]any, key string) string {
	if len(opts) == 0 {
		return ""
	}
	raw, ok := opts[key]
	if !ok {
		return ""
	}
	s, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func buildExternalOutboundTLS(opts map[string]any, defaultEnabled bool) (map[string]any, bool) {
	if rawTLS, ok := opts["tls"].(map[string]any); ok {
		cloned := make(map[string]any, len(rawTLS)+1)
		for k, v := range rawTLS {
			cloned[k] = v
		}
		if defaultEnabled {
			if _, hasEnabled := cloned["enabled"]; !hasEnabled {
				cloned["enabled"] = true
			}
		}
		return cloned, true
	}
	if !defaultEnabled {
		return nil, false
	}
	return map[string]any{"enabled": true}, true
}

func buildRoute(st *state.State, opts ServerRenderOptions, defaultResolver, effectiveStrategy string) (map[string]any, error) {
	rules := []map[string]any{
		{"action": "sniff"},
	}
	if effectiveStrategy != "" {
		rules = append(rules, map[string]any{
			"action":   "resolve",
			"strategy": effectiveStrategy,
		})
	}

	var referencedSets []string
	seenSets := make(map[string]struct{})
	trackRuleSets := func(tags []string) {
		for _, tag := range tags {
			t := strings.TrimSpace(tag)
			if t == "" {
				continue
			}
			if _, ok := seenSets[t]; ok {
				continue
			}
			seenSets[t] = struct{}{}
			referencedSets = append(referencedSets, t)
		}
	}

	for _, r := range routing.EffectiveServerRules(st) {
		if r.Final {
			continue
		}
		if r.Source == routing.SourcePrivate {
			rules = append(rules, map[string]any{
				"ip_is_private": true,
				"action":        "route",
				"outbound":      "direct",
			})
			continue
		}
		if matched := buildMatchRule(r.RuleSets, r.Domains, r.IPCIDRs, r.Outbound); len(matched) > 0 {
			rules = append(rules, matched...)
			trackRuleSets(r.RuleSets)
		}
	}

	if strings.TrimSpace(defaultResolver) == "" {
		defaultResolver = "dns-local"
	}
	ddr := map[string]any{
		"server": defaultResolver,
	}
	if effectiveStrategy != "" {
		ddr["strategy"] = effectiveStrategy
	}
	route := map[string]any{
		"default_domain_resolver": ddr,
		"default_http_client":     DefaultHTTPClientTag,
		"rules":                   rules,
		"final":                   "direct",
	}

	if len(referencedSets) > 0 {
		cacheDir := strings.TrimSpace(st.Routing.Ruleset.CacheDir)
		if cacheDir == "" {
			cacheDir = DefaultRulesetCacheDir
		}
		ruleSets := make([]map[string]any, 0, len(referencedSets))
		for _, tag := range referencedSets {
			rsURL, err := resolveRuleSetURL(st, tag, opts.RuleSetURLs)
			if err != nil {
				return nil, err
			}
			ruleSets = append(ruleSets, map[string]any{
				"type":         "remote",
				"tag":          tag,
				"format":       "binary",
				"url":          rsURL,
				"initial_path": routing.LocalSRSPath(cacheDir, tag),
			})
		}
		route["rule_set"] = ruleSets
	}

	return route, nil
}

func cleanMatchSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, s := range items {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func buildMatchRule(ruleSets, domains, ipCIDRs []string, outbound string) []map[string]any {
	cleanRS := cleanMatchSlice(ruleSets)
	cleanDomains := cleanMatchSlice(domains)
	cleanCIDRs := cleanMatchSlice(ipCIDRs)
	if len(cleanRS) == 0 && len(cleanDomains) == 0 && len(cleanCIDRs) == 0 {
		return nil
	}
	target := strings.TrimSpace(outbound)
	makeRule := func(field string, values []string) map[string]any {
		rule := map[string]any{
			field: values,
		}
		if target == "block" || target == "reject" {
			rule["action"] = "reject"
		} else {
			out := target
			if out == "" {
				out = "direct"
			}
			rule["action"] = "route"
			rule["outbound"] = out
		}
		return rule
	}
	rules := make([]map[string]any, 0, 3)
	if len(cleanRS) > 0 {
		rules = append(rules, makeRule("rule_set", cleanRS))
	}
	if len(cleanDomains) > 0 {
		rules = append(rules, makeRule("domain_suffix", cleanDomains))
	}
	if len(cleanCIDRs) > 0 {
		rules = append(rules, makeRule("ip_cidr", cleanCIDRs))
	}
	return rules
}

func resolveRuleSetURL(st *state.State, tag string, overrides map[string]string) (string, error) {
	if overrides != nil {
		if u := strings.TrimSpace(overrides[tag]); u != "" {
			return u, nil
		}
	}
	cfg := st.Routing.Ruleset
	// 服务端自身不回环请求本机 self-hosted 规则集入口，与 routing.SyncRulesets 保持一致。
	if strings.EqualFold(strings.TrimSpace(cfg.Mirror), routing.MirrorSelfHosted) {
		cfg.Mirror = routing.MirrorGitHub
	}
	rs, err := routing.ResolveRuleset(tag, cfg, st.Subscription.Server.PublicURL, st.Subscription.Server.Token)
	if err != nil {
		return "", app.ValidationError("ruleset_resolve_failed", fmt.Sprintf("resolve server ruleset %q: %v", tag, err), err)
	}
	return rs.SRSURL, nil
}

// parseECHKeyLines 将 ECH 私钥或配置文本转换为 sing-box 所需的字符串切片；
// 对 PEM 块保持完整性避免拆行破坏格式，对非 PEM 文本按行拆分并剔除空行。
func parseECHKeyLines(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "-----BEGIN ") {
		var blocks []string
		rest := []byte(trimmed)
		for {
			block, next := pem.Decode(rest)
			if block == nil {
				break
			}
			blocks = append(blocks, strings.TrimSpace(string(pem.EncodeToMemory(block))))
			rest = next
		}
		if len(blocks) > 0 {
			return blocks
		}
		return []string{trimmed}
	}
	var lines []string
	for _, line := range strings.Split(trimmed, "\n") {
		if l := strings.TrimSpace(line); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func buildExperimental(st *state.State, opts ServerRenderOptions) map[string]any {
	cachePath := strings.TrimSpace(opts.CacheFilePath)
	if cachePath == "" {
		cachePath = DefaultCacheDBPath
	}
	exp := map[string]any{
		"cache_file": map[string]any{
			"enabled":   true,
			"store_dns": true,
			"path":      cachePath,
		},
	}
	if st.Core.API.Enabled {
		clashAPI := map[string]any{
			"external_controller": st.Core.API.Listen,
			"secret":              st.Core.API.Secret,
		}
		if st.Core.API.DashboardEnabled {
			uiDir := strings.TrimSpace(opts.ExternalUIDir)
			if uiDir == "" {
				uiDir = DefaultDashboardDir
			}
			clashAPI["external_ui"] = uiDir
		}
		exp["clash_api"] = clashAPI
	}
	return exp
}
