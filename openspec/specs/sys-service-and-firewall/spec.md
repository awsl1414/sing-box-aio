# sys-service-and-firewall Specification

## Purpose

定义 `sing-box-aio` 的宿主机系统适配层 `internal/sys`，覆盖运行环境与双栈公网 IP 探测、`systemd` 与 Alpine `openrc` 守护进程及定时任务管理、最小权限命名空间隔离防火墙，以及面向 Hysteria-2 / TUIC-v5 的 UDP 多端口跳跃 DNAT 规则下发与零残留清理。

## Requirements

### Requirement: Host environment and dual-stack IP probing
The `internal/sys` package SHALL probe host OS release metadata, CPU architecture, init system (`systemd`, `openrc`, or `unknown`), kernel version kTLS capability (`>= 5.1`), BBR congestion control state, and dual-stack public IPv4/IPv6 addresses using pure Go standard library and injectable `Runner` / `http.Client` interfaces.

#### Scenario: Kernel kTLS version boundary evaluation
- **WHEN** evaluating `SupportsKTLS` with kernel version strings `"5.0"`, `"5.1"`, `"5.15.0-91-generic"`, and `"7.0.0-1017-oracle"`
- **THEN** `"5.0"` SHALL return `false`, and `"5.1"`, `"5.15.0-91-generic"`, and `"7.0.0-1017-oracle"` SHALL return `true`.

#### Scenario: Dual-stack and single-stack IP probing chooses safe default preference
- **WHEN** probing public IP endpoints returns only IPv6 (no IPv4)
- **THEN** `PreferOutputIP` SHALL default to `"v6"`; when IPv4 is present (single-stack or dual-stack) or neither is reachable, `PreferOutputIP` SHALL default to `"v4"`.

#### Scenario: OS release and init system detection respects root prefix
- **WHEN** probing against a custom `RootDir` containing `/etc/os-release`, `/proc/sys/kernel/osrelease`, `/proc/sys/net/ipv4/tcp_congestion_control`, and init marker directories
- **THEN** `ProbeHost` SHALL parse distribution ID/name/version, normalized arch (`amd64`/`arm64`), init system, kTLS support, and BBR state without mutating the host.

### Requirement: Dual-backend service and schedule management
The `internal/sys` package SHALL provide unified `ServiceManager` and `ScheduleManager` interfaces supporting both `systemd` and Alpine `openrc`/`cron` backends, writing unit and schedule files atomically via temporary file + `os.Rename` under a configurable `RootDir` prefix.

#### Scenario: Systemd service install, control, status, logs, and removal
- **WHEN** using `SystemdManager` to install `sing-box` or `sing-box-aio-sub`
- **THEN** it SHALL atomically write `<root>/etc/systemd/system/<name>.service`, invoke `systemctl daemon-reload` and `systemctl enable <name>.service`, support `Start`/`Stop`/`Restart`/`Reload`/`Status`/`Logs`, and on `Remove` disable/stop the unit, remove only the owned unit file, and run `systemctl daemon-reload`.

#### Scenario: Systemd schedule timer uses jitter and rolls back on failure
- **WHEN** calling `SetSchedule(ctx, name, interval, execStart)` on `SystemdManager`
- **THEN** it SHALL atomically create `sing-box-aio-<name>.service` and `sing-box-aio-<name>.timer` containing `RandomizedDelaySec`, enable the timer with `systemctl enable --now`, roll back newly written files if command execution fails, and delete only owned unit/timer files on `DisableSchedule`.

#### Scenario: OpenRC service and cron.d isolation
- **WHEN** using `OpenRCManager` to install a service or schedule
- **THEN** it SHALL atomically write `<root>/etc/init.d/<name>` (mode `0755`) and register it with `rc-update`, write schedules exclusively to `<root>/etc/cron.d/sing-box-aio-<name>`, and delete only its own files on `Remove`/`DisableSchedule` without modifying other cron entries.

### Requirement: Least-privilege isolated firewall and UDP port hopping
The `internal/sys` package SHALL manage firewall port allowances and UDP multi-port hopping DNAT strictly inside isolated namespaces, MUST NOT flush host rulesets or disable existing host firewalls, and SHALL derive validated plans from `state.State`.

#### Scenario: Firewall plan aggregates state ports and hops deterministically
- **WHEN** calling `BuildFirewallPlan(st)` with enabled protocols, `subscription.server`, Hysteria-2 `hop_ports`, and TUIC `extra_ports`
- **THEN** it SHALL return deduplicated, sorted, range-validated (`1..65535`) `AllowRules` and `UDPHops`, automatically adding UDP inbound allow rules matching every hop port range and excluding disabled protocols and loopback-only listeners.

#### Scenario: nftables backend operates solely on table inet sing_box_aio
- **WHEN** applying or cleaning up a `FirewallPlan` with the `nftables` backend
- **THEN** `Apply` SHALL submit an atomic `nft -f -` script containing `add table inet sing_box_aio`, `delete table inet sing_box_aio`, and recreated `input` and `prerouting` chains (including `udp dport <from>-<to> redirect to :<target>`), MUST NOT contain `flush ruleset`, and `Cleanup` SHALL delete only `table inet sing_box_aio` idempotently.

#### Scenario: iptables custom chains are idempotent and leave zero residue
- **WHEN** applying a `FirewallPlan` multiple times with the `iptables` backend and then calling `Cleanup`
- **THEN** `Apply` SHALL manage only custom chains `SING_BOX_AIO_IN` (filter) and `SING_BOX_AIO_NAT` (nat `PREROUTING`), ensure each parent chain contains exactly one jump rule, MUST NOT invoke bare `iptables -F`, and `Cleanup` SHALL remove the jump rules and flush/delete only the custom chains.

### Requirement: Sub-server systemd unit supports SIGHUP reload and safe path quoting
`sys.DefaultSubServerServiceSpec` SHALL define `ExecReload` as `"/bin/kill -HUP $MAINPID"`, and default service spec builders SHALL quote systemd `ExecStart` path arguments containing whitespace or special characters.

#### Scenario: Rendered sub-server unit includes ExecReload and quotes spaced paths
- **WHEN** installing `sing-box-aio-sub` via `SystemdManager` with paths containing spaces
- **THEN** the generated `.service` file SHALL include `ExecReload=/bin/kill -HUP $MAINPID` and double-quoted path arguments in `ExecStart`.
