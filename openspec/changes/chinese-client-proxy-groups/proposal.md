# Proposal: chinese-client-proxy-groups

## Why

当前客户端订阅渲染器输出的代理分组名称仍为英文（如 `Proxy`、`Auto`、`Auto-v4`、`Auto-v6`、`Auto-CDN`、`Fallback`、`Direct`、`Reject`、`AI`、`Media`、`Games` 等），且两套渲染器（Mihomo YAML 与 sing-box 1.14+ JSON）各自硬编码分组名称、命名风格不统一。同时，Mihomo 规则直接指向内置 `DIRECT` / `REJECT`，导致 `Direct` / `Reject` 策略组形同孤立装饰组，用户无法在 Clash Verge 等客户端中通过策略组统一切换直连与广告拦截行为。

为对齐项目「中文优先（保留品牌/专业名称）」原则并提升国内客户端开箱体验，需要在不破坏 `state.json` 与 `internal/routing` 内部逻辑出站键的前提下，仅在客户端渲染层统一映射为规范的中文 + Emoji 分组名称，并确保所有规则引用、DNS/HTTP `detour` 引用、双栈/CDN 测速组与 `sing-box check` 校验完全闭环。

## What Changes

1. **统一客户端分组命名单一事实源（`internal/render/client_common.go`）**：
   - 新增 `ClientGroup*` 常量及共享映射函数 `clientGroupDisplayName`、`clientGroupTarget`，集中定义主选择组、自动测速组（单栈、IPv4、IPv6、CDN 优选）、故障转移组、全部业务分流组及直连/拦截组名称。
   - 严格保持 `state.json`、`internal/routing` 内部逻辑出站键（`proxy`、`direct`、`reject`、`block`、`ai`、`media`、`netflix`、`disney`、`youtube`、`telegram`、`games`）100% 向后兼容不变。
2. **Mihomo / Clash Verge 渲染器更新（`internal/render/client_mihomo.go`）**：
   - `buildMihomoProxyGroups` 全部改用统一中文 + Emoji 分组名称；双栈时提供 `⚡ 自动选择 (IPv4)`、`⚡ 自动选择 (IPv6)`（有 CDN 节点时附 `☁️ CDN 优选`），单栈时提供 `⚡ 自动选择`（多 CDN 节点时附 `☁️ CDN 优选`），并保留按 IPv4 → CDN → IPv6 稳定顺序排列的 `🔄 故障转移`。
   - 兜底组改为 `🎯 全球直连`（`["DIRECT", "🚀 节点选择"]`）与 `🛑 广告拦截`（`["REJECT", "DIRECT"]`）。
   - `buildMihomoRules` 通过 `clientGroupTarget` 将 `direct`、`reject`/`block`、`proxy` 与业务分流组全部映射至对应中文 + Emoji 策略组，消除孤立策略组与悬空引用。
3. **sing-box 1.14+ 客户端渲染器更新（`internal/render/client_singbox.go`）**：
   - `buildClientSingBoxOutbounds` 全部改用统一中文 + Emoji `tag`（主 `selector`、单/双栈及 CDN `urltest`、预设业务 `selector`、`type: "direct"` 出站）。
   - 同步更新 `http_clients[].detour`、`dns.servers[].detour`、`route.rules[].outbound` 与 `route.final` 全部内部引用；`reject`/`block` 规则继续保持现代 `sing-box 1.14` `action: "reject"` 语法不变。
4. **测试与校验闭环（`internal/render/client_test.go`）**：
   - 更新并新增断言，验证 Mihomo YAML 每条规则目标都在 `proxy-groups` 或内置 `DIRECT`/`REJECT` 中存在（零悬空引用），以及 sing-box 客户端 JSON 中全部 `outbounds`、`route.rules[].outbound`、`route.final`、`dns.servers[].detour`、`http_clients[].detour` 严格一致（零悬空 tag）。

## Non-Goals

- 不修改 `internal/tui/` 目录及 TUI 界面代码（避免与并行工位冲突）。
- 不修改 `state.json` schema 与 `internal/routing` 内部逻辑出站键、预设规则集或服务端出站配置。
- 不改变 `sing-box >= 1.14` 零弃用规范与 `action: "reject"` 语法。
