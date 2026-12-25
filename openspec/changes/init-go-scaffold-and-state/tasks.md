# Tasks: init-go-scaffold-and-state

- [x] 1. 创建 OpenSpec 变更产物（`proposal.md`、`specs/go-scaffold-and-state/spec.md`、`design.md`、`tasks.md`）并通过 `make spec-validate` 校验。
- [x] 2. 初始化 `go.mod` / `go.sum`（`github.com/awsl1414/sing-box-aio`，`go 1.26`，仅引入 `github.com/spf13/cobra`）与 `cmd/sing-box-aio/main.go` 薄壳入口。
- [x] 3. 实现 `internal/state` 单一事实状态模型（`model.go`、`defaults.go`、`validate.go`、`redact.go`、`store.go`），覆盖 §3.1 全量字段、原子落盘与 `0600` 权限、迁移钩子、校验约束、导入导出与敏感字段脱敏。
- [x] 4. 编写 `internal/state/*_test.go` 表驱动单元测试，覆盖默认生成、原子保存权限、损坏 JSON、`ErrNotFound`、版本迁移、`Validate()` 边界、导出/导入与脱敏隔离。
- [x] 5. 实现 `internal/app` 稳定退出码、`AppError` 与统一 JSON 响应契约。
- [x] 6. 实现 `internal/cli` Cobra 根命令（全局 flag、TTY 检测与 `RunTUI` 钩子）及 `version`、`completion`、`state show|export|import|override` 子命令。
- [x] 7. 编写 `internal/cli/*_test.go` 单元测试，覆盖非 TTY 行为、`--json` 输出格式、稳定退出码、`completion`、`state` 全部子命令的正常与异常路径。
- [x] 8. 执行验证门禁：`gofmt -l .`、`make verify`、`go test -race ./...` 与二进制编译及 `version --json` 实测。
- [x] 9. 在当前分支提交原子 Conventional Commit，保持工作树干净。
