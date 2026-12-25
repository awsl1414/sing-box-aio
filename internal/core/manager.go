package core

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	// DefaultBinaryPath 是 sing-box 内核二进制的默认安装路径。
	DefaultBinaryPath = "/usr/local/bin/sing-box"

	// DefaultReleasesURL 是 SagerNet/sing-box 官方 GitHub Releases API 地址。
	DefaultReleasesURL = "https://api.github.com/repos/SagerNet/sing-box/releases"

	// maxExtractedBinaryBytes 限制解压后单个二进制的大小，防止畸形压缩包耗尽磁盘。
	maxExtractedBinaryBytes = 256 * 1024 * 1024
)

// MinVersion 定义 sing-box-aio 支持的最低内核版本（1.14.0）。
var MinVersion = SemVer{Major: 1, Minor: 14, Patch: 0}

var semverPattern = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?`)

// SemVer 表示语义化版本号。
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease string
	Raw        string
}

// String 返回规范化版本字符串（不含前导 v）。
func (v SemVer) String() string {
	base := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.PreRelease != "" {
		return base + "-" + v.PreRelease
	}
	return base
}

// AtLeast 判断当前版本是否大于等于目标最低版本。
func (v SemVer) AtLeast(min SemVer) bool {
	return v.Compare(min) >= 0
}

// Compare 按 SemVer 2.0.0 规则比较两个版本，返回 -1、0 或 1。
func (v SemVer) Compare(other SemVer) int {
	if v.Major != other.Major {
		return cmpInt(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpInt(v.Minor, other.Minor)
	}
	if v.Patch != other.Patch {
		return cmpInt(v.Patch, other.Patch)
	}
	if v.PreRelease == other.PreRelease {
		return 0
	}
	if v.PreRelease == "" {
		return 1
	}
	if other.PreRelease == "" {
		return -1
	}
	aParts := strings.Split(v.PreRelease, ".")
	bParts := strings.Split(other.PreRelease, ".")
	for i := 0; i < len(aParts) && i < len(bParts); i++ {
		if aParts[i] == bParts[i] {
			continue
		}
		aNum, aErr := strconv.Atoi(aParts[i])
		bNum, bErr := strconv.Atoi(bParts[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmpInt(aNum, bNum)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			if aParts[i] < bParts[i] {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(aParts), len(bParts))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// ParseVersion 从 `sing-box version` 输出或 tag 字符串中提取语义化版本号。
func ParseVersion(raw string) (SemVer, error) {
	firstLine := strings.TrimSpace(raw)
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = strings.TrimSpace(firstLine[:idx])
	}
	m := semverPattern.FindStringSubmatch(firstLine)
	if len(m) < 4 {
		return SemVer{}, app.ValidationError("core_version_invalid", fmt.Sprintf("unable to parse sing-box version from %q", firstLine), nil)
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return SemVer{}, app.ValidationError("core_version_invalid", fmt.Sprintf("invalid major version %q", m[1]), err)
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return SemVer{}, app.ValidationError("core_version_invalid", fmt.Sprintf("invalid minor version %q", m[2]), err)
	}
	patch, err := strconv.Atoi(m[3])
	if err != nil {
		return SemVer{}, app.ValidationError("core_version_invalid", fmt.Sprintf("invalid patch version %q", m[3]), err)
	}
	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		PreRelease: m[4],
		Raw:        strings.TrimSpace(raw),
	}, nil
}

// CommandRunner 抽象外部命令执行，便于离线单元测试注入 fake 实现。
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

type execCommandRunner struct{}

func (execCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// Manager 封装 sing-box 内核探测、安装升级、零弃用校验与纯 Go 凭据生成。
type Manager struct {
	BinaryPath      string
	HTTPClient      *http.Client
	ReleasesBaseURL string
	GOOS            string
	GOARCH          string
	Runner          CommandRunner
}

// NewManager 构造带默认配置的内核管理器。
func NewManager(binaryPath string) *Manager {
	if strings.TrimSpace(binaryPath) == "" {
		binaryPath = DefaultBinaryPath
	}
	return &Manager{
		BinaryPath:      binaryPath,
		HTTPClient:      &http.Client{Timeout: 2 * time.Minute},
		ReleasesBaseURL: DefaultReleasesURL,
		GOOS:            "linux",
		GOARCH:          runtime.GOARCH,
		Runner:          execCommandRunner{},
	}
}

func (m *Manager) binaryPath() string {
	if strings.TrimSpace(m.BinaryPath) == "" {
		return DefaultBinaryPath
	}
	return m.BinaryPath
}

func (m *Manager) httpClient() *http.Client {
	if m.HTTPClient == nil {
		return &http.Client{Timeout: 2 * time.Minute}
	}
	return m.HTTPClient
}

func (m *Manager) releasesBaseURL() string {
	base := strings.TrimSpace(m.ReleasesBaseURL)
	if base == "" {
		return DefaultReleasesURL
	}
	return strings.TrimRight(base, "/")
}

func (m *Manager) targetOS() string {
	if strings.TrimSpace(m.GOOS) == "" {
		return "linux"
	}
	return m.GOOS
}

func (m *Manager) targetArch(override string) (string, error) {
	arch := strings.TrimSpace(override)
	if arch == "" {
		arch = strings.TrimSpace(m.GOARCH)
	}
	if arch == "" {
		arch = runtime.GOARCH
	}
	switch arch {
	case "amd64", "x86_64":
		return "amd64", nil
	case "arm64", "aarch64":
		return "arm64", nil
	default:
		return "", app.ValidationError("core_arch_unsupported", fmt.Sprintf("unsupported architecture %q (supported: amd64, arm64)", arch), nil)
	}
}

func (m *Manager) runner() CommandRunner {
	if m.Runner == nil {
		return execCommandRunner{}
	}
	return m.Runner
}

// Version 探测已安装的 sing-box 版本，并强制校验 >= 1.14.0。
func (m *Manager) Version(ctx context.Context) (SemVer, error) {
	stdout, stderr, err := m.runner().Run(ctx, m.binaryPath(), "version")
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout))
		}
		if msg != "" {
			return SemVer{}, app.SystemError("core_version_exec_failed", fmt.Sprintf("run sing-box version: %s", msg), err)
		}
		return SemVer{}, app.SystemError("core_version_exec_failed", fmt.Sprintf("run sing-box version: %v", err), err)
	}
	ver, parseErr := ParseVersion(string(stdout))
	if parseErr != nil {
		if len(stderr) > 0 {
			if fallback, err2 := ParseVersion(string(stderr)); err2 == nil {
				ver = fallback
				parseErr = nil
			}
		}
		if parseErr != nil {
			return SemVer{}, parseErr
		}
	}
	if !ver.AtLeast(MinVersion) {
		return ver, app.ValidationError("core_version_unsupported", fmt.Sprintf("sing-box version %s is below minimum required %s", ver.String(), MinVersion.String()), nil)
	}
	return ver, nil
}

// Check 执行 `sing-box check -c <configPath>` 零弃用强门禁校验。
// 除退出码外，同时扫描 stdout/stderr 中的 deprecated / fatal 诊断。
func (m *Manager) Check(ctx context.Context, configPath string) error {
	if strings.TrimSpace(configPath) == "" {
		return app.UsageError("core_check_missing_path", "config path must not be empty", nil)
	}
	stdout, stderr, err := m.runner().Run(ctx, m.binaryPath(), "check", "-c", configPath)
	diagnostics := findForbiddenDiagnostics(stdout, stderr)
	if err != nil {
		detail := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(string(stderr)), strings.TrimSpace(string(stdout))}, "\n"))
		if detail == "" {
			detail = err.Error()
		}
		return app.ValidationError("core_check_failed", fmt.Sprintf("sing-box check failed: %s", detail), err)
	}
	if len(diagnostics) > 0 {
		return app.ValidationError("core_check_deprecated", fmt.Sprintf("sing-box check emitted forbidden diagnostics: %s", strings.Join(diagnostics, " | ")), nil)
	}
	return nil
}

func findForbiddenDiagnostics(outputs ...[]byte) []string {
	var matched []string
	for _, out := range outputs {
		scanner := bufio.NewScanner(bytes.NewReader(out))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			lower := strings.ToLower(line)
			if strings.Contains(lower, "deprecated") || strings.Contains(lower, "fatal") {
				matched = append(matched, line)
			}
		}
	}
	return matched
}

// Release 描述 GitHub Releases API 返回的发布对象。
type Release struct {
	TagName    string         `json:"tag_name"`
	Name       string         `json:"name"`
	Prerelease bool           `json:"prerelease"`
	Draft      bool           `json:"draft"`
	Assets     []ReleaseAsset `json:"assets"`
}

// ReleaseAsset 描述单个发布资产。
type ReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// InstallOptions 描述内核安装或升级选项。
type InstallOptions struct {
	Version string
	Beta    bool
	Arch    string
}

// InstallResult 描述安装完成后的结果元数据。
type InstallResult struct {
	Version    string
	TagName    string
	AssetName  string
	BinaryPath string
	SHA256     string
}

// ListReleases 从配置的 GitHub Releases API 获取发布列表。
func (m *Manager) ListReleases(ctx context.Context) ([]Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.releasesBaseURL(), nil)
	if err != nil {
		return nil, app.SystemError("core_release_request_failed", fmt.Sprintf("build releases request: %v", err), err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "sing-box-aio")

	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, app.SystemError("core_release_fetch_failed", fmt.Sprintf("fetch releases: %v", err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, app.SystemError("core_release_fetch_failed", fmt.Sprintf("releases API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}

	var releases []Release
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, app.SystemError("core_release_decode_failed", fmt.Sprintf("decode releases response: %v", err), err)
	}
	return releases, nil
}

// SelectRelease 根据版本/通道选项与目标架构匹配发布与 .tar.gz 资产。
func (m *Manager) SelectRelease(releases []Release, opts InstallOptions) (Release, ReleaseAsset, error) {
	arch, err := m.targetArch(opts.Arch)
	if err != nil {
		return Release{}, ReleaseAsset{}, err
	}
	osName := m.targetOS()
	pinned := strings.TrimPrefix(strings.TrimSpace(opts.Version), "v")
	if pinned != "" && !strings.EqualFold(pinned, "latest") {
		ver, parseErr := ParseVersion(pinned)
		if parseErr != nil {
			return Release{}, ReleaseAsset{}, parseErr
		}
		if !ver.AtLeast(MinVersion) {
			return Release{}, ReleaseAsset{}, app.ValidationError("core_version_unsupported", fmt.Sprintf("requested sing-box version %s is below minimum required %s", ver.String(), MinVersion.String()), nil)
		}
		for _, rel := range releases {
			if rel.Draft {
				continue
			}
			relVer := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
			if relVer != pinned {
				continue
			}
			if asset, ok := findBinaryAsset(rel.Assets, osName, arch); ok {
				return rel, asset, nil
			}
			return Release{}, ReleaseAsset{}, app.NotFoundError("core_asset_not_found", fmt.Sprintf("release %s does not contain %s-%s .tar.gz asset", rel.TagName, osName, arch), nil)
		}
		return Release{}, ReleaseAsset{}, app.NotFoundError("core_release_not_found", fmt.Sprintf("sing-box release %q not found", opts.Version), nil)
	}

	var (
		bestRel   Release
		bestAsset ReleaseAsset
		bestVer   SemVer
		found     bool
	)
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		if rel.Prerelease && !opts.Beta {
			continue
		}
		ver, parseErr := ParseVersion(rel.TagName)
		if parseErr != nil || !ver.AtLeast(MinVersion) {
			continue
		}
		asset, ok := findBinaryAsset(rel.Assets, osName, arch)
		if !ok {
			continue
		}
		if !found || ver.Compare(bestVer) > 0 {
			bestRel = rel
			bestAsset = asset
			bestVer = ver
			found = true
		}
	}
	if !found {
		return Release{}, ReleaseAsset{}, app.NotFoundError("core_release_not_found", fmt.Sprintf("no matching sing-box >= %s release found for %s-%s (beta=%t)", MinVersion.String(), osName, arch, opts.Beta), nil)
	}
	return bestRel, bestAsset, nil
}

func findBinaryAsset(assets []ReleaseAsset, osName, arch string) (ReleaseAsset, bool) {
	suffix := fmt.Sprintf("-%s-%s.tar.gz", osName, arch)
	for _, asset := range assets {
		if strings.HasPrefix(asset.Name, "sing-box-") && strings.HasSuffix(asset.Name, suffix) {
			return asset, true
		}
	}
	return ReleaseAsset{}, false
}

func findChecksumAsset(assets []ReleaseAsset, assetName string) (ReleaseAsset, bool) {
	for _, asset := range assets {
		if asset.Name == assetName+".sha256" || asset.Name == assetName+".sha256sum" {
			return asset, true
		}
	}
	for _, asset := range assets {
		lower := strings.ToLower(asset.Name)
		if lower == "checksums.txt" || lower == "sha256sums" || lower == "sha256sums.txt" {
			return asset, true
		}
	}
	return ReleaseAsset{}, false
}

// Install 查询、下载、校验并原子安装 sing-box 二进制到 BinaryPath（权限 0755）。
func (m *Manager) Install(ctx context.Context, opts InstallOptions) (*InstallResult, error) {
	releases, err := m.ListReleases(ctx)
	if err != nil {
		return nil, err
	}
	rel, asset, err := m.SelectRelease(releases, opts)
	if err != nil {
		return nil, err
	}
	ver, err := ParseVersion(rel.TagName)
	if err != nil {
		return nil, err
	}

	archiveData, err := m.downloadBytes(ctx, asset.BrowserDownloadURL)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", asset.Name, err)
	}

	sumBytes := sha256.Sum256(archiveData)
	actualSHA := hex.EncodeToString(sumBytes[:])

	if csAsset, ok := findChecksumAsset(rel.Assets, asset.Name); ok {
		csData, csErr := m.downloadBytes(ctx, csAsset.BrowserDownloadURL)
		if csErr != nil {
			return nil, fmt.Errorf("download checksum %s: %w", csAsset.Name, csErr)
		}
		expectedSHA, parseErr := parseExpectedSHA256(string(csData), asset.Name)
		if parseErr != nil {
			return nil, parseErr
		}
		if !strings.EqualFold(expectedSHA, actualSHA) {
			return nil, app.ValidationError("core_checksum_mismatch", fmt.Sprintf("sha256 mismatch for %s: expected %s, got %s", asset.Name, expectedSHA, actualSHA), nil)
		}
	}

	binaryData, err := extractSingBoxFromTarGz(archiveData)
	if err != nil {
		return nil, err
	}

	targetPath := m.binaryPath()
	if err := atomicWriteExecutable(targetPath, binaryData); err != nil {
		return nil, err
	}

	return &InstallResult{
		Version:    ver.String(),
		TagName:    rel.TagName,
		AssetName:  asset.Name,
		BinaryPath: targetPath,
		SHA256:     actualSHA,
	}, nil
}

func (m *Manager) downloadBytes(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, app.SystemError("core_download_request_failed", fmt.Sprintf("build download request: %v", err), err)
	}
	req.Header.Set("User-Agent", "sing-box-aio")

	resp, err := m.httpClient().Do(req)
	if err != nil {
		return nil, app.SystemError("core_download_failed", fmt.Sprintf("download %s: %v", rawURL, err), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, app.SystemError("core_download_failed", fmt.Sprintf("download returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), nil)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxExtractedBinaryBytes+1))
	if err != nil {
		return nil, app.SystemError("core_download_read_failed", fmt.Sprintf("read download stream: %v", err), err)
	}
	if int64(len(data)) > maxExtractedBinaryBytes {
		return nil, app.ValidationError("core_asset_too_large", fmt.Sprintf("downloaded asset exceeds %d bytes", maxExtractedBinaryBytes), nil)
	}
	return data, nil
}

func parseExpectedSHA256(content, assetName string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		if len(fields) == 1 && isHexSHA256(fields[0]) {
			return strings.ToLower(fields[0]), nil
		}
		if len(fields) >= 2 && isHexSHA256(fields[0]) {
			candidate := strings.TrimPrefix(fields[1], "*")
			if path.Base(candidate) == assetName {
				return strings.ToLower(fields[0]), nil
			}
		}
	}
	return "", app.ValidationError("core_checksum_missing", fmt.Sprintf("no sha256 entry found for %s", assetName), nil)
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func extractSingBoxFromTarGz(archive []byte) ([]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, app.ValidationError("core_archive_invalid", fmt.Sprintf("open gzip archive: %v", err), err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, app.ValidationError("core_archive_invalid", fmt.Sprintf("read tar entry: %v", err), err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
			return nil, app.ValidationError("core_archive_unsafe_path", fmt.Sprintf("unsafe archive entry path %q", hdr.Name), nil)
		}
		if path.Base(clean) != "sing-box" {
			continue
		}
		if hdr.Size > maxExtractedBinaryBytes {
			return nil, app.ValidationError("core_binary_too_large", fmt.Sprintf("sing-box binary exceeds %d bytes", maxExtractedBinaryBytes), nil)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxExtractedBinaryBytes+1))
		if err != nil {
			return nil, app.SystemError("core_archive_extract_failed", fmt.Sprintf("extract sing-box binary: %v", err), err)
		}
		if int64(len(data)) > maxExtractedBinaryBytes {
			return nil, app.ValidationError("core_binary_too_large", fmt.Sprintf("sing-box binary exceeds %d bytes", maxExtractedBinaryBytes), nil)
		}
		return data, nil
	}
	return nil, app.ValidationError("core_binary_missing", "sing-box binary not found inside archive", nil)
}

func atomicWriteExecutable(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return app.SystemError("core_install_mkdir_failed", fmt.Sprintf("create binary directory %s: %v", dir, err), err)
	}
	tmp, err := os.CreateTemp(dir, ".sing-box-*.tmp")
	if err != nil {
		return app.SystemError("core_install_tmp_failed", fmt.Sprintf("create temp binary in %s: %v", dir, err), err)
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
		return app.SystemError("core_install_write_failed", fmt.Sprintf("write temp binary: %v", err), err)
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return app.SystemError("core_install_chmod_failed", fmt.Sprintf("chmod temp binary: %v", err), err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return app.SystemError("core_install_sync_failed", fmt.Sprintf("sync temp binary: %v", err), err)
	}
	if err := tmp.Close(); err != nil {
		return app.SystemError("core_install_close_failed", fmt.Sprintf("close temp binary: %v", err), err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return app.SystemError("core_install_rename_failed", fmt.Sprintf("replace binary %s: %v", targetPath, err), err)
	}
	cleanup = false
	return nil
}

// GenerateRealityKeypair 使用纯 Go X25519 生成兼容 sing-box Reality 的密钥对（RawURLEncoding Base64）。
func GenerateRealityKeypair(ctx context.Context) (privateKey, publicKey string, err error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", app.SystemError("core_keygen_failed", fmt.Sprintf("generate x25519 keypair: %v", err), err)
	}
	privateKey = base64.RawURLEncoding.EncodeToString(priv.Bytes())
	publicKey = base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	return privateKey, publicKey, nil
}

// GenerateUUID 使用纯 Go 生成符合 RFC 4122 的随机 UUIDv4。
func GenerateUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", app.SystemError("core_keygen_failed", fmt.Sprintf("generate uuid: %v", err), err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// GenerateSS2022Key 按 Shadowsocks 2022 加密方法生成对应长度的标准 Base64 密钥。
func GenerateSS2022Key(method string) (string, error) {
	var keyLen int
	switch strings.TrimSpace(method) {
	case "2022-blake3-aes-128-gcm":
		keyLen = 16
	case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
		keyLen = 32
	default:
		return "", app.ValidationError("unsupported_ss2022_method", fmt.Sprintf("unsupported ss2022 method %q", method), nil)
	}
	b := make([]byte, keyLen)
	if _, err := rand.Read(b); err != nil {
		return "", app.SystemError("core_keygen_failed", fmt.Sprintf("generate ss2022 key: %v", err), err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// DefaultECHServerName 是未显式指定伪装域名时用于生成 ECH 密钥对的默认 plain_server_name。
const DefaultECHServerName = "cloudflare-ech.com"

// GenerateECHKeypair 调用 `sing-box generate ech-keypair <serverName>` 并解析返回 PEM 格式的 key 与 config。
// 未传入 serverName（或为空）时默认使用 DefaultECHServerName。
func (m *Manager) GenerateECHKeypair(ctx context.Context, serverName ...string) (keyPEM, configPEM string, err error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
	}
	plainName := DefaultECHServerName
	if len(serverName) > 0 && strings.TrimSpace(serverName[0]) != "" {
		plainName = strings.TrimSpace(serverName[0])
	}
	stdout, stderr, runErr := m.runner().Run(ctx, m.binaryPath(), "generate", "ech-keypair", plainName)
	if runErr != nil {
		detail := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(string(stderr)), strings.TrimSpace(string(stdout))}, "\n"))
		if detail == "" {
			detail = runErr.Error()
		}
		return "", "", app.SystemError("core_ech_keygen_failed", fmt.Sprintf("run sing-box generate ech-keypair failed: %s", detail), runErr)
	}
	keyPEM, configPEM, err = parseECHKeypairPEM(stdout)
	if err != nil {
		return "", "", err
	}
	return keyPEM, configPEM, nil
}

func parseECHKeypairPEM(raw []byte) (keyPEM, configPEM string, err error) {
	rest := raw
	for {
		block, next := pem.Decode(rest)
		if block == nil {
			break
		}
		encoded := strings.TrimSpace(string(pem.EncodeToMemory(block)))
		switch strings.ToUpper(strings.TrimSpace(block.Type)) {
		case "ECH KEYS", "ECH KEY", "PRIVATE KEY":
			keyPEM = encoded
		case "ECH CONFIGS", "ECH CONFIG", "TLS ECH CONFIG":
			configPEM = encoded
		}
		rest = next
	}
	if keyPEM == "" || configPEM == "" {
		return "", "", app.ValidationError("core_ech_parse_failed", "unable to parse ECH KEYS and ECH CONFIGS PEM blocks from sing-box output", nil)
	}
	return keyPEM, configPEM, nil
}
