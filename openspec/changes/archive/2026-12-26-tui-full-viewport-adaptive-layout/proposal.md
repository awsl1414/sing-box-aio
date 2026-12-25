# Proposal: tui-full-viewport-adaptive-layout

## Why

基于 `b18`（`tui-spatial-layout-overhaul`）与 `b20`（`protocol-readiness-and-compat`）在宽屏真机终端（如 `220×52`）实拍暴露的视觉与空间利用问题，当前 TUI 存在以下结构性缺陷：

- `maxContentWidth = 168` 居中缩盒限制导致超宽终端左右各留约 26~35 列大块空白断层，与顶栏、主标签栏、底栏无法左右无缝齐平。
- 业务卡片组默认按自然内容高度渲染，在宽屏高终端下仅占上半屏，底部留出 20~35 行大面积空白。
- `4 分流与隧道`（6 个子页）与 `6 内核与维护`（4 个子页）采用顶部两行横排标签堆叠，右上角按钮孤悬，拥挤且挤占纵向工作空间。
- 协议名称、证书路径、订阅链接与提示文案在宽屏下仍沿用较窄固定截断宽度，导致 `VLESS-HTTPUpgrade + E...` 与订阅 URL 出现无谓的 `...` 截断。
- 订阅页内嵌二维码贴左排列，标题首行重复「通用订阅链接」字样；弹窗、帮助浮层按钮风格与全幅视觉节奏仍存在细节不一致。

## What Changes

- **升级统一布局原语（`internal/tui/layout.go` + `model.go` + `theme.go`）**：
  - 取消 `maxContentWidth = 168` 缩盒限制，使 `layoutContext.contentW = termW`，顶栏、通知横幅、主标签栏、工作区卡片与底栏左右边缘 0..`w-1` 完全齐平。
  - 引入全高工作区填充预算，所有主工作区卡片组按 `ctx.bodyH` 撑满顶栏与底栏之间的全部垂直空间，同时严格限高避免底栏裁切或溢出。
  - 新增统一二级导航原语 `renderSidebarWorkspace(t uiTheme, zones *hitRegistry, ctx layoutContext, spec sidebarSpec, mainFn func(mainW, mainH int) string) (string, sidebarMetrics)`：
    - 宽屏（`w >= 100`）：左侧固定 `22` 列全高竖排侧边栏（高亮 `▸`、全宽点击热区、保持 `route:sub:*` / `core:sub:*` 兼容）+ 下区主胶囊操作按钮与简要状态摘要 + 右侧全高工作区。
    - 窄屏（`w < 100`）：自动切换为紧凑顶部横排二级标签条 + 下方主工作区，业务视图零重复代码。
  - 新增通用居中容器原语 `centerBlock(content string, width, height int) string`，统一服务于二维码、空状态卡片、部署成功页与浮层弹窗。
  - 新增 `sidebarMetrics` / `mainAreaForSidebar` 辅助计算，让 `syncViewports()` 精确同步 `subViewport`、`logViewport`、`coreOverride` 的真实可用宽高。
- **六大视图与浮层细节全局打磨**：
  - `1 仪表盘`：全宽全高 2×2 均衡工作台网格，上下两行按 `ctx.bodyH` 均衡撑满，系统警告/体检卡片纳入高度预算。
  - `2 协议与端口`：全宽全高左右分栏（左 `56%` / 右 `44%`），表格列宽随左侧实际宽度动态展开，彻底消除协议名截断。
  - `3 证书中心`：全宽全高左右分栏（左 `56%` / 右 `44%`），完整展示证书路径、域名与指纹摘要。
  - `4 分流与隧道`：全面接入 `renderSidebarWorkspace`（6 子页），右侧全高双栏/并排自适应；`分流预设` 右侧 3 档可点击卡片完整舒展无截断。
  - `5 订阅与通知`：全宽全高左右分栏（左 `44%` / 右 `56%`），左栏去重标题首行、完整展示订阅 URL、剩余空间用 `centerBlock` 将「手机扫码导入」与二维码优雅水平+垂直居中；右栏 5 格式切换胶囊 + 撑满全高的 `subViewport`。
  - `6 内核与维护`：全面接入 `renderSidebarWorkspace`（4 子页），`运行日志` 与 `配置与维护` 预览精确撑满右侧实际宽高。
  - 统一浮层细节：帮助浮层按钮改用统一胶囊（去掉裸 `[ ]` 方括号），确认弹窗/动作菜单/欢迎引导页在宽窄屏下均使用 `centerBlock` 保持居中与一致视觉节奏。
- **多尺寸真实渲染实测与自动化验收**：
  - 扩充 `internal/tui/layout_test.go`，覆盖 `80×24`、`100×30`、`120×36`、`160×44`、`220×52` 等尺寸下的边缘齐平、全高填充、底栏锚定、二级菜单响应式切换与热区命中、URL 完整展示与二维码左右对称居中。
  - 实测打印 `220×52` 与 `100×30` 真实渲染帧排查错位、撕裂、截断与多余空隙，通过 `gofmt -w .`、`make verify`、`go test -race ./...` 与 Linux amd64 静态交叉编译验证。

### Non-Goals

- 不修改 `internal/cli/`、`internal/service/`、`internal/state/`、`internal/render/` 等非 TUI 业务逻辑。
- 不新增外部依赖或引入旧版 Charm v1 路径。
- 不执行分支切换、归档或 `git push`。
