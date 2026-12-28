package protocol

import (
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

type stubCertResolver struct {
	certs map[string]ResolvedCert
}

func (s stubCertResolver) Resolve(certRef string) (ResolvedCert, error) {
	if c, ok := s.certs[certRef]; ok {
		return c, nil
	}
	return ResolvedCert{
		CertPath: "/etc/sing-box-aio/certs/self.pem",
		KeyPath:  "/etc/sing-box-aio/certs/self.key",
		SNI:      "www.bing.com",
	}, nil
}

func enableAllProtocols(st *state.State) {
	st.Protocols.VLESSReality.Enabled = true
	st.Protocols.Hysteria2.Enabled = true
	st.Protocols.AnyTLS.Enabled = true
	st.Protocols.TUICv5.Enabled = true
	st.Protocols.TUICv5.ExtraPorts = []int{38444}
	st.Protocols.VMessWS.Enabled = true
	st.Protocols.VMessWS.TLS = true
	st.Protocols.VMessWS.CertRef = "acme-main"
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.CertRef = "acme-main"
	st.Protocols.ShadowTLSSS2022.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	st.Protocols.VLESSHTTPUpgradeECH.CertRef = "acme-main"
}

func TestRegistryGroupsAndMetadata(t *testing.T) {
	reg := NewRegistry()
	all := reg.List()
	if len(all) != 8 {
		t.Fatalf("registry count = %d, want 8", len(all))
	}
	primary := reg.ListByGroup(GroupPrimary)
	if len(primary) != 3 {
		t.Fatalf("primary count = %d, want 3", len(primary))
	}
	ext := reg.ListByGroup(GroupExtension)
	if len(ext) != 5 {
		t.Fatalf("extension count = %d, want 5", len(ext))
	}

	hy2, ok := reg.Get("hysteria2")
	if !ok {
		t.Fatalf("hysteria2 missing from registry")
	}
	if !hy2.RequiresCert || !hy2.CertMustNotBeEd25519 || hy2.Transport != TransportUDP {
		t.Fatalf("unexpected hysteria2 metadata: %+v", hy2)
	}
}

func TestAllProtocolsValidateBuildPortsAndReset(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	enableAllProtocols(st)
	st.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	st.Protocols.VLESSHTTPUpgradeECH.ECHKey = "-----BEGIN ECH KEYS-----\nAAECAw==\n-----END ECH KEYS-----"
	st.Server.KTLSEnabled = true

	resolver := stubCertResolver{
		certs: map[string]ResolvedCert{
			"acme-main": {ProviderTag: "acme-main", SNI: "example.com"},
		},
	}

	reg := NewRegistry()
	for _, d := range reg.List() {
		t.Run(d.Name, func(t *testing.T) {
			if err := d.Validate(st); err != nil {
				t.Fatalf("Validate(%s) failed: %v", d.Name, err)
			}
			ports := d.RequiredPorts(st)
			if len(ports) == 0 {
				t.Fatalf("RequiredPorts(%s) returned empty slice", d.Name)
			}
			if d.Name == "shadowtls_ss2022" && (len(ports) != 1 || ports[0].Protocol != TransportTCP) {
				t.Fatalf("shadowtls_ss2022 RequiredPorts = %+v, want single TCP port", ports)
			}
			if d.Name == "tuic_v5" && len(ports) != 2 {
				t.Fatalf("tuic_v5 RequiredPorts = %+v, want 2 UDP ports", ports)
			}
			if d.Name == "naive" && len(ports) != 2 {
				t.Fatalf("naive (quic=true) RequiredPorts = %+v, want TCP+UDP", ports)
			}

			inbounds, err := d.BuildServerInbounds(st, resolver)
			if err != nil {
				t.Fatalf("BuildServerInbounds(%s) failed: %v", d.Name, err)
			}
			if len(inbounds) == 0 {
				t.Fatalf("BuildServerInbounds(%s) returned empty slice", d.Name)
			}
			if d.Name == "shadowtls_ss2022" && len(inbounds) != 2 {
				t.Fatalf("shadowtls_ss2022 inbounds count = %d, want 2", len(inbounds))
			}

			for _, in := range inbounds {
				for _, forbidden := range []string{"sniff", "sniff_override_destination", "domain_strategy"} {
					if _, exists := in[forbidden]; exists {
						t.Fatalf("inbound %v contains forbidden field %q", in["tag"], forbidden)
					}
				}
			}

			if d.Name == "vless_httpupgrade_ech" {
				tlsMap := inbounds[0]["tls"].(map[string]any)
				if tlsMap["certificate_provider"] != "acme-main" {
					t.Fatalf("expected certificate_provider acme-main, got %v", tlsMap["certificate_provider"])
				}
				if _, hasTX := tlsMap["kernel_tx"]; hasTX {
					t.Fatalf("vless_httpupgrade_ech must not emit kernel_tx even when KTLSEnabled=true, got %v", tlsMap)
				}
				if _, hasRX := tlsMap["kernel_rx"]; hasRX {
					t.Fatalf("vless_httpupgrade_ech must not emit kernel_rx even when KTLSEnabled=true, got %v", tlsMap)
				}
				if ech, ok := tlsMap["ech"].(map[string]any); !ok || ech["enabled"] != true {
					t.Fatalf("expected ech.enabled=true, got %v", tlsMap["ech"])
				}
			}

			if d.Name == "hysteria2" {
				if _, hasObfs := inbounds[0]["obfs"]; hasObfs {
					t.Fatalf("expected no obfs by default on hysteria2, got %v", inbounds[0]["obfs"])
				}
				if inbounds[0]["bbr_profile"] != "standard" {
					t.Fatalf("expected bbr_profile standard, got %v", inbounds[0]["bbr_profile"])
				}
			}

			if err := d.ResetCredentials(st); err != nil {
				t.Fatalf("ResetCredentials(%s) failed: %v", d.Name, err)
			}
			if err := d.Validate(st); err != nil {
				t.Fatalf("Validate(%s) after reset failed: %v", d.Name, err)
			}
		})
	}
}

func TestProtocolValidationErrors(t *testing.T) {
	reg := NewRegistry()
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}

	st.Protocols.Hysteria2.Obfs.Type = "gecko"
	st.Protocols.Hysteria2.Obfs.MinPacketSize = 1400
	st.Protocols.Hysteria2.Obfs.MaxPacketSize = 800
	hy2, _ := reg.Get("hysteria2")
	if err := hy2.Validate(st); err == nil {
		t.Fatalf("expected error for gecko min_packet_size > max_packet_size")
	}

	st.Protocols.ShadowTLSSS2022.Enabled = true
	st.Protocols.ShadowTLSSS2022.SSPassword = "not-a-valid-key"
	stls, _ := reg.Get("shadowtls_ss2022")
	if err := stls.Validate(st); err == nil {
		t.Fatalf("expected error for invalid ss2022 key")
	}

	st.Protocols.AnyTLS.Enabled = true
	anytls, _ := reg.Get("anytls")
	if _, err := anytls.BuildServerInbounds(st, nil); err == nil {
		t.Fatalf("expected error when CertResolver is nil for cert-requiring protocol")
	}

	stBrutal, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	stBrutal.Protocols.Hysteria2.UpMbps = 40
	stBrutal.Protocols.Hysteria2.DownMbps = 0
	if err := hy2.Validate(stBrutal); err == nil {
		t.Fatalf("expected error for half-configured hysteria2 brutal bandwidth")
	}
	stBrutal.Protocols.Hysteria2.DownMbps = 200
	if err := hy2.Validate(stBrutal); err != nil {
		t.Fatalf("expected valid brutal bandwidth, got %v", err)
	}
	inbounds, err := hy2.BuildServerInbounds(stBrutal, stubCertResolver{})
	if err != nil {
		t.Fatalf("BuildServerInbounds(hysteria2 brutal): %v", err)
	}
	// Client perspective UpMbps=40, DownMbps=200 must swap on server inbound.
	if inbounds[0]["up_mbps"] != 200 || inbounds[0]["down_mbps"] != 40 {
		t.Fatalf("expected swapped server up_mbps=200 down_mbps=40, got %+v", inbounds[0])
	}
	if _, hasIgnore := inbounds[0]["ignore_client_bandwidth"]; hasIgnore {
		t.Fatalf("hysteria2 must never set ignore_client_bandwidth")
	}
	if _, hasBBR := inbounds[0]["bbr_profile"]; hasBBR {
		t.Fatalf("hysteria2 with brutal should omit bbr_profile")
	}

	stInvalidBBR := *stBrutal
	stInvalidBBR.Protocols.Hysteria2.BBRProfile = "turbo"
	if err := hy2.Validate(&stInvalidBBR); err == nil {
		t.Fatalf("expected error for invalid hysteria2 bbr_profile")
	}

	stNaive, _ := state.DefaultState()
	stNaive.Protocols.Naive.Enabled = true
	stNaive.Protocols.Naive.CertRef = "self_signed"
	naiveDesc, _ := reg.Get("naive")
	if err := naiveDesc.Validate(stNaive); err == nil {
		t.Fatalf("expected naive Validate to reject self_signed")
	}

	stVMess, _ := state.DefaultState()
	stVMess.Protocols.VMessWS.Enabled = true
	stVMess.Protocols.VMessWS.TLS = true
	stVMess.Protocols.VMessWS.CertRef = ""
	vmessDesc, _ := reg.Get("vmess_ws")
	if err := vmessDesc.Validate(stVMess); err == nil {
		t.Fatalf("expected vmess_ws Validate to reject empty cert_ref when TLS=true")
	}

	stHU, _ := state.DefaultState()
	stHU.Protocols.VLESSHTTPUpgradeECH.Enabled = true
	stHU.Protocols.VLESSHTTPUpgradeECH.CertRef = ""
	huDesc, _ := reg.Get("vless_httpupgrade_ech")
	if err := huDesc.Validate(stHU); err == nil {
		t.Fatalf("expected vless_httpupgrade_ech Validate to reject empty cert_ref")
	}
	stHU.Protocols.VLESSHTTPUpgradeECH.CertRef = "self_signed"
	stHU.Protocols.VLESSHTTPUpgradeECH.ECHEnabled = true
	stHU.Protocols.VLESSHTTPUpgradeECH.ECHKey = ""
	if err := huDesc.Validate(stHU); err == nil {
		t.Fatalf("expected vless_httpupgrade_ech Validate to reject missing ech_key when ech_enabled=true")
	}
}
