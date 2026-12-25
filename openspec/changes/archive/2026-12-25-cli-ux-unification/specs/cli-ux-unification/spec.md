# cli-ux-unification Specification

## Purpose

统一 `sing-box-aio`（`sbaio`）CLI 的人类可读输出、新手初始化闭环、错误引导、正向帮助文案与向后兼容别名，消除 CLI 内部命名割裂与过时提示，同时确保所有既有 `--json` 契约、退出码与旧 flag 行为 100% 向后兼容。

## ADDED Requirements

### Requirement: Beginner-friendly init human output loop
The `sbaio init` command SHALL keep its `--json` envelope unchanged while presenting an actionable summary in human-readable mode so a new user can immediately connect a client.

#### Scenario: Human output displays summary, protocol ports, subscription URL, and next steps
- **WHEN** `sbaio init` completes successfully without `--json`
- **THEN** stdout SHALL display `✓ 初始化完成`, public address and geo summary when available, enabled protocols with friendly Chinese names and actual listening ports loaded read-only from `state.json`, the subscription URL resolved via `service.ResolveSubscriptionURL` when the built-in subscription server is enabled, and a 3-line next-step guide referencing `sbaio sub show --format qr`, `sbaio sub show --format sbox` / `--format mihomo`, and `sudo sbaio`.

#### Scenario: Init warnings explain non-disruptive port fallback clearly
- **WHEN** `InitResult.Warnings` contains port fallback or conflict warnings (such as port `443` already in use)
- **THEN** human-readable output SHALL display them under a prominent Chinese warning heading and note that proxy port fallback does not affect existing host websites.

### Requirement: Unified human-readable status terminology and error hints
CLI human-readable outputs SHALL use clear Chinese status terms consistent with the TUI without altering `--json` boolean fields, and SHALL replace outdated milestone notices.

#### Scenario: Outdated M5 notice is removed
- **WHEN** `sbaio` is invoked with no args on a TTY without a `RunTUI` hook
- **THEN** the notice SHALL state that no interactive interface is attached and direct the user to `sbaio --help`, without mentioning `M5`.

#### Scenario: Status and protocol list replace raw booleans in human mode
- **WHEN** `sbaio status` or `sbaio proto list` runs without `--json`
- **THEN** service, protocol, Control API, NAT64, subscription, and tunnel states SHALL render as Chinese terms (`运行中` / `已停止`, `已启用` / `已禁用`, `正常` / `不可用`) instead of bare `enabled=true`, `available=false`, `active=true`, or `true`/`false`.
- **WHEN** `sbaio status --json` or `sbaio proto list --json` runs
- **THEN** all JSON keys and boolean values SHALL remain unchanged.

#### Scenario: High-frequency errors emit gentle stderr hints in human mode only
- **WHEN** a command fails with `state_not_found` without `--json`
- **THEN** stderr SHALL include the standard error line followed by a hint guiding the user to run `sudo sbaio init` or `sudo sbaio`.
- **WHEN** the same command runs with `--json`
- **THEN** stdout SHALL emit the unchanged JSON error envelope without adding hint text to JSON fields.

### Requirement: Backward-compatible CLI aliases and positive phrasing
CLI subcommands, flags, and format arguments SHALL provide backward-compatible aliases to eliminate internal naming inconsistency, and help text SHALL favor positive beginner-friendly phrasing.

#### Scenario: Delete subcommands accept unified aliases
- **WHEN** a user runs `cert del`, `cert delete`, or `cert remove`
- **THEN** it SHALL behave identically to `cert rm`.
- **WHEN** a user runs `rm` or `delete` under `cert provider`, `port hop`, `route server-rule`, `route custom-rule`, or `route outbound`
- **THEN** it SHALL behave identically to the existing `del` subcommand.

#### Scenario: proto enable supports --random alias
- **WHEN** a user runs `sbaio proto enable <name> --random`
- **THEN** it SHALL behave identically to `sbaio proto enable <name> --random-port`.

#### Scenario: sub show --format supports friendly client aliases
- **WHEN** a user runs `sbaio sub show --format sing-box` or `--format singbox`
- **THEN** it SHALL render the sing-box client configuration, and with `--json` the `data.format` field SHALL remain `"sbox"`.
- **WHEN** a user runs `sbaio sub show --format clash`
- **THEN** it SHALL render the Mihomo client configuration, and with `--json` the `data.format` field SHALL remain `"mihomo"`.

#### Scenario: state export warns on plaintext export in human mode
- **WHEN** `sbaio state export` runs without `--redact` and without `--json`
- **THEN** its default export behavior SHALL remain unchanged while writing a single reminder line to `stderr` advising `--redact` for sanitized sharing.
- **WHEN** `--redact` or `--json` is specified
- **THEN** the plaintext reminder SHALL NOT be printed to `stderr`.
