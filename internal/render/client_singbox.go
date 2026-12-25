package render

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

// RenderClientSingBox 从单一事实状态渲染符合 sing-box >= 1.14（前瞻兼容 1.15）
// 零弃用规范的客户端 config.json，使用新版 TUN（省略 stack）、对象化 DNS（evaluate + match_response + optimistic）、
// 顶层 http_clients、.srs 二进制规则集与 store_dns/store_fakeip 缓存。
func RenderClientSingBox(st *state.State, opts ClientRenderOptions) ([]byte, error) {
	if err := validateClientState(st); err != nil {
		return nil, err
	}

	serverAddr := resolveClientServerAddr(st, opts)
	filter := buildProtocolFilter(opts)
	nodeOutbounds, nodeTags := buildClientSingBoxNodeOutbounds(st, opts, serverAddr, filter)
	outbounds := buildClientSingBoxOutbounds(st, nodeOutbounds, nodeTags)

	rsTags := collectClientRuleSetTags(st)
	resolvedSets, err := resolveClientRulesets(st, opts, rsTags)
	if err != nil {
		return nil, err
	}

	cfg := map[string]any{
		"$schema": SingBoxSchemaURL,
		"log": map[string]any{
			"level":     "info",
			"timestamp": true,
		},
		"dns": buildClientSingBoxDNS(st),
		"http_clients": []map[string]any{
			{
				"tag":    DefaultHTTPClientTag,
				"detour": routing.OutboundDirect,
			},
			{
				"tag":    DefaultProxyHTTPClientTag,
				"detour": routing.OutboundProxy,
			},
		},
		"inbounds":     buildClientSingBoxInbounds(),
		"outbounds":    outbounds,
		"route":        buildClientSingBoxRoute(st, resolvedSets),
		"experimental": buildClientSingBoxExperimental(),
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal client sing-box config: %w", err)
	}
	return append(raw, '\n'), nil
}

func buildClientSingBoxInbounds() []map[string]any {
	return []map[string]any{
		{
			// sing-box 1.14+ TUN 省略 stack 字段以启用内置高性能 TCP/IP 栈。
			"type":         "tun",
			"tag":          "tun-in",
			"address":      []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"auto_route":   true,
			"strict_route": true,
			"mtu":          1400,
		},
		{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      "127.0.0.1",
			"listen_port": DefaultClientMixedPort,
		},
	}
}

func buildClientSingBoxDNS(st *state.State) map[string]any {
	rules := []map[string]any{
		{
			"rule_set": []string{"private"},
			"action":   "route",
			"server":   "dns-local",
		},
		{
			"rule_set": []string{ClientFakeIPRulesetTag},
			"action":   "route",
			"server":   "dns-local",
		},
	}
	if st.Routing.ClientProfile.BlockAds {
		rules = append(rules, map[string]any{
			"rule_set": []string{"ads"},
			"action":   "reject",
		})
	}
	rules = append(rules,
		map[string]any{
			"rule_set": []string{"cn"},
			"action":   "route",
			"server":   "dns-local",
		},
		map[string]any{
			"action": "evaluate",
			"server": "dns-local",
			"tag":    "eval-local",
		},
		map[string]any{
			"match_response": "eval-local",
			"rule_set":       []string{"cnip"},
			"action":         "respond",
		},
		map[string]any{
			"query_type": []string{"A", "AAAA"},
			"action":     "route",
			"server":     "dns-fakeip",
		},
	)

	return map[string]any{
		"servers": []map[string]any{
			{
				"type": "local",
				"tag":  "dns-local",
			},
			{
				"type":   "https",
				"tag":    "dns-remote",
				"server": "1.1.1.1",
				"detour": routing.OutboundProxy,
			},
			{
				"type":        "fakeip",
				"tag":         "dns-fakeip",
				"inet4_range": "198.18.0.0/15",
				"inet6_range": "fc00::/18",
			},
		},
		"rules":           rules,
		"final":           "dns-remote",
		"optimistic":      true,
		"reverse_mapping": true,
	}
}

func buildClientSingBoxNodeOutbounds(st *state.State, opts ClientRenderOptions, serverAddr string, filter map[string]bool) ([]map[string]any, []string) {
	var outbounds []map[string]any
	var nodeTags []string

	appendNode := func(tag string, ob map[string]any) {
		outbounds = append(outbounds, ob)
		nodeTags = append(nodeTags, tag)
	}

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		tag := nodeLabel(st, opts, "vless-reality")
		reality := map[string]any{
			"enabled":    true,
			"public_key": cfg.PublicKey,
		}
		if cfg.ShortID != "" {
			reality["short_id"] = cfg.ShortID
		}
		appendNode(tag, map[string]any{
			"type":        "vless",
			"tag":         tag,
			"server":      serverAddr,
			"server_port": cfg.Port,
			"uuid":        cfg.UUID,
			"flow":        "xtls-rprx-vision",
			"tls": map[string]any{
				"enabled":     true,
				"server_name": cfg.SNI,
				"utls": map[string]any{
					"enabled":     true,
					"fingerprint": "chrome",
				},
				"reality": reality,
			},
		})
	}

	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") {
		tag := nodeLabel(st, opts, "hysteria2")
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		ob := map[string]any{
			"type":     "hysteria2",
			"tag":      tag,
			"server":   serverAddr,
			"password": cfg.Password,
			"tls":      buildClientTLS(sni, pin, []string{"h3"}),
		}
		if hops := normalizeHopPortsColon(cfg.HopPorts); len(hops) > 0 {
			// sing-box 1.14+ Hysteria-2 出站中 server_ports 与 server_port 互斥，且端口范围必须使用冒号分隔（如 "20000:30000"）。
			ob["server_ports"] = hops
			if interval, maxInterval := resolveHopIntervals(cfg.HopIntervalMax); maxInterval != "" {
				ob["hop_interval"] = interval
				ob["hop_interval_max"] = maxInterval
			}
		} else {
			ob["server_port"] = cfg.Port
		}
		if cfg.Obfs.Type != "" && cfg.Obfs.Password != "" {
			obfs := map[string]any{
				"type":     cfg.Obfs.Type,
				"password": cfg.Obfs.Password,
			}
			if cfg.Obfs.Type == "gecko" {
				if cfg.Obfs.MinPacketSize > 0 {
					obfs["min_packet_size"] = cfg.Obfs.MinPacketSize
				}
				if cfg.Obfs.MaxPacketSize > 0 {
					obfs["max_packet_size"] = cfg.Obfs.MaxPacketSize
				}
			}
			ob["obfs"] = obfs
		}
		if cfg.BBRProfile != "" {
			ob["bbr_profile"] = cfg.BBRProfile
		}
		appendNode(tag, ob)
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		tag := nodeLabel(st, opts, "anytls")
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		appendNode(tag, map[string]any{
			"type":        "anytls",
			"tag":         tag,
			"server":      serverAddr,
			"server_port": cfg.Port,
			"password":    cfg.Password,
			"tls":         buildClientTLS(sni, pin, nil),
		})
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		makeTUIC := func(tag string, port int) map[string]any {
			return map[string]any{
				"type":               "tuic",
				"tag":                tag,
				"server":             serverAddr,
				"server_port":        port,
				"uuid":               cfg.UUID,
				"password":           cfg.Password,
				"congestion_control": "bbr",
				"udp_relay_mode":     "native",
				"heartbeat":          "10s",
				"tls":                buildClientTLS(sni, pin, []string{"h3"}),
			}
		}
		primaryTag := nodeLabel(st, opts, "tuic-v5")
		appendNode(primaryTag, makeTUIC(primaryTag, cfg.Port))
		for _, ep := range cfg.ExtraPorts {
			extraTag := nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d", ep))
			appendNode(extraTag, makeTUIC(extraTag, ep))
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		tag := nodeLabel(st, opts, "vmess-ws")
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		transport := map[string]any{
			"type": "ws",
			"path": wsPath,
		}
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			transport["headers"] = map[string]any{
				"Host": host,
			}
		}
		ob := map[string]any{
			"type":        "vmess",
			"tag":         tag,
			"server":      addr,
			"server_port": cfg.Port,
			"uuid":        cfg.UUID,
			"security":    "auto",
			"transport":   transport,
		}
		if cfg.TLS {
			sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
			if host := strings.TrimSpace(cfg.CDNHost); host != "" {
				sni = host
			}
			ob["tls"] = buildClientTLS(sni, pin, nil)
		}
		appendNode(tag, ob)
	}

	if cfg := st.Protocols.Naive; cfg.Enabled && allowsProto(filter, "naive") {
		tag := nodeLabel(st, opts, "naive")
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		ob := map[string]any{
			"type":        "naive",
			"tag":         tag,
			"server":      serverAddr,
			"server_port": cfg.Port,
			"username":    cfg.Username,
			"password":    cfg.Password,
			"quic":        cfg.QUIC,
			"tls":         buildClientTLS(sni, pin, nil),
		}
		appendNode(tag, ob)
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		tag := nodeLabel(st, opts, "shadowtls-ss2022")
		stlsTag := tag + "-stls"
		// ShadowTLS 作为底层 detour 出站，不直接列入策略组候选节点。
		outbounds = append(outbounds, map[string]any{
			"type":        "shadowtls",
			"tag":         stlsTag,
			"server":      serverAddr,
			"server_port": cfg.Port,
			"version":     3,
			"password":    cfg.STLSPassword,
			"tls": map[string]any{
				"enabled":     true,
				"server_name": cfg.SNI,
				"utls": map[string]any{
					"enabled":     true,
					"fingerprint": "chrome",
				},
			},
		})
		appendNode(tag, map[string]any{
			"type":     "shadowsocks",
			"tag":      tag,
			"method":   cfg.SSMethod,
			"password": cfg.SSPassword,
			"detour":   stlsTag,
		})
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		tag := nodeLabel(st, opts, "vless-hu-ech")
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		transport := map[string]any{
			"type": "httpupgrade",
			"path": huPath,
		}
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			transport["host"] = host
		}
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		if host := strings.TrimSpace(cfg.CDNHost); host != "" {
			sni = host
		}
		tls := buildClientTLS(sni, pin, nil)
		if cfg.ECHEnabled {
			ech := map[string]any{
				"enabled": true,
			}
			if cfgs := parseECHKeyLines(cfg.ECHConfig); len(cfgs) > 0 {
				ech["config"] = cfgs
			}
			if sni != "" {
				ech["query_server_name"] = sni
			}
			tls["ech"] = ech
		}
		appendNode(tag, map[string]any{
			"type":        "vless",
			"tag":         tag,
			"server":      addr,
			"server_port": cfg.Port,
			"uuid":        cfg.UUID,
			"transport":   transport,
			"tls":         tls,
		})
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddr, uuid, wsPath, kind, ok := resolveCloudflaredParams(st); ok {
			tag := nodeLabel(st, opts, "cf-tunnel")
			tls := buildClientTLS(host, "", nil)
			var ob map[string]any
			switch kind {
			case "vmess-ws":
				ob = map[string]any{
					"type":        "vmess",
					"tag":         tag,
					"server":      edgeAddr,
					"server_port": 443,
					"uuid":        uuid,
					"security":    "auto",
					"transport": map[string]any{
						"type": "ws",
						"path": wsPath,
						"headers": map[string]any{
							"Host": host,
						},
					},
					"tls": tls,
				}
			case "vless-httpupgrade":
				ob = map[string]any{
					"type":        "vless",
					"tag":         tag,
					"server":      edgeAddr,
					"server_port": 443,
					"uuid":        uuid,
					"transport": map[string]any{
						"type": "httpupgrade",
						"path": wsPath,
						"host": host,
					},
					"tls": tls,
				}
			default:
				ob = map[string]any{
					"type":        "vless",
					"tag":         tag,
					"server":      edgeAddr,
					"server_port": 443,
					"uuid":        uuid,
					"transport": map[string]any{
						"type": "ws",
						"path": wsPath,
						"headers": map[string]any{
							"Host": host,
						},
					},
					"tls": tls,
				}
			}
			appendNode(tag, ob)
		}
	}

	return outbounds, nodeTags
}

func buildClientSingBoxOutbounds(st *state.State, nodeOutbounds []map[string]any, nodeTags []string) []map[string]any {
	outbounds := make([]map[string]any, 0, len(nodeOutbounds)+10)

	proxyMembers := make([]string, 0, len(nodeTags)+2)
	if len(nodeTags) > 0 {
		proxyMembers = append(proxyMembers, "auto")
		proxyMembers = append(proxyMembers, nodeTags...)
	}
	proxyMembers = append(proxyMembers, routing.OutboundDirect)

	proxyDefault := routing.OutboundDirect
	if len(nodeTags) > 0 {
		proxyDefault = "auto"
	}
	outbounds = append(outbounds, map[string]any{
		"type":      "selector",
		"tag":       routing.OutboundProxy,
		"outbounds": proxyMembers,
		"default":   proxyDefault,
	})

	if len(nodeTags) > 0 {
		outbounds = append(outbounds, map[string]any{
			"type":      "urltest",
			"tag":       "auto",
			"outbounds": nodeTags,
			"url":       DefaultURLTestURL,
			"interval":  "5m",
			"tolerance": 50,
		})
	}

	for _, groupTag := range presetServiceGroups(st) {
		members := make([]string, 0, len(nodeTags)+3)
		members = append(members, routing.OutboundProxy)
		if len(nodeTags) > 0 {
			members = append(members, "auto")
			members = append(members, nodeTags...)
		}
		members = append(members, routing.OutboundDirect)
		outbounds = append(outbounds, map[string]any{
			"type":      "selector",
			"tag":       groupTag,
			"outbounds": members,
			"default":   routing.OutboundProxy,
		})
	}

	outbounds = append(outbounds, nodeOutbounds...)
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  routing.OutboundDirect,
	})
	return outbounds
}

func buildClientSingBoxRoute(st *state.State, resolvedSets []routing.ResolvedRuleset) map[string]any {
	rules := []map[string]any{
		{"action": "sniff"},
		{"protocol": "dns", "action": "hijack-dns"},
	}

	for _, r := range routing.EffectiveClientRules(st) {
		if r.Final {
			continue
		}
		if rule, ok := buildMatchRule(r.RuleSets, r.Domains, r.IPCIDRs, r.Outbound); ok {
			rules = append(rules, rule)
		}
	}

	ruleSets := make([]map[string]any, 0, len(resolvedSets))
	for _, rs := range resolvedSets {
		ruleSets = append(ruleSets, map[string]any{
			"type":   "remote",
			"tag":    rs.LogicalName,
			"format": "binary",
			"url":    rs.SRSURL,
		})
	}

	return map[string]any{
		"default_domain_resolver": map[string]any{
			"server": "dns-local",
		},
		"default_http_client":   DefaultHTTPClientTag,
		"auto_detect_interface": true,
		"rules":                 rules,
		"rule_set":              ruleSets,
		"final":                 normalizeClientFinalPolicy(st),
	}
}

func buildClientSingBoxExperimental() map[string]any {
	return map[string]any{
		"cache_file": map[string]any{
			"enabled":      true,
			"store_dns":    true,
			"store_fakeip": true,
		},
	}
}
