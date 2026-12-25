# geo-nat64-and-wg-endpoints Specification

## Purpose

定义 `sing-box-aio` 在公网归属地探测、纯 IPv6 NAT64 DNS 自动适配，以及自定义外部 WireGuard 出口按 `sing-box 1.14+` 顶层 `endpoints` 规范渲染、校验与脱敏方面的行为契约，确保零弃用字段且保持纯 Go 标准库实现与向后兼容。

## ADDED Requirements

### Requirement: Public geo and ASN detection with graceful fallback
The `internal/sys` package SHALL provide `DetectPublicGeo(ctx, opts)` returning a `GeoInfo` (`IP`, `Country`, `CountryCode`, `Region`, `City`, `ASN`, `Org`) using multi-source JSON endpoints (`ipinfo.io` and `ipapi.co` by default) with a 5-second per-request timeout and injectable `GeoEndpoints` and `HTTPClient`.

#### Scenario: Fallback from failing primary geo endpoint to secondary
- **WHEN** the first geo endpoint returns an HTTP error or invalid JSON and the second returns valid JSON
- **THEN** `DetectPublicGeo` SHALL fall back to the second endpoint and populate `GeoInfo` including `ASN` and `Org`.

#### Scenario: ProbeHost keeps offline behavior by default
- **WHEN** `ProbeHost` is called without `DetectGeo: true`
- **THEN** it SHALL NOT perform any geo HTTP requests.
- **WHEN** `ProbeHost` is called with `DetectGeo: true` and all geo endpoints fail
- **THEN** `ProbeHost` SHALL still succeed without blocking initialization.

### Requirement: IPv6-only NAT64 DNS adaptation
The system SHALL detect IPv6-only environments via `sys.IsIPv6Only(ipv4, ipv6)`, expose optional `geo_country`, `geo_region`, `geo_asn`, `geo_org`, `nat64_enabled`, and `nat64_dns` fields on `state.ServerConfig`, and render a compliant `sing-box 1.14+` DNS64 server object when NAT64 is active.

#### Scenario: NAT64 DNS64 validation rejects malformed addresses
- **WHEN** `state.Server.NAT64DNS` is non-empty and not a valid IP address or hostname
- **THEN** `State.Validate()` SHALL return `ErrValidation`.

#### Scenario: Server renderer enables dns-nat64 for IPv6-only or explicit NAT64
- **WHEN** `st.Server.NAT64Enabled` is `true` or `st.Server.IPv4 == "" && st.Server.IPv6 != ""`
- **THEN** `RenderServerConfig` SHALL add `{"type": "udp", "tag": "dns-nat64", "server": <nat64_dns_or_default>}` to top-level `dns.servers` using `sys.DefaultNAT64DNS` (`2a00:1098:2b::1`) when `nat64_dns` is empty, and SHALL reference `dns-nat64` in `dns.final` and `route.default_domain_resolver.server`.

### Requirement: Custom external WireGuard rendered strictly as top-level endpoints
The `internal/state`, `internal/routing`, and `internal/render` packages SHALL accept validated `wireguard` entries in `routing.external_outbounds`, mask sensitive keys in `Options`, and render them strictly into `sing-box 1.14+` top-level `endpoints` without deprecated outbound or peer fields.

#### Scenario: WireGuard external outbound validation requires complete parameters
- **WHEN** adding or validating a `wireguard` external outbound
- **THEN** it SHALL require valid `server`, `server_port` (1–65535), non-empty `options.private_key`, non-empty `options.peer_public_key`, and at least one valid CIDR in `options.local_address`.
- **WHEN** any required field is missing or malformed, or an unknown type is specified
- **THEN** validation and `AddExternalOutbound` SHALL fail with a validation error.

#### Scenario: RedactedCopy masks sensitive keys inside ExternalOutbound Options
- **WHEN** `State.RedactedCopy()` is called on a state with `private_key`, `preshared_key`, `secret`, `password`, or `token` inside `ExternalOutbound.Options`
- **THEN** each non-empty sensitive value SHALL be replaced with `state.RedactedValue` without mutating the original state.

#### Scenario: Server renderer emits WireGuard under top-level endpoints only
- **WHEN** `RenderServerConfig` renders a state containing a valid `wireguard` external outbound
- **THEN** the entry SHALL appear in top-level `endpoints` with `type: "wireguard"`, `tag`, `address`, `private_key`, `mtu`, and `peers` containing `tag` (`<tag>-peer`), `address`, `port`, and `public_key` (plus optional `pre_shared_key` and `reserved`), SHALL NOT include `peers.allowed_ips`, SHALL NOT appear in `outbounds`, and SHALL be directly targetable by `server_rules` and `custom_rules` using the outbound `tag`.
