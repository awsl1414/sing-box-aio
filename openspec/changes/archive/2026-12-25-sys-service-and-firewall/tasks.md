# Tasks: sys-service-and-firewall

- [x] 1. 创建 OpenSpec 变更产物（`proposal.md`、`specs/sys-service-and-firewall/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 实现 `internal/sys/runner.go`（`Runner` 接口与默认 `ExecRunner`）。
- [x] 3. 实现 `internal/sys/probe.go`（OS/架构/Init/内核 kTLS/BBR 与双栈公网 IP 探测）。
- [x] 4. 实现 `internal/sys/service.go`（`systemd` 与 Alpine `openrc`/`cron` 双后端 `ServiceManager` 与 `ScheduleManager`，原子落盘与回滚）。
- [x] 5. 实现 `internal/sys/firewall.go`（`BuildFirewallPlan`、`nftables` 独立表、`iptables`/`ip6tables` 自定义链及 `ufw`/`firewalld` 适配）。
- [x] 6. 编写 `internal/sys/sys_test.go` 全面表驱动单元测试并覆盖所有正常路径、幂等性与边界场景。
- [x] 7. 运行验证：`gofmt -l .`、`make verify`、`go test -race ./...`。
- [x] 8. 在当前分支提交原子 Conventional Commit，保持工作树干净。
