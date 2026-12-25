# Proposal: poor-network-cli-tui-and-doctor

## Why

Batch 9A（`b9-doctor-engine` 与 `b9-wg-fix-and-poornet-core`）已完成只读网络诊断引擎与实测弱网核心能力（`cdn_addresses`、`output_ip_mode`、`client_ipv6`、协议级 `ip_mode`、Hysteria-2 可选 Brutal 带宽参数以及通用外部出口 + 无环 `detour`）的底层落地，但这些能力尚未接入 `internal/service`、`internal/cli` 与 `internal/tui`。同时，Batch 8 实机验收中发现 `sbaio proto enable` 在端口占用时错误提示使用了 `--random`，与真实 flag `--random-port` 不一致。

为保障 CLI 与 TUI 100% 功能对等，并让用户在终端与交互界面中完整使用只读体检和弱网优化能力，需要将上述能力全量打通至应用编排层、命令行与 TUI。

## What Changes

- **修复 `proto enable` 端口占用错误提示**：`ProtoEnableWithOptions` 触发 `port_in_use` 错误时提示 `--random-port`，`PortSetWithOptions` 保持提示 `--random`。
- **只读 `sbaio doctor` 接入 Service / CLI / TUI**：
  - `internal/service/doctor.go` 新增 `Doctor(ctx, sys.DoctorOptions)`，复用 `Deps.SysRunner`。
  - 新增顶级命令 `sbaio doctor [--peer <host-or-ip>] [--port <443>] [--count <10>] [--json]`，严格只读、无副作用、非 TTY 安全，不依赖 `state.json`；人类可读输出展示内核能力、IPv4/IPv6 ICMP 与 TCP P90/疑似 SYN 重传统计及分级建议（`[WARN]`/`[RECOMMEND]`/`[INFO]`）。
  - TUI 仪表盘支持快捷键 `d`（一键只读体检）与 `D`（自定义 Peer/端口/次数表单），并渲染网络诊断摘要卡片。
- **CDN 多优选地址（`cdn_addresses`）接入**：
  - `ProtoSetOptions` / `ProtoSetExtended`（`vmess_ws`、`vless_httpupgrade_ech`）与 `CloudflaredSetOptions` / `TunnelCloudflaredSet` 支持更新 `CDNAddresses *[]string`（传空切片清空）。
  - CLI `sbaio proto set vmess_ws|vless_httpupgrade_ech` 与 `sbaio tunnel cloudflared set` 新增 `--cdn-addresses`。
  - TUI 协议编辑与 Cloudflared 表单支持 `cdn_addresses` 并在详情区展示。
- **双栈输出模式与 `client_ipv6` 开关接入**：
  - `Service` 新增 `ServerNetworkSet(ctx, ServerNetworkOptions)`，支持更新 `state.Server.OutputIPMode`、`PreferOutputIP` 联动（`v4`/`v6` 时同步）与 `ClientIPv6`，保存并刷新订阅缓存，并支持可选 `Apply`。
  - `ProtoSetOptions` / `ProtoSetExtended` 支持可选 `IPMode *string`（`""`/`v4`/`v6`/`both`）覆写单协议输出栈。
  - CLI `sbaio route client-opt set` 扩展 `--output-ip-mode`、`--client-ipv6` 与可选 `--apply`；`sbaio proto set <name>` 扩展 `--ip-mode`。
  - TUI 分流档案子页支持 `output_ip_mode` 与 `client_ipv6` 查看与编辑，协议编辑表单支持 `ip_mode`。
- **Hysteria-2 可选 Brutal 带宽参数接入**：
  - `ProtoSetOptions` / `ProtoSetExtended` 支持 `UpMbps *int` / `DownMbps *int`（`0` 关闭并恢复 `bbr_profile`；成对非负校验；开启时输出额外流量与勿超瓶颈带宽警示）。
  - CLI `sbaio proto set hysteria2` 新增 `--up-mbps`、`--down-mbps`。
  - TUI 协议编辑表单支持 `up_mbps`、`down_mbps` 并在详情区展示。
- **精简版通用外部出口 + `detour` 参数接入**：
  - CLI `sbaio route outbound add` 扩展 `--type socks|http|wireguard|vless|hysteria2|anytls|shadowsocks`，新增 `--detour`、`--uuid`、`--method`、`--sni`、`--insecure`、`--public-key`、`--short-id`、`--flow`、`--obfs-type`、`--obfs-password`、`--allowed-ips`；`list` 输出增加 `DETOUR` 列。
  - TUI 外部出口表单同步支持全部 7 类出口、`detour` 与对应结构化参数，列表增加 `Detour` 列。

## Non-Goals

- 不修改 `go.mod`、`go.sum`、`internal/state/**`、`internal/sys/**`、`internal/routing/**`、`internal/render/**`、`internal/protocol/**`、`internal/cert/**`、`internal/core/**`、`internal/notify/**`、`internal/subserver/**`、`scripts/**`、`.github/**`、`.rulesync/**`、`docs/**`、`Makefile`。
- 不执行 `make spec-archive` 或任何远端 Git 操作。
