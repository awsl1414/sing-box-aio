# dual-core-dns-routing-architecture Specification

## Purpose

同步双核 DNS 与分流规则架构中的直连分组正名契约，确保 Mihomo `cnip` 规则在省略 `,no-resolve` 的同时指向统一的 `🎯 国内直连` 分组。

## MODIFIED Requirements

### Requirement: `Mihomo` 客户端采用零 MMDB DNS 架构、规则集代理引导与精准 `no-resolve`
`RenderClientMihomo` SHALL 输出无需下载 `geoip.metadb` 的 DNS 配置，按 `mirror` 为 `rule-providers` 设置或省略 `proxy`，且仅对 `cnip` 移除 `,no-resolve`。

#### Scenario: `Mihomo` DNS 包含完整分流解析链且不含 `fallback-filter`
- **WHEN** 渲染客户端 `Mihomo` YAML 配置
- **THEN** `dns` SHALL 包含 `respect-rules: true`、`default-nameserver: ["223.5.5.5", "119.29.29.29"]`、`proxy-server-nameserver: ["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`、`direct-nameserver: ["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`、`nameserver: ["https://1.1.1.1/dns-query#🚀 节点选择", "https://dns.google/dns-query#🚀 节点选择"]` 与 `nameserver-policy["rule-set:private,cn"]: ["https://223.5.5.5/dns-query", "https://doh.pub/dns-query"]`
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
