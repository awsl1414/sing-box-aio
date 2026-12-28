# subscription-server-and-clients Specification

## Purpose

定义 `sing-box-aio` 的 M3 双端客户端订阅渲染器（`internal/render`）、独立 HTTP/TLS 订阅守护服务（`internal/subserver`）以及 `SubServerConfig.CertRef` 状态与证书绑定契约，确保生成的 Sing-box 客户端配置满足 `>= 1.14` 零弃用规范、Mihomo 配置全量采用 `.mrs` 二进制规则集，并安全地提供自适应订阅协商与自托管规则集分发。

## Requirements

### Requirement: Sub-server cert_ref state contract and managed certificate binding
The `state.SubServerConfig` struct SHALL include `cert_ref`, `state.Validate` SHALL require a non-empty `cert_ref` when `sub-server` is enabled with `tls_mode == "cert_ref"`, and `cert.Manager` SHALL support binding `sub-server` to either `self_signed` or a `managed` certificate tag while tracking it in `BoundTargets` and active-use removal checks.

#### Scenario: State validation enforces cert_ref when tls_mode is cert_ref
- **WHEN** `subscription.server.enabled` is `true`, `tls_mode` is `"cert_ref"`, and `cert_ref` is empty
- **THEN** `State.Validate()` SHALL return `ErrValidation` mentioning `cert_ref`.
- **WHEN** `tls_mode` is `"cert_ref"` and `cert_ref` is set to a non-empty tag
- **THEN** `State.Validate()` SHALL succeed.

#### Scenario: cert.Manager binds sub-server to managed certificate
- **WHEN** calling `mgr.Bind(st, "sub-server", "managed-tag")` where `"managed-tag"` exists in `certificates.managed`
- **THEN** `st.Subscription.Server.TLSMode` SHALL be set to `"cert_ref"`, `st.Subscription.Server.CertRef` SHALL be set to `"managed-tag"`, `BoundTargets(st, "managed-tag")` SHALL include `"sub-server"`, and removing `"managed-tag"` while `sub-server` is enabled without `force` SHALL fail with `cert_in_use`.

### Requirement: Sing-box 1.14+ zero-deprecation client configuration rendering
`RenderClientSingBox(st, opts)` SHALL render a valid, zero-deprecation `sing-box >= 1.14` JSON client configuration declaring top-level `$schema` and covering all enabled compatible protocols and optional `cloudflared` tunnel nodes.

#### Scenario: All supported protocols and TLS certificate pinning render correctly
- **WHEN** rendering with any combination of the 8 protocols (`vless_reality`, `hysteria2` with `gecko`/`server_ports`/`hop_interval`/`hop_interval_max`/`bbr_profile`, `anytls`, `tuic_v5`, `vmess_ws` with CDN overrides, `naive`, `shadowtls_ss2022`, `vless_httpupgrade_ech`) and `cloudflared`
- **THEN** corresponding outbounds SHALL be emitted, self-signed or managed-cert direct non-CDN nodes (excluding `naive` and CDN/Cloudflared nodes) with a known SPKI fingerprint SHALL use `tls.certificate_public_key_sha256` (standard Base64 SPKI DER SHA-256 string array) instead of defaulting to `insecure: true`, CDN nodes SHALL omit origin certificate pinning and fall back to `cdn_host` when `cdn_addresses` is empty, `hysteria2` `up_mbps`/`down_mbps` SHALL use client perspective (emitted unchanged on clients and swapped on server inbound), and `hysteria2` port ranges SHALL be normalized with colons (`:`) in sing-box JSON (and hyphens `-` in Mihomo YAML and share URIs) without setting conflicting `server_port`.

#### Scenario: Modern TUN, DNS, HTTP client, ruleset, and cache_file compliance
- **WHEN** inspecting any rendered Sing-box client configuration
- **THEN** `inbounds` SHALL contain a `tun` inbound omitting `stack` and a local `mixed` inbound; `dns` SHALL use object-format servers (`local`, `https`, `fakeip`), `fakeip-filter`, `evaluate` + `match_response` (including `match_response: "eval-local"` + `ip_is_private: true` -> `respond` to bypass LAN/split-horizon domains), `CustomRule.Domains` routed before `eval-local`, and `predefined` `NOERROR` blocking for non-private `AAAA` queries when `client_ipv6` resolves to `false`, plus `optimistic: true`; top-level `http_clients`, `route.default_http_client`, and `route.default_domain_resolver` (with `strategy: "ipv4_only"` when `client_ipv6` resolves to `false`) SHALL be configured; `route.rules` SHALL start with `action: "sniff"`, scope any pre-`cnip` `action: "resolve"` rule strictly to `inbound: ["mixed-in"]` (with `strategy: "ipv4_only"` when `client_ipv6` resolves to `false`), emit OR semantics across matcher classes (`rule_set`, `domain_suffix`, `ip_cidr`), and follow `private` → `custom_rules(client/both)` → preset → `final` priority; `experimental.cache_file` SHALL set `enabled: true`, `store_dns: true`, `store_fakeip: true`; and deprecated/removed keys (`stack`, `independent_cache`, `store_rdrc`, `download_detour`, `domain_strategy`, `sniff_override_destination`, `geoip`, `geosite`, `rule_set_ip_cidr_accept_empty`, `allowed_ips`, DNS outbound, boolean `fragment`/`record_fragment`) SHALL NOT appear anywhere in the JSON tree.

#### Scenario: Self-hosted mirror rewrites ruleset URLs
- **WHEN** `routing.ruleset.mirror` is `"self-hosted"` with a `PublicBaseURL` (or `subscription.server.public_url`)
- **THEN** every `.srs` `rule_set` URL SHALL point to `<publicBaseURL>/rules/<token>/<tag>.srs`.

### Requirement: Mihomo Meta YAML client configuration rendering
`RenderClientMihomo(st, opts)` SHALL serialize structured Mihomo Meta YAML via `go.yaml.in/yaml/v3` (without string concatenation) using `.mrs` binary rule providers synchronized with `internal/routing`.

#### Scenario: Valid YAML with MRS rule providers and strict rule precedence
- **WHEN** unmarshaling the output of `RenderClientMihomo` with `yaml.Unmarshal`
- **THEN** it SHALL produce valid YAML containing compatible `proxies`, preset-appropriate `proxy-groups`, zero-MMDB `sniffer` configuration, `dns` with `enhanced-mode: fake-ip`, `fake-ip-range: 198.18.0.1/16`, `fake-ip-filter`, `rule-set:private` routed to `system`, domestic DoH entries tagged `#DIRECT`, `https://8.8.8.8/dns-query` instead of `dns.google`, and `CustomRule.Domains` merged into `nameserver-policy`, `rule-providers` where every entry specifies `format: mrs` (and `self-hosted` URLs rewrite to `<publicBaseURL>/rules/<token>/<tag>.mrs`), and `rules` strictly ordered `private` → `custom_rules(client/both)` → preset → `MATCH`; when a domain-based `PublicBaseURL` / `subscription.server.public_url` is configured, both `RenderClientMihomo` and `RenderClientSingBox` SHALL additionally prepend direct routing and FakeIP-bypass DNS rules for that subscription host so TUN-mode subscription updates do not loop through proxy outbounds.

### Requirement: Share URI links, Base64 subscription, and terminal QR rendering
The `internal/render` package SHALL provide `RenderShareLinks`, `RenderBase64Subscription`, and `RenderQRCode` supporting protocol filtering via `ClientRenderOptions.Protocols`.

#### Scenario: Protocol-filtered links, Base64 round-trip, and compact UTF-8 QR
- **WHEN** rendering share links for enabled protocols (optionally filtered by protocol name)
- **THEN** `RenderShareLinks` SHALL emit standard URI schemes (`vless://`, `hysteria2://`, `anytls://`, `tuic://`, `vmess://`, `naive+https://` / `naive+quic://`, `ss://`)—omitting `sni` on non-TLS `vmess_ws`, preserving target host / deduplicating dual-stack `naive` URIs, emitting `ech=<ECHConfig>` only when configured (never `ech=1`) on `vless_httpupgrade_ech`, using SIP022 percent-escaped userinfo and strict SIP003 `plugin` escaping on `shadowtls_ss2022`, and omitting origin cert pinning on CDN nodes—`RenderBase64Subscription` SHALL return standard Base64 encoding of those links, and `RenderQRCode` SHALL return a non-empty compact UTF-8 half-block QR string containing block characters (`▀`/`▄`/`█`).

### Requirement: Independent HTTP/TLS subscription server with UA negotiation, dual-stack adaptation, and self-hosted rules
The `internal/subserver` package SHALL default to dual-stack listening on `:<port>`, serve subscriptions and locally cached `.srs`/`.mrs` rulesets with thread-safe in-memory caching, `Refresh(st)` hot reload, strict 404 handling for invalid tokens or paths, and graceful `Shutdown(ctx)`.

#### Scenario: Strict token auth and User-Agent content negotiation
- **WHEN** requesting an unknown path or wrong token
- **THEN** the server SHALL respond with `404 Not Found` without leaking service metadata.
- **WHEN** requesting `GET /sub/<token>` with a `User-Agent` matching `sing-box`/`sfa`/`sfi`/`sfm`/`sfw`/`sfl` (case-insensitive)
- **THEN** it SHALL return `200 OK` with `application/json; charset=utf-8` and the Sing-box 1.14+ configuration.
- **WHEN** requesting `GET /sub/<token>` with a `User-Agent` matching `clash`/`mihomo`/`stash`/`meta` (case-insensitive)
- **THEN** it SHALL return `200 OK` with `text/yaml; charset=utf-8` and the Mihomo YAML configuration.
- **WHEN** requesting `GET /sub/<token>` with any other `User-Agent`
- **THEN** it SHALL return `200 OK` with `text/plain; charset=utf-8` and the Base64 subscription payload.

#### Scenario: Explicit format routes, canonical query parameters, and diagnostic headers
- **WHEN** requesting `GET /sub/<token>/singbox.json`, `mihomo.yaml`, `links.txt`, or `base64.txt`
- **THEN** the server SHALL return the corresponding format with the proper `Content-Type` header regardless of `User-Agent`, plus `Cache-Control: no-store`, `Vary: User-Agent, X-Forwarded-For, X-Real-IP`, `X-Sub-Client-IP-Family`, `X-Sub-Effective-IPv6`, `X-Sub-Effective-IP-Mode`, `Referrer-Policy: no-referrer`, and `X-Content-Type-Options: nosniff`.
- **AND** `mihomo` YAML 响应顶部 SHALL 注入单行注释 `# sing-box-aio: client_ip_family=<ipv4|ipv6> effective_ipv6=<true|false> effective_ip_mode=<v4|v6|both>`。
- **WHEN** passing `?ipv6=auto|true|false`（兼容简写 `1/0/on/off/yes/no`）、`?ip_mode=auto|v4|v6|both`、`?proto=<协议列表>` 或 `?format=sbox|sing-box|singbox|mihomo|clash|uri|base64` on any subscription route with a valid token
- **THEN** the server SHALL override the rendered parameters for that response only; invalid values SHALL return `400 Bad Request`, legacy query aliases SHALL NOT be parsed, and an invalid token SHALL return `404 Not Found`.

#### Scenario: Source IP family detection and adaptive network precedence
- **WHEN** `resolveClientIPFamily(r, behindProxy)` evaluates a request under `behind_proxy` mode
- **THEN** it SHALL inspect the first non-empty entry of `X-Forwarded-For`, then `X-Real-IP`, then `r.RemoteAddr`; under non-proxy modes it MUST strictly ignore forwarded headers and inspect only `r.RemoteAddr`.
- **AND** IPv4-mapped IPv6 addresses (`::ffff:x.x.x.x`) SHALL be unmapped to `"ipv4"`, and only global unicast IPv6 addresses SHALL resolve to `"ipv6"` (loopback, ULA/private, link-local, multicast, and unspecified IPv6 SHALL conservatively resolve to `"ipv4"`).
- **WHEN** `resolveEffectiveNetwork` computes effective settings
- **THEN** precedence SHALL be explicit query parameter > explicit `state.json` setting > `auto` adaptation (`ipv4` client → `ipv6=false`, `ip_mode="v4"`; `ipv6` client → `ipv6=true`, `ip_mode="both"`), and `"both"` SHALL converge to `"v4"` or `"v6"` on single-stack hosts.

#### Scenario: Unified cache gating across all four subscription formats
- **WHEN** serving `singbox`, `mihomo`, `links`, or `base64`
- **THEN** the server SHALL reuse the pre-rendered in-memory snapshot cache ONLY when `protoFilter` is empty, effective `ipv6` and `ip_mode` match the snapshot defaults, and (for `self-hosted` mirror) request `baseURL` matches `snap.publicURL`; otherwise it SHALL render dynamically per request.

#### Scenario: Self-hosted ruleset serving with ETag and traversal protection
- **WHEN** requesting `GET /rules/<token>/<name>.srs` or `.mrs` where `<name>` matches `^[a-zA-Z0-9][a-zA-Z0-9._-]*$` and points to a regular file (verified via `os.Lstat`, never following symlinks) in `cache_dir`
- **THEN** the server SHALL serve the file with `Cache-Control: private, max-age=300`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, and an `ETag` header, and a subsequent request carrying matching `If-None-Match` SHALL receive `304 Not Modified`.
- **WHEN** requesting a path containing traversal segments (`../`, `%2e%2e`, slashes, or disallowed extensions)
- **THEN** the server SHALL reject it with `404 Not Found`.

### Requirement: Four TLS and reverse-proxy deployment modes with hot certificate reload
`internal/subserver` SHALL support `none`, `self_signed`, `cert_ref`, and `behind_proxy` modes, dynamically reloading TLS certificates via `tls.Config.GetCertificate` without restart and deriving `PublicBaseURL` from forwarded headers only when `tls_mode` is `"behind_proxy"` and `public_url` is empty.

#### Scenario: behind_proxy derives forwarded public base URL when public_url is empty
- **WHEN** `tls_mode` is `"behind_proxy"`, `public_url` is empty, `routing.ruleset.mirror` is `"self-hosted"`, and a request arrives with `X-Forwarded-Proto: https` and `X-Forwarded-Host: sub.example.com`
- **THEN** the rendered client subscription SHALL reference `https://sub.example.com/rules/<token>/<tag>.{srs|mrs}`.
- **WHEN** `public_url` is explicitly configured
- **THEN** the configured `public_url` SHALL take precedence over `X-Forwarded-Host` and `X-Forwarded-Proto` headers.

#### Scenario: Dynamic GetCertificate picks up renewed certificates without restart
- **WHEN** `tls_mode` is `"self_signed"` or `"cert_ref"` and the underlying certificate/key files on disk are atomically replaced with a renewed pair
- **THEN** `GetCertificate` SHALL load and return the renewed `tls.Certificate` on subsequent handshakes without restarting the server.

### Requirement: Client Hysteria-2 port hopping uses colon syntax in sing-box JSON
The `sing-box` client renderer SHALL normalize Hysteria-2 `server_ports` ranges to colon-separated format (e.g. `"20000:30000"`), while preserving hyphen-separated format in share URIs (`mport=`) and Mihomo YAML (`ports`).

#### Scenario: Both colon and hyphen inputs normalize to colon in sing-box JSON
- **WHEN** `hysteria2.hop_ports` contains `"20000:30000"` or `"20000-30000"`
- **THEN** the rendered `sing-box` client JSON SHALL emit `"server_ports": ["20000:30000"]`.

### Requirement: Subserver rule filename matching aligns with routing ruleset tags
The `subserver` `/rules/<token>/<file>` handler SHALL accept valid uppercase, lowercase, digit, underscore, hyphen, and single-dot tags ending in `.srs` or `.mrs`, while continuing to reject `..`, `%2e`, backslashes, and directory traversal with HTTP 404.

#### Scenario: Uppercase and dotted tags are accepted while traversal is rejected
- **WHEN** requesting `/rules/<token>/CN.srs` or `/rules/<token>/foo.bar.srs` present in cache dir
- **THEN** the handler SHALL return HTTP 200; requests containing `..` or `%2e` SHALL continue to return HTTP 404.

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
