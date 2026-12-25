# Proposal: gitlab-direct-links-and-release-ci

## Why

基于 `dev @ 0c06d99` 的既有交付，`internal/notify/gitlab.go` 已支持纯 Go GitLab REST API v4 订阅文件原子批量推送，但尚缺少推送结果中的标准 API v4 Raw 订阅直链及显式鉴权直链构建辅助函数（对应 `docs/FEATURE_TREE.md` 模块 8）。同时，仓库已具备极简 POSIX 安装引导脚本 `scripts/install.sh`（见 `docs/ARCHITECTURE.md` §6 M5），但尚未配置 GitHub Actions 自动化门禁与跨架构静态发布流水线，无法在 PR/push 阶段持续验证并按 tag 稳定产出 `linux/amd64` 与 `linux/arm64` 单二进制及校验文件。

## What Changes

### 目标

- 增强 `internal/notify/gitlab.go`：
  - 新增 `GitLabFileLink` 结构体（`Path`、`RawURL`、`AuthRawURL`）；
  - 在 `GitLabPushResult` 中新增 `FileLinks []GitLabFileLink` 字段，在推送成功与无变更跳过两种路径下均自动填充不含明文 token 的标准 API v4 Raw 直链；
  - 新增显式辅助函数 `BuildGitLabRawURL(cfg state.GitLabConfig, filePath string, withToken bool) (string, error)`，对含 `/` 的 `group/subgroup/repo`、`filePath` 及 `branch` 执行正确 URL 编码；仅当 `withToken == true` 时附加 `private_token` 查询参数，`withToken == false` 时确保零 token 泄露。
- 在 `internal/notify/notify_test.go` 中补充表驱动单元测试，覆盖数字 `project_id` 与多级 `group/subgroup/repo` 路径编码、子目录文件路径编码、分支特殊字符编码、`withToken=false` 严禁包含 token、`withToken=true` 正确拼接 `private_token`、`PushFiles` 结果在提交与跳过场景下自动填充 `FileLinks`，以及报错链路脱敏。
- 新增 `.github/workflows/ci.yml`：覆盖 `push`（`main`、`dev`）与 `pull_request`，最小权限 `contents: read`，串联 `pnpm install --frozen-lockfile`、`make sync`、`make verify`、`go test -race ./...`、`sh -n scripts/install.sh && sh scripts/install_test.sh` 以及 `linux/amd64` 与 `linux/arm64`（`CGO_ENABLED=0`）交叉编译校验。
- 新增 `.github/workflows/release.yml`：覆盖 `v*` tag 推送与 `workflow_dispatch`，先执行完整验证门禁，再以 `CGO_ENABLED=0` 静态交叉编译 `sing-box-aio-linux-amd64` 与 `sing-box-aio-linux-arm64`（注入 `-ldflags` 版本元数据），生成与 `scripts/install.sh` 100% 匹配的 `<asset>.sha256` sidecar 及汇总 `SHA256SUMS`，并通过 `gh release create` 发布资产与自动 Release Notes。

### 非目标（Out of Scope）

- 不修改 `go.mod`、`go.sum`、`internal/state/**`、`internal/sys/**`、`internal/routing/**`、`internal/render/**`、`internal/service/**`、`internal/cli/**`、`internal/tui/**`、`scripts/**`、`.rulesync/**`、`docs/**` 或 `Makefile`。
- 不在 `internal/cli` 或 `internal/tui` 中接线 `--with-token` 或二维码展示参数（留待后续批次接入）。
- 不修改 `scripts/install.sh` 现有下载 URL 与校验文件名约定，而由 `release.yml` 严格对齐既有约定。
- 不执行 `make spec-archive`，归档由后续合并统一处理。
