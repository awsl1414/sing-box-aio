package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/protocol"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

const (
	// DefaultConfigPath 是 sing-box 服务端运行态配置的默认落盘路径。
	DefaultConfigPath = app.DefaultConfigPath

	configFileMode      os.FileMode = 0o640
	configDirMode       os.FileMode = app.SystemDirMode
	rollbackTimeout                 = 30 * time.Second
	defaultSettleDelay              = 150 * time.Millisecond
	serviceSettleChecks             = 3
)

// ApplyOptions 控制原子应用流水线的可选行为。
type ApplyOptions struct {
	// SkipReload 为 true 时跳过服务重载与探活（用于 Init 先落盘预检再安装启动单元）。
	SkipReload bool
	// ForceRestart 为 true 时跳过热重载，直接执行服务重启。
	ForceRestart bool
	// SkipSubRefresh 为 true 时跳过订阅缓存刷新钩子。
	SkipSubRefresh bool
}

// ApplyResult 描述一次原子 Apply 流水线的执行摘要。
type ApplyResult struct {
	ConfigPath      string   `json:"config_path"`
	BackupPath      string   `json:"backup_path,omitempty"`
	BackedUp        bool     `json:"backed_up"`
	FirewallSynced  bool     `json:"firewall_synced"`
	FirewallBackend string   `json:"firewall_backend,omitempty"`
	ReloadAction    string   `json:"reload_action"`
	ServiceActive   bool     `json:"service_active"`
	SubRefreshed    bool     `json:"sub_refreshed"`
	RolledBack      bool     `json:"rolled_back,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// Apply 执行完整的原子应用流水线：
// 校验 -> 渲染 -> sing-box check -> 备份与原子替换 -> 状态落盘 -> 防火墙同步 -> 服务重载探活 -> 失败自动回滚 -> 订阅刷新。
func (s *Service) Apply(ctx context.Context, st *state.State) (*ApplyResult, error) {
	return s.ApplyWithOptions(ctx, st, ApplyOptions{})
}

// ApplyWithOptions 按指定选项执行原子应用流水线。
func (s *Service) ApplyWithOptions(ctx context.Context, st *state.State, opts ApplyOptions) (*ApplyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	if err := st.Validate(); err != nil {
		return nil, app.ValidationError("state_invalid", fmt.Sprintf("状态校验失败: %v", err), err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	configPath := configPathOf(st)
	result := &ApplyResult{
		ConfigPath:   configPath,
		ReloadAction: "skipped",
	}

	rendered, err := s.renderServerConfig(st)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(configPath), configDirMode); err != nil {
		return nil, app.SystemError("apply_mkdir_failed", fmt.Sprintf("创建配置目录失败: %s", filepath.Dir(configPath)), err)
	}
	cacheDBPath := s.cacheDBPath(st)
	if err := os.MkdirAll(filepath.Dir(cacheDBPath), configDirMode); err != nil {
		return nil, app.SystemError("apply_mkdir_cache_failed", fmt.Sprintf("创建缓存目录失败: %s", filepath.Dir(cacheDBPath)), err)
	}
	tmpPath, err := writeTempFileSync(filepath.Dir(configPath), ".config-*.tmp", rendered, configFileMode)
	if err != nil {
		return nil, app.SystemError("apply_write_tmp_failed", fmt.Sprintf("写入临时配置文件失败: %s", filepath.Dir(configPath)), err)
	}

	if s.deps.Core != nil {
		s.syncCoreBinaryPath(st)
		if err := s.deps.Core.Check(ctx, tmpPath); err != nil {
			_ = os.Remove(tmpPath)
			appErr := app.AsAppError(err)
			if appErr.ExitCode == app.ExitSystem {
				return nil, app.ValidationError("core_check_failed", fmt.Sprintf("sing-box 配置预检失败: %v", err), err)
			}
			return nil, err
		}
	}

	// 在替换线上文件前捕获旧状态与旧配置快照，确保任何后续步骤失败均可完整回滚。
	var (
		oldState    *state.State
		hadOldState bool
		stateSaved  bool
	)
	if s.deps.Store != nil {
		loaded, loadErr := s.deps.Store.Load()
		if loadErr == nil {
			oldState = loaded
			hadOldState = true
		} else if app.IsPermissionError(loadErr) {
			_ = os.Remove(tmpPath)
			return nil, app.PermissionError("permission_denied", fmt.Sprintf("无权读取旧 state.json: %v", loadErr), loadErr)
		} else if !errors.Is(loadErr, state.ErrNotFound) {
			_ = os.Remove(tmpPath)
			return nil, app.SystemError("apply_load_old_state_failed", fmt.Sprintf("备份旧 state.json 失败: %v", loadErr), loadErr)
		}
	}

	var (
		backupPath    string
		hadOldConfig  bool
		oldConfigMode = configFileMode
	)
	if info, statErr := os.Stat(configPath); statErr == nil && !info.IsDir() {
		oldData, readErr := os.ReadFile(configPath)
		if readErr != nil {
			_ = os.Remove(tmpPath)
			return nil, app.SystemError("apply_read_old_config_failed", fmt.Sprintf("读取旧配置文件失败: %s", configPath), readErr)
		}
		oldConfigMode = info.Mode().Perm()
		bp, bakErr := writeTempFileSync(filepath.Dir(configPath), ".config-bak-*.tmp", oldData, oldConfigMode)
		if bakErr != nil {
			_ = os.Remove(tmpPath)
			return nil, app.SystemError("apply_backup_failed", fmt.Sprintf("备份旧配置失败: %s", configPath), bakErr)
		}
		backupPath = bp
		hadOldConfig = true
		result.BackedUp = true
		result.BackupPath = backupPath
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		_ = os.Remove(tmpPath)
		return nil, app.SystemError("apply_stat_config_failed", fmt.Sprintf("检查线上配置路径失败: %s", configPath), statErr)
	}

	if err := os.Rename(tmpPath, configPath); err != nil {
		_ = os.Remove(tmpPath)
		if hadOldConfig {
			_ = os.Remove(backupPath)
		}
		return nil, app.SystemError("apply_replace_failed", fmt.Sprintf("原子替换配置文件失败: %s", configPath), err)
	}

	rollback := func(cause error, reloadService bool) (*ApplyResult, error) {
		result.RolledBack = true
		rbErrs := s.rollbackApply(ctx, configPath, backupPath, hadOldConfig, oldConfigMode, oldState, hadOldState, stateSaved, result.FirewallSynced, reloadService)
		if hadOldConfig {
			_ = os.Remove(backupPath)
		}
		if len(rbErrs) > 0 {
			return result, app.SystemError(
				"apply_rollback_partial",
				fmt.Sprintf("配置生效失败且部分回滚异常: %v | 回滚错误: %s", cause, strings.Join(rbErrs, "; ")),
				cause,
			)
		}
		return result, app.SystemError(
			"apply_rollback",
			fmt.Sprintf("配置生效失败，已自动回滚线上配置与状态: %v", cause),
			cause,
		)
	}

	if s.deps.Store != nil {
		if err := s.deps.Store.Save(st); err != nil {
			return rollback(fmt.Errorf("保存 state.json 失败: %w", err), false)
		}
		stateSaved = true
	}

	if s.deps.Firewall != nil {
		plan := sys.BuildFirewallPlan(st)
		if err := s.deps.Firewall.Apply(ctx, plan); err != nil {
			return rollback(fmt.Errorf("同步防火墙规则失败: %w", err), false)
		}
		result.FirewallSynced = true
		result.FirewallBackend = string(s.deps.Firewall.Backend())
		if result.FirewallBackend == string(sys.FirewallNFTables) {
			result.Warnings = append(result.Warnings, s.detectNFTDropChainWarnings(ctx)...)
		}
	}

	if !opts.SkipReload && s.deps.ServiceManager != nil {
		svcStatus, statusErr := s.deps.ServiceManager.Status(ctx, sys.SingBoxServiceName)
		if statusErr == nil && svcStatus.Active {
			action, reloadErr := s.reloadAndProbe(ctx, st, opts.ForceRestart)
			result.ReloadAction = action
			if reloadErr != nil {
				return rollback(reloadErr, true)
			}
			result.ServiceActive = true
		} else if statusErr != nil {
			result.ReloadAction = "skipped_status_unavailable"
			result.Warnings = append(result.Warnings, fmt.Sprintf("查询服务状态失败，跳过重载: %v", statusErr))
		} else {
			result.ReloadAction = "skipped_inactive"
		}
	}

	if !opts.SkipSubRefresh && s.deps.SubRefresher != nil {
		if err := s.deps.SubRefresher.Refresh(ctx, st); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("订阅缓存刷新失败: %v", err))
		} else {
			result.SubRefreshed = true
		}
	}

	if hadOldConfig && backupPath != "" {
		stableBackup := configPath + ".bak"
		if err := os.Rename(backupPath, stableBackup); err == nil {
			result.BackupPath = stableBackup
		} else {
			_ = os.Remove(backupPath)
			result.BackupPath = ""
		}
	}

	return result, nil
}

func (s *Service) reloadAndProbe(ctx context.Context, st *state.State, forceRestart bool) (string, error) {
	action := "reload"
	var err error
	if forceRestart {
		action = "restart"
		err = s.deps.ServiceManager.Restart(ctx, sys.SingBoxServiceName)
	} else {
		if reloadErr := s.deps.ServiceManager.Reload(ctx, sys.SingBoxServiceName); reloadErr != nil {
			action = "restart_fallback"
			err = s.deps.ServiceManager.Restart(ctx, sys.SingBoxServiceName)
		}
	}
	if err != nil {
		return action, fmt.Errorf("服务 %s 失败: %w", action, err)
	}

	if err := s.probeServiceHealth(ctx, st); err != nil {
		return action, fmt.Errorf("服务 %s 后探活失败: %w", action, err)
	}
	return action, nil
}

func (s *Service) probeServiceHealth(ctx context.Context, st *state.State) error {
	if s.deps.HealthProbe != nil {
		return s.deps.HealthProbe(ctx, st)
	}
	return s.waitServiceActive(ctx, sys.SingBoxServiceName)
}

func (s *Service) waitServiceActive(ctx context.Context, name string) error {
	if s.deps.ServiceManager == nil {
		return nil
	}
	delay := s.healthSettleDelay()
	for i := 0; i < serviceSettleChecks; i++ {
		if i > 0 && delay > 0 {
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
		status, err := s.deps.ServiceManager.Status(ctx, name)
		if err != nil {
			return err
		}
		if !status.Active {
			return fmt.Errorf("%s 服务未处于 active 状态（当前: %s）", name, status.State)
		}
	}
	return nil
}

func (s *Service) rollbackApply(
	ctx context.Context,
	configPath, backupPath string,
	hadOldConfig bool,
	oldConfigMode os.FileMode,
	oldState *state.State,
	hadOldState bool,
	stateSaved bool,
	firewallSynced bool,
	reloadService bool,
) []string {
	rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()

	var rbErrs []string

	if hadOldConfig {
		data, err := os.ReadFile(backupPath)
		if err != nil {
			rbErrs = append(rbErrs, fmt.Sprintf("读取备份配置 %s 失败: %v", backupPath, err))
		} else {
			restoreTmp, err := writeTempFileSync(filepath.Dir(configPath), ".config-restore-*.tmp", data, oldConfigMode)
			if err != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("写入回滚临时文件失败: %v", err))
			} else if err := os.Rename(restoreTmp, configPath); err != nil {
				_ = os.Remove(restoreTmp)
				rbErrs = append(rbErrs, fmt.Sprintf("还原配置文件 %s 失败: %v", configPath, err))
			}
		}
	} else {
		if err := os.Remove(configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			rbErrs = append(rbErrs, fmt.Sprintf("删除新配置文件 %s 失败: %v", configPath, err))
		}
	}

	if hadOldState && s.deps.Store != nil {
		if err := s.deps.Store.Save(oldState); err != nil {
			rbErrs = append(rbErrs, fmt.Sprintf("还原旧 state.json 失败: %v", err))
		}
	} else if !hadOldState && stateSaved && s.deps.Store != nil {
		// 仅删除 state.json，保留空的 state.json.lock 避免并发进程在旧 inode 上出现 flock 分裂竞态。
		statePath := s.deps.Store.Path()
		if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			rbErrs = append(rbErrs, fmt.Sprintf("删除首次创建的 %s 失败: %v", statePath, err))
		}
	}

	if hadOldState && s.deps.Firewall != nil {
		if err := s.deps.Firewall.Apply(rbCtx, sys.BuildFirewallPlan(oldState)); err != nil {
			rbErrs = append(rbErrs, fmt.Sprintf("恢复旧防火墙规则失败: %v", err))
		}
	} else if !hadOldState && firewallSynced {
		switch {
		case s.deps.FirewallCleanup != nil:
			if err := s.deps.FirewallCleanup(rbCtx); err != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("清理首次创建的防火墙规则失败: %v", err))
			}
		case s.deps.Firewall != nil:
			if err := s.deps.Firewall.Cleanup(rbCtx); err != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("清理首次创建的防火墙规则失败: %v", err))
			}
		}
	}

	if reloadService && hadOldConfig && s.deps.ServiceManager != nil {
		if err := s.deps.ServiceManager.Reload(rbCtx, sys.SingBoxServiceName); err != nil {
			if restartErr := s.deps.ServiceManager.Restart(rbCtx, sys.SingBoxServiceName); restartErr != nil {
				rbErrs = append(rbErrs, fmt.Sprintf("重载旧配置失败: %v (restart: %v)", err, restartErr))
			}
		}
	}

	return rbErrs
}

func (s *Service) renderServerConfig(st *state.State) ([]byte, error) {
	renderFn := s.deps.RenderServer
	if renderFn == nil {
		renderFn = render.RenderServerConfig
	}

	opts := render.ServerRenderOptions{
		Registry:      s.registry(),
		RuleSetURLs:   buildRuleSetURLOverrides(st),
		CacheFilePath: s.cacheDBPath(st),
	}
	if st != nil && st.Core.API.DashboardEnabled && strings.TrimSpace(opts.ExternalUIDir) == "" {
		opts.ExternalUIDir = app.DefaultDashboardDir
	}
	if s.deps.Cert != nil {
		opts.CertResolver = certResolverAdapter{st: st, manager: s.deps.Cert}
	}
	return renderFn(st, opts)
}

func buildRuleSetURLOverrides(st *state.State) map[string]string {
	if st == nil {
		return nil
	}
	syncCfg := st.Routing.Ruleset
	if strings.EqualFold(strings.TrimSpace(syncCfg.Mirror), routing.MirrorSelfHosted) {
		syncCfg.Mirror = routing.MirrorGitHub
	}

	overrides := make(map[string]string)
	addTags := func(tags []string) {
		for _, raw := range tags {
			tag := strings.TrimSpace(raw)
			if tag == "" {
				continue
			}
			if _, exists := overrides[tag]; exists {
				continue
			}
			if resolved, err := routing.ResolveRuleset(tag, syncCfg, "", ""); err == nil && resolved.SRSURL != "" {
				overrides[tag] = resolved.SRSURL
			}
		}
	}

	for _, cr := range st.Routing.CustomRules {
		if cr.Enabled && (cr.Scope == routing.ScopeServer || cr.Scope == routing.ScopeBoth) {
			addTags(cr.RuleSets)
		}
	}
	for _, sr := range st.Routing.ServerRules {
		if sr.Enabled {
			addTags(sr.RuleSets)
		}
	}
	if len(overrides) == 0 {
		return nil
	}
	return overrides
}

// certResolverAdapter 将 cert.Manager 适配为 protocol.CertResolver 接口。
type certResolverAdapter struct {
	st      *state.State
	manager CertManager
}

func (a certResolverAdapter) Resolve(certRef string) (protocol.ResolvedCert, error) {
	ref := strings.TrimSpace(certRef)
	if ref == "" {
		ref = cert.SelfSignedRef
	}
	resolved, err := a.manager.ResolveCertRef(a.st, ref)
	if err != nil {
		return protocol.ResolvedCert{}, err
	}
	out := protocol.ResolvedCert{
		ProviderTag: resolved.ProviderTag,
		CertPath:    resolved.CertPath,
		KeyPath:     resolved.KeyPath,
	}
	switch resolved.Kind {
	case "self_signed":
		out.SNI = a.st.Certificates.SelfSigned.SNI
	case "provider":
		for _, p := range a.st.Certificates.Providers {
			if p.Tag == resolved.ProviderTag && len(p.Domains) > 0 {
				out.SNI = p.Domains[0]
				break
			}
		}
	}
	return out, nil
}

func configPathOf(st *state.State) string {
	if st != nil {
		if p := strings.TrimSpace(st.Core.ConfigPath); p != "" {
			return p
		}
	}
	return DefaultConfigPath
}

func writeTempFileSync(dir, pattern string, data []byte, perm os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	path := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	if err := f.Chmod(perm); err != nil {
		cleanup()
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
