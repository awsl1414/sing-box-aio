# Tasks: reality-sni-default-and-probe

- [x] 1. 在 `internal/state/defaults.go` 定义 `DefaultRealitySNI = "learn.microsoft.com"` 并更新 `DefaultState()` 与 `docs/ARCHITECTURE.md` 中的旧默认 `apple.com`
- [x] 2. 新增 `internal/sys/sni_probe.go`，实现 `SNIProbeResult`、`DefaultRealitySNICandidates`、`ProbeRealitySNI`、`ProbeRealitySNIWithDialer`、`ProbeRealitySNIs`（支持并发限制、3s 默认超时、中文不合格原因与确定性排序）
- [x] 3. 在 `internal/service` 新增 `Deps.SNIProber` 与只读 `Service.CheckRealitySNI`
- [x] 4. 在 `internal/cli/proto_port.go` 新增免 root 只读子命令 `sbaio proto check-sni [domain...]`（支持 `--json`、中文排名表与可复制应用命令）
- [x] 5. 在 `internal/tui` 为 `VLESS-Reality-Vision` 动作菜单新增「实测推荐伪装域名 (SNI)」异步实测与一键应用闭环，并更新 `internal/tui/help.go`
- [x] 6. 新增 100% 离线测试：`internal/sys/sni_probe_test.go`、CLI `check-sni` 与免 root 测试、TUI 实测推荐与一键应用测试、默认 SNI 断言
- [x] 7. 运行 `gofmt -w .`、`make verify`、`go test -race ./...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio` 全部通过
