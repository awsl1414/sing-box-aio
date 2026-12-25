# Spec Delta: notify-gitlab-and-telegram

## Purpose

定义 `internal/notify` 外部集成与通知层的功能契约：以纯 Go 标准库实现零 `git` CLI 依赖的 GitLab REST API v4 订阅文件原子批量推送客户端、Telegram Bot API 文本与配置文件附件推送客户端、证书到期预警与同步状态告警格式化函数，并保证所有日志与错误输出均不泄露敏感凭据。

## ADDED Requirements

### Requirement: Pure Go standard-library implementation
The `internal/notify` package SHALL rely solely on the Go standard library and existing in-repo packages (`internal/state`, `internal/app`), adding zero external dependencies to `go.mod` and invoking zero external binaries such as `git`.

#### Scenario: Module dependencies remain unchanged
- **WHEN** inspecting `go.mod` and `go.sum` after implementing `internal/notify`
- **THEN** no new third-party dependencies SHALL be added and no `os/exec` calls SHALL exist in `internal/notify`.

### Requirement: GitLab REST API v4 atomic subscription file push
The `GitLabClient` SHALL push one or more subscription files (`singbox.json`, `mihomo.yaml`, `links.txt`, `base64.txt`, etc.) via GitLab REST API v4 using `PRIVATE-TOKEN` authentication, configurable `base_url` (default `https://gitlab.com`), `project_id` (numeric ID or URL-encoded `group/project` path), `branch` (default `main`), and injectable `*http.Client`.

#### Scenario: Creating new files and updating modified files in a single commit
- **WHEN** pushing files where some paths return `404 Not Found` and others return `200 OK` with different content on `GET /api/v4/projects/:id/repository/files/:file_path?ref=:branch`
- **THEN** `GitLabClient.PushFiles` SHALL submit a single `POST /api/v4/projects/:id/repository/commits` request containing `action: "create"` for missing files and `action: "update"` for modified files.

#### Scenario: Skipping unchanged files avoids empty commits
- **WHEN** every file in the push request already exists on the target branch with identical content
- **THEN** `GitLabClient.PushFiles` SHALL NOT issue a `POST /api/v4/projects/:id/repository/commits` request and SHALL return a result with `Skipped: true` and `nil` error.

#### Scenario: Self-hosted base URL and group/project path encoding
- **WHEN** configured with a custom `base_url` (e.g., `https://git.example.com`) and a `group/project` path as `project_id`
- **THEN** requests SHALL target `<base_url>/api/v4/projects/group%2Fproject/...` with the `PRIVATE-TOKEN` header.

#### Scenario: Invalid commit input or non-2xx API responses fail explicitly
- **WHEN** file paths are empty, duplicate, contain `..` traversal segments, start with `/`, or GitLab returns a non-2xx HTTP status
- **THEN** `GitLabClient.PushFiles` SHALL return a descriptive `*app.AppError` without leaking the token.

### Requirement: Telegram Bot API message and document delivery
The `TelegramClient` SHALL deliver text messages and file attachments via Telegram Bot API using configurable `apiBaseURL` (default `https://api.telegram.org`) and injectable `*http.Client`.

#### Scenario: Sending standard text messages
- **WHEN** calling `SendMessage(ctx, text, parseMode)` with non-empty text
- **THEN** `TelegramClient` SHALL send `POST <apiBaseURL>/bot<token>/sendMessage` with JSON fields `chat_id`, `text`, and optional `parse_mode`.

#### Scenario: Automatically splitting messages exceeding 4096 UTF-16 code units
- **WHEN** calling `SendMessage` with text longer than 4096 UTF-16 code units (including multi-byte CJK or emoji content)
- **THEN** `TelegramClient` SHALL split the text into ordered chunks each not exceeding 4096 UTF-16 code units (preferring newline boundaries) and deliver each chunk sequentially.

#### Scenario: Uploading configuration documents via multipart form data
- **WHEN** calling `SendDocument(ctx, filename, content, caption)` with a valid filename and payload
- **THEN** `TelegramClient` SHALL send `POST <apiBaseURL>/bot<token>/sendDocument` encoded as `multipart/form-data` containing `chat_id`, optional `caption` (capped at 1024 UTF-16 code units), and file field `document` with the sanitized base filename and exact payload bytes.

#### Scenario: Telegram API ok:false and HTTP error responses
- **WHEN** Telegram responds with a non-2xx HTTP status or JSON body `{"ok": false, "error_code": ..., "description": ...}`
- **THEN** `TelegramClient` SHALL return a descriptive `*app.AppError` containing the error code and sanitized description.

### Requirement: Credential redaction in all error paths
All error messages returned by `GitLabClient` and `TelegramClient` SHALL redact secret tokens, including transport-layer `*url.Error` strings and echoed API response bodies.

#### Scenario: GitLab token is redacted on transport and API errors
- **WHEN** a GitLab request fails due to network/transport error or an API error response echoing the token
- **THEN** the returned error string (and any unwrapped error chain) MUST NOT contain the raw or URL-escaped GitLab token.

#### Scenario: Telegram bot token is redacted from URLs and error payloads
- **WHEN** a Telegram request fails due to transport error (which normally includes `/bot<token>/` in `*url.Error`), HTTP error, or `ok:false` response echoing the token
- **THEN** the returned error string (and any unwrapped error chain) MUST NOT contain the raw or URL-escaped `bot_token`, replacing `/bot<token>/` with `/bot***REDACTED***/`.

### Requirement: Structured alert and subscription message formatting
The `internal/notify` package SHALL provide pure formatting helpers for certificate expiration warnings, certificate sync outcome notifications, and subscription summaries.

#### Scenario: Certificate expiring alert formats host, tags, domains, and remaining days
- **WHEN** calling `FormatCertExpiringAlert(hostTag, items)` with one or more `CertAlertItem` entries
- **THEN** it SHALL return a structured UTF-8 message listing `hostTag`, each certificate's tag, domains (when present), expiry timestamp (when present), and remaining or overdue days; an empty `items` slice SHALL return an empty string.

#### Scenario: Certificate sync alert distinguishes failure, update, and no-change
- **WHEN** calling `FormatCertSyncAlert(hostTag, tag, changed, errMsg)`
- **THEN** non-empty `errMsg` SHALL produce a failure alert noting the error and preserved active certificate, `changed == true` with empty `errMsg` SHALL produce an update/reload alert, and `changed == false` with empty `errMsg` SHALL produce a no-change status message.

#### Scenario: Subscription summary formats host, protocols, and URL
- **WHEN** calling `FormatSubscriptionSummary(hostTag, subURL, protocols)`
- **THEN** it SHALL return a structured UTF-8 message containing `hostTag`, the enabled protocol list (or a clear none indicator when empty), and `subURL` when provided.
