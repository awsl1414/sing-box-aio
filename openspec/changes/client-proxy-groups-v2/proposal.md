# 变更提案：优化客户端策略分组（国内直连正名、独立漏网之鱼兜底组、按需广告拦截组）

## Why

经真实国内日常使用反馈，现有客户端策略分组存在三处体验痛点：

1. `🎯 全球直连` 命名容易误导用户以为“全球所有站点均直连”，而该分组实际仅承接 `private`、`privateip`、`cn`、`cnip` 等本地与国内直连流量。
2. 缺少独立的 `🐟 漏网之鱼` 兜底策略组：`MATCH` / `route.final` 直接指向 `🚀 节点选择` 或直连组，导致用户无法在连接日志中区分「命中分流规则」与「未命中规则掉入兜底」，也无法在 Clash Verge / SFM 中单独一键切换未命中流量的去向。
3. 当 `block_ads == false` 且无自定义拦截规则时，Mihomo 仍输出一个没有任何规则引用的空置 `🛑 广告拦截` 分组，增加界面噪音。

## What Changes

1. **统一分组命名单一事实源（`internal/render/client_common.go`）**
   - 将 `ClientGroupDirect` 从 `"🎯 全球直连"` 正名为 `"🎯 国内直连"`。
   - 新增 `ClientGroupFinal = "🐟 漏网之鱼"`，并在 `clientGroupDisplayName` 中补齐 `"final"` → `ClientGroupFinal`。
   - 新增 `hasRejectRule(rules []routing.RuleSpec) bool`，统一判定当前生效客户端规则是否存在非兜底的 `reject` / `block` 目标规则。
2. **Mihomo 客户端渲染（`internal/render/client_mihomo.go`）**
   - 直连分组与全部直连规则指向 `🎯 国内直连`（仅 `cnip` 省略 `,no-resolve`，其余 IP 规则保留 `,no-resolve`）。
   - 新增独立 `type: select` 分组 `🐟 漏网之鱼`，成员按 `normalizeClientFinalPolicy(st)` 动态排定首项（`proxy` 为 `[🚀 节点选择, 🎯 国内直连, <自动/CDN/故障转移组...>, <节点...>]`，`direct` 为 `[🎯 国内直连, 🚀 节点选择, <自动/CDN/故障转移组...>, <节点...>]`，去重）；规则末行统一改为 `MATCH,🐟 漏网之鱼`。
   - 仅在 `hasRejectRule(rules)` 为真时输出 `🛑 广告拦截` 分组，避免空置悬空分组。
3. **sing-box 1.14+ 客户端渲染（`internal/render/client_singbox.go`）**
   - `type: "direct"` 出站与直连规则统一使用 `tag: "🎯 国内直连"`。
   - 新增独立 `type: "selector"` 出站 `🐟 漏网之鱼`，`outbounds` 包含 `[🚀 节点选择, <自动/CDN组...>, <节点...>, 🎯 国内直连]`（无节点时至少含 `[🎯 国内直连]`）；`default` 按 `normalizeClientFinalPolicy(st)` 在 `🚀 节点选择`（有代理节点时）与 `🎯 国内直连` 间切换；`route.final` 统一指向 `🐟 漏网之鱼`。
   - 拦截规则继续保持现代 `action: "reject"`，严禁输出已移除的 `block` outbound。
4. **文档与测试同步**
   - 同步更新 `docs/FEATURE_TREE.md` 与受影响单测，新增双核 `final_policy` 切换与按需广告拦截组的严格表驱动测试，并通过本机 `sing-box check` 与 `mihomo -t` 真机校验。
