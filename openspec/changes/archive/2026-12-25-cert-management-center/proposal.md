# Proposal: cert-management-center

## Why

`sing-box-aio` 需要面向 `sing-box >= 1.14` 的统一证书管理中心，在不引入 AWS SDK 等重型外部依赖的前提下，安全管理内置 ECDSA P-256 自签证书、原生 `certificate_providers`（`acme` / `cloudflare_origin_ca`）解析、本地 `reference`/`copy` 导入以及 `http` / `webdav` / `s3`（纯 Go S3 Signature V4）多源拉取与增量同步，并通过四重校验流水线与 14 天到期预警保障 Hysteria-2 等协议零中断运行。

## What Changes

- **新增 `internal/cert` 包（100% Go 标准库，零外部依赖）**：
  - `selfsign.go`：纯 Go `crypto/ecdsa`（P-256）生成自签 X.509 证书与私钥（默认 3650 天、含 SAN），原子落盘 `0644`/`0600` 并计算 `certificate_sha256` 与 `certificate_public_key_sha256`（小写 hex）。
  - `validate.go`：证书解析与合规体检（`tls.X509KeyPair` 严格匹配、拒绝对过期证书与早于现用有效证书的降级覆盖、拦截 Ed25519 用于 Hysteria-2）。
  - `s3_sigv4.go`：纯 Go AWS S3 Signature V4 请求签名（`GET`/`HEAD`，兼容虚拟主机样式与路径样式，支持 Cloudflare R2 / MinIO / AWS S3 / 阿里云 OSS / Backblaze B2）。
  - `fetcher.go`：统一 `Fetcher` 接口及 `local`（`copy`/`reference`）、`http`（默认强制 HTTPS、Basic/Bearer 鉴权、`ETag`/`If-None-Match`）、`webdav`（Basic Auth、HTTPS、ETag）与 `s3` 拉取器。
  - `manager.go`：统一证书管理编排器（`ResolveCertRef`、`InspectTag`、`ListStatus` 含默认 14 天到期预警、`ImportLocal`、`ImportRemote`、`SyncOne` / `SyncAll` 四重校验增量流水线、`IsBoundToHysteria2`、`BoundTargets`、`Bind`、`Remove` 引用保护）。
  - `cert_test.go`：表驱动单元测试与 `httptest.Server` 端到端模拟覆盖。

### 目标（Goals）

- 全部实现仅使用 Go 标准库与既有 `internal/state`、`internal/app`，不修改 `go.mod` / `go.sum`。
- 所有落盘操作遵循原子替换（同目录 `.tmp` → 锁定权限 `0644`/`0600` → `Sync` → `os.Rename`），拉取或校验失败保留现用证书不受损。
- 严格遵守 `sing-box >= 1.14` 证书规范，严禁 Ed25519 用于 Hysteria-2。

### 非目标（Out of Scope）

- 不修改 `cmd/`、`internal/cli/`、`internal/state/`、`internal/app/`、`internal/render/`、`internal/sys/` 或 `docs/`。
- 不在本变更中集成 `cert` CLI 子命令、systemd timer/cron 调度注册、Telegram 告警发送或 `sing-box reload` 执行（仅返回 `SyncResult` 与受影响的 `BoundTargets` 供上层编排）。
- 不修改 `SubServerConfig` 数据结构（`sub-server` 暂仅支持绑定 `self_signed`，受管证书 `cert_ref` 绑定留待后续集成变更扩展 `state.json`）。
- 不引入 `aws-sdk-go-v2` 等外部依赖，不执行 `make spec-archive`。
