# live-deploy-progress-and-logs Specification

## Purpose

规范 `sing-box-aio` 初始化部署期间的真实进度事件契约、CLI 人类模式实时流式输出与 TUI 全终端自适应双栏部署控制台（步骤进度条 + 实时滚动日志），消除长时间静默与静态假进度，并保证 `--json` 纯净度、并发零竞态与全尺寸布局不溢出。

## ADDED Requirements

### Requirement: Service init emits real structured progress events across 6 phases
`internal/service` SHALL define `ProgressEvent` (`step_index`, `step_total`, `step_title`, `status`, `message`, `timestamp`), export the 6 canonical phase titles in `InitProgressSteps`, add `OnProgress func(ProgressEvent)` to `InitOptions`, and emit real events from `Service.Init` without artificial delays.

#### Scenario: Successful init emits all 6 phases in order
- **WHEN** `Service.Init` runs with a non-nil `OnProgress` callback and succeeds
- **THEN** it SHALL emit events for step indices `0..5` with `step_total == 6` covering port checks, environment/network probe, core install/check, self-signed cert & credentials generation, config render & static check, and firewall/service startup, including `running`, completion (`done` or `warn`), and detail `log` events with non-zero timestamps.

#### Scenario: Nil OnProgress preserves full backward compatibility
- **WHEN** `Service.Init` runs with `OnProgress == nil`
- **THEN** behavior and return values SHALL remain identical to before with zero callback overhead.

#### Scenario: Port conflicts emit explicit conflict events without writing state
- **WHEN** `Service.Init` encounters port conflicts and `AutoResolvePorts` is `false`
- **THEN** it SHALL emit an `error` event for step `0` listing the conflicting ports and return `InitPortConflictError` without modifying `state.json`.

### Requirement: CLI init streams live Chinese progress in human mode only
In non-`--json` mode, `sbaio init` SHALL attach `initOpts.OnProgress` to stream timestamped, step-numbered Chinese progress lines to `cmd.OutOrStdout()`. In `--json` mode, `initOpts.OnProgress` SHALL remain `nil` so `stdout` contains only the valid JSON envelope.

#### Scenario: Human mode prints step progress lines before summary
- **WHEN** a user runs `sbaio init` without `--json`
- **THEN** `stdout` SHALL contain live lines with step numbers `[1/6]` through `[6/6]`, status symbols, and phase details ahead of the final summary.

#### Scenario: JSON mode emits pure JSON without progress text
- **WHEN** a user runs `sbaio init --json`
- **THEN** `stdout` SHALL decode cleanly as a single JSON envelope with no progress lines prepended or interleaved.

### Requirement: TUI bridges progress events without blocking or leaking goroutines
The TUI SHALL bridge `Service.Init` `ProgressEvent` callbacks into Bubble Tea via a buffered channel using non-blocking sends (dropping the oldest buffered event if full), closing the channel via `defer close(ch)` when `Init` exits, and reading events via `waitProgressCmd` into `initProgressMsg`. Logs SHALL be capped at 200 entries with timestamp prefixes and viewport auto-scroll when at bottom.

#### Scenario: Channel updates step states, progress bar percentage, and logs
- **WHEN** `Model.Update` receives `initProgressMsg` events transitioning steps from `pending` to `running` to `done`/`warn`/`error` with log messages
- **THEN** `busyStepStates`, progress completion percentage, and `busyLogs` / `busyLogVP` SHALL update immediately and stale events after completion SHALL be ignored.

### Requirement: TUI renders a full-viewport adaptive deploy console
While deployment is active (`m.busy && len(m.busySteps) > 0`), the TUI SHALL replace the floating box with a full-viewport console built with `layout.go` primitives (`layoutContext`, `renderSplitPanes`, `viewportContentWidth`, `viewportBoxHeight`), featuring a top progress overview card, split step/log panes (`42%`/`58%` wide, stacked narrow), and mouse wheel log scrolling.

#### Scenario: Deploy console fits terminal bounds and keeps footer visible
- **WHEN** the deploy console renders at `80×24`, `120×36`, and `220×52`
- **THEN** total rendered line count SHALL equal terminal height, horizontal edges SHALL align flush with header/footer dividers (within 2 columns), and the footer line SHALL remain anchored at the bottom row.
