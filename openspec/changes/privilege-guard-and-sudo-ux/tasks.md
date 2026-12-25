# Tasks: privilege-guard-and-sudo-ux

- [x] 1. 在 `internal/app/errors.go` 中新增 `ExitPermission = 5`、`PermissionError` 与 `IsPermissionError`
- [x] 2. 在 `internal/service/service.go`、`apply.go`、`uninstall.go` 读写 `state.json` 路径优先判定 `app.IsPermissionError(err)` 并返回 `permission_denied`
- [x] 3. 新增 `internal/cli/privilege.go`，实现 Cobra Annotation 权限声明、`isSystemManagedPath`、`formatSudoCommand` 与前置拦截钩子
- [x] 4. 更新 `internal/cli/root.go` 及免 root 命令（`version`、`completion`、`doctor`、`route preset list`），完成 `EffectiveUID`/`RuntimeGOOS` 注入、统一错误归一化、双模 `sudo` 提示与动态 `errorHint`
- [x] 5. 更新 `internal/tui/model.go` 与 `internal/tui/view_dashboard.go`，确保权限错误不会误进欢迎引导页并统一输出中文权限提示
- [x] 6. 更新 `scripts/install.sh` 与 `scripts/install_test.sh`，加入下载前目录可写性预检、动态 `Next steps` 与零下载回归测试
- [x] 7. 新增 `internal/cli/privilege_test.go` 与 `internal/tui/tui_test.go` 权限测试，覆盖全部边界矩阵
- [x] 8. 运行 `gofmt -w .`、`make verify`、`go test -race ./...`、`sh scripts/install_test.sh` 与 Linux amd64 交叉编译验证并提交
