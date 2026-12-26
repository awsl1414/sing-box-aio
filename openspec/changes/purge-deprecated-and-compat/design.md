# 设计说明：清除归档依赖、弃用残留与历史双轨兼容层

## 上下文与约束

- 严格遵守 `internal/tui/` 文件边界：仅修改 `view_protocols.go`、`view_subscription.go`、`view_routing.go` 及必要单测；不触碰 `modals.go`、`help.go`、`layout.go`、`model.go`、`forms.go`、`form_mouse.go`、`view_dashboard.go`、`view_core.go` 及 `view_certs.go`。
- `internal/tui/theme.go` 中的 `type theme = uiTheme` 唯一调用点位于禁改文件 `view_dashboard.go:1084`（`boolText`）；经协调者确认，本批次暂保留该别名并留待 Wave 3（`b40-tui-polish-theme-and-consistency`）同步修改 `theme.go` 与 `view_dashboard.go` 后清除。
- `NewWiredService(statePath string) *Service` 保持名称与签名不变，内联原 `NewDefaultService` 装配逻辑。
- `CertReload` 通过 `CertReload(ctx context.Context, tags ...string)` 统一原 `CertReload` 与 `CertReloadTag` 语义，既保留无参调用（避免修改 `view_certs.go`）又消除双方法维护。

## 关键设计决策

1. **YAML 依赖替换**：升级并切换为 YAML 官方维护模块 `go.yaml.in/yaml/v3`，清理 `go.mod`/`go.sum` 中 `gopkg.in/yaml.v3` 条目。
2. **Service 单一实现**：
   - `ProtoSetOptions` 吸收 `UUID`、`Password`、`Username`、`STLSPassword`、`SSPassword`、`Enable` 字段，删除 `ProtoSetExtendedOptions` 与旧 `ProtoSet`。
   - `SubServerSetTLS(ctx, mode, certRef, publicURL)` 吸收模式校验与 `cert_ref` 绑定/清理逻辑，删除 `SubServerSetTLSWithCertRef`。
   - `ProtoEnable(ctx, name, opts ...ProtoEnableOptions)`? 否，保持最清晰的单一签名：`ProtoEnable(ctx, name, opts ProtoEnableOptions)` 与 `PortSet(ctx, proto, port, opts PortSetOptions)`，同步更新全部调用方。
   - 统一使用 `ports.go` 的 `setProtocolEnabledState(st, proto, enabled)`，删除 `service.go` 重复的 `setProtocolEnabled`。
3. **外部出口规范化与显式拒绝**：
   - 在 `internal/state/validate.go` 中新增递归检查函数 `rejectDeprecatedOutboundOptionKeys(ob.Tag, ob.Options)`，遇到 `domain_strategy` 或 `certificate_sha256` 直接返回中文 `ErrValidation` 错误，取代 `internal/render/server.go` 的静默剥离逻辑。
   - 渲染器与校验器对 `hysteria2`/`anytls`/`shadowsocks` 密码只认 `ext.Password`；对 `hysteria2` 混淆只认 `ext.Options["obfs"]` map；对 TLS 只认 `ext.Options["tls"]` map（包含规范键 `enabled`、`server_name`、`insecure`、`utls`、`reality`）；WireGuard PSK 只认 `pre_shared_key`。
   - `internal/cli/tunnel_route.go` 与 `internal/tui/view_routing.go` 同步构造上述规范结构。
4. **状态迁移与校验收口**：
   - `state.Migrate` 不再对缺失或 `0` 的 `schema_version` 执行隐式升级，统一要求输入为 `CurrentSchemaVersion`（否则返回 `ErrUnsupportedSchemaVersion`）。
   - `cert.Manager.Bind` 删除 `sub_server` → `sub-server` 隐式归一。
   - `internal/state/redact.go` 删除旧键 `preshared_key`（保留规范键 `pre_shared_key`）。
5. **CLI 与 Share URI 收口**：
   - `proto enable` 仅保留 `--random-port`（删除冗余 `--random` 别名），`port set` 维持 `--random` 不变。
   - `cert` 删除子命令主命令从 `rm` 统一为 `del`（保留 `rm`/`delete`/`remove` 别名），与 `cert provider`、`port hop`、`route server-rule/custom-rule/outbound` 保持一致。
   - `RenderShareLinks`：`Hysteria2` 开启 `gecko` 时跳过输出；`NaiveProxy` `QUIC=true` 时输出 `naive+quic://` 且不附带 `?quic=1`。
