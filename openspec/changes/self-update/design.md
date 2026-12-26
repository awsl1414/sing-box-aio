# Design: self-update

## 架构分层与职责

1. **`internal/selfupdate`（独立核心机制层）**
   - 常量：`DefaultRepo = "awsl1414/sing-box-aio"`、`DefaultAPIBaseURL = "https://api.github.com"`、`MaxBinaryBytes = 128 * 1024 * 1024`。
   - `Updater` 通过字段注入全部外部副作用：`Repo`、`APIBaseURL`、`HTTPClient`、`ExecPath`、`GOOS`、`GOARCH`、`CurrentVersion`、`VerifyBinary`、`SubServiceActive`、`RestartSubService`。
   - HTTP 客户端默认使用 `http.ProxyFromEnvironment`，遵循终端按需代理环境变量而不修改系统全局设置。
   - **架构/版本复用**：直接复用 `internal/core` 的 `SemVer` 与 `ParseVersion`（注：仓库内权威函数名为 `ParseVersion`，不另建平行解析器或多余兼容别名）。

2. **`internal/service/self_update.go`（统一业务编排层）**
   - 在 `service.Deps` 中增加可选 `SelfUpdater` 工厂字段，默认构造绑定 `s.deps.ServiceManager`（检测与重启 `sys.SubServerServiceName`，即 `sing-box-aio-sub`）的 `*selfupdate.Updater`。
   - `SelfUpdateCheck` 与 `SelfUpdateApply` 不依赖 `state.json`，未初始化环境同样可检查与更新程序自身。

3. **`internal/cli/self_update.go`（CLI 一等公民）**
   - 注册顶层 `sbaio self-update` 并标注 `markPrivilegeNone(cmd)`，确保 `--check` 与 `--help` 等只读路径免 `sudo` 可用。
   - 实际写入由 `Updater.Apply` 在零下载前执行目标目录临时探针文件预检，无权限时返回 `app.PermissionError("self_update_permission_denied", ...)`（退出码 `5`），由 `cli.Execute` 统一输出 `sudo sbaio self-update` 引导。

4. **`internal/tui/`（TUI 一等公民，100% 对等）**
   - 在 Tab 6（`内核与维护`）将原「安装 / 升级程序内核」文案明确改为「安装 / 升级 sing-box 内核」。
   - 在 `openCoreActionMenu()` 与 `coreSubService` 按钮区新增「检查 / 更新 sing-box-aio 自身」（点击区 `core:self-update`）。
   - 表单严格通过 `newActiveFormWithOptions`、`newFormGroup`、`newConfirmField` 构建；检查模式展示清晰的版本对比弹窗；更新模式使用 `runLongAction` 推进步骤并展示旧版 → 新版与 `sing-box-aio-sub` 重启状态，提示按 `q` 退出后重新运行 `sbaio`。

## 原子更新与回滚时序

1. 校验平台为 `linux/amd64` 或 `linux/arm64`。
2. 解析真实可执行文件路径：`ExecPath()` → `filepath.EvalSymlinks` → `filepath.Abs`（替换真实二进制，保留 `sbaio -> sing-box-aio` 软链）。
3. 在目标目录创建并立即删除临时探针文件；若遇权限不足或只读文件系统，在发起任何 HTTP 请求前返回 `PermissionError`（退出码 `5`）。
4. 调用 `Check` 获取目标版本元信息；若 `!Force && !UpdateAvailable && Version == ""`，幂等返回 `AlreadyUpToDate: true`。
5. 校验必须存在校验和资产（优先 `.sha256`，缺失时回退 `SHA256SUMS`）；在目标同目录创建临时文件并流式下载校验（上限 `128 MiB`），严格比对 SHA-256。
6. 赋予 `0755` 权限、`fsync` 后关闭，执行切换前自检（默认运行 `<staged> version --json`，验证退出码 0、JSON 信封 `ok: true` 且版本与目标一致）。
7. 将现有目标重命名为同目录 `sing-box-aio.bak.<pid>`，再原子 `os.Rename(staged, target)`；若替换失败立即恢复备份。
8. 若 `!NoRestartSub` 且 `sing-box-aio-sub` 正在运行，重启该服务；若重启失败，自动回滚旧版二进制并尝试重启旧版订阅服务，返回完整根因与回滚结果；成功后清理备份文件。
