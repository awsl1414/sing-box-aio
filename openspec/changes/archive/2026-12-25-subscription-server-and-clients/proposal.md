# Proposal: subscription-server-and-clients

## Why

`sing-box-aio` 已完成 M0–M2 与 M4 基础设施层（`state`、`core`、`protocol`、`render(server)`、`cert`、`sys`、`routing`、`notify`），但缺少面向终端客户端的全本地化订阅渲染能力以及独立轻量的 HTTP/TLS 订阅分发服务。按照 `docs/FEATURE_TREE.md` §五/§六 与 `docs/ARCHITECTURE.md` §3.1/§5.1/§5.4，本变更（M3）补齐 `SubServerConfig.CertRef` 契约，实现 Sing-box 1.14+ 零弃用客户端 JSON、Mihomo Meta `.mrs` YAML、分享 URI / Base64 / 终端 UTF-8 二维码渲染器，以及支持 UA 内容协商、`/rules/<token>/` 自托管规则集分发与 4 种 TLS/反代模式的独立 `sub-server` 守护服务。

## What Changes

- **依赖引入（仅规划内 2 个精简依赖）**：在 `go.mod` / `go.sum` 中新增 `gopkg.in/yaml.v3`（结构化 Mihomo YAML 渲染）与 `github.com/skip2/go-qrcode`（纯 Go 终端 UTF-8 半块字符二维码渲染）。
- **状态与证书绑定契约补齐**：
  - 在 `internal/state/model.go` 的 `SubServerConfig` 中新增 `CertRef string \`json:"cert_ref"\``；
  - 更新 `internal/state/validate.go`：当 `sub-server` 启用且 `tls_mode == "cert_ref"` 时校验 `cert_ref` 非空；
  - 更新 `internal/cert/manager.go`：`Bind` / `BoundTargets` / `enabledBoundTargets` / `clearCertRef` 完整支持 `sub-server` 绑定 `self_signed` 与 `managed` 证书 tag（拒绝原生 `provider`）。
- **全本地化客户端订阅渲染层（`internal/render/client_*.go`）**：
  - `client_singbox.go`：实现 `RenderClientSingBox(st, opts)`，输出带 `$schema`、零弃用字段的 `sing-box >= 1.14` 客户端配置（兼容全部 8 协议与 `cloudflared` 优选节点、标准 `certificate_sha256`、`tun` 省略 `stack`、`dns` 新版 server 对象 + `fakeip-filter` + `evaluate`/`match_response` + `optimistic: true`、`http_clients` + `default_http_client` + `default_domain_resolver`、`.srs` `rule_set`、三档预设与 `custom_rules` 优先级、`cache_file.store_dns`/`store_fakeip`）。
  - `client_mihomo.go`：实现 `RenderClientMihomo(st, opts)`，基于 `gopkg.in/yaml.v3` 输出结构化合法 Mihomo Meta YAML（全部兼容协议 proxies、按预设档位的 `proxy-groups`、`dns` 含 `fake-ip-filter`、全部 `format: mrs` 的 `rule-providers` 与严格优先级 `rules`）。
  - `client_uri.go`：实现 `RenderShareLinks`、`RenderBase64Subscription`、`RenderQRCode`（支持 `--proto` 协议过滤与终端紧凑 UTF-8 半块字符二维码）。
  - `client_test.go`：表驱动覆盖主力 3 协议、全 8 协议 + `cloudflared`、预设 × `block_ads` × `final_policy`、`self-hosted` 镜像替换、`custom_rules` 优先级、递归弃用字段禁词断言、Mihomo YAML 反序列化与 `.mrs` 断言、URI/Base64/QR 合规断言。
- **独立 HTTP/TLS 订阅守护服务（`internal/subserver/`）**：
  - `server.go`：线程安全内存缓存（`sync.RWMutex`）与 `Refresh(st)` 热刷新；严格鉴权路由（未匹配或错 token 统一 `404`）；`GET /sub/<token>` UA 协商；显式格式路由（`singbox.json`/`mihomo.yaml`/`links.txt`/`base64.txt`）；`GET /rules/<token>/<name>.{srs|mrs}` 自托管规则集分发（严格防路径穿越、`ETag` 与 `If-None-Match` → `304`）；支持 `none`/`self_signed`/`cert_ref`/`behind_proxy` 4 种 TLS/反代模式及 `GetCertificate` 动态热加载；在 `behind_proxy` 模式下安全解析 `X-Forwarded-Proto`/`X-Forwarded-Host` 并注入 `PublicBaseURL`；支持 `Shutdown(ctx)` 优雅关闭。
  - `server_test.go`：基于 `httptest` 覆盖 404 防护、UA 协商、显式格式路由、自托管规则集 `ETag`/`304`/路径穿越防护、`behind_proxy` 转发头推导、`cert_ref`/`self_signed` 动态热加载与 `-race` 并发安全测试。

## Non-Goals (Out of Scope)

- 不修改 `cmd/**`、`internal/app/**`、`internal/cli/**`、`internal/core/**`、`internal/protocol/**`、`internal/render/server.go`、`internal/render/override.go`、`internal/sys/**`、`internal/routing/**`、`internal/notify/**`、`scripts/**`、`.rulesync/**`、`docs/**`、`Makefile`。
- 不引入 Bubble Tea v1 或规划外第三方依赖。
- 不实现 `sbaio sub` / `sbaio sub-server` CLI 子命令接线与 systemd/OpenRC 服务文件安装（由后续集成批次完成）。
- 不执行 `make spec-archive`。
