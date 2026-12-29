package subserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	contentTypeJSON = "application/json; charset=utf-8"
	contentTypeYAML = "text/yaml; charset=utf-8"
	contentTypeText = "text/plain; charset=utf-8"
	contentTypeBin  = "application/octet-stream"

	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 15 * time.Second
	defaultWriteTimeout      = 30 * time.Second
	defaultIdleTimeout       = 60 * time.Second
)

var validRuleTagPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func isValidRuleFileName(fileName string) bool {
	var tag string
	switch {
	case strings.HasSuffix(fileName, ".srs"):
		tag = strings.TrimSuffix(fileName, ".srs")
	case strings.HasSuffix(fileName, ".mrs"):
		tag = strings.TrimSuffix(fileName, ".mrs")
	default:
		return false
	}
	if tag == "" || strings.HasPrefix(tag, ".") || strings.Contains(tag, "..") {
		return false
	}
	if err := routing.ValidateRulesetTag(tag); err != nil {
		return false
	}
	return validRuleTagPattern.MatchString(tag)
}

// Options 配置独立 HTTP/TLS 订阅守护服务。
type Options struct {
	// InitialState 可直接注入初始状态（主要用于单测或已加载状态场景）；留空时从 Store 加载。
	InitialState *state.State
	// DefaultServerAddress 可选覆盖节点连接地址。
	DefaultServerAddress string
	// DefaultPublicBaseURL 可选覆盖 self-hosted 规则集的默认公开 URL。
	DefaultPublicBaseURL string
	// RuleSetOverrides 可选覆盖规则集下载 URL。
	RuleSetOverrides map[string]string
}

type subSnapshot struct {
	state         *state.State
	token         string
	tlsMode       string
	certRef       string
	publicURL     string
	cacheDir      string
	mirror        string
	defaultIPv6   bool
	defaultIPMode string
	singboxJSON   []byte
	mihomoYAML    []byte
	linksTXT      []byte
	base64TXT     []byte
}

type cachedCert struct {
	certPath  string
	keyPath   string
	certMtime time.Time
	certSize  int64
	keyMtime  time.Time
	keySize   int64
	tlsCert   *tls.Certificate
}

type cachedRuleETag struct {
	modTime time.Time
	size    int64
	etag    string
}

// Server 实现独立的轻量 HTTP/TLS 订阅分发与 /rules/<token>/ 自托管规则集服务。
type Server struct {
	store   *state.Store
	certMgr *cert.Manager
	opts    Options

	mu       sync.RWMutex
	snapshot *subSnapshot
	httpSrv  *http.Server

	certMu     sync.RWMutex
	cachedCert *cachedCert

	etagMu    sync.RWMutex
	etagCache map[string]cachedRuleETag
}

// New 创建并初始化订阅服务实例。
func New(store *state.Store, certMgr *cert.Manager, opts Options) (*Server, error) {
	if certMgr == nil {
		certMgr = cert.NewManager()
	}
	s := &Server{
		store:     store,
		certMgr:   certMgr,
		opts:      opts,
		etagCache: make(map[string]cachedRuleETag),
	}

	var st *state.State
	var err error
	if opts.InitialState != nil {
		st = opts.InitialState
	} else if store != nil {
		st, err = store.Load()
		if err != nil {
			return nil, fmt.Errorf("load initial subscription state: %w", err)
		}
	} else {
		return nil, errors.New("subserver requires either store or Options.InitialState")
	}

	if err := s.Refresh(st); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler 返回实现严格鉴权与路由的 HTTP Handler。
func (s *Server) Handler() http.Handler {
	return s
}

// Refresh 使用新状态重建内存快照并热更新预渲染订阅缓存。
func (s *Server) Refresh(st *state.State) error {
	if st == nil {
		return errors.New("subserver refresh state must not be nil")
	}
	cloned, err := cloneState(st)
	if err != nil {
		return fmt.Errorf("clone state for subserver: %w", err)
	}
	if err := cloned.Validate(); err != nil {
		return fmt.Errorf("validate state for subserver: %w", err)
	}

	cacheDir := strings.TrimSpace(cloned.Routing.Ruleset.CacheDir)
	if cacheDir == "" {
		cacheDir = routing.DefaultCacheDir
	}
	publicURL := strings.TrimRight(strings.TrimSpace(s.opts.DefaultPublicBaseURL), "/")
	if publicURL == "" {
		publicURL = strings.TrimRight(strings.TrimSpace(cloned.Subscription.Server.PublicURL), "/")
	}
	mirror := strings.ToLower(strings.TrimSpace(cloned.Routing.Ruleset.Mirror))

	defaultIPv6 := render.ResolveClientIPv6(cloned, render.ClientRenderOptions{})
	defaultIPMode := render.ResolveEffectiveOutputIPMode(cloned, "")

	snap := &subSnapshot{
		state:         cloned,
		token:         strings.TrimSpace(cloned.Subscription.Server.Token),
		tlsMode:       strings.ToLower(strings.TrimSpace(cloned.Subscription.Server.TLSMode)),
		certRef:       strings.TrimSpace(cloned.Subscription.Server.CertRef),
		publicURL:     publicURL,
		cacheDir:      cacheDir,
		mirror:        mirror,
		defaultIPv6:   defaultIPv6,
		defaultIPMode: defaultIPMode,
	}

	baseOpts := s.renderOptions(publicURL)
	baseIPv6 := defaultIPv6
	baseOpts.ClientIPv6 = &baseIPv6
	baseOpts.OutputIPMode = defaultIPMode

	links, err := render.RenderShareLinks(cloned, baseOpts)
	if err != nil {
		return fmt.Errorf("render share links cache: %w", err)
	}
	snap.linksTXT = []byte(strings.Join(links, "\n") + "\n")
	b64, err := render.RenderBase64Subscription(cloned, baseOpts)
	if err != nil {
		return fmt.Errorf("render base64 cache: %w", err)
	}
	snap.base64TXT = []byte(b64)

	// self-hosted 且未配置固定 public_url（如 behind_proxy）时延迟到请求期按转发头渲染。
	if mirror != routing.MirrorSelfHosted || publicURL != "" {
		sbRaw, err := render.RenderClientSingBox(cloned, baseOpts)
		if err != nil {
			return fmt.Errorf("render sing-box client cache: %w", err)
		}
		mhRaw, err := render.RenderClientMihomo(cloned, baseOpts)
		if err != nil {
			return fmt.Errorf("render mihomo client cache: %w", err)
		}
		snap.singboxJSON = sbRaw
		snap.mihomoYAML = mhRaw
	}

	s.mu.Lock()
	s.snapshot = snap
	s.mu.Unlock()

	// 清理已失效的证书缓存元数据，避免引用变更后仍命中旧路径。
	if snap.tlsMode != "self_signed" && snap.tlsMode != "cert_ref" {
		s.certMu.Lock()
		s.cachedCert = nil
		s.certMu.Unlock()
	}
	return nil
}

// Reload 从底层 state.Store 重新加载状态并刷新内存缓存。
func (s *Server) Reload() error {
	if s.store == nil {
		return errors.New("subserver store is nil")
	}
	st, err := s.store.Load()
	if err != nil {
		return fmt.Errorf("reload state from store: %w", err)
	}
	return s.Refresh(st)
}

// TLSConfig 根据当前模式返回支持证书热加载的 *tls.Config；非 TLS 模式返回 nil。
func (s *Server) TLSConfig() *tls.Config {
	snap := s.currentSnapshot()
	if snap == nil {
		return nil
	}
	if snap.tlsMode != "self_signed" && snap.tlsMode != "cert_ref" {
		return nil
	}
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: s.GetCertificate,
	}
}

// GetCertificate 在每次 TLS 握手时检查磁盘证书的 mtime/size，变更时自动热加载新证书。
func (s *Server) GetCertificate(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
	snap := s.currentSnapshot()
	if snap == nil {
		return nil, errors.New("subserver state not initialized")
	}

	var ref string
	switch snap.tlsMode {
	case "self_signed":
		ref = cert.SelfSignedRef
	case "cert_ref":
		ref = snap.certRef
	default:
		return nil, fmt.Errorf("subserver tls_mode %q does not use server TLS certificate", snap.tlsMode)
	}

	resolved, err := s.certMgr.ResolveCertRef(snap.state, ref)
	if err != nil {
		return nil, fmt.Errorf("resolve subserver cert %q: %w", ref, err)
	}
	if resolved.Kind == "provider" {
		return nil, fmt.Errorf("subserver cert %q is a runtime provider without local PEM files", ref)
	}
	if strings.TrimSpace(resolved.CertPath) == "" || strings.TrimSpace(resolved.KeyPath) == "" {
		return nil, fmt.Errorf("subserver cert %q missing cert_path or key_path", ref)
	}

	cInfo, err := os.Stat(resolved.CertPath)
	if err != nil {
		return nil, fmt.Errorf("stat subserver cert %s: %w", resolved.CertPath, err)
	}
	kInfo, err := os.Stat(resolved.KeyPath)
	if err != nil {
		return nil, fmt.Errorf("stat subserver key %s: %w", resolved.KeyPath, err)
	}

	s.certMu.RLock()
	cc := s.cachedCert
	if cc != nil &&
		cc.certPath == resolved.CertPath &&
		cc.keyPath == resolved.KeyPath &&
		cc.certMtime.Equal(cInfo.ModTime()) &&
		cc.certSize == cInfo.Size() &&
		cc.keyMtime.Equal(kInfo.ModTime()) &&
		cc.keySize == kInfo.Size() {
		out := cc.tlsCert
		s.certMu.RUnlock()
		return out, nil
	}
	s.certMu.RUnlock()

	pair, err := tls.LoadX509KeyPair(resolved.CertPath, resolved.KeyPath)
	if err != nil {
		return nil, fmt.Errorf("load subserver tls keypair (%s, %s): %w", resolved.CertPath, resolved.KeyPath, err)
	}

	s.certMu.Lock()
	s.cachedCert = &cachedCert{
		certPath:  resolved.CertPath,
		keyPath:   resolved.KeyPath,
		certMtime: cInfo.ModTime(),
		certSize:  cInfo.Size(),
		keyMtime:  kInfo.ModTime(),
		keySize:   kInfo.Size(),
		tlsCert:   &pair,
	}
	s.certMu.Unlock()
	return &pair, nil
}

// ListenAndServe 根据当前 state.Subscription.Server.Listen 与 TLSMode 启动订阅服务，直至 ctx 取消或出错。
func (s *Server) ListenAndServe(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	snap := s.currentSnapshot()
	if snap == nil {
		return errors.New("subserver state not initialized")
	}
	addr := strings.TrimSpace(snap.state.Subscription.Server.Listen)
	if addr == "" {
		return errors.New("subscription.server.listen must not be empty")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}

	if tlsCfg := s.TLSConfig(); tlsCfg != nil {
		ln = tls.NewListener(ln, tlsCfg)
	}

	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}

	s.mu.Lock()
	s.httpSrv = srv
	s.mu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Shutdown(shutdownCtx)
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Shutdown 优雅关闭正在运行的 HTTP/TLS 订阅服务。
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.RLock()
	srv := s.httpSrv
	s.mu.RUnlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// ServeHTTP 实现严格鉴权、UA 内容协商、显式格式路由与自托管规则集分发；所有未匹配或非法请求均返回 404。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}

	snap := s.currentSnapshot()
	if snap == nil || snap.token == "" {
		http.NotFound(w, r)
		return
	}

	// 检查原始编码路径，阻断 %2e%2e 或未归一化的路径穿越请求。
	rawPath := r.URL.RawPath
	if rawPath == "" {
		rawPath = r.URL.Path
	}
	if strings.Contains(strings.ToLower(rawPath), "%2e") || strings.Contains(rawPath, "..") || strings.Contains(rawPath, `\`) {
		http.NotFound(w, r)
		return
	}

	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/sub/"):
		s.handleSub(w, r, snap, strings.TrimPrefix(path, "/sub/"))
	case strings.HasPrefix(path, "/rules/"):
		s.handleRules(w, r, snap, strings.TrimPrefix(path, "/rules/"))
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) handleSub(w http.ResponseWriter, r *http.Request, snap *subSnapshot, rest string) {
	if rest == "" || strings.HasPrefix(rest, "/") {
		http.NotFound(w, r)
		return
	}

	parts := strings.Split(rest, "/")
	if len(parts) > 2 {
		http.NotFound(w, r)
		return
	}
	if !constantTimeEqual(parts[0], snap.token) {
		http.NotFound(w, r)
		return
	}

	format := ""
	disposition := ""
	if len(parts) == 1 {
		if qFmt := strings.TrimSpace(r.URL.Query().Get("format")); qFmt != "" {
			if norm, ok := normalizeQueryFormat(qFmt); ok {
				format = norm
			}
		}
		if format == "" {
			format = negotiateFormat(r.Header.Get("User-Agent"))
		}
	} else {
		switch parts[1] {
		case "singbox.json":
			format = "singbox"
			disposition = `inline; filename="singbox.json"`
		case "mihomo.yaml":
			format = "mihomo"
			disposition = `inline; filename="mihomo.yaml"`
		case "links.txt":
			format = "links"
			disposition = `inline; filename="links.txt"`
		case "base64.txt":
			format = "base64"
			disposition = `inline; filename="base64.txt"`
		default:
			http.NotFound(w, r)
			return
		}
	}

	q := r.URL.Query()
	qIPv6, err := parseQueryIPv6(q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	qIPMode, err := parseQueryIPMode(q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	protoFilter, err := parseQueryProtocols(q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	eff, err := resolveEffectiveNetwork(r, snap, qIPv6, qIPMode)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	baseURL := s.resolveRequestPublicBaseURL(r, snap)
	canUseCache := len(protoFilter) == 0 &&
		eff.ipv6 == snap.defaultIPv6 &&
		eff.ipMode == snap.defaultIPMode &&
		(snap.mirror != routing.MirrorSelfHosted || baseURL == snap.publicURL)
	opts := s.renderOptions(baseURL)
	opts.Protocols = protoFilter
	effIPv6 := eff.ipv6
	opts.ClientIPv6 = &effIPv6
	opts.OutputIPMode = eff.ipMode

	var body []byte
	var contentType string

	switch format {
	case "singbox":
		contentType = contentTypeJSON
		if snap.singboxJSON != nil && canUseCache {
			body = snap.singboxJSON
		} else {
			body, err = render.RenderClientSingBox(snap.state, opts)
		}
	case "mihomo":
		contentType = contentTypeYAML
		if snap.mihomoYAML != nil && canUseCache {
			body = snap.mihomoYAML
		} else {
			body, err = render.RenderClientMihomo(snap.state, opts)
		}
		if err == nil {
			header := formatMihomoSubHeader(eff)
			buf := make([]byte, 0, len(header)+len(body))
			buf = append(buf, header...)
			buf = append(buf, body...)
			body = buf
		}
	case "links":
		contentType = contentTypeText
		if snap.linksTXT != nil && canUseCache {
			body = snap.linksTXT
		} else {
			var links []string
			links, err = render.RenderShareLinks(snap.state, opts)
			if err == nil {
				if len(links) == 0 {
					body = []byte("\n")
				} else {
					body = []byte(strings.Join(links, "\n") + "\n")
				}
			}
		}
	default:
		contentType = contentTypeText
		if snap.base64TXT != nil && canUseCache {
			body = snap.base64TXT
		} else {
			var b64 string
			b64, err = render.RenderBase64Subscription(snap.state, opts)
			if err == nil {
				body = []byte(b64)
			}
		}
	}

	if err != nil {
		http.Error(w, "render subscription failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "User-Agent, X-Forwarded-For, X-Real-IP")
	w.Header().Set("X-Sub-Client-IP-Family", eff.clientFamily)
	w.Header().Set("X-Sub-Effective-IPv6", strconv.FormatBool(eff.ipv6))
	w.Header().Set("X-Sub-Effective-IP-Mode", eff.ipMode)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}

func (s *Server) handleRules(w http.ResponseWriter, r *http.Request, snap *subSnapshot, rest string) {
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	if !constantTimeEqual(parts[0], snap.token) {
		http.NotFound(w, r)
		return
	}
	fileName := parts[1]
	if !isValidRuleFileName(fileName) {
		http.NotFound(w, r)
		return
	}

	cleanDir := filepath.Clean(snap.cacheDir)
	target := filepath.Clean(filepath.Join(cleanDir, fileName))
	if filepath.Dir(target) != cleanDir {
		http.NotFound(w, r)
		return
	}

	linfo, err := os.Lstat(target)
	if err != nil || !linfo.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	f, err := os.OpenFile(target, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		http.NotFound(w, r)
		return
	}

	etag, cached := s.lookupRuleETag(target, info)
	var data []byte
	if !cached {
		if r.Method == http.MethodHead {
			h := sha256.New()
			if _, err := io.Copy(h, f); err != nil {
				http.Error(w, "read ruleset failed", http.StatusInternalServerError)
				return
			}
			var sum [sha256.Size]byte
			h.Sum(sum[:0])
			etag = `"` + hex.EncodeToString(sum[:16]) + `"`
		} else {
			data, err = io.ReadAll(f)
			if err != nil {
				http.Error(w, "read ruleset failed", http.StatusInternalServerError)
				return
			}
			sum := sha256.Sum256(data)
			etag = `"` + hex.EncodeToString(sum[:16]) + `"`
		}
		s.storeRuleETag(target, info, etag)
	}

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", contentTypeBin)

	if matchETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		if data != nil {
			_, _ = w.Write(data)
		} else {
			_, _ = io.Copy(w, f)
		}
	}
}

func (s *Server) lookupRuleETag(path string, info os.FileInfo) (string, bool) {
	s.etagMu.RLock()
	defer s.etagMu.RUnlock()
	if cached, ok := s.etagCache[path]; ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
		return cached.etag, true
	}
	return "", false
}

func (s *Server) storeRuleETag(path string, info os.FileInfo, etag string) {
	s.etagMu.Lock()
	s.etagCache[path] = cachedRuleETag{
		modTime: info.ModTime(),
		size:    info.Size(),
		etag:    etag,
	}
	s.etagMu.Unlock()
}

func (s *Server) renderOptions(publicBaseURL string) render.ClientRenderOptions {
	return render.ClientRenderOptions{
		ServerAddress:    s.opts.DefaultServerAddress,
		PublicBaseURL:    publicBaseURL,
		RuleSetOverrides: s.opts.RuleSetOverrides,
	}
}

func (s *Server) resolveRequestPublicBaseURL(r *http.Request, snap *subSnapshot) string {
	if snap.publicURL != "" {
		return snap.publicURL
	}
	if snap.tlsMode == "behind_proxy" {
		if base := deriveForwardedBaseURL(r); base != "" {
			return base
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if host := sanitizeHostHeader(r.Host); host != "" {
		return scheme + "://" + host
	}
	return ""
}

func deriveForwardedBaseURL(r *http.Request) string {
	rawProto := firstHeaderValue(r.Header.Get("X-Forwarded-Proto"))
	rawHost := firstHeaderValue(r.Header.Get("X-Forwarded-Host"))
	if rawProto == "" && rawHost == "" {
		return ""
	}
	proto := strings.ToLower(rawProto)
	if proto != "http" && proto != "https" {
		if r.TLS != nil {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	host := sanitizeHostHeader(rawHost)
	if host == "" {
		host = sanitizeHostHeader(r.Host)
	}
	if host == "" {
		return ""
	}
	return proto + "://" + host
}

func firstHeaderValue(raw string) string {
	if raw == "" {
		return ""
	}
	first, _, _ := strings.Cut(raw, ",")
	return strings.TrimSpace(first)
}

func sanitizeHostHeader(raw string) string {
	h := strings.TrimSpace(raw)
	if h == "" {
		return ""
	}
	if strings.ContainsAny(h, " \t\r\n/\\?#@") {
		return ""
	}
	u, err := url.Parse("http://" + h)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

type effectiveSubNetwork struct {
	clientFamily string // "ipv4" | "ipv6"
	ipv6         bool
	ipMode       string // "v4" | "v6" | "both"
}

// resolveClientIPFamily 根据订阅服务模式与 HTTP 请求提取客户端真实源 IP 协议族。
// 返回值恒为 "ipv4" 或 "ipv6"。
func resolveClientIPFamily(r *http.Request, behindProxy bool) string {
	if r == nil {
		return "ipv4"
	}
	var candidates []string
	if behindProxy {
		if xff := firstHeaderValue(r.Header.Get("X-Forwarded-For")); xff != "" {
			candidates = append(candidates, xff)
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			candidates = append(candidates, xri)
		}
	}
	if ra := strings.TrimSpace(r.RemoteAddr); ra != "" {
		candidates = append(candidates, ra)
	}
	for _, raw := range candidates {
		addr, ok := parseClientAddr(raw)
		if !ok {
			continue
		}
		if addr.Is4() {
			return "ipv4"
		}
		if addr.Is6() {
			if !addr.IsLoopback() &&
				!addr.IsPrivate() &&
				!addr.IsLinkLocalUnicast() &&
				!addr.IsLinkLocalMulticast() &&
				!addr.IsMulticast() &&
				!addr.IsUnspecified() {
				return "ipv6"
			}
			return "ipv4"
		}
	}
	return "ipv4"
}

// parseClientAddr 解析单个 IP 或 host:port 字符串，调用 Unmap 处理 ::ffff:x.x.x.x。
func parseClientAddr(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	if addr, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		return addr.Unmap(), true
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		if addr, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

func resolveEffectiveNetwork(r *http.Request, snap *subSnapshot, qIPv6, qIPMode string) (effectiveSubNetwork, error) {
	if snap == nil || snap.state == nil {
		return effectiveSubNetwork{}, errors.New("subserver state not initialized")
	}
	clientFamily := resolveClientIPFamily(r, snap.tlsMode == "behind_proxy")

	ipv6Mode := qIPv6
	if ipv6Mode == "" {
		ipv6Mode = state.NormalizeClientIPv6Mode(snap.state.Server.ClientIPv6)
	}
	if ipv6Mode == "" {
		ipv6Mode = state.ClientIPv6Auto
	}
	var effIPv6 bool
	switch ipv6Mode {
	case state.ClientIPv6True:
		effIPv6 = true
	case state.ClientIPv6False:
		effIPv6 = false
	case state.ClientIPv6Auto:
		effIPv6 = clientFamily == "ipv6"
	default:
		return effectiveSubNetwork{}, fmt.Errorf("invalid ipv6 mode %q", ipv6Mode)
	}

	ipMode := qIPMode
	if ipMode == "" {
		ipMode = state.NormalizeOutputIPMode(snap.state.Server.OutputIPMode)
	}
	if ipMode == "" {
		ipMode = state.OutputIPModeAuto
	}
	var effIPMode string
	switch ipMode {
	case state.OutputIPModeAuto:
		if clientFamily == "ipv6" {
			effIPMode = state.OutputIPModeBoth
		} else {
			effIPMode = state.OutputIPModeV4
		}
	case state.OutputIPModeV4, state.OutputIPModeV6, state.OutputIPModeBoth:
		effIPMode = ipMode
	default:
		return effectiveSubNetwork{}, fmt.Errorf("invalid ip_mode %q", ipMode)
	}

	hasV4 := strings.TrimSpace(snap.state.Server.IPv4) != ""
	hasV6 := strings.TrimSpace(snap.state.Server.IPv6) != ""
	if effIPMode == state.OutputIPModeBoth {
		switch {
		case !hasV6 && hasV4:
			effIPMode = state.OutputIPModeV4
		case !hasV4 && hasV6:
			effIPMode = state.OutputIPModeV6
		case !hasV4 && !hasV6:
			effIPMode = state.OutputIPModeV4
		}
	}

	return effectiveSubNetwork{
		clientFamily: clientFamily,
		ipv6:         effIPv6,
		ipMode:       effIPMode,
	}, nil
}

func formatMihomoSubHeader(eff effectiveSubNetwork) string {
	diag := fmt.Sprintf("# sing-box-aio: client_ip_family=%s effective_ipv6=%t effective_ip_mode=%s\n",
		eff.clientFamily, eff.ipv6, eff.ipMode)
	if !eff.ipv6 {
		return diag + "# 客户端提示：当前下发纯 IPv4 配置（已内置国内裸 IPv6 防黑洞快失败兜底）；若使用 Clash Verge Rev 建议关闭客户端设置中的全局 IPv6 开关，未关亦可防直连黑洞。\n"
	}
	return diag + "# 客户端提示：当前下发双栈 IPv6 配置；若使用 Clash Verge Rev 建议保持客户端设置中的全局 IPv6 开关开启，以使用双栈节点与国内直连 IPv6。\n"
}

func parseQueryIPv6(q url.Values) (string, error) {
	raw := strings.TrimSpace(q.Get("ipv6"))
	if raw == "" {
		return "", nil
	}
	switch strings.ToLower(raw) {
	case state.ClientIPv6Auto:
		return state.ClientIPv6Auto, nil
	case state.ClientIPv6True, "1", "yes", "on":
		return state.ClientIPv6True, nil
	case state.ClientIPv6False, "0", "no", "off":
		return state.ClientIPv6False, nil
	default:
		return "", fmt.Errorf("invalid ipv6 query parameter %q (expected auto/true/false/1/0/on/off/yes/no)", raw)
	}
}

func parseQueryIPMode(q url.Values) (string, error) {
	raw := strings.TrimSpace(q.Get("ip_mode"))
	if raw == "" {
		return "", nil
	}
	mode := state.NormalizeOutputIPMode(raw)
	if mode == "" {
		return "", fmt.Errorf("invalid ip_mode query parameter %q (expected auto/v4/v6/both)", raw)
	}
	return mode, nil
}

func parseQueryProtocols(q url.Values) ([]string, error) {
	rawList := q["proto"]
	if len(rawList) == 0 {
		return nil, nil
	}
	var out []string
	seen := make(map[string]struct{})
	for _, entry := range rawList {
		for _, part := range strings.Split(entry, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			canon, ok := render.NormalizeProtoName(trimmed)
			if !ok {
				return nil, fmt.Errorf("invalid proto query parameter %q", trimmed)
			}
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			out = append(out, canon)
		}
	}
	return out, nil
}

func normalizeQueryFormat(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "sbox", "sing-box", "singbox":
		return "singbox", true
	case "mihomo", "clash":
		return "mihomo", true
	case "uri":
		return "links", true
	case "base64":
		return "base64", true
	default:
		return "", false
	}
}

func negotiateFormat(userAgent string) string {
	ua := strings.ToLower(userAgent)
	for _, kw := range []string{"sing-box", "sfa", "sfi", "sfm", "sfw", "sfl"} {
		if strings.Contains(ua, kw) {
			return "singbox"
		}
	}
	for _, kw := range []string{"clash", "mihomo", "stash", "meta"} {
		if strings.Contains(ua, kw) {
			return "mihomo"
		}
	}
	return "base64"
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func matchETag(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

func (s *Server) currentSnapshot() *subSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot
}

func cloneState(st *state.State) (*state.State, error) {
	raw, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	var cp state.State
	if err := json.Unmarshal(raw, &cp); err != nil {
		return nil, err
	}
	if cp.CustomOverride == nil {
		cp.CustomOverride = map[string]any{}
	}
	return &cp, nil
}
