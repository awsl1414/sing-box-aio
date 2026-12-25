# managed-cert-sni-and-sub-polish Specification

## Purpose

修复托管证书（含通配符公信 CA 证书）的域名 SNI 绑定与推导、公信 CA 零指纹钉扎策略、`cert sync` 跳过时的到期时间回填，以及 `sub-server` 查询参数 `?format=` 与 CLI 别名对齐，保证客户端全协议连通、90 天自动续期零中断及订阅接口行为一致。

## Requirements

### Requirement: Managed Certificate Domain SNI and CA Detection

系统 SHALL 在 `state.ManagedCert` 中维护向后兼容的 `domain` 与 `ca_issued` 字段，并在证书解析、导入与同步阶段自动判定证书是否由外部 CA 签发（非自签）及校验绑定域名匹配性。

#### Scenario: 自签判定区分自签证书与 CA 签发证书
- **WHEN** 调用 `ParseAndInspect` / `ParseAndInspectAt` 解析证书与私钥
- **THEN** `CertInfo.IsSelfSigned` SHALL 仅在 `bytes.Equal(leaf.RawIssuer, leaf.RawSubject)` 且 `leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil` 时为 `true`（兼容未设置 `KeyUsageCertSign` 的自签终端证书）
- **AND** 由独立 CA 签发的叶子证书（含通配符证书 `*.llz.asia`）SHALL 判定为 `IsSelfSigned == false`

#### Scenario: 导入通配符或单域名证书时校验并记录域名
- **WHEN** 调用 `ImportLocal` 或 `ImportRemote` 导入托管证书并显式传入非空 `Domain`
- **THEN** 系统 SHALL 使用 `leaf.VerifyHostname(domain)` 校验域名与证书 SAN 匹配（支持通配符证书匹配子域名）
- **AND** 若不匹配，SHALL 返回 `ValidationError("cert_domain_mismatch", ...)` 且不写入状态或磁盘
- **AND** 若未传入 `Domain`，系统 SHALL 自动提取 `leaf.DNSNames` 中首个不包含 `*` 的非通配符域名写入 `mc.Domain`（全部为通配符时留空）
- **AND** 导入成功时 SHALL 写入 `mc.CAIssued = !info.IsSelfSigned`

#### Scenario: 同步新证书时保护已绑定域名并回填到期时间
- **WHEN** `SyncOne` 因 `etag_unchanged` 跳过下载
- **THEN** 系统 SHALL 将已持久化的 `mc.NotAfter`（RFC3339 解析结果）回填至 `SyncResult.NotAfter`，严禁返回零值时间
- **WHEN** `SyncOne` 拉取到新证书且 `mc.Domain` 非空
- **THEN** 系统 SHALL 校验新证书仍覆盖 `mc.Domain`，若不匹配 SHALL 拒绝替换磁盘现有证书并记录 `last_error`
- **AND** 同步成功时 SHALL 更新 `mc.CAIssued = !info.IsSelfSigned`

### Requirement: Public CA Managed Certificates Omit Fingerprint Pinning

客户端渲染器在解析 `managed` 托管证书时 SHALL 正确推导 SNI，且对外部公信 CA 签发且具备有效 SNI 的托管证书 MUST NOT 输出任何叶子或公钥指纹钉扎字段。

#### Scenario: 公信 CA 托管证书全协议输出 SNI 且零钉扎
- **WHEN** 节点绑定 `CAIssued == true` 且具备有效域名 SNI 的托管证书（包括旧状态未落盘 `ca_issued` 但磁盘证书可读且非自签的场景）
- **THEN** `sing-box` 客户端配置中的 `Hysteria2`、`AnyTLS`、`TUIC-v5`、`NaiveProxy`、`VMess-WS`（TLS）、`VLESS-HTTPUpgrade+ECH` SHALL 输出正确 `server_name` 且 MUST NOT 输出 `certificate_public_key_sha256`
- **AND** `Mihomo` YAML 与分享 URI SHALL 输出正确 `sni` / `servername` 且 MUST NOT 输出 `fingerprint` / `pinSHA256`

#### Scenario: 通配符托管证书未显式填写 Domain 时安全派生 SNI
- **WHEN** 托管证书 `mc.Domain` 为空但 `mc.CertPath` 可读，且 `subscription.server.public_url` 的主机名（非 IP）通过 `leaf.VerifyHostname` 校验
- **THEN** `resolveClientCertInfo` SHALL 复用该主机名作为 SNI
- **AND** 否则 SHALL 回退至叶子证书首个非通配符 SAN

#### Scenario: 自签证书保留指纹钉扎
- **WHEN** 节点绑定内置 `self_signed` 证书或 `IsSelfSigned == true` 的托管证书（或未能推导出有效 SNI）
- **THEN** 系统 SHALL 保留原有的 `certificate_public_key_sha256` 与 `fingerprint` / `pinSHA256` 钉扎

### Requirement: CLI and TUI Parity for Managed Cert Domain

CLI 与 TUI SHALL 100% 对等支持导入时设置绑定域名 (SNI) 及事后修改托管证书绑定域名。

#### Scenario: CLI 支持 --domain 与 cert set-domain
- **WHEN** 用户执行 `sbaio cert import local|http|webdav|s3 <tag> --domain <domain>`
- **THEN** 系统 SHALL 将 `Domain` 透传给导入编排层执行校验与持久化
- **WHEN** 用户执行 `sbaio cert set-domain <tag> <domain>`
- **THEN** 系统 SHALL 校验托管证书存在性及 `VerifyHostname(domain)`，更新 `mc.Domain` 并触发 `Apply` 刷新订阅缓存
- **AND** 域名不匹配时 SHALL 返回校验失败退出码 `3`

#### Scenario: TUI 表单与操作菜单对等支持绑定域名
- **WHEN** 用户在 TUI 中打开本地或远端证书导入表单
- **THEN** 表单 SHALL 提供可选的绑定域名 (SNI) 输入框并透传 `Domain`
- **AND** 在证书中心操作菜单选中托管证书时 SHALL 提供「设置绑定域名 (SNI)」快捷项

### Requirement: Sub-Server Query Format Alias Alignment

`sub-server` 的 `/sub/<token>?format=...` 查询参数 SHALL 与 CLI `--format` 别名保持一致且不区分大小写。

#### Scenario: 显式 format 查询参数覆盖 User-Agent 协商
- **WHEN** 客户端请求 `/sub/<token>?format=sbox`、`sing-box`、`singbox`（含大小写变体）
- **THEN** 服务 SHALL 返回 `application/json; charset=utf-8` 的 `sing-box` JSON 配置
- **WHEN** 客户端请求 `?format=mihomo` 或 `clash`（含大小写变体）
- **THEN** 服务 SHALL 返回 `text/yaml; charset=utf-8` 的 `Mihomo` YAML 配置
- **WHEN** 客户端请求 `?format=uri`
- **THEN** 服务 SHALL 返回 `text/plain; charset=utf-8` 的分享 URI 文本
- **WHEN** 客户端请求 `?format=base64`
- **THEN** 服务 SHALL 返回 `text/plain; charset=utf-8` 的 Base64 订阅文本
