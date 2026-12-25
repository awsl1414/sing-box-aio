# Design: tui-full-viewport-adaptive-layout

## Overview

本次变更将 `internal/tui/layout.go` 升级为真正的全终端自适应满屏布局引擎，所有布局决策集中沉淀为统一原语，避免在 6 个视图中堆砌硬编码宽度与高度魔数。

## Architecture & Primitives (`internal/tui/layout.go`)

1. **全幅与断点常量**：
   - 删除 `maxContentWidth = 168` 限制，`contentWidth(w)` 直接返回 `max(w, minTermWidth)`。
   - `sidebarBreakpoint = 100`：当 `termW >= 100` 时启用左侧竖排二级导航栏（`sidebarWidth = 22`）；低于 `100` 自动退化为顶部横排二级标签条。
   - `wideBreakpoint = 96`：双栏分栏 `renderSplitPanes` 的统一触发阈值。计算收益：
     - `80×24`（无侧边栏）：`80 < 96`，自然上下堆叠。
     - `100×30`（含 22 列侧边栏）：右侧主区 `77 < 96`，自然上下堆叠；无侧边栏页面 `100 >= 96`，均衡双栏。
     - `120×36`（含 22 列侧边栏）：右侧主区 `97 >= 96`，左右等高双栏！
     - `160×44` / `220×52`：宽敞全高双栏/工作台，信息无截断。

2. **统一全高分栏 `renderSplitPanes` 与 `renderEqualRow`**：
   - `renderSplitPanes(t, totalW, targetH, leftRatio, left, right)`：宽屏下左右卡片统一取 `max(leftNat, rightNat, targetH)` 等高并排；窄屏下当 `targetH > 0` 时按合理比例分配（或优先保证完整可读，由外层 `clampLinesCount` 兜底绝不溢出底栏）。
   - `centerBlock(content string, width, height int) string`：使用 `lipgloss.Place`（当 `height > 0` 时双向居中，否则水平居中）统一处理二维码、部署成功页、空状态与弹窗。

3. **统一侧边栏工作区原语 `renderSidebarWorkspace`**：
   ```go
   type sidebarSpec struct {
       title      string
       labels     []string
       activeIdx  int
       zonePrefix string
       actionBtn  string
       summary    []string
   }

   type workspaceMetrics struct {
       useSidebar bool
       barHeight  int
       mainW      int
       mainH      int
   }
   ```
   - `sidebarWorkspaceMetrics(ctx layoutContext) workspaceMetrics` 作为唯一事实源，同时供 `renderSidebarWorkspace` 与 `syncViewports()` 调用，彻底杜绝尺寸不一致！
   - 宽屏（`ctx.termW >= sidebarBreakpoint`）：
     - 侧边栏外框宽 `sidebarWidth`（22），外框高 `ctx.bodyH`（全高）。
     - 上区逐行渲染子菜单项（选中项使用 `t.accent` / 反色高亮与 `▸` 指示，全内宽 `padVisualRight` + `zones.mark(zonePrefix+i, ...)` 扩大点击热区）。
     - 中间弹性空白自动撑开，下区绘制分割线 + `actionBtn` 主胶囊按钮 + 简要状态摘要（如当前子页计数/已启用数量），底边与右侧工作区底边精准齐平。
     - 右侧通过 `joinSplit(sidebar, mainBody)` 无缝拼接。
   - 窄屏（`ctx.termW < sidebarBreakpoint`）：
     - 复用 `renderSubTabRow`，下方 `mainBody` 按 `mainH = max(ctx.bodyH - barH, cardChromeLines+1)` 渲染。

4. **六大视图与浮层重构要点**：
   - `view_dashboard.go`：
     - 证书预警横幅与系统提示卡片宽度改为 `max(w, 20)`，左右完全齐平。
     - 扣除可选横幅/体检卡片后，将剩余 `rowAvailH` 平均分配给上半行（`服务器环境` + `服务与运行状态`）和下半行（`已启用协议与端口` + `订阅服务与证书健康`），实现均衡 2×2 满屏工作台。
   - `view_protocols.go`：
     - 调整 `protoLeftRatio = 0.56`；表格名称列与证书列随 `tableInnerW` 动态伸展（不再硬上限 22/12 列），让 `VLESS-HTTPUpgrade + ECH` 等长名称在宽屏下完整呈现。
     - 左右等高填满 `ctx.bodyH`。
   - `view_certs.go`：
     - 调整 `certLeftRatio = 0.56`；表格列宽及右栏路径/域名/指纹摘要随实际宽度完整展现，左右等高填满 `ctx.bodyH`。
   - `view_routing.go`：
     - 接入 `renderSidebarWorkspace`（传入 `route:sub:`、主操作按钮 `快捷操作 a` 和摘要信息）。
     - 全部 6 个子页（`分流预设`、`规则集`、`服务端规则`、`自定义规则`、`外部出口`、`WARP/隧道`）使用右侧实际 `(mainW, mainH)` 撑满全高。
     - `分流预设` 右侧 3 档可点击卡片的描述文本按宽裕内宽完整换行或展示，避免截断。
     - `规则集`、`服务端规则`、`自定义规则`、`外部出口` 在空数据时使用 `centerBlock` 居中呈现空状态引导。
   - `view_subscription.go`：
     - 调整 `subLeftRatio = 0.44`（给完整 URL 与二维码更舒适空间，右栏仍占 `56%` 供代码预览）。
     - 左栏首行去掉重复的「通用订阅链接」字样（由卡片标题承担），完整展示 URL 不截断。
     - 左栏剩余高度与宽度足以容纳二维码时，使用 `centerBlock` 将「手机扫码导入」标题与二维码整体水平+垂直居中于剩余空间内。
     - 右栏 `subViewport` 精确按 `viewportBoxHeight(ctx.bodyH, subFormatBarRows)` 撑满剩余高度。
   - `view_core.go`：
     - 接入 `renderSidebarWorkspace`（传入 `core:sub:`、主操作按钮 `快捷操作 a` 和摘要信息）。
     - 4 个子页均撑满 `(mainW, mainH)`，`logViewport` 与 `coreOverride` 尺寸与 `syncViewports()` 完全一致。
   - `model.go` / `theme.go` / `help.go`：
     - `renderNoticeBanner(w)` 宽度改为 `max(w, 20)`，与卡片外框齐平。
     - `renderLayout()` 删除居中缩盒逻辑，并在非弹窗视图结束后用 `gap` 填充（若存在少量误差）将底栏稳定锚定在终端最后一行；所有 `renderCardSized` 的卡片外框高度预算精确。
     - `renderHelpOverlay` 底部按钮去掉裸 `[ ... ]` 方括号，统一使用 `btnSecondary` / `btnPrimary` 胶囊。
     - `renderFormOverlay`、`renderBusyOverlay`、`renderWelcomeOnboarding`、`renderDashboardInitSuccess` 复用 `centerBlock` 居中容器。

## Trade-offs & Risks

- **窄屏 `80×24` 垂直空间紧张**：全高策略必须服从“底栏永不裁切”第一原则。对于 `80×24` 下 `ctx.bodyH = 19` 的极端情况，堆叠视图仅在 `w >= wideBreakpoint` 时强制平分/撑满，窄屏保留安全限高与 `clampLinesCount` 兜底。
- **既有测试兼容性**：`layout_test.go` 中旧测试 `TestWideCanvasCapAndEqualHeightSplits` 曾断言 `contentSpan <= 168` 与 `leftPad >= 20` 及旧的顶部横排子标签位置，本次需要将其升级为新的全终端齐平、全高填充、左侧竖排侧边栏与居中二维码断言，同时确保 `mouse_test.go`、`design_system_test.go`、`readiness_test.go`、`tui_test.go` 全部继续通过。
