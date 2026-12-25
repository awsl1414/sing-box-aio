# Tasks: tui-form-full-mouse

- [x] 1. 编写并校验 OpenSpec 变更提案（`proposal.md`、`specs/tui-form-full-mouse/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 新增 `internal/tui/form_mouse.go` 实现 `formMouseState`、`formMouseTheme`、`clickableField`、`newFormGroup`、热区标注（通用字段 / `Confirm` 双按钮 / `Select[string]` 逐行选项）以及安全聚焦/切换/提交辅助函数。
- [x] 3. 更新 `internal/tui/forms.go` 与 `internal/tui/modals.go`：接入 `formMouseTheme`、在 `openFormFromKey` 初始化前绑定 `zones`、解包 `*clickableField` 供 `formFooterHint()` 使用、升级 `formKindStandard` 底部闭环按钮栏（`modal:submit` / `modal:prev` / `modal:help` / `modal:cancel`）并接入表单点击分发。
- [x] 4. 将 `internal/tui/` 中除 `form_mouse.go` 外全部 `huh.NewGroup(...)`（业务视图与测试）迁移至 `newFormGroup(...)`。
- [x] 5. 完成全站其他页面鼠标完整性巡检，补齐欢迎引导页胶囊提示（`welcome:help`）与帮助浮层顶部页签点击（`help:tab:<idx>`）。
- [x] 6. 新增 `internal/tui/form_mouse_test.go`：`TestNoRawHuhGroupCalls`、`TestInitFormFullMouseInteraction`、`TestFormSelectMouseClickAndValidationSubmit` 及欢迎页/帮助浮层页签点击测试，确保全部既有测试全绿。
- [x] 7. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并提交原子 Conventional Commit。
