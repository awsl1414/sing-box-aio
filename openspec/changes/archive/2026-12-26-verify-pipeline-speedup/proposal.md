# Proposal: verify-pipeline-speedup

## Why

当前 `make verify`（及 `go test -race ./...`）耗时过长且日常输出噪音大，严重拖慢本地迭代与 CI 反馈：

1. **单测触发真实外网 TCP 拨号超时**：`internal/service.Deps` 未暴露 `DoctorDialer`，导致 `internal/cli/poornet_doctor_test.go` 中的 `TestDoctorCLIJSONAndHuman` 对 `--peer 1.1.1.1 --port 443 --count 4` 发起 8 次真实外网 TCP 拨号；在国内无代理环境下每次 3s 超时，单个测试耗时约 **24s**，占整体测试耗时绝大多数且带来环境脆弱性。
2. **验证门禁严格串行且输出冗长**：`package.json` 的 `verify` 顺序执行 `check:agents`、`openspec doctor`、`openspec validate --all --strict`、`openspec validate --archived`、`go vet ./...` 与 `go test -v ./...`，独立只读门禁无法并发，且 `-v` 默认打印近 85KB 通过日志，掩盖真正失败信息。

## What Changes

- **注入 `DoctorDialer` 并离线化 CLI Doctor 测试**：
  - 在 `internal/service/service.go` 的 `Deps` 新增 `DoctorDialer sys.DialContextFunc`（生产默认 `nil`，回退 `sys.RunNetworkDoctor` 内标准 `net.Dialer`）。
  - 在 `internal/service/doctor.go` 的 `Service.Doctor` 中，当 `opts.DialContext == nil && s.deps.DoctorDialer != nil` 时自动注入 `s.deps.DoctorDialer`。
  - 在 `internal/cli/poornet_doctor_test.go` 的 `TestDoctorCLIJSONAndHuman` 中注入基于 `net.Pipe()` 的确定性离线 `DoctorDialer`，彻底消除外网拨号与 24s 超时，同时 100% 保留原有 JSON、人类输出、`ICMP:`、无效参数及只读不创建 `state.json` 断言（并校验 TCP 输出仍完整存在）。
- **新增零依赖并行验证调度脚本并精简默认输出**：
  - 新增 `scripts/verify.mjs`（仅使用 Node.js 内置 `node:child_process`、`node:fs`、`node:path` 模块，兼容 Node 22+），并发执行 5 个相互独立的只读校验组：
    1. `rulesync doctor` + `rulesync generate --check`（顺序配对）
    2. `openspec doctor`
    3. `openspec validate --all --strict`
    4. `openspec validate --archived`
    5. Go 校验组（`go vet ./...` 完成后执行 `go test ./...`；支持 `--race` 与 `VERIFY_RACE=1`）
  - 汇总每组精确耗时与总耗时；全部通过时输出简洁摘要；任一组失败时完整输出其 stdout/stderr 并以非零码退出。
  - 更新 `package.json`：
    - `"spec:validate"` 改为 `node scripts/verify.mjs --only spec`
    - `"verify:go"` 去掉日常 `-v` 刷屏（`Makefile` 的 `go-test` 仍保留 `-v` 供排障使用）
    - `"verify"` 改为 `node scripts/verify.mjs`
  - 确认 `.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 在 Node 22 下与新 `make verify` / `scripts/verify.mjs` 完全兼容。

## Non-Goals (Out of Scope)

- 不修改 `internal/tui/`（避免与并行任务冲突）。
- 不削减任何校验项、不跳过测试、不降低覆盖率。
- 不改变 `Makefile` 中 `make go-test` 的 `-v` 排障行为。
- 不修改 `.rulesync/` 或手改生成目录，不切换分支或执行 `git push`。
