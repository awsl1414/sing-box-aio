# Design: core-runtime-and-default-protocols

## 上下文与目标

本变更在 M0 基线（`internal/state`、`internal/app`）之上实现三个纯 Go 标准库领域包：`internal/core`、`internal/protocol` 与 `internal/render`（服务端渲染 + `custom_override`），供后续 M1/M2/M3/M4 的原子生效流水线、CLI/TUI 与订阅服务直接调用。

## 关键技术设计

### 1. `internal/core` 内核管理与 API 客户端

- **命令执行抽象**：定义 `CommandRunner` 接口（默认实现基于 `os/exec.CommandContext`），使 `Version` 与 `Check` 可在单元测试中完全离线注入。
- **版本探测与校验**：解析 `sing-box version` 首行语义版本（兼容 `v` 前缀与预发布后缀，如 `1.15.0-beta.6`），严格比较主/次/修订号 `>= 1.14.0`。
- **Releases 安装与原子替换**：
  - 支持注入 `HTTPClient`、`ReleasesBaseURL` 与 `GOOS`/`GOARCH`，通过 GitHub Releases API 拉取 release 列表（默认 `https://api.github.com/repos/SagerNet/sing-box/releases`）。
  - 匹配 `sing-box-<ver>-linux-<arch>.tar.gz`；若存在同名 `.sha256` / `checksums.txt` 资产则下载并校验 SHA256。
  - 从 tar.gz 安全提取目标 `sing-box` 文件（拒绝路径穿越与超大单文件），写入目标目录临时文件、`Chmod(0755)`、`Sync()` 后通过 `os.Rename` 原子替换目标 `binary_path`，失败时自动清理临时文件而不破坏旧二进制。
- **零弃用 `Check` 门禁**：执行 `sing-box check -c <configPath>`，除检查退出码外，按行扫描 stdout 与 stderr；一旦命中 `deprecated` / `DEPRECATED` / `FATAL`（大小写不敏感匹配）即返回 `app.ValidationError("core_check_failed", ...)`。
- **纯 Go 凭据生成**：
  - `GenerateRealityKeypair`：基于 `crypto/ecdh.X25519()` 生成并输出 unpadded base64url 的 `(privateKey, publicKey)`。
  - `GenerateUUID`：基于 `crypto/rand` 生成 RFC 4122 UUIDv4。
  - `GenerateSS2022Key`：按 `method` 生成 16 或 32 字节标准 Base64 密钥。
- **原生 Control API 客户端**：`APIClient` 使用 `net/http.Client`（可配置超时）与 `context.Context`，统一在请求头附加 `Authorization: Bearer <secret>`，封装 `Version`（`GET /version`）、`Connections`（`GET /connections`）、`ReloadConfigs`（`PUT /configs?force=true`）与 `Proxies`（`GET /proxies`）。

### 2. `internal/protocol` 八协议注册表

- **描述符契约**：`Descriptor` 结构体统一暴露元数据与操作函数：`Name`、`DisplayName`、`DefaultGroup`（`primary` / `extension`）、`Transport`（`tcp` / `udp` / `both`）、`RequiresCert`、`CertMustNotBeEd25519`、`RequiredPorts`、`Validate`、`BuildServerInbounds`、`ResetCredentials`。
- **解耦证书解析**：`CertResolver` 接口接收 `certRef string` 并返回 `ResolvedCert`（`ProviderTag` 或 `CertPath`/`KeyPath` + `SNI`）。当 `CertResolver` 无法解析或为空时返回明确错误，不直接依赖 `internal/cert`。
- **协议映射细节（对齐 `SagerNet/sing-box v1.14.11` 源码）**：
  - `vless_reality`：TCP，`xtls-rprx-vision`，`tls.reality`（`handshake.server`, `handshake.server_port: 443`, `private_key`, `short_id: [...]`）。
  - `hysteria2`：UDP，`obfs` 支持 `gecko`（含可选 `min_packet_size`/`max_packet_size`）与 `salamander`，输出 `bbr_profile`；强制非 Ed25519。
  - `anytls`：TCP，标准 TLS，开启 `server.ktls_enabled` 时输出 `min_version: "1.3"`、`kernel_tx: true`、`kernel_rx: true`。
  - `tuic_v5`：UDP，ALPN `["h3"]`，`congestion_control: "bbr"`；`RequiredPorts` 同时报告主端口与 `extra_ports`。
  - `vmess_ws`：TCP，`transport: {"type": "ws", "path": ...}`，可选 TLS（含 kTLS）。
  - `naive`：TCP/Both（`quic: true` 时 `network: ["tcp", "udp"]`，否则 `["tcp"]`），`users` 使用 `username` + `password`。
  - `shadowtls_ss2022`：TCP，生成双 inbound：`shadowtls`（v3, `strict_mode: true`, `detour: "shadowsocks-in"`）与无监听端口的 `shadowsocks`（2022 方法）。`RequiredPorts` 仅返回外层 TCP 端口。
  - `vless_httpupgrade_ech`：TCP，`transport: {"type": "httpupgrade", "path": ..., "host": ...}`，开启 `ech_enabled` 时输出 `tls.ech: {"enabled": true}`，开启 `server.ktls_enabled` 时启用 kTLS。
- 所有 inbound 严禁包含 `sniff`、`sniff_override_destination`、`domain_strategy`。

### 3. `internal/render` 服务端渲染与 RFC 7396 合并

- **Top-level Schema**：`"$schema": "https://sing-box.sagernet.org/schema.json"`。
- **Certificate Providers 规范化**：
  - `state` 中的 `key_type: "ecdsa-p256"` / `"ecdsa-p384"` / `"rsa-2048"` / `"rsa-4096"` 映射为 `sing-box` 1.14 ACME 枚举 `"p256"` / `"p384"` / `"rsa2048"` / `"rsa4096"`。
  - `state` 中的 `type: "cloudflare_origin_ca"` 映射为 `sing-box` 官方类型 `"cloudflare-origin-ca"`，并使用 `request_type: "origin-ecc"` / `"origin-rsa"`。
  - 统一使用 `domain`（数组）而非 `domains`，并二次拦截任何 `ed25519`。
- **DNS 与 HTTP Client**：
  - `dns.servers` 使用对象格式 `{"type": "local", "tag": "dns-local"}` 与 `{"type": "https", "tag": "dns-remote", "server": "1.1.1.1"}`，开启 `optimistic: true`。
  - `http_clients` 声明 `{"tag": "http-client-direct", "detour": "direct"}`，并在 `route.default_http_client` 中显式引用。
- **WARP Endpoint**：
  - `routing.warp.enabled` 为 true 时必须具备非空 `private_key` 与至少一个本地地址（`local_v4`/`local_v6`），严禁硬编码默认回退账户。
  - 生成顶层 `endpoints`（`type: "wireguard"`），`peers` 使用 `tag` 字段且严禁输出 `allowed_ips`。
- **Route 规则优先级**：
  1. `{"action": "sniff"}`
  2. `{"action": "resolve", "strategy": ipStrategy, "route_only": true}`（当 `ip_strategy` 非空）
  3. 私有地址保护：`{"ip_is_private": true, "action": "route", "outbound": "direct"}`
  4. `custom_rules`（`enabled == true` 且 `scope` 为 `server` 或 `both`）
  5. `server_rules`（`enabled == true`）
  - 引用的规则集自动生成 `type: "remote"`、`format: "binary"`、`url`（`.srs`）与 `initial_path`（指向 `cache_dir`）。
- **Experimental**：
  - 按 `core.api.enabled` 输出 `clash_api`（`external_controller`、`secret`、可选 `external_ui`）。
  - 固定输出 `cache_file: {"enabled": true, "store_dns": true}`（严禁 `store_rdrc`）。
- **`custom_override` 合并（`override.go`）**：严格遵循 RFC 7396，深拷贝后递归合并 object，`null` 删除键，标量/数组直接替换，序列化为缩进 JSON 输出。
- **原子性与回滚**：二进制替换与配置预检均遵循临时文件写入 + 校验 + 原子 rename + 失败清理回滚原则，确保宿主机既有状态不被破坏。
