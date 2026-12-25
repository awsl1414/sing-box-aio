# gitlab-direct-links-and-release-ci Specification

## Purpose

规范 `internal/notify` 中 GitLab REST API v4 Raw 订阅直链的构造与安全约束（默认零 token 泄露、显式按需生成鉴权直链），以及 GitHub Actions 自动化 CI 门禁与 `linux/amd64`、`linux/arm64` 跨架构静态 Release 发布流水线的产物命名与 `scripts/install.sh` 一致性契约。

## ADDED Requirements

### Requirement: GitLab REST API v4 Raw direct link builder
The `internal/notify` package SHALL expose `BuildGitLabRawURL(cfg state.GitLabConfig, filePath string, withToken bool) (string, error)` to construct standard GitLab REST API v4 raw file URLs of the form `<baseURL>/api/v4/projects/<urlEncodedProjectID>/repository/files/<urlEncodedFilePath>/raw?ref=<urlEncodedBranch>`, reusing existing base URL and file path validation rules.

#### Scenario: Numeric and nested group project path encoding
- **WHEN** `BuildGitLabRawURL` is called with either a numeric `project_id` (such as `42`) or a nested path (such as `group/subgroup/repo`), a subdirectory `filePath` (such as `sub/singbox.json`), and a branch containing special characters (such as `vps/01 main`)
- **THEN** it SHALL percent-encode `project_id` and `filePath` with `url.PathEscape` (turning `/` into `%2F`), query-escape `branch` with `url.QueryEscape`, default empty `base_url` to `DefaultGitLabBaseURL`, and default empty `branch` to `main`.

#### Scenario: Default mode never leaks private token
- **WHEN** `BuildGitLabRawURL` is called with `withToken == false`, even if `cfg.Token` is populated
- **THEN** the returned URL MUST NOT contain `private_token`, the raw token, or URL-escaped forms of the token, and empty `cfg.Token` SHALL be accepted.

#### Scenario: Explicit authenticated URL appends encoded private token
- **WHEN** `BuildGitLabRawURL` is called with `withToken == true` and a valid non-empty `cfg.Token`
- **THEN** the returned URL SHALL append `&private_token=<url.QueryEscape(token)>`; if `cfg.Token` is empty or contains whitespace/control characters, it SHALL return an `app.ExitValidation` error.

#### Scenario: Invalid base URL, project ID, or file path fails explicitly
- **WHEN** `cfg.BaseURL` has a non-HTTP(S) scheme or missing host, `cfg.ProjectID` is empty, or `filePath` is empty, starts/ends with `/`, contains `..`, or contains backslashes/control characters
- **THEN** `BuildGitLabRawURL` SHALL return a validation `*app.AppError`.

### Requirement: PushFiles populates non-secret FileLinks metadata
`GitLabPushResult` SHALL include `FileLinks []GitLabFileLink` (`json:"file_links,omitempty"`), where `GitLabFileLink` exposes `Path`, `RawURL`, and `AuthRawURL` (`json:"auth_raw_url,omitempty"`).

#### Scenario: FileLinks populated on commit and no-change skip paths
- **WHEN** `GitLabClient.PushFiles` succeeds with a commit or skips committing because all files are unchanged
- **THEN** `result.FileLinks` SHALL contain one entry per pushed file in normalized input order, with `RawURL` set to the non-authenticated GitLab API v4 raw URL and `AuthRawURL` left empty so tokens are never exposed by default in logs or results.

### Requirement: Automated GitHub Actions CI quality gate
The repository SHALL provide `.github/workflows/ci.yml` triggered on `push` to `main` and `dev` as well as `pull_request`, using minimal `contents: read` permissions and current non-deprecated official actions.

#### Scenario: CI executes full verification and cross-architecture build checks
- **WHEN** a push to `main`/`dev` or pull request runs the `CI` workflow
- **THEN** it SHALL install dependencies with `pnpm install --frozen-lockfile`, run `make sync` to populate gitignored generated directories, run `make verify`, run `go test -race ./...`, run `sh -n scripts/install.sh && sh scripts/install_test.sh`, and verify `CGO_ENABLED=0` cross-compilation for both `linux/amd64` and `linux/arm64`.

### Requirement: Cross-architecture Release workflow matching scripts/install.sh
The repository SHALL provide `.github/workflows/release.yml` triggered on `push` of `v*` tags and `workflow_dispatch`, running verification before building and publishing static release artifacts with `contents: write` scoped strictly to the release job.

#### Scenario: Release assets and checksums match scripts/install.sh contract
- **WHEN** the `Release` workflow runs for a `v*` tag
- **THEN** it SHALL build `CGO_ENABLED=0` binaries named `sing-box-aio-linux-amd64` and `sing-box-aio-linux-arm64` with `-ldflags` injecting `main.version`, `main.commit`, and `main.buildDate`, generate both per-asset sidecar files (`sing-box-aio-linux-amd64.sha256`, `sing-box-aio-linux-arm64.sha256`) matching `scripts/install.sh`'s `${BINARY_URL}.sha256` expectation and a combined `SHA256SUMS` manifest, verify all checksums, and publish all five assets via `gh release create` with `--generate-notes`.
