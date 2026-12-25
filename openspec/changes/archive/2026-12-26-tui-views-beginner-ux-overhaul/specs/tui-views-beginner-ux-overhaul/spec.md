# tui-views-beginner-ux-overhaul Specification

## Purpose

定义 `sing-box-aio` 全部 6 个 TUI 业务视图重构后的用户交互与呈现契约，涵盖小白欢迎引导页与一键极速部署、两步正向条件自定义部署、「部署成功 · 立即连接」订阅与二维码闭环、全站统一动作菜单与零无确认破坏性操作、条件表单 `WithHideFunc` 收口、CJK 显示列宽对齐与全中文状态徽章、每页及表单专属上下文帮助文案以及浅/深双终端回归测试保障。

## ADDED Requirements

### Requirement: Beginner welcome onboarding and instant-deploy closed loop
The dashboard view in uninitialized state SHALL present a centered beginner-friendly welcome onboarding card with plain-Chinese environment pre-check summary and two primary actions, executing zero-input deployment by default and displaying a complete connection card upon success.

#### Scenario: Uninitialized welcome screen avoids jargon and defaults to instant deploy
- **WHEN** `m.uninitialized` is `true` and the user views the dashboard
- **THEN** the view SHALL render a centered card titled with `欢迎使用 sing-box-aio`, summarize environment readiness in plain Chinese (including a reassuring note that port 443 conflicts are avoided automatically without affecting existing sites), omit internal terms such as `InitSystem`, `Arch`, `NAT64`, and `state.json`, and present two selectable options defaulting to `★ 一键极速部署（推荐，全自动零配置）` so pressing `Enter` starts `Service.Init` immediately with a centered multi-step `m.busySteps` progress card.

#### Scenario: Custom deployment uses two-step positive conditional form without Force on first run
- **WHEN** the user chooses `⚙ 自定义参数部署（进阶）`
- **THEN** the form SHALL split into Step 1 (basic settings with positive Chinese buttons: server name, auto-install sing-box, enable subscription server, and toggle to expand advanced options defaulting to `false`) and Step 2 (shown only via `huh.Group.WithHideFunc` when advanced options are expanded: SNI, subscription port, positive IPv6 compatibility toggle with conditional DNS64 field), and the overwrite option (`覆盖现有配置重新部署`) SHALL be hidden while `m.uninitialized == true`.

#### Scenario: Init success card presents protocols, warnings, subscription URL, QR code, and import guide
- **WHEN** `Service.Init` succeeds and `initSuccessMsg` is handled
- **THEN** the TUI SHALL render a `部署成功 · 立即连接` card containing friendly Chinese names and ports for enabled protocols, a highlighted warning block when warnings are present, the full copyable subscription URL, a terminal QR code (or a graceful hint to press `s` when terminal height is insufficient), a concise 3-step client import guide, and bottom hints for `Enter` (dashboard) and `s` (full subscription formats).

### Requirement: Unified action menu interaction and mandatory safety confirmations
All six business views SHALL adopt a unified, conflict-free navigation model where `a` opens a Chinese `openActionMenu` listing available actions for the current view or selected item, and every destructive operation requires explicit confirmation defaulting to cancel.

#### Scenario: Consistent navigation and action menus across all six views
- **WHEN** a user interacts with Dashboard, Protocols, Certs, Routing, Subscription, or Core views
- **THEN** `↑/↓` (`k/j`) SHALL move selection or scroll, `←/→` (`h/l`) SHALL switch sub-tabs or subscription formats, `Enter` SHALL trigger the primary action, `Space` SHALL toggle or cycle where applicable, and `a` SHALL open a Chinese `openActionMenu` exposing the view's full capabilities while eliminating conflicting single-letter triggers such as `h` for port hopping, `d` for instant rule deletion, `x` for instant service stop, and `t` for token rotation.

#### Scenario: Destructive operations default to cancel and uninstall uses a 3-choice selector
- **WHEN** the user triggers deleting a rule/outbound/certificate, stopping `sing-box`, disabling the subscription server, rotating the subscription token, resetting protocol credentials, overwriting state via import, or uninstalling
- **THEN** the TUI SHALL prompt with `openConfirmDialog` using Chinese labels and `defaultYes=false` (cancel focused by default), certificate deletion SHALL only ask force confirmation when the certificate is bound to active targets, and uninstall SHALL offer a 3-option selector (`取消卸载`, `仅卸载服务（保留配置与证书）`, `彻底卸载并清空全部数据`) followed by a final confirmation defaulting to cancel.

### Requirement: Conditional form groups with positive Chinese controls
Complex forms across protocols, certificates, routing, tunnels, and subscriptions SHALL use `huh.Group.WithHideFunc` to show only fields relevant to the user's current selection and provide clear Chinese button labels.

#### Scenario: External outbound form hides irrelevant protocol fields
- **WHEN** the user opens the external outbound creation form and selects a protocol type such as `socks`, `http`, `wireguard`, `vless`, `hysteria2`, `anytls`, or `shadowsocks`
- **THEN** only the base group and the field group(s) required for the selected protocol SHALL be shown, TLS verification SHALL use a positive switch (`验证 TLS 证书`, default enabled), and WireGuard/VLESS/Hysteria2 fields SHALL remain hidden when not selected.

#### Scenario: Certificate provider, remote import, WARP, protocol edit, and notify forms hide irrelevant fields
- **WHEN** the user opens certificate provider, remote import, WARP, protocol edit, GitLab, or Telegram forms
- **THEN** irrelevant fields (such as DNS-01/Origin CA fields under ACME HTTP-01, S3 fields under HTTP/WebDAV, manual WARP import fields under auto-register, and advanced protocol tuning before opting in) SHALL be hidden via `WithHideFunc`, and GitLab/Telegram edit forms SHALL explicitly inform the user to re-enter the token when modifying settings.

### Requirement: CJK-aligned tables, unified Chinese status badges, and contextual help specs
All views SHALL render tables aligned by terminal display width with consistent Chinese status badges and register plain-Chinese `helpSpec` entries for each view and major form.

#### Scenario: Tables align CJK columns and use unified Chinese badges without nested backgrounds
- **WHEN** any table or status summary is rendered in light or dark terminal themes
- **THEN** column padding SHALL use `padVisualRight` instead of `fmt.Sprintf("%-Ns", ...)`, active rows SHALL use `▸ ` and foreground accent styling without nested outer `Background`, and status badges SHALL consistently use Chinese terms (`运行中`/`已停止`, `已启用`/`已禁用`, `正常`/`预警`/`异常`, `已缓存`/`未缓存`).

#### Scenario: Every view and primary form binds a plain-Chinese helpSpec
- **WHEN** the user presses `F1` (or `?` outside forms) on any view or inside a major form
- **THEN** the help overlay SHALL display the matching plain-Chinese `helpSpec` describing the current page or form and its key actions without exposing internal code identifiers or losing active form drafts.
