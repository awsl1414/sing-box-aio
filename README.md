<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.svg" />
    <img alt="sing-box-aio — Go 单二进制多协议代理与分流管理套件" src="docs/assets/hero-dark.svg" width="100%" />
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
    面向 <strong>Linux VPS 多协议代理部署与复杂网络分流</strong>场景的 <strong>Go 单二进制</strong> <code>sing-box 1.14+</code> 管理套件，<br />
    集成 VLESS-Reality / Hysteria2 / AnyTLS / TUIC-v5 / NaiveProxy 多协议共存、自托管 Mihomo / sing-box 订阅与双端分流。
  </p>
</div>

---

## 一键安装到开箱可用

```bash
curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sudo sh
sudo sbaio
```

<div align="center">
  <img src="docs/assets/install-init.gif" alt="从一键安装到极速初始化：自动校验安装、端口冲突透明提示、实时多步部署与同屏扫码交付" width="96%" />
  <br />
  <sub>真机实录（Ubuntu Linux x86_64）：一键脚本 SHA-256 校验安装 → 443 端口占用透明提示（不静默改配、不停宿主机服务）→ 实时多步部署 → 部署成功同屏扫码</sub>
</div>

> 安装脚本自动识别 Linux `amd64` / `arm64`，注册 `/usr/local/bin/sing-box-aio` 及快捷命令 `sbaio`；如需非特权目录安装，可追加 `-- --install-dir ~/.local/bin`。也支持通过 `sudo sbaio init` 直接以命令行完成初始化。

---

## 核心亮点

- **零弃用现代规范**：基于 `sing-box >= 1.14` 原生语法生成全部配置，每次变更先经 `sing-box check` 静态校验再原子替换生效，失败自动回滚。
- **开箱即用与透明可控**：默认启用免域名主力 3 协议（VLESS-Reality / Hysteria-2 / AnyTLS）；初始化前置检测端口冲突并交由用户显式决策，拒绝静默改配。
- **协议就绪分级**：覆盖 8 大入站协议（5 项免域名即开即用 + 3 项需显式配置证书/CDN），提供启用前置检查与兼容性说明。
- **全本地化订阅与分流**：内置独立 HTTP/TLS 订阅服务与规则集自托管，零第三方转换，原生输出三档分流策略组（如 `🚀 节点选择`、`🤖 AI 服务`、`🎯 全球直连`），支持 Sing-box / Mihomo / 通用 URI / 二维码。
- **实测弱网优化**：内置只读网络体检（`doctor`）、双栈节点与栈隔离自动测速、CDN 多优选地址、可选 Hysteria-2 Brutal 与无环链式外部出口。
- **CLI / TUI 双一等公民**：命令行与现代终端界面功能 100% 对等，支持浅/深双主题、全局鼠标交互、OSC 52 复制、`F1` 零丢态帮助与非 root 友好 `sudo` 引导。

### 支持协议与客户端一览

| 入站协议 | 就绪分级 | 典型特性 | 主流客户端支持 |
| --- | --- | --- | --- |
| **VLESS-Reality-Vision** | 免域名 · 默认启用 | 优先 443 端口、TLS 1.3 + h2 借壳伪装、零证书维护 | sing-box / Mihomo / Shadowrocket / v2rayN |
| **Hysteria-2** | 免域名 · 默认启用 | 抗高丢包 QUIC、UDP 多端口跳跃、可选 Brutal 与混淆 | sing-box / Mihomo / Shadowrocket / v2rayN |
| **AnyTLS** | 免域名 · 默认启用 | 抗 TLS-in-TLS 包长特征、空闲会话复用、轻量直连 | sing-box / Mihomo / Shadowrocket / v2rayN |
| **TUIC-v5** | 免域名 · 一键启用 | 低延迟 QUIC、原生 UDP 转发、额外多端口复用 | sing-box / Mihomo / Shadowrocket / v2rayN |
| **ShadowTLS v3 + SS2022** | 免域名 · 一键启用 | 借壳 TLS 握手 + Shadowsocks 2022 抗重放 | sing-box / Mihomo / Shadowrocket |
| **NaiveProxy** | 需真实域名证书 | Chromium 级流量拟态、支持 H2/H3 | sing-box / NaiveProxy 客户端 |
| **VMess-WS (TLS)** | 需 CDN 或 TLS 证书 | 适配 Cloudflare 等 CDN 优选回源与多节点展开 | sing-box / Mihomo / Shadowrocket / v2rayN |
| **VLESS-HTTPUpgrade + ECH** | 需 TLS 证书 | 轻量 HTTPUpgrade 传输、可选原生 ECH 加密 SNI | sing-box 1.14+（Mihomo 兼容普通 TLS） |

> 除入站协议外，还内置 **Cloudflare Tunnel（原生 `cloudflared` 入站）**、**WARP-WireGuard 出口**、泛化链式外部出口与 ACME / Cloudflare Origin CA / 本地 / HTTPS / WebDAV / S3 多源证书中心。

---

## 交互面板预览

<div align="center">
  <img src="docs/assets/demo.gif" alt="sing-box-aio TUI 面板漫游：仪表盘、8 大协议、证书中心、分流策略、同屏订阅二维码与 F1 上下文帮助" width="96%" />
  <br />
  <sub>全功能 TUI 漫游：6 大视图即时切换 · 8 大协议就绪分级与端口跳跃 · 三档分流预设 · 同屏二维码与 Sing-box / Mihomo 配置预览 · F1 零丢态帮助</sub>
</div>

<br />

<details>
<summary><strong>展开查看高清静态细节（同屏订阅二维码 · 浅色终端主题适配）</strong></summary>

<br />

| 全本地化订阅与同屏二维码（深色主视觉） | 自适应浅色终端主题（`Ctrl+T` 随时切换） |
| :---: | :---: |
| <img src="docs/assets/tui-subscription-qr.png" alt="全本地化订阅预览与居中二维码" width="100%" /> | <img src="docs/assets/tui-dashboard-light.png" alt="自适应浅色终端主题仪表盘" width="100%" /> |

</details>

---

## 高频 CLI 命令

```bash
sbaio doctor                       # 只读网络能力与双栈 ICMP/TCP P90 体检（免 root）
sudo sbaio status                  # 查看内核、协议端口、证书、防火墙与订阅总览
sudo sbaio proto list              # 查看 8 大协议运行状态与就绪检查
sudo sbaio route preset set full   # 切换为精细全分组分流预设
sudo sbaio sub show                # 查看本地渲染的订阅链接与接入信息
```

> 所有业务子命令均支持 `--json` 机器可读输出与 `--yes` 非交互确认，可运行 `sbaio --help` 或 `sbaio completion <bash|zsh|fish>` 获取完整用法。

## 文档导航

| 文档 | 职责 |
| --- | --- |
| [docs/FEATURE_TREE.md](docs/FEATURE_TREE.md) | 产品功能树、协议就绪分级、客户端分组规范与范围边界 |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | 系统分层架构、目录结构、`state.json` 模型、CLI/TUI 契约与子系统设计 |
| [docs/ROADMAP.md](docs/ROADMAP.md) | 已完成里程碑、体验深化阶段与后续演进路线图 |
| [openspec/specs/](openspec/specs/) | 已交付并归档的系统级行为规格（Living Specs） |

## 本地开发与验证

本项目采用 `rulesync` 管理多 Agent 配置、OpenSpec 2.x 管理规格迭代，只修改 `.rulesync/` 与 `rulesync.jsonc`（禁止手改生成目录）。

```bash
make sync               # 同步多 Agent 生成目录并刷新 OpenSpec 技能
make verify             # 并行一站式校验（rulesync + openspec + go vet/test）
go test -race ./...     # 运行带竞态检测的 Go 单元测试
```

> 运行 `make help` 查看全部常用工程命令。

## 致谢

`sing-box-aio` 的构建离不开以下优秀的开源项目与社区贡献，在此一并致以诚挚感谢：

- **核心引擎与规则集生态**
  - [SagerNet/sing-box](https://github.com/SagerNet/sing-box) — 强大的新一代通用代理平台核心
  - [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — Mihomo / Clash.Meta 客户端规则与配置生态
  - [DustinWin/ruleset_geodata](https://github.com/DustinWin/ruleset_geodata) — 默认精选 `.srs` / `.mrs` 分流规则集
  - [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) — 内置细粒度 `.srs` / `.mrs` 分流规则集
- **Go 依赖与终端交互组件**
  - [spf13/cobra](https://github.com/spf13/cobra) — CLI 命令行框架与 Shell 自动补全
  - [Charmbracelet](https://github.com/charmbracelet)（[Bubble Tea](https://github.com/charmbracelet/bubbletea)、[Bubbles](https://github.com/charmbracelet/bubbles)、[Lip Gloss](https://github.com/charmbracelet/lipgloss)、[Huh](https://github.com/charmbracelet/huh)）— 现代终端 TUI 架构、样式与交互表单组件
  - [skip2/go-qrcode](https://github.com/skip2/go-qrcode) — 纯 Go 终端二维码生成库
  - [go-yaml/yaml](https://github.com/go-yaml/yaml) — YAML 配置解析与序列化库
- **工程与文档工具**
  - [charmbracelet/vhs](https://github.com/charmbracelet/vhs) — 终端演示录屏与截图渲染
  - [dyoshikawa/rulesync](https://github.com/dyoshikawa/rulesync) 与 [Fission-AI/OpenSpec](https://github.com/Fission-AI/OpenSpec) — 多 Agent 配置同步与 Spec 驱动研发流程

## 开源协议

本项目基于 [GNU General Public License v3.0 (GPL-3.0)](LICENSE) 开源发布：允许自由使用、修改与分发，但任何修改后的衍生版本在分发时必须以相同 GPL-3.0 协议开放完整源代码，禁止修改后闭源分发。

## 免责声明

> [!IMPORTANT]
> - 本项目（`sing-box-aio`）仅为基于 Go 与 `sing-box` 的开源网络代理配置与运维管理工具，仅用于学习、网络协议研究与合法合规的个人服务器管理场景。
> - 使用者在部署、配置或使用本项目时，须严格遵守所在国家或地区以及服务器托管地的相关法律法规；严禁将本项目用于任何违法违规用途。
> - 本项目按“现状（AS IS）”提供，不作任何明示或暗示的担保。因使用、误配置或二次修改本项目而产生的一切直接或间接风险、服务中断及法律责任，均由使用者自行承担，项目作者与贡献者不承担任何责任。

## 支持与赞赏

如果你喜欢这个项目，欢迎点个 **Star** 鼓励一下；若愿意请作者喝杯咖啡，也可以通过下方微信赞赏支持项目持续维护：

<div align="center">
  <img src="docs/assets/sponsor-wechat.jpg" alt="微信赞赏码 — 支持 sing-box-aio 开源项目持续维护" width="260" />
  <br />
  <sub>微信扫码赞赏，感谢支持开源项目</sub>
</div>
