package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestCheckScenarios(t *testing.T) {
	ctx := context.Background()
	const (
		arch      = "amd64"
		assetName = "sing-box-aio-linux-amd64"
	)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/awsl1414/sing-box-aio/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:     "v0.1.1",
				HTMLURL:     "https://github.com/awsl1414/sing-box-aio/releases/tag/v0.1.1",
				PublishedAt: "2026-12-26T00:00:00Z",
				Body:        "修复若干问题",
				Assets: []githubAsset{
					{Name: assetName, BrowserDownloadURL: srvURL + "/dl/" + assetName},
					{Name: assetName + ".sha256", BrowserDownloadURL: srvURL + "/dl/" + assetName + ".sha256"},
				},
			})
		case "/repos/awsl1414/sing-box-aio/releases":
			_ = json.NewEncoder(w).Encode([]githubRelease{
				{
					TagName:    "v0.2.0-rc.1",
					Prerelease: true,
					Assets: []githubAsset{
						{Name: assetName, BrowserDownloadURL: srvURL + "/dl/" + assetName},
						{Name: "SHA256SUMS", BrowserDownloadURL: srvURL + "/dl/SHA256SUMS"},
					},
				},
				{
					TagName: "v0.9.0",
					Draft:   true,
					Assets: []githubAsset{
						{Name: assetName, BrowserDownloadURL: srvURL + "/dl/" + assetName},
					},
				},
				{
					TagName: "v0.1.1",
					Assets: []githubAsset{
						{Name: assetName, BrowserDownloadURL: srvURL + "/dl/" + assetName},
					},
				},
			})
		case "/repos/awsl1414/sing-box-aio/releases/tags/v0.1.0":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.0",
				Assets: []githubAsset{
					{Name: assetName, BrowserDownloadURL: srvURL + "/dl/" + assetName},
					{Name: "SHA256SUMS", BrowserDownloadURL: srvURL + "/dl/SHA256SUMS"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cases := []struct {
		name           string
		currentVersion string
		goos           string
		goarch         string
		opts           CheckOptions
		wantErrCode    string
		wantExit       int
		wantLatest     string
		wantAvail      bool
		wantPre        bool
		wantChecksum   string
	}{
		{
			name:           "dev prerelease detects stable update",
			currentVersion: "0.1.1-dev",
			goos:           "linux",
			goarch:         arch,
			wantLatest:     "v0.1.1",
			wantAvail:      true,
			wantChecksum:   srvURL + "/dl/" + assetName + ".sha256",
		},
		{
			name:           "dev string treated as updatable",
			currentVersion: "dev",
			goos:           "linux",
			goarch:         arch,
			wantLatest:     "v0.1.1",
			wantAvail:      true,
			wantChecksum:   srvURL + "/dl/" + assetName + ".sha256",
		},
		{
			name:           "none string treated as updatable",
			currentVersion: "none",
			goos:           "linux",
			goarch:         arch,
			wantLatest:     "v0.1.1",
			wantAvail:      true,
			wantChecksum:   srvURL + "/dl/" + assetName + ".sha256",
		},
		{
			name:           "same version up to date",
			currentVersion: "v0.1.1",
			goos:           "linux",
			goarch:         arch,
			wantLatest:     "v0.1.1",
			wantAvail:      false,
			wantChecksum:   srvURL + "/dl/" + assetName + ".sha256",
		},
		{
			name:           "higher current version up to date",
			currentVersion: "v0.2.0",
			goos:           "linux",
			goarch:         arch,
			wantLatest:     "v0.1.1",
			wantAvail:      false,
			wantChecksum:   srvURL + "/dl/" + assetName + ".sha256",
		},
		{
			name:           "include prerelease skips draft and picks highest",
			currentVersion: "v0.1.1",
			goos:           "linux",
			goarch:         arch,
			opts:           CheckOptions{IncludePrerelease: true},
			wantLatest:     "v0.2.0-rc.1",
			wantAvail:      true,
			wantPre:        true,
			wantChecksum:   srvURL + "/dl/SHA256SUMS",
		},
		{
			name:           "pinned version normalizes leading v and falls back to SHA256SUMS",
			currentVersion: "v0.1.1",
			goos:           "linux",
			goarch:         arch,
			opts:           CheckOptions{Version: "0.1.0"},
			wantLatest:     "v0.1.0",
			wantAvail:      false,
			wantChecksum:   srvURL + "/dl/SHA256SUMS",
		},
		{
			name:           "unsupported os rejected",
			currentVersion: "v0.1.0",
			goos:           "darwin",
			goarch:         "arm64",
			wantErrCode:    "self_update_unsupported_platform",
			wantExit:       app.ExitValidation,
		},
		{
			name:           "unsupported arch rejected",
			currentVersion: "v0.1.0",
			goos:           "linux",
			goarch:         "386",
			wantErrCode:    "self_update_unsupported_platform",
			wantExit:       app.ExitValidation,
		},
		{
			name:           "invalid repo rejected",
			currentVersion: "v0.1.0",
			goos:           "linux",
			goarch:         "amd64",
			opts:           CheckOptions{Repo: "bad-repo"},
			wantErrCode:    "self_update_invalid_repo",
			wantExit:       app.ExitUsage,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := &Updater{
				APIBaseURL:     srvURL,
				CurrentVersion: tc.currentVersion,
				HTTPClient:     srv.Client(),
				GOOS:           tc.goos,
				GOARCH:         tc.goarch,
			}
			res, err := u.Check(ctx, tc.opts)
			if tc.wantErrCode != "" {
				if err == nil {
					t.Fatalf("expected error %s, got nil", tc.wantErrCode)
				}
				appErr := app.AsAppError(err)
				if appErr.Code != tc.wantErrCode || appErr.ExitCode != tc.wantExit {
					t.Fatalf("got code=%s exit=%d (%v), want code=%s exit=%d", appErr.Code, appErr.ExitCode, err, tc.wantErrCode, tc.wantExit)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.LatestVersion != tc.wantLatest || res.UpdateAvailable != tc.wantAvail || res.IsPrerelease != tc.wantPre {
				t.Fatalf("got %+v, want latest=%s avail=%v pre=%v", res, tc.wantLatest, tc.wantAvail, tc.wantPre)
			}
			if res.ChecksumURL != tc.wantChecksum {
				t.Fatalf("ChecksumURL = %q, want %q", res.ChecksumURL, tc.wantChecksum)
			}
		})
	}
}

func TestApplyPermissionDeniedZeroDownload(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses POSIX directory permission checks")
	}
	dir := t.TempDir()
	binPath := filepath.Join(dir, "sing-box-aio")
	if err := os.WriteFile(binPath, []byte("old"), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	u := &Updater{
		APIBaseURL:     srv.URL,
		CurrentVersion: "v0.1.0",
		HTTPClient:     srv.Client(),
		GOOS:           "linux",
		GOARCH:         "amd64",
		ExecPath:       func() (string, error) { return binPath, nil },
	}
	_, err := u.Apply(context.Background(), UpdateOptions{})
	if err == nil {
		t.Fatal("expected permission error, got nil")
	}
	if !app.IsPermissionError(err) || app.ExitCodeOf(err) != app.ExitPermission {
		t.Fatalf("expected ExitPermission(5), got code=%s exit=%d (%v)", app.AsAppError(err).Code, app.ExitCodeOf(err), err)
	}
	if hits := httpHits.Load(); hits != 0 {
		t.Fatalf("expected zero HTTP requests before permission error, got %d", hits)
	}
}

func TestApplyAtomicReplaceSymlinkAndSubRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	realBin := filepath.Join(dir, "sing-box-aio")
	linkBin := filepath.Join(dir, "sbaio")
	oldContent := []byte("old-binary-v0.1.0")
	newContent := []byte("new-binary-v0.1.1")
	newSHA := sha256Hex(newContent)

	if err := os.WriteFile(realBin, oldContent, 0o755); err != nil {
		t.Fatalf("write old binary: %v", err)
	}
	if err := os.Symlink(realBin, linkBin); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/awsl1414/sing-box-aio/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.1",
				Assets: []githubAsset{
					{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
					{Name: "SHA256SUMS", BrowserDownloadURL: srvURL + "/dl/SHA256SUMS"},
				},
			})
		case "/dl/bin":
			_, _ = w.Write(newContent)
		case "/dl/SHA256SUMS":
			_, _ = fmt.Fprintf(w, "%s  sing-box-aio-linux-arm64\n%s  sing-box-aio-linux-amd64\n", strings.Repeat("a", 64), newSHA)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	var restarted int
	u := &Updater{
		APIBaseURL:     srvURL,
		CurrentVersion: "v0.1.0",
		HTTPClient:     srv.Client(),
		GOOS:           "linux",
		GOARCH:         "amd64",
		ExecPath:       func() (string, error) { return linkBin, nil },
		VerifyBinary: func(_ context.Context, binPath, expectedTag string) error {
			if expectedTag != "v0.1.1" {
				return fmt.Errorf("unexpected tag %s", expectedTag)
			}
			got, err := os.ReadFile(binPath)
			if err != nil {
				return err
			}
			if string(got) != string(newContent) {
				return fmt.Errorf("staged binary mismatch")
			}
			return nil
		},
		SubServiceActive:  func(context.Context) bool { return true },
		RestartSubService: func(context.Context) error { restarted++; return nil },
	}

	res, err := u.Apply(ctx, UpdateOptions{})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !res.Updated || !res.ChecksumVerified || res.SHA256 != newSHA {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !res.SubServiceWasActive || !res.SubServiceRestarted || restarted != 1 {
		t.Fatalf("expected sub-service restart once, got was=%v restarted=%v count=%d", res.SubServiceWasActive, res.SubServiceRestarted, restarted)
	}
	wantRealBin, err := filepath.EvalSymlinks(realBin)
	if err != nil {
		t.Fatalf("eval symlink realBin: %v", err)
	}
	if res.BinaryPath != wantRealBin {
		t.Fatalf("BinaryPath = %q, want resolved %q", res.BinaryPath, wantRealBin)
	}

	// 验证真实二进制已更新且 sbaio 软链保留 intact
	gotBytes, err := os.ReadFile(realBin)
	if err != nil || string(gotBytes) != string(newContent) {
		t.Fatalf("real binary content = %q (err=%v), want %q", gotBytes, err, newContent)
	}
	fi, err := os.Lstat(linkBin)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink %s to be preserved", linkBin)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected no leftover backup/tmp files, got %d entries", len(entries))
	}
}

func TestApplyFailuresPreserveExistingBinaryAndRollback(t *testing.T) {
	ctx := context.Background()
	newContent := []byte("new-binary-v0.1.1")
	oldContent := []byte("old-binary-v0.1.0")
	validSHA := sha256Hex(newContent)

	t.Run("already up to date skips download", func(t *testing.T) {
		dir := t.TempDir()
		binPath := filepath.Join(dir, "sing-box-aio")
		_ = os.WriteFile(binPath, oldContent, 0o755)
		var dlHits atomic.Int32
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/dl/bin" {
				dlHits.Add(1)
			}
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.1",
				Assets: []githubAsset{
					{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
					{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
				},
			})
		}))
		defer srv.Close()
		srvURL = srv.URL

		u := &Updater{
			APIBaseURL:     srvURL,
			CurrentVersion: "v0.1.1",
			HTTPClient:     srv.Client(),
			GOOS:           "linux",
			GOARCH:         "amd64",
			ExecPath:       func() (string, error) { return binPath, nil },
		}
		res, err := u.Apply(ctx, UpdateOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.AlreadyUpToDate || res.Updated || dlHits.Load() != 0 {
			t.Fatalf("expected idempotent up-to-date skip, res=%+v dlHits=%d", res, dlHits.Load())
		}
	})

	t.Run("checksum mismatch rejects update", func(t *testing.T) {
		dir := t.TempDir()
		binPath := filepath.Join(dir, "sing-box-aio")
		_ = os.WriteFile(binPath, oldContent, 0o755)
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/awsl1414/sing-box-aio/releases/latest":
				_ = json.NewEncoder(w).Encode(githubRelease{
					TagName: "v0.1.1",
					Assets: []githubAsset{
						{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
						{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
					},
				})
			case "/dl/bin":
				_, _ = w.Write(newContent)
			case "/dl/sha":
				_, _ = fmt.Fprintf(w, "%s  sing-box-aio-linux-amd64\n", strings.Repeat("0", 64))
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		u := &Updater{
			APIBaseURL:     srvURL,
			CurrentVersion: "v0.1.0",
			HTTPClient:     srv.Client(),
			GOOS:           "linux",
			GOARCH:         "amd64",
			ExecPath:       func() (string, error) { return binPath, nil },
		}
		_, err := u.Apply(ctx, UpdateOptions{})
		if err == nil || app.AsAppError(err).Code != "self_update_checksum_mismatch" {
			t.Fatalf("expected self_update_checksum_mismatch, got %v", err)
		}
		got, _ := os.ReadFile(binPath)
		if string(got) != string(oldContent) {
			t.Fatalf("existing binary modified: %q", got)
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 1 {
			t.Fatalf("expected temp files cleaned, got %d entries", len(entries))
		}
	})

	t.Run("pre-switch verify failure rejects update", func(t *testing.T) {
		dir := t.TempDir()
		binPath := filepath.Join(dir, "sing-box-aio")
		_ = os.WriteFile(binPath, oldContent, 0o755)
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/awsl1414/sing-box-aio/releases/latest":
				_ = json.NewEncoder(w).Encode(githubRelease{
					TagName: "v0.1.1",
					Assets: []githubAsset{
						{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
						{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
					},
				})
			case "/dl/bin":
				_, _ = w.Write(newContent)
			case "/dl/sha":
				_, _ = fmt.Fprintf(w, "%s  sing-box-aio-linux-amd64\n", validSHA)
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		u := &Updater{
			APIBaseURL:     srvURL,
			CurrentVersion: "v0.1.0",
			HTTPClient:     srv.Client(),
			GOOS:           "linux",
			GOARCH:         "amd64",
			ExecPath:       func() (string, error) { return binPath, nil },
			VerifyBinary:   func(context.Context, string, string) error { return fmt.Errorf("bad json output") },
		}
		_, err := u.Apply(ctx, UpdateOptions{})
		if err == nil || app.AsAppError(err).Code != "self_update_verify_failed" {
			t.Fatalf("expected self_update_verify_failed, got %v", err)
		}
		got, _ := os.ReadFile(binPath)
		if string(got) != string(oldContent) {
			t.Fatalf("existing binary modified: %q", got)
		}
	})

	t.Run("sub-service restart failure triggers automatic rollback", func(t *testing.T) {
		dir := t.TempDir()
		binPath := filepath.Join(dir, "sing-box-aio")
		_ = os.WriteFile(binPath, oldContent, 0o755)
		var srvURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/awsl1414/sing-box-aio/releases/latest":
				_ = json.NewEncoder(w).Encode(githubRelease{
					TagName: "v0.1.1",
					Assets: []githubAsset{
						{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
						{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
					},
				})
			case "/dl/bin":
				_, _ = w.Write(newContent)
			case "/dl/sha":
				_, _ = fmt.Fprintf(w, "%s  sing-box-aio-linux-amd64\n", validSHA)
			}
		}))
		defer srv.Close()
		srvURL = srv.URL

		var calls int
		u := &Updater{
			APIBaseURL:       srvURL,
			CurrentVersion:   "v0.1.0",
			HTTPClient:       srv.Client(),
			GOOS:             "linux",
			GOARCH:           "amd64",
			ExecPath:         func() (string, error) { return binPath, nil },
			VerifyBinary:     func(context.Context, string, string) error { return nil },
			SubServiceActive: func(context.Context) bool { return true },
			RestartSubService: func(context.Context) error {
				calls++
				if calls == 1 {
					return fmt.Errorf("exit status 1")
				}
				return nil
			},
		}
		res, err := u.Apply(ctx, UpdateOptions{})
		if err == nil || app.AsAppError(err).Code != "self_update_restart_failed_rolled_back" {
			t.Fatalf("expected self_update_restart_failed_rolled_back, got %v", err)
		}
		if res == nil || !res.RolledBack || res.Updated {
			t.Fatalf("expected rolled back result, got %+v", res)
		}
		if calls != 2 {
			t.Fatalf("expected restart called twice (new + rollback old), got %d", calls)
		}
		got, _ := os.ReadFile(binPath)
		if string(got) != string(oldContent) {
			t.Fatalf("expected binary rolled back to old content, got %q", got)
		}
	})
}

func TestDefaultVerifyBinary(t *testing.T) {
	dir := t.TempDir()
	okScript := filepath.Join(dir, "ok.sh")
	badScript := filepath.Join(dir, "bad.sh")
	_ = os.WriteFile(okScript, []byte("#!/bin/sh\nprintf '{\"ok\":true,\"data\":{\"version\":\"v0.1.2\"}}\\n'\n"), 0o755)
	_ = os.WriteFile(badScript, []byte("#!/bin/sh\nprintf '{\"ok\":true,\"data\":{\"version\":\"v0.1.0\"}}\\n'\n"), 0o755)

	if err := defaultVerifyBinary(context.Background(), okScript, "v0.1.2"); err != nil {
		t.Fatalf("expected ok script to pass verify, got %v", err)
	}
	if err := defaultVerifyBinary(context.Background(), badScript, "v0.1.2"); err == nil {
		t.Fatal("expected mismatched version script to fail verify")
	}

	t.Run("default timeout is 15s and hung binary times out", func(t *testing.T) {
		if verifyBinaryTimeout != 15*time.Second {
			t.Fatalf("verifyBinaryTimeout = %s, want 15s", verifyBinaryTimeout)
		}
		prev := verifyBinaryTimeout
		verifyBinaryTimeout = 120 * time.Millisecond
		t.Cleanup(func() { verifyBinaryTimeout = prev })

		hangScript := filepath.Join(dir, "hang.sh")
		_ = os.WriteFile(hangScript, []byte("#!/bin/sh\nsleep 10\n"), 0o755)

		start := time.Now()
		err := defaultVerifyBinary(context.Background(), hangScript, "v0.1.2")
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected timeout error on hung binary, got nil")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("verify took too long: %s", elapsed)
		}
	})
}

func TestHardlinkBackupAndAtomicReplace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "sing-box-aio")
	dst := filepath.Join(dir, "sing-box-aio.bak")
	orig := []byte("original-binary-content")
	if err := os.WriteFile(src, orig, 0o755); err != nil {
		t.Fatalf("write src: %v", err)
	}

	if err := backupBinary(src, dst); err != nil {
		t.Fatalf("backupBinary: %v", err)
	}
	srcFI, err := os.Stat(src)
	if err != nil {
		t.Fatalf("stat src: %v", err)
	}
	dstFI, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat dst: %v", err)
	}
	if !os.SameFile(srcFI, dstFI) {
		t.Fatalf("expected backupBinary to hardlink same inode")
	}

	// Copy fallback preserves content and mode.
	copyDst := filepath.Join(dir, "sing-box-aio.copy")
	if err := copyFileWithMode(src, copyDst); err != nil {
		t.Fatalf("copyFileWithMode: %v", err)
	}
	copyFI, err := os.Stat(copyDst)
	if err != nil {
		t.Fatalf("stat copyDst: %v", err)
	}
	if copyFI.Mode().Perm() != 0o755 {
		t.Fatalf("copy mode = %o, want 0755", copyFI.Mode().Perm())
	}
	copyBytes, _ := os.ReadFile(copyDst)
	if string(copyBytes) != string(orig) {
		t.Fatalf("copy content mismatch: %q", copyBytes)
	}

	for _, err := range []error{syscall.EXDEV, syscall.EPERM, syscall.ENOTSUP} {
		if !isLinkFallbackError(err) {
			t.Errorf("isLinkFallbackError(%v) = false, want true", err)
		}
	}
	if isLinkFallbackError(syscall.ENOENT) {
		t.Errorf("isLinkFallbackError(ENOENT) = true, want false")
	}

	// During Apply, targetPath never disappears and backup holds old inode.
	applyDir := t.TempDir()
	binPath := filepath.Join(applyDir, "sing-box-aio")
	newContent := []byte("new-binary-v0.2.0")
	newSHA := sha256Hex(newContent)
	if err := os.WriteFile(binPath, orig, 0o755); err != nil {
		t.Fatalf("write binPath: %v", err)
	}
	oldFI, err := os.Stat(binPath)
	if err != nil {
		t.Fatalf("stat old binPath: %v", err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/awsl1414/sing-box-aio/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.2.0",
				Assets: []githubAsset{
					{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
					{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
				},
			})
		case "/dl/bin":
			_, _ = w.Write(newContent)
		case "/dl/sha":
			_, _ = fmt.Fprintf(w, "%s\n", newSHA)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	stopWatch := make(chan struct{})
	var missing atomic.Bool
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		for {
			select {
			case <-stopWatch:
				return
			default:
				if _, err := os.Stat(binPath); errors.Is(err, os.ErrNotExist) {
					missing.Store(true)
					return
				}
			}
		}
	}()

	var checkedBackup bool
	u := &Updater{
		APIBaseURL:       srvURL,
		CurrentVersion:   "v0.1.0",
		HTTPClient:       srv.Client(),
		GOOS:             "linux",
		GOARCH:           "amd64",
		ExecPath:         func() (string, error) { return binPath, nil },
		VerifyBinary:     func(context.Context, string, string) error { return nil },
		SubServiceActive: func(context.Context) bool { return true },
		RestartSubService: func(context.Context) error {
			bakPath := filepath.Join(applyDir, fmt.Sprintf("sing-box-aio.bak.%d", os.Getpid()))
			bakFI, err := os.Stat(bakPath)
			if err != nil {
				return fmt.Errorf("expected hardlink backup at %s: %w", bakPath, err)
			}
			if !os.SameFile(oldFI, bakFI) {
				return fmt.Errorf("backup does not share old binary inode")
			}
			curFI, err := os.Stat(binPath)
			if err != nil {
				return fmt.Errorf("target missing during restart: %w", err)
			}
			if os.SameFile(oldFI, curFI) {
				return fmt.Errorf("target still points to old inode")
			}
			checkedBackup = true
			return nil
		},
	}

	res, err := u.Apply(context.Background(), UpdateOptions{})
	close(stopWatch)
	<-watchDone
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !res.Updated || !checkedBackup {
		t.Fatalf("expected updated=true and checkedBackup=true, res=%+v checked=%v", res, checkedBackup)
	}
	if missing.Load() {
		t.Fatal("target binary was observed missing during atomic replacement")
	}
}

func TestParseExpectedSHA256Strict(t *testing.T) {
	hash := strings.Repeat("a", 64)
	otherHash := strings.Repeat("b", 64)
	const asset = "sing-box-aio-linux-amd64"

	cases := []struct {
		name          string
		content       string
		allowBareHash bool
		want          string
		wantErr       bool
	}{
		{
			name:          "bare hash allowed for per-asset sha256",
			content:       strings.ToUpper(hash) + "\n",
			allowBareHash: true,
			want:          hash,
		},
		{
			name:          "bare hash rejected in SHA256SUMS",
			content:       hash + "\n",
			allowBareHash: false,
			wantErr:       true,
		},
		{
			name:          "bare hash plus other asset rejected in SHA256SUMS",
			content:       hash + "\n" + otherHash + "  sing-box-aio-linux-arm64\n",
			allowBareHash: false,
			wantErr:       true,
		},
		{
			name:          "multi-file SHA256SUMS matches exact asset",
			content:       otherHash + "  sing-box-aio-linux-arm64\n" + hash + " *" + asset + "\n",
			allowBareHash: false,
			want:          hash,
		},
		{
			name:          "per-asset sha256 rejects mismatched filename",
			content:       hash + "  sing-box-aio-linux-arm64\n",
			allowBareHash: true,
			wantErr:       true,
		},
		{
			name:          "scanner error returned on oversized line",
			content:       strings.Repeat("x", int(maxChecksumBytes)+16),
			allowBareHash: true,
			wantErr:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseExpectedSHA256(tc.content, asset, tc.allowBareHash)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApplyChecksumBeforeDownload(t *testing.T) {
	cases := []struct {
		name         string
		checksumName string
		checksumCode int
		checksumBody string
		wantErrCode  string
	}{
		{
			name:         "checksum HTTP 500 skips binary download",
			checksumName: "SHA256SUMS",
			checksumCode: http.StatusInternalServerError,
			checksumBody: "boom",
			wantErrCode:  "self_update_checksum_fetch_failed",
		},
		{
			name:         "bare hash in SHA256SUMS rejected before download",
			checksumName: "SHA256SUMS",
			checksumCode: http.StatusOK,
			checksumBody: strings.Repeat("a", 64) + "\n",
			wantErrCode:  "self_update_checksum_missing",
		},
		{
			name:         "missing arch in SHA256SUMS rejected before download",
			checksumName: "SHA256SUMS",
			checksumCode: http.StatusOK,
			checksumBody: strings.Repeat("a", 64) + "  sing-box-aio-linux-arm64\n",
			wantErrCode:  "self_update_checksum_missing",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binPath := filepath.Join(dir, "sing-box-aio")
			_ = os.WriteFile(binPath, []byte("old"), 0o755)

			var binHits atomic.Int32
			var srvURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/awsl1414/sing-box-aio/releases/latest":
					_ = json.NewEncoder(w).Encode(githubRelease{
						TagName: "v0.2.0",
						Assets: []githubAsset{
							{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
							{Name: tc.checksumName, BrowserDownloadURL: srvURL + "/dl/cs"},
						},
					})
				case "/dl/cs":
					w.WriteHeader(tc.checksumCode)
					_, _ = w.Write([]byte(tc.checksumBody))
				case "/dl/bin":
					binHits.Add(1)
					_, _ = w.Write([]byte("should-not-be-downloaded"))
				}
			}))
			defer srv.Close()
			srvURL = srv.URL

			u := &Updater{
				APIBaseURL:     srvURL,
				CurrentVersion: "v0.1.0",
				HTTPClient:     srv.Client(),
				GOOS:           "linux",
				GOARCH:         "amd64",
				ExecPath:       func() (string, error) { return binPath, nil },
			}
			_, err := u.Apply(context.Background(), UpdateOptions{})
			if err == nil || app.AsAppError(err).Code != tc.wantErrCode {
				t.Fatalf("expected error code %s, got %v", tc.wantErrCode, err)
			}
			if hits := binHits.Load(); hits != 0 {
				t.Fatalf("binary URL was fetched %d times despite checksum failure", hits)
			}
		})
	}
}

func TestApplyRollbackUsesUncancelledContext(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "sing-box-aio")
	oldContent := []byte("old-binary")
	newContent := []byte("new-binary")
	if err := os.WriteFile(binPath, oldContent, 0o755); err != nil {
		t.Fatalf("write old: %v", err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/awsl1414/sing-box-aio/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.2.0",
				Assets: []githubAsset{
					{Name: "sing-box-aio-linux-amd64", BrowserDownloadURL: srvURL + "/dl/bin"},
					{Name: "sing-box-aio-linux-amd64.sha256", BrowserDownloadURL: srvURL + "/dl/sha"},
				},
			})
		case "/dl/bin":
			_, _ = w.Write(newContent)
		case "/dl/sha":
			_, _ = fmt.Fprintf(w, "%s\n", sha256Hex(newContent))
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls int
	var rbCtxErr error
	var rbHasDeadline bool
	u := &Updater{
		APIBaseURL:       srvURL,
		CurrentVersion:   "v0.1.0",
		HTTPClient:       srv.Client(),
		GOOS:             "linux",
		GOARCH:           "amd64",
		ExecPath:         func() (string, error) { return binPath, nil },
		VerifyBinary:     func(context.Context, string, string) error { return nil },
		SubServiceActive: func(context.Context) bool { return true },
		RestartSubService: func(callCtx context.Context) error {
			calls++
			if calls == 1 {
				cancel()
				return context.Canceled
			}
			rbCtxErr = callCtx.Err()
			_, rbHasDeadline = callCtx.Deadline()
			return nil
		},
	}

	res, err := u.Apply(ctx, UpdateOptions{})
	if err == nil || app.AsAppError(err).Code != "self_update_restart_failed_rolled_back" {
		t.Fatalf("expected self_update_restart_failed_rolled_back, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 restart calls, got %d", calls)
	}
	if rbCtxErr != nil {
		t.Fatalf("rollback context was cancelled: %v", rbCtxErr)
	}
	if !rbHasDeadline {
		t.Fatal("expected rollback context to have a bounded deadline")
	}
	if res == nil || !res.RolledBack {
		t.Fatalf("expected RolledBack=true, got %+v", res)
	}
	got, _ := os.ReadFile(binPath)
	if string(got) != string(oldContent) {
		t.Fatalf("expected old binary restored, got %q", got)
	}
}

func TestSharedDefaultHTTPClient(t *testing.T) {
	u1 := &Updater{}
	u2 := &Updater{}
	c1 := u1.httpClient()
	c2 := u2.httpClient()
	if c1 == nil || c2 == nil {
		t.Fatal("expected non-nil default http clients")
	}
	if c1 != c2 {
		t.Fatal("expected default http.Client instance to be reused")
	}
	if c1.Transport != c2.Transport {
		t.Fatal("expected default http.Transport instance to be reused")
	}
	if c1.Timeout != defaultHTTPTimeout {
		t.Fatalf("timeout = %s, want %s", c1.Timeout, defaultHTTPTimeout)
	}
}
