# Tasks: cli-ux-unification

- [x] 1. 在 `openspec/changes/cli-ux-unification/` 完成 `proposal.md`、`specs/cli-ux-unification/spec.md`、`design.md` 与 `tasks.md` 编写。
- [x] 2. 在 `internal/cli/init_status.go` 实现 `sbaio init` 人类输出闭环（摘要、公网地址/归属地、醒目警告、协议友好名与端口、订阅链接、3 行下一步指引）并优化 `init` 正向帮助文案。
- [x] 3. 在 `internal/cli/root.go` 移除过时 M5 提示，增加高频错误（`state_not_found` 等）人类 stderr 友好提示；统一 `status`、`proto list`、`core api dashboard` 中文状态词。
- [x] 4. 在 `internal/cli/cert.go`、`proto_port.go`、`tunnel_route.go`、`sub.go`、`state.go` 补齐向后兼容别名（`rm`/`del`/`delete`/`remove`、`--random`、`sing-box`/`singbox`/`clash`）与 `state export` 明文导出 stderr 安全提醒，优化 `route nat64` 正向帮助文案。
- [x] 5. 更新受人类文案调整影响的既有断言（`cli_test.go`、`wiring_test.go`），新增回归单元测试覆盖全部新行为与 `--json` 兼容性。
- [x] 6. 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 全部通过（严禁执行 `make spec-archive`），并提交原子 Conventional Commit。
