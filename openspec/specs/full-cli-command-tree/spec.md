# full-cli-command-tree Specification

## Purpose

定义 `sing-box-aio`（`sbaio`）的全量一等公民 Cobra CLI 子命令树、`sub-server` 独立常驻订阅服务守护入口及 `internal/service` 默认订阅桥接契约，确保全部 13 组核心运维命令具备统一的 `--json` 机器可读信封、稳定退出码、非交互幂等性、`--yes` 危险操作保护以及 `SIGHUP` 热重载与优雅关闭能力。

## Requirements

### Requirement: Default subscription renderer and service wiring bridge
The `internal/service` package SHALL provide `DefaultSubscriptionRenderer`, `NewWiredService(statePath)`, `SubServerSetTLS`, `ProtoSet`, and `ProtoResetAll` in `sub_bridge.go`.

#### Scenario: DefaultSubscriptionRenderer produces complete bundle
- **WHEN** `DefaultSubscriptionRenderer.RenderBundle(ctx, st)` is invoked on a valid state
- **THEN** it SHALL return a `SubscriptionBundle` containing `SingBoxJSON`, `MihomoYAML`, `URIsText`, `URIsBase64`, `SummaryText`, and GitLab `Files` (`sing-box.json`, `mihomo.yaml`, `sub.txt`, plus non-empty `links.txt`, and fixed IPv4-only artifacts `sing-box-v4.json`, `mihomo-v4.yaml`, `sub-v4.txt`, and non-empty `links-v4.txt`).

#### Scenario: SubServerSetTLS configures cert_ref mode safely
- **WHEN** calling `SubServerSetTLS(ctx, "cert_ref", "", publicURL)`
- **THEN** it SHALL return a validation error with exit code `3`.
- **WHEN** calling `SubServerSetTLS(ctx, "cert_ref", "managed-tag", publicURL)` where `"managed-tag"` exists in managed certificates
- **THEN** `state.Subscription.Server.TLSMode` SHALL become `"cert_ref"` and `CertRef` SHALL become `"managed-tag"`.

### Requirement: Complete first-class CLI command tree with uniform JSON envelope and exit codes
The `internal/cli` package SHALL register all top-level commands (`init`, `status`, `doctor`, `self-update`, `proto`, `port`, `cert`, `tunnel`, `route`, `sub`, `sub-server`, `core`, `state`, `uninstall`, `version`, `completion`) while preserving `Options` backward compatibility and adding an optional `ServiceFactory` hook.

#### Scenario: Global --json envelope and stable exit codes
- **WHEN** any subcommand succeeds with `--json`
- **THEN** stdout SHALL contain a single JSON envelope `{"ok": true, "data": ...}` and exit code SHALL be `0`.
- **WHEN** any subcommand fails due to invalid arguments/flags, validation errors, missing resources, or system errors
- **THEN** exit code SHALL be `2` (usage), `3` (validation), `4` (not found), or `1` (system) respectively, and `--json` mode SHALL emit `{"ok": false, "error": {"code": ..., "message": ...}}` on stdout.

#### Scenario: Init and status commands operate non-interactively
- **WHEN** invoking `init` with flags (`--version`, `--beta`, `--skip-core-install`, `--sni`, `--hostname-tag`, `--sub-port`, `--no-sub-server`, `--enable-ktls`)
- **THEN** it SHALL invoke `Service.Init` and output human-readable summary or `--json` envelope.
- **WHEN** invoking `status`
- **THEN** it SHALL invoke `Service.Status` and display core version, service state, API connectivity, protocols/ports, certificate expiry warnings, firewall backend, and subscription status.

#### Scenario: Proto and port commands cover all 8 protocols and UDP hopping
- **WHEN** invoking `proto list`, `proto enable <name>`, `proto disable <name>`, `proto set <name> [flags]`, or `proto reset-uuid [--proto <name>]`
- **THEN** `proto set` SHALL support `port`, `sni`, `uuid`, `password`, `path`, `cert-ref`, `obfs-type`, `obfs-password`, `obfs-min-packet-size`, `obfs-max-packet-size`, `bbr-profile`, `hop-interval-max`, `tls`, `cdn-host`, `cdn-addresses`, `username`, `quic`, `stls-password`, `ss-method`, `ss-password`, and `ech-enabled`.
- **WHEN** invoking `port set <proto> <port>` or `port hop add|del|list <proto> [port-or-range]`
- **THEN** it SHALL delegate to `Service.PortSet` / `PortHopAdd` / `PortHopDel` / `PortHopList`.

#### Scenario: Cert management commands cover lifecycle, remote imports, sync, and binding
- **WHEN** invoking `cert list`, `cert inspect <tag>`, `cert self-sign`, `cert provider add|del|list`, `cert import local|http|webdav|s3 <tag>`, `cert set-domain <tag> <domain>`, `cert sync`, `cert reload`, `cert schedule set|disable`, `cert bind <target> <tag>`, or `cert del <tag> [--force]` (aliases `rm`, `delete`)
- **THEN** each subcommand SHALL delegate cleanly to the corresponding `Service` method and enforce validation and JSON/human formatting, and `cert sync` SHALL exit with code `1` whenever any synced item reports an error while still printing or embedding the full sync report.

#### Scenario: Tunnel and route commands cover cloudflared, rulesets, rules, WARP, outbounds, and IP strategy
- **WHEN** invoking `tunnel cloudflared set|enable|disable` or `route preset|ruleset|server-rule|custom-rule|client-opt|warp|outbound|ip-strategy|nat64`
- **THEN** each subcommand SHALL validate inputs, preserve `--scope server|client|both` on `custom-rule`, emit a unified `route client-opt set --json` payload (`profile`, `network`, `warnings`), and delegate to the corresponding `Service` method.

#### Scenario: Subscription show supports all 5 output formats and push integrations
- **WHEN** invoking `sub show --format <uri|sbox|mihomo|base64|qr> [--ipv6 <auto|true|false>] [--ip-mode <auto|v4|v6|both>] [--proto <name>] [--public-url <url>]`
- **THEN** it SHALL render the corresponding client subscription format locally via `internal/render`, rejecting unknown formats, invalid `--ipv6`, or invalid `--ip-mode` values with exit code `2`.
- **WHEN** invoking `sub server enable|disable|rotate-token|set-port|set-tls`, `sub gitlab set|push|disable`, or `sub telegram set|push|disable`
- **THEN** it SHALL delegate to `Service` and support `--cert-ref` and `--public-url` on `sub server set-tls`.

#### Scenario: Core management and state override edit
- **WHEN** invoking `core install|upgrade|start|stop|restart|reload|check|sync-firewall|logs [-f]` or `core api enable|disable|dashboard`
- **THEN** each subcommand SHALL delegate to `Service` and return structured status/output; `core logs -f` SHALL stream logs directly via `StreamCoreLogs` and reject `--follow --json` with exit code `2`.
- **WHEN** invoking `state override edit` in a non-TTY environment
- **THEN** it SHALL fail with exit code `2` and explain how to use `state override set <json-or-file>`.

#### Scenario: Version and shell completion remain compatible
- **WHEN** invoking `version` or `completion bash|zsh|fish`
- **THEN** existing output and exit code contracts SHALL be preserved, and completion scripts SHALL register completion aliases for `sbaio` alongside `sing-box-aio`.

### Requirement: Dangerous uninstall operation protection
The `uninstall [--purge]` command SHALL guard against accidental destructive execution.

#### Scenario: Non-TTY uninstall without --yes is rejected
- **WHEN** invoking `uninstall` (with or without `--purge`) in a non-TTY environment without `--yes`
- **THEN** the command SHALL refuse to execute, exit with code `2` (`confirmation_required`), and SHALL NOT call `Service.Uninstall`.

#### Scenario: Uninstall with --yes executes cleanup
- **WHEN** invoking `uninstall --yes` or `uninstall --purge --yes`
- **THEN** the command SHALL execute `Service.Uninstall` with matching `Purge` option and emit human-readable or `--json` result.

### Requirement: Standalone sub-server daemon lifecycle and SIGHUP hot reload
The `sub-server` command SHALL launch `internal/subserver.Server` as a long-running process supporting graceful signal shutdown and hot reload.

#### Scenario: Context cancellation or SIGINT/SIGTERM shuts down gracefully
- **WHEN** `sub-server` starts with a valid `state.json` and later receives `SIGINT`, `SIGTERM`, or context cancellation
- **THEN** it SHALL gracefully shut down the HTTP/TLS listener and exit with code `0`.

#### Scenario: SIGHUP triggers in-memory cache and certificate reload
- **WHEN** `sub-server` receives `SIGHUP` while running
- **THEN** it SHALL invoke `srv.Reload()` to refresh subscription snapshots and certificates without terminating the server process.
