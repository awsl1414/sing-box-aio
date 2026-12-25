# Design: verify-pipeline-speedup

## Context

`sing-box-aio` 的 `make verify` 原本通过 `pnpm run verify` 串联 6 个只读检查步骤，同时 `internal/cli/poornet_doctor_test.go` 中的 `TestDoctorCLIJSONAndHuman` 因 `service.Deps` 缺少拨号器注入钩子，在无代理国内网络下触发 8 次 3 秒外网 TCP 拨号超时（总计 ~24 秒）。

## Key Decisions

1. **在 `service.Deps` 暴露 `DoctorDialer sys.DialContextFunc` 而非改动 CLI 层或 `sys` 层**：
   - `sys.DoctorOptions.DialContext` 与 `sys.DialContextFunc` 已经存在，`internal/sys/doctor_test.go` 已有使用 `net.Pipe()` 的成熟离线模式。
   - 仅在 `service.Deps` 新增可选字段并在 `Service.Doctor` 中做 `if opts.DialContext == nil && s.deps.DoctorDialer != nil` 透传，最小化变更面且与 `SysRunner` / `SysRootDir` 约定完全一致。
   - 单元测试使用 `net.Pipe()` 创建内存连接并立即关闭对端，零外网依赖、零监听端口占用、零竞态、纳秒级完成。

2. **使用零外部依赖的 `scripts/verify.mjs` 并发调度只读门禁**：
   - `.github/workflows/ci.yml` 与 `release.yml` 使用 `node-version: 22`，脚本仅使用 `node:child_process`、`node:fs`、`node:path` 与标准 ES 模块语法，完全兼容 Node 22+。
   - 通过 `pnpm exec` 调用本地 `rulesync` 与 `openspec` 二进制（或直接调用 `node_modules/.bin/<tool>` 减少一层 `pnpm exec` 启动开销？实际 `node_modules/.bin` 仅需 `fs.existsSync` 判定，存在时直接执行可进一步节省数百毫秒，缺失时回退 `pnpm exec`）。Wait: 统一用 `node_modules/.bin/<cmd>` 并在缺失时回退 `pnpm exec` 既稳健又更快，同时不引入任何外部依赖。
   - 保持 5 个独立任务组完全并行；组内存在顺序依赖的（`rulesync doctor` → `rulesync generate --check`，`go vet ./...` → `go test ./...`）在组内按序执行，并在前一步失败时立即中止该组并完整上报输出。
   - 支持 `--only <spec|agents|go|all>` 与 `--race` / `VERIFY_RACE=1`，让 `package.json` 的 `spec:validate` 与 `verify` 复用同一份调度实现。
   - 不对 `stdout`/`stderr` 做长度截断；全部成功时仅输出各组名称、状态图标与精确耗时（一位或两位小数秒），失败时完整打印失败组的 stdout 与 stderr。

3. **保留 `Makefile` 的 `make go-test` 使用 `-v`，仅去掉 `package.json` 默认 `verify:go` 的 `-v`**：
   - 日常 `make verify` 与 CI 输出简洁清晰，单包排障仍可直接用 `make go-test` 查看详细测试日志。

## Trade-offs & Risks

- **并发 CPU 竞争**：`go test` 与 4 个轻量 Node CLI 进程并发在多核开发机和 GitHub Actions runner 上几乎无争用，整体耗时由最慢的单个任务组决定（`max` 而非 `sum`）。
- **平台兼容**：Windows 不是目标运行平台，但在 `node_modules/.bin` 解析时仍避免依赖 shell 特性；直接用 `spawn` 执行命令与参数数组（不使用 `shell: true`），避免参数转义与注入风险。
- **OpenSpec / rulesync 只读性**：脚本仅运行 `doctor` / `generate --check` / `validate` 与 `go vet` / `go test`，均为只读检查，无写入竞争。
