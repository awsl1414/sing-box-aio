# Tasks: protocol-readiness-and-compat

- [x] 1. 创建并通过 OpenSpec 变更提案校验（`openspec/changes/protocol-readiness-and-compat/`）
- [x] 2. 修复 kTLS 自动开启与 `anytls`/`vless_httpupgrade_ech` 禁用 `kernel_tx`/`kernel_rx`
- [x] 3. 修复 Hysteria2 默认 `gecko` 混淆、Mihomo 跳过 `gecko` 节点与 TUIC-v5 `auth_timeout: "10s"`
- [x] 4. 新增 `internal/protocol/readiness.go` 统一就绪度模型并禁止 `naive`/`vless_httpupgrade_ech`/`vmess_ws` 静默回退自签证书
- [x] 5. 在 `internal/service/` 接入 `*ProtocolReadinessError`、启用拦截、扩展 `ProtocolSummary` 与 `ProtoSetExtendedOptions.Enable`
- [x] 6. 更新 `internal/cli/proto_port.go` 与错误提示，支持三态列表、`proto set --enable` 及未就绪引导命令输出
- [x] 7. 更新 `internal/tui/view_protocols.go` 与 `internal/tui/help.go`，实现三态徽章、启用条件/兼容说明与配置启用引导弹窗
- [x] 8. 新增并更新 `internal/protocol`、`internal/render`、`internal/state`、`internal/service`、`internal/cli`、`internal/tui` 测试
- [x] 9. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过
- [x] 10. 勾选全部任务并提交原子 Conventional Commit
