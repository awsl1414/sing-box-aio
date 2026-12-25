# Design: tui-mouse-and-clipboard

## Context

`internal/tui` 使用 Bubble Tea v2（`v2.4.1`）、Lip Gloss v2（`v2.1.1`）、Bubbles v2（`v2.2.2`）和 Huh v2（`v2.0.3`）。经源码确认：
1. `charm.land/huh/v2@v2.0.3` 无任何鼠标事件处理。
2. Bubble Tea v2 原生提供 `tea.View.MouseMode`（`MouseModeCellMotion` / `MouseModeNone`）、`tea.MouseClickMsg`、`tea.MouseWheelMsg` 及 `tea.SetClipboard(string)`（OSC 52）。
3. 既有 `internal/tui/forms.go` 的 `newConfirmField` 與 AST 守卫 `TestNoRawHuhConfirmCalls`、`TestNoLegacyCharmV1Imports` 必须保持全绿。

## Architecture & Key Decisions

### 1. 零依赖私有 CSI Hitbox 引擎（`internal/tui/mouse.go`）
- 选用私有 CSI 序列 `\x1b[9991;<num>z`（开启）与 `\x1b[9992;<num>z`（闭合）。`z`（`0x7A`）落在 ECMA-48 CSI 终结字节范围 `0x40..0x7E` 内，因此 `lipgloss.Width` 与既有 `scanANSISequence` 均视其为零显示宽度。
- **`mark(id, content)` 按行包裹**：对多行内容逐行添加起止标记，避免 `lipgloss.JoinHorizontal` 并排卡片或 `lipgloss.Place` 居中留白造成包围盒跨卡片串区。
- **`scanAndStrip(raw)` 栈式扫描**：按 Unicode 字符与 `lipgloss.Width` 累计视觉列号，维护当前行活跃标记栈；即使 `truncateVisual` 截断丢失结束标记，行尾也会安全自动闭合；最终原子替换 `boxes` 并输出零标记文本。
- **`hitAt(x, y)` 优先级**：返回覆盖 `(x, y)` 的区域中面积最小者；面积相同时优先嵌套深度更深者，确保内层按钮优先于外层 `modal:box` 容器。
- **并发与零值安全**：`hitRegistry` 内置 `sync.RWMutex` 保障 `View()`（值接收器通过指针写）与 `Update()` 在 `-race` 下无竞态；所有方法对 `nil` 接收器安全无 panic。

### 2. 统一 `activeForm` 下的自研可点击弹窗（`internal/tui/modals.go`）
- 保持 `m.form`（`*activeForm`）为唯一弹窗真源，不新增平行弹窗字段，保留 `openActionMenu` 与 `openConfirmDialog` 原有函数签名与 `shouldDropTriggerBleed` 防透传逻辑。
- `formKindActionMenu`：维护 `menuItems`、`menuDesc`、`menuCursor`、`menuOffset`、`menuMaxVisible`、`menuSelect`，提供 CJK 列宽对齐、长列表滚动窗口、`1-9` 快捷选择、单击立即执行、滚轮移光标、`[ 帮助 F1 ]` 与 `[ 取消 Esc ]` 及遮罩外关闭。
- `formKindConfirm`：维护 `confirmDesc`、`confirmYes`、`confirmNo`、`confirmValue`、`confirmAction`，沿用左对齐双按钮与双主题青色品牌配色（无荧光粉），高危操作默认高亮 `Negative`，执行前严格校验 `busyWrite`。
- `formKindStandard`：继续托管 `huh.Form`，外框标记 `modal:box`，底部附加 `modal:help` 与 `modal:cancel` 按钮；鼠标滚轮映射为合成 `Tab`/`Shift+Tab`（`huh/v2` 中 `Submit` 仅绑定 `Enter`，`Tab` 在末字段不提交）。

### 3. 鼠标模式切换与层叠态隔离
- 全局鼠标/划词切换使用 `F2`（与 `F1` 成对）和 `ctrl+g`，避免 SSH 终端中 `ctrl+m == Enter (0x0D)` 的致命冲突。在 `m.showHelp` 和 `m.form != nil` 分支之前优先处理，确保表单输入态零草稿丢失。
- 严格层叠分发优先级：`showHelp` > `busy && len(busySteps)>0` > `form != nil` > `initSuccess != nil` > 正常页面。任意弹窗打开或 `busyWrite` 期间均屏蔽顶栏 `tab:0`..`tab:5` 点击。
- 6 大业务视图均统一补充紧凑可点击工具按钮（如 `[ 快捷操作 (a) ]`、`[ 复制订阅 (c) ]`），底栏右侧工具胶囊在 `< 96` 列窄屏下自动精简文案防止溢出。

### 4. OSC 52 一键复制
- 部署成功卡片（`success:copy` / `c`）与订阅页（`sub:copy` / `c`）统一调用 `tea.SetClipboard(...)`。
- 订阅页有对外订阅 URL 时优先复制订阅 URL；若处于 URI/Base64 格式或无对外 URL 时复制当前渲染内容，并在通知横幅中明确说明复制对象及 `F2` 划词回退方式。

## Verification Plan
- `internal/tui/mouse_test.go`：覆盖 zero-width、CJK/居中/截断剥离、嵌套命中、nil-safe、`MouseMode` 切换与草稿保留、`Enter` 不误切、真实渲染坐标点击/双击/滚轮、弹窗与 `busyWrite` 层叠隔离、标准表单滚轮不误提交、OSC 52 复制返回非空 `tea.Cmd`。
- 门禁：`gofmt -w .`、`make verify`、`go test -race ./...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio`。
