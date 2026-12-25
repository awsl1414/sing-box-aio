# Tasks: full-cli-command-tree

- [x] 1. 创建 OpenSpec 变更产物（`proposal.md`、`specs/full-cli-command-tree/spec.md`、`design.md`、`tasks.md`）
- [x] 2. 新增 `internal/service/sub_bridge.go` 实现 `DefaultSubscriptionRenderer`、`NewWiredService`、`SubServerSetTLSWithCertRef`、`ProtoSetExtended` 与 `ProtoResetAll`
- [x] 3. 扩展 `internal/cli/root.go` 添加可选 `ServiceFactory` 并注册全量一级子命令与共享输出辅助函数
- [x] 4. 实现 `internal/cli/init_status.go`（`init`、`status`）
- [x] 5. 实现 `internal/cli/proto_port.go`（`proto`、`port`）
- [x] 6. 实现 `internal/cli/cert.go`（`cert` 全量生命周期子命令）
- [x] 7. 实现 `internal/cli/tunnel_route.go`（`tunnel`、`route` 全量子命令）
- [x] 8. 实现 `internal/cli/sub.go`（`sub` 5 格式渲染与推送、`sub-server` 信号与 SIGHUP 热重载入口）
- [x] 9. 实现 `internal/cli/core_uninstall.go`（`core`、`uninstall` 危险操作保护）
- [x] 10. 补齐 `internal/cli/state.go` 的 `state override edit` 子命令
- [x] 11. 编写 `internal/service/sub_bridge_test.go` 与 `internal/cli/*_test.go` 全量单元测试
- [x] 12. 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 与二进制 `--help` 冒烟验证并提交原子 commit
