# subscription-server-and-clients Specification

## Purpose

定义 `sing-box-aio` 的 M3 双端客户端订阅渲染器（`internal/render`）、独立 HTTP/TLS 订阅守护服务（`internal/subserver`）以及 `SubServerConfig.CertRef` 状态与证书绑定契约，确保生成的 Sing-box 客户端配置满足 `>= 1.14` 零弃用规范、Mihomo 配置全量采用 `.mrs` 二进制规则集，并安全地提供自适应订阅协商与自托管规则集分发。

## ADDED Requirements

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
- **THEN** corresponding outbounds SHALL be emitted, self-signed or managed-cert nodes with a known SHA-256 fingerprint SHALL use standard `tls.certificate_sha256` (as a string array) instead of defaulting to `insecure: true`, and `hysteria2` port ranges SHALL be normalized with hyphens (`-`) without setting conflicting `server_port`.

#### Scenario: Modern TUN, DNS, HTTP client, ruleset, and cache_file compliance
- **WHEN** inspecting any rendered Sing-box client configuration
- **THEN** `inbounds` SHALL contain a `tun` inbound omitting `stack` and a local `mixed` inbound; `dns` SHALL use object-format servers (`local`, `https`, `fakeip`), `fakeip-filter`, `evaluate` + `match_response`, and `optimistic: true`; top-level `http_clients`, `route.default_http_client`, and `route.default_domain_resolver` SHALL be configured; `route.rules` SHALL start with `action: "sniff"` and follow `private` → `custom_rules(client/both)` → preset → `final` priority; `experimental.cache_file` SHALL set `enabled: true`, `store_dns: true`, `store_fakeip: true`; and deprecated/removed keys (`stack`, `independent_cache`, `store_rdrc`, `download_detour`, `domain_strategy`, `sniff_override_destination`, `geoip`, `geosite`, `rule_set_ip_cidr_accept_empty`, `allowed_ips`, DNS outbound, boolean `fragment`/`record_fragment`) SHALL NOT appear anywhere in the JSON tree.

#### Scenario: Self-hosted mirror rewrites ruleset URLs
- **WHEN** `routing.ruleset.mirror` is `"self-hosted"` with a `PublicBaseURL` (or `subscription.server.public_url`)
- **THEN** every `.srs` `rule_set` URL SHALL point to `<publicBaseURL>/rules/<token>/<tag>.srs`.

### Requirement: Mihomo Meta YAML client configuration rendering
`RenderClientMihomo(st, opts)` SHALL serialize structured Mihomo Meta YAML via `gopkg.in/yaml.v3` (without string concatenation) using `.mrs` binary rule providers synchronized with `internal/routing`.

#### Scenario: Valid YAML with MRS rule providers and strict rule precedence
- **WHEN** unmarshaling the output of `RenderClientMihomo` with `yaml.Unmarshal`
- **THEN** it SHALL produce valid YAML containing compatible `proxies`, preset-appropriate `proxy-groups`, `dns` with `enhanced-mode: fake-ip` and `fake-ip-filter`, `rule-providers` where every entry specifies `format: mrs` (and `self-hosted` URLs rewrite to `<publicBaseURL>/rules/<token>/<tag>.mrs`), and `rules` strictly ordered `private` → `custom_rules(client/both)` → preset → `MATCH`.

### Requirement: Share URI links, Base64 subscription, and terminal QR rendering
The `internal/render` package SHALL provide `RenderShareLinks`, `RenderBase64Subscription`, and `RenderQRCode` supporting protocol filtering via `ClientRenderOptions.Protocols`.

#### Scenario: Protocol-filtered links, Base64 round-trip, and compact UTF-8 QR
- **WHEN** rendering share links for enabled protocols (optionally filtered by protocol name)
- **THEN** `RenderShareLinks` SHALL emit standard URI schemes (`vless://`, `hysteria2://`, `anytls://`, `tuic://`, `vmess://`, `naive+https://`, `ss://`), `RenderBase64Subscription` SHALL return standard Base64 encoding of those links, and `RenderQRCode` SHALL return a non-empty compact UTF-8 half-block QR string containing block characters (`▀`/`▄`/`█`).

### Requirement: Independent HTTP/TLS subscription server with UA negotiation and self-hosted rules
The `internal/subserver` package SHALL serve subscriptions and locally cached `.srs`/`.mrs` rulesets with thread-safe in-memory caching, `Refresh(st)` hot reload, strict 404 handling for invalid tokens or paths, and graceful `Shutdown(ctx)`.

#### Scenario: Strict token auth and User-Agent content negotiation
- **WHEN** requesting an unknown path or wrong token
- **THEN** the server SHALL respond with `404 Not Found` without leaking service metadata.
- **WHEN** requesting `GET /sub/<token>` with a `User-Agent` matching `sing-box`/`sfa`/`sfi`/`sfm`/`sfw`/`sfl` (case-insensitive)
- **THEN** it SHALL return `200 OK` with `application/json; charset=utf-8` and the Sing-box 1.14+ configuration.
- **WHEN** requesting `GET /sub/<token>` with a `User-Agent` matching `clash`/`mihomo`/`stash`/`meta` (case-insensitive)
- **THEN** it SHALL return `200 OK` with `text/yaml; charset=utf-8` and the Mihomo YAML configuration.
- **WHEN** requesting `GET /sub/<token>` with any other `User-Agent`
- **THEN** it SHALL return `200 OK` with `text/plain; charset=utf-8` and the Base64 subscription payload.

#### Scenario: Explicit format routes
- **WHEN** requesting `GET /sub/<token>/singbox.json`, `mihomo.yaml`, `links.txt`, or `base64.txt`
- **THEN** the server SHALL return the corresponding format with the proper `Content-Type` header regardless of `User-Agent`.

#### Scenario: Self-hosted ruleset serving with ETag and traversal protection
- **WHEN** requesting `GET /rules/<token>/<name>.srs` or `.mrs` where `<name>` matches `^[a-z0-9_-]+$` and exists in `cache_dir`
- **THEN** the server SHALL serve the file with an `ETag` header, and a subsequent request carrying matching `If-None-Match` SHALL receive `304 Not Modified`.
- **WHEN** requesting a path containing traversal segments (`../`, `%2e%2e`, slashes, or disallowed extensions)
- **THEN** the server SHALL reject it with `404 Not Found`.

### Requirement: Four TLS and reverse-proxy deployment modes with hot certificate reload
`internal/subserver` SHALL support `none`, `self_signed`, `cert_ref`, and `behind_proxy` modes, dynamically reloading TLS certificates via `tls.Config.GetCertificate` without restart and deriving `PublicBaseURL` from forwarded headers in `behind_proxy` mode.

#### Scenario: behind_proxy derives forwarded public base URL for self-hosted rulesets
- **WHEN** `tls_mode` is `"behind_proxy"`, `routing.ruleset.mirror` is `"self-hosted"`, and a request arrives with `X-Forwarded-Proto: https` and `X-Forwarded-Host: sub.example.com`
- **THEN** the rendered client subscription SHALL reference `https://sub.example.com/rules/<token>/<tag>.{srs|mrs}`.

#### Scenario: Dynamic GetCertificate picks up renewed certificates without restart
- **WHEN** `tls_mode` is `"self_signed"` or `"cert_ref"` and the underlying certificate/key files on disk are atomically replaced with a renewed pair
- **THEN** `GetCertificate` SHALL load and return the renewed `tls.Certificate` on subsequent handshakes without restarting the server.
