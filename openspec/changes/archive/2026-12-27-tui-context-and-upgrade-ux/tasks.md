# Tasks: tui-context-and-upgrade-ux

- [x] 创建 `openspec/changes/tui-context-and-upgrade-ux/` 四件套并通过 `make spec-validate`
- [x] 在 `internal/tui/forms.go` 与 `internal/tui/modals.go` 新增一等 `context` 现状摘要条原语并纳入高度预算
- [x] 实现 `activeForm.isLastVisibleStep()` 动态判断 `下一步 Enter` 与 `确认提交 Enter`
- [x] 落实全局单点快捷键提示契约（更新 `modals.go`、`model.go`、`forms.go`、`view_dashboard.go`）
- [x] 重构 `internal/tui/view_core.go`（与 `mouse.go`、`help.go`）为对称双卡、先检后升、版本切换与动态内核升级表单，并清除「更新自身」直译词
- [x] 清理 `internal/cli/self_update.go` 生硬文案（保留 CLI 命令与 flag 兼容契约）
- [x] 为 Tab 2 / Tab 3 / Tab 4 / Tab 5 / Tab 6 全部核心二级表单、菜单与确认框补齐现状摘要条并核验预填值
- [x] 更新受影响既有测试并新增 `internal/tui/context_upgrade_ux_test.go`
- [x] 运行 `gofmt -w .`、`make spec-validate`、`make sync`、`make verify`、`go test -race ./...`、`gopls check` 与 Linux amd64 构建
- [x] 提交全部改动到本地分支（不归档 OpenSpec、不 push）
