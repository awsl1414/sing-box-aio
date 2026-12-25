# Tasks: poor-network-optimization-and-wg-fix

- [x] 1. 修正 `.rulesync/rules/singbox-schema.md` 中的 WireGuard `1.14.11` peer 规范并执行 `make sync`
- [x] 2. 修复 `internal/render/server.go` 的 `buildEndpoints`（移除 `peers[].tag`，补齐 `peers[].allowed_ips` 与 `detour` 支持）并更新 `internal/render/server_test.go` 递归断言
- [x] 3. 扩展 `internal/state/model.go`、`validate.go`、`redact.go`（`cdn_addresses`、`output_ip_mode`、`client_ipv6`、协议 `ip_mode`、Hy2 `up_mbps`/`down_mbps`、通用外部出口类型与无环 `detour` 校验、`uuid`/`obfs_password` 脱敏）
- [x] 4. 扩展 `internal/protocol/protocols.go` 与 `internal/routing/rules.go`（Hy2 Brutal 参数校验与服务端渲染、外部出口类型扩展与 `detour` 引用/成环保护）
- [x] 5. 扩展 `internal/render/server.go`、`client_common.go`、`client_singbox.go`、`client_mihomo.go`、`client_uri.go`（通用外部出口渲染、CDN 多优选展开、双栈分栈防误选、`client_ipv6` 开关、Hy2 Brutal 双端渲染）
- [x] 6. 补充表驱动回归单测（`state_test.go`、`registry_test.go`、`routing_test.go`、`server_test.go`、`client_test.go`）
- [x] 7. 运行 `make sync`、`gofmt -l .`、`make verify`、`go test -race ./...` 并完成本地原子提交
