package render

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

type mihomoConfig struct {
	MixedPort     int                           `yaml:"mixed-port"`
	AllowLAN      bool                          `yaml:"allow-lan"`
	Mode          string                        `yaml:"mode"`
	LogLevel      string                        `yaml:"log-level"`
	IPv6          bool                          `yaml:"ipv6"`
	UnifiedDelay  bool                          `yaml:"unified-delay"`
	TCPConcurrent bool                          `yaml:"tcp-concurrent"`
	DNS           mihomoDNS                     `yaml:"dns"`
	Proxies       []map[string]any              `yaml:"proxies"`
	ProxyGroups   []mihomoProxyGroup            `yaml:"proxy-groups"`
	RuleProviders map[string]mihomoRuleProvider `yaml:"rule-providers"`
	Rules         []string                      `yaml:"rules"`
}

type mihomoDNS struct {
	Enable                bool                `yaml:"enable"`
	IPv6                  bool                `yaml:"ipv6"`
	EnhancedMode          string              `yaml:"enhanced-mode"`
	FakeIPRange           string              `yaml:"fake-ip-range"`
	FakeIPFilter          []string            `yaml:"fake-ip-filter"`
	DefaultNameserver     []string            `yaml:"default-nameserver"`
	Nameserver            []string            `yaml:"nameserver"`
	ProxyServerNameserver []string            `yaml:"proxy-server-nameserver"`
	NameserverPolicy      map[string][]string `yaml:"nameserver-policy"`
}

type mihomoProxyGroup struct {
	Name      string   `yaml:"name"`
	Type      string   `yaml:"type"`
	Proxies   []string `yaml:"proxies"`
	URL       string   `yaml:"url,omitempty"`
	Interval  int      `yaml:"interval,omitempty"`
	Tolerance int      `yaml:"tolerance,omitempty"`
}

type mihomoRuleProvider struct {
	Type     string `yaml:"type"`
	Behavior string `yaml:"behavior"`
	Format   string `yaml:"format"`
	URL      string `yaml:"url"`
	Path     string `yaml:"path"`
	Interval int    `yaml:"interval"`
}

// RenderClientMihomo 基于 gopkg.in/yaml.v3 从单一事实状态渲染结构化 Mihomo Meta YAML 配置。
// 所有 rule-providers 均为二进制 .mrs 格式，镜像与 routing.ResolveRuleset 保持同源。
func RenderClientMihomo(st *state.State, opts ClientRenderOptions) ([]byte, error) {
	if err := validateClientState(st); err != nil {
		return nil, err
	}

	serverAddr := resolveClientServerAddr(st, opts)
	filter := buildProtocolFilter(opts)
	proxies, names := buildMihomoProxies(st, opts, serverAddr, filter)
	groups := buildMihomoProxyGroups(st, names)

	rsTags := collectClientRuleSetTags(st)
	resolvedSets, err := resolveClientRulesets(st, opts, rsTags)
	if err != nil {
		return nil, err
	}

	providers := make(map[string]mihomoRuleProvider, len(resolvedSets))
	for _, rs := range resolvedSets {
		behavior := "domain"
		if rs.Kind == routing.KindIP || isIPRuleset(rs.LogicalName) {
			behavior = "ipcidr"
		}
		providers[rs.LogicalName] = mihomoRuleProvider{
			Type:     "http",
			Behavior: behavior,
			Format:   routing.FormatMRS,
			URL:      rs.MRSURL,
			Path:     fmt.Sprintf("./ruleset/%s.%s", rs.LogicalName, routing.FormatMRS),
			Interval: 86400,
		}
	}

	cfg := mihomoConfig{
		MixedPort:     DefaultClientMixedPort,
		AllowLAN:      false,
		Mode:          "rule",
		LogLevel:      "info",
		IPv6:          true,
		UnifiedDelay:  true,
		TCPConcurrent: true,
		DNS: mihomoDNS{
			Enable:                true,
			IPv6:                  true,
			EnhancedMode:          "fake-ip",
			FakeIPRange:           "198.18.0.0/15",
			FakeIPFilter:          []string{"+.lan", "+.local", "rule-set:" + ClientFakeIPRulesetTag},
			DefaultNameserver:     []string{"223.5.5.5", "119.29.29.29"},
			Nameserver:            []string{"https://1.1.1.1/dns-query", "https://dns.google/dns-query"},
			ProxyServerNameserver: []string{"https://223.5.5.5/dns-query"},
			NameserverPolicy: map[string][]string{
				"rule-set:private,cn": {"https://223.5.5.5/dns-query"},
			},
		},
		Proxies:       proxies,
		ProxyGroups:   groups,
		RuleProviders: providers,
		Rules:         buildMihomoRules(st),
	}

	raw, err := yaml.Marshal(&cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal mihomo yaml: %w", err)
	}
	return raw, nil
}

func buildMihomoProxies(st *state.State, opts ClientRenderOptions, serverAddr string, filter map[string]bool) ([]map[string]any, []string) {
	var proxies []map[string]any
	var names []string

	appendProxy := func(name string, p map[string]any) {
		proxies = append(proxies, p)
		names = append(names, name)
	}

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		name := nodeLabel(st, opts, "vless-reality")
		ro := map[string]any{
			"public-key": cfg.PublicKey,
		}
		if cfg.ShortID != "" {
			ro["short-id"] = cfg.ShortID
		}
		appendProxy(name, map[string]any{
			"name":               name,
			"type":               "vless",
			"server":             serverAddr,
			"port":               cfg.Port,
			"uuid":               cfg.UUID,
			"network":            "tcp",
			"tls":                true,
			"udp":                true,
			"flow":               "xtls-rprx-vision",
			"servername":         cfg.SNI,
			"client-fingerprint": "chrome",
			"reality-opts":       ro,
		})
	}

	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") {
		name := nodeLabel(st, opts, "hysteria2")
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		p := map[string]any{
			"name":     name,
			"type":     "hysteria2",
			"server":   serverAddr,
			"port":     cfg.Port,
			"password": cfg.Password,
			"alpn":     []string{"h3"},
		}
		if sni != "" {
			p["sni"] = sni
		}
		if sha != "" {
			p["fingerprint"] = sha
		}
		if hops := normalizeHopPortsDash(cfg.HopPorts); len(hops) > 0 {
			p["ports"] = strings.Join(hops, ",")
			if sec := parseDurationSeconds(cfg.HopIntervalMax); sec > 0 {
				p["hop-interval"] = sec
			}
		}
		if cfg.Obfs.Type != "" && cfg.Obfs.Password != "" {
			p["obfs"] = cfg.Obfs.Type
			p["obfs-password"] = cfg.Obfs.Password
			if cfg.Obfs.Type == "gecko" {
				if cfg.Obfs.MinPacketSize > 0 {
					p["obfs-min-packet-size"] = cfg.Obfs.MinPacketSize
				}
				if cfg.Obfs.MaxPacketSize > 0 {
					p["obfs-max-packet-size"] = cfg.Obfs.MaxPacketSize
				}
			}
		}
		appendProxy(name, p)
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		name := nodeLabel(st, opts, "anytls")
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		p := map[string]any{
			"name":     name,
			"type":     "anytls",
			"server":   serverAddr,
			"port":     cfg.Port,
			"password": cfg.Password,
			"udp":      true,
		}
		if sni != "" {
			p["sni"] = sni
		}
		if sha != "" {
			p["fingerprint"] = sha
		}
		appendProxy(name, p)
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		makeTUIC := func(name string, port int) map[string]any {
			p := map[string]any{
				"name":                  name,
				"type":                  "tuic",
				"server":                serverAddr,
				"port":                  port,
				"uuid":                  cfg.UUID,
				"password":              cfg.Password,
				"congestion-controller": "bbr",
				"udp-relay-mode":        "native",
				"alpn":                  []string{"h3"},
			}
			if sni != "" {
				p["sni"] = sni
			}
			if sha != "" {
				p["fingerprint"] = sha
			}
			return p
		}
		primaryName := nodeLabel(st, opts, "tuic-v5")
		appendProxy(primaryName, makeTUIC(primaryName, cfg.Port))
		for _, ep := range cfg.ExtraPorts {
			extraName := nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d", ep))
			appendProxy(extraName, makeTUIC(extraName, ep))
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		name := nodeLabel(st, opts, "vmess-ws")
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		wsOpts := map[string]any{
			"path": wsPath,
		}
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			wsOpts["headers"] = map[string]string{
				"Host": host,
			}
		}
		p := map[string]any{
			"name":    name,
			"type":    "vmess",
			"server":  addr,
			"port":    cfg.Port,
			"uuid":    cfg.UUID,
			"alterId": 0,
			"cipher":  "auto",
			"udp":     true,
			"tls":     cfg.TLS,
			"network": "ws",
			"ws-opts": wsOpts,
		}
		if cfg.TLS {
			sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
			if host := strings.TrimSpace(cfg.CDNHost); host != "" {
				sni = host
			}
			if sni != "" {
				p["servername"] = sni
			}
			if sha != "" {
				p["fingerprint"] = sha
			}
		}
		appendProxy(name, p)
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		name := nodeLabel(st, opts, "shadowtls-ss2022")
		appendProxy(name, map[string]any{
			"name":               name,
			"type":               "ss",
			"server":             serverAddr,
			"port":               cfg.Port,
			"cipher":             cfg.SSMethod,
			"password":           cfg.SSPassword,
			"udp":                true,
			"plugin":             "shadow-tls",
			"client-fingerprint": "chrome",
			"plugin-opts": map[string]any{
				"host":     cfg.SNI,
				"password": cfg.STLSPassword,
				"version":  3,
			},
		})
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		name := nodeLabel(st, opts, "vless-hu-ech")
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		wsOpts := map[string]any{
			"path":               huPath,
			"v2ray-http-upgrade": true,
		}
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			wsOpts["headers"] = map[string]string{
				"Host": host,
			}
		}
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			sni = host
		}
		p := map[string]any{
			"name":    name,
			"type":    "vless",
			"server":  addr,
			"port":    cfg.Port,
			"uuid":    cfg.UUID,
			"udp":     true,
			"tls":     true,
			"network": "ws",
			"ws-opts": wsOpts,
		}
		if sni != "" {
			p["servername"] = sni
		}
		if sha != "" {
			p["fingerprint"] = sha
		}
		appendProxy(name, p)
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddr, uuid, wsPath, kind, ok := resolveCloudflaredParams(st); ok {
			name := nodeLabel(st, opts, "cf-tunnel")
			wsOpts := map[string]any{
				"path": wsPath,
				"headers": map[string]string{
					"Host": host,
				},
			}
			switch kind {
			case "vmess-ws":
				appendProxy(name, map[string]any{
					"name":       name,
					"type":       "vmess",
					"server":     edgeAddr,
					"port":       443,
					"uuid":       uuid,
					"alterId":    0,
					"cipher":     "auto",
					"udp":        true,
					"tls":        true,
					"servername": host,
					"network":    "ws",
					"ws-opts":    wsOpts,
				})
			default:
				if kind == "vless-httpupgrade" {
					wsOpts["v2ray-http-upgrade"] = true
				}
				appendProxy(name, map[string]any{
					"name":       name,
					"type":       "vless",
					"server":     edgeAddr,
					"port":       443,
					"uuid":       uuid,
					"udp":        true,
					"tls":        true,
					"servername": host,
					"network":    "ws",
					"ws-opts":    wsOpts,
				})
			}
		}
	}

	return proxies, names
}

func buildMihomoProxyGroups(st *state.State, names []string) []mihomoProxyGroup {
	proxyCandidates := make([]string, 0, len(names)+3)
	if len(names) > 0 {
		proxyCandidates = append(proxyCandidates, "Auto", "Fallback")
		proxyCandidates = append(proxyCandidates, names...)
	}
	proxyCandidates = append(proxyCandidates, "DIRECT")

	groups := []mihomoProxyGroup{
		{
			Name:    "Proxy",
			Type:    "select",
			Proxies: proxyCandidates,
		},
	}

	if len(names) > 0 {
		groups = append(groups,
			mihomoProxyGroup{
				Name:      "Auto",
				Type:      "url-test",
				Proxies:   names,
				URL:       DefaultURLTestURL,
				Interval:  300,
				Tolerance: 50,
			},
			mihomoProxyGroup{
				Name:     "Fallback",
				Type:     "fallback",
				Proxies:  names,
				URL:      DefaultURLTestURL,
				Interval: 300,
			},
		)
	}

	for _, tag := range presetServiceGroups(st) {
		members := make([]string, 0, len(names)+4)
		members = append(members, "Proxy")
		if len(names) > 0 {
			members = append(members, "Auto", "Fallback")
			members = append(members, names...)
		}
		members = append(members, "DIRECT")
		groups = append(groups, mihomoProxyGroup{
			Name:    mihomoGroupName(tag),
			Type:    "select",
			Proxies: members,
		})
	}

	groups = append(groups,
		mihomoProxyGroup{
			Name:    "Direct",
			Type:    "select",
			Proxies: []string{"DIRECT", "Proxy"},
		},
		mihomoProxyGroup{
			Name:    "Reject",
			Type:    "select",
			Proxies: []string{"REJECT", "DIRECT"},
		},
	)
	return groups
}

func buildMihomoRules(st *state.State) []string {
	var rules []string
	for _, r := range routing.EffectiveClientRules(st) {
		target := mihomoTarget(r.Outbound)
		if r.Final {
			rules = append(rules, "MATCH,"+target)
			continue
		}
		for _, tag := range r.RuleSets {
			if isIPRuleset(tag) {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s,no-resolve", tag, target))
			} else {
				rules = append(rules, fmt.Sprintf("RULE-SET,%s,%s", tag, target))
			}
		}
		for _, d := range r.Domains {
			rules = append(rules, fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", d, target))
		}
		for _, cidr := range r.IPCIDRs {
			if strings.Contains(cidr, ":") {
				rules = append(rules, fmt.Sprintf("IP-CIDR6,%s,%s,no-resolve", cidr, target))
			} else {
				rules = append(rules, fmt.Sprintf("IP-CIDR,%s,%s,no-resolve", cidr, target))
			}
		}
	}
	return rules
}

func mihomoTarget(outbound string) string {
	switch strings.ToLower(strings.TrimSpace(outbound)) {
	case routing.OutboundDirect:
		return "DIRECT"
	case routing.OutboundReject, routing.OutboundBlock:
		return "REJECT"
	case routing.OutboundProxy, "":
		return "Proxy"
	default:
		return mihomoGroupName(outbound)
	}
}

func mihomoGroupName(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "ai":
		return "AI"
	case "media":
		return "Media"
	case "netflix":
		return "Netflix"
	case "disney":
		return "Disney"
	case "youtube":
		return "YouTube"
	case "telegram":
		return "Telegram"
	case "games":
		return "Games"
	default:
		return tag
	}
}

func parseDurationSeconds(raw string) int {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d <= 0 {
		return 0
	}
	sec := int(d / time.Second)
	if sec < 1 {
		return 1
	}
	return sec
}
