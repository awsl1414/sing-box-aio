# Proposal: tui-spatial-layout-overhaul

## Why

当前 `sing-box-aio` 的 TUI 在桌面/宽屏终端（120~240 列）与常规终端（80~119 列）下存在多处空间排布与视觉一致性缺陷：

- 超宽终端下内容直接拉伸至全宽（例如 220 列），造成极长细条卡片与右侧大面积空白，阅读视线跨度过大。
- `syncViewports()` 未基于实际渲染的顶栏、标签栏、通知横幅与底栏高度动态计算可用高度，也未考虑宽屏双栏后的右栏宽度；订阅页与日志页内容较长时会将底栏挤出屏幕导致不可见。
- 6 个业务视图在宽屏下大多仍采用上下堆叠布局，信息密度不均衡，缺乏等高左右分栏；协议、分流、订阅等页面仍残留裸英文状态枚举（`primary`、`extension`、`self_signed`、`both`、`balanced`、`prefer_ipv4`、`none` 等）。
- 交互按钮样式不统一，混用实心色块与裸文字方括号；二级子标签条将 `[ 快捷操作 (a) ]` 挤作最后一个标签；动作菜单存在三行重复标题叠加以及 `— 描述` 未垂直对齐的问题。

## What Changes

- **全局空间骨架与严格视口高度预算**（`internal/tui/theme.go`、`internal/tui/model.go`）：
  - 顶栏、分割线、主标签栏与底栏始终铺满终端全宽 `w`。
  - 主内容画布宽度引入上限约束 `contentW = min(w, 168)`；当 `w > 168` 时水平居中呈现，消除超宽屏长细条与大面积空白。
  - 新增 `availBodyHeight()` 精确扣除顶栏、分割线、主标签栏、当前通知横幅与底栏行数；`syncViewports()` 同步计算 `subViewport`、`logViewport`、`coreOverride` 宽高并在 `renderLayout()` 对非弹窗超长 `body` 做安全限高，保证 6 个视图在 `80x24`、`120x36`、`220x55` 下总渲染行数 `<= m.height` 且底栏永远可见。
- **等高卡片与统一按钮/子标签条系统**（`internal/tui/theme.go`、`internal/tui/mouse.go`）：
  - 新增 `renderCardSized(title, body string, width, minHeight int, active bool) string`、`joinSplit(left, right string) string` 与 `splitWidths(totalW, leftPct int) (int, int)` 支撑宽屏等高双栏。
  - 新增 `btnPrimary(label string)`、`btnSecondary(label string)` 胶囊按钮样式（品牌色/柔和中性底色、`Padding(0, 1)`、无冗余方括号），并将底栏、工具栏与弹窗底部按钮风格收口一致。
  - 新增 `renderSubTabBar(tabs []string, activeIdx int, rightAction string, width int) string`，将子标签与右侧独立操作按钮拉开对齐。
- **6 大业务视图自适应分栏重构与剩余英文中文化**（`view_dashboard.go`、`view_protocols.go`、`view_certs.go`、`view_routing.go`、`view_subscription.go`、`view_core.go`）：
  - 以 `contentW >= 112` 为宽屏双栏阈值，`< 112` 自动优雅退化为上下堆叠，保留全部既有 `zones.mark(...)` ID 与鼠标交互兼容。
  - 仪表盘优化为均衡 2 列卡片网格；协议页左列表+右详情等高并排并中文化分组/证书引用/IP 输出；证书页消除顶部超宽 1 行细条，左看板+右详情及调度概况等高并排；分流页使用独立 `renderSubTabBar` 并在 6 个子页全面实现双栏等高及中文化（含可点击 `route:preset:<name>`）；订阅页左链接/状态/内嵌二维码+右严格限高预览双栏等高；内核页使用 `renderSubTabBar` 并在服务/接口/维护子页实现双栏等高、日志严格限高。
- **动作菜单与确认弹窗精致化**（`internal/tui/modals.go`）：
  - 收敛重复堆叠标题，保留清晰主标题与一行简短说明。
  - 按标签最大视觉列宽使用 `padVisualRight` 将所有菜单项的 `— 描述` 垂直对齐到同一列。
  - 弹窗底部 `帮助 F1`、`取消 Esc` 统一改为 `btnSecondary` 胶囊风格。
- **全面回归测试**（`internal/tui/layout_test.go`）：
  - 新增 `TestAllViewsFitHeightAndKeepFooterVisible`（覆盖 `80x24`、`120x36`、`220x55` 全视图与超长订阅/日志内容及分流各子页）。
  - 新增宽屏画布上限与双栏等高对齐断言、动作菜单 `—` 列对齐与无冗余副标题断言、中文化状态词断言，并确保既有鼠标/按钮左对齐/无 v1 导入/无裸 `huh.NewConfirm` 门禁全绿。

### Non-Goals

- 不修改 `internal/cli/`、`internal/service/`、`internal/state/`、`internal/render/` 等非 TUI 业务层。
- 不引入任何外部新依赖或旧版 Charm v1 路径。
- 不执行归档与 `git push`。
