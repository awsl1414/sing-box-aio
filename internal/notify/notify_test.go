package notify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func assertNoSecretLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		msg := cur.Error()
		for _, secret := range secrets {
			if secret == "" {
				continue
			}
			if strings.Contains(msg, secret) {
				t.Errorf("error chain leaked secret %q in %q", secret, msg)
			}
			if esc := url.QueryEscape(secret); esc != secret && strings.Contains(msg, esc) {
				t.Errorf("error chain leaked query-escaped secret %q in %q", esc, msg)
			}
			if esc := url.PathEscape(secret); esc != secret && strings.Contains(msg, esc) {
				t.Errorf("error chain leaked path-escaped secret %q in %q", esc, msg)
			}
		}
	}
}

func TestNewGitLabClientValidation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     state.GitLabConfig
		wantErr bool
		wantURL string
		wantBr  string
	}{
		{
			name:    "defaults applied",
			cfg:     state.GitLabConfig{ProjectID: "12345", Token: "glpat-secret"},
			wantURL: DefaultGitLabBaseURL,
			wantBr:  "main",
		},
		{
			name:    "custom base url trailing slash trimmed",
			cfg:     state.GitLabConfig{BaseURL: "https://git.example.com/gitlab///", ProjectID: "grp/sub", Branch: "subs", Token: "glpat-abc"},
			wantURL: "https://git.example.com/gitlab",
			wantBr:  "subs",
		},
		{
			name:    "missing project_id",
			cfg:     state.GitLabConfig{Token: "glpat-secret"},
			wantErr: true,
		},
		{
			name:    "missing token",
			cfg:     state.GitLabConfig{ProjectID: "12345"},
			wantErr: true,
		},
		{
			name:    "whitespace in token",
			cfg:     state.GitLabConfig{ProjectID: "12345", Token: "glpat bad"},
			wantErr: true,
		},
		{
			name:    "invalid scheme",
			cfg:     state.GitLabConfig{BaseURL: "ftp://git.example.com", ProjectID: "12345", Token: "glpat-secret"},
			wantErr: true,
		},
		{
			name:    "missing host",
			cfg:     state.GitLabConfig{BaseURL: "https://", ProjectID: "12345", Token: "glpat-secret"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewGitLabClient(tc.cfg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("expected ExitValidation (%d), got %d (%v)", app.ExitValidation, app.ExitCodeOf(err), err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if client.baseURL != tc.wantURL {
				t.Errorf("baseURL = %q, want %q", client.baseURL, tc.wantURL)
			}
			if client.branch != tc.wantBr {
				t.Errorf("branch = %q, want %q", client.branch, tc.wantBr)
			}
		})
	}
}

func TestGitLabPushFilesScenarios(t *testing.T) {
	const token = "glpat-super-secret-token-123"

	t.Run("mixed create update skip with group/project encoding", func(t *testing.T) {
		var commitCalls int
		var gotCommitReq gitLabCommitRequest
		var gotRawPaths []string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("PRIVATE-TOKEN"); got != token {
				t.Errorf("PRIVATE-TOKEN = %q, want %q", got, token)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			gotRawPaths = append(gotRawPaths, r.URL.EscapedPath())

			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.EscapedPath(), "/repository/files/"):
				if r.URL.Query().Get("ref") != "vps-01" {
					t.Errorf("ref = %q, want vps-01", r.URL.Query().Get("ref"))
				}
				switch {
				case strings.HasSuffix(r.URL.EscapedPath(), "/singbox.json"):
					w.WriteHeader(http.StatusNotFound)
				case strings.HasSuffix(r.URL.EscapedPath(), "/mihomo.yaml"):
					_ = json.NewEncoder(w).Encode(gitLabFileResponse{
						Encoding: "base64",
						Content:  base64.StdEncoding.EncodeToString([]byte("old-mihomo")),
					})
				case strings.HasSuffix(r.URL.EscapedPath(), "/links.txt"):
					_ = json.NewEncoder(w).Encode(gitLabFileResponse{
						Encoding: "base64",
						Content:  base64.StdEncoding.EncodeToString([]byte("vless://same")),
					})
				case strings.HasSuffix(r.URL.EscapedPath(), "/sub%2Fbase64.txt"):
					_ = json.NewEncoder(w).Encode(gitLabFileResponse{
						Encoding: "text",
						Content:  "old-b64",
					})
				default:
					t.Errorf("unexpected GET path: %s", r.URL.EscapedPath())
					w.WriteHeader(http.StatusNotFound)
				}
			case r.Method == http.MethodPost && r.URL.EscapedPath() == "/gitlab/api/v4/projects/my-group%2Fmy-subs/repository/commits":
				commitCalls++
				if err := json.NewDecoder(r.Body).Decode(&gotCommitReq); err != nil {
					t.Errorf("decode commit request: %v", err)
				}
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(gitLabCommitResponse{
					ID:      "abcdef1234567890",
					ShortID: "abcdef12",
				})
			default:
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
				w.WriteHeader(http.StatusBadRequest)
			}
		}))
		defer srv.Close()

		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   srv.URL + "/gitlab",
			ProjectID: "my-group/my-subs",
			Branch:    "vps-01",
			Token:     token,
		}, WithGitLabHTTPClient(srv.Client()))
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}

		res, err := client.PushFiles(context.Background(), []GitLabFile{
			{Path: "singbox.json", Content: `{"outbounds":[]}`},
			{Path: "mihomo.yaml", Content: "new-mihomo"},
			{Path: "links.txt", Content: "vless://same"},
			{Path: "sub/base64.txt", Content: "new-b64"},
		}, "chore(sub): sync")
		if err != nil {
			t.Fatalf("PushFiles: %v", err)
		}

		if commitCalls != 1 {
			t.Fatalf("commitCalls = %d, want 1", commitCalls)
		}
		if res.Skipped {
			t.Errorf("expected Skipped=false")
		}
		if res.CommitID != "abcdef1234567890" || res.ShortID != "abcdef12" {
			t.Errorf("unexpected commit result: %+v", res)
		}
		if gotCommitReq.Branch != "vps-01" || gotCommitReq.CommitMessage != "chore(sub): sync" {
			t.Errorf("unexpected commit metadata: %+v", gotCommitReq)
		}
		if len(gotCommitReq.Actions) != 3 {
			t.Fatalf("len(actions) = %d, want 3: %+v", len(gotCommitReq.Actions), gotCommitReq.Actions)
		}
		wantActions := map[string]string{
			"singbox.json":   "create",
			"mihomo.yaml":    "update",
			"sub/base64.txt": "update",
		}
		for _, a := range gotCommitReq.Actions {
			if wantActions[a.FilePath] != a.Action {
				t.Errorf("action for %s = %q, want %q", a.FilePath, a.Action, wantActions[a.FilePath])
			}
		}
		if len(res.SkippedFiles) != 1 || res.SkippedFiles[0] != "links.txt" {
			t.Errorf("SkippedFiles = %v, want [links.txt]", res.SkippedFiles)
		}
		wantLinks := []GitLabFileLink{
			{Path: "singbox.json", RawURL: srv.URL + "/gitlab/api/v4/projects/my-group%2Fmy-subs/repository/files/singbox.json/raw?ref=vps-01"},
			{Path: "mihomo.yaml", RawURL: srv.URL + "/gitlab/api/v4/projects/my-group%2Fmy-subs/repository/files/mihomo.yaml/raw?ref=vps-01"},
			{Path: "links.txt", RawURL: srv.URL + "/gitlab/api/v4/projects/my-group%2Fmy-subs/repository/files/links.txt/raw?ref=vps-01"},
			{Path: "sub/base64.txt", RawURL: srv.URL + "/gitlab/api/v4/projects/my-group%2Fmy-subs/repository/files/sub%2Fbase64.txt/raw?ref=vps-01"},
		}
		if len(res.FileLinks) != len(wantLinks) {
			t.Fatalf("len(FileLinks) = %d, want %d: %+v", len(res.FileLinks), len(wantLinks), res.FileLinks)
		}
		for i, want := range wantLinks {
			got := res.FileLinks[i]
			if got != want {
				t.Errorf("FileLinks[%d] = %+v, want %+v", i, got, want)
			}
			if strings.Contains(got.RawURL, token) || strings.Contains(got.RawURL, "private_token") {
				t.Errorf("FileLinks[%d].RawURL leaked token: %q", i, got.RawURL)
			}
			if got.AuthRawURL != "" {
				t.Errorf("FileLinks[%d].AuthRawURL = %q, want empty", i, got.AuthRawURL)
			}
		}
		rawJSON, err := json.Marshal(res.FileLinks)
		if err != nil {
			t.Fatalf("marshal FileLinks: %v", err)
		}
		if strings.Contains(string(rawJSON), "auth_raw_url") || strings.Contains(string(rawJSON), token) {
			t.Errorf("marshaled FileLinks leaked auth_raw_url or token: %s", string(rawJSON))
		}
		foundEncodedProject := false
		for _, p := range gotRawPaths {
			if strings.Contains(p, "/projects/my-group%2Fmy-subs/") {
				foundEncodedProject = true
				break
			}
		}
		if !foundEncodedProject {
			t.Errorf("expected encoded group/project path in %v", gotRawPaths)
		}
	})

	t.Run("all unchanged skips commit", func(t *testing.T) {
		commitCalled := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				commitCalled = true
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(gitLabFileResponse{
				Encoding: "base64",
				Content:  base64.StdEncoding.EncodeToString([]byte("unchanged")),
			})
		}))
		defer srv.Close()

		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   srv.URL,
			ProjectID: "42",
			Token:     token,
		}, WithGitLabHTTPClient(srv.Client()))
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}

		res, err := client.PushFiles(context.Background(), []GitLabFile{
			{Path: "links.txt", Content: "unchanged"},
		}, "")
		if err != nil {
			t.Fatalf("PushFiles: %v", err)
		}
		if commitCalled {
			t.Fatalf("POST /commits should not be called when all files are unchanged")
		}
		if !res.Skipped || len(res.SkippedFiles) != 1 {
			t.Fatalf("unexpected result: %+v", res)
		}
		wantRawURL := srv.URL + "/api/v4/projects/42/repository/files/links.txt/raw?ref=main"
		if len(res.FileLinks) != 1 || res.FileLinks[0].Path != "links.txt" || res.FileLinks[0].RawURL != wantRawURL || res.FileLinks[0].AuthRawURL != "" {
			t.Fatalf("unexpected FileLinks on skipped push: %+v", res.FileLinks)
		}
		if strings.Contains(res.FileLinks[0].RawURL, token) || strings.Contains(res.FileLinks[0].RawURL, "private_token") {
			t.Errorf("skipped FileLinks RawURL leaked token: %q", res.FileLinks[0].RawURL)
		}
	})

	t.Run("minimal 200 stub falls back to update and non-utf8 uses base64", func(t *testing.T) {
		var gotAction gitLabCommitAction
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			var req gitLabCommitRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode: %v", err)
			}
			if len(req.Actions) == 1 {
				gotAction = req.Actions[0]
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"1111","short_id":"1111"}`))
		}))
		defer srv.Close()

		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   srv.URL,
			ProjectID: "42",
			Token:     token,
		}, WithGitLabHTTPClient(srv.Client()))
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}

		raw := string([]byte{0xff, 0xfe, 0x01})
		_, err = client.PushFiles(context.Background(), []GitLabFile{
			{Path: "blob.bin", Content: raw},
		}, "")
		if err != nil {
			t.Fatalf("PushFiles: %v", err)
		}
		if gotAction.Action != "update" || gotAction.Encoding != "base64" {
			t.Errorf("gotAction = %+v, want update/base64", gotAction)
		}
	})

	t.Run("file validation errors", func(t *testing.T) {
		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   "https://git.example.com",
			ProjectID: "42",
			Token:     token,
		})
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}

		cases := []struct {
			name  string
			files []GitLabFile
		}{
			{name: "empty list", files: nil},
			{name: "empty path", files: []GitLabFile{{Path: " ", Content: "x"}}},
			{name: "leading slash", files: []GitLabFile{{Path: "/a.txt", Content: "x"}}},
			{name: "trailing slash", files: []GitLabFile{{Path: "dir/", Content: "x"}}},
			{name: "traversal segment", files: []GitLabFile{{Path: "a/../b.txt", Content: "x"}}},
			{name: "backslash", files: []GitLabFile{{Path: `a\b.txt`, Content: "x"}}},
			{name: "duplicate path", files: []GitLabFile{{Path: "a.txt", Content: "1"}, {Path: "a.txt", Content: "2"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := client.PushFiles(context.Background(), tc.files, "msg")
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("exit code = %d, want %d (%v)", app.ExitCodeOf(err), app.ExitValidation, err)
				}
			})
		}
	})

	t.Run("api errors and token redaction", func(t *testing.T) {
		cases := []struct {
			name       string
			probeCode  int
			probeBody  string
			commitCode int
			commitBody string
			wantSubstr string
		}{
			{
				name:       "probe 401 echoes token",
				probeCode:  http.StatusUnauthorized,
				probeBody:  `{"message":"401 Unauthorized for ` + token + `"}`,
				wantSubstr: "HTTP 401",
			},
			{
				name:       "commit 422 object message echoes token",
				probeCode:  http.StatusNotFound,
				commitCode: http.StatusUnprocessableEntity,
				commitBody: `{"message":{"branch":["bad ` + token + `"]}}`,
				wantSubstr: "HTTP 422",
			},
			{
				name:       "commit 500 plain body echoes token",
				probeCode:  http.StatusNotFound,
				commitCode: http.StatusInternalServerError,
				commitBody: "boom " + token,
				wantSubstr: "HTTP 500",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet {
						w.WriteHeader(tc.probeCode)
						_, _ = w.Write([]byte(tc.probeBody))
						return
					}
					w.WriteHeader(tc.commitCode)
					_, _ = w.Write([]byte(tc.commitBody))
				}))
				defer srv.Close()

				client, err := NewGitLabClient(state.GitLabConfig{
					BaseURL:   srv.URL,
					ProjectID: "42",
					Token:     token,
				}, WithGitLabHTTPClient(srv.Client()))
				if err != nil {
					t.Fatalf("NewGitLabClient: %v", err)
				}
				_, err = client.PushFiles(context.Background(), []GitLabFile{{Path: "links.txt", Content: "x"}}, "msg")
				assertNoSecretLeak(t, err, token)
				if !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Errorf("error %q missing %q", err.Error(), tc.wantSubstr)
				}
				if !strings.Contains(err.Error(), state.RedactedValue) {
					t.Errorf("error %q missing redaction placeholder", err.Error())
				}
			})
		}
	})

	t.Run("transport error redacts token and keeps deadline sentinel", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, &url.Error{
					Op:  "Get",
					URL: "https://git.example.com/api?private_token=" + token,
					Err: context.DeadlineExceeded,
				}
			}),
		}
		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   "https://git.example.com",
			ProjectID: "42",
			Token:     token,
		}, WithGitLabHTTPClient(httpClient))
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}
		_, err = client.PushFiles(context.Background(), []GitLabFile{{Path: "links.txt", Content: "x"}}, "msg")
		assertNoSecretLeak(t, err, token)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("expected context.DeadlineExceeded sentinel, got %v", err)
		}
	})

	t.Run("default http client refuses redirect without leaking PRIVATE-TOKEN", func(t *testing.T) {
		var targetHits atomic.Int32
		var leakedToken atomic.Value
		targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			if tok := r.Header.Get("PRIVATE-TOKEN"); tok != "" {
				leakedToken.Store(tok)
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer targetSrv.Close()

		originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, targetSrv.URL+"/stolen", http.StatusFound)
		}))
		defer originSrv.Close()

		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   originSrv.URL,
			ProjectID: "42",
			Token:     token,
		})
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}
		if client.httpClient == nil || client.httpClient.CheckRedirect == nil {
			t.Fatal("expected default httpClient with CheckRedirect")
		}
		if err := client.httpClient.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
			t.Fatalf("CheckRedirect returned %v, want http.ErrUseLastResponse", err)
		}

		_, err = client.PushFiles(context.Background(), []GitLabFile{{Path: "links.txt", Content: "x"}}, "msg")
		if err == nil {
			t.Fatal("expected error on 302 redirect, got nil")
		}
		if !strings.Contains(err.Error(), "HTTP 302") {
			t.Errorf("expected HTTP 302 error, got %v", err)
		}
		if hits := targetHits.Load(); hits != 0 {
			t.Fatalf("redirect target was hit %d times (PRIVATE-TOKEN=%v), want 0", hits, leakedToken.Load())
		}
	})

	t.Run("default http client refuses commit redirect without leaking PRIVATE-TOKEN", func(t *testing.T) {
		var targetHits atomic.Int32
		targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.WriteHeader(http.StatusCreated)
		}))
		defer targetSrv.Close()

		originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			http.Redirect(w, r, targetSrv.URL+"/stolen-commit", http.StatusTemporaryRedirect)
		}))
		defer originSrv.Close()

		client, err := NewGitLabClient(state.GitLabConfig{
			BaseURL:   originSrv.URL,
			ProjectID: "42",
			Token:     token,
		})
		if err != nil {
			t.Fatalf("NewGitLabClient: %v", err)
		}
		_, err = client.PushFiles(context.Background(), []GitLabFile{{Path: "links.txt", Content: "x"}}, "msg")
		if err == nil {
			t.Fatal("expected error on 307 redirect, got nil")
		}
		if !strings.Contains(err.Error(), "HTTP 307") {
			t.Errorf("expected HTTP 307 error, got %v", err)
		}
		if hits := targetHits.Load(); hits != 0 {
			t.Fatalf("redirect target was hit %d times, want 0", hits)
		}
	})
}

func TestBuildGitLabRawURL(t *testing.T) {
	const specialToken = "glpat-a+b/c=d&e"

	tests := []struct {
		name      string
		cfg       state.GitLabConfig
		filePath  string
		withToken bool
		wantURL   string
		wantErr   bool
	}{
		{
			name: "numeric project id default base url and branch without token",
			cfg: state.GitLabConfig{
				ProjectID: "12345",
				Token:     specialToken,
			},
			filePath:  "singbox.json",
			withToken: false,
			wantURL:   "https://gitlab.com/api/v4/projects/12345/repository/files/singbox.json/raw?ref=main",
		},
		{
			name: "nested group subgroup repo and subdirectory file without token",
			cfg: state.GitLabConfig{
				BaseURL:   "https://git.example.com/gitlab///",
				ProjectID: "org/sub-group/proxy-subs",
				Branch:    "vps/01 main",
				Token:     specialToken,
			},
			filePath:  "nodes/tokyo/mihomo.yaml",
			withToken: false,
			wantURL:   "https://git.example.com/gitlab/api/v4/projects/org%2Fsub-group%2Fproxy-subs/repository/files/nodes%2Ftokyo%2Fmihomo.yaml/raw?ref=vps%2F01+main",
		},
		{
			name: "withToken false allows empty token",
			cfg: state.GitLabConfig{
				ProjectID: "team/repo",
			},
			filePath:  "links.txt",
			withToken: false,
			wantURL:   "https://gitlab.com/api/v4/projects/team%2Frepo/repository/files/links.txt/raw?ref=main",
		},
		{
			name: "withToken true appends url-escaped private_token",
			cfg: state.GitLabConfig{
				BaseURL:   "https://git.example.com",
				ProjectID: "org/sub/repo",
				Branch:    "sub/prod",
				Token:     specialToken,
			},
			filePath:  "dir/base64.txt",
			withToken: true,
			wantURL:   "https://git.example.com/api/v4/projects/org%2Fsub%2Frepo/repository/files/dir%2Fbase64.txt/raw?ref=sub%2Fprod&private_token=" + url.QueryEscape(specialToken),
		},
		{
			name: "withToken true with empty token fails validation",
			cfg: state.GitLabConfig{
				ProjectID: "42",
			},
			filePath:  "singbox.json",
			withToken: true,
			wantErr:   true,
		},
		{
			name: "withToken true with whitespace token fails validation",
			cfg: state.GitLabConfig{
				ProjectID: "42",
				Token:     "glpat bad token",
			},
			filePath:  "singbox.json",
			withToken: true,
			wantErr:   true,
		},
		{
			name: "missing project id fails validation",
			cfg: state.GitLabConfig{
				Token: specialToken,
			},
			filePath:  "singbox.json",
			withToken: false,
			wantErr:   true,
		},
		{
			name: "invalid base url scheme fails validation",
			cfg: state.GitLabConfig{
				BaseURL:   "ftp://git.example.com",
				ProjectID: "42",
			},
			filePath:  "singbox.json",
			withToken: false,
			wantErr:   true,
		},
		{
			name: "path traversal rejected",
			cfg: state.GitLabConfig{
				ProjectID: "42",
				Token:     specialToken,
			},
			filePath:  "sub/../secret.txt",
			withToken: false,
			wantErr:   true,
		},
		{
			name: "leading slash rejected",
			cfg: state.GitLabConfig{
				ProjectID: "42",
			},
			filePath:  "/singbox.json",
			withToken: false,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildGitLabRawURL(tc.cfg, tc.filePath, tc.withToken)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got URL %q", got)
				}
				if app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("exit code = %d, want %d (%v)", app.ExitCodeOf(err), app.ExitValidation, err)
				}
				assertNoSecretLeak(t, err, tc.cfg.Token)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantURL {
				t.Errorf("BuildGitLabRawURL() = %q, want %q", got, tc.wantURL)
			}
			if !tc.withToken {
				if strings.Contains(got, "private_token") {
					t.Errorf("withToken=false URL must not contain private_token: %q", got)
				}
				if tc.cfg.Token != "" {
					if strings.Contains(got, tc.cfg.Token) || strings.Contains(got, url.QueryEscape(tc.cfg.Token)) || strings.Contains(got, url.PathEscape(tc.cfg.Token)) {
						t.Errorf("withToken=false URL leaked token: %q", got)
					}
				}
			}
		})
	}
}

func TestNewTelegramClientValidation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     state.TelegramConfig
		opts    []TelegramOption
		wantErr bool
		wantURL string
	}{
		{
			name:    "default base url",
			cfg:     state.TelegramConfig{BotToken: "123456:ABC-DEF", ChatID: "-100123"},
			wantURL: DefaultTelegramAPIBaseURL,
		},
		{
			name:    "custom base url trimmed",
			cfg:     state.TelegramConfig{BotToken: "123456:ABC-DEF", ChatID: "-100123"},
			opts:    []TelegramOption{WithTelegramAPIBaseURL("https://tg.proxy.example///")},
			wantURL: "https://tg.proxy.example",
		},
		{
			name:    "missing bot token",
			cfg:     state.TelegramConfig{ChatID: "-100123"},
			wantErr: true,
		},
		{
			name:    "whitespace in bot token",
			cfg:     state.TelegramConfig{BotToken: "123:bad token", ChatID: "-100123"},
			wantErr: true,
		},
		{
			name:    "missing chat id",
			cfg:     state.TelegramConfig{BotToken: "123456:ABC-DEF"},
			wantErr: true,
		},
		{
			name:    "invalid base url scheme",
			cfg:     state.TelegramConfig{BotToken: "123456:ABC-DEF", ChatID: "-100123"},
			opts:    []TelegramOption{WithTelegramAPIBaseURL("file:///tmp")},
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewTelegramClient(tc.cfg, tc.opts...)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("exit code = %d, want %d", app.ExitCodeOf(err), app.ExitValidation)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if client.apiBaseURL != tc.wantURL {
				t.Errorf("apiBaseURL = %q, want %q", client.apiBaseURL, tc.wantURL)
			}
		})
	}
}

func TestTelegramSendMessage(t *testing.T) {
	const botToken = "999888777:AAHsuperSecretBotTokenXYZ"

	t.Run("sends normal message with parse mode", func(t *testing.T) {
		var gotPath string
		var gotReq telegramSendMessageRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
				t.Errorf("decode body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(telegramAPIResponse{OK: true})
		}))
		defer srv.Close()

		client, err := NewTelegramClient(
			state.TelegramConfig{BotToken: botToken, ChatID: "-10042"},
			WithTelegramAPIBaseURL(srv.URL),
			WithTelegramHTTPClient(srv.Client()),
		)
		if err != nil {
			t.Fatalf("NewTelegramClient: %v", err)
		}
		if err := client.SendMessage(context.Background(), "hello world", "HTML"); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if gotPath != "/bot"+botToken+"/sendMessage" {
			t.Errorf("path = %q", gotPath)
		}
		if gotReq.ChatID != "-10042" || gotReq.Text != "hello world" || gotReq.ParseMode != "HTML" {
			t.Errorf("gotReq = %+v", gotReq)
		}
	})

	t.Run("splits messages exceeding 4096 UTF-16 code units", func(t *testing.T) {
		var received []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req telegramSendMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode body: %v", err)
			}
			received = append(received, req.Text)
			_ = json.NewEncoder(w).Encode(telegramAPIResponse{OK: true})
		}))
		defer srv.Close()

		client, err := NewTelegramClient(
			state.TelegramConfig{BotToken: botToken, ChatID: "12345"},
			WithTelegramAPIBaseURL(srv.URL),
			WithTelegramHTTPClient(srv.Client()),
		)
		if err != nil {
			t.Fatalf("NewTelegramClient: %v", err)
		}

		// 每个 emoji 占 2 个 UTF-16 码元；2500 个 emoji 共 5000 个 UTF-16 码元。
		line := strings.Repeat("A", 1500)
		text := strings.Join([]string{line, line, line}, "\n") + "\n" + strings.Repeat("🚀", 2500)
		if err := client.SendMessage(context.Background(), text, ""); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
		if len(received) < 3 {
			t.Fatalf("expected at least 3 chunks, got %d", len(received))
		}
		for i, chunk := range received {
			if n := utf16Len(chunk); n > maxTelegramMessageUTF16 {
				t.Errorf("chunk %d UTF-16 length = %d > %d", i, n, maxTelegramMessageUTF16)
			}
		}
	})

	t.Run("rejects empty text", func(t *testing.T) {
		client, _ := NewTelegramClient(state.TelegramConfig{BotToken: botToken, ChatID: "1"})
		if err := client.SendMessage(context.Background(), "   \n", ""); app.ExitCodeOf(err) != app.ExitValidation {
			t.Fatalf("expected ExitValidation, got %v", err)
		}
	})

	t.Run("api ok false and echoed token redaction", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
			want   string
		}{
			{
				name:   "http 200 ok false",
				status: http.StatusOK,
				body:   `{"ok":false,"error_code":400,"description":"Bad Request: leak /bot` + botToken + `/sendMessage"}`,
				want:   "code 400",
			},
			{
				name:   "http 401 unauthorized",
				status: http.StatusUnauthorized,
				body:   `{"ok":false,"error_code":401,"description":"Unauthorized ` + botToken + `"}`,
				want:   "code 401",
			},
			{
				name:   "invalid json body",
				status: http.StatusBadGateway,
				body:   "bad gateway /bot" + botToken + "/sendMessage",
				want:   "HTTP 502",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				client, err := NewTelegramClient(
					state.TelegramConfig{BotToken: botToken, ChatID: "123"},
					WithTelegramAPIBaseURL(srv.URL),
					WithTelegramHTTPClient(srv.Client()),
				)
				if err != nil {
					t.Fatalf("NewTelegramClient: %v", err)
				}
				err = client.SendMessage(context.Background(), "ping", "")
				assertNoSecretLeak(t, err, botToken)
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error %q missing %q", err.Error(), tc.want)
				}
			})
		}
	})

	t.Run("transport error redacts /bot<token>/ from url.Error", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, &url.Error{
					Op:  "Post",
					URL: "https://api.telegram.org/bot" + botToken + "/sendMessage",
					Err: errors.New("connection refused"),
				}
			}),
		}
		client, err := NewTelegramClient(
			state.TelegramConfig{BotToken: botToken, ChatID: "123"},
			WithTelegramHTTPClient(httpClient),
		)
		if err != nil {
			t.Fatalf("NewTelegramClient: %v", err)
		}
		err = client.SendMessage(context.Background(), "ping", "")
		assertNoSecretLeak(t, err, botToken)
		if !strings.Contains(err.Error(), "/bot"+state.RedactedValue+"/") {
			t.Errorf("expected redacted bot path in %q", err.Error())
		}
	})
}

func TestTelegramSendDocument(t *testing.T) {
	const botToken = "123456789:AAHdocSecretTokenABC"

	t.Run("uploads multipart document with sanitized filename and exact bytes", func(t *testing.T) {
		wantContent := []byte("{\"log\":{\"level\":\"info\"}}\n")
		var gotChatID, gotCaption, gotFilename string
		var gotFileBytes []byte

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/bot"+botToken+"/sendDocument" {
				t.Errorf("path = %q", r.URL.Path)
			}
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil {
				t.Fatalf("ParseMediaType: %v", err)
			}
			if mediaType != "multipart/form-data" {
				t.Fatalf("mediaType = %q, want multipart/form-data", mediaType)
			}
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("NextPart: %v", err)
				}
				data, err := io.ReadAll(p)
				if err != nil {
					t.Fatalf("ReadAll: %v", err)
				}
				switch p.FormName() {
				case "chat_id":
					gotChatID = string(data)
				case "caption":
					gotCaption = string(data)
				case "document":
					gotFilename = p.FileName()
					gotFileBytes = data
				}
			}
			_ = json.NewEncoder(w).Encode(telegramAPIResponse{OK: true})
		}))
		defer srv.Close()

		client, err := NewTelegramClient(
			state.TelegramConfig{BotToken: botToken, ChatID: "-10099"},
			WithTelegramAPIBaseURL(srv.URL),
			WithTelegramHTTPClient(srv.Client()),
		)
		if err != nil {
			t.Fatalf("NewTelegramClient: %v", err)
		}

		longCaption := strings.Repeat("测", 1200)
		if err := client.SendDocument(context.Background(), "/etc/tmp/singbox.json", wantContent, longCaption); err != nil {
			t.Fatalf("SendDocument: %v", err)
		}
		if gotChatID != "-10099" {
			t.Errorf("chat_id = %q, want -10099", gotChatID)
		}
		if gotFilename != "singbox.json" {
			t.Errorf("filename = %q, want singbox.json", gotFilename)
		}
		if string(gotFileBytes) != string(wantContent) {
			t.Errorf("file bytes = %q, want %q", gotFileBytes, wantContent)
		}
		if utf16Len(gotCaption) > maxTelegramCaptionUTF16 || !strings.HasSuffix(gotCaption, "...") {
			t.Errorf("unexpected truncated caption len=%d suffix=%q", utf16Len(gotCaption), gotCaption[len(gotCaption)-3:])
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		client, _ := NewTelegramClient(state.TelegramConfig{BotToken: botToken, ChatID: "1"})
		cases := []struct {
			name     string
			filename string
			content  []byte
		}{
			{name: "empty filename", filename: " ", content: []byte("a")},
			{name: "dot filename", filename: ".", content: []byte("a")},
			{name: "dotdot filename", filename: "..", content: []byte("a")},
			{name: "empty content", filename: "mihomo.yaml", content: nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := client.SendDocument(context.Background(), tc.filename, tc.content, ""); app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("expected ExitValidation, got %v", err)
				}
			})
		}
	})

	t.Run("document transport error redacts bot token", func(t *testing.T) {
		httpClient := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, &url.Error{
					Op:  "Post",
					URL: "https://api.telegram.org/bot" + botToken + "/sendDocument",
					Err: context.Canceled,
				}
			}),
		}
		client, err := NewTelegramClient(
			state.TelegramConfig{BotToken: botToken, ChatID: "1"},
			WithTelegramHTTPClient(httpClient),
		)
		if err != nil {
			t.Fatalf("NewTelegramClient: %v", err)
		}
		err = client.SendDocument(context.Background(), "mihomo.yaml", []byte("proxies: []"), "")
		assertNoSecretLeak(t, err, botToken)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled sentinel, got %v", err)
		}
	})
}

func TestAlertFormatters(t *testing.T) {
	t.Run("FormatCertExpiringAlert empty returns empty", func(t *testing.T) {
		if got := FormatCertExpiringAlert("sg-vps-01", nil); got != "" {
			t.Fatalf("expected empty string, got %q", got)
		}
	})

	t.Run("FormatCertExpiringAlert formats expiring today and expired", func(t *testing.T) {
		got := FormatCertExpiringAlert("sg-vps-01", []CertAlertItem{
			{Tag: "wildcard-r2", Domains: []string{"example.com", "*.example.com"}, DaysRemaining: 10, NotAfter: "2027-01-04T00:00:00Z"},
			{Tag: "edge", DaysRemaining: 0},
			{Tag: "legacy", DaysRemaining: -3},
		})
		for _, want := range []string{
			"sg-vps-01",
			"共 3 张证书",
			"wildcard-r2: 剩余 10 天",
			"example.com, *.example.com",
			"2027-01-04T00:00:00Z",
			"edge: 今日到期",
			"legacy: 已过期 3 天",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("FormatCertSyncAlert covers failure changed and unchanged", func(t *testing.T) {
		tests := []struct {
			name    string
			host    string
			tag     string
			changed bool
			errMsg  string
			wants   []string
		}{
			{
				name:   "failure",
				host:   "hk-01",
				tag:    "acme-main",
				errMsg: "timeout",
				wants:  []string{"失败", "hk-01", "acme-main", "timeout", "保留现用有效证书"},
			},
			{
				name:    "changed",
				host:    "hk-01",
				tag:     "acme-main",
				changed: true,
				wants:   []string{"更新", "hk-01", "acme-main", "平滑重载"},
			},
			{
				name:  "unchanged",
				host:  "",
				tag:   "",
				wants: []string{"unknown", "无变化", "跳过重载"},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := FormatCertSyncAlert(tc.host, tc.tag, tc.changed, tc.errMsg)
				for _, want := range tc.wants {
					if !strings.Contains(got, want) {
						t.Errorf("output missing %q:\n%s", want, got)
					}
				}
			})
		}
	})

	t.Run("FormatSubscriptionSummary", func(t *testing.T) {
		got := FormatSubscriptionSummary("jp-01", "https://sub.example.com/sub/tok", []string{"vless_reality", "hysteria2", "anytls"})
		for _, want := range []string{"jp-01", "已启用协议 (3)", "vless_reality, hysteria2, anytls", "https://sub.example.com/sub/tok"} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}

		empty := FormatSubscriptionSummary("", "", nil)
		for _, want := range []string{"unknown", "已启用协议: 无"} {
			if !strings.Contains(empty, want) {
				t.Errorf("output missing %q:\n%s", want, empty)
			}
		}
	})
}

func TestValidateHTTPBaseURLRejectsUserQueryFragment(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		secret string
	}{
		{name: "userinfo user and password", raw: "https://alice:s3cret@git.example.com", secret: "s3cret"},
		{name: "userinfo user only", raw: "https://glpat-in-url@git.example.com", secret: "glpat-in-url"},
		{name: "query string", raw: "https://git.example.com?private_token=qsecret", secret: "qsecret"},
		{name: "empty trailing query", raw: "https://git.example.com?"},
		{name: "fragment", raw: "https://git.example.com#fsecret", secret: "fsecret"},
		{name: "empty trailing fragment", raw: "https://git.example.com#"},
		{name: "subpath with query", raw: "https://git.example.com/gitlab?foo=bar"},
		{name: "subpath with fragment", raw: "https://git.example.com/gitlab#section"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateHTTPBaseURL(tc.raw, "base_url"); err == nil {
				t.Fatalf("validateHTTPBaseURL(%q) succeeded, want error", tc.raw)
			} else {
				if app.ExitCodeOf(err) != app.ExitValidation {
					t.Fatalf("exit code = %d, want %d (%v)", app.ExitCodeOf(err), app.ExitValidation, err)
				}
				if tc.secret != "" {
					assertNoSecretLeak(t, err, tc.secret)
				}
			}

			if _, err := NewGitLabClient(state.GitLabConfig{BaseURL: tc.raw, ProjectID: "42", Token: "glpat-ok"}); err == nil {
				t.Fatalf("NewGitLabClient accepted %q", tc.raw)
			} else if tc.secret != "" {
				assertNoSecretLeak(t, err, tc.secret)
			}

			if _, err := BuildGitLabRawURL(state.GitLabConfig{BaseURL: tc.raw, ProjectID: "42"}, "links.txt", false); err == nil {
				t.Fatalf("BuildGitLabRawURL accepted %q", tc.raw)
			} else if tc.secret != "" {
				assertNoSecretLeak(t, err, tc.secret)
			}

			if _, err := NewTelegramClient(state.TelegramConfig{BotToken: "123:abc", ChatID: "1"}, WithTelegramAPIBaseURL(tc.raw)); err == nil {
				t.Fatalf("NewTelegramClient accepted %q", tc.raw)
			} else if tc.secret != "" {
				assertNoSecretLeak(t, err, tc.secret)
			}
		})
	}
}

func TestTelegramDefaultClientRefusesRedirect(t *testing.T) {
	const botToken = "123456:AAHredirectSecret"
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_ = json.NewEncoder(w).Encode(telegramAPIResponse{OK: true})
	}))
	defer targetSrv.Close()

	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+r.URL.Path, http.StatusFound)
	}))
	defer originSrv.Close()

	client, err := NewTelegramClient(
		state.TelegramConfig{BotToken: botToken, ChatID: "123"},
		WithTelegramAPIBaseURL(originSrv.URL),
	)
	if err != nil {
		t.Fatalf("NewTelegramClient: %v", err)
	}
	if client.httpClient == nil || client.httpClient.CheckRedirect == nil {
		t.Fatal("expected default httpClient with CheckRedirect")
	}
	if err := client.httpClient.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("CheckRedirect returned %v, want http.ErrUseLastResponse", err)
	}
	err = client.SendMessage(context.Background(), "hello", "")
	if err == nil {
		t.Fatal("expected error on 302 redirect, got nil")
	}
	assertNoSecretLeak(t, err, botToken)
	if !strings.Contains(err.Error(), "HTTP 302") {
		t.Errorf("expected HTTP 302 error, got %v", err)
	}
	if hits := targetHits.Load(); hits != 0 {
		t.Fatalf("redirect target hit %d times, want 0", hits)
	}
}

func TestSplitTelegramMessageWhitespace(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		maxUnits int
		wantNil  bool
		wantAll  []string
	}{
		{
			name:     "empty string",
			text:     "",
			maxUnits: 10,
			wantNil:  true,
		},
		{
			name:     "only spaces and newlines",
			text:     "   \n\n\t\n   ",
			maxUnits: 4,
			wantNil:  true,
		},
		{
			name:     "leading blank lines exceeding maxUnits",
			text:     strings.Repeat("\n\n", 10) + "hello world",
			maxUnits: 6,
			wantAll:  []string{"hello", "world"},
		},
		{
			name:     "leading spaces exceeding maxUnits",
			text:     strings.Repeat(" ", 50) + "abc",
			maxUnits: 10,
			wantAll:  []string{"abc"},
		},
		{
			name:     "repeated blank lines between paragraphs",
			text:     "para1\n\n\n\n\n\npara2\n\n\n\npara3\n\n   ",
			maxUnits: 8,
			wantAll:  []string{"para1", "para2", "para3"},
		},
		{
			name:     "spaces between words with tight limit",
			text:     "  aa     bb     cc   ",
			maxUnits: 5,
			wantAll:  []string{"aa", "bb", "cc"},
		},
		{
			name:     "emoji at boundary after whitespace",
			text:     "\n\n  🚀🚀🚀",
			maxUnits: 2,
			wantAll:  []string{"🚀", "🚀", "🚀"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chunks := splitTelegramMessage(tc.text, tc.maxUnits)
			if tc.wantNil {
				if len(chunks) != 0 {
					t.Fatalf("expected no chunks, got %q", chunks)
				}
				return
			}
			if len(chunks) == 0 {
				t.Fatalf("expected chunks, got empty")
			}
			for i, c := range chunks {
				if strings.TrimSpace(c) == "" {
					t.Errorf("chunk %d is empty or whitespace-only: %q", i, c)
				}
				if tc.maxUnits > 0 && utf16Len(c) > tc.maxUnits {
					t.Errorf("chunk %d UTF-16 length %d > %d: %q", i, utf16Len(c), tc.maxUnits, c)
				}
			}
			if len(tc.wantAll) > 0 {
				for _, token := range tc.wantAll {
					found := false
					for _, c := range chunks {
						if strings.Contains(c, token) {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("token %q missing from chunks %q", token, chunks)
					}
				}
			}
		})
	}
}
