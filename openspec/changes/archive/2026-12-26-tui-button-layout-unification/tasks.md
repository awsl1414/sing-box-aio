# Tasks: tui-button-layout-unification

- [x] 1. 在 `internal/tui/forms.go` 新增 `newConfirmField` 与 `formWidthForWindow` / `setWidth`。
- [x] 2. 全量迁移 `internal/tui/` 全部 7 个文件中的所有 `huh.NewConfirm()` 调用至 `newConfirmField(...)`（30 处）并核查按钮文案对称简洁。
- [x] 3. 在 `internal/tui/theme.go` 实现聚焦态/失焦态按钮三阶视觉层级并统一 `Padding(0, 2).MarginRight(2)`。
- [x] 4. 巡检并修复欢迎引导页选项对齐、成功卡片提示分隔符、`activeForm` 窗口缩放联动及子页标签条防溢出。
- [x] 5. 新增 `TestNoRawHuhConfirmCalls`、`TestConfirmButtonsLeftAlignedAcrossVaryingTitleLengths`、`TestHuhThemeFocusedVsBlurredButtonHierarchy` 及欢迎页/缩放回归断言。
- [x] 6. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过。
- [x] 7. 勾选全部任务并提交原子 Conventional Commit。
