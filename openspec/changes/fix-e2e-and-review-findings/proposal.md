# Proposal: fix-e2e-and-review-findings

## Why

在 Batch 4 独立代码审查（`b4-independent-review`）与 `oracle-micro-1` 真实 `sing-box 1.14.11` 实机验收（`b4-oracle-e2e`）中，发现底层 schema、渲染器、证书指纹、系统服务单元与路由校验存在多处 P0/P1/P2 缺陷，包括：

- 服务端 `route.rules` 中 `action: resolve` 含 `sing-box 1.14.11` 不识别的 `route_only: true`。
- 客户端 TLS 指纹钉扎输出 `sing-box 1.14.11` 不识别的 `certificate_sha256`（十六进制），未输出标准 Base64 SPKI `certificate_public_key_sha256`。
- 客户端 Hysteria-2 `server_ports` 将范围错误转换为连字符 `20000-30000`，触发 `bad port range`。
- `vless_httpupgrade_ech` 缺少 ECH 密钥模型与服务端缺失密钥保护，默认开启 `ech_enabled: true` 会直接导致 `missing ECH keys`。
- WARP endpoint 默认标签 `warp-ep` 与分流规则使用的 `"warp"` 不一致。
- 外部出口未拦截已弃用的 `type: "wireguard"`。
- `sing-box-aio-sub.service` 缺少 `ExecReload` 与路径安全引用。
- `cloudflared` 未校验 `post_quantum` 与 `http2` / `h2mux` 互斥。
- `state.CertProvider` 缺少 ACME DNS-01 与 Cloudflare Origin CA 关键字段并透传渲染。
- `subserver` 文件名正则、`render` 规则集解析复用、Mihomo gecko 参数透传与 `cert.Manager` 启用目标区分存在待收敛问题。

## What Changes

### 目标

- 更新 `.rulesync/rules/singbox-schema.md` 并通过 `make sync` 同步受管文件，移除 `route_only` 过期说明。
- `internal/state`：为 `SelfSignedCertConfig` 与 `ManagedCert` 新增 `pubkey_sha256`；为 `VLESSHTTPUpgradeECHEntry` 新增 `ech_key` 与 `ech_config`（默认 `ECHEnabled: false`）；为 `CertProvider` 新增 ACME DNS-01 与 Origin CA 可选字段；`RedactedCopy` 脱敏 `ech_key`、`dns_api_token`、`origin_ca_key`；`Validate` 拦截 `wireguard`/`dns` 外部出口与 `cloudflared` `post_quantum` + `http2`/`h2mux` 组合。
- `internal/cert`：统一 `PubKeySHA256` 为标准 Base64 编码的 SPKI DER SHA-256（44 字符），在导入/同步时落盘到 `state`；新增 `PubKeySHA256Base64FromFile` 供旧状态回退派生；新增 `EnabledBoundTargets` 并在 `CertStatus` 中附带 `enabled_targets`，保持 `BoundTargets` 兼容。
- `internal/render`：移除服务端 `action: resolve` 的 `route_only`；客户端 TLS pinning 仅输出 Base64 `certificate_public_key_sha256`（支持从 `cert_path` 派生回退，禁止 `certificate_sha256`）；客户端 Hysteria-2 `server_ports` 规范化为冒号分隔 `20000:30000`（URI 保留 `mport=` 连字符格式）；服务端与客户端支持 `ECHKey`/`ECHConfig` 并拒绝无密钥的 ECH 启用配置；统一 `DefaultWARPEndpointTag = "warp"`；外部出口仅允许 `socks`/`http`；透传 `CertProvider` DNS-01/Origin CA 字段；校验 `cloudflared` 互斥；`resolveRuleSetURL` 复用 `routing.ResolveRuleset`；Mihomo 透传 gecko `obfs-min-packet-size` / `obfs-max-packet-size`。
- `internal/routing`：`AddExternalOutbound` 明确拒绝 `wireguard`，仅允许 `socks`/`http`。
- `internal/sys`：`DefaultSubServerServiceSpec` 补充 `ExecReload: "/bin/kill -HUP $MAINPID"` 并对 systemd 含空格路径安全引用。
- `internal/subserver`：规则集文件名校验兼容 `routing.ValidateRulesetTag` 合法字符（含大小写与单点），继续严格阻断 `..` / `%2e` / 路径穿越。

### 非目标（Out of Scope）

- 不修改 `internal/service/`、`internal/cli/`、`internal/tui/`（交由 `b5-fix-service-cli-tui` 统一处理）。
- 不执行 `make spec-archive`。
