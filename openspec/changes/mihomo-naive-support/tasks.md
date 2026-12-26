# 实施任务清单：mihomo-naive-support

- [x] 1. 在 `internal/render/client_mihomo.go` 的 `buildMihomoProxies` 中实现 `NaiveProxy`（`type: naive`）标准渲染并接入双栈与自动测速/故障转移/节点选择策略组
- [x] 2. 更新 `internal/protocol/readiness.go` 中 `naive` 的 `ClientSupport` 与 `CompatNote`
- [x] 3. 更新 `internal/tui/view_protocols.go`、`docs/FEATURE_TREE.md` 与 `README.md` 中所有过时的“Clash/Mihomo 不支持 NaiveProxy”表述
- [x] 4. 在 `internal/render/client_test.go` 补充 `NaiveProxy` Mihomo 渲染严格单测（`quic`/`https`、双栈分离、协议过滤、未启用跳过、公信 CA 无指纹）
- [x] 5. 新增 `internal/render/mihomo_live_test.go`，支持在存在 `MIHOMO_BIN` 或 `PATH` 中 `mihomo` 时执行真机 `mihomo -t` 校验
- [x] 6. 在 `internal/protocol/readiness_test.go` 同步更新 `naive` 的 `ClientSupport` / `CompatNote` 断言
- [x] 7. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 Linux amd64 交叉构建校验并提交
