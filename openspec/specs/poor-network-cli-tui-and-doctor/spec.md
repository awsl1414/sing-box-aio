# poor-network-cli-tui-and-doctor Specification

## Purpose

将 Batch 9A 已落地的只读网络诊断引擎与实测弱网核心优化能力全面接入 `internal/service`、`internal/cli` 与 `internal/tui`，确保 CLI 与 TUI 100% 功能对等，并修正 `proto enable` 端口占用报错提示中与真实 CLI flag 不一致的问题。

## Requirements

### Requirement: 只读 `sbaio doctor` 诊断命令与 TUI 集成
系统 SHALL 通过 `Service.Doctor(ctx, sys.DoctorOptions)`、`sbaio doctor` 顶级命令与 TUI 仪表盘快捷键提供只读网络诊断，不修改宿主机状态或 `state.json`，且在未初始化时仍可运行。

#### Scenario: 非初始化状态下运行 `sbaio doctor --json`
- **WHEN** 用户执行 `sbaio doctor --peer 1.1.1.1 --port 443 --count 5 --json`
- **THEN** 命令退出码为 `0`，输出统一 JSON 信封且包含 `kernel`、`ipv4`/`ipv6`（如对应栈被探测）与 `advices` 字段，且未创建或修改 `state.json`。

#### Scenario: 人类可读输出展示分级建议
- **WHEN** 用户执行 `sbaio doctor` 且内核或链路触发建议
- **THEN** 输出包含内核能力摘要（`bbr`/`fq`/`kTLS`/`tcp_brutal`）、IPv4/IPv6 的 ICMP 与 TCP 建连 P90/疑似 SYN 重传统计（如已探测）以及 `[WARN]`/`[RECOMMEND]`/`[INFO]` 分级建议。

#### Scenario: TUI 仪表盘触发只读体检
- **WHEN** 用户在 TUI 仪表盘按下 `d`（默认体检）或 `D`（输入 Peer/端口/次数）
- **THEN** TUI 通过 `Service.Doctor` 异步执行只读诊断并在仪表盘渲染内核与分级建议摘要卡片。

### Requirement: CDN 多优选地址列表配置
系统 SHALL 支持在 `Service`、CLI 与 TUI 中配置或清空 `vmess_ws`、`vless_httpupgrade_ech` 与 `cloudflared` 的 `cdn_addresses` 列表。

#### Scenario: CLI 更新与清空 `cdn_addresses`
- **WHEN** 用户执行 `sbaio proto set vmess_ws --cdn-addresses edge1.example.com,edge2.example.com` 或 `sbaio tunnel cloudflared set --cdn-addresses cf1.example.com --cdn-addresses cf2.example.com`
- **THEN** `state.json` 对应 `cdn_addresses` 正确保存；传入空字符串 `--cdn-addresses ""` 时清空该列表。

#### Scenario: TUI 表单编辑 `cdn_addresses`
- **WHEN** 用户在 TUI 中编辑 `vmess_ws`、`vless_httpupgrade_ech` 或 `cloudflared`
- **THEN** 表单支持逗号分隔的 `cdn_addresses` 输入，提交后经 `Service` 原子生效并在详情卡片展示。

### Requirement: 双栈输出模式、三态 `client_ipv6` 开关与协议级 `ip_mode`
系统 SHALL 通过 `Service.ServerNetworkSet` 统一管理 `state.Server.OutputIPMode`（`"auto"` / `"v4"` / `"v6"` / `"both"`，默认 `"auto"`）与三态字符串 `ClientIPv6`（`"auto"` / `"true"` / `"false"`，默认 `"auto"`），并支持在 `ProtoSet` 中配置协议级 `ip_mode`。

#### Scenario: CLI 设置 `output_ip_mode` 为 `both` 与 `client_ipv6` 为 `false`
- **WHEN** 用户执行 `sbaio route client-opt set --output-ip-mode=both --client-ipv6=false`
- **THEN** `state.json` 中 `server.output_ip_mode` 为 `"both"`、`server.client_ipv6` 为 `"false"`，且触发订阅缓存刷新（如配置 `--apply` 则同时执行原子 `Apply`）。

#### Scenario: `output_ip_mode` 与 `client_ipv6` 校验仅接受合法枚举
- **WHEN** 调用 `Service.ServerNetworkSet` 设置 `OutputIPMode` 为 `"auto"`、`"v4"`、`"v6"` 或 `"both"`，或设置 `ClientIPv6` 为 `"auto"`、`"true"` 或 `"false"`
- **THEN** `state.Server.OutputIPMode` 与 `state.Server.ClientIPv6` 更新为对应字符串取值；空串或其他非法值返回参数校验错误。

#### Scenario: 协议级 `ip_mode` 覆写
- **WHEN** 用户执行 `sbaio proto set hysteria2 --ip-mode both`
- **THEN** `state.json` 中 `protocols.hysteria2.ip_mode` 更新为 `"both"`；非直连协议或非法取值返回参数校验错误。

### Requirement: Hysteria-2 可选 Brutal 带宽参数与警示
系统 SHALL 支持在 `Service`、CLI 与 TUI 中配置 Hysteria-2 的 `up_mbps` 与 `down_mbps` 参数，并校验两者成对非负。

#### Scenario: 开启 Brutal 输出带宽与流量警示
- **WHEN** 用户执行 `sbaio proto set hysteria2 --up-mbps 50 --down-mbps 200`
- **THEN** `state.json` 中保存 `up_mbps=50`、`down_mbps=200`，且返回结果与人类输出包含勿超实测瓶颈带宽与高丢包下按 `1/(1-p)` 消耗额外流量的提示。

#### Scenario: 关闭 Brutal 恢复 `bbr_profile`
- **WHEN** 用户执行 `sbaio proto set hysteria2 --up-mbps 0 --down-mbps 0`
- **THEN** `state.json` 中 `up_mbps=0`、`down_mbps=0`，恢复使用 `bbr_profile`。

#### Scenario: 仅设置单侧非零带宽被拒绝
- **WHEN** 调用 `ProtoSet` 设置 `up_mbps=50` 而 `down_mbps` 仍为 `0`
- **THEN** 返回校验错误，拒绝落盘。

### Requirement: 通用外部出口与无环 `detour` 链式落地
系统 SHALL 在 CLI `sbaio route outbound add` 与 TUI 外部出口表单中支持 `socks`、`http`、`wireguard`、`vless`、`hysteria2`、`anytls`、`shadowsocks` 七种类型及 `detour` 参数，并拦截非法引用与环路。

#### Scenario: 添加带 `detour` 的 `vless` 或 `hysteria2` 外部出口
- **WHEN** 用户执行 `sbaio route outbound add --tag exit-vless --type vless --server 1.2.3.4 --port 443 --uuid <uuid> --sni example.com --public-key <pub> --short-id <sid> --flow xtls-rprx-vision --detour warp`
- **THEN** `ExternalOutbound` 正确写入 `detour` 与 `options`，经 `RouteOutboundAdd` 校验并原子 `Apply`。

#### Scenario: 拦截 `detour` 环路与不存在目标
- **WHEN** 用户尝试添加指向自身、形成环路或引用不存在目标的 `detour` 出口
- **THEN** 命令返回校验错误且不破坏原有 `state.json`。

### Requirement: `proto enable` 与 `port set` 端口占用错误提示一致
系统 SHALL 根据调用入口输出真实的随机端口分配 flag 名称，避免用户误用不存在的参数。

#### Scenario: `proto enable` 遇到宿主机或 state 端口占用
- **WHEN** `ProtoEnable` 检测到目标端口已被占用且未开启 `RandomPort`/`Force`
- **THEN** 返回的 `*service.ProtoPortConflictError`（包装 `port_in_use` `*app.AppError` 并携带 `Protocol`、`Network`、`Port`、`Owner`、`SuggestedPort`）错误消息包含 `--random-port`（而非 `--random`）。

#### Scenario: `port set` 遇到宿主机或 state 端口占用
- **WHEN** `PortSet` 检测到目标端口已被占用且未开启 `Force`
- **THEN** 返回的 `port_in_use` 错误消息包含 `--random`。
