package sys

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeTLSConn struct {
	net.Conn
	remoteAddr net.Addr
	state      tls.ConnectionState
}

func (f *fakeTLSConn) RemoteAddr() net.Addr {
	if f.remoteAddr != nil {
		return f.remoteAddr
	}
	return &net.TCPAddr{IP: net.ParseIP("203.0.113.10"), Port: 443}
}

func (f *fakeTLSConn) Close() error {
	if f.Conn != nil {
		return f.Conn.Close()
	}
	return nil
}

func (f *fakeTLSConn) ConnectionState() tls.ConnectionState {
	return f.state
}

func TestDefaultRealitySNICandidates(t *testing.T) {
	if len(DefaultRealitySNICandidates) == 0 {
		t.Fatal("DefaultRealitySNICandidates must not be empty")
	}
	if !slices.Contains(DefaultRealitySNICandidates, "learn.microsoft.com") {
		t.Fatalf("expected learn.microsoft.com in DefaultRealitySNICandidates, got %v", DefaultRealitySNICandidates)
	}
	if slices.Contains(DefaultRealitySNICandidates, "apple.com") {
		t.Fatalf("legacy apple.com must not appear in DefaultRealitySNICandidates, got %v", DefaultRealitySNICandidates)
	}
}

func TestProbeRealitySNIWithDialerCases(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		dial     SNITLSDialFunc
		wantOK   bool
		wantTLS  string
		wantALPN string
		wantNote string
		wantIP   string
	}{
		{
			name: "empty host",
			host: "   ",
			dial: func(context.Context, string, string, *tls.Config) (net.Conn, error) {
				t.Fatal("dial must not be called for empty host")
				return nil, nil
			},
			wantOK:   false,
			wantNote: "域名为空",
		},
		{
			name: "tls13 with h2 passes",
			host: "learn.microsoft.com",
			dial: func(_ context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
				if network != "tcp" || addr != "learn.microsoft.com:443" {
					t.Fatalf("unexpected dial target: %s %s", network, addr)
				}
				if cfg.ServerName != "learn.microsoft.com" {
					t.Fatalf("ServerName = %q, want learn.microsoft.com", cfg.ServerName)
				}
				if cfg.MinVersion != tls.VersionTLS12 {
					t.Fatalf("MinVersion = %#x, want TLS 1.2", cfg.MinVersion)
				}
				if !slices.Equal(cfg.NextProtos, []string{"h2", "http/1.1"}) {
					t.Fatalf("NextProtos = %v, want [h2 http/1.1]", cfg.NextProtos)
				}
				return &fakeTLSConn{
					remoteAddr: &net.TCPAddr{IP: net.ParseIP("13.107.246.45"), Port: 443},
					state: tls.ConnectionState{
						Version:            tls.VersionTLS13,
						NegotiatedProtocol: "h2",
					},
				}, nil
			},
			wantOK:   true,
			wantTLS:  "TLSv1.3",
			wantALPN: "h2",
			wantNote: "支持 TLS 1.3 与 h2",
			wantIP:   "13.107.246.45",
		},
		{
			name: "http1.1 only rejected",
			host: "apple.com",
			dial: func(context.Context, string, string, *tls.Config) (net.Conn, error) {
				return &fakeTLSConn{
					state: tls.ConnectionState{
						Version:            tls.VersionTLS13,
						NegotiatedProtocol: "http/1.1",
					},
				}, nil
			},
			wantOK:   false,
			wantTLS:  "TLSv1.3",
			wantALPN: "http/1.1",
			wantNote: "仅协商 http/1.1，不支持 h2（不建议用于 Reality）",
		},
		{
			name: "empty alpn rejected",
			host: "no-alpn.example.com",
			dial: func(context.Context, string, string, *tls.Config) (net.Conn, error) {
				return &fakeTLSConn{
					state: tls.ConnectionState{
						Version:            tls.VersionTLS13,
						NegotiatedProtocol: "",
					},
				}, nil
			},
			wantOK:   false,
			wantTLS:  "TLSv1.3",
			wantALPN: "",
			wantNote: "未协商 ALPN h2（不建议用于 Reality）",
		},
		{
			name: "tls12 only rejected",
			host: "legacy-tls.example.com",
			dial: func(context.Context, string, string, *tls.Config) (net.Conn, error) {
				return &fakeTLSConn{
					state: tls.ConnectionState{
						Version:            tls.VersionTLS12,
						NegotiatedProtocol: "h2",
					},
				}, nil
			},
			wantOK:   false,
			wantTLS:  "TLSv1.2",
			wantALPN: "h2",
			wantNote: "仅支持 TLS 1.2，不满足 Reality 要求的 TLS 1.3",
		},
		{
			name: "timeout error reported in Chinese",
			host: "slow.example.com",
			dial: func(ctx context.Context, _ string, _ string, _ *tls.Config) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			wantOK:   false,
			wantNote: "连接超时",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := ProbeRealitySNIWithDialer(context.Background(), tc.host, 50*time.Millisecond, tc.dial)
			if res.OK != tc.wantOK {
				t.Fatalf("OK = %v, want %v (result=%+v)", res.OK, tc.wantOK, res)
			}
			if res.TLSVersion != tc.wantTLS {
				t.Fatalf("TLSVersion = %q, want %q", res.TLSVersion, tc.wantTLS)
			}
			if res.ALPN != tc.wantALPN {
				t.Fatalf("ALPN = %q, want %q", res.ALPN, tc.wantALPN)
			}
			if tc.wantNote != "" && res.Note != tc.wantNote {
				t.Fatalf("Note = %q, want %q", res.Note, tc.wantNote)
			}
			if tc.wantIP != "" && res.ResolvedIP != tc.wantIP {
				t.Fatalf("ResolvedIP = %q, want %q", res.ResolvedIP, tc.wantIP)
			}
		})
	}
}

func TestProbeRealitySNICanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := ProbeRealitySNIWithDialer(ctx, "cancel.example.com", time.Second, func(c context.Context, _, _ string, _ *tls.Config) (net.Conn, error) {
		return nil, c.Err()
	})
	if res.OK || res.Note != "探测已取消" {
		t.Fatalf("unexpected canceled result: %+v", res)
	}
}

func TestProbeRealitySNIsWithDialerSortsAndDeduplicates(t *testing.T) {
	delays := map[string]time.Duration{
		"slow-ok.example.com": 35 * time.Millisecond,
		"fast-ok.example.com": 5 * time.Millisecond,
		"bad.example.com":     1 * time.Millisecond,
	}
	dial := func(_ context.Context, _, addr string, _ *tls.Config) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		time.Sleep(delays[host])
		alpn := "h2"
		if host == "bad.example.com" {
			alpn = "http/1.1"
		}
		return &fakeTLSConn{
			state: tls.ConnectionState{
				Version:            tls.VersionTLS13,
				NegotiatedProtocol: alpn,
			},
		}, nil
	}

	got := ProbeRealitySNIsWithDialer(context.Background(), []string{
		"bad.example.com",
		"slow-ok.example.com",
		"fast-ok.example.com",
		"FAST-OK.EXAMPLE.COM",
		"   ",
	}, time.Second, dial)

	if len(got) != 3 {
		t.Fatalf("len(results) = %d, want 3 (%+v)", len(got), got)
	}
	if got[0].Host != "fast-ok.example.com" || !got[0].OK {
		t.Fatalf("got[0] = %+v, want fast-ok.example.com (OK=true)", got[0])
	}
	if got[1].Host != "slow-ok.example.com" || !got[1].OK {
		t.Fatalf("got[1] = %+v, want slow-ok.example.com (OK=true)", got[1])
	}
	if got[2].Host != "bad.example.com" || got[2].OK {
		t.Fatalf("got[2] = %+v, want bad.example.com (OK=false)", got[2])
	}
}

func TestProbeRealitySNILocalTLSServer(t *testing.T) {
	cert := mustGenerateSelfSignedTLSCert(t)

	startServer := func(nextProtos []string) (string, func()) {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS13,
			NextProtos:   nextProtos,
		})
		if err != nil {
			t.Fatalf("tls.Listen: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer func() { _ = c.Close() }()
					if tc, ok := c.(*tls.Conn); ok {
						_ = tc.Handshake()
					}
				}(conn)
			}
		}()
		return ln.Addr().String(), func() {
			_ = ln.Close()
			<-done
		}
	}

	insecureDial := func(ctx context.Context, network, addr string, cfg *tls.Config) (net.Conn, error) {
		clone := cfg.Clone()
		clone.InsecureSkipVerify = true
		d := &tls.Dialer{NetDialer: &net.Dialer{}, Config: clone}
		return d.DialContext(ctx, network, addr)
	}

	h2Addr, stopH2 := startServer([]string{"h2", "http/1.1"})
	defer stopH2()
	resH2 := ProbeRealitySNIWithDialer(context.Background(), h2Addr, time.Second, insecureDial)
	if !resH2.OK || resH2.TLSVersion != "TLSv1.3" || resH2.ALPN != "h2" || resH2.ResolvedIP != "127.0.0.1" {
		t.Fatalf("expected local h2 server to pass, got %+v", resH2)
	}

	h1Addr, stopH1 := startServer([]string{"http/1.1"})
	defer stopH1()
	resH1 := ProbeRealitySNIWithDialer(context.Background(), h1Addr, time.Second, insecureDial)
	if resH1.OK || !strings.Contains(resH1.Note, "http/1.1") {
		t.Fatalf("expected local http/1.1 server to fail with ALPN note, got %+v", resH1)
	}
}

func mustGenerateSelfSignedTLSCert(t *testing.T) tls.Certificate {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
}
