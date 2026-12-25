# Proposal: notify-gitlab-and-telegram

## Why

基于已归档的 M0 状态模型与错误契约（`internal/state` 与 `internal/app`），`sing-box-aio` 需要纯 Go、零外部 CLI 依赖的外部通知与订阅分发客户端（对应 `docs/FEATURE_TREE.md` §二.8 与 §二.4，以及 `docs/ARCHITECTURE.md` §1.1、§3.1、§5.3）。当前仓库尚无 GitLab 私有仓库订阅推送与 Telegram Bot 消息/文件/告警推送实现，无法支持后续 M2 证书告警闭环、M3 订阅多渠道分发及 M5 完整集成。

## What Changes

- 新增 `internal/notify` 包（100% 基于 Go 标准库及仓库内 `internal/state`、`internal/app`，不引入任何第三方依赖）：
  - `gitlab.go`：基于 `net/http` 的 GitLab REST API v4 订阅文件推送客户端，支持 `PRIVATE-TOKEN` 鉴权、自定义 `base_url`（自建实例）、数字 ID 或 URL 编码的 `group/project` 路径、指定分支、可注入 `*http.Client`；通过文件探测区分 `create` / `update` 动作并跳过未变更文件以避免空提交报错，再通过 `POST /api/v4/projects/:id/repository/commits` 原子批量提交；报错严格脱敏 `token`。
  - `telegram.go`：基于 `net/http` 与 `mime/multipart` 的 Telegram Bot API 客户端，支持自定义 `apiBaseURL` 与可注入 `*http.Client`；提供 `SendMessage`（按 Telegram 4096 UTF-16 码元上限自动分段）与 `SendDocument`（上传 `singbox.json` / `mihomo.yaml` 等配置附件）；报错严格脱敏 URL 中的 `/bot<token>/` 与 `bot_token` 明文。
  - `alerts.go`：提供结构化消息格式化函数 `FormatCertExpiringAlert`、`FormatCertSyncAlert` 与 `FormatSubscriptionSummary`。
  - `redact.go`：提供统一凭据脱敏与安全错误封装辅助函数，避免传输层 `*url.Error` 或远端响应回显泄露敏感凭据。
  - `notify_test.go`：基于 `httptest.Server` 的离线表驱动单元测试，覆盖 GitLab 创建/更新/跳过空提交/自建 `base_url`/`group/project` 编码/错误与脱敏、Telegram 文本分段/文档 multipart 上传/API `ok:false`/错误与脱敏以及告警格式化场景。

## Non-Goals (Out of Scope)

- 不修改 `go.mod`、`go.sum`、`cmd/**`、`internal/state/**`、`internal/app/**`、`internal/cli/**` 及其他受保护模块。
- 不实现 `sbaio sub gitlab` / `sbaio sub telegram` CLI 子命令与 TUI 集成（归属后续批次接入）。
- 不调用外部 `git` CLI，也不依赖任何第三方 GitLab/Telegram SDK。
- 不修改 `.rulesync/`、`docs/` 或 `Makefile`，且不执行 `make spec-archive`。
