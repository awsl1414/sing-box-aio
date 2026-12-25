# sing-box-aio

面向**「海外 VPS 建梯 + 国内日常使用」**场景的 **Go 单二进制** `sing-box`（`>= 1.14`，前瞻兼容 `1.15`）全功能管理套件，集多协议共存、全本地化订阅分发与双端分流于一体。

## 核心亮点

- **零弃用现代规范**：基于 `sing-box >= 1.14` 原生语法生成全部配置，每次变更先经 `sing-box check` 静态校验再原子替换生效，失败自动回滚。
- **开箱即用与透明可控**：默认启用免域名主力 3 协议（VLESS-Reality / Hysteria2 / AnyTLS）；初始化前置检测端口冲突并交由用户显式决策，拒绝静默改配。
- **协议就绪分级**：覆盖 8 大入站协议（5 项免域名即开即用 + 3 项需显式配置证书/CDN），提供启用前置检查与兼容性说明。
- **全本地化中文订阅**：内置独立 HTTP/TLS 订阅服务与规则集自托管，统一输出中文 + Emoji 分组（如 `🚀 节点选择`、`🤖 AI 服务`、`🎯 全球直连`），支持 Sing-box / Mihomo / 通用 URI / 二维码。
- **实测弱网优化**：内置只读网络体检（`doctor`）、双栈节点与栈隔离自动测速、CDN 多优选地址、可选 Hysteria2 Brutal 与无环链式外部出口。
- **CLI / TUI 双一等公民**：命令行与现代终端界面功能 100% 对等，支持浅/深双主题、全局鼠标交互、OSC 52 复制、`F1` 零丢态帮助与非 root 友好 `sudo` 引导。

## 快速开始

### 一键安装（Linux `amd64` / `arm64`）

```bash
curl -fsSL https://raw.githubusercontent.com/awsl1414/sing-box-aio/main/scripts/install.sh | sudo sh
```

安装完成后自动注册 `/usr/local/bin/sing-box-aio` 及快捷命令 `sbaio`。如需非特权目录安装，可追加 `-- --install-dir ~/.local/bin`。

### 启动交互面板与初始化

```bash
sudo sbaio              # TTY 下启动交互式 TUI 管理面板与向导
sudo sbaio init         # 也可直接通过命令行完成初始化
```

### 高频 CLI 命令

```bash
sbaio doctor            # 只读网络能力与双栈 ICMP/TCP P90 体检（免 root）
sudo sbaio status       # 查看内核、协议端口、证书、防火墙与订阅总览
sudo sbaio proto list   # 查看 8 大协议运行状态与就绪检查
sudo sbaio route preset set full   # 切换为精细全分组分流预设
sudo sbaio sub show     # 查看本地渲染的订阅链接与接入信息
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
