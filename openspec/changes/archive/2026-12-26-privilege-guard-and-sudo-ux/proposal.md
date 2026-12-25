# Proposal: privilege-guard-and-sudo-ux

## Why

在 Linux VPS 上以普通用户运行 `sing-box-aio`（`sbaio`）或安装脚本时，现有权限语义与用户体验存在多处断层：

1. **缺少独立权限错误码**：`internal/app/errors.go` 未定义权限不足专用退出码，底层 `os.ErrPermission` / `EACCES` / `EPERM` 被吞并进普通 `ExitSystem (1)`（`state_load_failed` / `internal_error`），且部分直接调用 `Store.Load()` 的路径在遇权限错误时可能静默忽略或误判状态。
2. **缺少前置声明式 CLI 权限门禁**：非 root 用户执行 `sbaio`（TUI）或系统级子命令时，往往先进入 AltScreen 闪屏或执行到一半才报错，且缺少精确还原原始参数的 `sudo sbaio ...` 可复制重跑提示；`--json` 模式也缺乏稳定 `permission_denied` 契约。
3. **TUI 缺少纵深防御**：当 `state.json` 已存在（`0600`）但无权读取时，若发生权限错误且 `m.status == nil`，仪表盘视图会误落入未初始化欢迎引导页（`renderWelcomeOnboarding`），且报错横幅会直接暴露英文底层错误。
4. **安装脚本先下载后校验目录权限**：`scripts/install.sh` 在 `install_binary_and_symlink` 阶段才检查 `INSTALL_DIR` 可写性，导致非 root 场景浪费网络下载二进制后才失败，且安装成功后的 `Next steps` 未按是否 root 动态给出 `sudo sbaio` 指引。

## What Changes

- **统一权限错误码与服务层语义（`internal/app/errors.go`、`internal/service/`）**：
  - 新增稳定退出码 `ExitPermission = 5`、`PermissionError(code, message, err)` 与 `IsPermissionError(err)`（识别 `os.ErrPermission`、`syscall.EACCES`、`syscall.EPERM` 及 `ExitCode == ExitPermission`）。
  - 在 `service.go`（`loadState`、`saveState`、`Init`、`applySubServerChange`）、`apply.go`（`ApplyWithOptions`）与 `uninstall.go`（`Uninstall`）直接读取/保存 `state.json` 处优先判定 `app.IsPermissionError(err)`，返回 `app.PermissionError("permission_denied", ...)`。
- **声明式 CLI 权限策略与 `sudo` 提示重构（`internal/cli/privilege.go`、`internal/cli/root.go` 及免 root 命令标注）**：
  - 在 `cli.Options` 新增可注入探测钩子 `EffectiveUID func() int` 与 `RuntimeGOOS string`。
  - 使用 Cobra Command Annotations 声明权限等级（`privilegeNone` / `privilegeSystem`），明确标注 `version`、`completion`、`doctor`、`route preset list`，并自动豁免 `help`、`__complete`、`__completeNoDesc`、非 Runnable 父级分组命令、非法 flag/子命令校验以及无参非 TTY/无 `RunTUI` 的根命令帮助输出。
  - 实现 `isSystemManagedPath(statePath)`，仅在 Linux 非 root 且目标路径位于系统受管目录（空/默认路径、`/etc`、`/var/lib/sing-box`、`/var/lib/sing-box-aio`、`/usr`、`/lib`、`/root`）时执行前置拦截，放行显式临时路径（`--state /tmp/...` 等）并由统一错误归一化兜底。
  - 实现 `formatSudoCommand(args)` 安全引用原始参数，统一 `normalizeError` 将任何权限错误归口为 `permission_denied`（退出码 `5`）；人类模式输出清晰中文错误与精确 `sudo sbaio ...` 重跑建议，`--json` 模式保持纯净 `stdout` 信封且 `stderr` 零杂音，`message` 包含 `sudo sbaio ...` 建议。
  - `errorHint` 中 `already_initialized` 按当前是否 root 动态展示 `sudo sbaio status` 或 `sbaio status`。
- **TUI 纵深防御（`internal/tui/model.go`、`internal/tui/view_dashboard.go`）**：
  - `loadSnapshotCmd()` 遇 `app.IsPermissionError(err)` 明确保持 `uninitialized = false` 并记录 `loadErr`，禁止误进欢迎引导页；在 `renderDashboard()` 中优先渲染中文权限不足提示卡片。
  - 统一通过 `formatTUIError` 将快照刷新与所有异步写操作的权限错误转换为中文提示（引导按 `q` 退出后运行 `sudo sbaio`）。
- **安装脚本前置校验与提示统一（`scripts/install.sh`、`scripts/install_test.sh`）**：
  - 在 `--dry-run` 分支之后、`download_file` 之前新增 `check_install_dir_writable()`，对已存在目标目录或最近已存在祖先目录检查可写性，不可写时零下载快速失败并保留 `(try running with sudo)` 关键词及 `--install-dir ~/.local/bin` 提示。
  - 安装成功后按 `id -u` 动态展示 `sudo sbaio` / `sbaio` 启动指引。
  - 在 `scripts/install_test.sh` 补充不可写目录零下载拦截与 `--dry-run` 不受影响的回归测试。

## Non-Goals (Out of Scope)

- 不修改 `.rulesync/` 或手改生成的 Agent 配置目录（`.claude/`、`.cursor/`、`.codex/`、`.agents/`）。
- 不修改现有 `state.json` Schema、渲染器或 `sing-box` 配置文件格式。
- 不在代码中自动提权调用 `sudo` 子进程或修改宿主机 `sudoers` 配置。
- 不执行 `git push` 或切换当前分支。
