# Design: cli-ux-unification

## 设计原则

1. **零破坏向后兼容**：所有改动严格限定在 `internal/cli/**` 与人类可读输出层；`--json` 信封结构、退出码、`state.json` schema 与已有 flag 默认值全部原样保留。
2. **不越界修改底层包**：`init` 完成后直接只读调用 `state.NewStore(statePath).Load()` 获取真实落盘协议端口，并调用既有 `service.ResolveSubscriptionURL(st)` 构造订阅地址，不修改 `internal/service` 或 `internal/state`。
3. **术语统一与易读优先**：引入小型纯函数（`boolEnabledLabel`、`boolRunningLabel`、`boolAvailableLabel`、`protocolFriendlyName`、`normalizeSubFormat`、`errorHint`）集中在 `internal/cli/` 内部复用，确保 CLI 人类文案与 TUI 术语对齐且易于维护。

## 关键实现点

- **`internal/cli/init_status.go`**：
  - `init` 人类输出增加服务器公网 IP 展示、醒目 `Warnings` 区域（对 443/端口占用避让附加「不影响宿主机既有网站」说明）、协议中文友好名 + 端口列表、通用订阅链接以及 3 行「下一步」指引。
  - `status` 人类输出将 `active=`/`enabled=`/`available=`/`true`/`false` 替换为中文状态词；表格中 `STATUS` 列使用等宽 3 汉字词（`已启用`/`已禁用`），保持 `tabwriter` 对齐。
  - `init` 帮助与 flag 描述统一改为清晰正向中文表述。
- **`internal/cli/root.go`**：
  - 更新无参 TTY 无 `RunTUI` 时的提示，移除 `M5` 过时字样。
  - 新增 `errorHint(code string) string`，在非 `--json` 模式下向 `stderr` 追加温和下一步操作提示。
- **`internal/cli/proto_port.go`**：
  - `proto list` 状态列改用 `boolEnabledLabel(p.Enabled)`。
  - `proto enable` 增加 `--random` flag，与 `--random-port` 做逻辑或合并，保持两者完全等价。
  - `port hop del` 增加 `Aliases: []string{"rm", "delete"}`。
- **`internal/cli/cert.go` & `internal/cli/tunnel_route.go`**：
  - `cert rm` 增加 `Aliases: []string{"del", "delete", "remove"}`。
  - `cert provider del`、`route server-rule del`、`route custom-rule del`、`route outbound del` 增加 `Aliases: []string{"rm", "delete"}`。
  - `route nat64` 帮助文案调整为正向、易理解的中文表述（如「管理纯 IPv6 兼容模式（NAT64 / DNS64）」）。
- **`internal/cli/sub.go`**：
  - `sub show --format` 经 `normalizeSubFormat` 归一化：`sing-box`/`singbox` → `sbox`，`clash` → `mihomo`，`--json` 输出中的 `format` 维持规范名。
- **`internal/cli/state.go`**：
  - `state export` 在 `!redact && !opts.JSON` 时向 `cmd.ErrOrStderr()` 输出一行明文安全提醒，不影响 `stdout` 导出内容与既有脚本。
- **`internal/cli/core_uninstall.go`**：
  - `core api dashboard` 人类输出将 `enabled=%v dashboard=%v` 改为中文状态词，保持 `--json` 与 URL 输出不变。

## 权衡说明

- `state export` 默认值保持 `redact=false`（不改默认为 `true`），以免破坏自动化备份脚本与既有测试；改以非侵入式 `stderr` 提醒提示风险。
- `protocolFriendlyName` 保持简洁并保留原始协议 ID（例如 `vless_reality`）以便对照命令参数，既适合新手理解也不损失可操作性。
