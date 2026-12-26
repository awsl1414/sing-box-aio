# 设计文档：client-proxy-groups-v2

## Context

客户端订阅渲染器同时面向 `sing-box >= 1.14` 与 `Mihomo >= 1.19.36`，由 `internal/render/client_common.go` 作为策略组命名与辅助判定的唯一真相源。`state.json` 与 `internal/routing` 仍保留内部逻辑出站键（`proxy`、`direct`、`reject`、`block`、`ai`、`media`、`netflix`、`disney`、`youtube`、`telegram`、`games`），本次变更仅调整面向客户端展示的分组体系，不引入任何兼容层或历史别名。

## Goals / Non-Goals

- **Goals**
  - 将 `ClientGroupDirect` 彻底正名为 `"🎯 国内直连"`，全库活动代码、文档与规格零残留 `"🎯 全球直连"`。
  - 在双核中统一新增独立兜底组 `ClientGroupFinal = "🐟 漏网之鱼"`，`MATCH` / `route.final` 均指向该组，且默认选路严格跟随 `final_policy`。
  - Mihomo 仅在存在 `reject`/`block` 规则时按需生成 `🛑 广告拦截` 分组，杜绝无规则引用的空置组。
  - 保持双核规则与策略组零悬空引用、零弃用字段、`sing-box` 拦截规则继续使用 `action: "reject"`。
- **Non-Goals**
  - 不修改 `state.json` 结构与 `internal/routing` 的逻辑出站键名。
  - 不修改 `openspec/changes/archive/` 与 `docs/ROADMAP.md` 中的历史归档记录。
  - 不调整服务端 `config.json` 的路由与出站结构。

## Decisions

### 1. 唯一真相源常量与规则判定
- `internal/render/client_common.go` 中：
  - `ClientGroupDirect = "🎯 国内直连"`
  - `ClientGroupFinal = "🐟 漏网之鱼"`
  - `clientGroupDisplayName("final")` 返回 `ClientGroupFinal`
  - `hasRejectRule(rules []routing.RuleSpec) bool` 遍历非 `Final` 规则，若 `strings.ToLower(strings.TrimSpace(r.Outbound))` 为 `reject` 或 `block` 则返回 `true`。

### 2. Mihomo 策略组与末行规则
- 在 `RenderClientMihomo` 中一次性计算 `effectiveRules := routing.EffectiveClientRules(st)` 并传入 `buildMihomoProxyGroups` 与 `buildMihomoRules`，避免重复求值。
- `🐟 漏网之鱼`（`type: "select"`）成员去重构造：
  - `final_policy == "direct"` 时以 `[🎯 国内直连, 🚀 节点选择, ...]` 为先；
  - 默认 `final_policy == "proxy"` 时以 `[🚀 节点选择, 🎯 国内直连, ...]` 为先；
  - 随后依次追加测速/优选/故障转移组与各具体节点。
- `proxy-groups` 顺序：`🚀 节点选择` → 自动/优选/故障转移组 → 业务分组 → `🎯 国内直连` → `🐟 漏网之鱼` → `🛑 广告拦截`（仅当 `hasRejectRule(effectiveRules)` 为真）。
- `buildMihomoRules` 中 `r.Final == true` 时输出 `"MATCH," + ClientGroupFinal`。

### 3. sing-box 1.14+ 出站与 `route.final`
- `buildClientSingBoxOutbounds` 在业务策略组之后、`nodeOutbounds` 与 `direct` 之前加入 `type: "selector"`、`tag: ClientGroupFinal`：
  - `outbounds`：`[🚀 节点选择, <自动/CDN组...>, <节点...>, 🎯 国内直连]`（无节点时仍包含 `🎯 国内直连` 且成员零悬空）；
  - `default`：`final_policy == "proxy"` 且存在代理节点时为 `🚀 节点选择`，否则为 `🎯 国内直连`。
- `buildClientSingBoxRoute` 中 `route.final` 固定为 `ClientGroupFinal`。
- `clientSingBoxOutbound` 保持 `block` / `reject` 原样透传至 `buildMatchRule`，继续生成 `action: "reject"`。
