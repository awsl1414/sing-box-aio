# Tasks: tui-polish-theme-and-consistency

- [x] 1. 创建并校验 OpenSpec 变更四件套（`openspec/changes/tui-polish-theme-and-consistency/`）
- [x] 2. 主题系统默认深色优先、失焦确认框 `●/○` 符号标识、清除 `type theme = uiTheme` 兼容别名
- [x] 3. 调整 `wideBreakpoint = 112` 并优化宽屏仪表盘上半区紧凑高度分配
- [x] 4. 放宽动作菜单大屏容量至 `18`，增加 `Group`/`Danger` 分组标红与右对齐序号，按运行态过滤不可用项，移除确认弹窗重复「取消 Esc」按钮
- [x] 5. 在 `internal/service` 建立跳跃/复用端口唯一权威格式化入口并收口 TUI 与 CLI 四处调用，统一全仓术语（清除「额外」）
- [x] 6. 统一协议表单「证书引用」下拉选择器、新增 `displayBindTarget` 中文绑定目标展示与折行、OS 版本去重、协议列对齐、体检 `键: 值` 格式与 WARP `Reserved` 格式化
- [x] 7. 保留 `80x24` 底栏精简键位提示、补齐 Tab 5 底栏提示、清理 Tab 2 三重重复提示、优化 Tab 4 窄屏短子标签/动态方向文案/空态紧贴按钮与 `n` 键新增
- [x] 8. 补充 `internal/tui/polish_consistency_test.go` 全覆盖离线表驱动测试并同步更新受影响断言
- [x] 9. 通过 `gofmt`、`make spec-validate`、`go vet & test`、`go test -race ./...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并提交到当前分支（注：`make verify` 中 `rulesync generate --check` 报既有环境差异，未改动 `.rulesync/` 或生成目录）
