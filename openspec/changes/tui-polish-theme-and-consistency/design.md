# Design: TUI 主题、布局断点、状态过滤与全视图一致性精修

## Architecture & Single Source of Truth

1. **主题极性与失焦态符号原语（`internal/tui/theme.go`、`internal/tui/form_mouse.go`）**
   - `detectDarkBgFromEnv` 对空值或非法值缺省返回 `true`，仅在明确解析到 ANSI 浅底索引（`7`、`9..15`）或收到 OSC 11 浅底响应时切换浅色主题。
   - 在 `clickableField.markConfirmButtons` 中检测失焦状态（`s.Blurred.Base` 使用 `HiddenBorder()` 无左侧 `┃` 竖线，聚焦态带 `┃` 竖线），对失焦 `huh.Confirm` 的当前选中项与未选项分别在按钮内部前导空白中写入 `● ` 与 `○ `，确保按钮文字起点列宽与 `TestConfirmButtonsLeftAlignedAcrossVaryingTitleLengths` 完全一致，且不改动 `newHuhTheme` 的色彩层级契约。
   - 彻底删除 `type theme = uiTheme` 别名，全仓统一使用 `uiTheme`。

2. **自适应断点与仪表盘高度分配（`internal/tui/layout.go`、`internal/tui/view_dashboard.go`）**
   - `wideBreakpoint` 调整为 `112`：`100x30` 下保持单列舒适布局无拥挤截断；`sidebarBreakpoint = 100` 保持不变，侧边栏工作区（`100 - 23 = 77 < 112`）内页在 `100x30` 下也同步退回单列。
   - 仪表盘宽屏模式放弃 `gridH / 2` 对半均分，将上半区高度固定在其自然内容高度 `row1Nat`，把剩余垂直空间完整分配给下半区 `row2H = max(gridH-row1H, row2Nat)`。

3. **动作菜单高度预算、分组与状态过滤（`internal/tui/forms.go`、`internal/tui/modals.go`、`view_core.go`、`view_certs.go`、`view_subscription.go`）**
   - `maxMenuMaxVisible` 放宽至 `18`，`menuMaxVisibleForAvailHeight` 同时计入分组小标题行数与可选上下滚动指示行数，保证 `160x45` 一屏完整展开 11~12 项菜单、`80x24` 严格完整封边。
   - `actionItem` 新增可选 `Group string`、`Danger bool`。渲染时在分组切换处插入轻量分组小标题；`Danger` 项在未聚焦态使用 `errText`、聚焦态使用高对比警示底色；超过 9 项时统一按 `2d` 右对齐编号避免第 10 项起出现空白偏移。
   - 动态过滤矩阵：
     - `view_core`：运行中展示「平滑重载 / 重启 / 停止（高危）」并隐藏「启动」；停止态展示「启动」并隐藏「平滑重载 / 停止」。
     - `view_certs`：无 Provider 时隐藏「删除自动签发服务商」；仅内置自签证书时隐藏「同步托管证书」与远端证书删除项。
     - `view_subscription`：GitLab 未启用时隐藏「立即推送至 GitLab / 明文直链 / 直链二维码」，仅保留「配置 GitLab 私有仓库推送」。
   - `viewConfirm` 底部不再复用包含 `modal:cancel` 的 `modalChromeButtons`，仅保留「帮助 F1」与简洁键盘提示，避免重复出现两个取消按钮。

4. **跳跃/复用端口唯一权威格式化与全仓一致性（`internal/service/ports.go`、`internal/tui/layout.go`）**
   - 在 `internal/service` 新增 `FormatPortRange`、`FormatHopPorts`、`FormatExtraPorts`、`FormatPortValues`、`FormatProtocolPortExtras` 与 `(ProtocolSummary).PortExtrasLabel(compact bool)`，仅在展示层将 `48996:57192` 规范化为 `48996-57192`（底层 JSON 与 `sing-box` 配置维持冒号格式），将 `[]int` 格式化为 `41941, 17535`（零方括号）。
   - `view_dashboard.go`、`view_protocols.go`、`cli/init_status.go`、`cli/proto_port.go` 全部复用上述函数；术语统一为紧凑态 `跳跃: ...` / `复用: ...`，详情/列表态 `跳跃端口: ...` / `复用端口: ...`。
   - `internal/tui/layout.go` 新增 `displayBindTarget(id string) string`（复用 `protocol.NewRegistry()` 的 `DisplayName` 并将 `sub-server` 映射为 `订阅服务`）、`formatBindTargets`、`formatOSDisplay`、`formatReservedTriple`。

5. **窄屏底栏、Tab 4 短子标签与空态引导（`internal/tui/model.go`、`view_protocols.go`、`view_routing.go`）**
   - `renderFooterCapsules` 在 `w < 96` 下保留精简键位标识（如 `鼠标 F2` / `划词 F2`、`^T`、`F1`）；Tab 5 底栏补充 `↑/↓ 滚动`、`w 折行` 与 `z 放大二维码`。
   - Tab 2 左卡底部仅保留鼠标操作提示，移除右卡底部重复的键盘提示。
   - Tab 4 窄屏模式启用 `routeSubShortLabels`（`档位`、`规则集`、`服务端`、`自定义`、`出口`、`隧道`）确保与 `更多操作 a` 同行单排显示，并动态将提示词从「右侧档位卡」切换为「下方档位卡」。
   - Tab 4 三个空态页将 `+ 新增 n` 主按钮紧贴引导文案居中渲染，并在 `updateRouting` 绑定 `n` 快捷键直达新增表单。
