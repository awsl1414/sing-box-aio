# Design: init-go-scaffold-and-state

## Context

`sing-box-aio` 需要一个清晰、低耦合、零多余依赖的 Go 工程骨架，为 M1–M5 所有业务模块提供统一状态模型与命令行契约。根据 `docs/ARCHITECTURE.md`，CLI 与 TUI 为双一等公民，两者共享 `internal/` 业务层；当前 M0 阶段聚焦 Go 模块、单一事实状态模型、`app` 契约与基础 Cobra CLI。

## Directory Structure

```text
sing-box-aio/
├── cmd/
│   └── sing-box-aio/
│       └── main.go              # 薄壳入口：构建信息注入、调用 cli.Execute、返回稳定退出码
├── internal/
│   ├── app/
│   │   ├── errors.go            # ExitCode 常量、AppError、ExitCodeOf
│   │   └── response.go          # JSON 响应封装（ok/data/error）与 BuildInfo
│   ├── state/
│   │   ├── model.go             # docs/ARCHITECTURE.md §3.1 完整结构体与常量
│   │   ├── defaults.go          # DefaultState 与安全随机凭据生成器
│   │   ├── validate.go          # Migrate() 版本迁移框架与 Validate() 约束校验
│   │   ├── redact.go            # RedactedCopy() 深拷贝与敏感字段脱敏
│   │   ├── store.go             # Store: Load / Save（原子写入 + 0600）/ Export / Import
│   │   └── *_test.go            # 表驱动单元测试
│   └── cli/
│       ├── root.go              # RootOptions、全局 flag、TTY 检测与 RunTUI 钩子
│       ├── version.go           # version 子命令
│       ├── completion.go        # completion bash|zsh|fish 子命令
│       ├── state.go             # state show|export|import|override 子命令
│       └── *_test.go            # 使用 SetArgs/SetOut/SetErr + t.TempDir() 的单测
├── go.mod
└── go.sum
```

## Key Technical Decisions

### 1. 零重依赖与标准库优先
- 仅引入 `github.com/spf13/cobra`（M0 唯一直接依赖）。
- 随机数使用 `crypto/rand`，UUIDv4 按 RFC 4122 由标准库生成，Base64/Hex 编码使用 `encoding/base64` 与 `encoding/hex`。
- 原子文件替换使用 `os.MkdirAll(dir, 0o700)` + `os.CreateTemp(dir, ".state-*.tmp")` + `Write` + `Chmod(0o600)` + `Sync` + `Close` + `os.Rename`，任何步骤出错时清理临时文件且保留原有 `state.json`。

### 2. 状态 Schema 迁移与校验契约
- `CurrentSchemaVersion = 1`。
- `Migrate(raw []byte) ([]byte, error)` 先解析顶层 `schema_version`：
  - 缺失或为 `0` 时迁移补全为 `1`；
  - 等于 `1` 时原样透传；
  - 小于 `0` 或大于 `CurrentSchemaVersion` 时返回校验错误，防止旧版二进制静默损坏新版状态文件。
- `Validate()` 对关键字段执行强校验：
  - `schema_version == CurrentSchemaVersion`
  - `server.prefer_output_ip` 仅允许 `v4` / `v6`（空串拒绝）
  - `certificates.providers[*].type` 仅允许 `acme` / `cloudflare_origin_ca`
  - `certificates.providers[*].key_type` 严禁 `ed25519`（仅允许 `ecdsa-p256`、`ecdsa-p384`、`rsa-2048`、`rsa-4096` 或空默认），遵循 `sing-box >= 1.14` 零弃用与 Hysteria-2 拟态约束
  - `certificates.managed[*].source_type` 仅允许 `local` / `http` / `webdav` / `s3`
  - 8 个协议的 `port` 范围校验（`0` 仅限未启用协议，`1..65535`）及启用态 Hysteria-2 禁止绑定 `ed25519` provider
  - `routing.ip_strategy`、`routing.ruleset.provider`、`routing.ruleset.mirror`、`routing.client_profile.preset`、`routing.client_profile.final_policy`、`routing.custom_rules[*].scope` 枚举校验
  - `subscription.server.tls_mode` 枚举校验

### 3. 深拷贝脱敏策略
- `RedactedCopy()` 通过 JSON 往返实现独立深拷贝（保证原 `State` 与嵌套 slice/map 完全隔离），再统一将非空敏感字段替换为 `"***REDACTED***"`。
- 涉及敏感字段：`core.api.secret`、`certificates.managed[*].remote.access_key` / `secret_key`、`protocols` 下各类密码/私钥/UUID/short_id/obfs 密码/stls_password/ss_password、`tunnel.cloudflared.token`、`routing.warp.private_key`、`subscription.server.token`、`subscription.gitlab.token`、`subscription.telegram.bot_token`，以及 `routing.external_outbounds[*].password`。

### 4. CLI 退出码与输出契约
- `ExitOK = 0`、`ExitSystem = 1`、`ExitUsage = 2`、`ExitValidation = 3`、`ExitNotFound = 4`。
- 根命令设置 `SilenceUsage: true` 与 `SilenceErrors: true`，由 `ExecuteContext` 统一根据 `--json` 渲染错误（JSON 模式下写 `stdout` 保证管道可解析，文本模式下写 `stderr`）并返回确定退出码。
- `completion bash|zsh|fish` 使用 Cobra 内置补全生成器，限制精确参数 `bash|zsh|fish` 避免未知 Shell 误产出。
- 预留 `Options.RunTUI func(ctx context.Context, opts *Options) error` 钩子；当无参且 stdin+stdout 均为 TTY 且 `RunTUI != nil` 时调用 TUI，否则输出帮助并返回 `ExitOK`。

### 5. `state override set` 输入解析
- 当参数以 `@` 开头时按文件路径读取；若参数是现有普通文件则读取文件内容；否则按内联 JSON 字符串解析。
- 使用严格校验确保反序列化结果是 JSON 对象（`map[string]any`，拒绝 `null`、数组、数字、字符串与尾随垃圾 token）。
