# Tasks: app-orchestration-and-apply

- [x] 编写并确认 `openspec/changes/app-orchestration-and-apply/` 提案、Delta Spec、设计与任务清单
- [x] 实现 `internal/service/apply.go`（Atomic Apply Pipeline、同源规则集 URL 与证书解析适配、`sing-box check` 门禁、原子替换、防火墙同步、重载探活与失败自动回滚）
- [x] 实现 `internal/service/uninstall.go`（幂等卸载清理与可选 `Purge`）
- [x] 实现 `internal/service/service.go`（`Deps` 依赖注入、`NewDefaultService`、订阅钩子及全业务用例方法）
- [x] 实现 `internal/service/service_test.go`（离线全链路单元测试覆盖 Apply/回滚/Init/Status/协议/端口跳跃/证书同步+TG告警/隧道/规则集同步/WARP/出口/内核与 API/订阅推送/Uninstall）
- [x] 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 全部通过（禁止执行 `make spec-archive`）
