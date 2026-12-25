# Proposal: cert-s3-compat

## Why

真机实测 `sbaio cert import s3` 对接自建 RustFS（公网 `https://rustfs.llz.asia` 与 Tailscale 内网 `http://100.113.199.8:9000`）时暴露出 3 个真实阻断问题：

1. **S3 寻址风格默认错误**：当前 `shouldUsePathStyle` 仅对 IP 与 `localhost` 启用路径风格（`/<bucket>/<key>`），导致自建 RustFS / MinIO / SeaweedFS / Garage 自定义域名与 Cloudflare R2 被错误拼接为 `<bucket>.<host>`，引发 DNS 解析或 TLS 证书不匹配失败。
2. **缺乏内网明文 HTTP 显式开关与持久化**：`httpFetcher` 与 `s3Fetcher` 仅读取进程级 `FetchOptions.AllowInsecure`（及 `S3PathStyle`），CLI 与 TUI 均未向用户暴露可持久化的 `allow_insecure` 与 `path_style` 配置项，导致在 Tailscale / WireGuard 等已加密内网通过明文 HTTP 拉取时无路可走，也无法在后续 `cert sync` 与定时同步任务中自动复用。
3. **远端拉取错误信息吞掉底层根因**：`headUnchanged` 与 `getObject` 返回的 `app.SystemError` 文案未包含底层错误 `%v`，`enforceHTTPS` 拒绝明文 HTTP 时也未提示 `--allow-insecure` 恢复路径，用户难以定位 DNS、TLS、连接超时或协议拒绝的真实原因。

## What Changes

- **状态模型向后兼容扩展**（`internal/state/model.go`）：
  - 在 `state.ManagedCertRemote` 新增可选字段 `PathStyle bool`（`json:"path_style,omitempty"`）与 `AllowInsecure bool`（`json:"allow_insecure,omitempty"`）。
- **S3 路径风格智能默认与显式覆盖**（`internal/cert/s3_sigv4.go`）：
  - 调整 `shouldUsePathStyle(host string)`：仅 AWS S3 / 阿里云 OSS / 腾讯云 COS / 华为云 OBS 等明确采用虚拟主机风格的公有云标准域名后缀（`.amazonaws.com`、`.amazonaws.com.cn`、`.aliyuncs.com`、`.myqcloud.com`、`.myhuaweicloud.com`）默认使用虚拟主机风格；
  - IP、`localhost`、Cloudflare R2（`.r2.cloudflarestorage.com`）以及自建 RustFS / MinIO / SeaweedFS / Garage 等自定义域名默认采用路径风格（`/<bucket>/<key>`）；
  - 当 `S3Config.PathStyle` 为 `true` 时，即使公有云标准域名也强制采用路径风格。
- **远端拉取器持久化参数生效与根因错误信息**（`internal/cert/fetcher.go`）：
  - `httpFetcher.Fetch` 与 `s3Fetcher.Fetch` 按单次请求生效合并 `f.allowInsecure || req.Cert.Remote.AllowInsecure`（`s3Fetcher` 同时合并 `f.pathStyle || req.Cert.Remote.PathStyle`），确保持久化至 `state.json` 后 `sbaio cert sync` 与定时同步任务自动复用；
  - `headUnchanged`、`getObject` 在错误消息中保留底层错误原因（`%v`），确保不泄露 `SecretKey` 或 `Authorization` 头；
  - `enforceHTTPS` 拒绝明文 HTTP 时明确提示在 Tailscale / WireGuard 等受信任内网可显式开启 `--allow-insecure`。
- **CLI 与 TUI 100% 对等暴露**（`internal/cli/cert.go`、`internal/tui/view_certs.go`）：
  - CLI `cert import http|webdav|s3` 统一新增 `--allow-insecure`（默认 `false`）；`cert import s3` 新增 `--path-style`（默认 `false`）；
  - TUI `openCertImportRemoteForm()` 通过 `newConfirmField` 新增「允许内网明文 HTTP 传输？（仅限 Tailscale/WireGuard 内网）」与「S3 强制路径风格 (Path-Style)」，默认均为 `false`。
- **离线确定性单测与回归验证**（`internal/cert/cert_test.go`、`internal/cli/`、`internal/tui/`）：
  - 覆盖公有云/R2/自定义域名/IP 默认寻址与显式覆盖、`AllowInsecure` 放行与默认拒绝提示、`sync` 持久化复用、拉取根因透传且不泄露凭据、CLI flag 解析与 TUI 表单渲染。

### Non-Goals

- 不改变默认强制 HTTPS 的安全基线（未显式开启 `allow_insecure` 时仍拒绝明文 HTTP）。
- 不修改现有 `cert_management` 主规格中与本变更无关的签发、指纹或删除保护逻辑。
- 不执行归档（`make spec-archive`）与 `git push`。
