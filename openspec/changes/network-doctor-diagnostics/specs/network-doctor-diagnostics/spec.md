# network-doctor-diagnostics Specification

## Purpose

定义 `internal/sys` 层的纯 Go 只读网络体检与双栈诊断引擎，覆盖内核网络参数与模块能力只读检查、双栈 ICMP 延迟/丢包/抖动探测与无权限优雅降级、连续 TCP 建连 P90 与疑似 SYN 重传统计，以及基于实测数据的防负优化规则化选型建议，为后续 CLI/TUI 体检功能与弱网调优提供可靠数据基础。

## ADDED Requirements

### Requirement: Read-only kernel network capability inspection
The `internal/sys` package SHALL expose `KernelNetworkInfo` and `InspectKernelNetwork(rootDir string, runner Runner) KernelNetworkInfo` to inspect kernel networking parameters and capabilities in a strictly read-only manner without installing modules or mutating sysctl settings.

#### Scenario: Reads sysctl parameters and module status under custom RootDir
- **WHEN** calling `InspectKernelNetwork(rootDir, runner)` with `/proc/sys/kernel/osrelease`, `/proc/sys/net/ipv4/tcp_congestion_control`, `/proc/sys/net/core/default_qdisc`, `/proc/sys/net/core/rmem_max`, `/proc/sys/net/core/wmem_max`, `/proc/sys/net/ipv4/tcp_available_congestion_control`, and `/proc/modules`
- **THEN** it SHALL report `KernelVersion`, `CongestionControl`, `BBREnabled`, `DefaultQdisc`, `FQEnabled`, `RmemMax`, `WmemMax`, `AvailableCongestion`, `SupportsKTLS`, `TLSModuleLoaded`, and `TCPBrutalAvailable` without issuing any mutating command.

#### Scenario: Detects tcp_brutal only from read-only sources and falls back for modinfo tls
- **WHEN** `/proc/modules` contains `tcp_brutal` or `brutal`, or `tcp_available_congestion_control` contains `brutal`
- **THEN** `TCPBrutalAvailable` SHALL be `true`; when `tls` is absent from `/proc/modules` and read-only `modinfo tls` succeeds with non-empty metadata, `TLSModuleLoaded` SHALL be `true`, while empty or failed `modinfo` output SHALL leave it `false`.

### Requirement: Dual-stack ICMP latency and loss probing with graceful degradation
The `internal/sys` package SHALL expose `ICMPProbeResult` and `ProbeICMP(ctx context.Context, runner Runner, target string, family string, count int) ICMPProbeResult` supporting `"v4"` and `"v6"` families, clamping count to `1..50` (defaulting `<= 0` to `10`), enforcing per-invocation timeouts, parsing both Linux `iputils-ping` and macOS `ping`/`ping6` outputs, and degrading gracefully on missing tools or permission errors.

#### Scenario: Parses Linux iputils-ping and macOS ping/ping6 summary outputs
- **WHEN** `ping` returns standard Linux `iputils-ping` output (`rtt min/avg/max/mdev`) or macOS `ping`/`ping6` output (`round-trip min/avg/max/stddev` or `std-dev`), including non-zero exit codes on `100% packet loss`
- **THEN** `ProbeICMP` SHALL return `Available: true` with accurate `Transmitted`, `Received`, `LossPercent`, `MinMs`, `AvgMs`, `MaxMs`, and `JitterMs`.

#### Scenario: Gracefully degrades on missing binary, permission error, or invalid family
- **WHEN** `ping`/`ping6` is missing from `PATH`, fails with permission/socket errors or unreachable address family without a parseable summary, or `family`/`target` is invalid
- **THEN** `ProbeICMP` SHALL return `Available: false` with a descriptive `Error` string and MUST NOT panic or block the overall diagnosis.

### Requirement: Consecutive TCP connect P90 and suspected SYN retransmission probing
The `internal/sys` package SHALL expose `TCPProbeResult` and `ProbeTCPConnect(ctx context.Context, addr string, family string, count int, timeout time.Duration) TCPProbeResult` using pure Go `net.Dialer` (`"tcp4"` / `"tcp6"`) to perform sequential connect-and-close probes, computing `Attempts`, `Succeeded`, `Failed`, `LossPercent`, `SuspectedSYNRetrans`, `MinMs`, `AvgMs`, `P90Ms`, and `MaxMs`, with injectable `DialContext` support in `DoctorOptions`.

#### Scenario: Counts suspected SYN retransmissions and computes exact nearest-rank P90
- **WHEN** running 10 sequential probes where 8 succeed in `120ms` and 2 succeed in `>= 1000ms` (e.g., `1150ms`)
- **THEN** `SuspectedSYNRetrans` SHALL equal `2`, `P90Ms` SHALL equal the 9th sorted latency (`1150ms`), and connections with duration `< 1000ms` (e.g., `999ms`) SHALL NOT be counted as suspected SYN retransmissions.

#### Scenario: Reports partial and total connection failures accurately
- **WHEN** some or all TCP dial attempts fail or time out
- **THEN** `Attempts`, `Succeeded`, `Failed`, and `LossPercent` SHALL accurately reflect the outcomes, setting `Available: false` with `Error` only when zero attempts succeed.

### Requirement: Empirical rule-based network doctor report and advice
The `internal/sys` package SHALL expose `StackProbeSummary`, `DoctorAdvice`, `DoctorOptions`, `DoctorReport`, and `RunNetworkDoctor(ctx context.Context, opts DoctorOptions) DoctorReport` aggregating kernel inspection and dual-stack ICMP/TCP probes (default `PeerPort: 443`) to emit actionable `info`, `warn`, and `recommend` advices preventing negative optimizations.

#### Scenario: Warns against IPv6-only mode or single urltest when IPv6 is unstable
- **WHEN** IPv6 ICMP loss is `>= 10%`, or IPv6 TCP P90 is significantly higher than IPv4 (even when IPv6 average RTT is lower than IPv4)
- **THEN** `Advices` SHALL include a `warn` entry advising against setting `output_ip_mode` to pure `v6` or mixing v6 into a single `urltest`, and recommending `output_ip_mode=both` (stack isolation), Cloudflare `cdn_addresses`, or conservative Hysteria-2 Brutal evaluation.

#### Scenario: Recommends Cloudflare preferred edges for high-RTT lossy IPv4
- **WHEN** IPv4 RTT exceeds `200ms` and packet loss is present (ICMP or TCP)
- **THEN** `Advices` SHALL include a `recommend` entry suggesting benchmarking and configuring Cloudflare `cdn_addresses`.

#### Scenario: Recommends BBR+fq and informs about missing tcp_brutal
- **WHEN** BBR is disabled or `default_qdisc` is not `"fq"`
- **THEN** `Advices` SHALL include a `recommend` entry to enable BBR + `fq`; and when `TCPBrutalAvailable` is `false`, `Advices` SHALL include an `info` entry stating that zero-kernel-dependency Hysteria-2 should be preferred for high-loss links.
