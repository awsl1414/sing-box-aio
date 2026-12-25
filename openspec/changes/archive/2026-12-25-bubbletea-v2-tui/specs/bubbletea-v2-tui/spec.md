# bubbletea-v2-tui Specification

## Purpose

定义 `sing-box-aio` 基于 Bubble Tea v2（`charm.land/*/v2`）的一等公民交互式终端界面契约，确保其与 CLI 功能 100% 对等、所有状态变更统一委托给 `internal/service.Service`、订阅预览复用 `internal/render`，并在主入口 `cmd/sing-box-aio/main.go` 通过 `cli.Options.RunTUI` 挂载。

## ADDED Requirements

### Requirement: Charm v2 dependency compliance
The `internal/tui` package and `go.mod` SHALL exclusively use the modern Charm v2 module paths (`charm.land/bubbletea/v2`, `charm.land/bubbles/v2`, `charm.land/lipgloss/v2`, `charm.land/huh/v2`) and MUST NOT import or directly depend on legacy v1 `github.com/charmbracelet/{bubbletea,bubbles,lipgloss,huh}` modules.

#### Scenario: Static import check rejects legacy Charm v1 paths
- **WHEN** `go.mod` and all Go source files under `internal/tui/` are scanned for `github.com/charmbracelet/(bubbletea|bubbles|lipgloss|huh)`
- **THEN** zero matches SHALL be reported and `Model.View()` SHALL return `tea.View` constructed with `tea.NewView(...)`.

### Requirement: Zero business logic coupling in TUI layer
The `internal/tui` package MUST delegate all state mutations, atomic applies, service lifecycle controls, certificate syncing, routing changes, and push deliveries to `internal/service.Service`, and MUST use `internal/render` strictly for read-only subscription and QR previews.

#### Scenario: Protocol toggle delegates to Service
- **WHEN** a user enables or disables a protocol from the Protocols view
- **THEN** the TUI SHALL dispatch an asynchronous `tea.Cmd` calling `Service.ProtoEnable` or `Service.ProtoDisable` and SHALL NOT write `state.json` or `config.json` directly.

### Requirement: Dashboard status aggregation and quick initialization
The Dashboard view SHALL display host OS/arch/public IP/kTLS, `sing-box` version and service state, Control API connection count, enabled protocols and ports, certificate expiry warnings (within the configured warning window, default 14 days), and subscription service status, while offering quick initialization when `state.json` does not exist.

#### Scenario: Missing state offers one-key initialization
- **WHEN** the TUI loads and `Service.Status` reports `state_not_found`
- **THEN** the Dashboard SHALL render an uninitialized notice and allow triggering `Service.Init` via keyboard shortcut with confirmation.

#### Scenario: Expiring certificate renders warning banner
- **WHEN** `StatusReport.ExpiringCerts` is non-empty
- **THEN** the Dashboard SHALL display a prominent warning banner listing affected certificate tags and remaining days.

### Requirement: Full feature parity across all six management views
The TUI SHALL provide six interactive views covering Protocols & Ports (all 8 protocols, params, UUID reset, Hy2/TUIC port hopping), Certificates (self-sign, providers, local/remote import, sync/reload, schedule, bind, remove), Routing & Tunnel (presets, rulesets, cloudflared, WARP, rules, outbounds, IP strategy), Subscription & Notify (read-only previews, sub-server, GitLab/Telegram), and Core & Maintenance (lifecycle, logs, API/Dashboard, state export/import, override, uninstall).

#### Scenario: Subscription view switches across read-only render formats
- **WHEN** the user cycles subscription preview formats in the Subscription view
- **THEN** the TUI SHALL render Sing-box 1.14+ JSON, Mihomo `.mrs` YAML, share URIs, Base64, and UTF-8 QR code outputs using `internal/render`.

#### Scenario: Uninstall requires explicit confirmation
- **WHEN** the user triggers uninstall (preserve config or `--purge`) in the Core & Maintenance view
- **THEN** the TUI SHALL open a `huh/v2` confirmation form and only call `Service.Uninstall` after explicit confirmation.

### Requirement: Keyboard navigation, responsive layout, async commands, and feedback
The TUI SHALL support full keyboard navigation (`1`-`6`, `tab`/`shift+tab`, `j`/`k`/arrows, `enter`/`space`, `r`, `?`, `esc`, `q`/`ctrl+c`), adapt layout to terminal `tea.WindowSizeMsg` dimensions, execute all service calls asynchronously via `tea.Cmd`, and display non-intrusive success/error toast notifications without panicking on errors or narrow terminals.

#### Scenario: Service error surfaces in notification banner without crashing
- **WHEN** an asynchronous `tea.Cmd` returns an error from `Service`
- **THEN** the TUI SHALL clear the busy spinner, display the error message in the status banner, and keep the interface responsive for further input.

#### Scenario: Main entry mounts TUI on RunTUI hook
- **WHEN** `cmd/sing-box-aio/main.go` constructs `cli.Options`
- **THEN** `Options.RunTUI` SHALL invoke `tui.Run(ctx, tui.Options{StatePath: o.StatePath, BuildInfo: o.BuildInfo})`.
