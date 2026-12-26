# Specification: tui-polish-theme-and-consistency

## Purpose

定义 TUI 默认深色主题与失焦确认态符号标识、响应式布局断点与仪表盘紧凑分配、动作菜单容量放宽与运行态动态过滤、确认弹窗去重、全仓唯一的端口跳跃/复用与绑定目标格式化契约，以及窄屏底栏键位与 Tab 4 导航空态交互规范。

## ADDED Requirements

### Requirement: 默认深色主题与失焦确认框非纯色态标识

系统 MUST 在未检测到明确浅底环境变量时缺省启用深色主题，并为失焦状态的确认框按钮提供不依赖纯颜色的选中/未选符号标识，同时彻底清除历史兼容别名 `type theme = uiTheme`。

#### Scenario: 未设置 COLORFGBG 时缺省深色主题
- **WHEN** `detectDarkBgFromEnv` 收到空字符串或无法解析的值
- **THEN** 系统 MUST 返回 `true`（深色主题）；当明确传入浅底 ANSI 索引（如 `0;15`、`0;default;7`、`0;9`）时 SHALL 返回 `false`

#### Scenario: 失焦确认框按钮具非纯色符号区分
- **WHEN** 表单中的 `huh.Confirm` 字段处于失焦状态
- **THEN** 当前已选按钮与未选按钮 MUST 分别显示 `●` 与 `○` 前缀标记，且保持按钮文本左对齐列位置不变

#### Scenario: 彻底移除 theme 兼容别名
- **WHEN** 扫描 `internal/tui` 源码
- **THEN** MUST 不存在 `type theme = uiTheme` 或 `func boolText(t theme, ...)` 等旧别名残留

### Requirement: 宽屏布局断点提升与仪表盘紧凑分配

系统 MUST 将双栏密集内容阈值 `wideBreakpoint` 提升至 `112`，并在宽屏仪表盘中按上半区自然内容高度分配空间，消除 `100x30` 拥挤截断与 `160x45` 巨大空框。

#### Scenario: 100x30 临界宽度采用宽松单列
- **WHEN** 终端尺寸为 `100x30`
- **THEN** 仪表盘 SHALL 采用单列堆叠布局而非 49 列拥挤双栏，同时 `160x45` 宽屏 SHALL 保持 2x2 分栏

#### Scenario: 160x45 仪表盘上半区紧凑贴合内容
- **WHEN** 终端尺寸为 `160x45` 渲染仪表盘
- **THEN** 上半区卡片（服务器环境 / 服务与运行状态）高度 SHALL 等于其自然内容高度（不再强制拉高至 `gridH / 2`），剩余垂直高度优先分配给下半区协议、订阅健康与快捷操作条

### Requirement: 动作菜单容量放宽、动态过滤、分组与确认框去重

动作菜单 MUST 在大屏下支持最多 `18` 项一屏完整展开且在 `80x24` 严格封边，按实时状态动态过滤不可用项，支持分组小标题与高危警示色，且确认弹窗不得重复渲染两个取消按钮。

#### Scenario: 大屏动作菜单一屏全览且窄屏不裁边
- **WHEN** 在 `160x45` 下打开含 11~12 项的动作菜单
- **THEN** 全部菜单项 SHALL 一屏完整显示且无滚动提示；在 `80x24` 下圆角底边框与底部按钮 SHALL 完整可见

#### Scenario: 运行态动态过滤不可用动作项
- **WHEN** 服务运行中打开 Tab 6 动作菜单
- **THEN** MUST 显示平滑重载/重启/停止并隐藏启动服务；服务停止时 MUST 显示启动服务并隐藏平滑重载/停止
- **WHEN** 自动签发服务商数量为 0 打开 Tab 3 动作菜单
- **THEN** MUST 隐藏删除自动签发服务商
- **WHEN** GitLab 未启用打开 Tab 5 动作菜单
- **THEN** MUST 隐藏立即推送至 GitLab、明文直链切换与直链二维码预览，仅保留配置 GitLab 推送

#### Scenario: 分组视觉提示、高危警示与序号对齐
- **WHEN** 动作菜单项包含 `Group` 或 `Danger` 属性或总数超过 9 项
- **THEN** 系统 MUST 渲染分组小标题、以警示色突出高危项，并使用统一宽度右对齐序号避免第 10 项起产生空白偏移

#### Scenario: 确认弹窗无重复取消按钮
- **WHEN** 渲染二次确认弹窗（`viewConfirm`）
- **THEN** 底部工具区 MUST 仅保留「帮助 F1」与键位提示，不得重复渲染第二个「取消 Esc」按钮

### Requirement: 全仓统一的端口跳跃/复用与人类可读格式

系统 MUST 在 `internal/service` 维护跳跃端口与复用端口的单一权威格式化实现并由 CLI 与 TUI 共同复用，同时统一协议表单证书选择器、证书绑定目标显示名、系统版本去重与 WARP `Reserved` 格式。

#### Scenario: CLI 与 TUI 共享跳跃/复用端口格式化
- **WHEN** `view_dashboard.go`、`view_protocols.go`、`cli/init_status.go`、`cli/proto_port.go` 展示 Hysteria-2 跳跃端口 `48996:57192` 或 TUIC-v5 复用端口 `[41941, 17535]`
- **THEN** 展示文本 MUST 分别渲染为 `48996-57192` 与 `41941, 17535`（零 `[...]` 裸数组、零双冒号 `跳跃:48996:57192`、零含糊「额外」文案），底层配置仍保留冒号格式

#### Scenario: 协议编辑表单统一证书下拉框与绑定目标中文展示
- **WHEN** 编辑 `Hysteria-2`、`AnyTLS` 或 `TUIC-v5` 协议参数
- **THEN** 证书引用字段 MUST 复用 `certRefSelectOptions` 下拉选择器
- **WHEN** 证书中心展示绑定目标（如 `tuic_v5`、`sub-server`、`vless_httpupgrade_ech`）
- **THEN** MUST 经 `displayBindTarget` 映射为 `TUIC-v5`、`订阅服务`、`VLESS-HTTPUpgrade + ECH`，详情区 SHALL 经 `wrapTextVisual` 完整换行不截断

#### Scenario: 系统版本去重、协议列对齐、体检冒号格式与 WARP Reserved 友好展示
- **WHEN** `OSName` 已包含 `OSVersion`（如 `Ubuntu 26.04.1 LTS` 与 `26.04`）
- **THEN** 仪表盘系统行 SHALL 去重输出 `Ubuntu 26.04.1 LTS`
- **WHEN** 仪表盘渲染多协议行或网络体检卡片
- **THEN** 协议名与端口列 SHALL 动态对齐，体检指标 SHALL 统一使用 `键: 值` 格式
- **WHEN** WARP `Reserved` 为 `[3]int{0, 0, 0}`
- **THEN** MUST 渲染为 `默认 (0, 0, 0)` 而非 `[0 0 0]`

### Requirement: 窄屏底栏键位提示、Tab 4 单行短导航与空态直达新增

系统 MUST 在 `80x24` 底栏保留关键快捷键提示，消除 Tab 2 重复提示，并在 Tab 4 窄屏下提供动态方向文案、单行短子标签及空态 `n` 键直达新增。

#### Scenario: 窄屏底栏保留 F2/F1/^T 提示与 Tab 5 滚动提示
- **WHEN** 终端宽度为 `80x24`
- **THEN** 底栏工具胶囊 SHALL 保留精简键位（`F2`、`^T`、`F1`）且完整可命中；Tab 5 底栏 SHALL 包含 `↑/↓` 滚动、`w` 折行与 `z` 放大二维码提示

#### Scenario: Tab 4 窄屏单行短标签与动态方向文案
- **WHEN** 终端宽度小于 `sidebarBreakpoint`（如 `80x24`）渲染 Tab 4
- **THEN** 子导航 SHALL 使用短标签（`档位`、`规则集`、`服务端`、`自定义`、`出口`、`隧道`）并与 `更多操作 a` 保持同行单排显示；分流档位提示词 SHALL 动态显示「下方档位卡」

#### Scenario: Tab 4 空态页按钮紧贴文案并支持 n 快捷键新增
- **WHEN** Tab 4 的服务端规则、自定义规则或外部出口为空
- **THEN** `+ 新增 n` 按钮 SHALL 紧贴空态引导说明下方居中渲染；按下 `n` 键 MUST 直接打开对应新增表单
