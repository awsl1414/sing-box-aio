# Proposal: explicit-init-port-conflict

## Why

当前 `Service.Init` 在默认 `VLESSPort == 0` 且 443 端口被宿主机占用时，会**静默**把 `vless_reality` 端口改写为 `14443` 及以上空闲端口，且对 `hysteria2`、`anytls` 与 `sub-server` 缺乏初始化前的统一端口冲突检测与内部互撞拦截。这种不透明的静默回退违反项目「禁止不透明静默默认行为、遇冲突必须告知现状并交由用户明确选择」的第一性原理，也容易让新手或运维人员在不知情的情况下看到与预期不一致的监听端口。

## What Changes

- **服务层（`internal/service`）**：
  - 扩展 `InitOptions`，新增 `HY2Port int`、`AnyTLSPort int` 以及显式授权开关 `AutoResolvePorts bool`（默认 `false`）。
  - 新增结构化冲突类型 `InitPortConflict` 与 `InitPortConflictError`（实现 `Error() string`），清晰表达冲突目标、中文名称、传输层协议、冲突端口、实测空闲的建议端口与冲突原因（`host_in_use` / `internal_conflict`）。
  - 新增只读预检方法 `Service.CheckInitPorts(ctx, opts)`，在写入 `state.json` 或安装/启动任何服务前统一校验 `vless_reality` (tcp)、`hysteria2` (udp)、`anytls` (tcp) 与 `sub-server` (tcp，未禁用时) 的端口合法性、内部同传输层互撞与宿主机实时占用，并为每个冲突项计算不与宿主机及本批其他端口冲突的 `SuggestedPort`。
  - 移除 `Service.Init` 中静默回退 `443 -> 14443` 的默认行为：存在端口冲突且 `AutoResolvePorts == false` 时，直接返回 `app.ValidationError("port_in_use", ..., &InitPortConflictError{Conflicts: conflicts})`，**严禁**修改端口、落盘 `state.json` 或安装/启动服务。
  - 仅当 `AutoResolvePorts == true`（用户显式授权）时，才将各冲突项切换为 `SuggestedPort` 继续初始化，并在 `InitResult.Warnings` 中逐条记录端口调整明细。
- **CLI 层（`internal/cli`）**：
  - 为 `sbaio init` 补齐 `--hy2-port`、`--anytls-port`、`--auto-ports` 标志，并更新 `--vless-port` 与 `--sub-port` 说明文案（对齐真实默认端口 `443` / `18443` / `28443` / `39481`）。
  - 遇 `port_in_use` 且底层携带 `*service.InitPortConflictError` 时，人类可读模式输出中文冲突列表与可直接复制执行的两套方案（手动 `--*-port` 或显式 `--auto-ports`）；`--json` 模式维持合法 JSON 错误信封（`code: "port_in_use"`，退出码 `3`）并在 `message` 中包含完整冲突详情与解决命令。
- **TUI 层（`internal/tui`）**：
  - 彻底清理欢迎页、部署进度与成功卡片中「静默自动避让」文案；成功卡片仅在用户显式授权改端口且 `Warnings` 存在时客观展示实际端口变更提醒。
  - 在「自定义参数部署」第 2 步高级选项中补充 `VLESS-Reality 端口`、`Hysteria2 端口`、`AnyTLS 端口` 输入项（留空使用真实默认端口 `443` / `18443` / `28443`），与 `订阅服务端口`（`39481`）统一复用 `validateOptionalPort`。
  - 当 `runInitCmd` 遇到 `*service.InitPortConflictError` 时，自动弹出统一可点击动作菜单（`openActionMenu`），提供「使用建议空闲端口并继续部署」「手动指定端口（打开预填表单）」「取消部署」三条完整闭环路径（鼠标与键盘均可用）。
  - 同步更新 `internal/tui/help.go` 中初始化与端口冲突说明。

## Capabilities

### New Capabilities

- `explicit-init-port-conflict`: 初始化阶段全端口前置冲突检测、显式冲突错误契约、CLI 可复制修复方案与 TUI 交互式决策闭环（替代原静默 443 回退行为）。

## Impact

- 受影响代码：`internal/service/service.go`、`internal/service/ports.go`、`internal/cli/init_status.go`、`internal/tui/view_dashboard.go`、`internal/tui/model.go`、`internal/tui/help.go` 及对应单元测试。
- 不改变 `internal/state/defaults.go` 中既有默认端口（`vless_reality=443/tcp`、`hysteria2=18443/udp`、`anytls=28443/tcp`、`sub-server=39481/tcp`）。
- 破坏性行为变更（符合产品第一性原理）：`Service.Init` 与 `sbaio init` 在默认 `AutoResolvePorts=false` / 未传 `--auto-ports` 时遇到端口冲突将显式失败并提示用户决策，而非静默改端口。
