package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestCoreLogsStreamingAndFollowJSONRejection(t *testing.T) {
	env := newCLITestEnv(t, true)

	// --follow --json must be rejected with ExitUsage.
	code, out, errOut := env.exec("core", "logs", "--follow", "--json")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for --follow --json, got %d (out=%s err=%s)", code, out, errOut)
	}
	if !strings.Contains(out, "invalid_flag_combination") {
		t.Fatalf("expected invalid_flag_combination in json output, got %s", out)
	}

	// --follow streams directly to stdout.
	code, out, errOut = env.exec("core", "logs", "-f", "-n", "15")
	if code != app.ExitOK {
		t.Fatalf("expected ExitOK for core logs -f, got %d (out=%s err=%s)", code, out, errOut)
	}
	if !strings.Contains(out, "stream logs for "+sys.SingBoxServiceName+" (lines=15)") {
		t.Fatalf("unexpected streamed logs output: %q", out)
	}
}

func TestCompletionRegistersSbaioAlias(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")
	cases := []struct {
		shell string
		want  string
	}{
		{"bash", "complete -o default -F __start_sing-box-aio sbaio"},
		{"zsh", "compdef _sing-box-aio sbaio"},
		{"fish", "complete -c sbaio -w sing-box-aio"},
	}
	for _, tc := range cases {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"completion", tc.shell}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("completion %s exit=%d err=%s", tc.shell, code, errBuf.String())
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("completion %s missing alias line %q", tc.shell, tc.want)
		}
	}
}

func TestSubShowSelfHostedBaseURLFallback(t *testing.T) {
	env := newCLITestEnv(t, true)
	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Server.IPv4 = "203.0.113.10"
	st.Routing.Ruleset.Mirror = "self-hosted"
	st.Subscription.Server.Enabled = true
	st.Subscription.Server.Listen = "0.0.0.0:39481"
	st.Subscription.Server.TLSMode = "none"
	st.Subscription.Server.Token = "tok-fallback-123"
	st.Subscription.Server.PublicURL = ""
	if err := state.NewStore(env.statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	code, out, errOut := env.exec("sub", "show", "--format", "sbox")
	if code != app.ExitOK {
		t.Fatalf("sub show sbox exit=%d out=%s err=%s", code, out, errOut)
	}
	wantURL := service.ResolveSubscriptionBaseURL(st)
	if wantURL == "" {
		t.Fatalf("expected non-empty resolved base URL")
	}
	if !strings.Contains(out, wantURL) {
		t.Fatalf("expected resolved base URL %q in sbox output:\n%s", wantURL, out)
	}
}

func TestNormalizeErrorPreservesDomainPermissionCodeAndRootOmitsSudoHint(t *testing.T) {
	domErr := app.PermissionError("self_update_permission_denied", "cannot write /usr/local/bin", os.ErrPermission)
	norm := normalizeError(domErr)
	if norm.Code != "self_update_permission_denied" || norm.Message != "cannot write /usr/local/bin" {
		t.Fatalf("expected domain permission code/message preserved, got code=%q msg=%q", norm.Code, norm.Message)
	}

	// Raw os.ErrPermission falls back to generic permission_denied.
	rawNorm := normalizeError(os.ErrPermission)
	if rawNorm.Code != "permission_denied" || rawNorm.Message != permissionDeniedMessage {
		t.Fatalf("expected generic permission_denied, got code=%q msg=%q", rawNorm.Code, rawNorm.Message)
	}

	// Wrapped domain permission error still preserves code.
	wrapped := errors.Join(errors.New("outer"), domErr)
	wNorm := normalizeError(wrapped)
	if wNorm.Code != "self_update_permission_denied" {
		t.Fatalf("expected wrapped domain permission code preserved, got %q", wNorm.Code)
	}

	// When uid == 0, sudo hint must NOT be appended.
	rootOpts := &Options{
		StatePath:    filepath.Join(t.TempDir(), "state.json"),
		EffectiveUID: func() int { return 0 },
		RuntimeGOOS:  "linux",
		IsTTY:        func() bool { return false },
		ServiceFactory: func(string) *service.Service {
			return nil
		},
	}
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), rootOpts, []string{"--json"}, &out, &errBuf)
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for root --json, got %d (out=%s err=%s)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "json_requires_subcommand") {
		t.Fatalf("expected json_requires_subcommand, got %s", out.String())
	}

	// Execute with nil opts must still format --json errors as JSON.
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), nil, []string{"--json"}, &out, &errBuf)
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for nil opts --json, got %d", code)
	}
	var resp app.JSONResponse
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("expected valid JSON error response when opts==nil, got %q (%v)", out.String(), err)
	}
	if resp.OK || resp.Error == nil {
		t.Fatalf("expected error envelope, got %+v", resp)
	}

	// Confirm root JSON error omits sudo hint.
	rootPermErr := app.PermissionError("custom_perm", "denied by policy", os.ErrPermission)
	rootPermOpts := &Options{
		StatePath:    filepath.Join(t.TempDir(), "state.json"),
		EffectiveUID: func() int { return 0 },
		RuntimeGOOS:  "linux",
		IsTTY:        func() bool { return false },
		RunTUI:       func(context.Context, *Options) error { return rootPermErr },
	}
	// Trigger via RunTUI with IsTTY=true and --json=false.
	rootPermOpts.IsTTY = func() bool { return true }
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), rootPermOpts, nil, &out, &errBuf)
	if code != app.ExitPermission {
		t.Fatalf("expected ExitPermission, got %d", code)
	}
	if strings.Contains(errBuf.String(), "sudo sbaio") {
		t.Fatalf("expected no sudo hint when uid==0, got %s", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "custom_perm") {
		t.Fatalf("expected custom_perm code preserved, got %s", errBuf.String())
	}
}

func TestIsSystemManagedPathResolvesRelative(t *testing.T) {
	if !isSystemManagedPath("") {
		t.Fatalf("empty path should be system-managed")
	}
	tmp := t.TempDir()
	if isSystemManagedPath(filepath.Join(tmp, "state.json")) {
		t.Fatalf("temp dir path should not be system-managed")
	}
	// Relative path under /etc (via Chdir) must be detected as system-managed.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir("/etc"); err != nil {
		t.Skipf("cannot chdir /etc: %v", err)
	}
	defer func() { _ = os.Chdir(origWD) }()
	if !isSystemManagedPath("sing-box-aio/state.json") {
		t.Fatalf("relative path under /etc should be system-managed")
	}
}

func TestSplitCommandArgs(t *testing.T) {
	cases := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{`vi`, []string{"vi"}, false},
		{`code --wait`, []string{"code", "--wait"}, false},
		{`vim -u NONE`, []string{"vim", "-u", "NONE"}, false},
		{`"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code" --wait`,
			[]string{"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code", "--wait"}, false},
		{`editor 'arg with spaces' "a\"b"`, []string{"editor", "arg with spaces", `a"b`}, false},
		{`unterminated "quote`, nil, true},
		{`trailing \`, nil, true},
	}
	for _, tc := range cases {
		got, err := splitCommandArgs(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("splitCommandArgs(%q): expected error, got %v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("splitCommandArgs(%q): unexpected error: %v", tc.in, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("splitCommandArgs(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}

func TestRouteClientOptSetUnifiedSchemaAndApply(t *testing.T) {
	env := newCLITestEnv(t, true)

	// Profile-only with --apply must return unified schema including both profile and network.
	code, out, errOut := env.exec("route", "client-opt", "set", "--block-ads=true", "--apply", "--json")
	mustOK(t, code, out, errOut, "route client-opt set --block-ads --apply")

	var resp struct {
		OK   bool                    `json:"ok"`
		Data routeClientOptSetOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("decode unified json: %v\n%s", err, out)
	}
	if !resp.OK || resp.Data.Profile == nil || resp.Data.Network == nil || resp.Data.Network.Apply == nil {
		t.Fatalf("expected profile + network + apply in unified response, got %+v", resp.Data)
	}

	// Network-only returns same top-level schema.
	code, out, errOut = env.exec("route", "client-opt", "set", "--output-ip-mode=v4", "--json")
	mustOK(t, code, out, errOut, "route client-opt set --output-ip-mode")
	resp = struct {
		OK   bool                    `json:"ok"`
		Data routeClientOptSetOutput `json:"data"`
	}{}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("decode network unified json: %v\n%s", err, out)
	}
	if !resp.OK || resp.Data.Network == nil || resp.Data.Profile != nil {
		t.Fatalf("expected network only in unified response, got %+v", resp.Data)
	}
}

func TestProtoPortFlagValidation(t *testing.T) {
	env := newCLITestEnv(t, true)

	for _, args := range [][]string{
		{"proto", "enable", "vless_httpupgrade_ech", "--cdn-port"},
		{"port", "set", "vless_httpupgrade_ech", "2053", "--cdn-port"},
		{"port", "set", "vless_httpupgrade_ech", "--random", "--force"},
	} {
		code, out, errOut := env.exec(args...)
		if code != app.ExitUsage {
			t.Fatalf("%v: expected ExitUsage, got %d (out=%s err=%s)", args, code, out, errOut)
		}
		if !strings.Contains(errOut, "invalid_flag_combination") {
			t.Fatalf("%v: expected invalid_flag_combination in stderr, got %s", args, errOut)
		}
	}
}

func TestCertSyncPartialFailureExitsNonZeroAndEmitsReport(t *testing.T) {
	env := newCLITestEnv(t, true)

	// Start a server that always fails with 500 so cert sync reports an item error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Certificates.Managed = append(st.Certificates.Managed, state.ManagedCert{
		Tag:        "failing-remote",
		Mode:       "copy",
		SourceType: "http",
		CertPath:   filepath.Join(env.certDir, "failing-remote", "fullchain.pem"),
		KeyPath:    filepath.Join(env.certDir, "failing-remote", "privkey.pem"),
		Remote: &state.ManagedCertRemote{
			Endpoint:      srv.URL,
			CertKey:       "fullchain.pem",
			KeyKey:        "privkey.pem",
			AllowInsecure: true,
		},
	})
	if err := state.NewStore(env.statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	// JSON mode: non-zero exit AND single envelope containing full report data.
	code, out, errOut := env.exec("cert", "sync", "--tag", "failing-remote", "--json")
	if code != app.ExitSystem {
		t.Fatalf("cert sync partial failure json exit=%d want=%d (out=%s err=%s)", code, app.ExitSystem, out, errOut)
	}
	var resp struct {
		OK    bool                    `json:"ok"`
		Data  *service.CertSyncReport `json:"data"`
		Error *app.ErrorDetail        `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("decode cert sync json: %v\n%s", err, out)
	}
	if resp.OK || resp.Error == nil || resp.Error.Code != "cert_sync_partial_failed" {
		t.Fatalf("unexpected cert sync error envelope: %+v", resp)
	}
	if resp.Data == nil || len(resp.Data.Results) != 1 || resp.Data.Results[0].ErrorMessage == "" {
		t.Fatalf("expected full report data in cert sync json error, got %+v", resp.Data)
	}

	// Human mode: non-zero exit AND prints report summary.
	code, out, errOut = env.exec("cert", "sync", "--tag", "failing-remote")
	if code != app.ExitSystem {
		t.Fatalf("cert sync partial failure human exit=%d want=%d", code, app.ExitSystem)
	}
	if !strings.Contains(out, "failing-remote: error:") {
		t.Fatalf("expected failing-remote error line in human output:\n%s", out)
	}
}

func TestCertProviderCloudflareOriginCAOmitsChallenge(t *testing.T) {
	env := newCLITestEnv(t, true)
	code, out, errOut := env.exec("cert", "provider", "add", "cf-origin",
		"--type", "cloudflare_origin_ca",
		"--domain", "example.com",
		"--origin-ca-key", "v1.0-test-key",
		"--json")
	mustOK(t, code, out, errOut, "cert provider add cloudflare_origin_ca")

	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	for _, p := range st.Certificates.Providers {
		if p.Tag == "cf-origin" {
			if p.Challenge != "" {
				t.Fatalf("expected empty challenge for cloudflare_origin_ca, got %q", p.Challenge)
			}
			return
		}
	}
	t.Fatalf("provider cf-origin not found in state")
}

func TestDoctorBoundsValidation(t *testing.T) {
	env := newCLITestEnv(t, true)
	for _, args := range [][]string{
		{"doctor", "--port", "0"},
		{"doctor", "--port", "65536"},
		{"doctor", "--count", "0"},
		{"doctor", "--count", "51"},
	} {
		code, _, _ := env.exec(args...)
		if code != app.ExitUsage {
			t.Fatalf("%v: expected ExitUsage, got %d", args, code)
		}
	}
}

func TestInitSummaryHonorsDisableNAT64AndSudoSubHint(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Server.NAT64Enabled = false
	if err := state.NewStore(statePath).Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	var buf bytes.Buffer
	res := &service.InitResult{
		StatePath:  statePath,
		ConfigPath: filepath.Join(dir, "config.json"),
		Host: sys.HostInfo{
			IPv6Only:   true,
			PublicIPv6: "2001:db8::1",
		},
	}
	if err := renderInitHumanSummary(&buf, statePath, res); err != nil {
		t.Fatalf("renderInitHumanSummary: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "已关闭 NAT64 兼容") {
		t.Fatalf("expected NAT64 disabled summary, got:\n%s", out)
	}
	if !strings.Contains(out, "sudo sbaio sub show --format qr") || !strings.Contains(out, "sudo sbaio sub show --format sbox") {
		t.Fatalf("expected sudo prefix on sub show hints, got:\n%s", out)
	}
}

func TestUninstallReadsFromCmdStdin(t *testing.T) {
	env := newCLITestEnv(t, true)
	opts := &Options{
		StatePath: env.statePath,
		IsTTY:     func() bool { return true },
		ServiceFactory: func(string) *service.Service {
			return env.svc
		},
	}
	cmd := NewRootCommand(opts)
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetIn(strings.NewReader("n\n"))
	cmd.SetArgs([]string{"uninstall"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("uninstall cancel via cmd stdin failed: %v", err)
	}
	if !strings.Contains(out.String(), "已取消卸载") {
		t.Fatalf("expected cancel message, got %q", out.String())
	}
	// Ensure unused import check isn't triggered.
	_ = io.Discard
}
