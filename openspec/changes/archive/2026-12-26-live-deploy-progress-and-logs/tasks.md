# Tasks: live-deploy-progress-and-logs

- [x] 1. 在 `internal/service/service.go` 定义 `ProgressEvent`、`InitProgressSteps`、`InitOptions.OnProgress` 与 `emitProgress`，并在 `Service.Init` 全部 6 个真实执行阶段发射结构化进度与明细日志。
- [x] 2. 在 `internal/cli/init_status.go` 接入人类模式实时进度流输出，确保 `--json` 模式严格保持 `OnProgress == nil`。
- [x] 3. 在 `internal/tui/` 实现并发安全事件桥接（`busyStepState`、`busyLogs` 上限 200、`busyLogVP`、`progressCh`、`waitProgressCmd`、`initProgressMsg`、`invokeModalCallback` 透传与鼠标滚轮回看）。
- [x] 4. 在 `internal/tui/` 实现全终端自适应部署控制台（顶部全宽总览卡片与动态进度条 + `renderSplitPanes` 42%/58% 双栏 / 窄屏堆叠），并在 `layout.go` 收口比例常量。
- [x] 5. 补充 `internal/service`、`internal/cli`、`internal/tui` 单元测试与 `80×24` / `120×36` / `220×52` 布局断言。
- [x] 6. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/sing-box-aio`，确认全绿并提交原子 commit。
