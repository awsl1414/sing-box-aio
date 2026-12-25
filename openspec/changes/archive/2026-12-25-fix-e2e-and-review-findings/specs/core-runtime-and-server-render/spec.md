# core-runtime-and-server-render Specification

## Purpose

修正 `sing-box 1.14.11` 实机验收与独立审查中发现的服务端渲染、规则集解析、WARP 标签、外部出口限制、ECH 密钥边界与 `cloudflared` 参数互斥约束。

## ADDED Requirements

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
