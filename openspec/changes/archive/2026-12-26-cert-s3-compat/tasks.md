# Tasks: cert-s3-compat

- [x] 创建 `openspec/changes/cert-s3-compat` 变更提案并通过校验
- [x] 在 `internal/state/model.go` 的 `ManagedCertRemote` 中新增 `PathStyle` 与 `AllowInsecure` 可选字段
- [x] 更新 `internal/cert/s3_sigv4.go` 的 `shouldUsePathStyle` 与注释，默认对自建域名/R2/IP 启用 Path-Style，公有云标准后缀保持虚拟主机风格
- [x] 更新 `internal/cert/fetcher.go`，合并单证持久化 `AllowInsecure`/`PathStyle`，并在 `headUnchanged`/`getObject`/`enforceHTTPS` 保留底层根因与可操作提示
- [x] 在 `internal/cli/cert.go` 与 `internal/tui/view_certs.go` 对等暴露 `--allow-insecure` / `--path-style` 与 TUI 确认开关
- [x] 更新并补充 `internal/state/state_test.go`、`internal/cert/cert_test.go`、`internal/cli/commands_test.go`、`internal/tui/tui_test.go` 离线确定性单测
- [x] 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 及 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 并全部通过
- [x] 勾选全部任务并提交原子 Conventional Commit
