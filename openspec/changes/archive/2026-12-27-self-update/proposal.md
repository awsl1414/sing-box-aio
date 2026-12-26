# Proposal: self-update

## Why

目前 `sing-box-aio`（`sbaio`）已具备 `sing-box` 内核的安装与升级能力（`sbaio core upgrade`），但管理工具自身仍需要用户手动重新执行 `scripts/install.sh` 才能升级，运维链路不够闭环。在海外 VPS 与国内代理网络环境下，缺乏原生校验、预检与自动回滚的自更新流程也容易造成二进制损坏或订阅服务长时间不可用。

## What Changes

### 目标

- 新增独立核心包 `internal/selfupdate`，提供可注入、幂等、原子、可回滚的 `Updater` 实现：
  - 复用 `internal/core` 的 `SemVer` / `ParseVersion` 进行语义化版本比较（禁止维护第二套 SemVer 解析器）。
  - 仅支持 `linux/amd64` 与 `linux/arm64`，资产命名与 `.github/workflows/release.yml` 及 `scripts/install.sh` 严格一致（`sing-box-aio-linux-amd64` / `sing-box-aio-linux-arm64`，优先校验 `.sha256` 并在缺失时回退解析 `SHA256SUMS`）。
  - 下载前执行目标二进制目录可写性预检，无权限时在零下载前返回 `app.PermissionError`（退出码 `5`）。
  - 支持同目录临时文件下载（限制最大 128 MiB）、严格 SHA-256 校验、切换前 `<staged> version --json` 自检、同目录备份原子替换（保留 `sbaio -> sing-box-aio` 软链），以及在 `sing-box-aio-sub` 运行中自动联动重启与失败自动回滚。
- 在 `internal/service/self_update.go` 编排 `SelfUpdateCheck` 与 `SelfUpdateApply`，无需 `state.json` 已初始化即可工作，并在 `ServiceManager` 可用时自动接入 `sing-box-aio-sub` 的状态探测与重启。
- 新增顶层 CLI 命令 `sbaio self-update`（标注 `markPrivilegeNone`，支持 `--check` 免 `sudo` 执行，以及 `--version`、`--force`、`--include-prerelease`、`--no-restart-sub`、`--repo`、`--json`）。
- 在 TUI Tab 6（`内核与维护`）明确区分「安装 / 升级 sing-box 内核」与「检查 / 更新 sing-box-aio 自身」，提供一致的表单与结果反馈，并同步更新 `internal/tui/help.go`。
- 同步更新 `README.md`、`README.en.md`、`docs/FEATURE_TREE.md`、`docs/ARCHITECTURE.md`，并补齐 `internal/selfupdate`、`internal/cli`、`internal/tui` 的离线确定性单元测试。

### 非目标（Out of Scope）

- 不修改 `.github/workflows/release.yml` 与 `scripts/install.sh` 的现有资产命名与发布约定。
- 不支持 macOS/Windows 或非 `amd64`/`arm64` 架构的自动替换。
- 不引入任何第三方自更新依赖或历史兼容层。
- 不执行 `make spec-archive`（归档留待合并后统一处理）。
