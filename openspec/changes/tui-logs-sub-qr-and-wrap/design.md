# Design: tui-logs-sub-qr-and-wrap

## Architecture & Decisions

### 1. ANSI 安全分词与中文避头尾 `wrapTextVisual`（`internal/tui/layout.go`）
- 将输入行分解为保留顺序的原子 token 切片：
  1. **ANSI CSI 转义序列**（`\x1b[...<final>`）：零显示宽度，不拆断，随正文输出；
  2. **空白序列**（空格 / 制表符）：行首显式缩进保留，因自动折行产生的行首/行尾空白丢弃；
  3. **ASCII 单词与自然分隔符**：字母、数字、`-`、`_`、`.` 组成完整词单元；`/`、`?`、`&`、`=`、`,`、`:`、`;`、`#` 形成自然断行边界（`://` 视作一体，`?`/`&`/`#` 作为新 token 起点，其余作为尾随分隔符附着前段）；
  4. **中文字符与避头/避尾标点**：单 CJK/宽字符作为独立单元；将避头标点（`。`，`，`，`、`，`；`，`：`，`！`，`？`，`）`，`】`，`》`，`」`，`”`，`’`，`』`，`〕`，`〉` 等）与前一个字符/短词绑定，将避尾开括号（`（`，`【`，`《`，`「`，`“` 等）与后一个字符绑定，避免行首孤立标点与行尾孤立开括号；同时严格保持输出宽度 `<= maxWidth`，不撑破卡片边框；
  5. **超长连续串降级**：当单个 token 显示宽度大于 `maxWidth`（如 Base64、Hex、长令牌）时，按 rune 安全硬折行并保持 ANSI 序列完整。

### 2. 日志精简与折行原语（`internal/tui/view_core.go`）
- 引入纯函数 `formatLogContent(raw string, compact bool, wrapWidth int) string`：
  - 使用包级预编译正则匹配 `journalctl` 短格式（`Mon DD HH:MM:SS host proc[pid]:`）、ISO 格式（`YYYY-MM-DDTHH:MM:SS... host proc[pid]:`）及 `sing-box` 独立时间戳（可选 `[+-]NNNN ` 与 `YYYY-MM-DD HH:MM:SS` 及可选 ANSI 着色）；
  - 统一压缩为 `[HH:MM:SS] `（非 `sing-box` 单元保留 `proc: ` 前缀）并剥离重复时间戳；
  - `compact=true` 时经 `wrapTextVisual` 按 `logViewport.Width()` 软折行；`compact=false` 原样返回；
- `Model` 增加 `logRawMode bool`（默认 `false` 即默认精简折行），`syncViewports()` 与 `w` 键/`core:logs:wrap` 胶囊统一调用 `applyLogViewportContent()`，不修改 `m.logContent` 原始文本。

### 3. 订阅预览格式化、Emoji 还原与原始复制隔离（`internal/tui/view_subscription.go`）
- 引入纯函数 `formatSubPreview(raw string, fmtType subFormat, wrap bool, wrapWidth int) string`：
  - `m.subPreview` 始终保存底层渲染器输出的原始文本，**确保 `c` 复制永远获得未折行、未改写的原始链接/内容**；
  - `subFmtMihomo`：通过线性扫描函数 `unescapeYAMLUnicode` 仅在预览层把非转义反斜杠的 `\UXXXXXXXX` / `\uXXXX`（校验 `utf8.ValidRune && unicode.IsPrint && r > 0x7F`）还原为直观 Emoji（如 `🚀`/`🤖`/`🎯`）；
  - `subFmtURI` / `subFmtBase64`：`wrap=true` 时经 `wrapTextVisual` 按 `subViewport.Width()` 软折行（`Model.subRawMode` 默认 `false`），按 `w` 实时切换；
  - `subFmtQR`：仅对非二维码字符行（不含 `▀`/`▄`/`█`）做软折行，确保二维码半块矩阵永不被破坏。
- `setGitLabQRPreview` 拆分 `WriteString` 参数消除 2 处字符串拼接开销。

### 4. 宽屏 QR 去重与全屏居中 QR 浮层（`internal/tui/view_subscription.go`、`model.go`、`mouse.go`）
- **宽屏去重**：在 `renderSubscription` 宽屏分栏模式下，当 `m.subFmt == subFmtQR && !m.gitlabShowQR` 时，左栏隐藏第二份重复 QR，改渲染「手机扫码导入指引」；其他格式子页仍可在空间充足时在左栏展示紧凑居中 QR。
- **全屏 QR 弹窗**：`Model` 增加 `subQRModal bool`，支持 `z`、`sub:qr-zoom` 按钮及 `subFmtQR` 子页下按 `Enter` 打开。
  - 层叠优先级：`showHelp` > `form` > `initSuccess` > `subQRModal`；
  - 全屏模式独占 `m.height`（隐藏顶栏、页签与底栏），在 `80x24` 下也能完整容纳 Version 4~6 订阅 URL 二维码；若极矮屏仍放不下完整 QR，则渲染带边框的提示卡明示最小推荐终端高度并提供 `c` 复制按钮；
  - 支持 `Esc`/`Enter`/`z`/`q` 关闭弹窗（零丢态返回原页面）、`c` 复制原始链接、点击外部关闭弹窗。

### 5. 协议就绪详情折行（`internal/tui/view_protocols.go`）
- 将 `sel.Checks` 中每一条 `✓ Label` / `✗ Label：Detail` 经 `wrapTextVisual(..., viewportContentWidth(detailW))` 完整折行，仅保留首字符符号的 `okText` / `warnText` 着色，避免 `160x45` 或窄屏截断。
