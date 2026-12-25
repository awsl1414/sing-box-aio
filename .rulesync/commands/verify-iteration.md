---
description: "执行本项目的一站式迭代验证（Agent 配置校验、OpenSpec 全面校验、Go 检查与测试）"
targets: ["*"]
---

请依次执行并汇报以下检查结果：
1. `make check` — 检查 rulesync 配置健康度及是否与 `.rulesync/` 源同步。
2. `make spec-validate` — 运行 `openspec doctor`、`validate --all --strict` 和 `validate --archived`。
3. `make go-vet && make go-test` — 如已存在 `go.mod`，运行 Go 静态检查和单元测试。
4. 如有失败，定位根因并提示应修改 `.rulesync/`、`openspec/` 还是 Go 源码。
