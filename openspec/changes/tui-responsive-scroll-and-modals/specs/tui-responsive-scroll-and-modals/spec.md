# tui-responsive-scroll-and-modals Specification

## Purpose

为 `sing-box-aio` 的 Bubble Tea v2 TUI 建立统一的垂直滚动视口原语、模态框精确高度预算原语与非挤压单行通知状态条，彻底解决 `80x24` 等窄矮终端下的长表单盲操、一级页面下半区裁切、动作菜单及 `F1` 帮助浮层底边框丢失与通知横幅跨页挤压闪烁问题。

## ADDED Requirements

### Requirement: Unified modal height budget and action menu full borders
Action menus, standard forms, and the `F1` help overlay SHALL compute body line budgets through a shared `modalMaxBodyLines(availH, fixedChromeLines int) int` primitive instead of hardcoded `h-N` magic numbers, and SHALL compact vertical modal padding when `availH <= 22` so complete rounded borders (`╭───╮` through `╰───╯`) and bottom action buttons remain visible at `80x24` and shorter terminals.

#### Scenario: Twelve-item action menu renders complete borders at 80x24
- **WHEN** an action menu with 12 items opens in an `80x24` terminal and the user navigates to the top, middle, and bottom items
- **THEN** the rendered overlay height SHALL not exceed available body height, both top (`╭`) and bottom (`╰`) rounded borders and the `帮助 F1 / 取消 Esc` buttons SHALL remain visible in every scroll position, and scroll indicators SHALL accurately report remaining items above and below.

### Requirement: Scrollable standard forms with focus auto-follow and pinned footer
Standard multi-field forms (`formKindStandard`) SHALL render their field body inside a scrollable viewport when natural form height exceeds `modalMaxBodyLines`, pinning the top header and the bottom submit/prev/help/cancel button bar at all times.

#### Scenario: Long multi-field form follows focused field and keeps submit bar visible at 80x24
- **WHEN** a multi-field form (such as editing `VMess-WS` or importing an S3 certificate) is opened at `80x24` and the user presses `Tab` repeatedly to move focus past the initial visible fields
- **THEN** the form viewport SHALL automatically adjust `scrollOffset` so the focused field (including its `┃` cursor or highlighted option) remains inside the visible window, the top title and bottom `确认提交 Enter / 帮助 F1 / 取消 Esc` button bar SHALL remain visible, overflow indicators (`↑ 上方还有内容` / `↓ 下方还有内容 (XX%)`) SHALL be shown, and mouse hitboxes SHALL only exist for visible lines after scrolling.

#### Scenario: Form mouse wrapper has no redundant field type assertions
- **WHEN** `internal/tui/form_mouse.go` implements `WithTheme`, `WithKeyMap`, `WithWidth`, `WithHeight`, and `WithPosition`
- **THEN** the return values from `cf.inner.With*` SHALL be assigned directly without redundant `.(huh.Field)` type assertions.

### Requirement: Scrollable F1 help overlay with zero state loss
The `F1` help overlay SHALL keep its title, context navigation strip, and bottom `← 上一页 / 下一页 → / 关闭 Esc` toolbar pinned while placing help body content inside a scrollable viewport when content exceeds available height.

#### Scenario: L1 and L2 help overlays stay intact at 80x24 and restore active form
- **WHEN** the user presses `F1` from the dashboard (L1) or inside an active form (L2) at `80x24`, scrolls with `↑/↓`, `j/k`, `PgUp/PgDn`, or mouse wheel, and dismisses with `Esc`
- **THEN** the help overlay SHALL display complete borders and the `← 上一页 / 下一页 → / 关闭 Esc` buttons at all scroll positions, scrolling SHALL reveal lower help entries and tips, and dismissing L2 help SHALL restore the active form and unsaved draft without loss. When help content fits without overflow, mouse wheel SHALL continue stepping between help pages.

### Requirement: Page-level vertical scroll container for stacked narrow views
The top-level layout SHALL maintain per-tab vertical scroll state (`pageScroll`) and wrap overflowing non-embedded-viewport views through the shared `sliceScrollWindow` primitive, rendering a single-line scroll position indicator only when content exceeds available height.

#### Scenario: Overflowing dashboard and stacked tabs reveal lower cards and borders at 80x24
- **WHEN** the user views any primary tab whose stacked natural height exceeds `availH` at `80x24` and scrolls via `PgDn`/`PgUp` (and `j/down`/`k/up` or mouse wheel on the dashboard)
- **THEN** scrolling to the bottom SHALL reveal the complete bottom borders (`╰───╯`) of lower cards, scrolling on the dashboard SHALL expose all 6 quick action buttons and lower summary cards, clipped/scrolled-out buttons SHALL NOT retain active mouse hitboxes, and views that already fit at `160x45` SHALL render zero scroll indicator lines.

### Requirement: Compact single-line notice bar with automatic tab-switch clearing
Global notification banners SHALL render as a single borderless line (constant height `1`), clear `noticeOK` notifications after `3.5s` (retaining `8s` for `noticeWarn` and `noticeErr`), and automatically clear stale `noticeOK` notices when switching top-level tabs while preserving unread warnings and errors.

#### Scenario: Switching tabs clears stale success notice without shrinking content by three lines
- **WHEN** a `noticeOK` notice is active and the user inspects its height or switches to another top-level tab
- **THEN** the rendered notice bar SHALL occupy exactly 1 line with no box border, switching top-level tabs SHALL clear `noticeOK`, and active `noticeWarn` or `noticeErr` notices SHALL remain visible until cleared manually or expired after `8s`.
