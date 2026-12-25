# 变更提案：初始化端口全面真随机高端口化（保留 VLESS-Reality 默认 443 优先）

## Why

早期 M0 阶段在 `state.DefaultState()` 与 `internal/service` 中留下了规律性的固定默认端口（`14443 / 18443 / 28443 / 38443 / 48443 / 58443 / 39481`）与固定跳跃区间（`20000:30000`）。全网部署若统一暴露同一组端口与跳跃段，会形成明显的节点指纹特征，同时 `VLESS-Reality` 在 443 被占用时固定顺序回退至 `14443` 也会产生可预测模式。

本次变更保留 `VLESS-Reality` 默认优先使用最自然的 HTTPS 标准端口 `443`，并将其他直连协议、订阅服务端口、`Hysteria2` UDP 跳跃区间、CDN 回源默认端口与冲突建议端口全面迁移为基于 `crypto/rand` 的真随机空闲高端口分配，同时严格保持用户显式指定任意固定端口与显式冲突决策契约不变。

## What Changes

1. **状态层默认端口真随机化（`internal/state/defaults.go`）**
   - 保留 `VLESSReality.Port = 443`。
   - `Hysteria2`、`AnyTLS`、`TUICv5`、`Naive`、`ShadowTLSSS2022` 与 `Subscription.Server.Listen` 全部改为从 `10000..60000`（避开常见保留端口）通过 `crypto/rand` 生成互不冲突的真随机高位端口。
   - `Hysteria2.HopPorts` 从高位段真随机生成宽度 `5000..10000` 的 UDP 跳跃区间（起点 `20000..49000`，确保不覆盖 `Hysteria2.Port` 与 `TUICv5.Port`，格式 `"start:end"`）。
   - `VMessWS.Port` 从 Cloudflare HTTP 兼容回源端口池（`8080, 8880, 2052, 2082, 2086, 2095`）随机选取；`VLESSHTTPUpgradeECH.Port` 从 Cloudflare HTTPS 兼容回源端口池（`2053, 2083, 2087, 2096, 8443`）随机选取。
2. **服务层移除固定回退并对齐空闲探测（`internal/service/ports.go`、`internal/service/service.go`）**
   - 移除 `fallbackVLESSStartPort = 14443` 固定顺序回退。
   - `VLESS-Reality` 默认 `443` 被占用或任何用户显式指定的端口被占用时，严格返回 `port_in_use` + `*InitPortConflictError`（绝不静默改配），其 `SuggestedPort` 由 `crypto/rand` 在 `10000..60000` 中随机分配宿主机空闲高端口。
   - 未显式指定的随机默认端口（`Hysteria2`、`AnyTLS`、`sub-server`）在初始化及预检时直接结合 `portAvailableFunc` 实时探测，撞车即随机重抽空闲端口，避免无意义的假冲突。
   - 当 `Hysteria2` 端口因显式传参或授权冲突调整而落入 `HopPorts` 区间时，自动重新生成不重叠的高位跳跃区间。
3. **CLI、TUI 与架构文档同步**
   - 更新 `internal/cli/init_status.go` 标志说明与 `internal/tui/view_dashboard.go`、`internal/tui/help.go` 部署表单提示（取消预填固定端口 `18443/28443/39481`）。
   - 同步更新 `docs/ARCHITECTURE.md` 与 `docs/FEATURE_TREE.md`。
4. **测试与回归覆盖**
   - 更新 `internal/state/state_test.go` 验证默认端口范围、互不冲突、跳跃区间合法性与真实随机性。
   - 更新 `internal/service/`、`internal/cli/`、`internal/tui/` 中依赖旧硬编码默认端口的断言，新增 443 被占建议真随机高端口及显式被占端口严格报错的回归测试。
