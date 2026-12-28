# actions-ci-and-rc-release Specification

## Purpose

规范跨平台 `doctor` 测试的宿主机 `/proc` 隔离机制、基于真实 `sing-box >= 1.14` 二进制的零弃用集成校验 CI 门禁、预发布 RC 自动识别与幂等发布的 Release 流水线、`scripts/install.sh` 端到端产物冒烟验证，以及 Dependabot 定期依赖更新配置。

## Requirements

### Requirement: Isolated sys root directory for doctor service and tests
The `service.Deps` struct SHALL expose `SysRootDir string`, and `Service.Doctor` SHALL forward `s.deps.SysRootDir` into `sys.DoctorOptions.RootDir` whenever the caller leaves `opts.RootDir` empty.

#### Scenario: Doctor CLI and service tests are deterministic on Linux hosts
- **WHEN** `TestDoctorCLIJSONAndHuman` or `TestDoctorReadOnlyReusesRunner` runs on a Linux runner whose host `/proc/sys/net/ipv4/tcp_congestion_control` is `bbr` or `cubic`
- **THEN** the tests SHALL inject an isolated `t.TempDir()` (with mock `/proc` entries or explicit `RootDir`) so assertions never depend on the host kernel state.

### Requirement: Live sing-box check zero-deprecation integration test
The `internal/render` package SHALL provide `TestLiveSingBoxCheck` in `internal/render/singbox_live_test.go` to verify rendered configs against a real `sing-box >= 1.14` binary.

#### Scenario: Graceful skip when unavailable locally and strict failure when misconfigured
- **WHEN** `SING_BOX_BIN` is unset and `sing-box` is absent from `PATH`
- **THEN** `TestLiveSingBoxCheck` SHALL call `t.Skip` without failing offline local development.
- **WHEN** `SING_BOX_BIN` is set to a non-existent, non-executable, or broken binary path
- **THEN** `TestLiveSingBoxCheck` SHALL fail immediately with `t.Fatalf` so CI gates can never silently skip.

#### Scenario: Full server and client configuration matrix passes with zero deprecation warnings
- **WHEN** `TestLiveSingBoxCheck` executes `sing-box check -c <tmp>` against the primary 3-protocol server config, the full 8-protocol server config (including Hy2 Brutal `50/100`, NAT64 DNS64, WARP endpoint, external WireGuard endpoint with `detour`, `server_rules`, and `custom_override`), and the client Sing-box configs (primary 3 protocols, `cdn_addresses` multi-edge expansion, `output_ip_mode` `"both"`, `client_ipv6` `"false"`/`"true"`, and Hy2 Brutal, excluding `naive` outbound)
- **THEN** every check MUST exit with code `0` and its combined stdout+stderr MUST NOT contain `deprecated`, `DEPRECATED`, `FATAL`, or `ERROR`.

### Requirement: Hardened GitHub Actions CI workflow
`.github/workflows/ci.yml` SHALL enforce formatting, live `sing-box check` zero-deprecation verification, installer smoke testing, and workflow linting alongside existing checks.

#### Scenario: CI workflow covers manual dispatch, gofmt, live sing-box check, installer smoke test, and actionlint
- **WHEN** `.github/workflows/ci.yml` runs on `push` (`main`, `dev`), `pull_request`, or `workflow_dispatch`
- **THEN** it SHALL verify `gofmt -l .` is empty, download and SHA256-verify official `sing-box 1.14.11` (`linux-amd64`), run `go test -v -run TestLiveSingBoxCheck ./internal/render` with `SING_BOX_BIN`, run `pnpm install --frozen-lockfile`, `make sync`, `VERIFY_RACE=1 make verify` (avoiding a duplicate `go test -race ./...` run), `sh -n scripts/install.sh && sh scripts/install_test.sh`, smoke-test `scripts/install.sh` against the compiled `linux/amd64` binary, and validate workflow files with `actionlint`.

### Requirement: Idempotent RC-aware Release workflow with installer smoke test
`.github/workflows/release.yml` SHALL verify live `sing-box check` compliance before releasing, automatically mark pre-release tags, publish `install.sh`, verify the built artifact via `scripts/install.sh`, and support idempotent reruns.

#### Scenario: Pre-release detection, smoke verification, and idempotent upload
- **WHEN** `.github/workflows/release.yml` runs for a tag such as `v0.1.0-rc.1`, `v0.1.0-beta.1`, or `v0.1.0-alpha.1`
- **THEN** it SHALL pass `--prerelease` to `gh release create`, include `dist/install.sh` alongside the two static binaries and checksum files, smoke-test `scripts/install.sh --binary-url "file://$(pwd)/dist/sing-box-aio-linux-amd64" --checksum-url "file://$(pwd)/dist/sing-box-aio-linux-amd64.sha256" --install-dir /tmp/sbaio-smoke` and assert `/tmp/sbaio-smoke/sbaio version --json` contains `${RELEASE_TAG}` before publishing, and use `gh release upload --clobber` when the release already exists.

### Requirement: Automated Dependabot maintenance
The repository SHALL define `.github/dependabot.yml` to keep dependencies and workflow actions current.

#### Scenario: Weekly update schedules with capped open PRs
- **WHEN** Dependabot inspects `.github/dependabot.yml`
- **THEN** it SHALL configure weekly update schedules for `gomod`, `npm`, and `github-actions` ecosystems at `/` with `open-pull-requests-limit: 5` for each.
