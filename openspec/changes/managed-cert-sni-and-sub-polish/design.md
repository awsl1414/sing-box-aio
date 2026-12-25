## 技术设计

### 1. 状态模型（`internal/state/model.go`）
在 `ManagedCert` 中新增两个 `omitempty` 字段，保持旧版 `state.json` 完全向后兼容：
- `Domain string`（`json:"domain,omitempty"`）
- `CAIssued bool`（`json:"ca_issued,omitempty"`）

### 2. 证书校验与管理（`internal/cert/validate.go`、`internal/cert/manager.go`）
- 新增 `IsSelfSignedCert(leaf *x509.Certificate) bool`：检查 `bytes.Equal(leaf.RawIssuer, leaf.RawSubject) && leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil`（避免未设置 `KeyUsageCertSign` 的自签终端证书被误判为外部 CA）。
- 新增 `ParseLeafCertFile(certPath string) (*x509.Certificate, error)` 与 `InspectCertFile(certPath string) (*CertInfo, error)`，供渲染层与 `CertSetDomain` 复用，避免重复 PEM 解析逻辑。
- 新增 `VerifyCertDomain(leaf *x509.Certificate, domain string) error`、`VerifyCertPEMDomain(certPEM []byte, domain string) error` 与 `FirstNonWildcardDNSName(dnsNames []string) string`。
- `ImportLocalOptions` / `ImportRemoteOptions` 增加 `Domain string`。导入时若显式提供则强制校验（不匹配报 `cert_domain_mismatch`）；未提供则取首个非通配符 SAN。同步时若 `mc.Domain` 非空，在原子写盘前校验新证书仍覆盖 `mc.Domain`。
- `SyncOne` 在 `etag_unchanged` 跳过路径中解析 `entry.NotAfter`（RFC3339）回填至 `res.NotAfter`，消除零值输出。

### 3. 客户端渲染（`internal/render/client_common.go`）
`resolveClientCertInfo(st, certRef)` 的 `managed` 分支按以下顺序工作：
1. 读取 `sni := strings.TrimSpace(m.Domain)` 与 `isCA := m.CAIssued`。
2. 若 `sni == ""` 或 `!isCA`，且 `m.CertPath` 可读，则调用 `cert.ParseLeafCertFile(m.CertPath)` 一次完成：
   - 当 `!isCA` 时按 `!cert.IsSelfSignedCert(leaf)` 现场补判，兼容旧版未落盘 `ca_issued` 的状态；
   - 当 `sni == ""` 时优先解析 `st.Subscription.Server.PublicURL` 的主机名（排除 IP 字面量）并用 `leaf.VerifyHostname` 验证，未命中时取 `cert.FirstNonWildcardDNSName(leaf.DNSNames)`。
3. 若 `isCA && sni != ""`，返回 `(sni, "", "")`，让所有协议自然省略 `certificate_public_key_sha256`、`fingerprint` 与 `pinSHA256`。
4. 否则返回 `(sni, normalizeSHA256Hex(m.SHA256), resolvePubKeySHA256Pin(m.PubKeySHA256, m.CertPath))`，保证自签证书安全钉扎不变。

### 4. Service、CLI、TUI 对等与安全边界
- `Service.CertSetDomain(ctx, tag, domain)` 校验托管证书存在性、`VerifyHostname(domain)`，同步刷新 `mc.Domain` 与 `mc.CAIssued`，并调用 `s.Apply(ctx, st)` 使配置与订阅缓存原子生效。不扩展 `CertManager` 接口，避免影响外部 mock。
- CLI 为 `cert import local|http|webdav|s3` 注册 `--domain`；新增 `sbaio cert set-domain <tag> <domain>` 子命令（默认系统写权限级别，与 `cert bind` 一致，支持 `--json`）。
- TUI 为 `openCertImportLocalForm`、`openCertImportRemoteForm` 新增绑定域名输入框（保持现有字段鼠标热区索引兼容）；`openCertActionMenu` 对托管证书增加「设置绑定域名 (SNI)」快捷项。

### 5. `sub-server` 查询参数别名（`internal/subserver/server.go`）
在 `handleSub` 处理 `/sub/<token>`（无显式文件名后缀）时优先读取 `?format=`，通过 `normalizeQueryFormat` 将 `sbox`/`sing-box`/`singbox` → `singbox`、`mihomo`/`clash` → `mihomo`、`uri` → `links`、`base64` → `base64`（不区分大小写）；仅在缺失或未知时回落至 User-Agent 协商。
