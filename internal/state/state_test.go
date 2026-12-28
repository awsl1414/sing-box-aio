package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestDefaultStateValidAndSchemaComplete(t *testing.T) {
	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() returned unexpected error: %v", err)
	}
	if st.Server.OutputIPMode != OutputIPModeAuto {
		t.Fatalf("DefaultState OutputIPMode = %q, want %q", st.Server.OutputIPMode, OutputIPModeAuto)
	}
	if st.Server.ClientIPv6 != ClientIPv6Auto {
		t.Fatalf("DefaultState ClientIPv6 = %q, want %q", st.Server.ClientIPv6, ClientIPv6Auto)
	}
	if !strings.HasPrefix(st.Subscription.Server.Listen, ":") {
		t.Fatalf("DefaultState Subscription.Server.Listen = %q, want dual-stack \":<port>\"", st.Subscription.Server.Listen)
	}
	if NormalizeOutputIPMode("AUTO") != OutputIPModeAuto ||
		NormalizeOutputIPMode("v4") != OutputIPModeV4 ||
		NormalizeOutputIPMode("v6") != OutputIPModeV6 ||
		NormalizeOutputIPMode("both") != OutputIPModeBoth ||
		NormalizeOutputIPMode("") != "" ||
		NormalizeOutputIPMode("dual") != "" {
		t.Fatalf("unexpected NormalizeOutputIPMode behavior")
	}
	if NormalizeClientIPv6Mode("") != ClientIPv6Auto ||
		NormalizeClientIPv6Mode("AUTO") != ClientIPv6Auto ||
		NormalizeClientIPv6Mode("true") != ClientIPv6True ||
		NormalizeClientIPv6Mode("false") != ClientIPv6False ||
		NormalizeClientIPv6Mode("1") != "" ||
		NormalizeClientIPv6Mode("on") != "" {
		t.Fatalf("unexpected NormalizeClientIPv6Mode behavior")
	}
	if err := st.Validate(); err != nil {
		t.Fatalf("DefaultState().Validate() failed: %v", err)
	}

	if st.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", st.SchemaVersion, CurrentSchemaVersion)
	}
	if !st.Protocols.VLESSReality.Enabled || !st.Protocols.Hysteria2.Enabled || !st.Protocols.AnyTLS.Enabled {
		t.Fatalf("expected primary 3 protocols to be enabled by default")
	}
	if st.Protocols.TUICv5.Enabled || st.Protocols.VMessWS.Enabled || st.Protocols.Naive.Enabled ||
		st.Protocols.ShadowTLSSS2022.Enabled || st.Protocols.VLESSHTTPUpgradeECH.Enabled {
		t.Fatalf("expected 5 extension protocols to be disabled by default")
	}
	if st.Server.KTLSEnabled {
		t.Fatalf("expected server.ktls_enabled to default to false")
	}
	if st.Protocols.Hysteria2.Obfs.Type != "" {
		t.Fatalf("hysteria2 obfs type = %q, want empty (no obfs by default)", st.Protocols.Hysteria2.Obfs.Type)
	}
	if st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled {
		t.Fatalf("expected vless_httpupgrade_ech.ech_enabled to default to false")
	}
	if DefaultRealitySNI != "learn.microsoft.com" {
		t.Fatalf("DefaultRealitySNI = %q, want learn.microsoft.com", DefaultRealitySNI)
	}
	if st.Protocols.VLESSReality.SNI != DefaultRealitySNI {
		t.Fatalf("vless_reality.sni = %q, want %q", st.Protocols.VLESSReality.SNI, DefaultRealitySNI)
	}
	if st.Protocols.VLESSReality.PrivateKey == "" || st.Protocols.VLESSReality.PublicKey == "" {
		t.Fatalf("expected generated Reality keypair")
	}
	if len(st.Subscription.Server.Token) != 64 {
		t.Fatalf("subscription token hex len = %d, want 64", len(st.Subscription.Server.Token))
	}
	if st.Protocols.VLESSReality.Port != 443 {
		t.Fatalf("vless_reality.port = %d, want 443", st.Protocols.VLESSReality.Port)
	}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("json.Marshal(st) failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	for _, key := range []string{
		"schema_version", "server", "core", "certificates",
		"protocols", "tunnel", "routing", "subscription", "custom_override",
	} {
		if _, ok := m[key]; !ok {
			t.Errorf("missing top-level JSON key %q", key)
		}
	}
	protoMap, ok := m["protocols"].(map[string]any)
	if !ok {
		t.Fatalf("protocols is not an object")
	}
	for _, p := range []string{
		"vless_reality", "hysteria2", "anytls", "tuic_v5",
		"vmess_ws", "naive", "shadowtls_ss2022", "vless_httpupgrade_ech",
	} {
		if _, ok := protoMap[p]; !ok {
			t.Errorf("missing protocol key %q", p)
		}
	}
}

func TestDefaultStateRandomHighPorts(t *testing.T) {
	parseListenPort := func(t *testing.T, listen string) int {
		t.Helper()
		_, portStr, err := net.SplitHostPort(listen)
		if err != nil {
			t.Fatalf("split listen %q: %v", listen, err)
		}
		p, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("parse listen port %q: %v", portStr, err)
		}
		return p
	}
	parseHop := func(t *testing.T, spec string) (int, int) {
		t.Helper()
		parts := strings.Split(spec, ":")
		if len(parts) != 2 {
			t.Fatalf("hop port spec %q must be start:end", spec)
		}
		start, err1 := strconv.Atoi(parts[0])
		end, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil {
			t.Fatalf("parse hop port spec %q failed: %v %v", spec, err1, err2)
		}
		return start, end
	}

	hy2Seen := make(map[int]struct{})
	anytlsSeen := make(map[int]struct{})
	subSeen := make(map[int]struct{})
	hopSeen := make(map[string]struct{})
	vmessSeen := make(map[int]struct{})
	huSeen := make(map[int]struct{})

	for range 24 {
		st, err := DefaultState()
		if err != nil {
			t.Fatalf("DefaultState() failed: %v", err)
		}
		if err := st.Validate(); err != nil {
			t.Fatalf("DefaultState().Validate() failed: %v", err)
		}
		if st.Protocols.VLESSReality.Port != 443 {
			t.Fatalf("vless_reality.port = %d, want 443", st.Protocols.VLESSReality.Port)
		}

		subPort := parseListenPort(t, st.Subscription.Server.Listen)
		directPorts := map[string]int{
			"hysteria2":        st.Protocols.Hysteria2.Port,
			"anytls":           st.Protocols.AnyTLS.Port,
			"tuic_v5":          st.Protocols.TUICv5.Port,
			"naive":            st.Protocols.Naive.Port,
			"shadowtls_ss2022": st.Protocols.ShadowTLSSS2022.Port,
			"sub-server":       subPort,
		}
		used := make(map[int]string, len(directPorts))
		for name, p := range directPorts {
			if p < RandomPortMin || p > RandomPortMax {
				t.Fatalf("%s port %d out of range %d..%d", name, p, RandomPortMin, RandomPortMax)
			}
			if IsReservedPort(p) {
				t.Fatalf("%s port %d hit reserved port", name, p)
			}
			if owner, dup := used[p]; dup {
				t.Fatalf("port collision %d between %s and %s", p, owner, name)
			}
			used[p] = name
		}

		if len(st.Protocols.Hysteria2.HopPorts) != 1 {
			t.Fatalf("expected 1 hysteria2 hop range, got %v", st.Protocols.Hysteria2.HopPorts)
		}
		hopSpec := st.Protocols.Hysteria2.HopPorts[0]
		hopStart, hopEnd := parseHop(t, hopSpec)
		hopWidth := hopEnd - hopStart
		if hopStart < 20000 || hopStart > 49000 || hopWidth < 5000 || hopWidth > 10000 || hopEnd > RandomPortMax {
			t.Fatalf("invalid hop range %q (start=%d end=%d width=%d)", hopSpec, hopStart, hopEnd, hopWidth)
		}
		for name, p := range directPorts {
			if p >= hopStart && p <= hopEnd {
				t.Fatalf("%s port %d overlaps hop range %q", name, p, hopSpec)
			}
		}
		if st.Protocols.VMessWS.Port >= hopStart && st.Protocols.VMessWS.Port <= hopEnd {
			t.Fatalf("vmess_ws port %d overlaps hop range %q", st.Protocols.VMessWS.Port, hopSpec)
		}
		if st.Protocols.VLESSHTTPUpgradeECH.Port >= hopStart && st.Protocols.VLESSHTTPUpgradeECH.Port <= hopEnd {
			t.Fatalf("vless_httpupgrade_ech port %d overlaps hop range %q", st.Protocols.VLESSHTTPUpgradeECH.Port, hopSpec)
		}

		if !slices.Contains(CloudflareHTTPOriginPorts, st.Protocols.VMessWS.Port) || st.Protocols.VMessWS.Port == 80 {
			t.Fatalf("vmess_ws port %d not in Cloudflare HTTP origin pool", st.Protocols.VMessWS.Port)
		}
		if !slices.Contains(CloudflareHTTPSOriginPorts, st.Protocols.VLESSHTTPUpgradeECH.Port) || st.Protocols.VLESSHTTPUpgradeECH.Port == 443 {
			t.Fatalf("vless_httpupgrade_ech port %d not in Cloudflare HTTPS origin pool", st.Protocols.VLESSHTTPUpgradeECH.Port)
		}

		hy2Seen[st.Protocols.Hysteria2.Port] = struct{}{}
		anytlsSeen[st.Protocols.AnyTLS.Port] = struct{}{}
		subSeen[subPort] = struct{}{}
		hopSeen[hopSpec] = struct{}{}
		vmessSeen[st.Protocols.VMessWS.Port] = struct{}{}
		huSeen[st.Protocols.VLESSHTTPUpgradeECH.Port] = struct{}{}
	}

	if len(hy2Seen) < 2 || len(anytlsSeen) < 2 || len(subSeen) < 2 || len(hopSeen) < 2 {
		t.Fatalf("expected true randomness across 24 calls, got hy2=%d anytls=%d sub=%d hop=%d",
			len(hy2Seen), len(anytlsSeen), len(subSeen), len(hopSeen))
	}
	if len(vmessSeen) < 2 || len(huSeen) < 2 {
		t.Fatalf("expected random CDN origin selection across 24 calls, got vmess=%d hu=%d",
			len(vmessSeen), len(huSeen))
	}
	if _, legacyHop := hopSeen["20000:30000"]; legacyHop && len(hopSeen) == 1 {
		t.Fatalf("hysteria2 hop_ports stayed fixed at legacy 20000:30000")
	}

	// 验证极端排除端口场景下 RandomHopPortRange 仍能返回不重叠且宽度合规的区间。
	spec, err := RandomHopPortRange(30000, 40000)
	if err != nil {
		t.Fatalf("RandomHopPortRange(30000, 40000) failed: %v", err)
	}
	start, end := parseHop(t, spec)
	if end-start < 5000 || end-start > 10000 || (30000 >= start && 30000 <= end) || (40000 >= start && 40000 <= end) {
		t.Fatalf("invalid fallback hop range %q avoiding 30000/40000", spec)
	}
}

func TestStoreSaveLoadPermissionsAndErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "state-dir")
	path := filepath.Join(dir, "state.json")
	store := NewStore(path)

	if _, err := store.Load(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load() on missing file error = %v, want ErrNotFound", err)
	}

	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() failed: %v", err)
	}
	st.Server.HostnameTag = "test-vps"

	if err := store.Save(st); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o755 {
		t.Fatalf("state dir perm = %04o, want 0755", perm)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if perm := fileInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("state file perm = %04o, want 0600", perm)
	}

	lockInfo, err := os.Stat(path + ".lock")
	if err != nil {
		t.Fatalf("stat lock file: %v", err)
	}
	if perm := lockInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("lock file perm = %04o, want 0600", perm)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if loaded.Server.HostnameTag != "test-vps" {
		t.Fatalf("loaded hostname_tag = %q, want test-vps", loaded.Server.HostnameTag)
	}

	// 确认损坏的 JSON 被拒绝且不会覆写原文件。
	corrupt := []byte("{not-valid-json")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrValidation) {
		t.Fatalf("Load() on corrupt json error = %v, want ErrValidation", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corrupt file after Load: %v", err)
	}
	if !bytes.Equal(after, corrupt) {
		t.Fatalf("Load() mutated corrupt file content")
	}

	// 确认原子保存后不残留临时文件（仅允许 state.json 与 sidecar 锁文件 state.json.lock）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"state.json", "state.json.lock"}) {
		t.Fatalf("unexpected directory entries after save: %v", names)
	}
}

func TestMigrate(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantVer int
		wantErr error
	}{
		{
			name:    "missing schema_version rejected",
			input:   `{"server":{"output_ip_mode":"v4"}}`,
			wantErr: ErrUnsupportedSchemaVersion,
		},
		{
			name:    "zero schema_version rejected",
			input:   `{"schema_version":0,"server":{"output_ip_mode":"v6"}}`,
			wantErr: ErrUnsupportedSchemaVersion,
		},
		{
			name:    "current schema_version passes through",
			input:   `{"schema_version":1,"server":{"output_ip_mode":"v4"}}`,
			wantVer: 1,
		},
		{
			name:    "future schema_version rejected",
			input:   `{"schema_version":99}`,
			wantErr: ErrUnsupportedSchemaVersion,
		},
		{
			name:    "negative schema_version rejected",
			input:   `{"schema_version":-1}`,
			wantErr: ErrUnsupportedSchemaVersion,
		},
		{
			name:    "non-object json rejected",
			input:   `[1,2,3]`,
			wantErr: ErrValidation,
		},
		{
			name:    "null json rejected",
			input:   `null`,
			wantErr: ErrValidation,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Migrate([]byte(tc.input))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Migrate() error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Migrate() unexpected error: %v", err)
			}
			var m map[string]any
			if err := json.Unmarshal(out, &m); err != nil {
				t.Fatalf("unmarshal migrated output: %v", err)
			}
			got, ok := m["schema_version"].(float64)
			if !ok || int(got) != tc.wantVer {
				t.Fatalf("migrated schema_version = %v, want %d", m["schema_version"], tc.wantVer)
			}
		})
	}
}

func TestValidateBoundaries(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*State)
		wantErr bool
		errSub  string
	}{
		{
			name:    "valid default state",
			mutate:  func(s *State) {},
			wantErr: false,
		},
		{
			name:    "invalid schema version",
			mutate:  func(s *State) { s.SchemaVersion = 2 },
			wantErr: true,
			errSub:  "schema_version",
		},
		{
			name:    "empty output_ip_mode rejected",
			mutate:  func(s *State) { s.Server.OutputIPMode = "" },
			wantErr: true,
			errSub:  "output_ip_mode",
		},
		{
			name:    "auto output_ip_mode accepted",
			mutate:  func(s *State) { s.Server.OutputIPMode = OutputIPModeAuto },
			wantErr: false,
		},
		{
			name:    "invalid output_ip_mode",
			mutate:  func(s *State) { s.Server.OutputIPMode = "dual" },
			wantErr: true,
			errSub:  "output_ip_mode",
		},
		{
			name:    "empty client_ipv6 accepted as auto",
			mutate:  func(s *State) { s.Server.ClientIPv6 = "" },
			wantErr: false,
		},
		{
			name:    "auto client_ipv6 accepted",
			mutate:  func(s *State) { s.Server.ClientIPv6 = ClientIPv6Auto },
			wantErr: false,
		},
		{
			name:    "true client_ipv6 accepted",
			mutate:  func(s *State) { s.Server.ClientIPv6 = ClientIPv6True },
			wantErr: false,
		},
		{
			name:    "false client_ipv6 accepted",
			mutate:  func(s *State) { s.Server.ClientIPv6 = ClientIPv6False },
			wantErr: false,
		},
		{
			name:    "invalid client_ipv6 numeric rejected",
			mutate:  func(s *State) { s.Server.ClientIPv6 = "1" },
			wantErr: true,
			errSub:  "client_ipv6",
		},
		{
			name:    "invalid client_ipv6 word rejected",
			mutate:  func(s *State) { s.Server.ClientIPv6 = "maybe" },
			wantErr: true,
			errSub:  "client_ipv6",
		},
		{
			name: "ed25519 cert provider forbidden",
			mutate: func(s *State) {
				s.Certificates.Providers = []CertProvider{{
					Tag:     "bad",
					Type:    "acme",
					KeyType: "ed25519",
				}}
			},
			wantErr: true,
			errSub:  "ed25519",
		},
		{
			name: "unknown cert provider type rejected",
			mutate: func(s *State) {
				s.Certificates.Providers = []CertProvider{{
					Tag:  "bad",
					Type: "letsencrypt",
				}}
			},
			wantErr: true,
			errSub:  "type",
		},
		{
			name: "enabled protocol port zero rejected",
			mutate: func(s *State) {
				s.Protocols.VLESSReality.Enabled = true
				s.Protocols.VLESSReality.Port = 0
			},
			wantErr: true,
			errSub:  "vless_reality.port",
		},
		{
			name: "disabled protocol port zero allowed",
			mutate: func(s *State) {
				s.Protocols.Naive.Enabled = false
				s.Protocols.Naive.Port = 0
			},
			wantErr: false,
		},
		{
			name: "port above 65535 rejected",
			mutate: func(s *State) {
				s.Protocols.AnyTLS.Port = 70000
			},
			wantErr: true,
			errSub:  "anytls.port",
		},
		{
			name: "invalid hysteria2 obfs type rejected",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.Obfs.Type = "unknown"
			},
			wantErr: true,
			errSub:  "obfs.type",
		},
		{
			name: "invalid custom rule scope rejected",
			mutate: func(s *State) {
				s.Routing.CustomRules = []CustomRule{{
					ID:    "r1",
					Scope: "global",
				}}
			},
			wantErr: true,
			errSub:  "scope",
		},
		{
			name: "invalid subscription tls mode rejected",
			mutate: func(s *State) {
				s.Subscription.Server.TLSMode = "mtls"
			},
			wantErr: true,
			errSub:  "tls_mode",
		},
		{
			name: "subscription cert_ref required when enabled and tls_mode is cert_ref",
			mutate: func(s *State) {
				s.Subscription.Server.Enabled = true
				s.Subscription.Server.TLSMode = "cert_ref"
				s.Subscription.Server.CertRef = ""
			},
			wantErr: true,
			errSub:  "cert_ref",
		},
		{
			name: "subscription cert_ref accepted when set",
			mutate: func(s *State) {
				s.Subscription.Server.Enabled = true
				s.Subscription.Server.TLSMode = "cert_ref"
				s.Subscription.Server.CertRef = "managed-sub"
			},
			wantErr: false,
		},
		{
			name: "subscription empty cert_ref allowed when disabled",
			mutate: func(s *State) {
				s.Subscription.Server.Enabled = false
				s.Subscription.Server.TLSMode = "cert_ref"
				s.Subscription.Server.CertRef = ""
			},
			wantErr: false,
		},
		{
			name: "external outbound wireguard missing required options rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "wg-ext", Type: "wireguard"},
				}
			},
			wantErr: true,
			errSub:  "wireguard",
		},
		{
			name: "external outbound wireguard invalid local_address cidr rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{
						Tag:        "wg-ext",
						Type:       "wireguard",
						Server:     "198.51.100.20",
						ServerPort: 51820,
						Options: map[string]any{
							"private_key":     "priv-key",
							"peer_public_key": "pub-key",
							"local_address":   []string{"10.0.0.2"},
						},
					},
				}
			},
			wantErr: true,
			errSub:  "local_address",
		},
		{
			name: "external outbound wireguard valid options allowed",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{
						Tag:        "wg-ext",
						Type:       "wireguard",
						Server:     "198.51.100.20",
						ServerPort: 51820,
						Options: map[string]any{
							"private_key":     "priv-key",
							"peer_public_key": "pub-key",
							"local_address":   []string{"10.0.0.2/32", "fd00::2/128"},
						},
					},
				}
			},
			wantErr: false,
		},
		{
			name: "valid ipv6 nat64_dns allowed",
			mutate: func(s *State) {
				s.Server.NAT64Enabled = true
				s.Server.NAT64DNS = "2a00:1098:2b::1"
			},
			wantErr: false,
		},
		{
			name: "valid hostname nat64_dns allowed",
			mutate: func(s *State) {
				s.Server.NAT64DNS = "dns64.nat64.net"
			},
			wantErr: false,
		},
		{
			name: "invalid nat64_dns rejected",
			mutate: func(s *State) {
				s.Server.NAT64DNS = "https://bad/dns"
			},
			wantErr: true,
			errSub:  "nat64_dns",
		},
		{
			name: "invalid ipv4 nat64_dns rejected",
			mutate: func(s *State) {
				s.Server.NAT64DNS = "999.999.999.999"
			},
			wantErr: true,
			errSub:  "nat64_dns",
		},
		{
			name: "external outbound dns forbidden",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "dns-ext", Type: "dns"},
				}
			},
			wantErr: true,
			errSub:  "dns",
		},
		{
			name: "cloudflared post_quantum with http2 forbidden",
			mutate: func(s *State) {
				s.Tunnel.Cloudflared = CloudflaredConfig{
					Enabled:     true,
					Token:       "tok",
					Protocol:    "http2",
					PostQuantum: true,
				}
			},
			wantErr: true,
			errSub:  "post_quantum",
		},
		{
			name: "cloudflared post_quantum with h2mux forbidden",
			mutate: func(s *State) {
				s.Tunnel.Cloudflared = CloudflaredConfig{
					Enabled:     true,
					Token:       "tok",
					Protocol:    "h2mux",
					PostQuantum: true,
				}
			},
			wantErr: true,
			errSub:  "post_quantum",
		},
		{
			name: "cloudflared post_quantum with quic allowed",
			mutate: func(s *State) {
				s.Tunnel.Cloudflared = CloudflaredConfig{
					Enabled:     true,
					Token:       "tok",
					Protocol:    "quic",
					PostQuantum: true,
				}
			},
			wantErr: false,
		},
		{
			name: "cloudflared without post_quantum allows http2",
			mutate: func(s *State) {
				s.Tunnel.Cloudflared = CloudflaredConfig{
					Enabled:     true,
					Token:       "tok",
					Protocol:    "http2",
					PostQuantum: false,
				}
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := DefaultState()
			if err != nil {
				t.Fatalf("DefaultState() failed: %v", err)
			}
			tc.mutate(st)
			err = st.Validate()
			if tc.wantErr {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("Validate() error = %v, want ErrValidation", err)
				}
				if tc.errSub != "" && !strings.Contains(err.Error(), tc.errSub) {
					t.Fatalf("Validate() error %q does not contain %q", err.Error(), tc.errSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
		})
	}
}

func TestRedactedCopyAndExportImport(t *testing.T) {
	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() failed: %v", err)
	}
	st.Certificates.Providers = []CertProvider{
		{Tag: "acme-dns", Type: "acme", Challenge: "dns01", DNSAPIToken: "cf-dns-token"},
		{Tag: "origin-ca", Type: "cloudflare_origin_ca", OriginCAKey: "v1.0-origin-key"},
	}
	st.Protocols.VLESSHTTPUpgradeECH.ECHKey = "ech-private-key"
	st.Certificates.Managed = []ManagedCert{
		{
			Tag:        "r2-cert",
			SourceType: "s3",
			Mode:       "copy",
			Remote: &ManagedCertRemote{
				Endpoint:  "https://example.r2.cloudflarestorage.com",
				Bucket:    "certs",
				AccessKey: "ak-secret",
				SecretKey: "sk-secret",
			},
		},
	}
	st.Tunnel.Cloudflared.Token = "cf-tunnel-token"
	st.Routing.WARP.PrivateKey = "warp-priv"
	st.Subscription.GitLab.Token = "gl-token"
	st.Subscription.Telegram.BotToken = "tg-bot-token"
	st.Routing.ExternalOutbounds = []ExternalOutbound{
		{Tag: "ext-1", Type: "socks", Server: "1.2.3.4", ServerPort: 1080, Password: "ext-password"},
		{
			Tag:        "wg-ext",
			Type:       "wireguard",
			Server:     "198.51.100.20",
			ServerPort: 51820,
			Options: map[string]any{
				"private_key":     "wg-priv-secret",
				"pre_shared_key":  "wg-psk2-secret",
				"secret":          "opt-secret",
				"password":        "opt-password",
				"token":           "opt-token",
				"peer_public_key": "wg-peer-pub",
				"local_address":   []string{"10.0.0.2/32"},
			},
		},
	}

	origAPISecret := st.Core.API.Secret
	origSubToken := st.Subscription.Server.Token

	redacted, err := st.RedactedCopy()
	if err != nil {
		t.Fatalf("RedactedCopy() failed: %v", err)
	}

	checks := map[string]string{
		"core.api.secret":                      redacted.Core.API.Secret,
		"certificates.providers.dns_api_token": redacted.Certificates.Providers[0].DNSAPIToken,
		"certificates.providers.origin_ca_key": redacted.Certificates.Providers[1].OriginCAKey,
		"managed.remote.access_key":            redacted.Certificates.Managed[0].Remote.AccessKey,
		"managed.remote.secret_key":            redacted.Certificates.Managed[0].Remote.SecretKey,
		"protocols.vless_reality.uuid":         redacted.Protocols.VLESSReality.UUID,
		"protocols.vless_reality.private_key":  redacted.Protocols.VLESSReality.PrivateKey,
		"protocols.vless_reality.short_id":     redacted.Protocols.VLESSReality.ShortID,
		"protocols.hysteria2.password":         redacted.Protocols.Hysteria2.Password,
		"protocols.hysteria2.obfs.password":    redacted.Protocols.Hysteria2.Obfs.Password,
		"protocols.anytls.password":            redacted.Protocols.AnyTLS.Password,
		"protocols.tuic_v5.uuid":               redacted.Protocols.TUICv5.UUID,
		"protocols.tuic_v5.password":           redacted.Protocols.TUICv5.Password,
		"protocols.vmess_ws.uuid":              redacted.Protocols.VMessWS.UUID,
		"protocols.naive.password":             redacted.Protocols.Naive.Password,
		"protocols.shadowtls.stls_password":    redacted.Protocols.ShadowTLSSS2022.STLSPassword,
		"protocols.shadowtls.ss_password":      redacted.Protocols.ShadowTLSSS2022.SSPassword,
		"protocols.httpupgrade.uuid":           redacted.Protocols.VLESSHTTPUpgradeECH.UUID,
		"protocols.httpupgrade.ech_key":        redacted.Protocols.VLESSHTTPUpgradeECH.ECHKey,
		"tunnel.cloudflared.token":             redacted.Tunnel.Cloudflared.Token,
		"routing.warp.private_key":             redacted.Routing.WARP.PrivateKey,
		"routing.external_outbounds.password":  redacted.Routing.ExternalOutbounds[0].Password,
		"wg.options.private_key":               redacted.Routing.ExternalOutbounds[1].Options["private_key"].(string),
		"wg.options.pre_shared_key":            redacted.Routing.ExternalOutbounds[1].Options["pre_shared_key"].(string),
		"wg.options.secret":                    redacted.Routing.ExternalOutbounds[1].Options["secret"].(string),
		"wg.options.password":                  redacted.Routing.ExternalOutbounds[1].Options["password"].(string),
		"wg.options.token":                     redacted.Routing.ExternalOutbounds[1].Options["token"].(string),
		"subscription.server.token":            redacted.Subscription.Server.Token,
		"subscription.gitlab.token":            redacted.Subscription.GitLab.Token,
		"subscription.telegram.bot_token":      redacted.Subscription.Telegram.BotToken,
	}
	for field, val := range checks {
		if val != RedactedValue {
			t.Errorf("%s = %q, want %q", field, val, RedactedValue)
		}
	}

	// 确认原 State 未被原地修改。
	if st.Core.API.Secret != origAPISecret || st.Subscription.Server.Token != origSubToken ||
		st.Certificates.Managed[0].Remote.SecretKey != "sk-secret" ||
		st.Routing.ExternalOutbounds[1].Options["private_key"] != "wg-priv-secret" ||
		st.Routing.ExternalOutbounds[1].Options["pre_shared_key"] != "wg-psk2-secret" {
		t.Fatalf("RedactedCopy() mutated original state")
	}
	if redacted.Routing.ExternalOutbounds[1].Options["peer_public_key"] != "wg-peer-pub" {
		t.Fatalf("non-sensitive peer_public_key should remain unredacted")
	}

	srcStore := NewStore(filepath.Join(t.TempDir(), "src.json"))
	if err := srcStore.Save(st); err != nil {
		t.Fatalf("srcStore.Save() failed: %v", err)
	}

	var fullBuf bytes.Buffer
	if err := srcStore.Export(&fullBuf, ExportOptions{Redact: false}); err != nil {
		t.Fatalf("Export(full) failed: %v", err)
	}
	var redactedBuf bytes.Buffer
	if err := srcStore.Export(&redactedBuf, ExportOptions{Redact: true}); err != nil {
		t.Fatalf("Export(redact) failed: %v", err)
	}
	if !strings.Contains(redactedBuf.String(), RedactedValue) {
		t.Fatalf("Export(redact) did not mask secrets")
	}
	if strings.Contains(redactedBuf.String(), origSubToken) {
		t.Fatalf("Export(redact) leaked subscription token")
	}

	dstStore := NewStore(filepath.Join(t.TempDir(), "dst.json"))
	imported, err := dstStore.Import(&fullBuf)
	if err != nil {
		t.Fatalf("dstStore.Import() failed: %v", err)
	}
	if imported.Subscription.Server.Token != origSubToken {
		t.Fatalf("imported token mismatch")
	}

	// 非法导入必须保持既有 dst.json 不变。
	if _, err := dstStore.Import(strings.NewReader(`{"schema_version":999}`)); !errors.Is(err, ErrUnsupportedSchemaVersion) {
		t.Fatalf("Import(invalid) error = %v, want ErrUnsupportedSchemaVersion", err)
	}
	after, err := dstStore.Load()
	if err != nil {
		t.Fatalf("dstStore.Load() after failed import: %v", err)
	}
	if after.Subscription.Server.Token != origSubToken {
		t.Fatalf("failed Import mutated existing state file")
	}
}

func TestServerConfigGeoAndNAT64JSONRoundTrip(t *testing.T) {
	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() failed: %v", err)
	}
	// 默认空值应被 omitempty 省略，保持与旧版 state.json 向后兼容。
	defaultRaw, err := json.Marshal(st.Server)
	if err != nil {
		t.Fatalf("marshal default ServerConfig: %v", err)
	}
	for _, key := range []string{"geo_country", "geo_region", "geo_asn", "geo_org", "nat64_enabled", "nat64_dns"} {
		if strings.Contains(string(defaultRaw), `"`+key+`"`) {
			t.Errorf("expected empty %s to be omitted from JSON: %s", key, defaultRaw)
		}
	}

	st.Server.GeoCountry = "US"
	st.Server.GeoRegion = "California"
	st.Server.GeoASN = "AS13335"
	st.Server.GeoOrg = "Cloudflare, Inc."
	st.Server.NAT64Enabled = true
	st.Server.NAT64DNS = "2a00:1098:2b::1"
	if err := st.Validate(); err != nil {
		t.Fatalf("Validate() failed: %v", err)
	}
	raw, err := json.Marshal(st.Server)
	if err != nil {
		t.Fatalf("marshal populated ServerConfig: %v", err)
	}
	var decoded ServerConfig
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal ServerConfig: %v", err)
	}
	if decoded != st.Server {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", decoded, st.Server)
	}
}

func TestPoorNetworkValidationAndDetours(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*State)
		wantErr bool
		errSub  string
	}{
		{
			name:   "valid output_ip_mode both",
			mutate: func(s *State) { s.Server.OutputIPMode = "both" },
		},
		{
			name:    "invalid output_ip_mode rejected",
			mutate:  func(s *State) { s.Server.OutputIPMode = "dual" },
			wantErr: true,
			errSub:  "output_ip_mode",
		},
		{
			name:    "invalid protocol ip_mode rejected",
			mutate:  func(s *State) { s.Protocols.Hysteria2.IPMode = "ipv4" },
			wantErr: true,
			errSub:  "hysteria2.ip_mode",
		},
		{
			name:    "empty cdn_addresses element rejected",
			mutate:  func(s *State) { s.Protocols.VMessWS.CDNAddresses = []string{"edge1.example.com", " "} },
			wantErr: true,
			errSub:  "cdn_addresses",
		},
		{
			name:    "whitespace cdn_addresses element rejected",
			mutate:  func(s *State) { s.Tunnel.Cloudflared.CDNAddresses = []string{"bad host.com"} },
			wantErr: true,
			errSub:  "cdn_addresses",
		},
		{
			name: "valid cdn_addresses allowed",
			mutate: func(s *State) {
				s.Protocols.VMessWS.CDNAddresses = []string{"edge1.example.com", "edge2.example.com"}
				s.Protocols.VLESSHTTPUpgradeECH.CDNAddresses = []string{"hu.example.com"}
				s.Tunnel.Cloudflared.CDNAddresses = []string{"cf.example.com"}
			},
		},
		{
			name: "hysteria2 half-configured bandwidth rejected",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.UpMbps = 50
				s.Protocols.Hysteria2.DownMbps = 0
			},
			wantErr: true,
			errSub:  "up_mbps",
		},
		{
			name: "hysteria2 negative bandwidth rejected",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.UpMbps = -10
				s.Protocols.Hysteria2.DownMbps = 100
			},
			wantErr: true,
			errSub:  "non-negative",
		},
		{
			name: "hysteria2 symmetric brutal bandwidth allowed",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.UpMbps = 50
				s.Protocols.Hysteria2.DownMbps = 200
			},
		},
		{
			name: "wireguard invalid allowed_ips rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{
						Tag:        "wg-bad-allowed",
						Type:       "wireguard",
						Server:     "198.51.100.1",
						ServerPort: 51820,
						Options: map[string]any{
							"private_key":     "priv",
							"peer_public_key": "pub",
							"local_address":   []string{"10.0.0.2/32"},
							"allowed_ips":     []string{"not-a-cidr"},
						},
					},
				}
			},
			wantErr: true,
			errSub:  "allowed_ips",
		},
		{
			name: "vless external outbound missing uuid rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "ext-vless", Type: "vless", Server: "198.51.100.2", ServerPort: 443},
				}
			},
			wantErr: true,
			errSub:  "uuid",
		},
		{
			name: "hysteria2 external outbound missing password rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "ext-hy2", Type: "hysteria2", Server: "198.51.100.2", ServerPort: 443},
				}
			},
			wantErr: true,
			errSub:  "password",
		},
		{
			name: "shadowsocks external outbound missing method rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "ext-ss", Type: "shadowsocks", Server: "198.51.100.2", ServerPort: 8388, Password: "pw"},
				}
			},
			wantErr: true,
			errSub:  "method",
		},
		{
			name: "detour self reference rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080, Detour: "a"},
				}
			},
			wantErr: true,
			errSub:  "itself",
		},
		{
			name: "detour missing target rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080, Detour: "missing"},
				}
			},
			wantErr: true,
			errSub:  "does not exist",
		},
		{
			name: "detour targeting disabled warp rejected",
			mutate: func(s *State) {
				s.Routing.WARP.Enabled = false
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080, Detour: "warp"},
				}
			},
			wantErr: true,
			errSub:  "WARP is disabled",
		},
		{
			name: "detour 3-node cycle rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080, Detour: "b"},
					{Tag: "b", Type: "http", Server: "10.0.0.2", ServerPort: 8080, Detour: "c"},
					{Tag: "c", Type: "anytls", Server: "10.0.0.3", ServerPort: 443, Password: "pw", Detour: "a"},
				}
			},
			wantErr: true,
			errSub:  "cycle",
		},
		{
			name: "detour linear chain ending at enabled warp allowed",
			mutate: func(s *State) {
				s.Routing.WARP.Enabled = true
				s.Routing.WARP.PrivateKey = "warp-priv"
				s.Routing.WARP.LocalV4 = "172.16.0.2/32"
				s.Routing.ExternalOutbounds = []ExternalOutbound{
					{Tag: "a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080, Detour: "b"},
					{Tag: "b", Type: "vless", Server: "10.0.0.2", ServerPort: 443, Options: map[string]any{"uuid": "11111111-1111-1111-1111-111111111111"}, Detour: "warp"},
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, err := DefaultState()
			if err != nil {
				t.Fatalf("DefaultState: %v", err)
			}
			tc.mutate(st)
			err = st.Validate()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.errSub)
				}
				if tc.errSub != "" && !strings.Contains(err.Error(), tc.errSub) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.errSub)
				}
			} else if err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestRedactedCopyMasksUUIDAndObfsPassword(t *testing.T) {
	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.ExternalOutbounds = []ExternalOutbound{
		{
			Tag:        "ext-vless",
			Type:       "vless",
			Server:     "198.51.100.1",
			ServerPort: 443,
			Options: map[string]any{
				"uuid":          "secret-uuid",
				"obfs_password": "secret-obfs-password",
				"sni":           "public.example.com",
			},
		},
	}
	cp, err := st.RedactedCopy()
	if err != nil {
		t.Fatalf("RedactedCopy: %v", err)
	}
	opts := cp.Routing.ExternalOutbounds[0].Options
	if opts["uuid"] != RedactedValue || opts["obfs_password"] != RedactedValue {
		t.Fatalf("expected uuid and obfs_password redacted, got %+v", opts)
	}
	if opts["sni"] != "public.example.com" {
		t.Fatalf("non-sensitive sni should remain unredacted, got %v", opts["sni"])
	}
	if st.Routing.ExternalOutbounds[0].Options["uuid"] != "secret-uuid" {
		t.Fatalf("original state mutated")
	}
}

func TestValidateExternalOutboundRejectsDeprecatedKeysAndLegacyPassword(t *testing.T) {
	cases := []struct {
		name   string
		ob     ExternalOutbound
		errSub string
	}{
		{
			name: "top-level domain_strategy rejected",
			ob: ExternalOutbound{
				Tag: "bad-ds", Type: "socks", Server: "198.51.100.1", ServerPort: 1080,
				Options: map[string]any{"domain_strategy": "ipv4_only"},
			},
			errSub: "domain_strategy",
		},
		{
			name: "nested domain_strategy rejected",
			ob: ExternalOutbound{
				Tag: "bad-nested-ds", Type: "vless", Server: "198.51.100.1", ServerPort: 443,
				Options: map[string]any{
					"uuid":      "11111111-1111-1111-1111-111111111111",
					"transport": map[string]any{"domain_strategy": "prefer_ipv4"},
				},
			},
			errSub: "domain_strategy",
		},
		{
			name: "nested certificate_sha256 rejected",
			ob: ExternalOutbound{
				Tag: "bad-cert-sha", Type: "anytls", Server: "198.51.100.1", ServerPort: 443, Password: "pw",
				Options: map[string]any{
					"tls": map[string]any{"enabled": true, "certificate_sha256": "deadbeef"},
				},
			},
			errSub: "certificate_sha256",
		},
		{
			name: "hysteria2 password only in options rejected",
			ob: ExternalOutbound{
				Tag: "bad-hy2-pw", Type: "hysteria2", Server: "198.51.100.1", ServerPort: 443,
				Options: map[string]any{"password": "legacy-option-password"},
			},
			errSub: "requires non-empty password",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateExternalOutbound(tc.ob)
			if err == nil || !strings.Contains(err.Error(), tc.errSub) {
				t.Fatalf("ValidateExternalOutbound() err = %v, want substring %q", err, tc.errSub)
			}
		})
	}
}

func TestManagedCertRemoteBackwardCompat(t *testing.T) {
	// 旧版 state.json 不包含 path_style 与 allow_insecure，反序列化必须默认安全值 false。
	legacy := `{
		"endpoint": "https://rustfs.llz.asia",
		"bucket": "certs",
		"region": "auto",
		"cert_key": "fullchain.pem",
		"key_key": "privkey.pem",
		"access_key": "ak",
		"secret_key": "sk"
	}`
	var r ManagedCertRemote
	if err := json.Unmarshal([]byte(legacy), &r); err != nil {
		t.Fatalf("unmarshal legacy ManagedCertRemote: %v", err)
	}
	if r.PathStyle || r.AllowInsecure {
		t.Fatalf("legacy ManagedCertRemote must default PathStyle/AllowInsecure to false, got %+v", r)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal default ManagedCertRemote: %v", err)
	}
	if strings.Contains(string(encoded), "path_style") || strings.Contains(string(encoded), "allow_insecure") {
		t.Fatalf("default false fields must be omitted by omitempty, got %s", encoded)
	}

	// 显式启用后必须完整往返持久化。
	r.PathStyle = true
	r.AllowInsecure = true
	encoded, err = json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal enabled ManagedCertRemote: %v", err)
	}
	var roundTrip ManagedCertRemote
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatalf("unmarshal roundTrip ManagedCertRemote: %v", err)
	}
	if !roundTrip.PathStyle || !roundTrip.AllowInsecure {
		t.Fatalf("expected round-trip PathStyle=true AllowInsecure=true, got %+v", roundTrip)
	}
}

func TestStoreUpdateWithLockAndImportLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	store := NewStore(path)

	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.CustomOverride = map[string]any{"counter": 0}
	if err := store.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.Update(func(s *State) error {
				cur := int(s.CustomOverride["counter"].(float64))
				s.CustomOverride["counter"] = cur + 1
				return nil
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Update failed: %v", err)
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := int(loaded.CustomOverride["counter"].(float64)); got != workers {
		t.Fatalf("counter after %d concurrent Updates = %d, want %d", workers, got, workers)
	}

	locked := false
	if err := store.WithLock(func() error {
		locked = true
		return nil
	}); err != nil || !locked {
		t.Fatalf("WithLock failed: locked=%v err=%v", locked, err)
	}

	// Import 超过 10 MiB 必须被拒绝。
	oversize := bytes.NewReader(bytes.Repeat([]byte("a"), maxImportBytes+1))
	if _, err := store.Import(oversize); !errors.Is(err, ErrValidation) {
		t.Fatalf("Import(oversize) error = %v, want ErrValidation", err)
	}
}

func TestRedactedCopyRecursiveAndCustomOverride(t *testing.T) {
	st, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Routing.ExternalOutbounds = []ExternalOutbound{
		{
			Tag:        "ext-nested",
			Type:       "socks",
			Server:     "1.2.3.4",
			ServerPort: 1080,
			Options: map[string]any{
				"api_token":       "t1",
				"dns_api_token":   "t2",
				"secret_key":      "t3",
				"access_key":      "t4",
				"bot_token":       "t5",
				"origin_ca_key":   "t6",
				"short_id":        "t7",
				"ech_key":         "t8",
				"authorization":   "Bearer abc",
				"bearer":          "raw-bearer",
				"private_key_pem": "-----BEGIN PRIVATE KEY-----",
				"passphrase":      "pass",
				"auth_token":      "auth",
				"client_secret":   "csec",
				"nested_list": []any{
					map[string]any{"token": "list-token", "label": "ok"},
				},
			},
		},
	}
	st.CustomOverride = map[string]any{
		"dns": map[string]any{
			"servers": []any{
				map[string]any{"authorization": "Bearer override", "tag": "dns-1"},
			},
		},
		"api_token": "override-token",
	}

	cp, err := st.RedactedCopy()
	if err != nil {
		t.Fatalf("RedactedCopy: %v", err)
	}

	opts := cp.Routing.ExternalOutbounds[0].Options
	for _, k := range []string{
		"api_token", "dns_api_token", "secret_key", "access_key", "bot_token",
		"origin_ca_key", "short_id", "ech_key", "authorization", "bearer",
		"private_key_pem", "passphrase", "auth_token", "client_secret",
	} {
		if opts[k] != RedactedValue {
			t.Errorf("options[%q] = %v, want %q", k, opts[k], RedactedValue)
		}
	}
	nestedItem := opts["nested_list"].([]any)[0].(map[string]any)
	if nestedItem["token"] != RedactedValue || nestedItem["label"] != "ok" {
		t.Fatalf("unexpected nested_list redaction: %+v", nestedItem)
	}
	if cp.CustomOverride["api_token"] != RedactedValue {
		t.Fatalf("custom_override.api_token not redacted: %+v", cp.CustomOverride)
	}
	srvEntry := cp.CustomOverride["dns"].(map[string]any)["servers"].([]any)[0].(map[string]any)
	if srvEntry["authorization"] != RedactedValue || srvEntry["tag"] != "dns-1" {
		t.Fatalf("unexpected custom_override nested redaction: %+v", srvEntry)
	}
	if st.CustomOverride["api_token"] != "override-token" {
		t.Fatalf("original CustomOverride mutated")
	}

	// Verify redactAny handles Go []string values directly.
	direct := redactAny(map[string]any{"token": []string{"s1", "", "s2"}, "hosts": []string{"a.com"}}).(map[string]any)
	if !slices.Equal(direct["token"].([]string), []string{RedactedValue, "", RedactedValue}) {
		t.Fatalf("redactAny([]string) sensitive failed: %+v", direct["token"])
	}
	if !slices.Equal(direct["hosts"].([]string), []string{"a.com"}) {
		t.Fatalf("redactAny([]string) non-sensitive failed: %+v", direct["hosts"])
	}
}

func TestValidateCertTagAndNewValidationGaps(t *testing.T) {
	for _, good := range []string{"prod", "edge-1.example_com", "A1", strings.Repeat("a", 64)} {
		if err := ValidateCertTag(good); err != nil {
			t.Errorf("ValidateCertTag(%q) unexpected error: %v", good, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "../evil", `a\b`, "a b", "self_signed", "SELF_SIGNED", "-lead", strings.Repeat("a", 65)} {
		if err := ValidateCertTag(bad); err == nil {
			t.Errorf("ValidateCertTag(%q) expected error, got nil", bad)
		}
	}

	cases := []struct {
		name   string
		mutate func(*State)
		errSub string
	}{
		{
			name: "duplicate cert tag across provider and managed rejected",
			mutate: func(s *State) {
				s.Certificates.Providers = []CertProvider{{Tag: "shared", Type: "acme"}}
				s.Certificates.Managed = []ManagedCert{{Tag: "shared", SourceType: "local"}}
			},
			errSub: "duplicate certificate tag",
		},
		{
			name: "managed cert reference mode requires absolute paths without dotdot",
			mutate: func(s *State) {
				s.Certificates.Managed = []ManagedCert{{
					Tag: "ref1", SourceType: "local", Mode: "reference",
					CertPath: "/etc/ssl/../evil.pem", KeyPath: "/etc/ssl/priv.key",
				}}
			},
			errSub: "..",
		},
		{
			name: "managed cert reference mode rejects relative path",
			mutate: func(s *State) {
				s.Certificates.Managed = []ManagedCert{{
					Tag: "ref2", SourceType: "local", Mode: "reference",
					CertPath: "rel.pem", KeyPath: "/etc/ssl/priv.key",
				}}
			},
			errSub: "absolute",
		},
		{
			name: "managed cert reference mode rejects empty key path",
			mutate: func(s *State) {
				s.Certificates.Managed = []ManagedCert{{
					Tag: "ref3", SourceType: "local", Mode: "reference",
					CertPath: "/etc/ssl/full.pem", KeyPath: "",
				}}
			},
			errSub: "key_path",
		},
		{
			name: "hysteria2 hop_ports rejects reversed range",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.HopPorts = []string{"30000:20000"}
			},
			errSub: "hop_ports",
		},
		{
			name: "hysteria2 hop_ports rejects mixed separators",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.HopPorts = []string{"20000:25000-30000"}
			},
			errSub: "hop_ports",
		},
		{
			name: "hysteria2 hop_interval_max rejects invalid duration",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.HopIntervalMax = "not-a-duration"
			},
			errSub: "hop_interval_max",
		},
		{
			name: "hysteria2 obfs packet size min > max rejected",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.Obfs.MinPacketSize = 1000
				s.Protocols.Hysteria2.Obfs.MaxPacketSize = 500
			},
			errSub: "min_packet_size",
		},
		{
			name: "hysteria2 obfs negative packet size rejected",
			mutate: func(s *State) {
				s.Protocols.Hysteria2.Obfs.MinPacketSize = -1
			},
			errSub: "non-negative",
		},
		{
			name: "shadowtls invalid ss_method when enabled rejected",
			mutate: func(s *State) {
				s.Protocols.ShadowTLSSS2022.Enabled = true
				s.Protocols.ShadowTLSSS2022.SSMethod = "aes-256-gcm"
			},
			errSub: "ss_method",
		},
		{
			name: "external outbound empty type rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{{Tag: "x", Server: "1.2.3.4", ServerPort: 1080}}
			},
			errSub: "type must not be empty",
		},
		{
			name: "external outbound socks missing server rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{{Tag: "x", Type: "socks", ServerPort: 1080}}
			},
			errSub: "server",
		},
		{
			name: "external outbound reserved tag rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{{Tag: "dns-out", Type: "socks", Server: "1.2.3.4", ServerPort: 1080}}
			},
			errSub: "reserved",
		},
		{
			name: "external outbound empty tag rejected",
			mutate: func(s *State) {
				s.Routing.ExternalOutbounds = []ExternalOutbound{{Tag: " ", Type: "socks", Server: "1.2.3.4", ServerPort: 1080}}
			},
			errSub: "tag must not be empty",
		},
		{
			name: "subscription listen invalid rejected",
			mutate: func(s *State) {
				s.Subscription.Server.Listen = "invalid-listen"
			},
			errSub: "subscription.server.listen",
		},
		{
			name: "warp enabled missing private_key rejected",
			mutate: func(s *State) {
				s.Routing.WARP.Enabled = true
				s.Routing.WARP.LocalV4 = "172.16.0.2/32"
			},
			errSub: "private_key",
		},
		{
			name: "warp enabled invalid local_v4 rejected",
			mutate: func(s *State) {
				s.Routing.WARP.Enabled = true
				s.Routing.WARP.PrivateKey = "pk"
				s.Routing.WARP.LocalV4 = "172.16.0.2"
			},
			errSub: "local_v4",
		},
		{
			name: "warp enabled invalid local_v6 rejected",
			mutate: func(s *State) {
				s.Routing.WARP.Enabled = true
				s.Routing.WARP.PrivateKey = "pk"
				s.Routing.WARP.LocalV4 = "172.16.0.2/32"
				s.Routing.WARP.LocalV6 = "10.0.0.1/32"
			},
			errSub: "local_v6",
		},
		{
			name: "cert sync schedule invalid interval rejected",
			mutate: func(s *State) {
				s.Certificates.SyncSchedule.Enabled = true
				s.Certificates.SyncSchedule.Interval = "0s"
			},
			errSub: "sync_schedule.interval",
		},
		{
			name: "ruleset schedule invalid interval rejected",
			mutate: func(s *State) {
				s.Routing.Ruleset.Schedule.Enabled = true
				s.Routing.Ruleset.Schedule.Interval = "bad"
			},
			errSub: "ruleset.schedule.interval",
		},
		{
			name: "server rule invalid ip_cidr rejected",
			mutate: func(s *State) {
				s.Routing.ServerRules = []ServerRule{{ID: "r1", Outbound: "direct", IPCIDRs: []string{"10.0.0.1"}}}
			},
			errSub: "server_rules[0].ip_cidrs",
		},
		{
			name: "custom rule invalid ip_cidr rejected",
			mutate: func(s *State) {
				s.Routing.CustomRules = []CustomRule{{ID: "c1", Scope: "server", Outbound: "direct", IPCIDRs: []string{"bad"}}}
			},
			errSub: "custom_rules[0].ip_cidrs",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := DefaultState()
			if err != nil {
				t.Fatalf("DefaultState: %v", err)
			}
			tc.mutate(st)
			err = st.Validate()
			if err == nil || !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tc.errSub) {
				t.Fatalf("Validate() err = %v, want ErrValidation containing %q", err, tc.errSub)
			}
		})
	}

	// Positive cases for day-based schedule interval, dash hop range, and open-ended obfs min packet size.
	valid, err := DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	valid.Certificates.SyncSchedule.Enabled = true
	valid.Certificates.SyncSchedule.Interval = "1d"
	valid.Routing.Ruleset.Schedule.Enabled = true
	valid.Routing.Ruleset.Schedule.Interval = "2d"
	valid.Protocols.Hysteria2.HopPorts = []string{"20000-30000", "40000"}
	valid.Protocols.Hysteria2.Obfs.MinPacketSize = 512
	valid.Protocols.Hysteria2.Obfs.MaxPacketSize = 0
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid day schedule / dash hop range / open-ended obfs rejected: %v", err)
	}
}
