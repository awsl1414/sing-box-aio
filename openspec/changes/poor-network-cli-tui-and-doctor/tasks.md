# Tasks: poor-network-cli-tui-and-doctor

- [x] 创建 OpenSpec 变更提案、Delta Spec、设计与任务清单
- [x] 修复 `internal/service/ports.go` 中 `ProtoEnableWithOptions` 端口占用报错提示为 `--random-port`
- [x] 新增 `internal/service/doctor.go` 与 `internal/service/network.go`，并在 `ProtoSet` / `ProtoSetExtended` / `TunnelCloudflaredSet` 中接入 `cdn_addresses`、`ip_mode`、`up_mbps`/`down_mbps`
- [x] 新增 `internal/cli/doctor.go` 并在 `root.go` 注册顶级 `sbaio doctor` 命令
- [x] 扩展 `internal/cli/proto_port.go` 与 `internal/cli/tunnel_route.go` 接入 `cdn_addresses`、`output_ip_mode`/`client_ipv6`、`ip_mode`、Hy2 Brutal 及通用外部出口 + `detour`
- [x] 在 `internal/tui/` 仪表盘、协议编辑与分流/隧道视图同步接入只读体检与全部弱网参数
- [x] 编写 `internal/service`、`internal/cli`、`internal/tui` 单元测试覆盖全部新增能力与错误路径
- [x] 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 及双架构 Linux 交叉编译验证并提交
