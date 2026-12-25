# Design: subscription-server-and-clients

## 技术选型与模块划分

1. **最小依赖边界**：
   - `gopkg.in/yaml.v3`：保证 Mihomo Meta YAML 由 Go 结构体/有序映射安全序列化，杜绝字符串拼接转义漏洞。
   - `github.com/skip2/go-qrcode`：纯 Go 生成 QR 矩阵，自行按每两行像素合并输出紧凑 UTF-8 半块字符（`▀`/`▄`/`█`/` `），兼容深浅终端且尺寸减半。
   - 其余 HTTP/TLS/ETag/Base64/JSON/并发控制均采用 Go 标准库。

2. **State 与 Cert 最小契约补齐**：
   - `state.SubServerConfig` 增加 `CertRef string \`json:"cert_ref"\``，保持对现有 `state.json` 向后兼容（缺省为空字符串）。
   - `cert.Manager.Bind(st, "sub-server", tag)` 支持 `self_signed` 与 `managed` 证书（拒绝由 sing-box 运行时托管、无本地 PEM 的原生 `provider`），同时在 `BoundTargets`、`enabledBoundTargets`、`clearCertRef` 中统一处理 `cert_ref` 与 `self_signed`。

3. **客户端双核渲染器（`internal/render/client_*.go`）**：
   - 抽取共享辅助层（节点列表构建、协议过滤、地址选择、证书 SHA-256 查找、`hop_ports` 规范化、规则集解析与 `self-hosted` URL 推导），避免 Sing-box / Mihomo / URI 三端漂移。
   - **Sing-box 1.14+ 严格零弃用**：
     - `tun` 入站严格省略 `stack`，使用 `address`、`auto_route: true`、`strict_route: true`；附带本地 `mixed` 入站。
     - `dns.servers` 全量使用对象格式（`local`、`https`、`fakeip`），`dns.optimistic: true`；`dns.rules` 使用 `evaluate` + `match_response` 实现防污染分流，并绑定 `fakeip-filter` 规则集。
     - 顶层 `http_clients` 定义显式客户端标签，并在 `route` 中设置 `default_http_client` 与 `default_domain_resolver`。
     - `route.rules` 首条为 `{"action": "sniff"}`，其后遵循 `private` → `custom_rules(client/both)` → 预设规则集 → `final`。
     - `hysteria2` 出站自动将 `20000:30000` 规范化为 sing-box 要求的 `20000-30000` 放入 `server_ports` 并省略冲突的 `server_port`，同时保留 `hop_interval` / `hop_interval_max` / `gecko` / `bbr_profile`。
     - 自签或托管证书节点使用 `tls.certificate_sha256: ["<64-hex>"]`，绝不默认 `insecure: true`。
     - `experimental.cache_file` 开启 `enabled`、`store_dns`、`store_fakeip`，严禁 `store_rdrc`。
   - **Mihomo Meta YAML**：
     - 使用 `yaml.v3` 输出结构化对象；`rule-providers` 全部 `format: mrs`、`behavior: domain|ipcidr`，镜像与 `routing.ResolveRuleset` 同源。
     - `proxy-groups` 按 `minimal`/`balanced`/`full` 预设动态生成 `Proxy`/`Auto`/`Fallback` 及独立服务组（`AI`/`Media`/`Telegram`/`Netflix`/`Disney`/`YouTube`/`Games`）。
     - `rules` 严格按 `private` → `custom_rules(client/both)` → 预设 → `MATCH` 排序。
   - **URI / Base64 / QR**：
     - 支持 `vless://`、`hysteria2://`、`anytls://`、`tuic://`、`vmess://`、`naive+https://`、`ss://`（ShadowTLS v3 插件参数）以及 `cloudflared` 优选节点。
     - `RenderBase64Subscription` 对换行拼接的 URI 执行标准 Base64 编码。

4. **独立 HTTP/TLS 订阅守护服务（`internal/subserver/`）**：
   - 使用 `sync.RWMutex` 缓存当前 `*state.State` 快照以及默认（无动态 `PublicBaseURL` 覆写）的预渲染订阅产物（`singbox.json`、`mihomo.yaml`、`links.txt`、`base64.txt`）；`Refresh(st)` 原子重建快照并替换缓存。
   - 当 `mirror == "self-hosted"` 且请求携带不同有效 `PublicBaseURL`（如 `behind_proxy` 模式从 `X-Forwarded-Proto`/`X-Forwarded-Host` 安全解析，校验证书/Host 非法字符防头注入）时，按推导出的 `PublicBaseURL` 动态渲染，确保下发的 `/rules/<token>/...` URL 立即可用。
   - `/rules/<token>/<name>.{srs|mrs}` 使用 `^[a-z0-9_-]+$` 严格校验规则名并校验 `filepath.Clean` 结果位于 `cache_dir` 之内，绝不暴露目录或接受路径穿越；按文件 `mtime`/`size` 与内容 SHA-256 缓存计算强 `ETag`，支持 `If-None-Match` 返回 `304`。
   - `GetCertificate` 按证书文件 `(path, mtime, size)` 轻量检测磁盘变更并热加载 `tls.Certificate`，同时以 `sync.RWMutex` 保障高并发安全。
   - 任何未匹配路径、错误方法或错误 token 统一返回最小化 `404 Not Found`。
