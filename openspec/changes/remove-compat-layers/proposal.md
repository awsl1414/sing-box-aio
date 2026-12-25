## Why

根据 `AGENTS.md` 新增的工程硬约束——「禁止写兼容代码，问题必须根本性解决」，仓库中仍残留 5 类历史兼容层、双轨字段与静默兜底分支：

1. **渲染层读盘兜底与借用 `sub-server` 域名**：`resolveClientCertInfo` 与 `resolvePubKeySHA256Pin` 在订阅渲染期访问磁盘证书、重算自签状态并从 `Subscription.Server.PublicURL` 猜测 SNI，违背 `state.json` 单向纯渲染原则，也掩盖了通配符证书导入期未绑定域名的问题。
2. **证书拉取器双轨开关**：`FetchOptions` 与 `cert.Manager` 上的 `AllowInsecure`、`S3PathStyle` 与 `state.ManagedCertRemote` 中的同名字段叠加，导致单次行为来源不唯一。
3. **旧单数字段 `CDNAddress` 残留**：`VMessWSConfig`、`VLESSHTTPUpgradeECHEntry`、`CloudflaredConfig` 同时存在 `CDNAddress` 与 `CDNAddresses`，污染模型、服务选项、CLI flag、TUI 表单与渲染函数。
4. **`state.Server.PreferOutputIP` 与 `OutputIPMode` 双轨并行**：状态模型同时持久化两份 IP 输出栈字段，导致联动逻辑分散、含义含糊（如「跟随系统默认偏好」）。
5. **`SubGitLabPush` 向后兼容包装函数**：`service.Service` 同时暴露旧签名 `SubGitLabPush(ctx, commitMessage)` 与新方法 `SubGitLabPushWithOptions(ctx, opts)`。

本变更从源头彻底清理上述 5 类兼容层，统一全部调用方、CLI、TUI、文档与测试为单一干净的事实实现。

## What Changes

- **渲染层纯函数化与源头域名校验**：
  - `internal/render/client_common.go`：`resolveClientCertInfo` 移除磁盘读取（`cert.ParseLeafCertFile`）、自签重算与 `st.Subscription.Server.PublicURL` 猜测 SNI 逻辑，移除 `resolvePubKeySHA256Pin` 磁盘读取兜底，使其成为纯读 `state.State` 的无 I/O 函数。
  - `internal/cert/manager.go`：`resolveManagedDomain`（`ImportLocal` 与 `ImportRemote` 共用）对外部 CA 签发且无非通配符 SAN 的通配符证书，在未显式传入 `Domain` 时直接返回 `ValidationError("cert_domain_required", ...)`；`SyncOne` 删除 `PubKeySHA256` / `Domain` 旧字段补填分支，改为统一由最新 `info` 确定性更新元数据。
- **证书拉取单一事实源**：
  - `internal/cert/fetcher.go`、`internal/cert/manager.go`：删除 `FetchOptions.AllowInsecure`、`FetchOptions.S3PathStyle`、`Manager.AllowInsecure` 与 `Manager.S3PathStyle`；`httpFetcher` 与 `s3Fetcher` 直接读取 `req.Cert.Remote.AllowInsecure` 与 `req.Cert.Remote.PathStyle`。
- **统一 CDN 优选地址字段为 `CDNAddresses []string`**：
  - `internal/state/model.go`、`internal/state/defaults.go`：删除三处 `CDNAddress` 字段，`Cloudflared` 默认地址写入 `CDNAddresses: []string{"cloudflare-ech.com"}`。
  - `internal/render/`、`internal/service/`、`internal/cli/`、`internal/tui/`：移除 `legacy` 参数、`CDNAddress *string`、`--cdn-address` flag 与单地址表单项，统一以 `CDNAddresses` 表达、校验与展示。
- **统一节点 IP 输出模式为 `Server.OutputIPMode`**：
  - `internal/state/model.go`、`internal/state/defaults.go`、`internal/state/validate.go`：删除 `ServerConfig.PreferOutputIP`；保留 `sys.HostInfo.PreferOutputIP` 作为瞬时探测返回值供 `Init` 初始化 `OutputIPMode`；`OutputIPMode` 必填且严格限定为 `"v4"` / `"v6"` / `"both"`（默认 `"v4"`）。
  - `internal/render/`、`internal/service/`、`internal/cli/`、`internal/tui/`：移除 `PreferOutputIP` 读取/联动与「跟随系统默认偏好」选项，仅保留 `仅 IPv4` / `仅 IPv6` / `双栈分离（同时生成 v4 与 v6）`。
- **统一 GitLab 订阅推送入口**：
  - `internal/service/service.go`：删除 `SubGitLabPush(ctx, commitMessage)` 旧包装，将 `SubGitLabPushWithOptions` 直接更名为 `SubGitLabPush(ctx context.Context, opts GitLabPushOptions) (*GitLabPushOutput, error)`，同步更新 CLI、TUI 与测试调用方。
- **文档与测试同步**：
  - 更新 `docs/ARCHITECTURE.md` 中的状态模型示例，删除已移除字段。
  - 补充并更新覆盖全部 5 类重构点的离线确定性单元测试。

## Impact

- 涉及模块：`internal/state`、`internal/cert`、`internal/render`、`internal/service`、`internal/cli`、`internal/tui`、`docs/ARCHITECTURE.md`。
- 不新增任何兼容包装、迁移回退或双轨字段。
