# Proposal: tui-button-layout-unification

## Why

在当前 TUI 实现中，`charm.land/huh/v2@v2.0.3` 的 `huh.NewConfirm()` 默认 `buttonAlignment: lipgloss.Center`，并在 `View()` 内以 `max(buttonsWidth, promptWidth)` 将确认按钮相对**当前字段自身标题宽度**居中。同一表单内多个确认字段标题长度不同时，按钮会呈现明显的阶梯状错位，破坏阅读与操作体验。

同时，`internal/tui/theme.go` 的 `newHuhTheme` 将 `s.Blurred = s.Focused` 直接浅拷贝，导致失焦的确认字段仍与当前焦点字段使用完全相同的亮青色实心按钮，造成焦点冲突；按钮间 `MarginRight(1)` 在浅色终端下留白略紧；欢迎页主选项行未按显示列宽统一右填充；且 `activeForm` 在窗口缩放（`tea.WindowSizeMsg`）时未同步调用 `WithWidth`。

## What Changes

- **统一确认字段构造器与全量迁移**：
  - 在 `internal/tui/forms.go` 新增 `newConfirmField(title, affirmative, negative string, value *bool) *huh.Confirm`，强制 `.WithButtonAlignment(lipgloss.Left)` 并对空文案安全回退 `"确认"` / `"取消"`。
  - 将 `internal/tui/` 全部 7 个文件（`forms.go`、`view_dashboard.go`、`view_protocols.go`、`view_certs.go`、`view_routing.go`、`view_subscription.go`、`view_core.go`）中所有 `huh.NewConfirm()` 调用（共 30 处）全量迁移至 `newConfirmField(...)`。
- **按钮视觉层级与几何一致性优化**（`internal/tui/theme.go`）：
  - 区分聚焦态 `s.Focused` 与失焦态 `s.Blurred` 的按钮配色：聚焦态保持高对比主色实心高亮；失焦态中已选值采用柔和浅青色强调态，未选值采用低对比退后态，彻底消除双焦点视觉冲突。
  - 统一按钮几何留白为 `Padding(0, 2).MarginRight(2)`，双主题均不含 `#F780E2` 荧光粉。
- **非表单交互控件与缩放一致性**（`internal/tui/view_dashboard.go`、`model.go`、`forms.go`、`view_routing.go`、`view_core.go`、`view_subscription.go`）：
  - 欢迎引导页两个主选项行按显示列宽统一左对齐并右填充（`padVisualRight`），光标切换无水平抖动。
  - `activeForm` 在打开与 `WindowSizeMsg` 缩放时同步更新 `WithWidth(formWidthForWindow(width))`。
  - 子页标签条与成功卡片底部操作提示保持单行截断安全与统一分隔符。
- **工程防回归测试**（`internal/tui/design_system_test.go`）：
  - `TestNoRawHuhConfirmCalls`：基于 AST 扫描 `internal/tui/*.go`，禁止绕过 `newConfirmField` 直接调用 `huh.NewConfirm(`。
  - `TestConfirmButtonsLeftAlignedAcrossVaryingTitleLengths`：验证短/中/长不同标题长度的确认字段在宽 80 与宽 120 下按钮左边缘精确对齐且不折行。
  - `TestHuhThemeFocusedVsBlurredButtonHierarchy`：验证浅/深双主题下聚焦与失焦按钮层级区分、间距 `MarginRight(2)` 及无 `#F780E2` 泄漏。
  - 验证欢迎引导页选项切换等宽对齐与窗口缩放同步 `activeForm` 宽度。

### Non-Goals

- 不修改 `internal/cli/`、`internal/service/`、`internal/state/`、`internal/render/` 等非 TUI 业务层。
- 不引入任何旧版 Charm v1 依赖。
- 不执行归档（`make spec-archive`）与 `git push`。
