package service

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/notify"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestPortConflictDetectionAndForce(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)

	occupied := map[string]map[int]bool{
		"tcp": {19001: true},
		"udp": {19002: true},
	}
	env.svc.deps.PortAvailable = func(network string, port int) bool {
		return !occupied[network][port]
	}

	// TCP 宿主机占用拦截
	if _, err := env.svc.PortSet(ctx, "anytls", 19001, PortSetOptions{}); err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use for occupied TCP port 19001, got %v", err)
	}

	// UDP 宿主机占用拦截（hysteria2 使用 UDP）
	if _, err := env.svc.PortSet(ctx, "hysteria2", 19002, PortSetOptions{}); err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use for occupied UDP port 19002, got %v", err)
	}

	// 已启用协议保持自身原端口不误报宿主机占用
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	ownPort := st.Protocols.AnyTLS.Port
	occupied["tcp"][ownPort] = true
	if _, err := env.svc.PortSet(ctx, "anytls", ownPort, PortSetOptions{}); err != nil {
		t.Fatalf("expected self port %d to be exempted, got %v", ownPort, err)
	}

	// Force 跳过宿主机占用检测，但仍拦截 state.json 内同传输层冲突
	if _, err := env.svc.PortSet(ctx, "anytls", 19001, PortSetOptions{Force: true}); err != nil {
		t.Fatalf("expected --force to bypass host occupancy check, got %v", err)
	}
	vlessPort := st.Protocols.VLESSReality.Port
	if _, err := env.svc.PortSet(ctx, "anytls", vlessPort, PortSetOptions{Force: true}); err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected state conflict with vless_reality port %d even with force, got %v", vlessPort, err)
	}

	// ProtoEnable 对未启用协议执行宿主机占用检查，支持 RandomPort 自动换端口
	st, _ = env.store.Load()
	tuicPort := st.Protocols.TUICv5.Port
	occupied["udp"][tuicPort] = true
	if _, err := env.svc.ProtoEnable(ctx, "tuic_v5", ProtoEnableOptions{}); err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use enabling tuic_v5 on occupied UDP port %d, got %v", tuicPort, err)
	}
	res, err := env.svc.ProtoEnable(ctx, "tuic_v5", ProtoEnableOptions{RandomPort: true})
	if err != nil {
		t.Fatalf("expected ProtoEnable RandomPort to succeed, got %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("expected fallback warning when random port assigned on enable")
	}
	st, _ = env.store.Load()
	if !st.Protocols.TUICv5.Enabled || st.Protocols.TUICv5.Port == tuicPort {
		t.Fatalf("expected tuic_v5 enabled on new port, got enabled=%v port=%d", st.Protocols.TUICv5.Enabled, st.Protocols.TUICv5.Port)
	}

	// naive 启用 QUIC 时同时检查 TCP 与 UDP 占用（需先配置真实域名证书）
	st, _ = env.store.Load()
	st.Certificates.Providers = append(st.Certificates.Providers, state.CertProvider{
		Tag:       "acme-naive",
		Type:      "acme",
		Domains:   []string{"naive.example.com"},
		KeyType:   "ecdsa-p256",
		Challenge: "http01",
	})
	st.Protocols.Naive.CertRef = "acme-naive"
	st.Protocols.Naive.QUIC = true
	st.Protocols.Naive.Port = 19002 // UDP 被占，TCP 空闲
	if err := env.store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	if _, err := env.svc.ProtoEnable(ctx, "naive", ProtoEnableOptions{}); err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected naive+QUIC enable to reject occupied UDP port 19002, got %v", err)
	}
}

func TestRandomPortAllocationAndCDNWarnings(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)

	// 模拟只有 2083 和 8443 在 TLS 标准端口中空闲
	env.svc.deps.PortAvailable = func(network string, port int) bool {
		if network == "tcp" && slices.Contains(cloudflareTLSPorts, port) {
			return port == 2083 || port == 8443
		}
		return port >= 10000 && port <= 60000 && port != 12345
	}

	// 普通随机分配落在 10000..60000
	p, err := env.svc.AllocateRandomPort(ctx, "anytls", false)
	if err != nil {
		t.Fatalf("AllocateRandomPort: %v", err)
	}
	if p < state.RandomPortMin || p > state.RandomPortMax || p == 12345 {
		t.Fatalf("unexpected random port %d", p)
	}

	// preferCDN 优先选中 Cloudflare 标准端口
	cdnRes, err := env.svc.PortSetRandom(ctx, "vless_httpupgrade_ech", true)
	if err != nil {
		t.Fatalf("PortSetRandom CDN: %v", err)
	}
	if cdnRes.Port != 2083 && cdnRes.Port != 8443 {
		t.Fatalf("expected CDN TLS port 2083 or 8443, got %d", cdnRes.Port)
	}
	if len(cdnRes.Warnings) != 0 {
		t.Fatalf("expected no warning for standard CDN port %d, got %v", cdnRes.Port, cdnRes.Warnings)
	}

	// vless_httpupgrade_ech 非标准端口返回非阻断 warning
	applyRes, err := env.svc.PortSet(ctx, "vless_httpupgrade_ech", 15555, PortSetOptions{})
	if err != nil {
		t.Fatalf("PortSet non-standard CDN port should succeed: %v", err)
	}
	if len(applyRes.Warnings) == 0 || !strings.Contains(applyRes.Warnings[0], "Cloudflare") {
		t.Fatalf("expected Cloudflare port warning, got %v", applyRes.Warnings)
	}

	// vmess_ws 仅在配置了 CDNHost/CDNAddresses 时返回 warning
	applyRes, err = env.svc.PortSet(ctx, "vmess_ws", 15556, PortSetOptions{})
	if err != nil {
		t.Fatalf("PortSet vmess_ws: %v", err)
	}
	if len(applyRes.Warnings) != 0 {
		t.Fatalf("expected no warning for vmess_ws without CDN host/addr, got %v", applyRes.Warnings)
	}
	st, _ := env.store.Load()
	st.Protocols.VMessWS.CDNHost = "ws.example.com"
	st.Protocols.VMessWS.TLS = false
	if err := env.store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	applyRes, err = env.svc.PortSet(ctx, "vmess_ws", 15557, PortSetOptions{})
	if err != nil {
		t.Fatalf("PortSet vmess_ws with CDN: %v", err)
	}
	if len(applyRes.Warnings) == 0 || !strings.Contains(applyRes.Warnings[0], "HTTP") {
		t.Fatalf("expected HTTP CDN warning for non-TLS vmess_ws, got %v", applyRes.Warnings)
	}
}

func TestInitGeoNAT64StatusAndSetNAT64(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	cfgPath := filepath.Join(dir, "config.json")
	certDir := filepath.Join(dir, "certs")

	var gotDetectGeo bool
	svc := NewService(Deps{
		Store:          state.NewStore(statePath),
		Core:           &fakeCore{version: core.SemVer{Major: 1, Minor: 14, Patch: 11}},
		Cert:           cert.NewManager(),
		ServiceManager: newFakeServiceManager(),
		Firewall:       &fakeFirewall{backend: sys.FirewallNFTables},
		CertDir:        certDir,
		PortAvailable:  func(string, int) bool { return true },
		HostProber: func(_ context.Context, opts sys.ProbeOptions) (sys.HostInfo, error) {
			if opts.DetectGeo {
				gotDetectGeo = true
			}
			return sys.HostInfo{
				OSID:           "debian",
				OSName:         "Debian 12",
				Arch:           "amd64",
				InitSystem:     sys.InitSystemd,
				PublicIPv6:     "2001:db8::10",
				PreferOutputIP: "v6",
				IPv6Only:       true,
				Geo: sys.GeoInfo{
					Country: "SG",
					Region:  "Singapore",
					ASN:     "AS13335",
					Org:     "Cloudflare, Inc.",
				},
			}, nil
		},
	})

	initRes, err := svc.Init(ctx, InitOptions{
		ConfigPath:      cfgPath,
		SkipCoreInstall: true,
	})
	if err != nil {
		t.Fatalf("Init IPv6-only: %v", err)
	}
	if !gotDetectGeo {
		t.Fatalf("expected Init to call HostProber with DetectGeo=true")
	}
	if !initRes.Host.IPv6Only {
		t.Fatalf("expected Host.IPv6Only=true")
	}

	report, err := svc.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if report.GeoCountry != "SG" || report.GeoRegion != "Singapore" || report.GeoASN != "AS13335" || report.GeoOrg != "Cloudflare, Inc." {
		t.Fatalf("unexpected geo in StatusReport: %+v", report)
	}
	if !report.NAT64Enabled || report.NAT64DNS != sys.DefaultNAT64DNS {
		t.Fatalf("expected auto NAT64 with default DNS, got enabled=%v dns=%q", report.NAT64Enabled, report.NAT64DNS)
	}

	// 运行时更新自定义 DNS64 并核对渲染结果包含 dns-nat64
	if _, err := svc.SetNAT64(ctx, true, "2a01:4f8:c2c:123f::1"); err != nil {
		t.Fatalf("SetNAT64: %v", err)
	}
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if !strings.Contains(string(rawCfg), `"dns-nat64"`) || !strings.Contains(string(rawCfg), `"2a01:4f8:c2c:123f::1"`) {
		t.Fatalf("expected dns-nat64 with custom DNS in rendered config:\n%s", string(rawCfg))
	}

	// 非法 DNS64 地址应被拒绝
	if _, err := svc.SetNAT64(ctx, true, "https://bad/dns"); err == nil {
		t.Fatalf("expected invalid NAT64 DNS to fail")
	}
}

func TestExternalWireGuardOutboundAndGitLabLinks(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)
	env.svc.deps.PortAvailable = func(string, int) bool { return true }

	// 外接 WireGuard 出口经 Apply 渲染至顶层 endpoints
	_, err := env.svc.RouteOutboundAdd(ctx, state.ExternalOutbound{
		Tag:        "wg-exit",
		Type:       "wireguard",
		Server:     "198.51.100.42",
		ServerPort: 51820,
		Options: map[string]any{
			"private_key":     "cHJpdmF0ZS1rZXktdGVzdC0wMDAwMDAwMDAwMDAwMDA=",
			"peer_public_key": "cHVibGljLWtleS10ZXN0LTAwMDAwMDAwMDAwMDAwMDA=",
			"local_address":   []string{"172.16.0.2/32", "fd00::2/128"},
			"mtu":             1380,
			"reserved":        []int{1, 2, 3},
		},
	})
	if err != nil {
		t.Fatalf("RouteOutboundAdd wireguard: %v", err)
	}
	rawCfg, err := os.ReadFile(env.configPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawCfg, &parsed); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	endpoints, _ := parsed["endpoints"].([]any)
	foundEP := false
	for _, item := range endpoints {
		m, _ := item.(map[string]any)
		if m["tag"] == "wg-exit" && m["type"] == "wireguard" {
			foundEP = true
		}
	}
	if !foundEP {
		t.Fatalf("expected wg-exit under top-level endpoints, got: %s", string(rawCfg))
	}

	// GitLab 推送直链：默认不含明文 token，显式 WithToken=true 才包含 token 与二维码
	const secretToken = "glpat-secret-xyz"
	if _, err := env.svc.SubGitLabSet(ctx, state.GitLabConfig{
		BaseURL:   "https://gitlab.example.com",
		ProjectID: "group/sub-repo",
		Branch:    "main",
		Token:     secretToken,
	}); err != nil {
		t.Fatalf("SubGitLabSet: %v", err)
	}
	env.svc.deps.SubRenderer = &fakeSubRenderer{
		bundle: &SubscriptionBundle{
			Files: []notify.GitLabFile{
				{Path: "sub/sing-box.json", Content: `{}`},
				{Path: "sub/mihomo.yaml", Content: `proxies: []`},
			},
		},
	}

	outNoTok, err := env.svc.SubGitLabPush(ctx, GitLabPushOptions{CommitMessage: "no token"})
	if err != nil {
		t.Fatalf("SubGitLabPush(no token): %v", err)
	}
	if len(outNoTok.Links) != 2 {
		t.Fatalf("expected 2 links, got %d", len(outNoTok.Links))
	}
	for _, l := range outNoTok.Links {
		if strings.Contains(l.URL, secretToken) || strings.Contains(l.URL, "private_token=") {
			t.Fatalf("default link must not leak token: %s", l.URL)
		}
		if l.QR != "" {
			t.Fatalf("expected empty QR when ShowQR=false")
		}
	}

	outWithTok, err := env.svc.SubGitLabPush(ctx, GitLabPushOptions{
		CommitMessage: "with token",
		WithToken:     true,
		ShowQR:        true,
	})
	if err != nil {
		t.Fatalf("SubGitLabPush(with token + qr): %v", err)
	}
	for _, l := range outWithTok.Links {
		if !strings.Contains(l.URL, "private_token="+url.QueryEscape(secretToken)) {
			t.Fatalf("expected escaped private_token in URL, got %s", l.URL)
		}
		if strings.TrimSpace(l.QR) == "" {
			t.Fatalf("expected terminal QR code when ShowQR=true for %s", l.Path)
		}
	}
}
