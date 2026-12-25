# verify-pipeline-speedup Specification

## Purpose

消除测试套件中对真实外网 TCP 拨号的隐式依赖，并通过零依赖并行调度脚本并发执行相互独立的只读验证门禁、精简正常通过时的输出噪音，在不削减任何检查项或测试断言的前提下显著缩短 `make verify` 与 `go test -race ./...` 的本地与 CI 反馈耗时。

## ADDED Requirements

### Requirement: Service DoctorDialer dependency injection for offline deterministic testing
`service.Deps` SHALL expose an optional `DoctorDialer sys.DialContextFunc` field that defaults to `nil` in production (falling back to standard `net.Dialer`). When `Service.Doctor(ctx, opts)` is called with `opts.DialContext == nil` and `s.deps.DoctorDialer != nil`, it SHALL populate `opts.DialContext` with `s.deps.DoctorDialer`.

#### Scenario: Production default behavior is preserved when DoctorDialer is nil
- **WHEN** `Service` is constructed without `DoctorDialer` and `Service.Doctor` is called with `opts.DialContext == nil`
- **THEN** `opts.DialContext` SHALL remain `nil` so `sys.RunNetworkDoctor` continues using the standard `net.Dialer`.

#### Scenario: Explicit per-call DialContext takes precedence over DoctorDialer
- **WHEN** `Service.Doctor` is called with a non-nil `opts.DialContext` while `s.deps.DoctorDialer` is also set
- **THEN** `Service.Doctor` SHALL preserve the caller's `opts.DialContext` without overwriting it.

#### Scenario: CLI doctor test runs offline with zero external dials
- **WHEN** `TestDoctorCLIJSONAndHuman` runs in an environment without external network connectivity
- **THEN** it SHALL inject a deterministic offline `DoctorDialer` via `service.Deps`, complete without real external TCP timeouts, and retain all assertions for JSON output, human output (`ICMP:`, `TCP`), invalid flag handling, and read-only `state.json` behavior.

### Requirement: Parallel read-only verification runner with concise pass summary and full failure logs
The repository SHALL provide a zero-external-dependency Node.js script `scripts/verify.mjs` (compatible with Node 22+) that runs independent read-only verification groups concurrently and reports per-group and total elapsed durations.

#### Scenario: Full verify runs all five verification groups concurrently
- **WHEN** `make verify` or `pnpm run verify` runs `node scripts/verify.mjs`
- **THEN** it SHALL concurrently execute (1) `rulesync doctor` followed by `rulesync generate --check`, (2) `openspec doctor`, (3) `openspec validate --all --strict`, (4) `openspec validate --archived`, and (5) `go vet ./...` followed by `go test ./...` (when `go.mod` exists), without skipping any check.

#### Scenario: Spec-only mode validates OpenSpec gates in parallel
- **WHEN** `pnpm run spec:validate` runs `node scripts/verify.mjs --only spec`
- **THEN** it SHALL execute `openspec doctor`, `openspec validate --all --strict`, and `openspec validate --archived` concurrently and exit `0` only if all three pass.

#### Scenario: Race mode forwards -race to go test
- **WHEN** `node scripts/verify.mjs` is invoked with `--race` or `VERIFY_RACE=1`
- **THEN** the Go verification group SHALL invoke `go test -race ./...` instead of `go test ./...`.

#### Scenario: Failure prints complete diagnostics and exits non-zero
- **WHEN** any verification group exits non-zero or fails to spawn
- **THEN** `scripts/verify.mjs` SHALL print that group's full stdout and stderr without truncating diagnostics and exit with a non-zero status code; when all groups succeed, it SHALL emit only a concise summary with per-group and total elapsed times.
