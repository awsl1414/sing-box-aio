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

	filter := buildProtocolFilter(opts)
	var links []string

	if cfg := st.Protocols.VLESSReality; cfg.Enabled && allowsProto(filter, "vless_reality") {
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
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
				Host:     formatHostPort(target.addr, cfg.Port),
				RawQuery: q.Encode(),
				Fragment: nodeLabel(st, opts, "vless-reality"+target.suffix),
			}
			links = append(links, u.String())
		}
	}

	// 标准 URI 客户端不支持 gecko 混淆，与 Mihomo 保持一致跳过该节点避免输出不可用链接。
	if cfg := st.Protocols.Hysteria2; cfg.Enabled && allowsProto(filter, "hysteria2") && cfg.Obfs.Type != "gecko" {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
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
				Host:     formatHostPort(target.addr, cfg.Port),
				RawQuery: q.Encode(),
				Fragment: nodeLabel(st, opts, "hysteria2"+target.suffix),
			}
			links = append(links, u.String())
		}
	}

	if cfg := st.Protocols.AnyTLS; cfg.Enabled && allowsProto(filter, "anytls") {
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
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
				Host:     formatHostPort(target.addr, cfg.Port),
				RawQuery: q.Encode(),
				Fragment: nodeLabel(st, opts, "anytls"+target.suffix),
			}
			links = append(links, u.String())
		}
	}

	if cfg := st.Protocols.TUICv5; cfg.Enabled && allowsProto(filter, "tuic_v5") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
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
					Host:     formatHostPort(target.addr, port),
					RawQuery: q.Encode(),
					Fragment: label,
				}
				return u.String()
			}
			links = append(links, makeTUICLink(nodeLabel(st, opts, "tuic-v5"+target.suffix), cfg.Port))
			for _, ep := range cfg.ExtraPorts {
				links = append(links, makeTUICLink(nodeLabel(st, opts, fmt.Sprintf("tuic-v5-%d%s", ep, target.suffix)), ep))
			}
		}
	}

	if cfg := st.Protocols.VMessWS; cfg.Enabled && allowsProto(filter, "vmess_ws") {
		wsPath := strings.TrimSpace(cfg.Path)
		if wsPath == "" {
			wsPath = "/ws"
		}
		hostHeader := strings.TrimSpace(cfg.CDNHost)
		sni := ""
		tlsVal := ""
		if cfg.TLS {
			tlsVal = "tls"
			sni, _, _ = resolveClientCertInfo(st, cfg.CertRef)
			if hostHeader != "" {
				sni = hostHeader
			}
		}
		makeVMessLink := func(label, addr string) (string, error) {
			payload := map[string]string{
				"v":    "2",
				"ps":   label,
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
			}
			if cfg.TLS && sni != "" {
				payload["sni"] = sni
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				return "", fmt.Errorf("marshal vmess share payload: %w", err)
			}
			return "vmess://" + base64.StdEncoding.EncodeToString(raw), nil
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				link, err := makeVMessLink(nodeLabel(st, opts, cdnNodeSuffix("vmess-ws", i, len(cdnAddrs))), addr)
				if err != nil {
					return nil, err
				}
				links = append(links, link)
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				link, err := makeVMessLink(nodeLabel(st, opts, "vmess-ws"+target.suffix), target.addr)
				if err != nil {
					return nil, err
				}
				links = append(links, link)
			}
		}
	}

	if cfg := st.Protocols.Naive; cfg.Enabled && allowsProto(filter, "naive") {
		sni, _, _ := resolveClientCertInfo(st, cfg.CertRef)
		scheme := "naive+https"
		if cfg.QUIC {
			scheme = "naive+quic"
		}
		overrideAddr := strings.TrimSpace(opts.ServerAddress)
		targets := resolveClientStackTargets(st, opts, "")
		seenHosts := make(map[string]struct{}, len(targets))
		for _, target := range targets {
			host := target.addr
			suffix := target.suffix
			if overrideAddr == "" && sni != "" {
				host = sni
				if len(targets) > 1 {
					suffix = ""
				}
			}
			hostPort := formatHostPort(host, cfg.Port)
			if _, dup := seenHosts[hostPort]; dup {
				continue
			}
			seenHosts[hostPort] = struct{}{}
			u := url.URL{
				Scheme:   scheme,
				User:     url.UserPassword(cfg.Username, cfg.Password),
				Host:     hostPort,
				Fragment: nodeLabel(st, opts, "naive"+suffix),
			}
			links = append(links, u.String())
		}
	}

	if cfg := st.Protocols.ShadowTLSSS2022; cfg.Enabled && allowsProto(filter, "shadowtls_ss2022") {
		pluginStr := fmt.Sprintf("shadow-tls;version=3;host=%s;password=%s",
			escapeSIP003Option(cfg.SNI),
			escapeSIP003Option(cfg.STLSPassword),
		)
		var user *url.Userinfo
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.SSMethod)), "2022-blake3-") {
			user = url.UserPassword(cfg.SSMethod, cfg.SSPassword)
		} else {
			userinfo := base64.RawURLEncoding.EncodeToString([]byte(cfg.SSMethod + ":" + cfg.SSPassword))
			user = url.User(userinfo)
		}
		for _, target := range resolveClientStackTargets(st, opts, cfg.IPMode) {
			q := url.Values{}
			q.Set("plugin", pluginStr)
			u := url.URL{
				Scheme:   "ss",
				User:     user,
				Host:     formatHostPort(target.addr, cfg.Port),
				RawQuery: q.Encode(),
				Fragment: nodeLabel(st, opts, "shadowtls-ss2022"+target.suffix),
			}
			links = append(links, u.String())
		}
	}

	if cfg := st.Protocols.VLESSHTTPUpgradeECH; cfg.Enabled && allowsProto(filter, "vless_httpupgrade_ech") {
		huPath := strings.TrimSpace(cfg.Path)
		if huPath == "" {
			huPath = "/hu"
		}
		sni, sha, _ := resolveClientCertInfo(st, cfg.CertRef)
		hostHeader := strings.TrimSpace(cfg.CDNHost)
		if hostHeader != "" {
			sni = hostHeader
		}
		echConfig := strings.TrimSpace(cfg.ECHConfig)
		makeHULink := func(label, addr string, isCDN bool) string {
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
			if !isCDN && sha != "" {
				q.Set("pinSHA256", sha)
			}
			if cfg.ECHEnabled && echConfig != "" {
				q.Set("ech", echConfig)
			}
			u := url.URL{
				Scheme:   "vless",
				User:     url.User(cfg.UUID),
				Host:     formatHostPort(addr, cfg.Port),
				RawQuery: q.Encode(),
				Fragment: label,
			}
			return u.String()
		}
		if cdnAddrs := resolveCDNAddresses(cfg.CDNAddresses, cfg.CDNHost); len(cdnAddrs) > 0 {
			for i, addr := range cdnAddrs {
				links = append(links, makeHULink(nodeLabel(st, opts, cdnNodeSuffix("vless-hu-ech", i, len(cdnAddrs))), addr, true))
			}
		} else {
			for _, target := range resolveClientStackTargets(st, opts, "") {
				links = append(links, makeHULink(nodeLabel(st, opts, "vless-hu-ech"+target.suffix), target.addr, false))
			}
		}
	}

	if allowsProto(filter, "cloudflared") {
		if host, edgeAddrs, uuid, wsPath, kind, ok := resolveCloudflaredMultiParams(st); ok {
			for i, edgeAddr := range edgeAddrs {
				label := nodeLabel(st, opts, cdnNodeSuffix("cf-tunnel", i, len(edgeAddrs)))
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
	}

	return links, nil
}

// RenderBase64Subscription 返回换行拼接分享链接的标准 Base64 订阅文本。
func escapeSIP003Option(s string) string {
	return strings.NewReplacer(`\`, `\\`, `;`, `\;`, `=`, `\=`).Replace(s)
}

func RenderBase64Subscription(st *state.State, opts ClientRenderOptions) (string, error) {
	links, err := RenderShareLinks(st, opts)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n"))), nil
}

// QRVersionForContent 使用较低纠错等级（qrcode.Low，适合屏幕扫码）计算内容所需的最小 QR 版本号。
func QRVersionForContent(content string) (int, error) {
	if strings.TrimSpace(content) == "" {
		return 0, fmt.Errorf("qr content must not be empty")
	}
	qr, err := qrcode.New(content, qrcode.Low)
	if err != nil {
		return 0, fmt.Errorf("encode qr code: %w", err)
	}
	return qr.VersionNumber, nil
}

// RenderQRCodeWithVersion 使用 qrcode.Low 与指定最小版本号渲染终端二维码，
// 使同组长度相近的链接产出完全相同的字符宽高（零跳变）。
func RenderQRCodeWithVersion(content string, minVersion int) (string, error) {
	natVer, err := QRVersionForContent(content)
	if err != nil {
		return "", err
	}
	ver := max(natVer, minVersion)
	qr, err := qrcode.NewWithForcedVersion(content, ver, qrcode.Low)
	if err != nil {
		return "", fmt.Errorf("encode qr code with version %d: %w", ver, err)
	}
	return renderQRMatrix(qr)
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
	return renderQRMatrix(qr)
}

func renderQRMatrix(qr *qrcode.QRCode) (string, error) {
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
