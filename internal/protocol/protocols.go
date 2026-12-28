package protocol

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func defaultDescriptors() []Descriptor {
	return []Descriptor{
		vlessRealityDescriptor(),
		hysteria2Descriptor(),
		anytlsDescriptor(),
		tuicV5Descriptor(),
		vmessWSDescriptor(),
		naiveDescriptor(),
		shadowTLSSS2022Descriptor(),
		vlessHTTPUpgradeECHDescriptor(),
	}
}

func validateEnabledPort(proto string, port int) error {
	if port < 1 || port > 65535 {
		return app.ValidationError("protocol_invalid_port", fmt.Sprintf("protocol %s port must be between 1 and 65535, got %d", proto, port), nil)
	}
	return nil
}

func validateHysteria2Obfs(obfs state.Hysteria2Obfs) error {
	switch obfs.Type {
	case "":
		return nil
	case "gecko":
		if strings.TrimSpace(obfs.Password) == "" {
			return app.ValidationError("protocol_invalid_obfs", "hysteria2 gecko obfs password must not be empty", nil)
		}
		if obfs.MinPacketSize < 0 || obfs.MaxPacketSize < 0 {
			return app.ValidationError("protocol_invalid_obfs", "hysteria2 gecko packet sizes must be non-negative", nil)
		}
		if obfs.MinPacketSize > 0 && obfs.MaxPacketSize > 0 && obfs.MinPacketSize > obfs.MaxPacketSize {
			return app.ValidationError("protocol_invalid_obfs", "hysteria2 gecko min_packet_size must not exceed max_packet_size", nil)
		}
		return nil
	case "salamander":
		if strings.TrimSpace(obfs.Password) == "" {
			return app.ValidationError("protocol_invalid_obfs", "hysteria2 salamander obfs password must not be empty", nil)
		}
		return nil
	default:
		return app.ValidationError("protocol_invalid_obfs", fmt.Sprintf("unsupported hysteria2 obfs type %q", obfs.Type), nil)
	}
}

func validateHysteria2BandwidthAndBBR(cfg state.Hysteria2Config) error {
	switch cfg.BBRProfile {
	case "", "standard", "conservative", "aggressive":
	default:
		return app.ValidationError("protocol_invalid_bbr", fmt.Sprintf("unsupported hysteria2 bbr_profile %q", cfg.BBRProfile), nil)
	}
	if cfg.UpMbps < 0 || cfg.DownMbps < 0 {
		return app.ValidationError("protocol_invalid_bandwidth", "hysteria2 up_mbps and down_mbps must be non-negative", nil)
	}
	if (cfg.UpMbps > 0) != (cfg.DownMbps > 0) {
		return app.ValidationError("protocol_invalid_bandwidth", "hysteria2 up_mbps and down_mbps must both be 0 or both be > 0", nil)
	}
	return nil
}

func buildTLSBlock(proto, certRef string, resolver CertResolver, alpn []string, ktls, echEnabled bool) (map[string]any, error) {
	if resolver == nil {
		return nil, app.ValidationError("cert_resolver_missing", fmt.Sprintf("protocol %s requires a CertResolver", proto), nil)
	}
	cert, err := resolver.Resolve(certRef)
	if err != nil {
		return nil, fmt.Errorf("resolve cert %q for %s: %w", certRef, proto, err)
	}
	tls := map[string]any{
		"enabled": true,
	}
	if cert.SNI != "" {
		tls["server_name"] = cert.SNI
	}
	if len(alpn) > 0 {
		tls["alpn"] = alpn
	}
	if cert.IsProvider() {
		tls["certificate_provider"] = cert.ProviderTag
	} else {
		if strings.TrimSpace(cert.CertPath) == "" || strings.TrimSpace(cert.KeyPath) == "" {
			return nil, app.ValidationError("cert_path_missing", fmt.Sprintf("protocol %s resolved cert %q missing cert_path or key_path", proto, certRef), nil)
		}
		tls["certificate_path"] = cert.CertPath
		tls["key_path"] = cert.KeyPath
	}
	if ktls {
		tls["min_version"] = "1.3"
		tls["kernel_tx"] = true
		tls["kernel_rx"] = true
	}
	if echEnabled {
		tls["ech"] = map[string]any{
			"enabled": true,
		}
	}
	return tls, nil
}

func vlessRealityDescriptor() Descriptor {
	return Descriptor{
		Name:                 "vless_reality",
		DisplayName:          "VLESS-Reality-Vision",
		DefaultGroup:         GroupPrimary,
		Transport:            TransportTCP,
		RequiresCert:         false,
		CertMustNotBeEd25519: false,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.VLESSReality.Enabled {
				return nil
			}
			return []PortBinding{{Port: st.Protocols.VLESSReality.Port, Protocol: TransportTCP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.VLESSReality.Enabled {
				return nil
			}
			cfg := st.Protocols.VLESSReality
			if err := validateEnabledPort("vless_reality", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.UUID) == "" {
				return app.ValidationError("protocol_invalid_cred", "vless_reality uuid must not be empty", nil)
			}
			if strings.TrimSpace(cfg.SNI) == "" {
				return app.ValidationError("protocol_invalid_sni", "vless_reality sni must not be empty", nil)
			}
			if strings.TrimSpace(cfg.PrivateKey) == "" || strings.TrimSpace(cfg.PublicKey) == "" {
				return app.ValidationError("protocol_invalid_cred", "vless_reality private_key and public_key must not be empty", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, _ CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.VLESSReality.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.VLESSReality
			reality := map[string]any{
				"enabled": true,
				"handshake": map[string]any{
					"server":      cfg.SNI,
					"server_port": 443,
				},
				"private_key": cfg.PrivateKey,
			}
			if cfg.ShortID != "" {
				reality["short_id"] = []string{cfg.ShortID}
			}
			return []map[string]any{
				{
					"type":        "vless",
					"tag":         "vless-reality-in",
					"listen":      "::",
					"listen_port": cfg.Port,
					"users": []map[string]any{
						{
							"name": "default",
							"uuid": cfg.UUID,
							"flow": "xtls-rprx-vision",
						},
					},
					"tls": map[string]any{
						"enabled":     true,
						"server_name": cfg.SNI,
						"reality":     reality,
					},
				},
			}, nil
		},
		ResetCredentials: func(st *state.State) error {
			uuid, err := state.RandomUUID()
			if err != nil {
				return fmt.Errorf("reset vless_reality uuid: %w", err)
			}
			priv, pub, err := state.GenerateRealityKeyPair()
			if err != nil {
				return fmt.Errorf("reset vless_reality keypair: %w", err)
			}
			sid, err := state.RandomHex(8)
			if err != nil {
				return fmt.Errorf("reset vless_reality short_id: %w", err)
			}
			st.Protocols.VLESSReality.UUID = uuid
			st.Protocols.VLESSReality.PrivateKey = priv
			st.Protocols.VLESSReality.PublicKey = pub
			st.Protocols.VLESSReality.ShortID = sid
			return nil
		},
	}
}

func hysteria2Descriptor() Descriptor {
	return Descriptor{
		Name:                 "hysteria2",
		DisplayName:          "Hysteria-2",
		DefaultGroup:         GroupPrimary,
		Transport:            TransportUDP,
		RequiresCert:         true,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.Hysteria2.Enabled {
				return nil
			}
			return []PortBinding{{Port: st.Protocols.Hysteria2.Port, Protocol: TransportUDP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.Hysteria2.Enabled {
				return nil
			}
			cfg := st.Protocols.Hysteria2
			if err := validateEnabledPort("hysteria2", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.Password) == "" {
				return app.ValidationError("protocol_invalid_cred", "hysteria2 password must not be empty", nil)
			}
			if err := validateHysteria2Obfs(cfg.Obfs); err != nil {
				return err
			}
			if err := validateHysteria2BandwidthAndBBR(cfg); err != nil {
				return err
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.Hysteria2.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.Hysteria2
			tls, err := buildTLSBlock("hysteria2", cfg.CertRef, resolver, nil, false, false)
			if err != nil {
				return nil, err
			}
			inbound := map[string]any{
				"type":        "hysteria2",
				"tag":         "hysteria2-in",
				"listen":      "::",
				"listen_port": cfg.Port,
				"users": []map[string]any{
					{
						"name":     "default",
						"password": cfg.Password,
					},
				},
				"tls": tls,
			}
			if cfg.Obfs.Type != "" {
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
				inbound["obfs"] = obfs
			}
			if cfg.UpMbps > 0 && cfg.DownMbps > 0 {
				// state.Hysteria2Config.UpMbps/DownMbps are client perspective; swap on server inbound.
				inbound["up_mbps"] = cfg.DownMbps
				inbound["down_mbps"] = cfg.UpMbps
			} else if cfg.BBRProfile != "" {
				inbound["bbr_profile"] = cfg.BBRProfile
			}
			return []map[string]any{inbound}, nil
		},
		ResetCredentials: func(st *state.State) error {
			pw, err := state.RandomPassword(24)
			if err != nil {
				return fmt.Errorf("reset hysteria2 password: %w", err)
			}
			obfsPW, err := state.RandomPassword(24)
			if err != nil {
				return fmt.Errorf("reset hysteria2 obfs password: %w", err)
			}
			st.Protocols.Hysteria2.Password = pw
			st.Protocols.Hysteria2.Obfs.Password = obfsPW
			return nil
		},
	}
}

func anytlsDescriptor() Descriptor {
	return Descriptor{
		Name:                 "anytls",
		DisplayName:          "AnyTLS",
		DefaultGroup:         GroupPrimary,
		Transport:            TransportTCP,
		RequiresCert:         true,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.AnyTLS.Enabled {
				return nil
			}
			return []PortBinding{{Port: st.Protocols.AnyTLS.Port, Protocol: TransportTCP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.AnyTLS.Enabled {
				return nil
			}
			cfg := st.Protocols.AnyTLS
			if err := validateEnabledPort("anytls", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.Password) == "" {
				return app.ValidationError("protocol_invalid_cred", "anytls password must not be empty", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.AnyTLS.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.AnyTLS
			// anytls 在 sing-box 1.14 启用 kTLS 会触发官方性能降级告警与握手记录读取报错，固定关闭。
			tls, err := buildTLSBlock("anytls", cfg.CertRef, resolver, nil, false, false)
			if err != nil {
				return nil, err
			}
			return []map[string]any{
				{
					"type":        "anytls",
					"tag":         "anytls-in",
					"listen":      "::",
					"listen_port": cfg.Port,
					"users": []map[string]any{
						{
							"name":     "default",
							"password": cfg.Password,
						},
					},
					"tls": tls,
				},
			}, nil
		},
		ResetCredentials: func(st *state.State) error {
			pw, err := state.RandomPassword(24)
			if err != nil {
				return fmt.Errorf("reset anytls password: %w", err)
			}
			st.Protocols.AnyTLS.Password = pw
			return nil
		},
	}
}

func tuicV5Descriptor() Descriptor {
	return Descriptor{
		Name:                 "tuic_v5",
		DisplayName:          "TUIC-v5",
		DefaultGroup:         GroupExtension,
		Transport:            TransportUDP,
		RequiresCert:         true,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.TUICv5.Enabled {
				return nil
			}
			ports := []PortBinding{{Port: st.Protocols.TUICv5.Port, Protocol: TransportUDP}}
			for _, ep := range st.Protocols.TUICv5.ExtraPorts {
				ports = append(ports, PortBinding{Port: ep, Protocol: TransportUDP})
			}
			return ports
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.TUICv5.Enabled {
				return nil
			}
			cfg := st.Protocols.TUICv5
			if err := validateEnabledPort("tuic_v5", cfg.Port); err != nil {
				return err
			}
			for _, ep := range cfg.ExtraPorts {
				if err := validateEnabledPort("tuic_v5.extra_ports", ep); err != nil {
					return err
				}
			}
			if strings.TrimSpace(cfg.UUID) == "" || strings.TrimSpace(cfg.Password) == "" {
				return app.ValidationError("protocol_invalid_cred", "tuic_v5 uuid and password must not be empty", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.TUICv5.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.TUICv5
			makeInbound := func(tag string, port int) (map[string]any, error) {
				tls, err := buildTLSBlock("tuic_v5", cfg.CertRef, resolver, []string{"h3"}, false, false)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"type":               "tuic",
					"tag":                tag,
					"listen":             "::",
					"listen_port":        port,
					"congestion_control": "bbr",
					"auth_timeout":       "10s",
					"heartbeat":          "10s",
					"users": []map[string]any{
						{
							"name":     "default",
							"uuid":     cfg.UUID,
							"password": cfg.Password,
						},
					},
					"tls": tls,
				}, nil
			}
			primary, err := makeInbound("tuic-v5-in", cfg.Port)
			if err != nil {
				return nil, err
			}
			inbounds := []map[string]any{primary}
			for _, ep := range cfg.ExtraPorts {
				extra, err := makeInbound(fmt.Sprintf("tuic-v5-in-%d", ep), ep)
				if err != nil {
					return nil, err
				}
				inbounds = append(inbounds, extra)
			}
			return inbounds, nil
		},
		ResetCredentials: func(st *state.State) error {
			uuid, err := state.RandomUUID()
			if err != nil {
				return fmt.Errorf("reset tuic_v5 uuid: %w", err)
			}
			pw, err := state.RandomPassword(24)
			if err != nil {
				return fmt.Errorf("reset tuic_v5 password: %w", err)
			}
			st.Protocols.TUICv5.UUID = uuid
			st.Protocols.TUICv5.Password = pw
			return nil
		},
	}
}

func vmessWSDescriptor() Descriptor {
	return Descriptor{
		Name:                 "vmess_ws",
		DisplayName:          "VMess-WS(TLS)",
		DefaultGroup:         GroupExtension,
		Transport:            TransportTCP,
		RequiresCert:         false,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.VMessWS.Enabled {
				return nil
			}
			return []PortBinding{{Port: st.Protocols.VMessWS.Port, Protocol: TransportTCP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.VMessWS.Enabled {
				return nil
			}
			cfg := st.Protocols.VMessWS
			if err := validateEnabledPort("vmess_ws", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.UUID) == "" {
				return app.ValidationError("protocol_invalid_cred", "vmess_ws uuid must not be empty", nil)
			}
			if cfg.Path != "" && !strings.HasPrefix(cfg.Path, "/") {
				return app.ValidationError("protocol_invalid_path", fmt.Sprintf("vmess_ws path must start with '/', got %q", cfg.Path), nil)
			}
			if cfg.TLS && strings.TrimSpace(cfg.CertRef) == "" {
				return app.ValidationError("cert_ref_required", "vmess_ws 启用 TLS 时必须显式绑定有效 cert_ref，禁止静默回退内置自签证书", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.VMessWS.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.VMessWS
			wsPath := cfg.Path
			if wsPath == "" {
				wsPath = "/ws"
			}
			inbound := map[string]any{
				"type":        "vmess",
				"tag":         "vmess-ws-in",
				"listen":      "::",
				"listen_port": cfg.Port,
				"users": []map[string]any{
					{
						"name": "default",
						"uuid": cfg.UUID,
					},
				},
				"transport": map[string]any{
					"type": "ws",
					"path": wsPath,
				},
			}
			if cfg.TLS {
				if strings.TrimSpace(cfg.CertRef) == "" {
					return nil, app.ValidationError("cert_ref_required", "vmess_ws 启用 TLS 时必须显式绑定有效 cert_ref，禁止静默回退内置自签证书", nil)
				}
				tls, err := buildTLSBlock("vmess_ws", cfg.CertRef, resolver, nil, st.Server.KTLSEnabled, false)
				if err != nil {
					return nil, err
				}
				inbound["tls"] = tls
			}
			return []map[string]any{inbound}, nil
		},
		ResetCredentials: func(st *state.State) error {
			uuid, err := state.RandomUUID()
			if err != nil {
				return fmt.Errorf("reset vmess_ws uuid: %w", err)
			}
			st.Protocols.VMessWS.UUID = uuid
			return nil
		},
	}
}

func naiveDescriptor() Descriptor {
	return Descriptor{
		Name:                 "naive",
		DisplayName:          "NaiveProxy",
		DefaultGroup:         GroupExtension,
		Transport:            TransportBoth,
		RequiresCert:         true,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.Naive.Enabled {
				return nil
			}
			ports := []PortBinding{{Port: st.Protocols.Naive.Port, Protocol: TransportTCP}}
			if st.Protocols.Naive.QUIC {
				ports = append(ports, PortBinding{Port: st.Protocols.Naive.Port, Protocol: TransportUDP})
			}
			return ports
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.Naive.Enabled {
				return nil
			}
			cfg := st.Protocols.Naive
			if err := validateEnabledPort("naive", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "" {
				return app.ValidationError("protocol_invalid_cred", "naive username and password must not be empty", nil)
			}
			if certRef := strings.TrimSpace(cfg.CertRef); certRef == "" || certRef == "self_signed" {
				return app.ValidationError("cert_domain_required", "naive 必须显式绑定真实域名证书，禁止为空或回退内置自签证书", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.Naive.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.Naive
			certRef := strings.TrimSpace(cfg.CertRef)
			if certRef == "" || certRef == "self_signed" {
				return nil, app.ValidationError("cert_domain_required", "naive 必须显式绑定真实域名证书，禁止为空或回退内置自签证书", nil)
			}
			ktls := st.Server.KTLSEnabled && !cfg.QUIC
			tls, err := buildTLSBlock("naive", certRef, resolver, nil, ktls, false)
			if err != nil {
				return nil, err
			}
			network := []string{"tcp"}
			if cfg.QUIC {
				network = []string{"tcp", "udp"}
			}
			return []map[string]any{
				{
					"type":        "naive",
					"tag":         "naive-in",
					"listen":      "::",
					"listen_port": cfg.Port,
					"network":     network,
					"users": []map[string]any{
						{
							"username": cfg.Username,
							"password": cfg.Password,
						},
					},
					"tls": tls,
				},
			}, nil
		},
		ResetCredentials: func(st *state.State) error {
			user, err := state.RandomHex(6)
			if err != nil {
				return fmt.Errorf("reset naive username: %w", err)
			}
			pw, err := state.RandomPassword(24)
			if err != nil {
				return fmt.Errorf("reset naive password: %w", err)
			}
			st.Protocols.Naive.Username = user
			st.Protocols.Naive.Password = pw
			return nil
		},
	}
}

func ss2022KeyLen(method string) (int, error) {
	switch strings.TrimSpace(method) {
	case "2022-blake3-aes-128-gcm":
		return 16, nil
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		return 32, nil
	default:
		return 0, app.ValidationError("protocol_invalid_ss_method", fmt.Sprintf("unsupported shadowtls_ss2022 ss_method %q", method), nil)
	}
}

func shadowTLSSS2022Descriptor() Descriptor {
	return Descriptor{
		Name:                 "shadowtls_ss2022",
		DisplayName:          "ShadowTLS v3 + SS2022",
		DefaultGroup:         GroupExtension,
		Transport:            TransportTCP,
		RequiresCert:         false,
		CertMustNotBeEd25519: false,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.ShadowTLSSS2022.Enabled {
				return nil
			}
			// 内层 shadowsocks 仅通过 ShadowTLS detour 接收流量，不绑定宿主机端口。
			return []PortBinding{{Port: st.Protocols.ShadowTLSSS2022.Port, Protocol: TransportTCP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.ShadowTLSSS2022.Enabled {
				return nil
			}
			cfg := st.Protocols.ShadowTLSSS2022
			if err := validateEnabledPort("shadowtls_ss2022", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.SNI) == "" {
				return app.ValidationError("protocol_invalid_sni", "shadowtls_ss2022 sni must not be empty", nil)
			}
			if strings.TrimSpace(cfg.STLSPassword) == "" {
				return app.ValidationError("protocol_invalid_cred", "shadowtls_ss2022 stls_password must not be empty", nil)
			}
			wantLen, err := ss2022KeyLen(cfg.SSMethod)
			if err != nil {
				return err
			}
			raw, err := base64.StdEncoding.DecodeString(cfg.SSPassword)
			if err != nil || len(raw) != wantLen {
				return app.ValidationError("protocol_invalid_cred", fmt.Sprintf("shadowtls_ss2022 ss_password must be %d-byte standard base64 for %s", wantLen, cfg.SSMethod), err)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, _ CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.ShadowTLSSS2022.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.ShadowTLSSS2022
			return []map[string]any{
				{
					"type":        "shadowtls",
					"tag":         "shadowtls-in",
					"listen":      "::",
					"listen_port": cfg.Port,
					"version":     3,
					"users": []map[string]any{
						{
							"name":     "default",
							"password": cfg.STLSPassword,
						},
					},
					"handshake": map[string]any{
						"server":      cfg.SNI,
						"server_port": 443,
					},
					"strict_mode": true,
					"detour":      "shadowsocks-in",
				},
				{
					"type":     "shadowsocks",
					"tag":      "shadowsocks-in",
					"method":   cfg.SSMethod,
					"password": cfg.SSPassword,
				},
			}, nil
		},
		ResetCredentials: func(st *state.State) error {
			method := strings.TrimSpace(st.Protocols.ShadowTLSSS2022.SSMethod)
			if method == "" {
				method = "2022-blake3-aes-128-gcm"
				st.Protocols.ShadowTLSSS2022.SSMethod = method
			}
			keyLen, err := ss2022KeyLen(method)
			if err != nil {
				return err
			}
			stlsPW, err := state.RandomBase64(16)
			if err != nil {
				return fmt.Errorf("reset shadowtls password: %w", err)
			}
			ssPW, err := state.RandomBase64(keyLen)
			if err != nil {
				return fmt.Errorf("reset ss2022 password: %w", err)
			}
			st.Protocols.ShadowTLSSS2022.STLSPassword = stlsPW
			st.Protocols.ShadowTLSSS2022.SSPassword = ssPW
			return nil
		},
	}
}

func vlessHTTPUpgradeECHDescriptor() Descriptor {
	return Descriptor{
		Name:                 "vless_httpupgrade_ech",
		DisplayName:          "VLESS-HTTPUpgrade + ECH",
		DefaultGroup:         GroupExtension,
		Transport:            TransportTCP,
		RequiresCert:         true,
		CertMustNotBeEd25519: true,
		RequiredPorts: func(st *state.State) []PortBinding {
			if st == nil || !st.Protocols.VLESSHTTPUpgradeECH.Enabled {
				return nil
			}
			return []PortBinding{{Port: st.Protocols.VLESSHTTPUpgradeECH.Port, Protocol: TransportTCP}}
		},
		Validate: func(st *state.State) error {
			if st == nil || !st.Protocols.VLESSHTTPUpgradeECH.Enabled {
				return nil
			}
			cfg := st.Protocols.VLESSHTTPUpgradeECH
			if err := validateEnabledPort("vless_httpupgrade_ech", cfg.Port); err != nil {
				return err
			}
			if strings.TrimSpace(cfg.UUID) == "" {
				return app.ValidationError("protocol_invalid_cred", "vless_httpupgrade_ech uuid must not be empty", nil)
			}
			if cfg.Path != "" && !strings.HasPrefix(cfg.Path, "/") {
				return app.ValidationError("protocol_invalid_path", fmt.Sprintf("vless_httpupgrade_ech path must start with '/', got %q", cfg.Path), nil)
			}
			if strings.TrimSpace(cfg.CertRef) == "" {
				return app.ValidationError("cert_ref_required", "vless_httpupgrade_ech 必须显式绑定有效 cert_ref，禁止静默回退内置自签证书", nil)
			}
			if cfg.ECHEnabled && strings.TrimSpace(cfg.ECHKey) == "" {
				return app.ValidationError("ech_key_missing", "vless_httpupgrade_ech 启用 ECH 时必须提供非空 ech_key", nil)
			}
			return nil
		},
		BuildServerInbounds: func(st *state.State, resolver CertResolver) ([]map[string]any, error) {
			if st == nil || !st.Protocols.VLESSHTTPUpgradeECH.Enabled {
				return nil, nil
			}
			cfg := st.Protocols.VLESSHTTPUpgradeECH
			huPath := cfg.Path
			if huPath == "" {
				huPath = "/hu"
			}
			transport := map[string]any{
				"type": "httpupgrade",
				"path": huPath,
			}
			if cfg.CDNHost != "" {
				transport["host"] = cfg.CDNHost
			}
			certRef := strings.TrimSpace(cfg.CertRef)
			if certRef == "" {
				return nil, app.ValidationError("cert_ref_required", "vless_httpupgrade_ech 必须显式绑定有效 cert_ref，禁止静默回退内置自签证书", nil)
			}
			// vless_httpupgrade_ech 固定关闭 kTLS，避免触发 sing-box 1.14 性能降级告警与握手兼容性问题。
			tls, err := buildTLSBlock("vless_httpupgrade_ech", certRef, resolver, nil, false, cfg.ECHEnabled)
			if err != nil {
				return nil, err
			}
			return []map[string]any{
				{
					"type":        "vless",
					"tag":         "vless-httpupgrade-ech-in",
					"listen":      "::",
					"listen_port": cfg.Port,
					"users": []map[string]any{
						{
							"name": "default",
							"uuid": cfg.UUID,
						},
					},
					"transport": transport,
					"tls":       tls,
				},
			}, nil
		},
		ResetCredentials: func(st *state.State) error {
			uuid, err := state.RandomUUID()
			if err != nil {
				return fmt.Errorf("reset vless_httpupgrade_ech uuid: %w", err)
			}
			st.Protocols.VLESSHTTPUpgradeECH.UUID = uuid
			return nil
		},
	}
}
