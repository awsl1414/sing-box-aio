package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var forbiddenKeys = map[string]bool{
	"geoip":                          true,
	"geosite":                        true,
	"sniff":                          true,
	"sniff_override_destination":     true,
	"domain_strategy":                true,
	"download_detour":                true,
	"independent_cache":              true,
	"store_rdrc":                     true,
	"rule_set_ip_cidr_accept_empty":  true,
	"acme":                           true,
	"stack":                          true,
	"quic_session_receive_window":    true,
	"pq_signature_schemes_enabled":   true,
	"dynamic_record_sizing_disabled": true,
	"fragment":                       true,
	"record_fragment":                true,
	"route_only":                     true,
	"certificate_sha256":             true,
}

func assertZeroDeprecationCompliance(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal rendered server config: %v\n%s", err, string(raw))
	}

	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch tv := v.(type) {
		case map[string]any:
			for k, val := range tv {
				if forbiddenKeys[k] {
					t.Errorf("forbidden deprecated/removed key %q found at %s", k, path+"."+k)
				}
				walk(path+"."+k, val)
			}
		case []any:
			for i, item := range tv {
				walk(path+"[]", item)
				_ = i
			}
		}
	}
	walk("$", doc)

	// 严禁出现 type: "dns" 的旧版特殊 outbound。
	if obs, ok := doc["outbounds"].([]any); ok {
		for _, item := range obs {
			if m, ok := item.(map[string]any); ok && m["type"] == "dns" {
				t.Errorf("forbidden legacy outbound type \"dns\" found: %+v", m)
			}
		}
	}
	// 严禁 DNS rule 中出现 strategy 或旧版字符串 server。
	if dnsObj, ok := doc["dns"].(map[string]any); ok {
		if servers, ok := dnsObj["servers"].([]any); ok {
			for _, item := range servers {
				if _, isStr := item.(string); isStr {
					t.Errorf("forbidden legacy string DNS server format: %v", item)
				}
			}
		}
	}
	// 严禁 certificate_providers 使用 ed25519。
	if cps, ok := doc["certificate_providers"].([]any); ok {
		for _, item := range cps {
			if m, ok := item.(map[string]any); ok {
				if kt, ok := m["key_type"].(string); ok && strings.Contains(strings.ToLower(kt), "ed25519") {
					t.Errorf("forbidden ed25519 key_type in certificate_providers: %+v", m)
				}
			}
		}
	}
	// sing-box 1.14.11 强制要求 endpoints[].peers[] 包含非空 allowed_ips，且严禁出现未知字段 peers[].tag。
	if eps, ok := doc["endpoints"].([]any); ok {
		for _, epItem := range eps {
			ep, ok := epItem.(map[string]any)
			if !ok || ep["type"] != "wireguard" {
				continue
			}
			peers, _ := ep["peers"].([]any)
			for _, pItem := range peers {
				peer, ok := pItem.(map[string]any)
				if !ok {
					continue
				}
				if _, hasTag := peer["tag"]; hasTag {
					t.Errorf("forbidden wireguard peer field \"tag\" found in endpoint %v: %+v", ep["tag"], peer)
				}
				allowed, ok := peer["allowed_ips"].([]any)
				if !ok || len(allowed) == 0 {
					t.Errorf("wireguard endpoint %v peer missing non-empty allowed_ips: %+v", ep["tag"], peer)
				}
			}
		}
	}
	// 必须声明顶层 $schema。
	if doc["$schema"] != SingBoxSchemaURL {
		t.Errorf("$schema = %v, want %q", doc["$schema"], SingBoxSchemaURL)
	}
	return doc
}

func TestRenderServerConfigPrimaryDefaults(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}

	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	inbounds := doc["inbounds"].([]any)
	if len(inbounds) != 3 {
		t.Fatalf("default primary inbound count = %d, want 3", len(inbounds))
	}

	// 验证 Hysteria2 默认无混淆与 bbr_profile。
	foundHy2 := false
	for _, item := range inbounds {
		m := item.(map[string]any)
		if m["type"] == "hysteria2" {
			foundHy2 = true
			if _, hasObfs := m["obfs"]; hasObfs {
				t.Fatalf("hysteria2 default inbound must not emit obfs, got %v", m["obfs"])
			}
			if m["bbr_profile"] != "standard" {
				t.Fatalf("hysteria2 bbr_profile = %v, want standard", m["bbr_profile"])
			}
		}
	}
	if !foundHy2 {
		t.Fatalf("hysteria2 inbound missing")
	}

	route := doc["route"].(map[string]any)
	if route["default_http_client"] != DefaultHTTPClientTag {
		t.Fatalf("route.default_http_client = %v, want %q", route["default_http_client"], DefaultHTTPClientTag)
	}
	// sing-box 1.14.11 run 会因空 direct detour 致命崩溃，http-client-direct 严禁含 detour。
	httpClients := doc["http_clients"].([]any)
	var sawDirectHC bool
	for _, item := range httpClients {
		m := item.(map[string]any)
		if m["tag"] == DefaultHTTPClientTag {
			sawDirectHC = true
			if _, hasDetour := m["detour"]; hasDetour {
				t.Fatalf("server http_client %q must omit detour, got %+v", DefaultHTTPClientTag, m)
			}
		}
	}
	if !sawDirectHC {
		t.Fatalf("server http_clients missing %q: %+v", DefaultHTTPClientTag, httpClients)
	}
	rules := route["rules"].([]any)
	if first := rules[0].(map[string]any); first["action"] != "sniff" {
		t.Fatalf("first route rule must be action=sniff, got %+v", first)
	}
	if second := rules[1].(map[string]any); second["action"] != "resolve" || second["strategy"] != st.Routing.IPStrategy {
		t.Fatalf("second route rule must be action=resolve with strategy=%q, got %+v", st.Routing.IPStrategy, second)
	} else if _, hasRouteOnly := second["route_only"]; hasRouteOnly {
		t.Fatalf("second route rule must not contain route_only, got %+v", second)
	}

	exp := doc["experimental"].(map[string]any)
	cf := exp["cache_file"].(map[string]any)
	if cf["enabled"] != true || cf["store_dns"] != true || cf["path"] != DefaultCacheDBPath {
		t.Fatalf("cache_file = %+v, want enabled=true & store_dns=true & path=%q", cf, DefaultCacheDBPath)
	}

	customRaw, err := RenderServerConfig(st, ServerRenderOptions{CacheFilePath: "  /tmp/custom/cache.db  "})
	if err != nil {
		t.Fatalf("RenderServerConfig custom CacheFilePath: %v", err)
	}
	var customDoc map[string]any
	if err := json.Unmarshal(customRaw, &customDoc); err != nil {
		t.Fatalf("unmarshal custom config: %v", err)
	}
	customCF := customDoc["experimental"].(map[string]any)["cache_file"].(map[string]any)
	if customCF["path"] != "/tmp/custom/cache.db" {
		t.Fatalf("custom cache_file.path = %v, want /tmp/custom/cache.db", customCF["path"])
	}
}

func TestRenderServerConfigAllFeaturesAndCompliance(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.KTLSEnabled = true
	st.Core.API.DashboardEnabled = true

	st.Certificates.Providers = []state.CertProvider{
		{
			Tag:           "acme-main",
			Type:          "acme",
			Domains:       []string{"example.com"},
			KeyType:       "ecdsa-p256",
			Challenge:     "dns01",
			Email:         "ops@example.com",
			DataDirectory: "/var/lib/sing-box/acme",
			DNSProvider:   "cloudflare",
			DNSAPIToken:   "cf-dns-token",
		},
		{
			Tag:           "cf-origin",
			Type:          "cloudflare_origin_ca",
			Domains:       []string{"*.example.com"},
			KeyType:       "rsa-2048",
			OriginCAKey:   "v1.0-origin-key",
			DataDirectory: "/var/lib/sing-box/origin-ca",
		},
	}

	st.Protocols.Hysteria2.CertRef = "acme-main"
	st.Protocols.Hysteria2.Obfs.MinPacketSize = 512
	st.Protocols.Hysteria2.Obfs.MaxPacketSize = 1200
	st.Protocols.AnyTLS.CertRef = "acme-main"
	st.Protocols.TUICv5.Enabled = true
	st.Protocols.TUICv5.CertRef = "acme-main"
	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = "cf-origin"
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "acme-main"
	st.Protocols.ShadowTLSSS2022.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "acme-main"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CDNHost = "ech.example.com"

	st.Tunnel.Cloudflared = state.CloudflaredConfig{
		Enabled:     true,
		Token:       "cf-tunnel-token",
		Protocol:    "quic",
		PostQuantum: true,
	}

	st.Routing.WARP = state.WARPConfig{
		Enabled:    true,
		PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		LocalV4:    "172.16.0.2/32",
		LocalV6:    "2606:4700:110::2/128",
		Reserved:   [3]int{1, 2, 3},
		Endpoint:   "162.159.192.1:2408",
	}
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "ext-socks", Type: "socks", Server: "198.51.100.10", ServerPort: 1080},
	}
	st.Routing.CustomRules = []state.CustomRule{
		{ID: "c1", Name: "custom-server", Scope: "server", Outbound: "warp", RuleSets: []string{"ai"}, Enabled: true},
		{ID: "c2", Name: "client-only", Scope: "client", Outbound: "direct", RuleSets: []string{"games"}, Enabled: true},
	}
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "s1", Name: "block-ads", Outbound: "block", RuleSets: []string{"ads"}, Enabled: true},
		{ID: "s2", Name: "media-ext", Outbound: "ext-socks", Domains: []string{"example.org"}, Enabled: true},
		{ID: "s3", Name: "warp-rule", Outbound: "warp", Domains: []string{"warp.example"}, Enabled: true},
	}
	st.CustomOverride = map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"timestamp": nil,
		},
	}

	raw, err := RenderServerConfig(st, ServerRenderOptions{
		ECHKeyPath:    "/etc/sing-box-aio/certs/ech.pem",
		ExternalUIDir: "/opt/dashboard",
	})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	// 8 协议中 shadowtls_ss2022 生成 2 个 inbound，加 1 个 cloudflared = 10。
	inbounds := doc["inbounds"].([]any)
	if len(inbounds) != 10 {
		t.Fatalf("inbounds count = %d, want 10", len(inbounds))
	}

	// 验证 cloudflare_origin_ca 映射为 cloudflare-origin-ca 且使用 domain。
	cps := doc["certificate_providers"].([]any)
	if len(cps) != 2 {
		t.Fatalf("certificate_providers count = %d, want 2", len(cps))
	}
	acme := cps[0].(map[string]any)
	if acme["type"] != "acme" || acme["key_type"] != "p256" || acme["disable_http_challenge"] != true {
		t.Fatalf("unexpected acme provider: %+v", acme)
	}
	if acme["email"] != "ops@example.com" || acme["data_directory"] != "/var/lib/sing-box/acme" {
		t.Fatalf("acme email/data_directory missing: %+v", acme)
	}
	dns01, ok := acme["dns01_challenge"].(map[string]any)
	if !ok || dns01["provider"] != "cloudflare" || dns01["api_token"] != "cf-dns-token" {
		t.Fatalf("unexpected acme dns01_challenge: %+v", acme["dns01_challenge"])
	}
	cfOrigin := cps[1].(map[string]any)
	if cfOrigin["type"] != "cloudflare-origin-ca" || cfOrigin["request_type"] != "origin-rsa" {
		t.Fatalf("unexpected cloudflare origin provider: %+v", cfOrigin)
	}
	if cfOrigin["origin_ca_key"] != "v1.0-origin-key" || cfOrigin["data_directory"] != "/var/lib/sing-box/origin-ca" {
		t.Fatalf("unexpected cloudflare origin ca extra fields: %+v", cfOrigin)
	}

	// 验证 WARP endpoint 使用 tag="warp"，peer 含 allowed_ips 且不含 tag。
	endpoints := doc["endpoints"].([]any)
	if len(endpoints) != 1 {
		t.Fatalf("endpoints count = %d, want 1", len(endpoints))
	}
	ep := endpoints[0].(map[string]any)
	peer := ep["peers"].([]any)[0].(map[string]any)
	if ep["type"] != "wireguard" || ep["tag"] != "warp" {
		t.Fatalf("unexpected warp endpoint: %+v", ep)
	}
	if _, hasTag := peer["tag"]; hasTag {
		t.Fatalf("warp peer must not contain tag: %+v", peer)
	}
	if allowed := peer["allowed_ips"].([]any); len(allowed) != 2 || allowed[0] != "0.0.0.0/0" || allowed[1] != "::/0" {
		t.Fatalf("unexpected warp peer allowed_ips: %+v", allowed)
	}

	// 验证 ECH key_path 且 anytls / vless_httpupgrade_ech 绝不输出 kernel_tx/kernel_rx，tuic_v5 auth_timeout 为 10s。
	var sawCloudflared, sawECH, sawTUIC bool
	for _, item := range inbounds {
		m := item.(map[string]any)
		if m["type"] == "cloudflared" && m["post_quantum"] == true && m["token"] == "cf-tunnel-token" {
			sawCloudflared = true
		}
		if m["tag"] == "anytls-in" {
			tls := m["tls"].(map[string]any)
			if _, hasTX := tls["kernel_tx"]; hasTX {
				t.Fatalf("anytls-in must not emit kernel_tx, got %+v", tls)
			}
			if _, hasRX := tls["kernel_rx"]; hasRX {
				t.Fatalf("anytls-in must not emit kernel_rx, got %+v", tls)
			}
		}
		if m["tag"] == "tuic-v5-in" {
			sawTUIC = true
			if m["auth_timeout"] != "10s" {
				t.Fatalf("tuic-v5-in auth_timeout = %v, want 10s", m["auth_timeout"])
			}
		}
		if m["tag"] == "vless-httpupgrade-ech-in" {
			tls := m["tls"].(map[string]any)
			ech := tls["ech"].(map[string]any)
			if ech["enabled"] == true && ech["key_path"] == "/etc/sing-box-aio/certs/ech.pem" {
				sawECH = true
			}
			if _, hasTX := tls["kernel_tx"]; hasTX {
				t.Fatalf("vless-httpupgrade-ech-in must not emit kernel_tx, got %+v", tls)
			}
			if _, hasRX := tls["kernel_rx"]; hasRX {
				t.Fatalf("vless-httpupgrade-ech-in must not emit kernel_rx, got %+v", tls)
			}
		}
	}
	if !sawCloudflared || !sawECH || !sawTUIC {
		t.Fatalf("missing expected flags: cloudflared=%t ech=%t tuic=%t", sawCloudflared, sawECH, sawTUIC)
	}

	// 验证规则优先级与仅纳入 server/both 规则集（不含 client-only 的 games）。
	route := doc["route"].(map[string]any)
	ruleSets := route["rule_set"].([]any)
	if len(ruleSets) != 2 {
		t.Fatalf("rule_set count = %d, want 2 (ai, ads), got %+v", len(ruleSets), ruleSets)
	}
	rs0 := ruleSets[0].(map[string]any)
	if rs0["initial_path"] == nil || !strings.HasSuffix(rs0["initial_path"].(string), ".srs") {
		t.Fatalf("expected .srs initial_path on rule_set, got %+v", rs0)
	}
	if !strings.HasPrefix(rs0["url"].(string), "https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/") {
		t.Fatalf("expected rule_set url resolved via routing.ResolveRuleset, got %q", rs0["url"])
	}
	// 验证 server_rules 与 custom_rules 中引用 "warp" 的出站与 endpoint tag 精确一致。
	var sawWARPOutbound bool
	for _, r := range route["rules"].([]any) {
		rm := r.(map[string]any)
		if rm["outbound"] == "warp" {
			sawWARPOutbound = true
			if rm["outbound"] != ep["tag"] {
				t.Fatalf("rule outbound %v does not match endpoint tag %v", rm["outbound"], ep["tag"])
			}
		}
	}
	if !sawWARPOutbound {
		t.Fatalf("expected at least one route rule targeting warp")
	}

	// 验证 custom_override RFC 7396 合并：level 改为 warn，timestamp 被删除。
	logObj := doc["log"].(map[string]any)
	if logObj["level"] != "warn" {
		t.Fatalf("log.level = %v, want warn", logObj["level"])
	}
	if _, exists := logObj["timestamp"]; exists {
		t.Fatalf("log.timestamp should be deleted by null override")
	}

	exp := doc["experimental"].(map[string]any)
	clashAPI := exp["clash_api"].(map[string]any)
	if clashAPI["external_ui"] != "/opt/dashboard" {
		t.Fatalf("clash_api.external_ui = %v, want /opt/dashboard", clashAPI["external_ui"])
	}
}

func TestRenderServerConfigRejectsMissingWARPCreds(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.WARP.Enabled = true
	if _, err := RenderServerConfig(st, ServerRenderOptions{}); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation when WARP creds missing, got %v", err)
	}
}

func TestRenderServerConfigECHKeyBoundary(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "self_signed"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true

	// 未提供任何 ECH key 或 key_path 时必须返回校验错误。
	if _, err := RenderServerConfig(st, ServerRenderOptions{}); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation when ECH enabled without keys, got %v", err)
	}

	// 通过 state.ECHKey 传入 PEM 块时应保持块完整并写入 tls.ech.key。
	pemKey := "-----BEGIN ECH KEYS-----\nAAECAw==\n-----END ECH KEYS-----"
	st.Protocols.VLESSHTTPUpgradeECH.ECHKey = pemKey
	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig with state ECHKey failed: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)
	var foundKey bool
	for _, item := range doc["inbounds"].([]any) {
		m := item.(map[string]any)
		if m["tag"] == "vless-httpupgrade-ech-in" {
			ech := m["tls"].(map[string]any)["ech"].(map[string]any)
			keys := ech["key"].([]any)
			if len(keys) != 1 || keys[0] != pemKey {
				t.Fatalf("unexpected tls.ech.key: %+v", keys)
			}
			foundKey = true
		}
	}
	if !foundKey {
		t.Fatalf("vless-httpupgrade-ech-in not found")
	}
}

func TestRenderServerConfigRejectsWireguardAndCloudflaredPQConflict(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "wg-ext", Type: "wireguard"},
	}
	if _, err := RenderServerConfig(st, ServerRenderOptions{}); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for wireguard external outbound, got %v", err)
	}

	st2, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st2.Tunnel.Cloudflared = state.CloudflaredConfig{
		Enabled:     true,
		Token:       "cf-token",
		Protocol:    "http2",
		PostQuantum: true,
	}
	if _, err := RenderServerConfig(st2, ServerRenderOptions{}); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for cloudflared post_quantum + http2, got %v", err)
	}
}

func TestRenderServerConfigNAT64DNS(t *testing.T) {
	tests := []struct {
		name         string
		ipv4         string
		ipv6         string
		nat64Enabled bool
		nat64DNS     string
		wantNAT64    bool
		wantServer   string
	}{
		{
			name:       "ipv6-only auto enables default dns64",
			ipv4:       "",
			ipv6:       "2001:db8::1",
			wantNAT64:  true,
			wantServer: "2a00:1098:2b::1",
		},
		{
			name:         "explicit nat64_enabled with custom dns64",
			ipv4:         "203.0.113.10",
			ipv6:         "2001:db8::1",
			nat64Enabled: true,
			nat64DNS:     "2a01:4f8:c2c:123f::1",
			wantNAT64:    true,
			wantServer:   "2a01:4f8:c2c:123f::1",
		},
		{
			name:       "dual stack without nat64 keeps dns-local",
			ipv4:       "203.0.113.10",
			ipv6:       "2001:db8::1",
			wantNAT64:  false,
			wantServer: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := state.DefaultState()
			if err != nil {
				t.Fatalf("DefaultState: %v", err)
			}
			st.Server.IPv4 = tc.ipv4
			st.Server.IPv6 = tc.ipv6
			st.Server.NAT64Enabled = tc.nat64Enabled
			st.Server.NAT64DNS = tc.nat64DNS

			raw, err := RenderServerConfig(st, ServerRenderOptions{})
			if err != nil {
				t.Fatalf("RenderServerConfig: %v", err)
			}
			doc := assertZeroDeprecationCompliance(t, raw)

			dnsObj := doc["dns"].(map[string]any)
			servers := dnsObj["servers"].([]any)
			route := doc["route"].(map[string]any)
			resolver := route["default_domain_resolver"].(map[string]any)

			var nat64Obj map[string]any
			for _, s := range servers {
				m := s.(map[string]any)
				if m["tag"] == "dns-nat64" {
					nat64Obj = m
				}
			}
			if tc.wantNAT64 {
				if nat64Obj == nil {
					t.Fatalf("expected dns-nat64 server in dns.servers, got %+v", servers)
				}
				if nat64Obj["type"] != "udp" || nat64Obj["server"] != tc.wantServer {
					t.Fatalf("unexpected dns-nat64 object: %+v", nat64Obj)
				}
				if dnsObj["final"] != "dns-nat64" || resolver["server"] != "dns-nat64" {
					t.Fatalf("expected dns.final and default_domain_resolver to be dns-nat64, got final=%v resolver=%+v", dnsObj["final"], resolver)
				}
			} else {
				if nat64Obj != nil {
					t.Fatalf("unexpected dns-nat64 server: %+v", nat64Obj)
				}
				if dnsObj["final"] != "dns-local" || resolver["server"] != "dns-local" {
					t.Fatalf("expected dns.final and default_domain_resolver to be dns-local, got final=%v resolver=%+v", dnsObj["final"], resolver)
				}
			}
		})
	}
}

func TestRenderServerConfigExternalWireGuardEndpoint(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.WARP = state.WARPConfig{
		Enabled:    true,
		PrivateKey: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
		LocalV4:    "172.16.0.2/32",
		Endpoint:   "162.159.192.1:2408",
	}
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{
			Tag:        "ext-socks",
			Type:       "socks",
			Server:     "198.51.100.10",
			ServerPort: 1080,
		},
		{
			Tag:        "wg-home",
			Type:       "wireguard",
			Server:     "203.0.113.55",
			ServerPort: 51820,
			Options: map[string]any{
				"private_key":     "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=",
				"peer_public_key": "DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD=",
				"pre_shared_key":  "EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE=",
				"local_address":   []any{"10.77.0.2/32", "fd77::2/128"},
				"mtu":             float64(1380),
				"reserved":        []any{float64(9), float64(8), float64(7)},
				"allowed_ips":     []any{"0.0.0.0/0"},
			},
		},
	}
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "sr-wg-home", Outbound: "wg-home", Domains: []string{"home.internal"}, Enabled: true},
	}

	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	// WireGuard 必须出现在顶层 endpoints，绝不出现在 outbounds。
	outbounds := doc["outbounds"].([]any)
	for _, item := range outbounds {
		m := item.(map[string]any)
		if m["type"] == "wireguard" || m["tag"] == "wg-home" {
			t.Fatalf("external wireguard must not be written to outbounds: %+v", m)
		}
	}

	endpoints := doc["endpoints"].([]any)
	if len(endpoints) != 2 {
		t.Fatalf("endpoints count = %d, want 2 (warp + wg-home), got %+v", len(endpoints), endpoints)
	}
	var wgEP map[string]any
	for _, item := range endpoints {
		m := item.(map[string]any)
		if m["tag"] == "wg-home" {
			wgEP = m
		}
	}
	if wgEP == nil {
		t.Fatalf("wg-home endpoint missing from endpoints: %+v", endpoints)
	}
	if wgEP["type"] != "wireguard" || wgEP["mtu"] != float64(1380) || wgEP["private_key"] != "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=" {
		t.Fatalf("unexpected wg-home endpoint: %+v", wgEP)
	}
	addrs := wgEP["address"].([]any)
	if len(addrs) != 2 || addrs[0] != "10.77.0.2/32" || addrs[1] != "fd77::2/128" {
		t.Fatalf("unexpected wg-home address: %+v", addrs)
	}
	peer := wgEP["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "203.0.113.55" || peer["port"] != float64(51820) ||
		peer["public_key"] != "DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD=" ||
		peer["pre_shared_key"] != "EEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEEE=" {
		t.Fatalf("unexpected wg-home peer: %+v", peer)
	}
	if _, hasTag := peer["tag"]; hasTag {
		t.Fatalf("wg-home peer must not contain tag: %+v", peer)
	}
	if allowed := peer["allowed_ips"].([]any); len(allowed) != 1 || allowed[0] != "0.0.0.0/0" {
		t.Fatalf("unexpected wg-home peer allowed_ips: %+v", allowed)
	}

	// 验证 server_rules 可直接引用顶层 endpoint tag。
	var sawRule bool
	for _, r := range doc["route"].(map[string]any)["rules"].([]any) {
		rm := r.(map[string]any)
		if rm["outbound"] == "wg-home" {
			sawRule = true
		}
	}
	if !sawRule {
		t.Fatalf("expected server_rules entry routing to wg-home")
	}
}

func TestRenderServerConfigMetaCubeXJSDelivrReuse(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.Ruleset.Provider = "metacubex"
	st.Routing.Ruleset.Mirror = "jsdelivr"
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "sr1", Outbound: "direct", RuleSets: []string{"ai"}, Enabled: true},
	}
	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)
	rs := doc["route"].(map[string]any)["rule_set"].([]any)[0].(map[string]any)
	want := "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geosite/category-ai-!cn.srs"
	if rs["url"] != want {
		t.Fatalf("rule_set url = %v, want %q", rs["url"], want)
	}
}

func TestApplyMergePatchRFC7396(t *testing.T) {
	target := map[string]any{
		"a": "b",
		"c": map[string]any{
			"d": "e",
			"f": "g",
		},
		"arr": []any{1, 2, 3},
	}
	patch := map[string]any{
		"a": "z",
		"c": map[string]any{
			"f": nil,
			"h": "i",
		},
		"arr": []any{9},
		"new": map[string]any{
			"keep": "yes",
			"drop": nil,
		},
	}

	merged := ApplyMergePatch(target, patch)
	if merged["a"] != "z" {
		t.Fatalf("merged.a = %v, want z", merged["a"])
	}
	c := merged["c"].(map[string]any)
	if c["d"] != "e" || c["h"] != "i" {
		t.Fatalf("merged.c = %+v", c)
	}
	if _, exists := c["f"]; exists {
		t.Fatalf("merged.c.f should be deleted")
	}
	if arr := merged["arr"].([]any); len(arr) != 1 || arr[0] != 9 {
		t.Fatalf("merged.arr = %+v, want [9]", arr)
	}
	if newObj := merged["new"].(map[string]any); newObj["keep"] != "yes" || len(newObj) != 1 {
		t.Fatalf("merged.new = %+v, want {keep:yes}", newObj)
	}
	// 确认未修改原始 target。
	if target["a"] != "b" {
		t.Fatalf("target mutated: %+v", target)
	}
	if _, exists := target["c"].(map[string]any)["f"]; !exists {
		t.Fatalf("target nested map mutated: %+v", target)
	}
}

func TestRenderServerConfigGeneralizedExternalOutboundsAndDetour(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.WARP = state.WARPConfig{
		Enabled:    true,
		PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		LocalV4:    "172.16.0.2/32",
		Endpoint:   "162.159.192.1:2408",
	}
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{
			Tag:        "hop-ss",
			Type:       "shadowsocks",
			Server:     "198.51.100.1",
			ServerPort: 8388,
			Password:   "ss-secret",
			Detour:     "warp",
			Options: map[string]any{
				"method": "aes-256-gcm",
			},
		},
		{
			Tag:        "hop-vless",
			Type:       "vless",
			Server:     "198.51.100.2",
			ServerPort: 443,
			Detour:     "hop-ss",
			Options: map[string]any{
				"uuid": "11111111-1111-1111-1111-111111111111",
				"flow": "xtls-rprx-vision",
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "example.com",
					"utls": map[string]any{
						"enabled":     true,
						"fingerprint": "chrome",
					},
					"reality": map[string]any{
						"enabled":    true,
						"public_key": "pub-key",
						"short_id":   "deadbeef",
					},
				},
			},
		},
		{
			Tag:        "hop-hy2",
			Type:       "hysteria2",
			Server:     "198.51.100.3",
			ServerPort: 443,
			Password:   "hy2-pw",
			Detour:     "hop-vless",
			Options: map[string]any{
				"up_mbps":   50,
				"down_mbps": 200,
				"obfs": map[string]any{
					"type":     "salamander",
					"password": "obfs-pw",
				},
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "hy2.example.com",
				},
			},
		},
		{
			Tag:        "hop-anytls",
			Type:       "anytls",
			Server:     "198.51.100.4",
			ServerPort: 443,
			Password:   "any-pw",
			Options: map[string]any{
				"tls": map[string]any{
					"enabled":     true,
					"server_name": "any.example.com",
				},
			},
		},
		{
			Tag:        "wg-detour",
			Type:       "wireguard",
			Server:     "198.51.100.5",
			ServerPort: 51820,
			Detour:     "hop-anytls",
			Options: map[string]any{
				"private_key":     "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
				"peer_public_key": "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=",
				"local_address":   []string{"10.99.0.2/32"},
			},
		},
	}

	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	byTag := map[string]map[string]any{}
	for _, item := range doc["outbounds"].([]any) {
		m := item.(map[string]any)
		byTag[m["tag"].(string)] = m
	}
	for _, want := range []string{"hop-ss", "hop-vless", "hop-hy2", "hop-anytls"} {
		if _, ok := byTag[want]; !ok {
			t.Fatalf("missing outbound %q in %+v", want, byTag)
		}
	}
	if byTag["hop-ss"]["detour"] != "warp" || byTag["hop-ss"]["method"] != "aes-256-gcm" {
		t.Fatalf("unexpected hop-ss: %+v", byTag["hop-ss"])
	}
	if byTag["hop-vless"]["detour"] != "hop-ss" || byTag["hop-vless"]["uuid"] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("unexpected hop-vless: %+v", byTag["hop-vless"])
	}
	vlessTLS := byTag["hop-vless"]["tls"].(map[string]any)
	if vlessTLS["reality"].(map[string]any)["public_key"] != "pub-key" {
		t.Fatalf("unexpected hop-vless reality tls: %+v", vlessTLS)
	}
	if byTag["hop-hy2"]["up_mbps"] != float64(50) || byTag["hop-hy2"]["down_mbps"] != float64(200) || byTag["hop-hy2"]["detour"] != "hop-vless" {
		t.Fatalf("unexpected hop-hy2: %+v", byTag["hop-hy2"])
	}
	if byTag["hop-anytls"]["password"] != "any-pw" {
		t.Fatalf("unexpected hop-anytls: %+v", byTag["hop-anytls"])
	}

	var wgEP map[string]any
	for _, item := range doc["endpoints"].([]any) {
		m := item.(map[string]any)
		if m["tag"] == "wg-detour" {
			wgEP = m
		}
	}
	if wgEP == nil || wgEP["detour"] != "hop-anytls" {
		t.Fatalf("expected wg-detour endpoint with detour=hop-anytls, got %+v", wgEP)
	}
	peer := wgEP["peers"].([]any)[0].(map[string]any)
	if allowed := peer["allowed_ips"].([]any); len(allowed) != 2 || allowed[0] != "0.0.0.0/0" || allowed[1] != "::/0" {
		t.Fatalf("expected default allowed_ips on wg-detour peer, got %+v", allowed)
	}
}

func TestRenderServerConfigHysteria2Brutal(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Protocols.Hysteria2.UpMbps = 80
	st.Protocols.Hysteria2.DownMbps = 300

	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	for _, item := range doc["inbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] != "hysteria2" {
			continue
		}
		if m["up_mbps"] != float64(300) || m["down_mbps"] != float64(80) {
			t.Fatalf("expected swapped server up_mbps=300 down_mbps=80, got %+v", m)
		}
		if _, hasIgnore := m["ignore_client_bandwidth"]; hasIgnore {
			t.Fatalf("hysteria2 server must never set ignore_client_bandwidth: %+v", m)
		}
		if _, hasBBR := m["bbr_profile"]; hasBBR {
			t.Fatalf("hysteria2 server with Brutal should omit bbr_profile: %+v", m)
		}
		return
	}
	t.Fatalf("hysteria2 inbound not found")
}

func TestRenderServerConfigRemediationInvariants(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Certificates.Managed = []state.ManagedCert{
		{Tag: "m1", SourceType: "local", CertPath: "/tmp/m1.pem", KeyPath: "/tmp/m1.key", Domain: "m1.example.com"},
	}
	resolved, err := (stateCertResolver{st: st}).Resolve("m1")
	if err != nil || resolved.SNI != "m1.example.com" {
		t.Fatalf("stateCertResolver.Resolve managed = %+v, err=%v; want SNI m1.example.com", resolved, err)
	}

	// buildMatchRule emits separate OR rules and drops empty entries.
	matched := buildMatchRule([]string{" ", "ai"}, []string{"", "example.com"}, []string{"1.2.3.4/32", " "}, "direct")
	if len(matched) != 3 {
		t.Fatalf("buildMatchRule OR rules len = %d, want 3: %+v", len(matched), matched)
	}

	// CustomRules & ServerRules precede ip_is_private; unused dns-remote is absent.
	st.Server.NAT64Enabled = true
	st.Routing.IPStrategy = "prefer_ipv4"
	st.Routing.CustomRules = []state.CustomRule{
		{ID: "c1", Scope: "server", Outbound: "block", Domains: []string{"ssrf.local"}, IPCIDRs: []string{"169.254.169.254/32"}, Enabled: true},
	}
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "s1", Outbound: "direct", Domains: []string{"ok.example.com"}, Enabled: true},
	}
	raw, err := RenderServerConfig(st, ServerRenderOptions{})
	if err != nil {
		t.Fatalf("RenderServerConfig: %v", err)
	}
	doc := assertZeroDeprecationCompliance(t, raw)

	for _, s := range doc["dns"].(map[string]any)["servers"].([]any) {
		if s.(map[string]any)["tag"] == "dns-remote" {
			t.Fatalf("unused dns-remote must not be emitted on server")
		}
	}
	route := doc["route"].(map[string]any)
	ddr := route["default_domain_resolver"].(map[string]any)
	if ddr["strategy"] != "ipv6_only" {
		t.Fatalf("NAT64 default_domain_resolver.strategy = %v, want ipv6_only", ddr["strategy"])
	}
	rules := route["rules"].([]any)
	if rules[1].(map[string]any)["action"] != "resolve" || rules[1].(map[string]any)["strategy"] != "ipv6_only" {
		t.Fatalf("NAT64 resolve rule = %+v, want strategy=ipv6_only", rules[1])
	}
	idxCustom, idxServer, idxPrivate := -1, -1, -1
	for i, item := range rules {
		m := item.(map[string]any)
		if ds, ok := m["domain_suffix"].([]any); ok && len(ds) > 0 && ds[0] == "ssrf.local" {
			idxCustom = i
		}
		if ds, ok := m["domain_suffix"].([]any); ok && len(ds) > 0 && ds[0] == "ok.example.com" {
			idxServer = i
		}
		if m["ip_is_private"] == true {
			idxPrivate = i
		}
	}
	if !(idxCustom != -1 && idxCustom < idxServer && idxServer < idxPrivate) {
		t.Fatalf("expected custom (%d) < server (%d) < ip_is_private (%d)", idxCustom, idxServer, idxPrivate)
	}

	// buildOutbounds rejects reserved tag, protects fixed keys, and enforces tls.enabled=true.
	stReserved, _ := state.DefaultState()
	stReserved.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "dns-out", Type: "socks", Server: "198.51.100.1", ServerPort: 1080},
	}
	if _, err := buildOutbounds(stReserved); err == nil {
		t.Fatal("expected buildOutbounds to reject reserved tag dns-out")
	}

	stFixed, _ := state.DefaultState()
	rawTLS := map[string]any{"server_name": "ext.example.com"}
	stFixed.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{
			Tag:        "safe-socks",
			Type:       "socks",
			Server:     "198.51.100.1",
			ServerPort: 1080,
			Options:    map[string]any{"tag": "hijacked", "type": "direct", "server": "evil", "server_port": 9, "detour": "warp"},
		},
		{
			Tag:        "ext-hy2",
			Type:       "hysteria2",
			Server:     "198.51.100.2",
			ServerPort: 443,
			Password:   "pw",
			Options:    map[string]any{"tls": rawTLS},
		},
	}
	obs, err := buildOutbounds(stFixed)
	if err != nil {
		t.Fatalf("buildOutbounds: %v", err)
	}
	socks := obs[1]
	if socks["tag"] != "safe-socks" || socks["type"] != "socks" || socks["server"] != "198.51.100.1" || socks["server_port"] != 1080 {
		t.Fatalf("fixed keys were overwritten: %+v", socks)
	}
	hy2TLS := obs[2]["tls"].(map[string]any)
	if hy2TLS["enabled"] != true {
		t.Fatalf("expected defaultEnabled tls.enabled=true, got %+v", hy2TLS)
	}
	if _, mutated := rawTLS["enabled"]; mutated {
		t.Fatalf("buildExternalOutboundTLS must not mutate caller options map")
	}
}
