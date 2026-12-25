# Tasks

- [x] 1. 在 `internal/tui/layout.go` 新增 `renderToolbarWrap(maxW int, btns ...string) string` 自动折行工具栏原语
- [x] 2. 在 `internal/tui/view_dashboard.go` 直显通用订阅链接与分流档位，并新增 L1 行动栏（`dash:copy`、`dash:sub`、`dash:preset`、`dash:reload`、`dash:doctor`、`dash:menu`）与共享 `openQuickPresetMenu()`
- [x] 3. 在 `internal/tui/view_protocols.go` 实现动态主按钮文案并直出 `proto:edit`、`proto:randport`、`proto:menu`
- [x] 4. 在 `internal/tui/view_certs.go` 直出 `cert:add`（精简子菜单）、`cert:bind`、`cert:sync`、`cert:menu`
- [x] 5. 在 `internal/tui/view_routing.go` 将首项二级导航更名为「分流档位」，并按 6 个子页分别直出 L1 高频按钮（`route:adblock`、`route:final`、`route:ipmode`、`route:rs:sync`、`route:rs:source`、`route:add`、`route:warp`、`route:tunnel`、`route:menu`）
- [x] 6. 在 `internal/tui/view_subscription.go` 直显分流档位与去广告状态，直出 `sub:copy`、`sub:preset`、条件 `sub:push` 与 `sub:menu`
- [x] 7. 在 `internal/tui/view_core.go` 按 4 个子页直出安全高频运维 L1 按钮（`core:reload`、`core:restart`、`core:check`、`core:upgrade`、`core:logs`、`core:api`、`core:export`、`core:override`、`core:menu`）并同步 `syncViewports()` 日志视口扣除
- [x] 8. 在 `internal/tui/mouse.go`、`internal/tui/model.go` 与 `internal/tui/help.go` 接通全部新增热区、快捷键、写锁保护、底栏提示与帮助说明
- [x] 9. 扩充 `internal/tui/layout_test.go` 与 `internal/tui/mouse_test.go`，覆盖多尺寸布局、自动折行、全部新增热区命中、档位切换与 L3 安全确认
- [x] 10. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 及 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并提交原子 Commit
