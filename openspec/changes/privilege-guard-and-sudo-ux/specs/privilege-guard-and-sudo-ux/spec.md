# privilege-guard-and-sudo-ux Specification

## Purpose

统一 `sing-box-aio` 从安装脚本、应用错误码、服务层状态读写、CLI 声明式权限门禁到 TUI 纵深防御的权限治理与 `sudo` 引导体验，确保普通用户不会遭遇静默误判、AltScreen 闪屏、无意义二进制下载或晦涩底层英文权限报错，并在 CLI 人类模式与 `--json` 自动化模式下提供稳定退出码 `ExitPermission (5)` 与精确可复制的 `sudo sbaio ...` 重跑建议。

## ADDED Requirements

### Requirement: Stable ExitPermission error code and service-layer classification
The application error model SHALL define `ExitPermission = 5`, `PermissionError(code, message, err)`, and `IsPermissionError(err)` that recognizes `os.ErrPermission`, `syscall.EACCES`, `syscall.EPERM`, and `*app.AppError` with `ExitCode == ExitPermission`. Service methods that read or write `state.json` SHALL check `app.IsPermissionError(err)` before classifying errors as `state_not_found`, validation, or generic `ExitSystem` failures.

#### Scenario: Permission error is recognized across wrapped error chains
- **WHEN** `app.IsPermissionError` receives `os.ErrPermission`, `syscall.EACCES`, `syscall.EPERM`, a wrapped error, or an `*app.AppError` with `ExitPermission`
- **THEN** it SHALL return `true` and `app.ExitCodeOf(app.PermissionError(...))` SHALL return `5`.

#### Scenario: Service state operations never misclassify permission denial
- **WHEN** `loadState`, `saveState`, `Init`, `ApplyWithOptions`, `applySubServerChange`, or `Uninstall` encounters a permission error while accessing `state.json`
- **THEN** it SHALL return `app.PermissionError("permission_denied", ...)` with exit code `5` rather than `state_not_found`, silent ignore, or `ExitSystem`.

### Requirement: Declarative CLI privilege policy and preflight sudo guard
The CLI SHALL classify command privilege requirements via Cobra command annotations (`privilegeNone` vs default `privilegeSystem`), support injectable `EffectiveUID` and `RuntimeGOOS` hooks on `cli.Options`, and enforce preflight permission checks only when running on Linux as non-root against a system-managed state path.

#### Scenario: Exempt commands, help, parent groups, and non-TTY root run without root
- **WHEN** a non-root user on Linux runs `version`, `completion`, `doctor`, `route preset list`, `help`, `--help`, any subcommand `--help`, a non-Runnable parent group command (e.g., `proto`), an invalid flag/subcommand, or root `sbaio` without TTY / without `RunTUI`
- **THEN** the CLI privilege guard SHALL NOT block execution and Cobra SHALL preserve normal output and exit codes.

#### Scenario: System commands and TTY TUI fail fast with exact sudo command
- **WHEN** a non-root user on Linux runs a `privilegeSystem` command (e.g., `init`, `status`, `proto list`, `sub show`, `core start`, `uninstall`) or root `sbaio` with TTY and `RunTUI != nil` against a system-managed path
- **THEN** execution SHALL abort before entering TUI AltScreen or mutating state, exit with code `5`, and print the exact shell-safe `sudo sbaio <args>` rerun command (human mode on `stderr`; `--json` mode strictly on `stdout` with empty `stderr`, `code: "permission_denied"`, and `sudo sbaio ...` inside `message`).

#### Scenario: Non-system custom state path and macOS are not preflight-blocked
- **WHEN** the CLI runs with a non-system `--state` path (e.g., under `/tmp` or a test temp directory) or when `RuntimeGOOS != "linux"`
- **THEN** the preflight guard SHALL allow execution, and any real runtime permission error SHALL still be normalized to `ExitPermission (5)` with `sudo sbaio ...` guidance.

#### Scenario: Error hints adapt sudo prefix to effective UID
- **WHEN** `errorHint` renders guidance for `already_initialized`
- **THEN** it SHALL display `sudo sbaio status` for non-root execution and `sbaio status` for root execution.

### Requirement: TUI permission defense-in-depth
The TUI SHALL never treat a permission error as an uninitialized installation and SHALL display clear Chinese guidance advising the user to quit and rerun with `sudo sbaio`.

#### Scenario: Permission denied on snapshot load never shows welcome onboarding
- **WHEN** `loadSnapshotCmd()` or `renderDashboard()` encounters `app.IsPermissionError(err)`
- **THEN** `Model.uninitialized` SHALL remain `false`, the welcome onboarding wizard SHALL NOT be rendered, and the view/notice SHALL show a clear Chinese permission message directing the user to press `q` and run `sudo sbaio`.

#### Scenario: Async TUI operations translate permission errors to Chinese guidance
- **WHEN** any async TUI action, log fetch, state export, GitLab action, init attempt, or doctor call fails with `app.IsPermissionError(err)`
- **THEN** the notice banner SHALL display clear Chinese permission guidance instead of raw English OS error strings.

### Requirement: Install script preflight writability check and dynamic sudo next steps
`scripts/install.sh` SHALL verify writability of the install directory (or its nearest existing ancestor) after handling `--dry-run` and before downloading any binary, and SHALL tailor post-install `Next steps` based on `id -u`.

#### Scenario: Unwritable install directory fails before downloading
- **WHEN** `install.sh` runs without `--dry-run` against an unwritable `INSTALL_DIR` (or under an unwritable ancestor directory)
- **THEN** it SHALL exit non-zero before invoking `download_file`, preserving `(try running with sudo)` in the error message and suggesting `--install-dir ~/.local/bin`.

#### Scenario: Dry-run succeeds even for unwritable install directory
- **WHEN** `install.sh --dry-run` runs against an unwritable `INSTALL_DIR`
- **THEN** it SHALL print the resolved plan and exit `0`.

#### Scenario: Post-install next steps reflect effective UID
- **WHEN** installation succeeds
- **THEN** `Next steps` SHALL display `sudo sbaio` and `sudo sbaio init` for non-root users, and `sbaio` and `sbaio init` for root.
