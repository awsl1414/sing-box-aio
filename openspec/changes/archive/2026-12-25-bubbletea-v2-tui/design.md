# Design: bubbletea-v2-tui

## Context

`internal/service` 已提供覆盖 `docs/FEATURE_TREE.md` 全部能力的事务化编排方法；`internal/render` 已提供双端订阅（Sing-box 1.14+ JSON、Mihomo `.mrs` YAML、分享 URI、Base64、UTF-8 终端二维码）只读渲染函数。`cmd/sing-box-aio/main.go` 通过 `cli.Options.RunTUI` 预留了无耦合挂载点，确保与并行工位 `b3-cli-full` 写入路径完全隔离。

## Architectural Decisions

### 1. Charm v2 API 规范
- 使用 `charm.land/bubbletea/v2`：`Model.View()` 返回 `tea.View`（`v := tea.NewView(content); v.AltScreen = true`）；按键事件统一处理 `tea.KeyPressMsg`；运行程序时传入 `tea.WithContext(ctx)`。
- 使用 `charm.land/bubbles/v2/spinner` 表达异步操作加载态，使用 `charm.land/bubbles/v2/viewport` 承载可滚动日志/订阅/JSON 预览。
- 使用 `charm.land/lipgloss/v2` 构建统一主题、徽章、边框与响应式布局，按 `tea.WindowSizeMsg` 动态计算卡片宽度与视口尺寸，窄终端下自动降级为单列/紧凑排版。
- 使用 `charm.land/huh/v2` 构建覆盖式交互表单与二次确认弹窗（`huh.Form` 内嵌于顶层 `Model` 的 Update/View 循环，不另起子程序），支持 `Esc` 取消返回。

### 2. 严格的单向依赖与无业务耦合
- 所有写操作（`Init`、`Proto*`、`Port*`、`Cert*`、`TunnelCloudflared*`、`Route*`、`Core*`、`Sub*`、`Apply`、`Uninstall`）均封装为异步 `tea.Cmd`，统一调用 `m.svc.*`。
- 只读状态快照通过 `m.loadSnapshotCmd()` 并发/串行拉取 `Status`、`ProtoList`、`CertList`、`CertProviderList`、`RouteRulesetList`、`RouteServerRuleList`、`RouteCustomRuleList`、`RouteOutboundList`、`RoutePresetList`、`CoreDashboardInfo`，同时以只读方式加载 `state.json`（`state.NewStore(m.statePath).Load()`）用于表单默认值、高级详情展示与 `internal/render` 订阅预览；**绝不直接调用 `store.Save()` 或写配置文件**。
- 当 `state.json` 尚未初始化（`app.ExitNotFound` / `state_not_found`）时，模型进入未初始化引导态，仪表盘显示初始化提示并支持快捷触发 `Service.Init` 表单。
- `state import` 与 `custom_override` 编辑在表单解析并经 `state.ParseAndValidate` 校验后，通过 `Service.Apply(ctx, st)` 执行完整原子校验与回滚流水线。

### 3. 模块组织
- `internal/tui/tui.go`：`Options` 与 `Run(ctx, opts)` 入口。
- `internal/tui/theme.go`：配色、徽章、边框、顶栏/导航栏/底栏与文本截断工具。
- `internal/tui/messages.go`：异步消息类型与状态结构体。
- `internal/tui/forms.go`：`huh/v2` 表单封装（含提交回调、取消处理与常用输入校验）。
- `internal/tui/model.go`：主 `Model`、全局快捷键分发、刷新编排与主框架渲染。
- `internal/tui/view_dashboard.go`：仪表盘视图。
- `internal/tui/view_protocols.go`：8 协议与端口跳跃视图。
- `internal/tui/view_certs.go`：统一证书中心视图。
- `internal/tui/view_routing.go`：分流、规则集、WARP、外部出口与 `cloudflared` 隧道视图（子标签切换）。
- `internal/tui/view_subscription.go`：多格式订阅预览（含 QR）与 `sub-server` / GitLab / Telegram 视图。
- `internal/tui/view_core.go`：内核生命周期、日志、Control API / Dashboard、状态导出导入、`custom_override` 与卸载确认视图。
- `internal/tui/tui_test.go`：无头 `Model` 生命周期测试与静态 import 合规断言。

## Risks & Trade-offs

- **嵌套 `huh.Form` 按键透传**：表单打开时必须优先将 `tea.KeyPressMsg` 交给 `form.Update(msg)`，仅在表单处于 `StateNormal` 时拦截 `esc` 退出弹窗，避免快捷键（如 `q`、`1`-`6`）误触发切换或退出。
- **生产默认 `SubRenderer` 未挂载**：`service.NewDefaultService` 未注入 `SubRenderer`，订阅预览直接调用 `internal/render` 确保零配置开箱即用；GitLab / Telegram 推送按钮直接调用 `Service.SubGitLabPush` / `SubTelegramPush`，若后端返回未配置钩子错误则通过错误横幅清晰提示。
- **窄终端兼容性**：当终端宽度小于 80 或高度小于 24 时，导航栏自动切换紧凑缩写，卡片由双列改为单列，所有宽度计算设置下限保护避免 panic 或负宽度。
