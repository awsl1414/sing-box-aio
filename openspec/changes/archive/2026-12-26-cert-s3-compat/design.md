# Design: cert-s3-compat

## 关键设计与权衡

### 1. S3 寻址风格：白名单公有云虚拟主机 + 默认 Path-Style

此前 `shouldUsePathStyle` 采用「IP / `localhost` 走路径风格，其余一律走虚拟主机风格」的策略。该策略对 AWS S3 / 阿里云 OSS 友好，但在真实自建对象存储场景（RustFS、MinIO、SeaweedFS、Garage）以及 Cloudflare R2 上会频繁踩坑：用户往往只配置了单一泛域名或固定域名（如 `https://rustfs.llz.asia`），并没有 `<bucket>.rustfs.llz.asia` 的 DNS 解析与通配符 TLS 证书。

改为「明确采用虚拟主机风格的公有云标准域名后缀白名单（`.amazonaws.com`、`.amazonaws.com.cn`、`.aliyuncs.com`、`.myqcloud.com`、`.myhuaweicloud.com`），其余全部默认 Path-Style」，并保留 `cfg.PathStyle == true` 强制覆盖语义：
- 对公有云标准域名保持零回归；
- 对自建域名、Cloudflare R2、IP、`localhost` 开箱即用；
- 去除尾点后再匹配后缀，避免 `s3.amazonaws.com.` 等规范化主机名误判。

### 2. Per-Cert `allow_insecure` 与 `path_style` 合并策略

`FetchOptions` 保留进程级覆盖开关（供单测与显式调用使用），同时在 `httpFetcher.Fetch` 与 `s3Fetcher.Fetch` 中按单张证书的持久化配置执行逻辑或合并：
- `allowInsecure := f.allowInsecure || req.Cert.Remote.AllowInsecure`
- `pathStyle := f.pathStyle || req.Cert.Remote.PathStyle`

这样 `ImportRemote` 与 `SyncOne`（含定时同步）无需改动签名即可自动复用每张证书自己的传输与寻址策略；且不会把某一张内网证书的 `allow_insecure` 泄漏到其他公网证书。

### 3. 根因错误透传与凭据安全

`headUnchanged` 与 `getObject` 的 `client.Do` 与 `io.ReadAll` 错误中直接附带 `: %v` 底层错误文本（同时仍通过 `app.SystemError(..., err)` 保留 unwrap 链路）。Go 标准库 `net/http` 的 `*url.Error` 仅包含方法、URL 与底层传输错误，不包含请求头中的 `Authorization` 或 S3 `SecretKey`。`enforceHTTPS` 拒绝明文 HTTP 时直接给出可操作的 `--allow-insecure` 指引与适用边界（Tailscale / WireGuard 等受信任内网）。

### 4. CLI 与 TUI 对等表单布局

- CLI：`cert import http|webdav|s3` 均注册 `--allow-insecure`，仅 `cert import s3` 注册 `--path-style`。
- TUI：`openCertImportRemoteForm()` 在「第 1 步 · 远端来源」中紧邻 `endpoint` 放置 `allowInsecure` 确认框（对 HTTP/WebDAV/S3 全部可见），在「S3 存储配置」中放置 `pathStyle` 确认框（仅对 S3 可见），全部复用 `newConfirmField` 与 `newFormGroup`。
