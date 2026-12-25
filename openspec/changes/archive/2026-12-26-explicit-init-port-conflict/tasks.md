# Tasks: explicit-init-port-conflict

- [x] 1. 在 `openspec/changes/explicit-init-port-conflict/` 完成变更提案、增量规格、设计与任务清单
- [x] 2. 扩展 `internal/service`（`InitOptions`、`InitPortConflict`、`InitPortConflictError`、`CheckInitPorts` 与 `Init` 前置无副作用检测）
- [x] 3. 扩展 `internal/cli/init_status.go`（补齐 `--hy2-port`、`--anytls-port`、`--auto-ports` 及可复制冲突处理方案与 JSON 信封）
- [x] 4. 更新 `internal/tui/`（清理静默避让文案、补齐自定义部署 4 端口表单、新增可点击冲突决策菜单与手动改端口表单、同步 `help.go`）
- [x] 5. 更新并扩充 `internal/service`、`internal/cli`、`internal/tui` 单元测试覆盖全部正常路径与冲突决策分支
- [x] 6. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 Linux amd64 交叉编译校验并提交
