# Proposal: tui-logs-sub-qr-and-wrap

## Why

基于 `oracle-a1` 实机双分辨率（`160x45` / `80x24`）UX/UI 深度审计与已归档的 Wave 1（`tui-responsive-scroll-and-modals`），当前 TUI 在真实运维排障、订阅扫码与中英混排可读性方面仍存在以下核心缺陷及 1 项静态检查告警：

- **P0-4 订阅二维码在窄屏不可扫码且宽屏子页 5 重复渲染**：`80x24` 下订阅预览卡被状态摘要挤压，QR 仅露 2 行切片无法扫码；宽屏选中「终端 QR 二维码」时左右两栏同时渲染两份完全相同的二维码。
- **P0-5 运行日志与订阅 URI/Base64 硬截断**：`journalctl` 与 `sing-box` 双时间戳吃掉 69 列，导致 `80x24` 下 100% 正文不可见、`160x45` 尾端域名/报错截断；`分享 URI` 与 `Base64 订阅` 单行硬截断导致 `NaiveProxy` 双栈节点后缀撞脸。
- **P1-8 `wrapTextVisual` 按单 rune 贪心折行**：造成 `NaiveProxy`、`HTTPUpgrade` 等技术专名断词、句末孤立 `。` 落行首、URL 在随机字符处折断。
- **P2-3 协议就绪检查详情未折行**：`VMess-WS(TLS)` 等协议的 `ck.Detail` 在 `160x45` 仍单行截断为 `请配置 CDN 域名…`。
- **P2-4 `Mihomo YAML` 预览 Emoji 被转义**：`go.yaml.in/yaml/v3` 将非 BMP Emoji 转义为 `\U0001F680`，预览不直观。
- **静态检查清理**：`gopls check` 检出 `internal/tui/view_subscription.go` 534/536 行存在 2 处低效 `WriteString` 字符串拼接。

## What Changes

- **升级 `wrapTextVisual` 智能词边界与中文避头尾折行原语**（`internal/tui/layout.go`）：
  - 保留 ANSI 转义序列零宽原子性与 CJK/Emoji 精确显示宽度；
  - 对英文/ASCII 技术词（如 `NaiveProxy`、`HTTPUpgrade`、`VLESS-Reality`）优先整词换行，URL 优先在 `/`、`?`、`&`、`=`、`,`、`:`、`#` 等自然分隔符处折行；
  - 实施中文避头标点（`。`，`，`，`、`，`；`，`：`，`！`，`？`，`）`，`】`，`》`，`」`，`”` 等）与避尾约束，避免孤立标点落行首且绝不撑破容器边框；超长连续串（Base64/Hex/Token）平滑硬折行。
- **运行日志时间戳精简与软折行切换**（`internal/tui/view_core.go`、`internal/tui/model.go`、`internal/tui/mouse.go`、`internal/tui/help.go`）：
  - 新增 `formatLogContent(raw string, compact bool, wrapWidth int) string`，默认启用 `compact=true` 压缩 `journalctl` 与 `sing-box` 重复双时间戳为 `[HH:MM:SS]` 并按 `logViewport.Width()` 软折行；
  - 支持 `w` 键与胶囊按钮实时切换「精简折行」↔「原始单行」，窗口尺寸变化时自动重排内容。
- **订阅 URI / Base64 软折行、`Mihomo YAML` Emoji 可读化与 `WriteString` 清理**（`internal/tui/view_subscription.go`、`internal/tui/model.go`）：
  - 新增 `formatSubPreview` 与 `unescapeYAMLUnicode` 辅助函数；`分享 URI` / `Base64 订阅` 默认按 `subViewport.Width()` 软折行（支持 `w` 切换，且 `c` 复制始终保留原始未折行内容）；
  - `Mihomo YAML` 仅在 TUI 预览层安全还原 `\UXXXXXXXX` / `\uXXXX` 可打印非 ASCII 字符为直观 Emoji，底层 YAML 序列化与复制保持规范不变；
  - 清理 `setGitLabQRPreview` 中 2 处 `WriteString` 字符串拼接。
- **订阅 QR 全屏居中弹窗与宽屏子页 5 去重**（`internal/tui/view_subscription.go`、`internal/tui/model.go`、`internal/tui/mouse.go`）：
  - 宽屏处于 `subFmtQR` 子页时左栏不再渲染第二份重复 QR，改为展示扫码导入指引与快捷操作说明；
  - 支持按 `z`、点击「放大二维码 z」按钮或在 `subFmtQR` 子页按 `Enter` 打开全屏居中 QR 弹窗（最大化占用终端行列，极矮屏清晰提示最小推荐高度并提供 `c` 复制链接），按 `Esc` / `Enter` / `z` 立即零丢态关闭。
- **协议就绪检查详情完整折行**（`internal/tui/view_protocols.go`）：
  - 对 `sel.Checks` 的 `ck.Label` 与 `ck.Detail` 经 `wrapTextVisual` 完整折行展示，保持 `✓` / `✗` 语义配色。
- **离线确定性测试**（新增 `internal/tui/logs_sub_wrap_test.go`）：全面覆盖折行分词/避头、日志双时间戳精简与 `w` 切换、订阅 URI 折行与原始复制、YAML Emoji 还原、宽屏 QR 去重与全屏 QR 弹窗及协议就绪详情折行。

### Non-Goals

- 不修改 `internal/render/`、`internal/service/`、`internal/state/`、`internal/cli/` 与 `go.mod`。
- 不在本批次处理默认主题极性调整、宽屏断点与留白重排、动作菜单动态过滤或证书绑定目标中文映射（留待批次 3）。
- 不归档本 OpenSpec 变更（由协调者合并后统一归档）。
