# Proposal: firewall-uninstall-boundaries

## Why

在 Ubuntu 26.04 等真机部署与卸载复核中，发现了 5 个涉及宿主机真实边界的缺陷，直接影响节点可用性、宿主机网络隔离与卸载干净度：

1. **根目录污染（`/cache.db`）**：服务端渲染的 `experimental.cache_file` 未显式指定 `path`，且 `sing-box.service` 未设置 `WorkingDirectory`，导致 `sing-box` 进程在 `/` 下创建 `/cache.db`。
2. **防火墙静态探测误选**：`DetectFirewallBackend` 仅按二进制存在顺序判定（`nft > ufw > firewall-cmd > iptables`），当宿主机同时存在 `nft` 且启用了 `ufw` 或 `firewalld` 时，误将规则写入独立 `nft` 表，代理端口仍被活跃的 `ufw`/`firewalld` 拦截。
3. **Hysteria2 UDP 跳跃 DNAT 越界劫持**：`prerouting` 与 `SING_BOX_AIO_NAT` 链中的 `REDIRECT` 规则未限制非回环入口与本机目的地址，可能误劫持 `lo` 回环或 Docker/Tailscale 等转发流量。
4. **重启后防火墙规则丢失**：防火墙自有表/链属于运行态规则，VPS 重启后未自动恢复；若修改 `/etc/nftables.conf` 会侵入宿主机全局配置，卸载时也难以无痕还原。
5. **卸载 `--purge` 残留与外部证书误删风险**：卸载仅清理当前探测到的单一防火墙后端，若中途切换过 UFW/firewalld 会留下孤儿规则；删除自签证书前未校验路径归属（可能误删指向 Nginx/1Panel 的外部共享证书）；且未清理 `cache.db`、`state.json.bak`/`.tmp` 与空托管目录，也未在存在 `/etc/sysctl.d/99-sing-box-aio-bbr.conf` 时提示用户保留状态。

## What Changes

- **固定服务端缓存库路径与工作目录**：
  - 在 `internal/render/server.go` 定义 `DefaultCacheDBPath = "/var/lib/sing-box-aio/cache.db"`，在 `ServerRenderOptions` 新增 `CacheFilePath string`，并在 `experimental.cache_file` 显式输出 `"path"`。
  - 在 `internal/service/apply.go` 与 `internal/service/service.go` 引入受控 `cacheDBPath` 解析并确保落盘前 `os.MkdirAll(filepath.Dir(cacheDBPath), 0o755)` 存在。
  - 在 `internal/sys/service.go` 的 `DefaultSingBoxServiceSpec` 设置 `WorkingDirectory: "/var/lib/sing-box-aio"`，兼容 systemd 与 OpenRC 模板。
- **防火墙运行态优先探测**：
  - 调整 `sys.DetectFirewallBackend` 为运行态优先：先检测 `ufw status` 是否含 `Status: active`（不区分大小写），再检测 `firewall-cmd --state` 是否成功且含 `running`，均未激活或报错时才回落 `nft`、`iptables`、`none`。
- **UDP 跳跃 DNAT 边界隔离**：
  - `RenderNFTablesScript` 的 `prerouting` 规则增加 `iifname != "lo" fib daddr type local` 约束。
  - `IPTablesManager.applyNatChain` 的 `REDIRECT` 规则增加 `! -i lo -m addrtype --dst-type LOCAL` 约束。
- **VPS 重启后防火墙自有规则无侵入自愈**：
  - 新增 `Service.SyncFirewall(ctx)`（仅加载 `state.json` 并应用防火墙规则，绝不调用 `systemctl reload/restart`）。
  - 新增 Cobra 子命令 `sbaio core sync-firewall`（系统权限门禁，支持 `--json` 与简体中文人类输出）。
  - 在 `sys.ServiceSpec` 增加 `ExecStartPre []string`，在 systemd 与 OpenRC 模板中渲染非致命前置命令（`-` 前缀），并在 `Service.Init` 安装 `sing-box.service` 时挂载 `core sync-firewall`。
- **卸载 `--purge` 跨后端零残留与安全边界保护**：
  - 新增 `sys.CleanupAllManagedFirewalls(ctx, runner, rootDir)`，按各后端可用状态幂等清理自有命名空间（`table inet sing_box_aio`、带 `# sing-box-aio` 注释的 UFW 规则、`sing-box-aio.xml`、`SING_BOX_AIO_IN`/`NAT` 链），并在生产默认接线中使用。
  - `--purge` 删除自签证书文件前校验规范路径位于 `certDir` 内部，外部共享证书跳过删除并记入 `Preserved`。
  - `--purge` 补删 `cache.db`、`statePath + ".bak"`、`statePath + ".tmp"`，并仅用 `os.Remove`（严禁 `os.RemoveAll`）尝试移除变空的托管父目录；若 `/etc/sysctl.d/99-sing-box-aio-bbr.conf` 存在则保留并记入 `Preserved`。

## Non-Goals (Out of Scope)

- 严禁修改 `/etc/nftables.conf` 或任何宿主机全局防火墙配置文件。
- 严禁卸载时强制删除 `/etc/sysctl.d/99-sing-box-aio-bbr.conf` 或 `/usr/local/bin/sing-box-aio` 自身二进制。
- 严禁解析、修改或清空第三方软件的 nftables/iptables 规则。
- 不改动无关模块与 TUI 视图。
