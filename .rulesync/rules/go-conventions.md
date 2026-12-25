---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "Go 代码规范与测试约定"
globs: ["**/*.go", "go.mod"]
---

# Go 开发规范

- 使用标准 `gofmt` 格式化所有 Go 文件，保持 `go vet ./...` 零告警。
- 错误必须显式处理；对外返回的错误使用 `fmt.Errorf("...: %w", err)` 保留上下文。
- 业务逻辑放在 `internal/` 包中，`cmd/` 只负责 CLI/TUI/守护进程参数解析、依赖组装和退出码处理。
- **CLI 与 TUI 为双一等公民**：两者共享同一套 `internal/` 业务编排层、功能 100% 对等，禁止把状态变更或业务逻辑耦合在 TUI 层；每个功能必须具备完整、幂等、非交互的 Cobra CLI 子命令（支持 `--json`、稳定退出码与非 TTY 安全降级）。
- 核心技术栈为 **Go 1.26+ + Cobra CLI + Bubble Tea v2**（`github.com/spf13/cobra`、`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`）；禁止引入旧版 v1 `github.com/charmbracelet/*` 路径。
- 优先使用 Go 标准库（`net/http`、`crypto/ecdsa`、`encoding/json` 等），仅在明确收益时引入精简成熟依赖（如 `cobra`、`yaml.v3`、纯 Go QR 库）。
- 优先使用表驱动测试（table-driven tests），并在 `*_test.go` 中覆盖正常路径、配置渲染合规性与边界错误。
- 修改宿主机状态（文件替换、服务重载、防火墙规则）的操作必须具备幂等性、原子性与失败回滚能力。
