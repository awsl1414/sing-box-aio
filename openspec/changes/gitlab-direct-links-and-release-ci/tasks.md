# Tasks: gitlab-direct-links-and-release-ci

- [x] 1. 编写 OpenSpec 变更产物（`proposal.md`、`specs/gitlab-direct-links-and-release-ci/spec.md`、`design.md`、`tasks.md`）
- [x] 2. 在 `internal/notify/gitlab.go` 中新增 `GitLabFileLink`、扩展 `GitLabPushResult.FileLinks`，并实现 `BuildGitLabRawURL` 与内部共享 URL 构造函数
- [x] 3. 在 `internal/notify/notify_test.go` 中补充表驱动测试，覆盖数字/多级项目路径编码、子目录文件编码、`withToken` 开关、零泄露与 `PushFiles` 填充 `FileLinks`（含跳过场景与错误脱敏）
- [x] 4. 新增 `.github/workflows/ci.yml`，覆盖最小权限、依赖安装、`make sync`、`make verify`、`go test -race ./...`、`scripts/install.sh` 检查/测试及 `linux/amd64` + `linux/arm64` 交叉编译
- [x] 5. 新增 `.github/workflows/release.yml`，覆盖验证前置、`CGO_ENABLED=0` 静态构建与 `-ldflags` 注入、`.sha256` sidecar 与 `SHA256SUMS` 生成校验及 `gh release create` 发布（与 `scripts/install.sh` 命名 100% 一致）
- [x] 6. 运行 `gofmt -l .`、`make verify`、`go test -race ./...` 及 YAML / 资产命名校验，确保全部通过后提交原子 commit
