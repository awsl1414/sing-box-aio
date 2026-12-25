---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "sing-box >= 1.14（前瞻兼容 1.15）零弃用配置硬约束"
globs: ["internal/protocol/**", "internal/render/**", "internal/cert/**", "internal/routing/**", "openspec/**"]
---

# sing-box 1.14+ 配置合规硬约束

本项目仅支持 `sing-box >= 1.14` 并前瞻兼容 `1.15` 规范，生成的所有服务端与客户端配置必须满足**零弃用警告**：

## 必须遵循的现代规范

- **Schema 与校验**：配置顶层声明 `$schema`，落盘生效前必须经过 `sing-box check` 静态校验。
- **证书与 TLS**：
  - 使用顶层 `certificate_providers`（`acme` / `cloudflare_origin_ca`）并在 TLS 中通过 `certificate_provider` 引用。
  - 自签证书与 ACME 证书算法统一采用 **ECDSA P-256 或 RSA**，**严禁使用 Ed25519**（避免 Hysteria2 1.14 默认 Chrome QUIC 拟态握手失败）。
  - 客户端自签校验使用标准 `certificate_public_key_sha256`（SPKI DER 的 Base64 SHA-256）。
  - TLS 分片使用新版 `segment` / `disorder` / `record`。
- **DNS 与路由**：
  - 使用新版 DNS Server 对象格式、`route.default_domain_resolver`、`evaluate` + `match_response`、`optimistic: true` 与 `cache_file.store_dns`。
  - 规则集使用 `.srs`（配合 `initial_path` 防启动阻塞与多 tag `{tag}`），通过顶层 `http_clients` + `route.default_http_client` 下载。
  - 协议嗅探与 IP 策略通过 `route.rules` 的 `action: sniff` / `action: resolve`（`strategy`）配置，`fallback_delay` 使用时间字符串（如 `"300ms"`）。
- **隧道与 WireGuard**：
  - Cloudflare 固定隧道使用原生 `cloudflared` inbound，不依赖外部 `cloudflared` 二进制。
  - WARP / WireGuard 使用顶层 `endpoints`（`type: wireguard`），且 `peers[]` 必须包含 `allowed_ips`（如 `["0.0.0.0/0", "::/0"]`）；禁止硬编码默认回退账户。
- **客户端 TUN**：省略 `stack` 字段，启用新版内置高性能 TCP/IP 栈。

## 严禁生成的已移除 / 将弃用写法

- `geoip.db` / `geosite.db`、`1.10.7` 兼容分支。
- inbound 内联 `sniff` / `sniff_override_destination` / `domain_strategy`、outbound `domain_strategy`、`dns` 特殊 outbound。
- 旧版 DNS server 字符串格式、outbound DNS 规则项、`independent_cache`、`store_rdrc`、DNS rule `strategy`、旧版地址过滤字段、`rule_set_ip_cidr_accept_empty`。
- 内联 `tls.acme`、`download_detour`、隐式 HTTP client、布尔型 `fragment` / `record_fragment`、数值型 `fallback_delay`。
- TUN `stack`、Naive `quic_session_receive_window`、WireGuard `peers[].tag`（`sing-box 1.14.x` 报 `unknown field`）、Hysteria v1 调优字段。
