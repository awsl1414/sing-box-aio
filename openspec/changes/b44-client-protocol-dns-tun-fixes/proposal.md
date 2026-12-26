# 变更提案：修复双端客户端协议 UoT v2、DNS 泄漏、TUN 排除与冗余 ECH 字段

## Why

经真机实测与上游源码核验，双端客户端渲染输出仍存在 5 处精准问题：

1. `sing-box` 客户端 `naive` 出站缺少 `udp_over_tcp`（v2），导致经 NaiveProxy 转发 UDP 流量缺失 UoT v2 协商（服务端 `naive-in` 已内置 `uot.NewRouter`，Mihomo 客户端已配 `udp-over-tcp: true` 与 `udp-over-tcp-version: 2`）。
2. `shadowtls_ss2022` 在 `sing-box` 客户端（`shadowsocks` 出站）与 `Mihomo` 客户端（`ss` 节点 `plugin: shadow-tls`）均缺少 UoT v2 配置（服务端 `shadowsocks-in` 已内置 `uot.NewRouter`）。
3. 客户端 DNS 存在两处缺口：
   - `full` 预设下 `apple`、`google`、`microsoft` 国内子集未与 `cn` 一同归入 `sing-box` `dns-local` 与 `Mihomo` `nameserver-policy`，导致国内子集域名查询策略不对称；
   - `sing-box` 客户端对 `proxyDomainSets` 的非 A/AAAA 查询（如 `HTTPS`/`SVCB`/`SOA`/`TXT`）及未知域名的非 A/AAAA 查询仍会落入 `eval-local`，将请求发往国内本地 DNS，造成泄漏与投毒风险。
4. `sing-box` 客户端 `tun-in` 在 `auto_detect_interface: true` 下未排除私网与非物理组网路由（如自建 `10.x` VPN 与 Tailscale `100.64.0.0/10` 等），导致落入 TUN 的内网流量被强行绑定到物理默认网卡（如 `en0`）超时。
5. `sing-box` 客户端 `vless_httpupgrade_ech` 在已提供内联 `ech.config` 时仍冗余输出 `ech.query_server_name`，无必要触发额外 DNS HTTPS 查询语义。

## What Changes

1. **NaiveProxy（`sing-box` 客户端 UoT v2）**：在 `internal/render/client_singbox.go` 的 `naive` 出站补齐 `"udp_over_tcp": {"enabled": true, "version": 2}`。
2. **ShadowTLS v3 + SS2022（双端 UoT v2）**：在 `internal/render/client_singbox.go` 的 `shadowtls_ss2022` `shadowsocks` 出站补齐 `"udp_over_tcp": {"enabled": true, "version": 2}`；在 `internal/render/client_mihomo.go` 的 `shadowtls_ss2022` `ss` 节点补齐 `"udp-over-tcp": true` 与 `"udp-over-tcp-version": 2`。
3. **双端客户端 DNS 零泄漏与 `full` 预设国内直连子集对称**：
   - 在 `internal/render/client_common.go` 新增 `collectClientDirectDomainRuleSets(st)`，与 `collectClientProxyDomainRuleSets(st)` 严格对称；
   - 修改 `buildClientSingBoxDNS(st)`：国内直连域名规则集统一路由至 `dns-local`；`proxyDomainSets` 紧接无 `query_type` 限制规则将剩余查询类型直走 `dns-remote`；`eval-local` 限定 `"query_type": fakeIPQueryTypes`，未知域名的非 A/AAAA 查询直接落入 `final: "dns-remote"`；
   - 修改 `internal/render/client_mihomo.go`：`dns.nameserver-policy` 动态拼接 `"rule-set:private," + strings.Join(directDomainSets, ",")`。
4. **`sing-box` 客户端 TUN 排除安全私网与组网网段**：在 `buildClientSingBoxInbounds(st)` 为 `tun-in` 增加 `route_exclude_address`，固定包含 `10.0.0.0/8`、`100.64.0.0/10`、`169.254.0.0/16`、`172.16.0.0/15`、`172.18.0.0/16`、`172.20.0.0/14`、`172.24.0.0/13`、`192.168.0.0/16`（跳过 `172.19.0.0/16`），且 `isClientIPv6Enabled(st)` 为真时追加 `fe80::/10` 与 `fd7a:115c:a1e0::/48`（避开 `fc00::/18` 与 `fdfe:dcba:9876::1/126`）。
5. **`sing-box` 客户端 `VLESS-HTTPUpgrade + ECH` 清理冗余 `query_server_name`**：仅在未提供内联 `ech.config`（`len(cfgs) == 0`）且 `sni != ""` 时输出 `ech["query_server_name"] = sni`。
6. **规范与测试同步**：更新 `.rulesync/rules/singbox-schema.md` 并运行 `make sync`；补充并更新 `internal/render/` 单元测试与本机真机校验。
