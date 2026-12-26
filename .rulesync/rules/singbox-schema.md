---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "sing-box >= 1.14（前瞻 1.15）与 Mihomo >= 1.19.36 零弃用及实测合规硬约束"
globs: ["internal/protocol/**", "internal/render/**", "internal/cert/**", "internal/routing/**", "openspec/**"]
---

# sing-box 1.14+ 与 Mihomo 1.19+ 配置合规硬约束

本项目生成的所有服务端与客户端配置必须满足**零弃用警告**与**真机实测连通**（服务端与 `sing-box` 客户端面向 `>= 1.14` 且前瞻兼容 `1.15`；Clash/Mihomo 客户端面向 `>= 1.19.36`）。

## sing-box 服务端与通用现代规范

- **Schema 与校验**：顶层声明 `$schema`，落盘生效前必须经 `sing-box check` 静态校验（零告警、零错误）。
- **证书与 TLS**：
  - 使用顶层 `certificate_providers`（`acme` / `cloudflare-origin-ca`）并在 TLS 中以 `certificate_provider` 引用。
  - 自签与 ACME 证书统一用 **ECDSA P-256 或 RSA**，禁止 Ed25519（防止 Hysteria2 1.14 默认 Chrome QUIC 拟态握手失败）。
  - 客户端自签校验统一用 `certificate_public_key_sha256`（SPKI DER Base64 SHA-256）；公信 CA 托管证书禁止写死叶证书指纹（保障自动续期）。
  - TLS 分片使用新版 `segment` / `disorder` / `record` 对象写法。
  - **kTLS 实测约束**：默认关闭 `ktls_enabled`；严禁对 `anytls`、`vless_httpupgrade_ech` 输出 `kernel_tx` / `kernel_rx`（`1.14` 实测触发降级告警且导致 `anytls` 握手失败）。
- **协议实测约束**：
  - `VLESS-Reality` SNI 必须支持 **TLS 1.3 + h2**（如默认 `learn.microsoft.com`，禁用仅 `http/1.1` 的裸域 `apple.com`）。
  - `Hysteria2` 默认无混淆以保证通用；显式启用 `gecko` 时仅输出给 `sing-box` 客户端；客户端端口跳跃使用冒号格式（`"20000:30000"`）。
  - `TUIC-v5` 服务端 `auth_timeout` 不低于 `"10s"` 以适配跨境 UDP 抖动。
  - `ECH` 密钥对调用 `sing-box generate ech-keypair <plain_server_name>` 生成；客户端已提供内联 `ech.config` 时省略冗余的 `query_server_name`。
  - `NaiveProxy` 与 `ShadowTLS v3 + SS2022` 客户端均显式启用 UDP over TCP v2（`sing-box`：`udp_over_tcp: {"enabled": true, "version": 2}`；`Mihomo`：`udp-over-tcp: true`、`udp-over-tcp-version: 2`）。
- **DNS、规则集与路由**：
  - 使用对象格式 DNS Server、`route.default_domain_resolver`、`evaluate` + `match_response`、`optimistic: true` 与 `cache_file.store_dns`。
  - 客户端 DNS 国内直连域名规则集（`collectClientDirectDomainRuleSets`，至少含 `cn`，`full` 预设含 `apple`/`cn`/`google`/`microsoft`）统一走 `dns-local`；海外域名规则集 `A`/`AAAA` 走 `dns-fakeip` 并紧接无 `query_type` 规则直走 `dns-remote`；`eval-local` 限定 `query_type` 为 FakeIP 查询类型，避免非 `A`/`AAAA` 查询泄漏至国内本地 DNS。
  - 规则集采用 `.srs`（配合 `initial_path` 防启动阻塞与多 tag `{tag}`），经顶层 `http_clients` + `route.default_http_client` 下载；直连 `http_clients` 严禁配置指向空 `direct` 出站的 `detour`（`sing-box 1.14.11 run` 致命报错 `detour to an empty direct outbound makes no sense`）；国内非自托管镜像默认走代理 HTTP client。
  - 协议嗅探与 IP 策略通过 `route.rules` 的 `action: sniff` / `action: resolve`（`strategy`）配置，`fallback_delay` 使用时间字符串（如 `"300ms"`）。
- **隧道、WireGuard 与客户端 TUN**：
  - Cloudflare 固定隧道使用原生 `cloudflared` inbound，不依赖外部二进制。
  - WARP / WireGuard 使用顶层 `endpoints`（`type: wireguard`），`peers[]` 必须包含 `allowed_ips`（如 `["0.0.0.0/0", "::/0"]`），禁止硬编码默认回退账户。
  - 客户端 TUN 省略 `stack` 字段，启用新版内置高性能 TCP/IP 栈，并通过 `route_exclude_address` 排除安全私网/组网网段（IPv4：`10.0.0.0/8`、`100.64.0.0/10`、`169.254.0.0/16`、`172.16.0.0/15`、`172.18.0.0/16`、`172.20.0.0/14`、`172.24.0.0/13`、`192.168.0.0/16`；启用 `client_ipv6` 时追加 `fe80::/10`、`fd7a:115c:a1e0::/48`），避开 `172.19.0.0/16` 与 `fc00::/7` 整体以防与 TUN/FakeIP 冲突。

## Mihomo (>= 1.19.36) 客户端现代规范

- **零 MMDB DNS 架构**：采用 `respect-rules: true` + `direct-nameserver` / `proxy-server-nameserver` 双国内 DoH + `nameserver` 显式 `#🚀 节点选择` + 仅对 `cnip` 省略 `no-resolve`；严禁生成 `fallback-filter.geoip: true`（国内直连下载 `geoip.metadb` 会卡死）。
- **协议渲染约束**：
  - `NaiveProxy` 原生输出 `type: naive`，包含 `protocol: quic | https`、`udp: true`、`udp-over-tcp: true`、`udp-over-tcp-version: 2` 与可选 `sni`；禁止输出布尔 `quic` 与公信 CA 叶证书 `fingerprint`。
  - `ShadowTLS v3 + SS2022`（`type: ss`、`plugin: shadow-tls`）输出 `udp: true`、`udp-over-tcp: true`、`udp-over-tcp-version: 2`。
  - `Hysteria2` 仅在非 `gecko` 混淆时输出（显式 `gecko` 节点必须跳过）。

## 严禁生成的已移除 / 弃用 / 不合规写法

- `geoip.db` / `geosite.db`、`1.10.7` 兼容分支、Mihomo `global-client-fingerprint` / 策略组级 `interface-name` & `routing-mark` / `fallback-filter.geoip: true` / 无效 `obfs: gecko`。
- `sing-box` 已移除或弃用字段：inbound 内联 `sniff` / `sniff_override_destination` / `domain_strategy`、outbound `domain_strategy`、`dns` / `block` 特殊 outbound、`route.rules[].action: "resolve"` 下的 `route_only`、WireGuard `peers[].tag`（`1.14` 报 `unknown field`）。
- DNS & 规则集旧写法：旧版 DNS server 字符串格式、outbound DNS 规则项、`independent_cache`、`store_rdrc`、DNS rule `strategy`、无 `match_response` 的旧版地址过滤字段、`rule_set_ip_cidr_accept_empty`、`download_detour`、隐式默认 HTTP client。
- TLS & 传输旧写法：内联 `tls.acme`、布尔型 `fragment` / `record_fragment`、数值型 `fallback_delay`、TUN `stack`、Naive `quic_session_receive_window`、Hysteria v1 调优字段、旧 ECH 字段（`pq_signature_schemes_enabled` / `dynamic_record_sizing_disabled`）。
