package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func resolveLiveSingBoxBinary(t *testing.T) string {
	t.Helper()
	if envBin := strings.TrimSpace(os.Getenv("SING_BOX_BIN")); envBin != "" {
		info, err := os.Stat(envBin)
		if err != nil {
			t.Fatalf("SING_BOX_BIN=%q is not accessible: %v", envBin, err)
		}
		if info.IsDir() {
			t.Fatalf("SING_BOX_BIN=%q is a directory, expected executable file", envBin)
		}
		if info.Mode()&0o111 == 0 {
			t.Fatalf("SING_BOX_BIN=%q is not executable (mode %v)", envBin, info.Mode())
		}
		out, err := exec.Command(envBin, "version").CombinedOutput()
		if err != nil {
			t.Fatalf("SING_BOX_BIN=%q failed to run 'version': %v\n%s", envBin, err, string(out))
		}
		return envBin
	}

	bin, err := exec.LookPath("sing-box")
	if err != nil {
		t.Skip("SING_BOX_BIN not set and sing-box not found in PATH")
	}
	return bin
}

func runLiveSingBoxCheck(t *testing.T, bin, name string, raw []byte) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), name+".json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatalf("write %s config: %v", name, err)
	}
	out, err := exec.Command(bin, "check", "-c", cfgPath).CombinedOutput()
	combined := string(out)
	if err != nil {
		t.Fatalf("sing-box check failed for %s: %v\noutput:\n%s\nconfig:\n%s", name, err, combined, string(raw))
	}
	if strings.Contains(strings.ToLower(combined), "deprecated") ||
		strings.Contains(combined, "FATAL") ||
		strings.Contains(combined, "ERROR") {
		t.Fatalf("sing-box check output for %s contains forbidden warning/error:\n%s\nconfig:\n%s", name, combined, string(raw))
	}
}

func makeLiveTestWGKey(seed byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
}

func generateLiveTestSelfSignedCert(t *testing.T) *cert.SelfSignResult {
	t.Helper()
	dir := t.TempDir()
	res, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
		SNI:       "www.bing.com",
		ValidDays: 30,
		CertPath:  filepath.Join(dir, "self.pem"),
		KeyPath:   filepath.Join(dir, "self.key"),
		Now:       time.Now,
	})
	if err != nil {
		t.Fatalf("generate self-signed test cert: %v", err)
	}
	return res
}

func TestLiveSingBoxCheck(t *testing.T) {
	bin := resolveLiveSingBoxBinary(t)
	ss := generateLiveTestSelfSignedCert(t)

	t.Run("server_primary_3_protocols", func(t *testing.T) {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Certificates.SelfSigned.CertPath = ss.CertPath
		st.Certificates.SelfSigned.KeyPath = ss.KeyPath
		st.Certificates.SelfSigned.SHA256 = ss.SHA256
		st.Certificates.SelfSigned.PubKeySHA256 = ss.PubKeySHA256
		st.Certificates.SelfSigned.SNI = "www.bing.com"

		raw, err := RenderServerConfig(st, ServerRenderOptions{})
		if err != nil {
			t.Fatalf("RenderServerConfig primary: %v", err)
		}
		runLiveSingBoxCheck(t, bin, "server-primary", raw)
	})

	t.Run("server_all_8_protocols_and_features", func(t *testing.T) {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Certificates.SelfSigned.CertPath = ss.CertPath
		st.Certificates.SelfSigned.KeyPath = ss.KeyPath
		st.Certificates.SelfSigned.SHA256 = ss.SHA256
		st.Certificates.SelfSigned.PubKeySHA256 = ss.PubKeySHA256
		st.Certificates.SelfSigned.SNI = "www.bing.com"
		st.Certificates.Managed = []state.ManagedCert{
			{
				Tag:          "live-domain",
				SourceType:   "local",
				Mode:         "copy",
				CertPath:     ss.CertPath,
				KeyPath:      ss.KeyPath,
				Domain:       "ech.example.com",
				CAIssued:     true,
				SHA256:       ss.SHA256,
				PubKeySHA256: ss.PubKeySHA256,
			},
		}

		st.Server.NAT64Enabled = true
		st.Server.NAT64DNS = "2001:67c:2b0::4"

		st.Protocols.Hysteria2.UpMbps = 50
		st.Protocols.Hysteria2.DownMbps = 100
		st.Protocols.Hysteria2.Obfs.MinPacketSize = 512
		st.Protocols.Hysteria2.Obfs.MaxPacketSize = 1200

		st.Protocols.TUICv5.Enabled = true
		st.Protocols.TUICv5.ExtraPorts = []int{38444}

		st.Protocols.VMessWS.Enabled = true
		st.Protocols.VMessWS.TLS = true
		st.Protocols.VMessWS.CertRef = "live-domain"

		st.Protocols.Naive.Enabled = true
		st.Protocols.Naive.QUIC = true
		st.Protocols.Naive.CertRef = "live-domain"

		st.Protocols.ShadowTLSSS2022.Enabled = true

		st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
		st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
		st.Protocols.VLESSHTTPUpgradeECH.CDNHost = "ech.example.com"
		st.Protocols.VLESSHTTPUpgradeECH.CertRef = "live-domain"

		echKeyPEM, _, err := core.NewManager(bin).GenerateECHKeypair(context.Background(), "ech.example.com")
		if err != nil {
			t.Fatalf("GenerateECHKeypair via %s: %v", bin, err)
		}
		echKeyPath := filepath.Join(t.TempDir(), "ech.key")
		if err := os.WriteFile(echKeyPath, []byte(echKeyPEM), 0o600); err != nil {
			t.Fatalf("write ech key: %v", err)
		}

		st.Routing.WARP = state.WARPConfig{
			Enabled:    true,
			PrivateKey: makeLiveTestWGKey(0x01),
			LocalV4:    "172.16.0.2/32",
			LocalV6:    "2606:4700:110::2/128",
			Reserved:   [3]int{1, 2, 3},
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
				Tag:        "ext-wg",
				Type:       "wireguard",
				Server:     "198.51.100.20",
				ServerPort: 51820,
				Detour:     "ext-socks",
				Options: map[string]any{
					"private_key":     makeLiveTestWGKey(0x02),
					"peer_public_key": makeLiveTestWGKey(0x03),
					"local_address":   []string{"10.66.66.2/32", "fd42:42:42::2/128"},
					"allowed_ips":     []string{"0.0.0.0/0", "::/0"},
				},
			},
		}
		st.Routing.ServerRules = []state.ServerRule{
			{ID: "s1", Name: "block-example", Outbound: "block", Domains: []string{"ads.example.com"}, Enabled: true},
			{ID: "s2", Name: "warp-rule", Outbound: "warp", Domains: []string{"warp.example.com"}, Enabled: true},
			{ID: "s3", Name: "ext-wg-rule", Outbound: "ext-wg", Domains: []string{"internal.example.org"}, Enabled: true},
		}
		st.CustomOverride = map[string]any{
			"log": map[string]any{
				"level":     "warn",
				"timestamp": nil,
			},
		}

		raw, err := RenderServerConfig(st, ServerRenderOptions{
			ECHKeyPath: echKeyPath,
		})
		if err != nil {
			t.Fatalf("RenderServerConfig full: %v", err)
		}
		runLiveSingBoxCheck(t, bin, "server-full-8-protocols", raw)
	})

	for _, ipv6Enabled := range []bool{true, false} {
		name := "client_singbox_dual_stack_ipv6_on"
		if !ipv6Enabled {
			name = "client_singbox_dual_stack_ipv6_off"
		}
		t.Run(name, func(t *testing.T) {
			st, err := state.DefaultState()
			if err != nil {
				t.Fatalf("DefaultState: %v", err)
			}
			st.Server.IPv4 = "203.0.113.10"
			st.Server.IPv6 = "2001:db8::10"
			st.Server.OutputIPMode = "both"
			if ipv6Enabled {
				st.Server.ClientIPv6 = state.ClientIPv6True
			} else {
				st.Server.ClientIPv6 = state.ClientIPv6False
			}
			st.Server.HostnameTag = "ci01"

			st.Certificates.SelfSigned.CertPath = ss.CertPath
			st.Certificates.SelfSigned.KeyPath = ss.KeyPath
			st.Certificates.SelfSigned.SHA256 = ss.SHA256
			st.Certificates.SelfSigned.PubKeySHA256 = ss.PubKeySHA256
			st.Certificates.SelfSigned.SNI = "www.bing.com"

			st.Protocols.Hysteria2.UpMbps = 50
			st.Protocols.Hysteria2.DownMbps = 100
			st.Protocols.VMessWS.Enabled = true
			st.Protocols.VMessWS.TLS = true
			st.Protocols.VMessWS.CDNHost = "cdn.example.com"
			st.Protocols.VMessWS.CDNAddresses = []string{"edge1.example.com", "edge2.example.com"}
			// 官方无 CGO Linux 二进制不含 cronet 动态库，客户端矩阵显式排除 naive 出站。
			st.Protocols.Naive.Enabled = false

			raw, err := RenderClientSingBox(st, ClientRenderOptions{})
			if err != nil {
				t.Fatalf("RenderClientSingBox (%s): %v", name, err)
			}
			runLiveSingBoxCheck(t, bin, name, raw)
		})
	}
}
