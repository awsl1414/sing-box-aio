# subscription-server-and-clients Specification

## Purpose

补齐双端客户端 `NaiveProxy` 与 `ShadowTLS v3 + SS2022` 的 UDP over TCP v2 协商、`sing-box` 客户端 TUN 排除 Tailscale 网段，以及 `VLESS-HTTPUpgrade + ECH` 在存在内联 `ech.config` 时省略冗余 `query_server_name` 的契约。

## ADDED Requirements

### Requirement: 双端客户端 NaiveProxy 与 ShadowTLS v3 + SS2022 启用 UDP over TCP v2
`RenderClientSingBox` SHALL 为 `naive` 出站与 `shadowtls_ss2022` 的 `shadowsocks` 出站输出 `"udp_over_tcp": {"enabled": true, "version": 2}`；`RenderClientMihomo` SHALL 为 `shadowtls_ss2022` 的 `ss` 节点（`plugin: shadow-tls`）输出 `"udp-over-tcp": true` 与 `"udp-over-tcp-version": 2`。

#### Scenario: sing-box 与 Mihomo 双端节点均携带 UoT v2
- **WHEN** 启用 `naive` 与 `shadowtls_ss2022` 渲染客户端配置
- **THEN** `sing-box` 的 `naive` 与 `shadowtls_ss2022` `shadowsocks` 出站均 SHALL 包含 `udp_over_tcp: {enabled: true, version: 2}`
- **AND** `Mihomo` 的 `naive` 与 `shadowtls_ss2022` `ss` 节点均 SHALL 包含 `udp-over-tcp: true` 与 `udp-over-tcp-version: 2`

### Requirement: `sing-box` 客户端 TUN 排除 Tailscale 网段
`buildClientSingBoxInbounds` SHALL 为 `tun-in` 设置 `route_exclude_address`，固定包含 `"100.64.0.0/10"`，并在 `client_ipv6` 启用时同时包含 `"fd7a:115c:a1e0::/48"`。

#### Scenario: `client_ipv6` 开关控制 Tailscale IPv6 网段排除
- **WHEN** `client_ipv6` 为 `true`（或未设置）
- **THEN** `tun-in.route_exclude_address` SHALL 等于 `["100.64.0.0/10", "fd7a:115c:a1e0::/48"]`
- **WHEN** `client_ipv6` 为 `false`
- **THEN** `tun-in.route_exclude_address` SHALL 等于 `["100.64.0.0/10"]`

### Requirement: `sing-box` 客户端 `VLESS-HTTPUpgrade + ECH` 仅在无内联配置时输出 `query_server_name`
`buildClientSingBoxNodeOutbounds` 渲染 `vless_httpupgrade_ech` 且 `ECHEnabled` 为 `true` 时，若已提供非空内联 `ECHConfig`，SHALL 仅输出 `ech.config` 而省略 `ech.query_server_name`；仅在未提供内联 `ECHConfig` 且 `sni != ""` 时输出 `ech.query_server_name`。

#### Scenario: 有无内联 `ech.config` 时正确切换 `query_server_name`
- **WHEN** `vless_httpupgrade_ech` 启用 ECH 且 `ECHConfig` 非空
- **THEN** `tls.ech` SHALL 包含 `enabled: true` 与 `config`，且 SHALL NOT 包含 `query_server_name`
- **WHEN** `vless_httpupgrade_ech` 启用 ECH 且 `ECHConfig` 为空、`sni` 非空
- **THEN** `tls.ech` SHALL 包含 `enabled: true` 与 `query_server_name: <sni>`，且 SHALL NOT 包含 `config`
