# Proposal: live-deploy-progress-and-logs

## Why

当前 `sing-box-aio` 在执行初始化部署（`sbaio init` 与 TUI 一键部署）期间存在明显的可见性与排障体验短板：

1. **CLI 人类模式长时间静默**：`sbaio init` 在端口检测、公网探测、内核下载校验、证书生成、配置检查与启动服务期间没有任何阶段性输出，用户面对十几秒空白终端容易误判卡死。
2. **TUI 部署态仅显示静态居中文字小框**：现有 `renderBusyOverlay` 只是硬编码列出静态 `1..5` 文字步骤，无法反映真实执行阶段、当前耗时、失败/警告位置，也没有实时日志流；且居中漂浮小框违背项目全终端边缘连接自适应布局体系。
3. **排障信息不闭环**：发生端口冲突、内核下载失败或 `sing-box check` 校验失败时，用户看不到具体阶段与真实过程明细。

## What Changes

- **服务层真实结构化进度事件流（`internal/service/service.go`）**：
  - 新增 `ProgressEvent` 结构体、`InitProgressSteps`（6 个真实阶段标题常量）与安全辅助函数 `emitProgress`（自动补全零值 `Timestamp`）。
  - 在 `InitOptions` 中新增 `OnProgress func(ProgressEvent)`，为 `nil` 时零开销且 100% 向后兼容。
  - 在 `Service.Init(ctx, opts)` 的 6 个真实执行阶段（端口检查、环境与公网探测、内核安装校验、证书与凭据生成、配置渲染与 `sing-box check`、防火墙与服务启动）逐段发射真实 `running` / `done` / `warn` / `error` / `log` 事件，零假进度、零人工 sleep。
- **CLI 人类模式实时进度流（`internal/cli/init_status.go`）**：
  - 在 `sbaio init` 非 `--json` 模式下接入 `initOpts.OnProgress`，向 `stdout` 实时打印带 `[步骤/6]` 序号、时间戳与状态符号的中文进展行。
  - `--json` 模式严格保持 `OnProgress == nil`，保证 `stdout` 输出纯净合法 JSON 信封。
- **TUI 并发安全事件桥接与全终端自适应部署控制台（`internal/tui/`）**：
  - 在 `Model` 中新增 `busyStepStates`、`busyLogs`（最多保留 200 条）、`busyLogVP`（支持自动滚底与鼠标滚轮回看）与 `progressCh`，通过非阻塞发送（缓冲满丢弃最旧一条）与 `defer close(ch)` + `waitProgressCmd` 安全桥接后台 `Service.Init` 与 Bubble Tea `Update`。
  - 废除居中漂浮静态小框，复用 `layout.go` 的 `layoutContext()`、`renderSplitPanes()`、`viewportContentWidth()` 与 `viewportBoxHeight()` 重构为全宽满高部署控制台：顶部全宽总览卡片（Spinner、标题、已用时、自适应宽度进度条、请勿关闭提示）+ 下方双栏（宽屏 42%/58% 左右等高，窄屏自动上下堆叠：部署阶段进度 + 实时滚动日志），底栏始终稳固锚定在最后一行。
  - 部署结束（成功、失败或端口冲突）后平滑切换至对应界面并妥善重置进度状态。
- **全面测试与竞态校验**：
  - 补充 `internal/service`、`internal/cli`、`internal/tui` 单测与 `80×24` / `120×36` / `220×52` 全幅布局断言，通过 `go test -race ./...`、`make verify` 与 Linux `amd64` 交叉编译。

## Non-Goals (Out of Scope)

- 不引入任何新的第三方依赖。
- 不添加任何虚假进度条、`time.Sleep` 或模拟日志输出。
- 不修改 `--json` 模式下 `sbaio init` 的 JSON 输出信封结构。
