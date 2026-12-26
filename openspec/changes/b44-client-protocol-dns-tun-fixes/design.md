# 设计说明：b44 客户端协议 UoT v2、DNS 零泄漏、TUN 排除与 ECH 精简

## 架构与单一真相源

- **直连与代理域名规则集对称派生**：
  - `internal/render/client_common.go` 新增 `collectClientDirectDomainRuleSets(st)`，从 `routing.EffectiveClientRules(st)` 筛选非兜底（`!r.Final`）且 `outbound == "direct"` 的规则，提取域名规则集（排除空串、`"private"`、`"ads"`、`"fakeip-filter"` 及 `isIPRuleset(t)`），确保始终包含 `"cn"` 并排序去重。
  - `minimal` / `balanced` 预设下返回 `["cn"]`；`full` 预设下返回 `["apple", "cn", "google", "microsoft"]`。
  - 与 `internal/render/client_singbox.go` 的 `collectClientProxyDomainRuleSets(st)` 共享同一数据源 `routing.EffectiveClientRules(st)`，避免硬编码规则集名导致跨预设漂移。

## 变更细节

### 1. UDP over TCP v2（`naive` 与 `shadowtls_ss2022`）
- `sing-box` 客户端：`naive` 出站和 `shadowtls_ss2022` 的 `shadowsocks` 出站（`detour` 指向 `shadowtls` 出站）均写入：
  ```json
  "udp_over_tcp": {
    "enabled": true,
    "version": 2
  }
  ```
- `Mihomo` 客户端：`shadowtls_ss2022` 的 `ss` 节点（`plugin: shadow-tls`）补齐 `"udp-over-tcp": true` 与 `"udp-over-tcp-version": 2`，与已有 `naive` 节点保持一致。

### 2. `sing-box` DNS 规则链（零泄漏）
调整后的 `dns.rules` 顺序如下：
1. `private` → `dns-local`
2. `fakeip-filter` → `dns-local`
3. `ads` → `reject`（当 `BlockAds == true`）
4. `directDomainSets`（`collectClientDirectDomainRuleSets(st)`）→ `dns-local`
5. `proxyDomainSets` + `query_type: fakeIPQueryTypes` → `dns-fakeip`
6. `proxyDomainSets`（无 `query_type` 限制）→ `dns-remote`
7. `query_type: fakeIPQueryTypes` + `action: evaluate` (`tag: eval-local`, `server: dns-local`)
8. `match_response: eval-local` + `rule_set: ["cnip"]` → `respond`
9. `query_type: fakeIPQueryTypes` → `dns-fakeip`
10. 未命中以上规则的非 A/AAAA 未知域名查询落入 `final: "dns-remote"`。

该顺序确保：
- 国内直连域名（含 `full` 预设的 `apple`/`google`/`microsoft` 国内子集）所有记录类型均走 `dns-local`；
- 海外已知域名及未知域名的 `HTTPS`/`SVCB`/`SOA`/`TXT` 等非 A/AAAA 查询（以及 `client_ipv6=false` 时的 `AAAA` 查询）均不再发往 `dns-local`。

### 3. `Mihomo` `dns.nameserver-policy`
- 将硬编码键 `"rule-set:private,cn"` 改为 `"rule-set:private," + strings.Join(directDomainSets, ",")`。
- `minimal` / `balanced` 下键值仍为 `"rule-set:private,cn"`；`full` 下自动展开为 `"rule-set:private,apple,cn,google,microsoft"`。

### 4. `sing-box` TUN 排除安全私网与组网网段
- `buildClientSingBoxInbounds(st)` 在 `tun-in` 增加 `route_exclude_address`，确保非物理网卡内网/组网流量不会被 `auto_detect_interface: true` 强行绑到物理默认网卡，同时严格避开 TUN 自身地址（`172.19.0.1/30`、`fdfe:dcba:9876::1/126`）与 FakeIP 网段（`198.18.0.0/15`、`fc00::/18`）：
  - IPv4 固定包含：`10.0.0.0/8`、`100.64.0.0/10`、`169.254.0.0/16`、`172.16.0.0/15`、`172.18.0.0/16`、`172.20.0.0/14`、`172.24.0.0/13`、`192.168.0.0/16`（刻意跳过 `172.19.0.0/16`，保护 `172.19.0.1/30` 与 TUN DNS `172.19.0.2`）；
  - 当 `isClientIPv6Enabled(st)` 为真时追加：`fe80::/10`、`fd7a:115c:a1e0::/48`（禁止整段排除 `fc00::/7`）。

### 5. `VLESS-HTTPUpgrade + ECH` 条件输出 `query_server_name`
- `if cfgs := parseECHKeyLines(cfg.ECHConfig); len(cfgs) > 0` 时仅输出 `ech["config"] = cfgs`；
- 仅在 `else if sni != ""`（即未提供内联 `ech.config`）时输出 `ech["query_server_name"] = sni`。

## 非目标

- 不修改服务端配置渲染逻辑（服务端 `naive-in`、`shadowsocks-in` 已原生支持 UoT）。
- 不修改 `state.json` schema 或引入任何兼容层。
- 不在本工位执行 `make spec-archive`。
