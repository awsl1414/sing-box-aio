# Proposal: tui-mouse-and-clipboard

## Why

当前 `internal/tui` 仅支持纯键盘交互，在现代终端（支持 SGR 鼠标报告与 OSC 52 剪贴板）下无法直接点击标签页、列表行、子页标签、订阅格式或弹窗按钮，也无法使用滚轮滚动列表与预览区。同时，`charm.land/huh/v2@v2.0.3` 源码完全不包含鼠标事件处理，无法原生支持可点击动作菜单与安全确认框。

此外，启用终端鼠标捕获后往往会与用户拖拽划词复制产生冲突，需要提供清晰且不会与 SSH `Enter`（`0x0D`）冲突的自由划词切换机制，以及基于 Bubble Tea v2 原生 OSC 52 的一键复制能力。

## What Changes

- **零依赖并发安全 Hitbox 区域引擎**（`internal/tui/mouse.go`）：
  - 基于零显示宽度私有 CSI 序列（`\x1b[9991;<num>z` / `\x1b[9992;<num>z`）实现 `hitRegistry`（nil-safe、内置 `sync.RWMutex`）。
  - 在 `renderLayout()` 返回前统一执行 `scanAndStrip`，逐行按 CJK 视觉列宽计算包围盒并彻底剥离所有标记（截断行安全自动闭合）。
  - 命中测试按面积最小、同面积最内层优先，精确区分弹窗内按钮与弹窗外遮罩。
  - 新增 `mouseEnabled`（默认 `true`）、450ms 双击窗口判定，以及 `F2` / `ctrl+g` / 底栏胶囊切换 `MouseModeCellMotion` 与 `MouseModeNone`（严禁使用 `ctrl+m`）。
- **统一 `activeForm` 架构下的自研可点击弹窗**（`internal/tui/modals.go`、`internal/tui/forms.go`）：
  - 保持 `m.form` (`*activeForm`) 作为单一弹窗真源及 `openActionMenu`/`openConfirmDialog` 既有签名不变。
  - 为 `formKindActionMenu` 与 `formKindConfirm` 接入轻量自研可点击渲染与交互（双主题适配、动态 `ctrl+t` 切换、长菜单滚动窗口、左对齐双按钮、高危默认取消、`busyWrite` 防连点保护）。
  - 为 `formKindStandard` 补齐 `modal:box`、`modal:help`、`modal:cancel` 区域、滚轮 `Shift+Tab`/`Tab` 切换字段（不误提交）及点外部遮罩安全取消。
- **层叠态严格隔离、全视图鼠标交互与 OSC 52 一键复制**（`internal/tui/model.go`、`help.go`、`view_*.go`）：
  - 严格按 `showHelp` > `busy && len(busySteps)>0` > `form != nil` > `initSuccess != nil` > 正常页面 优先级分发鼠标事件，屏蔽穿透点击与并发写操作。
  - 顶栏标签 `tab:0`..`tab:5`、底栏工具胶囊（`footer:mouse`、`footer:theme`、`footer:help`，窄屏自动精简）、帮助浮层翻页/关闭按钮及滚轮翻页。
  - 欢迎页、部署成功卡片与 6 大业务视图全部补齐点击、双击、滚轮与紧凑操作按钮。
  - 部署成功卡片与订阅页新增 `c` 键及可点击复制按钮，通过 `tea.SetClipboard`（OSC 52）复制并提示回退 `F2` 划词模式。
  - 同步更新帮助文案与自动化测试（`internal/tui/mouse_test.go`）。

### Non-Goals

- 不引入任何新的第三方 Go 依赖，严禁引入 Charm v1 路径。
- 不修改 `internal/service/`、`internal/state/`、`internal/render/` 等非 TUI 业务逻辑。
- 不执行归档（`make spec-archive`）与 `git push`。
