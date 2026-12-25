# Service, CLI, and TUI Wiring Delta Spec

## Purpose

修复独立审查与实机验收中发现的 Service、CLI 与 TUI 接线及边界缺陷，确保双一等公民 CLI/TUI 功能 100% 对等、枚举与 `state.Validate()` 完全对齐、证书与订阅变更具备原子回滚能力，并完善 `init` 端口冲突与 ECH 自动密钥生成体验。

## ADDED Requirements

### Requirement: Core ECH keypair generation
`internal/core.Manager` MUST provide `GenerateECHKeypair(ctx, serverName...)` invoking `sing-box generate ech-keypair <plain_server_name>` via the injectable `CommandRunner` and returning parsed PEM `ECH KEYS` and `ECH CONFIGS` blocks.

#### Scenario: Auto-generating ECH keys when enabling ECH
- **WHEN** `ProtoSet` or `ProtoSetExtended` enables `vless_httpupgrade_ech` with `ech_enabled=true` and empty `ECHKey`
- **THEN** the service invokes `ECHKeyGenerator.GenerateECHKeypair` and persists both `ECHKey` and `ECHConfig` before `Apply`

### Requirement: Init port 443 conflict fallback and SPKI persistence
`Service.Init` MUST persist `st.Certificates.SelfSigned.PubKeySHA256` and, when `VLESSPort == 0` and the default port is occupied, automatically select the first available TCP port starting at `14443` while emitting a warning.

#### Scenario: Port 443 occupied by existing web service
- **WHEN** `Init` runs with `VLESSPort=0` and `PortAvailable("tcp", 443)` returns `false`
- **THEN** `vless_reality.port` falls back to the first free port `>= 14443` and `InitResult.Warnings` explains the fallback

### Requirement: Self-signed certificate rollback on Apply failure
`Service.CertSelfSign` MUST persist `PubKeySHA256`, generate new keys into temporary paths before replacing existing files, and atomically restore the previous certificate/key pair if `Apply` fails.

#### Scenario: Apply fails after generating new self-signed cert
- **WHEN** `CertSelfSign` runs and `Apply` returns an error
- **THEN** both `self.pem` and `self.key` on disk match their previous contents and `state.json` remains unchanged

### Requirement: Precise certificate reload filtering and sub-server cert_ref coverage
`Service.CertReloadTag` MUST reject unknown tags with `NotFoundError` and reload only associated services, while `hasActiveCertBinding`, `CertReload`, and `CertSync` MUST cover `sub-server` with `tls_mode == "cert_ref"`.

#### Scenario: Reloading a cert bound only to sub-server
- **WHEN** `CertReloadTag` is called for a managed cert bound exclusively to an enabled `sub-server` in `cert_ref` mode
- **THEN** `sub-server` is restarted and unrelated services are skipped

### Requirement: CLI state import and override atomic apply
`sbaio state import` and `sbaio state override set|edit|clear` MUST apply changes through `Service.Apply` by default and support `--no-apply` for offline `state.json`-only edits.

#### Scenario: Applying state override via CLI
- **WHEN** `sbaio state override set '{"log":{"level":"debug"}}'` runs without `--no-apply`
- **THEN** `Service.Apply` renders, validates, and atomically writes `config.json`

### Requirement: Reachable subscription URL fallback
`ResolveSubscriptionBaseURL` and `ResolveSubscriptionURL` MUST substitute `server.ipv4` (or `[server.ipv6]` per `prefer_output_ip`) when `public_url` is empty and `listen` uses a wildcard host (`0.0.0.0`, `::`, `[::]`, or empty host).

#### Scenario: Wildcard listen address without public_url
- **WHEN** `public_url` is empty, `listen` is `0.0.0.0:39481`, and `server.ipv4` is `203.0.113.5`
- **THEN** the resolved subscription URL uses `http://203.0.113.5:39481/sub/<token>`

### Requirement: TUI parity and validation alignment
The TUI MUST default to `service.NewWiredService`, use `rsa-2048` instead of `rsa2048` in certificate providers (with DNS-01/Origin CA fields), exclude `wireguard` from external outbounds, wire `openSubTLSForm` to `SubServerSetTLSWithCertRef` with `cert_ref`, and wire `openProtoEditForm` to `ProtoSetExtended` with credential inputs.

#### Scenario: TUI form options match state validation
- **WHEN** the TUI opens certificate provider or external outbound forms
- **THEN** certificate provider offers `rsa-2048` and external outbound offers only `socks` and `http`
