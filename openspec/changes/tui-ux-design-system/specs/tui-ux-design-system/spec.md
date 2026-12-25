# tui-ux-design-system Specification

## Purpose

定义 `sing-box-aio` TUI 底层设计系统与交互底座的行为契约，涵盖浅/深双终端自适应配色、绕开 `huh/v2@v2.0.3` 主题参数反转缺陷、零嵌套背景黑条、CJK 宽字符对齐与 ANSI 安全截断、表单触发键透传防御、中文动作菜单与安全确认框、全局 `F1` 零状态丢失上下文帮助、`m.busy` 写锁与按需 Spinner 以及版本号显示规范，为全部业务视图提供统一、可测试且兼容 `80×24` 窄终端的基础设施。

## ADDED Requirements

### Requirement: Adaptive light and dark terminal theme without nested dark bars
The TUI theme system SHALL support both light and dark terminals using `lipgloss.LightDark(isDark)` strictly in `(light, dark)` argument order, respond dynamically to `tea.BackgroundColorMsg`, and never wrap ANSI-styled child strings inside a full-width `Background(...)` container.

#### Scenario: Safe startup default and COLORFGBG detection
- **WHEN** the TUI starts before receiving `tea.BackgroundColorMsg`
- **THEN** `detectDefaultDarkBg()` SHALL parse the `COLORFGBG` environment variable when present (treating ANSI background indices `0..6` and `8` as dark and `7`, `9..15` as light) and default to `false` when unset or unparseable, while rendering `header`, `footer`, and `rowActive` with transparent terminal background and high-contrast foregrounds.

#### Scenario: Dynamic theme switching on BackgroundColorMsg and ctrl+t
- **WHEN** `Model.Update` receives `tea.BackgroundColorMsg` or the user presses `ctrl+t` outside an open form/help overlay
- **THEN** `Model` SHALL update `hasDarkBg`, rebuild `m.theme = newTheme(isDark)`, sync `m.spinner.Style`, and propagate the updated theme polarity to any currently open `activeForm`.

#### Scenario: No full-row background leak on header, footer, or active rows
- **WHEN** `header`, `footer`, or `rowActive` renders content containing nested ANSI reset sequences
- **THEN** none of those outer styles SHALL apply a `Background` color, using thin `─` dividers and leaf-only status badges/pills instead.

#### Scenario: Custom huh theme replaces buggy ThemeCharm
- **WHEN** any `huh.Form` is constructed through `forms.go`
- **THEN** it SHALL use `newHuhTheme(isDark)` instead of `huh.ThemeCharm`, SHALL NOT emit fuchsia `#F780E2`, and SHALL render focused buttons with `accentFg` on `accent` (bold) and blurred buttons with `fg` on soft `surface`.

### Requirement: CJK-safe width padding, ANSI-safe truncation, and version formatting
The TUI SHALL format visual columns by terminal display width rather than UTF-8 byte length, truncate ANSI-styled lines without cutting escape sequences or leaking styles, and avoid duplicated `v` prefixes on version labels.

#### Scenario: padVisualRight aligns CJK display width
- **WHEN** `padVisualRight(s, width)` is called with Chinese or mixed-width text
- **THEN** it SHALL pad spaces based on `lipgloss.Width(s)` so the rendered string reaches at least `width` display columns.

#### Scenario: truncateVisual handles ANSI sequences safely
- **WHEN** `truncateVisual(s, maxWidth)` truncates a string containing CSI/OSC ANSI escape sequences
- **THEN** escape sequences SHALL NOT be counted toward display width, truncation SHALL append `"…"` within `maxWidth`, and any active SGR styling SHALL be reset with `"\x1b[0m"`.

#### Scenario: Version label avoids double v prefix
- **WHEN** `formatVersionLabel(ver)` receives `"v0.1.0-rc.1"`, `"0.1.0"`, `"dev"`, `"-"`, or `""`
- **THEN** it SHALL return `"v0.1.0-rc.1"`, `"v0.1.0"`, `"dev"`, `"dev"`, and `"dev"` respectively.

### Requirement: Keystroke bleed-through defense, action menu, and safe confirmation dialogs
Forms opened from shortcut keys SHALL suppress accidental trigger-key bleed-through into the first text input, disable `huh`'s built-in English help line, and provide unified Chinese action menus and confirmation dialogs.

#### Scenario: Repeated and burst trigger keys are dropped without blocking normal typing
- **WHEN** a form is opened via a printable trigger key (e.g., `i`) and receives `KeyPressMsg` with `IsRepeat: true` matching `triggerKey`
- **THEN** `updateForm` SHALL drop the repeated keystroke.
- **WHEN** within `200ms` of opening and before any non-trigger key is seen, a non-repeat printable `KeyPressMsg` matching `triggerKey` arrives
- **THEN** `updateForm` SHALL drop it once and subsequently allow all normal typing (including typing the same letter intentionally).

#### Scenario: Chinese action menu and safe confirm dialog
- **WHEN** `openActionMenu` or `openConfirmDialog` is called
- **THEN** the modal SHALL use `WithShowHelp(false)`, bind its `helpID`, apply `newHuhTheme(m.hasDarkBg)`, display Chinese labels/buttons, support `Esc` cancellation without mutating state, and default confirmation dialogs to `defaultYes` (false for destructive operations).

### Requirement: Per-context F1 help overlay with zero state loss
Pressing `F1` anywhere in the TUI—including inside an active form, action menu, or confirmation dialog—SHALL toggle a structured two-column Chinese help overlay without discarding form state or draft inputs.

#### Scenario: F1 inside an active form preserves form and draft input
- **WHEN** `m.form != nil` and the user presses `F1`
- **THEN** `Model.Update` SHALL intercept `f1` before the `m.form != nil` branch, open the help overlay matching `m.form.helpID` (or default form/menu/confirm help), allow `←/→` (`h/l`) browsing across other pages, and restore the exact form and draft values on `Esc` or `F1`.

#### Scenario: Help content is plain Chinese without internal code names
- **WHEN** any built-in `helpSpec` is rendered
- **THEN** it SHALL display a compact top page indicator, plain-language summary, `padVisualRight`-aligned two-column shortcut table, and fixed 2-line global navigation footer, and SHALL NOT contain `internal/service.Service`.

### Requirement: Exclusive context footer, busy write lock, and on-demand spinner
The footer SHALL strictly reflect the active mode without mixing incompatible shortcuts, the spinner SHALL tick only while `m.busy` is true, and concurrent mutating actions SHALL be blocked while busy.

#### Scenario: Form footer omits global tab and quit hints
- **WHEN** `m.form != nil`
- **THEN** `renderFooter` SHALL render only Chinese form navigation hints and SHALL NOT contain `1-6` or `q 退出`.

#### Scenario: Spinner stops when idle and busy blocks concurrent writes
- **WHEN** `m.busy` is `false` and `Model.Update` receives `spinner.TickMsg`
- **THEN** it SHALL return `nil` command so the spinner stops ticking.
- **WHEN** `m.busy` is `true`
- **THEN** concurrent mutating keys SHALL be ignored without dispatching duplicate write commands, while safe read-only navigation, `F1`/`?` help, and `Ctrl+C` remain responsive.

#### Scenario: Uninitialized state hides empty tabs and reserves init success hook
- **WHEN** `m.uninitialized` is `true`
- **THEN** the tab bar SHALL hide tabs `2`–`6` and block switching away from dashboard/welcome, and `Model` SHALL support `initSuccessMsg` to present a post-init result hook.
