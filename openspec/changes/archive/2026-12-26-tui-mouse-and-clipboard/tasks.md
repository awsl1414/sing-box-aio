# Tasks: tui-mouse-and-clipboard

- [x] 创建 `openspec/changes/tui-mouse-and-clipboard` 变更提案并通过校验
- [x] 实现零依赖并发安全 Hitbox 区域引擎（`internal/tui/mouse.go`），含 `mark`、`scanAndStrip`、`hitAt`、双击检测与 `F2`/`ctrl+g` 切换逻辑
- [x] 实现统一 `activeForm` 架构下的可点击动作菜单与安全确认弹窗（`internal/tui/modals.go`、`internal/tui/forms.go`），含标准表单外框/底部按钮/滚轮切字段
- [x] 接入层叠态严格隔离、顶栏标签与底栏工具胶囊（`internal/tui/model.go`）以及帮助浮层点击/滚轮与文案更新（`internal/tui/help.go`）
- [x] 为欢迎页、部署成功卡片与 6 大业务视图补齐点击、双击、滚轮与 OSC 52 一键复制（`view_dashboard.go`、`view_protocols.go`、`view_certs.go`、`view_routing.go`、`view_subscription.go`、`view_core.go`）
- [x] 新增 `internal/tui/mouse_test.go` 全面覆盖区域引擎、模式切换、视图交互、弹窗隔离与 OSC 52 复制
- [x] 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 及 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过
- [x] 提交原子 Conventional Commit
