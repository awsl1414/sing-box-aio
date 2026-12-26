# Tasks: self-update

- [x] 起草 `openspec/changes/self-update/` 四件套（`proposal.md`、`design.md`、`specs/self-update/spec.md`、`tasks.md`）
- [x] 实现 `internal/selfupdate` 核心包（平台校验、GitHub Release 检查、`.sha256` / `SHA256SUMS` 解析、下载前权限预检、128 MiB 流式下载、SHA-256 校验、预切换自检、原子替换备份与订阅服务重启回滚）
- [x] 在 `internal/service/self_update.go` 与 `service.Deps` 接入共享编排层（免 `state.json` 初始化、自动联动 `sing-box-aio-sub`）
- [x] 新增 `internal/cli/self_update.go` 并注册至 `internal/cli/root.go`（`markPrivilegeNone`、全参数与 `--json`）
- [x] 更新 TUI Tab 6（`internal/tui/view_core.go`、`mouse.go`、`model.go`、`messages.go`、`help.go`）清晰区分 `sing-box` 内核更新与 `sing-box-aio` 自身更新
- [x] 同步更新 `README.md`、`README.en.md`、`docs/FEATURE_TREE.md`、`docs/ARCHITECTURE.md`
- [x] 编写离线确定性单元测试（`internal/selfupdate/updater_test.go`、`internal/cli/self_update_test.go`、`internal/tui/self_update_test.go`）
- [x] 执行 `gofmt -w .`、`make spec-validate`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio`
- [x] 提交全部变更到本地分支（不归档、不 `git push`）
