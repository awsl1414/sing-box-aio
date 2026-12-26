package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
	"github.com/awsl1414/sing-box-aio/internal/service"
)

type fakeSelfUpdater struct {
	checkOpts selfupdate.CheckOptions
	applyOpts selfupdate.UpdateOptions
	checkRes  *selfupdate.CheckResult
	checkErr  error
	applyRes  *selfupdate.UpdateResult
	applyErr  error
}

func (f *fakeSelfUpdater) Check(_ context.Context, opts selfupdate.CheckOptions) (*selfupdate.CheckResult, error) {
	f.checkOpts = opts
	return f.checkRes, f.checkErr
}

func (f *fakeSelfUpdater) Apply(_ context.Context, opts selfupdate.UpdateOptions) (*selfupdate.UpdateResult, error) {
	f.applyOpts = opts
	return f.applyRes, f.applyErr
}

func TestSelfUpdateCLICheckNonRootJSON(t *testing.T) {
	fake := &fakeSelfUpdater{
		checkRes: &selfupdate.CheckResult{
			CurrentVersion:  "0.1.1-dev",
			LatestVersion:   "v0.1.1",
			UpdateAvailable: true,
			AssetName:       "sing-box-aio-linux-amd64",
			PublishedAt:     "2026-12-26T00:00:00Z",
		},
	}
	opts := &Options{
		BuildInfo:    app.BuildInfo{Version: "0.1.1-dev"},
		JSON:         true,
		RuntimeGOOS:  "linux",
		EffectiveUID: func() int { return 1000 },
		ServiceFactory: func(string) *service.Service {
			return service.NewService(service.Deps{
				SelfUpdater: func(string) service.SelfUpdater { return fake },
			})
		},
	}

	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), opts, []string{"self-update", "--check", "--include-prerelease", "--repo", "awsl1414/sing-box-aio", "--json"}, &stdout, &stderr)
	if code != app.ExitOK {
		t.Fatalf("exit=%d stderr=%s stdout=%s", code, stderr.String(), stdout.String())
	}
	if !fake.checkOpts.IncludePrerelease || fake.checkOpts.Repo != "awsl1414/sing-box-aio" {
		t.Fatalf("unexpected check opts: %+v", fake.checkOpts)
	}
	var env struct {
		OK   bool                   `json:"ok"`
		Data selfupdate.CheckResult `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("decode json: %v (%s)", err, stdout.String())
	}
	if !env.OK || !env.Data.UpdateAvailable || env.Data.LatestVersion != "v0.1.1" {
		t.Fatalf("unexpected json envelope: %+v", env)
	}
}

func TestSelfUpdateCLIPermissionDeniedExit5(t *testing.T) {
	fake := &fakeSelfUpdater{
		applyErr: app.PermissionError("self_update_permission_denied", "无权写入程序目录", os.ErrPermission),
	}
	opts := &Options{
		BuildInfo:    app.BuildInfo{Version: "v0.1.0"},
		RuntimeGOOS:  "linux",
		EffectiveUID: func() int { return 1000 },
		ServiceFactory: func(string) *service.Service {
			return service.NewService(service.Deps{
				SelfUpdater: func(string) service.SelfUpdater { return fake },
			})
		},
	}

	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), opts, []string{"self-update"}, &stdout, &stderr)
	if code != app.ExitPermission {
		t.Fatalf("exit=%d, want %d (stderr=%s)", code, app.ExitPermission, stderr.String())
	}
	if !strings.Contains(stderr.String(), "sudo sbaio self-update") {
		t.Fatalf("expected sudo hint in stderr, got: %s", stderr.String())
	}
}

func TestSelfUpdateCLIFlagsAndHumanOutput(t *testing.T) {
	t.Run("check and force rejected", func(t *testing.T) {
		opts := &Options{BuildInfo: app.BuildInfo{Version: "v0.1.0"}}
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), opts, []string{"self-update", "--check", "--force"}, &stdout, &stderr)
		if code != app.ExitUsage {
			t.Fatalf("exit=%d, want %d", code, app.ExitUsage)
		}
	})

	t.Run("apply human output includes version sha and sub restart", func(t *testing.T) {
		fake := &fakeSelfUpdater{
			applyRes: &selfupdate.UpdateResult{
				PreviousVersion:     "v0.1.0",
				TargetVersion:       "v0.1.1",
				Updated:             true,
				BinaryPath:          "/usr/local/bin/sing-box-aio",
				SHA256:              "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				ChecksumVerified:    true,
				SubServiceWasActive: true,
				SubServiceRestarted: true,
			},
		}
		opts := &Options{
			BuildInfo: app.BuildInfo{Version: "v0.1.0"},
			ServiceFactory: func(string) *service.Service {
				return service.NewService(service.Deps{
					SelfUpdater: func(string) service.SelfUpdater { return fake },
				})
			},
		}
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), opts, []string{"self-update", "--version", "v0.1.1", "--force"}, &stdout, &stderr)
		if code != app.ExitOK {
			t.Fatalf("exit=%d stderr=%s", code, stderr.String())
		}
		if fake.applyOpts.Version != "v0.1.1" || !fake.applyOpts.Force {
			t.Fatalf("unexpected apply opts: %+v", fake.applyOpts)
		}
		out := stdout.String()
		for _, want := range []string{"v0.1.0 → v0.1.1", "已通过", "已自动重启"} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected %q in output:\n%s", want, out)
			}
		}
	})

	t.Run("check human output", func(t *testing.T) {
		fake := &fakeSelfUpdater{
			checkRes: &selfupdate.CheckResult{
				CurrentVersion:  "v0.1.1",
				LatestVersion:   "v0.1.1",
				UpdateAvailable: false,
				AssetName:       "sing-box-aio-linux-amd64",
			},
		}
		opts := &Options{
			BuildInfo: app.BuildInfo{Version: "v0.1.1"},
			ServiceFactory: func(string) *service.Service {
				return service.NewService(service.Deps{
					SelfUpdater: func(string) service.SelfUpdater { return fake },
				})
			},
		}
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), opts, []string{"self-update", "--check"}, &stdout, &stderr)
		if code != app.ExitOK {
			t.Fatalf("exit=%d stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "已是最新版本") {
			t.Fatalf("unexpected output:\n%s", stdout.String())
		}
	})
}
