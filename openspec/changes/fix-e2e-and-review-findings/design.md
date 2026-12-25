# Design: fix-e2e-and-review-findings

## 关键决策与权衡

1. **双指纹保留**：
   - `SHA256` 继续保留叶子证书 DER 的小写十六进制 SHA-256，供 Mihomo `fingerprint`、URI `pinSHA256` 与同步幂等比较使用。
   - `PubKeySHA256` 统一改为叶子证书 SPKI DER 的标准 Base64 SHA-256（44 字符，解码后 32 字节），直接对应 `sing-box 1.14+` `certificate_public_key_sha256`。
   - 客户端 `sing-box` 渲染时若状态缺少 `PubKeySHA256` 但存在 `cert_path`，调用 `cert.PubKeySHA256Base64FromFile` 现场派生；两者均不可用时省略字段，绝不回退输出非法的 `certificate_sha256` 或 hex 值。

2. **Hysteria-2 端口范围双格式规范化**：
   - `sing-box 1.14+` Hysteria-2 出站的 `server_ports` 实机仅接受冒号范围（如 `"20000:30000"`），因此在 `client_common.go` 新增 `normalizeHopPortsColon` 专供 `client_singbox.go`。
   - Mihomo `ports` 与 `hysteria2://` URI `mport=` 继续复用 `normalizeHopPortsDash`（如 `"20000-30000"`）。

3. **ECH 安全边界**：
   - 默认状态中 `vless_httpupgrade_ech.ech_enabled` 置为 `false`，避免用户仅启用协议而未配置密钥时产出必挂配置。
   - 缺失密钥检查放在 `render.RenderServerConfig` 而非 `protocol.Descriptor.Validate`，确保通过 `ServerRenderOptions.ECHKeyPath` / `ECHKeys` 注入密钥的合法调用不会被误拒。
   - `parseECHKeyLines` 对含 `-----BEGIN ` 的 PEM 内容保留完整 PEM 块（避免拆行破坏 PEM 结构），对非 PEM 多行文本按行拆分并剔除空行。

4. **WARP 标签与外部出口边界**：
   - `DefaultWARPEndpointTag` 统一为 `"warp"`，与 `routing.OutboundWARP` 精确一致，消除规则引用悬空。
   - `state.Validate`、`routing.AddExternalOutbound` 与 `render.buildOutbounds` 三层统一拦截 `wireguard` 与 `dns` 外部出口，仅放行 `socks`/`http`（`state.Validate` 仍容忍历史空 `type` 仅用于最宽松边界，或直接拒绝非空非法类型）。

5. **向后兼容**：
   - `state` 新增字段全部带 `omitempty`，不破坏既有 `state.json` 读取。
   - `cert.Manager.BoundTargets` 签名与语义保持不变，新增 `EnabledBoundTargets` 与 `CertStatus.EnabledTargets` 供上层按需消费，避免破坏 `service`/`cli`/`tui` 编译。
