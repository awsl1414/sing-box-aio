# Proposal: core-runtime-and-default-protocols

## Why

M0 已完成 `go.mod`、`internal/state` 单一事实状态模型、`internal/app` 错误与退出码契约以及基础 Cobra CLI 框架。为支撑后续服务编排、证书同步、防火墙放行与客户端订阅渲染，需要先交付 M1 核心领域层：原生 Go 实现的 `sing-box >= 1.14` 内核管理与 Control API 客户端、8 大入站协议的插件化注册表，以及严格满足零弃用约束的服务端配置渲染器与 `custom_override` 深度合并机制。

## What Changes

- 新增 `internal/core` 包（仅依赖 Go 标准库）：
  - `manager.go`：实现 `sing-box` 版本探测（校验 `>= 1.14.0`）、GitHub Releases 查询与下载安装/升级（支持指定版本、`latest` 稳定版、`beta` 预发布版、`linux-amd64`/`linux-arm64` 自动匹配与 `0755` 原子替换）、`Check(ctx, configPath)` 零弃用强门禁（同时扫描退出码与 stdout/stderr 中的 `deprecated` / `DEPRECATED` / `FATAL`），以及纯 Go 密钥/凭据生成（X25519 Reality 密钥对、UUIDv4、SS2022 Base64 密钥）。
  - `api.go`：实现纯 Go `sing-box` 原生 Control API 客户端（支持 `Bearer <secret>` 鉴权，封装 `/version`、`/connections`、`/configs` reload、`/proxies` 状态查询，带 `context.Context` 与超时）。
  - `*_test.go`：基于 `httptest.Server` 与 fake command runner 的离线表驱动单元测试。
- 新增 `internal/protocol` 包（仅依赖 Go 标准库）：
  - 实现 8 协议插件化注册表 `Registry`，覆盖默认主力组（`vless_reality`、`hysteria2`、`anytls`）与按需扩展组（`tuic_v5`、`vmess_ws`、`naive`、`shadowtls_ss2022`、`vless_httpupgrade_ech`）。
  - 定义 `CertResolver` 接口以解耦 `internal/cert`，统一返回 `certificate_provider` 引用或本地 `cert_path`/`key_path` + `sni`。
  - 每个协议描述符提供 `Name`、`DisplayName`、`DefaultGroup`、`Transport`、`RequiresCert`、`CertMustNotBeEd25519`、`RequiredPorts`、`Validate`、`BuildServerInbounds`、`ResetCredentials`。
- 新增 `internal/render` 包的服务端渲染能力（仅依赖 Go 标准库）：
  - `server.go`：`RenderServerConfig(st, opts)` 单向渲染符合 `sing-box >= 1.14`（前瞻兼容 `1.15`）规范的服务端 JSON，含顶层 `$schema`、`log`、新版 `dns` 对象格式、`http_clients`、`certificate_providers`（映射 `cloudflare_origin_ca` → `cloudflare-origin-ca` 并禁 Ed25519）、8 协议与原生 `cloudflared` inbound、kTLS 与 ECH、`endpoints`（WireGuard/WARP，使用 `peers.tag`，禁 `peers.allowed_ips` 与硬编码账户）、`outbounds`、`route`（`default_domain_resolver`、`default_http_client`、`action: sniff`、`action: resolve`、`rule_set` `.srs` + `initial_path`、优先级规则）、`experimental`（`clash_api` 与 `cache_file.store_dns`）。
  - `override.go`：实现 RFC 7396 JSON Merge Patch，将 `state.CustomOverride` 深度合并到服务端渲染结果。
  - `server_test.go`：覆盖主力 3 协议、全部 8 协议、原生 `cloudflared`、WARP endpoint、`certificate_providers`、`custom_override`、kTLS、ECH、`gecko` 混淆，并包含递归键名静态禁词合规断言。

### Non-Goals (Out of Scope)

- 不修改 `go.mod` / `go.sum`（全部新增包仅使用 Go 标准库）。
- 不修改 `cmd/`、`internal/cli/`、`internal/state/`、`internal/app/`、`internal/cert/`、`internal/sys/`、`internal/routing/`、`.rulesync/`、`docs/`、`Makefile`。
- 不实现客户端配置渲染（Sing-box 客户端 JSON、Mihomo YAML、URI/QR）、`sub-server`、证书签发/拉取、防火墙/systemd 编排与 TUI（归属后续迭代）。
- 不归档本变更提案（禁止执行 `make spec-archive`）。
