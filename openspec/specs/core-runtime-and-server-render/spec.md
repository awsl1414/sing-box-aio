# core-runtime-and-server-render Specification

## Purpose

定义 `sing-box-aio` 的 `sing-box >= 1.14` 内核生命周期与 Control API 管理能力、8 大入站协议的插件化注册表契约、服务端零弃用配置渲染规范，以及基于 RFC 7396 的 `custom_override` 深度合并行为，为后续应用编排、证书同步、防火墙放行与订阅分发提供统一且严格合规的核心底座。

## Requirements

### Requirement: sing-box core version detection and installation
The `internal/core` package SHALL detect installed `sing-box` versions (requiring `>= 1.14.0`), query GitHub Releases (supporting pinned version, latest stable, and beta prerelease), match `linux-amd64` / `linux-arm64` `.tar.gz` assets, verify downloaded archive integrity, and atomically install the binary with mode `0755`.

#### Scenario: Version parser accepts sing-box 1.14+ and rejects older versions
- **WHEN** `Manager.Version(ctx)` executes `sing-box version` returning a semantic version string
- **THEN** it SHALL parse the version (including prerelease tags such as `1.15.0-beta.6`), report whether it satisfies `>= 1.14.0`, and return a structured error when the version is unparseable or below `1.14.0`.

#### Scenario: Release selection supports pinned, latest stable, and beta channels
- **WHEN** `Manager.Install(ctx, opts)` queries the configured releases endpoint
- **THEN** it SHALL skip prereleases unless `opts.Beta` is true, match `opts.Version` verbatim (with or without leading `v`) when pinned, select the `linux-amd64` or `linux-arm64` `.tar.gz` asset for the target architecture, verify optional SHA256 checksums, extract the `sing-box` binary, and atomically replace `binary_path` with permission `0755`.

### Requirement: Zero-deprecation config check gate
The `internal/core` package SHALL execute `sing-box check -c <configPath>` and treat deprecation warnings or fatal logs in stdout/stderr as validation failures even when the process exits with code `0`.

#### Scenario: Check fails when deprecated warning appears on exit 0
- **WHEN** `Manager.Check(ctx, configPath)` runs `sing-box check -c <configPath>` and the command exits `0` but emits `deprecated`, `DEPRECATED`, or `FATAL` in stdout or stderr
- **THEN** `Check` SHALL return a structured `*app.AppError` with `app.ExitValidation` containing the matched diagnostic lines.

#### Scenario: Check succeeds on clean exit 0 output
- **WHEN** `Manager.Check(ctx, configPath)` runs `sing-box check -c <configPath>` and exits `0` with no deprecation or fatal diagnostics
- **THEN** `Check` SHALL return `nil`.

### Requirement: Pure Go credential generation and native Control API client
The `internal/core` package SHALL provide pure Go generators for Reality X25519 keypairs (RawURLEncoding base64), UUIDv4, and SS2022 base64 keys, plus an HTTP Control API client supporting `Bearer <secret>` authentication and context-scoped timeouts.

#### Scenario: Credential generators produce compliant key material
- **WHEN** calling `GenerateRealityKeypair(ctx)`, `GenerateUUID()`, and `GenerateSS2022Key(method)`
- **THEN** Reality keys SHALL be valid 32-byte X25519 keys encoded in unpadded base64url, UUIDs SHALL conform to RFC 4122 v4, and SS2022 keys SHALL decode to 16 bytes for `2022-blake3-aes-128-gcm` or 32 bytes for `2022-blake3-aes-256-gcm` / `2022-blake3-chacha20-poly1305`.

#### Scenario: Control API client enforces Bearer auth and decodes endpoints
- **WHEN** calling `APIClient.Version`, `Connections`, `ReloadConfigs`, or `Proxies` against an HTTP server
- **THEN** requests SHALL include `Authorization: Bearer <secret>` when configured, honor `context.Context` cancellation and client timeout, and return structured errors on non-2xx responses.

### Requirement: Pluggable 8-protocol registry and CertResolver boundary
The `internal/protocol` package SHALL register all 8 supported inbound protocols (`vless_reality`, `hysteria2`, `anytls`, `tuic_v5`, `vmess_ws`, `naive`, `shadowtls_ss2022`, `vless_httpupgrade_ech`) with uniform metadata, port reporting, validation, server inbound building, credential reset, and a decoupled `CertResolver` interface.

#### Scenario: Registry separates default primary and extension groups
- **WHEN** listing protocols from `protocol.NewRegistry()`
- **THEN** `vless_reality`, `hysteria2`, and `anytls` SHALL belong to the `primary` group, while `tuic_v5`, `vmess_ws`, `naive`, `shadowtls_ss2022`, and `vless_httpupgrade_ech` SHALL belong to the `extension` group, with `CertMustNotBeEd25519` enabled on TLS protocols requiring non-Ed25519 certificates (including `hysteria2`).

#### Scenario: ShadowTLS v3 and Shadowsocks 2022 compose via inbound detour
- **WHEN** building server inbounds for `shadowtls_ss2022` when enabled
- **THEN** it SHALL emit a listening `shadowtls` v3 inbound detouring to a non-listening `shadowsocks` inbound, and `RequiredPorts` SHALL report only the outer `shadowtls` TCP port.

#### Scenario: CertResolver decouples certificate provider and file modes
- **WHEN** a TLS protocol builds its server inbound using a `CertResolver`
- **THEN** a resolved provider tag SHALL emit `tls.certificate_provider` while a resolved file pair SHALL emit `tls.certificate_path` and `tls.key_path` (with `tls.server_name` when non-empty), without importing `internal/cert`.

### Requirement: Zero-deprecation sing-box 1.14+ server config rendering
The `internal/render` package SHALL render a single-direction server configuration from `*state.State` conforming to `sing-box >= 1.14` (forward-compatible with `1.15`) with zero deprecated or removed fields.

#### Scenario: Rendered config includes modern top-level sections and forbids legacy fields
- **WHEN** calling `RenderServerConfig(st, opts)` with primary or all 8 protocols, `cloudflared`, WARP endpoint, `certificate_providers`, kTLS, ECH, and `gecko` obfuscation enabled
- **THEN** the resulting JSON SHALL include `$schema`, `log`, object-form `dns`, `http_clients`, `certificate_providers` (mapping `cloudflare_origin_ca` to `cloudflare-origin-ca` and rejecting `ed25519`), `inbounds` (including native `cloudflared`), `endpoints` (`type: "wireguard"` with `peers.tag`), `outbounds` (`direct` plus external outbounds), `route` (`default_domain_resolver`, `default_http_client`, leading `action: sniff`, `action: resolve` with `route_only: true`, `.srs` `rule_set` with `initial_path`, and ordered private/custom/server rules), and `experimental` (`clash_api` and `cache_file.store_dns`), while recursively containing zero forbidden legacy keys (`geoip`, `geosite`, `sniff`, `sniff_override_destination`, `domain_strategy`, `download_detour`, `independent_cache`, `store_rdrc`, `rule_set_ip_cidr_accept_empty`, `allowed_ips`, inline `acme`, or `type: "dns"` outbound).

#### Scenario: WARP endpoint rejects missing credentials without hardcoded fallback
- **WHEN** `routing.warp.enabled` is true but `private_key` or local address is missing
- **THEN** `RenderServerConfig` SHALL return a validation error instead of injecting a hardcoded fallback account.

### Requirement: RFC 7396 JSON Merge Patch custom override
The `internal/render` package SHALL apply `state.CustomOverride` onto the rendered server configuration using RFC 7396 JSON Merge Patch semantics.

#### Scenario: Deep object merge preserves siblings and deletes null keys
- **WHEN** `state.CustomOverride` contains nested objects, scalar overrides, array replacements, and `null` values
- **THEN** `ApplyMergePatch` SHALL recursively merge objects, replace non-object values and arrays atomically, delete keys mapped to `null`, and avoid mutating the input maps.

### Requirement: Server render strictly conforms to sing-box 1.14.11 runtime schema
The server renderer SHALL omit the unsupported `route_only` field from `action: resolve` rules, unify the WARP endpoint tag to `"warp"`, reject `wireguard` external outbounds, validate `cloudflared` `post_quantum` compatibility, require ECH keys when `ech_enabled` is true, pass through ACME DNS-01 and Cloudflare Origin CA provider fields, and reuse `routing.ResolveRuleset` for remote `.srs` URLs.

#### Scenario: Action resolve omits route_only
- **WHEN** rendering a server configuration with `routing.ip_strategy` set to `"prefer_ipv4"`
- **THEN** the `action: "resolve"` rule SHALL contain `"strategy": "prefer_ipv4"` and SHALL NOT contain `"route_only"`.

#### Scenario: WARP endpoint tag matches routing outbound name
- **WHEN** WARP is enabled and a server rule or custom rule targets outbound `"warp"`
- **THEN** the rendered `endpoints` entry SHALL have `"tag": "warp"`, matching the route rule `"outbound": "warp"`.

#### Scenario: ECH enabled without keys fails fast
- **WHEN** `vless_httpupgrade_ech` is enabled with `ech_enabled: true` and no `ECHKeyPath`, `ECHKeys`, or `state` `ECHKey` is supplied
- **THEN** `RenderServerConfig` SHALL return a validation error instead of emitting an invalid configuration.

#### Scenario: External outbound rejects wireguard and cloudflared rejects post_quantum with http2
- **WHEN** validating or rendering an external outbound of type `"wireguard"`, or `cloudflared` with `post_quantum: true` and `protocol: "http2"` or `"h2mux"`
- **THEN** validation and rendering SHALL fail with an explicit error.

#### Scenario: Certificate provider fields pass through
- **WHEN** rendering ACME DNS-01 (`email`, `data_directory`, `dns_provider`, `dns_api_token`) or Cloudflare Origin CA (`origin_ca_key`, `data_directory`) providers
- **THEN** the corresponding fields SHALL be emitted in `certificate_providers` and secrets SHALL be masked in `state.RedactedCopy()`.
