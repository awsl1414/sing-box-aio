# Design: privilege-guard-and-sudo-ux

## Context & Architectural Goals

权限提示若仅靠分散的 `if os.Geteuid() != 0` 硬编码，既容易遗漏子命令，又会误杀 `--help`、临时 `--state` 单测或非 Linux 本地开发。本设计通过四层纵深协同解决：

1. **错误语义层（`internal/app`）**：建立一等公民 `ExitPermission = 5` 与跨包装链判定函数 `IsPermissionError`。
2. **业务服务层（`internal/service`）**：在所有直接访问 `state.json` 的入口优先区分权限错误与文件不存在/一般系统错误。
3. **CLI 策略与呈现层（`internal/cli`）**：借助 Cobra Annotations 声明式标注免 root 命令，利用 `PersistentPreRunE` 在 flag/arg 解析与帮助输出完成后、进入业务或 AltScreen TUI 之前执行前置门禁；统一 `normalizeError` 与 `formatSudoCommand` 负责兜底归口和精确 `sudo` 命令重建。
4. **TUI 与安装引导层（`internal/tui`、`scripts/install.sh`）**：TUI 记录 `loadErr` 防止 `status == nil` 回落欢迎页并中文化提示；安装脚本在网络下载前完成目录可写性预检。

## Key Decisions

### 1. Cobra Annotations + `PersistentPreRunE` 门禁
- 仅在少数只读/元信息叶子命令上标注 `annotationPrivilege = privilegeNone`（`version`、`completion`、`doctor`、`route preset list`），其余可执行命令默认遵循 `privilegeSystem`，新增命令默认受保护，符合安全默认（fail-closed）原则。
- `PersistentPreRunE` 在 Cobra 完成子命令匹配、flag 解析、`--help` 处理和 `Args` 校验之后才触发，因此 `sbaio --help`、`sbaio init --help`、`sbaio proto --help`、`sbaio help status`、`sbaio version --bogus` 均不会被门禁抢占。
- 根命令 `sbaio` 无参运行时，仅当 `opts.IsTTY() && opts.RunTUI != nil`（即将拉起交互式 TUI）才需要权限门禁；管道或无 TUI 场景仅输出帮助，免 root。
- `isExemptCommand(cmd)` 自动豁免 Cobra 内置命令（`help`、`__complete`、`__completeNoDesc`）与非 Runnable 父级分组命令（`cmd.Run == nil && cmd.RunE == nil`）。

### 2. 系统受管路径精确边界判定
- `isSystemManagedPath(statePath)` 对空路径、默认 `/etc/sing-box-aio/state.json` 或 `filepath.Clean(statePath)` 等于或位于 `/etc`、`/var/lib/sing-box`、`/var/lib/sing-box-aio`、`/usr`、`/lib`、`/root` 之下的路径返回 `true`。
- 使用 `target == prefix || strings.HasPrefix(target, prefix+"/")` 防止 `/etc2`、`/rootless` 等前缀误判。

### 3. 精确参数引用与双模输出契约
- `formatSudoCommand(args)` 按 POSIX shell 规则对空参数或含空格/元字符的参数做单引号转义，生成可直接复制执行的 `sudo sbaio ...`。
- 人类模式向 `stderr` 输出两行结构化提示；`--json` 模式保持 `stdout` 单一合法 JSON 信封（`stderr` 为空），`error.code = "permission_denied"`，退出码 `5`，`error.message` 内嵌精确 `sudo sbaio ...` 命令。

### 4. TUI `loadErr` 与欢迎引导页严格隔离
- 仅依靠 `uninitialized = false` 不足以阻止误进欢迎页，因为 `renderDashboard` 原本判断 `if m.uninitialized || m.status == nil`。新增 `m.loadErr` 字段并在 `m.status == nil` 时优先渲染中文错误/权限卡片，彻底切断误进引导页的路径。

### 5. 安装脚本零下载前置校验
- `check_install_dir_writable()` 在 `--dry-run` 分支后、`mktemp` 与 `download_file` 前执行；若目标目录不存在则向上逐级定位最近已存在祖先目录并校验 `[ -d ] && [ -w ]`，避免网络浪费并保留既有 `(try running with sudo)` 错误契约。

## Trade-offs & Risks

- **非 root 宿主机上 `install_test.sh` 权限用例**：若测试进程本身以 root（UID 0）运行，POSIX `[ -w ]` 会对 `0555` 目录返回真；测试脚本在检测到 `id -u = 0` 时仅跳过不可写断言并输出说明，正常非 root 环境完整断言零下载失败。
- **跨平台编译**：`syscall.EACCES` / `syscall.EPERM` 在 Linux 与 macOS 均可用，交叉编译 `GOOS=linux GOARCH=amd64` 零平台条件分支。
