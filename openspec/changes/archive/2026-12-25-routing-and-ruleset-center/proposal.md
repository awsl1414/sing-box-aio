# Proposal: routing-and-ruleset-center

## Why

`sing-box-aio` 已完成 M0 基础底座（`state.json` 单一事实状态模型、`app` 错误/退出码契约与 Cobra CLI 骨架），但缺少双端同源规则集解析、本地规则缓存同步、纯 Go WARP WireGuard 账号注册/导入以及服务端与客户端分流规则优先级引擎。按照 `docs/ARCHITECTURE.md` §5.4 与 M4 规划，需要先在 `internal/routing` 以纯 Go 标准库交付可独立验证的分流与规则集中心，供后续服务端/客户端渲染器、`sub-server` `/rules/<token>/` 托管及 `route` CLI/TUI 复用。

## What Changes

- 新增 `internal/routing/ruleset.go`（零外部依赖）：
  - 定义 17 个核心逻辑规则集（`private`、`privateip`、`cn`、`cnip`、`fakeip-filter`、`proxy`、`ads`、`ai`、`media`、`netflix`、`disney`、`youtube`、`telegramip`、`apple`、`microsoft`、`google`、`games`），实现 `dustinwin`（默认）、`metacubex`（内置备选）与 `custom`（`{tag}` 模板）到对称 `.srs`/`.mrs` URL 的映射。
  - 实现四档镜像解析：`github`、`jsdelivr`、`self-hosted`、`custom_url`。
  - 实现 `PresetRules(preset, blockAds)` 客户端三档预设（`minimal`、`balanced`、`full`）与 `RequiredLogicalSets(st)` 自动汇总。
- 新增 `internal/routing/cache.go`：
  - 实现 `SyncRulesets(ctx, st, opts)` 并发/批量本地缓存同步，支持 sidecar `.meta.json` 记录 `ETag`/`SHA256`/`UpdatedAt`、`If-None-Match` 增量跳过与 `.tmp` → `os.Rename` 原子替换（失败保旧缓存）。
  - 提供 `LocalSRSPath`、`LocalMRSPath`、`HasLocalCache` 路径与存在性辅助函数，供服务端 `initial_path` 与 `sub-server` `/rules/<token>/` 直接复用。
- 新增 `internal/routing/warp.go`：
  - 使用纯 Go `crypto/ecdh` X25519 生成密钥对并调用 Cloudflare WARP 注册接口解析 `local_v4`、`local_v6`、`client_id`（解码为 `[3]int` `reserved`）与 `endpoint`；支持注入 `http.Client` 与 endpoint URL。
  - 实现 `ImportWARP` 手动导入与校验，严禁硬编码任何默认或回退 WARP 账户/密钥。
- 新增 `internal/routing/rules.go`：
  - 提供 `ServerRules`、`CustomRules`、`ExternalOutbounds` 的幂等 CRUD（`Add`、`Delete`、`List`、`Move`）与参数校验（outbound tag 存在性、作用域、非空匹配条件、删除前引用保护）。
  - 实现 `EffectiveServerRules(st)` 与 `EffectiveClientRules(st)`，严格保证优先级链：`private`/`privateip` 保护 → 用户 `custom_rules`（按 `scope` 过滤）→ 服务端规则或客户端预设规则集 → `final` 兜底。
- 新增 `internal/routing/routing_test.go`：覆盖上述全部能力的表驱动单元测试与 `httptest.Server` 集成模拟测试。

## Non-Goals (Out of Scope)

- 不修改 `go.mod` / `go.sum`，不引入任何第三方依赖。
- 不修改 `internal/state`、`internal/app`、`internal/cli`、`cmd/`、`internal/render`、`internal/core`、`internal/protocol`、`internal/cert`、`internal/sys`、`.rulesync/`、`docs/` 或 `Makefile`。
- 不实现 `sbaio route` CLI 子命令、Bubble Tea v2 TUI 页面、`systemd timer` / `cron` 安装或 `sub-server` HTTP 路由（由后续渲染/CLI/系统集成批次接入）。
- 不执行 `make spec-archive` 归档操作。
