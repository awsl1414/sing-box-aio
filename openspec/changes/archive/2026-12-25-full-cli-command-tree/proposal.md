# Proposal: full-cli-command-tree

## Why

Batch 2 已合入 `dev`（`9cdf36d`），`internal/service` 编排层、`internal/render` 双端订阅渲染器与 `internal/subserver` 独立常驻订阅服务均已就绪，但当前 CLI 仅注册了 `version`、`completion` 与基础 `state` 子命令，尚缺乏 `docs/ARCHITECTURE.md` §4 定义的全量一等公民 Cobra CLI 子命令树、`sub-server` 守护入口以及 `internal/service` 到 `render`/`subserver` 的默认装配桥接。

## What Changes

- 新增 `internal/service/sub_bridge.go` 与单元测试：
  - `DefaultSubscriptionRenderer{}` 实现 `service.SubscriptionRenderer` 接口（桥接 `render.RenderClientSingBox`、`render.RenderClientMihomo`、`render.RenderShareLinks`、`render.RenderBase64Subscription`）。
  - `NewWiredService(statePath)` 自动装配默认渲染器与订阅服务重载触发器，使 `SubGitLabPush` 与 `SubTelegramPush` 开箱即用。
  - `SubServerSetTLSWithCertRef` 支持设置 `tls_mode: cert_ref` 的 `cert_ref` 字段并做引用校验。
  - `ProtoSetExtended` 与 `ProtoResetAll` 补充 8 协议全参数（含 `uuid`、`password`、`username`、`stls-password`、`ss-password`）及全量凭据重置能力，不改动既有 `service.go`。
- 完整装配 `internal/cli/` 全部 13 组一等公民子命令（加 `version`/`completion` 共 14 个一级命令）：
  - `init`、`status`
  - `proto`（`list`/`enable`/`disable`/`set`/`reset-uuid`）
  - `port`（`set`/`hop add|del|list`）
  - `cert`（`list`/`inspect`/`self-sign`/`provider add|del|list`/`import local|http|webdav|s3`/`sync`/`reload`/`schedule set|disable`/`bind`/`rm`）
  - `tunnel`（`cloudflared set|enable|disable`）
  - `route`（`preset`/`ruleset`/`server-rule`/`custom-rule`/`client-opt`/`warp`/`outbound`/`ip-strategy`）
  - `sub`（`show` 含 `uri`/`sbox`/`mihomo`/`base64`/`qr` 5 种格式、`server`/`gitlab`/`telegram`）
  - `sub-server`（独立常驻守护入口，`SIGINT`/`SIGTERM` 优雅关闭、`SIGHUP` 热重载）
  - `core`（`install`/`upgrade`/`start`/`stop`/`restart`/`reload`/`check`/`logs`/`api`）
  - `state`（保留 `show`/`export`/`import`/`override show|set|clear`，补齐 `override edit`）
  - `uninstall`（无 `--yes` 且非 TTY 时拒绝执行危险操作保护）
  - `version`、`completion bash|zsh|fish`（保持已有行为与兼容）
- `cli.Options` 保持向后兼容（绝不破坏已有字段与 `RunTUI` 钩子），仅新增可选 `ServiceFactory func(statePath string) *service.Service` 供单元测试注入隔离服务。
- 新增 `internal/cli/*_test.go` 全面覆盖全部子命令的参数校验、人类可读输出、`--json` 统一信封、稳定退出码、`sub show` 5 种格式、`uninstall` 安全拦截与 `sub-server` 优雅退出。

### Non-Goals (Out of Scope)

- 不修改 `go.mod`、`go.sum`、`cmd/sing-box-aio/main.go`、`internal/tui/**` 及任何既有领域层包。
- 不修改 `internal/service/service.go`、`apply.go`、`uninstall.go` 已有逻辑。
- 不实现 Bubble Tea v2 TUI 界面（由并行工位 `b3-tui-v2` 负责）。
- 不执行 `make spec-archive`。
