# go-scaffold-and-state Specification

## Purpose

定义 `sing-box-aio` 的 Go 模块底座、单二进制薄壳入口、`state.json` 单一事实状态模型（含原子读写、权限锁定、版本迁移、导入导出与敏感字段脱敏）、应用层错误与退出码契约，以及 Cobra 一等公民 CLI 根命令与 `state` 基础管理能力。

## Requirements

### Requirement: Go module and binary entrypoint
The project SHALL declare Go module `github.com/awsl1414/sing-box-aio` targeting `go 1.26` and provide a thin `cmd/sing-box-aio` entrypoint binary (shortcut name `sbaio`) that injects build version metadata and exits with the stable exit code returned by the CLI layer.

#### Scenario: Module dependencies remain minimal
- **WHEN** inspecting `go.mod` after M0 completion
- **THEN** only `github.com/spf13/cobra` (and its required indirect dependencies) MUST be declared, and no v1 `github.com/charmbracelet/*` package is present.

#### Scenario: Binary reports build metadata
- **WHEN** invoking `sing-box-aio version --json`
- **THEN** the command SHALL exit with code `0` and output valid JSON conforming to `{"ok": true, "data": {"version": ..., "commit": ..., "build_date": ..., "go_version": ...}}`.

### Requirement: Single-source-of-truth state model
The `internal/state` package SHALL define the full `state.json` schema specified in `docs/ARCHITECTURE.md` §3.1, covering `schema_version`, `server`, `core`, `certificates`, all 8 `protocols`, `tunnel`, `routing`, `subscription`, and `custom_override`.

#### Scenario: Schema covers all top-level and nested sections
- **WHEN** marshaling a `State` struct to JSON
- **THEN** it SHALL include `schema_version`, `server`, `core`, `certificates` (`self_signed`, `providers`, `managed`, `sync_schedule`), all 8 `protocols` (including Hysteria-2 `gecko` obfuscation, port hopping, and BBR profile; ShadowTLS v3 + SS2022; VLESS-HTTPUpgrade + ECH), `tunnel.cloudflared`, `routing` (`ip_strategy`, `ruleset`, `client_profile`, `warp`, `external_outbounds`, `server_rules`, `custom_rules`), `subscription` (`server`, `gitlab`, `telegram`), and `custom_override`.

#### Scenario: Default state initializes primary protocols and safe credentials
- **WHEN** calling `DefaultState()`
- **THEN** `schema_version` SHALL equal `1`, `server.output_ip_mode` SHALL default to `"auto"`, `server.client_ipv6` SHALL default to `"auto"`, `subscription.server.listen` SHALL default to dual-stack `":<port>"`, the default primary group (`vless_reality`, `hysteria2`, `anytls`) SHALL be enabled, the remaining 5 extension protocols SHALL be disabled, Hysteria-2 SHALL default to `obfs.type: ""` (no obfuscation; `gecko` and `salamander` are optional), and generated tokens, passwords, UUIDs, and Reality key material placeholders SHALL be cryptographically random via `crypto/rand`.

#### Scenario: Default state passes validation
- **WHEN** calling `Validate()` on a state returned by `DefaultState()`
- **THEN** validation SHALL succeed with a `nil` error.

### Requirement: Atomic state persistence and permission hardening
The `state.Store` SHALL persist `state.json` (default `/etc/sing-box-aio/state.json`) atomically with strict file permissions so crashes or write failures never corrupt existing state.

#### Scenario: Saving creates managed directory, advisory flock sidecar, and atomic 0600 file
- **WHEN** calling `Store.Save(st)` to a path whose parent directory does not yet exist
- **THEN** the parent directory SHALL be created with mode `0755` (`app.SystemDirMode` from `internal/app/paths.go`, and existing `/etc/sing-box-aio` directories converge to `0755`), concurrent access SHALL be synchronized via `golang.org/x/sys/unix.Flock` on a `0600` sidecar lock file `<statePath>.lock` (`Load` uses `LOCK_SH`; `Save`/`WithLock`/`Update` use `LOCK_EX`), content SHALL be written to a temporary file in the same directory, `Chmod(0600)` and `Sync()` SHALL succeed, and `os.Rename` SHALL atomically replace the target path with final mode `0600`.

#### Scenario: Loading missing file returns sentinel error
- **WHEN** calling `Store.Load()` when the state file does not exist
- **THEN** `Store.Load()` SHALL return an error matching `errors.Is(err, state.ErrNotFound)`.

#### Scenario: Loading corrupted JSON fails cleanly
- **WHEN** calling `Store.Load()` on malformed JSON content
- **THEN** `Store.Load()` SHALL return a descriptive error and MUST NOT modify the file on disk.

### Requirement: State migration and validation
The `state.Store` SHALL run schema migration hooks before unmarshaling and validate critical constraints aligned with `sing-box >= 1.14` rules.

#### Scenario: Unsupported or future schema version is rejected
- **WHEN** loading or importing state data with `schema_version` greater than `CurrentSchemaVersion`
- **THEN** migration SHALL return a validation error without modifying existing state on disk.

#### Scenario: Missing or zero schema version is rejected
- **WHEN** loading or importing JSON with missing or `0` `schema_version`
- **THEN** `Migrate(raw)` SHALL return `ErrUnsupportedSchemaVersion` without performing implicit migration.

#### Scenario: Validation rejects invalid server, certificate tag, and cryptographic values
- **WHEN** `Validate()` encounters an invalid `output_ip_mode` (must be `"auto"`, `"v4"`, `"v6"`, or `"both"`) or `client_ipv6` (must be `""`, `"auto"`, `"true"`, or `"false"`), invalid protocol port or `hysteria2.hop_ports`, invalid certificate tag (failing `ValidateCertTag`), reserved tag in `external_outbounds`, invalid `subscription.server.listen`, unknown certificate provider key type, or `ed25519` key type on certificate providers or Hysteria-2-bound providers
- **THEN** `Validate()` SHALL return a descriptive validation error.

### Requirement: State export, import, and secret redaction
The `internal/state` package SHALL support full and redacted export, validated atomic import, and `RedactedCopy()` for safe CLI/log output.

#### Scenario: Redacted copy hides secrets without mutating original state
- **WHEN** calling `st.RedactedCopy()`
- **THEN** sensitive fields (`core.api.secret`, managed cert `access_key`/`secret_key`, protocol passwords/private keys/UUIDs/short IDs/obfs passwords/stls_password/ss_password, tunnel `token`, WARP `private_key`, subscription `server.token`, GitLab `token`, Telegram `bot_token`) plus matching sensitive keys recursively inside `external_outbounds[].options` and `custom_override` (maps, `[]any`, and `[]string`) SHALL be masked as `"***REDACTED***"` when non-empty, while the original `State` instance remains unchanged.

#### Scenario: Import validates size and schema before atomically replacing existing state
- **WHEN** calling `Store.Import(r)` with input exceeding 10 MiB, invalid JSON, or failing validation rules
- **THEN** `Import` SHALL return an error and MUST leave the existing `state.json` untouched.

### Requirement: Shared application error and exit code contract
The `internal/app` package SHALL define stable exit codes (`ExitOK = 0`, `ExitSystem = 1`, `ExitUsage = 2`, `ExitValidation = 3`, `ExitNotFound = 4`, `ExitPermission = 5`), `AppError` carrying a machine-readable `code` and `exit_code`, and uniform JSON envelopes (`{"ok": true, "data": ...}` and `{"ok": false, "error": {"code": ..., "message": ...}}`) with nil-safe `WriteJSONError` and outer-message-preserving `AsAppError`.

#### Scenario: Errors map deterministically to exit codes
- **WHEN** a command returns a wrapped `AppError`
- **THEN** `ExitCodeOf(err)` SHALL return its `ExitCode`, and unknown non-`AppError` errors SHALL default to `ExitSystem` (`1`).

#### Scenario: JSON failure envelope preserves error metadata
- **WHEN** a CLI command fails with `--json` enabled
- **THEN** output SHALL be valid JSON with `"ok": false` and `"error": {"code": ..., "message": ...}`, and the process SHALL exit with the matching stable exit code.

### Requirement: First-class Cobra CLI framework and M0 subcommands
The `internal/cli` package SHALL provide the root Cobra command with global flags `--state`, `--json`, and `--yes`/`-y`, TTY-safe no-arg handling with a `RunTUI` injection hook, and subcommands `version`, `completion <bash|zsh|fish>`, `state show [--raw]`, `state export [--output <file>] [--redact]`, `state import <file>`, and `state override show|set <json-or-file>|clear`.

#### Scenario: Non-TTY no-arg invocation prints help and exits 0
- **WHEN** executing the root command without arguments in a non-TTY environment
- **THEN** it SHALL print help output and exit with code `0` without attempting to launch a TUI.

#### Scenario: State override validates JSON object input
- **WHEN** running `state override set` with a JSON string or file path that is not a valid JSON object (e.g., array, primitive, or syntax error)
- **THEN** the command SHALL fail with `ExitValidation` (`3`) and leave `state.json` unchanged.

#### Scenario: State show redacts secrets by default
- **WHEN** running `state show --json` without `--raw`
- **THEN** the returned state payload SHALL mask sensitive fields, whereas `state show --raw --json` SHALL return unredacted values.

#### Scenario: Shell completion generates scripts for supported shells
- **WHEN** running `completion bash`, `completion zsh`, or `completion fish`
- **THEN** the command SHALL exit with code `0` and emit a non-empty completion script for the requested shell.
