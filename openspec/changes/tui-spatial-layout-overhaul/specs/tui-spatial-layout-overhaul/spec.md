# tui-spatial-layout-overhaul Specification

## Purpose

规范 `sing-box-aio` 交互式 TUI 的全局空间骨架、超宽屏画布上限、严格视口高度预算、宽窄屏自适应等高双栏布局、统一胶囊按钮与子标签条样式、动作菜单两列齐整排版以及面向中文用户的枚举展示规则，彻底消除底栏被挤出屏幕、超宽屏右侧留白失衡与控件风格割裂问题。

## ADDED Requirements

### Requirement: Responsive canvas width cap and full-width chrome
The TUI layout SHALL render header, divider, main tab bar, and footer across the full terminal width `w`, while capping the main body content canvas at `min(w, 168)` and horizontally centering it when `w > 168`.

#### Scenario: Ultra-wide terminal centers capped content canvas
- **WHEN** the terminal width is `220` and height is `55`
- **THEN** the header and footer SHALL span the terminal chrome while the main body cards are constrained within the `168`-column canvas width and centered with balanced left and right margins.

### Requirement: Strict viewport height budget keeping footer visible
The `Model` SHALL compute `availBodyHeight()` by subtracting the exact rendered heights of header, tab bar, optional notice banner, and footer from `m.height`, synchronize `subViewport`, `logViewport`, and `coreOverride` dimensions accordingly, and keep non-modal body output within `availBodyHeight()`.

#### Scenario: All six views fit terminal height without pushing footer off-screen
- **WHEN** any of the six primary views (including routing sub-tabs, core sub-tabs, and oversized subscription/log payloads) is rendered at `80x24`, `120x36`, or `220x55`
- **THEN** the total line count of the rendered view SHALL be `<= m.height` and the final line SHALL contain the footer keycap indicators (`F1` / `F2` or compact equivalents).

### Requirement: Adaptive equal-height split cards and unified button styling
For `contentW >= 112`, the six primary views SHALL arrange primary lists and detail/summary panels in equal-height side-by-side cards via `renderCardSized` and `joinSplit`, and gracefully stack vertically when `contentW < 112`. Interactive action buttons SHALL use `btnPrimary` and `btnSecondary` capsule styles without raw square brackets, and secondary sub-tab bars SHALL render via `renderSubTabBar` with the action button separated to the right.

#### Scenario: Wide views align sibling card bottoms and preserve clickable hit zones
- **WHEN** protocols, certs, routing, and subscription views render at `220x55`
- **THEN** sibling left and right cards SHALL share identical visual height, existing `zones.mark(...)` IDs SHALL remain clickable, and routing/core sub-tab action buttons SHALL sit right-aligned apart from the sub-tab items.

### Requirement: Aligned action menus and localized Chinese labels
Action menus in `internal/tui/modals.go` SHALL show one concise header line plus at most one short description line without duplicated stacked subtitles, align all `—` description separators at the same visual column via `padVisualRight`, and style modal footer actions with `btnSecondary`. User-facing protocol, routing, and subscription enumerations SHALL display clear Chinese labels (`主力`, `扩展`, `内置自签`, `TCP+UDP`, `均衡推荐 (balanced)`, `代理 (proxy)`, `直连 (direct)`, `IPv4 优先`, `无 TLS (HTTP)`, etc.).

#### Scenario: Action menu aligns description separators across varying label widths
- **WHEN** an action menu contains items with different CJK/ASCII label widths and descriptions
- **THEN** every item's `—` separator SHALL start at the same visual column and the modal header SHALL NOT repeat redundant instruction lines.

#### Scenario: Protocol and routing views replace raw internal enum tokens
- **WHEN** protocols, routing profile, and subscription views render configured state
- **THEN** raw standalone enum tokens such as `primary`, `extension`, and untranslated `both` / `prefer_ipv4` SHALL be rendered as localized Chinese labels.
