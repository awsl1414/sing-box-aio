---
description: "执行本项目的一站式迭代验证（Agent 配置校验、OpenSpec 全面校验、Go 检查与测试）"
targets: ["*"]
---

请执行并汇报以下验证门禁：
1. 运行 `make verify` — 并行执行 `rulesync doctor && rulesync generate --check`、`openspec doctor / validate --all --strict / validate --archived` 以及 `go vet ./... && go test ./...`。
2. 涉及并发、服务编排、订阅服务或 TUI 交互改动时，追加运行 `go test -race ./...`。
3. 如有失败，定位精确根因并指明应修复的唯一真相源位置（`.rulesync/`、`openspec/` 或 Go 源码），禁止手改 rulesync 生成目录。
