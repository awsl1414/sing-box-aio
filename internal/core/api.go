package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const DefaultAPITimeout = 10 * time.Second

// APIClient 封装 sing-box 原生 Control API（Clash API 兼容端点）。
type APIClient struct {
	BaseURL    string
	Secret     string
	HTTPClient *http.Client
}

// NewAPIClient 构造带 Bearer 鉴权的 Control API 客户端；
// 自动将通配监听地址归一化为本地回环（0.0.0.0/: -> 127.0.0.1，[::]/:: -> [::1]），并禁用代理防止泄露 Secret。
func NewAPIClient(listenOrURL, secret string, timeout time.Duration) *APIClient {
	base := normalizeControlAPIBaseURL(listenOrURL)
	if timeout <= 0 {
		timeout = DefaultAPITimeout
	}
	return &APIClient{
		BaseURL:    base,
		Secret:     secret,
		HTTPClient: newLoopbackHTTPClient(timeout),
	}
}

func normalizeControlAPIBaseURL(listenOrURL string) string {
	base := strings.TrimSpace(listenOrURL)
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		if strings.HasPrefix(base, ":::") {
			base = "[::]:" + strings.TrimPrefix(base, ":::")
		}
		base = "http://" + base
	} else if idx := strings.Index(base, "://:::"); idx >= 0 {
		base = base[:idx+3] + "[::]:" + base[idx+6:]
	}
	u, err := url.Parse(base)
	if err == nil && u.Host != "" {
		host := u.Hostname()
		port := u.Port()
		switch host {
		case "", "0.0.0.0":
			if port != "" {
				u.Host = net.JoinHostPort("127.0.0.1", port)
			} else {
				u.Host = "127.0.0.1"
			}
		case "::":
			if port != "" {
				u.Host = net.JoinHostPort("::1", port)
			} else {
				u.Host = "[::1]"
			}
		}
		base = u.String()
	}
	return strings.TrimRight(base, "/")
}

func newLoopbackHTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// 禁用 HTTP_PROXY/HTTPS_PROXY 环境变量，避免 Bearer Secret 泄露给外部代理。
	tr.Proxy = nil
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

type APIVersion struct {
	Version string `json:"version"`
	Premium bool   `json:"premium,omitempty"`
	Meta    bool   `json:"meta,omitempty"`
}

type ConnectionsSnapshot struct {
	DownloadTotal int64            `json:"downloadTotal"`
	UploadTotal   int64            `json:"uploadTotal"`
	Connections   []ConnectionInfo `json:"connections"`
	Memory        int64            `json:"memory,omitempty"`
}

type ConnectionInfo struct {
	ID       string         `json:"id"`
	Metadata map[string]any `json:"metadata,omitempty"`
	Upload   int64          `json:"upload"`
	Download int64          `json:"download"`
	Start    string         `json:"start,omitempty"`
	Chains   []string       `json:"chains,omitempty"`
	Rule     string         `json:"rule,omitempty"`
}

type ProxiesSnapshot struct {
	Proxies map[string]ProxyInfo `json:"proxies"`
}

type ProxyInfo struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Now     string   `json:"now,omitempty"`
	All     []string `json:"all,omitempty"`
	UDP     bool     `json:"udp,omitempty"`
	History []any    `json:"history,omitempty"`
}

func (c *APIClient) Version(ctx context.Context) (*APIVersion, error) {
	var out APIVersion
	if err := c.doJSON(ctx, http.MethodGet, "/version", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *APIClient) Connections(ctx context.Context) (*ConnectionsSnapshot, error) {
	var out ConnectionsSnapshot
	if err := c.doJSON(ctx, http.MethodGet, "/connections", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReloadConfigs 调用 PUT /configs?force=true 触发 sing-box 原生配置热重载。
func (c *APIClient) ReloadConfigs(ctx context.Context, configPath string) error {
	payload := map[string]string{"path": configPath}
	return c.doJSON(ctx, http.MethodPut, "/configs?force=true", payload, nil)
}

func (c *APIClient) Proxies(ctx context.Context) (*ProxiesSnapshot, error) {
	var out ProxiesSnapshot
	if err := c.doJSON(ctx, http.MethodGet, "/proxies", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *APIClient) httpClient() *http.Client {
	if c.HTTPClient == nil {
		return newLoopbackHTTPClient(DefaultAPITimeout)
	}
	return c.HTTPClient
}

func (c *APIClient) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return app.UsageError("core_api_missing_url", "control API base URL must not be empty", nil)
	}
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return app.SystemError("core_api_marshal_failed", fmt.Sprintf("marshal API request: %v", err), err)
		}
		bodyReader = bytes.NewReader(data)
	}
	url := strings.TrimRight(c.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return app.SystemError("core_api_request_failed", fmt.Sprintf("build API request %s %s: %v", method, path, err), err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return app.SystemError("core_api_call_failed", fmt.Sprintf("call control API %s %s: %v", method, path, err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return app.SystemError("core_api_http_error", fmt.Sprintf("control API %s %s returned HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return app.SystemError("core_api_decode_failed", fmt.Sprintf("decode control API %s %s response: %v", method, path, err), err)
	}
	return nil
}
