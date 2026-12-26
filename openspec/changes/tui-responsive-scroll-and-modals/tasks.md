# Tasks: tui-responsive-scroll-and-modals

## 1. OpenSpec 与统一原语
- [x] 1.1 创建 `openspec/changes/tui-responsive-scroll-and-modals/` 四件套并通过 `make spec-validate`
- [x] 1.2 在 `internal/tui/layout.go` 新增统一垂直滚动窗口原语 `sliceScrollWindow` 与滚动提示格式化辅助函数
- [x] 1.3 在 `internal/tui/modals.go` 新增 `modalVertChrome` 与 `modalMaxBodyLines` 统一高度预算原语，移除 `h-16` 魔数并保障 12 项动作菜单在 `80x24` 全边框封闭

## 2. 长表单滚动、帮助浮层与冗余断言清理
- [x] 2.1 在 `internal/tui/forms.go` 与 `internal/tui/modals.go` 为 `activeForm` 增加滚动偏移、焦点字段自动跟随与固定底栏按钮
- [x] 2.2 在 `internal/tui/form_mouse.go` 清理 5 处冗余 `.(huh.Field)` 同类型断言
- [x] 2.3 在 `internal/tui/help.go`、`internal/tui/model.go` 与 `internal/tui/mouse.go` 为 `F1` 帮助浮层接入固定顶底与可滚动正文视口，并保持零丢态返回及高屏滚轮翻页

## 3. 页面级滚动容器、仪表盘窄屏优化与非挤压通知条
- [x] 3.1 在 `internal/tui/model.go`、`internal/tui/mouse.go` 与 `internal/tui/view_dashboard.go` 接入 `pageScroll` 按 Tab 垂直滚动容器与窄屏仪表盘紧凑快捷按钮布局
- [x] 3.2 在 `internal/tui/model.go` 将通知横幅改为单行无边框状态条（`noticeOK` 3.5s / `noticeWarn` 与 `noticeErr` 8s）并在统一 `switchActiveTab` 中清理旧 `noticeOK`

## 4. 离线回归测试与门禁校验
- [x] 4.1 新增 `internal/tui/responsive_scroll_test.go`，覆盖 `80x24` 与 `160x45` 下的 6 页底边框/滚动、长表单连续 `Tab` 跟随、12 项菜单封边、L1/L2 帮助浮层封边与零丢态、单行通知条与切页清理
- [x] 4.2 运行 `gofmt -w .`、`make spec-validate`、`make verify`、`go test -race ./...` 及 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 全部通过
