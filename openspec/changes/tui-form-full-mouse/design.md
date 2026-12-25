# Design: tui-form-full-mouse

## Context & Constraints

`charm.land/huh/v2@v2.0.3` 存在两个上游约束：
1. 源码零鼠标支持；
2. `Group.selector` 为未导出字段，`Group.View()` 读取 `Group.Init()` / `Group.Update()` 缓存的 `g.viewport` 内容，而非在 `Form.View()` 中实时调用 `field.View()`；
3. `Form.NextGroup()` 只检查已有 `group.Errors()`，不会在提交前主动 `Blur()` 当前聚焦字段来触发校验。

同时项目严禁引入新依赖、严禁修改非 TUI 业务逻辑、严禁破坏 `TestConfirmButtonsLeftAlignedAcrossVaryingTitleLengths` 等既有门禁。

## Key Technical Decisions

### 1. 通过 `formMouseTheme` 向所有分组注入共享 `*formMouseState`
由于 `huh.Group.selector` 未导出，无法在 `newActiveFormWithOptions` 中遍历组内字段。利用 `huh.Form.WithTheme` 会同步向每个 `Group` 及其每个 `Field` 调用 `WithTheme` 的契约，定义轻量包装类型 `formMouseTheme{inner huh.Theme, mouse *formMouseState}`：
- `clickableField.WithTheme` 识别 `formMouseTheme` 后捕获共享的 `cf.mouse = mt.mouse`，并将 `mt.inner` 透传给内层字段。
- 在 `openFormFromKey` 调用 `af.init()` 之前先执行 `af.setZones(m.zones)`，确保首次 `Group.Init() -> g.buildView() -> field.View()` 即可写入热区。
- 在 `viewStandard` 中若检测到 `a.mouse.zones != zones`（如测试直接构造未经过 `openForm` 的表单），先同步 `zones` 并触发一次 `a.form.Update(nil)` 刷新缓存视口。

### 2. 零宽度视觉列区间标记（不破坏样式与左对齐）
- `clickableField.View()` 先调用内层 `View()`，若 `zones == nil` 则直接返回原文本（保持未绑定 `zones` 的单元测试输出完全纯净）。
- 对 `*huh.Confirm`：在 `View()` 之后通过 `inner.KeyBinds()` 的 `Accept`/`Reject` help 文本准确获取 `affirmative` / `negative` 文案（零反射），定位底部按钮行的视觉列区间（覆盖 `Padding(0, 2)` 完整胶囊，不跨越 `MarginRight(2)` 间距），插入零宽私有 CSI 标记 `form:confirm:<g>:<f>:yes` / `:no`。
- 对 `*huh.Select[string]`：定位包含 `"▸ "` 光标指示符的选项块，逐行标记 `form:select:<g>:<f>:<rowIdx>` 并在 `formMouseState` 中记录该字段当前的 `activeRow`（避免点击未聚焦下拉框时误算偏移）。
- 最后在外层包裹 `form:field:<g>:<f>`：由于 `hitRegistry.hitAt` 优先面积最小 / 嵌套最深区域，按钮与选项行始终优先命中，空白/标签/输入框区域命中通用字段区域。

### 3. 安全点击与校验闭环
- 点击 `:yes` / `:no`：先调用 `focusFormField(form, g, f)`，再读取 `cur, _ := inner.GetValue().(bool)`，仅当需要翻转时通过 `tea.KeyLeft` / `tea.KeyRight` 切换（绝不发送触发 `NextField` 的 `y`/`n`）。
- 点击 `Select` 行：先聚焦字段，读取 `activeRow`，按 `clickedRow - activeRow` 发送精确数量的 `tea.KeyDown` / `tea.KeyUp`，绝不发送 `Enter`。
- 点击 `modal:submit`：先对当前聚焦字段执行 `Blur()` 校验，若有错则重新 `Focus()` 并调用 `form.Update(nil)` 立刻呈现红字错误提示，绝不放行关闭或推进；校验通过后调用 `form.NextGroup()`，若进入下一组则立即 `UpdateFieldPositions()` 与 `Update(nil)` 刷新视图缓存，若 `StateCompleted` 则关闭表单并经 `invokeModalCallback` 触发 `onSubmit`。
- 点击 `modal:prev`：调用 `form.PrevGroup()`、`UpdateFieldPositions()` 与 `Update(nil)` 安全返回上一步并保留已填草稿。

### 4. 防回退静态门禁
新增 `TestNoRawHuhGroupCalls`，扫描 `internal/tui/*.go`（排除 `form_mouse.go`），禁止裸 `huh.NewGroup(` 调用，与 `TestNoRawHuhConfirmCalls` 并列保障未来新增表单自动具备完整鼠标能力。
