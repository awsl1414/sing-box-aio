package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// StatusUpdated 表示规则集文件已下载并原子替换。
	StatusUpdated = "updated"
	// StatusNotModified 表示规则集命中 ETag 或内容 SHA-256 未变化而跳过。
	StatusNotModified = "not_modified"
	// StatusFailed 表示规则集同步失败（旧缓存已保留）。
	StatusFailed = "failed"

	defaultSyncConcurrency = 4
	defaultSyncTimeout     = 30 * time.Second
	maxRulesetBytes        = 64 << 20 // 64 MiB 安全上限，防止异常响应耗尽内存。
)

// SyncOptions 控制规则集本地缓存同步行为。
type SyncOptions struct {
	HTTPClient  *http.Client
	CacheDir    string
	Tags        []string
	Formats     []string
	Concurrency int
	Force       bool
	Now         func() time.Time
}

// FileMeta 为规则集缓存对应的附属元数据（<tag>.<ext>.meta.json）。
type FileMeta struct {
	Tag       string `json:"tag"`
	Format    string `json:"format"`
	URL       string `json:"url"`
	ETag      string `json:"etag,omitempty"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updated_at"`
}

// SyncItemResult 描述单个规则集文件的同步结果。
type SyncItemResult struct {
	Tag    string `json:"tag"`
	Format string `json:"format"`
	URL    string `json:"url"`
	Path   string `json:"path"`
	Status string `json:"status"`
	ETag   string `json:"etag,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Error  string `json:"error,omitempty"`
}

// SyncReport 汇总一次 SyncRulesets 调用的结果。
type SyncReport struct {
	CacheDir    string           `json:"cache_dir"`
	Total       int              `json:"total"`
	Updated     int              `json:"updated"`
	NotModified int              `json:"not_modified"`
	Failed      int              `json:"failed"`
	Items       []SyncItemResult `json:"items"`
}

// LocalSRSPath 返回指定逻辑规则集在本地缓存目录中的 .srs 文件路径。
func LocalSRSPath(cacheDir, tag string) string {
	return filepath.Join(cacheDir, tag+"."+FormatSRS)
}

// LocalMRSPath 返回指定逻辑规则集在本地缓存目录中的 .mrs 文件路径。
func LocalMRSPath(cacheDir, tag string) string {
	return filepath.Join(cacheDir, tag+"."+FormatMRS)
}

// LocalMetaPath 返回指定规则集缓存对应的附属元数据路径。
func LocalMetaPath(cacheDir, tag, ext string) string {
	return filepath.Join(cacheDir, tag+"."+normalizeExt(ext)+".meta.json")
}

// HasLocalCache 判断本地缓存目录中是否存在非空的指定规则集文件。
func HasLocalCache(cacheDir, tag, ext string) bool {
	if strings.TrimSpace(cacheDir) == "" {
		return false
	}
	if err := ValidateRulesetTag(tag); err != nil {
		return false
	}
	normExt := normalizeExt(ext)
	var p string
	switch normExt {
	case FormatSRS:
		p = LocalSRSPath(cacheDir, tag)
	case FormatMRS:
		p = LocalMRSPath(cacheDir, tag)
	default:
		return false
	}
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Size() > 0
}

func normalizeExt(ext string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
}

type syncJob struct {
	idx    int
	tag    string
	format string
	url    string
	dest   string
	meta   string
}

// SyncRulesets 同步所需 .srs 与 .mrs 文件到本地缓存目录。
// 单项失败不会阻断其余文件，且不会覆盖或破坏既有的本地缓存。
func SyncRulesets(ctx context.Context, st *state.State, opts SyncOptions) (*SyncReport, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: state is nil", ErrInvalidRuleset)
	}

	cacheDir := strings.TrimSpace(opts.CacheDir)
	if cacheDir == "" {
		cacheDir = strings.TrimSpace(st.Routing.Ruleset.CacheDir)
	}
	if cacheDir == "" {
		cacheDir = DefaultCacheDir
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, fmt.Errorf("create ruleset cache dir %q: %w", cacheDir, err)
	}

	rawTags := opts.Tags
	if len(rawTags) == 0 {
		rawTags = RequiredLogicalSets(st)
	}
	tags := make([]string, 0, len(rawTags))
	seenTags := make(map[string]struct{}, len(rawTags))
	for _, rawTag := range rawTags {
		t := strings.TrimSpace(rawTag)
		if t == "" {
			continue
		}
		if _, dup := seenTags[t]; dup {
			continue
		}
		seenTags[t] = struct{}{}
		tags = append(tags, t)
	}

	formats := opts.Formats
	if len(formats) == 0 {
		formats = []string{FormatSRS, FormatMRS}
	}
	normFormats := make([]string, 0, len(formats))
	seenFormats := make(map[string]struct{}, len(formats))
	for _, f := range formats {
		nf := normalizeExt(f)
		if nf != FormatSRS && nf != FormatMRS {
			return nil, fmt.Errorf("%w: unsupported ruleset format %q", ErrInvalidRuleset, f)
		}
		if _, dup := seenFormats[nf]; dup {
			continue
		}
		seenFormats[nf] = struct{}{}
		normFormats = append(normFormats, nf)
	}

	// 本机同步上游时若 mirror 为 self-hosted，改用 GitHub 源避免请求自身 /rules/<token>/ 造成死循环。
	syncCfg := st.Routing.Ruleset
	if normalizeMirror(syncCfg.Mirror) == MirrorSelfHosted {
		syncCfg.Mirror = MirrorGitHub
	}

	jobs := make([]syncJob, 0, len(tags)*len(normFormats))
	for _, rawTag := range tags {
		tag := strings.TrimSpace(rawTag)
		resolved, err := ResolveRuleset(tag, syncCfg, "", "")
		if err != nil {
			return nil, err
		}
		for _, f := range normFormats {
			j := syncJob{
				idx:    len(jobs),
				tag:    tag,
				format: f,
				meta:   LocalMetaPath(cacheDir, tag, f),
			}
			if f == FormatSRS {
				j.url = resolved.SRSURL
				j.dest = LocalSRSPath(cacheDir, tag)
			} else {
				j.url = resolved.MRSURL
				j.dest = LocalMRSPath(cacheDir, tag)
			}
			jobs = append(jobs, j)
		}
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultSyncTimeout}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = defaultSyncConcurrency
	}
	if concurrency > len(jobs) && len(jobs) > 0 {
		concurrency = len(jobs)
	}

	results := make([]SyncItemResult, len(jobs))
	if len(jobs) > 0 {
		jobCh := make(chan syncJob, len(jobs))
		for _, j := range jobs {
			jobCh <- j
		}
		close(jobCh)

		var wg sync.WaitGroup
		wg.Add(concurrency)
		for range concurrency {
			go func() {
				defer wg.Done()
				for j := range jobCh {
					results[j.idx] = syncOne(ctx, client, cacheDir, j, opts.Force, nowFn)
				}
			}()
		}
		wg.Wait()
	}

	report := &SyncReport{
		CacheDir: cacheDir,
		Total:    len(results),
		Items:    results,
	}
	var errs []error
	for _, item := range results {
		switch item.Status {
		case StatusUpdated:
			report.Updated++
		case StatusNotModified:
			report.NotModified++
		case StatusFailed:
			report.Failed++
			errs = append(errs, fmt.Errorf("%s.%s: %s", item.Tag, item.Format, item.Error))
		}
	}
	if len(errs) > 0 {
		return report, fmt.Errorf("sync rulesets: %d of %d failed: %w", report.Failed, report.Total, errors.Join(errs...))
	}
	return report, nil
}

func syncOne(ctx context.Context, client *http.Client, cacheDir string, job syncJob, force bool, nowFn func() time.Time) SyncItemResult {
	res := SyncItemResult{
		Tag:    job.tag,
		Format: job.format,
		URL:    job.url,
		Path:   job.dest,
	}

	hasLocal := HasLocalCache(cacheDir, job.tag, job.format)
	prevMeta, hasMeta := readFileMeta(job.meta)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.url, nil)
	if err != nil {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("build request: %v", err)
		return res
	}
	if !force && hasLocal && hasMeta && prevMeta.URL == job.url && prevMeta.ETag != "" {
		req.Header.Set("If-None-Match", prevMeta.ETag)
	}

	resp, err := client.Do(req)
	if err != nil {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("http get: %v", err)
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		res.Status = StatusNotModified
		if hasMeta {
			res.ETag = prevMeta.ETag
			res.SHA256 = prevMeta.SHA256
			res.Size = prevMeta.Size
		}
		return res
	}

	if resp.StatusCode != http.StatusOK {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("unexpected status %d", resp.StatusCode)
		return res
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRulesetBytes+1))
	if err != nil {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("read body: %v", err)
		return res
	}
	if len(data) == 0 {
		res.Status = StatusFailed
		res.Error = "empty response body"
		return res
	}
	if len(data) > maxRulesetBytes {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("response exceeds max size %d bytes", maxRulesetBytes)
		return res
	}

	sum := sha256.Sum256(data)
	sumHex := hex.EncodeToString(sum[:])
	etag := strings.TrimSpace(resp.Header.Get("ETag"))

	if !force && hasLocal && hasMeta && prevMeta.URL == job.url && prevMeta.SHA256 == sumHex {
		effectiveETag := etag
		if effectiveETag == "" {
			effectiveETag = prevMeta.ETag
		}
		if etag != "" && etag != prevMeta.ETag {
			prevMeta.ETag = etag
			prevMeta.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
			_ = writeFileAtomic(job.meta, mustMarshalJSON(prevMeta), 0o644)
		}
		res.Status = StatusNotModified
		res.ETag = effectiveETag
		res.SHA256 = sumHex
		res.Size = int64(len(data))
		return res
	}

	if err := writeFileAtomic(job.dest, data, 0o644); err != nil {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("write cache file: %v", err)
		return res
	}

	meta := FileMeta{
		Tag:       job.tag,
		Format:    job.format,
		URL:       job.url,
		ETag:      etag,
		SHA256:    sumHex,
		Size:      int64(len(data)),
		UpdatedAt: nowFn().UTC().Format(time.RFC3339),
	}
	if err := writeFileAtomic(job.meta, mustMarshalJSON(meta), 0o644); err != nil {
		res.Status = StatusFailed
		res.Error = fmt.Sprintf("write metadata file: %v", err)
		return res
	}

	res.Status = StatusUpdated
	res.ETag = etag
	res.SHA256 = sumHex
	res.Size = int64(len(data))
	return res
}

func readFileMeta(path string) (FileMeta, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return FileMeta{}, false
	}
	var meta FileMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return FileMeta{}, false
	}
	return meta, true
}

func mustMarshalJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return []byte("{}")
	}
	return append(b, '\n')
}

func writeFileAtomic(dest string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dest)
	base := filepath.Base(dest)
	tmp, err := os.CreateTemp(dir, "."+base+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
