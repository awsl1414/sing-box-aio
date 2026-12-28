package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

type recordedCall struct {
	name  string
	args  []string
	stdin string
}

type fakeRunner struct {
	bins          map[string]bool
	calls         []recordedCall
	handler       func(name string, args []string, stdin string) (string, error)
	streamHandler func(ctx context.Context, stdout, stderr io.Writer, name string, args []string) error
}

func newFakeRunner(bins ...string) *fakeRunner {
	m := make(map[string]bool, len(bins))
	for _, b := range bins {
		m[b] = true
	}
	return &fakeRunner{bins: m}
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	return f.RunWithStdin(context.Background(), nil, name, args...)
}

func (f *fakeRunner) RunWithStdin(_ context.Context, stdin io.Reader, name string, args ...string) (string, error) {
	var in string
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		in = string(b)
	}
	cp := append([]string(nil), args...)
	f.calls = append(f.calls, recordedCall{name: name, args: cp, stdin: in})
	if f.handler != nil {
		return f.handler(name, cp, in)
	}
	return "", nil
}

func (f *fakeRunner) RunStream(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	cp := append([]string(nil), args...)
	f.calls = append(f.calls, recordedCall{name: name, args: cp})
	if f.streamHandler != nil {
		return f.streamHandler(ctx, stdout, stderr, name, cp)
	}
	return nil
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.bins[name] {
		return "/usr/sbin/" + name, nil
	}
	return "", fmt.Errorf("not found: %s", name)
}

func (f *fakeRunner) hasCall(name string, args ...string) bool {
	for _, c := range f.calls {
		if c.name == name && slices.Equal(c.args, args) {
			return true
		}
	}
	return false
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func mockHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestKernelVersionAndKTLS(t *testing.T) {
	tests := []struct {
		kernel    string
		wantMajor int
		wantMinor int
		wantOK    bool
		wantKTLS  bool
	}{
		{"4.19.0-26-amd64", 4, 19, true, false},
		{"5.0", 5, 0, true, false},
		{"5.0.21-generic", 5, 0, true, false},
		{"5.1", 5, 1, true, true},
		{"5.1.0", 5, 1, true, true},
		{"5.15.0-91-generic", 5, 15, true, true},
		{"6.1.0-rc1", 6, 1, true, true},
		{"7.0.0-1017-oracle", 7, 0, true, true},
		{"", 0, 0, false, false},
		{"unknown-kernel", 0, 0, false, false},
	}

	for _, tc := range tests {
		t.Run(tc.kernel, func(t *testing.T) {
			maj, min, ok := ParseKernelVersion(tc.kernel)
			if maj != tc.wantMajor || min != tc.wantMinor || ok != tc.wantOK {
				t.Fatalf("ParseKernelVersion(%q) = (%d,%d,%v), want (%d,%d,%v)",
					tc.kernel, maj, min, ok, tc.wantMajor, tc.wantMinor, tc.wantOK)
			}
			if got := SupportsKTLS(tc.kernel); got != tc.wantKTLS {
				t.Fatalf("SupportsKTLS(%q) = %v, want %v", tc.kernel, got, tc.wantKTLS)
			}
		})
	}
}

func TestParseOSReleaseAndNormalizeArch(t *testing.T) {
	id, name, ver := ParseOSRelease(`
# comment line
NAME="Debian GNU/Linux"
PRETTY_NAME="Debian GNU/Linux 12 (bookworm)"
ID=debian
VERSION_ID="12"
`)
	if id != "debian" || name != "Debian GNU/Linux 12 (bookworm)" || ver != "12" {
		t.Fatalf("unexpected os-release parse: id=%q name=%q ver=%q", id, name, ver)
	}

	if got := NormalizeArch("x86_64"); got != "amd64" {
		t.Fatalf("NormalizeArch(x86_64) = %q, want amd64", got)
	}
	if got := NormalizeArch("aarch64"); got != "arm64" {
		t.Fatalf("NormalizeArch(aarch64) = %q, want arm64", got)
	}
}

func TestProbeHostWithCustomRoot(t *testing.T) {
	t.Run("debian systemd with kTLS and BBR", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "etc/os-release"), "ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\nVERSION_ID=\"24.04\"\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "7.0.0-1017-oracle\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "bbr\n")
		if err := os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0o755); err != nil {
			t.Fatal(err)
		}

		info, err := ProbeHost(context.Background(), ProbeOptions{
			Runner:       newFakeRunner(),
			RootDir:      root,
			Arch:         "aarch64",
			SkipPublicIP: true,
		})
		if err != nil {
			t.Fatalf("ProbeHost error: %v", err)
		}
		if info.OSID != "ubuntu" || info.OSVersion != "24.04" {
			t.Fatalf("unexpected OS info: %+v", info)
		}
		if info.Arch != "arm64" || info.InitSystem != InitSystemd {
			t.Fatalf("unexpected arch/init: %+v", info)
		}
		if !info.KTLSSupported || !info.BBREnabled || info.CongestionControl != "bbr" {
			t.Fatalf("unexpected kernel/bbr info: %+v", info)
		}
	})

	t.Run("alpine openrc without kTLS", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "etc/os-release"), "ID=alpine\nNAME=\"Alpine Linux\"\nVERSION_ID=3.20\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "5.0.10-alpine\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "cubic\n")
		if err := os.MkdirAll(filepath.Join(root, "run/openrc"), 0o755); err != nil {
			t.Fatal(err)
		}

		info, err := ProbeHost(context.Background(), ProbeOptions{
			Runner:       newFakeRunner(),
			RootDir:      root,
			Arch:         "x86_64",
			SkipPublicIP: true,
		})
		if err != nil {
			t.Fatalf("ProbeHost error: %v", err)
		}
		if info.OSID != "alpine" || info.InitSystem != InitOpenRC || info.Arch != "amd64" {
			t.Fatalf("unexpected alpine info: %+v", info)
		}
		if info.KTLSSupported || info.BBREnabled {
			t.Fatalf("expected kTLS=false and BBR=false, got %+v", info)
		}
	})

	t.Run("runner fallback for kernel and congestion control", func(t *testing.T) {
		root := t.TempDir()
		r := newFakeRunner("rc-service")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "uname" {
				return "6.8.0-45-generic\n", nil
			}
			if name == "sysctl" {
				return "bbr\n", nil
			}
			return "", errors.New("unexpected")
		}
		info, err := ProbeHost(context.Background(), ProbeOptions{
			Runner:       r,
			RootDir:      root,
			SkipPublicIP: true,
		})
		if err != nil {
			t.Fatalf("ProbeHost error: %v", err)
		}
		if info.InitSystem != InitOpenRC || info.KernelVersion != "6.8.0-45-generic" || !info.KTLSSupported || !info.BBREnabled {
			t.Fatalf("unexpected fallback info: %+v", info)
		}
	})
}

func TestDetectPublicIPs(t *testing.T) {
	tests := []struct {
		name      string
		responses map[string]struct {
			code int
			body string
		}
		wantV4     string
		wantV6     string
		wantPrefer string
	}{
		{
			name: "dual stack with fallback on first v4 endpoint",
			responses: map[string]struct {
				code int
				body string
			}{
				"https://v4-1.test": {500, "error"},
				"https://v4-2.test": {200, "203.0.113.10\n"},
				"https://v6-1.test": {200, "2001:db8::1\n"},
			},
			wantV4:     "203.0.113.10",
			wantV6:     "2001:db8::1",
			wantPrefer: "v4",
		},
		{
			name: "ipv6 only rejects ipv4 on v6 endpoint",
			responses: map[string]struct {
				code int
				body string
			}{
				"https://v4-1.test": {200, "<html>blocked</html>"},
				"https://v4-2.test": {200, "2001:db8::99"},
				"https://v6-1.test": {200, "203.0.113.99"},
				"https://v6-2.test": {200, "2001:db8::2"},
			},
			wantV4:     "",
			wantV6:     "2001:db8::2",
			wantPrefer: "v6",
		},
		{
			name: "ipv4 only",
			responses: map[string]struct {
				code int
				body string
			}{
				"https://v4-1.test": {200, "198.51.100.5"},
				"https://v6-1.test": {503, ""},
			},
			wantV4:     "198.51.100.5",
			wantV6:     "",
			wantPrefer: "v4",
		},
		{
			name: "neither reachable defaults to v4",
			responses: map[string]struct {
				code int
				body string
			}{},
			wantV4:     "",
			wantV6:     "",
			wantPrefer: "v4",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					resp, ok := tc.responses[req.URL.String()]
					if !ok {
						return nil, errors.New("unreachable")
					}
					return mockHTTPResponse(resp.code, resp.body), nil
				}),
			}
			v4, v6, prefer := DetectPublicIPs(context.Background(), ProbeOptions{
				HTTPClient:    client,
				IPv4Endpoints: []string{"https://v4-1.test", "https://v4-2.test"},
				IPv6Endpoints: []string{"https://v6-1.test", "https://v6-2.test"},
			})
			if v4 != tc.wantV4 || v6 != tc.wantV6 || prefer != tc.wantPrefer {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", v4, v6, prefer, tc.wantV4, tc.wantV6, tc.wantPrefer)
			}
		})
	}
}

func TestSystemdServiceAndSchedule(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	r := newFakeRunner("systemctl", "journalctl")
	r.handler = func(name string, args []string, _ string) (string, error) {
		if name == "systemctl" && len(args) > 0 && args[0] == "show" {
			return "ActiveState=active\nMainPID=4242\nUnitFileState=enabled\n", nil
		}
		if name == "journalctl" {
			return "line1\nline2\n", nil
		}
		return "", nil
	}

	mgr := NewSystemdManager(ManagerOptions{Runner: r, RootDir: root, RandomizedDelay: 10 * time.Minute})

	if err := mgr.Install(ctx, DefaultSingBoxServiceSpec("/usr/local/bin/sing-box", "/etc/sing-box/config.json")); err != nil {
		t.Fatalf("Install sing-box: %v", err)
	}
	if err := mgr.Install(ctx, DefaultSubServerServiceSpec("/usr/local/bin/sing-box-aio", "/etc/sing-box-aio/state.json")); err != nil {
		t.Fatalf("Install sub-server: %v", err)
	}

	sbUnit, err := os.ReadFile(filepath.Join(root, "etc/systemd/system/sing-box.service"))
	if err != nil {
		t.Fatalf("read sing-box.service: %v", err)
	}
	if !strings.Contains(string(sbUnit), "ExecStart=/usr/local/bin/sing-box run -c /etc/sing-box/config.json") {
		t.Fatalf("unexpected sing-box.service:\n%s", sbUnit)
	}
	if !strings.Contains(string(sbUnit), "WorkingDirectory="+DefaultSingBoxWorkingDir) {
		t.Fatalf("sing-box.service missing WorkingDirectory=%s:\n%s", DefaultSingBoxWorkingDir, sbUnit)
	}

	// 验证 ExecStartPre 在 systemd 与 OpenRC 模板中的非致命渲染
	preSpec := DefaultSingBoxServiceSpec("/usr/local/bin/sing-box", "/etc/sing-box/config.json")
	preSpec.ExecStartPre = []string{FormatSyncFirewallExecStartPre("/usr/local/bin/sing-box-aio", "/etc/sing-box-aio/state.json")}
	renderedUnit := renderSystemdServiceUnit(preSpec)
	wantPre := "ExecStartPre=-/usr/local/bin/sing-box-aio --state /etc/sing-box-aio/state.json core sync-firewall"
	if !strings.Contains(renderedUnit, wantPre) {
		t.Fatalf("systemd unit missing %q:\n%s", wantPre, renderedUnit)
	}
	renderedOpenRC := renderOpenRCScript(preSpec)
	if !strings.Contains(renderedOpenRC, `directory='/var/lib/sing-box-aio'`) {
		t.Fatalf("openrc script missing working directory:\n%s", renderedOpenRC)
	}
	if !strings.Contains(renderedOpenRC, "start_pre() {\n\t'/usr/local/bin/sing-box-aio' '--state' '/etc/sing-box-aio/state.json' 'core' 'sync-firewall' || true\n}") {
		t.Fatalf("openrc script missing safe POSIX-quoted non-fatal start_pre():\n%s", renderedOpenRC)
	}

	subUnit, err := os.ReadFile(filepath.Join(root, "etc/systemd/system/sing-box-aio-sub.service"))
	if err != nil {
		t.Fatalf("read sing-box-aio-sub.service: %v", err)
	}
	if !strings.Contains(string(subUnit), "sub-server") {
		t.Fatalf("unexpected sub unit:\n%s", subUnit)
	}
	if !strings.Contains(string(subUnit), "ExecReload=/bin/kill -HUP $MAINPID") {
		t.Fatalf("sub unit missing ExecReload=/bin/kill -HUP $MAINPID:\n%s", subUnit)
	}

	// 含空格路径应安全加双引号。
	spacedSpec := DefaultSubServerServiceSpec("/opt/my bin/sing-box-aio", "/etc/my state/state.json")
	if !strings.Contains(spacedSpec.ExecStart, `"/opt/my bin/sing-box-aio"`) || !strings.Contains(spacedSpec.ExecStart, `"/etc/my state/state.json"`) {
		t.Fatalf("expected quoted paths in ExecStart, got %q", spacedSpec.ExecStart)
	}
	if cmd, args := splitExecStart(spacedSpec.ExecStart); cmd != "/opt/my bin/sing-box-aio" || !strings.HasPrefix(args, "--state ") {
		t.Fatalf("splitExecStart failed on quoted binary: cmd=%q args=%q", cmd, args)
	}

	for _, fn := range []func(context.Context, string) error{mgr.Start, mgr.Restart, mgr.Reload, mgr.Stop} {
		if err := fn(ctx, SingBoxServiceName); err != nil {
			t.Fatalf("control call failed: %v", err)
		}
	}
	st, err := mgr.Status(ctx, SingBoxServiceName)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.Active || !st.Enabled || st.PID != 4242 || st.State != "active" {
		t.Fatalf("unexpected status: %+v", st)
	}
	logs, err := mgr.Logs(ctx, SingBoxServiceName, 50)
	if err != nil || !strings.Contains(logs, "line1") {
		t.Fatalf("Logs = %q, err = %v", logs, err)
	}
	if !r.hasCall("journalctl", "-u", "sing-box.service", "--no-pager", "-n", "50") {
		t.Fatalf("expected journalctl call, got %+v", r.calls)
	}

	// 定时任务（验证抖动与无双前缀）
	unrelatedPath := filepath.Join(root, "etc/systemd/system/other.timer")
	writeTestFile(t, unrelatedPath, "keep-me\n")

	if err := mgr.SetSchedule(ctx, CertSyncScheduleName, 12*time.Hour, "/usr/local/bin/sing-box-aio cert sync"); err != nil {
		t.Fatalf("SetSchedule: %v", err)
	}
	timerPath := filepath.Join(root, "etc/systemd/system/sing-box-aio-cert-sync.timer")
	timerData, err := os.ReadFile(timerPath)
	if err != nil {
		t.Fatalf("read timer: %v", err)
	}
	if !strings.Contains(string(timerData), "OnUnitActiveSec=12h") || !strings.Contains(string(timerData), "RandomizedDelaySec=10m") {
		t.Fatalf("unexpected timer unit:\n%s", timerData)
	}
	if !r.hasCall("systemctl", "enable", "--now", "sing-box-aio-cert-sync.timer") {
		t.Fatalf("expected timer enable call")
	}

	// 禁用定时器与卸载服务均保留无关文件
	if err := mgr.DisableSchedule(ctx, "sing-box-aio-cert-sync"); err != nil {
		t.Fatalf("DisableSchedule: %v", err)
	}
	if fileExists(timerPath) || fileExists(filepath.Join(root, "etc/systemd/system/sing-box-aio-cert-sync.service")) {
		t.Fatalf("schedule files were not cleaned up")
	}
	if !fileExists(unrelatedPath) {
		t.Fatalf("unrelated timer was removed")
	}

	if err := mgr.Remove(ctx, SingBoxServiceName); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := mgr.Remove(ctx, SingBoxServiceName); err != nil {
		t.Fatalf("second Remove should be idempotent: %v", err)
	}
	if fileExists(filepath.Join(root, "etc/systemd/system/sing-box.service")) {
		t.Fatalf("sing-box.service should be removed")
	}
}

func TestSystemdInstallAndScheduleRollbackOnFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	r := newFakeRunner("systemctl")
	r.handler = func(name string, args []string, _ string) (string, error) {
		if name == "systemctl" && len(args) > 0 && args[0] == "enable" {
			return "", errors.New("enable failed")
		}
		return "", nil
	}

	mgr := NewSystemdManager(ManagerOptions{Runner: r, RootDir: root})
	unitPath := filepath.Join(root, "etc/systemd/system/sing-box.service")
	writeTestFile(t, unitPath, "old-content\n")

	if err := mgr.Install(ctx, DefaultSingBoxServiceSpec("/usr/local/bin/sing-box", "/etc/sing-box/config.json")); err == nil {
		t.Fatalf("expected Install error on enable failure")
	}
	got, _ := os.ReadFile(unitPath)
	if string(got) != "old-content\n" {
		t.Fatalf("expected rollback to old content, got %q", string(got))
	}

	if err := mgr.SetSchedule(ctx, RulesetSyncScheduleName, 24*time.Hour, "/usr/local/bin/sing-box-aio route ruleset sync"); err == nil {
		t.Fatalf("expected SetSchedule error on enable failure")
	}
	if fileExists(filepath.Join(root, "etc/systemd/system/sing-box-aio-ruleset-sync.service")) ||
		fileExists(filepath.Join(root, "etc/systemd/system/sing-box-aio-ruleset-sync.timer")) {
		t.Fatalf("expected newly created schedule units to be rolled back")
	}
}

func TestOpenRCServiceAndCronIsolation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	r := newFakeRunner("rc-service", "rc-update")
	r.handler = func(name string, args []string, _ string) (string, error) {
		if name == "rc-service" && slices.Equal(args, []string{"sing-box", "status"}) {
			return " * status: started\n", nil
		}
		if name == "rc-update" && slices.Equal(args, []string{"show", "default"}) {
			return "        sing-box | default\n            sshd | default\n", nil
		}
		return "", nil
	}

	mgr := NewOpenRCManager(ManagerOptions{Runner: r, RootDir: root})
	spec := DefaultSingBoxServiceSpec("/usr/local/bin/sing-box", "/etc/sing-box/config.json")
	if err := mgr.Install(ctx, spec); err != nil {
		t.Fatalf("Install: %v", err)
	}
	scriptPath := filepath.Join(root, "etc/init.d/sing-box")
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat openrc script: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("expected 0755 perm, got %o", info.Mode().Perm())
	}

	writeTestFile(t, filepath.Join(root, "run/sing-box.pid"), "9001\n")
	writeTestFile(t, filepath.Join(root, "var/log/sing-box.log"), "l1\nl2\nl3\n")

	st, err := mgr.Status(ctx, SingBoxServiceName)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.Active || !st.Enabled || st.PID != 9001 {
		t.Fatalf("unexpected openrc status: %+v", st)
	}
	logs, err := mgr.Logs(ctx, SingBoxServiceName, 2)
	if err != nil || logs != "l2\nl3\n" {
		t.Fatalf("Logs = %q, err = %v", logs, err)
	}

	// 验证独立 cron.d 写入与零污染清理
	otherCron := filepath.Join(root, "etc/cron.d/host-backup")
	writeTestFile(t, otherCron, "0 4 * * * root /usr/local/bin/backup.sh\n")

	if err := mgr.SetSchedule(ctx, CertSyncScheduleName, 12*time.Hour, "/usr/local/bin/sing-box-aio cert sync"); err != nil {
		t.Fatalf("SetSchedule 12h: %v", err)
	}
	cronData, err := os.ReadFile(filepath.Join(root, "etc/cron.d/sing-box-aio-cert-sync"))
	if err != nil {
		t.Fatalf("read cron file: %v", err)
	}
	if !strings.Contains(string(cronData), "0 */12 * * * root /usr/local/bin/sing-box-aio cert sync") {
		t.Fatalf("unexpected cron content:\n%s", cronData)
	}
	if err := mgr.SetSchedule(ctx, "too-fast", 30*time.Second, "/bin/true"); err == nil {
		t.Fatalf("expected error for <1m cron interval")
	}

	if err := mgr.DisableSchedule(ctx, CertSyncScheduleName); err != nil {
		t.Fatalf("DisableSchedule: %v", err)
	}
	if fileExists(filepath.Join(root, "etc/cron.d/sing-box-aio-cert-sync")) {
		t.Fatalf("cron schedule should be removed")
	}
	if !fileExists(otherCron) {
		t.Fatalf("unrelated cron file must not be touched")
	}

	if err := mgr.Remove(ctx, SingBoxServiceName); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if fileExists(scriptPath) {
		t.Fatalf("openrc init script should be removed")
	}

	// 拒绝路径穿越名称
	if err := mgr.Remove(ctx, "../evil"); err == nil {
		t.Fatalf("expected path traversal rejection")
	}
}

func TestBuildFirewallPlan(t *testing.T) {
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Protocols.VLESSReality.Enabled = true
	st.Protocols.VLESSReality.Port = 443
	st.Protocols.Hysteria2.Enabled = true
	st.Protocols.Hysteria2.Port = 18443
	st.Protocols.Hysteria2.HopPorts = []string{"20000:30000", "25000:31000", "invalid", "40000"}
	st.Protocols.AnyTLS.Enabled = true
	st.Protocols.AnyTLS.Port = 28443
	st.Protocols.TUICv5.Enabled = true
	st.Protocols.TUICv5.Port = 38443
	st.Protocols.TUICv5.ExtraPorts = []int{38444, 0, 70000}
	st.Protocols.Naive.Enabled = true
	st.Protocols.Naive.Port = 48443
	st.Protocols.Naive.QUIC = true
	st.Protocols.VMessWS.Enabled = false
	st.Protocols.VMessWS.Port = 8080
	st.Subscription.Server.Enabled = true
	st.Subscription.Server.Listen = "0.0.0.0:39481"

	plan := BuildFirewallPlan(st)

	wantAllows := []PortRule{
		{Proto: "tcp", From: 443, To: 443},
		{Proto: "tcp", From: 28443, To: 28443},
		{Proto: "tcp", From: 39481, To: 39481},
		{Proto: "tcp", From: 48443, To: 48443},
		{Proto: "udp", From: 18443, To: 18443},
		{Proto: "udp", From: 20000, To: 31000}, // 重叠区间合并
		{Proto: "udp", From: 38443, To: 38444}, // 相邻端口合并
		{Proto: "udp", From: 40000, To: 40000},
		{Proto: "udp", From: 48443, To: 48443},
	}
	wantHops := []UDPHopRule{
		{From: 20000, To: 30000, TargetPort: 18443},
		{From: 25000, To: 31000, TargetPort: 18443},
		{From: 40000, To: 40000, TargetPort: 18443},
	}

	if !reflect.DeepEqual(plan.AllowRules, wantAllows) {
		t.Fatalf("AllowRules mismatch:\ngot:  %+v\nwant: %+v", plan.AllowRules, wantAllows)
	}
	if !reflect.DeepEqual(plan.UDPHops, wantHops) {
		t.Fatalf("UDPHops mismatch:\ngot:  %+v\nwant: %+v", plan.UDPHops, wantHops)
	}

	// 回环监听的 sub-server 不应暴露到防火墙
	st.Subscription.Server.Listen = "127.0.0.1:39481"
	planLoop := BuildFirewallPlan(st)
	for _, r := range planLoop.AllowRules {
		if r.Proto == "tcp" && r.From == 39481 {
			t.Fatalf("loopback sub-server port should not be allowed on firewall: %+v", planLoop.AllowRules)
		}
	}

	// 双栈通配监听 ":45935" 必须正确提取并暴露到防火墙
	st.Subscription.Server.Listen = ":45935"
	planDual := BuildFirewallPlan(st)
	foundDual := false
	for _, r := range planDual.AllowRules {
		if r.Proto == "tcp" && r.From == 45935 && r.To == 45935 {
			foundDual = true
			break
		}
	}
	if !foundDual {
		t.Fatalf("expected dual-stack sub-server port 45935 in AllowRules: %+v", planDual.AllowRules)
	}
	if p, ok := parsePublicListenPort(":45935"); !ok || p != 45935 {
		t.Fatalf("parsePublicListenPort(\":45935\") = (%d, %v), want (45935, true)", p, ok)
	}
}

func TestDetectFirewallBackendPriority(t *testing.T) {
	tests := []struct {
		name   string
		bins   []string
		ufwOut string
		ufwErr error
		fwdOut string
		fwdErr error
		want   FirewallBackend
	}{
		{
			name:   "nft with active ufw picks ufw",
			bins:   []string{"nft", "ufw", "firewall-cmd", "iptables"},
			ufwOut: "Status: active\n",
			fwdOut: "running\n",
			want:   FirewallUFW,
		},
		{
			name:   "nft with active ufw lowercase picks ufw",
			bins:   []string{"nft", "ufw"},
			ufwOut: "status: active\n",
			want:   FirewallUFW,
		},
		{
			name:   "nft with inactive ufw falls back to nft",
			bins:   []string{"nft", "ufw"},
			ufwOut: "Status: inactive\n",
			want:   FirewallNFTables,
		},
		{
			name:   "nft with ufw error falls back to nft",
			bins:   []string{"nft", "ufw"},
			ufwErr: errors.New("permission denied"),
			want:   FirewallNFTables,
		},
		{
			name:   "nft with running firewalld picks firewalld",
			bins:   []string{"nft", "firewall-cmd", "iptables"},
			fwdOut: "running\n",
			want:   FirewallFirewalld,
		},
		{
			name:   "nft with stopped firewalld falls back to nft",
			bins:   []string{"nft", "firewall-cmd", "iptables"},
			fwdOut: "not running\n",
			want:   FirewallNFTables,
		},
		{
			name:   "nft with firewalld error falls back to nft",
			bins:   []string{"nft", "firewall-cmd"},
			fwdErr: errors.New("not running"),
			want:   FirewallNFTables,
		},
		{
			name:   "nft with inactive ufw and running firewalld picks firewalld",
			bins:   []string{"nft", "ufw", "firewall-cmd"},
			ufwOut: "Status: inactive\n",
			fwdOut: "running\n",
			want:   FirewallFirewalld,
		},
		{
			name: "pure nft",
			bins: []string{"nft"},
			want: FirewallNFTables,
		},
		{
			name: "pure iptables",
			bins: []string{"iptables"},
			want: FirewallIPTables,
		},
		{
			name: "none",
			bins: nil,
			want: FirewallNone,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRunner(tc.bins...)
			r.handler = func(name string, args []string, _ string) (string, error) {
				if name == "ufw" && slices.Equal(args, []string{"status"}) {
					return tc.ufwOut, tc.ufwErr
				}
				if name == "firewall-cmd" && slices.Equal(args, []string{"--state"}) {
					return tc.fwdOut, tc.fwdErr
				}
				return "", nil
			}
			got := DetectFirewallBackend(r)
			if got != tc.want {
				t.Fatalf("DetectFirewallBackend() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNFTablesManagerApplyAndCleanup(t *testing.T) {
	ctx := context.Background()
	r := newFakeRunner("nft")
	mgr := NewNFTablesManager(r)

	plan := FirewallPlan{
		AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}},
		UDPHops:    []UDPHopRule{{From: 20000, To: 30000, TargetPort: 18443}},
	}
	if err := mgr.Apply(ctx, plan); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(r.calls) != 1 || r.calls[0].name != "nft" || !slices.Equal(r.calls[0].args, []string{"-f", "-"}) {
		t.Fatalf("unexpected nft call: %+v", r.calls)
	}
	script := r.calls[0].stdin
	if strings.Contains(script, "flush ruleset") {
		t.Fatalf("nft script MUST NOT contain flush ruleset:\n%s", script)
	}
	for _, want := range []string{
		"add table inet sing_box_aio",
		"delete table inet sing_box_aio",
		"table inet sing_box_aio {",
		"tcp dport 443 accept",
		"udp dport 18443 accept",
		"udp dport 20000-30000 accept",
		`iifname != "lo" fib daddr type local udp dport 20000-30000 redirect to :18443`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("nft script missing %q:\n%s", want, script)
		}
	}

	// 表不存在时 Cleanup 幂等返回 nil
	r.handler = func(name string, args []string, _ string) (string, error) {
		return "", errors.New("Error: No such file or directory")
	}
	if err := mgr.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup should ignore missing table, got: %v", err)
	}
}

type fakeIPTablesState struct {
	chains map[string][]string // key: "<tool>:<table>:<chain>"
}

func newFakeIPTablesState() *fakeIPTablesState {
	return &fakeIPTablesState{
		chains: map[string][]string{
			"iptables:filter:INPUT":    {"-j HOST_DEFAULT"},
			"iptables:nat:PREROUTING":  {"-j HOST_NAT"},
			"ip6tables:filter:INPUT":   {"-j HOST_V6_DEFAULT"},
			"ip6tables:nat:PREROUTING": {"-j HOST_V6_NAT"},
		},
	}
}

func (s *fakeIPTablesState) handle(name string, args []string, _ string) (string, error) {
	if name != "iptables" && name != "ip6tables" {
		return "", nil
	}
	table := "filter"
	rest := args
	if len(rest) >= 2 && rest[0] == "-t" {
		table = rest[1]
		rest = rest[2:]
	}
	if len(rest) == 0 {
		return "", errors.New("empty iptables args")
	}
	key := func(chain string) string { return name + ":" + table + ":" + chain }

	switch rest[0] {
	case "-F":
		if len(rest) == 1 {
			return "", errors.New("FORBIDDEN bare flush")
		}
		chain := rest[1]
		if _, ok := s.chains[key(chain)]; !ok {
			return "", errors.New("no chain")
		}
		s.chains[key(chain)] = nil
		return "", nil
	case "-n":
		// -n -L <chain>
		chain := rest[2]
		if _, ok := s.chains[key(chain)]; !ok {
			return "", errors.New("no chain")
		}
		return "", nil
	case "-N":
		chain := rest[1]
		if _, ok := s.chains[key(chain)]; ok {
			return "", errors.New("chain exists")
		}
		s.chains[key(chain)] = nil
		return "", nil
	case "-X":
		chain := rest[1]
		if len(s.chains[key(chain)]) > 0 {
			return "", errors.New("chain not empty")
		}
		delete(s.chains, key(chain))
		return "", nil
	case "-E":
		oldChain, newChain := rest[1], rest[2]
		rules, ok := s.chains[key(oldChain)]
		if !ok {
			return "", errors.New("no source chain")
		}
		if _, exists := s.chains[key(newChain)]; exists {
			return "", errors.New("target chain exists")
		}
		delete(s.chains, key(oldChain))
		s.chains[key(newChain)] = rules
		prefix := name + ":" + table + ":"
		oldJump, newJump := "-j "+oldChain, "-j "+newChain
		for k, chainRules := range s.chains {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			for i, r := range chainRules {
				if r == oldJump {
					chainRules[i] = newJump
				}
			}
		}
		return "", nil
	case "-A":
		chain := rest[1]
		rule := strings.Join(rest[2:], " ")
		s.chains[key(chain)] = append(s.chains[key(chain)], rule)
		return "", nil
	case "-C":
		chain := rest[1]
		rule := strings.Join(rest[2:], " ")
		if slices.Contains(s.chains[key(chain)], rule) {
			return "", nil
		}
		return "", errors.New("rule missing")
	case "-I":
		chain := rest[1]
		rule := strings.Join(rest[3:], " ")
		s.chains[key(chain)] = append([]string{rule}, s.chains[key(chain)]...)
		return "", nil
	case "-D":
		chain := rest[1]
		rule := strings.Join(rest[2:], " ")
		idx := slices.Index(s.chains[key(chain)], rule)
		if idx < 0 {
			return "", errors.New("rule missing")
		}
		s.chains[key(chain)] = slices.Delete(s.chains[key(chain)], idx, idx+1)
		return "", nil
	default:
		return "", fmt.Errorf("unexpected iptables op: %v", args)
	}
}

func TestIPTablesManagerIdempotentApplyAndCleanup(t *testing.T) {
	ctx := context.Background()
	st := newFakeIPTablesState()
	r := newFakeRunner("iptables", "ip6tables")
	r.handler = st.handle

	mgr := NewIPTablesManager(r)
	plan := FirewallPlan{
		AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}},
		UDPHops:    []UDPHopRule{{From: 20000, To: 30000, TargetPort: 18443}},
	}

	// 连续 Apply 两次验证幂等性（跳转规则不重复，不执行裸 -F）
	if err := mgr.Apply(ctx, plan); err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if err := mgr.Apply(ctx, plan); err != nil {
		t.Fatalf("second Apply: %v", err)
	}

	for _, c := range r.calls {
		if (c.name == "iptables" || c.name == "ip6tables") && len(c.args) == 1 && c.args[0] == "-F" {
			t.Fatalf("forbidden bare flush invoked: %+v", c)
		}
	}

	for _, tool := range []string{"iptables", "ip6tables"} {
		in := st.chains[tool+":filter:INPUT"]
		if countOccurrences(in, "-j "+IPTablesInChain) != 1 {
			t.Fatalf("%s INPUT should contain exactly 1 jump rule, got %v", tool, in)
		}
		nat := st.chains[tool+":nat:PREROUTING"]
		if countOccurrences(nat, "-j "+IPTablesNatChain) != 1 {
			t.Fatalf("%s PREROUTING should contain exactly 1 jump rule, got %v", tool, nat)
		}
		natRules := st.chains[tool+":nat:"+IPTablesNatChain]
		wantNat := "! -i lo -m addrtype --dst-type LOCAL -p udp --dport 20000:30000 -j REDIRECT --to-ports 18443"
		if !slices.Contains(natRules, wantNat) {
			t.Fatalf("%s missing scoped hop redirect rule %q: %v", tool, wantNat, natRules)
		}
	}

	// 清理后自有链消失、宿主机默认规则完好无损
	if err := mgr.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	for _, k := range []string{
		"iptables:filter:" + IPTablesInChain,
		"iptables:nat:" + IPTablesNatChain,
		"ip6tables:filter:" + IPTablesInChain,
		"ip6tables:nat:" + IPTablesNatChain,
	} {
		if _, exists := st.chains[k]; exists {
			t.Fatalf("custom chain %s was not deleted", k)
		}
	}
	if !slices.Equal(st.chains["iptables:filter:INPUT"], []string{"-j HOST_DEFAULT"}) {
		t.Fatalf("host INPUT chain was altered: %v", st.chains["iptables:filter:INPUT"])
	}
	if !slices.Equal(st.chains["iptables:nat:PREROUTING"], []string{"-j HOST_NAT"}) {
		t.Fatalf("host PREROUTING chain was altered: %v", st.chains["iptables:nat:PREROUTING"])
	}
}

func TestUFWAndFirewalldFrontends(t *testing.T) {
	ctx := context.Background()

	t.Run("ufw allow and tagged cleanup", func(t *testing.T) {
		ipt := newFakeIPTablesState()
		r := newFakeRunner("ufw", "iptables", "ip6tables")
		var deleted []int
		r.handler = func(name string, args []string, stdin string) (string, error) {
			if name == "ufw" {
				if slices.Equal(args, []string{"status", "numbered"}) {
					return "Status: active\n[ 1] 22/tcp ALLOW IN Anywhere\n[ 2] 443/tcp ALLOW IN Anywhere # sing-box-aio\n[ 3] 20000:30000/udp ALLOW IN Anywhere # sing-box-aio\n", nil
				}
				if len(args) == 3 && args[0] == "--force" && args[1] == "delete" {
					n, _ := strconv.Atoi(args[2])
					deleted = append(deleted, n)
				}
				return "", nil
			}
			return ipt.handle(name, args, stdin)
		}

		mgr := NewIPTablesManager(r, WithFirewallFrontEnd(FirewallUFW))
		if err := mgr.Apply(ctx, FirewallPlan{
			AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}},
			UDPHops:    []UDPHopRule{{From: 20000, To: 30000, TargetPort: 18443}},
		}); err != nil {
			t.Fatalf("Apply ufw: %v", err)
		}
		if !reflect.DeepEqual(deleted, []int{3, 2}) {
			t.Fatalf("expected reverse deletion of tagged rules [3,2], got %v", deleted)
		}
		if !r.hasCall("ufw", "allow", "443/tcp", "comment", "sing-box-aio") {
			t.Fatalf("expected tagged ufw allow call")
		}
		if _, exists := ipt.chains["iptables:nat:"+IPTablesNatChain]; !exists {
			t.Fatalf("expected iptables NAT chain for UDP hopping under ufw")
		}
	})

	t.Run("firewalld isolated service xml", func(t *testing.T) {
		root := t.TempDir()
		ipt := newFakeIPTablesState()
		r := newFakeRunner("firewall-cmd", "iptables")
		r.handler = func(name string, args []string, stdin string) (string, error) {
			if name == "firewall-cmd" {
				return "success\n", nil
			}
			return ipt.handle(name, args, stdin)
		}

		mgr := NewIPTablesManager(r, WithFirewallFrontEnd(FirewallFirewalld), WithFirewallRootDir(root))
		if err := mgr.Apply(ctx, FirewallPlan{
			AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}},
			UDPHops:    []UDPHopRule{{From: 20000, To: 30000, TargetPort: 18443}},
		}); err != nil {
			t.Fatalf("Apply firewalld: %v", err)
		}
		xmlPath := filepath.Join(root, "etc/firewalld/services/sing-box-aio.xml")
		xml, err := os.ReadFile(xmlPath)
		if err != nil {
			t.Fatalf("read firewalld xml: %v", err)
		}
		if !strings.Contains(string(xml), `<port protocol="udp" port="20000-30000"/>`) {
			t.Fatalf("unexpected firewalld xml:\n%s", xml)
		}
		if err := mgr.Cleanup(ctx); err != nil {
			t.Fatalf("Cleanup firewalld: %v", err)
		}
		if fileExists(xmlPath) {
			t.Fatalf("firewalld service xml was not deleted")
		}
	})
}

func TestCleanupAllManagedFirewalls(t *testing.T) {
	ctx := context.Background()

	t.Run("cleans all backends isolated namespaces only", func(t *testing.T) {
		root := t.TempDir()
		xmlPath := filepath.Join(root, "etc/firewalld/services/sing-box-aio.xml")
		writeTestFile(t, xmlPath, "<service/>")

		ipt := newFakeIPTablesState()
		// 预先创建自有链与跳转规则，确保 CleanupAllManagedFirewalls 只清理它们
		for _, tool := range []string{"iptables", "ip6tables"} {
			ipt.chains[tool+":filter:"+IPTablesInChain] = []string{"-p tcp --dport 443 -j ACCEPT"}
			ipt.chains[tool+":filter:INPUT"] = append([]string{"-j " + IPTablesInChain}, ipt.chains[tool+":filter:INPUT"]...)
			ipt.chains[tool+":nat:"+IPTablesNatChain] = []string{"! -i lo -m addrtype --dst-type LOCAL -p udp --dport 20000:30000 -j REDIRECT --to-ports 18443"}
			ipt.chains[tool+":nat:PREROUTING"] = append([]string{"-j " + IPTablesNatChain}, ipt.chains[tool+":nat:PREROUTING"]...)
		}

		var ufwDeleted []int
		r := newFakeRunner("nft", "ufw", "firewall-cmd", "iptables", "ip6tables")
		r.handler = func(name string, args []string, stdin string) (string, error) {
			switch name {
			case "nft":
				return "", errors.New("Error: No such file or directory")
			case "ufw":
				if slices.Equal(args, []string{"status"}) {
					return "Status: active\n", nil
				}
				if slices.Equal(args, []string{"status", "numbered"}) {
					return "Status: active\n[ 1] 22/tcp ALLOW IN Anywhere\n[ 2] 443/tcp ALLOW IN Anywhere # sing-box-aio\n", nil
				}
				if len(args) == 3 && args[0] == "--force" && args[1] == "delete" {
					n, _ := strconv.Atoi(args[2])
					ufwDeleted = append(ufwDeleted, n)
				}
				return "", nil
			case "firewall-cmd":
				return "success\n", nil
			default:
				return ipt.handle(name, args, stdin)
			}
		}

		if err := CleanupAllManagedFirewalls(ctx, r, root); err != nil {
			t.Fatalf("CleanupAllManagedFirewalls: %v", err)
		}
		if !r.hasCall("nft", "delete", "table", "inet", NFTTableName) {
			t.Fatalf("expected nft delete managed table")
		}
		if !reflect.DeepEqual(ufwDeleted, []int{2}) {
			t.Fatalf("expected only commented ufw rule [2] deleted, got %v", ufwDeleted)
		}
		if fileExists(xmlPath) {
			t.Fatalf("expected firewalld service xml removed")
		}
		if !r.hasCall("firewall-cmd", "--permanent", "--remove-service="+firewalldServiceName) {
			t.Fatalf("expected firewall-cmd remove service")
		}
		for _, k := range []string{
			"iptables:filter:" + IPTablesInChain,
			"iptables:nat:" + IPTablesNatChain,
			"ip6tables:filter:" + IPTablesInChain,
			"ip6tables:nat:" + IPTablesNatChain,
		} {
			if _, exists := ipt.chains[k]; exists {
				t.Fatalf("custom chain %s still exists", k)
			}
		}
		if !slices.Equal(ipt.chains["iptables:filter:INPUT"], []string{"-j HOST_DEFAULT"}) {
			t.Fatalf("host INPUT altered: %v", ipt.chains["iptables:filter:INPUT"])
		}
	})

	t.Run("skips ufw when status fails and firewalld when xml missing", func(t *testing.T) {
		root := t.TempDir()
		r := newFakeRunner("ufw", "firewall-cmd")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "ufw" && slices.Equal(args, []string{"status"}) {
				return "", errors.New("ufw unavailable")
			}
			return "", nil
		}
		if err := CleanupAllManagedFirewalls(ctx, r, root); err != nil {
			t.Fatalf("expected graceful skip, got: %v", err)
		}
		if r.hasCall("ufw", "status", "numbered") {
			t.Fatalf("must not query ufw numbered when ufw status failed")
		}
		if r.hasCall("firewall-cmd", "--reload") {
			t.Fatalf("must not reload firewalld when sing-box-aio.xml does not exist")
		}
	})
}

func countOccurrences(items []string, target string) int {
	n := 0
	for _, item := range items {
		if item == target {
			n++
		}
	}
	return n
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsIPv6OnlyAndDefaultNAT64DNS(t *testing.T) {
	if DefaultNAT64DNS != "2a00:1098:2b::1" {
		t.Fatalf("DefaultNAT64DNS = %q, want 2a00:1098:2b::1", DefaultNAT64DNS)
	}
	tests := []struct {
		v4   string
		v6   string
		want bool
	}{
		{"", "2001:db8::1", true},
		{"  ", " 2001:db8::1 ", true},
		{"203.0.113.1", "2001:db8::1", false},
		{"203.0.113.1", "", false},
		{"", "", false},
	}
	for _, tc := range tests {
		if got := IsIPv6Only(tc.v4, tc.v6); got != tc.want {
			t.Errorf("IsIPv6Only(%q, %q) = %v, want %v", tc.v4, tc.v6, got, tc.want)
		}
	}
}

func TestDetectPublicGeo(t *testing.T) {
	var ipinfoHits, ipapiHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ipinfo-ok":
			ipinfoHits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ip":"198.51.100.7","city":"San Jose","region":"California","country":"US","org":"AS13335 Cloudflare, Inc."}`))
		case "/ipapi-ok":
			ipapiHits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ip":"2001:db8::7","city":"Tokyo","region":"Tokyo","country_name":"Japan","country_code":"JP","asn":"AS24940","org":"Hetzner Online GmbH"}`))
		case "/fail-500":
			http.Error(w, "boom", http.StatusInternalServerError)
		case "/bad-json":
			_, _ = w.Write([]byte(`{not-json`))
		case "/empty-json":
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. ipinfo.io 格式解析（含 ASN/Org 拆分）。
	geo, err := DetectPublicGeo(context.Background(), ProbeOptions{
		HTTPClient:   srv.Client(),
		GeoEndpoints: []string{srv.URL + "/ipinfo-ok"},
	})
	if err != nil {
		t.Fatalf("DetectPublicGeo(ipinfo) failed: %v", err)
	}
	if geo.IP != "198.51.100.7" || geo.CountryCode != "US" || geo.Country != "US" ||
		geo.Region != "California" || geo.City != "San Jose" ||
		geo.ASN != "AS13335" || geo.Org != "Cloudflare, Inc." {
		t.Fatalf("unexpected ipinfo geo: %+v", geo)
	}

	// 2. 多源回退：前序源返回 500、非法 JSON、空对象时自动回退至 ipapi.co。
	geo, err = DetectPublicGeo(context.Background(), ProbeOptions{
		HTTPClient: srv.Client(),
		GeoEndpoints: []string{
			srv.URL + "/fail-500",
			srv.URL + "/bad-json",
			srv.URL + "/empty-json",
			srv.URL + "/ipapi-ok",
		},
	})
	if err != nil {
		t.Fatalf("DetectPublicGeo(fallback) failed: %v", err)
	}
	if geo.IP != "2001:db8::7" || geo.Country != "Japan" || geo.CountryCode != "JP" ||
		geo.Region != "Tokyo" || geo.ASN != "AS24940" || geo.Org != "Hetzner Online GmbH" {
		t.Fatalf("unexpected ipapi fallback geo: %+v", geo)
	}

	// 3. 全部源失败时返回错误且不 panic。
	if _, err := DetectPublicGeo(context.Background(), ProbeOptions{
		HTTPClient:   srv.Client(),
		GeoEndpoints: []string{srv.URL + "/fail-500", srv.URL + "/bad-json"},
	}); err == nil {
		t.Fatalf("expected error when all geo endpoints fail")
	}

	// 4. ProbeHost 默认不发起 geo 请求；开启 DetectGeo 且失败时不阻断初始化。
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "etc/os-release"), "ID=debian\nVERSION_ID=12\n")
	writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "6.1.0\n")
	writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "bbr\n")

	beforeHits := ipinfoHits
	if _, err := ProbeHost(context.Background(), ProbeOptions{
		Runner:       newFakeRunner(),
		RootDir:      root,
		HTTPClient:   srv.Client(),
		GeoEndpoints: []string{srv.URL + "/ipinfo-ok"},
		SkipPublicIP: true,
	}); err != nil {
		t.Fatalf("ProbeHost(default) failed: %v", err)
	}
	if ipinfoHits != beforeHits {
		t.Fatalf("ProbeHost must not query geo when DetectGeo is false")
	}

	info, err := ProbeHost(context.Background(), ProbeOptions{
		Runner:        newFakeRunner(),
		RootDir:       root,
		HTTPClient:    srv.Client(),
		IPv4Endpoints: []string{srv.URL + "/fail-500"},
		IPv6Endpoints: []string{srv.URL + "/v6-missing"},
		GeoEndpoints:  []string{srv.URL + "/fail-500"},
		DetectGeo:     true,
	})
	if err != nil {
		t.Fatalf("ProbeHost(DetectGeo failure) must succeed gracefully, got: %v", err)
	}
	if info.Geo != (GeoInfo{}) {
		t.Fatalf("expected empty geo on failure, got %+v", info.Geo)
	}
	_ = ipapiHits
}

func TestWorkingDirStateDirAndStreamLogs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	r := newFakeRunner("systemctl", "journalctl", "rc-service", "rc-update", "tail")
	r.streamHandler = func(_ context.Context, stdout, stderr io.Writer, name string, args []string) error {
		_, _ = io.WriteString(stdout, "stream:"+name+":"+strings.Join(args, " "))
		return nil
	}

	sd := NewSystemdManager(ManagerOptions{Runner: r, RootDir: root})
	spec := DefaultSingBoxServiceSpec("/usr/local/bin/sing-box", "/etc/sing-box/config.json")
	if err := sd.Install(ctx, spec); err != nil {
		t.Fatalf("systemd Install: %v", err)
	}
	workDir := filepath.Join(root, DefaultSingBoxWorkingDir)
	if !isDir(workDir) {
		t.Fatalf("expected WorkingDirectory %s created on systemd Install", workDir)
	}
	unit, _ := os.ReadFile(filepath.Join(root, "etc/systemd/system/sing-box.service"))
	if !strings.Contains(string(unit), "StateDirectory=sing-box-aio\n") {
		t.Fatalf("expected StateDirectory=sing-box-aio in unit:\n%s", unit)
	}

	var outBuf, errBuf bytes.Buffer
	if err := sd.StreamLogs(ctx, SingBoxServiceName, 25, &outBuf, &errBuf); err != nil {
		t.Fatalf("systemd StreamLogs: %v", err)
	}
	if !strings.Contains(outBuf.String(), "journalctl:-u sing-box.service --no-pager -n 25 -f") {
		t.Fatalf("unexpected systemd StreamLogs output: %q", outBuf.String())
	}

	// Cancel context during streaming returns nil cleanly.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	r.streamHandler = func(ctx context.Context, _, _ io.Writer, _ string, _ []string) error {
		return ctx.Err()
	}
	if err := sd.StreamLogs(cancelCtx, SingBoxServiceName, 10, &outBuf, &errBuf); err != nil {
		t.Fatalf("expected nil on cancelled systemd StreamLogs, got %v", err)
	}

	// OpenRC WorkingDirectory + StreamLogs + newline rejection
	orcRoot := t.TempDir()
	orc := NewOpenRCManager(ManagerOptions{Runner: r, RootDir: orcRoot})
	if err := orc.Install(ctx, spec); err != nil {
		t.Fatalf("openrc Install: %v", err)
	}
	if !isDir(filepath.Join(orcRoot, DefaultSingBoxWorkingDir)) {
		t.Fatalf("expected WorkingDirectory created on openrc Install")
	}

	r.streamHandler = func(_ context.Context, stdout, _ io.Writer, name string, args []string) error {
		_, _ = io.WriteString(stdout, name+" "+strings.Join(args, " "))
		return nil
	}
	outBuf.Reset()
	if err := orc.StreamLogs(ctx, SingBoxServiceName, 15, &outBuf, &errBuf); err != nil {
		t.Fatalf("openrc StreamLogs: %v", err)
	}
	wantLogPath := filepath.Join(orcRoot, "var/log/sing-box.log")
	if outBuf.String() != "tail -n 15 -f "+wantLogPath {
		t.Fatalf("unexpected openrc StreamLogs output: %q", outBuf.String())
	}
	if err := orc.StreamLogs(cancelCtx, SingBoxServiceName, 15, &outBuf, &errBuf); err != nil {
		t.Fatalf("expected nil on cancelled openrc StreamLogs, got %v", err)
	}

	// Newline injection rejected in ServiceSpec and SetSchedule.
	badSpec := spec
	badSpec.Description = "ok\nExecStart=/bin/evil"
	if err := sd.Install(ctx, badSpec); err == nil {
		t.Fatalf("expected newline rejection in systemd Install")
	}
	if err := orc.Install(ctx, badSpec); err == nil {
		t.Fatalf("expected newline rejection in openrc Install")
	}
	if err := sd.SetSchedule(ctx, CertSyncScheduleName, time.Hour, "/bin/true\nExecStart=/bin/evil"); err == nil {
		t.Fatalf("expected newline rejection in systemd SetSchedule")
	}
	if err := orc.SetSchedule(ctx, CertSyncScheduleName, time.Hour, "/bin/true\n* * * * * /bin/evil"); err == nil {
		t.Fatalf("expected newline rejection in openrc SetSchedule")
	}
}

func TestOpenRCBusyBoxCrontabAndSuperviseDaemonQuoting(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "etc/alpine-release"), "3.21.0\n")
	crontabPath := filepath.Join(root, "var/spool/cron/crontabs/root")
	writeTestFile(t, crontabPath, "0 3 * * * /usr/bin/host-backup\n")

	r := newFakeRunner("rc-service", "rc-update")
	mgr := NewOpenRCManager(ManagerOptions{Runner: r, RootDir: root})

	spec := ServiceSpec{
		Name:             SingBoxServiceName,
		Description:      "demo $HOME `id` 'quoted'",
		ExecStart:        "/usr/local/bin/sing-box run -c /etc/sing-box/config.json",
		ExecStartPre:     []string{"-/bin/echo $HOME `id`"},
		WorkingDirectory: DefaultSingBoxWorkingDir,
		Environment:      []string{"API_TOKEN=sec'ret$1`x`", "PLAIN=val"},
	}
	if err := mgr.Install(ctx, spec); err != nil {
		t.Fatalf("Install: %v", err)
	}
	scriptBytes, err := os.ReadFile(filepath.Join(root, "etc/init.d/sing-box"))
	if err != nil {
		t.Fatalf("read init script: %v", err)
	}
	script := string(scriptBytes)
	if !strings.Contains(script, `supervisor="supervise-daemon"`) ||
		!strings.Contains(script, "respawn_delay=3") ||
		!strings.Contains(script, "respawn_max=5") {
		t.Fatalf("expected supervise-daemon config in script:\n%s", script)
	}
	if strings.Contains(script, "command_background=true") {
		t.Fatalf("must not emit bare command_background=true:\n%s", script)
	}
	if !strings.Contains(script, `description='demo $HOME `+"`id`"+` '\''quoted'\'''`) {
		t.Fatalf("description not POSIX single-quoted safely:\n%s", script)
	}
	if !strings.Contains(script, `export API_TOKEN='sec'\''ret$1`+"`x`"+`'`) || !strings.Contains(script, "export PLAIN='val'") {
		t.Fatalf("Environment exports missing or unsafe:\n%s", script)
	}
	if !strings.Contains(script, `'/bin/echo' '$HOME' '`+"`id`"+`' || true`) {
		t.Fatalf("start_pre not POSIX single-quoted safely:\n%s", script)
	}

	// BusyBox crontab writes 0600 without root column and preserves host lines.
	if err := mgr.SetSchedule(ctx, CertSyncScheduleName, 12*time.Hour, "/usr/local/bin/sing-box-aio cert sync"); err != nil {
		t.Fatalf("SetSchedule: %v", err)
	}
	info, err := os.Stat(crontabPath)
	if err != nil {
		t.Fatalf("stat crontab: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("crontab perm = %o, want 0600", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(crontabPath)
	content := string(raw)
	if !strings.Contains(content, "0 3 * * * /usr/bin/host-backup\n") {
		t.Fatalf("host crontab line lost:\n%s", content)
	}
	if !strings.Contains(content, "# BEGIN sing-box-aio:sing-box-aio-cert-sync\n0 */12 * * * /usr/local/bin/sing-box-aio cert sync\n# END sing-box-aio:sing-box-aio-cert-sync\n") {
		t.Fatalf("unexpected busybox crontab block:\n%s", content)
	}
	if strings.Contains(content, " root /usr/local/bin/sing-box-aio") {
		t.Fatalf("busybox crontab must not include root user column:\n%s", content)
	}

	// Idempotent update + clean removal preserves host line.
	if err := mgr.SetSchedule(ctx, CertSyncScheduleName, 6*time.Hour, "/usr/local/bin/sing-box-aio cert sync"); err != nil {
		t.Fatalf("SetSchedule update: %v", err)
	}
	raw, _ = os.ReadFile(crontabPath)
	if strings.Count(string(raw), "# BEGIN sing-box-aio:sing-box-aio-cert-sync") != 1 || !strings.Contains(string(raw), "0 */6 * * * /usr/local/bin/sing-box-aio cert sync") {
		t.Fatalf("expected single updated block:\n%s", raw)
	}
	if err := mgr.DisableSchedule(ctx, CertSyncScheduleName); err != nil {
		t.Fatalf("DisableSchedule: %v", err)
	}
	raw, _ = os.ReadFile(crontabPath)
	if string(raw) != "0 3 * * * /usr/bin/host-backup\n" {
		t.Fatalf("expected host crontab preserved verbatim, got %q", string(raw))
	}

	// OpenRC Logs reads only the tail of large files.
	var big strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&big, "log-line-%04d\n", i)
	}
	writeTestFile(t, filepath.Join(root, "var/log/sing-box.log"), big.String())
	tail, err := mgr.Logs(ctx, SingBoxServiceName, 3)
	if err != nil || tail != "log-line-4998\nlog-line-4999\nlog-line-5000\n" {
		t.Fatalf("unexpected tail logs: %q err=%v", tail, err)
	}
}

func TestFirewallEnhancements(t *testing.T) {
	ctx := context.Background()

	t.Run("DetectNFTDropChains filters external input drop chains", func(t *testing.T) {
		r := newFakeRunner("nft")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "nft" && slices.Equal(args, []string{"-j", "list", "ruleset"}) {
				return `{"nftables":[
					{"chain":{"family":"inet","table":"filter","name":"input","hook":"input","policy":"drop"}},
					{"chain":{"family":"ip","table":"custom","name":"in","hook":"input","policy":"accept"}},
					{"chain":{"family":"inet","table":"sing_box_aio","name":"input","hook":"input","policy":"drop"}},
					{"chain":{"family":"inet","table":"filter","name":"forward","hook":"forward","policy":"drop"}}
				]}`, nil
			}
			return "", errors.New("unexpected")
		}
		chains, err := DetectNFTDropChains(ctx, r)
		if err != nil {
			t.Fatalf("DetectNFTDropChains: %v", err)
		}
		if !slices.Equal(chains, []string{"inet filter input"}) {
			t.Fatalf("got chains %v, want [inet filter input]", chains)
		}
	})

	t.Run("firewalld reloads before query/add-service and after", func(t *testing.T) {
		root := t.TempDir()
		r := newFakeRunner("firewall-cmd", "iptables")
		var fwCalls []string
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "firewall-cmd" {
				joined := strings.Join(args, " ")
				fwCalls = append(fwCalls, joined)
				if joined == "--permanent --query-service=sing-box-aio" {
					return "no", errors.New("exit 1")
				}
				return "success", nil
			}
			return "", nil
		}
		mgr := NewIPTablesManager(r, WithFirewallFrontEnd(FirewallFirewalld), WithFirewallRootDir(root))
		if err := mgr.Apply(ctx, FirewallPlan{AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}}}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		want := []string{
			"--reload",
			"--permanent --query-service=sing-box-aio",
			"--permanent --add-service=sing-box-aio",
			"--reload",
		}
		if !slices.Equal(fwCalls, want) {
			t.Fatalf("firewall-cmd order = %v, want %v", fwCalls, want)
		}
	})

	t.Run("pure nftables DNAT fallback when ufw has nft but no iptables", func(t *testing.T) {
		r := newFakeRunner("ufw", "nft")
		var appliedNFT string
		r.handler = func(name string, args []string, stdin string) (string, error) {
			if name == "nft" && slices.Equal(args, []string{"-f", "-"}) {
				appliedNFT = stdin
			}
			return "", nil
		}
		mgr := NewIPTablesManager(r, WithFirewallFrontEnd(FirewallUFW))
		if err := mgr.Apply(ctx, FirewallPlan{
			AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}},
			UDPHops:    []UDPHopRule{{From: 20000, To: 20010, TargetPort: 8443}},
		}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if !strings.Contains(appliedNFT, "table inet "+NFTNatTableName) || !strings.Contains(appliedNFT, "redirect to :8443") {
			t.Fatalf("expected isolated nft NAT fallback script, got:\n%s", appliedNFT)
		}
		if strings.Contains(appliedNFT, "chain input") {
			t.Fatalf("NAT fallback table must not contain filter input chain:\n%s", appliedNFT)
		}
		if err := mgr.Cleanup(ctx); err != nil {
			t.Fatalf("Cleanup: %v", err)
		}
		if !r.hasCall("nft", "delete", "table", "inet", NFTNatTableName) {
			t.Fatalf("expected cleanup of %s table, calls=%+v", NFTNatTableName, r.calls)
		}
	})

	t.Run("ACME HTTP-01 adds TCP 80 only when referenced by enabled protocol", func(t *testing.T) {
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Certificates.Providers = []state.CertProvider{{Tag: "le", Type: "acme", Challenge: ""}}
		st.Protocols.AnyTLS.Enabled = true
		st.Protocols.AnyTLS.Port = 8443
		st.Protocols.AnyTLS.CertRef = "le"
		plan := BuildFirewallPlan(st)
		has80 := false
		for _, r := range plan.AllowRules {
			if r.Proto == "tcp" && r.From <= 80 && r.To >= 80 {
				has80 = true
			}
		}
		if !has80 {
			t.Fatalf("expected TCP 80 for enabled ACME HTTP-01 protocol, got %+v", plan.AllowRules)
		}

		st.Certificates.Providers[0].Challenge = "dns01"
		plan = BuildFirewallPlan(st)
		for _, r := range plan.AllowRules {
			if r.Proto == "tcp" && r.From <= 80 && r.To >= 80 {
				t.Fatalf("dns01 provider must not open TCP 80, got %+v", plan.AllowRules)
			}
		}
	})

	t.Run("ip6tables unavailability tolerated and iptables-restore --noflush used atomically", func(t *testing.T) {
		r := newFakeRunner("iptables", "iptables-restore", "ip6tables", "ip6tables-restore")
		var sawV4Restore string
		r.handler = func(name string, args []string, stdin string) (string, error) {
			switch name {
			case "iptables-restore":
				sawV4Restore = stdin
				return "", nil
			case "ip6tables-restore":
				return "", errors.New("ip6tables-restore: can't initialize ip6tables table 'filter': Address family not supported by protocol")
			default:
				return "", nil
			}
		}
		mgr := NewIPTablesManager(r)
		if err := mgr.Apply(ctx, FirewallPlan{AllowRules: []PortRule{{Proto: "tcp", From: 443, To: 443}}}); err != nil {
			t.Fatalf("expected IPv4-only Apply to succeed, got %v", err)
		}
		if !r.hasCall("iptables-restore", "--noflush") || !strings.Contains(sawV4Restore, "-A "+IPTablesInChain+" -p tcp --dport 443 -j ACCEPT") {
			t.Fatalf("expected atomic iptables-restore --noflush, got %q", sawV4Restore)
		}
	})
}
