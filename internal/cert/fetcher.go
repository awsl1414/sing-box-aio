package cert

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	DefaultFetchTimeout = 30 * time.Second

	// DefaultMaxCertBytes 限制单次拉取证书/私钥文件的最大体积，防止异常响应耗尽内存。
	DefaultMaxCertBytes = 4 << 20
)

type FetchRequest struct {
	Cert           state.ManagedCert
	ExistingETag   string
	ExistingSHA256 string
	Force          bool
}

// FetchResult 返回拉取结果；NotModified 为 true 时表示远端无变化，可跳过校验与落盘。
type FetchResult struct {
	NotModified bool
	CertPEM     []byte
	KeyPEM      []byte
	ETag        string
}

// Fetcher 是 local / http / webdav / s3 多源证书拉取器的统一接口。
type Fetcher interface {
	Fetch(ctx context.Context, req FetchRequest) (*FetchResult, error)
}

type FetchOptions struct {
	HTTPClient    *http.Client
	AllowInsecure bool
	Timeout       time.Duration
	S3PathStyle   bool
	Now           func() time.Time
}

func NewFetcher(sourceType string, opts FetchOptions) (Fetcher, error) {
	client := opts.HTTPClient
	if client == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = DefaultFetchTimeout
		}
		client = &http.Client{Timeout: timeout}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	switch strings.ToLower(strings.TrimSpace(sourceType)) {
	case "local":
		return &localFetcher{}, nil
	case "http":
		return &httpFetcher{
			client:        client,
			allowInsecure: opts.AllowInsecure,
			authMode:      "auto",
		}, nil
	case "webdav":
		return &httpFetcher{
			client:        client,
			allowInsecure: opts.AllowInsecure,
			authMode:      "basic",
		}, nil
	case "s3":
		return &s3Fetcher{
			client:        client,
			allowInsecure: opts.AllowInsecure,
			pathStyle:     opts.S3PathStyle,
			now:           nowFn,
		}, nil
	default:
		return nil, app.ValidationError("cert_source_invalid", fmt.Sprintf("不支持的证书来源类型 %q", sourceType), nil)
	}
}

// CombineETag 将证书与私钥两个对象的 ETag 确定性拼接，存入 state.ManagedCert.ETag。
func CombineETag(certETag, keyETag string) string {
	c := strings.TrimSpace(certETag)
	k := strings.TrimSpace(keyETag)
	if c == "" && k == "" {
		return ""
	}
	return c + "|" + k
}

// SplitETag 拆分由 CombineETag 编码的双对象 ETag。
func SplitETag(combined string) (certETag, keyETag string) {
	c, k, found := strings.Cut(strings.TrimSpace(combined), "|")
	if !found {
		return "", ""
	}
	return strings.TrimSpace(c), strings.TrimSpace(k)
}

func etagMatches(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	return a != "" && b != "" && a == b
}

type localFetcher struct{}

func (f *localFetcher) Fetch(_ context.Context, req FetchRequest) (*FetchResult, error) {
	certPath := req.Cert.CertPath
	keyPath := req.Cert.KeyPath
	// copy 模式在 Remote.CertKey/KeyKey 记录原始来源路径，便于 sync 增量检测外部续期。
	if req.Cert.Mode == "copy" && req.Cert.Remote != nil &&
		strings.TrimSpace(req.Cert.Remote.CertKey) != "" &&
		strings.TrimSpace(req.Cert.Remote.KeyKey) != "" {
		certPath = req.Cert.Remote.CertKey
		keyPath = req.Cert.Remote.KeyKey
	}
	if strings.TrimSpace(certPath) == "" || strings.TrimSpace(keyPath) == "" {
		return nil, app.ValidationError("cert_local_path_empty", "本地证书或私钥路径不能为空", nil)
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, app.SystemError("cert_read_failed", fmt.Sprintf("读取本地证书文件 %s 失败", certPath), err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, app.SystemError("key_read_failed", fmt.Sprintf("读取本地私钥文件 %s 失败", keyPath), err)
	}
	return &FetchResult{
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
	}, nil
}

type httpFetcher struct {
	client        *http.Client
	allowInsecure bool
	authMode      string // "auto" (http) 或 "basic" (webdav)
}

func (f *httpFetcher) Fetch(ctx context.Context, req FetchRequest) (*FetchResult, error) {
	if req.Cert.Remote == nil {
		return nil, app.ValidationError("cert_remote_missing", "远端拉取参数 remote 不能为空", nil)
	}
	certURL, err := joinRemoteURL(req.Cert.Remote.Endpoint, req.Cert.Remote.CertKey)
	if err != nil {
		return nil, err
	}
	keyURL, err := joinRemoteURL(req.Cert.Remote.Endpoint, req.Cert.Remote.KeyKey)
	if err != nil {
		return nil, err
	}
	allowInsecure := f.allowInsecure || req.Cert.Remote.AllowInsecure
	if err := enforceHTTPS(certURL, allowInsecure); err != nil {
		return nil, err
	}
	if err := enforceHTTPS(keyURL, allowInsecure); err != nil {
		return nil, err
	}

	buildReq := func(ctx context.Context, method, targetURL string, extra map[string]string) (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
		if err != nil {
			return nil, app.SystemError("cert_http_req_failed", "构造 HTTP 请求失败", err)
		}
		applyHTTPAuth(httpReq, req.Cert.Remote.AccessKey, req.Cert.Remote.SecretKey, f.authMode)
		for k, v := range extra {
			if strings.TrimSpace(v) != "" {
				httpReq.Header.Set(k, v)
			}
		}
		return httpReq, nil
	}

	return fetchObjectPair(ctx, f.client, certURL.String(), keyURL.String(), req.ExistingETag, req.Force, buildReq)
}

type s3Fetcher struct {
	client        *http.Client
	allowInsecure bool
	pathStyle     bool
	now           func() time.Time
}

func (f *s3Fetcher) Fetch(ctx context.Context, req FetchRequest) (*FetchResult, error) {
	if req.Cert.Remote == nil {
		return nil, app.ValidationError("cert_remote_missing", "S3 远端拉取参数 remote 不能为空", nil)
	}
	allowInsecure := f.allowInsecure || req.Cert.Remote.AllowInsecure
	pathStyle := f.pathStyle || req.Cert.Remote.PathStyle
	cfg := S3Config{
		Endpoint:  req.Cert.Remote.Endpoint,
		Bucket:    req.Cert.Remote.Bucket,
		Region:    req.Cert.Remote.Region,
		AccessKey: req.Cert.Remote.AccessKey,
		SecretKey: req.Cert.Remote.SecretKey,
		PathStyle: pathStyle,
	}

	certURLStr, err := BuildS3ObjectURL(cfg, req.Cert.Remote.CertKey)
	if err != nil {
		return nil, err
	}
	keyURLStr, err := BuildS3ObjectURL(cfg, req.Cert.Remote.KeyKey)
	if err != nil {
		return nil, err
	}
	certURL, err := url.Parse(certURLStr)
	if err != nil {
		return nil, app.ValidationError("s3_url_invalid", "解析 S3 证书 URL 失败", err)
	}
	keyURL, err := url.Parse(keyURLStr)
	if err != nil {
		return nil, app.ValidationError("s3_url_invalid", "解析 S3 私钥 URL 失败", err)
	}
	if err := enforceHTTPS(certURL, allowInsecure); err != nil {
		return nil, err
	}
	if err := enforceHTTPS(keyURL, allowInsecure); err != nil {
		return nil, err
	}

	buildReq := func(ctx context.Context, method, targetURL string, extra map[string]string) (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
		if err != nil {
			return nil, app.SystemError("s3_request_build_failed", "构造 S3 请求失败", err)
		}
		for k, v := range extra {
			if strings.TrimSpace(v) != "" {
				httpReq.Header.Set(k, v)
			}
		}
		if err := SignS3Request(httpReq, cfg, f.now()); err != nil {
			return nil, err
		}
		return httpReq, nil
	}

	return fetchObjectPair(ctx, f.client, certURLStr, keyURLStr, req.ExistingETag, req.Force, buildReq)
}

type requestBuilder func(ctx context.Context, method, targetURL string, extraHeaders map[string]string) (*http.Request, error)

type objectResponse struct {
	notModified bool
	body        []byte
	etag        string
}

func fetchObjectPair(
	ctx context.Context,
	client *http.Client,
	certURL string,
	keyURL string,
	existingETag string,
	force bool,
	buildReq requestBuilder,
) (*FetchResult, error) {
	prevCertETag, prevKeyETag := SplitETag(existingETag)

	if !force && prevCertETag != "" && prevKeyETag != "" {
		certUnchanged, certErr := headUnchanged(ctx, client, certURL, prevCertETag, buildReq)
		if certErr != nil {
			return nil, certErr
		}
		if certUnchanged {
			keyUnchanged, keyErr := headUnchanged(ctx, client, keyURL, prevKeyETag, buildReq)
			if keyErr != nil {
				return nil, keyErr
			}
			if keyUnchanged {
				return &FetchResult{
					NotModified: true,
					ETag:        CombineETag(prevCertETag, prevKeyETag),
				}, nil
			}
		}
	}

	inmCert := ""
	inmKey := ""
	if !force {
		inmCert = prevCertETag
		inmKey = prevKeyETag
	}

	certObj, err := getObject(ctx, client, certURL, inmCert, buildReq, "cert")
	if err != nil {
		return nil, err
	}
	keyObj, err := getObject(ctx, client, keyURL, inmKey, buildReq, "key")
	if err != nil {
		return nil, err
	}

	if certObj.notModified && keyObj.notModified {
		return &FetchResult{
			NotModified: true,
			ETag:        CombineETag(prevCertETag, prevKeyETag),
		}, nil
	}

	// 若仅单侧文件更新而另一侧返回 304，补拉完整内容以便执行公私钥严格配对校验。
	if certObj.notModified {
		certObj, err = getObject(ctx, client, certURL, "", buildReq, "cert")
		if err != nil {
			return nil, err
		}
	}
	if keyObj.notModified {
		keyObj, err = getObject(ctx, client, keyURL, "", buildReq, "key")
		if err != nil {
			return nil, err
		}
	}

	return &FetchResult{
		CertPEM: certObj.body,
		KeyPEM:  keyObj.body,
		ETag:    CombineETag(certObj.etag, keyObj.etag),
	}, nil
}

func headUnchanged(ctx context.Context, client *http.Client, targetURL, prevETag string, buildReq requestBuilder) (bool, error) {
	req, err := buildReq(ctx, http.MethodHead, targetURL, map[string]string{
		"If-None-Match": prevETag,
	})
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, app.SystemError("cert_fetch_failed", fmt.Sprintf("远端 HEAD 请求失败: %v", err), err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotModified:
		return true, nil
	case http.StatusOK:
		return etagMatches(resp.Header.Get("ETag"), prevETag), nil
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return false, nil
	default:
		return false, app.SystemError("cert_fetch_http_status", fmt.Sprintf("远端 HEAD 返回异常状态码 %d", resp.StatusCode), nil)
	}
}

func getObject(ctx context.Context, client *http.Client, targetURL, ifNoneMatch string, buildReq requestBuilder, role string) (*objectResponse, error) {
	var extra map[string]string
	if strings.TrimSpace(ifNoneMatch) != "" {
		extra = map[string]string{"If-None-Match": ifNoneMatch}
	}
	req, err := buildReq(ctx, http.MethodGet, targetURL, extra)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, app.SystemError("cert_fetch_failed", fmt.Sprintf("拉取远端 %s 文件失败: %v", role, err), err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return &objectResponse{
			notModified: true,
			etag:        ifNoneMatch,
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, app.SystemError("cert_fetch_http_status", fmt.Sprintf("拉取远端 %s 文件返回异常状态码 %d", role, resp.StatusCode), nil)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, DefaultMaxCertBytes+1))
	if err != nil {
		return nil, app.SystemError("cert_fetch_read_failed", fmt.Sprintf("读取远端 %s 响应体失败: %v", role, err), err)
	}
	if int64(len(data)) > DefaultMaxCertBytes {
		return nil, app.ValidationError("cert_too_large", fmt.Sprintf("远端 %s 文件超出最大允许体积 (%d bytes)", role, DefaultMaxCertBytes), nil)
	}

	return &objectResponse{
		body: data,
		etag: strings.TrimSpace(resp.Header.Get("ETag")),
	}, nil
}

func applyHTTPAuth(req *http.Request, accessKey, secretKey, mode string) {
	ak := strings.TrimSpace(accessKey)
	sk := strings.TrimSpace(secretKey)
	if ak == "" && sk == "" {
		return
	}
	if mode == "basic" {
		req.SetBasicAuth(ak, sk)
		return
	}
	// auto 模式（HTTP）：同时提供 access/secret 使用 Basic Auth，仅提供其一则使用 Bearer Token。
	if ak != "" && sk != "" {
		req.SetBasicAuth(ak, sk)
		return
	}
	token := sk
	if token == "" {
		token = ak
	}
	req.Header.Set("Authorization", "Bearer "+token)
}

func joinRemoteURL(endpoint, key string) (*url.URL, error) {
	rawKey := strings.TrimSpace(key)
	if rawKey == "" {
		return nil, app.ValidationError("cert_remote_key_empty", "远端证书或私钥路径/URL 不能为空", nil)
	}
	if strings.HasPrefix(rawKey, "https://") || strings.HasPrefix(rawKey, "http://") {
		u, err := url.Parse(rawKey)
		if err != nil {
			return nil, app.ValidationError("cert_remote_url_invalid", fmt.Sprintf("远端 URL 无效: %v", err), err)
		}
		return u, nil
	}

	rawEndpoint := strings.TrimSpace(endpoint)
	if rawEndpoint == "" {
		return nil, app.ValidationError("cert_remote_endpoint_empty", "远端 endpoint 不能为空", nil)
	}
	base, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, app.ValidationError("cert_remote_endpoint_invalid", fmt.Sprintf("远端 endpoint 格式无效: %v", err), err)
	}
	if base.Host == "" {
		return nil, app.ValidationError("cert_remote_endpoint_invalid", "远端 endpoint 缺少主机名", nil)
	}

	keyPart := rawKey
	keyQuery := ""
	if qIdx := strings.IndexByte(rawKey, '?'); qIdx >= 0 {
		keyPart = rawKey[:qIdx]
		keyQuery = rawKey[qIdx+1:]
	}

	joinedPath := strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(keyPart, "/")
	base.Path = joinedPath
	base.RawPath = ""
	if keyQuery != "" {
		base.RawQuery = keyQuery
	}
	base.Fragment = ""
	return base, nil
}

func enforceHTTPS(u *url.URL, allowInsecure bool) error {
	if u == nil {
		return app.ValidationError("cert_url_invalid", "远端 URL 为空", nil)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowInsecure {
			return nil
		}
		return app.ValidationError("cert_insecure_scheme", "远端证书拉取默认强制使用 HTTPS，禁止明文 HTTP（若运行在 Tailscale/WireGuard 等受信任内网，可显式开启 --allow-insecure）", nil)
	default:
		return app.ValidationError("cert_scheme_invalid", fmt.Sprintf("不支持的远端 URL 协议 %q", u.Scheme), nil)
	}
}
