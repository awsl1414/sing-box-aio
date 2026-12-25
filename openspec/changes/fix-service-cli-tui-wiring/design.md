# Design: fix-service-cli-tui-wiring

## 关键设计与权衡

### 1. 可选 `ECHKeyGenerator` 接口保持向后兼容

`internal/core.Manager` 新增 `GenerateECHKeypair(ctx, serverName...)`，内部调用真实 `sing-box generate ech-keypair <plain_server_name>` 并使用 `encoding/pem` 解析 `ECH KEYS` 与 `ECH CONFIGS` 两个 PEM 块。根据 SagerNet/sing-box 源码契约，`ech-keypair` 强制要求 1 个 `plain_server_name` 参数，因此未指定时默认使用 `cloudflare-ech.com`。

在 `internal/service` 中通过可选接口 `ECHKeyGenerator` 进行类型断言，既能覆盖真实 `*core.Manager` 与新增测试替身，又不破坏既有 `CoreManager` mock。

### 2. `CertSelfSign` 临时路径生成与失败回滚

`CertSelfSign` 先将现有 `self.pem`/`self.key`（含权限与存在标记）读取到内存快照，将新证书写入同目录 `*.new.tmp` 临时路径后再原子重命名覆盖目标文件；若后续 `Apply` 失败，则通过 `*.restore.tmp` + `os.Rename` 原子恢复旧证书对（若原本不存在则删除新文件），保障磁盘证书与 `state.json` 严格一致。

### 3. `CertReloadTag` 与 `sub-server` `cert_ref` 精准重载

- 保留既有 `CertReload(ctx)` 签名，新增 `CertReloadTag(ctx, tag)`。
- `CertReloadTag` 对非空标签校验其存在于 `self_signed`、`providers` 或 `managed` 中，不存在则返回 `NotFoundError`。
- `reloadServicesWithCheck` 在传入过滤标签时分别按 `hasActiveProtocolCertBinding` 与 `hasActiveSubServerCertBinding` 判定是否重载 `sing-box` 或重启 `sub-server`；`CertSync` 仅传入实际发生 `Changed && NeedsReload` 的证书标签集合，避免无关证书更新误重启 `sub-server`。

### 4. `Init` 443 端口占用探测与安全回退

`InitOptions` 增加 `VLESSPort` 与可注入的 `PortAvailable func(network string, port int) bool`（默认执行 `net.Listen` 后立即关闭）。显式传入 `VLESSPort > 0` 时直接使用；为 0 且默认端口不可用时，自 `14443` 起跳过已知占用 TCP 端口并记录清晰 `Warnings`，既不终止宿主机既有 Web 服务，也不阻塞自动化 `sbaio init --yes`。

### 5. 统一可达订阅 URL 解析

在 `internal/service/sub_bridge.go` 提供 `ResolveSubscriptionBaseURL` 与 `ResolveSubscriptionURL`，供 `DefaultSubscriptionRenderer`、`RouteRulesetList` 与 TUI 订阅视图共享。未设置 `public_url` 且 `listen` host 为空、`0.0.0.0`、`::` 或 `[::]` 时，依据 `server.prefer_output_ip` 自动回退至 `server.ipv4` 或 `[server.ipv6]`。

### 6. CLI `state import` 与 `state override` 默认原子生效

`state import` 默认使用 `state.ParseAndValidate` 读取验证后再调用 `Service.Apply`，防止预检失败覆盖既有 `state.json`；`state override set|edit|clear` 默认调用 `Service.Apply`。全部命令保留 `--no-apply` 可选开关以支持离线仅操作 `state.json`。
