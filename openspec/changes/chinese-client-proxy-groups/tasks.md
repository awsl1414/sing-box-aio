# Tasks: chinese-client-proxy-groups

- [x] 1. 在 `openspec/changes/chinese-client-proxy-groups/` 创建完整变更提案
- [x] 2. 在 `internal/render/client_common.go` 定义统一 `ClientGroup*` 常量及 `clientGroupDisplayName`、`clientGroupTarget` 映射函数
- [x] 3. 更新 `internal/render/client_mihomo.go` 的策略组生成（含双栈/CDN 测速组与故障转移组）与规则目标映射
- [x] 4. 更新 `internal/render/client_singbox.go` 的出站组、业务组、`http_clients`、`dns.servers`、`route.rules` 与 `route.final` 引用
- [x] 5. 更新并补充 `internal/render/client_test.go`（零悬空引用与全引用闭环校验）
- [x] 6. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过
- [x] 7. 勾选全部任务并提交原子 Conventional Commit
