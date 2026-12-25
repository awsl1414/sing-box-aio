# Proposal: protocol-readiness-and-compat

## Why

在真机 Clash Verge / Mihomo 实测中暴露出两类影响开箱可用性与排障体验的核心问题：

1. **协议启用缺少前置边界与配置引导**：`vmess_ws`、`naive`、`vless_httpupgrade_ech` 三个依赖域名/TLS/证书的扩展协议在未配置任何前置条件的情况下即可一键启用，且底层静默回退内置自签证书或裸开明文 WebSocket，最终产出无法连接的死节点。
2. **默认配置与客户端兼容性缺陷**：
   - `Service.Init` 根据内核探测自动开启全局 `kTLS`（`kernel_tx`/`kernel_rx`），在 `sing-box 1.14.11` 中触发性能降级告警 `WARN enabling kTLS TX/RX will definitely reduce performance`，并导致 `anytls` 握手直接报 `ERROR initialize kernel TLS: tls: internal error: attempted to read record with pending application data` 超时；
   - `state.DefaultState()` 将 `hysteria2` 默认混淆设为 `gecko`，但 Clash Verge / Mihomo / Shadowrocket 均不支持 `gecko`，且 `client_mihomo.go` 仍向 Mihomo YAML 输出无效的 `obfs: gecko`，导致开箱即超时；
   - `tuic-v5-in` 服务端 `auth_timeout: "3s"` 在跨境高延迟/丢包 UDP 链路上频繁报 `authentication timeout`。

## What Changes

1. **实测连通性缺陷根因修复**：
   - `Service.Init` 仅在显式传入 `opts.EnableKTLS != nil && *opts.EnableKTLS` 且宿主机支持时开启 `st.Server.KTLSEnabled`，默认保持 `false`。
   - `internal/protocol/protocols.go` 中即使全局开启 `KTLSEnabled`，也绝不对 `anytls` 与 `vless_httpupgrade_ech` 输出 `kernel_tx`/`kernel_rx`。
   - `state.DefaultState()` 将 `Hysteria2.Obfs.Type` 默认值改为空 `""`（无混淆，全客户端通用），保留预生成随机混淆密码以供按需切换。
   - `internal/render/client_mihomo.go` 在 `Hysteria2.Obfs.Type == "gecko"` 时跳过该不兼容节点，严禁输出无效 `obfs: gecko`（`sing-box` 订阅仍正常保留 `gecko`）；同时核查 `vless_httpupgrade_ech` 仅向 Mihomo 输出合法 HTTPUpgrade TLS 字段。
   - `tuic-v5-in` 的 `auth_timeout` 从 `"3s"` 提升为 `"10s"`（保持 `heartbeat: "10s"`）。
2. **统一协议就绪度模型与启用边界**：
   - 新增 `internal/protocol/readiness.go`，提供单一事实源 `ReadinessStatus`、`ReadinessCheck`、`ReadinessReport` 与 `CheckReadiness(st, name)`。
   - 明确 5 个开箱即用协议（`vless_reality`、`hysteria2`、`anytls`、`tuic_v5`、`shadowtls_ss2022`）与 3 个必须先配置后启用的协议（`naive`、`vmess_ws`、`vless_httpupgrade_ech`）的校验边界与客户端兼容说明。
   - 在 `internal/protocol/protocols.go` 的 `BuildServerInbounds` 中禁止 `naive`（拒空与 `self_signed`）、`vless_httpupgrade_ech`（拒空证书）与 `vmess_ws`（启用 TLS 时拒空证书）静默回退内置自签证书。
3. **服务层与 CLI 层闭环**：
   - 新增 `*ProtocolReadinessError` 包装 `protocol.ReadinessReport`；`ProtoEnableWithOptions` / `ProtoEnable` 在写入 `Enabled = true` 前强制执行 `protocol.CheckReadiness`，未就绪时返回 `protocol_not_ready`（`ExitValidation = 3`）且不修改状态。
   - 扩展 `ProtocolSummary` 携带 `Ready`、`ReadinessStatus`、`NeedsDomainCert`、`MissingItems`、`ClientSupport`、`CompatNote` 与 `Checks`。
   - `ProtoSetExtendedOptions` 增加 `Enable bool`，CLI `sbaio proto set <name>` 增加 `--enable` 标志，支持一步完成配置与启用。
   - `sbaio proto list` 展示 `已启用` / `可启用` / `待配置` 三态；`sbaio proto enable` 在未就绪时输出清晰中文缺失项清单与可直接复制执行的配置命令。
4. **TUI 层三态展示与一站式「配置并启用」引导**：
   - 协议列表区分绿色 `已启用`、灰色 `可启用`、黄色 `待配置` 徽章。
   - 右侧协议详情增加「启用条件」（`✓`/`✗`）清单与「客户端兼容」说明。
   - 对 `待配置` 协议触发启用时：`naive` 且无真实域名证书时弹引导菜单跳转证书中心；其余情形（`vmess_ws`、`vless_httpupgrade_ech`、已有真实域名证书的 `naive`）弹出带已有证书下拉选择的「配置并启用」引导表单。
   - 更新 `Hysteria2` 表单混淆说明文案与 `internal/tui/help.go` 协议页帮助文案。

## Non-Goals

- 不改变 `sing-box >= 1.14` 零弃用 schema 约定。
- 不修改 `rulesync` 生成目录或 `.rulesync/` 源配置。
- 不改动未涉及的订阅推送、分流规则与内核升级流程。
