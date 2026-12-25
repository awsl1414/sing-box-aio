## Tasks

- [x] 1. 在 `service.Deps` 增加 `SysRootDir` 并在 `Service.Doctor` 中透传至 `sys.DoctorOptions.RootDir`。
- [x] 2. 修复 `internal/cli/poornet_doctor_test.go` 与 `internal/service/poornet_doctor_test.go` 的 Linux `/proc` 宿主机依赖，注入隔离的 `t.TempDir()` 与模拟 `/proc` 文件。
- [x] 3. 新增 `internal/render/singbox_live_test.go`，覆盖服务端主力 3 协议、服务端全 8 协议及客户端 Sing-box 矩阵的真实 `sing-box check` 零弃用校验。
- [x] 4. 强化 `.github/workflows/ci.yml`（`workflow_dispatch`、`gofmt`、`sing-box 1.14.11` 真核门禁、`scripts/install.sh` 冒烟验证、`actionlint` 作业）。
- [x] 5. 升级 `.github/workflows/release.yml`（`verify` 门禁补齐、预发布 tag 自动识别、`dist/install.sh`、发布前真二进制冒烟验证、`--clobber` 幂等重跑）。
- [x] 6. 新增 `.github/dependabot.yml`（`gomod`、`npm`、`github-actions` 每周更新，PR 上限 5）。
- [x] 7. 执行 `gofmt -l .`、`make verify`、`go test -race ./...`、`actionlint` 及 YAML v3 解析校验，确认全部通过（禁止执行 `make spec-archive`）。
