# Design: poor-network-cli-tui-and-doctor

## 架构设计

本次变更不修改底层 `internal/state`、`internal/sys`、`internal/routing`、`internal/render` 包，仅在 `internal/service`、`internal/cli`、`internal/tui` 三层完成接线与交互补齐，严格保持 CLI 与 TUI 共享同一套 `internal/service` 业务编排。

### 1. Service 层（`internal/service/`）

- **`ports.go`**：将 `checkPortConflict` 扩展为接收 `randomFlag string` 的 `checkPortConflictWithFlag`（保留默认 `checkPortConflict` 传 `"--random"` 兼容既有调用）。`ProtoEnableWithOptions` 传入 `"--random-port"`，`PortSetWithOptions` 传入 `"--random"`。
- **`doctor.go`**：新增 `func (s *Service) Doctor(ctx context.Context, opts sys.DoctorOptions) (*sys.DoctorReport, error)`。若 `opts.Runner == nil` 则回填 `s.deps.SysRunner`，直接调用 `sys.RunNetworkDoctor(ctx, opts)` 返回只读诊断报告，不读取或写入 `state.json`。
- **`network.go`**：新增 `ServerNetworkOptions`、`ServerNetworkResult` 与 `func (s *Service) ServerNetworkSet(ctx context.Context, opts ServerNetworkOptions) (*ServerNetworkResult, error)`。
  - 校验 `OutputIPMode` 仅允许 `""` / `"v4"` / `"v6"` / `"both"`。
  - 当 `OutputIPMode` 为 `"v4"` 或 `"v6"` 时联动更新 `st.Server.PreferOutputIP`。
  - 当 `ClientIPv6 != nil` 时写入独立布尔指针副本到 `st.Server.ClientIPv6`。
  - 若 `opts.Apply == true` 执行 `s.Apply(ctx, st)`；否则原子保存 `state.json` 并调用 `s.deps.SubRefresher` 刷新订阅缓存。
- **`service.go` & `sub_bridge.go`**：
  - `ProtoSetOptions` 新增 `CDNAddresses *[]string`、`IPMode *string`、`UpMbps *int`、`DownMbps *int`。
  - `CloudflaredSetOptions` 新增 `CDNAddresses *[]string`。
  - 提取公共辅助函数 `cleanCDNAddresses`、`validateIPModeOption`、`applyHysteria2Bandwidth`、`hy2BrutalWarning` 供 `ProtoSet`、`ProtoSetExtended` 与 `TunnelCloudflaredSet` 复用，避免校验逻辑分叉。

### 2. CLI 层（`internal/cli/`）

- **`doctor.go` + `root.go`**：注册顶级命令 `sbaio doctor [--peer <host-or-ip>] [--port <443>] [--count <10>] [--json]`。对 `--port` 与 `--count` 做参数校验后直接调用 `opts.service().Doctor`。人类输出按内核能力、双栈探针统计与分级建议（`[WARN]`/`[RECOMMEND]`/`[INFO]`）结构化打印。
- **`proto_port.go`**：`sbaio proto set <name>` 增加 `--cdn-addresses`、`--ip-mode`、`--up-mbps`、`--down-mbps`。
- **`tunnel_route.go`**：
  - `sbaio tunnel cloudflared set` 增加 `--cdn-addresses`。
  - `sbaio route client-opt set` 增加 `--output-ip-mode`、`--client-ipv6`、`--apply`；当涉及 `server` 网络选项时调用 `ServerNetworkSet`，当涉及分流档案选项时调用 `RouteClientOptSet`，两者可独立或同时生效。
  - `sbaio route outbound add` 扩展 `--type` 至 7 类，增加 `--detour`、`--uuid`、`--method`、`--sni`、`--insecure`、`--public-key`、`--short-id`、`--flow`、`--obfs-type`、`--obfs-password`、`--allowed-ips` 并写入 `ExternalOutbound.Options`（键名严格对齐 `internal/render/server.go`）。

### 3. TUI 层（`internal/tui/`）

- **`messages.go` & `model.go`**：增加 `doctorReport *sys.DoctorReport` 与 `doctorLoadedMsg`，更新底部快捷键提示与帮助面板。
- **`view_dashboard.go`**：增加 `d`（立即执行只读体检）与 `D`（自定义 Peer/端口/次数表单），在仪表盘渲染只读诊断结果卡片。
- **`view_protocols.go`**：编辑表单增加 `ip_mode`（5 个直连协议）、`up_mbps`/`down_mbps`（`hysteria2`，带 Brutal 流量提醒）、`cdn_addresses`（`vmess_ws` 与 `vless_httpupgrade_ech`）；详情卡片同步展示。
- **`view_routing.go`**：
  - 分流档案子页展示 `output_ip_mode` 与 `client_ipv6`，新增 `v` 快速切换 `client_ipv6` 与 `V` 打开双栈输出配置表单。
  - 外部出口表单支持 7 种类型、`detour` 与对应结构化字段；表格增加 `Detour` 列。
  - Cloudflared 表单与详情卡片增加 `cdn_addresses`。
