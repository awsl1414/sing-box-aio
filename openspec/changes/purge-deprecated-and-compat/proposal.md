# 清除归档依赖、弃用残留与历史双轨兼容层

## Why

全仓库审计发现若干归档依赖、不可达死代码、Service 层双轨实现与历史兼容别名，违反项目唯一真相源与禁止兼容层/弃用内容的工程铁律：

- `gopkg.in/yaml.v3` 已被 YAML 官方接管迁移至 `go.yaml.in/yaml/v3`。
- `internal/render/client_mihomo.go` 存在永远不可达的 `gecko` 包长分支。
- `internal/service` 并存 `ProtoSet`/`ProtoSetExtended`、`SubServerSetTLS`/`SubServerSetTLSWithCertRef`、`NewDefaultService`/`NewWiredService`、`ProtoEnable`/`ProtoEnableWithOptions`、`PortSet`/`PortSetWithOptions`、`CertReload`/`CertReloadTag` 及两份 `setProtocolEnabled*` 重复实现。
- 外部出口与证书存在双键名读取（`preshared_key`/`pre_shared_key`、扁平 TLS/obfs/password 字段）、渲染期静默剥离已弃用键（`domain_strategy`）、`mapACMEKeyType` 冗余别名、`schema_version == 0` 隐式迁移、`sub_server` 兼容归一、`type theme = uiTheme` 别名、`proto enable --random` 冗余双 Flag 及删除子命令主命令不统一（`cert rm` vs 其余 `del`）。
- 分享 URI 仍会为不兼容的 `hysteria2` `gecko` 节点生成不可用链接，且 `NaiveProxy` 启用 QUIC 时使用旧式 `naive+https://...?quic=1` 而非主流 `naive+quic://`。

## What Changes

- **依赖与死代码**：将全库 `gopkg.in/yaml.v3` 迁移至 `go.yaml.in/yaml/v3` 并删除 Mihomo 不可达 `gecko` 分支。
- **Service 层单一真相实现**：收敛 `ProtoSet`、`SubServerSetTLS`、`NewWiredService`、`ProtoEnable`、`PortSet`、`CertReload` 与 `setProtocolEnabledState`，同步更新 CLI/TUI/测试全部调用方。
- **状态校验、渲染与键名规范**：
  - WireGuard PSK 统一为 `pre_shared_key`（渲染、CLI、TUI、脱敏）。
  - 移除渲染期静默剥离，在 `state.ValidateExternalOutbound` 中显式拒绝 `ext.Options`（含嵌套 map）内的已弃用键 `domain_strategy`（与 `certificate_sha256`）。
  - 外部出口 `hysteria2`/`anytls`/`shadowsocks` 密码统一以顶层 `ext.Password` 为唯一真相源；`hysteria2` 混淆统一为 `ext.Options["obfs"]` 对象；TLS 统一为标准 `ext.Options["tls"]` 对象；CLI/TUI 写入端同步切换。
  - 删除 `mapACMEKeyType` 冗余短名分支、`schema_version == 0` 隐式迁移、`sub_server` 兼容归一、`proto enable --random` 双 Flag，并将 `cert rm` 主命令统一为 `del`（保留 `rm`/`delete`/`remove` 别名）。
  - `type theme = uiTheme` 因 `internal/tui/view_dashboard.go:1084`（本批次禁改文件）仍引用，经协调者确认留待 Wave 3（`b40-tui-polish-theme-and-consistency`）与 `boolText` 签名一并清除。
- **Share URI 收口**：`Hysteria2` 启用 `gecko` 时跳过 `hysteria2://` 输出；`NaiveProxy` 开启 `QUIC` 时输出 `naive+quic://`。

## Non-Goals

- 不修改 `internal/tui/{modals,help,layout,model,forms,form_mouse,view_dashboard,view_core}.go`（规避并行 TUI 批次冲突）；因此 `internal/tui/theme.go` 的 `type theme = uiTheme` 暂保留至 Wave 3（`b40-tui-polish-theme-and-consistency`）统一清理。
- 不移除面向用户的交互式别名（如订阅 `?format=clash|mihomo|sbox|singbox` 与 CLI 删除命令 `rm`/`del` 别名）。
- 不在本任务分支内执行 OpenSpec 归档或 `git push`。
