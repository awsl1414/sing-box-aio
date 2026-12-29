package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var (
	testSelfPin    = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 32))
	testManagedPin = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x02}, 32))
)

func makeFullClientTestState(t *testing.T) *state.State {
	t.Helper()
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "203.0.113.10"
	st.Server.IPv6 = "2001:db8::10"
	st.Server.OutputIPMode = "v4"
	st.Server.HostnameTag = "sg01"

	st.Certificates.SelfSigned.SHA256 = strings.Repeat("ab", 32)
	st.Certificates.SelfSigned.PubKeySHA256 = testSelfPin
	st.Certificates.SelfSigned.SNI = "www.bing.com"
	st.Certificates.Providers = []state.CertProvider{
		{Tag: "acme-main", Type: "acme", Domains: []string{"proxy.example.com"}, KeyType: "ecdsa-p256", Challenge: "http01"},
	}
	st.Certificates.Managed = []state.ManagedCert{
		{Tag: "managed-pin", SourceType: "local", Mode: "copy", SHA256: strings.Repeat("cd", 32), PubKeySHA256: testManagedPin},
	}

	st.Protocols.Hysteria2.Obfs.Type = "gecko"
	st.Protocols.Hysteria2.Obfs.MinPacketSize = 512
	st.Protocols.Hysteria2.Obfs.MaxPacketSize = 1200
	st.Protocols.Hysteria2.HopPorts = []string{"20000:30000"}
	st.Protocols.Hysteria2.HopIntervalMax = "60s"
	st.Protocols.Hysteria2.BBRProfile = "aggressive"

	st.Protocols.AnyTLS.CertRef = "managed-pin"

	st.Protocols.TUICv5.Enabled = true
	st.Protocols.TUICv5.ExtraPorts = []int{38444}

	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = "acme-main"
	st.Protocols.VMessWS.CDNHost = "vmess.example.com"
	st.Protocols.VMessWS.CDNAddresses = []string{"cdn.example.com"}

	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "acme-main"
	st.Protocols.Naive.QUIC = true

	st.Protocols.ShadowTLSSS2022.Enabled = true

	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "acme-main"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.ECHConfig = "ech-config-base64-sample"
	st.Protocols.VLESSHTTPUpgradeECH.CDNHost = "ech.example.com"
	st.Protocols.VLESSHTTPUpgradeECH.CDNAddresses = []string{"cloudflare-ech.com"}

	st.Tunnel.Cloudflared = state.CloudflaredConfig{
		Enabled:      true,
		Token:        "cf-token",
		Domain:       "tunnel.example.com",
		Protocol:     "auto",
		PostQuantum:  true,
		CDNAddresses: []string{"cloudflare-ech.com"},
	}
	return st
}

func assertClientSingBoxZeroDeprecation(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal client sing-box config: %v\n%s", err, string(raw))
	}

	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch tv := v.(type) {
		case map[string]any:
			for k, val := range tv {
				if forbiddenKeys[k] {
					t.Errorf("forbidden deprecated/removed key %q found at %s.%s", k, path, k)
				}
				walk(path+"."+k, val)
			}
		case []any:
			for _, item := range tv {
				walk(path+"[]", item)
			}
		}
	}
	walk("$", doc)

	if doc["$schema"] != SingBoxSchemaURL {
		t.Errorf("$schema = %v, want %q", doc["$schema"], SingBoxSchemaURL)
	}

	// 严禁出现 type: "dns" 的旧版特殊 outbound。
	if obs, ok := doc["outbounds"].([]any); ok {
		for _, item := range obs {
			if m, ok := item.(map[string]any); ok && m["type"] == "dns" {
				t.Errorf("forbidden legacy outbound type \"dns\" found: %+v", m)
			}
		}
	}

	// 校验 DNS 现代结构：server 为对象格式、含 optimistic、evaluate + match_response，无 strategy。
	dnsObj, ok := doc["dns"].(map[string]any)
	if !ok {
		t.Fatalf("dns block missing")
	}
	if dnsObj["optimistic"] != true {
		t.Errorf("dns.optimistic = %v, want true", dnsObj["optimistic"])
	}
	servers, _ := dnsObj["servers"].([]any)
	if len(servers) == 0 {
		t.Fatalf("dns.servers must not be empty")
	}
	for _, s := range servers {
		if _, isStr := s.(string); isStr {
			t.Errorf("forbidden legacy string DNS server format: %v", s)
		}
	}
	dnsRules, _ := dnsObj["rules"].([]any)
	var hasEvaluate, hasMatchResponse bool
	for _, item := range dnsRules {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if _, hasStrat := m["strategy"]; hasStrat {
			t.Errorf("forbidden dns rule strategy found: %+v", m)
		}
		if m["action"] == "evaluate" {
			hasEvaluate = true
		}
		if _, ok := m["match_response"]; ok {
			hasMatchResponse = true
		}
	}
	if !hasEvaluate || !hasMatchResponse {
		t.Errorf("dns rules must include evaluate (%v) and match_response (%v)", hasEvaluate, hasMatchResponse)
	}

	// 校验 TUN 入站严格省略 stack。
	inbounds, _ := doc["inbounds"].([]any)
	var hasTUN, hasMixed bool
	for _, item := range inbounds {
		m := item.(map[string]any)
		switch m["type"] {
		case "tun":
			hasTUN = true
			if _, hasStack := m["stack"]; hasStack {
				t.Errorf("tun inbound must omit stack field")
			}
		case "mixed":
			hasMixed = true
		}
	}
	if !hasTUN || !hasMixed {
		t.Errorf("expected both tun (%v) and mixed (%v) inbounds", hasTUN, hasMixed)
	}

	// 校验 experimental.cache_file。
	exp, _ := doc["experimental"].(map[string]any)
	cf, _ := exp["cache_file"].(map[string]any)
	if cf["enabled"] != true || cf["store_dns"] != true || cf["store_fakeip"] != true {
		t.Errorf("cache_file = %+v, want enabled/store_dns/store_fakeip all true", cf)
	}

	// 校验顶层 http_clients（http-client-direct 严禁含 detour）与 route.default_http_client / default_domain_resolver。
	hcs, _ := doc["http_clients"].([]any)
	if len(hcs) == 0 {
		t.Errorf("top-level http_clients must not be empty")
	}
	var sawDirectHC bool
	for _, item := range hcs {
		m := item.(map[string]any)
		if m["tag"] == DefaultHTTPClientTag {
			sawDirectHC = true
			if _, hasDetour := m["detour"]; hasDetour {
				t.Errorf("client http_client %q must omit detour, got %+v", DefaultHTTPClientTag, m)
			}
		}
	}
	if !sawDirectHC {
		t.Errorf("client http_clients missing %q: %+v", DefaultHTTPClientTag, hcs)
	}
	route, _ := doc["route"].(map[string]any)
	if route["default_http_client"] != DefaultHTTPClientTag && route["default_http_client"] != DefaultProxyHTTPClientTag {
		t.Errorf("route.default_http_client = %v, want %q or %q", route["default_http_client"], DefaultHTTPClientTag, DefaultProxyHTTPClientTag)
	}
	if _, ok := route["default_domain_resolver"].(map[string]any); !ok {
		t.Errorf("route.default_domain_resolver missing")
	}
	rules, _ := route["rules"].([]any)
	if len(rules) == 0 || rules[0].(map[string]any)["action"] != "sniff" {
		t.Errorf("first route rule must be action=sniff")
	}

	assertClientSingBoxNoDanglingRefs(t, doc)
	return doc
}

func assertClientSingBoxNoDanglingRefs(t *testing.T, doc map[string]any) {
	t.Helper()
	tags := map[string]map[string]any{}
	obs, _ := doc["outbounds"].([]any)
	for _, item := range obs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag, _ := m["tag"].(string)
		if tag == "" {
			t.Errorf("outbound missing tag: %+v", m)
			continue
		}
		if _, dup := tags[tag]; dup {
			t.Errorf("duplicate outbound tag %q", tag)
		}
		tags[tag] = m
	}

	for tag, m := range tags {
		if members, ok := m["outbounds"].([]any); ok {
			for _, member := range members {
				name, _ := member.(string)
				if _, exists := tags[name]; !exists {
					t.Errorf("outbound %q references missing member tag %q", tag, name)
				}
			}
		}
		if def, ok := m["default"].(string); ok && def != "" {
			if _, exists := tags[def]; !exists {
				t.Errorf("outbound %q default references missing tag %q", tag, def)
			}
		}
		if detour, ok := m["detour"].(string); ok && detour != "" {
			if _, exists := tags[detour]; !exists {
				t.Errorf("outbound %q detour references missing tag %q", tag, detour)
			}
		}
	}

	if hcs, ok := doc["http_clients"].([]any); ok {
		for _, item := range hcs {
			m := item.(map[string]any)
			if detour, ok := m["detour"].(string); ok && detour != "" {
				if _, exists := tags[detour]; !exists {
					t.Errorf("http_client %v detour references missing outbound tag %q", m["tag"], detour)
				}
			}
		}
	}

	if dnsObj, ok := doc["dns"].(map[string]any); ok {
		if servers, ok := dnsObj["servers"].([]any); ok {
			for _, item := range servers {
				m := item.(map[string]any)
				if detour, ok := m["detour"].(string); ok && detour != "" {
					if _, exists := tags[detour]; !exists {
						t.Errorf("dns server %v detour references missing outbound tag %q", m["tag"], detour)
					}
				}
			}
		}
	}

	if route, ok := doc["route"].(map[string]any); ok {
		if finalTag, ok := route["final"].(string); ok && finalTag != "" {
			if _, exists := tags[finalTag]; !exists {
				t.Errorf("route.final references missing outbound tag %q", finalTag)
			}
		}
		if rules, ok := route["rules"].([]any); ok {
			for i, item := range rules {
				m := item.(map[string]any)
				if ob, ok := m["outbound"].(string); ok && ob != "" {
					if _, exists := tags[ob]; !exists {
						t.Errorf("route.rules[%d] references missing outbound tag %q: %+v", i, ob, m)
					}
				}
			}
		}
	}
}

func assertMihomoNoDanglingRefs(t *testing.T, mh map[string]any) {
	t.Helper()
	validTargets := map[string]bool{
		"DIRECT": true,
		"REJECT": true,
	}
	groupNames := map[string]bool{}
	for _, rawP := range mh["proxies"].([]any) {
		pm := rawP.(map[string]any)
		validTargets[pm["name"].(string)] = true
	}
	for _, rawG := range mh["proxy-groups"].([]any) {
		gm := rawG.(map[string]any)
		name := gm["name"].(string)
		if groupNames[name] {
			t.Errorf("duplicate mihomo proxy group %q", name)
		}
		groupNames[name] = true
		validTargets[name] = true
	}
	for _, rawG := range mh["proxy-groups"].([]any) {
		gm := rawG.(map[string]any)
		gname := gm["name"].(string)
		for _, rawMember := range gm["proxies"].([]any) {
			member := rawMember.(string)
			if !validTargets[member] {
				t.Errorf("mihomo proxy group %q references missing member %q", gname, member)
			}
		}
	}
	splitTopLevelComma := func(s string) []string {
		var parts []string
		depth := 0
		start := 0
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				if depth > 0 {
					depth--
				}
			case ',':
				if depth == 0 {
					parts = append(parts, s[start:i])
					start = i + 1
				}
			}
		}
		parts = append(parts, s[start:])
		return parts
	}
	providers, _ := mh["rule-providers"].(map[string]any)
	for _, rawR := range mh["rules"].([]any) {
		rule := rawR.(string)
		parts := splitTopLevelComma(rule)
		if len(parts) < 2 {
			t.Errorf("invalid mihomo rule %q", rule)
			continue
		}
		target := ""
		switch parts[0] {
		case "MATCH":
			target = parts[1]
		default:
			if len(parts) >= 3 {
				target = parts[2]
			}
		}
		if parts[0] == "AND" || parts[0] == "OR" || parts[0] == "NOT" {
			const rsPrefix = "(RULE-SET,"
			rest := parts[1]
			for {
				idx := strings.Index(rest, rsPrefix)
				if idx < 0 {
					break
				}
				rest = rest[idx+len(rsPrefix):]
				end := strings.IndexAny(rest, ",)")
				if end > 0 {
					tag := rest[:end]
					if _, ok := providers[tag]; !ok {
						t.Errorf("mihomo logic rule %q references missing rule-provider %q", rule, tag)
					}
				}
			}
		}
		if !validTargets[target] {
			t.Errorf("mihomo rule %q references missing target %q", rule, target)
		}
		if !groupNames[target] && target != "DIRECT" && target != "REJECT" {
			t.Errorf("mihomo rule %q target %q is not a proxy group or built-in target", rule, target)
		}
	}
}

func TestRenderClientSingBoxPrimaryDefaults(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "198.51.100.7"
	st.Certificates.SelfSigned.SHA256 = strings.Repeat("01", 32)
	st.Certificates.SelfSigned.PubKeySHA256 = testSelfPin

	raw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	doc := assertClientSingBoxZeroDeprecation(t, raw)

	obs := doc["outbounds"].([]any)
	foundTypes := map[string]bool{}
	for _, item := range obs {
		m := item.(map[string]any)
		foundTypes[m["type"].(string)] = true
		if m["type"] == "hysteria2" {
			if _, hasPort := m["server_port"]; hasPort {
				t.Errorf("hysteria2 with server_ports must omit conflicting server_port")
			}
			ports := m["server_ports"].([]any)
			wantHop := st.Protocols.Hysteria2.HopPorts[0]
			if len(ports) != 1 || ports[0] != wantHop {
				t.Errorf("hysteria2 server_ports = %v, want [%s]", ports, wantHop)
			}
			tlsObj := m["tls"].(map[string]any)
			if _, hasLegacy := tlsObj["certificate_sha256"]; hasLegacy {
				t.Errorf("hysteria2 tls must not contain deprecated certificate_sha256")
			}
			pins := tlsObj["certificate_public_key_sha256"].([]any)
			if len(pins) != 1 || pins[0] != testSelfPin {
				t.Errorf("hysteria2 certificate_public_key_sha256 = %v, want [%s]", pins, testSelfPin)
			}
			if pinStr, ok := pins[0].(string); !ok || len(pinStr) != 44 {
				t.Errorf("certificate_public_key_sha256 must be 44-char base64, got %v", pins[0])
			} else if decoded, err := base64.StdEncoding.DecodeString(pinStr); err != nil || len(decoded) != 32 {
				t.Errorf("certificate_public_key_sha256 invalid base64: %v len=%d", err, len(decoded))
			}
			if tlsObj["insecure"] == true {
				t.Errorf("hysteria2 must not default insecure=true")
			}
		}
	}
	for _, want := range []string{"selector", "urltest", "vless", "hysteria2", "anytls", "direct"} {
		if !foundTypes[want] {
			t.Errorf("missing expected outbound type %q", want)
		}
	}
}

func TestRenderClientSingBoxPortRangeColonAndPureStatePin(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "self.pem")
	keyPath := filepath.Join(dir, "self.key")
	gen, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
		SNI:      "www.bing.com",
		CertPath: certPath,
		KeyPath:  keyPath,
	})
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "198.51.100.7"
	st.Certificates.SelfSigned.CertPath = certPath
	st.Certificates.SelfSigned.PubKeySHA256 = gen.PubKeySHA256
	st.Protocols.Hysteria2.HopPorts = []string{"20000-30000"}

	raw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	doc := assertClientSingBoxZeroDeprecation(t, raw)

	for _, item := range doc["outbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] != "hysteria2" {
			continue
		}
		ports := m["server_ports"].([]any)
		if len(ports) != 1 || ports[0] != "20000:30000" {
			t.Fatalf("hyphen input must normalize to colon server_ports, got %v", ports)
		}
		pins := m["tls"].(map[string]any)["certificate_public_key_sha256"].([]any)
		if len(pins) != 1 || pins[0] != gen.PubKeySHA256 {
			t.Fatalf("state pin = %v, want [%s]", pins, gen.PubKeySHA256)
		}
	}

	// state.json 中 PubKeySHA256 为空时，即使磁盘存在证书文件也绝不兜底读盘重算。
	stEmptyPin, _ := state.DefaultState()
	stEmptyPin.Server.IPv4 = "198.51.100.7"
	stEmptyPin.Certificates.SelfSigned.CertPath = certPath
	stEmptyPin.Certificates.SelfSigned.PubKeySHA256 = ""
	rawEmptyPin, err := RenderClientSingBox(stEmptyPin, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox empty pin: %v", err)
	}
	docEmptyPin := assertClientSingBoxZeroDeprecation(t, rawEmptyPin)
	for _, item := range docEmptyPin["outbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "hysteria2" {
			tlsObj := m["tls"].(map[string]any)
			if _, hasPin := tlsObj["certificate_public_key_sha256"]; hasPin {
				t.Fatalf("empty state pin must not fall back to disk read: %+v", tlsObj)
			}
		}
	}

	// 旧 state 若无 cert_path 且仅存非法 hex 字符串，不应输出 certificate_public_key_sha256 或 certificate_sha256。
	stNoCert, _ := state.DefaultState()
	stNoCert.Server.IPv4 = "198.51.100.7"
	stNoCert.Certificates.SelfSigned.CertPath = ""
	stNoCert.Certificates.SelfSigned.PubKeySHA256 = strings.Repeat("aa", 32)
	rawNoCert, err := RenderClientSingBox(stNoCert, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox no cert: %v", err)
	}
	docNoCert := assertClientSingBoxZeroDeprecation(t, rawNoCert)
	for _, item := range docNoCert["outbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "hysteria2" {
			tlsObj := m["tls"].(map[string]any)
			if _, hasPin := tlsObj["certificate_public_key_sha256"]; hasPin {
				t.Fatalf("invalid hex pin must not be emitted: %+v", tlsObj)
			}
		}
	}
}

func TestRenderClientSingBoxAllProtocolsAndCloudflared(t *testing.T) {
	st := makeFullClientTestState(t)
	raw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	doc := assertClientSingBoxZeroDeprecation(t, raw)

	obs := doc["outbounds"].([]any)
	tags := map[string]map[string]any{}
	for _, item := range obs {
		m := item.(map[string]any)
		tags[m["tag"].(string)] = m
	}

	wantTags := []string{
		"sg01-vless-reality",
		"sg01-hysteria2",
		"sg01-anytls",
		"sg01-tuic-v5",
		"sg01-tuic-v5-38444",
		"sg01-vmess-ws",
		"sg01-naive",
		"sg01-shadowtls-ss2022",
		"sg01-shadowtls-ss2022-stls",
		"sg01-vless-hu-ech",
		"sg01-cf-tunnel",
	}
	for _, tag := range wantTags {
		if _, ok := tags[tag]; !ok {
			t.Errorf("missing outbound tag %q", tag)
		}
	}

	// 验证 managed 证书 Base64 SPKI SHA-256 钉扎应用于 AnyTLS。
	anytlsTLS := tags["sg01-anytls"]["tls"].(map[string]any)
	if pins := anytlsTLS["certificate_public_key_sha256"].([]any); len(pins) != 1 || pins[0] != testManagedPin {
		t.Errorf("anytls certificate_public_key_sha256 = %v, want [%s]", pins, testManagedPin)
	}
	// 验证 Hysteria2 gecko 参数与 bbr_profile。
	hy2 := tags["sg01-hysteria2"]
	obfs := hy2["obfs"].(map[string]any)
	if obfs["type"] != "gecko" || int(obfs["min_packet_size"].(float64)) != 512 || int(obfs["max_packet_size"].(float64)) != 1200 {
		t.Errorf("unexpected hysteria2 obfs: %+v", obfs)
	}
	if hy2["bbr_profile"] != "aggressive" || hy2["hop_interval"] != "30s" || hy2["hop_interval_max"] != "60s" {
		t.Errorf("unexpected hysteria2 hopping/bbr: %+v", hy2)
	}
	// 验证 VMess CDN 优选地址与 Host 头。
	vmess := tags["sg01-vmess-ws"]
	if vmess["server"] != "cdn.example.com" {
		t.Errorf("vmess server = %v, want cdn.example.com", vmess["server"])
	}
	// 验证 VLESS HTTPUpgrade + ECH 透传 config 且省略冗余 query_server_name。
	hu := tags["sg01-vless-hu-ech"]
	huTLS := hu["tls"].(map[string]any)
	ech, ok := huTLS["ech"].(map[string]any)
	if !ok || ech["enabled"] != true {
		t.Errorf("vless httpupgrade ech block missing: %+v", huTLS)
	} else {
		if cfgs, ok := ech["config"].([]any); !ok || len(cfgs) != 1 || cfgs[0] != "ech-config-base64-sample" {
			t.Errorf("vless httpupgrade ech config mismatch: %+v", ech)
		}
		if _, hasQSN := ech["query_server_name"]; hasQSN {
			t.Errorf("vless httpupgrade ech must omit query_server_name when inline config is set: %+v", ech)
		}
	}
	assertUoTv2 := func(label string, ob map[string]any) {
		t.Helper()
		uot, ok := ob["udp_over_tcp"].(map[string]any)
		if !ok || uot["enabled"] != true || int(uot["version"].(float64)) != 2 {
			t.Errorf("%s udp_over_tcp = %+v, want {enabled:true version:2}", label, ob["udp_over_tcp"])
		}
	}
	// 验证 NaiveProxy 与 ShadowTLS v3 + SS2022 均启用 UoT v2。
	assertUoTv2("sg01-naive", tags["sg01-naive"])
	assertUoTv2("sg01-shadowtls-ss2022", tags["sg01-shadowtls-ss2022"])
	// 验证 ShadowTLS v3 detour 链接。
	if tags["sg01-shadowtls-ss2022"]["detour"] != "sg01-shadowtls-ss2022-stls" {
		t.Errorf("shadowsocks detour = %v", tags["sg01-shadowtls-ss2022"]["detour"])
	}
	// 验证 Cloudflared 优选节点。
	cf := tags["sg01-cf-tunnel"]
	if cf["server"] != "cloudflare-ech.com" || int(cf["server_port"].(float64)) != 443 {
		t.Errorf("unexpected cloudflared node: %+v", cf)
	}
}

func TestRenderClientPresetsCustomRulesAndSelfHosted(t *testing.T) {
	cases := []struct {
		name        string
		preset      string
		blockAds    bool
		finalPolicy string
		wantGroup   string
	}{
		{"minimal_no_ads_proxy", "minimal", false, "proxy", ""},
		{"balanced_ads_direct", "balanced", true, "direct", ClientGroupAI},
		{"full_ads_proxy", "full", true, "proxy", ClientGroupNetflix},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := makeFullClientTestState(t)
			st.Routing.ClientProfile = state.ClientProfile{
				Preset:      tc.preset,
				BlockAds:    tc.blockAds,
				FinalPolicy: tc.finalPolicy,
			}
			st.Routing.Ruleset.Mirror = "self-hosted"
			st.Routing.CustomRules = []state.CustomRule{
				{ID: "c1", Name: "my-direct", Scope: "client", Outbound: "direct", Domains: []string{"my.internal"}, Enabled: true},
				{ID: "c2", Name: "server-only", Scope: "server", Outbound: "direct", Domains: []string{"srv.only"}, Enabled: true},
			}

			baseURL := "https://sub.example.com"
			sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{PublicBaseURL: baseURL})
			if err != nil {
				t.Fatalf("RenderClientSingBox: %v", err)
			}
			sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)
			route := sbDoc["route"].(map[string]any)
			if route["final"] != ClientGroupFinal {
				t.Errorf("route.final = %v, want %q", route["final"], ClientGroupFinal)
			}
			wantSBFinalDefault := ClientGroupProxy
			if tc.finalPolicy == "direct" {
				wantSBFinalDefault = ClientGroupDirect
			}
			var foundSBFinal bool
			for _, item := range sbDoc["outbounds"].([]any) {
				m := item.(map[string]any)
				if m["tag"] == ClientGroupFinal {
					foundSBFinal = true
					if m["default"] != wantSBFinalDefault {
						t.Errorf("%s.default = %v, want %q", ClientGroupFinal, m["default"], wantSBFinalDefault)
					}
				}
			}
			if !foundSBFinal {
				t.Errorf("missing sing-box final selector outbound %q", ClientGroupFinal)
			}

			// 验证 self-hosted 下 default_http_client 为直连且 http-client-direct 无 detour；
			// http-client-proxy 与 dns-remote 的 detour 使用统一中文 + Emoji tag。
			if route["default_http_client"] != DefaultHTTPClientTag {
				t.Errorf("self-hosted route.default_http_client = %v, want %q", route["default_http_client"], DefaultHTTPClientTag)
			}
			hcByTag := map[string]map[string]any{}
			for _, item := range sbDoc["http_clients"].([]any) {
				m := item.(map[string]any)
				hcByTag[m["tag"].(string)] = m
			}
			if _, hasDetour := hcByTag[DefaultHTTPClientTag]["detour"]; hasDetour {
				t.Errorf("%q must omit detour, got %+v", DefaultHTTPClientTag, hcByTag[DefaultHTTPClientTag])
			}
			if hcByTag[DefaultProxyHTTPClientTag]["detour"] != ClientGroupProxy {
				t.Errorf("%q detour = %v, want %q", DefaultProxyHTTPClientTag, hcByTag[DefaultProxyHTTPClientTag]["detour"], ClientGroupProxy)
			}
			for _, item := range sbDoc["dns"].(map[string]any)["servers"].([]any) {
				m := item.(map[string]any)
				if m["tag"] == "dns-remote" && m["detour"] != ClientGroupProxy {
					t.Errorf("dns-remote.detour = %v, want %q", m["detour"], ClientGroupProxy)
				}
			}

			// 验证 self-hosted 规则集 URL 重写。
			ruleSets := route["rule_set"].([]any)
			wantPrefix := baseURL + "/rules/" + st.Subscription.Server.Token + "/"
			for _, item := range ruleSets {
				rs := item.(map[string]any)
				u := rs["url"].(string)
				if !strings.HasPrefix(u, wantPrefix) || !strings.HasSuffix(u, ".srs") {
					t.Errorf("unexpected self-hosted srs url: %q", u)
				}
			}

			// 验证 custom_rules(client) 优先于预设，cn 在 proxy 前，cnip 在 proxy 后且正前方为 dns-local 解析，server-only 不泄露。
			rules := route["rules"].([]any)
			idxPrivate, idxCustom, idxCN, idxProxy, idxCNIP := -1, -1, -1, -1, -1
			for i, item := range rules {
				m := item.(map[string]any)
				if rs, ok := m["rule_set"].([]any); ok && len(rs) > 0 {
					switch rs[0] {
					case "private":
						if idxPrivate == -1 {
							idxPrivate = i
						}
					case "cn":
						if idxCN == -1 {
							idxCN = i
						}
					case "proxy":
						if idxProxy == -1 {
							idxProxy = i
						}
					case "cnip":
						if idxCNIP == -1 {
							idxCNIP = i
						}
					}
				}
				if ds, ok := m["domain_suffix"].([]any); ok && len(ds) > 0 {
					if ds[0] == "my.internal" {
						idxCustom = i
					}
					if ds[0] == "srv.only" {
						t.Errorf("server-only custom rule leaked into client config")
					}
				}
			}
			if !(idxPrivate < idxCustom && idxCustom < idxCN && idxCN < idxProxy && idxProxy < idxCNIP) {
				t.Errorf("bad rule order: private=%d custom=%d cn=%d proxy=%d cnip=%d", idxPrivate, idxCustom, idxCN, idxProxy, idxCNIP)
			}
			if idxCNIP <= 0 {
				t.Fatalf("missing cnip rule in route.rules")
			}
			prevRule := rules[idxCNIP-1].(map[string]any)
			if prevRule["action"] != "resolve" || prevRule["server"] != "dns-local" {
				t.Errorf("rule before cnip = %+v, want {action:resolve server:dns-local}", prevRule)
			}

			// 验证 block_ads，且 sing-box route 中 ads 规则继续使用 action: "reject"。
			dnsRaw := string(sbRaw)
			hasAdsRule := strings.Contains(dnsRaw, `"ads"`)
			if hasAdsRule != tc.blockAds {
				t.Errorf("ads ruleset present=%v, want %v", hasAdsRule, tc.blockAds)
			}
			if tc.blockAds {
				var sawAdsReject bool
				for _, item := range rules {
					m := item.(map[string]any)
					if rs, ok := m["rule_set"].([]any); ok && len(rs) > 0 && rs[0] == "ads" {
						if m["action"] != "reject" {
							t.Errorf("ads route rule action = %v, want reject", m["action"])
						}
						if _, hasOB := m["outbound"]; hasOB {
							t.Errorf("ads reject rule must not include outbound: %+v", m)
						}
						sawAdsReject = true
					}
				}
				if !sawAdsReject {
					t.Errorf("expected ads action=reject route rule when block_ads=true")
				}
			}

			// 验证 Mihomo YAML 合法性、全部 format: mrs、self-hosted URL、规则优先级与零悬空引用。
			mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{PublicBaseURL: baseURL})
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			var mh map[string]any
			if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal mihomo: %v\n%s", err, string(mhRaw))
			}
			assertMihomoNoDanglingRefs(t, mh)
			// Mihomo 不支持 gecko 混淆，必须跳过不兼容的 Hysteria2 节点且绝不输出 obfs: gecko。
			for _, rawProxy := range mh["proxies"].([]any) {
				pm := rawProxy.(map[string]any)
				if pm["type"] == "hysteria2" {
					t.Errorf("mihomo must skip hysteria2 node with gecko obfs, got %+v", pm)
				}
				if pm["obfs"] == "gecko" {
					t.Errorf("mihomo must never emit obfs: gecko, got %+v", pm)
				}
			}
			providers := mh["rule-providers"].(map[string]any)
			if len(providers) == 0 {
				t.Fatalf("mihomo rule-providers must not be empty")
			}
			for name, rawProv := range providers {
				p := rawProv.(map[string]any)
				if p["format"] != "mrs" {
					t.Errorf("provider %q format = %v, want mrs", name, p["format"])
				}
				if _, hasProxy := p["proxy"]; hasProxy {
					t.Errorf("self-hosted provider %q must omit proxy, got %+v", name, p)
				}
				u := p["url"].(string)
				if !strings.HasPrefix(u, wantPrefix) || !strings.HasSuffix(u, ".mrs") {
					t.Errorf("unexpected self-hosted mrs url for %q: %q", name, u)
				}
			}
			mhRulesAny := mh["rules"].([]any)
			mhRules := make([]string, len(mhRulesAny))
			for i, r := range mhRulesAny {
				mhRules[i] = r.(string)
			}
			wantMatch := "MATCH," + ClientGroupFinal
			if mhRules[len(mhRules)-1] != wantMatch {
				t.Errorf("mihomo final rule = %q, want %q", mhRules[len(mhRules)-1], wantMatch)
			}
			iPriv := slices.Index(mhRules, "RULE-SET,private,"+ClientGroupDirect)
			iCust := slices.Index(mhRules, "DOMAIN-SUFFIX,my.internal,"+ClientGroupDirect)
			iCN := slices.Index(mhRules, "RULE-SET,cn,"+ClientGroupDirect)
			iProxy := slices.Index(mhRules, "RULE-SET,proxy,"+ClientGroupProxy)
			iCNIP := slices.Index(mhRules, "RULE-SET,cnip,"+ClientGroupDirect)
			if !(iPriv >= 0 && iCust > iPriv && iCN > iCust && iProxy > iCN && iCNIP > iProxy && iCNIP < len(mhRules)-1) {
				t.Errorf("bad mihomo rule order: priv=%d custom=%d cn=%d proxy=%d cnip=%d final=%d rules=%v", iPriv, iCust, iCN, iProxy, iCNIP, len(mhRules)-1, mhRules)
			}
			if !slices.Contains(mhRules, "RULE-SET,privateip,"+ClientGroupDirect+",no-resolve") {
				t.Errorf("privateip must retain no-resolve in mihomo rules: %v", mhRules)
			}
			if tc.preset != "minimal" && !slices.Contains(mhRules, "RULE-SET,telegramip,"+ClientGroupTelegram+",no-resolve") {
				t.Errorf("telegramip must retain no-resolve in mihomo rules: %v", mhRules)
			}
			if tc.blockAds && !slices.Contains(mhRules, "RULE-SET,ads,"+ClientGroupReject) {
				t.Errorf("expected ads rule targeting %q in mihomo rules: %v", ClientGroupReject, mhRules)
			}
			mhGroups := map[string][]string{}
			for _, g := range mh["proxy-groups"].([]any) {
				gm := g.(map[string]any)
				var members []string
				for _, m := range gm["proxies"].([]any) {
					members = append(members, m.(string))
				}
				mhGroups[gm["name"].(string)] = members
			}
			if !slices.Equal(mhGroups[ClientGroupDirect], []string{"DIRECT", ClientGroupProxy}) {
				t.Errorf("direct group members = %v, want [DIRECT %s]", mhGroups[ClientGroupDirect], ClientGroupProxy)
			}
			wantMHFinalHead := []string{ClientGroupProxy, ClientGroupDirect}
			if tc.finalPolicy == "direct" {
				wantMHFinalHead = []string{ClientGroupDirect, ClientGroupProxy}
			}
			finalMembers := mhGroups[ClientGroupFinal]
			if len(finalMembers) < 2 || !slices.Equal(finalMembers[:2], wantMHFinalHead) {
				t.Errorf("final group head = %v, want prefix %v", finalMembers, wantMHFinalHead)
			}
			if tc.blockAds {
				if !slices.Equal(mhGroups[ClientGroupReject], []string{"REJECT", "DIRECT"}) {
					t.Errorf("reject group members = %v, want [REJECT DIRECT]", mhGroups[ClientGroupReject])
				}
			} else {
				if _, exists := mhGroups[ClientGroupReject]; exists {
					t.Errorf("reject group must be omitted when block_ads=false and no custom reject rule, got %v", mhGroups[ClientGroupReject])
				}
			}
			if tc.wantGroup != "" {
				if _, ok := mhGroups[tc.wantGroup]; !ok {
					t.Errorf("expected mihomo proxy group %q for preset %q, got groups: %v", tc.wantGroup, tc.preset, mhGroups)
				}
			}
		})
	}
}

func TestDualCoreDNSAndRulesetBootstrap(t *testing.T) {
	wantTUNExcludeV4 := []string{
		"10.0.0.0/8",
		"100.64.0.0/10",
		"169.254.0.0/16",
		"172.16.0.0/15",
		"172.18.0.0/16",
		"172.20.0.0/14",
		"172.24.0.0/13",
		"192.168.0.0/16",
	}
	wantTUNExcludeV4V6 := append(slices.Clone(wantTUNExcludeV4), "fe80::/10", "fd7a:115c:a1e0::/48")
	protectedPrefixes := []netip.Prefix{
		netip.MustParsePrefix("172.19.0.1/30"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("fdfe:dcba:9876::1/126"),
		netip.MustParsePrefix("fc00::/18"),
	}

	presetCases := []struct {
		preset          string
		wantDirectSets  []string
		wantFakeIPSets  []string
		wantMHPolicyKey string
		clientIPv6      bool
		wantQueryTypes  []string
		wantTUNExclude  []string
		mirror          string
		wantSBClient    string
		wantMHProxy     string
		hasTelegramRule bool
	}{
		{
			preset:          "minimal",
			wantDirectSets:  []string{"cn"},
			wantFakeIPSets:  []string{"proxy"},
			wantMHPolicyKey: "rule-set:cn",
			clientIPv6:      true,
			wantQueryTypes:  []string{"A", "AAAA"},
			wantTUNExclude:  wantTUNExcludeV4V6,
			mirror:          "github",
			wantSBClient:    DefaultProxyHTTPClientTag,
			wantMHProxy:     ClientGroupProxy,
		},
		{
			preset:          "balanced",
			wantDirectSets:  []string{"cn"},
			wantFakeIPSets:  []string{"ai", "media", "proxy"},
			wantMHPolicyKey: "rule-set:cn",
			clientIPv6:      false,
			wantQueryTypes:  []string{"A"},
			wantTUNExclude:  wantTUNExcludeV4,
			mirror:          "jsdelivr",
			wantSBClient:    DefaultProxyHTTPClientTag,
			wantMHProxy:     ClientGroupProxy,
			hasTelegramRule: true,
		},
		{
			preset:          "full",
			wantDirectSets:  []string{"apple", "cn", "google", "microsoft"},
			wantFakeIPSets:  []string{"ai", "disney", "games", "media", "netflix", "proxy", "youtube"},
			wantMHPolicyKey: "rule-set:apple,cn,google,microsoft",
			clientIPv6:      true,
			wantQueryTypes:  []string{"A", "AAAA"},
			wantTUNExclude:  wantTUNExcludeV4V6,
			mirror:          "custom_url",
			wantSBClient:    DefaultProxyHTTPClientTag,
			wantMHProxy:     ClientGroupProxy,
			hasTelegramRule: true,
		},
		{
			preset:          "balanced",
			wantDirectSets:  []string{"cn"},
			wantFakeIPSets:  []string{"ai", "media", "proxy"},
			wantMHPolicyKey: "rule-set:cn",
			clientIPv6:      true,
			wantQueryTypes:  []string{"A", "AAAA"},
			wantTUNExclude:  wantTUNExcludeV4V6,
			mirror:          "self-hosted",
			wantSBClient:    DefaultHTTPClientTag,
			wantMHProxy:     "",
			hasTelegramRule: true,
		},
	}

	for _, tc := range presetCases {
		t.Run(tc.preset+"_"+tc.mirror, func(t *testing.T) {
			st := makeFullClientTestState(t)
			if tc.clientIPv6 {
				st.Server.ClientIPv6 = state.ClientIPv6True
			} else {
				st.Server.ClientIPv6 = state.ClientIPv6False
			}
			st.Routing.ClientProfile.Preset = tc.preset
			st.Routing.ClientProfile.BlockAds = true
			st.Routing.ClientProfile.FinalPolicy = "direct"
			st.Routing.Ruleset.Mirror = tc.mirror
			if tc.mirror == "custom_url" {
				st.Routing.Ruleset.CustomMirrorPrefix = "https://ghproxy.example.com"
			}
			// 添加引用 cnip 的高优先级自定义规则，确保不会提前触发 dns-local 解析。
			st.Routing.CustomRules = []state.CustomRule{
				{ID: "cr-cnip", Name: "early-cnip", Scope: "client", Outbound: "direct", RuleSets: []string{"cnip"}, Enabled: true},
				{ID: "cr-cidr", Name: "explicit-cidr", Scope: "client", Outbound: "direct", IPCIDRs: []string{"203.0.113.0/24", "2001:db8::/32"}, Enabled: true},
			}

			opts := ClientRenderOptions{PublicBaseURL: "https://sub.example.com"}

			// 验证 sing-box 1.14+。
			sbRaw, err := RenderClientSingBox(st, opts)
			if err != nil {
				t.Fatalf("RenderClientSingBox: %v", err)
			}
			sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)

			route := sbDoc["route"].(map[string]any)
			if route["default_http_client"] != tc.wantSBClient {
				t.Errorf("route.default_http_client = %v, want %q", route["default_http_client"], tc.wantSBClient)
			}

			toStringSlice := func(raw any) []string {
				items, ok := raw.([]any)
				if !ok {
					return nil
				}
				out := make([]string, len(items))
				for i, x := range items {
					out[i] = x.(string)
				}
				return out
			}

			// 验证 TUN 排除安全私网与组网网段，且不与 TUN 自身或 FakeIP 网段重叠。
			var foundTUN bool
			for _, rawIn := range sbDoc["inbounds"].([]any) {
				in := rawIn.(map[string]any)
				if in["tag"] == "tun-in" {
					foundTUN = true
					gotExclude := toStringSlice(in["route_exclude_address"])
					if !slices.Equal(gotExclude, tc.wantTUNExclude) {
						t.Errorf("tun-in.route_exclude_address = %v, want %v", gotExclude, tc.wantTUNExclude)
					}
					for _, rawCIDR := range gotExclude {
						excl, err := netip.ParsePrefix(rawCIDR)
						if err != nil {
							t.Errorf("invalid route_exclude_address %q: %v", rawCIDR, err)
							continue
						}
						for _, prot := range protectedPrefixes {
							if excl.Overlaps(prot) {
								t.Errorf("route_exclude_address %s overlaps protected prefix %s", excl, prot)
							}
						}
					}
				}
			}
			if !foundTUN {
				t.Fatalf("tun-in inbound not found")
			}

			dnsRules := sbDoc["dns"].(map[string]any)["rules"].([]any)
			idxDirectLocal, idxProxyFakeIP, idxProxyRemote, idxEvalLocal := -1, -1, -1, -1
			var gotDirectSets, gotFakeIPSets, gotProxyRemoteSets, gotQueryTypes, gotEvalQueryTypes []string
			for i, item := range dnsRules {
				m := item.(map[string]any)
				if m["tag"] == "eval-local" && m["action"] == "evaluate" {
					idxEvalLocal = i
					gotEvalQueryTypes = toStringSlice(m["query_type"])
				}
				if m["server"] == "dns-local" {
					if rs := toStringSlice(m["rule_set"]); slices.Contains(rs, "cn") {
						idxDirectLocal = i
						gotDirectSets = rs
					}
				}
				if m["server"] == "dns-fakeip" {
					if rs := toStringSlice(m["rule_set"]); len(rs) > 0 && idxProxyFakeIP == -1 {
						idxProxyFakeIP = i
						gotFakeIPSets = rs
						gotQueryTypes = toStringSlice(m["query_type"])
					}
				}
				if m["server"] == "dns-remote" {
					if rs := toStringSlice(m["rule_set"]); len(rs) > 0 && idxProxyRemote == -1 {
						idxProxyRemote = i
						gotProxyRemoteSets = rs
						if _, hasQT := m["query_type"]; hasQT {
							t.Errorf("proxy domain dns-remote rule must not restrict query_type: %+v", m)
						}
					}
				}
			}
			if idxEvalLocal == -1 || idxDirectLocal == -1 || idxDirectLocal >= idxEvalLocal {
				t.Fatalf("direct domain dns-local rule (%d) must appear before eval-local (%d)", idxDirectLocal, idxEvalLocal)
			}
			if !slices.Equal(gotDirectSets, tc.wantDirectSets) {
				t.Errorf("dns direct rule_set = %v, want %v", gotDirectSets, tc.wantDirectSets)
			}
			if idxProxyFakeIP == -1 || idxProxyFakeIP >= idxEvalLocal {
				t.Fatalf("proxy domain fakeip dns rule (%d) must appear before eval-local (%d)", idxProxyFakeIP, idxEvalLocal)
			}
			if idxProxyRemote != idxProxyFakeIP+1 {
				t.Fatalf("proxy domain dns-remote rule (%d) must immediately follow fakeip rule (%d)", idxProxyRemote, idxProxyFakeIP)
			}
			if !slices.Equal(gotFakeIPSets, tc.wantFakeIPSets) {
				t.Errorf("dns fakeip rule_set = %v, want %v", gotFakeIPSets, tc.wantFakeIPSets)
			}
			if !slices.Equal(gotProxyRemoteSets, tc.wantFakeIPSets) {
				t.Errorf("dns proxy remote rule_set = %v, want %v", gotProxyRemoteSets, tc.wantFakeIPSets)
			}
			if !slices.Equal(gotQueryTypes, tc.wantQueryTypes) {
				t.Errorf("dns fakeip query_type = %v, want %v", gotQueryTypes, tc.wantQueryTypes)
			}
			if !slices.Equal(gotEvalQueryTypes, tc.wantQueryTypes) {
				t.Errorf("dns eval-local query_type = %v, want %v", gotEvalQueryTypes, tc.wantQueryTypes)
			}

			// 验证 route.rules 仅在预设 cnip 前插入 action: resolve, server: dns-local，不在自定义规则前提前插入。
			routeRules := route["rules"].([]any)
			var resolveCount int
			for i, item := range routeRules {
				m := item.(map[string]any)
				if m["action"] == "resolve" && m["server"] == "dns-local" {
					resolveCount++
					if i+1 >= len(routeRules) {
						t.Fatalf("resolve rule must be followed by preset cnip rule")
					}
					next := routeRules[i+1].(map[string]any)
					rs, _ := next["rule_set"].([]any)
					if len(rs) != 1 || rs[0] != "cnip" {
						t.Fatalf("rule after resolve = %+v, want rule_set=[cnip]", next)
					}
				}
			}
			if resolveCount != 1 {
				t.Errorf("expected exactly 1 dns-local resolve rule before preset cnip, got %d", resolveCount)
			}

			// 验证 Mihomo 零 MMDB DNS、规则集 proxy 与精准 no-resolve。
			mhRaw, err := RenderClientMihomo(st, opts)
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			var mh map[string]any
			if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal mihomo: %v", err)
			}
			assertMihomoNoDanglingRefs(t, mh)

			dns := mh["dns"].(map[string]any)
			if dns["respect-rules"] != true {
				t.Errorf("mihomo dns.respect-rules = %v, want true", dns["respect-rules"])
			}
			if _, hasFF := dns["fallback-filter"]; hasFF {
				t.Errorf("mihomo dns must not emit fallback-filter: %+v", dns)
			}
			if _, hasGeoIP := dns["geoip"]; hasGeoIP {
				t.Errorf("mihomo dns must not emit geoip: %+v", dns)
			}
			wantDomesticDoH := []string{"https://223.5.5.5/dns-query", "https://doh.pub/dns-query"}
			wantPolicyDomesticDoH := []string{"https://223.5.5.5/dns-query#DIRECT", "https://doh.pub/dns-query#DIRECT"}
			wantDefaultDNS := []string{"223.5.5.5", "119.29.29.29"}
			wantOverseasDoH := []string{
				"https://1.1.1.1/dns-query#" + ClientGroupProxy,
				"https://8.8.8.8/dns-query#" + ClientGroupProxy,
			}
			assertYAMLStringSlice := func(field string, raw any, want []string) {
				t.Helper()
				items, ok := raw.([]any)
				if !ok {
					t.Errorf("mihomo %s missing or not slice: %+v", field, raw)
					return
				}
				got := make([]string, len(items))
				for i, item := range items {
					got[i] = item.(string)
				}
				if !slices.Equal(got, want) {
					t.Errorf("mihomo %s = %v, want %v", field, got, want)
				}
			}
			assertYAMLStringSlice("dns.default-nameserver", dns["default-nameserver"], wantDefaultDNS)
			assertYAMLStringSlice("dns.proxy-server-nameserver", dns["proxy-server-nameserver"], wantDomesticDoH)
			assertYAMLStringSlice("dns.direct-nameserver", dns["direct-nameserver"], wantDomesticDoH)
			assertYAMLStringSlice("dns.nameserver", dns["nameserver"], wantOverseasDoH)
			policy := dns["nameserver-policy"].(map[string]any)
			if len(policy) != 3 {
				t.Errorf("mihomo dns.nameserver-policy expected 3 entries, got %+v", policy)
			}
			assertYAMLStringSlice("dns.nameserver-policy[rule-set:private]", policy["rule-set:private"], []string{"system"})
			assertYAMLStringSlice("dns.nameserver-policy["+tc.wantMHPolicyKey+"]", policy[tc.wantMHPolicyKey], wantPolicyDomesticDoH)
			assertYAMLStringSlice("dns.nameserver-policy[sub.example.com]", policy["sub.example.com"], wantPolicyDomesticDoH)

			providers := mh["rule-providers"].(map[string]any)
			for name, rawProv := range providers {
				p := rawProv.(map[string]any)
				if tc.wantMHProxy == "" {
					if _, hasProxy := p["proxy"]; hasProxy {
						t.Errorf("provider %q must omit proxy for self-hosted, got %+v", name, p)
					}
				} else if p["proxy"] != tc.wantMHProxy {
					t.Errorf("provider %q proxy = %v, want %q", name, p["proxy"], tc.wantMHProxy)
				}
			}

			mhRulesAny := mh["rules"].([]any)
			mhRules := make([]string, len(mhRulesAny))
			for i, r := range mhRulesAny {
				mhRules[i] = r.(string)
			}
			if !slices.Contains(mhRules, "RULE-SET,cnip,"+ClientGroupDirect) {
				t.Errorf("mihomo rules missing cnip without no-resolve: %v", mhRules)
			}
			if slices.Contains(mhRules, "RULE-SET,cnip,"+ClientGroupDirect+",no-resolve") {
				t.Errorf("mihomo rules must not emit no-resolve on cnip: %v", mhRules)
			}
			if !slices.Contains(mhRules, "RULE-SET,privateip,"+ClientGroupDirect+",no-resolve") {
				t.Errorf("mihomo rules missing privateip with no-resolve: %v", mhRules)
			}
			if tc.hasTelegramRule && !slices.Contains(mhRules, "RULE-SET,telegramip,"+ClientGroupTelegram+",no-resolve") {
				t.Errorf("mihomo rules missing telegramip with no-resolve: %v", mhRules)
			}
			if !slices.Contains(mhRules, "IP-CIDR,203.0.113.0/24,"+ClientGroupDirect+",no-resolve") {
				t.Errorf("mihomo rules missing IP-CIDR with no-resolve: %v", mhRules)
			}
			if !slices.Contains(mhRules, "IP-CIDR6,2001:db8::/32,"+ClientGroupDirect+",no-resolve") {
				t.Errorf("mihomo rules missing IP-CIDR6 with no-resolve: %v", mhRules)
			}
		})
	}
}

func TestRenderShareLinksBase64AndQR(t *testing.T) {
	st := makeFullClientTestState(t)

	// 显式启用 gecko 混淆时，Share URI 应与 Mihomo 一致跳过 hysteria2://。
	geckoLinks, err := RenderShareLinks(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderShareLinks(gecko): %v", err)
	}
	for _, l := range geckoLinks {
		if strings.HasPrefix(l, "hysteria2://") {
			t.Fatalf("RenderShareLinks must skip hysteria2 with gecko obfs, got %s", l)
		}
	}
	wantGeckoSchemes := []string{"vless://", "anytls://", "tuic://", "vmess://", "naive+quic://", "ss://"}
	for _, scheme := range wantGeckoSchemes {
		found := false
		for _, l := range geckoLinks {
			if strings.HasPrefix(l, scheme) {
				if scheme == "naive+quic://" && strings.Contains(l, "quic=1") {
					t.Errorf("naive+quic URI must not include legacy quic=1 query param: %s", l)
				}
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing share link scheme %q in %v", scheme, geckoLinks)
		}
	}

	// 切换为无混淆 Hysteria2 与 Naive HTTPS，验证 hysteria2:// 与 naive+https:// 输出。
	st.Protocols.Hysteria2.Obfs.Type = ""
	st.Protocols.Hysteria2.Obfs.Password = ""
	st.Protocols.Naive.QUIC = false
	links, err := RenderShareLinks(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderShareLinks: %v", err)
	}
	wantSchemes := []string{"vless://", "hysteria2://", "anytls://", "tuic://", "vmess://", "naive+https://", "ss://"}
	for _, scheme := range wantSchemes {
		found := false
		for _, l := range links {
			if strings.HasPrefix(l, scheme) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing share link scheme %q in %v", scheme, links)
		}
	}

	filtered, err := RenderShareLinks(st, ClientRenderOptions{Protocols: []string{"hy2"}})
	if err != nil {
		t.Fatalf("RenderShareLinks filtered: %v", err)
	}
	if len(filtered) != 1 || !strings.HasPrefix(filtered[0], "hysteria2://") {
		t.Fatalf("unexpected filtered links: %v", filtered)
	}
	if !strings.Contains(filtered[0], "mport=20000-30000") || !strings.Contains(filtered[0], "pinSHA256=") {
		t.Errorf("hysteria2 link missing mport or pinSHA256: %s", filtered[0])
	}

	b64, err := RenderBase64Subscription(st, ClientRenderOptions{Protocols: []string{"vless_reality", "anytls"}})
	if err != nil {
		t.Fatalf("RenderBase64Subscription: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}
	lines := strings.Split(string(decoded), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "vless://") || !strings.HasPrefix(lines[1], "anytls://") {
		t.Fatalf("unexpected decoded subscription lines: %v", lines)
	}

	qr, err := RenderQRCode(filtered[0])
	if err != nil {
		t.Fatalf("RenderQRCode: %v", err)
	}
	if !strings.ContainsAny(qr, "▀▄█") {
		t.Errorf("QR output does not contain UTF-8 half-block characters")
	}
	if _, err := RenderQRCode("   "); err == nil {
		t.Errorf("expected error for empty QR content")
	}
}

func TestQRCodeConsistentVersionAndDimensions(t *testing.T) {
	// 精确构造 101 字节无参链接与 124 字节带 ?ipv6=auto&ip_mode=auto 参数链接（模拟 Tab 5 四档模式）。
	const prefix = "https://sub.example.com:8443/s/"
	const suffix = "/sing-box.json"
	tokenLen := 101 - len(prefix) - len(suffix)
	baseURL := prefix + strings.Repeat("a", tokenLen) + suffix
	paramURL := baseURL + "?ipv6=auto&ip_mode=auto"
	if len(baseURL) != 101 {
		t.Fatalf("len(baseURL) = %d, want 101", len(baseURL))
	}
	if len(paramURL) != 124 {
		t.Fatalf("len(paramURL) = %d, want 124", len(paramURL))
	}

	vBase, err := QRVersionForContent(baseURL)
	if err != nil {
		t.Fatalf("QRVersionForContent(baseURL): %v", err)
	}
	vParam, err := QRVersionForContent(paramURL)
	if err != nil {
		t.Fatalf("QRVersionForContent(paramURL): %v", err)
	}
	if vBase != 5 || vParam != 6 {
		t.Fatalf("QR versions (Low) = (%d, %d), want (5, 6)", vBase, vParam)
	}

	minVer := max(vBase, vParam)
	qrBase, err := RenderQRCodeWithVersion(baseURL, minVer)
	if err != nil {
		t.Fatalf("RenderQRCodeWithVersion(baseURL): %v", err)
	}
	qrParam, err := RenderQRCodeWithVersion(paramURL, minVer)
	if err != nil {
		t.Fatalf("RenderQRCodeWithVersion(paramURL): %v", err)
	}

	measure := func(s string) (rows, cols int) {
		lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		return len(lines), len([]rune(lines[0]))
	}
	rBase, cBase := measure(qrBase)
	rParam, cParam := measure(qrParam)
	if rBase != rParam || cBase != cParam {
		t.Fatalf("QR dimensions mismatch: base=%dx%d param=%dx%d", cBase, rBase, cParam, rParam)
	}
	if !strings.ContainsAny(qrBase, "▀▄█") || !strings.ContainsAny(qrParam, "▀▄█") {
		t.Fatalf("QR output missing UTF-8 half-block characters")
	}

	// 强制更高 minVersion 仍产出一致且更大的尺寸。
	qrV7Base, err := RenderQRCodeWithVersion(baseURL, 7)
	if err != nil {
		t.Fatalf("RenderQRCodeWithVersion(baseURL, 7): %v", err)
	}
	qrV7Param, err := RenderQRCodeWithVersion(paramURL, 7)
	if err != nil {
		t.Fatalf("RenderQRCodeWithVersion(paramURL, 7): %v", err)
	}
	r7b, c7b := measure(qrV7Base)
	r7p, c7p := measure(qrV7Param)
	if r7b != r7p || c7b != c7p || c7b <= cBase {
		t.Fatalf("forced v7 QR dims invalid: v6=%dx%d v7base=%dx%d v7param=%dx%d", cBase, rBase, c7b, r7b, c7p, r7p)
	}

	if _, err := QRVersionForContent("   "); err == nil {
		t.Errorf("expected error for empty content in QRVersionForContent")
	}
	if _, err := RenderQRCodeWithVersion("   ", 6); err == nil {
		t.Errorf("expected error for empty content in RenderQRCodeWithVersion")
	}
}

func TestRenderClientCDNMultiAddresses(t *testing.T) {
	st := makeFullClientTestState(t)
	st.Protocols.VMessWS.CDNAddresses = []string{"edge1.example.com", "edge2.example.com", "edge1.example.com"}
	st.Protocols.VLESSHTTPUpgradeECH.CDNAddresses = []string{"only.example.com"}
	st.Tunnel.Cloudflared.CDNAddresses = []string{"cf1.example.com", "cf2.example.com"}

	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)
	sbByTag := map[string]map[string]any{}
	for _, item := range sbDoc["outbounds"].([]any) {
		m := item.(map[string]any)
		sbByTag[m["tag"].(string)] = m
	}

	// 多地址去重展开为 <tag>-cdn-1 / -cdn-2，单地址保持原 tag。
	for _, want := range []string{"sg01-vmess-ws-cdn-1", "sg01-vmess-ws-cdn-2", "sg01-vless-hu-ech", "sg01-cf-tunnel-cdn-1", "sg01-cf-tunnel-cdn-2"} {
		if _, ok := sbByTag[want]; !ok {
			t.Errorf("missing expanded CDN node %q in sing-box outbounds", want)
		}
	}
	if _, dup := sbByTag["sg01-vmess-ws-cdn-3"]; dup {
		t.Errorf("duplicate CDN address should be deduplicated")
	}
	if sbByTag["sg01-vmess-ws-cdn-1"]["server"] != "edge1.example.com" || sbByTag["sg01-vmess-ws-cdn-2"]["server"] != "edge2.example.com" {
		t.Errorf("unexpected expanded vmess servers")
	}
	if sbByTag["sg01-vless-hu-ech"]["server"] != "only.example.com" {
		t.Errorf("single-entry cdn_addresses should keep original tag and use configured address")
	}

	// 验证 ☁️ CDN 优选 组包含全部 CDN 节点且保持 5m / 150ms 测速策略。
	autoCDN, ok := sbByTag[ClientGroupAutoCDN]
	if !ok {
		t.Fatalf("expected %q urltest outbound", ClientGroupAutoCDN)
	}
	if autoCDN["type"] != "urltest" || autoCDN["interval"] != CDNURLTestIntervalSB || autoCDN["idle_timeout"] != "30m" || autoCDN["tolerance"] != float64(CDNURLTestTolerance) {
		t.Errorf("unexpected %s config: %+v", ClientGroupAutoCDN, autoCDN)
	}
	cdnMembers := autoCDN["outbounds"].([]any)
	if len(cdnMembers) != 5 {
		t.Errorf("%s members count = %d, want 5: %+v", ClientGroupAutoCDN, len(cdnMembers), cdnMembers)
	}

	// 验证 Mihomo 同样展开并生成 ☁️ CDN 优选 组且无悬空引用。
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo: %v", err)
	}
	assertMihomoNoDanglingRefs(t, mh)
	mhNames := map[string]bool{}
	for _, rawP := range mh["proxies"].([]any) {
		pm := rawP.(map[string]any)
		mhNames[pm["name"].(string)] = true
	}
	for _, want := range []string{"sg01-vmess-ws-cdn-1", "sg01-vmess-ws-cdn-2", "sg01-vless-hu-ech", "sg01-cf-tunnel-cdn-1", "sg01-cf-tunnel-cdn-2"} {
		if !mhNames[want] {
			t.Errorf("missing expanded CDN node %q in mihomo proxies", want)
		}
	}
	var foundMHAutoCDN bool
	for _, rawG := range mh["proxy-groups"].([]any) {
		gm := rawG.(map[string]any)
		if gm["name"] == ClientGroupAutoCDN {
			foundMHAutoCDN = true
			if len(gm["proxies"].([]any)) != 5 {
				t.Errorf("mihomo %s members count = %d, want 5", ClientGroupAutoCDN, len(gm["proxies"].([]any)))
			}
		}
	}
	if !foundMHAutoCDN {
		t.Errorf("expected mihomo %q group for multi-CDN nodes", ClientGroupAutoCDN)
	}

	links, err := RenderShareLinks(st, ClientRenderOptions{Protocols: []string{"vmess_ws", "cloudflared"}})
	if err != nil {
		t.Fatalf("RenderShareLinks: %v", err)
	}
	if len(links) != 4 {
		t.Errorf("share links count = %d, want 4: %v", len(links), links)
	}
}

func TestRenderClientDualStackGroupsAndAntiMisselection(t *testing.T) {
	st := makeFullClientTestState(t)
	st.Server.OutputIPMode = "both"

	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)

	byTag := map[string]map[string]any{}
	for _, item := range sbDoc["outbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "fallback" {
			t.Fatalf("sing-box must NEVER emit nonexistent outbound type \"fallback\": %+v", m)
		}
		if m["type"] == "urltest" {
			wantInterval := AutoURLTestIntervalSB
			wantTol := float64(AutoURLTestTolerance)
			switch m["tag"] {
			case ClientGroupHighSpeed:
				wantInterval = HighSpeedURLTestIntervalSB
				wantTol = float64(HighSpeedURLTestToleranceSB)
			case ClientGroupAutoCDN:
				wantInterval = CDNURLTestIntervalSB
				wantTol = float64(CDNURLTestTolerance)
			}
			if m["interval"] != wantInterval || m["idle_timeout"] != "30m" || m["tolerance"] != wantTol {
				t.Errorf("urltest %v must set interval=%s idle_timeout=30m tolerance=%v, got %+v", m["tag"], wantInterval, wantTol, m)
			}
		}
		byTag[m["tag"].(string)] = m
	}

	for _, want := range []string{
		"sg01-vless-reality-v4", "sg01-vless-reality-v6",
		"sg01-hysteria2-v4", "sg01-hysteria2-v6",
		ClientGroupAutoV4, ClientGroupAutoV6, ClientGroupStableTCP, ClientGroupHighSpeed, ClientGroupAutoCDN,
		ClientGroupProxy, ClientGroupFinal, ClientGroupDirect,
	} {
		if _, ok := byTag[want]; !ok {
			t.Errorf("missing expected dual-stack outbound %q", want)
		}
	}

	// 主 selector 必须以 ⚡ 自动选择 (IPv4)、⚡ 自动选择 (IPv6)、🛡️ 稳定 TCP、🚄 高速吞吐、☁️ CDN 优选 开头，默认 IPv4 测速组。
	proxySel := byTag[ClientGroupProxy]
	if proxySel["default"] != ClientGroupAutoV4 {
		t.Errorf("%s default = %v, want %s", ClientGroupProxy, proxySel["default"], ClientGroupAutoV4)
	}
	proxyMembers := proxySel["outbounds"].([]any)
	if len(proxyMembers) < 5 ||
		proxyMembers[0] != ClientGroupAutoV4 ||
		proxyMembers[1] != ClientGroupAutoV6 ||
		proxyMembers[2] != ClientGroupStableTCP ||
		proxyMembers[3] != ClientGroupHighSpeed ||
		proxyMembers[4] != ClientGroupAutoCDN {
		t.Errorf("unexpected %s selector order: %+v", ClientGroupProxy, proxyMembers)
	}

	// IPv4 测速组仅包含 v4 节点，IPv6 测速组仅包含 v6 节点。
	for _, m := range byTag[ClientGroupAutoV4]["outbounds"].([]any) {
		if strings.HasSuffix(m.(string), "-v6") {
			t.Errorf("%s leaked v6 node %v", ClientGroupAutoV4, m)
		}
	}
	for _, m := range byTag[ClientGroupAutoV6]["outbounds"].([]any) {
		if strings.HasSuffix(m.(string), "-v4") {
			t.Errorf("%s leaked v4 node %v", ClientGroupAutoV6, m)
		}
	}

	// 验证 Mihomo 双栈测速组、CDN 优选组与 🔄 故障转移（严格 v4 -> CDN -> v6 顺序）。
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo: %v", err)
	}
	assertMihomoNoDanglingRefs(t, mh)
	mhGroupSet := map[string]bool{}
	var fbProxies []string
	for _, rawG := range mh["proxy-groups"].([]any) {
		gm := rawG.(map[string]any)
		gname := gm["name"].(string)
		mhGroupSet[gname] = true
		if gname == ClientGroupFallback {
			for _, p := range gm["proxies"].([]any) {
				fbProxies = append(fbProxies, p.(string))
			}
		}
	}
	for _, want := range []string{ClientGroupProxy, ClientGroupAutoV4, ClientGroupAutoV6, ClientGroupStableTCP, ClientGroupHighSpeed, ClientGroupAutoCDN, ClientGroupFallback, ClientGroupDirect, ClientGroupFinal} {
		if !mhGroupSet[want] {
			t.Errorf("missing expected dual-stack mihomo group %q", want)
		}
	}
	if mhGroupSet[ClientGroupReject] {
		t.Errorf("unexpected dangling mihomo group %q when block_ads=false", ClientGroupReject)
	}
	firstV6 := -1
	for i, name := range fbProxies {
		if strings.HasSuffix(name, "-v6") {
			firstV6 = i
			break
		}
	}
	if firstV6 <= 0 {
		t.Fatalf("expected v4/CDN nodes before v6 in Mihomo %s, got %v", ClientGroupFallback, fbProxies)
	}
	for i := firstV6; i < len(fbProxies); i++ {
		if !strings.HasSuffix(fbProxies[i], "-v6") {
			t.Errorf("non-v6 node %q appeared after v6 node in %s: %v", fbProxies[i], ClientGroupFallback, fbProxies)
		}
	}

	// 单栈机器在 output_ip_mode=both 下自动降级为可用栈且不添加 -v4/-v6 后缀。
	stSingle, _ := state.DefaultState()
	stSingle.Server.IPv4 = "198.51.100.7"
	stSingle.Server.IPv6 = ""
	stSingle.Server.OutputIPMode = "both"
	singleRaw, err := RenderClientSingBox(stSingle, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox single-stack: %v", err)
	}
	singleDoc := assertClientSingBoxZeroDeprecation(t, singleRaw)
	for _, item := range singleDoc["outbounds"].([]any) {
		tag := item.(map[string]any)["tag"].(string)
		if strings.HasSuffix(tag, "-v4") || strings.HasSuffix(tag, "-v6") {
			t.Errorf("single-stack degradation must not emit -v4/-v6 suffix, got %q", tag)
		}
	}
}

func TestRenderClientIPv6SwitchAndHy2Brutal(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "198.51.100.7"
	st.Server.IPv6 = "2001:db8::7"
	st.Server.ClientIPv6 = state.ClientIPv6False
	st.Protocols.Hysteria2.IPMode = "both"
	st.Protocols.Hysteria2.UpMbps = 60
	st.Protocols.Hysteria2.DownMbps = 250

	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)

	// 验证 TUN 仅配置 IPv4 地址。
	for _, item := range sbDoc["inbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "tun" {
			addrs := m["address"].([]any)
			if len(addrs) != 1 || addrs[0] != "172.19.0.1/30" {
				t.Errorf("expected IPv4-only TUN address when client_ipv6=false, got %+v", addrs)
			}
		}
	}
	// 验证 FakeIP 省略 inet6_range，且 fakeip 规则仅匹配 A。
	dnsObj := sbDoc["dns"].(map[string]any)
	for _, s := range dnsObj["servers"].([]any) {
		m := s.(map[string]any)
		if m["type"] == "fakeip" {
			if _, hasV6 := m["inet6_range"]; hasV6 {
				t.Errorf("fakeip must omit inet6_range when client_ipv6=false: %+v", m)
			}
		}
	}
	for _, r := range dnsObj["rules"].([]any) {
		m := r.(map[string]any)
		if m["server"] == "dns-fakeip" {
			qts := m["query_type"].([]any)
			if len(qts) != 1 || qts[0] != "A" {
				t.Errorf("fakeip dns rule query_type = %+v, want [A]", qts)
			}
		}
	}

	// 验证单协议 ip_mode=both 与 Brutal up_mbps/down_mbps。
	var sawHy2V4, sawHy2V6 bool
	for _, item := range sbDoc["outbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "hysteria2" {
			tag := m["tag"].(string)
			if strings.HasSuffix(tag, "-v4") {
				sawHy2V4 = true
			}
			if strings.HasSuffix(tag, "-v6") {
				sawHy2V6 = true
			}
			if m["up_mbps"] != float64(60) || m["down_mbps"] != float64(250) {
				t.Errorf("hysteria2 %s missing Brutal bandwidth: %+v", tag, m)
			}
			if _, hasBBR := m["bbr_profile"]; hasBBR {
				t.Errorf("hysteria2 %s with Brutal should omit bbr_profile", tag)
			}
		}
	}
	if !sawHy2V4 || !sawHy2V6 {
		t.Errorf("expected both hysteria2 -v4 and -v6 nodes: v4=%v v6=%v", sawHy2V4, sawHy2V6)
	}

	// 验证 Mihomo ipv6: false 与 Hysteria2 Brutal 字符串带宽。
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo: %v", err)
	}
	if mh["ipv6"] != false || mh["dns"].(map[string]any)["ipv6"] != false {
		t.Errorf("expected mihomo ipv6=false and dns.ipv6=false")
	}
	var sawMihomoBrutal bool
	for _, rawP := range mh["proxies"].([]any) {
		pm := rawP.(map[string]any)
		if pm["type"] == "hysteria2" {
			if pm["up"] == "60 Mbps" && pm["down"] == "250 Mbps" {
				sawMihomoBrutal = true
			}
		}
	}
	if !sawMihomoBrutal {
		t.Errorf("expected mihomo hysteria2 up/down Brutal strings")
	}
}

func TestRenderClientMihomoDefaultHy2AndGeckoSkip(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "203.0.113.10"
	st.Server.HostnameTag = "jp01"
	st.Certificates.SelfSigned.SHA256 = strings.Repeat("ab", 32)
	st.Certificates.SelfSigned.PubKeySHA256 = testSelfPin
	st.Certificates.SelfSigned.SNI = "www.bing.com"

	// 1. 默认状态 Hysteria2 无混淆，Mihomo 必须正常包含该节点且无 obfs 字段。
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo default: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal default mihomo: %v", err)
	}
	foundHy2 := false
	for _, rawProxy := range mh["proxies"].([]any) {
		pm := rawProxy.(map[string]any)
		if pm["type"] == "hysteria2" {
			foundHy2 = true
			if _, hasObfs := pm["obfs"]; hasObfs {
				t.Fatalf("default hysteria2 mihomo node must not contain obfs: %+v", pm)
			}
		}
	}
	if !foundHy2 {
		t.Fatalf("default hysteria2 node missing from mihomo output")
	}

	// 2. 显式开启 gecko：sing-box 保留，Mihomo 自动跳过且绝不包含 obfs: gecko。
	st.Protocols.Hysteria2.Obfs.Type = "gecko"
	st.Protocols.Hysteria2.Obfs.Password = "gecko-secret"
	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox gecko: %v", err)
	}
	if !strings.Contains(string(sbRaw), `"gecko"`) {
		t.Fatalf("sing-box client config must preserve gecko obfs")
	}
	mhGeckoRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo gecko: %v", err)
	}
	if strings.Contains(string(mhGeckoRaw), "gecko") {
		t.Fatalf("mihomo config must not emit gecko node or obfs:\n%s", string(mhGeckoRaw))
	}

	// 3. 显式开启 salamander：Mihomo 保留并输出 obfs: salamander。
	st.Protocols.Hysteria2.Obfs.Type = "salamander"
	mhSalRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo salamander: %v", err)
	}
	if !strings.Contains(string(mhSalRaw), "salamander") {
		t.Fatalf("mihomo config must keep salamander obfs:\n%s", string(mhSalRaw))
	}

	// 4. vless_httpupgrade_ech 开启 ECH 时 Mihomo 不应输出非法 ech 字段。
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "self_signed"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.ECHConfig = "sample-ech"
	mhHURaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo hu ech: %v", err)
	}
	if strings.Contains(string(mhHURaw), "sample-ech") || strings.Contains(string(mhHURaw), "\n  ech:") {
		t.Fatalf("mihomo must not emit unsupported ech fields:\n%s", string(mhHURaw))
	}
}

func TestClientGroupDisplayNamesAndFullPresetGroups(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"proxy", "🚀 节点选择"},
		{"auto", "⚡ 自动选择"},
		{"auto_v4", "⚡ 自动选择 (IPv4)"},
		{"auto-v4", "⚡ 自动选择 (IPv4)"},
		{"auto_v6", "⚡ 自动选择 (IPv6)"},
		{"auto-v6", "⚡ 自动选择 (IPv6)"},
		{"stable_tcp", "🛡️ 稳定 TCP"},
		{"stable-tcp", "🛡️ 稳定 TCP"},
		{"high_speed", "🚄 高速吞吐"},
		{"high-speed", "🚄 高速吞吐"},
		{"auto_cdn", "☁️ CDN 优选"},
		{"auto-cdn", "☁️ CDN 优选"},
		{"fallback", "🔄 故障转移"},
		{"ai", "🤖 AI 服务"},
		{"media", "🎬 流媒体"},
		{"youtube", "📹 YouTube"},
		{"netflix", "🎬 Netflix"},
		{"disney", "🏰 Disney+"},
		{"telegram", "✈️ Telegram"},
		{"games", "🎮 游戏平台"},
		{"direct", "🎯 国内直连"},
		{"final", "🐟 漏网之鱼"},
		{"reject", "🛑 广告拦截"},
		{"block", "🛑 广告拦截"},
		{"custom-group", "custom-group"},
	}
	for _, tc := range cases {
		if got := clientGroupDisplayName(tc.in); got != tc.want {
			t.Errorf("clientGroupDisplayName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := clientGroupTarget(""); got != "🚀 节点选择" {
		t.Errorf("clientGroupTarget(\"\") = %q, want %q", got, "🚀 节点选择")
	}

	st := makeFullClientTestState(t)
	st.Routing.ClientProfile = state.ClientProfile{
		Preset:      "full",
		BlockAds:    true,
		FinalPolicy: "proxy",
	}

	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo full: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo full: %v", err)
	}
	assertMihomoNoDanglingRefs(t, mh)
	var mhGroupNames []string
	for _, rawG := range mh["proxy-groups"].([]any) {
		mhGroupNames = append(mhGroupNames, rawG.(map[string]any)["name"].(string))
	}
	wantMHGroups := []string{
		"🚀 节点选择", "⚡ 自动选择", "🛡️ 稳定 TCP", "🚄 高速吞吐", "☁️ CDN 优选", "🔄 故障转移",
		"🤖 AI 服务", "🎬 Netflix", "🏰 Disney+", "📹 YouTube", "🎬 流媒体", "✈️ Telegram", "🎮 游戏平台",
		"🎯 国内直连", "🐟 漏网之鱼", "🛑 广告拦截",
	}
	if !slices.Equal(mhGroupNames, wantMHGroups) {
		t.Errorf("mihomo full proxy-groups = %v, want %v", mhGroupNames, wantMHGroups)
	}

	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox full: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)
	var sbGroupTags []string
	for _, item := range sbDoc["outbounds"].([]any) {
		m := item.(map[string]any)
		typ := m["type"].(string)
		if typ == "selector" || typ == "urltest" || typ == "direct" {
			sbGroupTags = append(sbGroupTags, m["tag"].(string))
		}
	}
	wantSBGroups := []string{
		"🚀 节点选择", "⚡ 自动选择", "🛡️ 稳定 TCP", "🚄 高速吞吐", "☁️ CDN 优选",
		"🤖 AI 服务", "🎬 Netflix", "🏰 Disney+", "📹 YouTube", "🎬 流媒体", "✈️ Telegram", "🎮 游戏平台",
		"🐟 漏网之鱼", "🎯 国内直连",
	}
	if !slices.Equal(sbGroupTags, wantSBGroups) {
		t.Errorf("sing-box full group/direct tags = %v, want %v", sbGroupTags, wantSBGroups)
	}
}

func TestClientFinalGroupAndOnDemandRejectGroup(t *testing.T) {
	cases := []struct {
		name               string
		finalPolicy        string
		blockAds           bool
		customRules        []state.CustomRule
		noNodes            bool
		wantSBFinalDefault string
		wantMHFinalHead    []string
		wantMHRejectGroup  bool
	}{
		{
			name:               "proxy_no_ads_no_reject_rule",
			finalPolicy:        "proxy",
			blockAds:           false,
			wantSBFinalDefault: ClientGroupProxy,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  false,
		},
		{
			name:               "direct_no_ads_no_reject_rule",
			finalPolicy:        "direct",
			blockAds:           false,
			wantSBFinalDefault: ClientGroupDirect,
			wantMHFinalHead:    []string{ClientGroupDirect, ClientGroupProxy},
			wantMHRejectGroup:  false,
		},
		{
			name:               "proxy_with_block_ads",
			finalPolicy:        "proxy",
			blockAds:           true,
			wantSBFinalDefault: ClientGroupProxy,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  true,
		},
		{
			name:        "direct_with_custom_reject_rule",
			finalPolicy: "direct",
			blockAds:    false,
			customRules: []state.CustomRule{
				{ID: "r1", Name: "ban-tracker", Scope: "client", Outbound: "reject", Domains: []string{"tracker.example"}, Enabled: true},
			},
			wantSBFinalDefault: ClientGroupDirect,
			wantMHFinalHead:    []string{ClientGroupDirect, ClientGroupProxy},
			wantMHRejectGroup:  true,
		},
		{
			name:        "proxy_with_custom_block_rule",
			finalPolicy: "proxy",
			blockAds:    false,
			customRules: []state.CustomRule{
				{ID: "r2", Name: "ban-spam", Scope: "both", Outbound: "block", Domains: []string{"spam.example"}, Enabled: true},
			},
			wantSBFinalDefault: ClientGroupProxy,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  true,
		},
		{
			name:        "disabled_custom_reject_does_not_emit_group",
			finalPolicy: "proxy",
			blockAds:    false,
			customRules: []state.CustomRule{
				{ID: "r3", Name: "off-ban", Scope: "client", Outbound: "reject", Domains: []string{"off.example"}, Enabled: false},
			},
			wantSBFinalDefault: ClientGroupProxy,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  false,
		},
		{
			name:        "server_only_reject_does_not_emit_client_group",
			finalPolicy: "proxy",
			blockAds:    false,
			customRules: []state.CustomRule{
				{ID: "r4", Name: "srv-ban", Scope: "server", Outbound: "block", Domains: []string{"srv.example"}, Enabled: true},
			},
			wantSBFinalDefault: ClientGroupProxy,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  false,
		},
		{
			name:               "proxy_without_nodes_falls_back_to_direct",
			finalPolicy:        "proxy",
			blockAds:           false,
			noNodes:            true,
			wantSBFinalDefault: ClientGroupDirect,
			wantMHFinalHead:    []string{ClientGroupProxy, ClientGroupDirect},
			wantMHRejectGroup:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := makeFullClientTestState(t)
			st.Routing.ClientProfile.FinalPolicy = tc.finalPolicy
			st.Routing.ClientProfile.BlockAds = tc.blockAds
			st.Routing.CustomRules = tc.customRules

			opts := ClientRenderOptions{}
			if tc.noNodes {
				opts.Protocols = []string{"nonexistent"}
			}

			sbRaw, err := RenderClientSingBox(st, opts)
			if err != nil {
				t.Fatalf("RenderClientSingBox: %v", err)
			}
			if strings.Contains(string(sbRaw), "全球直连") {
				t.Fatalf("sing-box output must not contain legacy label 全球直连")
			}
			sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)
			route := sbDoc["route"].(map[string]any)
			if route["final"] != ClientGroupFinal {
				t.Errorf("sing-box route.final = %v, want %q", route["final"], ClientGroupFinal)
			}
			sbByTag := map[string]map[string]any{}
			for _, item := range sbDoc["outbounds"].([]any) {
				m := item.(map[string]any)
				if m["type"] == "block" {
					t.Fatalf("sing-box must not emit removed block outbound: %+v", m)
				}
				sbByTag[m["tag"].(string)] = m
			}
			finalSB, ok := sbByTag[ClientGroupFinal]
			if !ok {
				t.Fatalf("missing sing-box outbound %q", ClientGroupFinal)
			}
			if finalSB["type"] != "selector" || finalSB["default"] != tc.wantSBFinalDefault {
				t.Errorf("sing-box %s = %+v, want selector with default %q", ClientGroupFinal, finalSB, tc.wantSBFinalDefault)
			}
			sbFinalMembers := make([]string, 0, len(finalSB["outbounds"].([]any)))
			for _, m := range finalSB["outbounds"].([]any) {
				sbFinalMembers = append(sbFinalMembers, m.(string))
			}
			if !slices.Contains(sbFinalMembers, ClientGroupDirect) {
				t.Errorf("sing-box %s members missing %q: %v", ClientGroupFinal, ClientGroupDirect, sbFinalMembers)
			}
			if _, ok := sbByTag[ClientGroupDirect]; !ok {
				t.Errorf("missing sing-box direct outbound %q", ClientGroupDirect)
			}

			mhRaw, err := RenderClientMihomo(st, opts)
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			if strings.Contains(string(mhRaw), "全球直连") {
				t.Fatalf("mihomo output must not contain legacy label 全球直连")
			}
			var mh map[string]any
			if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal mihomo: %v", err)
			}
			assertMihomoNoDanglingRefs(t, mh)
			mhRulesAny := mh["rules"].([]any)
			lastRule := mhRulesAny[len(mhRulesAny)-1].(string)
			if lastRule != "MATCH,"+ClientGroupFinal {
				t.Errorf("mihomo last rule = %q, want %q", lastRule, "MATCH,"+ClientGroupFinal)
			}
			mhGroups := map[string][]string{}
			for _, rawG := range mh["proxy-groups"].([]any) {
				gm := rawG.(map[string]any)
				var members []string
				for _, m := range gm["proxies"].([]any) {
					members = append(members, m.(string))
				}
				mhGroups[gm["name"].(string)] = members
			}
			finalMH, ok := mhGroups[ClientGroupFinal]
			if !ok {
				t.Fatalf("missing mihomo proxy group %q", ClientGroupFinal)
			}
			if len(finalMH) < 2 || !slices.Equal(finalMH[:2], tc.wantMHFinalHead) {
				t.Errorf("mihomo %s head = %v, want %v", ClientGroupFinal, finalMH, tc.wantMHFinalHead)
			}
			seen := map[string]bool{}
			for _, member := range finalMH {
				if seen[member] {
					t.Errorf("mihomo %s contains duplicate member %q: %v", ClientGroupFinal, member, finalMH)
				}
				seen[member] = true
			}
			_, hasRejectGroup := mhGroups[ClientGroupReject]
			if hasRejectGroup != tc.wantMHRejectGroup {
				t.Errorf("mihomo has %q = %v, want %v (groups=%v)", ClientGroupReject, hasRejectGroup, tc.wantMHRejectGroup, mhGroups)
			}
			if tc.wantMHRejectGroup && !slices.Equal(mhGroups[ClientGroupReject], []string{"REJECT", "DIRECT"}) {
				t.Errorf("mihomo %s members = %v, want [REJECT DIRECT]", ClientGroupReject, mhGroups[ClientGroupReject])
			}
		})
	}
}

func TestManagedCertPublicCAZeroPinningAndSNIDerivation(t *testing.T) {
	const wantSNI = "oracle-micro1.llz.asia"
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "203.0.113.55"
	st.Server.HostnameTag = "ora1"
	st.Certificates.SelfSigned.SHA256 = strings.Repeat("aa", 32)
	st.Certificates.SelfSigned.PubKeySHA256 = testSelfPin
	st.Certificates.SelfSigned.SNI = "www.bing.com"
	st.Certificates.Managed = []state.ManagedCert{
		{
			Tag:          "le-wildcard",
			SourceType:   "s3",
			Mode:         "copy",
			Domain:       wantSNI,
			CAIssued:     true,
			SHA256:       strings.Repeat("ee", 32),
			PubKeySHA256: testManagedPin,
		},
		{
			Tag:          "self-managed",
			SourceType:   "local",
			Mode:         "copy",
			Domain:       "self.local",
			CAIssued:     false,
			SHA256:       strings.Repeat("bb", 32),
			PubKeySHA256: testManagedPin,
		},
	}
	// 全协议绑定公信 CA 托管证书（含 Hysteria2 / AnyTLS / TUIC-v5 / Naive / VMess-WS TLS / VLESS-HTTPUpgrade+ECH）。
	st.Protocols.Hysteria2.Enabled = true
	st.Protocols.Hysteria2.CertRef = "le-wildcard"
	st.Protocols.Hysteria2.Obfs.Type = ""
	st.Protocols.AnyTLS.Enabled = true
	st.Protocols.AnyTLS.CertRef = "le-wildcard"
	st.Protocols.TUICv5.Enabled = true
	st.Protocols.TUICv5.CertRef = "le-wildcard"
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "le-wildcard"
	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = "le-wildcard"
	st.Protocols.VMessWS.CDNHost = ""
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "le-wildcard"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CDNHost = ""

	// 1. sing-box JSON：全部节点含 server_name = oracle-micro1.llz.asia，严禁出现 certificate_public_key_sha256。
	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)
	checkedSB := map[string]bool{}
	for _, item := range sbDoc["outbounds"].([]any) {
		ob := item.(map[string]any)
		typ := ob["type"].(string)
		switch typ {
		case "hysteria2", "anytls", "tuic", "naive", "vmess":
			tlsObj := ob["tls"].(map[string]any)
			if tlsObj["server_name"] != wantSNI {
				t.Errorf("sing-box %s server_name = %v, want %q", typ, tlsObj["server_name"], wantSNI)
			}
			if _, hasPin := tlsObj["certificate_public_key_sha256"]; hasPin {
				t.Errorf("sing-box %s must omit certificate_public_key_sha256 for CA cert", typ)
			}
			checkedSB[typ] = true
		case "vless":
			if tr, ok := ob["transport"].(map[string]any); ok && tr["type"] == "httpupgrade" {
				tlsObj := ob["tls"].(map[string]any)
				if tlsObj["server_name"] != wantSNI {
					t.Errorf("sing-box vless-hu server_name = %v, want %q", tlsObj["server_name"], wantSNI)
				}
				if _, hasPin := tlsObj["certificate_public_key_sha256"]; hasPin {
					t.Errorf("sing-box vless-hu must omit certificate_public_key_sha256 for CA cert")
				}
				if ech, ok := tlsObj["ech"].(map[string]any); !ok {
					t.Errorf("sing-box vless-hu tls.ech missing: %+v", tlsObj)
				} else {
					if ech["query_server_name"] != wantSNI {
						t.Errorf("sing-box vless-hu ech.query_server_name = %v, want %q", ech["query_server_name"], wantSNI)
					}
					if _, hasCfg := ech["config"]; hasCfg {
						t.Errorf("sing-box vless-hu must omit ech.config when ECHConfig is empty: %+v", ech)
					}
				}
				checkedSB["vless_hu"] = true
			}
		}
	}
	for _, k := range []string{"hysteria2", "anytls", "tuic", "naive", "vmess", "vless_hu"} {
		if !checkedSB[k] {
			t.Errorf("missing expected sing-box outbound check for %s", k)
		}
	}

	// 2. Mihomo YAML：全部支持节点含正确 sni / servername，严禁出现 fingerprint。
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	checkedMH := map[string]bool{}
	for _, rawP := range mh["proxies"].([]any) {
		p := rawP.(map[string]any)
		typ := p["type"].(string)
		switch typ {
		case "hysteria2", "anytls", "tuic", "naive":
			if p["sni"] != wantSNI {
				t.Errorf("mihomo %s sni = %v, want %q", typ, p["sni"], wantSNI)
			}
			if _, hasFP := p["fingerprint"]; hasFP {
				t.Errorf("mihomo %s must omit fingerprint for CA cert", typ)
			}
			checkedMH[typ] = true
		case "vmess":
			if p["servername"] != wantSNI {
				t.Errorf("mihomo vmess servername = %v, want %q", p["servername"], wantSNI)
			}
			if _, hasFP := p["fingerprint"]; hasFP {
				t.Errorf("mihomo vmess must omit fingerprint for CA cert")
			}
			checkedMH["vmess"] = true
		case "vless":
			if name, _ := p["name"].(string); strings.Contains(name, "vless-hu-ech") {
				if p["servername"] != wantSNI {
					t.Errorf("mihomo vless-hu servername = %v, want %q", p["servername"], wantSNI)
				}
				if _, hasFP := p["fingerprint"]; hasFP {
					t.Errorf("mihomo vless-hu must omit fingerprint for CA cert")
				}
				checkedMH["vless_hu"] = true
			}
		}
	}
	for _, k := range []string{"hysteria2", "anytls", "tuic", "naive", "vmess", "vless_hu"} {
		if !checkedMH[k] {
			t.Errorf("missing expected mihomo proxy check for %s", k)
		}
	}

	// 3. 分享 URI：含 oracle-micro1.llz.asia SNI 且无 pinSHA256。
	links, err := RenderShareLinks(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderShareLinks: %v", err)
	}
	var sawHy2, sawAnyTLS, sawTUIC, sawNaive, sawVlessHU bool
	for _, l := range links {
		switch {
		case strings.HasPrefix(l, "hysteria2://"):
			sawHy2 = true
			if !strings.Contains(l, "sni="+wantSNI) || strings.Contains(l, "pinSHA256=") {
				t.Errorf("hysteria2 URI unexpected: %s", l)
			}
		case strings.HasPrefix(l, "anytls://"):
			sawAnyTLS = true
			if !strings.Contains(l, "sni="+wantSNI) || strings.Contains(l, "pinSHA256=") {
				t.Errorf("anytls URI unexpected: %s", l)
			}
		case strings.HasPrefix(l, "tuic://"):
			sawTUIC = true
			if !strings.Contains(l, "sni="+wantSNI) {
				t.Errorf("tuic URI unexpected: %s", l)
			}
		case strings.HasPrefix(l, "naive+quic://") || strings.HasPrefix(l, "naive+https://"):
			sawNaive = true
			if !strings.Contains(l, wantSNI) {
				t.Errorf("naive URI unexpected: %s", l)
			}
		case strings.HasPrefix(l, "vless://") && strings.Contains(l, "type=httpupgrade"):
			sawVlessHU = true
			if !strings.Contains(l, "sni="+wantSNI) || strings.Contains(l, "pinSHA256=") {
				t.Errorf("vless-hu URI unexpected: %s", l)
			}
		}
	}
	if !sawHy2 || !sawAnyTLS || !sawTUIC || !sawNaive || !sawVlessHU {
		t.Fatalf("missing expected share URIs: hy2=%v anytls=%v tuic=%v naive=%v vlessHU=%v", sawHy2, sawAnyTLS, sawTUIC, sawNaive, sawVlessHU)
	}

	// 4. 自签托管证书与内置 self_signed 必须继续保留指纹钉扎。
	sni, sha, pin := resolveClientCertInfo(st, "self-managed")
	if sni != "self.local" || sha != strings.Repeat("bb", 32) || pin != testManagedPin {
		t.Errorf("self-managed cert must keep pins, got sni=%q sha=%q pin=%q", sni, sha, pin)
	}
	sni, sha, pin = resolveClientCertInfo(st, "self_signed")
	if sni != "www.bing.com" || sha != strings.Repeat("aa", 32) || pin != testSelfPin {
		t.Errorf("self_signed cert must keep pins, got sni=%q sha=%q pin=%q", sni, sha, pin)
	}

	// 5. resolveClientCertInfo 必须为纯函数：即使磁盘证书路径不存在且设置 PublicURL，也严格仅读取 state.json 字段。
	nonExistentPath := filepath.Join(t.TempDir(), "does-not-exist.pem")
	st.Certificates.SelfSigned.CertPath = nonExistentPath
	st.Certificates.Managed = append(st.Certificates.Managed,
		state.ManagedCert{
			Tag:          "pure-ca",
			SourceType:   "s3",
			Mode:         "copy",
			CertPath:     nonExistentPath,
			Domain:       "oracle-micro1.llz.asia",
			CAIssued:     true,
			SHA256:       strings.Repeat("ff", 32),
			PubKeySHA256: testManagedPin,
		},
		state.ManagedCert{
			Tag:          "ca-missing-domain",
			SourceType:   "s3",
			Mode:         "copy",
			CertPath:     nonExistentPath,
			Domain:       "",
			CAIssued:     true,
			SHA256:       strings.Repeat("ee", 32),
			PubKeySHA256: testManagedPin,
		},
	)
	st.Subscription.Server.PublicURL = "https://other.llz.asia:46282"

	sni, sha, pin = resolveClientCertInfo(st, "pure-ca")
	if sni != wantSNI || sha != "" || pin != "" {
		t.Errorf("pure-ca without disk file = (%q, %q, %q), want (%q, \"\", \"\")", sni, sha, pin, wantSNI)
	}
	sni, sha, pin = resolveClientCertInfo(st, "self_signed")
	if sni != "www.bing.com" || sha != strings.Repeat("aa", 32) || pin != testSelfPin {
		t.Errorf("self_signed without disk file = (%q, %q, %q), want state pin", sni, sha, pin)
	}
	// 缺少 Domain 时绝不从 PublicURL 猜测 SNI，亦不读取磁盘文件。
	sni, sha, pin = resolveClientCertInfo(st, "ca-missing-domain")
	if sni != "" || sha != strings.Repeat("ee", 32) || pin != testManagedPin {
		t.Errorf("ca-missing-domain must not guess SNI from PublicURL, got (%q, %q, %q)", sni, sha, pin)
	}
}

func TestResolveCDNAddressesEmptyAndMulti(t *testing.T) {
	if got := resolveCDNAddresses(nil, ""); got != nil {
		t.Fatalf("empty list without fallback = %v, want nil", got)
	}
	if got := resolveCDNAddresses([]string{" ", ""}, "cloudflare-ech.com"); len(got) != 1 || got[0] != "cloudflare-ech.com" {
		t.Fatalf("blank list with fallback = %v, want [cloudflare-ech.com]", got)
	}
	if got := resolveCDNAddresses([]string{"a.example.com", "b.example.com", "a.example.com"}, "fallback.com"); len(got) != 2 || got[0] != "a.example.com" || got[1] != "b.example.com" {
		t.Fatalf("multi list dedup = %v, want [a.example.com b.example.com]", got)
	}
}

func TestRenderClientMihomoNaiveProxy(t *testing.T) {
	newState := func(t *testing.T) *state.State {
		t.Helper()
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Server.IPv4 = "203.0.113.10"
		st.Server.IPv6 = "2001:db8::10"
		st.Server.OutputIPMode = "v4"
		st.Server.HostnameTag = "hk01"
		st.Certificates.Providers = []state.CertProvider{
			{Tag: "acme-naive", Type: "acme", Domains: []string{"naive.example.com"}, KeyType: "ecdsa-p256", Challenge: "http01"},
		}
		st.Protocols.Naive.Enabled = true
		st.Protocols.Naive.Port = 48443
		st.Protocols.Naive.Username = "alice"
		st.Protocols.Naive.Password = "secret-pass"
		st.Protocols.Naive.CertRef = "acme-naive"
		return st
	}

	groupMembers := func(t *testing.T, mh map[string]any, name string) []string {
		t.Helper()
		for _, rawG := range mh["proxy-groups"].([]any) {
			g := rawG.(map[string]any)
			if g["name"] == name {
				rawList := g["proxies"].([]any)
				out := make([]string, len(rawList))
				for i, item := range rawList {
					out[i] = item.(string)
				}
				return out
			}
		}
		t.Fatalf("missing proxy group %q", name)
		return nil
	}

	tests := []struct {
		name         string
		setup        func(st *state.State)
		opts         ClientRenderOptions
		wantProtocol string
		wantNames    []string
		wantDual     bool
	}{
		{
			name: "quic enabled single stack",
			setup: func(st *state.State) {
				st.Protocols.Naive.QUIC = true
			},
			wantProtocol: "quic",
			wantNames:    []string{"hk01-naive"},
		},
		{
			name: "https single stack",
			setup: func(st *state.State) {
				st.Protocols.Naive.QUIC = false
			},
			wantProtocol: "https",
			wantNames:    []string{"hk01-naive"},
		},
		{
			name: "dual stack split v4 and v6",
			setup: func(st *state.State) {
				st.Server.OutputIPMode = "both"
				st.Protocols.Naive.QUIC = true
			},
			wantProtocol: "quic",
			wantNames:    []string{"hk01-naive-v4", "hk01-naive-v6"},
			wantDual:     true,
		},
		{
			name: "protocol filter only naive",
			setup: func(st *state.State) {
				st.Protocols.Naive.QUIC = false
			},
			opts:         ClientRenderOptions{Protocols: []string{"naive"}},
			wantProtocol: "https",
			wantNames:    []string{"hk01-naive"},
		},
		{
			name: "disabled emits no naive proxy",
			setup: func(st *state.State) {
				st.Protocols.Naive.Enabled = false
			},
			wantNames: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := newState(t)
			tc.setup(st)

			raw, err := RenderClientMihomo(st, tc.opts)
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			var mh map[string]any
			if err := yaml.Unmarshal(raw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal: %v\n%s", err, string(raw))
			}
			assertMihomoNoDanglingRefs(t, mh)

			var proxies []map[string]any
			if rawList, ok := mh["proxies"].([]any); ok {
				for _, item := range rawList {
					proxies = append(proxies, item.(map[string]any))
				}
			}

			var naiveProxies []map[string]any
			for _, p := range proxies {
				if p["type"] == "naive" {
					naiveProxies = append(naiveProxies, p)
				}
			}

			if len(tc.opts.Protocols) == 1 && tc.opts.Protocols[0] == "naive" && len(proxies) != len(naiveProxies) {
				t.Fatalf("protocol filter naive emitted non-naive proxies: %+v", proxies)
			}
			if len(naiveProxies) != len(tc.wantNames) {
				t.Fatalf("naive proxy count = %d, want %d (proxies=%+v)", len(naiveProxies), len(tc.wantNames), naiveProxies)
			}
			if len(tc.wantNames) == 0 {
				return
			}

			gotNames := make([]string, 0, len(naiveProxies))
			for _, p := range naiveProxies {
				name, _ := p["name"].(string)
				gotNames = append(gotNames, name)
				if p["port"] != 48443 {
					t.Errorf("%s port = %v, want 48443", name, p["port"])
				}
				if p["username"] != "alice" || p["password"] != "secret-pass" {
					t.Errorf("%s unexpected credentials: %+v", name, p)
				}
				if p["protocol"] != tc.wantProtocol {
					t.Errorf("%s protocol = %v, want %q", name, p["protocol"], tc.wantProtocol)
				}
				if p["udp"] != true {
					t.Errorf("%s udp = %v, want true", name, p["udp"])
				}
				if p["udp-over-tcp"] != true {
					t.Errorf("%s udp-over-tcp = %v, want true", name, p["udp-over-tcp"])
				}
				if p["udp-over-tcp-version"] != 2 {
					t.Errorf("%s udp-over-tcp-version = %v, want 2", name, p["udp-over-tcp-version"])
				}
				if p["sni"] != "naive.example.com" {
					t.Errorf("%s sni = %v, want naive.example.com", name, p["sni"])
				}
				if _, hasFP := p["fingerprint"]; hasFP {
					t.Errorf("%s must omit fingerprint", name)
				}
				if _, hasQuicBool := p["quic"]; hasQuicBool {
					t.Errorf("%s must not emit non-standard boolean quic field", name)
				}
				if strings.HasSuffix(name, "-v4") && p["server"] != "203.0.113.10" {
					t.Errorf("%s server = %v, want 203.0.113.10", name, p["server"])
				}
				if strings.HasSuffix(name, "-v6") && p["server"] != "2001:db8::10" {
					t.Errorf("%s server = %v, want 2001:db8::10", name, p["server"])
				}
			}
			if !slices.Equal(gotNames, tc.wantNames) {
				t.Fatalf("naive names = %v, want %v", gotNames, tc.wantNames)
			}

			if tc.wantDual {
				v4Group := groupMembers(t, mh, ClientGroupAutoV4)
				v6Group := groupMembers(t, mh, ClientGroupAutoV6)
				fbGroup := groupMembers(t, mh, ClientGroupFallback)
				proxyGroup := groupMembers(t, mh, ClientGroupProxy)
				if !slices.Contains(v4Group, "hk01-naive-v4") || slices.Contains(v4Group, "hk01-naive-v6") {
					t.Errorf("%s unexpected members: %v", ClientGroupAutoV4, v4Group)
				}
				if !slices.Contains(v6Group, "hk01-naive-v6") || slices.Contains(v6Group, "hk01-naive-v4") {
					t.Errorf("%s unexpected members: %v", ClientGroupAutoV6, v6Group)
				}
				for _, name := range tc.wantNames {
					if !slices.Contains(fbGroup, name) {
						t.Errorf("%s missing %q: %v", ClientGroupFallback, name, fbGroup)
					}
					if !slices.Contains(proxyGroup, name) {
						t.Errorf("%s missing %q: %v", ClientGroupProxy, name, proxyGroup)
					}
				}
			}
		})
	}
}

func TestRenderClientMihomoShadowTLSSS2022UoT(t *testing.T) {
	st := makeFullClientTestState(t)
	st.Protocols.ShadowTLSSS2022.Enabled = true

	raw, err := RenderClientMihomo(st, ClientRenderOptions{Protocols: []string{"shadowtls_ss2022"}})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(raw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	assertMihomoNoDanglingRefs(t, mh)

	proxies, _ := mh["proxies"].([]any)
	if len(proxies) != 1 {
		t.Fatalf("expected 1 shadowtls_ss2022 proxy, got %d (%+v)", len(proxies), proxies)
	}
	p := proxies[0].(map[string]any)
	if p["type"] != "ss" || p["plugin"] != "shadow-tls" {
		t.Fatalf("unexpected proxy type/plugin: %+v", p)
	}
	if p["udp"] != true {
		t.Errorf("shadowtls_ss2022 udp = %v, want true", p["udp"])
	}
	if p["udp-over-tcp"] != true {
		t.Errorf("shadowtls_ss2022 udp-over-tcp = %v, want true", p["udp-over-tcp"])
	}
	if p["udp-over-tcp-version"] != 2 {
		t.Errorf("shadowtls_ss2022 udp-over-tcp-version = %v, want 2", p["udp-over-tcp-version"])
	}
}

func TestRenderClientMihomoFakeIPRangeSnifferAndPerRenderIPv6(t *testing.T) {
	st := makeFullClientTestState(t)
	st.Routing.ClientProfile.BlockAds = true
	ipv6True := true
	ipv6False := false

	// 1. 默认状态（client_ipv6=true）：校验 Mihomo fake-ip-range 为合法主机地址 198.18.0.1/16，且启用零 MMDB sniffer。
	st.Server.ClientIPv6 = state.ClientIPv6True
	mhDefaultRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo default: %v", err)
	}
	var mhDefault map[string]any
	if err := yaml.Unmarshal(mhDefaultRaw, &mhDefault); err != nil {
		t.Fatalf("yaml.Unmarshal default: %v", err)
	}
	assertMihomoNoDanglingRefs(t, mhDefault)

	if mhDefault["ipv6"] != true {
		t.Errorf("default mihomo ipv6 = %v, want true", mhDefault["ipv6"])
	}
	dnsDefault := mhDefault["dns"].(map[string]any)
	if dnsDefault["ipv6"] != true {
		t.Errorf("default mihomo dns.ipv6 = %v, want true", dnsDefault["ipv6"])
	}
	if dnsDefault["fake-ip-range"] != "198.18.0.1/16" {
		t.Errorf("mihomo dns.fake-ip-range = %v, want 198.18.0.1/16", dnsDefault["fake-ip-range"])
	}

	sniffer, ok := mhDefault["sniffer"].(map[string]any)
	if !ok {
		t.Fatalf("mihomo sniffer missing: %+v", mhDefault)
	}
	for _, k := range []string{"enable", "force-dns-mapping", "parse-pure-ip", "override-destination"} {
		if sniffer[k] != true {
			t.Errorf("mihomo sniffer.%s = %v, want true", k, sniffer[k])
		}
	}
	sniffProto, ok := sniffer["sniff"].(map[string]any)
	if !ok {
		t.Fatalf("mihomo sniffer.sniff missing: %+v", sniffer)
	}
	for _, proto := range []string{"HTTP", "TLS", "QUIC"} {
		if _, exists := sniffProto[proto]; !exists {
			t.Errorf("mihomo sniffer.sniff missing %s: %+v", proto, sniffProto)
		}
	}
	skipDstAny, ok := sniffer["skip-dst-address"].([]any)
	if !ok || len(skipDstAny) == 0 {
		t.Fatalf("mihomo sniffer.skip-dst-address missing or empty: %+v", sniffer)
	}
	for _, rawCIDR := range skipDstAny {
		s := rawCIDR.(string)
		if strings.HasPrefix(strings.ToLower(s), "geoip:") {
			t.Errorf("mihomo sniffer.skip-dst-address must not depend on geoip MMDB: %q", s)
		}
		if _, err := netip.ParsePrefix(s); err != nil {
			t.Errorf("invalid sniffer.skip-dst-address CIDR %q: %v", s, err)
		}
	}

	// 2. 单次渲染覆写 ClientIPv6=false（不修改 state.Server.ClientIPv6）。
	mhOverrideOffRaw, err := RenderClientMihomo(st, ClientRenderOptions{ClientIPv6: &ipv6False})
	if err != nil {
		t.Fatalf("RenderClientMihomo override off: %v", err)
	}
	var mhOff map[string]any
	if err := yaml.Unmarshal(mhOverrideOffRaw, &mhOff); err != nil {
		t.Fatalf("yaml.Unmarshal override off: %v", err)
	}
	if mhOff["ipv6"] != false || mhOff["dns"].(map[string]any)["ipv6"] != false {
		t.Errorf("mihomo ClientIPv6=false override failed: ipv6=%v dns.ipv6=%v", mhOff["ipv6"], mhOff["dns"].(map[string]any)["ipv6"])
	}
	if st.Server.ClientIPv6 != state.ClientIPv6True {
		t.Errorf("ClientRenderOptions.ClientIPv6 must not mutate state.Server.ClientIPv6")
	}

	// 2b. 校验纯 IPv4 Mihomo 在 RULE-SET,cnip 正前方注入国内裸 IPv6 快失败防黑洞规则，而双栈与无 cnip 的 none 预设不注入。
	findRuleIndex := func(rulesAny []any, target string) int {
		for i, item := range rulesAny {
			if s, ok := item.(string); ok && s == target {
				return i
			}
		}
		return -1
	}
	defaultRules := mhDefault["rules"].([]any)
	if idx := findRuleIndex(defaultRules, mihomoIPv4OnlyDirectCNIPv6GuardRule); idx >= 0 {
		t.Errorf("dual-stack mihomo must not emit IPv4-only CN IPv6 guard rule, found at %d", idx)
	}
	offRules := mhOff["rules"].([]any)
	guardIdx := findRuleIndex(offRules, mihomoIPv4OnlyDirectCNIPv6GuardRule)
	cnipIdx := findRuleIndex(offRules, "RULE-SET,cnip,"+ClientGroupDirect)
	if guardIdx < 0 || cnipIdx < 0 || guardIdx != cnipIdx-1 {
		t.Errorf("IPv4-only mihomo must place CN IPv6 guard rule immediately before RULE-SET,cnip: guard=%d cnip=%d rules=%+v", guardIdx, cnipIdx, offRules)
	}
	stMinimal := makeFullClientTestState(t)
	stMinimal.Routing.ClientProfile.Preset = routing.PresetMinimal
	mhMinOffRaw, err := RenderClientMihomo(stMinimal, ClientRenderOptions{ClientIPv6: &ipv6False})
	if err != nil {
		t.Fatalf("RenderClientMihomo minimal preset off: %v", err)
	}
	var mhMinOff map[string]any
	if err := yaml.Unmarshal(mhMinOffRaw, &mhMinOff); err != nil {
		t.Fatalf("yaml.Unmarshal minimal preset off: %v", err)
	}
	minOffRules := mhMinOff["rules"].([]any)
	minGuardIdx := findRuleIndex(minOffRules, mihomoIPv4OnlyDirectCNIPv6GuardRule)
	minCNIPIdx := findRuleIndex(minOffRules, "RULE-SET,cnip,"+ClientGroupDirect)
	if minGuardIdx < 0 || minCNIPIdx < 0 || minGuardIdx != minCNIPIdx-1 {
		t.Errorf("minimal preset IPv4-only mihomo must place CN IPv6 guard rule immediately before RULE-SET,cnip: guard=%d cnip=%d", minGuardIdx, minCNIPIdx)
	}
	noCNIPRules := buildMihomoRules([]routing.RuleSpec{
		{RuleSets: []string{"private"}, Outbound: routing.OutboundDirect},
		{RuleSets: []string{"cnip"}, Outbound: routing.OutboundProxy},
		{Final: true, Outbound: routing.OutboundProxy},
	}, false)
	for _, r := range noCNIPRules {
		if r == mihomoIPv4OnlyDirectCNIPv6GuardRule {
			t.Errorf("non-direct cnip must not emit CN IPv6 guard rule: %+v", noCNIPRules)
		}
	}

	// 3. sing-box 单次渲染覆写 ClientIPv6=false：校验 TUN 仅 IPv4、fakeip 无 inet6_range、且在 private/ads 之后阻断 AAAA。
	sbOffRaw, err := RenderClientSingBox(st, ClientRenderOptions{ClientIPv6: &ipv6False})
	if err != nil {
		t.Fatalf("RenderClientSingBox override off: %v", err)
	}
	sbOff := assertClientSingBoxZeroDeprecation(t, sbOffRaw)
	for _, item := range sbOff["inbounds"].([]any) {
		m := item.(map[string]any)
		if m["type"] == "tun" {
			addrs := m["address"].([]any)
			if len(addrs) != 1 || addrs[0] != "172.19.0.1/30" {
				t.Errorf("sing-box TUN address with ClientIPv6=false override = %+v, want [172.19.0.1/30]", addrs)
			}
		}
	}
	dnsOffRules := sbOff["dns"].(map[string]any)["rules"].([]any)
	idxPrivate, idxAds, idxAAAA, idxFakeIPFilter := -1, -1, -1, -1
	for i, item := range dnsOffRules {
		m := item.(map[string]any)
		rs, _ := m["rule_set"].([]any)
		if len(rs) == 1 && rs[0] == "private" {
			idxPrivate = i
		}
		if len(rs) == 1 && rs[0] == "ads" {
			idxAds = i
		}
		if len(rs) == 1 && rs[0] == ClientFakeIPRulesetTag {
			idxFakeIPFilter = i
		}
		if m["action"] == "predefined" && m["rcode"] == "NOERROR" {
			qts, _ := m["query_type"].([]any)
			if len(qts) == 1 && qts[0] == "AAAA" {
				idxAAAA = i
			}
		}
	}
	if !(idxPrivate >= 0 && idxAds > idxPrivate && idxAAAA > idxAds && idxFakeIPFilter > idxAAAA) {
		t.Errorf("sing-box IPv4-only AAAA predefined rule ordering invalid: private=%d ads=%d aaaa=%d fakeipFilter=%d rules=%+v",
			idxPrivate, idxAds, idxAAAA, idxFakeIPFilter, dnsOffRules)
	}

	// 4. 反向覆写：state.Server.ClientIPv6=false 时通过 opts.ClientIPv6=true 恢复双栈，且不再输出 AAAA 阻断规则。
	st.Server.ClientIPv6 = state.ClientIPv6False
	sbOnRaw, err := RenderClientSingBox(st, ClientRenderOptions{ClientIPv6: &ipv6True})
	if err != nil {
		t.Fatalf("RenderClientSingBox override on: %v", err)
	}
	sbOn := assertClientSingBoxZeroDeprecation(t, sbOnRaw)
	for _, item := range sbOn["dns"].(map[string]any)["rules"].([]any) {
		m := item.(map[string]any)
		if m["action"] == "predefined" {
			t.Errorf("sing-box with ClientIPv6=true must not emit AAAA predefined block rule: %+v", m)
		}
	}
	mhOnRaw, err := RenderClientMihomo(st, ClientRenderOptions{ClientIPv6: &ipv6True})
	if err != nil {
		t.Fatalf("RenderClientMihomo override on: %v", err)
	}
	var mhOn map[string]any
	if err := yaml.Unmarshal(mhOnRaw, &mhOn); err != nil {
		t.Fatalf("yaml.Unmarshal override on: %v", err)
	}
	if mhOn["ipv6"] != true || mhOn["dns"].(map[string]any)["ipv6"] != true {
		t.Errorf("mihomo ClientIPv6=true override failed: ipv6=%v dns.ipv6=%v", mhOn["ipv6"], mhOn["dns"].(map[string]any)["ipv6"])
	}
}

func TestClientRemediationFixes(t *testing.T) {
	// 1. resolveHopIntervals rejects invalid/non-positive durations.
	for _, bad := range []string{"", "not-a-duration", "0s", "-5s"} {
		if iv, mx := resolveHopIntervals(bad); iv != "" || mx != "" {
			t.Errorf("resolveHopIntervals(%q) = (%q, %q), want (\"\", \"\")", bad, iv, mx)
		}
	}

	// 2. resolveCloudflaredMultiParams returns ok=false when neither VMessWS nor VLESSHTTPUpgradeECH is enabled.
	stCF, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	stCF.Tunnel.Cloudflared.Enabled = true
	stCF.Tunnel.Cloudflared.Domain = "cf.example.com"
	if _, _, _, _, _, ok := resolveCloudflaredMultiParams(stCF); ok {
		t.Fatal("resolveCloudflaredMultiParams must return ok=false without WS/HTTPUpgrade backend")
	}

	// 3. Sing-box: mixed-in scoped resolve with ipv4_only, eval-local ip_is_private respond,
	// default_domain_resolver strategy ipv4_only, CustomRule.Domains in DNS, CDN omits pin & falls back to CDNHost,
	// naive omits pin.
	st := makeFullClientTestState(t)
	st.Server.ClientIPv6 = state.ClientIPv6False
	st.Server.IPv4 = "203.0.113.10"
	st.Server.IPv6 = "2001:db8::10"
	st.Server.OutputIPMode = "both"
	st.Routing.CustomRules = []state.CustomRule{
		{ID: "cd", Scope: "client", Outbound: "direct", Domains: []string{"lan.corp"}, Enabled: true},
		{ID: "cp", Scope: "both", Outbound: "proxy", Domains: []string{"app.overseas"}, Enabled: true},
	}
	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = "self_signed"
	st.Protocols.VMessWS.CDNHost = "cdn.vmess.example"
	st.Protocols.VMessWS.CDNAddresses = nil
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "self_signed"
	st.Protocols.VLESSHTTPUpgradeECH.CDNHost = "cdn.hu.example"
	st.Protocols.VLESSHTTPUpgradeECH.CDNAddresses = nil
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.ECHConfig = ""
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "self_signed"

	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)

	ddr := sbDoc["route"].(map[string]any)["default_domain_resolver"].(map[string]any)
	if ddr["strategy"] != "ipv4_only" {
		t.Errorf("default_domain_resolver.strategy = %v, want ipv4_only", ddr["strategy"])
	}
	var sawScopedResolve bool
	for _, item := range sbDoc["route"].(map[string]any)["rules"].([]any) {
		m := item.(map[string]any)
		if m["action"] == "resolve" && m["server"] == "dns-local" {
			sawScopedResolve = true
			inb, _ := m["inbound"].([]any)
			if len(inb) != 1 || inb[0] != "mixed-in" || m["strategy"] != "ipv4_only" {
				t.Errorf("pre-cnip resolve rule = %+v, want inbound=[mixed-in] strategy=ipv4_only", m)
			}
		}
	}
	if !sawScopedResolve {
		t.Error("missing scoped pre-cnip resolve rule")
	}

	dnsRules := sbDoc["dns"].(map[string]any)["rules"].([]any)
	var sawEvalPriv, sawCustomDirect, sawCustomProxyFake, sawCustomProxyRemote bool
	for i, item := range dnsRules {
		m := item.(map[string]any)
		if m["tag"] == "eval-local" && i+1 < len(dnsRules) {
			next := dnsRules[i+1].(map[string]any)
			if next["match_response"] == "eval-local" && next["ip_is_private"] == true && next["action"] == "respond" {
				sawEvalPriv = true
			}
		}
		if ds, ok := m["domain_suffix"].([]any); ok {
			if slices.Contains(toStringSliceForTest(ds), "lan.corp") && m["server"] == "dns-local" {
				sawCustomDirect = true
			}
			if slices.Contains(toStringSliceForTest(ds), "app.overseas") && m["server"] == "dns-fakeip" {
				sawCustomProxyFake = true
			}
			if slices.Contains(toStringSliceForTest(ds), "app.overseas") && m["server"] == "dns-remote" {
				sawCustomProxyRemote = true
			}
		}
	}
	if !sawEvalPriv || !sawCustomDirect || !sawCustomProxyFake || !sawCustomProxyRemote {
		t.Errorf("missing DNS rules: evalPriv=%t customDirect=%t customProxyFake=%t customProxyRemote=%t",
			sawEvalPriv, sawCustomDirect, sawCustomProxyFake, sawCustomProxyRemote)
	}

	for _, item := range sbDoc["outbounds"].([]any) {
		m := item.(map[string]any)
		switch m["tag"] {
		case "sg01-vmess-ws":
			if m["server"] != "cdn.vmess.example" {
				t.Errorf("vmess CDNHost fallback server = %v, want cdn.vmess.example", m["server"])
			}
			if _, hasPin := m["tls"].(map[string]any)["certificate_public_key_sha256"]; hasPin {
				t.Error("CDN vmess_ws must omit origin pin")
			}
		case "sg01-vless-hu-ech":
			if m["server"] != "cdn.hu.example" {
				t.Errorf("vless-hu CDNHost fallback server = %v, want cdn.hu.example", m["server"])
			}
			if _, hasPin := m["tls"].(map[string]any)["certificate_public_key_sha256"]; hasPin {
				t.Error("CDN vless_httpupgrade_ech must omit origin pin")
			}
		case "sg01-naive-v4", "sg01-naive-v6":
			if _, hasPin := m["tls"].(map[string]any)["certificate_public_key_sha256"]; hasPin {
				t.Errorf("naive %s must omit origin pin in sing-box", m["tag"])
			}
		}
	}

	// 4. Mihomo: CustomRule.Domains in NameserverPolicy, CDN omits fingerprint & uses CDNHost.
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh map[string]any
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("yaml.Unmarshal mihomo: %v", err)
	}
	policy := mh["dns"].(map[string]any)["nameserver-policy"].(map[string]any)
	if _, ok := policy["+.lan.corp"]; !ok {
		t.Errorf("mihomo nameserver-policy missing +.lan.corp: %+v", policy)
	}
	if _, ok := policy["+.app.overseas"]; !ok {
		t.Errorf("mihomo nameserver-policy missing +.app.overseas: %+v", policy)
	}
	for _, rawP := range mh["proxies"].([]any) {
		p := rawP.(map[string]any)
		switch p["name"] {
		case "sg01-vmess-ws":
			if p["server"] != "cdn.vmess.example" {
				t.Errorf("mihomo vmess server = %v, want cdn.vmess.example", p["server"])
			}
			if _, hasFP := p["fingerprint"]; hasFP {
				t.Error("mihomo CDN vmess_ws must omit fingerprint")
			}
		case "sg01-vless-hu-ech":
			if p["server"] != "cdn.hu.example" {
				t.Errorf("mihomo vless-hu server = %v, want cdn.hu.example", p["server"])
			}
			if _, hasFP := p["fingerprint"]; hasFP {
				t.Error("mihomo CDN vless_httpupgrade_ech must omit fingerprint")
			}
		}
	}

	// 5. Share URIs: vmess no TLS omits sni; naive deduplicates dual-stack & respects ServerAddress;
	// vless_httpupgrade_ech omits ech=1 & omits pin on CDN; shadowtls_ss2022 uses SIP022 + SIP003.
	st.Protocols.VMessWS.TLS = false
	st.Protocols.VMessWS.CDNHost = ""
	st.Protocols.Naive.CertRef = "acme-main"
	st.Protocols.ShadowTLSSS2022.Enabled = true
	st.Protocols.ShadowTLSSS2022.STLSPassword = "p;w=1\\2"
	st.Protocols.ShadowTLSSS2022.SSMethod = "2022-blake3-aes-128-gcm"
	st.Protocols.ShadowTLSSS2022.SSPassword = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))

	links, err := RenderShareLinks(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderShareLinks: %v", err)
	}
	var naiveCount int
	for _, l := range links {
		switch {
		case strings.HasPrefix(l, "vmess://"):
			rawJSON, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(l, "vmess://"))
			if err != nil {
				t.Fatalf("decode vmess link: %v", err)
			}
			var payload map[string]string
			if err := json.Unmarshal(rawJSON, &payload); err != nil {
				t.Fatalf("unmarshal vmess payload: %v", err)
			}
			if payload["tls"] == "" && payload["sni"] != "" {
				t.Errorf("plaintext vmess URI must omit sni, got %q", payload["sni"])
			}
		case strings.HasPrefix(l, "naive+"):
			naiveCount++
		case strings.HasPrefix(l, "vless://") && strings.Contains(l, "type=httpupgrade"):
			if strings.Contains(l, "ech=1") || strings.Contains(l, "pinSHA256=") {
				t.Errorf("CDN vless-hu URI must not contain ech=1 or pinSHA256: %s", l)
			}
		case strings.HasPrefix(l, "ss://"):
			u, err := url.Parse(l)
			if err != nil {
				t.Fatalf("parse ss URI: %v", err)
			}
			if u.User.Username() != "2022-blake3-aes-128-gcm" {
				t.Errorf("SS2022 URI must use SIP022 plain userinfo, got %q", u.User.String())
			}
			plugin := u.Query().Get("plugin")
			wantPrefix := `shadow-tls;version=3;host=` + st.Protocols.ShadowTLSSS2022.SNI + `;password=p\;w\=1\\2`
			if plugin != wantPrefix {
				t.Errorf("SS2022 plugin = %q, want %q", plugin, wantPrefix)
			}
		}
	}
	if naiveCount != 1 {
		t.Errorf("dual-stack naive with SNI override should deduplicate to 1 URI, got %d", naiveCount)
	}

	// With explicit ECHConfig, vless-hu emits ech=<config>.
	st.Protocols.VLESSHTTPUpgradeECH.ECHConfig = "ECHCFGDATA"
	huLinks, err := RenderShareLinks(st, ClientRenderOptions{Protocols: []string{"vless_httpupgrade_ech"}})
	if err != nil {
		t.Fatalf("RenderShareLinks hu: %v", err)
	}
	if len(huLinks) != 1 || !strings.Contains(huLinks[0], "ech=ECHCFGDATA") {
		t.Errorf("expected ech=ECHCFGDATA in hu link, got %v", huLinks)
	}

	// With explicit ServerAddress, naive uses ServerAddress.
	naiveLinks, err := RenderShareLinks(st, ClientRenderOptions{Protocols: []string{"naive"}, ServerAddress: "198.51.100.99"})
	if err != nil {
		t.Fatalf("RenderShareLinks naive override: %v", err)
	}
	if len(naiveLinks) != 1 || !strings.Contains(naiveLinks[0], "@198.51.100.99:") {
		t.Errorf("naive must respect opts.ServerAddress, got %v", naiveLinks)
	}
}

func TestRenderClientAutoAndOutputIPModeOverride(t *testing.T) {
	// 1. 纯 IPv4 宿主机 + auto 默认模式：ClientIPv6 自动解析为 false，OutputIPMode 解析为 v4。
	stV4 := makeFullClientTestState(t)
	stV4.Server.IPv4 = "203.0.113.10"
	stV4.Server.IPv6 = ""
	stV4.Server.OutputIPMode = state.OutputIPModeAuto
	stV4.Server.ClientIPv6 = state.ClientIPv6Auto
	if ResolveClientIPv6(stV4, ClientRenderOptions{}) {
		t.Fatalf("expected auto ClientIPv6=false on v4-only host")
	}
	if got := ResolveEffectiveOutputIPMode(stV4, ""); got != state.OutputIPModeV4 {
		t.Fatalf("expected auto OutputIPMode=v4 on v4-only host, got %q", got)
	}

	// 2. 双栈宿主机 + auto 默认模式：ClientIPv6 自动解析为 true，OutputIPMode 解析为 both。
	stDual := makeFullClientTestState(t)
	stDual.Server.IPv4 = "203.0.113.10"
	stDual.Server.IPv6 = "2001:db8::10"
	stDual.Server.OutputIPMode = state.OutputIPModeAuto
	stDual.Server.ClientIPv6 = state.ClientIPv6Auto
	stDual.Protocols.Hysteria2.IPMode = "both"
	if !ResolveClientIPv6(stDual, ClientRenderOptions{}) {
		t.Fatalf("expected auto ClientIPv6=true on dual-stack host")
	}
	if got := ResolveEffectiveOutputIPMode(stDual, ""); got != state.OutputIPModeBoth {
		t.Fatalf("expected auto OutputIPMode=both on dual-stack host, got %q", got)
	}

	// 3. opts.OutputIPMode="v4" 覆写所有 4 种渲染器（即使协议级 IPMode="both"）。
	ipv6Off := false
	v4Opts := ClientRenderOptions{
		OutputIPMode: state.OutputIPModeV4,
		ClientIPv6:   &ipv6Off,
		Protocols:    []string{"vless_reality", "hysteria2"},
	}
	sbRaw, err := RenderClientSingBox(stDual, v4Opts)
	if err != nil {
		t.Fatalf("RenderClientSingBox v4 override: %v", err)
	}
	if strings.Contains(string(sbRaw), "2001:db8::10") || !strings.Contains(string(sbRaw), "203.0.113.10") {
		t.Fatalf("sing-box OutputIPMode=v4 override leaked IPv6 or dropped IPv4")
	}
	mhRaw, err := RenderClientMihomo(stDual, v4Opts)
	if err != nil {
		t.Fatalf("RenderClientMihomo v4 override: %v", err)
	}
	if strings.Contains(string(mhRaw), "2001:db8::10") || !strings.Contains(string(mhRaw), "ipv6: false") {
		t.Fatalf("mihomo OutputIPMode=v4 override failed")
	}
	links, err := RenderShareLinks(stDual, v4Opts)
	if err != nil {
		t.Fatalf("RenderShareLinks v4 override: %v", err)
	}
	if len(links) == 0 || strings.Contains(strings.Join(links, "\n"), "2001:db8::10") {
		t.Fatalf("share links OutputIPMode=v4 override leaked IPv6: %v", links)
	}
	b64, err := RenderBase64Subscription(stDual, v4Opts)
	if err != nil {
		t.Fatalf("RenderBase64Subscription v4 override: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || strings.Contains(string(decoded), "2001:db8::10") || !strings.Contains(string(decoded), "203.0.113.10") {
		t.Fatalf("base64 OutputIPMode=v4 override failed: %v %s", err, string(decoded))
	}

	// 4. opts.OutputIPMode="v6" 覆写仅输出 IPv6 地址。
	v6Links, err := RenderShareLinks(stDual, ClientRenderOptions{
		OutputIPMode: state.OutputIPModeV6,
		Protocols:    []string{"vless_reality"},
	})
	if err != nil || len(v6Links) != 1 || !strings.Contains(v6Links[0], "2001:db8::10") {
		t.Fatalf("share links OutputIPMode=v6 override failed: %v %v", err, v6Links)
	}
}

func TestClientRenderSubscriptionHostAutoDirect(t *testing.T) {
	st := makeFullClientTestState(t)
	st.Subscription.Server.PublicURL = "https://oracle-a1.llz.asia:45935"

	// 1. Mihomo: fake-ip-filter + nameserver-policy + 顶部 DOMAIN,<host>,DIRECT
	mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientMihomo: %v", err)
	}
	var mh struct {
		DNS struct {
			FakeIPFilter     []string            `yaml:"fake-ip-filter"`
			NameserverPolicy map[string][]string `yaml:"nameserver-policy"`
		} `yaml:"dns"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
		t.Fatalf("unmarshal mihomo: %v", err)
	}
	if !slices.Contains(mh.DNS.FakeIPFilter, "oracle-a1.llz.asia") {
		t.Fatalf("mihomo fake-ip-filter missing subscription host: %v", mh.DNS.FakeIPFilter)
	}
	if len(mh.DNS.NameserverPolicy["oracle-a1.llz.asia"]) == 0 {
		t.Fatalf("mihomo nameserver-policy missing subscription host: %v", mh.DNS.NameserverPolicy)
	}
	if len(mh.Rules) == 0 || mh.Rules[0] != "DOMAIN,oracle-a1.llz.asia,DIRECT" {
		t.Fatalf("mihomo rules[0] = %q, want DOMAIN,oracle-a1.llz.asia,DIRECT", mh.Rules[0])
	}

	// 2. sing-box: dns.rules (domain -> dns-local before dns-fakeip) + route.rules (domain -> ClientGroupDirect)
	sbRaw, err := RenderClientSingBox(st, ClientRenderOptions{})
	if err != nil {
		t.Fatalf("RenderClientSingBox: %v", err)
	}
	var sb map[string]any
	if err := json.Unmarshal(sbRaw, &sb); err != nil {
		t.Fatalf("unmarshal singbox: %v", err)
	}
	dnsRules := sb["dns"].(map[string]any)["rules"].([]any)
	subDNSIdx, fakeIPIdx := -1, -1
	for i, item := range dnsRules {
		m := item.(map[string]any)
		if m["server"] == "dns-local" && slices.Contains(toStringSliceForTest(asAnySlice(m["domain"])), "oracle-a1.llz.asia") {
			subDNSIdx = i
		}
		if fakeIPIdx < 0 && m["server"] == "dns-fakeip" {
			fakeIPIdx = i
		}
	}
	if subDNSIdx < 0 || (fakeIPIdx >= 0 && subDNSIdx > fakeIPIdx) {
		t.Fatalf("sing-box dns missing pre-fakeip subscription host rule (subDNSIdx=%d fakeIPIdx=%d)", subDNSIdx, fakeIPIdx)
	}
	routeRules := sb["route"].(map[string]any)["rules"].([]any)
	foundRoute := false
	for _, item := range routeRules {
		m := item.(map[string]any)
		if m["outbound"] == ClientGroupDirect && slices.Contains(toStringSliceForTest(asAnySlice(m["domain"])), "oracle-a1.llz.asia") {
			foundRoute = true
			break
		}
	}
	if !foundRoute {
		t.Fatalf("sing-box route.rules missing direct rule for oracle-a1.llz.asia")
	}

	// 3. 裸 IP / localhost 不生成 DOMAIN 规则。
	st.Subscription.Server.PublicURL = "https://129.225.136.78:45935"
	if got := resolveSubscriptionDirectHost(st, ClientRenderOptions{}); got != "" {
		t.Fatalf("bare IP PublicURL should return empty host, got %q", got)
	}
}

func asAnySlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func toStringSliceForTest(in []any) []string {
	out := make([]string, 0, len(in))
	for _, x := range in {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestClientCapabilityGroupsDualCore(t *testing.T) {
	newMixedState := func(t *testing.T, outputIPMode string, naiveQUIC bool) *state.State {
		t.Helper()
		st := makeFullClientTestState(t)
		st.Server.OutputIPMode = outputIPMode
		// 关闭 gecko 以便 Mihomo 同样输出 Hysteria2 完整高速 UDP 顺序。
		st.Protocols.Hysteria2.Obfs.Type = ""
		st.Protocols.Hysteria2.Obfs.Password = ""
		st.Protocols.TUICv5.ExtraPorts = nil
		st.Protocols.Naive.QUIC = naiveQUIC
		st.Routing.ClientProfile.Preset = "full"
		return st
	}

	cases := []struct {
		name              string
		setup             func(t *testing.T) *state.State
		opts              ClientRenderOptions
		wantCapGroups     bool
		wantAutoTag       string
		wantAutoDual      bool
		wantStableTCP     []string
		wantSBHighSpeed   []string
		wantMHHighSpeed   []string
		wantCDNGroup      bool
		wantMHFallbackV46 bool
	}{
		{
			name: "single_stack_mixed_naive_quic",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", true)
			},
			wantCapGroups: true,
			wantAutoTag:   ClientGroupAuto,
			wantStableTCP: []string{"sg01-vless-reality", "sg01-anytls", "sg01-shadowtls-ss2022"},
			wantSBHighSpeed: []string{
				"sg01-hysteria2", "sg01-tuic-v5", "sg01-naive",
			},
			wantMHHighSpeed: []string{
				"sg01-hysteria2", "sg01-tuic-v5", "sg01-naive", ClientGroupStableTCP,
			},
			wantCDNGroup: true,
		},
		{
			name: "single_stack_mixed_naive_https",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", false)
			},
			wantCapGroups: true,
			wantAutoTag:   ClientGroupAuto,
			wantStableTCP: []string{"sg01-vless-reality", "sg01-anytls", "sg01-naive", "sg01-shadowtls-ss2022"},
			wantSBHighSpeed: []string{
				"sg01-hysteria2", "sg01-tuic-v5",
			},
			wantMHHighSpeed: []string{
				"sg01-hysteria2", "sg01-tuic-v5", ClientGroupStableTCP,
			},
			wantCDNGroup: true,
		},
		{
			name: "dual_stack_mixed_naive_quic",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "both", true)
			},
			wantCapGroups: true,
			wantAutoDual:  true,
			wantStableTCP: []string{
				"sg01-vless-reality-v4", "sg01-vless-reality-v6",
				"sg01-anytls-v4", "sg01-anytls-v6",
				"sg01-shadowtls-ss2022-v4", "sg01-shadowtls-ss2022-v6",
			},
			wantSBHighSpeed: []string{
				"sg01-hysteria2-v4", "sg01-hysteria2-v6",
				"sg01-tuic-v5-v4", "sg01-tuic-v5-v6",
				"sg01-naive-v4", "sg01-naive-v6",
			},
			wantMHHighSpeed: []string{
				"sg01-hysteria2-v4", "sg01-hysteria2-v6",
				"sg01-tuic-v5-v4", "sg01-tuic-v5-v6",
				"sg01-naive-v4", "sg01-naive-v6",
				ClientGroupStableTCP,
			},
			wantCDNGroup:      true,
			wantMHFallbackV46: true,
		},
		{
			name: "dual_stack_mixed_naive_https",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "both", false)
			},
			wantCapGroups: true,
			wantAutoDual:  true,
			wantStableTCP: []string{
				"sg01-vless-reality-v4", "sg01-vless-reality-v6",
				"sg01-anytls-v4", "sg01-anytls-v6",
				"sg01-naive-v4", "sg01-naive-v6",
				"sg01-shadowtls-ss2022-v4", "sg01-shadowtls-ss2022-v6",
			},
			wantSBHighSpeed: []string{
				"sg01-hysteria2-v4", "sg01-hysteria2-v6",
				"sg01-tuic-v5-v4", "sg01-tuic-v5-v6",
			},
			wantMHHighSpeed: []string{
				"sg01-hysteria2-v4", "sg01-hysteria2-v6",
				"sg01-tuic-v5-v4", "sg01-tuic-v5-v6",
				ClientGroupStableTCP,
			},
			wantCDNGroup:      true,
			wantMHFallbackV46: true,
		},
		{
			name: "only_tcp_omits_capability_groups",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", false)
			},
			opts:          ClientRenderOptions{Protocols: []string{"vless_reality", "anytls", "naive", "shadowtls_ss2022"}},
			wantCapGroups: false,
			wantAutoTag:   ClientGroupAuto,
		},
		{
			name: "only_udp_omits_capability_groups",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", true)
			},
			opts:          ClientRenderOptions{Protocols: []string{"hysteria2", "tuic_v5", "naive"}},
			wantCapGroups: false,
			wantAutoTag:   ClientGroupAuto,
		},
		{
			name: "tcp_plus_cdn_without_udp_omits_capability_groups",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", false)
			},
			opts:          ClientRenderOptions{Protocols: []string{"vless_reality", "vmess_ws", "cloudflared"}},
			wantCapGroups: false,
			wantAutoTag:   ClientGroupAuto,
			wantCDNGroup:  true,
		},
		{
			name: "only_cdn_omits_capability_groups",
			setup: func(t *testing.T) *state.State {
				return newMixedState(t, "v4", true)
			},
			opts:          ClientRenderOptions{Protocols: []string{"vmess_ws", "vless_httpupgrade_ech", "cloudflared"}},
			wantCapGroups: false,
			wantAutoTag:   ClientGroupAuto,
			wantCDNGroup:  true,
		},
	}

	serviceGroups := []string{
		ClientGroupAI, ClientGroupMedia, ClientGroupYouTube,
		ClientGroupNetflix, ClientGroupDisney, ClientGroupTelegram, ClientGroupGames,
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.setup(t)

			// 1. Mihomo 校验。
			mhRaw, err := RenderClientMihomo(st, tc.opts)
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			var mh map[string]any
			if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal mihomo: %v\n%s", err, string(mhRaw))
			}
			assertMihomoNoDanglingRefs(t, mh)

			mhGroups := map[string]map[string]any{}
			for _, rawG := range mh["proxy-groups"].([]any) {
				gm := rawG.(map[string]any)
				name := gm["name"].(string)
				mhGroups[name] = gm
				if strings.HasPrefix(name, ClientGroupStableTCP+" ") || strings.HasPrefix(name, ClientGroupHighSpeed+" ") {
					t.Errorf("capability group must not split by IP stack in mihomo: %q", name)
				}
			}

			if tc.wantAutoDual {
				for _, autoTag := range []string{ClientGroupAutoV4, ClientGroupAutoV6} {
					g := mhGroups[autoTag]
					if g == nil || g["type"] != "url-test" || g["interval"] != AutoURLTestIntervalSec || g["tolerance"] != AutoURLTestTolerance {
						t.Errorf("mihomo %s unexpected: %+v", autoTag, g)
					}
				}
			} else {
				g := mhGroups[tc.wantAutoTag]
				if g == nil || g["type"] != "url-test" || g["interval"] != AutoURLTestIntervalSec || g["tolerance"] != AutoURLTestTolerance {
					t.Errorf("mihomo %s unexpected: %+v", tc.wantAutoTag, g)
				}
			}

			_, hasMHStable := mhGroups[ClientGroupStableTCP]
			_, hasMHHigh := mhGroups[ClientGroupHighSpeed]
			if hasMHStable != tc.wantCapGroups || hasMHHigh != tc.wantCapGroups {
				t.Fatalf("mihomo capability groups present=(stable:%v high:%v), want %v", hasMHStable, hasMHHigh, tc.wantCapGroups)
			}

			if tc.wantCapGroups {
				stable := mhGroups[ClientGroupStableTCP]
				if stable["type"] != "url-test" || stable["interval"] != AutoURLTestIntervalSec || stable["tolerance"] != AutoURLTestTolerance || stable["url"] != DefaultURLTestURL {
					t.Errorf("mihomo %s unexpected params: %+v", ClientGroupStableTCP, stable)
				}
				if got := toStringSliceForTest(asAnySlice(stable["proxies"])); !slices.Equal(got, tc.wantStableTCP) {
					t.Errorf("mihomo %s proxies = %v, want %v", ClientGroupStableTCP, got, tc.wantStableTCP)
				}

				high := mhGroups[ClientGroupHighSpeed]
				if high["type"] != "fallback" || high["interval"] != HighSpeedFallbackIntervalSec || high["url"] != DefaultURLTestURL {
					t.Errorf("mihomo %s unexpected params: %+v", ClientGroupHighSpeed, high)
				}
				if _, hasTol := high["tolerance"]; hasTol {
					t.Errorf("mihomo fallback group %s must omit tolerance: %+v", ClientGroupHighSpeed, high)
				}
				if got := toStringSliceForTest(asAnySlice(high["proxies"])); !slices.Equal(got, tc.wantMHHighSpeed) {
					t.Errorf("mihomo %s proxies = %v, want %v", ClientGroupHighSpeed, got, tc.wantMHHighSpeed)
				}

				// 验证全部业务组默认指向 🚀 节点选择 且包含 🛡️ 稳定 TCP 与 🚄 高速吞吐。
				for _, sg := range serviceGroups {
					g := mhGroups[sg]
					if g == nil {
						t.Fatalf("mihomo missing service group %q", sg)
					}
					members := toStringSliceForTest(asAnySlice(g["proxies"]))
					if len(members) == 0 || members[0] != ClientGroupProxy {
						t.Errorf("mihomo %s default member = %v, want %q", sg, members, ClientGroupProxy)
					}
					if !slices.Contains(members, ClientGroupStableTCP) || !slices.Contains(members, ClientGroupHighSpeed) {
						t.Errorf("mihomo %s missing capability groups: %v", sg, members)
					}
				}
				finalMembers := toStringSliceForTest(asAnySlice(mhGroups[ClientGroupFinal]["proxies"]))
				if !slices.Contains(finalMembers, ClientGroupStableTCP) || !slices.Contains(finalMembers, ClientGroupHighSpeed) {
					t.Errorf("mihomo %s missing capability groups: %v", ClientGroupFinal, finalMembers)
				}
			}

			if tc.wantCDNGroup {
				cdnG := mhGroups[ClientGroupAutoCDN]
				if cdnG == nil || cdnG["type"] != "url-test" || cdnG["interval"] != CDNURLTestIntervalSec || cdnG["tolerance"] != CDNURLTestTolerance {
					t.Errorf("mihomo %s unexpected: %+v", ClientGroupAutoCDN, cdnG)
				}
			}

			fb := mhGroups[ClientGroupFallback]
			if fb == nil || fb["type"] != "fallback" || fb["interval"] != HighSpeedFallbackIntervalSec {
				t.Errorf("mihomo %s unexpected: %+v", ClientGroupFallback, fb)
			}
			if tc.wantMHFallbackV46 {
				fbMembers := toStringSliceForTest(asAnySlice(fb["proxies"]))
				firstV6 := slices.IndexFunc(fbMembers, func(s string) bool { return strings.HasSuffix(s, "-v6") })
				if firstV6 <= 0 {
					t.Fatalf("mihomo %s expected v4/CDN before v6: %v", ClientGroupFallback, fbMembers)
				}
				for _, m := range fbMembers[firstV6:] {
					if !strings.HasSuffix(m, "-v6") {
						t.Errorf("mihomo %s non-v6 node %q after v6: %v", ClientGroupFallback, m, fbMembers)
					}
				}
			}

			// 2. sing-box 1.14+ 校验。
			sbRaw, err := RenderClientSingBox(st, tc.opts)
			if err != nil {
				t.Fatalf("RenderClientSingBox: %v", err)
			}
			sbDoc := assertClientSingBoxZeroDeprecation(t, sbRaw)

			sbByTag := map[string]map[string]any{}
			for _, item := range sbDoc["outbounds"].([]any) {
				m := item.(map[string]any)
				tag := m["tag"].(string)
				if m["type"] == "fallback" {
					t.Fatalf("sing-box must never emit fallback outbound: %+v", m)
				}
				if strings.HasPrefix(tag, ClientGroupStableTCP+" ") || strings.HasPrefix(tag, ClientGroupHighSpeed+" ") {
					t.Errorf("capability group must not split by IP stack in sing-box: %q", tag)
				}
				sbByTag[tag] = m
			}

			if tc.wantAutoDual {
				for _, autoTag := range []string{ClientGroupAutoV4, ClientGroupAutoV6} {
					g := sbByTag[autoTag]
					if g == nil || g["type"] != "urltest" || g["interval"] != AutoURLTestIntervalSB || g["idle_timeout"] != "30m" || g["tolerance"] != float64(AutoURLTestTolerance) {
						t.Errorf("sing-box %s unexpected: %+v", autoTag, g)
					}
				}
				if sbByTag[ClientGroupProxy]["default"] != ClientGroupAutoV4 {
					t.Errorf("sing-box %s default = %v, want %q", ClientGroupProxy, sbByTag[ClientGroupProxy]["default"], ClientGroupAutoV4)
				}
			} else {
				g := sbByTag[tc.wantAutoTag]
				if g == nil || g["type"] != "urltest" || g["interval"] != AutoURLTestIntervalSB || g["idle_timeout"] != "30m" || g["tolerance"] != float64(AutoURLTestTolerance) {
					t.Errorf("sing-box %s unexpected: %+v", tc.wantAutoTag, g)
				}
				if sbByTag[ClientGroupProxy]["default"] != ClientGroupAuto {
					t.Errorf("sing-box %s default = %v, want %q", ClientGroupProxy, sbByTag[ClientGroupProxy]["default"], ClientGroupAuto)
				}
			}

			_, hasSBStable := sbByTag[ClientGroupStableTCP]
			_, hasSBHigh := sbByTag[ClientGroupHighSpeed]
			if hasSBStable != tc.wantCapGroups || hasSBHigh != tc.wantCapGroups {
				t.Fatalf("sing-box capability groups present=(stable:%v high:%v), want %v", hasSBStable, hasSBHigh, tc.wantCapGroups)
			}

			if tc.wantCapGroups {
				stable := sbByTag[ClientGroupStableTCP]
				if stable["type"] != "urltest" || stable["interval"] != AutoURLTestIntervalSB || stable["idle_timeout"] != "30m" || stable["tolerance"] != float64(AutoURLTestTolerance) || stable["url"] != DefaultURLTestURL {
					t.Errorf("sing-box %s unexpected params: %+v", ClientGroupStableTCP, stable)
				}
				if got := toStringSliceForTest(asAnySlice(stable["outbounds"])); !slices.Equal(got, tc.wantStableTCP) {
					t.Errorf("sing-box %s outbounds = %v, want %v", ClientGroupStableTCP, got, tc.wantStableTCP)
				}

				high := sbByTag[ClientGroupHighSpeed]
				if high["type"] != "urltest" || high["interval"] != HighSpeedURLTestIntervalSB || high["idle_timeout"] != "30m" || high["tolerance"] != float64(HighSpeedURLTestToleranceSB) || high["url"] != DefaultURLTestURL {
					t.Errorf("sing-box %s unexpected params: %+v", ClientGroupHighSpeed, high)
				}
				gotHigh := toStringSliceForTest(asAnySlice(high["outbounds"]))
				if !slices.Equal(gotHigh, tc.wantSBHighSpeed) {
					t.Errorf("sing-box %s outbounds = %v, want %v", ClientGroupHighSpeed, gotHigh, tc.wantSBHighSpeed)
				}
				if slices.Contains(gotHigh, ClientGroupStableTCP) {
					t.Errorf("sing-box %s must stay pure UDP without %q: %v", ClientGroupHighSpeed, ClientGroupStableTCP, gotHigh)
				}

				for _, sg := range serviceGroups {
					g := sbByTag[sg]
					if g == nil || g["default"] != ClientGroupProxy {
						t.Errorf("sing-box %s unexpected default: %+v", sg, g)
					}
					members := toStringSliceForTest(asAnySlice(g["outbounds"]))
					if !slices.Contains(members, ClientGroupStableTCP) || !slices.Contains(members, ClientGroupHighSpeed) {
						t.Errorf("sing-box %s missing capability groups: %v", sg, members)
					}
				}
			}

			if tc.wantCDNGroup {
				cdnG := sbByTag[ClientGroupAutoCDN]
				if cdnG == nil || cdnG["type"] != "urltest" || cdnG["interval"] != CDNURLTestIntervalSB || cdnG["idle_timeout"] != "30m" || cdnG["tolerance"] != float64(CDNURLTestTolerance) {
					t.Errorf("sing-box %s unexpected: %+v", ClientGroupAutoCDN, cdnG)
				}
			}
		})
	}
}
