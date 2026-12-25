# Design: protocol-readiness-and-compat

## 1. 架构与单一事实源

新增 `internal/protocol/readiness.go` 作为全部 8 大入站协议启用条件与客户端兼容性说明的单一事实源：

- `ReadinessStatus`: `ready` / `needs_config`。
- `CheckReadiness(st *state.State, name string) ReadinessReport` 同时供 `service.ProtoEnableWithOptions`、`service.ProtoSetExtended`、`service.ProtoList`、CLI 与 TUI 复用，避免各层重复编写校验分支。
- 证书引用存在性与算法合规性在 `readiness.go` 内通过标准库 `encoding/pem`、`crypto/x509`、`crypto/ed25519` 完成检查，不引入 `internal/protocol -> internal/cert` 的跨层耦合。

## 2. 实测连通性缺陷修复设计

1. **kTLS 默认关闭与协议级禁用**：
   - `Service.Init` 仅当 `opts.EnableKTLS != nil && *opts.EnableKTLS && hostInfo.KTLSSupported` 时开启 `st.Server.KTLSEnabled`；否则保持 `false`。
   - `anytlsDescriptor` 与 `vlessHTTPUpgradeECHDescriptor` 在调用 `buildTLSBlock` 时固定传入 `ktls = false`，避免在全局显式开启 kTLS 时触发 sing-box 1.14 官方性能降级告警与 `anytls` 握手 `attempted to read record with pending application data` 错误。
2. **Hysteria2 默认无混淆与 Mihomo 过滤**：
   - `state.DefaultState()` 将 `Hysteria2.Obfs.Type` 设为 `""`（无混淆），保留随机生成的 `Obfs.Password` 以便用户在表单/CLI 中直接切换 `salamander` 或 `gecko` 而无需额外填密码。
   - `render.buildMihomoProxies` 在 `cfg.Obfs.Type == "gecko"` 时直接跳过 Hysteria2 节点，不输出 Mihomo 不支持的 `obfs: gecko`；`render.RenderClientSingBox` 继续完整输出 `gecko` 及其包长参数。
   - `render.buildMihomoProxies` 对 `vless_httpupgrade_ech` 仅输出合法 HTTPUpgrade TLS 字段（不输出无效 `ech` 字段）。
3. **TUIC-v5 认证超时**：
   - `tuic-v5-in`（及额外端口入站）`auth_timeout` 由 `"3s"` 提升为 `"10s"`，`heartbeat` 维持 `"10s"`。

## 3. 协议启用边界与禁止静默回退

| 协议 | 分组 | 是否必须先配置 | 核心启用前置条件 |
| --- | --- | --- | --- |
| `vless_reality` | 开箱即用 | 否 | 端口合法、UUID/SNI/密钥对非空 |
| `hysteria2` | 开箱即用 | 否 | 端口合法、密码非空、混淆配置合法、引用证书存在且非 Ed25519 |
| `anytls` | 开箱即用 | 否 | 端口合法、密码非空、引用证书存在且非 Ed25519 |
| `tuic_v5` | 开箱即用 | 否 | 端口合法、UUID/密码非空、引用证书存在且非 Ed25519 |
| `shadowtls_ss2022` | 开箱即用 | 否 | 端口合法、SNI/ShadowTLS 密码非空、SS2022 密钥合法 |
| `naive` | 待配置 | 是（强依赖真实域名证书） | 端口合法、用户名/密码非空、`cert_ref` 非空且非 `self_signed` 且真实存在于 `providers`/`managed` |
| `vmess_ws` | 待配置 | 是 | 端口合法、UUID/路径合法；满足「CDN 路径（`cdn_host` 非空；若 `tls=true` 则需有效 `cert_ref`）」或「直连 TLS 路径（`tls=true` 且显式绑定有效 `cert_ref`）」 |
| `vless_httpupgrade_ech` | 待配置 | 是 | 端口合法、UUID/路径合法、显式绑定有效 `cert_ref`（严禁空值回退自签） |

同时在 `BuildServerInbounds` 中收紧：
- `naive`：`cert_ref` 为空或为 `self_signed` 时直接返回 `ValidationError`。
- `vless_httpupgrade_ech`：`cert_ref` 为空时直接返回 `ValidationError`。
- `vmess_ws`：`tls == true` 且 `cert_ref` 为空时直接返回 `ValidationError`。

## 4. 服务层、CLI 与 TUI 交互闭环

- 服务层 `ProtocolReadinessError` 通过 `app.ValidationError("protocol_not_ready", msg, &ProtocolReadinessError{Report: report})` 包装，CLI 通过 `errors.As` 渲染中文缺失项清单与 `CLIGuide` 可复制命令；`--json` 输出标准错误信封。
- `ProtoSetExtended` 新增 `Enable bool`：先应用待修改字段至内存态 `st`（必要时自动生成 ECH 密钥对），若 `Enable == true` 则先校验就绪度再检查端口冲突并置 `Enabled = true`，最后单次原子 `Apply`；任一校验失败均不落盘。
- TUI 协议列表使用统一徽章原语区分 `已启用`（绿）、`可启用`（灰）、`待配置`（黄）。
- TUI 对 `待配置` 协议触发启用时：
  - `naive` 且当前无任何 `providers`/`managed` 真实域名证书：弹出菜单提供「前往『3 证书中心』配置 ACME 或导入域名证书」与「暂不启用」。
  - 其他情形（`vmess_ws`、`vless_httpupgrade_ech`、已有真实域名证书的 `naive`）：直接弹出「配置并启用 · <协议名>」表单，`CertRef` 使用已有证书下拉选项，提交后调用 `ProtoSetExtended(..., Enable: true)`。
