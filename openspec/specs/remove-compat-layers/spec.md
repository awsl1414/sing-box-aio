# remove-compat-layers Specification

## Purpose

定义清除历史兼容层与双轨兜底分支后的单一事实源契约，确保证书导入、客户端订阅渲染、远端证书拉取、CDN 优选地址、节点 IP 输出栈与 GitLab 推送接口均保持确定、无隐式回退、无冗余双轨。

## Requirements

### Requirement: 渲染层证书信息解析必须为纯函数
`resolveClientCertInfo` 与公钥指纹归一化逻辑 SHALL 仅从传入的 `state.State` 读取元数据，严禁执行任何磁盘 I/O 或从 `Subscription.Server.PublicURL` 猜测 SNI。

#### Scenario: 无磁盘证书文件时确定性渲染托管证书
- **WHEN** `state.State` 中某托管证书的 `CertPath` 不存在于磁盘，且 `CAIssued` 为 `true`、`Domain` 为 `"edge.example.com"`
- **THEN** `resolveClientCertInfo` SHALL 返回 `("edge.example.com", "", "")`（零钉扎）

#### Scenario: 自签证书仅从状态读取指纹钉扎
- **WHEN** `state.State` 中内置 `self_signed` 或 `CAIssued=false` 的托管证书仅在状态字段中保存 `SHA256` 与 `PubKeySHA256`，且磁盘证书文件不存在
- **THEN** `resolveClientCertInfo` SHALL 原样返回规范化后的 `SNI`、`SHA256` 与 `PubKeySHA256`

### Requirement: 通配符外部 CA 证书导入必须显式绑定域名
`cert.Manager.ImportLocal` 与 `cert.Manager.ImportRemote` 在导入外部 CA 签发且 SAN 中不存在非通配符域名的通配符证书时，SHALL 要求显式传入 `Domain`，否则拒绝导入并返回 `cert_domain_required` 校验错误。

#### Scenario: 导入通配符 CA 证书未指定 Domain
- **WHEN** 调用 `ImportLocal` 或 `ImportRemote` 导入仅含 `*.llz.asia` 的外部 CA 证书且 `Domain` 为空
- **THEN** 系统 SHALL 返回错误码 `cert_domain_required` 的校验错误，且不写入 `state.json`

#### Scenario: SyncOne 确定性刷新证书元数据
- **WHEN** `SyncOne` 检测到有效变更或哈希一致跳过分支时
- **THEN** `SyncOne` SHALL 直接由最新 `CertInfo` 确定性写入 `CAIssued`、`SHA256`、`PubKeySHA256` 与 `NotAfter`，不包含旧字段补填兼容分支

### Requirement: 远端证书拉取选项以 `ManagedCertRemote` 为唯一事实源
`httpFetcher` 与 `s3Fetcher` SHALL 直接读取 `req.Cert.Remote.AllowInsecure` 与 `req.Cert.Remote.PathStyle`，不得在 `FetchOptions` 或 `cert.Manager` 上叠加同名全局开关。

#### Scenario: 仅通过 ManagedCertRemote 放行内网 HTTP 与路径风格
- **WHEN** `FetchOptions` 与 `cert.Manager` 不包含 `AllowInsecure` 与 `S3PathStyle` 字段，而 `req.Cert.Remote` 设置 `AllowInsecure: true` 或 `PathStyle: true`
- **THEN** 拉取器 SHALL 严格依据 `req.Cert.Remote` 的配置执行请求；两者为 `false` 时明文 HTTP MUST 被拒绝并返回 `cert_insecure_scheme`

### Requirement: CDN 优选地址统一为 `CDNAddresses` 单一字段
`VMessWSConfig`、`VLESSHTTPUpgradeECHEntry` 与 `CloudflaredConfig` SHALL 仅保留 `CDNAddresses []string` 字段，移除单数 `CDNAddress`、`--cdn-address` CLI flag 与单地址表单项。

#### Scenario: 默认状态与渲染层单一字段消费
- **WHEN** 调用 `state.DefaultState()` 初始化状态
- **THEN** `Tunnel.Cloudflared.CDNAddresses` SHALL 默认为 `[]string{"cloudflare-ech.com"}`，且渲染函数 `resolveCDNAddresses(list, fallback)` 仅接受列表与默认值参数

### Requirement: 节点 IP 输出模式统一为必填 `Server.OutputIPMode`
`state.ServerConfig` SHALL 仅持久化 `OutputIPMode` 字段（合法值严格为 `"auto"`、`"v4"`、`"v6"`、`"both"`，默认 `"auto"`），移除 `ServerConfig.PreferOutputIP`；`sys.HostInfo.PreferOutputIP` 仅保留作为宿主机公网探测瞬时返回值。

#### Scenario: 校验拒绝空值与非法 OutputIPMode
- **WHEN** 调用 `state.Validate()` 校验 `server.output_ip_mode` 为 `""` 或 `"dual"` 的状态对象
- **THEN** `Validate()` SHALL 返回包含 `server.output_ip_mode` 的校验错误

#### Scenario: CLI 与 TUI 仅提供明确四选一选项
- **WHEN** 用户通过 `route client-opt set --output-ip-mode` 或 TUI 网络输出表单配置节点 IP 输出方式
- **THEN** 系统仅接受并展示 `"auto"`（自适应）、`"v4"`（仅 IPv4）、`"v6"`（仅 IPv6）与 `"both"`（双栈分离），不再提供含糊的「跟随系统默认偏好」选项

### Requirement: GitLab 订阅推送收敛为单一方法签名
`service.Service` SHALL 仅暴露 `SubGitLabPush(ctx context.Context, opts GitLabPushOptions) (*GitLabPushOutput, error)`，移除旧包装函数与 `SubGitLabPushWithOptions` 名称。

#### Scenario: 全部调用方统一调用新签名 SubGitLabPush
- **WHEN** CLI、TUI 或单元测试触发 GitLab 订阅推送
- **THEN** 全部调用方 SHALL 调用 `SubGitLabPush(ctx, GitLabPushOptions{...})` 并直接接收 `*GitLabPushOutput`
