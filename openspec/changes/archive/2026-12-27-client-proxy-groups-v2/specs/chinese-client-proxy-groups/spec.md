# chinese-client-proxy-groups Specification

## Purpose

建立 Mihomo / Clash Verge YAML 与 sing-box 1.14+ 客户端 JSON 共享的中文 + Emoji 代理分组命名单一事实源，包括准确语义的 `🎯 国内直连`、独立兜底组 `🐟 漏网之鱼` 与按需生成的 `🛑 广告拦截`，在不改变内部状态与路由逻辑键的前提下消除命名误导、两套渲染器命名漂移、悬空引用与空置分组。

## MODIFIED Requirements

### Requirement: 统一的客户端分组命名单一事实源
系统 SHALL 在 `internal/render/client_common.go` 中集中定义客户端代理分组名称常量与映射函数，供 Mihomo 与 sing-box 客户端渲染器共同引用，严禁各自硬编码不同的分组名，同时保持 `state.json` 与 `internal/routing` 内部逻辑出站键完全不变；并 SHALL 提供统一的 `hasRejectRule(rules []routing.RuleSpec) bool` 辅助判断供 Mihomo 按需生成拦截分组。

#### Scenario: 逻辑角色映射到标准中文与 Emoji 名称
- **WHEN** 客户端渲染器将内部逻辑角色转换为展示名称
- **THEN** 映射结果 MUST 严格遵循以下表格：
  - `proxy` / `""` → `🚀 节点选择`
  - `auto` → `⚡ 自动选择`
  - `auto_v4` / `auto-v4` → `⚡ 自动选择 (IPv4)`
  - `auto_v6` / `auto-v6` → `⚡ 自动选择 (IPv6)`
  - `auto_cdn` / `auto-cdn` → `☁️ CDN 优选`
  - `fallback` → `🔄 故障转移`
  - `ai` → `🤖 AI 服务`
  - `media` → `🎬 流媒体`
  - `youtube` → `📹 YouTube`
  - `netflix` → `🎬 Netflix`
  - `disney` → `🏰 Disney+`
  - `telegram` → `✈️ Telegram`
  - `games` → `🎮 游戏平台`
  - `direct` → `🎯 国内直连`
  - `final` → `🐟 漏网之鱼`
  - `reject` / `block` → `🛑 广告拦截`

#### Scenario: 内部状态与路由逻辑键保持向后兼容
- **WHEN** 渲染客户端订阅配置
- **THEN** `state.json` 与 `internal/routing` 中的 `proxy`、`direct`、`reject`、`block`、`ai`、`media`、`netflix`、`disney`、`youtube`、`telegram`、`games` 逻辑键 MUST 保持不变

### Requirement: Mihomo 策略组与规则零悬空闭环
Mihomo / Clash Verge YAML 渲染器 SHALL 全部使用统一中文 + Emoji 分组名称，提供独立 `🐟 漏网之鱼` 兜底组，按需输出 `🛑 广告拦截` 分组，并使所有路由规则落到真实存在的策略组。

#### Scenario: 双栈与单栈测速组及故障转移组生成
- **WHEN** 节点包含双栈（IPv4 与 IPv6 均存在）
- **THEN** `proxy-groups` MUST 包含 `⚡ 自动选择 (IPv4)`、`⚡ 自动选择 (IPv6)` 与 `🔄 故障转移`（以及存在 CDN 节点时的 `☁️ CDN 优选`）
- **WHEN** 节点仅包含单栈
- **THEN** `proxy-groups` MUST 包含 `⚡ 自动选择` 与 `🔄 故障转移`（以及多 CDN 节点时的 `☁️ CDN 优选`）
- **AND** `🔄 故障转移` 的成员顺序 MUST 严格为 IPv4 节点 → CDN 优选节点 → IPv6 节点

#### Scenario: 规则目标覆盖全部策略组且零悬空引用
- **WHEN** 生成 Mihomo YAML 配置
- **THEN** `🎯 国内直连` 的成员 MUST 为 `["DIRECT", "🚀 节点选择"]`
- **AND** `proxy-groups` MUST 包含独立 `type: select` 分组 `🐟 漏网之鱼`：当 `final_policy == "proxy"` 时成员首两项 MUST 为 `["🚀 节点选择", "🎯 国内直连"]`，当 `final_policy == "direct"` 时首两项 MUST 为 `["🎯 国内直连", "🚀 节点选择"]`，其后追加自动/CDN/故障转移组与各具体节点（去重）
- **AND** 规则末行 MUST 为 `MATCH,🐟 漏网之鱼`
- **AND** 当 `block_ads == false` 且无自定义 `reject`/`block` 规则时，`proxy-groups` MUST NOT 包含 `🛑 广告拦截`
- **AND** 当 `block_ads == true` 或存在自定义 `reject`/`block` 规则时，`proxy-groups` MUST 包含 `🛑 广告拦截`（成员为 `["REJECT", "DIRECT"]`）
- **AND** 路由规则中的直连、拦截、默认代理与业务分流规则 MUST 分别指向 `🎯 国内直连`、`🛑 广告拦截`、`🚀 节点选择` 与对应业务中文 + Emoji 分组，且每条规则目标 MUST 存在于 `proxy-groups` 或内置 `DIRECT`/`REJECT` 中

### Requirement: sing-box 1.14+ 客户端出站组与内部引用零悬空闭环
sing-box 1.14+ 客户端 JSON 渲染器 SHALL 使用统一中文 + Emoji 分组 `tag`，提供独立 `🐟 漏网之鱼` 兜底 selector 并将其设为 `route.final`，同时保留 `action: "reject"` 现代拦截语义与无 `detour` 的 `http-client-direct`。

#### Scenario: 客户端出站组与内部引用一致
- **WHEN** 生成 sing-box 客户端配置
- **THEN** `http-client-direct` MUST 省略 `detour`，且 `type: "direct"` 出站 `tag` MUST 为 `🎯 国内直连`
- **AND** `http-client-proxy.detour`、`dns-remote.detour` 与主 `selector` 出站 `tag` MUST 为 `🚀 节点选择`
- **AND** `outbounds` MUST 包含 `type: "selector"`、`tag: "🐟 漏网之鱼"` 的兜底出站，其 `outbounds` 包含 `🚀 节点选择`、自动/CDN 组、各节点与 `🎯 国内直连`（无节点时至少含 `🎯 国内直连`）
- **AND** `final_policy == "proxy"` 且存在代理节点时 `🐟 漏网之鱼.default` MUST 为 `🚀 节点选择`；`final_policy == "direct"` 或无代理节点时 MUST 为 `🎯 国内直连`
- **AND** `route.final` MUST 为 `🐟 漏网之鱼`
- **AND** 所有 `route.rules[].outbound` 与 `route.final` MUST 严格命中已声明的 `outbounds[].tag`，`reject`/`block` 规则 MUST 继续使用 `action: "reject"`
- **AND** 所有 `selector` / `urltest` 成员列表及 `default` 字段 MUST 零悬空引用
