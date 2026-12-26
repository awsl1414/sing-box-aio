# Design: tui-responsive-scroll-and-modals

## Context

`internal/tui` 采用 `Bubble Tea v2` + `lipgloss/v2` + `huh/v2` 构建，全站鼠标交互依赖 `hitRegistry` 在渲染字符串中逐行插入零宽私有 CSI 标记（`\x1b[9991;Nz` / `\x1b[9992;Nz`），并在 `renderLayout` 尾部统一 `scanAndStrip` 生成包围盒。这一设计带来一个关键结构优势：**按行切片可滚动视口绝不会撕裂跨行热区标记，且被滚出视口的行不会进入 `scanAndStrip`，天然消除错点不可见控件与坐标漂移。**

本次改动严格限定于 `internal/tui/{modals,help,layout,model,forms,form_mouse,mouse,view_dashboard}.go` 及对应测试文件。

## Goals / Non-Goals

**Goals:**
- 抽离统一的 `sliceScrollWindow` 滚动原语与 `modalMaxBodyLines` 高度预算原语，避免在菜单、表单、帮助页与各主视图分散写死 `h - N` 魔数。
- 保证 `80x24` 下：全部 6 大一级页面无内容静默腰斩、仪表盘滚动可达全部 6 个快捷按钮与下半区卡片完整底边框、长表单焦点行与底栏按钮恒可见、12 项动作菜单与 `F1` 帮助浮层完整封边。
- 将通知横幅压至单行无边框并缩短 `noticeOK` 至 `3.5s`，切顶层 Tab 自动清理 `noticeOK`（保留未读警告/错误）。
- 消除 `form_mouse.go` 中 5 处冗余 `.(huh.Field)` 同类型断言。

**Non-Goals:**
- 不改动 `theme.go`、`view_protocols.go`、`view_subscription.go`、`view_routing.go`、`view_core.go` 或任何后端包。
- 不引入新第三方依赖。

## Decisions

### 1. 统一垂直滚动窗口原语 (`internal/tui/layout.go`)

新增 `sliceScrollWindow(content string, offset, availH int, opts scrollWindowOptions) scrollWindowResult`：
- 当 `total <= availH` 时直接返回原文本，`scrollable = false`，`maxOffset = 0`，不占额外指示行，确保大屏（`120x36` / `160x45`）布局与原有等高全屏齐平测试零变化。
- 当 `total > availH` 时：
  - 若 `reserveIndicators == true`（模态框与帮助浮层），预留顶部与底部指示行槽位（极端矮屏下保底 `visibleLines >= 1`），防止滚到中段时弹窗高度跳动。
  - 若 `reserveIndicators == false`（页面级滚动），底部固定预留 1 行位置提示条（如 `↓ 下方还有内容 · PgDn/滚轮 滚动 (45%)` 或 `↑/↓ 滚动页面 · 100%`），确保滚动到末尾时完整露出底卡 `╰───╯` 底边框。
- `offset` 始终钳制在 `[0, maxOffset]`。

### 2. 统一模态框高度预算 (`internal/tui/modals.go`)

- `modalVertChrome(availH int) int`：当 `availH <= 22` 时对 `theme.modal` 局部覆写 `.Padding(0, 2)`，垂直框线高度由 `4` 降为 `2`（保留完整圆角边框 `╭───╮` ~ `╰───╯`）；`availH > 22` 保持默认 `Padding(1, 2)`（垂直框线高度 `4`）。
- `modalMaxBodyLines(availH, fixedChromeLines int) int`：返回 `max(availH-fixedChromeLines, 1)`，供动作菜单、标准表单与 `F1` 帮助浮层共同调用。
- 动作菜单移除 `menuMaxVisibleForHeight(h)` 中的 `h - 16` 魔数，改为由实际标题、说明/提示、分隔线、底部按钮栏、边框留白与滚动提示槽位精确计算最大可见项数，并在大屏放宽上限至 `18` 项以减少不必要滚动。

### 3. 长表单可滚动视口与焦点自动跟随 (`internal/tui/modals.go`、`forms.go`、`form_mouse.go`)

- `activeForm` 新增 `scrollOffset int`、`followFocus bool`、`lastFocusKey formFieldKey`、`lastFormTotal int`、`lastFormVis int`、`lastSelectRow int`、`lastAvailH int`。
- `viewStandard` 先通过 `modalMaxBodyLines` 计算表单主体可用行数 `bodyH`，再渲染 `a.form.View()`；若超出 `bodyH`：
  - 优先使用当前聚焦字段 `(pos.Group, pos.Field)` 在 `zones` 中注册的编号查找 `form:field:<g>:<f>` 私有标记覆盖的行区间 `[fStart, fEnd]`，并在该区间内进一步识别 `▸ `（Select 高亮选项行）或 `┃` 光标行作为优先锚点；
  - 若 `zones == nil` 或未找到标记，回退扫描 `stripANSICodes(line)` 包含 `"┃"` 的行；
  - 仅在 `followFocus == true` 或聚焦字段/选中行/可用高度变化时最小幅度调整 `scrollOffset`，保证聚焦字段（及高亮光标）恒在 `[scrollOffset, scrollOffset+visH)` 内；
  - 滚轮事件在表单可滚动时优先滚动表单主体并将 `followFocus` 置为 `false`（用户可自由回看上方字段）；表单未溢出时保留原有 `Tab/Shift+Tab` 切换行为。
  - 底部 `确认提交 Enter / ← 上一步 / 帮助 F1 / 取消 Esc` 按钮栏恒固定在分隔线下方，永不滚出可视区。
- 清理 `form_mouse.go` 中 `WithTheme`、`WithKeyMap`、`WithWidth`、`WithHeight`、`WithPosition` 5 处冗余 `.(huh.Field)` 断言。

### 4. 可滚动 `F1` 帮助浮层 (`internal/tui/help.go`、`model.go`、`mouse.go`)

- `Model` 新增 `helpScroll int`；在 `toggleHelp` 打开帮助、切换页签（`stepHelpPage` 或点击 `help:tab:*`）时归零。
- `renderHelpOverlay` 固定顶部标题、页签导航条、分隔线与底部 `← 上一页 / 下一页 → / 关闭 Esc` 按钮栏，将说明、条目、Tips 与全局/鼠标说明纳入可滚动主体。
- 当正文超出可用高度时，支持 `↑/↓`、`k/j`、`pgup`、`pgdown` 与鼠标滚轮滚动正文并显示上下滚动提示；当正文未超出时，鼠标滚轮保持翻看其他帮助页（兼容既有鼠标交互测试）。

### 5. 页面级垂直滚动与窄屏仪表盘紧凑编排 (`internal/tui/layout.go`、`model.go`、`mouse.go`、`view_dashboard.go`)

- `Model` 新增 `pageScroll [viewCount]int`；提供 `pageScrollActive()`（在帮助/弹窗/成功卡/部署控制台激活时不生效）。
- `renderLayout` 在常规页面渲染后若 `lipgloss.Height(body) > availH`，统一经 `sliceScrollWindow` 裁剪并渲染单行底部滚动指示条（同时把 `pageScroll` 钳制于有效区间）。
- 按键与滚轮路由：
  - `pgup` / `pgdown` 在非内嵌视口焦点页（即除 `viewSubscription` 及 `viewCore` 的日志/覆写子页外）滚动当前页面；
  - `viewDashboard`（已初始化）支持 `j/down`、`k/up` 与滚轮逐行/按步长滚动整个仪表盘；
  - `viewProtocols` / `viewCerts` / `viewRouting` 保留 `j/k/↑/↓` 移动列表光标，仅在 `pgup`/`pgdown` 或窄屏滚动场景按需滚动页面（不破坏现有列表光标与侧边栏滚轮切换契约）；
  - `viewCore` 的 `coreSubService` / `coreSubAPI` 在可滚动时支持 `pgup`/`pgdown` 与滚轮滚动页面。
- `view_dashboard.go` 在窄屏（`w < wideBreakpoint`）下紧凑编排 6 个快捷操作按钮条，去掉多余空行，使其紧跟核心摘要卡片，轻滚即可触达全部快捷动作，且下半区卡片与底边框完整封闭。

### 6. 单行无边框通知条与切页清理 (`internal/tui/model.go`)

- `renderNoticeBanner(w)` 改为无边框单行样式（高度恒为 `1`）。
- `clearNoticeLater()` 对 `noticeOK` 使用 `3500ms`，对 `noticeWarn` / `noticeErr` 使用 `8s`。
- 新增 `clearNotice()` 与 `switchActiveTab(target viewTab)`：切换顶层 Tab 时若当前通知为 `noticeOK` 则立即清除（保留未读 `noticeWarn` / `noticeErr`），彻底消除跨页挤压与 Tab 5 二维码闪烁。

## Risks / Trade-offs

- **宽屏无滚动回归**：`sliceScrollWindow` 在 `total <= availH` 时完全直通不增加任何行，因此 `120x36` / `160x45` / `220x52` 全屏齐平布局零变化。
- **表单滚动与焦点检测一致性**：由于 `renderFormOverlay` 在 `View()` 中以值接收者渲染，为避免在值接收者丢失滚动偏移同步，需确保 `updateForm` / `WindowSizeMsg` 触发时通过共享的 `*activeForm` 指针更新 `scrollOffset` 与 `followFocus`，确保下一帧 `View()` 与键盘操作完全同步。
- **帮助浮层滚轮语义双态**：高屏下无溢出时滚轮翻页（保留现有行为），矮屏下溢出时滚轮滚动帮助正文（保障 `80x24` 可阅读全部帮助条目），左右方向键与翻页按钮始终可用。
