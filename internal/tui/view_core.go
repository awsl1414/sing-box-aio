package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/awsl1414/sing-box-aio/internal/core"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

var coreSubLabels = [coreSubCount]string{
	"服务与内核",
	"运行日志",
	"Control API",
	"状态与维护",
}

func (m Model) updateCore(kp tea.KeyPressMsg, key string) (tea.Model, tea.Cmd) {
	switch key {
	case "h", "left":
		m.coreSub = (m.coreSub - 1 + coreSubCount) % coreSubCount
		if m.coreSub == coreSubLogs && m.logContent == "" {
			return m, m.fetchLogsCmd()
		}
		if m.coreSub == coreSubState {
			m.refreshOverridePreview()
		}
		return m, nil
	case "l", "right":
		m.coreSub = (m.coreSub + 1) % coreSubCount
		if m.coreSub == coreSubLogs && m.logContent == "" {
			return m, m.fetchLogsCmd()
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
	case "s":
		return m, m.runAction("正在启动 sing-box...", "sing-box 已启动", true, func(ctx context.Context) error {
			_, err := m.svc.CoreStart(ctx)
			return err
		})
	case "x":
		return m, m.runAction("正在停止 sing-box...", "sing-box 已停止", true, func(ctx context.Context) error {
			_, err := m.svc.CoreStop(ctx)
			return err
		})
	case "R":
		return m, m.runAction("正在重启 sing-box...", "sing-box 已重启", true, func(ctx context.Context) error {
			_, err := m.svc.CoreRestart(ctx)
			return err
		})
	case "o":
		return m, m.runAction("正在重载 sing-box...", "sing-box 已重载", true, func(ctx context.Context) error {
			_, err := m.svc.CoreReload(ctx)
			return err
		})
	case "c":
		return m, m.runAction("正在执行静态 check...", "sing-box 配置静态校验通过（零弃用警告）", false, func(ctx context.Context) error {
			return m.svc.CoreCheck(ctx, "")
		})
	case "L":
		m.coreSub = coreSubLogs
		return m, m.fetchLogsCmd()
	case "u":
		return m, m.openCoreInstallForm()
	case "A":
		return m, m.openCoreAPIForm()
	case "E":
		return m, m.openStateExportForm()
	case "I":
		return m, m.openStateImportForm()
	case "O":
		return m, m.openOverrideEditForm()
	case "D":
		return m, m.openUninstallForm()
	default:
		return m, nil
	}
}

func (m *Model) fetchLogsCmd() tea.Cmd {
	m.busy = true
	m.busyLabel = "正在读取 sing-box 日志..."
	return func() tea.Msg {
		content, err := m.svc.CoreLogs(context.Background(), 120, false)
		return logsLoadedMsg{content: content, err: err}
	}
}

func (m *Model) openCoreInstallForm() tea.Cmd {
	action := "upgrade"
	version := ""
	beta := false
	af := newActiveForm(
		"安装 / 升级 sing-box 内核 (>= 1.14)",
		"版本留空将自动拉取最新匹配版本",
		m.width,
		func() tea.Cmd {
			opts := core.InstallOptions{
				Version: strings.TrimSpace(version),
				Beta:    beta,
			}
			if action == "install" {
				return m.runAction("正在安装 sing-box...", "sing-box 内核安装完成", true, func(ctx context.Context) error {
					_, err := m.svc.CoreInstall(ctx, opts)
					return err
				})
			}
			return m.runAction("正在升级 sing-box...", "sing-box 内核升级完成", true, func(ctx context.Context) error {
				_, err := m.svc.CoreUpgrade(ctx, opts)
				return err
			})
		},
		huh.NewGroup(
			huh.NewSelect[string]().Title("操作").Options(
				huh.NewOption("升级内核 (运行中自动重启探活)", "upgrade"),
				huh.NewOption("安装/切换指定版本", "install"),
			).Value(&action),
			huh.NewInput().Title("指定版本 (如 1.14.11，可留空)").Value(&version),
			huh.NewConfirm().Title("使用测试版 (Beta)").Value(&beta),
		),
	)
	return m.openForm(af)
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
	af := newActiveForm(
		"Control API 与 Web Dashboard 配置",
		"提交后通过 atomic Apply 流水线生效",
		m.width,
		func() tea.Cmd {
			if !enabled {
				return m.runAction("正在关闭 Control API...", "已关闭 Control API", true, func(ctx context.Context) error {
					_, err := m.svc.CoreAPIDisable(ctx)
					return err
				})
			}
			return m.runAction("正在配置 Control API...", "Control API 配置已生效", true, func(ctx context.Context) error {
				_, err := m.svc.CoreAPIEnable(ctx, service.CoreAPIEnableOptions{
					Listen:           strings.TrimSpace(listen),
					Secret:           strings.TrimSpace(secret),
					DashboardEnabled: &dashOn,
				})
				return err
			})
		},
		huh.NewGroup(
			huh.NewConfirm().Title("启用 Control API").Value(&enabled),
			huh.NewInput().Title("监听地址").Value(&listen),
			huh.NewInput().Title("密钥 Secret (留空保留/自动生成)").EchoMode(huh.EchoModePassword).Value(&secret),
			huh.NewConfirm().Title("启用 Web Dashboard (/ui/)").Value(&dashOn),
		),
	)
	return m.openForm(af)
}

func (m *Model) openStateExportForm() tea.Cmd {
	target := "state-export.json"
	redact := true
	statePath := m.statePath
	af := newActiveForm(
		"导出 state.json 快照",
		"仅执行只读导出，默认开启敏感字段脱敏",
		m.width,
		func() tea.Cmd {
			m.busy = true
			m.busyLabel = "正在导出状态..."
			outPath := strings.TrimSpace(target)
			return func() tea.Msg {
				var buf bytes.Buffer
				if err := state.NewStore(statePath).Export(&buf, state.ExportOptions{Redact: redact}); err != nil {
					return stateExportedMsg{path: outPath, redact: redact, err: err}
				}
				perm := os.FileMode(0o600)
				if redact {
					perm = 0o644
				}
				err := os.WriteFile(outPath, buf.Bytes(), perm)
				return stateExportedMsg{path: outPath, redact: redact, err: err}
			}
		},
		huh.NewGroup(
			huh.NewInput().Title("导出文件路径").Value(&target).Validate(validateNonEmpty("导出路径")),
			huh.NewConfirm().Title("敏感字段脱敏 (Redact)").Value(&redact),
		),
	)
	return m.openForm(af)
}

func (m *Model) openStateImportForm() tea.Cmd {
	srcPath := ""
	confirm := false
	af := newActiveForm(
		"导入 state.json 并原子应用",
		"经迁移校验通过后统一调用 Service.Apply 生效",
		m.width,
		func() tea.Cmd {
			if !confirm {
				return nil
			}
			return m.runAction("正在导入状态并 Apply...", "状态导入并原子生效完成", true, func(ctx context.Context) error {
				raw, err := os.ReadFile(strings.TrimSpace(srcPath))
				if err != nil {
					return err
				}
				st, err := state.ParseAndValidate(raw)
				if err != nil {
					return err
				}
				_, err = m.svc.Apply(ctx, st)
				return err
			})
		},
		huh.NewGroup(
			huh.NewInput().Title("导入 JSON 文件路径").Value(&srcPath).Validate(validateNonEmpty("文件路径")),
			huh.NewConfirm().Title("确认导入并覆盖当前运行配置？").Value(&confirm),
		),
	)
	return m.openForm(af)
}

func (m *Model) openOverrideEditForm() tea.Cmd {
	rawJSON := "{}"
	if m.rawState != nil && len(m.rawState.CustomOverride) > 0 {
		if b, err := json.MarshalIndent(m.rawState.CustomOverride, "", "  "); err == nil {
			rawJSON = string(b)
		}
	}
	af := newActiveForm(
		"编辑 custom_override (JSON Merge Patch)",
		"合并渲染后将执行 sing-box check 静态预检，失败自动回滚",
		m.width,
		func() tea.Cmd {
			if m.rawState == nil {
				m.setNotice(noticeWarn, "请先初始化 state.json")
				return m.clearNoticeLater()
			}
			var patch map[string]any
			trimmed := strings.TrimSpace(rawJSON)
			if trimmed != "" {
				if err := json.Unmarshal([]byte(trimmed), &patch); err != nil {
					m.setNotice(noticeErr, fmt.Sprintf("JSON 无效: %v", err))
					return m.clearNoticeLater()
				}
			} else {
				patch = map[string]any{}
			}
			// 拷贝当前状态并仅修改 CustomOverride，经 Service.Apply 原子落盘生效。
			encoded, err := json.Marshal(m.rawState)
			if err != nil {
				m.setNotice(noticeErr, err.Error())
				return m.clearNoticeLater()
			}
			var nextState state.State
			if err := json.Unmarshal(encoded, &nextState); err != nil {
				m.setNotice(noticeErr, err.Error())
				return m.clearNoticeLater()
			}
			nextState.CustomOverride = patch
			return m.runAction("正在应用 custom_override...", "custom_override 已校验并生效", true, func(ctx context.Context) error {
				_, err := m.svc.Apply(ctx, &nextState)
				return err
			})
		},
		huh.NewGroup(
			huh.NewText().Title("JSON Merge Patch").Value(&rawJSON).Validate(validateJSONObject),
		),
	)
	return m.openForm(af)
}

func (m *Model) openUninstallForm() tea.Cmd {
	purge := false
	confirm := false
	af := newActiveForm(
		"安全卸载 sing-box-aio",
		"停用并移除服务、定时任务与隔离防火墙规则；默认保留 state.json 与证书",
		m.width,
		func() tea.Cmd {
			if !confirm {
				return nil
			}
			label := "正在卸载（保留配置）..."
			done := "卸载完成（已保留 state.json 与证书）"
			if purge {
				label = "正在彻底卸载 (--purge)..."
				done = "彻底卸载完成（已清理 state.json / 证书 / 缓存）"
			}
			return m.runAction(label, done, true, func(ctx context.Context) error {
				_, err := m.svc.Uninstall(ctx, service.UninstallOptions{Purge: purge})
				return err
			})
		},
		huh.NewGroup(
			huh.NewConfirm().Title("彻底清理数据 (--purge: 删除 state/证书/规则集缓存)").Value(&purge),
			huh.NewConfirm().Title("确认执行卸载操作？").Value(&confirm),
		),
	)
	return m.openForm(af)
}

func (m *Model) refreshOverridePreview() {
	if m.rawState == nil || len(m.rawState.CustomOverride) == 0 {
		m.coreOverride.SetContent("{}\n\n（当前未设置 custom_override；按 O 可编辑 JSON Merge Patch）")
		return
	}
	b, err := json.MarshalIndent(m.rawState.CustomOverride, "", "  ")
	if err != nil {
		m.coreOverride.SetContent("序列化 custom_override 失败: " + err.Error())
		return
	}
	m.coreOverride.SetContent(string(b))
}

func (m Model) renderCore(w int) string {
	tabs := make([]string, 0, coreSubCount)
	for i := range coreSubCount {
		if i == m.coreSub {
			tabs = append(tabs, m.theme.subActive.Render(coreSubLabels[i]))
		} else {
			tabs = append(tabs, m.theme.subIdle.Render(coreSubLabels[i]))
		}
	}

	var body string
	switch m.coreSub {
	case coreSubService:
		ver, svcState, cfgPath, binPath := "-", "-", "-", "-"
		active := false
		if m.status != nil {
			ver = orDash(m.status.CoreVersion)
			svcState = orDash(m.status.SingBoxService.State)
			active = m.status.SingBoxService.Active
		}
		if m.rawState != nil {
			cfgPath = orDash(m.rawState.Core.ConfigPath)
			binPath = orDash(m.rawState.Core.BinaryPath)
		}
		lines := []string{
			m.theme.kv("内核版本", ver),
			m.theme.kv("运行状态", boolBadge(m.theme, active, "RUNNING", svcState)),
			m.theme.kv("二进制路径", binPath),
			m.theme.kv("配置文件路径", cfgPath),
			"",
			m.theme.muted.Render("操作快捷键: s 启动 · x 停止 · R 重启 · o 重载 · c 静态 check · u 安装/升级 · L 查看日志"),
		}
		body = m.theme.renderCard("sing-box 内核与守护服务", strings.Join(lines, "\n"), w, true)

	case coreSubLogs:
		content := m.logViewport.View()
		if m.logContent == "" {
			content = m.theme.muted.Render("按 L 加载最近 120 行 sing-box 服务日志")
		}
		body = m.theme.renderCard(fmt.Sprintf("sing-box 运行日志 (%d%%)", int(m.logViewport.ScrollPercent()*100)), content, w, true)

	case coreSubAPI:
		var lines []string
		if m.dashboard == nil {
			lines = []string{m.theme.muted.Render("未加载 Control API 配置，按 r 刷新。")}
		} else {
			d := m.dashboard
			lines = []string{
				m.theme.kv("Control API", boolBadge(m.theme, d.Enabled, "ON", "OFF")),
				m.theme.kv("监听地址", orDash(d.Listen)),
				m.theme.kv("API Base URL", orDash(d.BaseURL)),
				m.theme.kv("Web Dashboard", fmt.Sprintf("%s (%s)", boolText(m.theme, d.DashboardEnabled, "ON", "OFF"), orDash(d.UIURL))),
			}
			if m.status != nil && m.status.API.Available {
				lines = append(lines,
					m.theme.kv("实时连接数", fmt.Sprintf("%d", m.status.API.ConnectionCount)),
					m.theme.kv("累计流量", fmt.Sprintf("↓%s  ↑%s", formatBytes(m.status.API.DownloadTotal), formatBytes(m.status.API.UploadTotal))),
				)
			}
			lines = append(lines, "", m.theme.muted.Render("快捷键: A 配置 Control API 与 Dashboard"))
		}
		body = m.theme.renderCard("Control API 与 Web Dashboard", strings.Join(lines, "\n"), w, true)

	case coreSubState:
		meta := strings.Join([]string{
			m.theme.kv("State 文件", m.statePath),
			m.theme.muted.Render("快捷键: E 导出状态 · I 导入并 Apply · O 编辑 custom_override · D 安全卸载"),
		}, "\n")
		body = m.theme.renderCard("状态维护与安全卸载", meta, w, false) + "\n" +
			m.theme.renderCard("custom_override 预览 (JSON Merge Patch)", m.coreOverride.View(), w, true)
	}

	return strings.Join(tabs, " ") + "\n" + body
}
