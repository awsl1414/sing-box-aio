# Tasks: tui-ux-design-system

- [x] 创建 `openspec/changes/tui-ux-design-system/`（`proposal.md`、`specs/tui-ux-design-system/spec.md`、`design.md`、`tasks.md`）
- [x] 重构 `internal/tui/theme.go`：实现 `detectDefaultDarkBg`、`newTheme(isDark bool)`、`newHuhTheme(isDark bool)`、`padVisualRight`、ANSI-aware `truncateVisual`、`formatVersionLabel` 并移除外层嵌套背景色
- [x] 重构 `internal/tui/forms.go`：强制 `WithShowHelp(false)`、动态同步主题闭包、`helpID`、触发键透传防御、`openActionMenu` 与 `openConfirmDialog`
- [x] 新增 `internal/tui/help.go`：实现 `helpItem`、`helpSpec` 注册/查询、6 页 + 欢迎页 + 表单/菜单/确认框默认文案、三段两列对齐渲染与 `←/→` 翻页
- [x] 升级 `internal/tui/messages.go`、`internal/tui/model.go`、`internal/tui/tui.go`：修复 `vv` 版本前缀、接入 `tea.RequestBackgroundColor` / `tea.BackgroundColorMsg` / `ctrl+t`、全局 `F1` 零状态丢失拦截、`m.busy` 写锁与按需 Spinner、动态唯一底栏、未初始化收口及 `initSuccessMsg` 钩子
- [x] 新增 `internal/tui/design_system_test.go` 覆盖全部新增设计系统与交互底座契约
- [x] 运行 `gofmt -l .`、`make sync`、`make verify` 与 `go test -race ./...` 全绿验证
