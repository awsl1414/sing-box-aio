# Design: tui-spatial-layout-overhaul

## Context

`internal/tui` 使用 Go + Bubble Tea v2（`charm.land/bubbletea/v2`、`bubbles/v2`、`lipgloss/v2`、`huh/v2`）。既有能力已覆盖浅/深双主题、`hitRegistry` 零宽私有 CSI 鼠标命中、OSC 52 复制、表单确认按钮左对齐与权限/端口冲突防御。本次重构仅限 `internal/tui`，零外部新依赖。

## Key Decisions

1. **统一布局体系（`internal/tui/layout.go`）**
   - 集中定义唯一事实源常量：`minTermWidth = 40`、`minTermHeight = 16`、`maxContentWidth = 168`、`wideBreakpoint = 112`、`paneGap = 1`、`cardBorderLines`/`cardTitleLines`/`cardChromeLines`/`cardHorizChrome`、`toolbarGap` 以及各视图固定比例常量。
   - `layoutContext`（由 `m.layoutContext()` 生成）一次性计算 `termW`、`termH`、`contentW`、`bodyH`、`isWide`，全应用共享，彻底消除 `view_dashboard.go`（`w >= 88`）、`model.go`（`m.height - 15`）等分散魔数。
   - 统一空间原语：
     - `splitWidths(totalW int, leftRatio float64, minLeft, minRight int) (leftW, rightW int)`：统一比例分栏宽度计算。
     - `paneSpec` + `renderSplitPanes(theme, totalW, minH, leftRatio, left, right)`：宽屏自动等高左右并排，窄屏自动上下堆叠；6 个视图一律声明式调用，禁止各自手写 `JoinHorizontal` 分支。
     - `renderSubTabRow(...)` + `renderPageFrame(subTabBar, body)`：分流与内核子导航栏与右对齐动作按钮完全共用。
     - `renderToolbar(btns ...string)` + `theme.btnPrimary` / `theme.btnSecondary`：全站胶囊按钮统一样式与间距。
     - `viewportBoxHeight(availH, extraChromeLines)` 与 `viewportContentWidth(paneW)`：统一计算 `subViewport`、`logViewport`、`coreOverride` 尺寸。
2. **精确高度预算引擎**
   - `availBodyHeight()` 动态测量 `header`、`tabs`、可选 `banner` 与 `footer` 的真实 `lipgloss.Height`，返回 `max(m.height - chromeH, 4)`。
   - `syncViewports()` 基于 `layoutContext()` 与 `splitWidths`/`viewportBoxHeight`/`viewportContentWidth` 同步三个滚动视口；切换窗口尺寸、加载快照、切换标签/子页、展示/清理通知横幅时触发刷新。
   - `renderLayout()` 中 header/tabs/banner/footer 使用全宽 `w`；非弹窗 `body` 按 `contentW` 渲染并在 `w > contentW` 时水平居中，最终按 `availH` 做行级安全裁剪（在 `zones.scanAndStrip(...)` 之前），确保底栏 100% 永远可见。
   - 注意：`charm.land/lipgloss/v2` 的 `Width`/`Height` 均包含边框与内边距，因此 `renderCardSized` 直接传目标外框尺寸（`Width(targetW).Height(minHeight)`），确保左右并排卡片底边框严格处于同一行。
3. **集中式中文语义映射表（`layout.go`）**
   - `displayProtocolGroup`、`displayCertRef`、`displayTransport`、`displayIPMode`、`displayIPStrategy`、`displayRoutePreset`、`displayRoutePolicy`、`displayTLSMode`、`displayRuleScope` 集中定义于 `layout.go`，各视图与详情卡片统一调用，彻底消除裸英文枚举。
4. **弹窗与帮助页共享两列对齐原语**
   - `layout.go` 提供 `measureLabelColWidth(labels, minW, maxW)` 与 `alignTwoColumn(label, sep, desc, colW)`，供 `modals.go` 动作菜单与 `help.go` 帮助页共用。
   - 动作菜单收敛重复标题（仅保留主标题 + 一行简短说明），菜单项 `— 描述` 垂直对齐到同一列，弹窗底部按钮统一改为 `btnSecondary` 胶囊风格。
5. **6 视图自适应分栏与部署成功卡片优化**
   - 仪表盘、协议、证书、分流（全部 6 个子页，含可点击 `route:preset:<name>`）、订阅（宽屏左栏空间充足时直接内嵌 QR）、内核（服务/接口/维护双栏与日志限高）全部基于 `renderSplitPanes` 与 `renderPageFrame` 声明式组装。
   - 部署成功卡片（`renderDashboardInitSuccess`）在宽高充足时采用协议指引与 QR 二维码并排布局，避免 21 行 QR 挤出屏幕底栏。

## Risks & Trade-offs

- **极小终端（80x24）**：24 行减去顶栏 2 行 + 分割线 1 行 + 标签栏 1 行 + 底栏 2 行 = 可用体高仅 18 行。仪表盘/协议/证书等卡片堆叠在 80x24 下无法同时完整呈现所有信息，因此必须在保持核心信息与操作可见的前提下，严格执行高度预算保护，确保底栏永远可见、不产生截断乱码。
- **ANSI 截断与 hitRegistry**：按行切片裁剪 `body` 时保留完整行（不做行内破坏），随后由 `scanAndStrip` 统一剥离私有标记并建立精准包围盒。
- **既有测试兼容性**：`TestModelDashboardAndNavigation` 检查 `self_signed`（来自预警证书 `Tag`），保持证书 `Tag` 原样显示；`TestConfirmButtonsLeftAlignedAcrossVaryingTitleLengths` 与 `TestNoRawHuhConfirmCalls` 不受影响。
