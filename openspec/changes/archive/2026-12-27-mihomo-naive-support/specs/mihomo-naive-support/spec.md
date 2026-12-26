# mihomo-naive-support Specification

## Purpose

为 Clash / Mihomo 客户端订阅正式接入原生 `NaiveProxy`（`type: naive`）出站渲染，统一协议就绪元数据、TUI 引导提示与产品文档的兼容边界表述（要求内核 `>= 1.19.36`），消除过时的“Clash/Mihomo 不支持”声明并建立离线单测与可选真机 `mihomo -t` 校验闭环。

## ADDED Requirements

### Requirement: Mihomo 订阅原生渲染 NaiveProxy 节点
当 `state.Protocols.Naive.Enabled` 为 `true` 且未被 `ClientRenderOptions.Protocols` 过滤时，`RenderClientMihomo` MUST 为 `resolveClientStackTargets(st, opts, "")` 的每个栈目标生成标准 Mihomo `>= 1.19.36` 原生 `type: naive` 代理节点，并纳入双栈测速组、`🔄 故障转移` 与 `🚀 节点选择`。

#### Scenario: 启用 QUIC 与 HTTPS 模式的字段合规性
- **WHEN** `st.Protocols.Naive.Enabled == true` 且绑定真实域名证书
- **THEN** Mihomo YAML 节点 MUST 包含 `name`（`nodeLabel(st, opts, "naive"+target.suffix)`）、`type: naive`、`server`、`port`、`username`、`password`、`udp: true`、`udp-over-tcp: true`、`udp-over-tcp-version: 2`
- **AND** 当 `Naive.QUIC == true` 时 `protocol` MUST 为 `"quic"`；当 `Naive.QUIC == false` 时 `protocol` MUST 为 `"https"`
- **AND** 当证书 `sni` 非空时 MUST 输出 `sni`
- **AND** 节点 MUST NOT 输出 `fingerprint` 或非标准布尔键 `quic`

#### Scenario: 双栈分离与过滤行为
- **WHEN** `OutputIPMode == "both"` 且同时具备 IPv4 与 IPv6 地址
- **THEN** Mihomo YAML MUST 同时输出 `-v4` 与 `-v6` 两个 `naive` 节点，并分别进入 `⚡ 自动选择 (IPv4)`、`⚡ 自动选择 (IPv6)`、`🔄 故障转移` 与 `🚀 节点选择`
- **WHEN** 指定 `ClientRenderOptions{Protocols: []string{"naive"}}`
- **THEN** 渲染结果 MUST 仅输出 `naive` 节点
- **WHEN** `st.Protocols.Naive.Enabled == false`
- **THEN** 渲染结果 MUST NOT 输出任何 `type: naive` 节点

### Requirement: 协议元数据、TUI 文案与文档同步更新
系统 SHALL 将 `NaiveProxy` 的客户端兼容边界统一更新为支持 `Clash/Mihomo`（内核 `>= 1.19.36`），严禁保留“Clash/Mihomo 不支持”的过时表述。

#### Scenario: CheckReadiness 与 TUI/文档表述一致
- **WHEN** 调用 `protocol.CheckReadiness(st, "naive")`
- **THEN** `ClientSupport` MUST 为 `["sing-box", "Clash/Mihomo", "NaiveProxy 客户端"]`
- **AND** `CompatNote` MUST 为 `"需真实域名证书（不支持自签）；Clash/Mihomo 需内核 >= 1.19.36"`
- **AND** TUI 协议引导弹窗、`docs/FEATURE_TREE.md` 与 `README.md` MUST 同步反映 `Clash/Mihomo (>= 1.19.36)` 支持边界

### Requirement: 真机 mihomo -t 可选校验闭环
测试套件 SHALL 提供可选的 `mihomo -t` 真机校验测试，在检测到 `MIHOMO_BIN` 或 `PATH` 中的 `mihomo` 时校验包含 `NaiveProxy`（`quic` 与 `https`）的全协议 Mihomo YAML，在无 `mihomo` 环境下跳过以保证离线 CI 稳定。

#### Scenario: 存在 mihomo 二进制时执行 -t 校验
- **WHEN** 运行 `go test ./internal/render -run TestLiveMihomoCheck` 且存在可执行 `mihomo`
- **THEN** 测试 MUST 对包含 `naive`（`quic` 与 `https`）的全协议 Mihomo 配置执行 `mihomo -d <tmp> -f <cfg> -t` 并断言退出码为 `0` 且无弃用或错误输出
