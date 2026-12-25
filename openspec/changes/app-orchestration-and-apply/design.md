# Design: app-orchestration-and-apply

## 上下文与包定位决策

Batch 1 中 `internal/core`、`internal/protocol`、`internal/render`、`internal/cert`、`internal/notify` 均已 import `internal/app`（复用 `app.AppError` 与 `app.JSONResponse`），导致 `internal/app` 无法反向 import 这些领域包（Go 编译器禁止 import cycle）。

经 coordinator 确认，采用独立编排包 `internal/service/`：
- 保持 `internal/app/errors.go`、`internal/app/response.go` 原样不动，作为全局错误码与 JSON 信封基座；
- `internal/service/` 直接复用 `internal/app`、`internal/state`、`internal/core`、`internal/protocol`、`internal/render`、`internal/cert`、`internal/sys`、`internal/routing`、`internal/notify`，零胶水适配层、零修改受保护路径；
- 对并行开发中尚未合入的 `internal/subserver` 与客户端渲染器（`internal/render/client_*`），保留 `SubscriptionRefresher` 与 `SubscriptionRenderer` 接口钩子，供 Batch 3 在 `cmd/` / `internal/cli/` 一步装配。

## 关键架构设计

### 1. 依赖注入与默认装配（`Deps` & `NewDefaultService`）

`Service` 通过 `Deps` 持有全部外部交互边界：
- `Store`（`StateStore` 接口，`*state.Store` 直接满足）
- `Core`（`CoreManager` 接口，`*core.Manager` 直接满足）
- `Cert`（`CertManager` 接口，`*cert.Manager` 直接满足）
- `Registry`（`*protocol.Registry`）
- `SysRunner`（`sys.Runner`）
- `ServiceManager`（`sys.ServiceManager`）
- `ScheduleManager`（`sys.ScheduleManager`）
- `Firewall`（`sys.FirewallManager`）
- `APIClientFactory`（按 `state.Core.API` 构造 `ControlAPI`）
- `GitLabFactory` / `TelegramFactory`（按配置构造 `GitLabPusher` / `TelegramSender`）
- `SubRefresher` / `SubRenderer`（订阅服务缓存刷新与客户端渲染解耦钩子）
- 可注入纯函数钩子：`SelfSign`、`RenderServer`、`SyncRulesets`、`RegisterWARP`、`ProbeHost`、`HealthProbe`、`Now`

`NewDefaultService(statePath string)` 自动探测 `sys.DetectInitSystem` 并构造 `ServiceManager`、`ScheduleManager`、`FirewallManager`（非 Linux 或缺少工具时优雅置 `nil`，仅在真正需要宿主机执行时报错，避免启动 panic），其余领域包均装配真实默认实现。

### 2. 原子 Apply 流水线与回滚状态机（`apply.go`）

`Apply(ctx, st)`（内部调用 `ApplyWithOptions(ctx, st, ApplyOptions{})`）按严格顺序执行：
1. `st.Validate()` 预检；
2. 构造 `certResolverAdapter`（封装 `CertManager.ResolveCertRef` 实现 `protocol.CertResolver`）与同源 `RuleSetURLs`（通过 `routing.ResolveRuleset` 解析，保证服务端 `.srs` URL 与本地缓存同步完全同源无漂移），调用 `RenderServer` 生成 JSON；
3. 在 `configPath` 同目录写入 `<configPath>.tmp`（`0640`、fsync），调用 `Core.Check(ctx, tmpPath)`；失败即删除 `.tmp` 并返回校验错误，**绝不修改线上 `config.json` 与 `state.json`**；
4. 捕获旧 `state`（若存在）与旧 `config.json`（若存在则原子备份至 `<configPath>.bak`）；
5. `os.Rename(tmpPath, configPath)` 原子替换，随后 `Store.Save(st)` 落盘 `state.json`（若失败则还原 `config.json` 并中止）；
6. 若配置了 `Firewall`，调用 `Firewall.Apply(ctx, sys.BuildFirewallPlan(st))`（失败则触发回滚）；
7. 若未设置 `SkipReload` 且配置了 `ServiceManager`：查询 `sing-box` 服务状态；若已处于 `active`，先尝试 `Reload`，失败则回退 `Restart`，再执行 `HealthProbe` 校验运行态；若重启或探活失败，执行完整回滚：
   - 还原 `<configPath>.bak` → `config.json`（若之前无文件则删除新文件）；
   - 还原旧 `state.json`；
   - 重同步旧防火墙计划；
   - 若旧服务存在配置则尝试 `Restart` / `Reload`；
   - 返回携带 `rolled_back` 明细的 `app.SystemError("apply_rollback", ...)`；
8. 若配置了 `SubRefresher`，调用 `Refresh(ctx, st)`；刷新失败记入 `Warnings` 而不回滚健康的 `sing-box`。

### 3. 证书同步、重载与 Telegram 告警闭环

- `CertSync(ctx, tag, opts)` 同步单张或全部托管证书后，**无论成败都原子保存 `state.json`**（持久化 `last_sync_at`/`last_error`/`etag`/`sha256`）。
- 存在 `Changed && NeedsReload` 的证书时调用 `CertReload(ctx)`：先渲染当前状态至临时文件执行 `sing-box check`，校验通过后重载 `sing-box`（以及绑定自签证书且启用中的 `sing-box-aio-sub`）。
- 当 `st.Subscription.Telegram.Enabled` 时，发送变更通知、失败告警以及到期剩余天数 `<= WarnBeforeDays` 的健康预警；告警发送异常记录到报告中而不回滚有效证书更新。

### 4. 卸载清理与安全边界（`uninstall.go`）

- 尽力加载 `state.json` 解析自定义路径；若缺失或损坏仍回退默认路径完成清理。
- 依次移除 `sing-box` / `sing-box-aio-sub` 服务、`cert-sync` / `ruleset-sync` 定时任务、防火墙独占命名空间、生成的 `config.json`/`.bak`/`.tmp`。
- 默认保留 `state.json`、证书目录与规则集缓存；仅 `Purge: true` 时彻底删除上述数据。
- 所有操作幂等，单项失败继续执行剩余清理并在最终汇总错误与详细清理清单。
