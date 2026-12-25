# Design: port-allocation-and-feature-wiring

## Architecture & Key Decisions

1. **实时端口探测与随机分配（`internal/service/ports.go`）**
   - 将端口占用检查、协议传输层推导、Cloudflare CDN 端口池定义与随机端口分配独立到 `internal/service/ports.go`，避免继续膨胀 `service.go`。
   - `defaultPortAvailable(network, port)` 按协议族分别调用 `net.Listen("tcp", ...)` 与 `net.ListenPacket("udp", ...)`，解决此前 `net.Listen("udp", ...)` 无法正确探测 UDP 占用的问题。
   - `state.json` 冲突检测按 `tcp` / `udp` 命名空间分别比对，避免 `vless_reality`（TCP 443）与 `hysteria2`（UDP 443）误报冲突，同时覆盖已启用 `sub-server` 的 TCP 监听端口。
   - 已启用协议保持自身原端口调用 `PortSet` 时豁免宿主机占用检查（避免误报自身已绑定端口）；`--force` 仅跳过宿主机占用探测，仍保留 `state.json` 内同传输层冲突拦截。
   - 随机端口使用 `crypto/rand` 在候选集合中无重复随机选取（`preferCDN=true` 优先遍历 Cloudflare TLS/HTTP 标准端口，全部占用时回退至 `10000..60000`）。

2. **向后兼容的 Service 接口扩展**
   - 保留 `PortSet`、`ProtoEnable` 与 `SubGitLabPush` 既有签名不变，新增 `PortSetWithOptions`、`ProtoEnableWithOptions`、`AllocateRandomPort`、`PortSetRandom`、`SetNAT64`、`SubGitLabPushWithOptions`、`BuildGitLabLinks`。
   - `StatusReport` 顶层新增 `geo_country`、`geo_region`、`geo_asn`、`geo_org`、`nat64_enabled`、`nat64_dns`（同时回填 `Host.Geo` 与 `Host.IPv6Only`），保持现有消费方兼容。

3. **安全默认（GitLab Raw 直链）**
   - `SubGitLabPushWithOptions` 默认 `WithToken=false`，调用 `notify.BuildGitLabRawURL(cfg, path, false)`，防止在终端日志或 JSON 输出中无意泄露私有 token；仅当用户显式传入 `--with-token` 或在 TUI 按 `v` 切换时附带鉴权参数并给出安全提示。
   - TUI 缓存最近一次推送的 `path` 列表，切换 token/QR 显示时直接复用 `Service.BuildGitLabLinks` 重新渲染，无需重复提交 GitLab commit。

4. **CLI 与 TUI 100% 对等**
   - `sbaio port set --random --cdn-port --force` ↔ TUI 协议视图 `R` 键一键随机空闲端口。
   - `sbaio init --nat64-dns` / `sbaio status` / `sbaio route nat64 set` ↔ TUI 仪表盘归属地/NAT64 展示与分流视图 `N` 键配置表单。
   - `sbaio route outbound add --type wireguard ...` ↔ TUI 外部出口表单 `wireguard` 选项与完整参数输入。
   - `sbaio sub gitlab push --with-token --qr` ↔ TUI 订阅视图 GitLab 直链卡片、`v` token 切换与 `Q` 二维码预览。
