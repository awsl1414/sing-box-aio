# Design: tui-context-and-upgrade-ux

## Architecture Decisions

1. **一等 `context` 现状摘要条原语**：
   - 在 `activeForm` 上新增 `context string` 字段，`activeFormOptions` 同步新增 `context string`；
   - 提供 `openActionMenuWithContext` 与 `openConfirmDialogWithContext`（内部复用 `openActionMenu` / `openConfirmDialog`，零双轨逻辑，仅补充 `context` 参数；或直接在调用处传入结构清晰的现状摘要，并保留简短封装避免无关调用膨胀）；
   - `modalHeaderText(theme)` 在标题行下以紧凑单行柔和样式（如 `theme.accent` / `theme.muted` 前缀 `当前 · ` 或直接呈现结构化摘要）渲染 `truncateVisual(a.context, innerWidth)`；
   - `modalHeaderChromeLines(availH)` 严格计入 `context` 实际行数，保证 `modalMaxBodyLines` 与 `80x24` 弹窗高度预算 100% 精准无裁切。

2. **全局单点快捷键提示分工**：
   - 底栏右侧胶囊：`鼠标:开 F2`（或 `划词模式 F2`）/ `主题 ^T` / `帮助 F1`（窄屏 `鼠标 F2` / `^T` / `F1`）。**这是全屏唯一展示 `帮助 F1` 的位置**；
   - 表单弹窗底部：`确认提交 Enter` 或 `下一步 Enter`（按 `isLastVisibleStep()` 动态切换）+ `← 上一步`（非首步）+ `取消 Esc`；
   - 动作菜单底部：`确认 Enter` + `取消 Esc`（点击 `确认 Enter` 触发当前高亮项执行，新增热区 `modal:confirm_menu` 或复用 `modal:submit`）；
   - 确认弹窗底部：主区双左对齐按钮（如 `确认停止` / `取消`），底栏仅留 `←/→ 切换 · y/n 快捷确认`；
   - 帮助浮层底部：`← 上一页` / `下一页 →` / `关闭 Esc`；
   - 底栏左侧（`renderFooter` 与 `formFooterHint`）：全部移除重复 `F1` 与弹窗已展示的 `Esc 取消`，仅保留当前上下文特有导航键。

3. **Tab 6 对称双卡与“先检后升”流**：
   - 左卡：`sing-box 代理内核与服务`（内核版本 + `最低要求 1.14+`、运行状态徽章、系统状态、程序路径、配置路径；底部按钮 `重载配置` / `重启服务` / `配置校验` / `升级内核`）；
   - 右卡：`sing-box-aio 管理工具与版本`（当前版本、程序路径、`sing-box-aio-sub` 订阅服务状态、影响边界说明；底部按钮 `检查更新` / `版本切换`）；
   - `core:check-update`（保留 `core:self-update` 动作分流兼容？按项目铁律不留双轨兼容，直接统一用 `core:check-update` 与 `core:version-switch` 并在全仓测试中同步更新！）；
   - 点击 `检查更新` 直接调用 `m.runSelfUpdateCheckCmd(selfupdate.CheckOptions{})`，异步完成后弹出 `openSelfUpdateCheckResult(res)`：
     - 现状摘要条：`当前版本: vX.Y.Z · 资产: <asset> · 订阅服务: <status>`；
     - 有更新：提供 `立即更新至 vX.Y.Z` / `切换指定版本或预发布` / `暂不更新`；
     - 已是最新：提供 `知道了` / `切换指定版本或预发布` / `强制重新校验安装`；
   - 点击 `版本切换` 打开 `openCoreVersionSwitchForm()`（仅保留指定版本与预发布渠道切换，不再把「仅检查」混入盲选表单）；
   - `openCoreInstallForm()` 采用两步动态分组：第 1 组为升级模式（`最新稳定版` / `最新预发布版` / `指定版本`），第 2 组为版本号输入（`WithHideFunc(func() bool { return action != "pin" })`）。

4. **动态 `isLastVisibleStep()`**：
   - 在 `activeForm` 上实现 `isLastVisibleStep() bool`：先调用 `a.form.UpdateFieldPositions()`（确保读取最新 `WithHideFunc` 结果），再读取 `focusedFormPosition(a.form)`，返回 `pos.Group >= pos.LastGroup`（无分组信息时默认 `true`）。
   - `standardFormChromeButtons` 依赖 `isLastVisibleStep()` 决定显示 `下一步 Enter` 还是 `确认提交 Enter`。

5. **全仓 6 模块现状摘要条辅助函数**：
   - `m.protocolContext(p)`：状态 + 端口 + 跳跃/复用端口 + 证书；
   - `m.certContext(c)` / `m.certOverviewContext()`：标签 + 域名 + 剩余天数 + 已绑定项数；
   - `m.routingContext()`：当前分流档位 + IP 策略 + 去广告/隧道状态；
   - `m.subContext()`：监听地址 + TLS 模式 + 推送启用状态；
   - `m.coreServiceContext()` / `m.coreToolContext()`：内核版本/服务状态 或 工具版本/订阅服务状态。

## Non-Goals

- 不变更 `state.json` schema、CLI 参数名或退出码契约。
- 不合并 `sing-box` 内核升级与 `sing-box-aio` 管理工具更新为单一不透明按钮。
- 不修改现有测试之外的业务逻辑实现。
