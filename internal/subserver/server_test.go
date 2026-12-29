package subserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newTestState(t *testing.T, cacheDir string) *state.State {
	t.Helper()
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.IPv4 = "203.0.113.42"
	st.Server.HostnameTag = "hk01"
	st.Certificates.SelfSigned.SHA256 = strings.Repeat("aa", 32)
	st.Routing.Ruleset.CacheDir = cacheDir
	return st
}

func writeTestCertPair(t *testing.T, certPath, keyPath, cn string, serialVal int64) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serialVal),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

func TestSubServerAuthAnd404(t *testing.T) {
	st := newTestState(t, t.TempDir())
	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	token := st.Subscription.Server.Token

	badPaths := []string{
		"/",
		"/health",
		"/sub/",
		"/sub/wrong-token",
		"/sub/" + token + "/unknown.json",
		"/sub/" + token + "/extra/path",
		"/rules/wrong-token/cn.srs",
		"/rules/" + token + "/../state.json",
		"/rules/" + token + "/%2e%2e/state.json",
		"/rules/" + token + "/sub/cn.srs",
		"/rules/" + token + "/cn.json",
		"/rules/" + token + "/.srs",
		"/rules/" + token + "/a..b.srs",
	}

	for _, p := range badPaths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", p, rec.Code)
		}
	}

	// 非 GET/HEAD 方法也统一返回 404。
	req := httptest.NewRequest(http.MethodPost, "/sub/"+token, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /sub/<token> status = %d, want 404", rec.Code)
	}
}

func TestSubServerUANegotiationAndExplicitRoutes(t *testing.T) {
	st := newTestState(t, t.TempDir())
	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	token := st.Subscription.Server.Token

	uaCases := []struct {
		ua       string
		wantCT   string
		validate func(t *testing.T, body []byte)
	}{
		{"SFA/1.14.0", contentTypeJSON, func(t *testing.T, b []byte) {
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil || m["$schema"] == nil {
				t.Fatalf("expected valid sing-box JSON, err=%v", err)
			}
		}},
		{"SFI/1.14", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) {
				t.Fatalf("invalid json")
			}
		}},
		{"sing-box 1.14.11", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) {
				t.Fatalf("invalid json")
			}
		}},
		{"ClashMeta/v1.18", contentTypeYAML, func(t *testing.T, b []byte) {
			var m map[string]any
			if err := yaml.Unmarshal(b, &m); err != nil || m["rule-providers"] == nil {
				t.Fatalf("expected valid mihomo YAML, err=%v", err)
			}
		}},
		{"Mihomo/1.19", contentTypeYAML, func(t *testing.T, b []byte) {
			var m map[string]any
			if err := yaml.Unmarshal(b, &m); err != nil {
				t.Fatalf("invalid yaml: %v", err)
			}
		}},
		{"Stash/2.6", contentTypeYAML, func(t *testing.T, b []byte) {
			var m map[string]any
			if err := yaml.Unmarshal(b, &m); err != nil {
				t.Fatalf("invalid yaml: %v", err)
			}
		}},
		{"curl/8.5.0", contentTypeText, func(t *testing.T, b []byte) {
			decoded, err := base64.StdEncoding.DecodeString(string(b))
			if err != nil || !strings.Contains(string(decoded), "vless://") {
				t.Fatalf("expected base64 share links, err=%v", err)
			}
		}},
		{"Mozilla/5.0", contentTypeText, func(t *testing.T, b []byte) {
			if _, err := base64.StdEncoding.DecodeString(string(b)); err != nil {
				t.Fatalf("expected base64 payload: %v", err)
			}
		}},
	}

	for _, tc := range uaCases {
		t.Run("UA_"+tc.ua, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, ts.URL+"/sub/"+token, nil)
			req.Header.Set("User-Agent", tc.ua)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if got := resp.Header.Get("Content-Type"); got != tc.wantCT {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantCT)
			}
			tc.validate(t, body)
		})
	}

	// 显式格式路由不受 User-Agent 影响。
	explicit := []struct {
		suffix string
		wantCT string
		check  string
	}{
		{"singbox.json", contentTypeJSON, `"$schema"`},
		{"mihomo.yaml", contentTypeYAML, "rule-providers:"},
		{"links.txt", contentTypeText, "vless://"},
		{"base64.txt", contentTypeText, ""},
	}
	for _, tc := range explicit {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/sub/"+token+"/"+tc.suffix, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("explicit %s failed: %v", tc.suffix, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("explicit %s status = %d, want 200", tc.suffix, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); got != tc.wantCT {
			t.Fatalf("explicit %s Content-Type = %q, want %q", tc.suffix, got, tc.wantCT)
		}
		if tc.check != "" && !strings.Contains(string(body), tc.check) {
			t.Fatalf("explicit %s body missing %q", tc.suffix, tc.check)
		}
	}
}

func TestSubServerQueryFormatAliases(t *testing.T) {
	st := newTestState(t, t.TempDir())
	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	token := st.Subscription.Server.Token

	cases := []struct {
		format   string
		ua       string
		wantCT   string
		validate func(t *testing.T, body []byte)
	}{
		{"sbox", "curl/8.5.0", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) || !strings.Contains(string(b), `"$schema"`) {
				t.Fatalf("expected sing-box JSON, got: %s", string(b))
			}
		}},
		{"SBOX", "Mozilla/5.0", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) {
				t.Fatalf("expected valid JSON")
			}
		}},
		{"sing-box", "ClashMeta/v1.18", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) {
				t.Fatalf("expected valid JSON")
			}
		}},
		{"singbox", "curl/8.5.0", contentTypeJSON, func(t *testing.T, b []byte) {
			if !json.Valid(b) {
				t.Fatalf("expected valid JSON")
			}
		}},
		{"mihomo", "sing-box 1.14", contentTypeYAML, func(t *testing.T, b []byte) {
			if !strings.Contains(string(b), "rule-providers:") {
				t.Fatalf("expected mihomo YAML")
			}
		}},
		{"CLASH", "curl/8.5.0", contentTypeYAML, func(t *testing.T, b []byte) {
			var doc map[string]any
			if err := yaml.Unmarshal(b, &doc); err != nil || doc["proxies"] == nil {
				t.Fatalf("expected valid clash/mihomo YAML, err=%v", err)
			}
		}},
		{"uri", "Mozilla/5.0", contentTypeText, func(t *testing.T, b []byte) {
			if !strings.Contains(string(b), "vless://") {
				t.Fatalf("expected plain share URIs, got: %s", string(b))
			}
		}},
		{"URI", "ClashMeta/v1.18", contentTypeText, func(t *testing.T, b []byte) {
			if !strings.Contains(string(b), "vless://") {
				t.Fatalf("expected plain share URIs")
			}
		}},
		{"base64", "sing-box 1.14", contentTypeText, func(t *testing.T, b []byte) {
			decoded, err := base64.StdEncoding.DecodeString(string(b))
			if err != nil || !strings.Contains(string(decoded), "vless://") {
				t.Fatalf("expected base64 share links, err=%v", err)
			}
		}},
		{"Base64", "ClashMeta/v1.18", contentTypeText, func(t *testing.T, b []byte) {
			if _, err := base64.StdEncoding.DecodeString(string(b)); err != nil {
				t.Fatalf("expected valid base64: %v", err)
			}
		}},
	}

	for _, tc := range cases {
		t.Run("format_"+tc.format, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/sub/"+token+"?format="+tc.format, nil)
			req.Header.Set("User-Agent", tc.ua)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.wantCT {
				t.Fatalf("Content-Type = %q, want %q", got, tc.wantCT)
			}
			tc.validate(t, rec.Body.Bytes())
		})
	}
}

func TestSubServerRulesSelfHostedAndETag(t *testing.T) {
	cacheDir := t.TempDir()
	srsContent := []byte("fake-srs-binary-content")
	mrsContent := []byte("fake-mrs-binary-content")
	if err := os.WriteFile(filepath.Join(cacheDir, "cn.srs"), srsContent, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "fakeip-filter.mrs"), mrsContent, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "CN.srs"), srsContent, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "foo.bar.srs"), srsContent, 0o644); err != nil {
		t.Fatal(err)
	}

	st := newTestState(t, cacheDir)
	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	token := st.Subscription.Server.Token

	// 首次请求返回 200 与 ETag。
	req1 := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/cn.srs", nil)
	rec1 := httptest.NewRecorder()
	srv.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("cn.srs status = %d, want 200", rec1.Code)
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("expected non-empty ETag")
	}
	if rec1.Body.String() != string(srsContent) {
		t.Fatalf("cn.srs body mismatch")
	}

	// 携带 If-None-Match 返回 304。
	req2 := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/cn.srs", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304", rec2.Code)
	}

	// .mrs 正常返回。
	req3 := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/fakeip-filter.mrs", nil)
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK || rec3.Body.String() != string(mrsContent) {
		t.Fatalf("fakeip-filter.mrs unexpected resp: code=%d body=%q", rec3.Code, rec3.Body.String())
	}

	// 大写与含单点的合法规则集文件名应正常返回 200。
	for _, name := range []string{"CN.srs", "foo.bar.srs"} {
		req := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/"+name, nil)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != string(srsContent) {
			t.Fatalf("%s unexpected resp: code=%d body=%q", name, rec.Code, rec.Body.String())
		}
	}

	// 不存在的规则返回 404。
	req4 := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/missing.srs", nil)
	rec4 := httptest.NewRecorder()
	srv.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusNotFound {
		t.Fatalf("missing.srs status = %d, want 404", rec4.Code)
	}
}

func TestSubServerBehindProxyAndRefresh(t *testing.T) {
	st := newTestState(t, t.TempDir())
	st.Subscription.Server.TLSMode = "behind_proxy"
	st.Subscription.Server.PublicURL = ""
	st.Routing.Ruleset.Mirror = "self-hosted"

	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New in behind_proxy without PublicURL should succeed: %v", err)
	}
	token := st.Subscription.Server.Token

	req := httptest.NewRequest(http.MethodGet, "/sub/"+token+"/singbox.json", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "sub.example.com")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("behind_proxy singbox.json status = %d, body=%s", rec.Code, rec.Body.String())
	}
	wantURLPrefix := "https://sub.example.com/rules/" + token + "/"
	if !strings.Contains(rec.Body.String(), wantURLPrefix) {
		t.Fatalf("expected forwarded self-hosted URL prefix %q in response", wantURLPrefix)
	}

	// Mihomo YAML 同样推导转发头。
	reqMH := httptest.NewRequest(http.MethodGet, "/sub/"+token+"/mihomo.yaml", nil)
	reqMH.Header.Set("X-Forwarded-Proto", "https")
	reqMH.Header.Set("X-Forwarded-Host", "edge.example.com")
	recMH := httptest.NewRecorder()
	srv.ServeHTTP(recMH, reqMH)
	if recMH.Code != http.StatusOK {
		t.Fatalf("behind_proxy mihomo.yaml status = %d", recMH.Code)
	}
	if !strings.Contains(recMH.Body.String(), "https://edge.example.com/rules/"+token+"/") {
		t.Fatalf("expected forwarded self-hosted MRS URL in mihomo response")
	}

	// 热刷新更换节点地址与 token 后立即生效。
	newState := newTestState(t, t.TempDir())
	newState.Server.IPv4 = "198.51.100.99"
	newState.Subscription.Server.Token = strings.Repeat("f", 64)
	if err := srv.Refresh(newState); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	// 旧 token 立即 404。
	recOld := httptest.NewRecorder()
	srv.ServeHTTP(recOld, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/singbox.json", nil))
	if recOld.Code != http.StatusNotFound {
		t.Fatalf("old token after Refresh status = %d, want 404", recOld.Code)
	}
	// 新 token 返回新 IP。
	recNew := httptest.NewRecorder()
	srv.ServeHTTP(recNew, httptest.NewRequest(http.MethodGet, "/sub/"+newState.Subscription.Server.Token+"/singbox.json", nil))
	if recNew.Code != http.StatusOK || !strings.Contains(recNew.Body.String(), "198.51.100.99") {
		t.Fatalf("new token response missing refreshed IP: code=%d", recNew.Code)
	}
}

func TestSubServerHotReloadCertificateAndRace(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "fullchain.pem")
	keyPath := filepath.Join(dir, "privkey.pem")
	writeTestCertPair(t, certPath, keyPath, "v1.example.com", 101)

	st := newTestState(t, t.TempDir())
	st.Certificates.Managed = []state.ManagedCert{
		{
			Tag:        "sub-managed",
			SourceType: "local",
			Mode:       "copy",
			CertPath:   certPath,
			KeyPath:    keyPath,
		},
	}
	st.Subscription.Server.TLSMode = "cert_ref"
	st.Subscription.Server.CertRef = "sub-managed"

	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if srv.TLSConfig() == nil {
		t.Fatalf("expected non-nil TLSConfig for cert_ref mode")
	}

	c1, err := srv.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatalf("GetCertificate v1: %v", err)
	}
	leaf1, err := x509.ParseCertificate(c1.Certificate[0])
	if err != nil || leaf1.SerialNumber.Int64() != 101 {
		t.Fatalf("unexpected v1 cert serial: %v err=%v", leaf1, err)
	}

	// 原子替换证书文件并更新 mtime，验证无重启热加载新证书。
	tmpCert := filepath.Join(dir, "fullchain.new.pem")
	tmpKey := filepath.Join(dir, "privkey.new.pem")
	writeTestCertPair(t, tmpCert, tmpKey, "v2.example.com", 202)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(tmpCert, future, future)
	_ = os.Chtimes(tmpKey, future, future)
	if err := os.Rename(tmpCert, certPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpKey, keyPath); err != nil {
		t.Fatal(err)
	}

	c2, err := srv.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatalf("GetCertificate v2: %v", err)
	}
	leaf2, err := x509.ParseCertificate(c2.Certificate[0])
	if err != nil || leaf2.SerialNumber.Int64() != 202 {
		t.Fatalf("expected hot-reloaded serial 202, got %v err=%v", leaf2.SerialNumber, err)
	}

	// 并发读写压力验证（配合 go test -race）。
	var wg sync.WaitGroup
	token := st.Subscription.Server.Token
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if id == 0 && j%5 == 0 {
					_ = srv.Refresh(st)
					continue
				}
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/singbox.json", nil))
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent request got %d", rec.Code)
				}
				if _, err := srv.GetCertificate(&tls.ClientHelloInfo{}); err != nil {
					t.Errorf("concurrent GetCertificate err: %v", err)
				}
			}
		}(i)
	}
	wg.Wait()

	// 验证 self_signed 模式也能通过 GetCertificate 动态加载证书。
	ssDir := t.TempDir()
	ssCert := filepath.Join(ssDir, "self.pem")
	ssKey := filepath.Join(ssDir, "self.key")
	writeTestCertPair(t, ssCert, ssKey, "self.local", 303)
	ssState := newTestState(t, t.TempDir())
	ssState.Certificates.SelfSigned.CertPath = ssCert
	ssState.Certificates.SelfSigned.KeyPath = ssKey
	ssState.Subscription.Server.TLSMode = "self_signed"
	if err := srv.Refresh(ssState); err != nil {
		t.Fatalf("Refresh self_signed: %v", err)
	}
	cSS, err := srv.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatalf("GetCertificate self_signed: %v", err)
	}
	leafSS, err := x509.ParseCertificate(cSS.Certificate[0])
	if err != nil || leafSS.SerialNumber.Int64() != 303 {
		t.Fatalf("unexpected self_signed cert serial: %v err=%v", leafSS, err)
	}

	// 验证 Graceful Shutdown 在未启动监听时也安全返回 nil。
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown idle server failed: %v", err)
	}
}

func TestSubServerPerDeviceIPv6QueryOverride(t *testing.T) {
	st := newTestState(t, t.TempDir())
	st.Server.ClientIPv6 = state.ClientIPv6True
	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	token := st.Subscription.Server.Token

	// 1. 默认请求保持 IPv6 开启，?ipv6=false / 0 / off / no 按单次请求关闭 IPv6。
	for _, q := range []string{"ipv6=false", "ipv6=0", "ipv6=off", "ipv6=no"} {
		reqMH := httptest.NewRequest(http.MethodGet, "/sub/"+token+"/mihomo.yaml?"+q, nil)
		recMH := httptest.NewRecorder()
		srv.ServeHTTP(recMH, reqMH)
		if recMH.Code != http.StatusOK {
			t.Fatalf("mihomo ?%s status = %d, want 200 (body=%s)", q, recMH.Code, recMH.Body.String())
		}
		var mh map[string]any
		if err := yaml.Unmarshal(recMH.Body.Bytes(), &mh); err != nil {
			t.Fatalf("unmarshal mihomo ?%s: %v", q, err)
		}
		if mh["ipv6"] != false || mh["dns"].(map[string]any)["ipv6"] != false {
			t.Errorf("mihomo ?%s expected ipv6=false & dns.ipv6=false, got ipv6=%v dns.ipv6=%v",
				q, mh["ipv6"], mh["dns"].(map[string]any)["ipv6"])
		}

		// UA 协商路径同步支持 ?ipv6=false。
		reqSB := httptest.NewRequest(http.MethodGet, "/sub/"+token+"?"+q, nil)
		reqSB.Header.Set("User-Agent", "SFA/1.14.11")
		recSB := httptest.NewRecorder()
		srv.ServeHTTP(recSB, reqSB)
		if recSB.Code != http.StatusOK {
			t.Fatalf("sing-box ?%s status = %d, want 200", q, recSB.Code)
		}
		var sb map[string]any
		if err := json.Unmarshal(recSB.Body.Bytes(), &sb); err != nil {
			t.Fatalf("unmarshal sing-box ?%s: %v", q, err)
		}
		var tunAddrs []any
		for _, in := range sb["inbounds"].([]any) {
			m := in.(map[string]any)
			if m["type"] == "tun" {
				tunAddrs = m["address"].([]any)
			}
		}
		if len(tunAddrs) != 1 || tunAddrs[0] != "172.19.0.1/30" {
			t.Errorf("sing-box ?%s tun address = %+v, want IPv4-only", q, tunAddrs)
		}
	}

	// 2. 不带参数、空参数及已移除的历史别名 ?client_ipv6=false 均回落到服务端全局默认（true）。
	for _, suffix := range []string{"/mihomo.yaml", "/mihomo.yaml?ipv6=", "/mihomo.yaml?client_ipv6=false"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+token+suffix, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("default %s status = %d, want 200", suffix, rec.Code)
		}
		var mh map[string]any
		if err := yaml.Unmarshal(rec.Body.Bytes(), &mh); err != nil {
			t.Fatalf("unmarshal default %s: %v", suffix, err)
		}
		if mh["ipv6"] != true || mh["dns"].(map[string]any)["ipv6"] != true {
			t.Errorf("default %s expected ipv6=true, got %v / %v", suffix, mh["ipv6"], mh["dns"].(map[string]any)["ipv6"])
		}
	}

	// 3. HEAD 请求与 links/base64 携带合法 ?ipv6=false 正常返回 200。
	recHead := httptest.NewRecorder()
	srv.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/sub/"+token+"/mihomo.yaml?ipv6=false", nil))
	if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
		t.Fatalf("HEAD ?ipv6=false status=%d len=%d", recHead.Code, recHead.Body.Len())
	}
	recLinks := httptest.NewRecorder()
	srv.ServeHTTP(recLinks, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/links.txt?ipv6=false", nil))
	if recLinks.Code != http.StatusOK {
		t.Fatalf("links.txt ?ipv6=false status=%d", recLinks.Code)
	}

	// 4. 反向覆写：服务端全局 client_ipv6=false 时，双栈设备可通过 ?ipv6=true / 1 / on 开启 IPv6。
	stOff := newTestState(t, t.TempDir())
	stOff.Subscription.Server.Token = token
	stOff.Server.ClientIPv6 = state.ClientIPv6False
	if err := srv.Refresh(stOff); err != nil {
		t.Fatalf("Refresh ipv6=false state: %v", err)
	}
	for _, q := range []string{"ipv6=true", "ipv6=1", "ipv6=on", "ipv6=yes"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/mihomo.yaml?"+q, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("reverse override ?%s status=%d", q, rec.Code)
		}
		var mh map[string]any
		if err := yaml.Unmarshal(rec.Body.Bytes(), &mh); err != nil {
			t.Fatalf("unmarshal reverse ?%s: %v", q, err)
		}
		if mh["ipv6"] != true || mh["dns"].(map[string]any)["ipv6"] != true {
			t.Errorf("reverse override ?%s expected ipv6=true, got %v / %v", q, mh["ipv6"], mh["dns"].(map[string]any)["ipv6"])
		}
	}

	// 5. 异常边界：合法令牌 + 非法参数返回 400；错误令牌仍返回 404（禁止鉴权侧信道）。
	for _, badQuery := range []string{"ipv6=flase", "ip_mode=dual", "proto=unknown_proto"} {
		recValidTok := httptest.NewRecorder()
		srv.ServeHTTP(recValidTok, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/mihomo.yaml?"+badQuery, nil))
		if recValidTok.Code != http.StatusBadRequest {
			t.Errorf("valid token ?%s status = %d, want 400", badQuery, recValidTok.Code)
		}

		recBadTok := httptest.NewRecorder()
		srv.ServeHTTP(recBadTok, httptest.NewRequest(http.MethodGet, "/sub/wrong-token/mihomo.yaml?"+badQuery, nil))
		if recBadTok.Code != http.StatusNotFound {
			t.Errorf("wrong token ?%s status = %d, want 404", badQuery, recBadTok.Code)
		}
	}

	// 6. 并发混合读写（-race 零竞态）。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			q := "ipv6=true"
			if id%2 == 0 {
				q = "ipv6=false"
			}
			for j := 0; j < 15; j++ {
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub/"+token+"/mihomo.yaml?"+q, nil))
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent ?%s status = %d", q, rec.Code)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestSubServerRemediationSecurityAndPrecedence(t *testing.T) {
	t.Run("publicURL takes precedence over forwarded headers even behind_proxy", func(t *testing.T) {
		cacheDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cacheDir, "cn.srs"), []byte("srs"), 0o644); err != nil {
			t.Fatal(err)
		}
		st := newTestState(t, cacheDir)
		st.Subscription.Server.TLSMode = "behind_proxy"
		st.Subscription.Server.PublicURL = "https://canonical.example.com"
		st.Routing.Ruleset.Mirror = "self-hosted"

		srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		token := st.Subscription.Server.Token
		req := httptest.NewRequest(http.MethodGet, "/sub/"+token+"/singbox.json", nil)
		req.Header.Set("X-Forwarded-Proto", "http")
		req.Header.Set("X-Forwarded-Host", "evil.example.com")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, "https://canonical.example.com/rules/"+token+"/") {
			t.Fatalf("expected canonical publicURL in rendered config, got: %s", body)
		}
		if strings.Contains(body, "evil.example.com") {
			t.Fatalf("forwarded host must NOT override explicit publicURL, got: %s", body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" ||
			rec.Header().Get("Referrer-Policy") != "no-referrer" ||
			rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected /sub headers: %v", rec.Header())
		}
	})

	t.Run("symlink escape blocked on /rules and private security headers set", func(t *testing.T) {
		cacheDir := t.TempDir()
		secretDir := t.TempDir()
		secretFile := filepath.Join(secretDir, "secret.srs")
		if err := os.WriteFile(secretFile, []byte("top-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretFile, filepath.Join(cacheDir, "evil.srs")); err != nil {
			t.Fatal(err)
		}
		goodContent := []byte("legit-srs-payload")
		if err := os.WriteFile(filepath.Join(cacheDir, "good.srs"), goodContent, 0o644); err != nil {
			t.Fatal(err)
		}

		st := newTestState(t, cacheDir)
		srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		token := st.Subscription.Server.Token

		reqSym := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/evil.srs", nil)
		recSym := httptest.NewRecorder()
		srv.ServeHTTP(recSym, reqSym)
		if recSym.Code != http.StatusNotFound {
			t.Fatalf("symlink /rules must return 404, got %d body=%q", recSym.Code, recSym.Body.String())
		}

		// HEAD before GET populates ETag without buffering body; GET returns identical ETag and body.
		reqHead := httptest.NewRequest(http.MethodHead, "/rules/"+token+"/good.srs", nil)
		recHead := httptest.NewRecorder()
		srv.ServeHTTP(recHead, reqHead)
		if recHead.Code != http.StatusOK || recHead.Body.Len() != 0 {
			t.Fatalf("HEAD good.srs code=%d len=%d", recHead.Code, recHead.Body.Len())
		}
		if recHead.Header().Get("Cache-Control") != "private, max-age=300" ||
			recHead.Header().Get("Referrer-Policy") != "no-referrer" ||
			recHead.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected /rules headers: %v", recHead.Header())
		}
		etag := recHead.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("expected non-empty ETag on HEAD")
		}

		reqGet := httptest.NewRequest(http.MethodGet, "/rules/"+token+"/good.srs", nil)
		recGet := httptest.NewRecorder()
		srv.ServeHTTP(recGet, reqGet)
		if recGet.Code != http.StatusOK || recGet.Header().Get("ETag") != etag || recGet.Body.String() != string(goodContent) {
			t.Fatalf("GET good.srs code=%d etag=%q (want %q) body=%q", recGet.Code, recGet.Header().Get("ETag"), etag, recGet.Body.String())
		}

		req304 := httptest.NewRequest(http.MethodHead, "/rules/"+token+"/good.srs", nil)
		req304.Header.Set("If-None-Match", etag)
		rec304 := httptest.NewRecorder()
		srv.ServeHTTP(rec304, req304)
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("HEAD If-None-Match code=%d, want 304", rec304.Code)
		}
	})

	t.Run("ListenAndServe handles nil ctx without panicking", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve ephemeral port: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		st := newTestState(t, t.TempDir())
		st.Subscription.Server.Listen = addr
		st.Subscription.Server.TLSMode = "none"
		srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		errCh := make(chan error, 1)
		go func() {
			errCh <- srv.ListenAndServe(nil) //nolint:staticcheck // intentionally testing nil ctx guard
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			srv.mu.RLock()
			ready := srv.httpSrv != nil
			srv.mu.RUnlock()
			if ready {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		if err := <-errCh; err != nil {
			t.Fatalf("ListenAndServe(nil) returned error: %v", err)
		}
	})
}

func TestResolveClientIPFamilyAndAdaptiveSubServer(t *testing.T) {
	cases := []struct {
		name        string
		remoteAddr  string
		xff         string
		xRealIP     string
		behindProxy bool
		want        string
	}{
		{"nil_request", "", "", "", false, "ipv4"},
		{"direct_ipv4", "203.0.113.10:54321", "2606:4700::1", "", false, "ipv4"},
		{"direct_ignores_xff_and_xri", "203.0.113.10:54321", "2606:4700::1, 203.0.113.1", "2001:4860:4860::8888", false, "ipv4"},
		{"direct_global_ipv6", "[2606:4700:4700::1111]:44321", "", "", false, "ipv6"},
		{"direct_mapped_ipv4", "[::ffff:203.0.113.10]:44321", "", "", false, "ipv4"},
		{"direct_loopback_ipv6", "[::1]:44321", "", "", false, "ipv4"},
		{"direct_ula_fc00", "[fc00::1]:44321", "", "", false, "ipv4"},
		{"direct_ula_fd00", "[fd12:3456:789a::1]:44321", "", "", false, "ipv4"},
		{"direct_link_local", "[fe80::1]:44321", "", "", false, "ipv4"},
		{"direct_unspecified", "[::]:44321", "", "", false, "ipv4"},
		{"proxy_xff_first_ipv6", "127.0.0.1:44321", "2606:4700:4700::1111, 203.0.113.5", "", true, "ipv6"},
		{"proxy_xff_mapped_ipv4", "127.0.0.1:44321", "::ffff:198.51.100.7", "2606:4700::1", true, "ipv4"},
		{"proxy_fallback_x_real_ip", "127.0.0.1:44321", "", "2001:4860:4860::8888", true, "ipv6"},
		{"proxy_fallback_remote_addr", "[2606:4700::1]:44321", "", "", true, "ipv6"},
		{"proxy_bad_xff_falls_through", "127.0.0.1:44321", "not-an-ip", "2606:4700::1", true, "ipv6"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r *http.Request
			if tc.name != "nil_request" {
				r = httptest.NewRequest(http.MethodGet, "/sub/tok", nil)
				r.RemoteAddr = tc.remoteAddr
				if tc.xff != "" {
					r.Header.Set("X-Forwarded-For", tc.xff)
				}
				if tc.xRealIP != "" {
					r.Header.Set("X-Real-IP", tc.xRealIP)
				}
			}
			if got := resolveClientIPFamily(r, tc.behindProxy); got != tc.want {
				t.Errorf("resolveClientIPFamily() = %q, want %q", got, tc.want)
			}
		})
	}

	// 双栈宿主机 + auto 默认模式：验证 IPv4 客户端、IPv6 客户端、观测头、Mihomo 首行注释与 links/base64 动态过滤。
	st := newTestState(t, t.TempDir())
	st.Server.IPv4 = "203.0.113.10"
	st.Server.IPv6 = "2001:db8::10"
	st.Server.OutputIPMode = state.OutputIPModeAuto
	st.Server.ClientIPv6 = state.ClientIPv6Auto
	st.Subscription.Server.TLSMode = "behind_proxy"
	st.Protocols.VLESSReality.Enabled = true
	st.Protocols.Hysteria2.Enabled = true
	st.Protocols.AnyTLS.Enabled = true

	srv, err := New(nil, cert.NewManager(), Options{InitialState: st})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	tok := st.Subscription.Server.Token

	// IPv4 客户端（via XFF）-> ipv6=false, ip_mode=v4
	reqV4 := httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/mihomo.yaml", nil)
	reqV4.Header.Set("X-Forwarded-For", "198.51.100.20")
	recV4 := httptest.NewRecorder()
	srv.ServeHTTP(recV4, reqV4)
	if recV4.Code != http.StatusOK {
		t.Fatalf("v4 mihomo status=%d", recV4.Code)
	}
	if recV4.Header().Get("X-Sub-Client-IP-Family") != "ipv4" ||
		recV4.Header().Get("X-Sub-Effective-IPv6") != "false" ||
		recV4.Header().Get("X-Sub-Effective-IP-Mode") != "v4" ||
		recV4.Header().Get("Vary") != "User-Agent, X-Forwarded-For, X-Real-IP" ||
		recV4.Header().Get("Cache-Control") != "no-store" ||
		recV4.Header().Get("Referrer-Policy") != "no-referrer" ||
		recV4.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected v4 response headers: %+v", recV4.Header())
	}
	wantHeader := "# sing-box-aio: client_ip_family=ipv4 effective_ipv6=false effective_ip_mode=v4\n"
	if !strings.HasPrefix(recV4.Body.String(), wantHeader) {
		t.Fatalf("mihomo YAML missing top comment header, got:\n%s", strings.SplitN(recV4.Body.String(), "\n", 3)[0])
	}
	if !strings.Contains(recV4.Body.String(), "# 客户端提示：当前下发纯 IPv4 配置") ||
		!strings.Contains(recV4.Body.String(), "Clash Verge Rev") {
		t.Fatalf("v4 mihomo YAML missing client IPv6 guidance comment:\n%s", strings.Join(strings.SplitN(recV4.Body.String(), "\n", 4)[:2], "\n"))
	}

	// IPv6 客户端（via XFF）-> ipv6=true, ip_mode=both
	reqV6 := httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/mihomo.yaml", nil)
	reqV6.Header.Set("X-Forwarded-For", "2606:4700:4700::1111")
	recV6 := httptest.NewRecorder()
	srv.ServeHTTP(recV6, reqV6)
	if recV6.Header().Get("X-Sub-Client-IP-Family") != "ipv6" ||
		recV6.Header().Get("X-Sub-Effective-IPv6") != "true" ||
		recV6.Header().Get("X-Sub-Effective-IP-Mode") != "both" {
		t.Fatalf("unexpected v6 response headers: %+v", recV6.Header())
	}
	wantV6Header := "# sing-box-aio: client_ip_family=ipv6 effective_ipv6=true effective_ip_mode=both\n"
	if !strings.HasPrefix(recV6.Body.String(), wantV6Header) {
		t.Fatalf("v6 mihomo YAML missing top comment header, got:\n%s", strings.SplitN(recV6.Body.String(), "\n", 3)[0])
	}
	if !strings.Contains(recV6.Body.String(), "# 客户端提示：当前下发双栈 IPv6 配置") ||
		!strings.Contains(recV6.Body.String(), "Clash Verge Rev") {
		t.Fatalf("v6 mihomo YAML missing dual-stack client IPv6 guidance comment:\n%s", strings.Join(strings.SplitN(recV6.Body.String(), "\n", 4)[:2], "\n"))
	}
	// 确认缓存切片未被重复 prepend 注释。
	recV6Again := httptest.NewRecorder()
	srv.ServeHTTP(recV6Again, reqV6)
	if strings.Count(recV6Again.Body.String(), "# sing-box-aio:") != 1 {
		t.Fatalf("mihomo comment header duplicated across requests")
	}

	// links.txt 与 base64.txt 必须走动态渲染，不受旧缓存旁路影响（?ip_mode=v4&proto=vless_reality,anytls&proto=vless_reality）。
	reqLinks := httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/links.txt?ip_mode=v4&proto=vless_reality,anytls&proto=vless_reality", nil)
	reqLinks.Header.Set("X-Forwarded-For", "2606:4700:4700::1111")
	recLinks := httptest.NewRecorder()
	srv.ServeHTTP(recLinks, reqLinks)
	if recLinks.Code != http.StatusOK {
		t.Fatalf("filtered links.txt status=%d", recLinks.Code)
	}
	bodyLinks := recLinks.Body.String()
	if !strings.Contains(bodyLinks, "vless://") || !strings.Contains(bodyLinks, "anytls://") ||
		strings.Contains(bodyLinks, "hysteria2://") || strings.Contains(bodyLinks, "2001:db8::10") {
		t.Fatalf("links.txt dynamic filtering failed:\n%s", bodyLinks)
	}

	reqB64 := httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/base64.txt?ip_mode=v6&proto=vless_reality", nil)
	recB64 := httptest.NewRecorder()
	srv.ServeHTTP(recB64, reqB64)
	if recB64.Code != http.StatusOK {
		t.Fatalf("filtered base64.txt status=%d", recB64.Code)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(recB64.Body.String()))
	if err != nil {
		t.Fatalf("decode filtered base64: %v", err)
	}
	if !strings.Contains(string(decoded), "2001:db8::10") || strings.Contains(string(decoded), "203.0.113.10") || strings.Contains(string(decoded), "hysteria2://") {
		t.Fatalf("base64.txt dynamic filtering failed:\n%s", string(decoded))
	}

	// 单栈收敛：无 IPv6 的宿主机上显式 ?ip_mode=both 应收敛为 X-Sub-Effective-IP-Mode: v4。
	stV4Only := newTestState(t, t.TempDir())
	stV4Only.Subscription.Server.Token = tok
	stV4Only.Server.IPv4 = "203.0.113.10"
	stV4Only.Server.IPv6 = ""
	if err := srv.Refresh(stV4Only); err != nil {
		t.Fatalf("Refresh v4-only: %v", err)
	}
	recConv := httptest.NewRecorder()
	srv.ServeHTTP(recConv, httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/mihomo.yaml?ip_mode=both", nil))
	if recConv.Header().Get("X-Sub-Effective-IP-Mode") != "v4" {
		t.Fatalf("expected both->v4 convergence on v4-only host, got %q", recConv.Header().Get("X-Sub-Effective-IP-Mode"))
	}

	// 纯 IPv6 宿主机上显式 ?ip_mode=both 应收敛为 X-Sub-Effective-IP-Mode: v6。
	stV6Only := newTestState(t, t.TempDir())
	stV6Only.Subscription.Server.Token = tok
	stV6Only.Server.IPv4 = ""
	stV6Only.Server.IPv6 = "2001:db8::10"
	if err := srv.Refresh(stV6Only); err != nil {
		t.Fatalf("Refresh v6-only: %v", err)
	}
	recConv6 := httptest.NewRecorder()
	srv.ServeHTTP(recConv6, httptest.NewRequest(http.MethodGet, "/sub/"+tok+"/mihomo.yaml?ip_mode=both", nil))
	if recConv6.Header().Get("X-Sub-Effective-IP-Mode") != "v6" {
		t.Fatalf("expected both->v6 convergence on v6-only host, got %q", recConv6.Header().Get("X-Sub-Effective-IP-Mode"))
	}
}
