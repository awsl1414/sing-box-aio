# Proposal: sys-service-and-firewall

## Why

`sing-box-aio` 已完成 M0 状态模型与 CLI 底座，但在管理真实 Linux VPS 上的 `sing-box`、`sub-server`、定时同步任务与防火墙端口/UDP 跳跃时，缺少统一的纯 Go 宿主机系统适配层。为支撑后续内核管理、证书定时拉取、规则集同步与最小侵入端口放行，需要先交付可完全离线单元测试的 `internal/sys` 适配包。

## What Changes

### 目标

- 新增 `internal/sys` 包（100% Go 标准库，零新增第三方依赖），所有外部命令执行均通过可注入 `Runner` 接口抽象。
- 实现宿主机环境探测：OS 发行版（`/etc/os-release`）、CPU 架构（`amd64`/`arm64`）、Init 系统（`systemd` / `openrc` / `unknown`）、内核版本 kTLS 能力（`>= 5.1`）、BBR 拥塞控制状态，以及可注入 `http.Client` 的双栈公网 IPv4/IPv6 探测与默认 `prefer_output_ip` 判定。
- 实现双后端守护进程与定时任务管理：`systemd`（`.service` + `.timer`，含 `RandomizedDelaySec` 抖动）与 Alpine `openrc`（`/etc/init.d/<name>` + `/etc/cron.d/sing-box-aio-<name>`），支持原子落盘、失败回滚与零残留卸载。
- 实现最小权限命名空间隔离防火墙与 UDP 多端口跳跃 DNAT：按 `nftables > ufw / firewalld + iptables/ip6tables > 纯 iptables/ip6tables` 优先级探测，提供 `BuildFirewallPlan(st *state.State)` 自动汇总启用协议、`sub-server` 监听端口、Hysteria-2 `hop_ports` 与 TUIC `extra_ports`。

### 非目标（Out of Scope）

- 不实现 `sing-box` 内核下载、`sing-box check` 调用或配置渲染（归属 `internal/core` / `internal/render`）。
- 不修改 `cmd/`、`internal/cli/`、`internal/state/`、`internal/app/`、`go.mod`、`go.sum`、`docs/` 或 `.rulesync/`。
- 不实现自动开启 BBR 或修改宿主机 sysctl / SELinux / 既有 Web 服务。
- 不执行 `make spec-archive`，归档由后续合并统一处理。
