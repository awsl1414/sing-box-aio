# Tasks: core-runtime-and-default-protocols

- [x] 编写并确认 `openspec/changes/core-runtime-and-default-protocols/` 提案、Delta Spec、设计与任务清单
- [x] 实现 `internal/core/manager.go`（版本探测、GitHub Releases 查询与原子安装、零弃用 `Check` 门禁、纯 Go 凭据生成）
- [x] 实现 `internal/core/api.go`（纯 Go `sing-box` 原生 Control API 客户端）与 `internal/core/*_test.go` 离线单测
- [x] 实现 `internal/protocol/`（8 协议插件化注册表、`CertResolver` 接口、参数校验、服务端 inbound 构建与凭据重置）及单元测试
- [x] 实现 `internal/render/server.go`（`sing-box >= 1.14` 零弃用服务端配置渲染）与 `internal/render/override.go`（RFC 7396 JSON Merge Patch）
- [x] 实现 `internal/render/server_test.go`（覆盖主力 3 协议、全 8 协议、`cloudflared`、WARP、`certificate_providers`、`custom_override`、kTLS、ECH、`gecko` 及递归静态禁词断言）
- [x] 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 全部通过（不执行 `make spec-archive`）
