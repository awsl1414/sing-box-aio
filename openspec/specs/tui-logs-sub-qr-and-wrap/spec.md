# tui-logs-sub-qr-and-wrap Specification

## Purpose

定义 TUI 日志可读性、订阅 URI/Base64/Mihomo 预览、全屏二维码弹窗与去重、协议就绪详情折行以及智能词边界/中文避头尾软折行的系统级行为契约，确保 `80x24` 与 `160x45` 双分辨率下关键诊断信息、节点后缀与扫码二维码均完整可达且排版自然。

## Requirements

### Requirement: 智能词边界与中文避头尾软折行

系统 MUST 升级 `wrapTextVisual(s string, maxWidth int) string`，在保持 ANSI 转义序列完整且准确计算 CJK/Emoji 视觉宽度的前提下，实现英文词边界、自然分隔符与中文避头尾折行，且输出每行视觉宽度在常规情况下不得突破 `maxWidth`。

#### Scenario: 技术专名不被拆词
- **WHEN** 输入包含 `NaiveProxy`、`HTTPUpgrade` 或 `VLESS-Reality` 等英文/连字符专名且在指定 `maxWidth` 下剩余列宽不足以容纳整词
- **THEN** 系统 MUST 优先将整词移至下一行，不得拆分为 `Nai/veProxy` 或 `HTT/PUpgrade`

#### Scenario: 中文避头标点不孤立落行首
- **WHEN** 输入文本在 `maxWidth` 边界后紧跟中文避头标点（如 `。`，`，`，`、`，`；`，`：`，`！`，`？`，`）`，`】`，`》`，`」`，`”`）
- **THEN** 系统 MUST 将前一字符连同避头标点一并移至下一行或维持同行不溢出，不得产生行首孤立标点

#### Scenario: URL 与超长连续串平滑折行
- **WHEN** 输入为包含 `/`、`?`、`&`、`=`、`,`、`:`、`#` 的长 URL 或超过 `maxWidth` 的连续 Base64/Hex 字符串
- **THEN** URL MUST 优先在自然分隔符处折行，超长连续串 MUST 按 `maxWidth` 平滑硬折行且不丢失任何字符

### Requirement: 运行日志双时间戳精简与软折行切换

Tab 6「运行日志」MUST 默认压缩冗余双时间戳并按视口宽度软折行，同时支持实时切换至原始单行模式。

#### Scenario: 压缩 journalctl 与 sing-box 重复双时间戳
- **WHEN** 日志行同时包含 `journalctl` 前缀（如 `Dec 26 16:46:07 oracle-a1 sing-box[1075575]:`）与 `sing-box` 内部时间戳（`+0000 2026-12-26 16:46:07`）
- **THEN** 默认精简模式下 SHALL 压缩为 `[16:46:07] ` 并保留完整正文与日志级别，在 `80x24` 与 `160x45` 下经软折行均可完整查看日志尾端域名与报错

#### Scenario: 切换精简折行与原始单行
- **WHEN** 用户在「运行日志」子页按下 `w` 键或点击折行切换按钮
- **THEN** 系统 MUST 在「精简折行」与「原始单行」之间实时切换，并同步更新子页标题与底栏提示；窗口尺寸变化时 SHALL 自动按新宽度重排日志内容

### Requirement: 订阅预览软折行与 Mihomo YAML Emoji 可读化

Tab 5「订阅与通知」MUST 对 `分享 URI` 与 `Base64 订阅` 默认软折行展示，对 `Mihomo YAML` 预览安全还原 Emoji，同时保持复制与底层输出为原始合规内容。

#### Scenario: 分享 URI 与 Base64 软折行且保留原始复制
- **WHEN** 用户查看 `分享 URI` 或 `Base64 订阅` 子页
- **THEN** 默认按 `subViewport.Width()` 软折行展示使 `#节点名-v4`/`#节点名-v6` 后缀完整可见，支持 `w` 键切换原始单行，且按 `c` 复制 SHALL 始终复制未折行的原始完整内容

#### Scenario: Mihomo YAML 预览安全还原 Emoji
- **WHEN** 底层 `yaml.v3` 序列化将策略组 Emoji 转义为 `\U0001F680` 等非 BMP 转义序列
- **THEN** `Mihomo YAML` TUI 预览层 SHALL 安全还原为真实可打印 Emoji（如 `🚀`、`🤖`、`🎯`），而底层 YAML 序列化、订阅服务与复制内容保持不变

### Requirement: 订阅二维码宽屏常驻居中与全屏居中弹窗

Tab 5「订阅与通知」MUST 仅在右侧预览栏保留 4 个真实订阅文本格式（`Sing-box JSON` / `Mihomo YAML` / `分享 URI` / `Base64 订阅`），宽屏下左栏常驻居中渲染紧凑二维码，并提供可一键唤起的全屏居中二维码弹窗。

#### Scenario: 宽屏左栏常驻居中二维码不随格式切换跳变
- **WHEN** 终端处于宽屏分栏模式且用户在右侧 4 个订阅格式之间切换
- **THEN** 左栏下方在空间充足时 SHALL 始终保持居中渲染同一份紧凑二维码（不重复设置右侧 QR 子页，也不随格式切换将左栏替换为指引文字）

#### Scenario: 全屏居中二维码弹窗打开、复制与零丢态关闭
- **WHEN** 用户在订阅页按 `z`、点击「放大二维码 z」按钮或在更多操作菜单选择「查看二维码」
- **THEN** 系统 MUST 打开独占终端高度的居中二维码浮层并支持按 `c` 复制原始订阅链接；若终端过矮无法容纳完整二维码，SHALL 提示最小推荐行数并提供复制按钮；按 `Esc`、`Enter`、`z` 或 `q` SHALL 立即关闭并返回原页面且不丢失任何状态

### Requirement: 协议就绪检查详情完整折行

Tab 2「协议与端口」右侧详情卡片中的启用条件检查条目（含 `ck.Detail`）MUST 经 `wrapTextVisual` 完整折行展示，禁止单行截断。

#### Scenario: 长未就绪说明完整换行展示
- **WHEN** 协议（如 `VMess-WS(TLS)`）存在较长的未就绪原因说明 `ck.Detail`
- **THEN** 在宽屏（`160x45`）与窄屏（`80x24`）下详情文本 SHALL 按卡片内容宽度完整折行展示且保持 `✓`/`✗` 警示前缀配色
