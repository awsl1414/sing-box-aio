# Design: live-deploy-progress-and-logs

## Architecture

单向真实事件流贯穿三层，无跨层耦合、无假进度：

```
Service.Init(ctx, InitOptions{OnProgress})
        │
        ├── CLI (!opts.JSON) ──> formatCLIProgressLine(ev) ──> cmd.OutOrStdout()
        │
        └── TUI (runInitCmd)
              ├── work Cmd goroutine: defer close(ch), sendProgressNonBlocking(ch, ev)
              └── waitProgressCmd(ch) ──> initProgressMsg ──> Model.applyProgressEvent()
                                                                 ├── busyStepStates (6 steps)
                                                                 ├── busyLogs (ring max 200)
                                                                 └── busyLogVP (auto-scroll + wheel)
```

## Key Decisions & Trade-offs

1. **Non-blocking buffered channel (`cap=64`)**：
   - 生产者是唯一运行 `Service.Init` 的 `work` goroutine，退出时 `defer close(ch)`，杜绝 send-on-closed-channel 与 goroutine 泄漏。
   - 缓冲满时通过 `select { case <-ch: default: }` 丢弃最旧一条再写入最新事件，确保即使 UI 渲染短暂阻塞也绝不会卡死部署流程。
   - `Model.Update` 在 `initSuccessMsg` 或 `initProgressClosedMsg` 到达时将 `m.progressCh = nil`；后续迟到的 `initProgressMsg` 直接忽略，避免复活已关闭的进度界面。
2. **共享 `InitProgressSteps` 单一事实源**：
   - `service.InitProgressSteps` 定义 6 个阶段中文标题，`Service.Init` 与 TUI `runInitCmdWithNotes` 共用同一份数组，避免标题漂移。
3. **CLI 纯净 JSON 契约**：
   - 仅当 `!opts.JSON` 时设置 `initOpts.OnProgress`；`--json` 模式保持 `nil`，零额外输出污染。
4. **全终端边缘连接布局（零漂浮小框）**：
   - 复用 `layout.go` 中的 `layoutContext()`、`renderSplitPanes()`、`splitWidths()`、`viewportContentWidth()`、`viewportBoxHeight()` 与新增的 `deployStepsRatio = 0.42`。
   - `busyConsoleMetrics(ctx)` 同时驱动 `syncViewports()` 与 `renderBusyConsole()`，确保宽屏 `42%/58%` 左右等高、窄屏上下紧凑堆叠且在 `80×24` / `120×36` / `220×52` 下精确贴合高度与左右边缘。
5. **向后兼容既有 `beginBusy` 与鼠标/测试契约**：
   - `beginBusy(label, steps)` 同步填充 `m.busySteps` 和 `m.busyStepStates`（初始 `pending`），保持 `TestBusySpinnerOnDemandWriteLockAndInitHook` 与 `mouse_test.go` 断言通过。
   - `invokeModalCallback` 同步透传 `busyStepStates`、`busyLogs`、`busyLogVP` 与 `progressCh`，确保从菜单启动部署同样接入实时事件流。
   - `handleMouseWheel` 在部署控制台活跃时改为滚动 `m.busyLogVP`，支持用户回看历史日志；且用户上滚后不强制跳底，回到底部后再自动跟随新行。
