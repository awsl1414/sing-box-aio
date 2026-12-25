package render

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

// RenderShareLinks 生成所有已启用（且符合 opts.Protocols 过滤条件）节点的标准分享 URI 列表。
func RenderShareLinks(st *state.State, opts ClientRenderOptions) ([]string, error) {
	if err := validateClientState(st); err != nil {
		return nil, err
	}

	serverAddr := resolveClientServerAddr(st, opts)
	filter := buildProtocolFilter(opts)
	var links []string

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("security", "reality")
		q.Set("type", "tcp")
		q.Set("flow", "xtls-rprx-vision")
		q.Set("sni", cfg.SNI)
		q.Set("fp", "chrome")
		q.Set("pbk", cfg.PublicKey)
		if cfg.ShortID != "" {
			q.Set("sid", cfg.ShortID)
		}
		u := url.URL{
			Scheme:   "vless",
			User:     url.User(cfg.UUID),
			Host:     formatHostPort(serverAddr, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "vless-reality"),
		}
		links = append(links, u.String())
	}

	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		q := url.Values{}
		if sni != "" {
			q.Set("sni", sni)
		}
		if sha != "" {
			q.Set("pinSHA256", sha)
		}
		if cfg.Obfs.Type != "" && cfg.Obfs.Password != "" {
			q.Set("obfs", cfg.Obfs.Type)
			q.Set("obfs-password", cfg.Obfs.Password)
		}
		if hops := normalizeHopPortsDash(cfg.HopPorts); len(hops) > 0 {
			q.Set("mport", strings.Join(hops, ","))
		}
		u := url.URL{
			Scheme:   "hysteria2",
			User:     url.User(cfg.Password),
			Host:     formatHostPort(serverAddr, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "hysteria2"),
		}
		links = append(links, u.String())
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		q := url.Values{}
		if sni != "" {
			q.Set("sni", sni)
		}
		if sha != "" {
			q.Set("pinSHA256", sha)
		}
		u := url.URL{
			Scheme:   "anytls",
			User:     url.User(cfg.Password),
			Host:     formatHostPort(serverAddr, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "anytls"),
		}
		links = append(links, u.String())
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		makeTUICLink := func(label string, port int) string {
			q := url.Values{}
			q.Set("congestion_control", "bbr")
			q.Set("udp_relay_mode", "native")
			q.Set("alpn", "h3")
			if sni != "" {
				q.Set("sni", sni)
			}
			u := url.URL{
				Scheme:   "tuic",
				User:     url.UserPassword(cfg.UUID, cfg.Password),
				Host:     formatHostPort(serverAddr, port),
				RawQuery: q.Encode(),
				Fragment: label,
			}
			return u.String()
		}
		links = append(links, makeTUICLink(nodeLabel(st, opts, "tuic-v5"), cfg.Port))
		for _, ep := range cfg.ExtraPorts {
			links = append(links, makeTUICLink(nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d", ep)), ep))
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		hostHeader := strings.TrimSpace(cfg.CDNHost)
		if hostHeader != "" {
			sni = hostHeader
		}
		tlsVal := ""
		if cfg.TLS {
			tlsVal = "tls"
		}
		payload := map[string]string{
			"v":    "2",
			"ps":   nodeLabel(st, opts, "vmess-ws"),
			"add":  addr,
			"port": strconv.Itoa(cfg.Port),
			"id":   cfg.UUID,
			"aid":  "0",
			"scy":  "auto",
			"net":  "ws",
			"type": "none",
			"host": hostHeader,
			"path": wsPath,
			"tls":  tlsVal,
			"sni":  sni,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal vmess share payload: %w", err)
		}
		links = append(links, "vmess://"+base64.StdEncoding.EncodeToString(raw))
	}

	if cfg := st.Protocols.Naive; cfg.Enabled && allowsProto(filter, "naive") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		host := serverAddr
		if sni != "" {
			host = sni
		}
		q := url.Values{}
		if cfg.QUIC {
			q.Set("quic", "1")
		}
		u := url.URL{
			Scheme:   "naive+https",
			User:     url.UserPassword(cfg.Username, cfg.Password),
			Host:     formatHostPort(host, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "naive"),
		}
		links = append(links, u.String())
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		userinfo := base64.RawURLEncoding.EncodeToString([]byte(cfg.SSMethod + ":" + cfg.SSPassword))
		pluginOpts := fmt.Sprintf(`{"version":"3","password":%q,"host":%q}`, cfg.STLSPassword, cfg.SNI)
		pluginStr := "shadow-tls;" + base64.RawURLEncoding.EncodeToString([]byte(pluginOpts))
		q := url.Values{}
		q.Set("plugin", pluginStr)
		u := url.URL{
			Scheme:   "ss",
			User:     url.User(userinfo),
			Host:     formatHostPort(serverAddr, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "shadowtls-ss2022"),
		}
		links = append(links, u.String())
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		addr := serverAddr
		if h := strings.TrimSpace(cfg.CDNAddress); h != "" {
			addr = h
		}
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		hostHeader := strings.TrimSpace(cfg.CDNHost)
		if hostHeader != "" {
			sni = hostHeader
		}
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("security", "tls")
		q.Set("type", "httpupgrade")
		q.Set("path", huPath)
		if hostHeader != "" {
			q.Set("host", hostHeader)
		}
		if sni != "" {
			q.Set("sni", sni)
		}
		if sha != "" {
			q.Set("pinSHA256", sha)
		}
		if cfg.ECHEnabled {
			q.Set("ech", "1")
		}
		u := url.URL{
			Scheme:   "vless",
			User:     url.User(cfg.UUID),
			Host:     formatHostPort(addr, cfg.Port),
			RawQuery: q.Encode(),
			Fragment: nodeLabel(st, opts, "vless-hu-ech"),
		}
		links = append(links, u.String())
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddr, uuid, wsPath, kind, ok := resolveCloudflaredParams(st); ok {
			label := nodeLabel(st, opts, "cf-tunnel")
			switch kind {
			case "vmess-ws":
				payload := map[string]string{
					"v":    "2",
					"ps":   label,
					"add":  edgeAddr,
					"port": "443",
					"id":   uuid,
					"aid":  "0",
					"scy":  "auto",
					"net":  "ws",
					"type": "none",
					"host": host,
					"path": wsPath,
					"tls":  "tls",
					"sni":  host,
				}
				raw, err := json.Marshal(payload)
				if err != nil {
					return nil, fmt.Errorf("marshal cloudflared vmess share payload: %w", err)
				}
				links = append(links, "vmess://"+base64.StdEncoding.EncodeToString(raw))
			default:
				netType := "ws"
				if kind == "vless-httpupgrade" {
					netType = "httpupgrade"
				}
				q := url.Values{}
				q.Set("encryption", "none")
				q.Set("security", "tls")
				q.Set("type", netType)
				q.Set("host", host)
				q.Set("path", wsPath)
				q.Set("sni", host)
				u := url.URL{
					Scheme:   "vless",
					User:     url.User(uuid),
					Host:     formatHostPort(edgeAddr, 443),
					RawQuery: q.Encode(),
					Fragment: label,
				}
				links = append(links, u.String())
			}
		}
	}

	return links, nil
}

// RenderBase64Subscription 返回换行拼接分享链接的标准 Base64 订阅文本。
func RenderBase64Subscription(st *state.State, opts ClientRenderOptions) (string, error) {
	links, err := RenderShareLinks(st, opts)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n"))), nil
}

// RenderQRCode 使用 UTF-8 半块字符（▀/▄/█/空格）将内容渲染为紧凑的终端二维码字符串。
func RenderQRCode(content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("qr content must not be empty")
	}
	qr, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("encode qr code: %w", err)
	}
	qr.DisableBorder = true
	matrix := qr.Bitmap()
	if len(matrix) == 0 {
		return "", fmt.Errorf("generated qr matrix is empty")
	}

	// 外扩 1 模块白边静区，兼顾终端紧凑展示与扫码识别率。
	const border = 1
	rows := len(matrix) + border*2
	cols := len(matrix[0]) + border*2
	at := func(r, c int) bool {
		mr := r - border
		mc := c - border
		if mr < 0 || mc < 0 || mr >= len(matrix) || mc >= len(matrix[mr]) {
			return false
		}
		return matrix[mr][mc]
	}

	var b strings.Builder
	for r := 0; r < rows; r += 2 {
		for c := 0; c < cols; c++ {
			top := at(r, c)
			bot := at(r+1, c)
			switch {
			case top && bot:
				b.WriteRune('█')
			case top && !bot:
				b.WriteRune('▀')
			case !top && bot:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
