# Tasks: tui-logs-sub-qr-and-wrap

## 1. OpenSpec 提案与校验
- [x] 1.1 创建 `openspec/changes/tui-logs-sub-qr-and-wrap/` 四件套（`proposal.md`、`design.md`、`specs/tui-logs-sub-qr-and-wrap/spec.md`、`tasks.md`）
- [x] 1.2 运行 `make spec-validate` 确保严格校验通过

## 2. 核心原语与视图改造
- [x] 2.1 升级 `internal/tui/layout.go` 中的 `wrapTextVisual`（ANSI 安全、英文词边界、URL 分隔符、中文避头尾标点与超长串硬折行）
- [x] 2.2 在 `internal/tui/view_core.go` 实现 `formatLogContent`，接入 `logRawMode`、`w` 键/按钮切换、resize 重排与标题/底栏提示
- [x] 2.3 在 `internal/tui/view_subscription.go` 实现 `formatSubPreview`、`unescapeYAMLUnicode`、URI/Base64 默认软折行与 `w` 切换（保持 `c` 复制原串），并清理 534/536 行 `WriteString` 拼接告警
- [x] 2.4 在 `internal/tui/view_subscription.go`、`model.go`、`mouse.go`、`help.go` 实现宽屏 `subFmtQR` 去重与全屏居中二维码弹窗（`z` / 按钮 / `Enter` 打开，`c` 复制，`Esc`/`Enter`/`z` 关闭）
- [x] 2.5 在 `internal/tui/view_protocols.go` 中将协议就绪检查条目 `ck.Label` / `ck.Detail` 经 `wrapTextVisual` 完整折行展示

## 3. 测试与验证门禁
- [x] 3.1 新增 `internal/tui/logs_sub_wrap_test.go` 覆盖全部核心需求与双分辨率场景
- [x] 3.2 运行 `gofmt -w .`、`gopls check internal/tui/view_subscription.go`、`make spec-validate`、`make verify`、`go test -race ./...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio`
- [x] 3.3 提交本地变更（不归档 OpenSpec、不推送）并发送 `worker_done`
