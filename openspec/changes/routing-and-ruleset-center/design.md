# Design: routing-and-ruleset-center

## 1. 设计目标与约束

- **零外部依赖**：`internal/routing` 100% 使用 Go 标准库（`crypto/ecdh`、`crypto/rand`、`crypto/sha256`、`encoding/base64`、`encoding/hex`、`encoding/json`、`net`、`net/http`、`net/netip`、`net/url`、`os`、`path/filepath`、`slices`、`strings`、`sync`、`time`）。
- **无状态与单一事实源**：所有规则变更直接作用在调用方传入的 `*state.State` 上，不私自读写 `state.json` 或绕过 `internal/state.Store`。
- **sing-box 1.14+ 合规**：仅产出 `.srs` / `.mrs` 二进制规则集地址与本地 `initial_path` 缓存路径，不涉及已移除的 `geoip.db` / `geosite.db`；WARP 注册失败绝不回退到任何硬编码账户或密钥。

## 2. 逻辑规则集与双核对称映射（`ruleset.go`）

经核对上游仓库真实发布路径：

- **`dustinwin`（默认）**：`DustinWin/ruleset_geodata` 通过 Release `sing-box-ruleset` 和 `mihomo-ruleset` 分发二进制规则集：
  - `github`：`https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/<name>.srs` 与 `.../mihomo-ruleset/<name>.mrs`
  - `jsdelivr`：`https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@sing-box-ruleset/<name>.srs` 与 `...@mihomo-ruleset/<name>.mrs`
  - 注：由于 DustinWin 的 `.srs`/`.mrs` 资产发布在 Release 而非分支目录，生产环境推荐搭配 `github`/`custom_url`/`self-hosted`，而 `metacubex` 的 `sing`/`meta` 分支原生支持 `jsdelivr`。
  - 针对 `apple`、`microsoft`、`google` 三个逻辑名，DustinWin 仅提供 `apple-cn`、`microsoft-cn`、`google-cn`，因此映射至对应 `-cn` 规则集以保证语义准确。
- **`metacubex`（内置备选）**：`MetaCubeX/meta-rules-dat` 分支 `sing`（`.srs`）与 `meta`（`.mrs`）下的 `geo/geosite/*` 与 `geo/geoip/*`：
  - `github`：`https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/<path>.srs` 与 `/meta/geo/<path>.mrs`
  - `jsdelivr`：`https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/<path>.srs` 与 `@meta/geo/<path>.mrs`
  - `apple` / `microsoft` / `google` 对称映射为 `geosite/apple-cn` / `geosite/microsoft@cn` / `geosite/google-cn`，避免误将境外服务直连。
  - `fakeip-filter` 在 `MetaCubeX/meta-rules-dat` 中不存在对应文件；为避免静默 404 或丢失 NTP/局域网过滤语义，`metacubex` 模式下显式回退至 `DustinWin/ruleset_geodata` 的 `fakeip-filter.{srs,mrs}`，并在 `ResolvedRuleset.FallbackProvider` 中标注 `"dustinwin"`。
- **`custom`**：对 `RulesetConfig.CustomTemplates.SRS` / `.MRS` 执行 `{tag}` 占位符替换，支持 `github`（原样）、`jsdelivr`（仅对 `raw.githubusercontent.com` 自动重写）、`self-hosted`（统一由本机 `/rules/<token>/<tag>.{srs|mrs}` 托管）与 `custom_url`（前置镜像前缀）。
- **`self-hosted`**：`<trimRight(publicBaseURL, "/")>/rules/<token>/<logicalName>.{srs|mrs}`。
- **`custom_url`**：按 `prefix` 结尾是否为 `/`、`?` 或 `=` 拼接 `custom_mirror_prefix` 与原始 URL。

### 客户端三档预设（`PresetRules`）

- 所有档位统一包含 `private`、`privateip`、`fakeip-filter`、`cn`、`cnip`、`proxy`；`blockAds == true` 时在 `fakeip-filter` 之后、`cn` 与业务分流组之前插入 `ads`（`reject`）。
- `minimal`：`private`/`privateip` → `fakeip-filter` → (`ads`) → `cn`/`cnip` → `proxy`
- `balanced`（默认）：在 `minimal` 基础上增加独立 `ai`、`media`、`telegram`（`telegramip`）分组。
- `full`：细分 `ai`、`netflix`、`disney`、`youtube`、`media`、`telegram`（`telegramip`）、`games`、`apple`、`microsoft`、`google`、`cn`/`cnip`、`proxy`。

`RequiredLogicalSets(st)` 汇总客户端预设 + 已启用 `ServerRules` + 已启用 `CustomRules` 引用的全部逻辑规则集名，去重并按字典序返回。

## 3. 本地缓存同步（`cache.go`）

- 默认缓存目录 `/var/lib/sing-box-aio/rulesets`（`DefaultCacheDir`）。
- 文件布局：`<cacheDir>/<tag>.srs`、`<cacheDir>/<tag>.mrs` 及对应 sidecar `<cacheDir>/<tag>.<ext>.meta.json`（含 `tag`、`format`、`url`、`etag`、`sha256`、`size`、`updated_at`）。
- 防回环保护：若 `state.Routing.Ruleset.Mirror == "self-hosted"`，同步器在拉取上游时自动改用 `github` 源，避免本机请求自己的 `/rules/<token>/` 形成死循环。
- 增量与原子性：
  - 非 `Force` 且本地缓存有效、sidecar URL 匹配且含 `ETag` 时携带 `If-None-Match`；收到 `304 Not Modified` 直接标记 `not_modified` 并保留旧文件。
  - 收到 `200 OK` 后先读取响应体（上限 64 MiB，拒绝空文件）并计算 SHA-256；若内容与本地一致且 URL 未变则跳过落盘。
  - 变更内容写入同目录临时文件 → `Chmod(0644)` → `Sync()` → `Close()` → `os.Rename` 原子替换，随后原子更新 `.meta.json`；任何失败均清理临时文件并保留旧缓存。
- 标签安全校验：`ValidateRulesetTag` 拒绝空串、`.`、`..`、`/`、`\`、空白及 NUL 字节，防止路径穿越。
- 错误汇总：单个文件失败不阻塞其他文件同步；所有任务结束后在返回 `SyncReport` 的同时返回聚合错误。

## 4. 纯 Go WARP 注册与导入（`warp.go`）

- 密钥生成：`ecdh.X25519().GenerateKey(rand.Reader)`，使用标准 Base64 编码（WireGuard 协议要求）。
- 注册接口：默认 `https://api.cloudflareclient.com/v0a2158/reg`（可通过 `WARPRegisterOptions.EndpointURL` 与 `HTTPClient` 注入用于测试）。
- `client_id` 解码：`DecodeWARPReserved` 将标准 Base64 字符串解码为恰好 3 字节并转换为 `[3]int`。
- 地址规范化：裸 IPv4 补 `/32`、裸 IPv6 补 `/128`，并通过 `net/netip` 校验地址族合法性。
- **零硬编码回退**：任何注册请求失败、HTTP 错误、JSON 异常或关键字段缺失均直接返回显式错误并提示使用 `ImportWARP` 手动导入；代码中不包含任何默认/公共私钥或账户凭据。
- `ImportWARP`：严格校验私钥（Base64 解码 32 字节且为有效 X25519 私钥）、`localV4`（必填）、`localV6`（可选）、`endpoint`（合法 `host:port` 与端口范围）和 `reserved`（每字节 `0..255`）。

## 5. 双端规则引擎与外部出口（`rules.go`）

- 保留出站标签：`direct`、`block`、`reject`、`proxy`、`warp`。
  - `AddExternalOutbound` 禁止使用保留标签，避免覆盖内置语义。
  - `DeleteExternalOutbound` 在目标标签仍被任意 `ServerRule` 或 `CustomRule` 引用时拒绝删除，防止产生悬空引用。
  - 所有 `Delete*` 在目标不存在时静默返回 `nil`，保证幂等。
  - 所有 `Add*` 在相同 `Tag`/`ID` 已存在时原地更新（upsert），保证幂等无重复。
  - 所有 `Move*(id, index)` 校验元素存在性与 `0 <= index < len`，原地重排。
- 规则校验：
  - `ServerRule` 与 `CustomRule` 必须有非空 `ID`、至少一项非空匹配条件（`RuleSets`/`Domains`/`IPCIDRs`）与合法 `Outbound`。
  - `CustomRule.Scope` 仅允许 `server`、`client`、`both`。
  - `server`/`both` 作用域引用 `warp` 时要求 `st.Routing.WARP.Enabled == true`。
- 有效规则链契约：
  - `EffectiveServerRules(st)`：`private`/`privateip` 保护（`direct`）→ 已启用的 `custom_rules`（`scope` 为 `server` 或 `both`）→ 已启用的 `server_rules` → `final`（`direct`）。
  - `EffectiveClientRules(st)`：`private`/`privateip` 保护（`direct`）→ 已启用的 `custom_rules`（`scope` 为 `client` 或 `both`）→ 客户端预设规则集（跳过已前置的 `private` 以及仅作用于 DNS 层的 `fakeip-filter`）→ `final`（`client_profile.final_policy`，空值默认 `proxy`）。
