# Design: sys-service-and-firewall

## 技术决策与权衡

1. **纯 Go 标准库 + 可注入 `Runner`**：
   - `runner.go` 定义 `Runner` 接口（`Run`、`RunWithStdin`、`LookPath`）和默认 `ExecRunner`，所有对 `systemctl`、`journalctl`、`rc-service`、`rc-update`、`nft`、`iptables`、`ip6tables`、`ufw`、`firewall-cmd` 的调用均经 `Runner` 转发，保证 macOS/Linux 上 100% 离线单测。
2. **原子落盘与失败回滚**：
   - 单元文件、OpenRC 脚本、`/etc/cron.d/` 文件与 firewalld service XML 均通过 `atomicWriteFile`（同目录临时文件 + `Chmod` + `Sync` + `Close` + `os.Rename`）写入。
   - `Install` / `SetSchedule` 在落盘前记录原文件内容快照；若后续 `daemon-reload` / `enable` / `rc-update` 失败，自动恢复原文件或删除新文件，保持宿主机状态一致。
3. **环境探测与容错**：
   - `ProbeHost` 优先读取 `<RootDir>/proc/1/comm`、`<RootDir>/run/systemd/system`、`<RootDir>/run/openrc` 判断 Init 系统，再回退 `LookPath`，避免在离线测试或容器中误判。
   - 内核版本通过正则/分段解析提取主次版本，`>= 5.1` 判定支持 kTLS；双栈公网 IPv4/IPv6 通过多源并发 HTTP GET 探测并严格校验地址族（拒绝错误地址族与 HTML 响应）。
4. **命名空间隔离防火墙**：
   - 探测优先级：`nft` > `ufw` / `firewall-cmd`（端口放行）+ `iptables`/`ip6tables`（UDP DNAT 兜底）> 纯 `iptables`/`ip6tables`。
   - `nftables` 在同一 `nft -f -` 事务内执行 `add table inet sing_box_aio`、`delete table inet sing_box_aio` 并重建 `input` / `prerouting` 链：既解决首次表不存在的报错，又保证原子切换且绝不包含 `flush ruleset`。
   - `iptables`/`ip6tables` 仅操作自定义链 `SING_BOX_AIO_IN`（filter）与 `SING_BOX_AIO_NAT`（nat `PREROUTING`），先 `-C` 判重再 `-I 1` 插跳转；`Cleanup` 循环摘除跳转后仅 flush/delete 自有链。
   - `ufw` 放行规则携带 `comment sing-box-aio` 标记，卸载时仅逆序删除带该标记的规则编号。
   - `firewalld` 使用独立服务定义文件 `<root>/etc/firewalld/services/sing-box-aio.xml` 挂载 `--service=sing-box-aio`，实现跨进程幂等更新与零残留清理。
5. **从 `state.State` 构建端口计划**：
   - `BuildFirewallPlan(st *state.State) FirewallPlan` 汇总已启用协议端口（含 `naive.quic` 的 UDP 端口）、`subscription.server` 非回环监听端口、Hysteria-2 `hop_ports` 与 TUIC `extra_ports`，过滤非法端口，自动为每个 UDP 跳跃规则补充对应 UDP 入站放行，并排序合并区间。
