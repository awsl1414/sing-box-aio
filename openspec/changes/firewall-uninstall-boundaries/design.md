# Design: firewall-uninstall-boundaries

## Context

本次变更严格聚焦于宿主机真实运行边界与已复现缺陷，坚持最小侵入原则，不引入多余抽象层，也不改动 `/etc/nftables.conf`、第三方防火墙规则、`/etc/sysctl.d/99-sing-box-aio-bbr.conf` 或自身二进制。

## Key Decisions

1. **缓存路径单点显式化与测试隔离**：
   - `render.DefaultCacheDBPath` 固定为 `"/var/lib/sing-box-aio/cache.db"`，`ServerRenderOptions.CacheFilePath` 允许按需覆盖；`buildExperimental` 始终输出 `cache_file.path`。
   - `sys.DefaultSingBoxServiceSpec` 同步设置 `WorkingDirectory: "/var/lib/sing-box-aio"`，双保险避免任何相对路径落入 `/`。
   - `service.Service.cacheDBPath(st)` 按优先级解析：`Deps.CacheDBPath` → `Deps.SysRootDir` 前缀 → 非默认 `st.Routing.Ruleset.CacheDir` 同级目录 → 非默认 `Deps.CertDir` 同级目录 → `render.DefaultCacheDBPath`。既确保生产环境固定落盘 `/var/lib/sing-box-aio/cache.db`，又确保离线单测绝不触碰宿主机系统目录。

2. **防火墙运行态优先探测**：
   - `DetectFirewallBackend(runner)` 依次探测 `ufw`（`ufw status` 成功且含 `Status: active`，忽略大小写）与 `firewall-cmd`（`firewall-cmd --state` 成功且含 `running`，忽略大小写），未运行、无权限或命令失败时均安全回落 `nft` → `iptables` → `none`。
   - 保持 `NewFirewallManager` 接口与签名不变。

3. **UDP 跳跃 DNAT 仅限本机外部入站流量**：
   - nftables：`iifname != "lo" fib daddr type local udp dport <range> redirect to :<target>`。
   - iptables/ip6tables：`-t nat -A SING_BOX_AIO_NAT ! -i lo -m addrtype --dst-type LOCAL -p udp --dport <range> -j REDIRECT --to-ports <target>`。
   - 避免劫持回环请求及 Docker/Tailscale 等跨网卡转发流量。

4. **通过 `sing-box.service` 的非致命 `ExecStartPre` 自愈防火墙**：
   - 在 `Service.SyncFirewall` 中只读 `state.json` 并调用 `Firewall.Apply`，绝不触发 `ServiceManager` 任何启停/重载调用，杜绝 systemd 启动阶段死锁。
   - `sys.ServiceSpec` 新增 `ExecStartPre []string`；systemd 直接输出 `ExecStartPre=...`，OpenRC 渲染 `start_pre()` 函数并将 `-` 前缀映射为 `|| true`。
   - `Service.Init` 挂载 `sys.FormatSyncFirewallExecStartPre(selfBin, statePath)`，带 `-` 前缀容错，随 `sing-box.service` 卸载自然移除，零侵入 `/etc/nftables.conf`。

5. **卸载跨后端清理与安全边界**：
   - 在 `internal/sys/firewall.go` 新增 `CleanupAllManagedFirewalls(ctx, runner, rootDir)`，逐一检测 `nft`、`ufw`、`firewall-cmd`、`iptables`、`ip6tables` 并仅清理本程序独占命名空间。
   - `service.Deps` 新增可选钩子 `FirewallCleanup func(ctx context.Context) error`：`NewDefaultService` 默认绑定跨后端清理，而未设置该钩子的单测继续回落至 `s.deps.Firewall.Cleanup(ctx)`，兼顾生产零残留与测试兼容性。
   - 自签证书删除前通过 `isPathWithinDir`（`filepath.Abs` + `EvalSymlinks` + `filepath.Rel`）确认文件位于 `certDir` 内；外部路径安全跳过并记录到 `result.Preserved`。
   - 托管父目录仅用 `os.Remove` 尝试删除空目录（非空或不存在则忽略，严禁 `os.RemoveAll`）。
   - `/etc/sysctl.d/99-sing-box-aio-bbr.conf`（支持 `SysRootDir` 前缀）若存在则保留并记入 `result.Preserved`。

## Trade-offs & Risks

- `ufw status` 在非 root 环境下可能返回错误并回落至 `nft`/`iptables`：这是符合预期的防误判行为，真实部署与 `core sync-firewall` 在系统权限门禁保护下运行。
- `ExecStartPre` 增加 `-` 前缀意味着防火墙同步失败不会阻止 `sing-box` 主进程启动，避免因为宿主机临时无防火墙工具或规则冲突导致整个代理不可用。
- OpenRC 的 `start_pre()` 使用 POSIX shell 语法执行带引号参数与 `|| true`，与 systemd 的 `-` 前缀语义保持一致。
