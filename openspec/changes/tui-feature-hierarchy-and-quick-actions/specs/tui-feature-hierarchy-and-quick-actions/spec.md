# tui-feature-hierarchy-and-quick-actions Specification

## Purpose

为 `sing-box-aio` 全站 6 大 TUI 业务视图建立统一的 L1（高频直出胶囊按钮）/ L2（`更多操作 a` 专业菜单）/ L3（默认取消二次确认的高危隔离操作）展示规范，新增原子自动折行工具栏原语 `renderToolbarWrap`，直显分流档位与通用订阅链接，并让所有高频安全操作支持鼠标单击与快捷键一步直达，同时保持全终端多尺寸对齐与高危操作防误触。

## ADDED Requirements

### Requirement: Wrapping toolbar primitive for L1 action capsules
`internal/tui/layout.go` SHALL provide `renderToolbarWrap(maxW int, btns ...string) string` to arrange `btnPrimary` and `btnSecondary` capsules horizontally and wrap at button boundaries when `maxW` is tight, without truncating labels or splitting private hit-marker sequences.

#### Scenario: Narrow terminal wraps toolbar cleanly without clipping or overflow
- **WHEN** a view with multiple L1 buttons renders at `80x24`
- **THEN** `renderToolbarWrap` SHALL wrap buttons across lines at button boundaries, keep the footer anchored on the last row, and preserve clickable hit zones for every button.

### Requirement: L2 menu consolidation and L3 safety isolation
Low- and medium-frequency actions (L2) SHALL remain accessible in `更多操作 a` without feature removal. Destructive actions (L3) such as stopping services, uninstalling, deleting certificates/rules/outbounds, overwriting imports, resetting credentials, or rotating tokens SHALL stay isolated behind menus and default-cancel confirmation dialogs.

#### Scenario: Destructive actions never trigger directly from L1 buttons
- **WHEN** a user opens any of the 6 primary views
- **THEN** stop, uninstall, delete, overwrite import, reset credential, and rotate token actions SHALL NOT appear as single-click direct L1 buttons and SHALL require default-cancel confirmation before execution.

### Requirement: Dashboard view surfaces subscription URL, routing tier, and L1 bar
The dashboard subscription card SHALL display the universal subscription URL (when available) and active routing preset (`极简 / 均衡推荐 / 精细全分组`). The dashboard SHALL expose clickable L1 buttons `dash:copy` (`c`), `dash:sub`, `dash:preset`, `dash:reload`, `dash:doctor` (`d`), and `dash:menu` (`a`).

#### Scenario: User copies link or switches routing tier from dashboard
- **WHEN** the dashboard renders at `120x36` or `220x52`
- **THEN** the subscription card SHALL show the active routing preset and URL, `dash:copy` or `c` SHALL emit an OSC 52 clipboard command, and `dash:preset` SHALL open the three-tier preset menu.

### Requirement: Subscription view surfaces routing tier and quick actions
The subscription view SHALL display the active routing preset with adblock status, expose `sub:copy` (`c`), `sub:preset`, and `sub:menu` (`a`), and conditionally expose `sub:push` when GitLab or Telegram push is enabled. Switching a tier via `sub:preset` SHALL refresh the snapshot and right-side preview automatically.

#### Scenario: User switches routing preset directly from the subscription view
- **WHEN** the user opens `5 订阅与通知` and clicks `sub:preset`
- **THEN** the TUI SHALL open a menu offering `minimal`, `balanced`, and `full` tiers, and confirming a selection SHALL apply the preset and refresh the subscription preview.

### Requirement: Protocols and certificates views expose context-aware L1 actions
`2 协议与端口` SHALL dynamically label `proto:toggle` as `配置并启用 Space` when unconfigured (`!Enabled && !Ready`) or `启停切换 Space` otherwise, and expose `proto:edit` (`e`), `proto:randport`, and `proto:menu` (`a`). `3 证书中心` SHALL expose `cert:add` (concise add/import/self-sign submenu), `cert:bind`, `cert:sync`, and `cert:menu` (`a`).

#### Scenario: Protocols view adapts primary button label to selected protocol state
- **WHEN** a user selects an unconfigured protocol versus an enabled or ready protocol at `120x36`
- **THEN** `proto:toggle` SHALL read `配置并启用 Space` for unconfigured protocols and `启停切换 Space` for enabled or ready protocols, and `proto:edit` / `proto:randport` SHALL remain directly clickable.

### Requirement: Routing view renames preset nav and exposes per-subpage L1 actions
`4 分流与隧道` SHALL rename its first secondary navigation entry from `分流预设` to `分流档位` and show `更多操作 a` in the sidebar. Each subpage SHALL expose direct L1 buttons: `route:adblock`, `route:final`, `route:ipmode` (profile); `route:rs:sync`, `route:rs:source` (rulesets); `route:add`, `route:menu` (rules/outbounds, including empty states); and `route:warp`, `route:tunnel` (WARP/tunnel).

#### Scenario: Routing subpages expose expected direct L1 hit zones
- **WHEN** a user navigates each routing subpage at `120x36` or `220x52`
- **THEN** the first navigation label SHALL read `分流档位`, and the active subpage SHALL render all specified L1 hit zones cleanly without marker residue.

### Requirement: Core view exposes safe per-subpage L1 actions
`6 内核与维护` SHALL show `更多操作 a` in the sidebar and expose safe L1 buttons per subpage: `core:reload`, `core:restart`, `core:check`, `core:upgrade` (service); `core:logs` (logs); `core:api` (API); and `core:export`, `core:override` (state/maintenance). `syncViewports()` SHALL account for the log refresh button row so oversized logs never overflow the footer.

#### Scenario: Core service and logs subpages fit viewport with direct L1 actions
- **WHEN** the core view renders service and logs subpages at `80x24`, `120x36`, and `220x52`
- **THEN** the specified L1 buttons SHALL be clickable and oversized log payloads SHALL stay clamped inside the viewport above the anchored footer.
