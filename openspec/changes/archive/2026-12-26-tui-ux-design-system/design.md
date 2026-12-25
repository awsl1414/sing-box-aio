# Design: tui-ux-design-system

## 关键设计决策

### 1. 动态 `*bool` 驱动 `newHuhTheme`，规避 `huh/v2@v2.0.3` 两个限制
经源码核验：
1. `charm.land/huh/v2@v2.0.3/theme.go:147,171` 中 `ThemeCharm` 将 `lipgloss.LightDark(isDark)` 的 `(light, dark)` 参数写反，导致浅色终端出现黑灰底与荧光粉 `#F780E2` 按钮。
2. `charm.land/huh/v2@v2.0.3/field_confirm.go:326-331` 中 `Confirm.WithTheme` 在 `c.theme != nil` 时直接早退，无法在运行时通过二次调用 `form.WithTheme(...)` 刷新已打开表单的主题。

**方案**：在 `activeForm` 中持有 `themeDark *bool`，并通过闭包 `huh.ThemeFunc(func(bool) *huh.Styles { return newHuhTheme(*themeDark) })` 注入表单。因所有 `huh` 字段在 `View()` 时均实时调用 `activeStyles()`，更新 `*themeDark` 即可在 `tea.BackgroundColorMsg` 或 `ctrl+t` 触发时立即刷新已打开表单的浅/深配色。

### 2. 无外层背景色容器 + 叶子级胶囊/徽章
外层容器（`header`、`footer`、`rowActive`）若带 `Background(...)` 且包含内层带 `\x1b[0m` 的子串，内层重置会冲掉外层背景，导致白底终端产生断裂黑条。底座全面移除外层 `Background`，改用透明背景 + `─` 细线分隔符 + 无嵌套子样式的叶子徽章/胶囊，在任何浅色、深色或半透明终端下均不会拖出脏色块。

### 3. 自研轻量 ANSI 状态机 `truncateVisual`
因任务范围禁止修改 `go.mod`（`github.com/charmbracelet/x/ansi` 当前为间接依赖），`truncateVisual` 使用零外部新增依赖的 CSI/OSC 状态机跳过转义序列宽度统计，按 `lipgloss.Width` 截断并补 `"…"`；若截断前出现过转义序列，自动追加 `"\x1b[0m"` 防止样式泄漏至边框或后续文本。

### 4. 双层触发键透传防御（`IsRepeat` + `200ms` 突发去重）
`Model` 在非表单态记录 `lastKey`；`openForm` 自动捕获 `triggerKey`、`openedAt = time.Now()`、`sawNonTrigger = false`、`burstDropped = false`。
- 若 `kp.Key().IsRepeat && kp.String() == af.triggerKey`：直接丢弃（覆盖 Kitty/macOS/Windows 长按连发）。
- 若 `!af.sawNonTrigger && !af.burstDropped && time.Since(af.openedAt) < 200*time.Millisecond && kp.String() == af.triggerKey && len(kp.Key().Text) > 0`：丢弃一次并置 `burstDropped = true`（覆盖 SSH 无 `IsRepeat` 的突刺/双敲）。
- 收到任意其他键或超过 `200ms` 即置 `sawNonTrigger = true`，此后所有输入完全放行。

### 5. `F1` 帮助层位于 `m.form != nil` 之前 + `view_*.go` 零修改桥接
- `Model.Update` 在进入 `m.form != nil` 分支前拦截 `f1` 与 `m.showHelp` 导航键，确保帮助浮层打开期间表单及草稿输入 100% 保留、不会漏键进文本框。
- 为保持 Wave 1 单独编译与 `tui_test.go` 全绿：
  - 保留 `type theme = uiTheme` 类型别名及全部既有字段/方法签名。
  - 保留 `newActiveForm(title, hint, width, onSubmit, groups...)` 签名并内部转调新版构造器。
  - `m.busy` 写锁仅拦截并发写操作，放行只读导航（含既有测试序列使用的 `1-6`/`h/l`/`f`/`L`），避免破坏未修改的 `tui_test.go`；`busySteps` 居中进度卡片仅在长耗时操作显式提供步骤清单时接管主视图。
