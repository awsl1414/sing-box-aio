package protocol

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

func writeTempEd25519Cert(t *testing.T) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ed25519.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatalf("create ed25519 cert: %v", err)
	}
	p := filepath.Join(t.TempDir(), "ed25519.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(p, pemBytes, 0o644); err != nil {
		t.Fatalf("write ed25519 cert: %v", err)
	}
	return p
}

func TestCheckReadinessAllProtocols(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}

	// 5 个开箱即用协议默认均应为 ready。
	for _, name := range []string{"vless_reality", "hysteria2", "anytls", "tuic_v5", "shadowtls_ss2022"} {
		rep := CheckReadiness(st, name)
		if !rep.Ready || rep.Status != ReadinessReady || rep.NeedsConfig {
			t.Fatalf("%s default readiness = %+v, want ready out-of-the-box", name, rep)
		}
		if len(rep.ClientSupport) == 0 {
			t.Fatalf("%s must declare ClientSupport", name)
		}
	}

	// 3 个需显式配置的扩展协议默认均应为 needs_config。
	for _, name := range []string{"naive", "vmess_ws", "vless_httpupgrade_ech"} {
		rep := CheckReadiness(st, name)
		if rep.Ready || rep.Status != ReadinessNeedsConfig || !rep.NeedsConfig {
			t.Fatalf("%s default readiness = %+v, want needs_config", name, rep)
		}
		if len(rep.MissingItems) == 0 || rep.CLIGuide == "" {
			t.Fatalf("%s needs_config report missing items or CLIGuide: %+v", name, rep)
		}
	}

	// hysteria2 开启 gecko 时应提示仅 sing-box 1.14+ 支持。
	hy2Gecko := *st
	hy2Gecko.Protocols.Hysteria2.Obfs.Type = "gecko"
	rep := CheckReadiness(&hy2Gecko, "hysteria2")
	if !rep.Ready || !strings.Contains(rep.CompatNote, "sing-box 1.14+") {
		t.Fatalf("hysteria2 gecko report = %+v, want ready with sing-box 1.14+ CompatNote", rep)
	}

	// hysteria2 引用 Ed25519 Provider 或 Ed25519 托管证书文件时应被拒绝。
	edCertPath := writeTempEd25519Cert(t)
	stEd := *st
	stEd.Certificates.Providers = []state.CertProvider{{Tag: "ed-prov", Type: "acme", KeyType: "ed25519", Domains: []string{"ed.example.com"}}}
	stEd.Certificates.Managed = []state.ManagedCert{{Tag: "ed-managed", SourceType: "local", CertPath: edCertPath, KeyPath: edCertPath + ".key"}}
	stEd.Protocols.Hysteria2.CertRef = "ed-prov"
	if r := CheckReadiness(&stEd, "hysteria2"); r.Ready {
		t.Fatalf("expected hysteria2 with ed25519 provider to be not ready: %+v", r)
	}
	stEd.Protocols.Hysteria2.CertRef = "ed-managed"
	if r := CheckReadiness(&stEd, "hysteria2"); r.Ready {
		t.Fatalf("expected hysteria2 with ed25519 managed cert file to be not ready: %+v", r)
	}

	// naive 严禁空证书与 self_signed，仅接受真实存在的 Provider/Managed。
	stNaive := *st
	stNaive.Certificates.Providers = []state.CertProvider{{Tag: "acme-main", Type: "acme", KeyType: "ecdsa-p256", Domains: []string{"example.com"}}}
	stNaive.Protocols.Naive.CertRef = "self_signed"
	if r := CheckReadiness(&stNaive, "naive"); r.Ready || !r.NeedsDomainCert {
		t.Fatalf("naive must reject self_signed: %+v", r)
	}
	stNaive.Protocols.Naive.CertRef = "missing-tag"
	if r := CheckReadiness(&stNaive, "naive"); r.Ready {
		t.Fatalf("naive must reject missing cert_ref: %+v", r)
	}
	stNaive.Protocols.Naive.CertRef = "acme-main"
	if r := CheckReadiness(&stNaive, "naive"); !r.Ready {
		t.Fatalf("naive with valid provider cert should be ready: %+v", r)
	} else {
		wantSupport := []string{"sing-box", "Clash/Mihomo", "NaiveProxy 客户端"}
		if len(r.ClientSupport) != len(wantSupport) {
			t.Fatalf("naive ClientSupport = %v, want %v", r.ClientSupport, wantSupport)
		}
		for i, want := range wantSupport {
			if r.ClientSupport[i] != want {
				t.Fatalf("naive ClientSupport[%d] = %q, want %q", i, r.ClientSupport[i], want)
			}
		}
		wantNote := "需真实域名证书（不支持自签）；Clash/Mihomo 需内核 >= 1.19.36"
		if r.CompatNote != wantNote {
			t.Fatalf("naive CompatNote = %q, want %q", r.CompatNote, wantNote)
		}
	}

	// vmess_ws 严禁裸开明文直连；允许 CDN 路径或直连 TLS + 有效证书路径。
	stVMess := *st
	stVMess.Protocols.VMessWS.TLS = false
	stVMess.Protocols.VMessWS.CDNHost = ""
	if r := CheckReadiness(&stVMess, "vmess_ws"); r.Ready {
		t.Fatalf("vmess_ws must reject bare plaintext direct node: %+v", r)
	}
	stVMess.Protocols.VMessWS.TLS = true
	stVMess.Protocols.VMessWS.CertRef = ""
	if r := CheckReadiness(&stVMess, "vmess_ws"); r.Ready {
		t.Fatalf("vmess_ws with TLS=true and empty cert_ref must not be ready: %+v", r)
	}
	stVMess.Protocols.VMessWS.CertRef = "self_signed"
	if r := CheckReadiness(&stVMess, "vmess_ws"); !r.Ready {
		t.Fatalf("vmess_ws with TLS=true and self_signed should be ready: %+v", r)
	}
	stVMess.Protocols.VMessWS.TLS = false
	stVMess.Protocols.VMessWS.CertRef = ""
	stVMess.Protocols.VMessWS.CDNHost = "cdn.example.com"
	if r := CheckReadiness(&stVMess, "vmess_ws"); !r.Ready {
		t.Fatalf("vmess_ws with CDNHost should be ready: %+v", r)
	}

	// vless_httpupgrade_ech 必须显式绑定有效证书；开启 ECH 时提示兼容说明。
	stHU := *st
	stHU.Protocols.VLESSHTTPUpgradeECH.CertRef = ""
	if r := CheckReadiness(&stHU, "vless_httpupgrade_ech"); r.Ready {
		t.Fatalf("vless_httpupgrade_ech must reject empty cert_ref: %+v", r)
	}
	stHU.Protocols.VLESSHTTPUpgradeECH.CertRef = "self_signed"
	stHU.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	if r := CheckReadiness(&stHU, "vless_httpupgrade_ech"); r.Ready {
		t.Fatalf("vless_httpupgrade_ech with ECHEnabled=true and empty ECHKey must not be ready: %+v", r)
	}
	stHU.Protocols.VLESSHTTPUpgradeECH.ECHKey = "-----BEGIN ECH KEYS-----\nAAECAw==\n-----END ECH KEYS-----"
	r := CheckReadiness(&stHU, "vless_httpupgrade_ech")
	if !r.Ready || !strings.Contains(r.CompatNote, "Clash/Mihomo 仅按普通 HTTPUpgrade TLS 连接") {
		t.Fatalf("vless_httpupgrade_ech with ECH = %+v", r)
	}

	// hysteria2 invalid BBRProfile / asymmetric bandwidth must fail readiness.
	stHy2Bad := *st
	stHy2Bad.Protocols.Hysteria2.BBRProfile = "invalid"
	if r := CheckReadiness(&stHy2Bad, "hysteria2"); r.Ready {
		t.Fatalf("hysteria2 with invalid BBRProfile must not be ready: %+v", r)
	}
	stHy2Bad = *st
	stHy2Bad.Protocols.Hysteria2.UpMbps = 50
	stHy2Bad.Protocols.Hysteria2.DownMbps = 0
	if r := CheckReadiness(&stHy2Bad, "hysteria2"); r.Ready {
		t.Fatalf("hysteria2 with half-configured bandwidth must not be ready: %+v", r)
	}

	// checkCertForProtocol must fail closed on empty self_signed/managed paths, empty provider domains, and unreadable cert file.
	stEmptySS := *st
	stEmptySS.Certificates.SelfSigned.CertPath = ""
	if r := CheckReadiness(&stEmptySS, "hysteria2"); r.Ready {
		t.Fatalf("hysteria2 with empty self_signed cert_path must not be ready: %+v", r)
	}
	stBadCert := *st
	stBadCert.Certificates.Providers = []state.CertProvider{{Tag: "empty-dom", Type: "acme", KeyType: "ecdsa-p256"}}
	stBadCert.Protocols.Naive.CertRef = "empty-dom"
	if r := CheckReadiness(&stBadCert, "naive"); r.Ready {
		t.Fatalf("naive with provider missing domains must not be ready: %+v", r)
	}
	stBadCert.Certificates.Managed = []state.ManagedCert{{Tag: "missing-file", SourceType: "local", CertPath: "/nonexistent/cert.pem", KeyPath: "/nonexistent/cert.key"}}
	stBadCert.Protocols.Hysteria2.CertRef = "missing-file"
	if r := CheckReadiness(&stBadCert, "hysteria2"); r.Ready {
		t.Fatalf("hysteria2 with unreadable managed cert must fail closed: %+v", r)
	}
}

func TestNoSilentCertFallbackNoKTLSAndTUICAuthTimeout(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.KTLSEnabled = true
	resolver := stubCertResolver{
		certs: map[string]ResolvedCert{
			"self_signed": {CertPath: "/self.pem", KeyPath: "/self.key", SNI: "www.bing.com"},
			"acme-main":   {ProviderTag: "acme-main", SNI: "example.com"},
		},
	}
	reg := NewRegistry()

	// naive 拒绝空与 self_signed。
	naiveDesc, _ := reg.Get("naive")
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = ""
	if _, err := naiveDesc.BuildServerInbounds(st, resolver); err == nil {
		t.Fatalf("naive must reject empty cert_ref in BuildServerInbounds")
	}
	st.Protocols.Naive.CertRef = "self_signed"
	if _, err := naiveDesc.BuildServerInbounds(st, resolver); err == nil {
		t.Fatalf("naive must reject self_signed cert_ref in BuildServerInbounds")
	}

	// vless_httpupgrade_ech 拒绝空 cert_ref；绑定后绝不输出 kTLS。
	huDesc, _ := reg.Get("vless_httpupgrade_ech")
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = ""
	if _, err := huDesc.BuildServerInbounds(st, resolver); err == nil {
		t.Fatalf("vless_httpupgrade_ech must reject empty cert_ref in BuildServerInbounds")
	}
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "acme-main"
	huInbounds, err := huDesc.BuildServerInbounds(st, resolver)
	if err != nil {
		t.Fatalf("vless_httpupgrade_ech build failed: %v", err)
	}
	huTLS := huInbounds[0]["tls"].(map[string]any)
	if _, hasTX := huTLS["kernel_tx"]; hasTX {
		t.Fatalf("vless_httpupgrade_ech must never emit kernel_tx: %+v", huTLS)
	}
	if _, hasRX := huTLS["kernel_rx"]; hasRX {
		t.Fatalf("vless_httpupgrade_ech must never emit kernel_rx: %+v", huTLS)
	}

	// vmess_ws 开启 TLS 时拒绝空 cert_ref。
	vmessDesc, _ := reg.Get("vmess_ws")
	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = ""
	if _, err := vmessDesc.BuildServerInbounds(st, resolver); err == nil {
		t.Fatalf("vmess_ws with TLS=true must reject empty cert_ref in BuildServerInbounds")
	}

	// anytls 即使全局 KTLSEnabled=true 也绝不输出 kernel_tx/kernel_rx。
	anytlsDesc, _ := reg.Get("anytls")
	anyInbounds, err := anytlsDesc.BuildServerInbounds(st, resolver)
	if err != nil {
		t.Fatalf("anytls build failed: %v", err)
	}
	anyTLS := anyInbounds[0]["tls"].(map[string]any)
	if _, hasTX := anyTLS["kernel_tx"]; hasTX {
		t.Fatalf("anytls must never emit kernel_tx: %+v", anyTLS)
	}
	if _, hasRX := anyTLS["kernel_rx"]; hasRX {
		t.Fatalf("anytls must never emit kernel_rx: %+v", anyTLS)
	}

	// tuic_v5 auth_timeout 必须为 10s，heartbeat 为 10s。
	tuicDesc, _ := reg.Get("tuic_v5")
	st.Protocols.TUICv5.Enabled = true
	tuicInbounds, err := tuicDesc.BuildServerInbounds(st, resolver)
	if err != nil {
		t.Fatalf("tuic_v5 build failed: %v", err)
	}
	if tuicInbounds[0]["auth_timeout"] != "10s" || tuicInbounds[0]["heartbeat"] != "10s" {
		t.Fatalf("tuic_v5 timeouts = (%v, %v), want (10s, 10s)", tuicInbounds[0]["auth_timeout"], tuicInbounds[0]["heartbeat"])
	}
}
