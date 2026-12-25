package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/awsl1414/sing-box-aio/internal/cert"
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
	st.Server.PreferOutputIP = "v4"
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
	st.Protocols.VMessWS.CDNAddress = "cdn.example.com"

	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "acme-main"
	st.Protocols.Naive.QUIC = true

	st.Protocols.ShadowTLSSS2022.Enabled = true

	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "acme-main"
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.ECHConfig = "ech-config-base64-sample"
	st.Protocols.VLESSHTTPUpgradeECH.CDNHost = "ech.example.com"
	st.Protocols.VLESSHTTPUpgradeECH.CDNAddress = "cloudflare-ech.com"

	st.Tunnel.Cloudflared = state.CloudflaredConfig{
		Enabled:     true,
		Token:       "cf-token",
		Domain:      "tunnel.example.com",
		Protocol:    "auto",
		PostQuantum: true,
		CDNAddress:  "cloudflare-ech.com",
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

	// 校验顶层 http_clients 与 route.default_http_client / default_domain_resolver。
	if hc, _ := doc["http_clients"].([]any); len(hc) == 0 {
		t.Errorf("top-level http_clients must not be empty")
	}
	route, _ := doc["route"].(map[string]any)
	if route["default_http_client"] != DefaultHTTPClientTag {
		t.Errorf("route.default_http_client = %v, want %q", route["default_http_client"], DefaultHTTPClientTag)
	}
	if _, ok := route["default_domain_resolver"].(map[string]any); !ok {
		t.Errorf("route.default_domain_resolver missing")
	}
	rules, _ := route["rules"].([]any)
	if len(rules) == 0 || rules[0].(map[string]any)["action"] != "sniff" {
		t.Errorf("first route rule must be action=sniff")
	}

	return doc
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
			if len(ports) != 1 || ports[0] != "20000:30000" {
				t.Errorf("hysteria2 server_ports = %v, want [20000:30000]", ports)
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

func TestRenderClientSingBoxPortRangeColonAndPinFallback(t *testing.T) {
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
	st.Certificates.SelfSigned.PubKeySHA256 = ""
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
			t.Fatalf("fallback derived pin = %v, want [%s]", pins, gen.PubKeySHA256)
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
	// 验证 Hysteria-2 gecko 参数与 bbr_profile。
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
	// 验证 VLESS HTTPUpgrade + ECH 透传 config。
	hu := tags["sg01-vless-hu-ech"]
	huTLS := hu["tls"].(map[string]any)
	ech, ok := huTLS["ech"].(map[string]any)
	if !ok || ech["enabled"] != true {
		t.Errorf("vless httpupgrade ech block missing: %+v", huTLS)
	} else if cfgs, ok := ech["config"].([]any); !ok || len(cfgs) != 1 || cfgs[0] != "ech-config-base64-sample" {
		t.Errorf("vless httpupgrade ech config mismatch: %+v", ech)
	}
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
		{"balanced_ads_direct", "balanced", true, "direct", "ai"},
		{"full_ads_proxy", "full", true, "proxy", "netflix"},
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
			if route["final"] != tc.finalPolicy {
				t.Errorf("route.final = %v, want %q", route["final"], tc.finalPolicy)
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

			// 验证 custom_rules(client) 优先于预设，且 server-only 规则不泄露到客户端。
			rules := route["rules"].([]any)
			idxPrivate, idxCustom, idxPreset := -1, -1, -1
			for i, item := range rules {
				m := item.(map[string]any)
				if rs, ok := m["rule_set"].([]any); ok && len(rs) > 0 {
					if rs[0] == "private" && idxPrivate == -1 {
						idxPrivate = i
					}
					if rs[0] == "cn" && idxPreset == -1 {
						idxPreset = i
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
			if !(idxPrivate < idxCustom && idxCustom < idxPreset) {
				t.Errorf("bad rule order: private=%d custom=%d cn_preset=%d", idxPrivate, idxCustom, idxPreset)
			}

			// 验证 block_ads。
			dnsRaw := string(sbRaw)
			hasAdsRule := strings.Contains(dnsRaw, `"ads"`)
			if hasAdsRule != tc.blockAds {
				t.Errorf("ads ruleset present=%v, want %v", hasAdsRule, tc.blockAds)
			}

			// 验证 Mihomo YAML 合法性、全部 format: mrs、self-hosted URL 与规则优先级。
			mhRaw, err := RenderClientMihomo(st, ClientRenderOptions{PublicBaseURL: baseURL})
			if err != nil {
				t.Fatalf("RenderClientMihomo: %v", err)
			}
			var mh map[string]any
			if err := yaml.Unmarshal(mhRaw, &mh); err != nil {
				t.Fatalf("yaml.Unmarshal mihomo: %v\n%s", err, string(mhRaw))
			}
			// 验证 Mihomo 透传 Hysteria-2 gecko 包长参数。
			var sawHy2Gecko bool
			for _, rawProxy := range mh["proxies"].([]any) {
				pm := rawProxy.(map[string]any)
				if pm["type"] == "hysteria2" {
					if pm["obfs-min-packet-size"] == 512 && pm["obfs-max-packet-size"] == 1200 {
						sawHy2Gecko = true
					}
				}
			}
			if !sawHy2Gecko {
				t.Errorf("mihomo hysteria2 missing gecko obfs-min-packet-size/obfs-max-packet-size")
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
			wantMatch := "MATCH,Proxy"
			if tc.finalPolicy == "direct" {
				wantMatch = "MATCH,DIRECT"
			}
			if mhRules[len(mhRules)-1] != wantMatch {
				t.Errorf("mihomo final rule = %q, want %q", mhRules[len(mhRules)-1], wantMatch)
			}
			iPriv := slices.Index(mhRules, "RULE-SET,private,DIRECT")
			iCust := slices.Index(mhRules, "DOMAIN-SUFFIX,my.internal,DIRECT")
			iCN := slices.Index(mhRules, "RULE-SET,cn,DIRECT")
			if !(iPriv >= 0 && iCust > iPriv && iCN > iCust) {
				t.Errorf("bad mihomo rule order: priv=%d custom=%d cn=%d rules=%v", iPriv, iCust, iCN, mhRules)
			}
			if tc.wantGroup != "" {
				foundGroup := false
				for _, g := range mh["proxy-groups"].([]any) {
					gm := g.(map[string]any)
					if strings.EqualFold(gm["name"].(string), tc.wantGroup) {
						foundGroup = true
					}
				}
				if !foundGroup {
					t.Errorf("expected mihomo proxy group %q for preset %q", tc.wantGroup, tc.preset)
				}
			}
		})
	}
}

func TestRenderShareLinksBase64AndQR(t *testing.T) {
	st := makeFullClientTestState(t)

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

	// 验证协议过滤。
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

	// 验证 Base64 往返解码。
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

	// 验证终端 UTF-8 半块二维码输出。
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
