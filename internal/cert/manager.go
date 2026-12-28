package cert

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	SelfSignedRef = "self_signed"
)

// Manager 统一编排自签证书、原生 provider 与托管证书的解析、校验、导入、增量同步与绑定保护。
type Manager struct {
	ManagedDir string
	HTTPClient *http.Client
	Now        func() time.Time
}

func NewManager() *Manager {
	return &Manager{
		ManagedDir: DefaultManagedCertDir,
		Now:        time.Now,
	}
}

func (m *Manager) managedDir() string {
	if m != nil && strings.TrimSpace(m.ManagedDir) != "" {
		return m.ManagedDir
	}
	return DefaultManagedCertDir
}

func (m *Manager) now() time.Time {
	if m != nil && m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) fetchOptions() FetchOptions {
	if m == nil {
		return FetchOptions{}
	}
	return FetchOptions{
		HTTPClient: m.HTTPClient,
		Now:        m.now,
	}
}

// ResolvedCert 描述解析后的证书引用，供服务端与订阅渲染器统一消费。
type ResolvedCert struct {
	Ref          string `json:"ref"`
	Kind         string `json:"kind"` // "self_signed" | "provider" | "managed"
	CertPath     string `json:"cert_path,omitempty"`
	KeyPath      string `json:"key_path,omitempty"`
	ProviderTag  string `json:"provider_tag,omitempty"`
	ProviderType string `json:"provider_type,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
	SourceType   string `json:"source_type,omitempty"`
	Mode         string `json:"mode,omitempty"`
}

type CertStatus struct {
	Tag            string    `json:"tag"`
	Kind           string    `json:"kind"` // "self_signed" | "provider" | "managed"
	SourceType     string    `json:"source_type,omitempty"`
	Mode           string    `json:"mode,omitempty"`
	CertPath       string    `json:"cert_path,omitempty"`
	KeyPath        string    `json:"key_path,omitempty"`
	ProviderType   string    `json:"provider_type,omitempty"`
	Domains        []string  `json:"domains,omitempty"`
	Domain         string    `json:"domain,omitempty"`
	CAIssued       bool      `json:"ca_issued,omitempty"`
	KeyAlgorithm   string    `json:"key_algorithm,omitempty"`
	DNSNames       []string  `json:"dns_names,omitempty"`
	NotAfter       time.Time `json:"not_after,omitempty"`
	DaysRemaining  int       `json:"days_remaining"`
	ExpiringSoon   bool      `json:"expiring_soon"`
	Expired        bool      `json:"expired"`
	SHA256         string    `json:"sha256,omitempty"`
	PubKeySHA256   string    `json:"pubkey_sha256,omitempty"`
	LastSyncAt     string    `json:"last_sync_at,omitempty"`
	LastError      string    `json:"last_error,omitempty"`
	BoundTargets   []string  `json:"bound_targets,omitempty"`
	EnabledTargets []string  `json:"enabled_targets,omitempty"`
	InspectError   string    `json:"inspect_error,omitempty"`
}

type ImportLocalOptions struct {
	Tag      string
	CertPath string
	KeyPath  string
	Mode     string // "copy"（默认）| "reference"
	Domain   string
	Force    bool
}

type ImportRemoteOptions struct {
	Tag        string
	SourceType string
	Remote     state.ManagedCertRemote
	Domain     string
	Force      bool
}

type SyncOptions struct {
	Force bool
}

// SyncResult 返回单张托管证书同步结果与受影响的绑定目标，供上层编排 reload 与告警。
type SyncResult struct {
	Tag          string    `json:"tag"`
	SourceType   string    `json:"source_type"`
	Changed      bool      `json:"changed"`
	Skipped      bool      `json:"skipped"`
	Reason       string    `json:"reason,omitempty"`
	ETag         string    `json:"etag,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	NotAfter     time.Time `json:"not_after,omitempty"`
	BoundTargets []string  `json:"bound_targets,omitempty"`
	NeedsReload  bool      `json:"needs_reload"`
	Err          error     `json:"-"`
	ErrorMessage string    `json:"error,omitempty"`
}

// ResolveCertRef 统一解析 self_signed、原生 provider tag 或 managed tag。
func (m *Manager) ResolveCertRef(st *state.State, ref string) (*ResolvedCert, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, app.NotFoundError("cert_ref_empty", "证书引用不能为空", nil)
	}

	if ref == SelfSignedRef {
		ss := st.Certificates.SelfSigned
		return &ResolvedCert{
			Ref:      SelfSignedRef,
			Kind:     "self_signed",
			CertPath: ss.CertPath,
			KeyPath:  ss.KeyPath,
			SHA256:   ss.SHA256,
		}, nil
	}

	for _, p := range st.Certificates.Providers {
		if p.Tag == ref {
			return &ResolvedCert{
				Ref:          ref,
				Kind:         "provider",
				ProviderTag:  p.Tag,
				ProviderType: p.Type,
			}, nil
		}
	}

	for _, mc := range st.Certificates.Managed {
		if mc.Tag == ref {
			return &ResolvedCert{
				Ref:        ref,
				Kind:       "managed",
				CertPath:   mc.CertPath,
				KeyPath:    mc.KeyPath,
				SHA256:     mc.SHA256,
				SourceType: mc.SourceType,
				Mode:       mc.Mode,
			}, nil
		}
	}

	return nil, app.NotFoundError("cert_ref_not_found", fmt.Sprintf("未找到证书引用 %q", ref), nil)
}

// InspectTag 检查 self_signed 或 managed 证书的磁盘文件与合规元信息。
func (m *Manager) InspectTag(st *state.State, tag string) (*CertInfo, error) {
	resolved, err := m.ResolveCertRef(st, tag)
	if err != nil {
		return nil, err
	}
	if resolved.Kind == "provider" {
		return nil, app.ValidationError("cert_provider_not_local", fmt.Sprintf("原生 provider %q 由 sing-box 运行时托管，无本地 PEM 文件可供体检", tag), nil)
	}
	if strings.TrimSpace(resolved.CertPath) == "" || strings.TrimSpace(resolved.KeyPath) == "" {
		return nil, app.ValidationError("cert_path_empty", fmt.Sprintf("证书 %q 缺少本地路径配置", tag), nil)
	}
	info, _, _, err := ParseKeyPairFile(resolved.CertPath, resolved.KeyPath, m.now())
	if err != nil {
		return nil, err
	}
	return info, nil
}

func WarnBeforeDays(st *state.State) int {
	if st != nil && st.Certificates.SyncSchedule.WarnBeforeDays > 0 {
		return st.Certificates.SyncSchedule.WarnBeforeDays
	}
	return DefaultWarnBeforeDays
}

func (m *Manager) ListStatus(st *state.State) []CertStatus {
	if st == nil {
		return nil
	}
	now := m.now()
	warnDays := WarnBeforeDays(st)
	out := make([]CertStatus, 0, 1+len(st.Certificates.Providers)+len(st.Certificates.Managed))

	ss := st.Certificates.SelfSigned
	ssStatus := CertStatus{
		Tag:            SelfSignedRef,
		Kind:           "self_signed",
		CertPath:       ss.CertPath,
		KeyPath:        ss.KeyPath,
		SHA256:         ss.SHA256,
		PubKeySHA256:   ss.PubKeySHA256,
		BoundTargets:   m.BoundTargets(st, SelfSignedRef),
		EnabledTargets: m.EnabledBoundTargets(st, SelfSignedRef),
	}
	if ss.CertPath != "" && ss.KeyPath != "" {
		if info, _, _, err := ParseKeyPairFile(ss.CertPath, ss.KeyPath, now); err == nil {
			applyCertInfoToStatus(&ssStatus, info, now, warnDays)
		} else {
			ssStatus.InspectError = err.Error()
		}
	}
	out = append(out, ssStatus)

	for _, p := range st.Certificates.Providers {
		domains := make([]string, len(p.Domains))
		copy(domains, p.Domains)
		out = append(out, CertStatus{
			Tag:            p.Tag,
			Kind:           "provider",
			ProviderType:   p.Type,
			Domains:        domains,
			KeyAlgorithm:   p.KeyType,
			BoundTargets:   m.BoundTargets(st, p.Tag),
			EnabledTargets: m.EnabledBoundTargets(st, p.Tag),
		})
	}

	for _, mc := range st.Certificates.Managed {
		ms := CertStatus{
			Tag:            mc.Tag,
			Kind:           "managed",
			SourceType:     mc.SourceType,
			Mode:           mc.Mode,
			CertPath:       mc.CertPath,
			KeyPath:        mc.KeyPath,
			Domain:         mc.Domain,
			CAIssued:       mc.CAIssued,
			SHA256:         mc.SHA256,
			PubKeySHA256:   mc.PubKeySHA256,
			LastSyncAt:     mc.LastSyncAt,
			LastError:      mc.LastError,
			BoundTargets:   m.BoundTargets(st, mc.Tag),
			EnabledTargets: m.EnabledBoundTargets(st, mc.Tag),
		}
		if mc.CertPath != "" && mc.KeyPath != "" {
			if info, _, _, err := ParseKeyPairFile(mc.CertPath, mc.KeyPath, now); err == nil {
				applyCertInfoToStatus(&ms, info, now, warnDays)
			} else {
				ms.InspectError = err.Error()
				if t, parseErr := time.Parse(time.RFC3339, mc.NotAfter); parseErr == nil {
					applyExpiryToStatus(&ms, t.UTC(), now, warnDays)
				}
			}
		} else if t, parseErr := time.Parse(time.RFC3339, mc.NotAfter); parseErr == nil {
			applyExpiryToStatus(&ms, t.UTC(), now, warnDays)
		}
		out = append(out, ms)
	}

	return out
}

func applyCertInfoToStatus(cs *CertStatus, info *CertInfo, now time.Time, warnDays int) {
	cs.KeyAlgorithm = info.KeyAlgorithm
	cs.DNSNames = info.DNSNames
	cs.SHA256 = info.CertSHA256
	cs.PubKeySHA256 = info.PubKeySHA256
	applyExpiryToStatus(cs, info.NotAfter, now, warnDays)
}

func applyExpiryToStatus(cs *CertStatus, notAfter, now time.Time, warnDays int) {
	cs.NotAfter = notAfter
	cs.DaysRemaining = daysRemaining(notAfter, now)
	cs.Expired = !notAfter.After(now)
	cs.ExpiringSoon = !cs.Expired && cs.DaysRemaining <= warnDays
}

// ImportLocal 导入本地证书（支持 copy 托管拷贝与 reference 原地引用两种模式）。
func (m *Manager) ImportLocal(st *state.State, opts ImportLocalOptions) (*CertInfo, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	opts.Tag = strings.TrimSpace(opts.Tag)
	if err := validateManagedTag(st, opts.Tag); err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" {
		mode = "copy"
	}
	if mode != "copy" && mode != "reference" {
		return nil, app.ValidationError("cert_mode_invalid", fmt.Sprintf("local 导入模式必须是 copy 或 reference，当前为 %q", opts.Mode), nil)
	}
	if strings.TrimSpace(opts.CertPath) == "" || strings.TrimSpace(opts.KeyPath) == "" {
		return nil, app.ValidationError("cert_local_path_empty", "本地证书路径与私钥路径不能为空", nil)
	}

	srcCert, err := filepath.Abs(opts.CertPath)
	if err != nil {
		return nil, app.ValidationError("cert_path_invalid", fmt.Sprintf("解析证书路径失败: %v", err), err)
	}
	srcKey, err := filepath.Abs(opts.KeyPath)
	if err != nil {
		return nil, app.ValidationError("key_path_invalid", fmt.Sprintf("解析私钥路径失败: %v", err), err)
	}

	now := m.now()
	info, certPEM, keyPEM, err := ParseKeyPairFile(srcCert, srcKey, now)
	if err != nil {
		return nil, err
	}

	existing := findManagedCert(st, opts.Tag)
	existingNotAfter := m.existingNotAfter(existing, now)

	if err := ValidateCert(info, ValidateOptions{
		Now:              now,
		ExistingNotAfter: existingNotAfter,
		Force:            opts.Force,
		ForbidEd25519:    m.IsBoundToHysteria2(st, opts.Tag),
	}); err != nil {
		return nil, err
	}

	domain, err := resolveManagedDomain(certPEM, info.DNSNames, info.IsSelfSigned, opts.Domain)
	if err != nil {
		return nil, err
	}

	entry := state.ManagedCert{
		Tag:          opts.Tag,
		SourceType:   "local",
		Mode:         mode,
		Domain:       domain,
		CAIssued:     !info.IsSelfSigned,
		SHA256:       info.CertSHA256,
		PubKeySHA256: info.PubKeySHA256,
		NotAfter:     info.NotAfter.UTC().Format(time.RFC3339),
		LastSyncAt:   now.Format(time.RFC3339),
		LastError:    "",
	}

	if mode == "copy" {
		dstCert, dstKey := m.managedCertPaths(opts.Tag)
		if err := writeCertPairAtomic(dstCert, certPEM, dstKey, keyPEM); err != nil {
			return nil, err
		}
		entry.CertPath = dstCert
		entry.KeyPath = dstKey
		entry.Remote = &state.ManagedCertRemote{
			CertKey: srcCert,
			KeyKey:  srcKey,
		}
	} else {
		entry.CertPath = srcCert
		entry.KeyPath = srcKey
		entry.Remote = nil
	}

	upsertManagedCert(st, entry)
	return info, nil
}

// ImportRemote 从 http / webdav / s3 远端拉取、执行四重校验并原子落盘至托管目录。
func (m *Manager) ImportRemote(ctx context.Context, st *state.State, opts ImportRemoteOptions) (*CertInfo, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	opts.Tag = strings.TrimSpace(opts.Tag)
	if err := validateManagedTag(st, opts.Tag); err != nil {
		return nil, err
	}
	sourceType := strings.ToLower(strings.TrimSpace(opts.SourceType))
	switch sourceType {
	case "http", "webdav", "s3":
	default:
		return nil, app.ValidationError("cert_source_invalid", fmt.Sprintf("ImportRemote 仅支持 http、webdav 或 s3，当前为 %q", opts.SourceType), nil)
	}

	fetcher, err := NewFetcher(sourceType, m.fetchOptions())
	if err != nil {
		return nil, err
	}

	remoteCopy := opts.Remote
	tempEntry := state.ManagedCert{
		Tag:        opts.Tag,
		SourceType: sourceType,
		Mode:       "copy",
		Remote:     &remoteCopy,
	}

	fetchRes, err := fetcher.Fetch(ctx, FetchRequest{
		Cert:  tempEntry,
		Force: true,
	})
	if err != nil {
		return nil, err
	}

	now := m.now()
	info, err := ParseAndInspectAt(fetchRes.CertPEM, fetchRes.KeyPEM, now)
	if err != nil {
		return nil, err
	}

	existing := findManagedCert(st, opts.Tag)
	existingNotAfter := m.existingNotAfter(existing, now)

	if err := ValidateCert(info, ValidateOptions{
		Now:              now,
		ExistingNotAfter: existingNotAfter,
		Force:            opts.Force,
		ForbidEd25519:    m.IsBoundToHysteria2(st, opts.Tag),
	}); err != nil {
		return nil, err
	}

	domain, err := resolveManagedDomain(fetchRes.CertPEM, info.DNSNames, info.IsSelfSigned, opts.Domain)
	if err != nil {
		return nil, err
	}

	dstCert, dstKey := m.managedCertPaths(opts.Tag)
	if err := writeCertPairAtomic(dstCert, fetchRes.CertPEM, dstKey, fetchRes.KeyPEM); err != nil {
		return nil, err
	}

	upsertManagedCert(st, state.ManagedCert{
		Tag:          opts.Tag,
		SourceType:   sourceType,
		Mode:         "copy",
		CertPath:     dstCert,
		KeyPath:      dstKey,
		Domain:       domain,
		CAIssued:     !info.IsSelfSigned,
		Remote:       &remoteCopy,
		ETag:         fetchRes.ETag,
		SHA256:       info.CertSHA256,
		PubKeySHA256: info.PubKeySHA256,
		NotAfter:     info.NotAfter.UTC().Format(time.RFC3339),
		LastSyncAt:   now.Format(time.RFC3339),
		LastError:    "",
	})
	return info, nil
}

// SyncOne 对单张托管证书执行四重校验增量流水线；失败时保留现有证书文件不变，仅记录 last_error。
func (m *Manager) SyncOne(ctx context.Context, st *state.State, tag string, opts SyncOptions) (*SyncResult, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	tag = strings.TrimSpace(tag)
	idx := findManagedCertIndex(st, tag)
	if idx < 0 {
		return nil, app.NotFoundError("cert_not_found", fmt.Sprintf("未找到托管证书 %q", tag), nil)
	}

	entry := &st.Certificates.Managed[idx]
	bound := m.BoundTargets(st, tag)
	activeBound := m.enabledBoundTargets(st, tag)
	now := m.now()

	res := &SyncResult{
		Tag:          entry.Tag,
		SourceType:   entry.SourceType,
		BoundTargets: bound,
	}

	recordErr := func(err error) (*SyncResult, error) {
		entry.LastError = err.Error()
		res.Err = err
		res.ErrorMessage = err.Error()
		res.Changed = false
		res.NeedsReload = false
		return res, err
	}

	fetcher, err := NewFetcher(entry.SourceType, m.fetchOptions())
	if err != nil {
		return recordErr(err)
	}

	fetchRes, err := fetcher.Fetch(ctx, FetchRequest{
		Cert:           *entry,
		ExistingETag:   entry.ETag,
		ExistingSHA256: entry.SHA256,
		Force:          opts.Force,
	})
	if err != nil {
		return recordErr(err)
	}

	if fetchRes.NotModified && !opts.Force {
		entry.LastSyncAt = now.Format(time.RFC3339)
		entry.LastError = ""
		res.Skipped = true
		res.Reason = "etag_unchanged"
		res.ETag = entry.ETag
		res.SHA256 = entry.SHA256
		if t, parseErr := time.Parse(time.RFC3339, entry.NotAfter); parseErr == nil {
			res.NotAfter = t.UTC()
		}
		return res, nil
	}

	info, err := ParseAndInspectAt(fetchRes.CertPEM, fetchRes.KeyPEM, now)
	if err != nil {
		return recordErr(err)
	}

	if !opts.Force && entry.SHA256 != "" && info.CertSHA256 == entry.SHA256 {
		if fetchRes.ETag != "" {
			entry.ETag = fetchRes.ETag
		}
		entry.CAIssued = !info.IsSelfSigned
		entry.SHA256 = info.CertSHA256
		entry.PubKeySHA256 = info.PubKeySHA256
		entry.NotAfter = info.NotAfter.UTC().Format(time.RFC3339)
		entry.LastSyncAt = now.Format(time.RFC3339)
		entry.LastError = ""
		res.Skipped = true
		res.Reason = "sha256_unchanged"
		res.ETag = entry.ETag
		res.SHA256 = info.CertSHA256
		res.NotAfter = info.NotAfter
		return res, nil
	}

	existingNotAfter := m.existingNotAfter(entry, now)
	if err := ValidateCert(info, ValidateOptions{
		Now:              now,
		ExistingNotAfter: existingNotAfter,
		Force:            opts.Force,
		ForbidEd25519:    m.IsBoundToHysteria2(st, tag),
	}); err != nil {
		return recordErr(err)
	}

	if boundDomain := strings.TrimSpace(entry.Domain); boundDomain != "" {
		if err := VerifyCertPEMDomain(fetchRes.CertPEM, boundDomain); err != nil {
			return recordErr(err)
		}
	}

	if entry.SourceType == "local" && entry.Mode == "reference" {
		// reference 模式由外部续期工具维护磁盘文件，同步仅校验并更新状态元数据。
		entry.CAIssued = !info.IsSelfSigned
		entry.SHA256 = info.CertSHA256
		entry.PubKeySHA256 = info.PubKeySHA256
		entry.NotAfter = info.NotAfter.UTC().Format(time.RFC3339)
		entry.LastSyncAt = now.Format(time.RFC3339)
		entry.LastError = ""
	} else {
		certPath, keyPath := entry.CertPath, entry.KeyPath
		if strings.TrimSpace(certPath) == "" || strings.TrimSpace(keyPath) == "" {
			certPath, keyPath = m.managedCertPaths(entry.Tag)
		}
		if err := ensurePathsInsideDir(m.managedDir(), certPath, keyPath); err != nil {
			return recordErr(err)
		}
		if err := writeCertPairAtomic(certPath, fetchRes.CertPEM, keyPath, fetchRes.KeyPEM); err != nil {
			return recordErr(err)
		}
		entry.CertPath = certPath
		entry.KeyPath = keyPath
		entry.CAIssued = !info.IsSelfSigned
		entry.ETag = fetchRes.ETag
		entry.SHA256 = info.CertSHA256
		entry.PubKeySHA256 = info.PubKeySHA256
		entry.NotAfter = info.NotAfter.UTC().Format(time.RFC3339)
		entry.LastSyncAt = now.Format(time.RFC3339)
		entry.LastError = ""
	}

	res.Changed = true
	res.ETag = entry.ETag
	res.SHA256 = info.CertSHA256
	res.NotAfter = info.NotAfter
	res.NeedsReload = len(activeBound) > 0
	return res, nil
}

// SyncAll 顺序同步所有托管证书，单张证书失败不会中断其余证书的同步。
func (m *Manager) SyncAll(ctx context.Context, st *state.State, opts SyncOptions) []*SyncResult {
	if st == nil {
		return nil
	}
	results := make([]*SyncResult, 0, len(st.Certificates.Managed))
	for i := range st.Certificates.Managed {
		tag := st.Certificates.Managed[i].Tag
		res, _ := m.SyncOne(ctx, st, tag, opts)
		results = append(results, res)
	}
	return results
}

// IsBoundToHysteria2 判断指定证书 tag 是否被 Hysteria2 引用（无论当前启用与否，防止后续启用时踩雷）。
func (m *Manager) IsBoundToHysteria2(st *state.State, tag string) bool {
	if st == nil || tag == "" {
		return false
	}
	return st.Protocols.Hysteria2.CertRef == tag
}

// BoundTargets 返回引用了指定证书 tag 的全部协议与 sub-server 目标列表。
func (m *Manager) BoundTargets(st *state.State, tag string) []string {
	if st == nil || tag == "" {
		return nil
	}
	var targets []string
	if st.Protocols.Hysteria2.CertRef == tag {
		targets = append(targets, "hysteria2")
	}
	if st.Protocols.AnyTLS.CertRef == tag {
		targets = append(targets, "anytls")
	}
	if st.Protocols.TUICv5.CertRef == tag {
		targets = append(targets, "tuic_v5")
	}
	if st.Protocols.VMessWS.CertRef == tag {
		targets = append(targets, "vmess_ws")
	}
	if st.Protocols.Naive.CertRef == tag {
		targets = append(targets, "naive")
	}
	if st.Protocols.VLESSHTTPUpgradeECH.CertRef == tag {
		targets = append(targets, "vless_httpupgrade_ech")
	}
	if tag == SelfSignedRef && (st.Subscription.Server.TLSMode == "self_signed" || (st.Subscription.Server.TLSMode == "cert_ref" && st.Subscription.Server.CertRef == tag)) {
		targets = append(targets, "sub-server")
	} else if tag != SelfSignedRef && st.Subscription.Server.TLSMode == "cert_ref" && st.Subscription.Server.CertRef == tag {
		targets = append(targets, "sub-server")
	}
	return targets
}

// Bind 将指定 TLS 协议或 sub-server 绑定到已存在的证书引用；绑定 Hysteria2 时拦截 Ed25519。
func (m *Manager) Bind(st *state.State, target, tag string) error {
	if st == nil {
		return app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	tag = strings.TrimSpace(tag)
	normalizedTarget := strings.ToLower(strings.TrimSpace(target))

	resolved, err := m.ResolveCertRef(st, tag)
	if err != nil {
		return err
	}

	if normalizedTarget == "hysteria2" {
		if err := m.forbidEd25519Binding(st, resolved); err != nil {
			return err
		}
	}

	switch normalizedTarget {
	case "hysteria2":
		st.Protocols.Hysteria2.CertRef = tag
	case "anytls":
		st.Protocols.AnyTLS.CertRef = tag
	case "tuic_v5":
		st.Protocols.TUICv5.CertRef = tag
	case "vmess_ws":
		st.Protocols.VMessWS.CertRef = tag
	case "naive":
		st.Protocols.Naive.CertRef = tag
	case "vless_httpupgrade_ech":
		st.Protocols.VLESSHTTPUpgradeECH.CertRef = tag
	case "sub-server":
		if resolved.Kind == "provider" {
			return app.ValidationError("cert_sub_server_provider_unsupported", "sub-server 仅支持绑定 self_signed 或本地/托管证书（managed），不支持原生 provider", nil)
		}
		if resolved.Kind == "self_signed" {
			st.Subscription.Server.TLSMode = "self_signed"
			st.Subscription.Server.CertRef = SelfSignedRef
		} else {
			st.Subscription.Server.TLSMode = "cert_ref"
			st.Subscription.Server.CertRef = tag
		}
	default:
		return app.ValidationError("cert_bind_invalid_target", fmt.Sprintf("不支持绑定证书的目标 %q", target), nil)
	}
	return nil
}

// Remove 移除托管证书或原生 provider；若证书正被已启用的协议或 sub-server 使用且 force 为 false，则拦截删除。
func (m *Manager) Remove(st *state.State, tag string, force bool) error {
	if st == nil {
		return app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	tag = strings.TrimSpace(tag)
	if tag == SelfSignedRef {
		return app.ValidationError("cert_builtin_protected", "内置 self_signed 证书不允许删除", nil)
	}

	managedIdx := findManagedCertIndex(st, tag)
	providerIdx := findProviderIndex(st, tag)
	if managedIdx < 0 && providerIdx < 0 {
		return app.NotFoundError("cert_not_found", fmt.Sprintf("未找到证书 %q", tag), nil)
	}

	if active := m.enabledBoundTargets(st, tag); len(active) > 0 && !force {
		return app.ValidationError("cert_in_use", fmt.Sprintf("证书 %q 仍被启用中的目标绑定（%s），请先解绑或使用 force 删除", tag, strings.Join(active, ", ")), nil)
	}

	var removedManaged *state.ManagedCert
	if managedIdx >= 0 {
		mc := st.Certificates.Managed[managedIdx]
		removedManaged = &mc
		st.Certificates.Managed = append(st.Certificates.Managed[:managedIdx], st.Certificates.Managed[managedIdx+1:]...)
	}
	if providerIdx >= 0 {
		st.Certificates.Providers = append(st.Certificates.Providers[:providerIdx], st.Certificates.Providers[providerIdx+1:]...)
	}

	// 无论是否 force，始终清理所有协议（含未启用协议）中指向已移除证书的悬空引用。
	clearCertRef(st, tag)

	// 仅清理 copy 模式且严格位于托管目录内的证书文件与空目录，绝不删除 reference 模式外部文件。
	if removedManaged != nil && strings.ToLower(strings.TrimSpace(removedManaged.Mode)) != "reference" {
		m.cleanupManagedCertFiles(*removedManaged)
	}
	return nil
}

func (m *Manager) cleanupManagedCertFiles(mc state.ManagedCert) {
	managedDir := m.managedDir()
	var dirs []string
	for _, p := range []string{mc.CertPath, mc.KeyPath} {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if err := ensurePathsInsideDir(managedDir, trimmed); err != nil {
			continue
		}
		if err := os.Remove(trimmed); err == nil || errors.Is(err, os.ErrNotExist) {
			dirs = append(dirs, filepath.Dir(trimmed))
		}
	}
	for _, dir := range dirs {
		if err := ensurePathsInsideDir(managedDir, dir); err != nil {
			continue
		}
		_ = os.Remove(dir)
	}
}

// EnabledBoundTargets 返回引用指定证书 tag 且当前处于启用状态的目标列表。
func (m *Manager) EnabledBoundTargets(st *state.State, tag string) []string {
	return m.enabledBoundTargets(st, tag)
}

func (m *Manager) enabledBoundTargets(st *state.State, tag string) []string {
	if st == nil || tag == "" {
		return nil
	}
	var targets []string
	if st.Protocols.Hysteria2.Enabled && st.Protocols.Hysteria2.CertRef == tag {
		targets = append(targets, "hysteria2")
	}
	if st.Protocols.AnyTLS.Enabled && st.Protocols.AnyTLS.CertRef == tag {
		targets = append(targets, "anytls")
	}
	if st.Protocols.TUICv5.Enabled && st.Protocols.TUICv5.CertRef == tag {
		targets = append(targets, "tuic_v5")
	}
	if st.Protocols.VMessWS.Enabled && st.Protocols.VMessWS.TLS && st.Protocols.VMessWS.CertRef == tag {
		targets = append(targets, "vmess_ws")
	}
	if st.Protocols.Naive.Enabled && st.Protocols.Naive.CertRef == tag {
		targets = append(targets, "naive")
	}
	if st.Protocols.VLESSHTTPUpgradeECH.Enabled && st.Protocols.VLESSHTTPUpgradeECH.CertRef == tag {
		targets = append(targets, "vless_httpupgrade_ech")
	}
	if st.Subscription.Server.Enabled && ((tag == SelfSignedRef && st.Subscription.Server.TLSMode == "self_signed") || (st.Subscription.Server.TLSMode == "cert_ref" && st.Subscription.Server.CertRef == tag)) {
		targets = append(targets, "sub-server")
	}
	return targets
}

func (m *Manager) forbidEd25519Binding(st *state.State, resolved *ResolvedCert) error {
	if resolved.Kind == "provider" {
		if idx := findProviderIndex(st, resolved.ProviderTag); idx >= 0 {
			if strings.Contains(strings.ToLower(st.Certificates.Providers[idx].KeyType), "ed25519") {
				return app.ValidationError("cert_ed25519_forbidden", "Hysteria-2 严禁绑定 Ed25519 证书 provider", nil)
			}
		}
		return nil
	}
	if resolved.CertPath != "" && resolved.KeyPath != "" {
		info, _, _, err := ParseKeyPairFile(resolved.CertPath, resolved.KeyPath, m.now())
		if err != nil {
			// 解析失败时 fail-closed，避免将损坏或不可读的 Ed25519 证书放行到 Hysteria-2。
			return err
		}
		if IsEd25519(info) {
			return app.ValidationError("cert_ed25519_forbidden", "Hysteria-2 严禁绑定 Ed25519 证书（sing-box 1.14 默认 Chrome QUIC 拟态握手会失败）", nil)
		}
	}
	return nil
}

func (m *Manager) managedCertPaths(tag string) (certPath, keyPath string) {
	dir := filepath.Join(m.managedDir(), tag)
	return filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
}

func (m *Manager) existingNotAfter(mc *state.ManagedCert, now time.Time) time.Time {
	if mc == nil {
		return time.Time{}
	}
	if mc.NotAfter != "" {
		if t, err := time.Parse(time.RFC3339, mc.NotAfter); err == nil {
			return t.UTC()
		}
	}
	if mc.CertPath != "" && mc.KeyPath != "" {
		if info, _, _, err := ParseKeyPairFile(mc.CertPath, mc.KeyPath, now); err == nil {
			return info.NotAfter
		}
	}
	return time.Time{}
}

func resolveManagedDomain(certPEM []byte, dnsNames []string, isSelfSigned bool, explicitDomain string) (string, error) {
	domain := strings.TrimSpace(explicitDomain)
	if domain != "" {
		if err := VerifyCertPEMDomain(certPEM, domain); err != nil {
			return "", err
		}
		return domain, nil
	}
	derived := FirstNonWildcardDNSName(dnsNames)
	// 外部 CA 通配符证书缺少非通配符 SAN 时必须在导入期显式指定本机域名，禁止留空给渲染层猜测。
	if !isSelfSigned && derived == "" {
		return "", app.ValidationError("cert_domain_required", "通配符证书必须通过 --domain 指定本机绑定域名 (SNI)", nil)
	}
	return derived, nil
}

func validateManagedTag(st *state.State, tag string) error {
	tag = strings.TrimSpace(tag)
	if err := state.ValidateCertTag(tag); err != nil {
		if tag == "" {
			return app.ValidationError("cert_tag_empty", "证书 tag 不能为空", err)
		}
		if strings.EqualFold(tag, SelfSignedRef) {
			return app.ValidationError("cert_tag_reserved", "self_signed 为保留名称，不能用作托管证书 tag", err)
		}
		return app.ValidationError("cert_tag_invalid", err.Error(), err)
	}
	if findProviderIndex(st, tag) >= 0 {
		return app.ValidationError("cert_tag_conflict", fmt.Sprintf("证书 tag %q 与现有原生 provider 冲突", tag), nil)
	}
	return nil
}

func ensurePathsInsideDir(baseDir string, paths ...string) error {
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return app.ValidationError("cert_path_outside_managed", fmt.Sprintf("解析托管目录失败: %v", err), err)
	}
	baseReal, err := evalExistingPath(baseAbs)
	if err != nil {
		return app.ValidationError("cert_path_outside_managed", fmt.Sprintf("解析托管目录真实路径失败: %v", err), err)
	}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return app.ValidationError("cert_path_outside_managed", fmt.Sprintf("解析证书路径 %q 失败: %v", p, err), err)
		}
		realPath, err := evalExistingPath(abs)
		if err != nil {
			return app.ValidationError("cert_path_outside_managed", fmt.Sprintf("解析证书真实路径 %q 失败: %v", p, err), err)
		}
		rel, err := filepath.Rel(baseReal, realPath)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return app.ValidationError("cert_path_outside_managed", fmt.Sprintf("托管证书写入路径 %q 超出托管目录 %q", p, baseDir), nil)
		}
	}
	return nil
}

func evalExistingPath(p string) (string, error) {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved, nil
	}
	// 目标尚不存在时向上查找最近存在的祖先目录做符号链接解析，再拼回后缀。
	var suffix []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		}
	}
}

func findManagedCertIndex(st *state.State, tag string) int {
	for i := range st.Certificates.Managed {
		if st.Certificates.Managed[i].Tag == tag {
			return i
		}
	}
	return -1
}

func findManagedCert(st *state.State, tag string) *state.ManagedCert {
	if idx := findManagedCertIndex(st, tag); idx >= 0 {
		return &st.Certificates.Managed[idx]
	}
	return nil
}

func findProviderIndex(st *state.State, tag string) int {
	for i := range st.Certificates.Providers {
		if st.Certificates.Providers[i].Tag == tag {
			return i
		}
	}
	return -1
}

func upsertManagedCert(st *state.State, entry state.ManagedCert) {
	if idx := findManagedCertIndex(st, entry.Tag); idx >= 0 {
		st.Certificates.Managed[idx] = entry
		return
	}
	st.Certificates.Managed = append(st.Certificates.Managed, entry)
}

func clearCertRef(st *state.State, tag string) {
	if st.Protocols.Hysteria2.CertRef == tag {
		st.Protocols.Hysteria2.CertRef = ""
	}
	if st.Protocols.AnyTLS.CertRef == tag {
		st.Protocols.AnyTLS.CertRef = ""
	}
	if st.Protocols.TUICv5.CertRef == tag {
		st.Protocols.TUICv5.CertRef = ""
	}
	if st.Protocols.VMessWS.CertRef == tag {
		st.Protocols.VMessWS.CertRef = ""
	}
	if st.Protocols.Naive.CertRef == tag {
		st.Protocols.Naive.CertRef = ""
	}
	if st.Protocols.VLESSHTTPUpgradeECH.CertRef == tag {
		st.Protocols.VLESSHTTPUpgradeECH.CertRef = ""
	}
	if st.Subscription.Server.CertRef == tag {
		st.Subscription.Server.CertRef = ""
		if st.Subscription.Server.TLSMode == "cert_ref" {
			st.Subscription.Server.TLSMode = "none"
		}
	}
}
