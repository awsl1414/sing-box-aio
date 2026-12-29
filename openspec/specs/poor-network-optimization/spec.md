# poor-network-optimization Specification

## Purpose

定义 `sing-box-aio` 在 `sing-box 1.14.11` 实测 WireGuard/WARP Schema 合规修复、CDN 多优选地址展开、双栈独立节点与防误选策略编排、客户端 IPv6 黑洞防护开关、Hysteria-2 可选 Brutal 带宽参数，以及支持无环 `detour` 链式落地的通用外部出口等方面的状态模型、校验与双端渲染契约，确保零弃用警告与向后兼容。

## Requirements

### Requirement: WireGuard 1.14.11 peer schema compliance
The server renderer SHALL render `endpoints` of type `wireguard` (both WARP and custom external WireGuard outbounds) with non-empty `peers[].allowed_ips` and SHALL NOT emit `peers[].tag`, matching real `sing-box 1.14.11 check` validation.

#### Scenario: WARP endpoint uses allowed_ips without peers.tag
- **WHEN** `routing.warp.enabled` is true with valid credentials
- **THEN** the rendered `warp` endpoint peer SHALL include `allowed_ips: ["0.0.0.0/0", "::/0"]` and SHALL omit `tag`.

#### Scenario: Custom external WireGuard supports custom allowed_ips and detour
- **WHEN** a `wireguard` entry in `routing.external_outbounds` specifies optional `options.allowed_ips` CIDRs and optional `detour`
- **THEN** the rendered endpoint peer SHALL use those normalized CIDRs (defaulting to `["0.0.0.0/0", "::/0"]` when omitted), SHALL omit `peers[].tag`, and SHALL set `endpoint.detour` when `detour` is non-empty.

### Requirement: CDN multi-address expansion
`VMessWSConfig`, `VLESSHTTPUpgradeECHEntry`, and `CloudflaredConfig` SHALL accept an optional `cdn_addresses` list and fall back to `cdn_host` when `cdn_addresses` is empty (no legacy `cdn_address` field).

#### Scenario: Validation rejects empty or whitespace-containing CDN addresses
- **WHEN** `cdn_addresses` contains an empty entry or an entry with whitespace characters
- **THEN** `state.Validate()` SHALL return a validation error.

#### Scenario: Multiple unique CDN addresses expand into separate nodes
- **WHEN** `cdn_addresses` contains multiple distinct entries (deduplicated preserving order)
- **THEN** Sing-box, Mihomo, and share-link renderers SHALL emit independent nodes named `<tag>-cdn-1`, `<tag>-cdn-2`, etc., and include all expanded nodes in proxy selection groups.
- **WHEN** `cdn_addresses` resolves to a single address or falls back to `cdn_host`
- **THEN** the renderer SHALL preserve the original `<tag>` without a `-cdn-N` suffix.

### Requirement: Dual-stack output split, anti-misselection groups, and client IPv6 switch
The system SHALL support `server.output_ip_mode` (`"auto"`, `"v4"`, `"v6"`, `"both"`), per-protocol `ip_mode` (`""`, `"v4"`, `"v6"`, `"both"`), and tri-state string `server.client_ipv6` (`"auto"`, `"true"`, `"false"`, with `""` normalized to `"auto"`) across Sing-box and Mihomo client rendering.

#### Scenario: Invalid output_ip_mode or protocol ip_mode is rejected
- **WHEN** `server.output_ip_mode` is set to a value outside `"auto"`, `"v4"`, `"v6"`, `"both"` (including `""`), `server.client_ipv6` is set to a value outside `""`, `"auto"`, `"true"`, `"false"`, or any direct protocol `ip_mode` is set to a value outside `""`, `"v4"`, `"v6"`, `"both"`
- **THEN** `state.Validate()` SHALL reject the configuration.

#### Scenario: Dual-stack both mode isolates IPv4 and IPv6 auto groups without fallback outbound
- **WHEN** the server has both IPv4 and IPv6 addresses and effective mode is `"both"`
- **THEN** direct protocols SHALL render `<tag>-v4` and `<tag>-v6` nodes (degrading automatically on single-stack servers).
- **THEN** Sing-box SHALL NOT emit any `"type": "fallback"` outbound, SHALL set `idle_timeout: "30m"` on all `urltest` outbounds, SHALL set `tolerance: 50` (`interval: "3m"`) on `⚡ 自动选择*` and `🛡️ 稳定 TCP`, `tolerance: 150` (`interval: "5m"`) on `☁️ CDN 优选`, and `tolerance: 500` (`interval: "5m"`) on `🚄 高速吞吐` (direct UDP/QUIC nodes only), and SHALL create separate `⚡ 自动选择 (IPv4)` and `⚡ 自动选择 (IPv6)` `urltest` groups (plus `☁️ CDN 优选` when CDN preferred nodes are present) listed before individual nodes in the main `🚀 节点选择` selector.
- **THEN** when both direct TCP and direct UDP/QUIC protocols are enabled, `🛡️ 稳定 TCP` and `🚄 高速吞吐` SHALL be generated on demand without duplicating per IPv4/IPv6; Mihomo SHALL render `🚄 高速吞吐` as `type: fallback` (`interval: 300`) ordered `Hysteria2` → `TUIC-v5` → `Naive(QUIC)` with `🛡️ 稳定 TCP` appended for UDP-blocked failover.
- **THEN** Mihomo `🔄 故障转移` group SHALL place IPv4 and CDN nodes strictly before IPv6 nodes.

#### Scenario: Client IPv6 switch disables client IPv6 dataplane
- **WHEN** `server.client_ipv6` is explicitly set to `"false"` (or resolves to `false` in `auto` mode)
- **THEN** Sing-box TUN inbound SHALL only include the IPv4 address (`172.19.0.1/30`), FakeIP DNS server SHALL omit `inet6_range`, and DNS fakeip rule SHALL match `A` queries only.
- **THEN** Mihomo SHALL emit `ipv6: false` and `dns.ipv6: false`, and when the active rules include `RULE-SET,cnip` targeting `DIRECT`, Mihomo SHALL place `AND,((NOT,((DOMAIN-REGEX,.))),(IP-CIDR6,2000::/3,no-resolve),(RULE-SET,cnip)),REJECT` immediately before `RULE-SET,cnip,🎯 国内直连` so raw domestic IPv6 traffic fails fast to IPv4 even if a Clash GUI client forces global `ipv6: true`, while omitting that guard rule when `client_ipv6` resolves to `true` or `cnip` is absent.

### Requirement: Hysteria-2 optional Brutal bandwidth parameters
`Hysteria2Config` SHALL support optional `up_mbps` and `down_mbps` integers (default `0` preserving existing `bbr_profile` behavior).

#### Scenario: Half-configured or negative Brutal bandwidth is rejected
- **WHEN** either `up_mbps` or `down_mbps` is negative, or only one of them is greater than zero
- **THEN** `state.Validate()` and protocol validation SHALL return a validation error.

#### Scenario: Positive Brutal bandwidth renders client perspective on clients and swaps on server
- **WHEN** `up_mbps > 0` and `down_mbps > 0` (representing client upload and download perspective)
- **THEN** Sing-box client SHALL emit `up_mbps = state.up_mbps` and `down_mbps = state.down_mbps`, Mihomo client SHALL emit `up: "<state.up_mbps> Mbps"` and `down: "<state.down_mbps> Mbps"`, and Sing-box server inbound SHALL swap them (`up_mbps = state.down_mbps`, `down_mbps = state.up_mbps`) without setting `ignore_client_bandwidth: true`.
- **WHEN** both `up_mbps` and `down_mbps` are `0`
- **THEN** existing `bbr_profile` rendering SHALL remain unchanged.

### Requirement: Generalized external outbounds with acyclic detour chains
`ExternalOutbound` SHALL support `socks`, `http`, `wireguard`, `vless`, `hysteria2`, `anytls`, and `shadowsocks` with an optional `detour` field validated against missing targets, self-references, and cycles of any length.

#### Scenario: Type-specific required fields and detour graph invariants are enforced
- **WHEN** an external outbound is `vless` without `uuid`, `hysteria2`/`anytls` without `password`, or `shadowsocks` without `method`/`password`
- **THEN** validation SHALL fail.
- **WHEN** `detour` references an undefined tag, a disabled `warp`, itself, or forms a cycle of length >= 2
- **THEN** `state.Validate()` and `routing.AddExternalOutbound` SHALL reject the configuration.
- **WHEN** `routing.DeleteExternalOutbound` targets a tag still referenced by another outbound's `detour`
- **THEN** deletion SHALL be rejected.

#### Scenario: Sensitive option keys are redacted and deprecated keys omitted
- **WHEN** `state.RedactedCopy()` executes on a state containing external outbound `options`
- **THEN** `uuid`, `password`, `private_key`, `preshared_key`, `pre_shared_key`, `obfs_password`, `secret`, and `token` SHALL be masked while non-secret fields remain intact.
- **WHEN** `RenderServerConfig` builds external outbounds
- **THEN** `wireguard` SHALL remain in top-level `endpoints`, all other supported types SHALL render in `outbounds` with compliant `sing-box 1.14+` fields and optional `detour`, and deprecated keys such as `domain_strategy` MUST be rejected at validation time (never silently stripped during rendering).
