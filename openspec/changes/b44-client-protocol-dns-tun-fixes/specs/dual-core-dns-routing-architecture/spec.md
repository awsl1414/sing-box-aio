# dual-core-dns-routing-architecture Specification

## Purpose

更新双核（`Mihomo` + `sing-box 1.14+`）客户端 DNS 分流契约，确保 `full` 预设国内直连子集在双端对称路由至国内 DNS，且 `sing-box` 非 A/AAAA 查询（及 `client_ipv6=false` 时的 `AAAA` 查询）不泄漏至国内本地 DNS。

## MODIFIED Requirements

### Requirement: `sing-box 1.14` 客户端消除海外域名 DNS 泄漏并在 `cnip` 前本地解析
`buildClientSingBoxDNS` SHALL 在 `eval-local` 之前将国内直连域名规则集（由 `collectClientDirectDomainRuleSets(st)` 对称派生，至少包含 `"cn"`）统一路由至 `dns-local`，将生效客户端规则中的海外域名规则集（`proxyDomainSets`）的 `fakeIPQueryTypes` 查询路由至 `dns-fakeip` 并紧接一条无 `query_type` 限制规则将剩余查询类型直接路由至 `dns-remote`，且将 `eval-local` 限定为 `"query_type": fakeIPQueryTypes`；`buildClientSingBoxRoute` SHALL 在预设 `cnip` 规则条目之前插入 `{"action": "resolve", "server": "dns-local"}`。

#### Scenario: 海外域名规则集在 `eval-local` 之前直走 `dns-fakeip`
- **WHEN** 渲染 `minimal`、`balanced` 或 `full` 预设的客户端 `sing-box` 配置
- **THEN** `dns.rules` 中在 `eval-local` 之前 SHALL 存在指向 `dns-local` 的国内直连域名规则，其 `rule_set` 按字典序去重严格等于：
  - `minimal`: `["cn"]`
  - `balanced`: `["cn"]`
  - `full`: `["apple", "cn", "google", "microsoft"]`
- **AND** 在 `eval-local` 之前 SHALL 存在两条相邻的 `proxyDomainSets` 规则：首条匹配当前 `query_type`（`["A", "AAAA"]` 或 `client_ipv6=false` 时的 `["A"]`）并指向 `dns-fakeip`，次条无 `query_type` 限制并指向 `dns-remote`；`proxyDomainSets` 按字典序去重严格等于：
  - `minimal`: `["proxy"]`
  - `balanced`: `["ai", "media", "proxy"]`
  - `full`: `["ai", "disney", "games", "media", "netflix", "proxy", "youtube"]`
- **AND** `tag == "eval-local"` 规则 SHALL 包含 `"query_type": fakeIPQueryTypes`，未知域名的 `A`/`AAAA`（或 `client_ipv6=false` 时的 `A`）查询走 `eval-local` → `match_response: cnip` → `respond` → 否则 `dns-fakeip`，其余查询类型直接落入 `final: "dns-remote"`

#### Scenario: 预设 `cnip` 路由规则正前方插入 `dns-local` 解析动作
- **WHEN** 渲染客户端 `sing-box` 配置（包含 `custom_rules` 时亦然）
- **THEN** `route.rules` 中预设 `cnip` 规则的正前一条规则 SHALL 为 `{"action": "resolve", "server": "dns-local"}`

### Requirement: `Mihomo` 客户端采用零 MMDB DNS 架构、规则集代理引导与精准 `no-resolve`
`RenderClientMihomo` SHALL 输出无需下载 `geoip.metadb` 的 DNS 配置，将 `dns.nameserver-policy` 的国内规则集键与 `collectClientDirectDomainRuleSets(st)` 对齐，按 `mirror` 为 `rule-providers` 设置或省略 `proxy`，且仅对 `cnip` 移除 `,no-resolve`。

#### Scenario: `Mihomo` DNS 包含完整分流解析链且不含 `fallback-filter`
- **WHEN** 渲染客户端 `Mihomo` YAML 配置
- **THEN** `dns` SHALL 包含 `respect-rules: true`、`default-nameserver: ["223.5.5.5", "119.29.29.29"]`、`proxy-server-nameserver: ["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`、`direct-nameserver: ["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`、`nameserver: ["https://1.1.1.1/dns-query#🚀 节点选择", "https://dns.google/dns-query#🚀 节点选择"]`
- **AND** `dns.nameserver-policy` 的国内直连键 SHALL 动态拼接为 `"rule-set:private," + strings.Join(directDomainSets, ",")`（`minimal`/`balanced` 为 `"rule-set:private,cn"`，`full` 为 `"rule-set:private,apple,cn,google,microsoft"`），并指向 `["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`
- **AND** `dns` SHALL NOT 包含 `fallback-filter` 或 `geoip`

#### Scenario: `Mihomo` 规则集按镜像配置 `proxy`
- **WHEN** `st.Routing.Ruleset.Mirror` 不是 `"self-hosted"`
- **THEN** `rule-providers` 中的所有 HTTP 规则集均 SHALL 设置 `proxy: "🚀 节点选择"`
- **WHEN** `st.Routing.Ruleset.Mirror` 为 `"self-hosted"`
- **THEN** `rule-providers` 中的规则集 SHALL 省略 `proxy` 字段

#### Scenario: `Mihomo` 规则仅对 `cnip` 省略 `,no-resolve`
- **WHEN** 渲染客户端 `Mihomo` 规则列表
- **THEN** `cnip` 规则 SHALL 输出 `RULE-SET,cnip,🎯 国内直连`（不含 `,no-resolve`）
- **AND** `privateip`、`telegramip` 与显式 `IP-CIDR`/`IP-CIDR6` 规则 SHALL 保留 `,no-resolve`
