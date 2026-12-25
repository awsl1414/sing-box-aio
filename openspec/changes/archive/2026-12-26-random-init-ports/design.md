# 技术设计：初始化端口全面真随机高端口化

## 1. 端口分配原语集中于 `internal/state`

在 `internal/state/defaults.go` 中导出单一事实源常量与辅助函数，供 `state.DefaultState()` 与 `internal/service/ports.go` 复用：

- `RandomPortMin = 10000`、`RandomPortMax = 60000`
- `commonReservedPorts`：避开 `10000..60000` 内常见管理面板、数据库与消息队列端口（如 `10000`、`10050`、`10051`、`10080`、`11211`、`15672`、`16010`、`25565`、`27017..27019`、`28017`、`50000`）。
- `CloudflareHTTPOriginPorts = []int{8080, 8880, 2052, 2082, 2086, 2095}`
- `CloudflareHTTPSOriginPorts = []int{2053, 2083, 2087, 2096, 8443}`
- `RandomHighPort(exclude map[int]struct{}) (int, error)`：通过 `crypto/rand` 生成 `[RandomPortMin, RandomPortMax]` 内非保留且不在 `exclude` 中的随机端口；优先随机采样，极端高占用场景下从随机起点线性扫描兜底。
- `RandomHopPortRange(exclude ...int) (string, error)`：从起点 `20000..49000`、宽度 `5000..10000` 随机生成 UDP 跳跃区间（确保 `end <= 59000` 且不包含 `exclude` 中的任何端口，格式化为 `"start:end"`）；若随机采样未命中则进行确定性回退扫描，确保对任意两个排除端口均能返回合法区间。
- `pickRandomPort(pool []int) (int, error)`：从 Cloudflare 兼容回源端口池中通过 `crypto/rand` 均匀抽取。

`DefaultState()` 中 6 个直连/订阅端口（`Hysteria2`、`AnyTLS`、`TUICv5`、`Naive`、`ShadowTLSSS2022`、`Subscription.Server.Listen`）共享同一个 `usedPorts` 集合，确保跨协议、跨传输层完全互不冲突；`Hysteria2.HopPorts` 排除 `Hysteria2.Port` 与 `TUICv5.Port`。

## 2. 初始化端口解析与冲突检测策略（`internal/service`）

在 `internal/service/ports.go` 中将端口准备逻辑拆为两步并在 `CheckInitPorts` 与 `Init` 中共同复用：

1. **应用显式端口与重抽未指定随机端口（`resolveInitPorts`）**
   - 校验并写入用户显式指定的端口（`opts.VLESSPort`、`opts.HY2Port`、`opts.AnyTLSPort`、`opts.SubPort`）。
   - 将显式端口以及默认固定 `VLESS-Reality`（`443/tcp`）加入已占 `reserved` 集合。
   - 对于**未显式指定**的随机默认项（`hysteria2`、`anytls`、`sub-server`）：若当前随机值不与 `reserved` 撞车且 `portAvail(network, port)` 可用则保留；否则在 `10000..60000` 中通过 `crypto/rand` 重抽空闲端口（同时避开 `commonReservedPorts` 与 `reserved`）。若宿主机极度拥挤导致无法在池中找到空闲端口，则保留原值交由后续冲突检测返回 `no_available_port`。
   - 调用 `ensureHysteria2HopPortsNoOverlap(st)` 检查并修复 `Hysteria2.HopPorts` 与 `Hysteria2.Port` / `TUICv5.Port` 的任何重叠（包括用户显式传入 `--hy2-port` 或授权冲突调整后的场景）。
2. **冲突检测与真随机空闲建议（`detectInitPortConflicts` / `suggestInitFreePort`）**
   - 移除 `fallbackVLESSStartPort = 14443` 与顺序扫描分支。
   - `suggestInitFreePort` 先进行最多 64 次纯随机 `crypto/rand` 采样（避开 `commonReservedPorts` 与同传输层 `reserved`），全部命中占用后再从随机偏移执行 `10000..60000` 线性扫描，最终兜底 `1024..65535`。
   - 当 `AutoResolvePorts == true` 且 `hysteria2` 被改配时，再次调用 `ensureHysteria2HopPortsNoOverlap(st)` 确保跳跃段不覆盖新端口。

## 3. CLI / TUI / 文档一致性

- CLI：`internal/cli/init_status.go` 中 `--hy2-port`、`--anytls-port`、`--sub-port` 说明改为「留空自动分配随机高端口」，`--vless-port` 保持「默认 443，若被占用将提示冲突并由你选择」。
- TUI：`openInitForm` 不再预填 `18443`、`28443`、`39481`（也清空 `vlessPort` 初值使 Placeholder `留空默认 443` 可见）；`openInitPortEditForm` 对非冲突且未显式指定的 `hysteria2` / `anytls` / `sub-server` 留空并显示 `留空自动分配随机高端口`。
- 文档：更新 `docs/ARCHITECTURE.md`（状态样例与初始化预检描述）和 `docs/FEATURE_TREE.md`。

## 4. 风险与权衡

- **Linux 临时端口段重叠（`32768..60999`）**：任务要求范围为 `10000..60000`，初始化时通过实时 `portAvail` 探测规避正在使用的端口；后续运行时仍支持用户随时指定任意端口或随机换端口。
- **单测稳定性**：所有涉及 `DefaultState()` 与 `SuggestedPort` 的测试不再断言具体固定数值（如 `14443`、`18443`、`28443`、`39481`），而是断言范围、无冲突、与动态读取的 `state.json` 一致，以及多次采样具有随机性。
