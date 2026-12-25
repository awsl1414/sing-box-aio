# Design: reality-sni-default-and-probe

## Context

`sing-box-aio` 为海外 VPS 部署多协议代理。VLESS-Reality 要求伪装目标域名必须支持 `TLSv1.3` 且协商 `h2` ALPN；原默认值 `apple.com` 经实测仅支持 `http/1.1`。新增本机探针帮助用户在当前 VPS 网络出口直接实测候选域名，消除盲选风险。

## Key Decisions

1. **默认值常量化**：在 `internal/state/defaults.go` 中导出 `DefaultRealitySNI = "learn.microsoft.com"`，便于状态初始化、测试与其他模块单一引用，避免散落魔法字符串。
2. **探针可测试性与零外部依赖**：
   - `internal/sys/sni_probe.go` 仅使用标准库（`context`、`crypto/tls`、`errors`、`fmt`、`net`、`sort`、`strings`、`sync`、`time`）。
   - 定义可注入的 `SNIDialContextFunc` 与 `SNIConnState` 抽象：生产路径 `ProbeRealitySNI` 直接调用真实 `tls.Dialer`（`NextProtos: []string{"h2", "http/1.1"}`、`MinVersion: tls.VersionTLS12`、端口 `:443`、记录真实远程 IP）；单测通过 `ProbeRealitySNIWithDialer` / `ProbeRealitySNIsWithDialer`（或本地 `tls.Listen`）验证全部协议协商、超时与排序分支，零外网访问。
   - 排序策略：`OK == true` 优先；同组内按 `HandshakeMS` 升序；`HandshakeMS` 相同时按 `Host` 字典序保证输出确定性。
3. **Service 层解耦与免 root 保证**：
   - `Service.Deps` 新增 `SNIProber func(ctx context.Context, hosts []string) []sys.SNIProbeResult`。默认实现调用 `sys.ProbeRealitySNIs(ctx, hosts, sys.DefaultSNIProbeTimeout)`（3 秒）。
   - `Service.CheckRealitySNI` 不访问 `s.deps.Store`，严格只读；对输入域名做 `TrimSpace`、去重、过滤空串，若为空则回退至 `sys.DefaultRealitySNICandidates` 的副本。
4. **CLI 与 TUI 体验一致**：
   - CLI `sbaio proto check-sni [domain...]` 挂载于 `proto` 命令下并显式调用 `markPrivilegeNone`，与 `doctor`、`route preset list` 保持一致的免 root 策略。
   - 人类输出使用 `tabwriter` 对齐表头（`域名`、`结论`、`TLS`、`ALPN`、`延迟(ms)`、`说明`），并在存在合格项时打印 `sudo sbaio proto set vless_reality --sni <最快合格域名>`。
   - TUI 在 `view_protocols.go` 中复用现有 `busy` + `spinner` 异步模式（类似 `doctorLoadedMsg`），新增 `sniProbeLoadedMsg`；结果通过 `openActionMenu` 展示，合格项放在前面且格式为 `<host> — ✓ <ms>ms · <tls> / <alpn>`，不合格项置灰/标注 `✗` 与原因，点击合格项即触发 `ProtoSetExtended` 更新 SNI 并重载。点击不合格项时弹出提示警告不直接静默覆盖（或仅给出明确说明不误应用）。
   - 同步更新 `internal/tui/help.go` 的 `helpProtocols` 说明。

## Risks & Trade-offs

- **DNS 解析 IP 与 TLS 连接目标分离**：生产路径使用 `tls.Dialer` 直接拨号 `host:443`，可从 `conn.RemoteAddr()` 直接获取本次握手实际命中的 IP，无需额外一次 DNS 查询（也避免系统解析与拨号 IP 不一致）。
- **并发度控制**：默认候选池仅 8 个域名，直接按输入数量启动 goroutine（单请求 3s 超时）即可在 ~50-300ms 内完成真实探测；若用户传入大量自定义域名，使用带缓冲 channel 限制最大并发度（如 16）即可避免瞬时打满 fd。
