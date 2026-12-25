# Tasks: notify-gitlab-and-telegram

- [x] 1. 创建 OpenSpec 变更产物（`proposal.md`、`specs/notify-gitlab-and-telegram/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 实现 `internal/notify/redact.go`（统一凭据脱敏与传输层错误安全封装）。
- [x] 3. 实现 `internal/notify/gitlab.go`（纯 Go GitLab REST API v4 订阅文件探测、空提交跳过与原子批量提交客户端）。
- [x] 4. 实现 `internal/notify/telegram.go`（纯 Go Telegram Bot API `SendMessage` 4096 UTF-16 分段与 `SendDocument` multipart 上传客户端）。
- [x] 5. 实现 `internal/notify/alerts.go`（证书到期预警、证书同步结果告警与订阅摘要格式化函数）。
- [x] 6. 编写 `internal/notify/notify_test.go` 离线 `httptest` 表驱动单元测试，覆盖正常路径、边界与凭据脱敏断言。
- [x] 7. 执行验证门禁：`gofmt -l .`、`make verify` 与 `go test -race ./...`，确认未触碰受保护路径。
- [x] 8. 在当前分支提交原子 Conventional Commit，保持工作树干净（不执行 `make spec-archive` 与 `git push`）。
