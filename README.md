<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.svg" />
    <img alt="sing-box-aio — Linux VPS Go 单二进制 sing-box 1.14+ 多协议代理管理工具" src="docs/assets/hero-dark.svg" width="100%" />
  </picture>

  <p>
    <a href="https://github.com/awsl1414/sing-box-aio/releases"><img alt="Release" src="https://img.shields.io/github/v/release/awsl1414/sing-box-aio?style=flat-square&amp;color=22D3EE&amp;labelColor=0F172A" /></a>
    <img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&amp;labelColor=0F172A" />
    <img alt="sing-box 1.14+" src="https://img.shields.io/badge/sing--box-1.14%2B-34D399?style=flat-square&amp;labelColor=0F172A" />
    <img alt="Platform" src="https://img.shields.io/badge/Linux-amd64%20%7C%20arm64-60A5FA?style=flat-square&amp;labelColor=0F172A" />
    <a href="LICENSE"><img alt="License: GPL-3.0" src="https://img.shields.io/badge/License-GPL--3.0-FBBF24?style=flat-square&amp;labelColor=0F172A" /></a>
  </p>

  <p>
    <strong>简体中文</strong> · <a href="README.en.md">English</a>
  </p>

  <p>
    Linux VPS 上的 Go 单二进制 <code>sing-box 1.14+</code> 管理工具：一条命令完成服务端部署、多协议节点、本地订阅与终端面板运维。
  </p>
</div>

## 功能概览

### 部署与环境

- **一键安装**：单条命令下载并安装 `sbaio`（`sing-box-aio`），支持 Linux `amd64` / `arm64`；随后运行 `sbaio init` 下载并安装最新 `sing-box`
- **零配置开箱**：自动探测双栈 IP、生成自签证书，默认开启免域名主力 3 协议（VLESS-Reality / Hysteria-2 / AnyTLS）
- **多系统保活**：适配 Ubuntu / Debian / Alpine / CentOS / RHEL / Fedora，自动配置 systemd / OpenRC 开机自启
- **端口冲突保护**：部署前检测端口占用，不动宿主机既有 Nginx / OpenResty，冲突时提供实测空闲端口确认
- **最小侵入防火墙**：自动适配 nftables / UFW / firewalld / iptables，仅放行所需端口，卸载零残留
- **纯 IPv6 兼容**：自动识别纯 IPv6 主机并启用 NAT64 / DNS64

### 协议与端口

- **8 大协议共存**：5 项免域名即开即用（VLESS-Reality、Hysteria-2、AnyTLS、TUIC-v5、ShadowTLS v3 + SS2022）+ 3 项域名/CDN 协议（NaiveProxy、VMess-WS TLS、VLESS-HTTPUpgrade + ECH）
- **UDP 端口跳跃与复用**：支持 Hysteria-2 端口跳跃段与 TUIC-v5 多端口复用，自动联动防火墙与客户端
- **灵活参数调整**：随时改端口、随机换高端口、更换 Reality 伪装域名 (SNI)、配 CDN 多优选地址或重置密钥
- **零中断安全重载**：每次改动先经 `sing-box check` 静态校验再热重载，异常自动回滚不掉线

### 订阅与分流

- **自托管订阅与自适应双栈**：内置独立 HTTP/TLS 订阅服务（默认双栈监听 `:<port>`）与规则集缓存，零第三方转换；无参通用链接支持按来访设备源 IP 协议栈自动适配 IPv4 或双栈 IPv6（`auto`），同时支持 `?ipv6=auto|true|false`、`?ip_mode=auto|v4|v6|both`、`?proto=<协议列表>`、`?format=<格式>` 显式覆写，并支持 `sing-box` / `Mihomo (Clash)` / URI / 终端高清二维码
- **三档分流预设**：内置极简 / 均衡 / 精细预设，覆盖 AI 服务、流媒体（YouTube / Netflix / Disney+）、Telegram、游戏、直连与可选去广告
- **双栈与场景化策略分组**：支持 IPv4 / IPv6 独立测速、CDN 多优选展开与可选 Hysteria-2 Brutal；兼顾优质低延迟与拥塞弱网，`⚡ 自动选择` 采用紧容差低延迟切换，TCP 与 UDP/QUIC 协议并存时按需生成 `🛡️ 稳定 TCP`（抗限速/禁 UDP 稳态）与 `🚄 高速吞吐`（锁大带宽 UDP，Mihomo 末尾自动挂 `🛡️ 稳定 TCP` 兜底）
- **多出口与中转转发**：内置 WARP-WireGuard 自动注册、原生 Cloudflare Tunnel（免装 `cloudflared`），以及 SOCKS5 / HTTP / WireGuard / VLESS / Hysteria2 / AnyTLS / SS 自定义链式出口
- **远端推送与告警**：支持推送订阅到私有 GitLab 仓库（多机分分支，固定附带纯 IPv4 静态产物 `*-v4.*`）与 Telegram Bot（含证书到期预警）

### 证书与运维

- **统一证书中心**：内置 ECDSA P-256 自签，支持 ACME（HTTP-01 / DNS-01）、Cloudflare Origin CA，以及本地 / HTTPS / WebDAV / S3 多源定时同步
- **面板与 CLI 对等**：`sudo sbaio` 进入全鼠标/键盘终端面板（浅/深双主题、`Ctrl+T` 切换、`F1` 帮助），全部功能均有等价 CLI 与 `--json`
- **内置网络体检**：免 root 运行 `sbaio doctor` 检查内核 BBR / kTLS 与双栈延迟丢包
- **内核与工具维护**：支持 `sing-box` 正式版/测试版/指定版本切换、实时日志、配置导出迁移、干净卸载，以及 `sbaio self-update` 原生原子自更新（SHA-256 校验、预检与失败自动回滚）

## 安装与首次部署

```bash
curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sudo sh
sudo sbaio
```

<div align="center">
  <img src="docs/assets/install-init.gif" alt="sing-box-aio 一键安装到初始化实录：SHA-256 校验安装、443 端口冲突选择、6 阶段实时部署日志与终端扫码" width="96%" />
</div>

> 如需非特权目录安装，请运行 `curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sh -s -- --install-dir ~/.local/bin`；纯命令行部署可直接运行 `sudo sbaio init`。

## 界面预览

<div align="center">
  <img src="docs/assets/demo.gif" alt="sing-box-aio 终端面板全景演示：深色默认主题仪表盘、8 大协议与统一端口格式、证书中心、分流预设、Mihomo 真实 Emoji 与全屏二维码弹窗、对称双卡内核与工具版本更新、带现状摘要的分组动作菜单及帮助浮层" width="96%" />
</div>

<br />

<details>
<summary>查看静态截图（订阅同屏二维码 / 浅色终端主题）</summary>

<br />

| 订阅预览与居中二维码（深色默认） | 浅色终端主题（支持 `Ctrl+T` 切换） |
| :---: | :---: |
| <img src="docs/assets/tui-subscription-qr.png" alt="sing-box-aio Mihomo YAML 订阅预览（含零 MMDB DNS 与真实 Emoji）与居中二维码" width="100%" /> | <img src="docs/assets/tui-dashboard-light.png" alt="sing-box-aio 浅色终端主题仪表盘（紧凑上区、6/8 对齐协议与跳跃/复用端口）" width="100%" /> |

</details>

## 支持的协议

| 协议 | 启用条件 | 主要能力 | 兼容客户端 |
| --- | --- | --- | --- |
| VLESS-Reality-Vision | 免域名，默认开启 | 优先 443、TLS 1.3 + h2 伪装 | sing-box / Mihomo / Shadowrocket / v2rayN |
| Hysteria-2 | 免域名，默认开启 | 高丢包 QUIC、UDP 端口跳跃、可选 Brutal 与混淆 | sing-box / Mihomo / Shadowrocket / v2rayN |
| AnyTLS | 免域名，默认开启 | 抗包长特征、空闲会话复用 | sing-box / Mihomo / Shadowrocket / v2rayN |
| TUIC-v5 | 免域名，按需开启 | 低延迟 QUIC、原生 UDP 转发、多端口复用 | sing-box / Mihomo / Shadowrocket / v2rayN |
| ShadowTLS v3 + SS2022 | 免域名，按需开启 | 借壳 TLS 握手 + SS2022 抗重放 | sing-box / Mihomo / Shadowrocket |
| NaiveProxy | 需真实域名证书 | Chromium 流量拟态、H2 / H3 | sing-box / Mihomo (>= 1.19.36) / NaiveProxy 客户端 |
| VMess-WS (TLS) | 需 CDN 或 TLS 证书 | Cloudflare 等 CDN 多优选节点展开 | sing-box / Mihomo / Shadowrocket / v2rayN |
| VLESS-HTTPUpgrade + ECH | 需 TLS 证书 | HTTPUpgrade 传输、可选原生 ECH | sing-box 1.14+（Mihomo 按普通 TLS 连接） |

## 常用命令

```bash
sudo sbaio                         # 打开终端管理面板
sudo sbaio status                  # 查看内核、协议端口、证书、防火墙与订阅状态
sudo sbaio sub show --ipv6 auto --ip-mode auto
                                   # 本地渲染订阅（支持 --format sbox|mihomo|base64|qr、--ipv6 auto|true|false 与 --ip-mode auto|v4|v6|both）
sudo sbaio route client-opt set --output-ip-mode auto --client-ipv6 auto
                                   # 设置自适应双栈节点输出与客户端 IPv6 模式（均支持 auto）
sudo sbaio proto list              # 查看全部协议状态
sudo sbaio route preset set full   # 切换为精细全分组分流预设
sbaio self-update --check          # 检查管理工具自身是否有新版本（免 root）
sbaio doctor                       # 检查内核 BBR / kTLS 与双栈网络质量（免 root）
```

> **自适应双栈订阅说明**：无参订阅链接默认按设备来访源 IP 自动适配 IPv4 或双栈 IPv6，并可在 URL 上使用 `?ipv6=auto|true|false`、`?ip_mode=auto|v4|v6|both`、`?proto=<协议列表>`、`?format=<格式>` 兜底覆写。使用自动适配时注意 4 个要点：① 客户端更新订阅建议直连（已自动为订阅域名注入直连与 FakeIP 旁路，避免经旧代理出口误判协议栈）；② 若使用域名访问订阅服务，需同时配齐 A 与 AAAA 记录；③ 设备在纯 IPv4 与双栈/IPv6 网络间切换后，手动点一次「更新订阅」即可生效；④ **Clash Verge Rev 全局 IPv6 开关指引**：无公网 IPv6 设备建议在客户端设置中关闭 `IPv6`（即使忘关，纯 IPv4 订阅也已内置国内裸 IPv6 防黑洞快失败兜底，不卡微信/P2P）；双栈设备保持开启即可；`sing-box` 客户端无需手动调整。

运行 `sbaio --help` 查看完整子命令，运行 `sbaio completion <bash|zsh|fish>` 生成 Shell 补全。

## 文档与源码

- [功能清单与边界](docs/FEATURE_TREE.md) · [系统架构](docs/ARCHITECTURE.md) · [路线图](docs/ROADMAP.md) · [行为规格](openspec/specs/)

<details>
<summary>从源码编译与运行测试</summary>

```bash
go build -o bin/sing-box-aio ./cmd/sing-box-aio
go test -race ./...
make sync
make verify
```

</details>

## 致谢

本项目基于以下开源项目与规则集构建：

- 核心与规则集：[SagerNet/sing-box](https://github.com/SagerNet/sing-box)、[MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo)、[DustinWin/ruleset_geodata](https://github.com/DustinWin/ruleset_geodata)、[MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)
- Go 依赖：[spf13/cobra](https://github.com/spf13/cobra)、[Charmbracelet](https://github.com/charmbracelet)（[Bubble Tea](https://github.com/charmbracelet/bubbletea)、[Bubbles](https://github.com/charmbracelet/bubbles)、[Lip Gloss](https://github.com/charmbracelet/lipgloss)、[Huh](https://github.com/charmbracelet/huh)）、[skip2/go-qrcode](https://github.com/skip2/go-qrcode)、[yaml/go-yaml](https://github.com/yaml/go-yaml)
- 演示与工程工具：[charmbracelet/vhs](https://github.com/charmbracelet/vhs)、[dyoshikawa/rulesync](https://github.com/dyoshikawa/rulesync)、[Fission-AI/OpenSpec](https://github.com/Fission-AI/OpenSpec)

## 开源协议与免责声明

本项目采用 [GNU General Public License v3.0 (GPL-3.0)](LICENSE) 开源：允许自由使用、修改与分发，但任何修改后的衍生版本在分发时必须以相同 GPL-3.0 协议开放完整源代码，不允许修改后闭源分发。

> [!IMPORTANT]
> 本项目仅为基于 Go 与 `sing-box` 的代理配置与运维管理工具，仅用于学习、网络协议研究及合法合规的个人服务器管理。使用前请确保遵守所在地及服务器托管地的法律法规；项目按“现状（AS IS）”提供，使用者需自行承担配置变更、服务运行及合规相关风险，作者与贡献者不承担任何责任。

## 赞赏

如果你喜欢这个项目，欢迎点个 **Star**；如果想请作者喝杯咖啡，可以通过微信赞赏支持：

<div align="center">
  <img src="docs/assets/sponsor-wechat.jpg" alt="微信赞赏码" width="240" />
</div>
