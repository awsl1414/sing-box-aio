# Proposal: port-allocation-and-feature-wiring

## Why

Batch 7A 已完成底层公网归属地探测、纯 IPv6 NAT64 DNS 适配、自定义外部 WireGuard 顶层 `endpoints` 渲染与 GitLab REST API v4 Raw 订阅直链构造。当前仍缺最后两块产品闭环：

1. **模块 5**：端口变更与协议启用时缺少宿主机实时 TCP/UDP 占用探测、一键随机空闲端口分配（含 Cloudflare CDN 标准端口优先池）以及 CDN 协议非标准端口提示。
2. **CLI / TUI 全量接线**：Batch 7A 新增的公网归属地、NAT64、外接 WireGuard 出口与 GitLab 推送直链/二维码尚未打通至 `internal/service`、`internal/cli` 与 `internal/tui`，需要补齐并维持 CLI 与 TUI 100% 功能对等。

## What Changes

- **服务编排层（`internal/service`）**：
  - `Deps` 新增可注入 `PortAvailable func(network string, port int) bool`，默认使用 `net.Listen("tcp", ...)` 与 `net.ListenPacket("udp", ...)` 实测宿主机占用。
  - `PortSet` / `PortSetWithOptions` 与 `ProtoEnable` / `ProtoEnableWithOptions`（及 `ProtoSet` / `ProtoSetExtended` 改端口路径）执行 `state.json` 同传输层冲突检查与宿主机实时 TCP/UDP 占用检查（放行已启用协议自身当前端口），冲突返回 `ValidationError("port_in_use", ...)`，支持 `Force` 显式跳过宿主机占用检测。
  - 新增 `AllocateRandomPort(ctx, proto, preferCDN)` 与 `PortSetRandom(ctx, proto, preferCDN)`，支持安全高位区间（`10000..60000`）随机分配与 Cloudflare CDN 标准 TLS/HTTP 端口优先分配；针对 `vmess_ws`（配置 CDN 时）与 `vless_httpupgrade_ech` 非标准端口返回非阻断 `Warning`。
  - `Init` 开启 `DetectGeo: true` 持久化公网归属地字段，并在纯 IPv6 或显式指定 `--nat64-dns` 时启用 NAT64 DNS64；新增 `NAT64DNS` 与 `DisableNAT64` 选项。
  - `StatusReport` 暴露 `geo_country`、`geo_region`、`geo_asn`、`geo_org`、`nat64_enabled`、`nat64_dns`；新增 `SetNAT64(ctx, enabled, dns)` 原子生效。
  - 保留 `SubGitLabPush` 签名向后兼容，新增 `SubGitLabPushWithOptions(ctx, GitLabPushOptions)` 与 `BuildGitLabLinks(ctx, paths, withToken, showQR)`：默认不嵌入明文 token，仅在 `WithToken=true` 时调用 `notify.BuildGitLabRawURL(..., true)` 附带鉴权参数，`ShowQR=true` 时生成终端二维码。
- **CLI（`internal/cli`）**：
  - `port set <proto> [port]` 新增 `--random`、`--cdn-port`、`--force`；`proto enable <name>` 新增 `--random-port`、`--cdn-port`、`--force`。
  - `init` 新增 `--nat64-dns` 与 `--disable-nat64`；`status` 展示归属地与 NAT64 状态；新增 `route nat64 set --enable|--disable [--dns <addr>]`。
  - `route outbound add` 支持 `--type wireguard` 及 `--private-key`、`--peer-public-key`、`--local-address`、`--preshared-key`、`--mtu`、`--reserved`。
  - `sub gitlab push` 新增 `--with-token` 与 `--qr`。
- **TUI（`internal/tui`）**：
  - 仪表盘展示公网归属地与 NAT64 状态；协议视图支持 `R` 一键随机空闲端口并展示 CDN 端口警告。
  - 分流视图支持 `N` 配置 NAT64 开关与 DNS64 地址，外部出口表单恢复 `wireguard` 并引导录入完整参数。
  - 订阅视图展示 GitLab 推送后 Raw 直链，支持 `v` 切换显式鉴权 token 与 `Q` 切换终端二维码展示。

## Non-Goals (Out of Scope)

- 不修改 `go.mod`、`go.sum`、`internal/state`、`internal/sys`、`internal/routing`、`internal/render`、`internal/notify`、`internal/cert`、`internal/core`、`internal/protocol`、`internal/subserver`、`scripts`、`.github`、`.rulesync`、`docs` 或 `Makefile`。
- 不执行 `make spec-archive` 或任何远端 Git 操作。
