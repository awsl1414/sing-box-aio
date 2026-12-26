# 变更提案：为 Mihomo / Clash 订阅正式支持 NaiveProxy 协议

## Why

此前项目认为 Clash / Mihomo 内核不支持 `NaiveProxy` 协议，因此在 `internal/render/client_mihomo.go` 中跳过了 `naive` 节点渲染，并在 `internal/protocol/readiness.go`、`internal/tui/view_protocols.go`、`README.md` 与 `docs/FEATURE_TREE.md` 中声明“Clash/Mihomo 不支持”。

经查阅 Mihomo 官方文档（`wiki.metacubex.one`）并在本机 **`mihomo 1.19.36`** 上对真实节点实测验证（`protocol: https`、`protocol: quic` 以及 `udp-over-tcp: true` + `udp-over-tcp-version: 2` 双栈全部返回 `HTTP 204` 且零告警），Mihomo 已原生支持 `type: naive` 出站。本次变更从单一事实源出发补齐渲染、协议元数据、TUI 提示、文档与严格单测/真机校验闭环。

## What Changes

1. **Mihomo 客户端 `NaiveProxy` 节点渲染（`internal/render/client_mihomo.go`）**
   - 在 `buildMihomoProxies` 中新增 `st.Protocols.Naive` 分支（当 `cfg.Enabled && allowsProto(filter, "naive")` 时输出），按 `resolveClientStackTargets(st, opts, "")` 遍历栈目标并调用 `appendProxy(name, target.stack, false, p)` 纳入自动测速组、`🔄 故障转移` 与 `🚀 节点选择`。
   - 严格使用 Mihomo 官方最新推荐字段：`type: "naive"`、`protocol: "quic" | "https"`、`udp: true`、`udp-over-tcp: true`、`udp-over-tcp-version: 2`，以及非空时输出的 `sni`；严禁输出非标准布尔 `quic` 字段与 `fingerprint` 字段。
2. **协议就绪元数据与用户文案全局对齐**
   - `internal/protocol/readiness.go`：更新 `naive` 的 `ClientSupport` 为 `["sing-box", "Clash/Mihomo", "NaiveProxy 客户端"]`，`CompatNote` 为 `"需真实域名证书（不支持自签）；Clash/Mihomo 需内核 >= 1.19.36"`。
   - `internal/tui/view_protocols.go`：更新未配置域名证书时的引导说明文案。
   - `docs/FEATURE_TREE.md` 与 `README.md`：同步更新 `NaiveProxy` 客户端支持边界说明为 `Clash/Mihomo (>= 1.19.36)`。
3. **测试与真机校验覆盖**
   - `internal/render/client_test.go`：新增 `NaiveProxy` 的 `quic`/`https`、双栈分离、协议过滤、未启用跳过与零 `fingerprint`/零非标准布尔 `quic` 严格单测，并在公信 CA 托管证书断言中补齐 Mihomo `naive` 节点检查。
   - `internal/render/mihomo_live_test.go`：参考 `singbox_live_test.go`，在存在 `MIHOMO_BIN` 或 `PATH` 中 `mihomo` 时对包含 `NaiveProxy`（`quic` 与 `https`）的全协议 Mihomo YAML 执行真实 `mihomo -t` 校验。
   - `internal/protocol/readiness_test.go`：补齐 `naive` 的 `ClientSupport` 与 `CompatNote` 新契约断言。
