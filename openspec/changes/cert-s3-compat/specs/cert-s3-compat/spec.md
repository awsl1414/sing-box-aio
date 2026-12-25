# cert-s3-compat Specification

## Purpose

修复 `sing-box-aio` 远端证书导入（尤其是自建 S3 兼容存储如 RustFS / MinIO 与 Cloudflare R2）在寻址风格默认值、受信任内网明文 HTTP 显式开关持久化、以及远端拉取失败根因错误提示三方面的兼容性与排障闭环缺陷，并保持 CLI 与 TUI 100% 对等。

## ADDED Requirements

### Requirement: 向后兼容的远端证书寻址与明文传输持久化字段
`state.ManagedCertRemote` SHALL 新增两个可选布尔字段：`PathStyle`（JSON 键 `path_style,omitempty`）与 `AllowInsecure`（JSON 键 `allow_insecure,omitempty`）。旧版未包含这两个字段的 `state.json` 反序列化时 SHALL 默认视为 `false`，保持向后兼容与安全默认。

#### Scenario: 旧版 state.json 读取保持默认安全值
- **WHEN** 读取不包含 `path_style` 与 `allow_insecure` 字段的历史 `state.json`
- **THEN** 对应 `ManagedCertRemote.PathStyle` 与 `ManagedCertRemote.AllowInsecure` SHALL 均为 `false`，且序列化时不输出冗余的 `false` 字段。

### Requirement: S3 Path-Style 智能默认与显式强制覆盖
`BuildS3ObjectURL` 与 `shouldUsePathStyle` SHALL 对自建 S3 域名、Cloudflare R2、IP 与 `localhost` 默认采用路径风格（`/<bucket>/<key>`），仅对 AWS S3、阿里云 OSS、腾讯云 COS、华为云 OBS 的标准公有云域名后缀（`.amazonaws.com`、`.amazonaws.com.cn`、`.aliyuncs.com`、`.myqcloud.com`、`.myhuaweicloud.com`）默认采用虚拟主机风格（`<bucket>.<host>/<key>`）；当 `S3Config.PathStyle` 为 `true` 时，SHALL 无条件使用路径风格。

#### Scenario: 自定义域名与 Cloudflare R2 默认使用路径风格
- **WHEN** 未设置 `PathStyle` 且 endpoint 为 `https://rustfs.llz.asia` 或 `https://acc.r2.cloudflarestorage.com`
- **THEN** `BuildS3ObjectURL` SHALL 返回 `/<bucket>/<key>` 形式的路径风格 URL。

#### Scenario: 公有云标准域名默认使用虚拟主机风格且可显式覆盖
- **WHEN** endpoint 为 `https://s3.us-east-1.amazonaws.com`、`https://s3.cn-north-1.amazonaws.com.cn`、`https://oss-cn-hangzhou.aliyuncs.com`、`https://cos.ap-guangzhou.myqcloud.com` 或 `https://obs.cn-north-4.myhuaweicloud.com`
- **THEN** `PathStyle: false` 时 SHALL 返回 `<bucket>.<host>/<key>` 虚拟主机风格 URL；`PathStyle: true` 时 SHALL 强制返回 `<host>/<bucket>/<key>` 路径风格 URL。

### Requirement: 持久化 allow_insecure 与 path_style 在导入与同步阶段一致生效
`httpFetcher.Fetch` SHALL 以 `f.allowInsecure || req.Cert.Remote.AllowInsecure` 决定是否放行明文 HTTP；`s3Fetcher.Fetch` SHALL 同时以 `f.allowInsecure || req.Cert.Remote.AllowInsecure` 与 `f.pathStyle || req.Cert.Remote.PathStyle` 决定单次请求行为，使 `sbaio cert import` 持久化至 `state.json` 后，后续 `sbaio cert sync` 与定时同步任务自动复用该配置。

#### Scenario: 显式允许明文 HTTP 后导入与增量同步均可持续工作
- **WHEN** `ManagedCertRemote.AllowInsecure` 为 `true` 且 endpoint 为受信任内网明文 HTTP 地址（如 `http://100.113.199.8:9000`）
- **THEN** 即使 `FetchOptions.AllowInsecure` 为 `false`，`ImportRemote` 与后续 `SyncOne` SHALL 均能成功拉取并跳过未变更对象。

#### Scenario: 默认禁止明文 HTTP 并给出可操作提示
- **WHEN** `AllowInsecure` 均为 `false` 且远端 URL 为 `http://`
- **THEN** fetcher SHALL 返回错误码 `cert_insecure_scheme`，且错误消息包含 `--allow-insecure` 提示说明仅限 Tailscale / WireGuard 等受信任内网使用。

### Requirement: 远端拉取失败保留底层根因且不泄露敏感凭据
`headUnchanged`、`getObject` 在网络请求失败或读取响应体失败时，SHALL 将底层错误原因包含在返回的 `app.AppError.Message` 中，同时保留原始错误包装（`%w` / `Err`），且不得在错误消息中泄露 `SecretKey` 或 `Authorization` 请求头。

#### Scenario: 网络失败错误消息包含底层原因且隐藏凭据
- **WHEN** 远端 `HEAD`、`GET` 请求或响应体读取返回底层错误
- **THEN** 返回的 `app.AppError.Message` SHALL 包含该底层错误文本，且不包含请求的 `SecretKey` 与 `Authorization` 值。

### Requirement: CLI 与 TUI 对等暴露 allow-insecure 与 path-style
CLI 与 TUI SHALL 100% 对等暴露 `allow_insecure` 与 `path_style` 开关并写入 `state.ManagedCertRemote`，默认均为 `false`。

#### Scenario: CLI flags 完整暴露并透传至状态模型
- **WHEN** 用户执行 `cert import http|webdav|s3`
- **THEN** 三个子命令 SHALL 均支持 `--allow-insecure`（默认 `false`），`cert import s3` SHALL 额外支持 `--path-style`（默认 `false`），并写入 `state.ManagedCertRemote`。

#### Scenario: TUI 远端证书导入表单对等暴露确认开关
- **WHEN** 打开 TUI 远端证书导入表单（`openCertImportRemoteForm`）
- **THEN** 表单 SHALL 通过 `newConfirmField` 与 `newFormGroup` 提供默认关闭的「允许内网明文 HTTP 传输？（仅限 Tailscale/WireGuard 内网）」与「S3 强制路径风格 (Path-Style)」选项，并透传至 `state.ManagedCertRemote`。
