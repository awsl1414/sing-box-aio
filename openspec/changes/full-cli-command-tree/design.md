# Design: full-cli-command-tree

## 架构与分工

- **`internal/service/sub_bridge.go`**：
  - 实现 `DefaultSubscriptionRenderer` 桥接 `internal/render` 四大渲染函数（`RenderClientSingBox`、`RenderClientMihomo`、`RenderShareLinks`、`RenderBase64Subscription`）与 `internal/notify.FormatSubscriptionSummary`。
  - 实现 `subServerReloadRefresher`：当 `ServiceManager != nil` 且 `sing-box-aio-sub` 处于 active 时尝试调用 `Reload`（若失败仅作警告，不触发配置回滚）。
  - 提供 `NewWiredService(statePath)` 作为 CLI 默认工厂，保持 `NewDefaultService` 与 `service.go` 零改动。
  - 提供 `SubServerSetTLSWithCertRef`、`ProtoSetExtended` 与 `ProtoResetAll` 三个向后兼容扩展方法，补齐 `cert_ref` 绑定与 8 协议全部可调凭据参数。
- **`internal/cli/` 按功能域拆分为清晰文件**：
  - `root.go`：保持 `Options` 现有字段（含 `RunTUI`）向后兼容，新增可选 `ServiceFactory func(statePath string) *service.Service`；统一注册全部 14 个一级子命令与通用输出/解析辅助函数。
  - `init_status.go`：`init`、`status`。
  - `proto_port.go`：`proto`、`port`。
  - `cert.go`：`cert`。
  - `tunnel_route.go`：`tunnel`、`route`。
  - `sub.go`：`sub`、`sub-server`（提取 `runSubServer` 辅助函数，绑定 `SIGINT`/`SIGTERM` 与 `SIGHUP`）。
  - `core_uninstall.go`：`core`、`uninstall`（非 TTY 无 `--yes` 返回 `ExitUsage`）。
  - `state.go`：在既有基础上新增 `override edit`（非 TTY 返回 `ExitUsage`，TTY 下通过 `$EDITOR` 编辑临时 `0600` 文件并用 `parseStrictJSONObject` 校验后原子保存）。
  - `version.go` / `completion.go`：保持不变。

## 关键权衡

1. **零侵入并行协作**：不修改 `cmd/sing-box-aio/main.go`、`internal/service/service.go`、`internal/tui/**` 或任何底层领域包，避免与并行工位 `b3-tui-v2` 冲突。
2. **输出契约一致性**：所有查询与变更命令统一走 `writeOutput(cmd, opts, data, humanFn)`，`--json` 模式恒输出 `{"ok": true, "data": ...}` 或 `{"ok": false, "error": ...}`；`sub show` 5 种格式均支持人类可读原样输出与 `--json` 结构化包装。
3. **信号安全**：`sub-server` 在 `signal.NotifyContext` 监听 `SIGINT`/`SIGTERM` 同时以独立带缓冲 channel 监听 `SIGHUP`，收到 `SIGHUP` 调用 `srv.Reload()` 并仅记录错误至 stderr，保障热重载失败时不中断线上订阅服务。
4. **可测性**：通过 `Options.ServiceFactory` 注入基于 `t.TempDir()` 与 fake 依赖构建的 `*service.Service`，确保所有 CLI 单元测试 100% 离线、无副作用且可开启 `-race`。
