package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const defaultBBRSysctlPath = "/etc/sysctl.d/99-sing-box-aio-bbr.conf"

// UninstallOptions 控制卸载清理范围。
type UninstallOptions struct {
	// Purge 为 true 时彻底删除 state.json、托管证书目录与规则集缓存目录。
	Purge bool
}

// UninstallResult 汇总卸载清理结果与保留清单。
type UninstallResult struct {
	Purge            bool     `json:"purge"`
	ServicesRemoved  []string `json:"services_removed,omitempty"`
	SchedulesRemoved []string `json:"schedules_removed,omitempty"`
	FirewallCleaned  bool     `json:"firewall_cleaned"`
	FirewallBackend  string   `json:"firewall_backend,omitempty"`
	FilesRemoved     []string `json:"files_removed,omitempty"`
	DirsRemoved      []string `json:"dirs_removed,omitempty"`
	Preserved        []string `json:"preserved,omitempty"`
	Errors           []string `json:"errors,omitempty"`
}

// Uninstall 幂等执行卸载清理：停用并移除托管服务与定时任务、零残留清理防火墙命名空间、删除生成配置；
// 默认保留 state.json 与证书，仅在 Purge 为 true 时彻底清理持久化数据。
func (s *Service) Uninstall(ctx context.Context, opts UninstallOptions) (*UninstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	result := &UninstallResult{Purge: opts.Purge}
	configPath := DefaultConfigPath
	statePath := state.DefaultStatePath
	if s.deps.Store != nil {
		if p := strings.TrimSpace(s.deps.Store.Path()); p != "" {
			statePath = p
		}
	}
	certDir := s.certDir()
	cacheDir := routing.DefaultCacheDir
	var (
		st           *state.State
		selfCertPath string
		selfKeyPath  string
	)

	if s.deps.Store != nil {
		loaded, err := s.deps.Store.Load()
		if err != nil {
			if app.IsPermissionError(err) {
				return nil, app.PermissionError("permission_denied", fmt.Sprintf("无权读取状态文件 %s: %v", s.deps.Store.Path(), err), err)
			}
		} else if loaded != nil {
			st = loaded
			configPath = configPathOf(st)
			if p := strings.TrimSpace(st.Routing.Ruleset.CacheDir); p != "" {
				cacheDir = p
			}
			selfCertPath = strings.TrimSpace(st.Certificates.SelfSigned.CertPath)
			selfKeyPath = strings.TrimSpace(st.Certificates.SelfSigned.KeyPath)
		}
	}
	cacheDBPath := s.cacheDBPath(st)

	if s.deps.ServiceManager != nil {
		for _, svcName := range []string{sys.SingBoxServiceName, sys.SubServerServiceName} {
			if err := s.deps.ServiceManager.Remove(ctx, svcName); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("移除服务 %s 失败: %v", svcName, err))
				continue
			}
			result.ServicesRemoved = append(result.ServicesRemoved, svcName)
		}
	}

	if s.deps.ScheduleManager != nil {
		for _, schedName := range []string{sys.CertSyncScheduleName, sys.RulesetSyncScheduleName} {
			if err := s.deps.ScheduleManager.DisableSchedule(ctx, schedName); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("移除定时任务 %s 失败: %v", schedName, err))
				continue
			}
			result.SchedulesRemoved = append(result.SchedulesRemoved, schedName)
		}
	}

	if s.deps.Firewall != nil {
		result.FirewallBackend = string(s.deps.Firewall.Backend())
	}
	switch {
	case s.deps.FirewallCleanup != nil:
		if err := s.deps.FirewallCleanup(ctx); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("清理防火墙规则失败: %v", err))
		} else {
			result.FirewallCleaned = true
		}
	case s.deps.Firewall != nil:
		if err := s.deps.Firewall.Cleanup(ctx); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("清理防火墙规则失败: %v", err))
		} else {
			result.FirewallCleaned = true
		}
	}

	for _, target := range []string{configPath, configPath + ".bak", configPath + ".tmp"} {
		removed, err := removeFileIfExists(target)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("删除文件 %s 失败: %v", target, err))
		} else if removed {
			result.FilesRemoved = append(result.FilesRemoved, target)
		}
	}

	if !opts.Purge {
		result.Preserved = append(result.Preserved, statePath, certDir, cacheDir)
	} else {
		for _, target := range []string{statePath, statePath + ".bak", statePath + ".tmp", cacheDBPath} {
			if removed, err := removeFileIfExists(target); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("删除文件 %s 失败: %v", target, err))
			} else if removed {
				result.FilesRemoved = append(result.FilesRemoved, target)
			}
		}

		for _, certFile := range []string{selfCertPath, selfKeyPath} {
			if certFile == "" {
				continue
			}
			if !isPathWithinDir(certFile, certDir) {
				if _, err := os.Stat(certFile); err == nil {
					result.Preserved = append(result.Preserved, certFile)
				}
				continue
			}
			if removed, err := removeFileIfExists(certFile); err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("删除证书文件 %s 失败: %v", certFile, err))
			} else if removed {
				result.FilesRemoved = append(result.FilesRemoved, certFile)
			}
		}

		for _, dir := range []string{certDir, cacheDir} {
			if !isSafeDirToRemove(dir) {
				result.Errors = append(result.Errors, fmt.Sprintf("跳过不安全的目录删除: %s", dir))
				continue
			}
			removed, err := removeDirIfExists(dir)
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("删除目录 %s 失败: %v", dir, err))
			} else if removed {
				result.DirsRemoved = append(result.DirsRemoved, dir)
			}
		}

		// 仅使用 os.Remove 尝试移除已清空的托管父目录，绝不递归删除可能存放用户数据的目录。
		for _, parentDir := range s.managedParentDirs(statePath, configPath, cacheDBPath) {
			if !isSafeDirToRemove(parentDir) {
				continue
			}
			removed, err := removeEmptyDirIfExists(parentDir)
			if err != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("删除空目录 %s 失败: %v", parentDir, err))
			} else if removed {
				result.DirsRemoved = append(result.DirsRemoved, parentDir)
			}
		}
	}

	bbrPath := s.bbrSysctlPath()
	if _, err := os.Stat(bbrPath); err == nil {
		result.Preserved = append(result.Preserved, bbrPath)
	}

	if len(result.Errors) > 0 {
		return result, app.SystemError("uninstall_partial_failed", fmt.Sprintf("卸载完成但存在 %d 项错误: %s", len(result.Errors), strings.Join(result.Errors, "; ")), nil)
	}
	return result, nil
}

func removeFileIfExists(path string) (bool, error) {
	if strings.TrimSpace(path) == "" {
		return false, nil
	}
	_, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return true, nil
}

func (s *Service) bbrSysctlPath() string {
	if root := strings.TrimSpace(s.deps.SysRootDir); root != "" && filepath.Clean(root) != "/" {
		return filepath.Join(root, strings.TrimPrefix(defaultBBRSysctlPath, "/"))
	}
	return defaultBBRSysctlPath
}

func (s *Service) managedParentDirs(statePath, configPath, cacheDBPath string) []string {
	if root := strings.TrimSpace(s.deps.SysRootDir); root != "" && filepath.Clean(root) != "/" {
		return uniqueCleanPaths(
			filepath.Join(root, "var/lib/sing-box-aio"),
			filepath.Join(root, "etc/sing-box-aio"),
			filepath.Join(root, "etc/sing-box"),
		)
	}
	if filepath.Clean(statePath) == filepath.Clean(state.DefaultStatePath) &&
		filepath.Clean(configPath) == filepath.Clean(DefaultConfigPath) {
		return []string{
			"/var/lib/sing-box-aio",
			"/etc/sing-box-aio",
			"/etc/sing-box",
		}
	}
	return uniqueCleanPaths(
		filepath.Dir(cacheDBPath),
		filepath.Dir(statePath),
		filepath.Dir(configPath),
	)
}

func uniqueCleanPaths(paths ...string) []string {
	seen := make(map[string]struct{}, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		cleaned := filepath.Clean(strings.TrimSpace(p))
		if cleaned == "" || cleaned == "." {
			continue
		}
		if _, dup := seen[cleaned]; dup {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func isPathWithinDir(targetPath, baseDir string) bool {
	target := strings.TrimSpace(targetPath)
	base := strings.TrimSpace(baseDir)
	if target == "" || base == "" {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(absTarget); err == nil {
		absTarget = resolved
	}
	if resolved, err := filepath.EvalSymlinks(absBase); err == nil {
		absBase = resolved
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func removeEmptyDirIfExists(dir string) (bool, error) {
	if strings.TrimSpace(dir) == "" {
		return false, nil
	}
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.Remove(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
			return false, nil
		}
		if entries, readErr := os.ReadDir(dir); readErr == nil && len(entries) > 0 {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func removeDirIfExists(dir string) (bool, error) {
	if strings.TrimSpace(dir) == "" {
		return false, nil
	}
	_, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	return true, nil
}

func isSafeDirToRemove(dir string) bool {
	cleaned := filepath.Clean(strings.TrimSpace(dir))
	if cleaned == "" || cleaned == "." || cleaned == string(filepath.Separator) {
		return false
	}
	switch cleaned {
	case "/etc", "/var", "/var/lib", "/usr", "/usr/local", "/opt", "/home", "/root", "/tmp":
		return false
	}
	if cleaned == filepath.Clean(os.TempDir()) {
		return false
	}
	return true
}
