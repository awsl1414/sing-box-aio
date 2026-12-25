package render

import (
	"encoding/json"
	"fmt"
	"net"
	"path"
	"strconv"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// SingBoxSchemaURL 是 sing-box 官方 JSON Schema 地址。
	SingBoxSchemaURL = "https://sing-box.sagernet.org/schema.json"

	// DefaultHTTPClientTag 是用于拉取远程 .srs 规则集的显式 HTTP 客户端标签。
	DefaultHTTPClientTag = "http-client-direct"

	// DefaultWARPEndpointTag 是 WARP WireGuard 顶层 endpoint 的默认标签。
	DefaultWARPEndpointTag = "warp-ep"

	// DefaultWARPPeerPublicKey 是 Cloudflare WARP 服务端官方 WireGuard 公钥（非用户账户凭据）。
	DefaultWARPPeerPublicKey = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="

	// DefaultRulesetCacheDir 是服务端规则集本地缓存目录（用于 rule_set.initial_path）。
	DefaultRulesetCacheDir = "/var/lib/sing-box-aio/rulesets"

	// DefaultDashboardDir 是内置 Web Dashboard 静态资源目录默认值。
	DefaultDashboardDir = "/var/lib/sing-box-aio/dashboard"
)

// ServerRenderOptions 控制服务端配置渲染的可注入外部依赖与覆写项。
type ServerRenderOptions struct {
	Registry          *protocol.Registry
	CertResolver      protocol.CertResolver
	ExternalUIDir     string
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

	route := buildRoute(st, opts)
	experimental := buildExperimental(st, opts)

	cfg := map[string]any{
		"$schema": SingBoxSchemaURL,
		"log": map[string]any{
			"level":     "info",
			"timestamp": true,
		},
		"dns": map[string]any{
			"servers": []map[string]any{
				{
					"type": "local",
					"tag":  "dns-local",
				},
				{
					"type":   "https",
					"tag":    "dns-remote",
					"server": "1.1.1.1",
				},
			},
			"final":      "dns-local",
			"optimistic": true,
		},
		"http_clients": []map[string]any{
			{
				"tag":    DefaultHTTPClientTag,
				"detour": "direct",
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
			if p.Challenge == "dns01" {
				provider["disable_http_challenge"] = true
			}
		case "cloudflare_origin_ca":
			// sing-box 1.14 官方注册名为 cloudflare-origin-ca（连字符）。
			provider["type"] = "cloudflare-origin-ca"
			if strings.HasPrefix(kt, "rsa") {
				provider["request_type"] = "origin-rsa"
			} else {
				provider["request_type"] = "origin-ecc"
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
	case "ecdsa-p256", "p256":
		return "p256"
	case "ecdsa-p384", "p384":
		return "p384"
	case "rsa-2048", "rsa2048":
		return "rsa2048"
	case "rsa-4096", "rsa4096":
		return "rsa4096"
	default:
		return ""
	}
}

func buildServerInbounds(st *state.State, reg *protocol.Registry, resolver protocol.CertResolver, opts ServerRenderOptions) ([]map[string]any, error) {
	inbounds := make([]map[string]any, 0, 8)
	for _, d := range reg.List() {
		if err := d.Validate(st); err != nil {
			return nil, err
		}
		built, err := d.BuildServerInbounds(st, resolver)
		if err != nil {
			return nil, err
		}
		for _, in := range built {
			if tlsObj, ok := in["tls"].(map[string]any); ok {
				if echObj, ok := tlsObj["ech"].(map[string]any); ok && echObj["enabled"] == true {
					if opts.ECHKeyPath != "" {
						echObj["key_path"] = opts.ECHKeyPath
					} else if len(opts.ECHKeys) > 0 {
						echObj["key"] = opts.ECHKeys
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
		proto := strings.TrimSpace(cf.Protocol)
		if proto == "" {
			proto = "auto"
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
	warp := st.Routing.WARP
	if !warp.Enabled {
		return nil, nil
	}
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
		"tag":        "warp-peer",
		"address":    host,
		"port":       port,
		"public_key": peerPub,
	}
	if warp.Reserved != [3]int{0, 0, 0} {
		peer["reserved"] = []int{warp.Reserved[0], warp.Reserved[1], warp.Reserved[2]}
	}

	return []map[string]any{
		{
			"type":        "wireguard",
			"tag":         DefaultWARPEndpointTag,
			"address":     addrs,
			"private_key": warp.PrivateKey,
			"mtu":         1280,
			"peers":       []map[string]any{peer},
		},
	}, nil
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
	for i, ext := range st.Routing.ExternalOutbounds {
		if strings.TrimSpace(ext.Tag) == "" || strings.TrimSpace(ext.Type) == "" {
			return nil, app.ValidationError("external_outbound_invalid", fmt.Sprintf("routing.external_outbounds[%d] requires non-empty tag and type", i), nil)
		}
		if ext.Type == "dns" {
			return nil, app.ValidationError("external_outbound_forbidden", fmt.Sprintf("routing.external_outbounds[%d] cannot use removed legacy type \"dns\"", i), nil)
		}
		ob := map[string]any{
			"type": ext.Type,
			"tag":  ext.Tag,
		}
		if ext.Server != "" {
			ob["server"] = ext.Server
		}
		if ext.ServerPort > 0 {
			ob["server_port"] = ext.ServerPort
		}
		if ext.Username != "" {
			ob["username"] = ext.Username
		}
		if ext.Password != "" {
			ob["password"] = ext.Password
		}
		for k, v := range ext.Options {
			if k == "domain_strategy" {
				continue
			}
			ob[k] = v
		}
		outbounds = append(outbounds, ob)
	}
	return outbounds, nil
}

func buildRoute(st *state.State, opts ServerRenderOptions) map[string]any {
	rules := []map[string]any{
		{"action": "sniff"},
	}
	if s := strings.TrimSpace(st.Routing.IPStrategy); s != "" {
		rules = append(rules, map[string]any{
			"action":     "resolve",
			"strategy":   s,
			"route_only": true,
		})
	}
	rules = append(rules, map[string]any{
		"ip_is_private": true,
		"action":        "route",
		"outbound":      "direct",
	})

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

	for _, cr := range st.Routing.CustomRules {
		if !cr.Enabled || (cr.Scope != "server" && cr.Scope != "both") {
			continue
		}
		if rule, ok := buildMatchRule(cr.RuleSets, cr.Domains, cr.IPCIDRs, cr.Outbound); ok {
			rules = append(rules, rule)
			trackRuleSets(cr.RuleSets)
		}
	}
	for _, sr := range st.Routing.ServerRules {
		if !sr.Enabled {
			continue
		}
		if rule, ok := buildMatchRule(sr.RuleSets, sr.Domains, sr.IPCIDRs, sr.Outbound); ok {
			rules = append(rules, rule)
			trackRuleSets(sr.RuleSets)
		}
	}

	route := map[string]any{
		"default_domain_resolver": map[string]any{
			"server": "dns-local",
		},
		"default_http_client": DefaultHTTPClientTag,
		"rules":               rules,
		"final":               "direct",
	}

	if len(referencedSets) > 0 {
		cacheDir := strings.TrimSpace(st.Routing.Ruleset.CacheDir)
		if cacheDir == "" {
			cacheDir = DefaultRulesetCacheDir
		}
		ruleSets := make([]map[string]any, 0, len(referencedSets))
		for _, tag := range referencedSets {
			ruleSets = append(ruleSets, map[string]any{
				"type":         "remote",
				"tag":          tag,
				"format":       "binary",
				"url":          resolveRuleSetURL(st, tag, opts.RuleSetURLs),
				"initial_path": path.Join(cacheDir, tag+".srs"),
			})
		}
		route["rule_set"] = ruleSets
	}

	return route
}

func buildMatchRule(ruleSets, domains, ipCIDRs []string, outbound string) (map[string]any, bool) {
	if len(ruleSets) == 0 && len(domains) == 0 && len(ipCIDRs) == 0 {
		return nil, false
	}
	rule := make(map[string]any)
	if len(ruleSets) > 0 {
		rule["rule_set"] = ruleSets
	}
	if len(domains) > 0 {
		rule["domain_suffix"] = domains
	}
	if len(ipCIDRs) > 0 {
		rule["ip_cidr"] = ipCIDRs
	}
	target := strings.TrimSpace(outbound)
	if target == "block" || target == "reject" {
		rule["action"] = "reject"
	} else {
		if target == "" {
			target = "direct"
		}
		rule["action"] = "route"
		rule["outbound"] = target
	}
	return rule, true
}

func resolveRuleSetURL(st *state.State, tag string, overrides map[string]string) string {
	if overrides != nil {
		if u := strings.TrimSpace(overrides[tag]); u != "" {
			return u
		}
	}
	rs := st.Routing.Ruleset
	if rs.Provider == "custom" && strings.Contains(rs.CustomTemplates.SRS, "{tag}") {
		return strings.ReplaceAll(rs.CustomTemplates.SRS, "{tag}", tag)
	}
	var base string
	if rs.Provider == "metacubex" {
		base = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/" + tag + ".srs"
	} else {
		base = "https://raw.githubusercontent.com/DustinWin/ruleset_geodata/sing-box-ruleset/" + tag + ".srs"
	}
	if rs.Mirror == "jsdelivr" && rs.Provider != "metacubex" {
		return "https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@sing-box-ruleset/" + tag + ".srs"
	}
	if prefix := strings.TrimSpace(rs.CustomMirrorPrefix); prefix != "" && rs.Mirror == "custom_url" {
		return strings.TrimRight(prefix, "/") + "/" + base
	}
	return base
}

func buildExperimental(st *state.State, opts ServerRenderOptions) map[string]any {
	exp := map[string]any{
		"cache_file": map[string]any{
			"enabled":   true,
			"store_dns": true,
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
