# Design: poor-network-optimization-and-wg-fix

## 1. WireGuard 1.14.11 Peer Schema 纠偏

真实 `sing-box 1.14.11 check` 验证了以下硬约束：
- `endpoints[].peers[].tag` 为未知字段，必须移除；
- `endpoints[].peers[].allowed_ips` 为必填 CIDR 数组，缺省会报 `missing allowed ips for peer 0`。

因此：
- 更新 `.rulesync/rules/singbox-schema.md` 并执行 `make sync`，同步所有受管工具规则。
- `buildEndpoints` 对 WARP 默认写入 `"allowed_ips": []string{"0.0.0.0/0", "::/0"}`；对自定义外部 WireGuard 优先通过 `state.ParseWireGuardLocalAddresses` 解析 `options["allowed_ips"]`（支持 `string`/`[]string`/`[]any`），未配置时默认 `["0.0.0.0/0", "::/0"]`，并在 `ext.Detour` 非空时写入顶层 `endpoint["detour"]`。
- 同步更新 `internal/render/server_test.go` 的 `forbiddenKeys`（移除 `allowed_ips`）并在 `assertZeroDeprecationCompliance` 中强制校验所有 `endpoints[].peers[]` 不含 `tag` 且含非空 `allowed_ips`。

## 2. CDN 多优选地址展开（Tier A #1）

新增统一工具函数：
- `resolveCDNAddresses(list []string, legacy, fallback string) []string`：优先使用去重后的 `cdn_addresses`，其次回退旧 `cdn_address`，最后使用默认回退值（如 Cloudflared 的 `cloudflare-ech.com`）。
- `cdnNodeSuffix(base string, idx, total int) string`：当候选地址数 `> 1` 时输出 `<base>-cdn-<idx+1>`，仅 1 个时保持 `<base>`，保证既有单地址配置与测试 100% 兼容。

`VMessWS` 与 `VLESSHTTPUpgradeECH` 在无任何 CDN 地址时回退为直连栈解析；配置任一 CDN 地址时标记为 CDN 优选节点（`isCDN: true`），供策略组识别 `Auto-CDN`。

## 3. 双栈分栈防误选与 `client_ipv6` 开关（Tier A #2）

`resolveClientStackTargets(st, opts, protoIPMode)` 解析目标地址列表：
1. 若 `opts.ServerAddress` 显式覆盖，返回单目标且不加栈后缀；
2. 否则依次取 `protoIPMode` -> `st.Server.OutputIPMode` -> `st.Server.PreferOutputIP` -> `"v4"`；
3. 当模式为 `"both"` 且宿主机同时具备 IPv4 与 IPv6 时，返回 `[{suffix: "-v4", addr: v4, stack: "v4"}, {suffix: "-v6", addr: v6, stack: "v6"}]`；单栈自动降级为可用栈且不加多余后缀。

Sing-box 策略组：
- 所有 `urltest` 均设置 `"interval": "5m"`、`"idle_timeout": "30m"`、`"tolerance": 150`，抑制高丢包抖动引发的频繁切线；
- 绝不输出不存在的 `"type": "fallback"` outbound；
- 当同时存在 IPv4 与 IPv6 直连节点时，隔离创建 `Auto-v4` 与 `Auto-v6`（若存在 CDN 优选节点则追加 `Auto-CDN`），主 `Proxy` selector 默认指向 `Auto-v4`，避免 IPv6 借单次探针抢占稳定 IPv4。

Mihomo 策略组：
- `Fallback` 组严格按 `v4 直连 -> CDN 优选 -> v6 直连` 排列；
- `client_ipv6 == false` 时输出 `ipv6: false` 与 `dns.ipv6: false`。

## 4. Hysteria-2 可选 Brutal 带宽（Tier B #4）

`UpMbps` 与 `DownMbps` 默认 `0` 表示维持现有 `bbr_profile`；校验强制非负且同为 `0` 或同 `> 0`。启用 Brutal（两者均 `> 0`）时：
- Sing-box 服务端与客户端输出整数 `up_mbps`、`down_mbps` 并省略 `bbr_profile`，**绝不**输出 `ignore_client_bandwidth: true`；
- Mihomo 输出 `"up": "<N> Mbps"` 与 `"down": "<N> Mbps"`。

## 5. 通用外部出口与无环 `detour` 链（Tier B #5）

在 `internal/state` 中提供共享校验函数：
- `ValidateExternalOutbound(ob)`：校验 `socks`/`http`/`wireguard`/`vless`/`hysteria2`/`anytls`/`shadowsocks` 各自必填字段与 `options.allowed_ips`（若存在）；
- `ValidateExternalOutboundDetours(outbounds, warpEnabled)`：校验 `detour` 目标存在（`warp` 须在 WARP 启用时）、禁止自引用，并使用三色 DFS 拦截任意长度环路。

`routing.AddExternalOutbound` 在候选切片上先执行校验再写入状态，保证失败时零副作用；`routing.DeleteExternalOutbound` 同时检查其他外部出口的 `detour` 引用。

`internal/render/server.go` 的 `buildOutbounds` 按 `sing-box 1.14+` 规范渲染各协议出站与可选 `tls`/`reality`/`transport`/`obfs`/`detour`，并递归剔除 `domain_strategy`、`certificate_sha256` 等弃用字段。
