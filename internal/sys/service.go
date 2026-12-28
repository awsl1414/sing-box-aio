package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	SingBoxServiceName       = "sing-box"
	SubServerServiceName     = "sing-box-aio-sub"
	CertSyncScheduleName     = "cert-sync"
	RulesetSyncScheduleName  = "ruleset-sync"
	DefaultSingBoxWorkingDir = app.DefaultWorkingDir

	scheduleUnitPrefix = "sing-box-aio-"
	defaultLogLines    = 100
	defaultJitterDelay = 5 * time.Minute
	tailReadChunkSize  = 32 * 1024
	maxTailReadBytes   = 8 * 1024 * 1024
)

type ManagerOptions struct {
	Runner          Runner
	RootDir         string
	RandomizedDelay time.Duration
}

type ServiceSpec struct {
	Name             string
	Description      string
	ExecStartPre     []string
	ExecStart        string
	ExecReload       string
	After            []string
	Wants            []string
	Restart          string
	RestartSec       string
	WorkingDirectory string
	Environment      []string
	LimitNOFILE      int
}

type ServiceStatus struct {
	Name    string `json:"name"`
	Active  bool   `json:"active"`
	Enabled bool   `json:"enabled"`
	State   string `json:"state"`
	PID     int    `json:"pid"`
	Raw     string `json:"raw,omitempty"`
}

// ServiceManager 统一抽象 systemd 与 Alpine OpenRC 守护服务管理。
type ServiceManager interface {
	Backend() InitSystem
	Install(ctx context.Context, spec ServiceSpec) error
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string) error
	Restart(ctx context.Context, name string) error
	Reload(ctx context.Context, name string) error
	Status(ctx context.Context, name string) (ServiceStatus, error)
	Logs(ctx context.Context, name string, lines int) (string, error)
	StreamLogs(ctx context.Context, name string, lines int, stdout, stderr io.Writer) error
	Remove(ctx context.Context, name string) error
}

// ScheduleManager 统一抽象 systemd timer 与 Alpine cron.d 定时任务管理。
type ScheduleManager interface {
	Backend() InitSystem
	SetSchedule(ctx context.Context, name string, interval time.Duration, execStart string) error
	DisableSchedule(ctx context.Context, name string) error
}

func DefaultSingBoxServiceSpec(binaryPath, configPath string) ServiceSpec {
	if binaryPath == "" {
		binaryPath = app.DefaultCoreBinaryPath
	}
	if configPath == "" {
		configPath = app.DefaultConfigPath
	}
	return ServiceSpec{
		Name:             SingBoxServiceName,
		Description:      "sing-box service",
		ExecStart:        fmt.Sprintf("%s run -c %s", quoteSystemdArg(binaryPath), quoteSystemdArg(configPath)),
		ExecReload:       "/bin/kill -HUP $MAINPID",
		After:            []string{"network-online.target", "nss-lookup.target"},
		Wants:            []string{"network-online.target"},
		Restart:          "on-failure",
		RestartSec:       "5s",
		WorkingDirectory: DefaultSingBoxWorkingDir,
		LimitNOFILE:      1048576,
	}
}

// FormatSyncFirewallExecStartPre 生成非致命（- 前缀）的防火墙规则重启自愈前置命令。
func FormatSyncFirewallExecStartPre(selfBin, statePath string) string {
	if strings.TrimSpace(selfBin) == "" {
		selfBin = app.DefaultSelfBinaryPath
	}
	if strings.TrimSpace(statePath) != "" {
		return fmt.Sprintf("-%s --state %s core sync-firewall", quoteSystemdArg(selfBin), quoteSystemdArg(statePath))
	}
	return fmt.Sprintf("-%s core sync-firewall", quoteSystemdArg(selfBin))
}

func DefaultSubServerServiceSpec(binaryPath, statePath string) ServiceSpec {
	if binaryPath == "" {
		binaryPath = app.DefaultSelfBinaryPath
	}
	execStart := quoteSystemdArg(binaryPath) + " sub-server"
	if statePath != "" {
		execStart = fmt.Sprintf("%s --state %s sub-server", quoteSystemdArg(binaryPath), quoteSystemdArg(statePath))
	}
	return ServiceSpec{
		Name:        SubServerServiceName,
		Description: "sing-box-aio subscription server",
		ExecStart:   execStart,
		ExecReload:  "/bin/kill -HUP $MAINPID",
		After:       []string{"network-online.target"},
		Wants:       []string{"network-online.target"},
		Restart:     "on-failure",
		RestartSec:  "5s",
		LimitNOFILE: 65536,
	}
}

func quoteSystemdArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if strings.ContainsAny(arg, " \t\"'\\") {
		escaped := strings.ReplaceAll(arg, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return arg
}

func NewServiceManager(init InitSystem, opts ManagerOptions) (ServiceManager, error) {
	switch init {
	case InitSystemd:
		return NewSystemdManager(opts), nil
	case InitOpenRC:
		return NewOpenRCManager(opts), nil
	default:
		return nil, fmt.Errorf("unsupported init system: %q", init)
	}
}

func NewScheduleManager(init InitSystem, opts ManagerOptions) (ScheduleManager, error) {
	switch init {
	case InitSystemd:
		return NewSystemdManager(opts), nil
	case InitOpenRC:
		return NewOpenRCManager(opts), nil
	default:
		return nil, fmt.Errorf("unsupported init system: %q", init)
	}
}

type SystemdManager struct {
	runner          Runner
	rootDir         string
	randomizedDelay time.Duration
}

func NewSystemdManager(opts ManagerOptions) *SystemdManager {
	delay := opts.RandomizedDelay
	if delay <= 0 {
		delay = defaultJitterDelay
	}
	return &SystemdManager{
		runner:          defaultRunner(opts.Runner),
		rootDir:         normalizeRootDir(opts.RootDir),
		randomizedDelay: delay,
	}
}

func (m *SystemdManager) Backend() InitSystem { return InitSystemd }

func (m *SystemdManager) unitPath(name string) string {
	return filepath.Join(m.rootDir, "etc/systemd/system", name+".service")
}

func (m *SystemdManager) timerPath(name string) string {
	return filepath.Join(m.rootDir, "etc/systemd/system", name+".timer")
}

// Install 原子写入 .service 单元并执行 daemon-reload 与 enable；命令失败时回滚单元文件。
func (m *SystemdManager) Install(ctx context.Context, spec ServiceSpec) error {
	if err := validateServiceSpec(spec); err != nil {
		return err
	}
	if err := ensureWorkingDirectory(m.rootDir, spec.WorkingDirectory); err != nil {
		return err
	}

	path := m.unitPath(spec.Name)
	backup := captureFileSnapshot(path)

	content := renderSystemdServiceUnit(spec)
	if err := atomicWriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write systemd unit %s: %w", path, err)
	}

	unit := spec.Name + ".service"
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		restoreFileSnapshot(path, backup)
		return fmt.Errorf("reload systemd daemon for %s: %w", unit, err)
	}
	if _, err := m.runner.Run(ctx, "systemctl", "enable", unit); err != nil {
		restoreFileSnapshot(path, backup)
		_, _ = m.runner.Run(ctx, "systemctl", "daemon-reload")
		return fmt.Errorf("enable systemd unit %s: %w", unit, err)
	}
	return nil
}

func (m *SystemdManager) Start(ctx context.Context, name string) error {
	return m.control(ctx, "start", name)
}

func (m *SystemdManager) Stop(ctx context.Context, name string) error {
	return m.control(ctx, "stop", name)
}

func (m *SystemdManager) Restart(ctx context.Context, name string) error {
	return m.control(ctx, "restart", name)
}

func (m *SystemdManager) Reload(ctx context.Context, name string) error {
	return m.control(ctx, "reload", name)
}

func (m *SystemdManager) control(ctx context.Context, action, name string) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	unit := name + ".service"
	if _, err := m.runner.Run(ctx, "systemctl", action, unit); err != nil {
		return fmt.Errorf("systemctl %s %s: %w", action, unit, err)
	}
	return nil
}

func (m *SystemdManager) Status(ctx context.Context, name string) (ServiceStatus, error) {
	if err := validateUnitName(name); err != nil {
		return ServiceStatus{}, err
	}
	unit := name + ".service"
	out, err := m.runner.Run(
		ctx,
		"systemctl",
		"show",
		"--property=ActiveState,MainPID,UnitFileState",
		"--no-pager",
		unit,
	)
	if err != nil {
		return ServiceStatus{Name: name, State: "unknown", Raw: out}, fmt.Errorf("query systemd status for %s: %w", unit, err)
	}
	return parseSystemdStatus(name, out), nil
}

func (m *SystemdManager) Logs(ctx context.Context, name string, lines int) (string, error) {
	if err := validateUnitName(name); err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = defaultLogLines
	}
	args := []string{"-u", name + ".service", "--no-pager", "-n", strconv.Itoa(lines)}
	out, err := m.runner.Run(ctx, "journalctl", args...)
	if err != nil {
		return out, fmt.Errorf("read journalctl logs for %s: %w", name, err)
	}
	return out, nil
}

func (m *SystemdManager) StreamLogs(ctx context.Context, name string, lines int, stdout, stderr io.Writer) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	if lines <= 0 {
		lines = defaultLogLines
	}
	args := []string{"-u", name + ".service", "--no-pager", "-n", strconv.Itoa(lines), "-f"}
	if err := m.runner.RunStream(ctx, stdout, stderr, "journalctl", args...); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("stream journalctl logs for %s: %w", name, err)
	}
	return nil
}

// Remove 停用并仅删除自有单元文件，随后执行 daemon-reload（单元不存在时幂等）。
func (m *SystemdManager) Remove(ctx context.Context, name string) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	path := m.unitPath(name)
	if fileExists(path) {
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", name+".service")
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove systemd unit %s: %w", path, err)
		}
	}
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("reload systemd daemon after removing %s: %w", name, err)
	}
	return nil
}

// SetSchedule 原子写入并启用 sing-box-aio-<name>.service 与 .timer（附带随机抖动）。
func (m *SystemdManager) SetSchedule(ctx context.Context, name string, interval time.Duration, execStart string) error {
	base, err := scheduleUnitName(name)
	if err != nil {
		return err
	}
	if interval <= 0 {
		return fmt.Errorf("schedule %q: interval must be positive, got %s", name, interval)
	}
	if strings.TrimSpace(execStart) == "" {
		return fmt.Errorf("schedule %q: execStart must not be empty", name)
	}
	if err := rejectNewlines("execStart", execStart); err != nil {
		return fmt.Errorf("schedule %q: %w", name, err)
	}

	svcPath := m.unitPath(base)
	tmrPath := m.timerPath(base)
	svcBackup := captureFileSnapshot(svcPath)
	tmrBackup := captureFileSnapshot(tmrPath)

	jitter := effectiveJitter(interval, m.randomizedDelay)
	svcContent := renderSystemdOneshotUnit(base, execStart)
	tmrContent := renderSystemdTimerUnit(base, interval, jitter)

	if err := atomicWriteFile(svcPath, []byte(svcContent), 0o644); err != nil {
		return fmt.Errorf("write schedule service %s: %w", svcPath, err)
	}
	if err := atomicWriteFile(tmrPath, []byte(tmrContent), 0o644); err != nil {
		restoreFileSnapshot(svcPath, svcBackup)
		return fmt.Errorf("write schedule timer %s: %w", tmrPath, err)
	}

	rollback := func() {
		restoreFileSnapshot(svcPath, svcBackup)
		restoreFileSnapshot(tmrPath, tmrBackup)
	}

	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		rollback()
		return fmt.Errorf("reload systemd daemon for schedule %s: %w", base, err)
	}
	if _, err := m.runner.Run(ctx, "systemctl", "enable", "--now", base+".timer"); err != nil {
		rollback()
		_, _ = m.runner.Run(ctx, "systemctl", "daemon-reload")
		return fmt.Errorf("enable systemd timer %s.timer: %w", base, err)
	}
	return nil
}

// DisableSchedule 停用并仅清理自有定时任务的 .timer 与 .service 文件。
func (m *SystemdManager) DisableSchedule(ctx context.Context, name string) error {
	base, err := scheduleUnitName(name)
	if err != nil {
		return err
	}
	svcPath := m.unitPath(base)
	tmrPath := m.timerPath(base)

	if fileExists(tmrPath) {
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", base+".timer")
	}
	if err := os.Remove(tmrPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove schedule timer %s: %w", tmrPath, err)
	}
	if err := os.Remove(svcPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove schedule service %s: %w", svcPath, err)
	}
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("reload systemd daemon after disabling %s: %w", base, err)
	}
	return nil
}

type OpenRCManager struct {
	runner  Runner
	rootDir string
}

func NewOpenRCManager(opts ManagerOptions) *OpenRCManager {
	return &OpenRCManager{
		runner:  defaultRunner(opts.Runner),
		rootDir: normalizeRootDir(opts.RootDir),
	}
}

func (m *OpenRCManager) Backend() InitSystem { return InitOpenRC }

func (m *OpenRCManager) initPath(name string) string {
	return filepath.Join(m.rootDir, "etc/init.d", name)
}

func (m *OpenRCManager) cronPath(base string) string {
	return filepath.Join(m.rootDir, "etc/cron.d", base)
}

func (m *OpenRCManager) rootCrontabPath() string {
	return filepath.Join(m.rootDir, "var/spool/cron/crontabs/root")
}

// Install 原子写入 /etc/init.d/<name> 并加入 default runlevel；失败时回滚。
func (m *OpenRCManager) Install(ctx context.Context, spec ServiceSpec) error {
	if err := validateServiceSpec(spec); err != nil {
		return err
	}
	if err := ensureWorkingDirectory(m.rootDir, spec.WorkingDirectory); err != nil {
		return err
	}

	path := m.initPath(spec.Name)
	backup := captureFileSnapshot(path)

	content := renderOpenRCScript(spec)
	if err := atomicWriteFile(path, []byte(content), 0o755); err != nil {
		return fmt.Errorf("write openrc script %s: %w", path, err)
	}
	if _, err := m.runner.Run(ctx, "rc-update", "add", spec.Name, "default"); err != nil {
		restoreFileSnapshot(path, backup)
		return fmt.Errorf("enable openrc service %s: %w", spec.Name, err)
	}
	return nil
}

func (m *OpenRCManager) Start(ctx context.Context, name string) error {
	return m.control(ctx, "start", name)
}

func (m *OpenRCManager) Stop(ctx context.Context, name string) error {
	return m.control(ctx, "stop", name)
}

func (m *OpenRCManager) Restart(ctx context.Context, name string) error {
	return m.control(ctx, "restart", name)
}

func (m *OpenRCManager) Reload(ctx context.Context, name string) error {
	return m.control(ctx, "reload", name)
}

func (m *OpenRCManager) control(ctx context.Context, action, name string) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "rc-service", name, action); err != nil {
		return fmt.Errorf("rc-service %s %s: %w", name, action, err)
	}
	return nil
}

func (m *OpenRCManager) Status(ctx context.Context, name string) (ServiceStatus, error) {
	if err := validateUnitName(name); err != nil {
		return ServiceStatus{}, err
	}

	status := ServiceStatus{Name: name, State: "unknown"}
	out, err := m.runner.Run(ctx, "rc-service", name, "status")
	status.Raw = out
	lower := strings.ToLower(out)
	switch {
	case strings.Contains(lower, "started"):
		status.Active = true
		status.State = "active"
	case strings.Contains(lower, "crashed"):
		status.State = "failed"
	case strings.Contains(lower, "stopped") || strings.Contains(lower, "inactive"):
		status.State = "inactive"
	case err != nil:
		status.State = "inactive"
	}

	if runlevels, rErr := m.runner.Run(ctx, "rc-update", "show", "default"); rErr == nil {
		status.Enabled = containsServiceToken(runlevels, name)
	}
	if pidBytes, pErr := os.ReadFile(filepath.Join(m.rootDir, "run", name+".pid")); pErr == nil {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(string(pidBytes))); convErr == nil && pid > 0 {
			status.PID = pid
		}
	}
	return status, nil
}

func (m *OpenRCManager) Logs(_ context.Context, name string, lines int) (string, error) {
	if err := validateUnitName(name); err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = defaultLogLines
	}
	logPath := filepath.Join(m.rootDir, "var/log", name+".log")
	out, err := readTailLines(logPath, lines)
	if err != nil {
		return "", fmt.Errorf("read openrc log %s: %w", logPath, err)
	}
	return out, nil
}

func (m *OpenRCManager) StreamLogs(ctx context.Context, name string, lines int, stdout, stderr io.Writer) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	if lines <= 0 {
		lines = defaultLogLines
	}
	logPath := filepath.Join(m.rootDir, "var/log", name+".log")
	if err := m.runner.RunStream(ctx, stdout, stderr, "tail", "-n", strconv.Itoa(lines), "-f", logPath); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("stream openrc logs for %s: %w", name, err)
	}
	return nil
}

// Remove 停止并取消注册 OpenRC 服务，仅删除自有 /etc/init.d/<name> 文件。
func (m *OpenRCManager) Remove(ctx context.Context, name string) error {
	if err := validateUnitName(name); err != nil {
		return err
	}
	path := m.initPath(name)
	if fileExists(path) {
		_, _ = m.runner.Run(ctx, "rc-service", name, "stop")
		_, _ = m.runner.Run(ctx, "rc-update", "del", name, "default")
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove openrc script %s: %w", path, err)
		}
	}
	return nil
}

// SetSchedule 根据宿主 cron 实现写入定时任务：
// Alpine/BusyBox crond 使用 /var/spool/cron/crontabs/root（0600，无用户名列，按标记块隔离）；
// Vixie cron 使用 /etc/cron.d/sing-box-aio-<name>（0644，带 root 列）。
func (m *OpenRCManager) SetSchedule(ctx context.Context, name string, interval time.Duration, execStart string) error {
	base, err := scheduleUnitName(name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(execStart) == "" {
		return fmt.Errorf("schedule %q: execStart must not be empty", name)
	}
	if err := rejectNewlines("execStart", execStart); err != nil {
		return fmt.Errorf("schedule %q: %w", name, err)
	}
	expr, err := formatCronSchedule(interval)
	if err != nil {
		return fmt.Errorf("schedule %q: %w", name, err)
	}
	trimmedExec := strings.TrimSpace(execStart)

	if detectCronMode(ctx, m.rootDir, m.runner) == cronModeBusyBoxRootTab {
		path := m.rootCrontabPath()
		existing, readErr := os.ReadFile(path)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return fmt.Errorf("read busybox crontab %s: %w", path, readErr)
		}
		updated := upsertCrontabBlock(string(existing), base, fmt.Sprintf("%s %s", expr, trimmedExec))
		if err := atomicWriteFile(path, []byte(updated), app.PrivateFileMode); err != nil {
			return fmt.Errorf("write busybox crontab %s: %w", path, err)
		}
		return nil
	}

	content := fmt.Sprintf("# Managed by sing-box-aio (%s)\n%s root %s\n", base, expr, trimmedExec)
	path := m.cronPath(base)
	if err := atomicWriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write cron schedule %s: %w", path, err)
	}
	return nil
}

// DisableSchedule 仅清理自有定时任务（BusyBox crontab 中仅移除对应标记块，Vixie 删除自有文件）。
func (m *OpenRCManager) DisableSchedule(ctx context.Context, name string) error {
	base, err := scheduleUnitName(name)
	if err != nil {
		return err
	}
	if detectCronMode(ctx, m.rootDir, m.runner) == cronModeBusyBoxRootTab {
		path := m.rootCrontabPath()
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("read busybox crontab %s: %w", path, readErr)
		}
		updated, changed := removeCrontabBlock(string(existing), base)
		if !changed {
			return nil
		}
		if err := atomicWriteFile(path, []byte(updated), app.PrivateFileMode); err != nil {
			return fmt.Errorf("write busybox crontab %s: %w", path, err)
		}
		return nil
	}

	path := m.cronPath(base)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove cron schedule %s: %w", path, err)
	}
	return nil
}

type cronMode int

const (
	cronModeVixieDir cronMode = iota
	cronModeBusyBoxRootTab
)

func detectCronMode(ctx context.Context, rootDir string, r Runner) cronMode {
	root := normalizeRootDir(rootDir)
	if fileExists(filepath.Join(root, "etc/alpine-release")) {
		return cronModeBusyBoxRootTab
	}
	if r != nil && hasCmd(r, "crond") {
		if ctx == nil {
			ctx = context.Background()
		}
		helpCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		out, err := r.Run(helpCtx, "crond", "--help")
		cancel()
		combined := strings.ToLower(out)
		if err != nil {
			combined += " " + strings.ToLower(err.Error())
		}
		if strings.Contains(combined, "busybox") {
			return cronModeBusyBoxRootTab
		}
	}
	if isDir(filepath.Join(root, "var/spool/cron/crontabs")) && !isDir(filepath.Join(root, "etc/cron.d")) {
		return cronModeBusyBoxRootTab
	}
	return cronModeVixieDir
}

func cronBlockMarkers(base string) (begin, end string) {
	return "# BEGIN sing-box-aio:" + base, "# END sing-box-aio:" + base
}

func upsertCrontabBlock(content, base, jobLine string) string {
	begin, end := cronBlockMarkers(base)
	stripped, _ := removeCrontabBlock(content, base)
	block := begin + "\n" + jobLine + "\n" + end + "\n"
	if stripped == "" {
		return block
	}
	if !strings.HasSuffix(stripped, "\n") {
		stripped += "\n"
	}
	return stripped + block
}

func removeCrontabBlock(content, base string) (string, bool) {
	if content == "" {
		return "", false
	}
	begin, end := cronBlockMarkers(base)
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	out := make([]string, 0, len(lines))
	inBlock := false
	changed := false
	for _, line := range lines {
		if line == begin {
			inBlock = true
			changed = true
			continue
		}
		if inBlock {
			if line == end {
				inBlock = false
			}
			continue
		}
		out = append(out, line)
	}
	if !changed {
		return content, false
	}
	if len(out) == 0 {
		return "", true
	}
	return strings.Join(out, "\n") + "\n", true
}

func renderSystemdServiceUnit(spec ServiceSpec) string {
	var b strings.Builder
	desc := spec.Description
	if desc == "" {
		desc = spec.Name
	}
	after := spec.After
	if len(after) == 0 {
		after = []string{"network-online.target"}
	}
	restart := spec.Restart
	if restart == "" {
		restart = "on-failure"
	}
	restartSec := spec.RestartSec
	if restartSec == "" {
		restartSec = "5s"
	}

	b.WriteString("[Unit]\n")
	fmt.Fprintf(&b, "Description=%s\n", desc)
	fmt.Fprintf(&b, "After=%s\n", strings.Join(after, " "))
	if len(spec.Wants) > 0 {
		fmt.Fprintf(&b, "Wants=%s\n", strings.Join(spec.Wants, " "))
	}

	b.WriteString("\n[Service]\n")
	b.WriteString("Type=simple\n")
	if spec.WorkingDirectory != "" {
		fmt.Fprintf(&b, "WorkingDirectory=%s\n", spec.WorkingDirectory)
		if sd := deriveStateDirectory(spec.WorkingDirectory); sd != "" {
			fmt.Fprintf(&b, "StateDirectory=%s\n", sd)
		}
	}
	for _, env := range spec.Environment {
		fmt.Fprintf(&b, "Environment=%s\n", env)
	}
	for _, pre := range spec.ExecStartPre {
		if trimmed := strings.TrimSpace(pre); trimmed != "" {
			fmt.Fprintf(&b, "ExecStartPre=%s\n", trimmed)
		}
	}
	fmt.Fprintf(&b, "ExecStart=%s\n", spec.ExecStart)
	if spec.ExecReload != "" {
		fmt.Fprintf(&b, "ExecReload=%s\n", spec.ExecReload)
	}
	fmt.Fprintf(&b, "Restart=%s\n", restart)
	fmt.Fprintf(&b, "RestartSec=%s\n", restartSec)
	if spec.LimitNOFILE > 0 {
		fmt.Fprintf(&b, "LimitNOFILE=%d\n", spec.LimitNOFILE)
	}

	b.WriteString("\n[Install]\n")
	b.WriteString("WantedBy=multi-user.target\n")
	return b.String()
}

func renderSystemdOneshotUnit(base, execStart string) string {
	return fmt.Sprintf(`[Unit]
Description=sing-box-aio scheduled task (%s)
After=network-online.target

[Service]
Type=oneshot
ExecStart=%s
`, base, strings.TrimSpace(execStart))
}

func renderSystemdTimerUnit(base string, interval, jitter time.Duration) string {
	return fmt.Sprintf(`[Unit]
Description=sing-box-aio timer (%s)

[Timer]
OnBootSec=5m
OnUnitActiveSec=%s
RandomizedDelaySec=%s
Persistent=true
Unit=%s.service

[Install]
WantedBy=timers.target
`, base, formatSystemdDuration(interval), formatSystemdDuration(jitter), base)
}

func deriveStateDirectory(workingDir string) string {
	clean := filepath.Clean(strings.TrimSpace(workingDir))
	if clean == app.DefaultWorkingDir {
		return filepath.Base(app.DefaultWorkingDir)
	}
	if strings.HasPrefix(clean, "/var/lib/") {
		rel := strings.TrimPrefix(clean, "/var/lib/")
		if rel != "" && rel != "." && !strings.Contains(rel, "..") && !strings.ContainsAny(rel, " \t\r\n") {
			return rel
		}
	}
	return ""
}

func renderOpenRCScript(spec ServiceSpec) string {
	desc := spec.Description
	if desc == "" {
		desc = spec.Name
	}
	cmd, args := splitExecStart(spec.ExecStart)

	var b strings.Builder
	b.WriteString("#!/sbin/openrc-run\n\n")
	fmt.Fprintf(&b, "name=%s\n", posixSingleQuote(spec.Name))
	fmt.Fprintf(&b, "description=%s\n", posixSingleQuote(desc))
	fmt.Fprintf(&b, "command=%s\n", posixSingleQuote(cmd))
	if args != "" {
		fmt.Fprintf(&b, "command_args=%s\n", posixSingleQuote(args))
	}
	b.WriteString("supervisor=\"supervise-daemon\"\n")
	b.WriteString("respawn_delay=3\n")
	b.WriteString("respawn_max=5\n")
	b.WriteString("pidfile=\"/run/${RC_SVCNAME}.pid\"\n")
	b.WriteString("output_log=\"/var/log/${RC_SVCNAME}.log\"\n")
	b.WriteString("error_log=\"/var/log/${RC_SVCNAME}.log\"\n")
	if spec.WorkingDirectory != "" {
		fmt.Fprintf(&b, "directory=%s\n", posixSingleQuote(spec.WorkingDirectory))
	}
	if spec.LimitNOFILE > 0 {
		fmt.Fprintf(&b, "rc_ulimit=\"-n %d\"\n", spec.LimitNOFILE)
	}
	for _, env := range spec.Environment {
		key, val, ok := strings.Cut(strings.TrimSpace(env), "=")
		if !ok || !isValidEnvKey(key) {
			continue
		}
		fmt.Fprintf(&b, "export %s=%s\n", key, posixSingleQuote(val))
	}
	b.WriteString("\ndepend() {\n")
	b.WriteString("\tneed net\n")
	b.WriteString("\tafter firewall\n")
	b.WriteString("}\n")
	if hasNonEmpty(spec.ExecStartPre) {
		b.WriteString("\nstart_pre() {\n")
		for _, pre := range spec.ExecStartPre {
			trimmed := strings.TrimSpace(pre)
			if trimmed == "" {
				continue
			}
			nonFatal := strings.HasPrefix(trimmed, "-")
			if nonFatal {
				trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
			}
			if trimmed == "" {
				continue
			}
			quotedCmd := quoteCommandLinePOSIX(trimmed)
			if nonFatal {
				// 对应 systemd 的 "-" 前缀：前置命令失败时不阻断服务启动。
				fmt.Fprintf(&b, "\t%s || true\n", quotedCmd)
			} else {
				fmt.Fprintf(&b, "\t%s || return $?\n", quotedCmd)
			}
		}
		b.WriteString("}\n")
	}
	b.WriteString("\nextra_started_commands=\"reload\"\n")
	b.WriteString("reload() {\n")
	b.WriteString("\tebegin \"Reloading ${name}\"\n")
	b.WriteString("\tstart-stop-daemon --signal HUP --pidfile \"${pidfile}\"\n")
	b.WriteString("\teend $?\n")
	b.WriteString("}\n")
	return b.String()
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isValidEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func quoteCommandLinePOSIX(line string) string {
	tokens := splitCommandTokens(line)
	if len(tokens) == 0 {
		return posixSingleQuote(line)
	}
	quoted := make([]string, len(tokens))
	for i, tok := range tokens {
		quoted[i] = posixSingleQuote(tok)
	}
	return strings.Join(quoted, " ")
}

func splitCommandTokens(line string) []string {
	var tokens []string
	var cur strings.Builder
	inToken := false
	var quote byte
	escaped := false

	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			cur.WriteByte(c)
			inToken = true
			escaped = false
			continue
		}
		if c == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			inToken = true
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			inToken = true
			continue
		}
		if c == ' ' || c == '\t' {
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(c)
		inToken = true
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func hasNonEmpty(items []string) bool {
	for _, item := range items {
		if strings.TrimSpace(item) != "" {
			return true
		}
	}
	return false
}

func splitExecStart(execStart string) (cmd, args string) {
	trimmed := strings.TrimSpace(execStart)
	if strings.HasPrefix(trimmed, `"`) {
		var buf strings.Builder
		escaped := false
		for i := 1; i < len(trimmed); i++ {
			c := trimmed[i]
			if escaped {
				buf.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				return buf.String(), strings.TrimSpace(trimmed[i+1:])
			}
			buf.WriteByte(c)
		}
	}
	i := strings.IndexAny(trimmed, " \t")
	if i < 0 {
		return trimmed, ""
	}
	return trimmed[:i], strings.TrimSpace(trimmed[i:])
}

func parseSystemdStatus(name, out string) ServiceStatus {
	status := ServiceStatus{Name: name, State: "unknown", Raw: out}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ActiveState":
			status.State = v
			status.Active = v == "active"
		case "MainPID":
			if pid, err := strconv.Atoi(v); err == nil && pid > 0 {
				status.PID = pid
			}
		case "UnitFileState":
			status.Enabled = v == "enabled" || v == "enabled-runtime"
		}
	}
	return status
}

func containsServiceToken(output, name string) bool {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == name {
			return true
		}
	}
	return false
}

func tailLines(content string, n int) string {
	content = strings.TrimRight(content, "\n")
	if content == "" {
		return ""
	}
	lines := strings.Split(content, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}

func effectiveJitter(interval, configured time.Duration) time.Duration {
	if configured <= 0 {
		return 30 * time.Second
	}
	// 抖动上限取周期的 1/4，避免短周期任务被过度推迟。
	if max := interval / 4; max > 0 && configured > max {
		return max
	}
	return configured
}

func formatSystemdDuration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", int64(d/time.Hour))
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", int64(d/time.Minute))
	case d >= time.Second:
		return fmt.Sprintf("%ds", int64(d/time.Second))
	default:
		return "1s"
	}
}

func formatCronSchedule(d time.Duration) (string, error) {
	if d < time.Minute {
		return "", fmt.Errorf("cron interval must be at least 1m, got %s", d)
	}
	if d < time.Hour {
		mins := int(d / time.Minute)
		return fmt.Sprintf("*/%d * * * *", mins), nil
	}
	if d == 24*time.Hour {
		return "0 0 * * *", nil
	}
	if d < 24*time.Hour {
		hours := int((d + 30*time.Minute) / time.Hour)
		if hours < 1 {
			hours = 1
		}
		if hours >= 24 {
			return "0 0 * * *", nil
		}
		return fmt.Sprintf("0 */%d * * *", hours), nil
	}
	days := int(d / (24 * time.Hour))
	if days > 31 {
		days = 31
	}
	return fmt.Sprintf("0 0 */%d * *", days), nil
}

func validateUnitName(name string) error {
	if name == "" {
		return errors.New("service name must not be empty")
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid service name %q", name)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		valid := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.'
		if !valid {
			return fmt.Errorf("invalid service name %q: forbidden character %q", name, c)
		}
	}
	return nil
}

func scheduleUnitName(name string) (string, error) {
	if err := validateUnitName(name); err != nil {
		return "", err
	}
	if strings.HasPrefix(name, scheduleUnitPrefix) {
		return name, nil
	}
	return scheduleUnitPrefix + name, nil
}

type fileSnapshot struct {
	exists bool
	data   []byte
	mode   os.FileMode
}

func captureFileSnapshot(path string) fileSnapshot {
	info, err := os.Stat(path)
	if err != nil {
		return fileSnapshot{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fileSnapshot{}
	}
	return fileSnapshot{exists: true, data: data, mode: info.Mode().Perm()}
}

func restoreFileSnapshot(path string, snap fileSnapshot) {
	if !snap.exists {
		_ = os.Remove(path)
		return
	}
	_ = atomicWriteFile(path, snap.data, snap.mode)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readTailLines(path string, n int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	if size == 0 {
		return "", nil
	}

	var (
		offset    = size
		totalRead int64
		buf       []byte
	)
	for offset > 0 && totalRead < maxTailReadBytes {
		readSize := int64(tailReadChunkSize)
		if readSize > offset {
			readSize = offset
		}
		if remain := maxTailReadBytes - totalRead; readSize > remain {
			readSize = remain
		}
		offset -= readSize
		chunk := make([]byte, readSize)
		rn, readErr := f.ReadAt(chunk, offset)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", readErr
		}
		chunk = chunk[:rn]
		totalRead += int64(rn)

		merged := make([]byte, len(chunk)+len(buf))
		copy(merged, chunk)
		copy(merged[len(chunk):], buf)
		buf = merged

		trimmed := bytes.TrimRight(buf, "\n")
		if bytes.Count(trimmed, []byte{'\n'}) >= n {
			break
		}
	}

	return tailLines(string(buf), n), nil
}

func validateServiceSpec(spec ServiceSpec) error {
	if err := validateUnitName(spec.Name); err != nil {
		return err
	}
	if strings.TrimSpace(spec.ExecStart) == "" {
		return fmt.Errorf("service %q: ExecStart must not be empty", spec.Name)
	}
	fields := []struct {
		name string
		val  string
	}{
		{"Description", spec.Description},
		{"ExecStart", spec.ExecStart},
		{"ExecReload", spec.ExecReload},
		{"Restart", spec.Restart},
		{"RestartSec", spec.RestartSec},
		{"WorkingDirectory", spec.WorkingDirectory},
	}
	for _, f := range fields {
		if err := rejectNewlines(f.name, f.val); err != nil {
			return fmt.Errorf("service %q: %w", spec.Name, err)
		}
	}
	for i, item := range spec.After {
		if err := rejectNewlines(fmt.Sprintf("After[%d]", i), item); err != nil {
			return fmt.Errorf("service %q: %w", spec.Name, err)
		}
	}
	for i, item := range spec.Wants {
		if err := rejectNewlines(fmt.Sprintf("Wants[%d]", i), item); err != nil {
			return fmt.Errorf("service %q: %w", spec.Name, err)
		}
	}
	for i, item := range spec.ExecStartPre {
		if err := rejectNewlines(fmt.Sprintf("ExecStartPre[%d]", i), item); err != nil {
			return fmt.Errorf("service %q: %w", spec.Name, err)
		}
	}
	for i, item := range spec.Environment {
		if err := rejectNewlines(fmt.Sprintf("Environment[%d]", i), item); err != nil {
			return fmt.Errorf("service %q: %w", spec.Name, err)
		}
	}
	return nil
}

func rejectNewlines(field, val string) error {
	if strings.ContainsAny(val, "\r\n") {
		return fmt.Errorf("%s must not contain newline characters", field)
	}
	return nil
}

func ensureWorkingDirectory(rootDir, workingDir string) error {
	trimmed := strings.TrimSpace(workingDir)
	if trimmed == "" {
		return nil
	}
	target := filepath.Join(normalizeRootDir(rootDir), trimmed)
	if err := os.MkdirAll(target, app.SystemDirMode); err != nil {
		return fmt.Errorf("create working directory %s: %w", target, err)
	}
	return nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, app.SystemDirMode); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".sbaio-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if !bytes.Equal(data, nil) {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("write temp file: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpPath, path, err)
	}
	committed = true
	return nil
}
