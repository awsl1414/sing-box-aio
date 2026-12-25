package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestInitProgressEventsAllSixStagesInOrder(t *testing.T) {
	env := newTestEnv(t, false)
	env.core.versionErr = errors.New("not installed")
	env.core.installRes = &core.InstallResult{
		Version:    "1.14.11",
		TagName:    "v1.14.11",
		BinaryPath: "/usr/local/bin/sing-box",
	}

	var events []ProgressEvent
	res, err := env.svc.Init(context.Background(), InitOptions{
		ConfigPath:  env.configPath,
		HostnameTag: "sg-live",
		SelfSignSNI: "example.com",
		OnProgress: func(ev ProgressEvent) {
			events = append(events, ev)
		},
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	if res == nil || !res.SingBoxStarted || !res.SubServerStarted {
		t.Fatalf("unexpected init result: %+v", res)
	}

	seenRunning := make([]bool, len(InitProgressSteps))
	seenDone := make([]bool, len(InitProgressSteps))
	lastRunningIdx := -1
	var allMessages []string
	for _, ev := range events {
		if ev.Timestamp.IsZero() {
			t.Fatalf("expected non-zero timestamp on event: %+v", ev)
		}
		if ev.StepTotal != len(InitProgressSteps) {
			t.Fatalf("expected StepTotal=%d, got %d (%+v)", len(InitProgressSteps), ev.StepTotal, ev)
		}
		if ev.StepIndex >= 0 {
			if ev.StepTitle != InitProgressSteps[ev.StepIndex] {
				t.Fatalf("step %d title=%q, want %q", ev.StepIndex, ev.StepTitle, InitProgressSteps[ev.StepIndex])
			}
		}
		allMessages = append(allMessages, ev.Message)
		switch ev.Status {
		case "running":
			if ev.StepIndex < lastRunningIdx {
				t.Fatalf("steps emitted out of order: saw %d after %d", ev.StepIndex, lastRunningIdx)
			}
			lastRunningIdx = ev.StepIndex
			seenRunning[ev.StepIndex] = true
		case "done":
			seenDone[ev.StepIndex] = true
		}
	}

	for i := range InitProgressSteps {
		if !seenRunning[i] || !seenDone[i] {
			t.Fatalf("step %d (%s) incomplete: running=%v done=%v", i, InitProgressSteps[i], seenRunning[i], seenDone[i])
		}
	}

	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	subPort := parseListenPort(st.Subscription.Server.Listen)

	joined := strings.Join(allMessages, "\n")
	for _, want := range []string{
		"443/tcp",
		fmt.Sprintf("%d/udp", st.Protocols.Hysteria2.Port),
		fmt.Sprintf("%d/tcp", st.Protocols.AnyTLS.Port),
		fmt.Sprintf("%d/tcp", subPort),
		"amd64",
		"nftables",
		"1.14.11",
		"ECDSA P-256",
		"sing-box check",
		"sing-box 服务已启动",
		"内置订阅服务已启动",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected progress log to contain %q:\n%s", want, joined)
		}
	}

	// 验证不泄露 Reality 私钥。
	if st.Protocols.VLESSReality.PrivateKey != "" && strings.Contains(joined, st.Protocols.VLESSReality.PrivateKey) {
		t.Fatalf("progress events must never leak Reality private key")
	}
}

func TestInitProgressReuseExistingCoreAndSkipCoreInstall(t *testing.T) {
	// 复用已有内核
	envReuse := newTestEnv(t, false)
	envReuse.core.version = core.SemVer{Major: 1, Minor: 14, Patch: 9}
	var reuseEvents []ProgressEvent
	if _, err := envReuse.svc.Init(context.Background(), InitOptions{
		ConfigPath: envReuse.configPath,
		OnProgress: func(ev ProgressEvent) { reuseEvents = append(reuseEvents, ev) },
	}); err != nil {
		t.Fatalf("Init reuse failed: %v", err)
	}
	foundReuse := false
	for _, ev := range reuseEvents {
		if ev.StepIndex == 2 && ev.Status == "done" && strings.Contains(ev.Message, "复用已有内核") && strings.Contains(ev.Message, "1.14.9") {
			foundReuse = true
		}
	}
	if !foundReuse {
		t.Fatalf("expected step 2 reuse message, got %+v", reuseEvents)
	}

	// 跳过安装（内核缺失）
	envSkip := newTestEnv(t, false)
	envSkip.core.versionErr = errors.New("not found")
	var skipEvents []ProgressEvent
	if _, err := envSkip.svc.Init(context.Background(), InitOptions{
		ConfigPath:      envSkip.configPath,
		SkipCoreInstall: true,
		OnProgress:      func(ev ProgressEvent) { skipEvents = append(skipEvents, ev) },
	}); err != nil {
		t.Fatalf("Init skip failed: %v", err)
	}
	foundSkip := false
	for _, ev := range skipEvents {
		if ev.StepIndex == 2 && ev.Status == "warn" && strings.Contains(ev.Message, "跳过内核安装") {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Fatalf("expected step 2 warn message on skip install, got %+v", skipEvents)
	}
}

func TestInitProgressNilBackwardCompatible(t *testing.T) {
	env := newTestEnv(t, false)
	res, err := env.svc.Init(context.Background(), InitOptions{
		ConfigPath: env.configPath,
		OnProgress: nil,
	})
	if err != nil {
		t.Fatalf("Init with nil OnProgress failed: %v", err)
	}
	if res == nil || len(res.EnabledProtocols) != 3 {
		t.Fatalf("unexpected InitResult: %+v", res)
	}
}

func TestInitProgressPortConflictErrorAndAutoResolve(t *testing.T) {
	env := newTestEnv(t, false)
	env.svc.deps.PortAvailable = func(network string, port int) bool {
		return !(network == "tcp" && port == 443)
	}
	var conflictEvents []ProgressEvent
	_, err := env.svc.Init(context.Background(), InitOptions{
		ConfigPath: env.configPath,
		OnProgress: func(ev ProgressEvent) { conflictEvents = append(conflictEvents, ev) },
	})
	if err == nil || app.ExitCodeOf(err) != app.ExitValidation {
		t.Fatalf("expected validation error on port conflict, got %v", err)
	}
	var conflictErr *InitPortConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected InitPortConflictError, got %T", err)
	}
	if _, statErr := os.Stat(env.statePath); !os.IsNotExist(statErr) {
		t.Fatalf("state.json must not be created on port conflict, statErr=%v", statErr)
	}
	foundErrEvent := false
	for _, ev := range conflictEvents {
		if ev.StepIndex == 0 && ev.Status == "error" && strings.Contains(ev.Message, "443/tcp") {
			foundErrEvent = true
		}
	}
	if !foundErrEvent {
		t.Fatalf("expected step 0 error event mentioning 443/tcp, got %+v", conflictEvents)
	}

	// 显式授权自动调整端口：阶段 0 发射 warn，随后完成全部 6 阶段。
	env.svc.deps.HostProber = func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
		return sys.HostInfo{
			OSName:         "Ubuntu",
			OSVersion:      "26.04",
			Arch:           "amd64",
			PublicIPv6:     "2001:db8::1",
			IPv6Only:       true,
			PreferOutputIP: "v6",
		}, nil
	}
	var autoEvents []ProgressEvent
	res, err := env.svc.Init(context.Background(), InitOptions{
		ConfigPath:       env.configPath,
		AutoResolvePorts: true,
		OnProgress:       func(ev ProgressEvent) { autoEvents = append(autoEvents, ev) },
	})
	if err != nil {
		t.Fatalf("Init with AutoResolvePorts failed: %v", err)
	}
	if res == nil || len(res.Warnings) == 0 {
		t.Fatalf("expected port adjustment warnings in result: %+v", res)
	}
	foundWarn := false
	foundNAT64 := false
	foundStep5Done := false
	for _, ev := range autoEvents {
		if ev.StepIndex == 0 && ev.Status == "warn" && strings.Contains(ev.Message, "443/tcp") {
			foundWarn = true
		}
		if ev.StepIndex == 1 && strings.Contains(ev.Message, "纯 IPv6") {
			foundNAT64 = true
		}
		if ev.StepIndex == 5 && ev.Status == "done" {
			foundStep5Done = true
		}
	}
	if !foundWarn || !foundNAT64 || !foundStep5Done {
		t.Fatalf("missing expected auto-resolve events: warn=%v nat64=%v step5=%v events=%+v", foundWarn, foundNAT64, foundStep5Done, autoEvents)
	}
}
