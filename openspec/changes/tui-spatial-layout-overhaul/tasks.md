# Tasks: tui-spatial-layout-overhaul

- [x] 1. 环境检查与 Spec 提案建立（`make sync`、`openspec/changes/tui-spatial-layout-overhaul/`）
- [x] 2. 新增统一布局体系 `internal/tui/layout.go`（`layoutContext`、`splitWidths`、`paneSpec`/`renderSplitPanes`、`renderSubTabRow`/`renderPageFrame`、`renderToolbar`、`viewportBoxHeight`/`viewportContentWidth`、两列对齐原语与集中式 `display*` 中文映射）并配合 `theme.go` 与 `mouse.go`（`renderCardSized`/`btnPrimary`/`btnSecondary`/`renderSubTabBar`）
- [x] 3. `model.go`：实现精确 `availBodyHeight()`、水平居中画布、`syncViewports()` 基于 `layoutContext` 与统一原语联动三个视口，以及 `renderLayout()` 非弹窗与弹窗安全高度约束
- [x] 4. 重构 `view_dashboard.go`：宽屏 2×2 等高卡片网格、部署成功卡片二维码并排布局、统一胶囊工具栏、消除 `w >= 88` 魔数
- [x] 5. 重构 `view_protocols.go`：宽屏左 58% 表格 / 右 42% 详情等高双栏、统一胶囊按钮、中文化（`主力`/`扩展`/`内置自签`/`TCP+UDP`）
- [x] 6. 重构 `view_certs.go`：消除顶部单行细条，宽屏左 58% 看板+提供商 / 右 42% 详情+调度概况等高双栏、统一按钮
- [x] 7. 重构 `view_routing.go`：统一 `renderSubTabRow` + `renderPageFrame`（右侧独立按钮），6 个子页全部基于 `renderSplitPanes` 宽屏等高双栏、中文化与 `route:preset:<name>` 点击支持
- [x] 8. 重构 `view_subscription.go`：精确同步 `subViewport`、宽屏左 42%（链接/状态/内嵌二维码/GitLab 摘要）/ 右 58%（格式标签+可滚动预览）等高双栏、中文化安全模式
- [x] 9. 重构 `view_core.go`：统一 `renderSubTabRow` + `renderPageFrame`，服务/接口/维护双栏等高与日志严格限高
- [x] 10. 精致化 `modals.go` 与 `help.go`：去除重复标题副标题、共用 `measureLabelColWidth` / `alignTwoColumn` 对齐原语、底部按钮统一 `btnSecondary`
- [x] 11. 新增 `internal/tui/layout_test.go` 全面回归测试（`80x24`/`120x36`/`220x55` 底栏不溢出、宽屏画布上限与双栏等高、菜单列对齐、中文化与鼠标回归）
- [x] 12. 运行 `gofmt -w .`、`make verify`、`go test -race ./...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并提交原子 commit
