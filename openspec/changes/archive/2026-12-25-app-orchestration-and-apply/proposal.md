# Proposal: app-orchestration-and-apply

## Why

Batch 1 已交付 `state`、`core`、`protocol`、`render`（服务端渲染）、`cert`、`sys`、`routing`、`notify` 等基础领域包，但尚缺乏供 CLI 与 TUI 100% 共享的统一应用编排层与原子配置生效流水线。由于 `internal/core`、`internal/protocol`、`internal/render`、`internal/cert`、`internal/notify` 均已依赖 `internal/app` 作为全局错误与 JSON 响应基座，为彻底消除 Go import cycle 且避免修改既有领域包，经协调批准在独立包 `internal/service` 中实现全部应用编排逻辑与原子事务。

## What Changes

- 新增 `internal/service` 包（仅使用 Go 标准库与现有 `internal/*` 包）：
  - `apply.go`：实现核心 **Atomic Apply Pipeline**（状态校验 → 服务端 `sing-box 1.14+` 配置渲染与规则集同源 URL 注入 → 临时文件写入与 `sing-box check` 零弃用预检 → 线上配置备份与 `os.Rename` 原子替换 → `state.json` 原子落盘 → 最小权限防火墙同步 → 服务热重载/重启与运行态探活 → 任意后续步骤失败自动回滚配置/状态/防火墙/服务 → 订阅缓存刷新钩子）。
  - `service.go`：实现 CLI 与 TUI 100% 共享的 `Service` 业务编排服务与 `Deps` 依赖注入结构，提供开箱即用的 `NewDefaultService(statePath)`，并以 `SubscriptionRefresher` / `SubscriptionRenderer` 钩子接口解耦并行开发中的 `sub-server` 与客户端渲染器。覆盖：
    - `Init` 一键初始化与 `Status` 全景状态聚合
    - 协议列表/启停/参数设置/凭据重置与端口、UDP 端口跳跃联动防火墙
    - 统一证书中心（看板、体检、自签、Provider 增删列、本地/远端导入、增量同步+热重载+Telegram 告警、外部续期回调重载、定时任务、协议绑定与安全移除）
    - 原生 `cloudflared` 固定隧道管理
    - 双端分流预设、规则集源/镜像、本地缓存同步与定时刷新、服务端/自定义规则增删列移动、客户端选项、WARP 注册/导入/启停、外部出口与 IP 策略
    - 内核安装/升级/启停/重启/重载/静态预检/日志、Control API 启停与 Dashboard 信息
    - 订阅服务启停/轮换 Token/端口/TLS 与 GitLab / Telegram 配置与推送
  - `uninstall.go`：实现幂等卸载与系统恢复（停止并移除服务单元与定时任务、防火墙专属表/链零残留清理、删除生成配置与 `.bak`/`.tmp`；默认保留 `state.json` 与证书，`Purge: true` 时彻底清理）。
  - `service_test.go`：基于 fake/mock 依赖与 `t.TempDir()` 的高覆盖率离线单元测试。

### Non-Goals (Out of Scope)

- 不修改 `internal/app/errors.go` 与 `internal/app/response.go`。
- 不修改 `go.mod`、`go.sum`、`cmd/`、`internal/state/`、`internal/cli/`、`internal/core/`、`internal/protocol/`、`internal/render/`、`internal/subserver/`、`internal/cert/`、`internal/sys/`、`internal/routing/`、`internal/notify/`、`scripts/`、`.rulesync/`、`docs/`、`Makefile`。
- 不实现客户端订阅渲染、独立 `sub-server` 服务、Cobra CLI 命令与 Bubble Tea v2 TUI 界面。
- 不执行 `make spec-archive`。
