## Context

本次重构严格执行 `AGENTS.md` 中「禁止写兼容代码，问题必须根本性解决」的约束，集中清除已定位的 5 类历史兼容层。所有改动均为破坏性内部 API / 状态字段收敛，不保留任何旧字段别名、旧函数包装或隐式兜底回退。

## Decisions

### 1. 渲染层零磁盘 I/O 与证书导入源头校验
- `resolveClientCertInfo` 仅依据 `state.State` 字段判断：
  - `self_signed`：返回 `(ss.SNI, normalizeSHA256Hex(ss.SHA256), normalizePubKeySHA256Base64(ss.PubKeySHA256))`。
  - `providers`：返回 `(p.Domains[0], "", "")`。
  - `managed`：取 `sni := strings.TrimSpace(m.Domain)`；当 `m.CAIssued && sni != ""` 返回 `(sni, "", "")`，否则返回 `(sni, normalizeSHA256Hex(m.SHA256), normalizePubKeySHA256Base64(m.PubKeySHA256))`。
- `resolvePubKeySHA256Pin` 直接删除，调用点统一使用 `normalizePubKeySHA256Base64(...)`。
- `cert.resolveManagedDomain(certPEM, dnsNames, isSelfSigned, explicitDomain)` 在 `explicitDomain` 为空时派生 `FirstNonWildcardDNSName(dnsNames)`；当 `!isSelfSigned && derived == ""` 时返回 `app.ValidationError("cert_domain_required", "通配符证书必须通过 --domain 指定本机绑定域名 (SNI)", nil)`。
- `SyncOne` 在 `sha256_unchanged` 跳过分支直接同步 `entry.PubKeySHA256 = info.PubKeySHA256`、`entry.CAIssued = !info.IsSelfSigned` 与 `entry.NotAfter = info.NotAfter.UTC().Format(time.RFC3339)`；在更新分支（`reference` 与 `copy`/远端）删除 `if strings.TrimSpace(entry.Domain) == ""` 补填分支，直接确定性更新 `CAIssued`、`SHA256`、`PubKeySHA256`、`NotAfter`。

### 2. 证书拉取选项收敛
- 删除 `FetchOptions.AllowInsecure`、`FetchOptions.S3PathStyle` 与 `Manager.AllowInsecure`、`Manager.S3PathStyle`。
- `httpFetcher` / `s3Fetcher` 内部结构体不再持有 `allowInsecure` / `pathStyle` 字段，每次 `Fetch` 直接读取 `req.Cert.Remote.AllowInsecure` 与 `req.Cert.Remote.PathStyle`。
- 涉及明文 HTTP 或 S3 path-style 的单测均通过 `state.ManagedCertRemote` 显式配置。

### 3. `CDNAddresses []string` 单一字段
- `state.VMessWSConfig`、`state.VLESSHTTPUpgradeECHEntry`、`state.CloudflaredConfig` 删除 `CDNAddress`。
- `DefaultState()` 将 `Tunnel.Cloudflared.CDNAddresses` 初始化为 `[]string{"cloudflare-ech.com"}`。
- `resolveCDNAddresses(list []string, fallback string) []string` 删除 `legacy` 参数。
- `service.ProtoSetOptions`、`service.CloudflaredSetOptions` 删除 `CDNAddress *string`。
- `service.ensureECHKeypair` 优先取 `cfg.CDNHost`、其次 `cfg.CDNAddresses[0]`（若非空），再回退自签 SNI 与 `core.DefaultECHServerName`。
- `service.cdnRecommendedPorts` 检查 `strings.TrimSpace(cfg.CDNHost) == "" && len(cfg.CDNAddresses) == 0`。
- CLI 移除 `proto set --cdn-address` 与 `tunnel cloudflared set --cdn-address`，保留 `--cdn-addresses`。
- TUI 移除单地址输入与详情行，统一使用逗号分隔的 `CDN 优选地址`（对应 `CDNAddresses`）。

### 4. `Server.OutputIPMode` 单一事实源
- 删除 `ServerConfig.PreferOutputIP`，`ServerConfig.OutputIPMode` 移除 `omitempty` 并严格限定为 `"v4"` / `"v6"` / `"both"`。
- `DefaultState()` 设置 `OutputIPMode: "v4"`；`Init` 中若 `hostInfo.PreferOutputIP` 为 `"v4"` 或 `"v6"` 则写入 `st.Server.OutputIPMode`。
- `Status` 中 `hostInfo.PreferOutputIP` 根据 `st.Server.OutputIPMode`（`"v4"` / `"v6"`）或 `sys.DefaultPreferOutputIP(st.Server.IPv4, st.Server.IPv6)`（`"both"`）填充，仅作展示/探测快照。
- `state.Validate()` 对 `server.output_ip_mode` 拒绝空字符串及其他非法值；各直连协议的 `ip_mode` 仍允许 `""`（继承全局 `server.output_ip_mode`）。
- `service.ServerNetworkSet` 对 `output_ip_mode` 拒绝空字符串；`ServerNetworkResult` 移除 `PreferOutputIP`。
- `service/sub_bridge.go` 的 `preferredPublicIP` 改为判断 `st.Server.OutputIPMode == "v6"`。
- `render/client_common.go` 的 `resolveClientStackTargets` 仅读取 `protoIPMode` 与 `st.Server.OutputIPMode`。
- TUI 移除「跟随系统默认偏好」选项，仅保留 `仅 IPv4` / `仅 IPv6` / `双栈分离（同时生成 v4 与 v6）`。

### 5. `SubGitLabPush` 单一方法签名
- 删除旧 `SubGitLabPush(ctx, commitMessage)` 包装，将 `SubGitLabPushWithOptions` 更名为 `SubGitLabPush(ctx context.Context, opts GitLabPushOptions) (*GitLabPushOutput, error)`。
- 同步更新 `internal/cli/sub.go`、`internal/tui/view_subscription.go` 与全部测试文件。

## Trade-offs

- 不再对历史 `state.json` 中的 `prefer_output_ip` 或 `cdn_address` 做静默迁移或读取回退，确保代码库与运行模型零历史包袱。
- 通配符证书在导入期即失败，比渲染期猜域名或运行时握手失败更早暴露问题、排障路径更直接。
