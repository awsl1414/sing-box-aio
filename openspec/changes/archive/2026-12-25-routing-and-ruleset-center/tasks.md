# Tasks: routing-and-ruleset-center

- [x] 1. 创建 OpenSpec 变更产物（`.openspec.yaml`、`proposal.md`、`specs/routing-and-ruleset-center/spec.md`、`design.md`、`tasks.md`）并通过 `make spec-validate` 校验。
- [x] 2. 实现 `internal/routing/ruleset.go`：17 个核心逻辑规则集、`dustinwin`/`metacubex`/`custom` 三种 Provider × 四种 Mirror 对称 `.srs`/`.mrs` 映射、`PresetRules` 三档预设与 `RequiredLogicalSets`。
- [x] 3. 实现 `internal/routing/cache.go`：`SyncRulesets` 并发拉取、sidecar `.meta.json`、`If-None-Match` 304 跳过、原子写入保旧缓存、`self-hosted` 防回环与 `LocalSRSPath`/`LocalMRSPath`/`HasLocalCache`。
- [x] 4. 实现 `internal/routing/warp.go`：纯 Go `crypto/ecdh` X25519 密钥生成、可注入 `http.Client`/URL 的 WARP 注册、`client_id` → `reserved [3]int` 解码、`ImportWARP` 校验，确保无硬编码回退账户。
- [x] 5. 实现 `internal/routing/rules.go`：`ServerRules`/`CustomRules`/`ExternalOutbounds` 幂等 CRUD、`Move` 重排、参数与引用校验，以及 `EffectiveServerRules`/`EffectiveClientRules` 优先级引擎。
- [x] 6. 编写 `internal/routing/routing_test.go` 表驱动单元测试，覆盖 Provider × Mirror 矩阵、预设与 `block_ads`、`httptest.Server` 缓存同步/304/失败保旧缓存、WARP 注册/解码/失败无回退、规则 CRUD/Move/双端优先级契约。
- [x] 7. 执行验证门禁：`gofmt -l .`、`make verify`、`go test -race ./...`，确认仅修改允许路径且未执行 `make spec-archive`。
- [x] 8. 在当前分支提交原子 Conventional Commit（`feat(m4): 实现双端同源规则集中心、本地缓存同步、WARP 注册与规则引擎`），保持工作树干净。
