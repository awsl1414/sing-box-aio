package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

func TestAPIClientEndpointsAndAuth(t *testing.T) {
	const secret = "test-secret-token"
	var sawReloadPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(APIVersion{Version: "1.14.11"})
		case "/connections":
			_ = json.NewEncoder(w).Encode(ConnectionsSnapshot{
				DownloadTotal: 2048,
				UploadTotal:   1024,
				Connections:   []ConnectionInfo{{ID: "c1", Upload: 100, Download: 200}},
			})
		case "/configs":
			if r.Method != http.MethodPut || r.URL.Query().Get("force") != "true" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			sawReloadPath = body["path"]
			w.WriteHeader(http.StatusNoContent)
		case "/proxies":
			_ = json.NewEncoder(w).Encode(ProxiesSnapshot{
				Proxies: map[string]ProxyInfo{
					"direct": {Name: "direct", Type: "Direct", UDP: true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewAPIClient(strings.TrimPrefix(srv.URL, "http://"), secret, 2*time.Second)

	ver, err := client.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if ver.Version != "1.14.11" {
		t.Fatalf("version = %q, want 1.14.11", ver.Version)
	}

	conns, err := client.Connections(context.Background())
	if err != nil {
		t.Fatalf("Connections: %v", err)
	}
	if conns.DownloadTotal != 2048 || len(conns.Connections) != 1 {
		t.Fatalf("unexpected connections snapshot: %+v", conns)
	}

	if err := client.ReloadConfigs(context.Background(), "/etc/sing-box/config.json"); err != nil {
		t.Fatalf("ReloadConfigs: %v", err)
	}
	if sawReloadPath != "/etc/sing-box/config.json" {
		t.Fatalf("reload path = %q, want /etc/sing-box/config.json", sawReloadPath)
	}

	proxies, err := client.Proxies(context.Background())
	if err != nil {
		t.Fatalf("Proxies: %v", err)
	}
	if proxies.Proxies["direct"].Type != "Direct" {
		t.Fatalf("unexpected proxies snapshot: %+v", proxies)
	}

	badClient := NewAPIClient(srv.URL, "wrong-secret", 2*time.Second)
	if _, err := badClient.Version(context.Background()); app.ExitCodeOf(err) != app.ExitSystem {
		t.Fatalf("expected ExitSystem on 401, got err=%v", err)
	}
}

func TestAPIClientContextTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	client := NewAPIClient(srv.URL, "", 50*time.Millisecond)
	if _, err := client.Version(context.Background()); err == nil {
		t.Fatalf("expected timeout error, got nil")
	}
}

func TestAPIClientWildcardAndNoProxy(t *testing.T) {
	cases := map[string]string{
		":9090":               "http://127.0.0.1:9090",
		"0.0.0.0:9090":        "http://127.0.0.1:9090",
		"[::]:9090":           "http://[::1]:9090",
		":::9090":             "http://[::1]:9090",
		"http://0.0.0.0:9090": "http://127.0.0.1:9090",
		"http://[::]:9090":    "http://[::1]:9090",
	}
	for in, want := range cases {
		c := NewAPIClient(in, "secret", time.Second)
		if c.BaseURL != want {
			t.Errorf("NewAPIClient(%q).BaseURL = %q, want %q", in, c.BaseURL, want)
		}
		tr, ok := c.HTTPClient.Transport.(*http.Transport)
		if !ok || tr.Proxy != nil {
			t.Errorf("NewAPIClient(%q) must disable HTTP proxy via Proxy: nil", in)
		}
	}
}
