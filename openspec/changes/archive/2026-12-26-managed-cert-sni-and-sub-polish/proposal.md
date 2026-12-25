## Why

在 `oracle-x64-1` 全 6 协议与 S3 Let's Encrypt 通配符证书（`*.llz.asia`）真机实测中，发现 3 个直接影响客户端可用性与自动续期的真实缺陷：

1. **托管证书渲染丢失 SNI 且对公信 CA 证书错误钉扎叶子指纹**：`resolveClientCertInfo` 的 `managed` 分支硬编码返回空 SNI，并无条件输出 `certificate_public_key_sha256`（`sing-box`）与 `fingerprint` / `pinSHA256`（`Mihomo` / 分享 URI），导致使用通配符公信 CA 证书的节点既缺少正确的 TLS 校验域名，又在 90 天自动续期更换叶子证书后全员断网。
2. **`cert sync` 跳过时 `NotAfter` 退化为零值**：当 `SyncOne` 因 `etag_unchanged` 跳过下载时，未将已持久化的 `mc.NotAfter` 回填至结果结构，JSON 输出会出现 `"0001-01-01T00:00:00Z"`。
3. **`sub-server` 查询参数 `?format=` 与 CLI `--format` 别名不一致**：`/sub/<token>?format=sbox` 未识别查询参数并直接回落为 UA 协商（常落到 Base64），与 `sbaio sub show --format sbox` 行为割裂。

## What Changes

### 目标

- 扩展 `state.ManagedCert` 向后兼容字段 `domain` 与 `ca_issued`。
- 在 `internal/cert` 中新增自签判定（`IsSelfSigned`）、域名匹配校验（`VerifyCertDomain` / `cert_domain_mismatch`）、非通配符域名自动派生，并在 `ImportLocal` / `ImportRemote` / `SyncOne` 中维护 `Domain` 与 `CAIssued`，在同步新证书时保护已绑定域名不被误覆盖。
- 修复 `SyncOne` 在 `etag_unchanged` 跳过时回填 `NotAfter` 到期时间，消除零值时间输出。
- 修复 `internal/render/client_common.go` 的 `resolveClientCertInfo` 托管证书分支：按优先级推导 SNI（显式 `Domain` → 匹配 `PublicURL` 主机名 → 首个非通配符 SAN），并在公信 CA 签发且具备有效 SNI 时省略所有客户端指纹钉扎字段。
- 在 `Service`、`CLI` 与 `TUI` 三层对等支持导入时指定 `Domain`（`--domain`）及事后修改绑定域名（`sbaio cert set-domain <tag> <domain>` 与 TUI 证书操作菜单入口）。
- 在 `internal/subserver` 中对齐 `/sub/<token>?format=` 与 CLI `--format` 别名（`sbox` / `sing-box` / `singbox`、`mihomo` / `clash`、`uri`、`base64`，不区分大小写）。
- 补充全面的离线确定性单元测试，覆盖 `cert`、`render`、`subserver`、`cli` 与 `tui`。

### 非目标（Out of Scope）

- 不修改 `.rulesync/` 或生成目录内容。
- 不改变内置 `self_signed` 证书或自签托管证书的指纹钉扎安全策略。
- 不改变 `sing-box` 服务端渲染配置结构与 ACME/Origin CA 原生 `certificate_providers` 行为。
- 不执行真实外网连接、远端发布或 `git push`。
