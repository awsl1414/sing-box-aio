# Tasks: network-doctor-diagnostics

- [x] 1. 编写 OpenSpec 变更产物（`proposal.md`、`specs/network-doctor-diagnostics/spec.md`、`design.md`、`tasks.md`）
- [x] 2. 实现只读内核网络能力检查 `KernelNetworkInfo` 与 `InspectKernelNetwork`
- [x] 3. 实现双栈 ICMP 探测 `ICMPProbeResult`、`ProbeICMP` 及 Linux/macOS 输出解析与无权限降级
- [x] 4. 实现连续 TCP 建连 P90 与疑似 SYN 重传探针 `TCPProbeResult`、`ProbeTCPConnect` 及 `DialContext` 注入支持
- [x] 5. 实现 `DoctorReport`、`DoctorAdvice`、`DoctorOptions` 与 `RunNetworkDoctor` 及实证防负优化建议规则
- [x] 6. 编写 `internal/sys/doctor_test.go` 离线高覆盖率单元测试（含本地 `net.Listen` 与模拟时钟/注入 `DialContext`）
- [x] 7. 运行 `gofmt -l .`、`make verify` 与 `go test -race ./...` 全部通过并提交原子 Commit
