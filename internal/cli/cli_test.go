package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func testOptions(statePath string, isTTY bool) *Options {
	return &Options{
		BuildInfo: app.BuildInfo{
			Version:   "0.1.0-test",
			Commit:    "abc1234",
			BuildDate: "2026-12-25",
			GoVersion: "go1.26",
		},
		StatePath: statePath,
		IsTTY:     func() bool { return isTTY },
	}
}

func seedState(t *testing.T, path string) *state.State {
	t.Helper()
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() failed: %v", err)
	}
	if err := state.NewStore(path).Save(st); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}
	return st
}

func decodeEnvelope(t *testing.T, data []byte) app.JSONResponse {
	t.Helper()
	var env app.JSONResponse
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("invalid JSON envelope %q: %v", string(data), err)
	}
	return env
}

func TestRootNoArgTTYAndNonTTY(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")

	t.Run("non-TTY prints help and exits 0", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		opts := testOptions(statePath, false)
		opts.RunTUI = func(ctx context.Context, opts *Options) error {
			t.Fatalf("RunTUI must not be called in non-TTY mode")
			return nil
		}
		code := Execute(context.Background(), opts, []string{}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, app.ExitOK, errBuf.String())
		}
		if !strings.Contains(out.String(), "sing-box-aio") {
			t.Fatalf("expected help output, got %q", out.String())
		}
	})

	t.Run("TTY without RunTUI prints notice and help and exits 0", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		opts := testOptions(statePath, true)
		code := Execute(context.Background(), opts, []string{}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("exit code = %d, want %d", code, app.ExitOK)
		}
		if strings.Contains(out.String(), "M5") {
			t.Fatalf("unexpected outdated M5 notice in output: %q", out.String())
		}
		if !strings.Contains(out.String(), "未挂载交互界面") || !strings.Contains(out.String(), "sbaio --help") {
			t.Fatalf("expected updated TTY notice in output, got %q", out.String())
		}
	})

	t.Run("TTY invokes injected RunTUI hook", func(t *testing.T) {
		called := false
		var out, errBuf bytes.Buffer
		opts := testOptions(statePath, true)
		opts.RunTUI = func(ctx context.Context, opts *Options) error {
			called = true
			return nil
		}
		code := Execute(context.Background(), opts, []string{}, &out, &errBuf)
		if code != app.ExitOK || !called {
			t.Fatalf("code=%d called=%v, want code=0 called=true", code, called)
		}
	})
}

func TestVersionAndCompletion(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")

	t.Run("version json envelope", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"version", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, errBuf.String())
		}
		env := decodeEnvelope(t, out.Bytes())
		if !env.OK {
			t.Fatalf("expected ok=true, got %+v", env)
		}
		dataMap, ok := env.Data.(map[string]any)
		if !ok || dataMap["version"] != "0.1.0-test" || dataMap["commit"] != "abc1234" {
			t.Fatalf("unexpected version data: %#v", env.Data)
		}
	})

	t.Run("version plain text", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"version"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "0.1.0-test") {
			t.Fatalf("unexpected version text: %q", out.String())
		}
	})

	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run("completion "+shell, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Execute(context.Background(), testOptions(statePath, false), []string{"completion", shell}, &out, &errBuf)
			if code != app.ExitOK {
				t.Fatalf("completion %s exit code = %d, stderr=%s", shell, code, errBuf.String())
			}
			if out.Len() == 0 {
				t.Fatalf("completion %s produced empty output", shell)
			}
		})
	}

	t.Run("completion unsupported shell exits usage", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"completion", "tcsh", "--json"}, &out, &errBuf)
		if code != app.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, app.ExitUsage)
		}
		env := decodeEnvelope(t, out.Bytes())
		if env.OK || env.Error == nil || env.Error.Code != "unsupported_shell" {
			t.Fatalf("unexpected error envelope: %+v", env)
		}
	})
}

func TestStateShowExportImport(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")

	// Missing state returns ExitNotFound.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"state", "show", "--json"}, &out, &errBuf)
		if code != app.ExitNotFound {
			t.Fatalf("missing state exit code = %d, want %d", code, app.ExitNotFound)
		}
		env := decodeEnvelope(t, out.Bytes())
		if env.OK || env.Error == nil || env.Error.Code != "state_not_found" {
			t.Fatalf("unexpected error envelope: %+v", env)
		}
	}

	orig := seedState(t, statePath)

	// state show --json redacts by default.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"state", "show", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("state show exit code = %d, stderr=%s", code, errBuf.String())
		}
		if strings.Contains(out.String(), orig.Subscription.Server.Token) {
			t.Fatalf("state show leaked unredacted subscription token")
		}
		if !strings.Contains(out.String(), state.RedactedValue) {
			t.Fatalf("state show did not redact sensitive values")
		}
	}

	// state show --raw --json reveals raw secrets.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false), []string{"state", "show", "--raw", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("state show --raw exit code = %d, stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), orig.Subscription.Server.Token) {
			t.Fatalf("state show --raw did not include subscription token")
		}
	}

	// state export --output with and without --redact.
	exportFull := filepath.Join(dir, "export-full.json")
	exportRedacted := filepath.Join(dir, "export-redacted.json")
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "export", "--output", exportFull, "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("state export full exit code = %d, stderr=%s", code, errBuf.String())
		}
		fi, err := os.Stat(exportFull)
		if err != nil {
			t.Fatalf("stat export file: %v", err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("export file perm = %04o, want 0600", fi.Mode().Perm())
		}

		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "export", "--output", exportRedacted, "--redact"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("state export redact exit code = %d, stderr=%s", code, errBuf.String())
		}
		raw, err := os.ReadFile(exportRedacted)
		if err != nil {
			t.Fatalf("read redacted export: %v", err)
		}
		if strings.Contains(string(raw), orig.Subscription.Server.Token) {
			t.Fatalf("redacted export leaked token")
		}
	}

	// state import into new path.
	dstPath := filepath.Join(dir, "imported.json")
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(dstPath, false),
			[]string{"state", "import", exportFull, "--no-apply", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("state import exit code = %d, stderr=%s", code, errBuf.String())
		}
		loaded, err := state.NewStore(dstPath).Load()
		if err != nil {
			t.Fatalf("load imported state: %v", err)
		}
		if loaded.Subscription.Server.Token != orig.Subscription.Server.Token {
			t.Fatalf("imported token mismatch")
		}
	}

	// state import missing file returns ExitNotFound.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(dstPath, false),
			[]string{"state", "import", filepath.Join(dir, "missing.json")}, &out, &errBuf)
		if code != app.ExitNotFound {
			t.Fatalf("missing import exit code = %d, want %d", code, app.ExitNotFound)
		}
	}
}

func TestStateOverride(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	seedState(t, statePath)

	// Invalid override inputs must fail with ExitValidation.
	invalidInputs := []struct {
		name  string
		input string
	}{
		{"syntax error", `{bad`},
		{"json array", `[1,2,3]`},
		{"json string", `"hello"`},
		{"json null", `null`},
		{"trailing token", `{"a":1}{"b":2}`},
	}
	for _, tc := range invalidInputs {
		t.Run("reject "+tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Execute(context.Background(), testOptions(statePath, false),
				[]string{"state", "override", "set", tc.input, "--json"}, &out, &errBuf)
			if code != app.ExitValidation {
				t.Fatalf("exit code = %d, want %d (stdout=%s stderr=%s)", code, app.ExitValidation, out.String(), errBuf.String())
			}
			env := decodeEnvelope(t, out.Bytes())
			if env.OK || env.Error == nil || env.Error.Code != "invalid_override_json" {
				t.Fatalf("unexpected error envelope: %+v", env)
			}
		})
	}

	// Set inline JSON object.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "override", "set", `{"log":{"level":"debug"}}`, "--no-apply", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("override set inline exit code = %d, stderr=%s", code, errBuf.String())
		}
	}

	// Show returns the saved object.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "override", "show", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("override show exit code = %d, stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), `"debug"`) {
			t.Fatalf("override show missing debug level: %s", out.String())
		}
	}

	// Set from @file.
	overrideFile := filepath.Join(dir, "override.json")
	if err := os.WriteFile(overrideFile, []byte(`{"experimental":{"clash_api":{"default_mode":"rule"}}}`), 0o600); err != nil {
		t.Fatalf("write override file: %v", err)
	}
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "override", "set", "@" + overrideFile, "--no-apply"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("override set @file exit code = %d, stderr=%s", code, errBuf.String())
		}
		st, err := state.NewStore(statePath).Load()
		if err != nil {
			t.Fatalf("load state: %v", err)
		}
		if _, ok := st.CustomOverride["experimental"]; !ok {
			t.Fatalf("expected experimental key in custom_override, got %#v", st.CustomOverride)
		}
	}

	// Missing @file returns ExitNotFound.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "override", "set", "@" + filepath.Join(dir, "nope.json")}, &out, &errBuf)
		if code != app.ExitNotFound {
			t.Fatalf("missing @file exit code = %d, want %d", code, app.ExitNotFound)
		}
	}

	// Clear resets custom_override.
	{
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), testOptions(statePath, false),
			[]string{"state", "override", "clear", "--no-apply", "--json"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("override clear exit code = %d, stderr=%s", code, errBuf.String())
		}
		st, err := state.NewStore(statePath).Load()
		if err != nil {
			t.Fatalf("load state after clear: %v", err)
		}
		if len(st.CustomOverride) != 0 {
			t.Fatalf("expected empty custom_override after clear, got %#v", st.CustomOverride)
		}
	}
}

func TestUnknownFlagAndErrorExitCodes(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.json")

	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), testOptions(statePath, false), []string{"version", "--bogus"}, &out, &errBuf)
	if code != app.ExitUsage {
		t.Fatalf("unknown flag exit code = %d, want %d", code, app.ExitUsage)
	}

	if got := app.ExitCodeOf(errors.New("boom")); got != app.ExitSystem {
		t.Fatalf("ExitCodeOf(unknown) = %d, want %d", got, app.ExitSystem)
	}
	if got := app.ExitCodeOf(app.ValidationError("bad", "bad", nil)); got != app.ExitValidation {
		t.Fatalf("ExitCodeOf(validation) = %d, want %d", got, app.ExitValidation)
	}
}
