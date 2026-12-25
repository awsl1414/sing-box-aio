package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type errStore struct {
	path    string
	loadErr error
	saveErr error
}

func (e errStore) Path() string                { return e.path }
func (e errStore) Load() (*state.State, error) { return nil, e.loadErr }
func (e errStore) Save(_ *state.State) error   { return e.saveErr }

func TestIsSystemManagedPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "empty defaults to system", path: "", want: true},
		{name: "whitespace defaults to system", path: "   ", want: true},
		{name: "default state path", path: state.DefaultStatePath, want: true},
		{name: "etc prefix", path: "/etc/custom/state.json", want: true},
		{name: "var lib sing-box", path: "/var/lib/sing-box/state.json", want: true},
		{name: "var lib sing-box-aio", path: "/var/lib/sing-box-aio/state.json", want: true},
		{name: "usr prefix", path: "/usr/local/etc/state.json", want: true},
		{name: "lib prefix", path: "/lib/sing-box-aio/state.json", want: true},
		{name: "root prefix", path: "/root/.config/state.json", want: true},
		{name: "etc2 not matched", path: "/etc2/state.json", want: false},
		{name: "rootless not matched", path: "/rootless/state.json", want: false},
		{name: "tmp custom path", path: "/tmp/sbaio-test/state.json", want: false},
		{name: "home user path", path: "/home/alice/state.json", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSystemManagedPath(tc.path); got != tc.want {
				t.Fatalf("isSystemManagedPath(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestFormatSudoCommand(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "empty args", args: nil, want: "sudo sbaio"},
		{name: "simple subcommand", args: []string{"init", "--force"}, want: "sudo sbaio init --force"},
		{name: "quotes spaces and json", args: []string{"state", "override", "set", `{"a": "b c"}`}, want: `sudo sbaio state override set '{"a": "b c"}'`},
		{name: "quotes single quote", args: []string{"proto", "set", "it's"}, want: `sudo sbaio proto set 'it'\''s'`},
		{name: "quotes empty arg", args: []string{"status", ""}, want: "sudo sbaio status ''"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatSudoCommand(tc.args); got != tc.want {
				t.Fatalf("formatSudoCommand(%v) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

func TestPrivilegeGuardLinuxNonRootSystemPaths(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		isTTY    bool
		withTUI  bool
		isJSON   bool
		wantSudo string
	}{
		{
			name:     "tty tui no args",
			args:     []string{},
			isTTY:    true,
			withTUI:  true,
			wantSudo: "sudo sbaio",
		},
		{
			name:     "init",
			args:     []string{"init"},
			wantSudo: "sudo sbaio init",
		},
		{
			name:     "init force",
			args:     []string{"init", "--force"},
			wantSudo: "sudo sbaio init --force",
		},
		{
			name:     "status",
			args:     []string{"status"},
			wantSudo: "sudo sbaio status",
		},
		{
			name:     "status json",
			args:     []string{"status", "--json"},
			isJSON:   true,
			wantSudo: "sudo sbaio status --json",
		},
		{
			name:     "proto list",
			args:     []string{"proto", "list"},
			wantSudo: "sudo sbaio proto list",
		},
		{
			name:     "sub show",
			args:     []string{"sub", "show"},
			wantSudo: "sudo sbaio sub show",
		},
		{
			name:     "core start",
			args:     []string{"core", "start"},
			wantSudo: "sudo sbaio core start",
		},
		{
			name:     "core sync-firewall",
			args:     []string{"core", "sync-firewall"},
			wantSudo: "sudo sbaio core sync-firewall",
		},
		{
			name:     "uninstall",
			args:     []string{"uninstall"},
			wantSudo: "sudo sbaio uninstall",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tuiCalled := false
			opts := &Options{
				StatePath:    state.DefaultStatePath,
				IsTTY:        func() bool { return tc.isTTY },
				EffectiveUID: func() int { return 1000 },
				RuntimeGOOS:  "linux",
			}
			if tc.withTUI {
				opts.RunTUI = func(context.Context, *Options) error {
					tuiCalled = true
					return nil
				}
			}

			var out, errBuf bytes.Buffer
			code := Execute(context.Background(), opts, tc.args, &out, &errBuf)
			if code != app.ExitPermission {
				t.Fatalf("exit code = %d, want %d (stdout=%q stderr=%q)", code, app.ExitPermission, out.String(), errBuf.String())
			}
			if tuiCalled {
				t.Fatalf("RunTUI must not be called when privilege guard blocks")
			}

			if tc.isJSON {
				if errBuf.Len() != 0 {
					t.Fatalf("expected empty stderr in --json mode, got %q", errBuf.String())
				}
				env := decodeEnvelope(t, out.Bytes())
				if env.OK || env.Error == nil {
					t.Fatalf("expected error JSON envelope, got %+v", env)
				}
				if env.Error.Code != "permission_denied" {
					t.Fatalf("error code = %q, want permission_denied", env.Error.Code)
				}
				if !strings.Contains(env.Error.Message, tc.wantSudo) {
					t.Fatalf("json error message %q missing %q", env.Error.Message, tc.wantSudo)
				}
				return
			}

			errText := errBuf.String()
			for _, want := range []string{
				"error [permission_denied]:",
				"需要 root 权限",
				"提示：请使用 sudo 重新运行：",
				tc.wantSudo,
			} {
				if !strings.Contains(errText, want) {
					t.Fatalf("stderr missing %q:\n%s", want, errText)
				}
			}
		})
	}
}

func TestPrivilegeGuardLinuxNonRootExemptCommands(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		isTTY    bool
		withTUI  bool
		wantCode int
	}{
		{name: "version", args: []string{"version"}, wantCode: app.ExitOK},
		{name: "completion bash", args: []string{"completion", "bash"}, wantCode: app.ExitOK},
		{name: "doctor", args: []string{"doctor"}, wantCode: app.ExitOK},
		{name: "route preset list", args: []string{"route", "preset", "list"}, wantCode: app.ExitOK},
		{name: "help", args: []string{"help"}, wantCode: app.ExitOK},
		{name: "help status", args: []string{"help", "status"}, wantCode: app.ExitOK},
		{name: "root --help", args: []string{"--help"}, wantCode: app.ExitOK},
		{name: "init --help", args: []string{"init", "--help"}, wantCode: app.ExitOK},
		{name: "proto --help", args: []string{"proto", "--help"}, wantCode: app.ExitOK},
		{name: "proto parent group", args: []string{"proto"}, wantCode: app.ExitOK},
		{name: "non-tty root no args", args: []string{}, isTTY: false, withTUI: true, wantCode: app.ExitOK},
		{name: "tty root without RunTUI", args: []string{}, isTTY: true, withTUI: false, wantCode: app.ExitOK},
		{name: "version bogus flag", args: []string{"version", "--bogus"}, wantCode: app.ExitUsage},
		{name: "status bogus flag", args: []string{"status", "--bogus"}, wantCode: app.ExitUsage},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := &Options{
				StatePath:    state.DefaultStatePath,
				IsTTY:        func() bool { return tc.isTTY },
				EffectiveUID: func() int { return 1000 },
				RuntimeGOOS:  "linux",
				ServiceFactory: func(statePath string) *service.Service {
					return service.NewService(service.Deps{
						Store: state.NewStore(statePath),
					})
				},
			}
			if tc.withTUI {
				opts.RunTUI = func(context.Context, *Options) error {
					t.Fatalf("RunTUI must not run in non-TTY exempt case")
					return nil
				}
			}

			var out, errBuf bytes.Buffer
			code := Execute(context.Background(), opts, tc.args, &out, &errBuf)
			if code != tc.wantCode {
				t.Fatalf("args=%v exit code = %d, want %d (stdout=%q stderr=%q)", tc.args, code, tc.wantCode, out.String(), errBuf.String())
			}
		})
	}
}

func TestPrivilegeGuardRootCustomStateAndDarwin(t *testing.T) {
	t.Run("linux root allowed on default system path", func(t *testing.T) {
		called := false
		opts := &Options{
			StatePath:    state.DefaultStatePath,
			IsTTY:        func() bool { return true },
			EffectiveUID: func() int { return 0 },
			RuntimeGOOS:  "linux",
			RunTUI: func(context.Context, *Options) error {
				called = true
				return nil
			},
		}
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), opts, []string{}, &out, &errBuf)
		if code != app.ExitOK || !called {
			t.Fatalf("code=%d called=%v stderr=%s, want code=0 called=true", code, called, errBuf.String())
		}
	})

	t.Run("linux non-root custom tmp state passes preflight", func(t *testing.T) {
		statePath := filepath.Join(t.TempDir(), "state.json")
		seedState(t, statePath)

		opts := &Options{
			StatePath:    statePath,
			IsTTY:        func() bool { return false },
			EffectiveUID: func() int { return 1000 },
			RuntimeGOOS:  "linux",
			ServiceFactory: func(p string) *service.Service {
				return service.NewService(service.Deps{
					Store: state.NewStore(p),
					HostProber: func(context.Context, sys.ProbeOptions) (sys.HostInfo, error) {
						return sys.HostInfo{OSName: "Linux", Arch: "amd64"}, nil
					},
				})
			},
		}
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), opts, []string{"status"}, &out, &errBuf)
		if code != app.ExitOK {
			t.Fatalf("expected custom tmp state to pass preflight, got code=%d stderr=%s", code, errBuf.String())
		}
	})

	t.Run("linux non-root custom tmp state normalizes runtime ErrPermission", func(t *testing.T) {
		statePath := filepath.Join(t.TempDir(), "state.json")
		opts := &Options{
			StatePath:    statePath,
			IsTTY:        func() bool { return false },
			EffectiveUID: func() int { return 1000 },
			RuntimeGOOS:  "linux",
			ServiceFactory: func(p string) *service.Service {
				return service.NewService(service.Deps{
					Store: errStore{path: p, loadErr: fmt.Errorf("open %s: %w", p, os.ErrPermission)},
				})
			},
		}
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), opts, []string{"status", "--state", statePath}, &out, &errBuf)
		if code != app.ExitPermission {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, app.ExitPermission, errBuf.String())
		}
		wantCmd := fmt.Sprintf("sudo sbaio status --state %s", shellQuoteArg(statePath))
		if !strings.Contains(errBuf.String(), wantCmd) {
			t.Fatalf("expected %q in stderr, got:\n%s", wantCmd, errBuf.String())
		}
	})

	t.Run("darwin non-root not blocked by linux preflight", func(t *testing.T) {
		called := false
		opts := &Options{
			StatePath:    state.DefaultStatePath,
			IsTTY:        func() bool { return true },
			EffectiveUID: func() int { return 501 },
			RuntimeGOOS:  "darwin",
			RunTUI: func(context.Context, *Options) error {
				called = true
				return nil
			},
		}
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), opts, []string{}, &out, &errBuf)
		if code != app.ExitOK || !called {
			t.Fatalf("darwin code=%d called=%v stderr=%s, want code=0 called=true", code, called, errBuf.String())
		}
	})

	t.Run("errorHint already_initialized adapts to euid", func(t *testing.T) {
		nonRootHint := errorHint("already_initialized", false)
		if !strings.Contains(nonRootHint, "sudo sbaio status") {
			t.Fatalf("non-root hint = %q, want sudo sbaio status", nonRootHint)
		}
		rootHint := errorHint("already_initialized", true)
		if strings.Contains(rootHint, "sudo sbaio status") || !strings.Contains(rootHint, "sbaio status") {
			t.Fatalf("root hint = %q, want sbaio status without sudo", rootHint)
		}
	})

	t.Run("service permission errors classified as ExitPermission", func(t *testing.T) {
		if !app.IsPermissionError(os.ErrPermission) ||
			!app.IsPermissionError(syscall.EACCES) ||
			!app.IsPermissionError(syscall.EPERM) ||
			!app.IsPermissionError(app.PermissionError("permission_denied", "denied", nil)) ||
			!app.IsPermissionError(app.SystemError("wrapped", "wrapped", errors.Join(os.ErrPermission))) {
			t.Fatalf("IsPermissionError failed to recognize permission error variants")
		}
		if app.IsPermissionError(nil) || app.IsPermissionError(state.ErrNotFound) {
			t.Fatalf("IsPermissionError falsely matched non-permission error")
		}

		svc := service.NewService(service.Deps{
			Store: errStore{
				path:    "/tmp/locked.json",
				loadErr: fmt.Errorf("read: %w", syscall.EACCES),
				saveErr: fmt.Errorf("write: %w", syscall.EPERM),
			},
		})
		if _, err := svc.Status(context.Background()); app.ExitCodeOf(err) != app.ExitPermission {
			t.Fatalf("Status exit code = %d, want %d (err=%v)", app.ExitCodeOf(err), app.ExitPermission, err)
		}
		if _, err := svc.Init(context.Background(), service.InitOptions{SkipCoreInstall: true}); app.ExitCodeOf(err) != app.ExitPermission {
			t.Fatalf("Init exit code = %d, want %d (err=%v)", app.ExitCodeOf(err), app.ExitPermission, err)
		}
		if _, err := svc.Uninstall(context.Background(), service.UninstallOptions{}); app.ExitCodeOf(err) != app.ExitPermission {
			t.Fatalf("Uninstall exit code = %d, want %d (err=%v)", app.ExitCodeOf(err), app.ExitPermission, err)
		}
	})
}
