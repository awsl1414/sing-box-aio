# tui-form-full-mouse Specification

## Purpose

为 `sing-box-aio` 全站所有基于 `charm.land/huh/v2` 的多字段表单（含初始化向导及 6 大业务页面全部表单）建立统一的 `huh.Field` 装饰器鼠标交互体系，实现零特判、可防回退的原生鼠标点击体验，并补齐全站非表单页面的鼠标交互完整性。

## ADDED Requirements

### Requirement: Unified clickable huh.Field decorator and AST guard
All form groups in `internal/tui/` SHALL be constructed through `newFormGroup(fields ...huh.Field) *huh.Group`, which wraps every field in a `*clickableField` sharing a per-form `*formMouseState`. An AST guard test `TestNoRawHuhGroupCalls` SHALL forbid raw `huh.NewGroup(` calls outside `internal/tui/form_mouse.go`.

#### Scenario: Decorator preserves field wrapping and position metadata
- **WHEN** `huh.NewForm(groups...)` applies theme, keymap, width, height, position, and update messages to a `*clickableField`
- **THEN** all `With*` and `Update` calls SHALL return the `*clickableField` wrapper itself (never unwrapping the inner field), `WithTheme` SHALL bind the form's shared `*formMouseState`, and `WithPosition` SHALL record exact `(Group, Field, FirstField, LastField, FirstGroup, LastGroup)` metadata.

#### Scenario: Unwrapped huh.NewGroup calls are rejected by static test
- **WHEN** `go test ./internal/tui -run TestNoRawHuhGroupCalls` runs
- **THEN** any `huh.NewGroup(` call in `internal/tui/*.go` outside `form_mouse.go` SHALL fail the test.

### Requirement: Exact hitbox marking and safe click semantics for all form fields
`clickableField.View()` SHALL emit zero-width private CSI hit markers without altering visual width, ANSI styling, or left-alignment of `huh` controls.

#### Scenario: Confirm field buttons toggle safely without accidental submission
- **WHEN** a `*huh.Confirm` field renders with `zones` bound and the user clicks the affirmative (`form:confirm:<g>:<f>:yes`) or negative (`form:confirm:<g>:<f>:no`) capsule
- **THEN** clicking SHALL focus the target field and toggle only via `tea.KeyLeft` / `tea.KeyRight` when the current boolean differs from the clicked button (never sending `y`/`n`), clicking an already-selected button SHALL NOT advance or submit the form, and button left alignment across varying title lengths SHALL remain exact.

#### Scenario: Select field option rows select immediately without submitting
- **WHEN** a `*huh.Select[string]` field renders with `zones` bound and the user clicks any visible option row (`form:select:<g>:<f>:<rowIdx>`)
- **THEN** clicking SHALL focus the target field and send the exact delta of `tea.KeyDown` / `tea.KeyUp` events to move selection to the clicked row immediately without advancing or submitting the form.

#### Scenario: Input and Text fields focus on click
- **WHEN** the user clicks inside a field's generic region (`form:field:<g>:<f>`)
- **THEN** the form SHALL focus that field within the current group using bounded `NextField()` / `PrevField()` steps so the user can type immediately.

### Requirement: Complete mouse-driven footer bar for standard forms
Standard multi-field forms (`formKindStandard`) SHALL render a unified clickable action bar containing primary submit/next, conditional previous-step, help, and cancel capsules.

#### Scenario: Multi-step navigation and validation enforcement via mouse
- **WHEN** a standard form has additional visible groups ahead
- **THEN** the primary button (`modal:submit`) SHALL display `"下一步 Enter"`; on the last visible group or single-step form it SHALL display `"确认提交 Enter"`; clicking `modal:submit` SHALL validate the currently focused field and current group errors first (staying on the form and immediately rendering errors on failure) before calling `NextGroup()` or invoking `onSubmit`. When `pos.Group > pos.FirstGroup`, a secondary button (`modal:prev`) displaying `"← 上一步"` SHALL call `PrevGroup()` while preserving filled drafts.

### Requirement: Full-site non-form page mouse completeness
Non-form views including welcome onboarding, deployment success card, help overlay, dashboard, and all business views SHALL provide clickable capsules with no redundant bare-text-only action dead ends.

#### Scenario: Welcome onboarding and help overlay tabs respond to mouse clicks
- **WHEN** the user views the uninitialized welcome onboarding screen or opens the help overlay
- **THEN** welcome actions including doctor check, quick menu, and help SHALL be presented as clickable capsules (`welcome:doctor`, `welcome:menu`, `welcome:help`), and help overlay top context pills (`help:tab:<idx>`) SHALL switch directly to the clicked help page on click.
