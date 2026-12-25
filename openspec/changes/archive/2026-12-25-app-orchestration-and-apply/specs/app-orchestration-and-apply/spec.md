# app-orchestration-and-apply Specification

## Purpose

定义 `sing-box-aio` 在 `internal/service` 包中提供的 CLI 与 TUI 共享应用编排层契约，涵盖原子配置生效流水线与失败自动回滚、一键初始化与全景状态聚合、八协议与端口跳跃管理、统一证书中心与同步告警闭环、原生隧道、双端分流与规则集同步、内核生命周期与 Control API、订阅与推送解耦钩子以及幂等卸载清理。

## ADDED Requirements

### Requirement: Atomic apply pipeline with automatic rollback
The `internal/service` package SHALL apply runtime config changes atomically: validate state, render `sing-box 1.14+` config with aligned ruleset URLs and resolved certs, write `.tmp`, run `sing-box check`, back up `config.json` to `.bak`, rename `.tmp` into place, save `state.json`, sync the firewall plan, reload/restart and probe the service, and invoke `SubRefresher`.

#### Scenario: Static check failure leaves live config and state untouched
- **WHEN** `Apply(ctx, st)` runs and `Core.Check(ctx, tmpPath)` fails (including deprecation diagnostics)
- **THEN** it SHALL remove `<config_path>.tmp`, return a validation error, and leave existing `config.json` and `state.json` unmodified.

#### Scenario: Service reload or probe failure rolls back config, state, and firewall
- **WHEN** `Apply(ctx, st)` has replaced `config.json` and saved `state.json`, and the subsequent service reload/restart or health probe fails
- **THEN** it SHALL restore `<config_path>.bak` to `config.json` (or remove the newly created file when none existed), restore the prior `state.json`, re-apply the prior firewall plan, attempt to reload or restart the previous config, and return an error reporting rollback status.

#### Scenario: Subscription refresher runs after successful apply
- **WHEN** `Apply(ctx, st)` completes successfully and `Deps.SubRefresher` is configured
- **THEN** it SHALL invoke `SubRefresher.Refresh(ctx, st)` and record any refresh failure as a non-fatal warning without rolling back the healthy `sing-box` service.

### Requirement: One-shot initialization and consolidated status report
The `internal/service` package SHALL provide `Init(ctx, InitOptions)` for host probing, `sing-box >= 1.14` verification/install, ECDSA P-256 self-signed cert generation, initial config check, and service/schedule startup, and `Status(ctx)` for aggregating host, core, service, API, protocol, cert expiry, firewall, and subscription state.

#### Scenario: Init creates default primary protocols and starts services
- **WHEN** `Init(ctx, opts)` executes on an uninitialized host
- **THEN** it SHALL probe OS/arch/IP/kTLS, ensure `sing-box >= 1.14`, generate an ECDSA P-256 self-signed certificate, apply the rendered config with the 3 default primary protocols, install and start `sing-box` (and `sing-box-aio-sub` when enabled), and return a structured `InitResult`.

#### Scenario: Status aggregates runtime telemetry without failing on offline Control API
- **WHEN** `Status(ctx)` runs while the Control API is disabled or temporarily unreachable
- **THEN** it SHALL still return host, core, service, protocol, certificate expiry warning, firewall backend, and subscription summaries with the API status marked unavailable rather than aborting the entire report.

### Requirement: Protocol, port, and UDP port hopping management
The `internal/service` package SHALL provide `ProtoList`, `ProtoEnable`, `ProtoDisable`, `ProtoSet`, `ProtoResetUUID`, `PortSet`, `PortHopAdd`, `PortHopDel`, and `PortHopList`, applying every state mutation atomically and synchronizing UDP DNAT hopping rules with the firewall manager.

#### Scenario: Enabling or modifying a protocol atomically applies firewall and config
- **WHEN** `ProtoEnable`, `ProtoDisable`, `ProtoSet`, `ProtoResetUUID`, or `PortSet` mutates protocol configuration
- **THEN** it SHALL validate the target protocol and port, execute `Apply`, and return the structured result.

#### Scenario: UDP port hopping mutates Hysteria2 hop ranges and syncs firewall
- **WHEN** `PortHopAdd` or `PortHopDel` modifies a valid port or range for `hysteria2`
- **THEN** it SHALL deduplicate or remove the range idempotently, persist through `Apply`, and reflect the updated UDP DNAT rules in the firewall plan.

### Requirement: Certificate lifecycle, sync reload, alerts, and scheduling
The `internal/service` package SHALL orchestrate `CertList`, `CertInspect`, `CertSelfSign`, `CertProviderAdd`, `CertProviderDel`, `CertProviderList`, `CertImportLocal`, `CertImportRemote`, `CertSync`, `CertReload`, `CertScheduleSet`, `CertScheduleDisable`, `CertBind`, and `CertRemove`, persisting sync metadata even on partial failure, reloading affected services after validated updates, sending Telegram sync/failure/expiry alerts when enabled, and managing the `cert-sync` schedule unit.

#### Scenario: CertSync reloads services on change and dispatches Telegram alerts
- **WHEN** `CertSync` completes with an updated certificate or a sync failure and Telegram is enabled
- **THEN** it SHALL persist updated `state.json` metadata, run `CertReload` (config check + service reload) when active bound targets changed, and send formatted Telegram change, failure, or expiring-soon alerts without failing the sync if alert delivery errors.

### Requirement: Cloudflared tunnel, routing, ruleset sync, WARP, and external outbounds
The `internal/service` package SHALL manage the native `cloudflared` tunnel, routing presets and client options, ruleset providers/sync/schedules, server and custom rules with reordering, WARP registration/import/toggle, external outbounds, and IP strategy settings.

#### Scenario: Ruleset sync triggers atomic apply only when server rules reference updated sets
- **WHEN** `RouteRulesetSync` updates local `.srs`/`.mrs` caches
- **THEN** it SHALL call `Apply` when at least one enabled server or server-scoped custom rule references rulesets and at least one cache file was updated.

### Requirement: Core lifecycle, Control API, and subscription hooks
The `internal/service` package SHALL manage `sing-box` lifecycle (install, upgrade, start, stop, restart, reload, check, logs), Control API/Dashboard settings, `sub-server` configuration, and GitLab/Telegram push workflows through decoupled `SubscriptionRenderer` and `SubscriptionRefresher` interfaces.

#### Scenario: GitLab and Telegram push delegate rendering to injected SubscriptionRenderer
- **WHEN** `SubGitLabPush` or `SubTelegramPush` runs with `SubRenderer` configured
- **THEN** it SHALL render the subscription bundle via `SubRenderer.RenderBundle` and push files or messages via the configured `notify` client without importing `internal/subserver` or future client renderers.

### Requirement: Idempotent uninstall with optional purge
The `internal/service` package SHALL provide `Uninstall(ctx, UninstallOptions)` to stop and remove `sing-box` and `sing-box-aio-sub` services, disable `cert-sync` and `ruleset-sync` schedules, clean up isolated firewall tables/chains, remove generated `config.json` and `.bak`/`.tmp` files, preserve `state.json` and certificates by default, and delete `state.json`, certificate storage, and ruleset cache only when `Purge` is true.

#### Scenario: Default uninstall preserves state and certificates
- **WHEN** `Uninstall(ctx, UninstallOptions{Purge: false})` executes
- **THEN** it SHALL remove services, schedules, firewall namespace rules, and generated config artifacts while keeping `state.json`, managed certificates, and ruleset cache intact.

#### Scenario: Purge uninstall deletes state, certificates, and ruleset cache
- **WHEN** `Uninstall(ctx, UninstallOptions{Purge: true})` executes
- **THEN** it SHALL remove all default uninstall targets plus `state.json`, the managed certificate directory, and the ruleset cache directory, returning a detailed cleanup report.
