# Proposal: tui-responsive-scroll-and-modals

## Why

基于 `oracle-a1` 实机双分辨率（`160x45` / `80x24` / `100x30`）UX/UI 深度审计，当前 TUI 在窄屏（`80x24`）及矮终端存在 3 项 P0 级阻断缺陷、1 项 P1 级全局布局挤压缺陷，以及 `form_mouse.go` 中 5 处 `gopls` 检出的冗余同类型断言：

- **P0-1 长表单无内部滚动**：`activeForm.viewStandard` 直接输出完整 `a.form.View()`，外层 `clampLinesCount` 在 `80x24` 粗暴截掉底部字段、提交按钮与聚焦光标 `┃`，多字段表单（如 `VMess-WS` 编辑、S3 证书导入）完全无法盲操提交。
- **P0-2 窄屏堆叠一级页面无垂直滚动容器**：`renderSplitPanes` 在窄屏纵向堆叠多张卡片，`renderLayout` 用 `clampLinesCount` 硬切超出 `availH` 的下半区（仪表盘 6 个快捷按钮 0 行可见，各页底卡底边框消失）。
- **P0-3 动作菜单与 `F1` 帮助浮层高度预算失真**：`menuMaxVisibleForHeight(h)` 使用 `h-16` 魔数导致 11~12 项菜单在 `80x24` 裁掉底边框；`renderHelpOverlay` 缺少高度预算与滚动视口，裁掉 `上一页 / 下一页 / 关闭 Esc` 按钮。
- **P1-1 全局通知横幅占 3 行且跨 Tab 滞留**：带边框的 3 行通知横幅滞留 8 秒且切页不消退，动态扣减 `availBodyHeight` 导致整屏上下跳动与 Tab 5 二维码闪烁。
- **静态检查清理**：`form_mouse.go` 中 `WithTheme`/`WithKeyMap`/`WithWidth`/`WithHeight`/`WithPosition` 存在 5 处冗余 `.(huh.Field)` 同类型断言。

## What Changes

- **统一垂直滚动窗口原语**（`internal/tui/layout.go`）：新增 `sliceScrollWindow` / 滚动指示格式化原语，供长表单、帮助浮层与窄屏一级页面共同复用；按行切片天然兼容 `hitRegistry.mark` 的逐行零宽私有 CSI 热区，确保滚动后仅可见元素保留精确坐标且零残留。
- **统一模态框高度预算原语与长表单可滚动视口**（`internal/tui/modals.go`、`internal/tui/forms.go`、`internal/tui/form_mouse.go`）：
  - 新增 `modalVertChrome(availH)` 与 `modalMaxBodyLines(availH, fixedChromeLines)`，彻底消除 `h-16` 魔数，紧凑终端自动收紧模态框上下留白确保 `╭───╮` 到 `╰───╯` 全边框封闭；
  - `activeForm` 维护 `scrollOffset` / `followFocus` 状态，固定顶部标题/说明与底部 `确认提交 Enter / 上一步 / 帮助 F1 / 取消 Esc` 操作栏，依据聚焦字段的 `form:field:<g>:<f>` 热区（及 `┃` 光标 / `▸ ` 选中行回退特征）自动跟随滚动；
  - 清理 `form_mouse.go` 5 处冗余 `.(huh.Field)` 断言。
- **可滚动 `F1` 帮助浮层**（`internal/tui/help.go`、`internal/tui/model.go`、`internal/tui/mouse.go`）：固定顶部标题、页签导航条与底部 `← 上一页 / 下一页 → / 关闭 Esc` 按钮行，正文与说明区接入 `sliceScrollWindow` 支持 `↑/↓`、`j/k`、`PgUp/PgDn` 及鼠标滚轮滚动；内容完整落入视口时滚轮保持翻页行为，关闭后 100% 零丢态返回。
- **窄屏堆叠一级页面统一垂直滚动容器**（`internal/tui/layout.go`、`internal/tui/model.go`、`internal/tui/mouse.go`、`internal/tui/view_dashboard.go`）：
  - 为 `Model` 增加按 Tab 独立的 `pageScroll [viewCount]int` 状态；当主内容自然高度超出 `availH` 时启用垂直滚动并展示底部滚动位置提示（`↑/↓` / `PgDn` · `XX%`），内容未超出时不显示多余指示；
  - 支持 `pgup` / `pgdown`、鼠标滚轮及非列表页（仪表盘）的 `j/down`、`k/up` 平滑滚动；
  - 窄屏仪表盘紧凑编排 6 个常用快捷按钮，确保轻滚即可触达全部快捷操作与完整底边框。
- **非挤压单行通知状态条与切页自动清理**（`internal/tui/model.go`）：
  - 将 3 行带边框通知横幅改为单行无边框紧凑状态条（恒占 1 行）；
  - 成功提示自动消退缩短至 `3.5s`（警告与错误保持 `8s` 并可 `Esc` 手动清除）；
  - 统一 `switchActiveTab`，切换顶层 Tab 时自动清理上一页面的旧 `noticeOK` 提示（保留未读警告/错误）。
- **离线确定性测试**（新增 `internal/tui/responsive_scroll_test.go`）：覆盖 `80x24`（及 `160x45`）下 6 大一级页面底边框与滚动可见性、长表单 `Tab` 连续聚焦跟随与固定底栏、12 项动作菜单全状态封边、L1/L2 `F1` 帮助浮层封边与零丢态恢复、单行通知条与切页清理。

### Non-Goals

- 不修改 `go.mod`、`internal/render/`、`internal/service/`、`internal/state/`、`internal/cli/` 及 `internal/tui/{theme,view_protocols,view_subscription,view_routing,view_core}.go`。
- 不在本批次处理日志双时间戳精简、订阅 URI 折行、二维码全屏弹窗、默认主题极性调整或协议表单下拉统一（由后续批次 2/3 承接）。
