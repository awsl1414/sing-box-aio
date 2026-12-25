# Proposal: fix-service-cli-tui-wiring

## Why

Batch 5A（`b5-fix-core-render`）已修复底层 schema/render/cert/sys/routing 缺陷，但 Batch 4 独立代码审查（`b4-independent-review`）与 `oracle-micro-1` 真机验收（`b4-oracle-e2e`）仍遗留多项 Service/CLI/TUI 层 P0/P1/P2 问题，包括：

- TUI `CertProvider` 枚举仍包含无效值 `rsa2048`，且缺少 ACME DNS-01 / Origin CA 字段。
- TUI 外部出口表单仍提供已被禁止的 `wireguard` 选项。
- TUI 默认装配 `NewDefaultService` 而非 `NewWiredService`，导致 TUI 内 GitLab/Telegram 推送与 `sub-server` 重载未接线。
- TUI `openSubTLSForm` 未暴露 `cert_ref` 且未调用 `SubServerSetTLSWithCertRef`。
- TUI `openProtoEditForm` 未接线 `ProtoSetExtended`，缺少凭据字段编辑能力。
- `CertReload` / `CertSync` 与 `hasActiveCertBinding` 未完整覆盖 `sub-server` 的 `tls_mode == "cert_ref"`；CLI `cert reload --tag` 未真实校验与过滤关联服务。
- CLI `state import` 与 `state override set|edit|clear` 未经由 `Service.Apply` 原子生效。
- `TunnelCloudflaredSet` 未在保存前校验 `post_quantum` 与 `http2`/`h2mux` 互斥。
- `Init` 与 `CertSelfSign` 未持久化 `PubKeySHA256`，且 `CertSelfSign` 在 `Apply` 失败时未回滚旧证书文件。
- 无 `public_url` 且监听地址为通配符（`0.0.0.0` / `::`）时生成的订阅 URL 不可达。
- `sbaio init` 遇到宿主机 443 端口已被既有 Web 服务占用时缺少自动探测与安全回退机制。
- `vless_httpupgrade_ech` 开启 `ech_enabled` 且缺少密钥时未自动调用 `sing-box generate ech-keypair`。
- P2：`CoreCheck` 未同步 `BinaryPath`、`applySubServerChange` 启动/重启失败未回滚 `state.json`、`core check --json` 未回填默认 `config_path`，以及残留未使用的 `cloneState` / `rangeArgs`。

## What Changes

### 目标

- `internal/core`：新增 `Manager.GenerateECHKeypair(ctx, serverName...)`，调用 `sing-box generate ech-keypair <plain_server_name>` 并解析返回 PEM `ECH KEYS` 与 `ECH CONFIGS`。
- `internal/service`：
  - `InitOptions` 新增 `VLESSPort` 与可注入 `PortAvailable` 钩子；默认 443 被占用时自动自 14443 起探测首个可用 TCP 端口并在 `Warnings` 中提示。
  - `Init` 与 `CertSelfSign` 落盘 `PubKeySHA256`；`CertSelfSign` 先写入临时文件并备份旧证书对，`Apply` 失败时原子回滚磁盘证书文件。
  - `CertReloadTag(ctx, tag)` 校验标签存在性并仅重载关联服务；`hasActiveCertBinding`、`CertReload`、`CertSync` 全面支持并精准判定 `sub-server` `tls_mode == "cert_ref"`。
  - `TunnelCloudflaredSet` 在 `Apply` 前校验 `protocol` 与 `post_quantum` 互斥。
  - `ProtoSet` 与 `ProtoSetExtended` 开启 `vless_httpupgrade_ech` 且 `ech_enabled == true`、`ECHKey == ""` 时自动调用 `ECHKeyGenerator.GenerateECHKeypair` 生成并持久化密钥对。
  - 新增 `ResolveSubscriptionBaseURL` / `ResolveSubscriptionURL`，无 `public_url` 且通配监听时回退至宿主机公网 IP（遵循 `prefer_output_ip`）。
  - `CoreCheck` 先调用 `syncCoreBinaryPath`；`applySubServerChange` 启动/重启失败时自动回滚 `state.json` 与防火墙；清理未使用的 `cloneState`。
- `internal/cli`：
  - `state import` 与 `state override set|edit|clear` 默认经由 `Service.Apply` 原子生效，并提供 `--no-apply` 可选开关。
  - `cert provider add` 补齐 `--email`、`--data-dir`、`--dns-provider`、`--dns-api-token`、`--origin-ca-key` 透传。
  - `cert reload --tag` 接线 `Service.CertReloadTag`。
  - `init` 新增 `--vless-port`。
  - `core check --json` 未传 `--config` 时回填实际校验的 `config_path`。
  - 清理未使用的 `rangeArgs`。
- `internal/tui`：
  - `tui.go` 与 `model.go` 默认装配 `service.NewWiredService`。
  - `view_certs.go` 将 `rsa2048` 修正为 `rsa-2048`，并补齐 ACME DNS-01 / Origin CA 字段。
  - `view_routing.go` 移除外部出口 `wireguard` 选项并更新提示文案。
  - `view_subscription.go` 的 `openSubTLSForm` 补齐 `cert_ref` 表单项并接线 `SubServerSetTLSWithCertRef`；复用 `service.ResolveSubscriptionBaseURL` / `service.ResolveSubscriptionURL`。
  - `view_protocols.go` 的 `openProtoEditForm` 接线 `ProtoSetExtended` 并补全凭据编辑字段。

### 非目标（Out of Scope）

- 不修改 `internal/state/`、`internal/cert/`、`internal/render/`、`internal/sys/`、`internal/routing/`、`internal/subserver/`、`go.mod`、`go.sum`。
- 不执行 `make spec-archive`。
