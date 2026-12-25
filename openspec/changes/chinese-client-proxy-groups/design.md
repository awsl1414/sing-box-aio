# Design: chinese-client-proxy-groups

## Context

`internal/render/client_common.go`、`client_mihomo.go` 与 `client_singbox.go` 共同负责客户端订阅配置渲染。此前两套渲染器各自维护英文分组名：
- Mihomo 仅提供单个 `Auto` 与 `Fallback` 组，未在双栈/CDN 场景拆分测速组；且 `mihomoTarget` 将 `direct` / `reject` 直接映射到内置 `DIRECT` / `REJECT`，导致 `Direct`、`Reject` 策略组无法承接规则流量。
- sing-box 使用 `Auto-v4` / `Auto-v6` / `Auto-CDN` / `auto` 与英文业务组 `tag`，且 `http_clients`、`dns.servers`、`route.rules`、`route.final` 直接引用 `routing.OutboundDirect` / `routing.OutboundProxy`。

## Decisions

### 1. 仅在渲染层做名称映射，保持数据与路由层稳定
- `state.json`、`internal/routing` 与服务端渲染逻辑均不改动，保留英文逻辑出站键（`proxy`、`direct`、`reject`、`block`、`ai`、`media`、`netflix`、`disney`、`youtube`、`telegram`、`games`）。
- 在 `internal/render/client_common.go` 新增 `ClientGroup*` 常量、`clientGroupDisplayName` 与 `clientGroupTarget`，作为两套客户端渲染器的单一事实源。未知自定义标签原样保留（`strings.TrimSpace`），避免静默丢弃。

### 2. Mihomo 双栈/CDN 测速组与规则闭环
- 复用 `classifyClientNodes(nodes)` 的 `hasDualStack` 与 `cdnNames` 判定：
  - 双栈时生成 `⚡ 自动选择 (IPv4)`、`⚡ 自动选择 (IPv6)`（有 CDN 节点时补充 `☁️ CDN 优选`）；
  - 单栈时生成 `⚡ 自动选择`（多 CDN 节点时补充 `☁️ CDN 优选`）；
  - 两种场景均保留 `🔄 故障转移`（`type: fallback`，成员严格按 IPv4 → CDN → IPv6 顺序排列）。
- `mihomoTarget` 统一委托 `clientGroupTarget`，将 `direct` → `🎯 全球直连`、`reject`/`block` → `🛑 广告拦截`、`proxy`/空值 → `🚀 节点选择`，让兜底策略组真正接管规则流量并支持客户端一键切换。

### 3. sing-box 1.14+ 内部引用同步与 `action: "reject"` 保留
- 在 `client_singbox.go` 中新增 `clientSingBoxOutbound(outbound)`：
  - 遇到 `block` / `reject` 仍原样返回给 `buildMatchRule`，确保生成 `{"action": "reject"}` 而不引入不存在的拦截出站；
  - 其余出站统一经 `clientGroupTarget` 映射为中文 + Emoji `tag`。
- `http_clients`、`dns.servers[].detour`、`route.final` 与 `outbounds` 中的所有组引用均改为 `ClientGroup*` 常量。
- `normalizeClientFinalPolicy` 继续返回内部逻辑键（`proxy` / `direct`），仅在渲染到 `route.final` 时经 `clientGroupTarget` 转换。

## Risks & Verification

- **悬空引用风险**：通过在 `client_test.go` 增加通用闭环校验辅助函数，遍历验证 Mihomo 全部规则目标和策略组成员、以及 sing-box 全部 `outbounds` 成员/`default`/`detour`/`route.rules[].outbound`/`route.final`。
- **真机 `sing-box check`**：若当前环境未安装 `sing-box` 二进制，`TestLiveSingBoxCheck` 会按既有机制作 skip，需在交付报告中如实说明。
