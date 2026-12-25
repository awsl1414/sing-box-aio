# Design: notify-gitlab-and-telegram

## 上下文与设计目标

`internal/notify` 为 `sing-box-aio` 提供统一的外部通知与订阅推送基础设施，被后续批次的 CLI/TUI、证书定时同步任务与订阅分发流程复用。本包严格遵循：

1. **零外部依赖**：仅使用 Go 1.26 标准库（`net/http`、`net/url`、`encoding/json`、`encoding/base64`、`mime/multipart`、`unicode/utf16`、`regexp` 等）以及仓库内 `internal/state` 和 `internal/app`。
2. **离线可测性**：两个客户端均支持注入自定义 `*http.Client` 与自定义服务端 base URL，全部测试基于 `httptest.Server` 完成。
3. **凭据零泄露**：所有错误路径（包括参数校验、HTTP 传输层 `*url.Error`、非 2xx 状态与 JSON 响应回显）均经过脱敏处理；仅在需要保留取消/超时语义时保留 `context.Canceled` / `context.DeadlineExceeded`，不直接 `%w` 包装可能携带敏感 URL 的 `*url.Error`。

## 核心组件设计

### 1. 脱敏与安全错误辅助（`internal/notify/redact.go`）

- `redactSecrets(s string, secrets ...string) string`：
  - 使用正则将 `/bot[^/?#\s]+` 形式的 Telegram 凭据段替换为 `/bot***REDACTED***`；
  - 将传入的每个非空明文凭据及其 `url.QueryEscape` / `url.PathEscape` 形式替换为 `state.RedactedValue`（`"***REDACTED***"`）。
- `sanitizeTransportError(code, prefix string, err error, secrets ...string) *app.AppError`：
  - 若 `errors.Is(err, context.Canceled)` 或 `errors.Is(err, context.DeadlineExceeded)`，保留该哨兵错误供调用方判定；
  - 否则传 `nil` 作为底层 `Err`，仅保留已脱敏文本消息，彻底阻断 `*url.Error` 通过 `errors.Unwrap` 泄露请求 URL。

### 2. GitLab REST API v4 客户端（`internal/notify/gitlab.go`）

- 构造与选项：
  - `NewGitLabClient(cfg state.GitLabConfig, opts ...GitLabOption) (*GitLabClient, error)`
  - 校验 `project_id` 非空、`token` 非空且不含空白/控制字符、`base_url` 默认 `"https://gitlab.com"` 并要求 `http`/`https` 协议及非空 host、`branch` 默认 `"main"`。
  - 提供 `WithGitLabHTTPClient(*http.Client)`；默认客户端带 `30s` 超时。
- 文件探测与原子批量提交：
  - `PushFiles(ctx context.Context, files []GitLabFile, commitMessage string) (*GitLabPushResult, error)`
  - 先校验文件列表非空、无重复路径、无前导 `/`、无 `..` 穿越段；默认提交信息为 `"chore(sub): update subscription files"`。
  - 对每个文件调用 `GET /api/v4/projects/{escapedProjectID}/repository/files/{escapedFilePath}?ref={escapedBranch}`：
    - `404 Not Found` → `action: "create"`；
    - `200 OK` → 解析 JSON 中的 `content` 与 `encoding`（支持 `base64` 与 `text`）。若与目标内容完全一致则跳过；若响应体为空或不含 `content` 字段则保守判定为 `action: "update"`；
    - 其他状态码 → 返回脱敏后的 `*app.AppError`。
  - 若所有文件均无变更，直接返回 `&GitLabPushResult{Branch: ..., Skipped: true}`，不触发 `POST /commits`，避免 GitLab 返回空提交错误。
  - 存在变更时调用 `POST /api/v4/projects/{escapedProjectID}/repository/commits`，对合法 UTF-8 内容使用 `encoding: "text"`，非 UTF-8 内容使用 `encoding: "base64"`。
  - 注意：`url.PathEscape(projectID)` 确保 `group/project` 在请求路径中保持 `%2F` 编码形式；Go `net/http` 会保留已编码的 `%2F` 于 `RawPath` / 线上传输。

### 3. Telegram Bot API 客户端（`internal/notify/telegram.go`）

- 构造与选项：
  - `NewTelegramClient(cfg state.TelegramConfig, opts ...TelegramOption) (*TelegramClient, error)`
  - 校验 `bot_token` 非空且不含空白/控制字符、`chat_id` 非空。
  - `WithTelegramAPIBaseURL(string)`（默认 `https://api.telegram.org`）与 `WithTelegramHTTPClient(*http.Client)`（默认超时 `30s`）。
- `SendMessage(ctx context.Context, text, parseMode string) error`：
  - 拒绝空/纯空白文本。
  - 使用 `unicode/utf16` 按 Telegram 官方 4096 UTF-16 码元上限切分长文本；优先在换行符处切分，其次在空白字符处切分，最后按完整 rune 边界硬切分，确保不会截断代理对（surrogate pair）或超过限制。
  - 顺序调用 `POST <apiBaseURL>/bot<token>/sendMessage`；响应体用 `io.LimitReader` 限制读取，同时校验 HTTP 状态码与 JSON `ok` 字段。
- `SendDocument(ctx context.Context, filename string, content []byte, caption string) error`：
  - 校验 `filename` 经过 `filepath.Base` 规范化后非空且非 `.`/`..`；若 `caption` 超过 1024 UTF-16 码元则安全截断并附省略号。
  - 使用 `mime/multipart` 写入 `chat_id`、可选 `caption` 与 `document` 文件字段，调用 `POST <apiBaseURL>/bot<token>/sendDocument`。

### 4. 结构化告警与摘要格式化（`internal/notify/alerts.go`）

- `CertAlertItem`：`Tag`、`Domains`、`DaysRemaining`、`NotAfter`。
- `FormatCertExpiringAlert(hostTag string, items []CertAlertItem) string`：空 `items` 返回空字符串（便于调用方直接判空跳过推送）；区分已过期（`< 0`）、今日到期（`== 0`）与剩余天数（`> 0`）。
- `FormatCertSyncAlert(hostTag, tag string, changed bool, errMsg string) string`：区分失败（附错误并提示保留现用证书）、更新重载成功、无变化跳过三种状态。
- `FormatSubscriptionSummary(hostTag, subURL string, protocols []string) string`：输出主机标识、启用协议清单与订阅地址。
- 统一输出纯文本 UTF-8，避免依赖 MarkdownV2 转义规则而导致 Telegram 解析报错。

## 权衡与风险

- **逐文件探测的额外 RTT**：每次 `PushFiles` 会在提交前对目标文件发送一次 `GET`，订阅文件通常仅 2–4 个，开销极小，换取准确的 `create`/`update` 决策与空提交规避。
- **不暴露底层 `*url.Error`**：会略微减少底层网络栈诊断类型断言能力，但在凭据安全性上彻底杜绝 `bot_token` 经日志或错误链泄露的风险，符合项目安全约束。
- **错误响应长度限制**：响应体读取上限 `1 MiB`，防止异常代理返回超大 HTML 导致内存膨胀。
