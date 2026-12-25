# tui-full-viewport-adaptive-layout Specification

## Purpose

升级 `sing-box-aio` 交互式 TUI 的统一布局架构，消除超宽终端左右大块留白断层与底部半屏空白，引入宽屏左侧竖排/窄屏顶部横排自适应二级导航原语 `renderSidebarWorkspace` 与通用居中原语 `centerBlock`，实现全终端边缘齐平、全高工作区填充、无无谓文本截断与居中二维码展示，同时严格保持底栏锚定可见与既有鼠标热区兼容。

## ADDED Requirements

### Requirement: Full-viewport edge-to-edge canvas and full-height workspace filling
The TUI layout system SHALL set `layoutContext.contentW = termW` so that the header, tab bar, optional notice banner, primary workspace cards, and footer align flush across columns `0..termW-1` without a centered `168`-column cap. Primary workspace card groups SHALL fill `ctx.bodyH` between the top chrome and bottom footer while keeping total rendered line count `<= m.height` with the footer anchored on the last row.

#### Scenario: Ultra-wide terminal renders flush full-width and full-height workspace
- **WHEN** any primary view is rendered at `120x36`, `160x44`, or `220x52`
- **THEN** the workspace outer borders SHALL span the full terminal width (within `<= 2` columns tolerance), fill the available vertical height `ctx.bodyH`, and keep the footer visible on the final line without overflow or clipping.

### Requirement: Responsive sidebar workspace primitive for secondary navigation
`renderSidebarWorkspace` SHALL serve both `4 分流与隧道` and `6 内核与维护`. When `w >= 100`, it SHALL render a `22`-column full-height left vertical sidebar (with `▸` active marker, lower action capsule, and summary) beside the right main workspace. When `w < 100`, it SHALL switch to a compact top horizontal sub-tab bar. Existing `route:sub:*` and `core:sub:*` hit zone IDs SHALL remain clickable in both modes.

#### Scenario: Wide screens show vertical sidebar and narrow screens show horizontal sub-tabs
- **WHEN** routing (`routeSubCount = 6`) or core (`coreSubCount = 4`) views render at `120x36` or `220x52`
- **THEN** a left vertical sidebar SHALL display all sub-navigation entries with `▸` active indicator and lower action capsule, and every `route:sub:*` / `core:sub:*` zone SHALL hit cleanly.
- **WHEN** the same views render at `80x24`
- **THEN** the primitive SHALL automatically render a horizontal top sub-tab bar and keep every `route:sub:*` / `core:sub:*` zone clickable and unclipped.

### Requirement: Centered block primitive, untruncated wide content, and QR centering
`centerBlock(content string, width, height int) string` SHALL unify centering for QR codes, empty states, success cards, and overlays. On wide screens, protocols, certificates, routing, and subscription views SHALL expand column widths dynamically to avoid unnecessary ellipsis truncation. The subscription view SHALL omit duplicated title wording in the left body and center the QR block symmetrically inside the remaining left-pane space.

#### Scenario: Subscription view displays full URL and horizontally centered QR on wide screen
- **WHEN** the subscription view renders at `160x44` or `220x52`
- **THEN** the full subscription URL SHALL appear without `...` / `…` truncation, the left pane body SHALL NOT repeat the card title phrase unnecessarily, and the embedded QR block SHALL be centered horizontally with left/right margin difference `<= 2` columns.

### Requirement: Exact viewport synchronization and unified modal capsule styling
`syncViewports()` SHALL calculate `subViewport`, `logViewport`, and `coreOverride` dimensions from the exact remaining area after accounting for sidebars, horizontal sub-tab bars, notice banners, and card chrome. Modal and help overlay footer actions SHALL use unified `btnPrimary` / `btnSecondary` capsule buttons without raw bracket delimiters.

#### Scenario: Core logs and override previews fill available sidebar workspace
- **WHEN** core logs or state maintenance override previews render with oversized payloads at `80x24`, `120x36`, `160x44`, or `220x52`
- **THEN** the viewports SHALL use the exact right-area dimensions after sidebar deduction and keep the footer anchored on the last terminal line.
