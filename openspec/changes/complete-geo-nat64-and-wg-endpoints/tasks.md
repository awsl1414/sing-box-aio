# Tasks: complete-geo-nat64-and-wg-endpoints

- [x] 1. 编写 OpenSpec 变更产物（`proposal.md`、`specs/geo-nat64-and-wg-endpoints/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 扩展 `internal/state`：`ServerConfig` Geo/NAT64 字段、`NAT64DNS` 与外接 `wireguard` 校验、`ExternalOutbound.Options` 敏感键脱敏。
- [x] 3. 扩展 `internal/sys/probe.go`：`GeoInfo`、`DetectPublicGeo`、`IsIPv6Only`、`DefaultNAT64DNS` 与 `ProbeHost` 集成。
- [x] 4. 扩展 `internal/routing/rules.go` 与 `internal/render/server.go`：放行并校验外接 `wireguard`，渲染 NAT64 DNS64 与外接 WireGuard 顶层 `endpoints`（跳过 `outbounds`，不含 `allowed_ips`）。
- [x] 5. 补充 `state`、`sys`、`routing`、`render` 四个包的回归单元测试。
- [x] 6. 运行 `gofmt -l .`、`make verify` 与 `go test -race ./...` 全量验证通过。
