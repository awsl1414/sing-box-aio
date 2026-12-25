# Design: network-doctor-diagnostics

## Context

`internal/sys` 已有 `runner.go`（`Runner` 接口）和 `probe.go`（`normalizeRootDir`、`readKernelVersion`、`readCongestionControl`、`SupportsKTLS`）。本变更在同一包内新增独立文件 `doctor.go` 与 `doctor_test.go`，严格保持 100% Go 标准库、零宿主机写操作、与其他并行变更写入路径完全互斥。

## Key Decisions

1. **严格只读与最小侵入**：
   - `InspectKernelNetwork` 优先读取 `<rootDir>/proc/...` 伪文件系统，缺失时仅调用只读命令（`uname -r`、`sysctl -n ...`、`modinfo tls`）。
   - 为避免离线测试中空输出的 `fakeRunner` 造成误判，`modinfo tls` 仅在 `/proc/modules` 不存在或未列出 `tls` 且 `modinfo` 返回非空元数据输出时才判定 `TLSModuleLoaded = true`。
   - `TCPBrutalAvailable` 仅检查 `/proc/modules` 中的模块名（`brutal` / `tcp_brutal`）与 `tcp_available_congestion_control` 令牌，绝不触发 `modprobe` 或安装行为。

2. **跨平台 ICMP 解析与优雅降级**：
   - 根据运行平台选择命令：Linux 使用 `ping -4/-6 -c N -i 0.2 -W 2 <target>`；macOS 对 v4 使用 `ping -c N -i 0.2 -W 2000 <target>`，对 v6 优先 `ping6 -c N -i 0.2 <target>`（因为 macOS `ping6` 不支持毫秒级 `-W` 参数），若无 `ping6` 则回退 `ping -6`。
   - 所有命令均包裹 `context.WithTimeout`，避免挂起。
   - **关键边界**：100% 丢包时 `ping` 会以退出码 1 返回，但 stdout 仍包含完整统计摘要。因此优先尝试解析 stdout，解析成功即视为 `Available: true`（真实反映 100% 丢包数据）；仅当无法解析摘要时才将错误分类并返回 `Available: false`。
   - 统一正则兼容 `iputils-ping`（`mdev`）、macOS `ping`（`stddev`）、macOS `ping6`（`std-dev`）以及不含方差的 3 元组输出（若存在逐包 `time=... ms` 行，按相邻差均值计算 `JitterMs`）。

3. **连续 TCP 建连与 P90 / 疑似 SYN 重传统计**：
   - 公开函数 `ProbeTCPConnect` 使用 `&net.Dialer{Timeout: timeout}`；内部辅助函数 `probeTCPConnectWithDialer` 支持注入 `DialContext` 与时钟函数 `now`，供 `RunNetworkDoctor` 复用并实现 100% 离线确定性边界测试。
   - 仅对成功建立并立即关闭的连接采样 RTT；耗时 `>= 1000ms` 记为 `SuspectedSYNRetrans`（直接识别约 1.15s 的 TCP SYN 重传陷阱）。
   - `P90Ms` 采用 nearest-rank 算法：`idx = ceil(0.90 * n) - 1`（`n=10` 时取排序后第 9 个样本），可敏感捕获 >= 10% 的尾部重传抖动。

4. **双栈目标解析与实证选型建议规则**：
   - `DoctorOptions` 支持 `Peer`（IPv4/IPv6 字面量或域名），并支持可选 `PeerV4`/`PeerV6` 覆盖。IPv4 字面量默认仅探测 v4，IPv6 字面量默认仅探测 v6，域名默认探测双栈。
   - 四条建议规则：
     1. `ipv6_unstable_avoid_single_urltest`（`warn`）：IPv6 ICMP 丢包 `>= 10%`，或 IPv6 TCP 可达且部分丢包 `>= 10%`，或 IPv6 TCP P90 明显高于 IPv4（`v6.P90Ms >= v4.P90Ms*1.5 && v6.P90Ms-v4.P90Ms >= 100`，或 `v6.SuspectedSYNRetrans > v4.SuspectedSYNRetrans && v6.P90Ms > v4.P90Ms`）。
     2. `ipv4_high_rtt_loss_use_cdn`（`recommend`）：IPv4 有效 RTT（ICMP 或 TCP `AvgMs`）`> 200ms` 且存在丢包（ICMP 或 TCP `LossPercent > 0`）。
     3. `enable_bbr_fq`（`recommend`）：`!BBREnabled || !FQEnabled`。
     4. `no_tcp_brutal_prefer_hy2`（`info`）：`!TCPBrutalAvailable`。

## Risks & Trade-offs

- macOS 与不同 Linux 发行版 `ping` 实现参数差异较大；通过集中化的命令构建函数与多格式正则解析将差异隔离，且任何失败均安全降级不阻断 TCP 诊断与整体报告。
- 纯 Go `net.Dialer` 无法直接读取内核 `tcpi_total_retrans`（且跨平台不可用），因此采用 `>= 1000ms` 作为跨平台可移植的疑似 SYN 重传阈值。
