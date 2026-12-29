# sing-box-aio 里程碑与演进路线图

> 本文档记录 `sing-box-aio` 的**阶段演进历史与后续规划（When）**。  
> 产品能力范围见 [FEATURE_TREE.md](./FEATURE_TREE.md)；系统架构与实现机制见 [ARCHITECTURE.md](./ARCHITECTURE.md)；已归档规格正文见 [openspec/specs/](../openspec/specs/) 与 [openspec/changes/archive/](../openspec/changes/archive/)。

---

## 一、基础里程碑（M0–M5，均已完成）

全部基础里程碑均已按 OpenSpec 闭环（提案 → 增量规格 → 设计 → 实现与测试 → `make verify` → 归档）交付：

| 阶段 | 状态 | 核心交付 | 对应归档规格 |
| --- | --- | --- | --- |
| **M0** | 已完成 | Go 工程脚手架、`state.json` 单一事实模型、原子读写与校验、基础 Cobra CLI 与 `--json` 框架 | `init-go-scaffold-and-state` |
| **M1** | 已完成 | `sing-box 1.14+` 内核管理、原子应用与回滚流水线、`custom_override`、主力 3 协议与 `systemd`/OpenRC + 最小权限防火墙基础 | `core-runtime-and-default-protocols`、`sys-service-and-firewall` |
| **M2** | 已完成 | 统一证书管理中心（自签 / 原生 Provider / Local / HTTP / WebDAV / S3 SigV4 / 定时同步 / 预警）、UDP 多端口跳跃与防火墙联动 | `cert-management-center`、`app-orchestration-and-apply` |
| **M3** | 已完成 | 独立 `sub-server` 订阅服务（UA 协商、`/rules/` 自托管）、Sing-box `.srs` 与 Mihomo `.mrs` 客户端渲染、URI/QR 与规则集中心 | `subscription-server-and-clients`、`routing-and-ruleset-center` |
| **M4** | 已完成 | 全量 CLI 命令树、扩展 5 协议、原生 `cloudflared`、纯 Go GitLab API v4 与 Telegram Bot 推送 | `full-cli-command-tree`、`notify-gitlab-and-telegram` |
| **M5** | 已完成 | Bubble Tea v2 一等 TUI、POSIX `scripts/install.sh` 安装引导、端到端接线修复、GitLab Raw 直链、跨架构 Actions CI 与 RC Release 流水线 | `bubbletea-v2-tui`、`release-installer`、`fix-e2e-and-review-findings`、`fix-service-cli-tui-wiring`、`gitlab-direct-links-and-release-ci`、`harden-actions-ci-and-rc-release` |

---

## 二、体验与实测深化阶段

在 M0–M5 基础闭环之上，项目围绕真实跨境链路体验与交互易用性完成了多轮深化迭代：

| 主题 | 状态 | 关键成果 | 对应归档规格 |
| --- | --- | --- | --- |
| **网络探测、NAT64 与端口接线** | 已完成 | 公网归属地探测、纯 IPv6 NAT64 / DNS64 兼容、外接 WireGuard 顶层 Endpoint、端口查重随机分配全量接线 | `complete-geo-nat64-and-wg-endpoints`、`port-allocation-and-feature-wiring` |
| **劣质网络实测优化与体检** | 已完成 | 只读网络体检 `doctor`（双栈 ICMP/TCP P90）、修复 WireGuard 1.14 peer 校验、CDN 多优选地址、双栈节点栈隔离自动测速与可选 Hy2 Brutal | `network-doctor-diagnostics`、`poor-network-optimization-and-wg-fix`、`poor-network-cli-tui-and-doctor` |
| **CLI 与 TUI 交互重构** | 已完成 | CLI 人类输出与别名统一、浅/深自适应双主题、`F1` 零丢态帮助、6 大视图动作菜单与小白引导、全局按钮左对齐与层级统一 | `cli-ux-unification`、`tui-ux-design-system`、`tui-views-beginner-ux-overhaul`、`tui-button-layout-unification` |
| **全链路权限与 `sudo` 治理** | 已完成 | `ExitPermission`（`5`）退出码、CLI 声明式权限门禁、安装脚本下载前权限预检、免 root 只读边界与中文 `sudo` 引导 | `privilege-guard-and-sudo-ux` |
| **全局鼠标与 OSC 52 剪贴板** | 已完成 | 零宽 CSI Hitbox 鼠标点击/双击/滚轮、`F2`/`ctrl+g` 划词模式切换、自研可点弹窗与 OSC 52 一键复制 | `tui-mouse-and-clipboard` |
| **显式端口冲突决策** | 已完成 | 移除初始化静默端口回退，改为前置冲突检测并交由用户显式选择建议端口、手动指定或取消 | `explicit-init-port-conflict` |
| **并行验证流水线提速** | 已完成 | 消除 `doctor` 单测外网超时阻塞，新增 `scripts/verify.mjs` 并行化 `make verify` 门禁 | `verify-pipeline-speedup` |
| **协议就绪边界与连通性修复** | 已完成 | 5 免域名 + 3 需配置协议前置检查与向导引导；修正 kTLS 默认关闭、Hysteria2 默认无混淆与 TUIC 连通性缺陷 | `protocol-readiness-and-compat` |
| **全终端满屏布局与排版重构** | 已完成 | 统一布局原语与断点体系、宽窄屏自适应分栏与严格高度预算、宽屏左侧竖排二级导航与居中二维码 | `tui-spatial-layout-overhaul`、`tui-full-viewport-adaptive-layout` |
| **客户端中文 + Emoji 分组** | 已完成 | 统一 Sing-box 与 Mihomo 客户端策略分组中文 + Emoji 命名（如 `🚀 节点选择`、`🤖 AI 服务`、`🎯 全球直连`） | `chinese-client-proxy-groups` |
| **功能展示 L1/L2/L3 分级** | 已完成 | 按 L1 高频直出 / L2 更多菜单 / L3 高危隔离重构 6 大视图信息层级，保持专业能力不减、常用路径一键直达 | `tui-feature-hierarchy-and-quick-actions` |
| **表单全鼠标交互与实时部署台** | 已完成 | 统一 `newFormGroup` 鼠标点击装饰器覆盖全仓表单；部署过程提供 6 阶段实时进度条与可滚动日志流 | `tui-form-full-mouse`、`live-deploy-progress-and-logs` |
| **Reality SNI 实测选优与全随机高端口** | 已完成 | 默认 SNI 切换为双端无代理实测通过的 `learn.microsoft.com` 并提供 `proto check-sni`；除 Reality 默认优先 443 外全面真随机高端口化 | `reality-sni-default-and-probe`、`random-init-ports` |
| **防火墙隔离边界与卸载零残留** | 已完成 | 防火墙运行态优先探测（活跃 UFW/firewalld > nft > iptables）、UDP 跳跃 `iifname != "lo" fib daddr type local` 隔离、`ExecStartPre` 重启自愈、消除 `/cache.db` 与卸载跨后端清理 | `firewall-uninstall-boundaries` |
| **自建 S3 证书与公信 CA 零钉扎** | 已完成 | 自建 S3（RustFS/MinIO/R2）默认 Path-Style、内网 `--allow-insecure` 显式持久化、`--domain` / `cert set-domain` 域名校验与公信 CA 零指纹钉扎，支持 90 天自动续期零断线 | `cert-s3-compat`、`managed-cert-sni-and-sub-polish` |
| **双核 DNS 分流架构与去兼容收敛** | 已完成 | 彻底拔除全仓历史兼容层与双轨字段；修复 `sing-box 1.14` 空 `direct` detour 崩溃、海外域名 DNS 零泄漏、`cnip` 精准直连与 Mihomo 零 MMDB DNS 架构，并完成 `sing-box 1.14` 与 `mihomo 1.19` 双核实测验收 | `remove-compat-layers`、`dual-core-dns-routing-architecture` |
| **Mihomo 原生 NaiveProxy 支持** | 已完成 | 为 Clash/Mihomo (`>= 1.19.36`) 订阅原生输出 `type: naive`（`quic` / `https` + `udp-over-tcp v2`），补齐可选真机 `mihomo -t` 校验并完成双栈端到端连通实测 | `mihomo-naive-support` |
| **原生程序自更新与去弃用收敛** | 已完成 | 实现 `sbaio self-update` + Tab 6 TUI 程序自身原子更新（SHA-256 校验、切换前自检、订阅服务联动回滚）；迁移 `go.yaml.in/yaml/v3`、清除历史兼容双轨 API 与外部出口静默剥离，规范 Share URI | `self-update`、`purge-deprecated-and-compat` |
| **双分辨率 TUI 全面响应式与一致性精修** | 已完成 | 落地长表单/帮助/窄屏页面滚动原语、精确模态框高度预算、单行非挤压通知条、日志精简与智能词边界折行、全屏 QR 弹窗与去重、深色默认主题、运行态动态菜单过滤及 CLI/TUI 跳跃与复用端口唯一真相源格式统一 | `tui-responsive-scroll-and-modals`、`tui-logs-sub-qr-and-wrap`、`tui-polish-theme-and-consistency` |
| **二级页面上下文自包含与分组演进** | 已完成 | 补齐全仓二级表单/菜单/确认框现状摘要条、Tab 6 对称双卡先检后升更新流与同屏单点提示去重；双核策略分组正名为 `🎯 国内直连`、新增独立 `🐟 漏网之鱼` 兜底组并按需生成 `🛑 广告拦截` | `tui-context-and-upgrade-ux`、`client-proxy-groups-v2` |
| **双端协议 UoT v2、DNS 零泄漏与 TUN 私网排除** | 已完成 | `sing-box` `NaiveProxy` 与双端 `ShadowTLS v3 + SS2022` 补齐 UDP over TCP v2；`sing-box` DNS 消除海外域名 `HTTPS`/`SOA` 等非 `A`/`AAAA` 泄漏与投毒并对称纳入 `full` 预设国内子集；`tun-in` 排除安全私网与组网网段避开 TUN/FakeIP 冲突；精简 ECH 冗余 `query_server_name` | `b44-client-protocol-dns-tun-fixes` |
| **全仓架构深度治理与按设备 IPv6 订阅** | 已完成 | 订阅支持按设备 `?ipv6=false|true` 覆写、修复 Mihomo `fake-ip-range` (`198.18.0.1/16`) 与补齐零 MMDB `sniffer`、`sing-box` 纯 IPv4 阻断 `AAAA` 及 `eval-local` 私网直连；根治全仓 16 项 P0 与 50+ 项 P1/P2（`buildMatchRule` OR 语义、WARP `:0` 端口、Hy2 上下行方向、CDN 零源站钉扎、状态 `flock` 与递归脱敏、防火墙/Alpine BusyBox 定时任务、`subserver` 与 `selfupdate` 原子安全、TUI 实时 `*Model` 回调/读写锁/纯 `View()` 重写、CLI 流式 `core logs -f` 与 `sbaio` 补全、OpenSpec 与文档全量同步） | 全仓深度审计整改（`v0.3.0`） |
| **自适应 IPv4/IPv6 订阅与全 6 页 TUI 深度优化** | 已完成 | `state.json` 升级三态 `client_ipv6` 与四态 `output_ip_mode`（默认 `auto`）及双栈 `:<port>` 默认监听；`sub-server` 移除历史参数别名、补齐源 IP 协议栈识别/全格式缓存约束/诊断响应头与 Mihomo YAML 顶部注释；GitLab 固定补齐 `*-v4.*` 静态产物；`Service.Status()` 接入 `nftables` `policy drop` 短超时告警；CLI 升级 `--ipv6`/`--ip-mode`；TUI 落地跨页持久告警原语、全 6 页交互优化（Tab 2 端口冲突恢复菜单、Tab 4 动态合法出口、Tab 5 `v` 键四档模式五处联动、Tab 6 `pin` 升级自动重启回滚）及全页面零跳变防抖打磨（等尺寸锁版本 QR、底栏通知槽、120 列侧栏稳定分栏、等宽按钮与定高弹窗/帮助） | 自适应订阅与全 6 页 TUI 深度优化（`v0.4.0`） |
| **双核场景策略分组与 Mihomo IPv6 防黑洞兜底** | 已完成 | 双核客户端 `⚡ 自动选择*` 统一收紧至 `tolerance: 50` / `3m` 实测低延迟切换，TCP 与 UDP/QUIC 并存时按需生成 `🛡️ 稳定 TCP`（抗限速/禁 UDP 稳态）与 `🚄 高速吞吐`（Mihomo `fallback` 末尾挂 `🛡️ 稳定 TCP` 自动兜底，sing-box `urltest` `tolerance: 500`）；纯 IPv4 Mihomo 在 `RULE-SET,cnip` 前自动注入国内裸 IPv6 快失败防黑洞规则，免疫 Clash Verge Rev 全局 `IPv6` 开关强行覆写，并同步补齐订阅注释、TUI `F1`/表单、CLI 与文档指引 | 场景化策略分组与客户端防黑洞（`v0.4.1`） |

---

## 三、后续演进方向

保持务实克制，优先围绕真实部署稳定性与用户反馈推进：

1. **正式版持续演进（`v0.1.0` → `v0.1.1` → `v0.2.0` → `v0.2.1` → `v0.2.2` → `v0.3.0` → `v0.4.0` → `v0.4.1`）**：通过 GitHub Actions Release 流水线持续交付 `linux/amd64` 与 `linux/arm64` 静态二进制、SHA-256 校验和与一键安装脚本，并支持 `sbaio self-update` 原生自更新。
2. **多发行版实机回归矩阵**：在 Debian / Ubuntu / RHEL 系 / Alpine（`amd64` 与 `arm64`）实机上持续回归安装、防火墙隔离、服务热重载与证书同步闭环。
3. **真实链路反馈驱动调优**：基于跨境实测与 `doctor` 反馈持续优化客户端分流预设、弱网参数引导与故障排障文案。
4. **按需扩展进阶能力**：如确有需求，再以独立 OpenSpec 提案评估 `Snell`、`Tailscale Exit Node`、`Hysteria2 Realm`、`MASQUE` 等进阶协议或特性。
