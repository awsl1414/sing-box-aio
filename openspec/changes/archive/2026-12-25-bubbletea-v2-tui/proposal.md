# Proposal: bubbletea-v2-tui

## Why

Batch 2 已交付 CLI 与 TUI 共享的应用编排层 `internal/service`（原子 Apply 流水线与全部领域动作），但 `cmd/sing-box-aio/main.go` 尚未挂载交互式终端界面，TTY 下直接运行 `sbaio` 仅输出占位提示。为实现 `docs/FEATURE_TREE.md` 与 `docs/ARCHITECTURE.md` 规定的 CLI/TUI 双一等公民体验，需要基于规划内现代 Charm v2 技术栈（`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`）交付完整功能对等的交互式 TUI 并挂载至主入口。

## What Changes

- 引入 Charm v2 官方依赖（`go.mod` / `go.sum`）：
  - `charm.land/bubbletea/v2`
  - `charm.land/bubbles/v2`
  - `charm.land/lipgloss/v2`
  - `charm.land/huh/v2`
  - 严禁引入任何旧版 v1 `github.com/charmbracelet/(bubbletea|bubbles|lipgloss|huh)` 依赖。
- 新增 `internal/tui/` 包：
  - `tui.go`：导出 `Options`（`StatePath`、`BuildInfo`、`Service`）与 `Run(ctx, opts)` 入口。
  - `theme.go`：基于 `charm.land/lipgloss/v2` 的自适应终端视觉主题、状态徽章（`RUNNING` / `STOPPED` / `WARN` / `ERR`）、顶栏/导航栏/卡片/底栏与响应式尺寸辅助。
  - `messages.go`：定义异步 `tea.Cmd` 消息与加载/通知状态。
  - `model.go`：顶层 Bubble Tea v2 `Model`（`Init`、`Update`、`View() tea.View`），管理 6 大功能视图切换、键盘导航、帮助浮层、异步刷新与错误/成功横幅。
  - `forms.go`：基于 `charm.land/huh/v2` 的交互表单/确认框构建器与状态驱动器（参数编辑、证书导入/Provider、规则添加、WARP 导入、GitLab/Telegram 配置、状态导入、卸载二次确认等）。
  - 模块化视图文件：
    - `view_dashboard.go`：宿主机/内核/Control API/协议端口/证书 14 天到期预警/订阅服务总览，支持未初始化一键 `Init` 与手动刷新。
    - `view_protocols.go`：8 协议完整管理（启停、参数编辑、凭据重置、Hy2 UDP 端口跳跃区间与 TUIC 额外端口增删）。
    - `view_certs.go`：统一证书看板（自签/ACME/Origin CA/`local`/`http`/`webdav`/`s3`）、重签 P-256 自签、Provider 与本地/远端导入、`Sync`/`Reload`、定时同步周期配置、协议绑定与安全删除。
    - `view_routing.go`：客户端三档预设（`minimal`/`balanced`/`full`）、`block_ads`/`final_policy`、规则集源/镜像/自定义模板与缓存同步、定时刷新、`cloudflared` 固定隧道、WARP 注册/导入/启停、服务端与自定义规则增删/排序、外部出口与 IP 策略。
    - `view_subscription.go`：基于 `internal/render` 的只读多格式预览（Sing-box 1.14+ JSON / Mihomo `.mrs` YAML / 分享 URI / Base64 / UTF-8 终端二维码），以及 `sub-server` 启停/轮换 Token/端口/TLS 与 GitLab/Telegram 配置和一键推送。
    - `view_core.go`：`sing-box` 安装/升级/启停/重启/重载/`check`/日志滚动预览、Control API 与 Dashboard 信息、状态导出/导入、`custom_override` 预览与带二次确认的卸载（保留配置 vs `--purge`）。
  - `tui_test.go`：使用注入的 `*service.Service`（mock/fake 依赖）驱动无头 `Model` 生命周期测试，验证视图渲染、键盘导航、异步动作触发、通知反馈与零 v1 Charm import 合规。
- 修改 `cmd/sing-box-aio/main.go`：在 `cli.Options.RunTUI` 中挂载 `tui.Run`。

### Non-Goals (Out of Scope)

- 不修改 `internal/cli/**`、`internal/service/**`、`internal/state/**`、`internal/app/**`、`internal/core/**`、`internal/protocol/**`、`internal/render/**`、`internal/subserver/**`、`internal/cert/**`、`internal/sys/**`、`internal/routing/**`、`internal/notify/**`、`scripts/**`、`.rulesync/**`、`docs/**` 与 `Makefile`。
- 不在 TUI 层实现私有业务逻辑或直接拼接配置。
- 不执行 `make spec-archive`。
