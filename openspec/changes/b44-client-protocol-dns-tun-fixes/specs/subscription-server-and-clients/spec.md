# subscription-server-and-clients Specification

## Purpose

补齐双端客户端 `NaiveProxy` 与 `ShadowTLS v3 + SS2022` 的 UDP over TCP v2 协商、`sing-box` 客户端 TUN 排除安全私网与组网网段，以及 `VLESS-HTTPUpgrade + ECH` 在存在内联 `ech.config` 时省略冗余 `query_server_name` 的契约。

## ADDED Requirements

### Requirement: 双端客户端 NaiveProxy 与 ShadowTLS v3 + SS2022 启用 UDP over TCP v2
`RenderClientSingBox` SHALL 为 `naive` 出站与 `shadowtls_ss2022` 的 `shadowsocks` 出站输出 `"udp_over_tcp": {"enabled": true, "version": 2}`；`RenderClientMihomo` SHALL 为 `shadowtls_ss2022` 的 `ss` 节点（`plugin: shadow-tls`）输出 `"udp-over-tcp": true` 与 `"udp-over-tcp-version": 2`。

#### Scenario: sing-box 与 Mihomo 双端节点均携带 UoT v2
- **WHEN** 启用 `naive` 与 `shadowtls_ss2022` 渲染客户端配置
- **THEN** `sing-box` 的 `naive` 与 `shadowtls_ss2022` `shadowsocks` 出站均 SHALL 包含 `udp_over_tcp: {enabled: true, version: 2}`
- **AND** `Mihomo` 的 `naive` 与 `shadowtls_ss2022` `ss` 节点均 SHALL 包含 `udp-over-tcp: true` 与 `udp-over-tcp-version: 2`

### Requirement: `sing-box` 客户端 TUN 排除安全私网与组网网段
`buildClientSingBoxInbounds` SHALL 为 `tun-in` 设置 `route_exclude_address`，覆盖避开 `172.19.0.0/16` 与 `198.18.0.0/15` 的安全 IPv4 私网/组网网段，并在 `client_ipv6` 启用时附加避开 `fc00::/18` 与 `fdfe:dcba:9876::1/126` 的安全 IPv6 链路本地与 Tailscale ULA 网段。

#### Scenario: `client_ipv6` 开关控制安全私网与组网网段排除且不与 TUN/FakeIP 冲突
- **WHEN** `client_ipv6` 为 `false`
- **THEN** `tun-in.route_exclude_address` SHALL 等于 `["10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/15", "172.18.0.0/16", "172.20.0.0/14", "172.24.0.0/13", "192.168.0.0/16"]`
- **WHEN** `client_ipv6` 为 `true`（或未设置）
- **THEN** `tun-in.route_exclude_address` SHALL 在上述 IPv4 集合后追加 `["fe80::/10", "fd7a:115c:a1e0::/48"]`
- **AND** 任一排除网段均 SHALL NOT 与 `172.19.0.1/30`、`198.18.0.0/15`、`fdfe:dcba:9876::1/126` 或 `fc00::/18` 重叠

### Requirement: `sing-box` 客户端 `VLESS-HTTPUpgrade + ECH` 仅在无内联配置时输出 `query_server_name`
`buildClientSingBoxNodeOutbounds` 渲染 `vless_httpupgrade_ech` 且 `ECHEnabled` 为 `true` 时，若已提供非空内联 `ECHConfig`，SHALL 仅输出 `ech.config` 而省略 `ech.query_server_name`；仅在未提供内联 `ECHConfig` 且 `sni != ""` 时输出 `ech.query_server_name`。

#### Scenario: 有无内联 `ech.config` 时正确切换 `query_server_name`
- **WHEN** `vless_httpupgrade_ech` 启用 ECH 且 `ECHConfig` 非空
- **THEN** `tls.ech` SHALL 包含 `enabled: true` 与 `config`，且 SHALL NOT 包含 `query_server_name`
- **WHEN** `vless_httpupgrade_ech` 启用 ECH 且 `ECHConfig` 为空、`sni` 非空
- **THEN** `tls.ech` SHALL 包含 `enabled: true` 与 `query_server_name: <sni>`，且 SHALL NOT 包含 `config`
