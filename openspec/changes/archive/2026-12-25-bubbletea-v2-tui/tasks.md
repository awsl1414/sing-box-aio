# Tasks: bubbletea-v2-tui

- [x] 1. 在 `go.mod` / `go.sum` 引入 `charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2` 并确认零旧版 v1 直接依赖。
- [x] 2. 实现 `internal/tui/tui.go`、`theme.go`、`messages.go`、`forms.go` 与 `model.go` 基础框架（Bubble Tea v2 `tea.View`、`tea.KeyPressMsg`、异步 `tea.Cmd`、响应式布局与 `huh/v2` 表单弹窗）。
- [x] 3. 实现仪表盘视图（`view_dashboard.go`）：系统/内核/API/协议端口/证书 14 天预警/订阅状态聚合与未初始化一键 `Init`。
- [x] 4. 实现协议与端口管理视图（`view_protocols.go`）：8 协议启停、参数编辑、凭据重置与 Hy2/TUIC 端口跳跃增删。
- [x] 5. 实现统一证书中心视图（`view_certs.go`）：看板、自签重签、Provider 增删、本地/HTTP/WebDAV/S3 导入、`Sync`/`Reload`、定时周期、协议绑定与安全移除。
- [x] 6. 实现分流规则、规则集与隧道视图（`view_routing.go`）：预设/选项、规则集源/镜像/同步/调度、`cloudflared`、WARP、服务端/自定义规则增删排序、外部出口与 IP 策略。
- [x] 7. 实现订阅分发与通知视图（`view_subscription.go`）：基于 `internal/render` 的 Sing-box JSON / Mihomo YAML / URI / Base64 / UTF-8 QR 预览，以及 `sub-server` / GitLab / Telegram 控制。
- [x] 8. 实现内核、状态与维护视图（`view_core.go`）：安装/升级/启停/重启/重载/`check`/日志预览、Control API / Dashboard 信息、状态导出/导入、`custom_override` 预览与二次确认卸载。
- [x] 9. 在 `cmd/sing-box-aio/main.go` 挂载 `cli.Options.RunTUI` 调用 `tui.Run`。
- [x] 10. 编写 `internal/tui/tui_test.go` 无头单元测试与零 Charm v1 import 检查。
- [x] 11. 运行 `gofmt -l .`、v1 import 扫描、`make verify`、`go test -race ./...` 与 Linux `amd64`/`arm64` 交叉编译并提交原子 commit。
