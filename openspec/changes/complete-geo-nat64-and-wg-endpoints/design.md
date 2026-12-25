# Design: complete-geo-nat64-and-wg-endpoints

## Context

- `internal/state` 管理单一事实状态 `state.json`，此前 `ExternalOutbound` 仅允许 `socks`/`http` 且 `RedactedCopy` 仅脱敏顶层 `Password` 字段。
- `internal/sys/probe.go` 已支持双栈公网 IP 探测与 `DefaultPreferOutputIP`，但缺少归属地/ASN 探测与 `IsIPv6Only` 显式判定。
- `internal/render/server.go` 仅将 `st.Routing.WARP` 渲染为顶层 `endpoints`，并在 `buildOutbounds` 中拒绝 `wireguard` 类型。

## Key Decisions

1. **共享 WireGuard 参数校验**：在 `internal/state/validate.go` 中提取 `ValidateExternalOutboundWireGuard(ob ExternalOutbound) error`，供 `State.Validate()`、`routing.AddExternalOutbound` 与 `render.buildEndpoints` 共同复用，避免三处校验漂移。`local_address` 兼容 `string`、`[]string` 与 JSON 反序列化产生的 `[]any`。
2. **敏感选项深度脱敏**：在 `internal/state/redact.go` 中对 `ExternalOutbound.Options` 按小写键名匹配 `private_key`、`preshared_key`、`pre_shared_key`、`secret`、`password`、`token`（含嵌套 map），非空字符串统一替换为 `RedactedValue`。由于 `RedactedCopy` 已做 JSON 深拷贝，不会污染原 `State`。
3. **归属地探测默认关闭、失败不阻断**：`ProbeOptions` 新增 `DetectGeo`（默认 `false`）与 `GeoEndpoints`（支持 `httptest.Server` 注入）。`DetectPublicGeo` 兼容 `ipinfo.io`（将 `"AS13335 Cloudflare, Inc."` 拆分为 `ASN` 与 `Org`）及 `ipapi.co` 响应结构；单请求 5 秒超时，任意源失败自动回退下一源。
4. **纯 IPv6 NAT64 零弃用 DNS 对象**：`ServerConfig` 新增 `nat64_enabled` 与 `nat64_dns`（均为 `omitempty`）。当 `nat64_enabled` 为 `true` 或 `sys.IsIPv6Only(ipv4, ipv6)` 为 `true` 时，在 `dns.servers` 追加新版对象 `{"type": "udp", "tag": "dns-nat64", "server": nat64DNS}`（默认 `2a00:1098:2b::1`），并将 `dns.final` 与 `route.default_domain_resolver.server` 指向 `dns-nat64`。
5. **外接 WireGuard 严格走顶层 `endpoints`**：`buildEndpoints` 在保留 `warp` endpoint 的同时遍历 `ExternalOutbounds` 中 `type == "wireguard"` 的条目并校验 tag 唯一性，生成 `type: "wireguard"` + `peers.tag: "<tag>-peer"`，显式忽略 `allowed_ips`；`buildOutbounds` 跳过 `wireguard` 类型，路由规则直接通过 `tag` 命中顶层 endpoint。
