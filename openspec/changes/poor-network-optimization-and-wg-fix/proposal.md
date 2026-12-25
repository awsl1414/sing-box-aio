# Proposal: poor-network-optimization-and-wg-fix

## Why

基于真机实测（`sing-box 1.14.11` 与弱网/高丢包链路评估 `b8-poor-net-eval`），当前代码存在两类亟待落地的问题：

1. **实机捕获的 WireGuard / WARP 1.14.11 Schema 偏差**：真实 `sing-box 1.14.11 check` 会明确拒绝 `endpoints[].peers[].tag`（报 `unknown field`），并强制要求 `endpoints[].peers[].allowed_ips`（缺省报 `missing allowed ips for peer 0`）。既有规则文档与渲染器与实机行为不一致，会导致启用 WARP 或自定义 WireGuard 出口时配置校验失败。
2. **弱网/垃圾网络实测有效核心优化缺失**：去除伪优化与负优化后，实测真正提升连通率与稳定性的四项能力尚未落地：CDN 多优选地址展开、双栈独立节点分栈隔离与防误选编排（含客户端 IPv6 黑洞开关）、Hysteria-2 可选 Brutal 带宽控制，以及支持无环 `detour` 链式落地的通用外部出口。

## What Changes

- **WireGuard / WARP `sing-box 1.14.11` Schema 纠偏**：
  - 更新 `.rulesync/rules/singbox-schema.md` 并执行 `make sync`，明确 `endpoints[].peers[]` 必须输出 `allowed_ips` 且严禁输出 `peers[].tag`。
  - 修复 `internal/render/server.go` 的 `buildEndpoints`：WARP 与自定义外部 WireGuard 移除 `peers[].tag`，补齐 `peers[].allowed_ips`（外部 WG 支持通过 `options.allowed_ips` 自定义 CIDR 列表，默认 `["0.0.0.0/0", "::/0"]`；WARP 默认 `["0.0.0.0/0", "::/0"]`），并支持 `detour`。
  - 同步更新 `internal/render/server_test.go` 的递归合规断言。
- **Tier A #1 — CDN 多优选地址列表 `cdn_addresses`**：
  - `VMessWSConfig`、`VLESSHTTPUpgradeECHEntry`、`CloudflaredConfig` 新增 `cdn_addresses []string`（向后兼容旧 `cdn_address`），并在 `state.Validate` 中校验非空且不含空白字符。
  - Sing-box、Mihomo 与分享链接渲染支持多优选去重展开（多地址命名为 `<tag>-cdn-1`、`<tag>-cdn-2`...，单地址保持原 tag），并全部纳入策略组参与择优/故障切换。
- **Tier A #2 — 双栈独立节点输出 + 防误选编排 + `client_ipv6` 开关**：
  - `ServerConfig` 新增 `output_ip_mode`（`""`/`"v4"`/`"v6"`/`"both"`）与 `client_ipv6 *bool`（`nil` 等价 `true`）；直连协议（`VLESSRealityConfig`、`Hysteria2Config`、`AnyTLSConfig`、`TUICv5Config`、`ShadowTLSSS2022Config`）新增可选 `ip_mode`。
  - 双栈机器在 `both` 模式下输出 `-v4` 与 `-v6` 独立节点（单栈自动降级）；`sing-box` 所有 `urltest` 均配置 `idle_timeout: "30m"` 与 `tolerance: 150`，双栈场景生成隔离的 `Auto-v4` / `Auto-v6`（有 CDN 优选节点时追加 `Auto-CDN`），严禁生成不存在的 `"type": "fallback"` outbound。
  - `client_ipv6` 为 `false` 时，Sing-box TUN 仅配置 IPv4 `address`，DNS FakeIP 仅配置 `inet4_range`；Mihomo 输出 `ipv6: false` 与 `dns.ipv6: false`，且 `Fallback` 组严格将 v4/CDN 排在 v6 之前。
- **Tier B #4 — Hysteria-2 可选 Brutal 带宽参数**：
  - `Hysteria2Config` 新增 `up_mbps`、`down_mbps`（默认 `0` 维持 `bbr_profile`），校验非负且成对设置。
  - 两者均 `> 0` 时，Sing-box 服务端与客户端输出整数 `up_mbps`/`down_mbps`（服务端严禁设置 `ignore_client_bandwidth: true`），Mihomo 输出 `"up": "<N> Mbps"` / `"down": "<N> Mbps"`。
- **Tier B #5 — 精简版通用外部出口 + 无环 `detour` 链式落地**：
  - `ExternalOutbound` 新增 `detour` 字段，支持类型扩展至 `socks`、`http`、`wireguard`、`vless`、`hysteria2`、`anytls`、`shadowsocks`（保留禁止 `dns`）。
  - 严格校验各类型必填字段与 `detour` 目标存在性、禁止自引用与任意长度环路（DFS 判环）；删除出口时检查是否被其他出口 `detour` 引用。
  - `redact.go` 补全对 `uuid`、`obfs_password` 等选项键的脱敏覆盖。
  - `buildOutbounds` 与 `buildEndpoints` 按 `sing-box 1.14+` 零弃用规范渲染全部外部出口及 `detour`，过滤 `domain_strategy` 等弃用字段。

## Non-Goals

- 不修改 `go.mod`、`go.sum`、`internal/sys/**`、`internal/service/**`、`internal/cli/**`、`internal/tui/**`、`internal/cert/**`、`internal/core/**`、`internal/notify/**`、`internal/subserver/**`、`scripts/**`、`.github/**`、`docs/**`、`Makefile`。
- 不引入已被实测否定的伪优化/负优化特性，不输出任何不存在于 `sing-box 1.14` 的字段或 outbound 类型（如 `"type": "fallback"`）。
- 不执行 `make spec-archive` 或任何远端 Git 操作。
