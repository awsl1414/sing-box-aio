# Design: tui-button-layout-unification

## 根因分析

1. **按钮阶梯错位**：`charm.land/huh/v2@v2.0.3/field_confirm.go` 中 `NewConfirm()` 将 `buttonAlignment` 默认为 `lipgloss.Center`，且 `View()` 使用：
   ```go
   renderWidth := max(buttonsWidth, promptWidth)
   style := lipgloss.NewStyle().Width(renderWidth).Align(c.buttonAlignment)
   ```
   导致按钮水平中心随各自标题宽度漂移。
2. **双焦点冲突**：`theme.go` 中 `s.Blurred = s.Focused` 浅拷贝了 `FocusedButton` 与 `BlurredButton`，同一表单内所有未聚焦确认框均呈现与焦点项完全相同的亮青色实心按钮。
3. **按钮间距与缩放**：`MarginRight(1)` 在浅色终端下两枚胶囊视觉贴合较紧；`syncViewports()` 未同步 `m.form.setWidth(m.width)`，窗口缩放后表单沿用打开时旧宽度。

## 关键设计

- **单一构造工厂**：`newConfirmField(title, affirmative, negative string, value *bool) *huh.Confirm` 统一设置 `.WithButtonAlignment(lipgloss.Left)` 并兜底空文案为 `"确认"` / `"取消"`；配合 AST 测试 `TestNoRawHuhConfirmCalls` 防止未来回退。
- **双极性三阶视觉层级**：
  - 聚焦已选（`Focused.FocusedButton` / `Focused.Next`）：高对比品牌实心（浅 `#0E7490`/`#FFFFFF`，深 `#22D3EE`/`#0F172A`，粗体）。
  - 聚焦未选（`Focused.BlurredButton`）：中性胶囊（浅 `#E2E8F0`/`#0F172A`，深 `#334155`/`#E2E8F0`）。
  - 失焦已选（`Blurred.FocusedButton` / `Blurred.Next`）：克制浅青强调（浅 `#CFFAFE`/`#0E7490`，深 `#164E63`/`#67E8F9`，粗体），保留当前取值辨识度但不抢焦点。
  - 失焦未选（`Blurred.BlurredButton`）：柔和退后（浅 `#F1F5F9`/`#64748B`，深 `#1E293B`/`#94A3B8`）。
  - 几何留白：`Padding(0, 2).MarginRight(2)`，不硬编码 `Width`，避免长中文文案折行。
- **表单宽度联动**：抽离 `formWidthForWindow(width int)`（`min(max(width-12, 46), 90)`），与 `renderFormOverlay` 模态框宽（`formWidthForWindow(w) + 6`）精确对应，并在 `openFormFromKey` 与 `syncViewports` 中同步应用。
- **欢迎页选项稳定性**：统一构造 `prefix + c.label`，使用 `padVisualRight(truncateVisual(..., innerWidth), innerWidth)`，确保两行视觉宽度严格一致。
- **子页标签条防溢出**：`renderRouting`、`renderCore`、`renderSubscription` 的子页标签条统一使用 `truncateVisual` 保护窄终端单行显示。
