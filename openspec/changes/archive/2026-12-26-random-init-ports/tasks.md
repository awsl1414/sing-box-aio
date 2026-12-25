# 任务清单：random-init-ports

- [x] 1. 在 `internal/state/defaults.go` 实现 `crypto/rand` 真随机高端口池、避开常见保留端口、互不冲突直连/订阅端口、高位随机 UDP 跳跃区间与 Cloudflare 兼容 CDN 回源端口池，保留 `VLESSReality.Port = 443`。
- [x] 2. 在 `internal/service/ports.go` 与 `internal/service/service.go` 移除 `fallbackVLESSStartPort = 14443`，实现未指定随机默认端口实时空闲探测重抽、显式端口与 443 冲突严格报错并给出真随机空闲 `SuggestedPort`，并在 `Hysteria2` 端口变更后自动避开跳跃区间重叠。
- [x] 3. 同步更新 CLI（`internal/cli/init_status.go`）、TUI（`internal/tui/view_dashboard.go`、`internal/tui/help.go`）与文档（`docs/ARCHITECTURE.md`、`docs/FEATURE_TREE.md`）文案及表单占位符。
- [x] 4. 更新 `internal/state/state_test.go`、`internal/service/`、`internal/cli/`、`internal/tui/` 相关测试断言并补充回归测试（443 被占建议真随机高端口、显式被占端口严格报错不静默改配）。
- [x] 5. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 Linux amd64 交叉编译校验，并提交原子 Conventional Commit。
