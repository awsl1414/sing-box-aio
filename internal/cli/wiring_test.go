package cli

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestBatch7BCLIPortRandomCDNAndForce(t *testing.T) {
	env := newCLITestEnv(t, true)

	// port set --random --cdn-port --json
	code, out, errOut := env.exec("port", "set", "vless_httpupgrade_ech", "--random", "--cdn-port", "--json")
	mustOK(t, code, out, errOut, "port set --random --cdn-port")
	var randResp struct {
		OK   bool `json:"ok"`
		Data struct {
			Protocol string `json:"protocol"`
			Port     int    `json:"port"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &randResp); err != nil {
		t.Fatalf("decode random port json: %v\n%s", err, out)
	}
	if !randResp.OK || randResp.Data.Protocol != "vless_httpupgrade_ech" || randResp.Data.Port <= 0 {
		t.Fatalf("unexpected random port response: %+v", randResp)
	}

	// port set --random 与显式端口参数互斥
	code, _, _ = env.exec("port", "set", "anytls", "12345", "--random", "--json")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage when combining --random with explicit port, got %d", code)
	}

	// port set --force 与 proto enable --random-port 正常执行
	code, out, errOut = env.exec("port", "set", "anytls", "28449", "--force")
	mustOK(t, code, out, errOut, "port set --force")
	code, out, errOut = env.exec("proto", "enable", "shadowtls_ss2022", "--random-port", "--cdn-port", "--json")
	mustOK(t, code, out, errOut, "proto enable --random-port")
}

func TestBatch7BCLIGeoNAT64WireGuardAndGitLabLinks(t *testing.T) {
	// 1. init --nat64-dns + status 人类输出 & --json
	env := newCLITestEnv(t, false)
	env.svc = service.NewService(service.Deps{
		Store:          state.NewStore(env.statePath),
		Core:           env.coreMgr,
		Cert:           cert.NewManager(),
		ServiceManager: env.svcMgr,
		Firewall:       env.fw,
		SubRenderer:    service.DefaultSubscriptionRenderer{},
		GitLabClient:   func(_ state.GitLabConfig) (service.GitLabPusher, error) { return cliFakeGitLab{}, nil },
		PortAvailable:  func(string, int) bool { return true },
		CertDir:        env.certDir,
		HostProber: func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{
				OSName:         "Debian 12",
				Arch:           "amd64",
				InitSystem:     sys.InitSystemd,
				PublicIPv6:     "2001:db8::99",
				PreferOutputIP: "v6",
				IPv6Only:       true,
				Geo: sys.GeoInfo{
					Country: "JP",
					Region:  "Tokyo",
					ASN:     "AS13335",
					Org:     "Cloudflare",
				},
			}, nil
		},
	})
	env.coreMgr.version = core.SemVer{Major: 1, Minor: 14, Patch: 11}

	code, out, errOut := env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--nat64-dns", "2a01:4f8:c2c:123f::1")
	mustOK(t, code, out, errOut, "init --nat64-dns")
	if !strings.Contains(out, "JP") || !strings.Contains(out, "AS13335") {
		t.Fatalf("expected geo summary in init output:\n%s", out)
	}

	code, out, errOut = env.exec("status")
	mustOK(t, code, out, errOut, "status human")
	if !strings.Contains(out, "JP") || !strings.Contains(out, "纯 IPv6 兼容 (NAT64):   已启用（DNS64: 2a01:4f8:c2c:123f::1）") {
		t.Fatalf("expected geo and NAT64 in status human output:\n%s", out)
	}

	code, out, errOut = env.exec("status", "--json")
	mustOK(t, code, out, errOut, "status --json")
	var stResp struct {
		OK   bool `json:"ok"`
		Data struct {
			GeoCountry   string `json:"geo_country"`
			GeoASN       string `json:"geo_asn"`
			NAT64Enabled bool   `json:"nat64_enabled"`
			NAT64DNS     string `json:"nat64_dns"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &stResp); err != nil {
		t.Fatalf("decode status json: %v\n%s", err, out)
	}
	if stResp.Data.GeoCountry != "JP" || stResp.Data.GeoASN != "AS13335" || !stResp.Data.NAT64Enabled {
		t.Fatalf("unexpected status json data: %+v", stResp.Data)
	}

	// route nat64 set --disable / --enable --dns
	code, out, errOut = env.exec("route", "nat64", "set", "--disable")
	mustOK(t, code, out, errOut, "route nat64 set --disable")
	code, out, errOut = env.exec("route", "nat64", "set", "--enable", "--dns", "2a00:1098:2b::1", "--json")
	mustOK(t, code, out, errOut, "route nat64 set --enable")
	code, _, _ = env.exec("route", "nat64", "set", "--enable", "--disable")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for conflicting --enable/--disable, got %d", code)
	}

	// 2. route outbound add --type wireguard ...
	code, out, errOut = env.exec(
		"route", "outbound", "add",
		"--tag", "wg-cli",
		"--type", "wireguard",
		"--server", "198.51.100.77",
		"--port", "51820",
		"--private-key", "cHJpdmF0ZS1rZXktY2xpLTAwMDAwMDAwMDAwMDAwMDA=",
		"--peer-public-key", "cHVibGljLWtleS1jbGktMDAwMDAwMDAwMDAwMDAwMDA=",
		"--local-address", "172.16.0.9/32,fd00::9/128",
		"--preshared-key", "cHNrLWNsaS0wMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA=",
		"--mtu", "1400",
		"--reserved", "1,2,3",
	)
	mustOK(t, code, out, errOut, "route outbound add wireguard")
	rawCfg, err := os.ReadFile(env.cfgPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if !strings.Contains(string(rawCfg), `"wg-cli"`) || !strings.Contains(string(rawCfg), `"endpoints"`) {
		t.Fatalf("expected wg-cli rendered under endpoints:\n%s", string(rawCfg))
	}

	// 3. sub gitlab push 默认无明文 token；--with-token --qr 输出鉴权直链与二维码
	const token = "glpat-cli-secret-999"
	code, out, errOut = env.exec("sub", "gitlab", "set", "--base-url", "https://gitlab.example.com", "--project-id", "org/subs", "--branch", "main", "--token", token)
	mustOK(t, code, out, errOut, "sub gitlab set")

	code, out, errOut = env.exec("sub", "gitlab", "push", "--message", "no tok")
	mustOK(t, code, out, errOut, "sub gitlab push default")
	if strings.Contains(out, token) || strings.Contains(out, "private_token=") {
		t.Fatalf("default gitlab push output must not leak token:\n%s", out)
	}
	if !strings.Contains(out, "https://gitlab.example.com/api/v4/projects/") {
		t.Fatalf("expected raw URL in gitlab push output:\n%s", out)
	}

	code, out, errOut = env.exec("sub", "gitlab", "push", "--message", "with tok", "--with-token", "--qr", "--json")
	mustOK(t, code, out, errOut, "sub gitlab push --with-token --qr --json")
	var glResp struct {
		OK   bool `json:"ok"`
		Data struct {
			Links []service.GitLabDirectLink `json:"links"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &glResp); err != nil {
		t.Fatalf("decode gitlab push json: %v\n%s", err, out)
	}
	if len(glResp.Data.Links) == 0 {
		t.Fatalf("expected direct links in gitlab push json: %s", out)
	}
	for _, l := range glResp.Data.Links {
		if !strings.Contains(l.URL, "private_token="+url.QueryEscape(token)) {
			t.Fatalf("expected escaped private_token in %s", l.URL)
		}
		if strings.TrimSpace(l.QR) == "" {
			t.Fatalf("expected QR code for %s", l.Path)
		}
	}
}
