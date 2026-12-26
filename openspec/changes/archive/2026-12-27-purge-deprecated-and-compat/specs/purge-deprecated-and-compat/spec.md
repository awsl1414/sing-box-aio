# purge-deprecated-and-compat Specification

## Purpose

清除全仓库中的归档依赖、不可达死代码、Service 层双轨实现与历史兼容层，确保依赖、配置结构、校验规则、CLI/TUI 调用与 Share URI 均保持唯一真相源与零弃用残留。

## ADDED Requirements

### Requirement: Official YAML Module And No Dead Gecko Branch
系统 MUST 使用 `go.yaml.in/yaml/v3` 作为唯一 YAML 序列化依赖，且 `RenderClientMihomo` MUST NOT 保留不可达的 `gecko` 包长分支。

#### Scenario: Repository contains zero gopkg.in/yaml.v3 references
- **WHEN** 检查 `go.mod`、`go.sum` 与全部 Go 源文件
- **THEN** MUST NOT 存在任何 `gopkg.in/yaml.v3` 引用。

### Requirement: Single Canonical Service APIs
`internal/service` MUST NOT 并存功能重复的双轨方法或重复装配入口。

#### Scenario: Merged service methods handle full capabilities
- **WHEN** 调用方使用 `ProtoSet`、`SubServerSetTLS`、`NewWiredService`、`ProtoEnable`、`PortSet` 与 `CertReload`
- **THEN** 各方法直接提供完整校验、参数与选项能力
- **AND** 代码库 MUST NOT 存在 `ProtoSetExtended`、`ProtoSetExtendedOptions`、`SubServerSetTLSWithCertRef`、`NewDefaultService`、`ProtoEnableWithOptions`、`PortSetWithOptions`、`CertReloadTag` 或重复的 `setProtocolEnabled` 封装。

### Requirement: Explicit Rejection Of Deprecated Outbound Keys And Canonical Schema
状态校验 MUST 显式拒绝已弃用的外部出口选项键，渲染器 MUST NOT 在渲染期静默剥离或回退兼容旧键名。

#### Scenario: Deprecated domain_strategy key is rejected during state validation
- **WHEN** `ExternalOutbound.Options`（含任意嵌套 map）包含 `domain_strategy` 或 `certificate_sha256`
- **THEN** `ValidateExternalOutbound` MUST 返回包含键名的中文校验错误。

#### Scenario: Canonical outbound fields and keys are required
- **WHEN** 校验或渲染外部 `wireguard`、`hysteria2`、`anytls`、`shadowsocks`、`vless` 出口
- **THEN** WireGuard 预共享密钥 MUST 仅读写与脱敏 `pre_shared_key`
- **AND** `hysteria2`/`anytls`/`shadowsocks` 密码 MUST 仅使用顶层 `ext.Password`
- **AND** `hysteria2` 混淆与外部出口 TLS MUST 分别仅使用 `ext.Options["obfs"]` 与 `ext.Options["tls"]` 规范对象。

#### Scenario: Missing or zero schema_version is rejected
- **WHEN** `state.Migrate` 收到缺失 `schema_version` 或 `schema_version == 0` 的 JSON
- **THEN** MUST 返回 `ErrUnsupportedSchemaVersion`，不再执行隐式迁移。

### Requirement: Share URI Parity For Gecko And NaiveProxy QUIC
`RenderShareLinks` MUST 与主流客户端及 Mihomo 渲染语义保持一致。

#### Scenario: Hysteria2 gecko node is skipped in share URIs
- **WHEN** `Hysteria2.Obfs.Type == "gecko"`
- **THEN** `RenderShareLinks` MUST 跳过 `hysteria2://` URI 输出。

#### Scenario: NaiveProxy QUIC uses naive+quic scheme
- **WHEN** `Naive.QUIC == true`
- **THEN** `RenderShareLinks` MUST 输出 `naive+quic://` scheme 且不附加 `?quic=1`
- **AND** `Naive.QUIC == false` 时 MUST 保持输出 `naive+https://`。

### Requirement: CLI And Alias Hygiene
内部兼容别名 MUST 移除，CLI 删除子命令主命令 MUST 保持一致。

#### Scenario: Redundant aliases and flags are removed
- **WHEN** 检查 `internal/render/server.go`、`internal/cert/manager.go` 与 `internal/cli/proto_port.go`
- **THEN** MUST NOT 存在 `mapACMEKeyType` 短名分支、`sub_server` 隐式归一与 `proto enable --random` 冗余 Flag
- **AND** 全部删除子命令主命令统一为 `del`（保留 `rm`/`delete` 用户友好别名）
- **AND** `internal/tui/theme.go` 的 `type theme = uiTheme` 因受限于并行 TUI 批次禁改 `view_dashboard.go`，暂保留并跟踪至 Wave 3（`b40-tui-polish-theme-and-consistency`）清除。
