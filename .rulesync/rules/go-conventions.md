---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "Go 代码规范、CLI/TUI 架构守卫与离线测试约定"
globs: ["**/*.go", "go.mod"]
---

# Go 开发规范

## 代码结构与错误处理

- 使用标准 `gofmt` 格式化所有 Go 文件，保持 `go vet ./...` 零告警。
- 错误必须显式处理；对外返回的错误使用 `fmt.Errorf("...: %w", err)` 保留上下文。
- 业务逻辑放在 `internal/` 包中，`cmd/` 只负责参数解析、依赖组装与退出码处理。
- 复用 `internal/app` 稳定退出码契约（`0` 成功、`1` 系统错误、`2` 用法错误、`3` 校验失败、`4` 资源不存在、`5` 权限不足 `ExitPermission`），严禁裸抛底层 `permission denied` 或把无权限误判为未初始化。
- 修改宿主机状态（文件替换、服务重载、防火墙规则）的操作必须具备幂等性、原子性与失败回滚能力。

## 技术栈与 CLI / TUI 体系规范

- 核心技术栈为 **Go 1.26+ + Cobra CLI + Bubble Tea v2**（`github.com/spf13/cobra`、`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`）；严禁引入旧版 v1 `github.com/charmbracelet/*` 路径。
- 优先使用 Go 标准库（`net/http`、`crypto/ecdsa`、`crypto/tls`、`encoding/json` 等），仅在明确收益时引入精简成熟依赖（如 `cobra`、`yaml.v3`、纯 Go QR 库）。
- **CLI 与 TUI 为双一等公民**：两者共享同一套 `internal/` 业务编排层、功能 100% 对等，禁止把状态变更或业务逻辑耦合在 TUI 层；每个功能必须具备完整、幂等、非交互的 Cobra CLI 子命令（支持 `--json`、稳定退出码、声明式权限标注与非 TTY 安全降级）。
- **TUI 成体系构建（禁止零散硬编码与打补丁）**：
  - 全终端满幅自适应布局、分栏、侧边栏、高度预算与按钮胶囊必须复用 `internal/tui/layout.go` 原语，禁止在各视图散落硬编码断点或 `m.height - N` 魔数；
  - 表单必须统一通过 `newConfirmField`（左对齐）与 `newFormGroup`（原生鼠标点击装饰器）构建，严禁绕过工厂调用裸 `huh.NewConfirm` / `huh.NewGroup`；
  - 保持浅/深双终端自适应、完整鼠标/键盘交互与 `F1` 零丢态上下文帮助。

## 测试约定

- 优先使用表驱动测试（table-driven tests），在 `*_test.go` 中覆盖正常路径、配置渲染合规性、布局/鼠标回归与边界错误。
- **离线确定性单测**：单元测试严禁发起真实外网拨号或无意义 `time.Sleep`，涉及网络探测、内核、系统服务或防火墙时必须通过依赖注入替身（mock/pipe/tempdir）保持 `make verify` 与 `go test -race ./...` 稳定高速通过。
