---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "Go 1.26+ 代码规范、CLI/TUI 双一等公民架构与离线测试约定"
globs: ["**/*.go", "go.mod"]
---

# Go 开发规范

## 分层、错误与宿主机安全

- 所有 Go 文件保持 `gofmt` 规范与 `go vet ./...` 零告警；业务逻辑归 `internal/`，`cmd/` 仅负责参数解析、依赖组装与退出码分发。
- 错误必须显式处理，对外返回统一用 `fmt.Errorf("...: %w", err)` 保留上下文。
- 复用 `internal/app` 稳定退出码契约（`0` 成功、`1` 系统错误、`2` 用法错误、`3` 校验失败、`4` 资源不存在、`5` 权限不足 `ExitPermission`），不裸抛底层 `permission denied`，不将无权限误判为未初始化。
- 宿主机变更（配置文件替换、systemd/OpenRC 重载、防火墙规则写入）必须幂等、原子落盘且具备失败回滚能力。

## 技术栈与 CLI / TUI 架构

- 技术栈固定为 **Go 1.26+ + Cobra + Bubble Tea v2**（`github.com/spf13/cobra`、`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`），禁止引入旧版 `github.com/charmbracelet/*` v1 路径。
- 优先使用 Go 标准库；第三方依赖保持精简且活跃维护（如 `cobra`、`go.yaml.in/yaml/v3`、纯 Go QR 库），禁止引入已归档或废弃模块（如 `gopkg.in/yaml.v3`）。
- **CLI 与 TUI 双一等公民**：共享同一套 `internal/` 业务编排层、功能 100% 对等，禁止在 TUI 层耦合状态变更或业务逻辑；每个能力均须提供幂等、非交互的 Cobra 子命令（支持 `--json`、稳定退出码、声明式权限标注与非 TTY 安全降级）。
- **TUI 成体系原语**：
  - 满幅自适应布局、分栏、侧边栏、高度预算与按钮胶囊统一复用 `internal/tui/layout.go`，禁止在各视图散落硬编码断点或 `m.height - N` 魔数；
  - 表单统一经 `newConfirmField`（左对齐）与 `newFormGroup`（原生鼠标点击装饰器）构建，禁止绕过工厂调用裸 `huh.NewConfirm` / `huh.NewGroup`；
  - **二级页面上下文自包含**：所有二级表单、动作菜单与确认弹窗必须通过 `modals.go` 统一现状摘要原语在头部直接呈现当前操作对象的关键状态（当前版本号、当前端口/证书/档位/运行态等），绝不依赖用户回看顶栏或凭记忆操作；
  - **专业产品命名与单点提示**：按钮与菜单采用清晰专业的运维/产品术语（禁止「更新自身」等代码直译词）；同一快捷键或动作提示在同屏只保留单一权威展示位（如 `帮助 F1` 统一归右下角全局胶囊，`Esc 取消` 统一归弹窗动作栏），禁止弹窗与底栏多处重复堆叠；
  - 保持浅/深双终端自适应、完整鼠标/键盘交互与 `F1` 零丢态上下文帮助。

## 离线确定性测试

- 以表驱动测试覆盖正常路径、配置渲染合规性、TUI 布局/鼠标回归与边界错误。
- 单元测试严禁发起真实外网拨号或无意义 `time.Sleep`；涉及网络探测、内核校验、系统服务或防火墙时通过依赖注入替身（mock / pipe / tempdir）确保 `make verify` 与 `go test -race ./...` 稳定高速通过。
