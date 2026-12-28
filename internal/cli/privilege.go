package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	annotationPrivilege     = "sbaio.privilege"
	privilegeNone           = "none"
	permissionDeniedMessage = "需要 root 权限：当前为普通用户，无法读写系统配置、管理服务或同步防火墙"
)

var systemManagedPrefixes = []string{
	"/etc",
	"/var/lib/sing-box",
	app.DefaultWorkingDir,
	app.DefaultStateDir,
	app.DefaultSingBoxDir,
	"/usr",
	"/lib",
	"/root",
}

func markPrivilegeNone(cmd *cobra.Command) *cobra.Command {
	if cmd == nil {
		return nil
	}
	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string)
	}
	cmd.Annotations[annotationPrivilege] = privilegeNone
	return cmd
}

func (o *Options) effectiveUID() int {
	if o != nil && o.EffectiveUID != nil {
		return o.EffectiveUID()
	}
	return os.Geteuid()
}

func (o *Options) runtimeGOOS() string {
	if o != nil && strings.TrimSpace(o.RuntimeGOOS) != "" {
		return strings.TrimSpace(o.RuntimeGOOS)
	}
	return runtime.GOOS
}

func (o *Options) isTTY() bool {
	if o != nil && o.IsTTY != nil {
		return o.IsTTY()
	}
	return defaultIsTTY()
}

func isSystemManagedPath(statePath string) bool {
	trimmed := strings.TrimSpace(statePath)
	if trimmed == "" {
		return true
	}
	cleaned := filepath.Clean(trimmed)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	candidates := []string{cleaned}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil && resolved != cleaned {
		candidates = append(candidates, resolved)
	} else if parentResolved, perr := filepath.EvalSymlinks(filepath.Dir(cleaned)); perr == nil {
		alt := filepath.Join(parentResolved, filepath.Base(cleaned))
		if alt != cleaned {
			candidates = append(candidates, alt)
		}
	}
	defaultState := filepath.Clean(app.DefaultStatePath)
	for _, cand := range candidates {
		if cand == defaultState {
			return true
		}
		for _, prefix := range systemManagedPrefixes {
			p := filepath.Clean(prefix)
			if cand == p || strings.HasPrefix(cand, p+"/") {
				return true
			}
			if rp, err := filepath.EvalSymlinks(p); err == nil && rp != p {
				if cand == rp || strings.HasPrefix(cand, rp+"/") {
					return true
				}
			}
		}
	}
	return false
}

func isExemptBuiltinCommand(cmd *cobra.Command) bool {
	switch cmd.Name() {
	case "help", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return true
	default:
		return false
	}
}

func requiresSystemPrivilege(cmd *cobra.Command, opts *Options) bool {
	if cmd == nil {
		return false
	}
	if isExemptBuiltinCommand(cmd) {
		return false
	}
	// 非 Runnable 的父级分组命令只输出帮助信息，不触发系统权限门禁。
	if cmd.Run == nil && cmd.RunE == nil {
		return false
	}
	if cmd.Annotations != nil && cmd.Annotations[annotationPrivilege] == privilegeNone {
		return false
	}
	// 根命令仅在即将启动交互式 AltScreen TUI 时要求 root；非 TTY 或无 RunTUI 仅输出帮助。
	if cmd == cmd.Root() {
		return opts != nil && opts.isTTY() && opts.RunTUI != nil
	}
	return true
}

func checkPrivilege(cmd *cobra.Command, opts *Options) error {
	if !requiresSystemPrivilege(cmd, opts) {
		return nil
	}
	if opts.runtimeGOOS() != "linux" {
		return nil
	}
	if opts.effectiveUID() == 0 {
		return nil
	}
	if !isSystemManagedPath(opts.StatePath) {
		return nil
	}
	return app.PermissionError("permission_denied", permissionDeniedMessage, os.ErrPermission)
}

func formatSudoCommand(args []string) string {
	parts := make([]string, 0, len(args)+2)
	parts = append(parts, "sudo", "sbaio")
	for _, arg := range args {
		parts = append(parts, shellQuoteArg(arg))
	}
	return strings.Join(parts, " ")
}

func formatPermissionHint(args []string) string {
	return fmt.Sprintf("提示：请使用 sudo 重新运行：\n  %s", formatSudoCommand(args))
}

func shellQuoteArg(arg string) string {
	if arg == "" {
		return "''"
	}
	if !strings.ContainsAny(arg, " \t\r\n'\"\\$`;&|<>()*?!#~[]{}") {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
