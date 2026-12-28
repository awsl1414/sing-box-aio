# routing-and-ruleset-center Specification

## Purpose

定义 `sing-box-aio` 的双端同源分流与规则集中心（`internal/routing`），覆盖逻辑规则集到 `.srs`/`.mrs` 的双核对称映射、四档镜像解析、客户端三档分流预设、本地规则缓存原子同步（含 `ETag` 增量与 `initial_path`/`sub-server` 复用）、无硬编码回退的纯 Go WARP WireGuard 注册与导入，以及双端分流规则、外部出口管理与严格优先级排序契约。

## Requirements

### Requirement: Symmetric dual-core ruleset resolution across providers and mirrors
The `internal/routing` package SHALL map logical rule set names (`private`, `privateip`, `cn`, `cnip`, `fakeip-filter`, `proxy`, `ads`, `ai`, `media`, `netflix`, `disney`, `youtube`, `telegramip`, `apple`, `microsoft`, `google`, `games`) to symmetric `.srs` (sing-box) and `.mrs` (mihomo) URLs across `dustinwin` (default), `metacubex`, and `custom` providers, and across `github`, `jsdelivr`, `self-hosted`, and `custom_url` mirrors.

#### Scenario: DustinWin resolves release assets symmetrically
- **WHEN** resolving any core logical ruleset with provider `dustinwin` and mirror `github`
- **THEN** it SHALL return `DustinWin/ruleset_geodata` release URLs under `sing-box-ruleset/<name>.srs` and `mihomo-ruleset/<name>.mrs`, mapping `apple`, `microsoft`, and `google` to `apple-cn`, `microsoft-cn`, and `google-cn` respectively.

#### Scenario: MetaCubeX resolves sing and meta branches symmetrically
- **WHEN** resolving core logical rulesets with provider `metacubex` and mirror `github` or `jsdelivr`
- **THEN** domain and IP sets published by `MetaCubeX/meta-rules-dat` SHALL resolve to `sing` branch `geo/geosite|geoip/*.srs` and `meta` branch `geo/geosite|geoip/*.mrs`, while `fakeip-filter` (absent from MetaCubeX) SHALL explicitly fall back to `dustinwin` and set `FallbackProvider` to `"dustinwin"`.

#### Scenario: Custom provider expands tag templates
- **WHEN** resolving a tag with provider `custom` and `{tag}` templates for `srs` and `mrs`
- **THEN** `{tag}` SHALL be replaced symmetrically for both `.srs` and `.mrs` URLs, and missing templates SHALL return a descriptive error when mirror is not `self-hosted`.

#### Scenario: Self-hosted and custom mirror prefixes apply uniformly
- **WHEN** mirror is `self-hosted` with base URL and token
- **THEN** URLs SHALL resolve to `<base>/rules/<token>/<logicalName>.{srs|mrs}`.
- **WHEN** mirror is `custom_url` with `custom_mirror_prefix`
- **THEN** both `.srs` and `.mrs` URLs SHALL be prefixed cleanly without duplicate slashes, and empty prefix SHALL return an error.

### Requirement: Client split-routing presets and required set aggregation
The `internal/routing` package SHALL provide `PresetRules(preset, blockAds)` for `minimal`, `balanced`, and `full` presets and `RequiredLogicalSets(st)` to aggregate all logical rule sets required by the local state.

#### Scenario: All presets include base protection and respect blockAds
- **WHEN** calling `PresetRules` for `minimal`, `balanced`, or `full`
- **THEN** every preset SHALL include `private`, `privateip`, `fakeip-filter`, `cn`, and `cnip`, SHALL include `ads` with reject action only when `blockAds` is `true`, and `balanced`/`full` SHALL progressively add dedicated service groups (`ai`, `media`, `telegram`, and fine-grained groups in `full`).

#### Scenario: RequiredLogicalSets aggregates preset, server, and custom rules
- **WHEN** calling `RequiredLogicalSets(st)` on a state with client preset, enabled/disabled server rules, and enabled/disabled custom rules
- **THEN** it SHALL return a deduplicated, sorted list containing all logical sets from the preset and enabled rules while ignoring disabled rules.

### Requirement: Atomic local ruleset cache sync and path reuse
The `internal/routing` package SHALL synchronize `.srs` and `.mrs` files into `cache_dir` (default `/var/lib/sing-box-aio/rulesets`) with sidecar metadata (`.meta.json`), ETag conditional requests, atomic replacement, and reusable path helpers for `initial_path` and `sub-server`.

#### Scenario: Conditional sync skips unchanged files on HTTP 304
- **WHEN** a cached ruleset has a valid local file and sidecar `.meta.json` containing an `ETag` matching the current URL
- **THEN** `SyncRulesets` SHALL send `If-None-Match` and, upon HTTP `304`, mark the item `not_modified` without modifying the existing file.

#### Scenario: Atomic update preserves old cache on download failure
- **WHEN** downloading an updated ruleset fails (non-200 response, network error, or empty body) while an older cached file exists
- **THEN** `SyncRulesets` SHALL leave the existing cached file and sidecar untouched, record the item as `failed`, and return a descriptive error alongside the partial `SyncReport`.

#### Scenario: Local path helpers reject path traversal and empty files
- **WHEN** checking `HasLocalCache` or validating a tag containing `/`, `\`, or `..`
- **THEN** invalid tags SHALL be rejected and missing or zero-byte files SHALL report `false`.

### Requirement: Pure Go WARP registration and import without hardcoded fallback
The `internal/routing` package SHALL implement pure Go X25519 key generation, Cloudflare WARP device registration, `client_id` decoding into `[3]int` `reserved`, and validated manual import without any hardcoded fallback account or private key.

#### Scenario: Successful registration decodes reserved bytes and handles :0 endpoint port
- **WHEN** `RegisterWARP` receives a valid Cloudflare WARP JSON response containing IPv4/IPv6 addresses, base64 `client_id`, and peer endpoint (including real API payloads where `endpoint.v4` has port `:0`)
- **THEN** it SHALL return an enabled `state.WARPConfig` with a standard Base64 X25519 private key, CIDR-normalized `local_v4`/`local_v6`, decoded 3-byte `reserved [3]int`, and resolved endpoint falling back from `:0` to `endpoint.host`'s port or `2408`.

#### Scenario: Registration failure returns explicit error without fallback credentials
- **WHEN** the WARP registration endpoint returns an error, non-2xx status, invalid JSON, or missing required fields
- **THEN** `RegisterWARP` SHALL return an explicit error guiding manual import and MUST NOT return any hardcoded or default account credentials.

#### Scenario: ImportWARP validates key material and network fields
- **WHEN** `ImportWARP` is called with an invalid base64 private key, non-32-byte key, invalid IPv4/IPv6 address, invalid endpoint, or out-of-range reserved byte
- **THEN** `ImportWARP` SHALL return a descriptive validation error.

### Requirement: Dual-end rule CRUD, external outbounds, and strict priority ordering
The `internal/routing` package SHALL provide idempotent CRUD and `Move` operations for `ServerRules`, `CustomRules`, and `ExternalOutbounds` with strict validation, and SHALL emit deterministic rule chains via `EffectiveServerRules` and `EffectiveClientRules`.

#### Scenario: CRUD validates outbound scope, preset groups, matchers, and references
- **WHEN** adding a rule with an unknown outbound, invalid `scope`, empty match conditions, `warp` or an external outbound in `client`/`both` scope (strictly `ScopeServer` only), a client preset group absent from the active preset, or `warp` while WARP is disabled
- **THEN** the operation SHALL fail with a validation error without mutating state.
- **WHEN** deleting an external outbound still referenced by any server or custom rule
- **THEN** deletion SHALL fail with an error without removing the outbound.

#### Scenario: Move reorders rules and preserves priority order
- **WHEN** calling `MoveServerRule`, `MoveCustomRule`, or `MoveExternalOutbound` with a valid ID/tag and target index
- **THEN** the item SHALL be relocated to that index and out-of-bounds indices or missing IDs SHALL return errors.

#### Scenario: Effective rule chains enforce priority contract and OR matcher semantics
- **WHEN** calling `EffectiveServerRules(st)` (used directly by `server.go:buildRoute`)
- **THEN** rules SHALL be emitted in order: enabled `custom_rules` (`server`/`both`) → enabled `server_rules` → built-in `ip_is_private: true -> direct` safety rule → `final: "direct"`, allowing custom/server rules to override or reject private IP ranges.
- **WHEN** calling `EffectiveClientRules(st)`
- **THEN** rules SHALL be emitted in order: `private`/`privateip` protection (`direct`) → enabled `custom_rules` (`client`/`both`) → preset groups excluding `private` and DNS-only `fakeip-filter` → `final` (`client_profile.final_policy`, defaulting to `proxy`).
- **WHEN** rendering a rule with multiple matcher classes (`rule_set`, `domain_suffix`, `ip_cidr`) in sing-box
- **THEN** `buildMatchRule` SHALL emit one rule per non-empty matcher class (OR semantics matching Mihomo) and drop blank entries.
