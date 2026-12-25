# reality-sni-default-and-probe Specification

## Purpose

规范 `sing-box-aio` 的 VLESS-Reality 默认伪装域名（SNI）标准与本机无外部依赖的只读 SNI 实测推荐能力，确保默认配置符合 `TLSv1.3 + h2` 硬约束，并在 CLI 与 TUI 中提供对等、易用、全中文、可离线测试的探测与一键应用闭环。

## ADDED Requirements

### Requirement: Default Reality SNI satisfies TLS 1.3 and HTTP/2 requirements
The default state generated for new installations SHALL use `learn.microsoft.com` (exported as `state.DefaultRealitySNI`) as `Protocols.VLESSReality.SNI`, replacing the legacy `apple.com` default that only negotiates `http/1.1`.

#### Scenario: Default state initializes VLESS Reality SNI to learn.microsoft.com
- **WHEN** `state.DefaultState()` is invoked
- **THEN** `state.DefaultRealitySNI` SHALL equal `"learn.microsoft.com"` and `st.Protocols.VLESSReality.SNI` SHALL equal `state.DefaultRealitySNI`.

### Requirement: Pure Go Reality SNI probe evaluates TLS 1.3, h2 ALPN, and latency
The `internal/sys` package SHALL provide a dependency-free Go probe (`SNIProbeResult`, `DefaultRealitySNICandidates`, `ProbeRealitySNI`, `ProbeRealitySNIWithDialer`, `ProbeRealitySNIs`) that checks TLS 1.3 and `h2` ALPN negotiation concurrently and sorts results with passing hosts first by ascending handshake latency.

#### Scenario: Probe accepts TLS 1.3 with h2 and rejects HTTP/1.1 or TLS 1.2
- **WHEN** `ProbeRealitySNIWithDialer` probes a target host with `NextProtos: []string{"h2", "http/1.1"}` and `MinVersion: tls.VersionTLS12`
- **THEN** `OK` SHALL be `true` if and only if `Version == tls.VersionTLS13` and `NegotiatedProtocol == "h2"`, and otherwise `Note` SHALL explain the failure in plain Chinese (such as missing `h2`, TLS 1.2 only, or timeout).

#### Scenario: Concurrent probe sorts passing targets by handshake latency
- **WHEN** `ProbeRealitySNIs` probes multiple candidate hosts concurrently
- **THEN** the returned slice SHALL place all `OK == true` entries before `OK == false` entries and order each group by ascending `HandshakeMS` (tie-broken by `Host`).

### Requirement: Read-only CLI check-sni command requires no root privilege
The service layer SHALL expose read-only `CheckRealitySNI(ctx, hosts)` backed by an injectable `Deps.SNIProber`, and the CLI SHALL expose `sbaio proto check-sni [domain...]` marked with `markPrivilegeNone` supporting both `--json` and a Chinese ranking table.

#### Scenario: Non-root user runs proto check-sni with table and JSON output
- **WHEN** a non-root Linux user executes `sbaio proto check-sni` or `sbaio proto check-sni --json`
- **THEN** the command SHALL bypass the root privilege guard, exit with code `0`, output either the JSON envelope containing probe results or a formatted Chinese ranking table with columns for domain, verdict (`推荐`/`不合格`), TLS, ALPN, latency, and note, and display a copyable `sudo sbaio proto set vless_reality --sni <fastest-ok-host>` command when at least one host passes.

### Requirement: TUI Reality action menu provides one-click SNI probe and apply
In the Protocols view, selecting `VLESS-Reality-Vision` SHALL include a menu action 「实测推荐伪装域名 (SNI)」 that probes candidate domains asynchronously without blocking the UI and presents clickable results to apply the chosen SNI immediately.

#### Scenario: User probes and applies a passing Reality SNI from TUI
- **WHEN** the user opens the action menu for `vless_reality`, chooses 「实测推荐伪装域名 (SNI)」, and clicks a passing candidate in the resulting menu
- **THEN** the TUI SHALL call `Service.CheckRealitySNI` asynchronously, display passing candidates first with latency and TLS/ALPN details (e.g. `learn.microsoft.com — ✓ 24ms · TLSv1.3 / h2`), and upon selection invoke `Service.ProtoSetExtended` to save the new SNI and reload configuration.
