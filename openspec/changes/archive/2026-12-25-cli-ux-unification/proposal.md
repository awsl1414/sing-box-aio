# Proposal: cli-ux-unification

## Why

基于 `b12-ux-audit` 全局审计报告（§2.6 & §3.6），当前 `internal/cli` 在人类可读体验与新手引导方面存在若干割裂与遗留问题：

1. `sbaio init` 完成后仅打印内部协议名和布尔值，缺少端口、订阅链接与下一步操作引导，新手无法一眼完成客户端导入。
2. `root.go` 仍残留「交互式 TUI 将在 M5 阶段启用」的过时提示；`status` 与 `proto list` 直接打印 `enabled=true available=false active=true` 或裸 `true`/`false`，阅读负担较高；常见错误（如 `state_not_found`）缺少温和的下一步引导。
3. CLI 内部存在命名割裂：`cert rm` 与其他 `del` 子命令不一致、`proto enable --random-port` 与 `port set --random` 不一致、`sub show --format sbox` 与 TUI 名称对不上、`state export` 默认明文导出但缺乏安全提醒、`init` 与 `route nat64` 部分帮助文案偏工程师/反向表述。

## What Changes

- **OpenSpec 规格**：新增 `cli-ux-unification` 增量规格，定义人类可读输出、新手闭环、向后兼容别名与 `--json` 零破坏契约。
- **`sbaio init` 人类输出闭环（`internal/cli/init_status.go`）**：
  - 展示「✓ 初始化完成」、公网地址/归属地摘要、内核与服务状态；
  - 醒目展示 `Warnings`（如 443 端口自动避让不影响宿主机既有网站）；
  - 只读读取落盘 `state.json` 输出已启用协议中文友好名与准确监听端口，并复用 `service.ResolveSubscriptionURL(st)` 打印通用订阅链接；
  - 打印 3 行「下一步」新手指引（扫码、导出客户端配置、打开交互面板）。
- **过时文案清理与人类状态词统一（`internal/cli/root.go`、`init_status.go`、`proto_port.go`、`core_uninstall.go`）**：
  - 将 `root.go` 过时的 M5 提示改为准确的非交互/未挂载界面提示；
  - 将 `status`、`proto list`、`core api dashboard` 的人类文本布尔状态统一为中文（`运行中`/`已停止`、`已启用`/`已禁用`、`正常`/`不可用`）；
  - 在 `root.go` 错误输出中对高频错误（如 `state_not_found`、`already_initialized`）向 stderr 附加温和操作提示（不影响 `--json`）。
- **向后兼容别名与安全提醒（`internal/cli/cert.go`、`proto_port.go`、`sub.go`、`tunnel_route.go`、`state.go`）**：
  - `cert rm` 增加 `Aliases: []string{"del", "delete", "remove"}`；`cert provider del`、`port hop del`、`route server-rule del`、`route custom-rule del`、`route outbound del` 统一补充 `Aliases: []string{"rm", "delete"}`；
  - `proto enable` 兼容 `--random` 作为 `--random-port` 等价别名；
  - `sub show --format` 兼容 `sing-box`/`singbox` 作为 `sbox` 等价输入（JSON 输出 `format` 保持 `"sbox"`），兼容 `clash` 作为 `mihomo` 等价输入；
  - `state export` 保持默认行为不变，但在未传 `--redact` 且未传 `--json` 时向 `stderr` 打印明文安全提醒；
  - `init` 与 `route nat64` 帮助文案统一为正向、易懂的中文表述。
- **回归测试（`internal/cli/*_test.go`）**：更新 2 处因人类文本可读化变化的旧断言，新增覆盖 `init` 闭环、命令/flag/格式别名、`state export` stderr 提醒与 `state_not_found` 友好提示的测试。

## Non-Goals (Out of Scope)

- 不修改 `internal/tui/**`、`internal/service/**`、`internal/state/**`、`internal/render/**`、`go.mod`、`go.sum`、`.github/**`、`.rulesync/**`、`docs/**`、`Makefile`。
- 不改变任何现有 `--json` 响应信封结构、字段类型、退出码，也不移除或改变任何已有 flag 默认值。
- 不执行 `make spec-archive` 或任何远端 Git 操作。
