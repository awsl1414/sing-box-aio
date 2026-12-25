# explicit-init-port-conflict Specification

## Purpose

定义 `sing-box-aio` 在初始化（`Service.Init` / `sbaio init` / TUI 部署向导）阶段的全端口前置冲突检测与显式用户决策契约：彻底消除默认静默改端口行为，确保宿主机端口占用与内部同传输层互撞均在产生任何副作用之前被明确告知，并在 CLI 与 TUI 提供 100% 对等的可执行处理路径。

## ADDED Requirements

### Requirement: Full-port pre-check and structured conflict error without silent fallback
The `Service` layer SHALL validate all ports to be enabled during `Init` (`vless_reality/tcp`, `hysteria2/udp`, `anytls/tcp`, and `sub-server/tcp` when enabled) for range validity (`0..65535`), intra-batch same-transport collisions (`internal_conflict`), and live host occupancy (`host_in_use`), and SHALL expose read-only `CheckInitPorts(ctx, opts)` reusing the same logic.

#### Scenario: Occupied port with AutoResolvePorts false returns structured error with zero side effects
- **WHEN** `Service.Init` runs with `AutoResolvePorts == false` and any target port (`vless_reality`, `hysteria2`, `anytls`, or enabled `sub-server`) is occupied on the host or collides internally on the same transport
- **THEN** `Service.Init` SHALL return `app.ValidationError("port_in_use", ..., &InitPortConflictError{Conflicts: ...})` where each conflict includes `target`, `display_name`, `network`, `port`, a non-conflicting free `suggested_port`, and `reason`
- **AND** `Service.Init` SHALL NOT mutate ports, write `state.json`, install cores/services, or start any service.

#### Scenario: Intra-batch same-transport collision is rejected
- **WHEN** `Service.Init` or `CheckInitPorts` receives the same TCP port for `vless_reality` and `anytls` (or `sub-server`)
- **THEN** the colliding entry SHALL be reported with `reason: "internal_conflict"` and a distinct free `suggested_port` not colliding with the host or any other candidate port in the same batch.

#### Scenario: Explicit AutoResolvePorts authorization replaces only conflicting ports and records warnings
- **WHEN** `Service.Init` runs with `AutoResolvePorts == true` and one or more conflicts exist
- **THEN** `Service.Init` SHALL substitute each conflicting target with its `SuggestedPort`, complete initialization, and append a clear Chinese adjustment record for each changed port to `InitResult.Warnings`.

#### Scenario: Explicit free custom ports succeed directly
- **WHEN** `Service.Init` receives valid free ports via `VLESSPort`, `HY2Port`, `AnyTLSPort`, and `SubPort`
- **THEN** `Service.Init` SHALL persist those exact ports and complete without port-conflict warnings.

### Requirement: CLI init full port flags and actionable conflict guidance
`sbaio init` SHALL provide `--vless-port`, `--hy2-port`, `--anytls-port`, `--sub-port`, and `--auto-ports` (default `false`) aligned with real default ports (`443`, `18443`, `28443`, `39481`), and SHALL surface copy-pasteable resolution commands on `port_in_use`.

#### Scenario: Human-readable conflict output lists two concrete options
- **WHEN** `sbaio init` (without `--json`) fails with `port_in_use` containing `*service.InitPortConflictError`
- **THEN** stderr SHALL print each conflicting port and its suggested free port in Chinese, plus both actionable commands: manual `--*-port <suggested>` flags covering every conflict and `sudo sbaio init --auto-ports`, exiting with code `3`.

#### Scenario: JSON conflict output preserves envelope and exit code 3
- **WHEN** `sbaio init --json` fails with `port_in_use`
- **THEN** stdout SHALL contain a valid JSON error envelope with `ok: false`, `error.code: "port_in_use"`, and conflict/resolution details in `error.message`, exiting with code `3`.

### Requirement: TUI interactive port conflict decision flow and honest copy
The TUI SHALL remove all claims of silent automatic port avoidance, allow configuring all four init ports in the custom deploy form, and open a clickable decision menu via `openActionMenu` whenever `runInitCmd` returns `*service.InitPortConflictError`.

#### Scenario: TUI conflict menu provides three complete closed-loop paths
- **WHEN** `runInitCmd` receives `*service.InitPortConflictError`
- **THEN** the TUI SHALL NOT stop at a dead-end error notice, and SHALL open an action menu titled `检测到端口已被占用` listing each conflict and offering: (1) `使用建议空闲端口并继续部署` (writes suggested ports, sets `AutoResolvePorts: true`, retries init), (2) `手动指定端口` (opens a pre-filled 4-port edit form highlighting conflicts and retries init on submit), and (3) `取消部署（先自行处理端口占用）` (safely dismisses without modifying the host).

#### Scenario: TUI init copy accurately reflects explicit conflict handling
- **WHEN** the user views the welcome onboarding screen, init progress overlay, init success card, or init help text
- **THEN** the UI SHALL state that ports are checked before deploy and conflicts are decided by the user, and SHALL only display port-change warnings when the user explicitly authorized changing ports and `InitResult.Warnings` is non-empty.
