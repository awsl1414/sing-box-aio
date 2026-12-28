package selfupdate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/core"
)

const (
	// DefaultRepo 是 sing-box-aio 官方 GitHub 仓库标识。
	DefaultRepo = "awsl1414/sing-box-aio"
	// DefaultAPIBaseURL 是 GitHub REST API 默认根地址。
	DefaultAPIBaseURL = "https://api.github.com"
	// MaxBinaryBytes 限制单次自更新下载的最大二进制体积（128 MiB），防止异常响应耗尽磁盘。
	MaxBinaryBytes int64 = 128 * 1024 * 1024

	maxChecksumBytes    int64 = 1 * 1024 * 1024
	maxAPIResponseBytes int64 = 16 * 1024 * 1024
	defaultHTTPTimeout        = 5 * time.Minute
	rollbackTimeout           = 30 * time.Second
	assetBinaryPrefix         = "sing-box-aio-linux-"
	checksumListName          = "SHA256SUMS"
)

var (
	verifyBinaryTimeout = 15 * time.Second

	sharedHTTPClientOnce sync.Once
	sharedHTTPClient     *http.Client
)

// CheckOptions 控制程序自更新检查行为。
type CheckOptions struct {
	Version           string
	IncludePrerelease bool
	Repo              string
}

// CheckResult 描述一次 GitHub Release 自更新检查结果。
type CheckResult struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	IsPrerelease    bool   `json:"is_prerelease"`
	AssetName       string `json:"asset_name"`
	DownloadURL     string `json:"download_url"`
	ChecksumURL     string `json:"checksum_url,omitempty"`
	ReleaseURL      string `json:"release_url,omitempty"`
	PublishedAt     string `json:"published_at,omitempty"`
	ReleaseNotes    string `json:"release_notes,omitempty"`
}

// UpdateOptions 控制程序自更新执行行为。
type UpdateOptions struct {
	Version           string
	Force             bool
	IncludePrerelease bool
	NoRestartSub      bool
	Repo              string
}

// UpdateResult 描述一次程序自更新执行结果。
type UpdateResult struct {
	PreviousVersion     string `json:"previous_version"`
	TargetVersion       string `json:"target_version"`
	Updated             bool   `json:"updated"`
	AlreadyUpToDate     bool   `json:"already_up_to_date"`
	BinaryPath          string `json:"binary_path"`
	AssetName           string `json:"asset_name"`
	SHA256              string `json:"sha256"`
	ChecksumVerified    bool   `json:"checksum_verified"`
	SubServiceWasActive bool   `json:"sub_service_was_active"`
	SubServiceRestarted bool   `json:"sub_service_restarted"`
	RolledBack          bool   `json:"rolled_back,omitempty"`
	ReleaseURL          string `json:"release_url,omitempty"`
	PublishedAt         string `json:"published_at,omitempty"`
	ReleaseNotes        string `json:"release_notes,omitempty"`
}

// Updater 封装 sing-box-aio 自身的版本检查、校验下载、原子替换与订阅服务联动回滚能力。
type Updater struct {
	Repo              string
	APIBaseURL        string
	CurrentVersion    string
	HTTPClient        *http.Client
	ExecPath          func() (string, error)
	GOOS              string
	GOARCH            string
	VerifyBinary      func(ctx context.Context, binPath, expectedTag string) error
	SubServiceActive  func(ctx context.Context) bool
	RestartSubService func(ctx context.Context) error
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Body        string        `json:"body"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func defaultHTTPClient() *http.Client {
	sharedHTTPClientOnce.Do(func() {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			tr := dt.Clone()
			tr.Proxy = http.ProxyFromEnvironment
			sharedHTTPClient = &http.Client{
				Transport: tr,
				Timeout:   defaultHTTPTimeout,
			}
			return
		}
		sharedHTTPClient = &http.Client{Timeout: defaultHTTPTimeout}
	})
	return sharedHTTPClient
}

func (u *Updater) httpClient() *http.Client {
	if u != nil && u.HTTPClient != nil {
		return u.HTTPClient
	}
	return defaultHTTPClient()
}

func (u *Updater) apiBaseURL() string {
	base := DefaultAPIBaseURL
	if u != nil && strings.TrimSpace(u.APIBaseURL) != "" {
		base = strings.TrimSpace(u.APIBaseURL)
	}
	return strings.TrimRight(base, "/")
}

func (u *Updater) resolveRepo(override string) (string, error) {
	repo := strings.TrimSpace(override)
	if repo == "" && u != nil {
		repo = strings.TrimSpace(u.Repo)
	}
	if repo == "" {
		repo = DefaultRepo
	}
	repo = strings.Trim(repo, "/")
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" ||
		strings.ContainsAny(repo, " \t\r\n?#") || parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return "", app.UsageError("self_update_invalid_repo", fmt.Sprintf("无效的 GitHub 仓库标识 %q（应为 owner/repo 格式）", repo), nil)
	}
	return repo, nil
}

func (u *Updater) currentVersion() string {
	if u != nil && strings.TrimSpace(u.CurrentVersion) != "" {
		return strings.TrimSpace(u.CurrentVersion)
	}
	return "dev"
}

func (u *Updater) resolvePlatform() (goos, goarch string, err error) {
	goos = runtime.GOOS
	goarch = runtime.GOARCH
	if u != nil {
		if strings.TrimSpace(u.GOOS) != "" {
			goos = strings.TrimSpace(u.GOOS)
		}
		if strings.TrimSpace(u.GOARCH) != "" {
			goarch = strings.TrimSpace(u.GOARCH)
		}
	}
	goos = strings.ToLower(goos)
	goarch = strings.ToLower(goarch)
	if goos != "linux" {
		return "", "", app.ValidationError(
			"self_update_unsupported_platform",
			fmt.Sprintf("当前系统 %s/%s 暂不支持原生自更新（仅支持 linux/amd64 与 linux/arm64）", goos, goarch),
			nil,
		)
	}
	switch goarch {
	case "amd64", "x86_64":
		return "linux", "amd64", nil
	case "arm64", "aarch64":
		return "linux", "arm64", nil
	default:
		return "", "", app.ValidationError(
			"self_update_unsupported_platform",
			fmt.Sprintf("当前架构 %s/%s 暂不支持原生自更新（仅支持 linux/amd64 与 linux/arm64）", goos, goarch),
			nil,
		)
	}
}

func normalizeTag(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "v") || strings.HasPrefix(trimmed, "V") {
		return "v" + trimmed[1:]
	}
	return "v" + trimmed
}

func (u *Updater) resolveExecutablePath() (string, error) {
	execFn := os.Executable
	if u != nil && u.ExecPath != nil {
		execFn = u.ExecPath
	}
	rawPath, err := execFn()
	if err != nil {
		return "", app.SystemError("self_update_exec_path_failed", fmt.Sprintf("定位当前程序路径失败: %v", err), err)
	}
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", app.SystemError("self_update_exec_path_failed", "定位当前程序路径为空", nil)
	}
	resolved, err := filepath.EvalSymlinks(rawPath)
	if err != nil {
		return "", app.SystemError("self_update_eval_symlink_failed", fmt.Sprintf("解析程序真实路径 %s 失败: %v", rawPath, err), err)
	}
	absPath, err := filepath.Abs(resolved)
	if err != nil {
		return "", app.SystemError("self_update_abs_path_failed", fmt.Sprintf("规范化程序路径 %s 失败: %v", resolved, err), err)
	}
	return absPath, nil
}

// Check 查询 GitHub Release 并对比当前版本，纯只读且无需 root 权限。
func (u *Updater) Check(ctx context.Context, opts CheckOptions) (*CheckResult, error) {
	res, _, err := u.check(ctx, opts)
	return res, err
}

func (u *Updater) check(ctx context.Context, opts CheckOptions) (*CheckResult, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	_, arch, err := u.resolvePlatform()
	if err != nil {
		return nil, "", err
	}
	repo, err := u.resolveRepo(opts.Repo)
	if err != nil {
		return nil, "", err
	}

	assetName := assetBinaryPrefix + arch
	targetTag := normalizeTag(opts.Version)

	var rel *githubRelease
	switch {
	case targetTag != "":
		rel, err = u.fetchReleaseByTag(ctx, repo, targetTag)
	case opts.IncludePrerelease:
		rel, err = u.fetchHighestRelease(ctx, repo, assetName)
	default:
		rel, err = u.fetchLatestRelease(ctx, repo)
	}
	if err != nil {
		return nil, "", err
	}
	if rel.Draft {
		return nil, "", app.NotFoundError("self_update_release_not_found", fmt.Sprintf("版本 %s 仍为草稿，不可用于更新", rel.TagName), nil)
	}

	latestVer, err := core.ParseVersion(rel.TagName)
	if err != nil {
		return nil, "", app.ValidationError("self_update_version_invalid", fmt.Sprintf("无法解析远端版本号 %q: %v", rel.TagName, err), err)
	}

	binAsset, ok := findAssetByName(rel.Assets, assetName)
	if !ok || strings.TrimSpace(binAsset.BrowserDownloadURL) == "" {
		return nil, "", app.NotFoundError("self_update_asset_not_found", fmt.Sprintf("版本 %s 未包含适用于当前架构的资产 %s", rel.TagName, assetName), nil)
	}

	checksumURL := ""
	checksumAssetName := ""
	if csAsset, ok := findChecksumAsset(rel.Assets, assetName); ok {
		checksumURL = strings.TrimSpace(csAsset.BrowserDownloadURL)
		checksumAssetName = csAsset.Name
	}

	curStr := u.currentVersion()
	updateAvailable := isUpdateAvailable(curStr, latestVer)

	return &CheckResult{
		CurrentVersion:  curStr,
		LatestVersion:   rel.TagName,
		UpdateAvailable: updateAvailable,
		IsPrerelease:    rel.Prerelease,
		AssetName:       binAsset.Name,
		DownloadURL:     binAsset.BrowserDownloadURL,
		ChecksumURL:     checksumURL,
		ReleaseURL:      rel.HTMLURL,
		PublishedAt:     rel.PublishedAt,
		ReleaseNotes:    rel.Body,
	}, checksumAssetName, nil
}

// isUpdateAvailable 复用 core.ParseVersion 判定远端版本是否高于当前版本；开发或非法版本默认可更新。
func isUpdateAvailable(currentRaw string, latestVer core.SemVer) bool {
	curVer, err := core.ParseVersion(currentRaw)
	if err != nil {
		return true
	}
	return latestVer.Compare(curVer) > 0
}

// Apply 执行权限预检、版本检查、同目录校验下载、切换前自检、原子替换与订阅服务联动回滚。
func (u *Updater) Apply(ctx context.Context, opts UpdateOptions) (*UpdateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, _, err := u.resolvePlatform(); err != nil {
		return nil, err
	}

	targetPath, err := u.resolveExecutablePath()
	if err != nil {
		return nil, err
	}
	targetDir := filepath.Dir(targetPath)

	// 零下载前预检目标目录可写性，避免非 root 或只读挂载下白耗流量后失败。
	if err := probeDirWritable(targetDir); err != nil {
		return nil, err
	}

	checkRes, checksumAssetName, err := u.check(ctx, CheckOptions{
		Version:           opts.Version,
		IncludePrerelease: opts.IncludePrerelease,
		Repo:              opts.Repo,
	})
	if err != nil {
		return nil, err
	}

	res := &UpdateResult{
		PreviousVersion: checkRes.CurrentVersion,
		TargetVersion:   checkRes.LatestVersion,
		BinaryPath:      targetPath,
		AssetName:       checkRes.AssetName,
		ReleaseURL:      checkRes.ReleaseURL,
		PublishedAt:     checkRes.PublishedAt,
		ReleaseNotes:    checkRes.ReleaseNotes,
	}

	if !opts.Force && !checkRes.UpdateAvailable && strings.TrimSpace(opts.Version) == "" {
		res.AlreadyUpToDate = true
		return res, nil
	}

	if strings.TrimSpace(checkRes.ChecksumURL) == "" {
		return nil, app.ValidationError(
			"self_update_checksum_missing",
			fmt.Sprintf("版本 %s 缺少校验和资产（%s.sha256 或 %s），已拒绝覆盖现有程序", checkRes.LatestVersion, checkRes.AssetName, checksumListName),
			nil,
		)
	}

	allowBareHash := checksumAssetName == checkRes.AssetName+".sha256"
	expectedSHA, err := u.fetchExpectedSHA256(ctx, checkRes.ChecksumURL, checkRes.AssetName, allowBareHash)
	if err != nil {
		return nil, err
	}

	stagedPath, actualSHA, err := u.downloadBinaryToDir(ctx, targetDir, checkRes.DownloadURL)
	if err != nil {
		return nil, err
	}
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	if subtle.ConstantTimeCompare([]byte(strings.ToLower(actualSHA)), []byte(strings.ToLower(expectedSHA))) != 1 {
		return nil, app.ValidationError(
			"self_update_checksum_mismatch",
			fmt.Sprintf("SHA-256 校验失败（期望 %s，实际 %s），已清理临时文件且未修改现有程序", expectedSHA, actualSHA),
			nil,
		)
	}
	res.SHA256 = actualSHA
	res.ChecksumVerified = true

	if err := os.Chmod(stagedPath, 0o755); err != nil {
		return nil, app.SystemError("self_update_chmod_failed", fmt.Sprintf("设置新程序可执行权限失败: %v", err), err)
	}

	verifyFn := defaultVerifyBinary
	if u != nil && u.VerifyBinary != nil {
		verifyFn = u.VerifyBinary
	}
	if err := verifyFn(ctx, stagedPath, checkRes.LatestVersion); err != nil {
		return nil, app.ValidationError(
			"self_update_verify_failed",
			fmt.Sprintf("新版本二进制切换前自检失败，已清理临时文件且未修改现有程序: %v", err),
			err,
		)
	}

	backupPath := filepath.Join(targetDir, fmt.Sprintf("sing-box-aio.bak.%d", os.Getpid()))
	_ = os.Remove(backupPath)
	if err := backupBinary(targetPath, backupPath); err != nil {
		return nil, translateWriteError(targetDir, "备份现有程序失败", err)
	}
	if err := os.Rename(stagedPath, targetPath); err != nil {
		_ = os.Remove(backupPath)
		return nil, translateWriteError(targetDir, "原子替换新程序失败（原程序未受影响）", err)
	}
	cleanupStaged = false

	// 订阅服务处于运行中时联动重启；重启失败立即回滚旧版二进制并尝试拉起旧版订阅服务。
	if !opts.NoRestartSub && u != nil && u.SubServiceActive != nil && u.SubServiceActive(ctx) {
		res.SubServiceWasActive = true
		if u.RestartSubService != nil {
			if restartErr := u.RestartSubService(ctx); restartErr != nil {
				rbErr := os.Rename(backupPath, targetPath)
				var rrErr error
				if rbErr == nil {
					rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
					defer cancel()
					rrErr = u.RestartSubService(rbCtx)
				}
				res.RolledBack = rbErr == nil
				detail := buildRollbackErrorMessage(restartErr, backupPath, rbErr, rrErr)
				return res, app.SystemError("self_update_restart_failed_rolled_back", detail, restartErr)
			}
			res.SubServiceRestarted = true
		}
	}

	_ = os.Remove(backupPath)
	res.Updated = true
	return res, nil
}

func backupBinary(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	} else if !isLinkFallbackError(err) {
		return err
	}
	return copyFileWithMode(src, dst)
}

func isLinkFallbackError(err error) bool {
	return errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.ENOTSUP)
}

func copyFileWithMode(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func buildRollbackErrorMessage(restartErr error, backupPath string, rbErr, rrErr error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "新版本替换后重启 sing-box-aio-sub 失败: %v", restartErr)
	if rbErr != nil {
		fmt.Fprintf(&b, "；自动回滚旧版二进制失败（备份保留在 %s）: %v", backupPath, rbErr)
		return b.String()
	}
	b.WriteString("；已自动回滚至旧版二进制")
	if rrErr != nil {
		fmt.Fprintf(&b, "，但尝试重新启动旧版 sing-box-aio-sub 失败: %v", rrErr)
	} else {
		b.WriteString("并已重新启动旧版 sing-box-aio-sub")
	}
	return b.String()
}

func probeDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".sbaio-perm-probe-*")
	if err != nil {
		if app.IsPermissionError(err) || errors.Is(err, syscall.EROFS) {
			return app.PermissionError(
				"self_update_permission_denied",
				fmt.Sprintf("无权写入程序目录 %s（请使用 sudo 或检查目录挂载权限）: %v", dir, err),
				err,
			)
		}
		return app.SystemError("self_update_dir_probe_failed", fmt.Sprintf("检查程序目录 %s 可写性失败: %v", dir, err), err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func translateWriteError(dir, action string, err error) error {
	if app.IsPermissionError(err) || errors.Is(err, syscall.EROFS) {
		return app.PermissionError(
			"self_update_permission_denied",
			fmt.Sprintf("%s：无权写入目录 %s: %v", action, dir, err),
			err,
		)
	}
	return app.SystemError("self_update_replace_failed", fmt.Sprintf("%s: %v", action, err), err)
}

func (u *Updater) fetchLatestRelease(ctx context.Context, repo string) (*githubRelease, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", u.apiBaseURL(), repo)
	var rel githubRelease
	if err := u.getJSON(ctx, endpoint, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func (u *Updater) fetchReleaseByTag(ctx context.Context, repo, tag string) (*githubRelease, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", u.apiBaseURL(), repo, url.PathEscape(tag))
	var rel githubRelease
	if err := u.getJSON(ctx, endpoint, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func (u *Updater) fetchHighestRelease(ctx context.Context, repo, assetName string) (*githubRelease, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases", u.apiBaseURL(), repo)
	var releases []githubRelease
	if err := u.getJSON(ctx, endpoint, &releases); err != nil {
		return nil, err
	}
	var (
		best    *githubRelease
		bestVer core.SemVer
	)
	for i := range releases {
		rel := &releases[i]
		if rel.Draft {
			continue
		}
		ver, err := core.ParseVersion(rel.TagName)
		if err != nil {
			continue
		}
		if _, ok := findAssetByName(rel.Assets, assetName); !ok {
			continue
		}
		if best == nil || ver.Compare(bestVer) > 0 {
			best = rel
			bestVer = ver
		}
	}
	if best == nil {
		return nil, app.NotFoundError("self_update_release_not_found", fmt.Sprintf("仓库 %s 未找到包含资产 %s 的可用发布版本", repo, assetName), nil)
	}
	return best, nil
}

func (u *Updater) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return app.SystemError("self_update_request_failed", fmt.Sprintf("构建版本检查请求失败: %v", err), err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "sing-box-aio/"+u.currentVersion())

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return app.SystemError("self_update_fetch_failed", fmt.Sprintf("请求 GitHub Release 失败（若网络受限请设置 http_proxy/https_proxy）: %v", err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return app.NotFoundError("self_update_release_not_found", fmt.Sprintf("未找到对应的 GitHub Release 资源（%s）", rawURL), nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return app.SystemError("self_update_fetch_failed", fmt.Sprintf("GitHub API 返回异常状态 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes+1))
	if err != nil {
		return app.SystemError("self_update_read_failed", fmt.Sprintf("读取 GitHub API 响应失败: %v", err), err)
	}
	if int64(len(data)) > maxAPIResponseBytes {
		return app.ValidationError("self_update_response_too_large", "GitHub API 响应体积超出安全上限", nil)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return app.SystemError("self_update_decode_failed", fmt.Sprintf("解析 GitHub Release 响应失败: %v", err), err)
	}
	return nil
}

func (u *Updater) downloadBinaryToDir(ctx context.Context, dir, rawURL string) (stagedPath, sha256Hex string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", app.SystemError("self_update_download_failed", fmt.Sprintf("构建下载请求失败: %v", err), err)
	}
	req.Header.Set("User-Agent", "sing-box-aio/"+u.currentVersion())

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return "", "", app.SystemError("self_update_download_failed", fmt.Sprintf("下载新版本二进制失败: %v", err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", app.SystemError("self_update_download_failed", fmt.Sprintf("下载新版本返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}

	tmp, err := os.CreateTemp(dir, ".sing-box-aio-update-*.tmp")
	if err != nil {
		return "", "", translateWriteError(dir, "创建同目录临时文件失败", err)
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, MaxBinaryBytes+1))
	if err != nil {
		_ = tmp.Close()
		return "", "", app.SystemError("self_update_download_failed", fmt.Sprintf("写入临时二进制失败: %v", err), err)
	}
	if written > MaxBinaryBytes {
		_ = tmp.Close()
		return "", "", app.ValidationError("self_update_binary_too_large", fmt.Sprintf("下载的二进制体积超出上限（%d MiB）", MaxBinaryBytes/(1024*1024)), nil)
	}
	if written == 0 {
		_ = tmp.Close()
		return "", "", app.ValidationError("self_update_binary_empty", "下载的二进制文件为空", nil)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", "", app.SystemError("self_update_sync_failed", fmt.Sprintf("刷盘临时二进制失败: %v", err), err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", app.SystemError("self_update_close_failed", fmt.Sprintf("关闭临时二进制失败: %v", err), err)
	}
	keep = true
	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (u *Updater) fetchExpectedSHA256(ctx context.Context, rawURL, assetName string, allowBareHash bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", app.SystemError("self_update_checksum_fetch_failed", fmt.Sprintf("构建校验和请求失败: %v", err), err)
	}
	req.Header.Set("User-Agent", "sing-box-aio/"+u.currentVersion())

	resp, err := u.httpClient().Do(req)
	if err != nil {
		return "", app.SystemError("self_update_checksum_fetch_failed", fmt.Sprintf("下载 SHA-256 校验和文件失败: %v", err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", app.SystemError("self_update_checksum_fetch_failed", fmt.Sprintf("校验和文件返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBytes+1))
	if err != nil {
		return "", app.SystemError("self_update_checksum_read_failed", fmt.Sprintf("读取校验和文件失败: %v", err), err)
	}
	if int64(len(data)) > maxChecksumBytes {
		return "", app.ValidationError("self_update_checksum_too_large", "校验和文件体积超出安全上限", nil)
	}
	return parseExpectedSHA256(string(data), assetName, allowBareHash)
}

func findAssetByName(assets []githubAsset, target string) (githubAsset, bool) {
	for _, a := range assets {
		if a.Name == target {
			return a, true
		}
	}
	return githubAsset{}, false
}

// findChecksumAsset 优先匹配 `<asset>.sha256`，缺失时回退到 `SHA256SUMS`（与 release.yml 产出完全一致）。
func findChecksumAsset(assets []githubAsset, assetName string) (githubAsset, bool) {
	if a, ok := findAssetByName(assets, assetName+".sha256"); ok {
		return a, true
	}
	if a, ok := findAssetByName(assets, checksumListName); ok {
		return a, true
	}
	return githubAsset{}, false
}

func parseExpectedSHA256(content, assetName string, allowBareHash bool) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), int(maxChecksumBytes))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) == 1 {
			if allowBareHash && isHexSHA256(fields[0]) {
				return strings.ToLower(fields[0]), nil
			}
			continue
		}
		if isHexSHA256(fields[0]) {
			candidate := strings.TrimPrefix(fields[1], "*")
			if path.Base(candidate) == assetName {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", app.ValidationError("self_update_checksum_read_failed", fmt.Sprintf("读取校验和清单失败: %v", err), err)
	}
	return "", app.ValidationError("self_update_checksum_missing", fmt.Sprintf("校验和清单中未找到 %s 对应的 SHA-256 记录", assetName), nil)
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func defaultVerifyBinary(ctx context.Context, binPath, expectedTag string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	verifyCtx, cancel := context.WithTimeout(ctx, verifyBinaryTimeout)
	defer cancel()
	cmd := exec.CommandContext(verifyCtx, binPath, "version", "--json")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("执行 version --json 超时（超过 %s）: %w", verifyBinaryTimeout, verifyCtx.Err())
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return fmt.Errorf("执行 version --json 失败: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return fmt.Errorf("执行 version --json 失败: %w", err)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return fmt.Errorf("解析 version --json 输出失败: %w", err)
	}
	if !env.OK {
		return errors.New("version --json 返回 ok=false")
	}
	actualVer := strings.TrimSpace(env.Data.Version)
	if actualVer == "" {
		return errors.New("version --json 缺少 data.version 字段")
	}
	if !versionsMatch(actualVer, expectedTag) {
		return fmt.Errorf("自检版本号不匹配（期望 %s，实际 %s）", expectedTag, actualVer)
	}
	return nil
}

func versionsMatch(actual, expected string) bool {
	a, aErr := core.ParseVersion(actual)
	e, eErr := core.ParseVersion(expected)
	if aErr == nil && eErr == nil {
		return a.Compare(e) == 0
	}
	return strings.EqualFold(
		strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(actual), "v"), "V"),
		strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(expected), "v"), "V"),
	)
}
