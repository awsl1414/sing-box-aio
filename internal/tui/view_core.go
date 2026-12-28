package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var coreSubLabels = [coreSubCount]string{
	"服务与内核",
	"运行日志",
	"管理接口",
	"配置与维护",
}

func (m Model) updateCore(kp tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "h", "left":
		m.coreSub = (m.coreSub - 1 + coreSubCount) % coreSubCount
		m.pageScroll[m.activeTab] = 0
		m.syncViewports()
		if m.coreSub == coreSubLogs && m.logContent == "" {
			return m, m.loadCoreLogsCmd()
		}
		if m.coreSub == coreSubState {
			m.refreshOverridePreview()
		}
		return m, nil
	case "l", "right":
		m.coreSub = (m.coreSub + 1) % coreSubCount
		m.pageScroll[m.activeTab] = 0
		m.syncViewports()
		if m.coreSub == coreSubLogs && m.logContent == "" {
			return m, m.loadCoreLogsCmd()
		}
		if m.coreSub == coreSubState {
			m.refreshOverridePreview()
		}
		return m, nil
	case "j", "down", "k", "up", "pgdown", "pgup":
		var cmd tea.Cmd
		if m.coreSub == coreSubLogs {
			m.logViewport, cmd = m.logViewport.Update(kp)
		} else if m.coreSub == coreSubState {
			m.coreOverride, cmd = m.coreOverride.Update(kp)
		}
		return m, cmd
	case "w":
		if m.coreSub == coreSubLogs {
			m.logRawMode = !m.logRawMode
			m.applyLogViewportContent()
		}
		return m, nil
	case "enter", "a":
		return m, m.openCoreActionMenu()
	default:
		return m, nil
	}
}

func (m *Model) openCoreActionMenu() tea.Cmd {
	svcActive := m.status != nil && m.status.SingBoxService.Active
	items := []actionItem{
		{Group: "常规运维", Label: "刷新最新运行日志", Desc: fmt.Sprintf("读取最近 %d 行服务日志", m.effectiveCoreLogsLines()), Value: "logs"},
	}
	if svcActive {
		items = append(items,
			actionItem{Group: "常规运维", Label: "平滑重载代理服务", Desc: "不中断已有连接应用配置", Value: "reload"},
			actionItem{Group: "常规运维", Label: "重启代理服务", Desc: "重新启动 sing-box 服务", Value: "restart"},
		)
	} else {
		items = append(items,
			actionItem{Group: "常规运维", Label: "启动代理服务", Desc: "启动当前已停止的服务", Value: "start"},
		)
	}
	items = append(items,
		actionItem{Group: "常规运维", Label: "执行配置静态校验", Desc: "检查当前配置是否存在错误或弃用项", Value: "check"},
		actionItem{Group: "常规运维", Label: "同步自有防火墙规则", Desc: "按当前 state.json 同步防火墙（不重载内核）", Value: "sync_firewall"},
		actionItem{Group: "版本与更新", Label: "升级 sing-box 内核", Desc: fmt.Sprintf("当前 %s · 校验配置并重启代理服务", m.coreVersionLabel()), Value: "install"},
		actionItem{Group: "版本与更新", Label: "检查 sing-box-aio 更新", Desc: fmt.Sprintf("当前 %s · 原子替换，不中断代理连接", formatVersionLabel(m.currentAppVersion())), Value: "check_update"},
		actionItem{Group: "版本与更新", Label: "切换 sing-box-aio 版本", Desc: "指定版本号或预发布渠道安装", Value: "version_switch"},
		actionItem{Group: "配置与维护", Label: "配置管理接口与 Web 面板", Desc: "管理实时连接数与流量查看接口", Value: "api"},
		actionItem{Group: "配置与维护", Label: "导出配置快照", Desc: "默认启用敏感字段脱敏", Value: "export"},
		actionItem{Group: "配置与维护", Label: "编辑高级自定义 JSON 覆写", Desc: "保存前自动校验，失败回滚", Value: "override"},
	)
	if svcActive {
		items = append(items,
			actionItem{Group: "高危操作", Label: "停止代理服务", Desc: "将中断代理连接（需安全确认）", Value: "stop", Danger: true},
		)
	}
	items = append(items,
		actionItem{Group: "高危操作", Label: "导入配置并应用", Desc: "将覆盖当前运行配置（需确认）", Value: "import", Danger: true},
		actionItem{Group: "高危操作", Label: "安全卸载 sing-box-aio", Desc: "可选保留配置或彻底清空数据", Value: "uninstall", Danger: true},
	)

	return m.openActionMenuWithContext(
		"内核与维护操作",
		m.coreServiceContext(),
		"选择要执行的维护操作",
		helpCore,
		items,
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "logs":
				m.coreSub = coreSubLogs
				m.pageScroll[m.activeTab] = 0
				m.syncViewports()
				return m.loadCoreLogsCmd()
			case "reload":
				return m.runAction("正在重载代理服务...", "代理服务已重载", true, func(ctx context.Context) error {
					_, err := m.svc.CoreReload(ctx)
					return err
				})
			case "restart":
				return m.runAction("正在重启代理服务...", "代理服务已重启", true, func(ctx context.Context) error {
					_, err := m.svc.CoreRestart(ctx)
					return err
				})
			case "start":
				return m.runAction("正在启动代理服务...", "代理服务已启动", true, func(ctx context.Context) error {
					_, err := m.svc.CoreStart(ctx)
					return err
				})
			case "stop":
				return m.openConfirmDialogWithContext(
					"确认停止 sing-box 代理服务？",
					m.coreStopContext(),
					"停止后所有客户端连接将立即断开，直至重新启动。",
					"确认停止",
					"取消",
					helpFormCore,
					false,
					func(m *Model) tea.Cmd {
						return m.runAction("正在停止代理服务...", "代理服务已停止", true, func(ctx context.Context) error {
							_, err := m.svc.CoreStop(ctx)
							return err
						})
					},
				)
			case "check":
				return m.runAction("正在执行静态校验...", "配置静态校验通过（零弃用警告）", false, func(ctx context.Context) error {
					return m.svc.CoreCheck(ctx, "")
				})
			case "sync_firewall":
				return m.runSyncFirewallCmd()
			case "install":
				return m.openCoreInstallForm()
			case "check_update":
				return m.runSelfUpdateCheckCmd(selfupdate.CheckOptions{})
			case "version_switch":
				return m.openCoreVersionSwitchForm()
			case "api":
				return m.openCoreAPIForm()
			case "export":
				return m.openStateExportForm()
			case "import":
				return m.openStateImportForm()
			case "override":
				return m.openOverrideEditForm()
			case "uninstall":
				return m.openUninstallForm()
			default:
				return nil
			}
		},
	)
}

func (m *Model) runSyncFirewallCmd() tea.Cmd {
	tick := m.beginWrite("正在同步自有防火墙规则...", nil)
	svc := m.svc
	work := func() tea.Msg {
		res, err := svc.SyncFirewall(context.Background())
		if err != nil {
			return actionDoneMsg{
				summary: "同步防火墙规则",
				kind:    noticeErr,
				refresh: false,
				err:     err,
			}
		}
		if res == nil || !res.Synced {
			return actionDoneMsg{
				summary: "未检测到可托管防火墙后端，已跳过同步",
				kind:    noticeWarn,
				refresh: true,
			}
		}
		summary := fmt.Sprintf("防火墙规则同步完成（%s, 放行 %d, 跳跃 %d）", res.Backend, res.AllowCount, res.UDPHopCount)
		text, kind, persistent := joinActionWarnings(summary, res.Warnings)
		return actionDoneMsg{
			summary:    text,
			kind:       kind,
			refresh:    true,
			persistent: persistent,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) fetchLogsCmd() tea.Cmd {
	return m.loadCoreLogsCmd()
}

func (m Model) coreVersionLabel() string {
	if m.status != nil && strings.TrimSpace(m.status.CoreVersion) != "" {
		return strings.TrimSpace(m.status.CoreVersion)
	}
	return "-"
}

func (m Model) coreServiceStatusLabel() string {
	if m.status != nil {
		if m.status.SingBoxService.Active {
			return "运行中"
		}
		return "已停止"
	}
	return "未知"
}

func (m Model) coreServiceContext() string {
	return fmt.Sprintf("当前内核: %s · 服务状态: %s · 最低要求: 1.14+",
		m.coreVersionLabel(),
		m.coreServiceStatusLabel(),
	)
}

func (m Model) coreStopContext() string {
	base := fmt.Sprintf("当前内核: %s · 服务状态: %s", m.coreVersionLabel(), m.coreServiceStatusLabel())
	if m.status != nil && m.status.API.Available {
		base += fmt.Sprintf(" · 活跃连接: %d", m.status.API.ConnectionCount)
	}
	return base
}

func (m Model) subServiceStatusLabel() string {
	if m.status != nil {
		switch {
		case m.status.Subscription.Service.Active:
			return "运行中"
		case !m.status.Subscription.Enabled:
			return "未启用"
		default:
			return "已停止"
		}
	}
	if m.rawState != nil && m.rawState.Subscription.Server.Enabled {
		return "已配置"
	}
	return "未启用"
}

func (m Model) coreBinaryPath() string {
	if strings.TrimSpace(m.exePath) != "" {
		return m.exePath
	}
	return "-"
}

func (m Model) coreToolContext() string {
	return fmt.Sprintf("当前版本: %s · 订阅服务: %s",
		formatVersionLabel(m.currentAppVersion()),
		m.subServiceStatusLabel(),
	)
}

func (m Model) coreAPIContext() string {
	if m.dashboard == nil {
		return "当前管理接口: 未加载配置"
	}
	st := "已禁用"
	if m.dashboard.Enabled {
		st = "已启用"
	}
	ctx := fmt.Sprintf("当前: %s · 监听: %s", st, orDash(m.dashboard.Listen))
	if m.status != nil && m.status.API.Available {
		ctx += fmt.Sprintf(" · 活跃连接: %d", m.status.API.ConnectionCount)
	}
	return ctx
}

func (m *Model) openCoreInstallForm() tea.Cmd {
	mode := "upgrade"
	version := ""
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "升级 / 切换 sing-box 内核",
			context: m.coreServiceContext(),
			hint:    "升级或切换前预检配置兼容性，完成后重启活跃服务并探活；升级/切换失败时自动回滚内核、状态与服务",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				opts := core.InstallOptions{
					Beta: mode == "beta",
				}
				if mode == "pin" {
					ver := strings.TrimSpace(version)
					if ver == "" {
						m.setNotice(noticeWarn, "切换指定版本时请填写内核版本号（如 1.14.11）")
						return m.clearNoticeLater()
					}
					opts.Version = ver
					return m.runLongAction(
						"正在切换 sing-box 内核版本…",
						"sing-box 内核切换完成",
						[]string{"下载目标版本内核包", "预检配置兼容性并替换可执行文件", "重启活跃服务并探活（升级/切换失败时自动回滚内核、状态与服务）"},
						true,
						func(ctx context.Context) error {
							_, err := m.svc.CoreUpgrade(ctx, opts)
							return err
						},
					)
				}
				return m.runLongAction(
					"正在升级 sing-box 内核…",
					"sing-box 内核升级完成",
					[]string{"下载目标版本内核", "预检现有配置兼容性", "重启活跃服务并探活（升级/切换失败时自动回滚内核、状态与服务）"},
					true,
					func(ctx context.Context) error {
						_, err := m.svc.CoreUpgrade(ctx, opts)
						return err
					},
				)
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("升级目标").Options(
				huh.NewOption("升级到最新稳定版（推荐）", "upgrade"),
				huh.NewOption("升级到最新预发布版（Beta）", "beta"),
				huh.NewOption("安装 / 切换到指定版本", "pin"),
			).Value(&mode),
		),
		newFormGroup(
			huh.NewInput().Title("目标内核版本号（如 1.14.11）").Value(&version).Validate(validateNonEmpty("内核版本号")),
		).WithHideFunc(func() bool {
			return mode != "pin"
		}),
	)
	return m.openForm(af)
}

func (m Model) currentAppVersion() string {
	if v := strings.TrimSpace(m.buildInfo.Version); v != "" {
		return v
	}
	return "dev"
}

func (m *Model) openCoreVersionSwitchForm() tea.Cmd {
	mode := "latest"
	version := ""
	restartSub := true
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "切换 sing-box-aio 版本",
			context: m.coreToolContext(),
			hint:    "校验 SHA-256 并切换前自检，原子替换不中断代理连接",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				switch mode {
				case "pin":
					ver := strings.TrimSpace(version)
					if ver == "" {
						m.setNotice(noticeWarn, "切换到指定版本时请填写版本号（如 v0.3.0）")
						return m.clearNoticeLater()
					}
					return m.runSelfUpdateApplyCmd(selfupdate.UpdateOptions{
						Version:      ver,
						NoRestartSub: !restartSub,
					})
				case "prerelease":
					return m.runSelfUpdateApplyCmd(selfupdate.UpdateOptions{
						IncludePrerelease: true,
						NoRestartSub:      !restartSub,
					})
				default:
					return m.runSelfUpdateApplyCmd(selfupdate.UpdateOptions{
						NoRestartSub: !restartSub,
					})
				}
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("目标版本渠道").Options(
				huh.NewOption("最新稳定版（推荐）", "latest"),
				huh.NewOption("最新预发布版（含 rc）", "prerelease"),
				huh.NewOption("指定版本号", "pin"),
			).Value(&mode),
			newConfirmField("更新后自动重启订阅服务（sing-box-aio-sub）？", "自动重启", "暂不重启", &restartSub),
		),
		newFormGroup(
			huh.NewInput().Title("目标版本号（如 v0.3.0）").Value(&version).Validate(validateNonEmpty("目标版本号")),
		).WithHideFunc(func() bool {
			return mode != "pin"
		}),
	)
	return m.openForm(af)
}

func (m *Model) runSelfUpdateCheckCmd(opts selfupdate.CheckOptions) tea.Cmd {
	tick := m.beginRead("正在检查 sing-box-aio 最新版本…")
	svc := m.svc
	curVer := m.currentAppVersion()
	work := func() tea.Msg {
		res, err := svc.SelfUpdateCheck(context.Background(), curVer, opts)
		return selfUpdateCheckedMsg{res: res, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) runSelfUpdateApplyCmd(opts selfupdate.UpdateOptions) tea.Cmd {
	tick := m.beginWrite(
		"正在更新 sing-box-aio 管理工具…",
		[]string{"预检目录权限与目标版本", "下载并校验 SHA-256", "自检并原子替换（必要时重启订阅服务）"},
	)
	svc := m.svc
	curVer := m.currentAppVersion()
	work := func() tea.Msg {
		res, err := svc.SelfUpdateApply(context.Background(), curVer, opts)
		return selfUpdateAppliedMsg{res: res, noRestartSub: opts.NoRestartSub, err: err}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func formatReleaseDate(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 10 {
		return trimmed[:10]
	}
	return trimmed
}

func (m *Model) openSelfUpdateCheckResult(res *selfupdate.CheckResult) tea.Cmd {
	if res == nil {
		return nil
	}
	channel := "稳定版"
	if res.IsPrerelease {
		channel = "预发布版"
	}
	ctxSummary := fmt.Sprintf("当前版本: %s · 资产: %s · 订阅服务: %s",
		res.CurrentVersion,
		orDash(res.AssetName),
		m.subServiceStatusLabel(),
	)
	if !res.UpdateAvailable {
		desc := fmt.Sprintf("当前 %s 已是最新%s", res.CurrentVersion, channel)
		if d := formatReleaseDate(res.PublishedAt); d != "" {
			desc += fmt.Sprintf("（%s）", d)
		}
		return m.openActionMenuWithContext(
			"sing-box-aio 已是最新版本",
			ctxSummary,
			desc,
			helpFormCore,
			[]actionItem{
				{Label: "知道了", Desc: "关闭当前提示", Value: "close"},
				{Label: "切换指定版本或预发布", Desc: "打开版本与渠道切换表单", Value: "switch"},
				{Label: "强制重新校验安装", Desc: "重新下载并校验 SHA-256 后覆盖安装", Value: "force"},
			},
			func(m *Model, action string) tea.Cmd {
				switch action {
				case "switch":
					return m.openCoreVersionSwitchForm()
				case "force":
					return m.runSelfUpdateApplyCmd(selfupdate.UpdateOptions{
						Version: res.LatestVersion,
						Force:   true,
					})
				default:
					return nil
				}
			},
		)
	}
	pubMeta := channel
	if d := formatReleaseDate(res.PublishedAt); d != "" {
		pubMeta += " · " + d
	}
	desc := fmt.Sprintf("发现新版本 %s（%s）", res.LatestVersion, pubMeta)
	return m.openActionMenuWithContext(
		"发现 sing-box-aio 新版本",
		ctxSummary,
		desc,
		helpFormCore,
		[]actionItem{
			{Label: "立即更新至 " + res.LatestVersion, Desc: "校验 SHA-256 并原子替换，不中断代理连接", Value: "apply"},
			{Label: "切换指定版本或预发布", Desc: "打开版本与渠道切换表单", Value: "switch"},
			{Label: "暂不更新", Desc: "保留当前版本", Value: "close"},
		},
		func(m *Model, action string) tea.Cmd {
			switch action {
			case "apply":
				return m.runSelfUpdateApplyCmd(selfupdate.UpdateOptions{
					Version: res.LatestVersion,
				})
			case "switch":
				return m.openCoreVersionSwitchForm()
			default:
				return nil
			}
		},
	)
}

func (m *Model) openSelfUpdateResultDialog(res *selfupdate.UpdateResult, noRestartSub bool) tea.Cmd {
	if res == nil {
		return nil
	}
	if res.AlreadyUpToDate {
		m.setNotice(noticeOK, fmt.Sprintf("sing-box-aio 已是最新版本（%s），无需更新", res.TargetVersion))
		return m.clearNoticeLater()
	}
	subStatus := "订阅服务未运行，无需重启"
	switch {
	case noRestartSub:
		subStatus = "已按选项跳过重启 sing-box-aio-sub"
	case res.SubServiceRestarted:
		subStatus = "已自动重启 sing-box-aio-sub"
	case res.SubServiceWasActive:
		subStatus = "sing-box-aio-sub 运行中（未重启）"
	}
	ctxSummary := fmt.Sprintf("%s → %s · 订阅服务: %s", res.PreviousVersion, res.TargetVersion, subStatus)
	desc := "更新已原子生效；按 q 退出后重新运行 sbaio 即可进入新版界面"
	return m.openActionMenuWithContext(
		"sing-box-aio 更新完成",
		ctxSummary,
		desc,
		helpFormCore,
		[]actionItem{
			{Label: "知道了，继续使用", Desc: "关闭提示并返回内核与维护页面", Value: "close"},
			{Label: "立即退出界面", Desc: "退出后请重新运行 sbaio 进入新版界面", Value: "quit"},
		},
		func(m *Model, action string) tea.Cmd {
			if action == "quit" {
				return tea.Quit
			}
			return nil
		},
	)
}

func (m *Model) openCoreAPIForm() tea.Cmd {
	enabled := true
	listen := "127.0.0.1:9090"
	secret := ""
	dashOn := false
	if m.dashboard != nil {
		enabled = m.dashboard.Enabled
		if m.dashboard.Listen != "" {
			listen = m.dashboard.Listen
		}
		dashOn = m.dashboard.DashboardEnabled
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "管理接口 (Control API) 与 Web 面板配置",
			context: m.coreAPIContext(),
			hint:    "保存后自动校验并热重载生效",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if !enabled {
					return m.runApplyAction("正在关闭管理接口...", "已关闭管理接口", true, func(ctx context.Context) (*service.ApplyResult, error) {
						return m.svc.CoreAPIDisable(ctx)
					})
				}
				return m.runApplyAction("正在配置管理接口...", "管理接口配置已生效", true, func(ctx context.Context) (*service.ApplyResult, error) {
					return m.svc.CoreAPIEnable(ctx, service.CoreAPIEnableOptions{
						Listen:           strings.TrimSpace(listen),
						Secret:           strings.TrimSpace(secret),
						DashboardEnabled: &dashOn,
					})
				})
			},
		},
		newFormGroup(
			newConfirmField("启用管理接口 (Control API)", "启用", "关闭", &enabled),
		),
		newFormGroup(
			huh.NewInput().Title("监听地址").Value(&listen),
			huh.NewInput().Title("访问密钥（留空保留或自动生成）").EchoMode(huh.EchoModePassword).Value(&secret),
			newConfirmField("启用 Web 面板 (/ui/)", "启用", "关闭", &dashOn),
		).WithHideFunc(func() bool {
			return !enabled
		}),
	)
	return m.openForm(af)
}

func writeExportFileAtomic(outPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(outPath)
	if err := os.MkdirAll(dir, app.SystemDirMode); err != nil {
		return fmt.Errorf("create export directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".sbaio-export-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp export file: %w", err)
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
		return fmt.Errorf("chmod temp export file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp export file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp export file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp export file: %w", err)
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return fmt.Errorf("replace export file %s: %w", outPath, err)
	}
	committed = true
	return nil
}

func (m *Model) openStateExportForm() tea.Cmd {
	target := "state-export.json"
	redact := true
	statePath := m.statePath
	cwdHint := "相对路径将保存至当前工作目录"
	if cwd, err := os.Getwd(); err == nil && strings.TrimSpace(cwd) != "" {
		cwdHint = fmt.Sprintf("当前工作目录: %s（相对路径将保存至此目录）", cwd)
	}
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "导出配置快照",
			context: fmt.Sprintf("主状态文件: %s · 已启用协议: %d 项", m.statePath, m.enabledProtocolCount()),
			hint:    "默认开启脱敏导出，避免意外泄露密码与令牌 · " + cwdHint,
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				tick := m.beginRead("正在导出配置快照...")
				outPath := strings.TrimSpace(target)
				work := func() tea.Msg {
					var buf bytes.Buffer
					if err := state.NewStore(statePath).Export(&buf, state.ExportOptions{Redact: redact}); err != nil {
						return stateExportedMsg{path: outPath, redact: redact, err: err}
					}
					perm := app.PrivateFileMode
					if redact {
						perm = app.PublicCertMode
					}
					err := writeExportFileAtomic(outPath, buf.Bytes(), perm)
					return stateExportedMsg{path: outPath, redact: redact, err: err}
				}
				if tick != nil {
					return tea.Batch(tick, work)
				}
				return work
			},
		},
		newFormGroup(
			huh.NewInput().Title("导出文件路径").Value(&target).Validate(validateNonEmpty("导出路径")),
			newConfirmField("是否对敏感凭据脱敏？", "脱敏导出", "完整明文", &redact),
		),
	)
	return m.openForm(af)
}

func (m *Model) openStateImportForm() tea.Cmd {
	srcPath := ""
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "导入配置并应用",
			context: fmt.Sprintf("当前目标: %s · 服务状态: %s", m.statePath, m.coreServiceStatusLabel()),
			hint:    "输入待导入的 JSON 快照路径，下一步将弹出安全确认框",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				path := strings.TrimSpace(srcPath)
				return m.openConfirmDialogWithContext(
					"确认导入并覆盖当前运行配置？",
					m.coreStopContext(),
					"将读取 "+path+" 并通过校验后覆盖现有服务配置。",
					"确认覆盖导入",
					"取消",
					helpFormCore,
					false,
					func(m *Model) tea.Cmd {
						return m.runApplyAction("正在导入配置并生效...", "配置导入并原子生效完成", true, func(ctx context.Context) (*service.ApplyResult, error) {
							raw, err := os.ReadFile(path)
							if err != nil {
								return nil, err
							}
							st, err := state.ParseAndValidate(raw)
							if err != nil {
								return nil, err
							}
							return m.svc.Apply(ctx, st)
						})
					},
				)
			},
		},
		newFormGroup(
			huh.NewInput().Title("导入 JSON 文件路径").Value(&srcPath).Validate(validateNonEmpty("文件路径")),
		),
	)
	return m.openForm(af)
}

func parseStrictJSONOverride(raw string) (map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return map[string]any{}, nil
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("JSON 格式无效: %w", err)
	}
	if obj == nil {
		return nil, errors.New("JSON 覆写必须为对象（{}），不能为 null")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("JSON 覆写不能包含多余的尾随内容")
	}
	return obj, nil
}

func (m *Model) openOverrideEditForm() tea.Cmd {
	rawJSON := "{}"
	overrideState := "未设置"
	if m.rawState != nil && len(m.rawState.CustomOverride) > 0 {
		overrideState = fmt.Sprintf("已配置 %d 个顶层键", len(m.rawState.CustomOverride))
		if b, err := json.MarshalIndent(m.rawState.CustomOverride, "", "  "); err == nil {
			rawJSON = string(b)
		}
	}
	statePath := m.statePath
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "编辑高级自定义 JSON 覆写",
			context: fmt.Sprintf("当前覆写: %s · 服务状态: %s", overrideState, m.coreServiceStatusLabel()),
			hint:    "保存后会自动校验合法性，出错时自动回滚",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				patch, err := parseStrictJSONOverride(rawJSON)
				if err != nil {
					m.setNotice(noticeErr, err.Error())
					return m.clearNoticeLater()
				}
				return m.runApplyAction("正在应用自定义覆写...", "自定义 JSON 覆写已校验并生效", true, func(ctx context.Context) (*service.ApplyResult, error) {
					fresh, loadErr := state.NewStore(statePath).Load()
					if loadErr != nil {
						return nil, loadErr
					}
					fresh.CustomOverride = patch
					return m.svc.Apply(ctx, fresh)
				})
			},
		},
		newFormGroup(
			huh.NewText().Title("JSON 覆写内容").Value(&rawJSON).Validate(validateJSONObject),
		),
	)
	return m.openForm(af)
}

func (m Model) enabledProtocolCount() int {
	n := 0
	for _, p := range m.protocols {
		if p.Enabled {
			n++
		}
	}
	return n
}

func formatUninstallSummary(done string, res *service.UninstallResult) string {
	if res == nil {
		return done
	}
	var parts []string
	parts = append(parts, done)
	var cleaned []string
	if len(res.ServicesRemoved) > 0 {
		cleaned = append(cleaned, fmt.Sprintf("服务 %d 项", len(res.ServicesRemoved)))
	}
	if len(res.SchedulesRemoved) > 0 {
		cleaned = append(cleaned, fmt.Sprintf("定时任务 %d 项", len(res.SchedulesRemoved)))
	}
	if res.FirewallCleaned {
		cleaned = append(cleaned, "防火墙规则")
	}
	if len(res.FilesRemoved) > 0 {
		cleaned = append(cleaned, fmt.Sprintf("文件 %d 个", len(res.FilesRemoved)))
	}
	if len(res.DirsRemoved) > 0 {
		cleaned = append(cleaned, fmt.Sprintf("目录 %d 个", len(res.DirsRemoved)))
	}
	if len(cleaned) > 0 {
		parts = append(parts, "已清理："+strings.Join(cleaned, "、"))
	}
	if len(res.Preserved) > 0 {
		parts = append(parts, "已保留："+strings.Join(res.Preserved, "、"))
	}
	if len(res.Errors) > 0 {
		parts = append(parts, fmt.Sprintf("存在 %d 项错误：%s", len(res.Errors), strings.Join(res.Errors, "；")))
	}
	return strings.Join(parts, " · ")
}

func (m *Model) runUninstallCmd(label, done string, purge bool) tea.Cmd {
	tick := m.beginWrite(label, nil)
	svc := m.svc
	work := func() tea.Msg {
		res, err := svc.Uninstall(context.Background(), service.UninstallOptions{Purge: purge})
		if err != nil {
			summary := done
			if res != nil {
				summary = formatUninstallSummary(done, res)
			}
			return actionDoneMsg{
				summary: summary,
				kind:    noticeErr,
				refresh: true,
				err:     err,
			}
		}
		return actionDoneMsg{
			summary:    formatUninstallSummary(done, res),
			kind:       noticeOK,
			refresh:    true,
			persistent: true,
		}
	}
	if tick != nil {
		return tea.Batch(tick, work)
	}
	return work
}

func (m *Model) openUninstallForm() tea.Cmd {
	choice := "cancel"
	uninstallCtx := fmt.Sprintf("当前服务: %s · 订阅服务: %s · 证书: %d 张",
		m.coreServiceStatusLabel(),
		m.subServiceStatusLabel(),
		len(m.certs),
	)
	af := newActiveFormWithOptions(
		activeFormOptions{
			title:   "安全卸载 sing-box-aio",
			context: uninstallCtx,
			hint:    "默认选中「取消卸载」，避免误操作；选定卸载范围后仍会进行二次确认",
			helpID:  helpFormCore,
			width:   m.width,
			isDark:  m.hasDarkBg,
			onSubmit: func(m *Model) tea.Cmd {
				if choice == "cancel" {
					return nil
				}
				purge := choice == "purge"
				title := "确认仅卸载服务（保留配置与证书）？"
				desc := "将停用并移除服务、定时任务与防火墙规则，保留现有配置、证书与缓存目录以便日后恢复。"
				btn := "确认卸载服务"
				label := "正在卸载（保留配置）..."
				done := "卸载完成（已保留配置与证书）"
				if purge {
					title = "确认彻底卸载并清空全部数据？"
					desc = strings.Join([]string{
						"此操作不可恢复！将会删除：",
						"  • state.json、state.json.lock、服务端配置、托管 copy 证书、dashboard/ 面板目录、本地 cache.db 与日志",
						"安全保留：",
						"  • 自定义外部 CacheDir、reference 外部证书原文件与宿主机 BBR sysctl 参数",
					}, "\n")
					btn = "彻底卸载并删除"
					label = "正在彻底卸载..."
					done = "彻底卸载完成"
				}
				return m.openConfirmDialogWithContext(
					title,
					uninstallCtx,
					desc,
					btn,
					"取消",
					helpFormCore,
					false,
					func(m *Model) tea.Cmd {
						return m.runUninstallCmd(label, done, purge)
					},
				)
			},
		},
		newFormGroup(
			huh.NewSelect[string]().Title("请选择卸载方式").Options(
				huh.NewOption("取消卸载", "cancel"),
				huh.NewOption("仅卸载服务（保留配置与证书）", "keep"),
				huh.NewOption("彻底卸载并清空全部数据", "purge"),
			).Value(&choice),
		),
	)
	return m.openForm(af)
}

func (m *Model) refreshOverridePreview() {
	if m.rawState == nil || len(m.rawState.CustomOverride) == 0 {
		m.coreOverride.SetContent("{}\n\n（当前未设置自定义覆写；按 a 打开菜单即可编辑）")
		return
	}
	b, err := json.MarshalIndent(m.rawState.CustomOverride, "", "  ")
	if err != nil {
		m.coreOverride.SetContent("读取自定义覆写失败: " + err.Error())
		return
	}
	m.coreOverride.SetContent(string(b))
}

var (
	reJournalShortPrefix = regexp.MustCompile(`^(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+(\d{2}:\d{2}:\d{2})\s+\S+\s+([^\[ :\s]+)(?:\[\d+\])?:\s*`)
	reJournalISOPrefix   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T(\d{2}:\d{2}:\d{2})(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\s+\S+\s+([^\[ :\s]+)(?:\[\d+\])?:\s*`)
	reSingBoxTimestamp   = regexp.MustCompile(`^(?:\x1b\[[0-9;]*m)*(?:[+-]\d{4}\s+)?\d{4}[-/]\d{2}[-/]\d{2}[T ](\d{2}:\d{2}:\d{2})(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?(?:\x1b\[[0-9;]*m)*\s+`)
)

// compactLogLine 压缩 journalctl 前缀与 sing-box 重复双时间戳为单段 [HH:MM:SS]，
// 释放约 58 列水平空间，避免窄屏/宽屏下核心日志正文被截断。
func compactLogLine(line string) string {
	if loc := reJournalShortPrefix.FindStringSubmatchIndex(line); loc != nil {
		ts := line[loc[2]:loc[3]]
		proc := line[loc[4]:loc[5]]
		rest := line[loc[1]:]
		if sbLoc := reSingBoxTimestamp.FindStringSubmatchIndex(rest); sbLoc != nil {
			ts = rest[sbLoc[2]:sbLoc[3]]
			rest = rest[sbLoc[1]:]
		}
		if proc == "sing-box" {
			return "[" + ts + "] " + rest
		}
		return "[" + ts + "] " + proc + ": " + rest
	}
	if loc := reJournalISOPrefix.FindStringSubmatchIndex(line); loc != nil {
		ts := line[loc[2]:loc[3]]
		proc := line[loc[4]:loc[5]]
		rest := line[loc[1]:]
		if sbLoc := reSingBoxTimestamp.FindStringSubmatchIndex(rest); sbLoc != nil {
			ts = rest[sbLoc[2]:sbLoc[3]]
			rest = rest[sbLoc[1]:]
		}
		if proc == "sing-box" {
			return "[" + ts + "] " + rest
		}
		return "[" + ts + "] " + proc + ": " + rest
	}
	if sbLoc := reSingBoxTimestamp.FindStringSubmatchIndex(line); sbLoc != nil {
		ts := line[sbLoc[2]:sbLoc[3]]
		rest := line[sbLoc[1]:]
		return "[" + ts + "] " + rest
	}
	return line
}

// formatLogContent 根据精简与折行开关格式化日志正文，供渲染与 resize 重排共用。
func formatLogContent(raw string, compact bool, wrapWidth int) string {
	if !compact || raw == "" {
		return raw
	}
	lines := strings.Split(raw, "\n")
	for i, l := range lines {
		lines[i] = compactLogLine(l)
	}
	joined := strings.Join(lines, "\n")
	if wrapWidth > 0 {
		return wrapTextVisual(joined, wrapWidth)
	}
	return joined
}

func (m *Model) applyLogViewportContent() {
	wasAtBottom := m.logViewport.TotalLineCount() > 0 && m.logViewport.AtBottom()
	m.logViewport.SetContent(formatLogContent(m.logContent, !m.logRawMode, m.logViewport.Width()))
	if wasAtBottom {
		m.logViewport.GotoBottom()
	}
}

var coreLogsLineOptions = []int{120, 300, 500}

func (m Model) buildCoreLogsHeader(mainW int, markZones bool) string {
	curLines := m.effectiveCoreLogsLines()
	wrapBtnLabel := "原始单行 w"
	if m.logRawMode {
		wrapBtnLabel = "精简折行 w"
	}
	wrapZone := func(id, s string) string {
		if markZones {
			return m.zones.mark(id, s)
		}
		return s
	}
	logItems := []string{
		wrapZone("core:logs", m.theme.btnPrimary("刷新日志")),
		wrapZone("core:logs:wrap", m.theme.btnSecondary(wrapBtnLabel)),
	}
	for _, n := range coreLogsLineOptions {
		label := fmt.Sprintf("%d行", n)
		var pill string
		if curLines == n {
			pill = m.theme.subActive.Render(label)
		} else {
			pill = m.theme.subIdle.Render(label)
		}
		logItems = append(logItems, wrapZone(fmt.Sprintf("core:logs:lines:%d", n), pill))
	}
	contentW := viewportContentWidth(mainW)
	logBtn := renderToolbarWrap(contentW, logItems...)
	cliHint := m.theme.muted.Render(truncateVisual("终端实时跟踪：sbaio core logs -f（按 r 刷新当前行数日志）", contentW))
	return logBtn + "\n" + cliHint
}

func (m Model) coreLogsBarRows(mainW int) int {
	header := m.buildCoreLogsHeader(mainW, false)
	return len(strings.Split(header, "\n")) + 1
}

func filterFirewallWarnings(warnings []string) []string {
	var out []string
	for _, w := range warnings {
		trimmed := strings.TrimSpace(w)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "nftables") ||
			strings.Contains(lower, "iptables") ||
			strings.Contains(lower, "firewall") ||
			strings.Contains(lower, "policy drop") ||
			strings.Contains(lower, "ufw") ||
			strings.Contains(trimmed, "防火墙") ||
			strings.Contains(trimmed, "基链") ||
			strings.Contains(trimmed, "放行") {
			out = append(out, trimmed)
		}
	}
	return out
}

func (m Model) coreStateMetaContent() string {
	return strings.Join([]string{
		m.theme.kv("主状态文件", m.statePath),
		"",
		m.theme.tableHead.Render("维护能力说明"),
		"  • 导出备份：默认对密码与令牌脱敏，方便排障分享",
		"  • 导入恢复：自动校验格式并二次确认，失败自动回滚",
		"  • 编辑覆写：仅用于高级调试，保存前经内核校验",
		"  • 安全卸载：位于「更多操作 a」（需二次确认防误触）",
	}, "\n")
}

func (m Model) renderCoreStateMetaCard(mainW int) string {
	meta := m.coreStateMetaContent()
	stateBtns := renderToolbarWrap(viewportContentWidth(mainW),
		m.zones.mark("core:export", m.theme.btnPrimary("导出备份")),
		m.zones.mark("core:override", m.theme.btnSecondary("编辑覆写")),
	)
	return m.theme.renderCard("配置维护与安全卸载", meta+"\n\n"+stateBtns, mainW, false)
}

func (m Model) measureCoreStateCardHeight(mainW int) int {
	return len(strings.Split(m.renderCoreStateMetaCard(mainW), "\n"))
}

func (m Model) renderCore(w int) string {
	ctx := m.layoutContext()
	ctx.contentW = w
	ctx.useSidebar = w >= sidebarBreakpoint
	menuBtn := m.zones.mark("core:menu", m.theme.btnSecondary("更多操作 a"))
	summary := []string{
		fmt.Sprintf("子页 %d/%d", int(m.coreSub)+1, int(coreSubCount)),
	}
	if m.status != nil {
		if m.status.SingBoxService.Active {
			summary = append(summary, "服务:运行中")
		} else {
			summary = append(summary, "服务:已停止")
		}
	}

	return renderSidebarWorkspace(
		m.theme,
		m.zones,
		ctx,
		sidebarSpec{
			title:       "内核导航",
			labels:      coreSubLabels[:],
			activeIdx:   int(m.coreSub),
			zonePrefix:  "core:sub:",
			sidebarZone: "core:sidebar",
			actionBtn:   menuBtn,
			actionLabel: "更多操作 a",
			summary:     summary,
		},
		func(mainW, mainH int) string {
			switch m.coreSub {
			case coreSubService:
				ver, cfgPath, binPath, svcState := "-", "-", "-", "-"
				active := false
				if m.status != nil {
					ver = orDash(m.status.CoreVersion)
					active = m.status.SingBoxService.Active
					svcState = orDash(m.status.SingBoxService.State)
				}
				if m.rawState != nil {
					cfgPath = orDash(m.rawState.Core.ConfigPath)
					binPath = orDash(m.rawState.Core.BinaryPath)
				}
				leftLines := []string{
					m.theme.kv("内核版本", ver+"（最低要求 1.14+）"),
					m.theme.kv("运行状态", boolBadge(m.theme, active, "运行中", "已停止")),
					m.theme.kv("系统状态", svcState),
					m.theme.kv("程序路径", binPath),
					m.theme.kv("配置路径", cfgPath),
				}
				if m.status != nil && strings.TrimSpace(m.status.FirewallBackend) != "" {
					leftLines = append(leftLines, m.theme.kv("防火墙后端", m.status.FirewallBackend))
				}
				leftW, rightW := mainW, mainW
				if mainW >= workspaceWideBreakpoint {
					leftW, rightW = splitWidths(mainW, 0.50, 0, 0)
				}
				if m.status != nil {
					if fwWarns := filterFirewallWarnings(m.status.Warnings); len(fwWarns) > 0 {
						leftLines = append(leftLines, "", m.theme.warnText.Render("⚠ 防火墙风险提示（持续可见）"))
						for _, fw := range fwWarns {
							leftLines = append(leftLines, m.theme.warnText.Render(wrapTextVisual("• "+fw, viewportContentWidth(leftW))))
						}
					}
				}
				var svcActionBtns []string
				if active {
					svcActionBtns = append(svcActionBtns,
						m.zones.mark("core:reload", m.theme.btnPrimary("重载配置")),
						m.zones.mark("core:restart", m.theme.btnSecondary("重启服务")),
					)
				} else {
					svcActionBtns = append(svcActionBtns,
						m.zones.mark("core:start", m.theme.btnPrimary("启动服务")),
					)
				}
				svcActionBtns = append(svcActionBtns,
					m.zones.mark("core:check", m.theme.btnSecondary("配置校验")),
					m.zones.mark("core:upgrade", m.theme.btnSecondary("升级内核")),
				)
				svcBtns := renderToolbarWrap(viewportContentWidth(leftW), svcActionBtns...)
				leftHint := m.theme.muted.Render("影响面：升级/切换失败时自动回滚内核、状态与服务")
				leftFooter := svcBtns + "\n" + leftHint
				leftBody := strings.Join(leftLines, "\n")

				subActive := m.status != nil && m.status.Subscription.Service.Active
				subBadge := m.theme.statusBadge("stop", m.subServiceStatusLabel())
				if subActive {
					subBadge = m.theme.statusBadge("run", "运行中")
				}
				rightLines := []string{
					m.theme.kv("当前版本", formatVersionLabel(m.currentAppVersion())),
					m.theme.kv("程序路径", m.coreBinaryPath()),
					m.theme.kv("订阅服务", subBadge),
					"",
					m.theme.tableHead.Render("更新影响边界"),
					"  • 升级 sing-box：预检配置并重启代理服务",
					"  • 更新管理工具：校验 SHA-256 原子替换，不中断代理连接",
				}
				toolBtns := renderToolbarWrap(viewportContentWidth(rightW),
					m.zones.mark("core:check-update", m.theme.btnPrimary("检查更新")),
					m.zones.mark("core:version-switch", m.theme.btnSecondary("版本切换")),
				)
				rightHint := m.theme.muted.Render("提示：停服与卸载等高危操作位于「更多操作 a」（需二次确认）")
				rightFooter := toolBtns + "\n" + rightHint
				rightBody := strings.Join(rightLines, "\n")

				if mainW >= workspaceWideBreakpoint {
					leftBody = pinBottomInCard(leftBody, leftFooter, mainH, true)
					rightBody = pinBottomInCard(rightBody, rightFooter, mainH, true)
				} else {
					leftLines = append(leftLines, svcBtns)
					rightLines = []string{
						m.theme.kv("当前版本", formatVersionLabel(m.currentAppVersion())),
						m.theme.kv("程序路径", m.coreBinaryPath()),
						m.theme.kv("订阅服务", subBadge),
						m.theme.muted.Render("边界：内核升级重启代理；工具更新校验 SHA-256 不中断连接"),
						toolBtns,
					}
					leftBody = strings.Join(leftLines, "\n")
					rightBody = strings.Join(rightLines, "\n")
				}
				return renderWorkspaceSplitPanes(m.theme, mainW, mainH, 0.50,
					paneSpec{title: "sing-box 代理内核与服务", body: leftBody, active: true},
					paneSpec{title: "sing-box-aio 管理工具与版本", body: rightBody},
				)

			case coreSubLogs:
				curLines := m.effectiveCoreLogsLines()
				logTitle := fmt.Sprintf("运行日志（精简折行 · %d 行 · w 切换原始 · %d%%）", curLines, int(m.logViewport.ScrollPercent()*100))
				if m.logRawMode {
					logTitle = fmt.Sprintf("运行日志（原始单行 · %d 行 · w 切换折行 · %d%%）", curLines, int(m.logViewport.ScrollPercent()*100))
				}
				logHeader := m.buildCoreLogsHeader(mainW, true)
				actualBarRows := len(strings.Split(logHeader, "\n")) + 1
				logH := viewportBoxHeight(mainH, actualBarRows)
				content := clampLinesCount(m.logViewport.View(), logH)
				if m.logContent == "" {
					msg := m.theme.muted.Render(fmt.Sprintf("点击上方「刷新日志」或按 r/a 读取最近 %d 行服务日志", curLines))
					content = centerBlock(msg, viewportContentWidth(mainW), logH)
				}
				return m.theme.renderCardSized(logTitle, logHeader+"\n\n"+content, mainW, mainH, true)

			case coreSubAPI:
				var leftLines []string
				if m.dashboard == nil {
					leftLines = []string{m.theme.muted.Render("未加载管理接口配置，按 r 刷新。")}
				} else {
					d := m.dashboard
					leftLines = []string{
						m.theme.kv("管理接口", boolBadge(m.theme, d.Enabled, "已启用", "已禁用")),
						m.theme.kv("监听地址", orDash(d.Listen)),
						m.theme.kv("接口地址", orDash(d.BaseURL)),
						m.theme.kv("Web 面板", fmt.Sprintf("%s（%s）", boolText(m.theme, d.DashboardEnabled, "已启用", "已禁用"), orDash(d.UIURL))),
					}
					if m.status != nil && m.status.API.Available {
						leftLines = append(leftLines,
							m.theme.kv("实时连接数", fmt.Sprintf("%d", m.status.API.ConnectionCount)),
							m.theme.kv("累计流量", fmt.Sprintf("↓%s  ↑%s", formatBytes(m.status.API.DownloadTotal), formatBytes(m.status.API.UploadTotal))),
						)
					}
				}
				leftW := mainW
				if mainW >= workspaceWideBreakpoint {
					leftW, _ = splitWidths(mainW, coreDetailRatio, 0, 0)
				}
				apiBtn := renderToolbarWrap(viewportContentWidth(leftW),
					m.zones.mark("core:api", m.theme.btnPrimary("配置 API / 面板")),
				)
				leftBody := strings.Join(leftLines, "\n")
				if mainW >= workspaceWideBreakpoint {
					leftBody = pinBottomInCard(leftBody, apiBtn, mainH, true)
				} else {
					leftBody = leftBody + "\n\n" + apiBtn
				}
				rightLines := []string{
					m.theme.tableHead.Render("访问与安全建议"),
					"  • 建议仅监听本机 127.0.0.1 并通过 SSH 端口转发访问面板",
					"  • 若需公网访问，请务必配置反向代理 HTTPS 与强访问密钥",
					"  • 关闭管理接口不影响任何代理节点正常工作",
				}
				return renderWorkspaceSplitPanes(m.theme, mainW, mainH, coreDetailRatio,
					paneSpec{title: "管理接口 (Control API) 与 Web 面板", body: leftBody, active: true},
					paneSpec{title: "面板访问与安全指引", body: strings.Join(rightLines, "\n")},
				)

			case coreSubState:
				meta := m.coreStateMetaContent()
				leftW := mainW
				if mainW >= workspaceWideBreakpoint {
					leftW, _ = splitWidths(mainW, coreStateRatio, 0, 0)
				}
				stateBtns := renderToolbarWrap(viewportContentWidth(leftW),
					m.zones.mark("core:export", m.theme.btnPrimary("导出备份")),
					m.zones.mark("core:override", m.theme.btnSecondary("编辑覆写")),
				)
				if mainW >= workspaceWideBreakpoint {
					metaBody := pinBottomInCard(meta, stateBtns, mainH, true)
					ovContent := clampLinesCount(m.coreOverride.View(), viewportBoxHeight(mainH, 0))
					return renderWorkspaceSplitPanes(m.theme, mainW, mainH, coreStateRatio,
						paneSpec{title: "配置维护与安全卸载", body: metaBody},
						paneSpec{title: "高级自定义 JSON 覆写预览", body: ovContent, active: true},
					)
				}
				metaCard := m.renderCoreStateMetaCard(mainW)
				remH := max(mainH-len(strings.Split(metaCard, "\n")), cardChromeLines+1)
				ovContent := clampLinesCount(m.coreOverride.View(), viewportBoxHeight(remH, 0))
				return metaCard + "\n" + m.theme.renderCardSized("高级自定义 JSON 覆写预览", ovContent, mainW, remH, true)
			default:
				return ""
			}
		},
	)
}
