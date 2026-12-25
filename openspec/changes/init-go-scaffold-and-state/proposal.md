# Proposal: init-go-scaffold-and-state

## Why

`sing-box-aio` 目前处于纯工程治理与架构规划阶段，尚无 `go.mod`、代码骨架、单一事实状态模型与 CLI 入口。按照 `docs/ARCHITECTURE.md` 中的 M0–M5 路线图，需要先行交付 M0 底座（Go 模块骨架、`state.json` 单一事实状态模型、`app` 错误/退出码与 JSON 输出契约、Cobra 一等公民 CLI 根命令框架），为后续 M1–M5 的内核管理、证书中心、订阅服务、扩展协议与 TUI 迭代提供稳固且可测试的契约基础。

## Goals

- 初始化 Go 模块 `github.com/awsl1414/sing-box-aio`（声明 `go 1.26`），仅引入当前阶段必需的 `github.com/spf13/cobra`。
- 建立 `cmd/sing-box-aio/` 与 `internal/state/`、`internal/app/`、`internal/cli/` 基础骨架。
- 完整实现 `docs/ARCHITECTURE.md` §3.1 定义的 `state.json` 单一事实状态模型，支持默认值生成、安全随机凭据辅助函数、原子落盘与 `0600` 权限锁定、版本迁移钩子、基础合法性校验、导出/导入与敏感字段脱敏。
- 定义稳定的 `app` 错误类型、退出码常量（`0/1/2/3/4`）与统一 `--json` 响应封装。
- 实现 Cobra 一等公民 CLI 根命令与 M0 子命令：`version`、`completion bash|zsh|fish`、`state export|import|show|override`，并预留供 M5 注入的 `RunTUI` 钩子。
- 通过表驱动单元测试、`go test -race ./...`、`gofmt` 与 `make verify` 建立 M0 质量门禁。

## Non-Goals (Out of Scope)

- 不实现 `sing-box` 二进制下载、`sing-box check` 调度、systemd/OpenRC 服务管理与防火墙适配（归属 M1/M2）。
- 不实现证书签发/同步、HTTP/WebDAV/S3 拉取器或 UDP 端口跳跃（归属 M2）。
- 不实现客户端配置/订阅渲染、`sub-server` 守护服务、GitLab/Telegram 通知（归属 M3/M5）。
- 不实现 `Bubble Tea v2` TUI 界面（归属 M5；仅在 CLI 根选项预留 `RunTUI` 钩子）。
- 不引入 `github.com/charmbracelet/*`（v1）或 `gopkg.in/yaml.v3` 等当前阶段尚无使用方的依赖。
- 不修改 `.rulesync/`、生成目录、`docs/`、`Makefile` 或 `package.json`。
