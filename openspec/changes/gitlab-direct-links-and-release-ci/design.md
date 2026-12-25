# Design: gitlab-direct-links-and-release-ci

## GitLab REST API v4 Raw 直链设计

1. **复用既有校验与编码约定**：
   - `internal/notify/gitlab.go` 的 `probeFileAction` 已使用 `validateHTTPBaseURL`、`validateGitLabFilePath`、`url.PathEscape(projectID)`、`url.PathEscape(filePath)` 与 `url.QueryEscape(branch)`。
   - 新增内部纯函数 `buildGitLabRawURL(baseURL, projectID, branch, cleanPath string) string`，供 `BuildGitLabRawURL` 与 `PushFiles` 共享，确保探测 URL 与返回的 Raw 直链编码 100% 一致。
2. **默认零泄露与显式鉴权分离**：
   - `GitLabFileLink` 将 `AuthRawURL` 标记为 `omitempty`，`PushFiles` 仅填充 `Path` 与无 token 的 `RawURL`，避免常规日志、JSON 输出或错误路径意外泄露 `private_token`。
   - `BuildGitLabRawURL(cfg, filePath, withToken)` 在 `withToken == false` 时不读取、不要求 `cfg.Token`；仅在显式 `withToken == true` 时校验 token 非空且不含空白/控制字符，并以 `&private_token=<url.QueryEscape(token)>` 附加在末尾。
3. **无变更跳过路径同样返回直链**：
   - 无论 `PushFiles` 执行了新提交还是因内容未变化跳过提交，只要文件已在远端分支就绪，均按输入顺序填充 `result.FileLinks`。

## GitHub Actions CI & Release 流水线设计

1. **Action 版本与最小权限**：
   - 统一采用当前官方主版本：`actions/checkout@v4`、`pnpm/action-setup@v4`（自动读取 `package.json` 的 `packageManager`）、`actions/setup-node@v4`（`cache: pnpm`）、`actions/setup-go@v5`（`go-version-file: go.mod`）。
   - `ci.yml` 全局仅声明 `permissions: { contents: read }`。
   - `release.yml` 拆分为 `verify`（`contents: read`）与 `release`（`needs: verify`，`contents: write`）两个 job，确保未通过验证门禁时不会创建 Release 或上传制品；且用户输入 `inputs.tag` 经 `env:` 传递，杜绝脚本注入。
2. **与 `scripts/install.sh` 严格对齐的资产命名**：
   - 核查 `scripts/install.sh` 的 `resolve_urls`：默认二进制 URL 为 `.../releases/download/<tag>/sing-box-aio-<os>-<arch>`，默认校验 URL 为 `${BINARY_URL}.sha256`。
   - 因此 `release.yml` 产出 5 个资产：
     - `sing-box-aio-linux-amd64`
     - `sing-box-aio-linux-amd64.sha256`
     - `sing-box-aio-linux-arm64`
     - `sing-box-aio-linux-arm64.sha256`
     - `SHA256SUMS`（汇总两架构校验值，方便人工批量校验）
   - 编译参数核查 `cmd/sing-box-aio/main.go` 确认存在变量 `version`、`commit`、`buildDate`，通过 `-trimpath -ldflags "-s -w -X main.version=... -X main.commit=... -X main.buildDate=..."` 注入。
3. **Release 发布方式**：
   - 使用 runner 内置 `gh` CLI 与 `GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}` 调用 `gh release create ... --generate-notes`；若 `workflow_dispatch` 传入尚不存在的 tag，则自动附加 `--target "${GITHUB_SHA}"`。
