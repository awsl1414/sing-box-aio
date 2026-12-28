package cert

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	// s3EmptyPayloadSHA256 是空请求体（GET / HEAD）的 SHA-256 十六进制摘要。
	s3EmptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	s3DefaultRegion      = "us-east-1"
	s3ServiceName        = "s3"
	s3SigV4Algorithm     = "AWS4-HMAC-SHA256"
	s3TimeFormat         = "20060102T150405Z"
	s3DateFormat         = "20060102"
)

// S3Config 描述 S3 兼容对象存储的连接与 Signature V4 签名参数。
type S3Config struct {
	Endpoint     string
	Bucket       string
	Region       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	PathStyle    bool
}

// BuildS3ObjectURL 根据 endpoint、bucket、key 与寻址风格构建对象 URL。
// 仅对 AWS S3、阿里云 OSS、腾讯云 COS、华为云 OBS 等标准公有云域名后缀默认使用虚拟主机风格（<bucket>.<host>/<key>）；
// 对 IP、localhost、Cloudflare R2 以及自建 RustFS / MinIO / SeaweedFS / Garage 等自定义域名默认采用路径风格（/<bucket>/<key>）。
// 当 PathStyle 为 true 时，始终强制采用路径风格。
func BuildS3ObjectURL(cfg S3Config, key string) (string, error) {
	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	if rawEndpoint == "" {
		return "", app.ValidationError("s3_endpoint_empty", "S3 endpoint 不能为空", nil)
	}
	u, err := url.Parse(rawEndpoint)
	if err != nil {
		return "", app.ValidationError("s3_endpoint_invalid", fmt.Sprintf("S3 endpoint 格式无效: %v", err), err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", app.ValidationError("s3_scheme_invalid", fmt.Sprintf("S3 endpoint 协议必须是 https 或 http，当前为 %q", u.Scheme), nil)
	}
	if u.Host == "" {
		return "", app.ValidationError("s3_endpoint_invalid", "S3 endpoint 缺少主机名", nil)
	}

	bucket := strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	if bucket == "" {
		return "", app.ValidationError("s3_bucket_empty", "S3 bucket 不能为空", nil)
	}
	objKey := strings.TrimPrefix(strings.TrimSpace(key), "/")
	if objKey == "" {
		return "", app.ValidationError("s3_key_empty", "S3 object key 不能为空", nil)
	}

	usePathStyle := cfg.PathStyle || shouldUsePathStyle(u.Hostname()) || (strings.Contains(bucket, ".") && strings.EqualFold(u.Scheme, "https"))
	basePath := strings.TrimRight(u.Path, "/")
	if usePathStyle {
		u.Path = basePath + "/" + bucket + "/" + objKey
	} else {
		host := u.Hostname()
		if !isBucketAlreadyInHost(host, bucket) {
			host = bucket + "." + host
		}
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort(host, port)
		} else {
			u.Host = host
		}
		u.Path = basePath + "/" + objKey
	}
	u.RawPath = uriEncode(u.Path, false)
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func NewS3Request(ctx context.Context, method string, cfg S3Config, key string, now time.Time, extraHeaders map[string]string) (*http.Request, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method != http.MethodGet && method != http.MethodHead {
		return nil, app.ValidationError("s3_method_unsupported", fmt.Sprintf("S3 签名仅支持 GET 或 HEAD，当前为 %q", method), nil)
	}
	targetURL, err := BuildS3ObjectURL(cfg, key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	if err != nil {
		return nil, app.SystemError("s3_request_build_failed", "构造 S3 请求失败", err)
	}
	for k, v := range extraHeaders {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	if err := SignS3Request(req, cfg, now); err != nil {
		return nil, err
	}
	return req, nil
}

// SignS3Request 使用纯 Go AWS S3 Signature V4 为 GET / HEAD 请求添加签名头。
// 若调用前已在 req.Header 上设置 If-None-Match，则会自动纳入 SignedHeaders。
func SignS3Request(req *http.Request, cfg S3Config, now time.Time) error {
	if req == nil || req.URL == nil {
		return app.ValidationError("s3_request_nil", "S3 请求对象为空", nil)
	}
	method := strings.ToUpper(req.Method)
	if method != http.MethodGet && method != http.MethodHead {
		return app.ValidationError("s3_method_unsupported", fmt.Sprintf("S3 Signature V4 仅支持 GET 或 HEAD，当前为 %q", req.Method), nil)
	}
	accessKey := strings.TrimSpace(cfg.AccessKey)
	secretKey := strings.TrimSpace(cfg.SecretKey)
	if accessKey == "" || secretKey == "" {
		return app.ValidationError("s3_credentials_missing", "S3 access_key 与 secret_key 不能为空", nil)
	}

	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = s3DefaultRegion
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	amzDate := now.Format(s3TimeFormat)
	dateStamp := now.Format(s3DateFormat)

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", s3EmptyPayloadSHA256)
	if token := strings.TrimSpace(cfg.SessionToken); token != "" {
		req.Header.Set("X-Amz-Security-Token", token)
	}

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	canonicalHeadersMap := map[string]string{
		"host":                 normalizeHeaderValue(host),
		"x-amz-content-sha256": s3EmptyPayloadSHA256,
		"x-amz-date":           amzDate,
	}
	if token := req.Header.Get("X-Amz-Security-Token"); token != "" {
		canonicalHeadersMap["x-amz-security-token"] = normalizeHeaderValue(token)
	}
	if inm := req.Header.Get("If-None-Match"); inm != "" {
		canonicalHeadersMap["if-none-match"] = normalizeHeaderValue(inm)
	}

	headerNames := make([]string, 0, len(canonicalHeadersMap))
	for k := range canonicalHeadersMap {
		headerNames = append(headerNames, k)
	}
	sort.Strings(headerNames)

	var canonicalHeaders strings.Builder
	for _, name := range headerNames {
		canonicalHeaders.WriteString(name)
		canonicalHeaders.WriteByte(':')
		canonicalHeaders.WriteString(canonicalHeadersMap[name])
		canonicalHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(headerNames, ";")

	canonicalURI := canonicalizeS3URI(req.URL.Path)
	canonicalQuery := canonicalizeQuery(req.URL.Query())

	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders.String(),
		signedHeaders,
		s3EmptyPayloadSHA256,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, s3ServiceName)
	stringToSign := strings.Join([]string{
		s3SigV4Algorithm,
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	signingKey := deriveS3SigningKey(secretKey, dateStamp, region)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	authHeader := fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s3SigV4Algorithm, accessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
	return nil
}

// s3VirtualHostSuffixes 列出标准采用虚拟主机风格寻址的公有云对象存储域名后缀。
var s3VirtualHostSuffixes = []string{
	".amazonaws.com",
	".amazonaws.com.cn",
	".aliyuncs.com",
	".myqcloud.com",
	".myhuaweicloud.com",
}

func isBucketAlreadyInHost(host, bucket string) bool {
	lh := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	prefix := strings.ToLower(bucket) + "."
	if !strings.HasPrefix(lh, prefix) {
		return false
	}
	remainder := strings.TrimPrefix(lh, prefix)
	// 仅当剩余主机名本身仍是公有云 S3/OSS/COS/OBS 服务端点时，才判定桶名已前置，
	// 避免 bucket="s3" 或 "cos" 与 s3.<region>.amazonaws.com / cos.<region>.myqcloud.com 碰撞。
	if shouldUsePathStyle(remainder) {
		return false
	}
	return strings.HasPrefix(remainder, "s3.") ||
		strings.HasPrefix(remainder, "s3-") ||
		strings.HasPrefix(remainder, "oss-") ||
		strings.HasPrefix(remainder, "cos.") ||
		strings.HasPrefix(remainder, "obs.")
}

func shouldUsePathStyle(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || net.ParseIP(h) != nil {
		return true
	}
	for _, suffix := range s3VirtualHostSuffixes {
		if strings.HasSuffix(h, suffix) {
			return false
		}
	}
	return true
}

func canonicalizeS3URI(path string) string {
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return uriEncode(path, false)
}

func canonicalizeQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	type kv struct {
		k, v string
	}
	pairs := make([]kv, 0, len(values))
	for k, vs := range values {
		ek := uriEncode(k, true)
		if len(vs) == 0 {
			pairs = append(pairs, kv{ek, ""})
			continue
		}
		for _, v := range vs {
			pairs = append(pairs, kv{ek, uriEncode(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&")
}

// uriEncode 实现 AWS SigV4 RFC 3986 规范编码：仅保留 A-Z a-z 0-9 - _ . ~，其余字节编码为大写 %XX。
func uriEncode(s string, encodeSlash bool) string {
	const hexUpper = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		isUnreserved := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~'
		if isUnreserved || (!encodeSlash && c == '/') {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexUpper[c>>4])
			b.WriteByte(hexUpper[c&0x0F])
		}
	}
	return b.String()
}

func normalizeHeaderValue(v string) string {
	fields := strings.Fields(strings.TrimSpace(v))
	return strings.Join(fields, " ")
}

func deriveS3SigningKey(secretKey, dateStamp, region string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, s3ServiceName)
	return hmacSHA256(kService, "aws4_request")
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
