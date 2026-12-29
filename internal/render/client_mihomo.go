package render

import (
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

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
	Sniffer       mihomoSniffer                 `yaml:"sniffer"`
	DNS           mihomoDNS                     `yaml:"dns"`
	Proxies       []map[string]any              `yaml:"proxies"`
	ProxyGroups   []mihomoProxyGroup            `yaml:"proxy-groups"`
	RuleProviders map[string]mihomoRuleProvider `yaml:"rule-providers"`
	Rules         []string                      `yaml:"rules"`
}

type mihomoSniffer struct {
	Enable              bool                           `yaml:"enable"`
	ForceDNSMapping     bool                           `yaml:"force-dns-mapping"`
	ParsePureIP         bool                           `yaml:"parse-pure-ip"`
	OverrideDestination bool                           `yaml:"override-destination"`
	Sniff               map[string]mihomoSniffProtocol `yaml:"sniff"`
	SkipDstAddress      []string                       `yaml:"skip-dst-address,omitempty"`
}

type mihomoSniffProtocol struct {
	Ports               []any `yaml:"ports"`
	OverrideDestination *bool `yaml:"override-destination,omitempty"`
}

type mihomoDNS struct {
	Enable                bool                `yaml:"enable"`
	IPv6                  bool                `yaml:"ipv6"`
	EnhancedMode          string              `yaml:"enhanced-mode"`
	FakeIPRange           string              `yaml:"fake-ip-range"`
	FakeIPFilter          []string            `yaml:"fake-ip-filter"`
	RespectRules          bool                `yaml:"respect-rules,omitempty"`
	DefaultNameserver     []string            `yaml:"default-nameserver"`
	ProxyServerNameserver []string            `yaml:"proxy-server-nameserver"`
	DirectNameserver      []string            `yaml:"direct-nameserver,omitempty"`
	Nameserver            []string            `yaml:"nameserver"`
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
	Proxy    string `yaml:"proxy,omitempty"`
	Interval int    `yaml:"interval"`
}

// RenderClientMihomo 基于 go.yaml.in/yaml/v3 从单一事实状态渲染结构化 Mihomo Meta YAML 配置。
// 所有 rule-providers 均为二进制 .mrs 格式，镜像与 routing.ResolveRuleset 保持同源。
func RenderClientMihomo(st *state.State, opts ClientRenderOptions) ([]byte, error) {
	if err := validateClientState(st); err != nil {
		return nil, err
	}

	filter := buildProtocolFilter(opts)
	effectiveRules := routing.EffectiveClientRules(st)
	proxies, nodes := buildMihomoProxies(st, opts, filter)
	groups := buildMihomoProxyGroups(st, nodes, hasRejectRule(effectiveRules))

	rsTags := collectClientRuleSetTags(st)
	resolvedSets, err := resolveClientRulesets(st, opts, rsTags)
	if err != nil {
		return nil, err
	}

	// 非自托管规则集经代理拉取，避免 final_policy=direct 时在国内直连 GitHub 冷启动卡死。
	providerProxy := ""
	if !strings.EqualFold(strings.TrimSpace(st.Routing.Ruleset.Mirror), routing.MirrorSelfHosted) {
		providerProxy = ClientGroupProxy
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
			Proxy:    providerProxy,
			Interval: 86400,
		}
	}

	ipv6Enabled := isClientIPv6Enabled(st, opts)
	directDomainSets := collectClientDirectDomainRuleSets(st)
	policyDomesticDoH := []string{"https://223.5.5.5/dns-query#DIRECT", "https://doh.pub/dns-query#DIRECT"}
	overseasDoH := []string{
		"https://1.1.1.1/dns-query#" + ClientGroupProxy,
		"https://8.8.8.8/dns-query#" + ClientGroupProxy,
	}
	nameserverPolicy := map[string][]string{
		"rule-set:private": {"system"},
		"rule-set:" + strings.Join(directDomainSets, ","): policyDomesticDoH,
	}
	customDirectDomains, customProxyDomains := collectClientCustomDomainRules(st)
	for _, d := range customDirectDomains {
		clean := strings.TrimPrefix(strings.TrimPrefix(d, "+."), ".")
		if clean != "" {
			nameserverPolicy["+."+clean] = policyDomesticDoH
		}
	}
	for _, d := range customProxyDomains {
		clean := strings.TrimPrefix(strings.TrimPrefix(d, "+."), ".")
		if clean != "" {
			nameserverPolicy["+."+clean] = overseasDoH
		}
	}
	subHost := resolveSubscriptionDirectHost(st, opts)
	fakeIPFilter := []string{"+.lan", "+.local", "rule-set:" + ClientFakeIPRulesetTag}
	if subHost != "" {
		fakeIPFilter = append(fakeIPFilter, subHost)
		nameserverPolicy[subHost] = policyDomesticDoH
	}
	rules := buildMihomoRules(effectiveRules, ipv6Enabled)
	if subHost != "" {
		rules = append([]string{fmt.Sprintf("DOMAIN,%s,DIRECT", subHost)}, rules...)
	}
	overrideTrue := true
	cfg := mihomoConfig{
		MixedPort:     DefaultClientMixedPort,
		AllowLAN:      false,
		Mode:          "rule",
		LogLevel:      "info",
		IPv6:          ipv6Enabled,
		UnifiedDelay:  true,
		TCPConcurrent: true,
		Sniffer: mihomoSniffer{
			Enable:              true,
			ForceDNSMapping:     true,
			ParsePureIP:         true,
			OverrideDestination: true,
			Sniff: map[string]mihomoSniffProtocol{
				"HTTP": {
					Ports:               []any{80, "8080-8880"},
					OverrideDestination: &overrideTrue,
				},
				"TLS": {
					Ports: []any{443, 8443},
				},
				"QUIC": {
					Ports: []any{443, 8443},
				},
			},
			// 跳过本机、私网、CGNAT/Tailscale 与 IPv6 链路本地/ULA，避免干扰局域网直连且零 MMDB/geoip 依赖。
			SkipDstAddress: []string{
				"127.0.0.0/8",
				"10.0.0.0/8",
				"100.64.0.0/10",
				"169.254.0.0/16",
				"172.16.0.0/12",
				"192.168.0.0/16",
				"::1/128",
				"fe80::/10",
				"fc00::/7",
			},
		},
		DNS: mihomoDNS{
			Enable:       true,
			IPv6:         ipv6Enabled,
			EnhancedMode: "fake-ip",
			// Mihomo 在未显式指定 tun.inet4-address 时直接取 fake-ip-range 的主机位作为 TUN 网卡 IP；
			// 使用 198.18.0.1/16（而非 198.18.0.0/15）可确保虚拟网卡获得合法主机地址 198.18.0.1/30 而非 .0 网络号。
			FakeIPRange:           "198.18.0.1/16",
			FakeIPFilter:          fakeIPFilter,
			RespectRules:          true,
			DefaultNameserver:     []string{"223.5.5.5", "119.29.29.29"},
			ProxyServerNameserver: []string{"https://223.5.5.5/dns-query", "https://doh.pub/dns-query"},
			DirectNameserver:      []string{"https://223.5.5.5/dns-query", "https://doh.pub/dns-query"},
			Nameserver:            overseasDoH,
			NameserverPolicy:      nameserverPolicy,
		},
		Proxies:       proxies,
		ProxyGroups:   groups,
		RuleProviders: providers,
		Rules:         rules,
	}

	raw, err := yaml.Marshal(&cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal mihomo yaml: %w", err)
	}
	return raw, nil
}

func buildMihomoProxies(st *state.State, opts ClientRenderOptions, filter map[string]bool) ([]map[string]any, []clientNodeMeta) {
	var proxies []map[string]any
	var nodes []clientNodeMeta

	appendProxy := func(name, stack, proto, transport string, isCDN bool, p map[string]any) {
		proxies = append(proxies, p)
		nodes = append(nodes, clientNodeMeta{
			tag:       name,
			stack:     stack,
			isCDN:     isCDN,
			proto:     proto,
			transport: transport,
		})
	}

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			name := nodeLabel(st, opts, "vless-reality"+target.suffix)
			ro := map[string]any{
				"public-key": cfg.PublicKey,
			}
			if cfg.ShortID != "" {
				ro["short-id"] = cfg.ShortID
			}
			appendProxy(name, target.stack, "vless_reality", clientTransportTCP, false, map[string]any{
				"name":               name,
				"type":               "vless",
				"server":             target.addr,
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
	}

	// Mihomo 不支持 gecko 混淆，跳过该节点避免向 Clash Verge 导入必然超时的无效配置；sing-box 订阅仍保留 gecko。
	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") && cfg.Obfs.Type != "gecko" {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			name := nodeLabel(st, opts, "hysteria2"+target.suffix)
			p := map[string]any{
				"name":     name,
				"type":     "hysteria2",
				"server":   target.addr,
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
			}
			if cfg.UpMbps > 0 && cfg.DownMbps > 0 {
				p["up"] = fmt.Sprintf("%d Mbps", cfg.UpMbps)
				p["down"] = fmt.Sprintf("%d Mbps", cfg.DownMbps)
			}
			appendProxy(name, target.stack, "hysteria2", clientTransportUDP, false, p)
		}
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			name := nodeLabel(st, opts, "anytls"+target.suffix)
			p := map[string]any{
				"name":     name,
				"type":     "anytls",
				"server":   target.addr,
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
			appendProxy(name, target.stack, "anytls", clientTransportTCP, false, p)
		}
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			makeTUIC := func(name string, port int) map[string]any {
				p := map[string]any{
					"name":                  name,
					"type":                  "tuic",
					"server":                target.addr,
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
			primaryName := nodeLabel(st, opts, "tuic-v5"+target.suffix)
			appendProxy(primaryName, target.stack, "tuic_v5", clientTransportUDP, false, makeTUIC(primaryName, cfg.Port))
			for _, ep := range cfg.ExtraPorts {
				extraName := nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d%s", ep, target.suffix))
				appendProxy(extraName, target.stack, "tuic_v5", clientTransportUDP, false, makeTUIC(extraName, ep))
			}
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		makeVMess := func(name, addr string, isCDN bool) map[string]any {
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
				if !isCDN && sha != "" {
					p["fingerprint"] = sha
				}
			}
			return p
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				name := nodeLabel(st, opts, cdnNodeSuffix("vmess-ws", i, len(cdnAddrs)))
				appendProxy(name, "", "vmess_ws", "", true, makeVMess(name, addr, true))
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				name := nodeLabel(st, opts, "vmess-ws"+target.suffix)
				appendProxy(name, target.stack, "vmess_ws", "", false, makeVMess(name, target.addr, false))
			}
		}
	}

	if cfg := st.Protocols.Naive; cfg.Enabled && allowsProto(filter, "naive") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		naiveProto := "https"
		if cfg.QUIC {
			naiveProto = "quic"
		}
		for _, target := range resolveClientStackTargets(st, opts, "") {
			name := nodeLabel(st, opts, "naive"+target.suffix)
			// Mihomo >= 1.19.36 使用 protocol 字符串字段而非布尔 quic；NaiveProxy 强绑定公信 CA 证书，省略 fingerprint 以兼容自动续期。
			p := map[string]any{
				"name":                 name,
				"type":                 "naive",
				"server":               target.addr,
				"port":                 cfg.Port,
				"username":             cfg.Username,
				"password":             cfg.Password,
				"protocol":             naiveProto,
				"udp":                  true,
				"udp-over-tcp":         true,
				"udp-over-tcp-version": 2,
			}
			if sni != "" {
				p["sni"] = sni
			}
			appendProxy(name, target.stack, "naive", naiveTransport(cfg.QUIC), false, p)
		}
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			name := nodeLabel(st, opts, "shadowtls-ss2022"+target.suffix)
			appendProxy(name, target.stack, "shadowtls_ss2022", clientTransportTCP, false, map[string]any{
				"name":                 name,
				"type":                 "ss",
				"server":               target.addr,
				"port":                 cfg.Port,
				"cipher":               cfg.SSMethod,
				"password":             cfg.SSPassword,
				"udp":                  true,
				"udp-over-tcp":         true,
				"udp-over-tcp-version": 2,
				"plugin":               "shadow-tls",
				"client-fingerprint":   "chrome",
				"plugin-opts": map[string]any{
					"host":     cfg.SNI,
					"password": cfg.STLSPassword,
					"version":  3,
				},
			})
		}
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		makeHU := func(name, addr string, isCDN bool) map[string]any {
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
			// Mihomo 不输出 ECH 配置字段，开启 ECH 时仅按普通 HTTPUpgrade TLS 连接。
			if sni != "" {
				p["servername"] = sni
			}
			if !isCDN && sha != "" {
				p["fingerprint"] = sha
			}
			return p
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				name := nodeLabel(st, opts, cdnNodeSuffix("vless-hu-ech", i, len(cdnAddrs)))
				appendProxy(name, "", "vless_httpupgrade_ech", "", true, makeHU(name, addr, true))
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				name := nodeLabel(st, opts, "vless-hu-ech"+target.suffix)
				appendProxy(name, target.stack, "vless_httpupgrade_ech", "", false, makeHU(name, target.addr, false))
			}
		}
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddrs, uuid, wsPath, kind, ok := resolveCloudflaredMultiParams(st); ok {
			for i, edgeAddr := range edgeAddrs {
				name := nodeLabel(st, opts, cdnNodeSuffix("cf-tunnel", i, len(edgeAddrs)))
				wsOpts := map[string]any{
					"path": wsPath,
					"headers": map[string]string{
						"Host": host,
					},
				}
				switch kind {
				case "vmess-ws":
					appendProxy(name, "", "cloudflared", "", true, map[string]any{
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
					appendProxy(name, "", "cloudflared", "", true, map[string]any{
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
	}

	return proxies, nodes
}

func buildMihomoProxyGroups(st *state.State, nodes []clientNodeMeta, includeReject bool) []mihomoProxyGroup {
	c := classifyClientNodes(nodes)
	names, v4Names, v6Names, cdnNames := c.allTags, c.v4Tags, c.v6Tags, c.cdnTags
	// Fallback 严格按稳定顺序排列：IPv4 直连在前，其次 CDN 优选，IPv6 在后。
	fallbackNames := make([]string, 0, len(names))
	fallbackNames = append(fallbackNames, v4Names...)
	fallbackNames = append(fallbackNames, cdnNames...)
	fallbackNames = append(fallbackNames, v6Names...)
	for _, n := range nodes {
		if !n.isCDN && n.stack != "v4" && n.stack != "v6" {
			fallbackNames = append(fallbackNames, n.tag)
		}
	}

	var autoGroupNames []string
	var autoGroups []mihomoProxyGroup
	if len(names) > 0 {
		if c.hasDualStack {
			autoGroupNames = append(autoGroupNames, ClientGroupAutoV4, ClientGroupAutoV6)
			autoGroups = append(autoGroups,
				mihomoProxyGroup{
					Name:      ClientGroupAutoV4,
					Type:      "url-test",
					Proxies:   v4Names,
					URL:       DefaultURLTestURL,
					Interval:  AutoURLTestIntervalSec,
					Tolerance: AutoURLTestTolerance,
				},
				mihomoProxyGroup{
					Name:      ClientGroupAutoV6,
					Type:      "url-test",
					Proxies:   v6Names,
					URL:       DefaultURLTestURL,
					Interval:  AutoURLTestIntervalSec,
					Tolerance: AutoURLTestTolerance,
				},
			)
		} else {
			autoGroupNames = append(autoGroupNames, ClientGroupAuto)
			autoGroups = append(autoGroups, mihomoProxyGroup{
				Name:      ClientGroupAuto,
				Type:      "url-test",
				Proxies:   names,
				URL:       DefaultURLTestURL,
				Interval:  AutoURLTestIntervalSec,
				Tolerance: AutoURLTestTolerance,
			})
		}
		if c.emitCapabilityGroups() {
			highSpeedProxies := make([]string, 0, len(c.udpTags)+1)
			highSpeedProxies = append(highSpeedProxies, c.udpTags...)
			// 禁 UDP 的公司/酒店 Wi-Fi 下全部高速 UDP 超时后无缝降级至稳定 TCP。
			highSpeedProxies = append(highSpeedProxies, ClientGroupStableTCP)
			autoGroupNames = append(autoGroupNames, ClientGroupStableTCP, ClientGroupHighSpeed)
			autoGroups = append(autoGroups,
				mihomoProxyGroup{
					Name:      ClientGroupStableTCP,
					Type:      "url-test",
					Proxies:   c.tcpTags,
					URL:       DefaultURLTestURL,
					Interval:  AutoURLTestIntervalSec,
					Tolerance: AutoURLTestTolerance,
				},
				mihomoProxyGroup{
					Name:     ClientGroupHighSpeed,
					Type:     "fallback",
					Proxies:  highSpeedProxies,
					URL:      DefaultURLTestURL,
					Interval: HighSpeedFallbackIntervalSec,
				},
			)
		}
		if (c.hasDualStack && len(cdnNames) > 0) || (!c.hasDualStack && len(cdnNames) > 1) {
			autoGroupNames = append(autoGroupNames, ClientGroupAutoCDN)
			autoGroups = append(autoGroups, mihomoProxyGroup{
				Name:      ClientGroupAutoCDN,
				Type:      "url-test",
				Proxies:   cdnNames,
				URL:       DefaultURLTestURL,
				Interval:  CDNURLTestIntervalSec,
				Tolerance: CDNURLTestTolerance,
			})
		}
		autoGroupNames = append(autoGroupNames, ClientGroupFallback)
		autoGroups = append(autoGroups, mihomoProxyGroup{
			Name:     ClientGroupFallback,
			Type:     "fallback",
			Proxies:  fallbackNames,
			URL:      DefaultURLTestURL,
			Interval: HighSpeedFallbackIntervalSec,
		})
	}

	proxyCandidates := make([]string, 0, len(autoGroupNames)+len(names)+1)
	if len(names) > 0 {
		proxyCandidates = append(proxyCandidates, autoGroupNames...)
		proxyCandidates = append(proxyCandidates, names...)
	}
	proxyCandidates = append(proxyCandidates, "DIRECT")

	groups := []mihomoProxyGroup{
		{
			Name:    ClientGroupProxy,
			Type:    "select",
			Proxies: proxyCandidates,
		},
	}
	groups = append(groups, autoGroups...)

	for _, tag := range presetServiceGroups(st) {
		members := make([]string, 0, len(autoGroupNames)+len(names)+2)
		members = append(members, ClientGroupProxy)
		if len(names) > 0 {
			members = append(members, autoGroupNames...)
			members = append(members, names...)
		}
		members = append(members, "DIRECT")
		groups = append(groups, mihomoProxyGroup{
			Name:    clientGroupDisplayName(tag),
			Type:    "select",
			Proxies: members,
		})
	}

	finalCandidates := make([]string, 0, 2+len(autoGroupNames)+len(names))
	seenFinal := make(map[string]struct{}, 2+len(autoGroupNames)+len(names))
	addFinal := func(tag string) {
		if tag == "" {
			return
		}
		if _, dup := seenFinal[tag]; dup {
			return
		}
		seenFinal[tag] = struct{}{}
		finalCandidates = append(finalCandidates, tag)
	}
	if normalizeClientFinalPolicy(st) == routing.OutboundDirect {
		addFinal(ClientGroupDirect)
		addFinal(ClientGroupProxy)
	} else {
		addFinal(ClientGroupProxy)
		addFinal(ClientGroupDirect)
	}
	for _, g := range autoGroupNames {
		addFinal(g)
	}
	for _, n := range names {
		addFinal(n)
	}

	groups = append(groups,
		mihomoProxyGroup{
			Name:    ClientGroupDirect,
			Type:    "select",
			Proxies: []string{"DIRECT", ClientGroupProxy},
		},
		mihomoProxyGroup{
			Name:    ClientGroupFinal,
			Type:    "select",
			Proxies: finalCandidates,
		},
	)
	if includeReject {
		groups = append(groups, mihomoProxyGroup{
			Name:    ClientGroupReject,
			Type:    "select",
			Proxies: []string{"REJECT", "DIRECT"},
		})
	}
	return groups
}

// mihomoIPv4OnlyDirectCNIPv6GuardRule 在订阅判定为纯 IPv4（effective_ipv6=false）时插在 RULE-SET,cnip 正前方，
// 仅对无域名的国内公网裸 IPv6（如微信 HTTPDNS、P2P/STUN）执行 REJECT 快失败，防止 Clash Verge Rev 等客户端开启全局
// IPv6 开关强行覆写 ipv6: true 后出现直连 IPv6 黑洞与零流量堆积，迫使应用毫秒级回落 IPv4；
// 域名流量（含 FakeIP/SNI 还原域名）、私网/Tailscale IPv6（非 2000::/3 且由 private 优先直连）与海外 IPv6 均不受影响。
const mihomoIPv4OnlyDirectCNIPv6GuardRule = "AND,((NOT,((DOMAIN-REGEX,.))),(IP-CIDR6,2000::/3,no-resolve),(RULE-SET,cnip)),REJECT"

func buildMihomoRules(effectiveRules []routing.RuleSpec, ipv6Enabled bool) []string {
	var rules []string
	for _, r := range effectiveRules {
		target := mihomoTarget(r.Outbound)
		if r.Final {
			rules = append(rules, "MATCH,"+ClientGroupFinal)
			continue
		}
		for _, tag := range r.RuleSets {
			// cnip 排在 proxy 之后，省略 no-resolve 以便冷门国内域名解析后精准直连并由 direct-nameserver 获取国内 CDN IP。
			if tag == "cnip" && r.Outbound == routing.OutboundDirect && !ipv6Enabled {
				rules = append(rules, mihomoIPv4OnlyDirectCNIPv6GuardRule)
			}
			if isIPRuleset(tag) && tag != "cnip" {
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
	return clientGroupTarget(outbound)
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
