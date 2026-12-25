# Tasks: tui-full-viewport-adaptive-layout

- [x] 1. 编写并校验 `tui-full-viewport-adaptive-layout` OpenSpec 变更提案
- [x] 2. 升级 `internal/tui/layout.go`、`model.go`、`theme.go`：取消 `maxContentWidth = 168` 缩盒、实现全高填充、`centerBlock` 与 `renderSidebarWorkspace` 响应式侧边栏原语及精确 `syncViewports()`
- [x] 3. 重构 `view_dashboard.go`、`view_protocols.go`、`view_certs.go`、`view_routing.go`、`view_subscription.go`、`view_core.go` 与 `help.go` 以复用统一原语并消除无谓截断/重复标题
- [x] 4. 扩充 `internal/tui/layout_test.go` 覆盖 `80×24`、`100×30`、`120×36`、`160×44`、`220×52` 全尺寸断言，并打印检查 `220×52` 与 `100×30` 真实渲染帧
- [x] 5. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过
- [x] 6. 勾选所有任务并提交原子 Conventional Commit
