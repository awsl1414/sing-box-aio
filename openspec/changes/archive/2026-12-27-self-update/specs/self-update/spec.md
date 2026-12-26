# Specification: self-update

## Purpose

为 `sing-box-aio`（`sbaio`）提供安全、幂等、原子且可回滚的原生程序自更新能力，通过独立核心包、共享服务编排层、CLI 与 TUI 双一等公民实现端到端更新闭环，并与现有 `sing-box` 内核更新清晰区分。

## ADDED Requirements

### Requirement: 平台校验与 GitHub Release 版本检查
`internal/selfupdate` MUST 仅允许 `linux/amd64` 与 `linux/arm64` 平台执行检查与更新，并复用 `internal/core` 的 `SemVer` 与 `ParseVersion` 进行语义化版本比较。`Check` 操作 MUST 为纯只读且免 root 权限。

#### Scenario: 检查最新稳定版发现可用更新
- **WHEN** 当前版本为 `0.1.1-dev` 或非法/开发标记（如 `dev`、`none`），且 `/repos/{repo}/releases/latest` 返回 `v0.1.1` 及匹配当前架构的二进制与校验和资产
- **THEN** `Check` 返回 `UpdateAvailable=true`、`LatestVersion="v0.1.1"`、`AssetName="sing-box-aio-linux-<arch>"` 与对应的下载及校验和地址

#### Scenario: 当前已是最新版本
- **WHEN** 当前版本与目标稳定版相同（或更高）且未开启 `--force` 或指定版本
- **THEN** `Check` 返回 `UpdateAvailable=false`，`Apply` 幂等返回 `Updated=false`、`AlreadyUpToDate=true` 且不下载二进制

#### Scenario: 包含预发布或指定版本检查
- **WHEN** 指定 `IncludePrerelease=true` 或显式传入 `Version="0.1.1"` / `"v0.1.1"`
- **THEN** 包含预发布模式从 `/repos/{repo}/releases` 过滤非 draft 并按 SemVer 取最高版本；指定版本模式自动补全前导 `v` 并查询 `/repos/{repo}/releases/tags/{tag}`

#### Scenario: 校验和资产回退解析 SHA256SUMS
- **WHEN** Release 缺失 `sing-box-aio-linux-<arch>.sha256` 但包含 `SHA256SUMS`
- **THEN** `Check` 回退选中 `SHA256SUMS`，`Apply` 从多行清单中精准解析对应架构文件名的 SHA-256 哈希

#### Scenario: 不受支持的平台被拦截
- **WHEN** `GOOS` 或 `GOARCH` 不属于 `linux/amd64` 或 `linux/arm64`
- **THEN** 返回退出码为 `3`（`ValidationError`）的简体中文错误提示

### Requirement: 下载前权限预检与原子校验替换
`Apply` MUST 在发起任何下载请求前预检目标二进制真实所在目录的可写性；下载、校验和核对、预切换自检与备份替换 MUST 在同文件系统目录内完成，且在失败时保持现有二进制可用。

#### Scenario: 无写权限时零下载返回退出码 5
- **WHEN** 普通用户无权写入目标二进制真实目录
- **THEN** `Apply` 在发起任何 HTTP 请求前返回 `app.PermissionError("self_update_permission_denied", ...)`（退出码 `5`），CLI 提示使用 `sudo` 重新运行

#### Scenario: SHA-256 校验失败不覆盖现有二进制
- **WHEN** 下载的二进制哈希与 `.sha256` 或 `SHA256SUMS` 记录不一致
- **THEN** 立即清理临时文件并返回校验错误，现有二进制保持不变

#### Scenario: 切换前自检失败不覆盖现有二进制
- **WHEN** 暂存二进制执行 `<staged> version --json` 返回非零退出码、非法 JSON 或版本号与目标不符
- **THEN** 立即清理临时文件并返回校验错误，现有二进制保持不变

#### Scenario: 原子替换并保留软链
- **WHEN** 通过 `sbaio` 软链调用更新，且校验与自检全部通过
- **THEN** 解析真实可执行文件路径进行同目录备份与原子 `os.Rename` 替换，保留 `sbaio -> sing-box-aio` 软链，成功后删除备份文件

### Requirement: 订阅服务联动重启与失败自动回滚
当未设置 `--no-restart-sub` 且 `sing-box-aio-sub` 正在运行时，`Apply` MUST 在替换二进制后自动重启该服务，并在重启失败时回滚旧版二进制。

#### Scenario: 订阅服务运行中重启成功
- **WHEN** 更新前 `sing-box-aio-sub` 处于 active 状态且更新后重启成功
- **THEN** 结果包含 `SubServiceWasActive=true`、`SubServiceRestarted=true`、`Updated=true`，并清理备份文件

#### Scenario: 订阅服务重启失败自动回滚
- **WHEN** 原子替换后重启 `sing-box-aio-sub` 失败
- **THEN** 自动将备份恢复为目标二进制并尝试重启旧版 `sing-box-aio-sub`，返回包含根因与回滚结果的错误

### Requirement: CLI 与 TUI 双一等公民对等
`sbaio self-update` 与 TUI Tab 6（`内核与维护`）MUST 共享 `internal/service` 编排层，无需 `state.json` 已初始化即可检查与更新程序自身，并清晰区分 `sing-box` 内核与 `sing-box-aio` 自身两类更新。

#### Scenario: CLI 支持完整参数与免 root 检查
- **WHEN** 执行 `sbaio self-update --check --json`
- **THEN** 无需 root 权限即可输出包含 `ok: true` 及版本对比字段的标准 JSON 信封，且支持 `--version`、`--force`、`--include-prerelease`、`--no-restart-sub`、`--repo`

#### Scenario: TUI 清晰区分两类更新
- **WHEN** 打开 Tab 6（`内核与维护`）或其动作菜单
- **THEN** 原有内核升级明确标注为「安装 / 升级 sing-box 内核」，同时提供「检查 / 更新 sing-box-aio 自身」入口与表单（支持仅检查、更新到最新稳定版、切换到指定版本、包含预发布、自动重启订阅服务）
