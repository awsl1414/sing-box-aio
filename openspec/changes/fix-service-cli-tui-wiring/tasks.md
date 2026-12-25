# Tasks: fix-service-cli-tui-wiring

- [x] `internal/core/manager.go` 新增 `GenerateECHKeypair(ctx, serverName...)`（支持可注入 `Runner` 与 PEM 解析）。
- [x] `internal/tui/view_certs.go` 将 `rsa2048` 修正为 `rsa-2048` 并补齐 DNS-01 / Origin CA 表单字段。
- [x] `internal/tui/view_routing.go` 移除外部出口 `wireguard` 选项并同步文案。
- [x] `internal/tui/tui.go` 与 `internal/tui/model.go` 默认装配 `service.NewWiredService`。
- [x] `internal/tui/view_subscription.go` 的 `openSubTLSForm` 补齐 `cert_ref` 并接线 `SubServerSetTLSWithCertRef`；复用可达 URL 解析函数。
- [x] `internal/tui/view_protocols.go` 的 `openProtoEditForm` 接线 `ProtoSetExtended` 并补全凭据字段。
- [x] `internal/service/service.go` 支持 `sub-server` `cert_ref` 绑定判定与精准重载、`CertReloadTag` 校验、`TunnelCloudflaredSet` 互斥校验、`Init`/`CertSelfSign` 落盘 `PubKeySHA256`、`CertSelfSign` 失败回滚旧证书、`Init` 443 端口占用自动回退、`ProtoSet`/`ProtoSetExtended` 自动生成 ECH 密钥对、`CoreCheck` 同步 `BinaryPath`、`applySubServerChange` 失败回滚 `state.json`。
- [x] `internal/service/sub_bridge.go` 新增 `ResolveSubscriptionBaseURL` / `ResolveSubscriptionURL` 并用于渲染与 `RouteRulesetList`。
- [x] `internal/cli/state.go` 为 `state import` 与 `state override set|edit|clear` 接入 `Service.Apply` 与 `--no-apply`。
- [x] `internal/cli/cert.go` 补齐 `cert provider add` DNS-01 / Origin CA flags，并将 `cert reload --tag` 接线 `CertReloadTag`。
- [x] `internal/cli/init_status.go` 为 `init` 新增 `--vless-port`。
- [x] `internal/cli/core_uninstall.go` 的 `core check --json` 回填实际校验的 `config_path`。
- [x] 清理无用辅助函数 `cloneState`（`internal/service/apply.go`）与 `rangeArgs`（`internal/cli/root.go`）。
- [x] 补充 `internal/core`、`internal/service`、`internal/cli`、`internal/tui` 回归单元测试。
