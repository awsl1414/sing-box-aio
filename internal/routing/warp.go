package routing

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// DefaultWARPEndpoint 为 Cloudflare WARP 公共 anycast WireGuard 端点（不含任何账户凭据）。
	DefaultWARPEndpoint = "162.159.192.1:2408"
	// DefaultWARPRegisterURL 为 Cloudflare WARP 设备注册接口。
	DefaultWARPRegisterURL = "https://api.cloudflareclient.com/v0a2158/reg"

	defaultWARPUserAgent   = "okhttp/3.12.1"
	defaultWARPDeviceModel = "PC"
	defaultWARPLocale      = "en_US"
	defaultWARPTimeout     = 20 * time.Second
	maxWARPResponseBytes   = 1 << 20
)

// ErrWARP 表示 WARP 注册或手动导入校验失败。
var ErrWARP = errors.New("warp configuration failed")

// WARPRegisterOptions 控制 WARP 设备注册请求（支持注入客户端与接口地址便于单测）。
type WARPRegisterOptions struct {
	HTTPClient  *http.Client
	EndpointURL string
	UserAgent   string
	DeviceModel string
	Locale      string
}

type warpRegisterRequest struct {
	Key          string `json:"key"`
	InstallID    string `json:"install_id"`
	FCMToken     string `json:"fcm_token"`
	TOS          string `json:"tos"`
	Model        string `json:"model"`
	SerialNumber string `json:"serial_number"`
	Locale       string `json:"locale"`
	WarpEnabled  bool   `json:"warp_enabled"`
}

type warpRegisterResponse struct {
	Config struct {
		ClientID string `json:"client_id"`
		Peers    []struct {
			Endpoint struct {
				V4   string `json:"v4"`
				Host string `json:"host"`
			} `json:"endpoint"`
		} `json:"peers"`
		Interface struct {
			Addresses struct {
				V4 string `json:"v4"`
				V6 string `json:"v6"`
			} `json:"addresses"`
		} `json:"interface"`
	} `json:"config"`
}

// GenerateWARPKeyPair 使用纯 Go crypto/ecdh X25519 生成标准 Base64 编码的 WireGuard 密钥对。
func GenerateWARPKeyPair() (privateKey, publicKey string, err error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("%w: generate x25519 key: %v", ErrWARP, err)
	}
	return base64.StdEncoding.EncodeToString(priv.Bytes()),
		base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		nil
}

// DecodeWARPReserved 将 Cloudflare WARP 返回的 Base64 client_id 解码为 3 字节 reserved 数组。
func DecodeWARPReserved(clientID string) ([3]int, error) {
	trimmed := strings.TrimSpace(clientID)
	if trimmed == "" {
		return [3]int{}, fmt.Errorf("%w: empty client_id", ErrWARP)
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return [3]int{}, fmt.Errorf("%w: decode client_id: %v", ErrWARP, err)
	}
	if len(raw) != 3 {
		return [3]int{}, fmt.Errorf("%w: client_id must decode to 3 bytes, got %d", ErrWARP, len(raw))
	}
	return [3]int{int(raw[0]), int(raw[1]), int(raw[2])}, nil
}

// RegisterWARP 向 Cloudflare WARP 注册新设备并返回可用的 WARPConfig。
// 注册失败时绝不使用任何硬编码回退账户或密钥，而是直接返回错误引导手动导入。
func RegisterWARP(ctx context.Context, opts WARPRegisterOptions) (state.WARPConfig, error) {
	privKey, pubKey, err := GenerateWARPKeyPair()
	if err != nil {
		return state.WARPConfig{}, err
	}

	endpointURL := strings.TrimSpace(opts.EndpointURL)
	if endpointURL == "" {
		endpointURL = DefaultWARPRegisterURL
	}
	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		userAgent = defaultWARPUserAgent
	}
	model := strings.TrimSpace(opts.DeviceModel)
	if model == "" {
		model = defaultWARPDeviceModel
	}
	locale := strings.TrimSpace(opts.Locale)
	if locale == "" {
		locale = defaultWARPLocale
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultWARPTimeout}
	}

	installID, err := randomHexString(11)
	if err != nil {
		return state.WARPConfig{}, err
	}
	serial, err := randomHexString(8)
	if err != nil {
		return state.WARPConfig{}, err
	}

	payload := warpRegisterRequest{
		Key:          pubKey,
		InstallID:    installID,
		FCMToken:     installID + ":APA91b" + serial,
		TOS:          time.Now().UTC().Format(time.RFC3339Nano),
		Model:        model,
		SerialNumber: serial,
		Locale:       locale,
		WarpEnabled:  true,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: marshal register payload: %v", ErrWARP, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: build request: %v; please retry or use manual import", ErrWARP, err)
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("CF-Client-Version", "a-6.11-2223")
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: register request failed: %v; no fallback account is used, please import WARP credentials manually", ErrWARP, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxWARPResponseBytes+1))
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: read response: %v; please import WARP credentials manually", ErrWARP, err)
	}
	if len(respBody) > maxWARPResponseBytes {
		return state.WARPConfig{}, fmt.Errorf("%w: response body exceeds limit; please import WARP credentials manually", ErrWARP)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return state.WARPConfig{}, fmt.Errorf("%w: register endpoint returned status %d; no fallback account is used, please import WARP credentials manually", ErrWARP, resp.StatusCode)
	}

	var parsed warpRegisterResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: decode response json: %v; please import WARP credentials manually", ErrWARP, err)
	}

	localV4 := strings.TrimSpace(parsed.Config.Interface.Addresses.V4)
	if localV4 == "" {
		return state.WARPConfig{}, fmt.Errorf("%w: response missing config.interface.addresses.v4; please import WARP credentials manually", ErrWARP)
	}
	localV6 := strings.TrimSpace(parsed.Config.Interface.Addresses.V6)

	reserved, err := DecodeWARPReserved(parsed.Config.ClientID)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: %v; please import WARP credentials manually", ErrWARP, err)
	}

	endpoint := DefaultWARPEndpoint
	if len(parsed.Config.Peers) > 0 {
		endpoint = resolveWARPEndpoint(parsed.Config.Peers[0].Endpoint.V4, parsed.Config.Peers[0].Endpoint.Host)
	}

	return ImportWARP(privKey, localV4, localV6, endpoint, reserved)
}

// ImportWARP 校验手动导入的 WireGuard/WARP 凭据并返回启用的 WARPConfig。
func ImportWARP(privateKey, localV4, localV6, endpoint string, reserved [3]int) (state.WARPConfig, error) {
	privTrimmed := strings.TrimSpace(privateKey)
	if privTrimmed == "" {
		return state.WARPConfig{}, fmt.Errorf("%w: private key must not be empty", ErrWARP)
	}
	keyBytes, err := base64.StdEncoding.DecodeString(privTrimmed)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: private key must be valid standard base64: %v", ErrWARP, err)
	}
	if len(keyBytes) != 32 {
		return state.WARPConfig{}, fmt.Errorf("%w: private key must decode to 32 bytes, got %d", ErrWARP, len(keyBytes))
	}
	if _, err := ecdh.X25519().NewPrivateKey(keyBytes); err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: invalid x25519 private key: %v", ErrWARP, err)
	}

	normV4, err := normalizeWARPAddress(localV4, false)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: invalid local_v4: %v", ErrWARP, err)
	}
	if normV4 == "" {
		return state.WARPConfig{}, fmt.Errorf("%w: local_v4 must not be empty", ErrWARP)
	}

	normV6, err := normalizeWARPAddress(localV6, true)
	if err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: invalid local_v6: %v", ErrWARP, err)
	}

	epTrimmed := strings.TrimSpace(endpoint)
	if err := validateEndpoint(epTrimmed); err != nil {
		return state.WARPConfig{}, fmt.Errorf("%w: invalid endpoint: %v", ErrWARP, err)
	}

	for i, b := range reserved {
		if b < 0 || b > 255 {
			return state.WARPConfig{}, fmt.Errorf("%w: reserved[%d] must be in 0..255, got %d", ErrWARP, i, b)
		}
	}

	return state.WARPConfig{
		Enabled:    true,
		PrivateKey: privTrimmed,
		LocalV4:    normV4,
		LocalV6:    normV6,
		Reserved:   reserved,
		Endpoint:   epTrimmed,
	}, nil
}

func normalizeWARPAddress(raw string, wantV6 bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return "", err
		}
		if wantV6 != p.Addr().Is6() {
			return "", fmt.Errorf("address family mismatch for %q", s)
		}
		return p.String(), nil
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return "", err
	}
	if wantV6 != addr.Is6() {
		return "", fmt.Errorf("address family mismatch for %q", s)
	}
	if wantV6 {
		return netip.PrefixFrom(addr, 128).String(), nil
	}
	return netip.PrefixFrom(addr, 32).String(), nil
}

func resolveWARPEndpoint(v4, host string) string {
	v4 = strings.TrimSpace(v4)
	host = strings.TrimSpace(host)
	v4Host, v4Port := splitEndpointHostPort(v4)
	hostHost, hostPort := splitEndpointHostPort(host)
	if v4Host != "" && isValidWARPPort(v4Port) {
		return net.JoinHostPort(v4Host, v4Port)
	}
	port := "2408"
	if isValidWARPPort(hostPort) {
		port = hostPort
	}
	targetHost := v4Host
	if targetHost == "" {
		targetHost = hostHost
	}
	if targetHost == "" {
		if v4 != "" {
			return v4
		}
		if host != "" {
			return host
		}
		return DefaultWARPEndpoint
	}
	return net.JoinHostPort(targetHost, port)
}

func splitEndpointHostPort(ep string) (host, port string) {
	if ep == "" {
		return "", ""
	}
	h, p, err := net.SplitHostPort(ep)
	if err == nil {
		return strings.TrimSpace(h), strings.TrimSpace(p)
	}
	if addr, err := netip.ParseAddr(ep); err == nil {
		return addr.String(), ""
	}
	return "", ""
}

func isValidWARPPort(portStr string) bool {
	if portStr == "" || portStr == "0" {
		return false
	}
	port, err := strconv.Atoi(portStr)
	return err == nil && port >= 1 && port <= 65535
}

func validateEndpoint(ep string) error {
	if ep == "" {
		return errors.New("must not be empty")
	}
	host, portStr, err := net.SplitHostPort(ep)
	if err != nil {
		return err
	}
	if strings.TrimSpace(host) == "" {
		return errors.New("host must not be empty")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("port %q must be between 1 and 65535", portStr)
	}
	return nil
}

func randomHexString(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("%w: read random bytes: %v", ErrWARP, err)
	}
	const hexDigits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hexDigits[v>>4]
		out[i*2+1] = hexDigits[v&0x0f]
	}
	return string(out), nil
}
