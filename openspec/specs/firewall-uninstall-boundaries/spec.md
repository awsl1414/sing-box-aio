# firewall-uninstall-boundaries Specification

## Purpose

加固 `sing-box-aio` 在 Linux 宿主机上的运行时与卸载边界：杜绝 `/cache.db` 污染系统根目录、按真实运行态探测防火墙后端、隔离 Hysteria2 UDP 跳跃 DNAT 规则防止劫持回环与转发流量、在零侵入 `/etc/nftables.conf` 的前提下支持重启后自动恢复自有防火墙规则，并保证 `--purge` 卸载的跨后端零残留与外部文件保护。

## Requirements

### Requirement: Explicit server cache database path and service working directory
The server renderer SHALL emit an explicit `experimental.cache_file.path` defaulting to `/var/lib/sing-box-aio/cache.db` (overridable via `ServerRenderOptions.CacheFilePath`), the service layer SHALL ensure the cache directory exists before applying config, and `DefaultSingBoxServiceSpec` SHALL set `WorkingDirectory` to `/var/lib/sing-box-aio`.

#### Scenario: Default server render sets explicit cache_file path
- **WHEN** `render.RenderServerConfig` is called with empty `CacheFilePath`
- **THEN** `experimental.cache_file` SHALL contain `enabled: true`, `store_dns: true`, and `path: "/var/lib/sing-box-aio/cache.db"`.

#### Scenario: Custom CacheFilePath overrides default path
- **WHEN** `render.RenderServerConfig` is called with a non-empty `CacheFilePath`
- **THEN** `experimental.cache_file.path` SHALL equal the trimmed custom path.

#### Scenario: Service apply creates cache directory without touching host paths in tests
- **WHEN** `Service.Apply` or `Service.ApplyWithOptions` writes server config with a controlled `CacheDBPath`, `SysRootDir`, `CacheDir`, or `CertDir`
- **THEN** it SHALL pass that controlled path to `ServerRenderOptions.CacheFilePath` and create its parent directory via `os.MkdirAll(..., 0o755)` without touching `/var/lib/sing-box-aio`.

#### Scenario: Default sing-box service spec defines working directory
- **WHEN** `sys.DefaultSingBoxServiceSpec` builds a service spec
- **THEN** `WorkingDirectory` SHALL be `"/var/lib/sing-box-aio"`, rendered as `WorkingDirectory=` in systemd units and `directory=` in OpenRC scripts.

### Requirement: Runtime-first firewall backend detection
`sys.DetectFirewallBackend` SHALL prefer actively running `ufw` or `firewalld` over static presence of `nft` or `iptables`, falling back cleanly when frontends are inactive or return errors.

#### Scenario: Active UFW wins over installed nft
- **WHEN** `nft` and `ufw` are both present and `ufw status` succeeds with output containing `Status: active` (case-insensitive)
- **THEN** `DetectFirewallBackend` SHALL return `FirewallUFW`.

#### Scenario: Inactive UFW falls back to nft
- **WHEN** `nft` and `ufw` are both present and `ufw status` reports inactive or returns an error
- **THEN** `DetectFirewallBackend` SHALL NOT select `FirewallUFW` and SHALL fall back to `FirewallFirewalld` (if running), `FirewallNFTables`, `FirewallIPTables`, or `FirewallNone`.

#### Scenario: Running firewalld wins over installed nft
- **WHEN** `nft` and `firewall-cmd` are both present and `firewall-cmd --state` succeeds with an exact trimmed line equal to `running` (case-insensitive)
- **THEN** `DetectFirewallBackend` SHALL return `FirewallFirewalld`.

#### Scenario: Stopped firewalld falls back to nft
- **WHEN** `nft` and `firewall-cmd` are both present and `firewall-cmd --state` fails or outputs `not running` / does not have an exact `running` line
- **THEN** `DetectFirewallBackend` SHALL fall back to `FirewallNFTables`.

### Requirement: Scoped UDP hopping DNAT rules
Hysteria2 UDP hopping DNAT redirect rules SHALL restrict matching strictly to non-loopback local-destination packets so loopback and forwarded container/VPN traffic are never hijacked.

#### Scenario: NFTables prerouting rule scopes non-loopback local traffic
- **WHEN** `sys.RenderNFTablesScript` renders a plan containing `UDPHops`
- **THEN** each `prerouting` redirect rule SHALL match `iifname != "lo" fib daddr type local udp dport <range> redirect to :<target>`.

#### Scenario: IPTables NAT rule scopes non-loopback local traffic
- **WHEN** `IPTablesManager.Apply` appends rules into `SING_BOX_AIO_NAT`
- **THEN** each `REDIRECT` rule SHALL include `! -i lo -m addrtype --dst-type LOCAL -p udp --dport <range> -j REDIRECT --to-ports <target>`.

### Requirement: Boot-time firewall self-healing without modifying global firewall configs
The system SHALL expose `Service.SyncFirewall` and `sbaio core sync-firewall` to reapply managed firewall rules from `state.json` without reloading or restarting `sing-box`, and SHALL attach a non-fatal `ExecStartPre` entry to `sing-box.service` without modifying `/etc/nftables.conf`.

#### Scenario: SyncFirewall applies rules without invoking ServiceManager
- **WHEN** `Service.SyncFirewall` runs with a valid `state.json`
- **THEN** it SHALL invoke `Firewall.Apply` with `sys.BuildFirewallPlan(st)` and SHALL NOT call `Start`, `Stop`, `Restart`, or `Reload` on `ServiceManager`.

#### Scenario: CLI core sync-firewall enforces system privilege and supports JSON output
- **WHEN** `sbaio core sync-firewall` is executed on Linux as non-root against a system-managed path
- **THEN** it SHALL fail with exit code `5` (`ExitPermission`); when authorized with `--json`, it SHALL emit structured `FirewallSyncResult` JSON.

#### Scenario: ServiceSpec renders ExecStartPre for systemd and OpenRC
- **WHEN** `Service.Init` installs `sing-box.service`
- **THEN** `ExecStartPre` SHALL contain a `-`-prefixed `core sync-firewall` invocation rendered as `ExecStartPre=` in systemd and as a non-fatal `start_pre()` entry (`|| true`) in OpenRC.

### Requirement: Cross-backend firewall cleanup and safe purge boundaries
Uninstall SHALL clean managed namespaces across all installed firewall backends by default in production, guard certificate deletion by ownership within `certDir`, remove leftover cache/backup/temp files and empty managed parent directories only, and preserve `/etc/sysctl.d/99-sing-box-aio-bbr.conf` while recording it in `Preserved`.

#### Scenario: CleanupAllManagedFirewalls cleans only owned namespaces across backends
- **WHEN** `sys.CleanupAllManagedFirewalls` runs on a host where multiple backends (`nft`, `ufw`, `firewall-cmd`, `iptables`, `ip6tables`) are present
- **THEN** it SHALL only remove `table inet sing_box_aio`, `# sing-box-aio` commented UFW rules, `sing-box-aio.xml`, and `SING_BOX_AIO_IN`/`SING_BOX_AIO_NAT` chains without touching unmanaged rules.

#### Scenario: Purge refuses to delete external certificates outside certDir
- **WHEN** `Service.Uninstall` runs with `Purge: true` and `selfCertPath` or `selfKeyPath` resolves outside `certDir`
- **THEN** it SHALL NOT delete those files and SHALL include existing external paths in `UninstallResult.Preserved`.

#### Scenario: Purge removes managed directories including dashboard, preserves external CacheDir and BBR sysctl file
- **WHEN** `Service.Uninstall` runs with `Purge: true`
- **THEN** it SHALL remove `cache.db`, `state.json.bak`, `state.json.tmp`, and managed directories verified by an explicit allowlist containment check (including `certs/`, `rulesets/`, and `/var/lib/sing-box-aio/dashboard`), preserve any custom external `CacheDir` outside managed roots (recording it in `UninstallResult.Preserved`), attempt `os.Remove` (never `os.RemoveAll`) on managed parent directories so non-empty directories remain intact, and leave `/etc/sysctl.d/99-sing-box-aio-bbr.conf` untouched while reporting it in `UninstallResult.Preserved` if it exists.
