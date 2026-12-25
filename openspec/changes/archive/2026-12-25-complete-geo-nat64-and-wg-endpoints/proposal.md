# Proposal: complete-geo-nat64-and-wg-endpoints

## Why

根据 `docs/FEATURE_TREE.md` 的模块 1 与模块 7 规划，`sing-box-aio` 需要补齐以下两项精细能力，且必须保持 100% 纯 Go 标准库实现并严格遵循 `sing-box >= 1.14` 零弃用规范：

1. **模块 1**：公网归属地（国家/地区/ASN/组织）探测，以及纯 IPv6 环境自动 NAT64 DNS 适配（支持自定义 DNS64 地址）。
2. **模块 7**：自定义外部 `wireguard` 出口支持，严格渲染到 `sing-box 1.14+` 顶层 `endpoints`（`type: "wireguard"` + `peers.tag`），禁止写入已废弃的 `outbounds` 或使用 `peers.allowed_ips`。

## What Changes

- **状态模型（`internal/state`）**：
  - `ServerConfig` 新增可选字段（均带 `omitempty` 保证向后兼容）：`geo_country`、`geo_region`、`geo_asn`、`geo_org`、`nat64_enabled`、`nat64_dns`。
  - `validate.go` 新增 `NAT64DNS` IP/主机名校验，放行 `ExternalOutbound.Type == "wireguard"` 并提供 `ValidateExternalOutboundWireGuard` 严格校验 `server`、`server_port`、`private_key`、`peer_public_key` 与 `local_address`（至少一条合法 CIDR）；仍拒绝 `dns` 及未知出口类型。
  - `redact.go` 在 `RedactedCopy` 中对 `ExternalOutbound.Options` 内的敏感键（`private_key`、`preshared_key`、`pre_shared_key`、`secret`、`password`、`token`）执行脱敏替换。
- **环境探测（`internal/sys/probe.go`）**：
  - 新增 `GeoInfo` 结构体、常量 `DefaultNAT64DNS = "2a00:1098:2b::1"` 与 `IsIPv6Only(ipv4, ipv6 string) bool`。
  - 新增 `DetectPublicGeo(ctx, opts)`，支持多源 JSON 探测（`ipinfo.io` / `ipapi.co`）、自定义 `GeoEndpoints` / `HTTPClient` 注入（便于 100% 离线测试）、5 秒超时与优雅失败。
  - `HostInfo` 新增 `Geo`、`IPv6Only`，`ProbeOptions` 新增 `GeoEndpoints`、`DetectGeo`（仅在显式开启时执行归属地网络查询，不破坏现有离线测试）。
- **分流与渲染（`internal/routing/rules.go` & `internal/render/server.go`）**：
  - `AddExternalOutbound` 放行 `socks`、`http`、`wireguard`，并复用 `state.ValidateExternalOutboundWireGuard`。
  - 服务端渲染支持纯 IPv6 NAT64：当 `nat64_enabled` 为 `true` 或探测结果为纯 IPv6（`ipv4 == "" && ipv6 != ""`）时，在顶层新版 `dns.servers` 中注入 `{"type": "udp", "tag": "dns-nat64", "server": <nat64_dns>}` 并作为 `dns.final` 与 `route.default_domain_resolver.server` 兜底。
  - 服务端 `buildEndpoints` 将所有 `type == "wireguard"` 的外部出口渲染为顶层 `endpoints`（使用 `peers.tag`，不含 `peers.allowed_ips`），`buildOutbounds` 跳过 `type == "wireguard"`；`server_rules` 与 `custom_rules` 可直接按 `tag` 命中该 endpoint。
- **单元测试**：补充 `state`、`sys`、`routing`、`render` 四个包的新增能力与边界/合规回归测试。

## Non-Goals (Out of Scope)

- 不修改 `go.mod` / `go.sum`，不引入任何外部依赖。
- 不修改 `internal/notify/`、`internal/service/`、`internal/cli/`、`internal/tui/`、`.github/`、`.rulesync/`、`docs/` 或 `Makefile`。
- 不在本变更中新增 CLI/TUI 交互命令或归档此变更（不执行 `make spec-archive`）。
