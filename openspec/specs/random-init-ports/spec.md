# random-init-ports Specification

## Purpose

定义 `sing-box-aio` 在生成默认状态（`state.DefaultState`）与执行初始化端口检测/冲突建议（`Service.CheckInitPorts`、`Service.Init`）时的真随机高位端口分配契约：消除早期固定端口组合与 `14443` 顺序回退产生的全网部署指纹特征，同时完整保留 `VLESS-Reality` 默认优先 `443`、用户显式固定端口与显式端口冲突决策流。

## Requirements

### Requirement: Default state allocates non-conflicting cryptographic random high ports
`state.DefaultState()` MUST keep `VLESSReality.Port = 443` and allocate mutually distinct `crypto/rand` ports in `10000..60000` (skipping common reserved ports) for `Hysteria2`, `AnyTLS`, `TUICv5`, `Naive`, `ShadowTLSSS2022`, and `Subscription.Server.Listen` (using dual-stack `":<port>"` format). `Hysteria2.HopPorts` MUST be a random high `"start:end"` range (width `5000..10000`) excluding `Hysteria2.Port` and `TUICv5.Port`, and CDN defaults MUST pick from non-80/443 Cloudflare pools.

#### Scenario: Generated default state is valid and free of legacy fixed ports
- **WHEN** `state.DefaultState()` is invoked multiple times
- **THEN** every returned state SHALL satisfy `st.Validate()` with `VLESSReality.Port == 443`, direct protocol and subscription ports in `10000..60000` with no collisions, `Hysteria2.HopPorts` width in `5000..10000` excluding `Hysteria2.Port` and `TUICv5.Port`, CDN origin ports inside their respective Cloudflare pools, and distinct random allocations across repeated calls.

### Requirement: Init removes fixed 14443 fallback and probes random defaults live
`Service.CheckInitPorts` and `Service.Init` SHALL remove the fixed `14443` fallback. Occupied fixed defaults (`443`) or explicit ports MUST fail with `port_in_use` and `*InitPortConflictError` carrying a `crypto/rand` free `SuggestedPort` in `10000..60000` (when `AutoResolvePorts` is `false`). Unspecified random defaults SHALL re-roll against `portAvailableFunc`, and overlapping `Hysteria2.HopPorts` SHALL be regenerated.

#### Scenario: Occupied 443 returns random high port suggestion without silent mutation
- **WHEN** `Service.Init` runs with `VLESSPort == 0`, `AutoResolvePorts == false`, and `443/tcp` occupied
- **THEN** it SHALL return `app.ValidationError("port_in_use", ..., &InitPortConflictError{...})` with `SuggestedPort` in `10000..60000` (not hardcoded `14443`) and leave the host and `state.json` untouched.

#### Scenario: Unspecified random defaults avoid occupied host ports transparently
- **WHEN** `Service.Init` runs with `HY2Port == 0`, `AnyTLSPort == 0`, and `SubPort == 0`, and a handful of random ports are occupied on the host
- **THEN** initialization SHALL re-roll free ports via `portAvailableFunc` without raising spurious conflicts and SHALL succeed with non-overlapping `Hysteria2.HopPorts`.

#### Scenario: Explicit occupied custom port is strictly rejected
- **WHEN** the user explicitly specifies `VLESSPort`, `HY2Port`, `AnyTLSPort`, or `SubPort` pointing to an occupied port with `AutoResolvePorts == false`
- **THEN** `Service.Init` SHALL NOT silently alter that port and SHALL return `port_in_use` with a random free `SuggestedPort`.

### Requirement: CLI, TUI, and docs reflect random high-port defaults
`sbaio init` flag descriptions, TUI custom deploy and manual port edit forms, init help text, and architecture/feature documentation SHALL state that `VLESS-Reality` defaults to `443` while `Hysteria2`, `AnyTLS`, and subscription server ports automatically allocate random high ports when left blank, removing hardcoded `18443`, `28443`, and `39481` defaults from user-facing placeholders.

#### Scenario: Help flags and TUI placeholders omit legacy fixed high ports
- **WHEN** the user inspects `sbaio init --help`, opens the TUI custom deploy advanced options, or opens the manual port edit form
- **THEN** `VLESS-Reality` indicates default `443` while `Hysteria2`, `AnyTLS`, and subscription server ports indicate automatic random high-port allocation when left blank without pre-filling `18443`, `28443`, or `39481`.
