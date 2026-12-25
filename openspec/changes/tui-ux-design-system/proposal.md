# Proposal: tui-ux-design-system

## Why

基于 `b12-ux-audit` 全局交互审计与用户浅色白底终端现场截图，现有 TUI 底层存在多项系统性体验与视觉缺陷：

1. **硬编码深色主题与背景色嵌套泄漏**：`header`、`footer`、`rowActive` 使用外层 `Background` 包裹含 `\x1b[0m` 的子串，导致浅色终端拖出实心黑块/黑条；`tabIdle` 与底栏文本在浅底几乎不可见。
2. **上游 `huh/v2@v2.0.3` 主题参数反转缺陷**：`ThemeCharm` 将 `LightDark(light, dark)` 参数写反，在浅色终端下把按钮渲染成深灰底浅字与荧光粉 `#F780E2`；且开启英文 `WithShowHelp(true)` 与外层中文底栏冲突。
3. **ANSI 截断失效与 CJK 列宽错位**：`truncateVisual` 遇 `\x1b` 直接原样返回，导致 `80×24` 窄终端底栏溢出；缺少基于 `lipgloss.Width` 的 `padVisualRight`。
4. **表单触发键透传**：单字母快捷键（如 `i`）打开表单后，SSH 重复键或首帧突发事件直接被写入首输入框（如 `> i█`）。
5. **帮助系统与异步反馈缺位**：帮助浮层是暴露内部代码路径 `internal/service.Service` 的纯文本墙，且表单打开时完全无法唤醒；版本号重复拼接 `v` 显示为 `vv0.1.0-rc.1`；`m.busy` 未统一拦截并发写操作且 Spinner 空闲常驻空转。

## What Changes

- **浅/深双终端自适应主题系统（`internal/tui/theme.go`）**：
  - 新增 `detectDefaultDarkBg()`（解析 `COLORFGBG`，未设时走透明安全默认）与基于 `lipgloss.LightDark(isDark)` 严格 `(light, dark)` 顺序的 `newTheme(isDark bool) uiTheme`（保留 `type theme = uiTheme` 兼容别名）。
  - 移除 `header`、`footer`、`rowActive` 的跨全行深色 `Background`，改用透明背景 + 细线分隔符 `─` + 叶子节点高对比胶囊/徽章。
  - 自研 `newHuhTheme(isDark bool) *huh.Styles`，完全替换 `huh.ThemeFunc(huh.ThemeCharm)`，消除荧光粉与反转按钮。
  - 新增 `padVisualRight(s, width)`、`truncateVisual(s, maxWidth)`（ANSI-aware 截断并自动复位样式）与 `formatVersionLabel(ver)`（修复 `vv` 双前缀）。
- **防透传表单、中文动作菜单与统一安全确认框（`internal/tui/forms.go`）**：
  - `activeForm` 强制 `WithShowHelp(false)`、动态注入同步 `m.hasDarkBg` 的 `newHuhTheme`（规避 `huh.Confirm.WithTheme` 仅首次生效限制），并绑定 `helpID` 与 `formKind`。
  - 增加触发键透传防御（`triggerKey` / `openedAt` / `sawNonTrigger` / `burstDropped`）：拦截 `IsRepeat` 同键事件，并在打开 200ms 内丢弃一次同触发键可打印文本突发事件，正常输入立即放行。
  - 新增通用 `openActionMenu`（中文 `huh.Select` 模态列表）与 `openConfirmDialog`（中文按钮、`defaultYes` 可配、危险操作默认取消）。
- **「一页一对应帮助」与全局 `F1` 零状态丢失唤醒（`internal/tui/help.go`）**：
  - 定义 `helpItem` 与 `helpSpec` 注册/查询机制，内置 6 个一级页 + 欢迎引导页 + 表单/动作菜单/确认框默认帮助（零内部代码术语）。
  - 结构化三段居中卡片渲染（顶部上下文页签条 + 说明与 `padVisualRight` 两列对齐表 + 固定 2 行精简导航）。
  - 在 `Model.Update()` 最顶部（早于 `m.form != nil`）拦截 `F1` 切换帮助浮层，绝对不清空或重置表单及草稿；浮层内支持 `←/→`（`h/l`）翻页、`Esc`/`F1`（非输入态含 `?`）关闭并完整还原现场。
- **顶层 Model 底座升级（`internal/tui/messages.go`、`internal/tui/model.go`、`internal/tui/tui.go`）**：
  - `Init()` 发出 `tea.RequestBackgroundColor`，`Update()` 响应 `tea.BackgroundColorMsg` 实时切换浅/深主题与活跃表单主题，非输入态支持 `ctrl+t` 手动切换。
  - 实现 `m.busy` 写锁拦截与按需启停 Spinner（空闲彻底停止 Tick），支持 `busySteps` / `busyStartedAt` 居中分步进度卡片与 `busyTickMsg` 每秒计时。
  - 动态唯一上下文底栏（表单/帮助/成功卡片/未初始化/常规严格隔离），未初始化态隐藏 2–6 空 Tab。
  - 预留 `initSuccessMsg` 与 `m.initSuccess` 展示视图切换钩子，供 Wave 2 接入部署成功闭环卡片。
- **兼容与测试（`internal/tui/design_system_test.go`）**：
  - 保持现有 `view_*.go` 与 `tui_test.go` 零修改且编译测试全绿。
  - 新增独立单测覆盖版本号格式化、浅/深动态主题切换与无荧光粉/无外层黑条断言、CJK 列宽对齐与 ANSI 安全截断、触发键透传防御、表单中途 `F1` 零丢失帮助、`m.busy` 空闲停转与并发写锁。

## Non-Goals (Out of Scope)

- 不修改 `internal/tui/view_*.go` 与 `internal/tui/tui_test.go`（由 Wave 2 负责接入）。
- 不修改 `internal/cli/**`、`internal/service/**`、`go.mod`、`go.sum`、`.rulesync/**`、`docs/**`、`Makefile`。
- 不引入任何旧版 Charm v1 依赖，不执行 `make spec-archive` 或任何远端 Git 操作。
