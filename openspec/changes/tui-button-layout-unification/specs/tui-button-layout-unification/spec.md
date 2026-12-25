# tui-button-layout-unification Specification

## Purpose

规范 `sing-box-aio` 交互式 TUI 中所有表单确认按钮、焦点视觉层级、欢迎引导选项与窗口缩放行为的一致性，消除由 `huh.NewConfirm()` 默认居中导致的阶梯状错位和失焦焦点冲突，并通过自动化测试形成长期回归防线。

## ADDED Requirements

### Requirement: Unified left-aligned confirm field factory
All `huh.Confirm` fields in `internal/tui` MUST be constructed through `newConfirmField(title, affirmative, negative string, value *bool) *huh.Confirm` in `internal/tui/forms.go`, enforcing `lipgloss.Left` button alignment and safe default labels (`"确认"` / `"取消"`) when empty.

#### Scenario: Confirm buttons share identical left column regardless of title length
- **WHEN** a `huh.Form` renders multiple `newConfirmField` items with short, medium, and long Chinese titles at terminal widths 80 and 120
- **THEN** the stripped ANSI starting column of every button row SHALL equal the starting column of its field title and SHALL NOT wrap across multiple lines.

#### Scenario: Static AST guard forbids raw huh.NewConfirm calls
- **WHEN** `internal/tui/*.go` (excluding `*_test.go`) is parsed by the regression test suite
- **THEN** `huh.NewConfirm` calls SHALL appear only inside `newConfirmField` in `internal/tui/forms.go`.

### Requirement: Distinct focused and blurred button visual hierarchy
The `newHuhTheme` function SHALL define distinct button styles for focused and blurred confirm fields in both light and dark terminal modes, using `Padding(0, 2).MarginRight(2)` without hardcoded button widths or `#F780E2` fuchsia tones.

#### Scenario: Blurred selected button recedes behind active focused button
- **WHEN** `newHuhTheme(false)` and `newHuhTheme(true)` are inspected
- **THEN** `Focused.FocusedButton` SHALL use solid accent fill (`#0E7490`/`#FFFFFF` light, `#22D3EE`/`#0F172A` dark), `Blurred.FocusedButton` SHALL use muted cyan fill (`#CFFAFE`/`#0E7490` light, `#164E63`/`#67E8F9` dark), `Blurred.BlurredButton` SHALL use receding neutral fill (`#F1F5F9`/`#64748B` light, `#1E293B`/`#94A3B8` dark), and all button styles SHALL have `MarginRight(2)`.

### Requirement: Stable welcome onboarding options and responsive form resize
Welcome onboarding primary options SHALL share a uniform visual width via `padVisualRight`, and any open `activeForm` SHALL resize its underlying `huh.Form` width upon `tea.WindowSizeMsg`.

#### Scenario: Active form adapts width on terminal resize
- **WHEN** an active form is open and the model receives `tea.WindowSizeMsg` changing width from 120 to 80
- **THEN** the form layout SHALL update its width to match `formWidthForWindow(80)` without overflowing or squeezing buttons onto extra lines.
