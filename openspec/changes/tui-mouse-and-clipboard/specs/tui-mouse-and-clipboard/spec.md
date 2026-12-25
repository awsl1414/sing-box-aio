# tui-mouse-and-clipboard Specification

## Purpose

为 `sing-box-aio` 的 Bubble Tea v2 交互式 TUI 建立零依赖、并发安全、无硬编码坐标的原生鼠标交互体系，统一可点击动作菜单与安全确认弹窗，严格隔离层叠态防止点击穿透，并提供 OSC 52 一键复制与无冲突自由划词模式切换能力。

## ADDED Requirements

### Requirement: Zero-dependency concurrent-safe hitbox registry
The TUI SHALL implement `hitRegistry` in `internal/tui/mouse.go` using zero-width private CSI markers (`\x1b[9991;<num>z` and `\x1b[9992;<num>z`) with `sync.RWMutex` protection and nil-safe methods.

#### Scenario: Markers add zero visual width and are completely stripped
- **WHEN** `zones.mark(id, content)` wraps styled CJK or ASCII text and `zones.scanAndStrip(raw)` runs at the end of `renderLayout()`
- **THEN** `lipgloss.Width(zones.mark("id", "中文按钮"))` SHALL equal `lipgloss.Width("中文按钮")`, the stripped output SHALL contain zero `\x1b[9991;` or `\x1b[9992;` sequences even when a line was truncated, and `hitAt(x, y)` SHALL return exact visual bounding boxes.

#### Scenario: Innermost nested region wins hit testing
- **WHEN** a button zone is rendered inside a modal container zone
- **THEN** `hitAt(x, y)` on the button coordinates SHALL return the button zone ID, while `hitAt(x, y)` on the non-button area inside the container SHALL return the container zone ID.

### Requirement: Safe mouse capture toggle for native terminal selection
The TUI SHALL enable `tea.MouseModeCellMotion` by default and allow toggling between `tea.MouseModeCellMotion` and `tea.MouseModeNone` via `F2`, `ctrl+g`, or clicking the footer mouse capsule, without using `ctrl+m`.

#### Scenario: Toggling mouse mode during form input preserves drafts
- **WHEN** a standard form contains user input and the user presses `F2`, `ctrl+g`, or clicks `footer:mouse`
- **THEN** `View().MouseMode` SHALL toggle between `tea.MouseModeCellMotion` and `tea.MouseModeNone` without clearing the active form or losing draft text, and pressing `Enter` SHALL never toggle mouse mode.

### Requirement: Clickable modals under unified activeForm
The TUI SHALL keep `m.form` (`*activeForm`) as the single modal source of truth while providing native clickable rendering and keyboard/mouse handling for `formKindActionMenu` and `formKindConfirm`, plus chrome controls and safe wheel navigation for `formKindStandard`.

#### Scenario: Action menu and confirm dialog respond to click, wheel, and outside dismiss
- **WHEN** an action menu or confirm dialog is open
- **THEN** clicking a menu item SHALL execute it, clicking confirm `Affirmative`/`Negative` SHALL respect `busyWrite` and default-safe selection (`defaultYes=false`), clicking `[ 帮助 F1 ]` SHALL open context help with zero state loss, clicking `[ 取消 Esc ]` or outside `modal:box` SHALL dismiss safely, and mouse wheel on a menu SHALL move the cursor.

#### Scenario: Standard form mouse wheel navigates fields without submitting
- **WHEN** a standard `huh` form is open and receives wheel down/up messages
- **THEN** the model SHALL send synthetic `Tab`/`Shift+Tab` events to move between fields without triggering form submission, even on the last field.

### Requirement: Strict overlay stacking isolation and global view interactions
Mouse clicks and wheel events SHALL obey strict stacking priority: `showHelp` > `busy && len(busySteps)>0` > `form != nil` > `initSuccess != nil` > normal view. Background tab clicks SHALL be blocked while any overlay is open or `busyWrite` is active.

#### Scenario: Views support click, double-click, wheel, and OSC 52 copy
- **WHEN** a user interacts via mouse or keyboard across welcome onboarding, init success card, help overlay, and all 6 business views
- **THEN** tabs, sub-tabs, format tabs, and action buttons SHALL respond to single click; list rows SHALL select on single click and open their action menu on double click within 450ms; viewports and lists SHALL scroll with mouse wheel; and pressing `c` or clicking copy buttons on the init success card or subscription view SHALL return a non-nil `tea.SetClipboard` command with a user-visible notice mentioning the `F2` selection fallback.
