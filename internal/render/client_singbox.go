package render

import (
	"encoding/json"
	"fmt"
	"slices"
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

	filter := buildProtocolFilter(opts)
	nodeOutbounds, nodes := buildClientSingBoxNodeOutbounds(st, opts, filter)
	outbounds := buildClientSingBoxOutbounds(st, nodeOutbounds, nodes)

	rsTags := collectClientRuleSetTags(st)
	resolvedSets, err := resolveClientRulesets(st, opts, rsTags)
	if err != nil {
		return nil, err
	}

	ipv6Enabled := isClientIPv6Enabled(st, opts)
	subHost := resolveSubscriptionDirectHost(st, opts)

	cfg := map[string]any{
		"$schema": SingBoxSchemaURL,
		"log": map[string]any{
			"level":     "info",
			"timestamp": true,
		},
		"dns": buildClientSingBoxDNS(st, ipv6Enabled, subHost),
		"http_clients": []map[string]any{
			{
				// sing-box 1.14.11 run 拒绝指向空 direct 出站的 detour，省略即走默认直连拨号。
				"tag": DefaultHTTPClientTag,
			},
			{
				"tag":    DefaultProxyHTTPClientTag,
				"detour": ClientGroupProxy,
			},
		},
		"inbounds":     buildClientSingBoxInbounds(ipv6Enabled),
		"outbounds":    outbounds,
		"route":        buildClientSingBoxRoute(st, resolvedSets, ipv6Enabled, subHost),
		"experimental": buildClientSingBoxExperimental(),
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal client sing-box config: %w", err)
	}
	return append(raw, '\n'), nil
}

func buildClientSingBoxInbounds(ipv6Enabled bool) []map[string]any {
	tunAddrs := []string{"172.19.0.1/30"}
	// 排除私网与非物理组网网段，防止 auto_detect_interface 将内网/VPN 流量强绑至物理默认网卡；
	// 刻意跳过 172.19.0.0/16 与 fc00::/7 整体，避开 TUN 自身地址及 FakeIP 网段。
	excludeAddrs := []string{
		"10.0.0.0/8",
		"100.64.0.0/10",
		"169.254.0.0/16",
		"172.16.0.0/15",
		"172.18.0.0/16",
		"172.20.0.0/14",
		"172.24.0.0/13",
		"192.168.0.0/16",
	}
	if ipv6Enabled {
		tunAddrs = append(tunAddrs, "fdfe:dcba:9876::1/126")
		excludeAddrs = append(excludeAddrs, "fe80::/10", "fd7a:115c:a1e0::/48")
	}
	return []map[string]any{
		{
			// sing-box 1.14+ TUN 省略 stack 字段以启用内置高性能 TCP/IP 栈。
			"type":                  "tun",
			"tag":                   "tun-in",
			"address":               tunAddrs,
			"auto_route":            true,
			"strict_route":          true,
			"route_exclude_address": excludeAddrs,
			"mtu":                   1400,
		},
		{
			"type":        "mixed",
			"tag":         "mixed-in",
			"listen":      "127.0.0.1",
			"listen_port": DefaultClientMixedPort,
		},
	}
}

func buildClientSingBoxDNS(st *state.State, ipv6Enabled bool, subHost string) map[string]any {
	rules := []map[string]any{
		{
			"rule_set": []string{"private"},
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
	// 纯 IPv4 客户端直接对非私网 AAAA 返回空 NOERROR，阻断应用拿到公网 IPv6 后在无 IPv6 网卡上超时黑洞。
	if !ipv6Enabled {
		rules = append(rules, map[string]any{
			"query_type": []string{"AAAA"},
			"action":     "predefined",
			"rcode":      "NOERROR",
		})
	}
	if subHost != "" {
		rules = append(rules, map[string]any{
			"domain": []string{subHost},
			"action": "route",
			"server": "dns-local",
		})
	}
	rules = append(rules, map[string]any{
		"rule_set": []string{ClientFakeIPRulesetTag},
		"action":   "route",
		"server":   "dns-local",
	})
	fakeIPQueryTypes := []string{"A"}
	if ipv6Enabled {
		fakeIPQueryTypes = []string{"A", "AAAA"}
	}
	customDirectDomains, customProxyDomains := collectClientCustomDomainRules(st)
	if len(customDirectDomains) > 0 {
		rules = append(rules, map[string]any{
			"domain_suffix": customDirectDomains,
			"action":        "route",
			"server":        "dns-local",
		})
	}
	if len(customProxyDomains) > 0 {
		rules = append(rules,
			map[string]any{
				"domain_suffix": customProxyDomains,
				"query_type":    fakeIPQueryTypes,
				"action":        "route",
				"server":        "dns-fakeip",
			},
			map[string]any{
				"domain_suffix": customProxyDomains,
				"action":        "route",
				"server":        "dns-remote",
			},
		)
	}
	rules = append(rules, map[string]any{
		"rule_set": collectClientDirectDomainRuleSets(st),
		"action":   "route",
		"server":   "dns-local",
	})
	// 已知海外域名 A/AAAA 直接返回 FakeIP，其余查询类型（HTTPS/SVCB/SOA/TXT 等）直走远端 DNS，避免泄漏至国内本地 DNS。
	if proxyDomainSets := collectClientProxyDomainRuleSets(st); len(proxyDomainSets) > 0 {
		rules = append(rules,
			map[string]any{
				"rule_set":   proxyDomainSets,
				"query_type": fakeIPQueryTypes,
				"action":     "route",
				"server":     "dns-fakeip",
			},
			map[string]any{
				"rule_set": proxyDomainSets,
				"action":   "route",
				"server":   "dns-remote",
			},
		)
	}
	// 仅对 A/AAAA 查询执行本地 DNS 试探；未知域名的非 A/AAAA 查询直接落入 final: dns-remote。
	rules = append(rules,
		map[string]any{
			"query_type": fakeIPQueryTypes,
			"action":     "evaluate",
			"server":     "dns-local",
			"tag":        "eval-local",
		},
		map[string]any{
			"match_response": "eval-local",
			"ip_is_private":  true,
			"action":         "respond",
		},
		map[string]any{
			"match_response": "eval-local",
			"rule_set":       []string{"cnip"},
			"action":         "respond",
		},
		map[string]any{
			"query_type": fakeIPQueryTypes,
			"action":     "route",
			"server":     "dns-fakeip",
		},
	)

	fakeIPServer := map[string]any{
		"type":        "fakeip",
		"tag":         "dns-fakeip",
		"inet4_range": "198.18.0.0/15",
	}
	if ipv6Enabled {
		fakeIPServer["inet6_range"] = "fc00::/18"
	}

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
				"detour": ClientGroupProxy,
			},
			fakeIPServer,
		},
		"rules":           rules,
		"final":           "dns-remote",
		"optimistic":      true,
		"reverse_mapping": true,
	}
}

func buildClientSingBoxNodeOutbounds(st *state.State, opts ClientRenderOptions, filter map[string]bool) ([]map[string]any, []clientNodeMeta) {
	var outbounds []map[string]any
	var nodes []clientNodeMeta

	appendNode := func(tag, stack, proto, transport string, isCDN bool, ob map[string]any) {
		outbounds = append(outbounds, ob)
		nodes = append(nodes, clientNodeMeta{
			tag:       tag,
			stack:     stack,
			isCDN:     isCDN,
			proto:     proto,
			transport: transport,
		})
	}

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			tag := nodeLabel(st, opts, "vless-reality"+target.suffix)
			reality := map[string]any{
				"enabled":    true,
				"public_key": cfg.PublicKey,
			}
			if cfg.ShortID != "" {
				reality["short_id"] = cfg.ShortID
			}
			appendNode(tag, target.stack, "vless_reality", clientTransportTCP, false, map[string]any{
				"type":        "vless",
				"tag":         tag,
				"server":      target.addr,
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
	}

	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") {
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			tag := nodeLabel(st, opts, "hysteria2"+target.suffix)
			ob := map[string]any{
				"type":     "hysteria2",
				"tag":      tag,
				"server":   target.addr,
				"password": cfg.Password,
				"tls":      buildClientTLS(sni, pin, []string{"h3"}),
			}
			if hops := normalizeHopPortsColon(cfg.HopPorts); len(hops) > 0 {
				// sing-box 1.14+ Hysteria2 出站中 server_ports 与 server_port 互斥，且端口范围必须使用冒号分隔（如 "20000:30000"）。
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
			if cfg.UpMbps > 0 && cfg.DownMbps > 0 {
				ob["up_mbps"] = cfg.UpMbps
				ob["down_mbps"] = cfg.DownMbps
			} else if cfg.BBRProfile != "" {
				ob["bbr_profile"] = cfg.BBRProfile
			}
			appendNode(tag, target.stack, "hysteria2", clientTransportUDP, false, ob)
		}
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			tag := nodeLabel(st, opts, "anytls"+target.suffix)
			appendNode(tag, target.stack, "anytls", clientTransportTCP, false, map[string]any{
				"type":        "anytls",
				"tag":         tag,
				"server":      target.addr,
				"server_port": cfg.Port,
				"password":    cfg.Password,
				"tls":         buildClientTLS(sni, pin, nil),
			})
		}
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, _, pin := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			makeTUIC := func(tag string, port int) map[string]any {
				return map[string]any{
					"type":               "tuic",
					"tag":                tag,
					"server":             target.addr,
					"server_port":        port,
					"uuid":               cfg.UUID,
					"password":           cfg.Password,
					"congestion_control": "bbr",
					"udp_relay_mode":     "native",
					"heartbeat":          "10s",
					"tls":                buildClientTLS(sni, pin, []string{"h3"}),
				}
			}
			primaryTag := nodeLabel(st, opts, "tuic-v5"+target.suffix)
			appendNode(primaryTag, target.stack, "tuic_v5", clientTransportUDP, false, makeTUIC(primaryTag, cfg.Port))
			for _, ep := range cfg.ExtraPorts {
				extraTag := nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d%s", ep, target.suffix))
				appendNode(extraTag, target.stack, "tuic_v5", clientTransportUDP, false, makeTUIC(extraTag, ep))
			}
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		makeVMess := func(tag, addr string, isCDN bool) map[string]any {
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
				if isCDN {
					pin = ""
				}
				ob["tls"] = buildClientTLS(sni, pin, nil)
			}
			return ob
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				tag := nodeLabel(st, opts, cdnNodeSuffix("vmess-ws", i, len(cdnAddrs)))
				appendNode(tag, "", "vmess_ws", "", true, makeVMess(tag, addr, true))
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				tag := nodeLabel(st, opts, "vmess-ws"+target.suffix)
				appendNode(tag, target.stack, "vmess_ws", "", false, makeVMess(tag, target.addr, false))
			}
		}
	}

	if cfg := st.Protocols.Naive; cfg.Enabled && allowsProto(filter, "naive") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, "") {
			tag := nodeLabel(st, opts, "naive"+target.suffix)
			appendNode(tag, target.stack, "naive", naiveTransport(cfg.QUIC), false, map[string]any{
				"type":        "naive",
				"tag":         tag,
				"server":      target.addr,
				"server_port": cfg.Port,
				"username":    cfg.Username,
				"password":    cfg.Password,
				"quic":        cfg.QUIC,
				"udp_over_tcp": map[string]any{
					"enabled": true,
					"version": 2,
				},
				// NaiveProxy uses public CA certs; omit pinning to align with Mihomo and support auto-renewal.
				"tls": buildClientTLS(sni, "", nil),
			})
		}
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			tag := nodeLabel(st, opts, "shadowtls-ss2022"+target.suffix)
			stlsTag := tag + "-stls"
			// ShadowTLS 作为底层 detour 出站，不直接列入策略组候选节点。
			outbounds = append(outbounds, map[string]any{
				"type":        "shadowtls",
				"tag":         stlsTag,
				"server":      target.addr,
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
			appendNode(tag, target.stack, "shadowtls_ss2022", clientTransportTCP, false, map[string]any{
				"type":     "shadowsocks",
				"tag":      tag,
				"method":   cfg.SSMethod,
				"password": cfg.SSPassword,
				"detour":   stlsTag,
				"udp_over_tcp": map[string]any{
					"enabled": true,
					"version": 2,
				},
			})
		}
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		makeHU := func(tag, addr string, isCDN bool) map[string]any {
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
			if isCDN {
				pin = ""
			}
			tls := buildClientTLS(sni, pin, nil)
			if cfg.ECHEnabled {
				ech := map[string]any{
					"enabled": true,
				}
				if cfgs := parseECHKeyLines(cfg.ECHConfig); len(cfgs) > 0 {
					ech["config"] = cfgs
				} else if sni != "" {
					// 已提供内联 ech.config 时不再输出冗余的 query_server_name。
					ech["query_server_name"] = sni
				}
				tls["ech"] = ech
			}
			return map[string]any{
				"type":        "vless",
				"tag":         tag,
				"server":      addr,
				"server_port": cfg.Port,
				"uuid":        cfg.UUID,
				"transport":   transport,
				"tls":         tls,
			}
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				tag := nodeLabel(st, opts, cdnNodeSuffix("vless-hu-ech", i, len(cdnAddrs)))
				appendNode(tag, "", "vless_httpupgrade_ech", "", true, makeHU(tag, addr, true))
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				tag := nodeLabel(st, opts, "vless-hu-ech"+target.suffix)
				appendNode(tag, target.stack, "vless_httpupgrade_ech", "", false, makeHU(tag, target.addr, false))
			}
		}
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddrs, uuid, wsPath, kind, ok := resolveCloudflaredMultiParams(st); ok {
			for i, edgeAddr := range edgeAddrs {
				tag := nodeLabel(st, opts, cdnNodeSuffix("cf-tunnel", i, len(edgeAddrs)))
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
				appendNode(tag, "", "cloudflared", "", true, ob)
			}
		}
	}

	return outbounds, nodes
}

func makeClientURLTestOutbound(tag string, memberTags []string, interval string, tolerance int) map[string]any {
	return map[string]any{
		"type":         "urltest",
		"tag":          tag,
		"outbounds":    memberTags,
		"url":          DefaultURLTestURL,
		"interval":     interval,
		"idle_timeout": "30m",
		"tolerance":    tolerance,
	}
}

func buildClientSingBoxOutbounds(st *state.State, nodeOutbounds []map[string]any, nodes []clientNodeMeta) []map[string]any {
	c := classifyClientNodes(nodes)
	nodeTags, v4Tags, v6Tags, cdnTags := c.allTags, c.v4Tags, c.v6Tags, c.cdnTags
	outbounds := make([]map[string]any, 0, len(nodeOutbounds)+14)

	var autoGroupTags []string
	var autoGroupOutbounds []map[string]any
	if len(nodeTags) > 0 {
		if c.hasDualStack {
			autoGroupTags = append(autoGroupTags, ClientGroupAutoV4, ClientGroupAutoV6)
			autoGroupOutbounds = append(autoGroupOutbounds,
				makeClientURLTestOutbound(ClientGroupAutoV4, v4Tags, AutoURLTestIntervalSB, AutoURLTestTolerance),
				makeClientURLTestOutbound(ClientGroupAutoV6, v6Tags, AutoURLTestIntervalSB, AutoURLTestTolerance),
			)
		} else {
			autoGroupTags = append(autoGroupTags, ClientGroupAuto)
			autoGroupOutbounds = append(autoGroupOutbounds, makeClientURLTestOutbound(ClientGroupAuto, nodeTags, AutoURLTestIntervalSB, AutoURLTestTolerance))
		}
		if c.emitCapabilityGroups() {
			autoGroupTags = append(autoGroupTags, ClientGroupStableTCP, ClientGroupHighSpeed)
			autoGroupOutbounds = append(autoGroupOutbounds,
				makeClientURLTestOutbound(ClientGroupStableTCP, c.tcpTags, AutoURLTestIntervalSB, AutoURLTestTolerance),
				// 🚄 高速吞吐仅含高速 UDP 节点，避免优质线路 TCP 延迟低 10ms 抢走高速组。
				makeClientURLTestOutbound(ClientGroupHighSpeed, c.udpTags, HighSpeedURLTestIntervalSB, HighSpeedURLTestToleranceSB),
			)
		}
		if (c.hasDualStack && len(cdnTags) > 0) || (!c.hasDualStack && len(cdnTags) > 1) {
			autoGroupTags = append(autoGroupTags, ClientGroupAutoCDN)
			autoGroupOutbounds = append(autoGroupOutbounds, makeClientURLTestOutbound(ClientGroupAutoCDN, cdnTags, CDNURLTestIntervalSB, CDNURLTestTolerance))
		}
	}

	proxyMembers := make([]string, 0, len(autoGroupTags)+len(nodeTags)+1)
	proxyMembers = append(proxyMembers, autoGroupTags...)
	proxyMembers = append(proxyMembers, nodeTags...)
	proxyMembers = append(proxyMembers, ClientGroupDirect)

	proxyDefault := ClientGroupDirect
	if len(autoGroupTags) > 0 {
		proxyDefault = autoGroupTags[0]
	}
	outbounds = append(outbounds, map[string]any{
		"type":      "selector",
		"tag":       ClientGroupProxy,
		"outbounds": proxyMembers,
		"default":   proxyDefault,
	})
	outbounds = append(outbounds, autoGroupOutbounds...)

	for _, groupTag := range presetServiceGroups(st) {
		members := make([]string, 0, len(autoGroupTags)+len(nodeTags)+2)
		members = append(members, ClientGroupProxy)
		members = append(members, autoGroupTags...)
		members = append(members, nodeTags...)
		members = append(members, ClientGroupDirect)
		outbounds = append(outbounds, map[string]any{
			"type":      "selector",
			"tag":       clientGroupDisplayName(groupTag),
			"outbounds": members,
			"default":   ClientGroupProxy,
		})
	}

	finalMembers := make([]string, 0, len(autoGroupTags)+len(nodeTags)+2)
	finalMembers = append(finalMembers, ClientGroupProxy)
	finalMembers = append(finalMembers, autoGroupTags...)
	finalMembers = append(finalMembers, nodeTags...)
	finalMembers = append(finalMembers, ClientGroupDirect)

	finalDefault := ClientGroupDirect
	if normalizeClientFinalPolicy(st) == routing.OutboundProxy && len(nodeTags) > 0 {
		finalDefault = ClientGroupProxy
	}
	outbounds = append(outbounds, map[string]any{
		"type":      "selector",
		"tag":       ClientGroupFinal,
		"outbounds": finalMembers,
		"default":   finalDefault,
	})

	outbounds = append(outbounds, nodeOutbounds...)
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  ClientGroupDirect,
	})
	return outbounds
}

// clientSingBoxOutbound 保留 block/reject 逻辑键，使 buildMatchRule 继续输出 sing-box 1.14 action: "reject"。
func clientSingBoxOutbound(outbound string) string {
	lower := strings.ToLower(strings.TrimSpace(outbound))
	if lower == routing.OutboundBlock || lower == routing.OutboundReject {
		return lower
	}
	return clientGroupTarget(outbound)
}

// collectClientProxyDomainRuleSets 从当前生效客户端规则派生需前置走 FakeIP 的海外域名规则集，
// 排除直连/拦截出站（含 full 预设的 apple/microsoft/google 国内子集）、内置保留集与 IP 规则集。
func collectClientProxyDomainRuleSets(st *state.State) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, r := range routing.EffectiveClientRules(st) {
		if r.Final {
			continue
		}
		ob := strings.ToLower(strings.TrimSpace(r.Outbound))
		if ob == routing.OutboundDirect || ob == routing.OutboundReject || ob == routing.OutboundBlock {
			continue
		}
		for _, tag := range r.RuleSets {
			t := strings.TrimSpace(tag)
			if t == "" || t == "private" || t == "cn" || t == "ads" || t == ClientFakeIPRulesetTag || isIPRuleset(t) {
				continue
			}
			if _, ok := seen[t]; ok {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// clientSingBoxDefaultHTTPClient 在自托管镜像时直连用户海外 VPS，其余镜像经代理拉取避免国内冷启动卡死。
func clientSingBoxDefaultHTTPClient(st *state.State) string {
	if strings.EqualFold(strings.TrimSpace(st.Routing.Ruleset.Mirror), routing.MirrorSelfHosted) {
		return DefaultHTTPClientTag
	}
	return DefaultProxyHTTPClientTag
}

func buildClientSingBoxRoute(st *state.State, resolvedSets []routing.ResolvedRuleset, ipv6Enabled bool, subHost string) map[string]any {
	rules := []map[string]any{
		{"action": "sniff"},
		{"protocol": "dns", "action": "hijack-dns"},
	}
	if subHost != "" {
		rules = append(rules, map[string]any{
			"domain":   []string{subHost},
			"outbound": ClientGroupDirect,
		})
	}

	for _, r := range routing.EffectiveClientRules(st) {
		if r.Final {
			continue
		}
		// 仅对 mixed-in 在预设 cnip 兜底规则前本地解析，防止 tun-in 覆盖未收录海外域名为污染 IP。
		if r.Source == routing.SourcePreset && slices.Contains(r.RuleSets, "cnip") {
			resolveRule := map[string]any{
				"inbound": []string{"mixed-in"},
				"action":  "resolve",
				"server":  "dns-local",
			}
			if !ipv6Enabled {
				resolveRule["strategy"] = "ipv4_only"
			}
			rules = append(rules, resolveRule)
		}
		if matched := buildMatchRule(r.RuleSets, r.Domains, r.IPCIDRs, clientSingBoxOutbound(r.Outbound)); len(matched) > 0 {
			rules = append(rules, matched...)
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

	ddr := map[string]any{
		"server": "dns-local",
	}
	if !ipv6Enabled {
		ddr["strategy"] = "ipv4_only"
	}

	return map[string]any{
		"default_domain_resolver": ddr,
		"default_http_client":     clientSingBoxDefaultHTTPClient(st),
		"auto_detect_interface":   true,
		"rules":                   rules,
		"rule_set":                ruleSets,
		"final":                   ClientGroupFinal,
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
