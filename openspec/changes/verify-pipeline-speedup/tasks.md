# Tasks: verify-pipeline-speedup

- [x] 1. 在 `openspec/changes/verify-pipeline-speedup/` 创建完整变更提案并通过基础校验
- [x] 2. 在 `internal/service/service.go` 的 `Deps` 新增 `DoctorDialer sys.DialContextFunc`，并在 `internal/service/doctor.go` 的 `Service.Doctor` 中注入
- [x] 3. 在 `internal/cli/poornet_doctor_test.go` 为 `TestDoctorCLIJSONAndHuman` 注入基于 `net.Pipe()` 的确定性离线 `DoctorDialer` 并保留全部断言
- [x] 4. 核查 `internal/cli/`、`internal/service/`、`internal/sys/` 测试中是否还有其他外网拨号或多余等待
- [x] 5. 新增零依赖并行验证调度脚本 `scripts/verify.mjs` 并更新 `package.json` 的 `spec:validate`、`verify:go`、`verify`
- [x] 6. 核对 `.github/workflows/ci.yml` 与 `.github/workflows/release.yml` 与新 `make verify` 兼容
- [x] 7. 运行 `gofmt -w .`、冷/热 `make verify`、`go test -race -count=1 ./...`、`pnpm run check:agents`、`pnpm run spec:validate` 并记录前后耗时对比
- [x] 8. 勾选全部任务并提交原子 Conventional Commit（禁止修改 `internal/tui/`、禁止 `git push`）
