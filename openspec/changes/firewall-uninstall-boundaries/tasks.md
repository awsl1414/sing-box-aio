# Tasks: firewall-uninstall-boundaries

- [x] 1. 在 `openspec/changes/firewall-uninstall-boundaries/` 创建完整变更提案并通过 `spec:validate`
- [x] 2. 在 `internal/render/server.go`、`internal/service/apply.go`、`internal/service/service.go` 与 `internal/sys/service.go` 固定 `cache.db` 路径、目录创建与 `WorkingDirectory`
- [x] 3. 在 `internal/sys/firewall.go` 实现运行态优先防火墙探测与 Hysteria2 UDP 跳跃 DNAT 边界隔离
- [x] 4. 新增 `Service.SyncFirewall`、`sbaio core sync-firewall`（系统权限标注与 `--json`）及 `ServiceSpec.ExecStartPre` 渲染与接线
- [x] 5. 新增 `sys.CleanupAllManagedFirewalls` 并加固 `Service.Uninstall`（跨后端清理、证书归属保护、残留文件与空目录清理、BBR sysctl 保留提示）
- [x] 6. 补充 `internal/render/`、`internal/sys/`、`internal/service/`、`internal/cli/` 离线单元测试
- [x] 7. 执行 `gofmt -w .`、`make verify`、`go test -race ./...` 及 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio`
- [x] 8. 勾选全部任务并提交原子 Conventional Commit（严禁 `git push`）
