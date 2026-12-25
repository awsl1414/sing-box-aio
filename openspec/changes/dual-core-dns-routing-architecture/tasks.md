## Tasks

- [x] 1. 在 `internal/routing/ruleset.go` 与 `internal/routing/rules.go` 中拆分三档预设的 `cn` 与 `cnip` 规则组，确保 `cnip` 严格排在 `proxy` 之后、`final` 之前。
- [x] 2. 在 `internal/render/server.go` 与 `internal/render/client_singbox.go` 中移除 `http-client-direct` 的 `detour` 字段，并按 `mirror` 动态设置客户端 `route.default_http_client`。
- [x] 3. 在 `internal/render/client_singbox.go` 中实现海外域名规则集前置 `dns-fakeip` 路由（位于 `eval-local` 之前）以及路由层预设 `cnip` 正前方的 `action: resolve, server: dns-local`。
- [x] 4. 在 `internal/render/client_mihomo.go` 中重构零 MMDB DNS 架构、按 `mirror` 设置 `rule-providers[].proxy`，并仅对 `cnip` 移除 `,no-resolve`。
- [x] 5. 同步更新 `docs/ARCHITECTURE.md` 说明双核客户端 DNS 与规则集引导设计。
- [x] 6. 更新并补充 `internal/routing/routing_test.go`、`internal/render/server_test.go` 与 `internal/render/client_test.go` 的全面离线单元测试。
- [x] 7. 执行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 验证通过（含本机 `sing-box 1.14.11` 与 `mihomo 1.19.36` 12 组合实机校验；`TestLiveSingBoxCheck/server_all_8_protocols_and_features` 存在 `dev` 分支既有 `vmess_ws` 缺 `cert_ref` 报错，未在本任务改动）。
- [x] 8. 勾选全部任务并提交原子 Conventional Commit。
