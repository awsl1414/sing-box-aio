# Design: cert-management-center

## 架构与模块划分

`internal/cert` 仅依赖 Go 标准库、`internal/state` 与 `internal/app`，零第三方依赖，包含 5 个职责清晰的实现文件与 1 个综合测试文件：

1. `selfsign.go`
   - 纯 Go `ecdsa.GenerateKey(elliptic.P256(), rand.Reader)` 生成 PKCS#8 私钥与 X.509 自签证书（默认有效期 3650 天，SNI 写入 SAN `DNSNames`，IP 字面量写入 `IPAddresses`）。
   - 指纹约定：
     - `CertSHA256`（对应 sing-box `certificate_sha256`）：叶子证书 DER 字节（`leaf.Raw`）的 SHA-256 小写十六进制字符串（64 位无冒号）。
     - `PubKeySHA256`（对应 sing-box `certificate_public_key_sha256`）：叶子证书 SPKI DER 字节（`leaf.RawSubjectPublicKeyInfo`）的 SHA-256 小写十六进制字符串（64 位无冒号）。
   - 原子落盘：`writeCertPairAtomic` 先在同一目录创建临时文件并写入/锁定权限（证书 `0644`、私钥 `0600`）与 `Sync()`，若证书与私钥位于不同目录，私钥目录采用 `0700`，共享证书目录采用 `0755`（避免非 root 运行的 `sing-box` 进程无法穿越读取 `0644` 证书文件）；全部落盘成功后依次 `os.Rename`，若第二次 `Rename` 失败则自动恢复首个文件的备份内容。

2. `validate.go`
   - `ParseAndInspect(certPEM, keyPEM)`（及支持确定性时钟的 `ParseAndInspectAt`）：循环解析 PEM 证书链并调用 `tls.X509KeyPair` 校验公私钥严格匹配；提取算法标识（`ECDSA-P256` / `ECDSA-P384` / `RSA-2048` / `Ed25519` 等）与剩余天数（`math.Floor(notAfter.Sub(now).Hours() / 24)`）。
   - `ValidateCert` 顺序校验：拒绝已过期（`NotAfter <= now`）、拒绝降级覆盖（`!Force && existingNotAfter > now && newNotAfter < existingNotAfter`）、拒绝 `ForbidEd25519` 场景下的 `Ed25519` 公钥。

3. `s3_sigv4.go`
   - 纯 Go 实现 AWS S3 Signature V4（`GET` / `HEAD`），严格遵循 RFC 3986 路径编码、规范查询参数排序、规范请求头与 `AWS4-HMAC-SHA256` 派生签名密钥。
   - 自动识别 IP / `localhost` 端点回退到路径样式（`/<bucket>/<key>`），其余域名默认虚拟主机样式（`<bucket>.<host>/<key>`），亦支持显式 `PathStyle: true`，兼容 Cloudflare R2、AWS S3、MinIO、阿里云 OSS 与 Backblaze B2。
   - 空区域默认使用 `us-east-1`；`If-None-Match` 在调用 `SignS3Request` 前设置时一并参与签名。

4. `fetcher.go`
   - 统一 `Fetcher` 接口覆盖 `local`、`http`、`webdav`、`s3`。
   - `http` / `webdav` 默认强制 `https://`，仅在显式开启 `AllowInsecure`（测试用途）时放行 `http://`；`http` 根据 `AccessKey`/`SecretKey` 组合自动支持 Basic 或 Bearer 鉴权，`webdav` 使用 Basic 鉴权。
   - 增量判断：双文件 ETag 采用 `certETag|keyETag` 编码存放在 `state.ManagedCert.ETag` 中；`HEAD` 探测遇 `405`/`501` 自动回退 `GET` + `If-None-Match`；若仅单个文件变化而另一个返回 `304`，自动补发无条件 `GET` 获取完整配对以执行 `tls.X509KeyPair` 严格匹配校验。

5. `manager.go`
   - `ResolveCertRef` 统一解析 `self_signed`、原生 `provider`、`managed` 三类引用。
   - `SyncOne` / `SyncAll` 执行四重校验流水线：增量判断（`ETag` / `SHA256` 跳过）→ 解析与合规体检 → 原子落盘（`reference` 模式仅更新元数据不改外部文件）→ 更新 `state.Certificates.Managed` 状态并返回含 `BoundTargets` 与 `NeedsReload` 的 `SyncResult`。任何阶段失败均保留现用证书文件原样，仅记录 `last_error`。
   - `local` `copy` 模式在 `ImportLocal` 时将源绝对路径记录于 `ManagedCert.Remote.CertKey` / `KeyKey`（无敏感凭据），使后续 `SyncOne` 无需改动 `state.json` schema 即可检测外部续期并增量拷贝。
   - `BoundTargets` / `IsBoundToHysteria2` / `Bind` / `Remove` 防止误删启用中协议或 `sub-server` 正在使用的证书，并在 `Bind` 与 `SyncOne` 入口双重拦截 Hysteria-2 绑定 Ed25519。

## 关键约束与后续集成点

- 受限于当前任务可写边界，`internal/state/model.go` 中的 `SubServerConfig` 暂未包含 `cert_ref` 字段；因此 `Bind(st, "sub-server", tag)` 当前仅支持绑定 `"self_signed"`，其余标签返回清晰的 `cert_sub_server_ref_unsupported` 错误。后续在 CLI / `sub-server` 集成批次中可在 `SubServerConfig` 增补 `CertRef` 字段并放开绑定。
- 本包不直接执行 `sing-box check`、服务 reload 或 Telegram 推送，而是通过 `SyncResult.Changed`、`SyncResult.NeedsReload`、`SyncResult.BoundTargets`、`SyncResult.Err` 与上层编排器解耦。
