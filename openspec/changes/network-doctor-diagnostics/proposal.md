# Proposal: network-doctor-diagnostics

## Why

根据弱网实测评估（`b8-poor-net-eval` Tier A #3），部分跨境 VPS 链路存在“IPv6 平均延迟更低但高丢包或偶发 1.15s TCP SYN 重传”、以及“IPv4 绕路高延迟且伴随丢包”的特征。如果仅凭单次 ping 平均值或盲目将 `output_ip_mode` 设为纯 `v6` / 混入单一 `urltest`，反而会造成负优化。

当前 `internal/sys` 仅具备基础环境探测（发行版、内核版本、BBR 与公网 IP），缺少面向运维诊断的只读内核能力检查、双栈 ICMP 丢包/抖动探测、连续 TCP 建连 P90 与疑似 SYN 重传统计，以及基于实测数据的可操作防负优化建议。

## What Changes

- 新增纯 Go 标准库、严格只读的网络体检与诊断引擎 `internal/sys/doctor.go`：
  - `KernelNetworkInfo` 与 `InspectKernelNetwork(rootDir, runner)`：只读读取 `tcp_congestion_control`、`default_qdisc`、`rmem_max`、`wmem_max`、`tcp_available_congestion_control`、`SupportsKTLS`、`TLSModuleLoaded`（`/proc/modules` 或只读 `modinfo`）与 `TCPBrutalAvailable`（仅查 `/proc/modules` 与 `tcp_available_congestion_control`，绝不安装或修改内核）。
  - `ICMPProbeResult` 与 `ProbeICMP(ctx, runner, target, family, count)`：支持 `"v4"`/`"v6"` 双栈探测，默认 10 次、上限 50 次并带超时保护；兼容 Linux `iputils-ping` 与 macOS `ping`/`ping6` 输出解析；在无 `ping`、无 ICMP 权限或无对应地址族时优雅降级返回 `Available: false` 与清晰错误原因。
  - `TCPProbeResult` 与 `ProbeTCPConnect(ctx, addr, family, count, timeout)`：基于纯 Go `net.Dialer` 使用 `"tcp4"`/`"tcp6"` 顺序执行 N 次建连并立即关闭，精确统计 `Attempts`、`Succeeded`、`Failed`、`LossPercent`、`SuspectedSYNRetrans`（成功建连耗时 `>= 1000ms` 的次数）、`MinMs`、`AvgMs`、`P90Ms` 与 `MaxMs`；支持在 `DoctorOptions` 中注入 `DialContext` 便于离线确定性测试。
  - `StackProbeSummary`、`DoctorAdvice`、`DoctorOptions`、`DoctorReport` 与 `RunNetworkDoctor(ctx, opts)`：聚合内核状态与双栈探测结果，按实证规则生成防负优化建议（IPv6 高丢包或 TCP P90 劣势告警、IPv4 高 RTT 且丢包推荐 `cdn_addresses`、未开启 BBR + `fq` 建议、无 `tcp_brutal` 时优先零内核依赖的 Hysteria-2 提示）。
- 新增高覆盖率离线单元测试 `internal/sys/doctor_test.go`，覆盖内核 sysctl/模块只读解析、Linux/macOS `ping` 输出与异常降级、真实 `net.Listen` 与注入 `DialContext`/模拟时钟下的 TCP P90 与 SYN 重传边界计算、以及典型劣化/优质/单栈链路的建议规则断言。

## Non-Goals (Out of Scope)

- 不修改 `go.mod`、`go.sum`、`internal/sys/probe.go`、`internal/sys/service.go`、`internal/sys/firewall.go`、`internal/state`、`internal/render`、`internal/service`、`internal/cli`、`internal/tui`、`.rulesync`、`docs` 或 `Makefile`。
- 不自动安装 `tcp_brutal` 或修改宿主机 sysctl / 内核参数（严格只读）。
- 不在本变更中将诊断引擎接线至 CLI 或 TUI 子命令（留待后续集成批次）。
- 不执行 `make spec-archive` 或任何远端 Git 操作。
