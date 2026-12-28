package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

type fakeRunner struct {
	stdout []byte
	stderr []byte
	err    error
	calls  [][]string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, []byte, error) {
	call := append([]string{name}, args...)
	f.calls = append(f.calls, call)
	return f.stdout, f.stderr, f.err
}

func TestParseVersionAndCompare(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
		atLeast bool
	}{
		{
			name:    "standard output 1.14.11",
			input:   "sing-box version 1.14.11\n\nEnvironment: go1.26 linux/amd64\n",
			want:    "1.14.11",
			atLeast: true,
		},
		{
			name:    "prerelease 1.15.0-beta.6",
			input:   "v1.15.0-beta.6",
			want:    "1.15.0-beta.6",
			atLeast: true,
		},
		{
			name:    "exact minimum 1.14.0",
			input:   "1.14.0",
			want:    "1.14.0",
			atLeast: true,
		},
		{
			name:    "1.14.0 prerelease below minimum",
			input:   "1.14.0-beta.1",
			want:    "1.14.0-beta.1",
			atLeast: false,
		},
		{
			name:    "legacy 1.13.9 below minimum",
			input:   "sing-box version 1.13.9",
			want:    "1.13.9",
			atLeast: false,
		},
		{
			name:    "garbage input",
			input:   "not-a-version",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseVersion(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseVersion(%q) expected error, got %v", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVersion(%q) unexpected error: %v", tc.input, err)
			}
			if got.String() != tc.want {
				t.Fatalf("ParseVersion(%q) = %q, want %q", tc.input, got.String(), tc.want)
			}
			if got.AtLeast(MinVersion) != tc.atLeast {
				t.Fatalf("(%s).AtLeast(%s) = %t, want %t", got, MinVersion, got.AtLeast(MinVersion), tc.atLeast)
			}
		})
	}
}

func TestManagerVersion(t *testing.T) {
	tests := []struct {
		name     string
		runner   *fakeRunner
		wantVer  string
		wantCode int
	}{
		{
			name:    "valid 1.14.11",
			runner:  &fakeRunner{stdout: []byte("sing-box version 1.14.11\n")},
			wantVer: "1.14.11",
		},
		{
			name:     "unsupported 1.12.0",
			runner:   &fakeRunner{stdout: []byte("sing-box version 1.12.0\n")},
			wantVer:  "1.12.0",
			wantCode: app.ExitValidation,
		},
		{
			name:     "exec failure",
			runner:   &fakeRunner{stderr: []byte("no such file"), err: errors.New("exit 127")},
			wantCode: app.ExitSystem,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := NewManager("/usr/local/bin/sing-box")
			mgr.Runner = tc.runner
			ver, err := mgr.Version(context.Background())
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if ver.String() != tc.wantVer {
					t.Fatalf("got version %q, want %q", ver.String(), tc.wantVer)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error with exit code %d, got nil", tc.wantCode)
			}
			if got := app.ExitCodeOf(err); got != tc.wantCode {
				t.Fatalf("exit code = %d, want %d (err=%v)", got, tc.wantCode, err)
			}
			if tc.wantVer != "" && ver.String() != tc.wantVer {
				t.Fatalf("got version %q, want %q", ver.String(), tc.wantVer)
			}
		})
	}
}

func TestManagerCheckZeroDeprecationGate(t *testing.T) {
	tests := []struct {
		name     string
		runner   *fakeRunner
		cfgPath  string
		wantCode int
	}{
		{
			name:    "clean exit 0",
			runner:  &fakeRunner{},
			cfgPath: "/etc/sing-box/config.json",
		},
		{
			name:     "exit 0 with lowercase deprecated warning on stderr",
			runner:   &fakeRunner{stderr: []byte("WARN[0000] implicit default HTTP client is deprecated in sing-box 1.14.0\n")},
			cfgPath:  "/etc/sing-box/config.json",
			wantCode: app.ExitValidation,
		},
		{
			name:     "exit 0 with uppercase DEPRECATED on stdout",
			runner:   &fakeRunner{stdout: []byte("DEPRECATED: legacy dns server format\n")},
			cfgPath:  "/etc/sing-box/config.json",
			wantCode: app.ExitValidation,
		},
		{
			name:     "exit 0 with FATAL line on stderr",
			runner:   &fakeRunner{stderr: []byte("FATAL[0000] invalid config\n")},
			cfgPath:  "/etc/sing-box/config.json",
			wantCode: app.ExitValidation,
		},
		{
			name:     "nonzero exit code",
			runner:   &fakeRunner{stderr: []byte("decode config: unknown field"), err: errors.New("exit 1")},
			cfgPath:  "/etc/sing-box/config.json",
			wantCode: app.ExitValidation,
		},
		{
			name:     "empty config path",
			runner:   &fakeRunner{},
			cfgPath:  "",
			wantCode: app.ExitUsage,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := NewManager("/usr/local/bin/sing-box")
			mgr.Runner = tc.runner
			err := mgr.Check(context.Background(), tc.cfgPath)
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if got := app.ExitCodeOf(err); got != tc.wantCode {
				t.Fatalf("exit code = %d, want %d (err=%v)", got, tc.wantCode, err)
			}
		})
	}
}

func buildTestTarGz(t *testing.T, entryName string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	hdr := &tar.Header{
		Name: entryName,
		Mode: 0o755,
		Size: int64(len(payload)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func TestManagerInstallChannelsAndChecksum(t *testing.T) {
	stableBin := []byte("#!/bin/sh\necho stable-1.14.11\n")
	betaBin := []byte("#!/bin/sh\necho beta-1.15.0-beta.6\n")
	armBin := []byte("#!/bin/sh\necho arm64-1.14.11\n")

	stableTar := buildTestTarGz(t, "sing-box-1.14.11-linux-amd64/sing-box", stableBin)
	betaTar := buildTestTarGz(t, "sing-box-1.15.0-beta.6-linux-amd64/sing-box", betaBin)
	armTar := buildTestTarGz(t, "sing-box-1.14.11-linux-arm64/sing-box", armBin)

	stableSum := sha256.Sum256(stableTar)
	stableSHA := hex.EncodeToString(stableSum[:])

	var srv *httptest.Server
	badChecksum := false
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			rels := []Release{
				{
					TagName:    "v1.15.0-beta.6",
					Prerelease: true,
					Assets: []ReleaseAsset{
						{Name: "sing-box-1.15.0-beta.6-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/beta-amd64.tar.gz"},
					},
				},
				{
					TagName:    "v1.14.11",
					Prerelease: false,
					Assets: []ReleaseAsset{
						{Name: "sing-box-1.14.11-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/stable-amd64.tar.gz"},
						{Name: "sing-box-1.14.11-linux-amd64.tar.gz.sha256", BrowserDownloadURL: srv.URL + "/assets/stable-amd64.sha256"},
						{Name: "sing-box-1.14.11-linux-arm64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/stable-arm64.tar.gz"},
					},
				},
				{
					TagName:    "v1.13.9",
					Prerelease: false,
					Assets: []ReleaseAsset{
						{Name: "sing-box-1.13.9-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/old.tar.gz"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(rels)
		case "/releases/tags/v1.14.11":
			_ = json.NewEncoder(w).Encode(Release{
				TagName:    "v1.14.11",
				Prerelease: false,
				Assets: []ReleaseAsset{
					{Name: "sing-box-1.14.11-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/stable-amd64.tar.gz"},
					{Name: "sing-box-1.14.11-linux-amd64.tar.gz.sha256", BrowserDownloadURL: srv.URL + "/assets/stable-amd64.sha256"},
					{Name: "sing-box-1.14.11-linux-arm64.tar.gz", BrowserDownloadURL: srv.URL + "/assets/stable-arm64.tar.gz"},
				},
			})
		case "/assets/stable-amd64.tar.gz":
			_, _ = w.Write(stableTar)
		case "/assets/stable-amd64.sha256":
			if badChecksum {
				_, _ = w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000  sing-box-1.14.11-linux-amd64.tar.gz\n"))
				return
			}
			_, _ = w.Write([]byte(stableSHA + "  sing-box-1.14.11-linux-amd64.tar.gz\n"))
		case "/assets/beta-amd64.tar.gz":
			_, _ = w.Write(betaTar)
		case "/assets/stable-arm64.tar.gz":
			_, _ = w.Write(armTar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tests := []struct {
		name        string
		opts        InstallOptions
		arch        string
		badChecksum bool
		wantVer     string
		wantBytes   []byte
		wantCode    int
	}{
		{
			name:      "latest stable amd64 with valid checksum",
			opts:      InstallOptions{},
			arch:      "amd64",
			wantVer:   "1.14.11",
			wantBytes: stableBin,
		},
		{
			name:      "beta prerelease amd64",
			opts:      InstallOptions{Beta: true},
			arch:      "amd64",
			wantVer:   "1.15.0-beta.6",
			wantBytes: betaBin,
		},
		{
			name:      "pinned stable arm64",
			opts:      InstallOptions{Version: "v1.14.11"},
			arch:      "arm64",
			wantVer:   "1.14.11",
			wantBytes: armBin,
		},
		{
			name:     "reject pinned legacy 1.13.9",
			opts:     InstallOptions{Version: "1.13.9"},
			arch:     "amd64",
			wantCode: app.ExitValidation,
		},
		{
			name:        "checksum mismatch fails without writing target",
			opts:        InstallOptions{},
			arch:        "amd64",
			badChecksum: true,
			wantCode:    app.ExitValidation,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			badChecksum = tc.badChecksum
			target := filepath.Join(t.TempDir(), "bin", "sing-box")
			mgr := NewManager(target)
			mgr.HTTPClient = srv.Client()
			mgr.ReleasesBaseURL = srv.URL + "/releases"
			mgr.GOOS = "linux"
			mgr.GOARCH = tc.arch

			res, err := mgr.Install(context.Background(), tc.opts)
			if tc.wantCode != 0 {
				if err == nil {
					t.Fatalf("expected error exit code %d, got nil", tc.wantCode)
				}
				if got := app.ExitCodeOf(err); got != tc.wantCode {
					t.Fatalf("exit code = %d, want %d (err=%v)", got, tc.wantCode, err)
				}
				if _, statErr := os.Stat(target); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("target binary should not exist after failed install, statErr=%v", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Version != tc.wantVer {
				t.Fatalf("installed version = %q, want %q", res.Version, tc.wantVer)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatalf("stat installed binary: %v", err)
			}
			if mode := info.Mode().Perm(); mode != 0o755 {
				t.Fatalf("installed binary mode = %o, want 0755", mode)
			}
			gotBytes, err := os.ReadFile(target)
			if err != nil {
				t.Fatalf("read installed binary: %v", err)
			}
			if !bytes.Equal(gotBytes, tc.wantBytes) {
				t.Fatalf("binary content mismatch: got %q, want %q", gotBytes, tc.wantBytes)
			}
		})
	}
}

func TestGenerators(t *testing.T) {
	priv, pub, err := GenerateRealityKeypair(context.Background())
	if err != nil {
		t.Fatalf("GenerateRealityKeypair: %v", err)
	}
	privRaw, err := base64.RawURLEncoding.DecodeString(priv)
	if err != nil || len(privRaw) != 32 {
		t.Fatalf("invalid reality private key: len=%d err=%v", len(privRaw), err)
	}
	pubRaw, err := base64.RawURLEncoding.DecodeString(pub)
	if err != nil || len(pubRaw) != 32 {
		t.Fatalf("invalid reality public key: len=%d err=%v", len(pubRaw), err)
	}
	ecdhPriv, err := ecdh.X25519().NewPrivateKey(privRaw)
	if err != nil {
		t.Fatalf("parse generated X25519 private key: %v", err)
	}
	if !bytes.Equal(ecdhPriv.PublicKey().Bytes(), pubRaw) {
		t.Fatalf("reality public key does not match derived X25519 public key")
	}

	uuid, err := GenerateUUID()
	if err != nil {
		t.Fatalf("GenerateUUID: %v", err)
	}
	uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuidRe.MatchString(uuid) {
		t.Fatalf("invalid UUIDv4: %q", uuid)
	}

	for _, tc := range []struct {
		method  string
		wantLen int
		wantErr bool
	}{
		{method: "2022-blake3-aes-128-gcm", wantLen: 16},
		{method: "2022-blake3-aes-256-gcm", wantLen: 32},
		{method: "2022-blake3-chacha20-poly1305", wantLen: 32},
		{method: "aes-256-gcm", wantErr: true},
	} {
		t.Run(tc.method, func(t *testing.T) {
			k, err := GenerateSS2022Key(tc.method)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tc.method)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			raw, err := base64.StdEncoding.DecodeString(k)
			if err != nil {
				t.Fatalf("decode ss2022 key: %v", err)
			}
			if len(raw) != tc.wantLen {
				t.Fatalf("decoded key length = %d, want %d", len(raw), tc.wantLen)
			}
		})
	}
}

func TestGenerateECHKeypair(t *testing.T) {
	const sampleOut = `-----BEGIN ECH CONFIGS-----
AAAA
-----END ECH CONFIGS-----
-----BEGIN ECH KEYS-----
BBBB
-----END ECH KEYS-----
`
	runner := &fakeRunner{stdout: []byte(sampleOut)}
	mgr := NewManager("/usr/local/bin/sing-box")
	mgr.Runner = runner

	keyPEM, cfgPEM, err := mgr.GenerateECHKeypair(context.Background())
	if err != nil {
		t.Fatalf("GenerateECHKeypair default: %v", err)
	}
	if got := strings.Join(runner.calls[0][1:], " "); got != "generate ech-keypair cloudflare-ech.com" {
		t.Fatalf("unexpected args: %v", runner.calls[0])
	}
	if !strings.Contains(keyPEM, "BEGIN ECH KEYS") || !strings.Contains(cfgPEM, "BEGIN ECH CONFIGS") {
		t.Fatalf("unexpected PEM blocks: key=%q cfg=%q", keyPEM, cfgPEM)
	}

	if _, _, err := mgr.GenerateECHKeypair(context.Background(), "ech.example.com"); err != nil {
		t.Fatalf("GenerateECHKeypair custom server name: %v", err)
	}
	if got := strings.Join(runner.calls[1][1:], " "); got != "generate ech-keypair ech.example.com" {
		t.Fatalf("unexpected custom args: %v", runner.calls[1])
	}

	mgr.Runner = &fakeRunner{stdout: []byte("invalid output")}
	if _, _, err := mgr.GenerateECHKeypair(context.Background()); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for invalid ECH output, got %d (%v)", app.ExitCodeOf(err), err)
	}

	mgr.Runner = &fakeRunner{stderr: []byte("boom"), err: errors.New("exit status 1")}
	if _, _, err := mgr.GenerateECHKeypair(context.Background()); app.ExitCodeOf(err) != app.ExitSystem {
		t.Fatalf("expected ExitSystem for runner failure, got %d (%v)", app.ExitCodeOf(err), err)
	}

	if _, _, err := mgr.GenerateECHKeypair(context.Background(), "-bad"); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for leading dash server name, got %d (%v)", app.ExitCodeOf(err), err)
	}
	if _, _, err := mgr.GenerateECHKeypair(context.Background(), "bad name.com"); app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected ExitValidation for whitespace server name, got %d (%v)", app.ExitCodeOf(err), err)
	}
}

func TestListReleasesPaginationAndPreSwapBackup(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			if r.URL.Query().Get("page") == "2" {
				_ = json.NewEncoder(w).Encode([]Release{{TagName: "v1.14.10"}})
				return
			}
			if r.URL.Query().Get("per_page") != "100" {
				http.Error(w, "missing per_page=100", http.StatusBadRequest)
				return
			}
			w.Header().Set("Link", `<`+srv.URL+`/releases?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]Release{{TagName: "v1.14.11"}})
		case "/releases/tags/v1.14.12":
			_ = json.NewEncoder(w).Encode(Release{
				TagName: "v1.14.12",
				Assets: []ReleaseAsset{
					{Name: "sing-box-1.14.12-linux-amd64.tar.gz", BrowserDownloadURL: srv.URL + "/bad.tar.gz"},
				},
			})
		case "/bad.tar.gz":
			_, _ = w.Write(buildTestTarGz(t, "sing-box-1.14.12-linux-amd64/sing-box", []byte("#!/bin/sh\necho 1.14.99\n")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(filepath.Join(t.TempDir(), "sing-box"))
	mgr.HTTPClient = srv.Client()
	mgr.ReleasesBaseURL = srv.URL + "/releases"
	mgr.GOOS = "linux"
	mgr.GOARCH = "amd64"

	rels, err := mgr.ListReleases(context.Background())
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if len(rels) != 2 || rels[0].TagName != "v1.14.11" || rels[1].TagName != "v1.14.10" {
		t.Fatalf("unexpected paginated releases: %+v", rels)
	}

	// Pre-swap verification fails on mismatched version without overwriting existing binary.
	orig := []byte("original-binary")
	if err := os.WriteFile(mgr.BinaryPath, orig, 0o755); err != nil {
		t.Fatalf("write original: %v", err)
	}
	if _, err := mgr.Install(context.Background(), InstallOptions{Version: "1.14.12"}); err == nil {
		t.Fatalf("expected error on version verification mismatch")
	}
	got, _ := os.ReadFile(mgr.BinaryPath)
	if !bytes.Equal(got, orig) {
		t.Fatalf("existing binary must not be overwritten on failed verify")
	}
}
