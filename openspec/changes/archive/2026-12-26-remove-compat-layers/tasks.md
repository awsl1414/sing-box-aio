## 1. OpenSpec 变更提案

- [x] 1.1 同步生成目录并创建 `openspec/changes/remove-compat-layers/` 四件套（`proposal.md`、`specs/remove-compat-layers/spec.md`、`design.md`、`tasks.md`）

## 2. 证书与渲染层读盘兜底及双轨开关清理

- [x] 2.1 重构 `internal/render/client_common.go`：`resolveClientCertInfo` 纯读 `state.State`、删除 `resolvePubKeySHA256Pin` 读盘兜底与 `PublicURL` 猜测 SNI 逻辑
- [x] 2.2 重构 `internal/cert/manager.go`：`resolveManagedDomain` 对未指定域名的外部 CA 通配符证书返回 `cert_domain_required`；删除 `SyncOne` 旧字段补填分支
- [x] 2.3 重构 `internal/cert/fetcher.go` 与 `internal/cert/manager.go`：移除 `FetchOptions` 与 `Manager` 的 `AllowInsecure` / `S3PathStyle`，统一读取 `req.Cert.Remote`

## 3. CDNAddress 与 PreferOutputIP 旧字段移除

- [x] 3.1 更新 `internal/state/model.go`、`defaults.go`、`validate.go`：移除三处 `CDNAddress` 与 `ServerConfig.PreferOutputIP`，将 `Cloudflared` 默认地址写入 `CDNAddresses`，严格校验 `Server.OutputIPMode`
- [x] 3.2 更新 `internal/render/`（`client_common.go`、`client_singbox.go`、`client_mihomo.go`、`client_uri.go`）移除 `legacy` 参数与 `PreferOutputIP` 读取
- [x] 3.3 更新 `internal/service/`（`network.go`、`service.go`、`sub_bridge.go`、`ports.go`）移除 `CDNAddress` 与 `PreferOutputIP` 联动
- [x] 3.4 更新 `internal/cli/`（`proto_port.go`、`tunnel_route.go`）与 `internal/tui/`（`view_protocols.go`、`view_routing.go`）移除旧 flag、单地址字段与含糊选项

## 4. SubGitLabPush 旧包装函数移除

- [x] 4.1 删除 `service.Service.SubGitLabPush(ctx, commitMessage)` 包装并将 `SubGitLabPushWithOptions` 更名为 `SubGitLabPush`
- [x] 4.2 同步更新 `internal/cli/sub.go`、`internal/tui/view_subscription.go` 及全部测试调用方

## 5. 文档、测试与全仓验证

- [x] 5.1 更新 `docs/ARCHITECTURE.md` 移除旧字段示例并同步 `internal/cert/validate.go` 注释
- [x] 5.2 更新并补充严格单测（通配符缺 `--domain` 返回 `cert_domain_required`、纯函数 `resolveClientCertInfo`、`state.Validate()` 拒绝空/非法 `output_ip_mode`、`CDNAddresses` 多/空地址渲染、`SubGitLabPush` 单一入口）
- [x] 5.3 执行全仓 `rg` 自检、运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 Linux amd64 交叉编译检查
- [x] 5.4 提交原子 Conventional Commit
