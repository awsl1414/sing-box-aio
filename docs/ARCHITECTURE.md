# sing-box-aio 系统架构、模块分层与状态模型

> 本文档定义 `sing-box-aio` 的**系统架构、目录职责、状态模型、接口契约与子系统设计（How）**。  
> 产品能力边界见 [FEATURE_TREE.md](./FEATURE_TREE.md)；阶段演进与路线图见 [ROADMAP.md](./ROADMAP.md)；`sing-box` 逐字段零弃用硬约束以 [.rulesync/rules/singbox-schema.md](../.rulesync/rules/singbox-schema.md) 为单一约束源。

---

## 一、系统总体架构

### 1.1 分层架构图

```mermaid
flowchart TB
  subgraph Entry["交互与入口层 (cmd/) — CLI / TUI 双一等公民"]
    CLI["Cobra CLI (无交互 / --json / completion)"]
    TUI["Bubble Tea v2 TUI (6 大视图 / 布局与鼠标引擎)"]
    SUB["sub-server 守护进程 (订阅分发 + /rules/ 托管)"]
  end

  subgraph App["编排与状态层 (internal/service & internal/state)"]
    STATE["State Manager (单一事实源 state.json)"]
    TX["Atomic Apply Pipeline (渲染 -> check -> 原子替换 -> reload -> 回滚)"]
    REG["Protocol Registry & Readiness Engine (8 协议与前置边界)"]
  end

  subgraph Render["配置与订阅渲染层 (internal/render)"]
    SRV["Sing-box 1.14+ 服务端渲染器 (合并 custom_override)"]
    CSB["Sing-box 客户端渲染器 (.srs)"]
    CMI["Mihomo YAML 渲染器 (.mrs)"]
    CURI["URI / Base64 / 居中终端 QR 渲染器"]
  end

  subgraph Infra["基础设施与系统适配层 (internal/)"]
    CORE["core: sing-box 内核管理与 Control API"]
    INIT["sys: systemd / OpenRC 守护、定时任务与网络体检"]
    FW["sys: 最小权限防火墙 & UDP NAT 跳跃"]
    CERT["cert: 统一证书中心 (自签/Provider/Local/HTTP/WebDAV/S3 SigV4)"]
    ROUTE["routing: 规则集缓存同步、WARP、无环外部出口与双端规则"]
    EXT["notify: 纯 Go GitLab API v4 与 Telegram Bot"]
  end

  CLI --> STATE
  TUI --> STATE
  SUB --> CMI
  SUB --> CSB
  SUB --> CURI
  STATE --> TX
  REG --> SRV
  REG --> CSB
  REG --> CMI
  REG --> CURI
  TX --> SRV
  TX --> CORE
  TX --> INIT
  TX --> FW
  STATE --> CERT
  STATE --> ROUTE
  STATE --> EXT
```

### 1.2 核心技术栈与依赖边界

- **主语言与模块**：Go `1.26.0`（module `github.com/awsl1414/sing-box-aio`），交叉编译静态单二进制（`linux/amd64`、`linux/arm64`），主命令 `sing-box-aio`、安装软链与别名 `sbaio`。
- **最小依赖原则**：优先使用 Go 标准库（`net/http`、`crypto/ecdsa`、`crypto/ecdh`、`crypto/x509`、`crypto/hmac`、`encoding/json`、`os/exec`）；仅引入以下精简成熟依赖：
  - CLI：`github.com/spf13/cobra`
  - TUI：`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`（严禁引入旧版 v1 `github.com/charmbracelet/*`）
  - YAML（Mihomo 渲染）：`go.yaml.in/yaml/v3`
  - 终端二维码：`github.com/skip2/go-qrcode`
- **非 Go 代码边界**：仅保留极简 POSIX 安装引导脚本 `scripts/install.sh`（及测试 `scripts/install_test.sh`）与工程验证编排脚本 `scripts/verify.mjs`；所有业务与宿主机管理逻辑 100% 由 Go 实现。

---

## 二、仓库目录结构

```text
sing-box-aio/
├── docs/                                # 项目活文档（各自单一职责）
│   ├── FEATURE_TREE.md                  # What：产品功能树与范围边界
│   ├── ARCHITECTURE.md                  # How：本文档
│   └── ROADMAP.md                       # When：里程碑与演进路线图
├── .rulesync/                           # Agent 单一配置源（禁止手改生成目录）
├── rulesync.jsonc / rulesync.lock       # 多 Agent 同步配置与在线技能锁
├── openspec/                            # OpenSpec 2.x 规格（specs/）与归档（changes/archive/）
├── .github/workflows/
│   ├── ci.yml                           # actionlint、gofmt、make verify、-race、live sing-box check、交叉编译
│   └── release.yml                      # v* 标签触发的多架构构建、安装冒烟与 GitHub Release 发布
├── cmd/
│   └── sing-box-aio/main.go             # 二进制入口（薄壳：注入版本信息并调用 CLI）
├── internal/
│   ├── app/                             # 统一系统路径与权限常量（paths.go）、错误模型、稳定退出码与 JSON 输出信封
│   ├── state/                           # state.json 模型、默认值、原子读写、校验与脱敏
│   ├── protocol/                        # 8 协议注册表、参数校验与就绪度引擎（readiness.go）
│   ├── render/                          # 服务端 config.json（含 override）与客户端多格式渲染
│   ├── subserver/                       # 独立 HTTP/TLS 订阅服务、UA 协商与 /rules/ 自托管
│   ├── core/                            # sing-box 下载、校验、check 执行与 Control API 客户端
│   ├── selfupdate/                      # sing-box-aio 原生自更新（检查、SHA-256、自检、原子替换与回滚）
│   ├── cert/                            # 统一证书中心（自签/Provider/Local/HTTP/WebDAV/S3 SigV4）
│   ├── routing/                         # 规则集源/缓存同步（.srs/.mrs）、双端规则、WARP 与外部出口
│   ├── sys/                             # 环境探测、systemd/OpenRC/timer/cron、防火墙、NAT 与 doctor 引擎
│   ├── notify/                          # 纯 Go GitLab REST API v4、Telegram Bot、告警与脱敏
│   ├── service/                         # 共享业务编排层（原子 Apply、端口检测、体检、卸载、订阅桥接）
│   ├── cli/                             # Cobra 一等 CLI 子命令树与声明式权限门禁（privilege.go）
│   └── tui/                             # Bubble Tea v2 一等 TUI（layout/mouse/modals/theme/help/6 视图）
├── scripts/
│   ├── install.sh                       # 极简 POSIX 安装引导脚本（含下载前权限预检）
│   ├── install_test.sh                  # 安装脚本自动化测试
│   └── verify.mjs                       # 并行一站式校验编排脚本
├── Makefile / package.json / pnpm-lock.yaml
├── go.mod / go.sum
├── .gitignore / .worktreeinclude
└── README.md                            # 门面总览与快速开始
```

---

## 三、核心数据模型与原子生效机制

### 3.1 单一事实来源：`state.json`

默认路径 `/etc/sing-box-aio/state.json`（由 `internal/app/paths.go` 集中定义全部系统路径与权限常量：目录 `/etc/sing-box-aio` 权限 `0755`，`state.json` 与旁路 `flock` 锁文件 `state.json.lock` 权限 `0600`）。所有运行态配置与订阅均由 `state.json` 单向渲染，禁止反向解析或文本拼接修改运行配置。

```jsonc
{
  "schema_version": 1,
  "server": {
    "ipv4": "1.2.3.4",
    "ipv6": "",
    "output_ip_mode": "auto",           // 必填：auto | v4 | v6 | both（默认 auto 自适应，双栈可独立输出）
    "client_ipv6": "auto",              // 三态字符串：auto | true | false（默认 auto，空值归一化为 auto）
    "hostname_tag": "sg-vps-01",
    "ktls_enabled": false,              // 默认关闭；按需开启 Linux TLS 1.3 kernel_tx/rx
    "geo_country": "",
    "geo_region": "",
    "geo_asn": "",
    "geo_org": "",
    "nat64_enabled": false,
    "nat64_dns": ""
  },
  "core": {
    "version": "1.14.11",
    "binary_path": "/usr/local/bin/sing-box",
    "config_path": "/etc/sing-box/config.json",
    "api": {
      "enabled": true,
      "listen": "127.0.0.1:9090",
      "secret": "<random-token>",
      "dashboard_enabled": false
    }
  },
  "certificates": {
    "self_signed": {
      "cert_path": "/etc/sing-box-aio/certs/self.pem",
      "key_path": "/etc/sing-box-aio/certs/self.key",
      "sha256": "<leaf-hex-sha256>",    // ECDSA P-256 叶子证书指纹
      "pubkey_sha256": "<spki-base64>", // SPKI DER SHA-256 Base64（sing-box 1.14+ 钉扎）
      "sni": "www.bing.com"
    },
    "providers": [],                    // 映射顶层 certificate_providers（acme / cloudflare_origin_ca）
    "managed": [],                      // local | http | webdav | s3（凭据仅存 0600 state.json）
    "sync_schedule": { "enabled": true, "interval": "12h", "warn_before_days": 14 }
  },
  "protocols": {
    "vless_reality":         { "enabled": true,  "port": 443,   "uuid": "...", "sni": "learn.microsoft.com", "private_key": "...", "public_key": "...", "short_id": "...", "ip_mode": "" },
    "hysteria2":             { "enabled": true,  "port": "<random 10000..60000>", "password": "...", "cert_ref": "self_signed", "obfs": { "type": "", "password": "...", "min_packet_size": 0, "max_packet_size": 0 }, "hop_ports": ["<random start:end>"], "hop_interval_max": "60s", "bbr_profile": "standard", "up_mbps": 0, "down_mbps": 0, "ip_mode": "" },
    "anytls":                { "enabled": true,  "port": "<random 10000..60000>", "password": "...", "cert_ref": "self_signed", "ip_mode": "" },
    "tuic_v5":               { "enabled": false, "port": "<random 10000..60000>", "uuid": "...", "password": "...", "cert_ref": "self_signed", "extra_ports": [], "ip_mode": "" },
    "vmess_ws":              { "enabled": false, "port": "<random CF HTTP>",      "uuid": "...", "path": "/ws", "tls": false, "cert_ref": "", "cdn_host": "", "cdn_addresses": [] },
    "naive":                 { "enabled": false, "port": "<random 10000..60000>", "username": "...", "password": "...", "cert_ref": "", "quic": true },
    "shadowtls_ss2022":      { "enabled": false, "port": "<random 10000..60000>", "sni": "www.microsoft.com", "stls_password": "...", "ss_method": "2022-blake3-aes-128-gcm", "ss_password": "...", "ip_mode": "" },
    "vless_httpupgrade_ech": { "enabled": false, "port": "<random CF HTTPS>",     "uuid": "...", "path": "/hu", "cert_ref": "", "ech_enabled": false, "ech_key": "", "ech_config": "", "cdn_host": "", "cdn_addresses": [] }
  },
  "tunnel": {
    "cloudflared": {
      "enabled": false,
      "token": "",
      "domain": "",
      "protocol": "auto",
      "post_quantum": true,
      "cdn_addresses": ["cloudflare-ech.com"]
    }
  },
  "routing": {
    "ip_strategy": "prefer_ipv4",
    "ruleset": {
      "provider": "dustinwin",          // dustinwin | metacubex | custom
      "mirror": "github",               // github | jsdelivr | self-hosted | custom_url
      "custom_mirror_prefix": "",
      "custom_templates": { "srs": "", "mrs": "" },
      "cache_dir": "/var/lib/sing-box-aio/rulesets",
      "schedule": { "enabled": true, "interval": "24h" }
    },
    "client_profile": { "preset": "balanced", "block_ads": false, "final_policy": "proxy" },
    "warp": { "enabled": false, "private_key": "", "local_v4": "", "local_v6": "", "reserved": [0, 0, 0], "endpoint": "162.159.192.1:2408" },
    "external_outbounds": [],           // socks/http/vless/hysteria2/anytls/shadowsocks + wireguard（渲染至 endpoints）
    "server_rules": [],
    "custom_rules": []                  // scope: server | client | both
  },
  "subscription": {
    "server": { "enabled": true, "listen": ":<random 10000..60000>", "token": "<32-byte-hex>", "tls_mode": "none", "cert_ref": "", "public_url": "" },
    "gitlab":   { "enabled": false, "base_url": "https://gitlab.com", "project_id": "", "branch": "main", "token": "" },
    "telegram": { "enabled": false, "bot_token": "", "chat_id": "" }
  },
  "custom_override": {}                 // 按块合并高级自定义配置片段
}
```

> 说明：默认初始化状态下 `hysteria2.obfs.type` 为 `""`（无混淆，兼容全部客户端），`server.ktls_enabled` 为 `false`，`vless_httpupgrade_ech.ech_enabled` 为 `false`。

### 3.2 原子应用流水线与显式端口治理

1. **初始化端口预检（真随机高端口 + 无静默回退）**：`VLESS-Reality` 默认优先 `443`；其余直连协议、`Hysteria2` UDP 跳跃区间（宽度 `5000..10000`）、CDN 回源默认端口与内置订阅服务均通过 `crypto/rand` 分配互不冲突的随机端口（`10000..60000` 避开常见保留端口，或 Cloudflare 兼容回源端口池）。`service.CheckInitPorts` 与 `Service.Init` 实时探测未显式指定的随机默认端口并自动避让已被占用端口；一旦 `443` 或任何用户显式指定端口发生宿主机占用（`host_in_use`）或内部冲突（`internal_conflict`），立即返回 `InitPortConflictError`（携带 `crypto/rand` 真随机空闲 `suggested_port`），交由 CLI/TUI 提示用户显式决策。
2. **渲染与合并**：由 `state.json` 渲染符合 `sing-box >= 1.14` 规范的配置并合并 `custom_override`。
3. **静态预检**：写入临时文件并执行 `sing-box check -c ...`；失败即中止，不修改线上配置与 `state.json`。
4. **原子替换与回滚**：备份旧配置 → 原子重命名替换运行配置并落盘 `state.json` → 同步防火墙规则 → 优先 Control API 热重载（失败回退服务 reload/restart）并探活；异常时自动回滚旧配置。
5. **下游联动**：刷新 `sub-server` 内存快照，按需触发 GitLab / Telegram 通知。

---

## 四、CLI 与 TUI 交互契约、退出码与权限门禁

### 4.1 双一等公民契约

- 全部业务逻辑与状态事务沉淀在 `internal/service/` 及底层领域包中；TUI 仅做展示、交互与调用 `Service`。
- CLI 全局持久 flag：`--state`、`--json`（统一 JSON 信封）、`--yes/-y`（跳过交互确认）；TTY 下无参运行进入 Bubble Tea v2 TUI，非 TTY 下输出帮助并退出。

### 4.2 稳定退出码契约（`internal/app/errors.go`）

| 退出码 | 常量 | 含义 |
| --- | --- | --- |
| `0` | `ExitOK` | 执行成功 |
| `1` | `ExitSystem` | 系统错误、I/O 异常或外部命令失败 |
| `2` | `ExitUsage` | 参数错误或命令用法错误 |
| `3` | `ExitValidation` | 状态校验、配置校验、端口冲突或前置条件未满足 |
| `4` | `ExitNotFound` | 目标协议、证书、规则或出口不存在 |
| `5` | `ExitPermission` | 权限不足（Linux 非 root 访问系统托管路径或 `EACCES`/`EPERM`） |

### 4.3 声明式权限门禁（`internal/cli/privilege.go`）

- 默认原则：所有会触碰系统托管路径（`/etc`、`/var/lib/sing-box`、`/var/lib/sing-box-aio`、`/usr`、`/lib`、`/root`）的可执行子命令及 TTY 根命令均要求 root。
- 声明式豁免：通过 `markPrivilegeNone(cmd)` 标注免 root 命令（`doctor`、`version`、`completion`、`self-update`、`proto check-sni`、`route preset list`），内置 `help` / 补全探测命令与非 Runnable 父级分组命令自动放行；指向非系统路径的测试 `--state` 路径亦不拦截。`self-update` 的实际写入由 `internal/selfupdate` 在下载前做目标目录写权限预检并返回 `ExitPermission`（`5`）。
- 失败体验：返回 `ExitPermission`（`5`），人类模式输出中文原因与带正确 shell 转义的 `sudo sbaio ...` 重试命令；`--json` 模式返回标准错误码 `permission_denied`。

### 4.4 CLI 命令树

```text
sbaio                                   # TTY 进入 TUI；非 TTY 输出帮助（别名 sing-box-aio）
├── completion <bash|zsh|fish>          # 免 root
├── version                             # 免 root
├── doctor                              # 免 root 只读网络能力与双栈 P90 体检
├── init                                # 显式端口冲突预检与一键初始化
├── status [--json]
├── proto
│   ├── list
│   ├── enable|disable <name>
│   ├── set <name> [flags]
│   ├── check-sni [domain...]           # 免 root 实测推荐 Reality SNI（TLS 1.3 + h2）
│   └── reset-uuid [--proto <name>]
├── port
│   ├── set <proto> [port]              # 支持 --random 与 --cdn-port
│   └── hop add|del|list <proto> ...
├── cert
│   ├── list | inspect <tag>
│   ├── self-sign
│   ├── provider add|del|list ...
│   ├── import local|http|webdav|s3 <tag> ...
│   ├── set-domain <tag> <domain>
│   ├── sync [--tag <tag>] [--force]
│   ├── reload [--tag <tag>]
│   ├── schedule set|disable ...
│   ├── bind <proto|sub-server> <tag>
│   └── del <tag>                       # 别名 rm / delete
├── tunnel cloudflared set|enable|disable
├── route
│   ├── preset list | set <minimal|balanced|full>   # preset list 免 root
│   ├── ruleset provider|list|sync|schedule ...
│   ├── server-rule add|del|list|move
│   ├── custom-rule add|del|list|move   # --scope server|client|both
│   ├── client-opt set ...              # --block-ads / --final / --output-ip-mode auto|v4|v6|both / --client-ipv6 auto|true|false
│   ├── warp register|import|enable|disable
│   ├── outbound add|del|list           # 泛化外部出口 + --detour
│   ├── ip-strategy <prefer_ipv4|prefer_ipv6|ipv4_only|ipv6_only>
│   └── nat64 set                       # 纯 IPv6 NAT64 / DNS64
├── sub
│   ├── show [--format uri|sbox|mihomo|base64|qr] [--ipv6 auto|true|false] [--ip-mode auto|v4|v6|both] [--proto <name>] [--public-url <url>]
│   ├── server enable|disable|rotate-token|set-port|set-tls
│   ├── gitlab set|push|disable
│   └── telegram set|push|disable
├── sub-server                          # 独立常驻订阅守护服务（支持 SIGHUP 热重载）
├── core
│   ├── install|upgrade|start|stop|restart|reload|check
│   ├── sync-firewall                   # 仅按 state.json 重放托管防火墙规则
│   ├── logs [-f]                       # -f 直连 stdout/stderr 流式输出（拒绝与 --json 组合）
│   └── api enable|disable|dashboard
├── self-update                         # 免 root --check；写入前目录预检并返回退出码 5
├── state
│   ├── show | export | import <file>
│   └── override show|set|edit|clear
└── uninstall [--purge]
```

---

## 五、关键子系统技术设计

### 5.1 协议就绪度引擎（`internal/protocol/readiness.go`）
- 作为 CLI / Service / TUI 共享的单一事实源，提供 `CheckReadiness(st, name)` 返回结构化 `ReadinessReport`（`status`: `ready` / `needs_config`、`needs_domain_cert`、`client_support`、`compat_note`、`checks`、`missing_items`、`cli_guide`）。
- 强制边界：拦截 `naive` 留空或绑定 `self_signed`、拦截 `vmess_ws` 既无 CDN 域名又未开 TLS 的裸明文直连、拦截 `vless_httpupgrade_ech` 未显式绑定证书、拦截 QUIC 拟态协议绑定 Ed25519 证书。

### 5.2 TUI 架构（`internal/tui/`）
- **视图分层**：覆盖 6 大业务视图（仪表盘 `view_dashboard`、协议 `view_protocols`、证书 `view_certs`、分流 `view_routing`、订阅 `view_subscription`、内核 `view_core`）。
- **统一布局原语（`layout.go`）**：集中管理全部断点与高度预算常量（`minTermWidth=40`、`minTermHeight=16`、`wideBreakpoint=112`、`sidebarBreakpoint=100`、`sidebarWidth=22`），实现全终端满屏自适应、宽屏左侧竖排二级导航与窄屏顶部横排切换、订阅二维码居中渲染。
- **CSI Hitbox 鼠标引擎（`mouse.go`）**：渲染阶段以零宽私有 CSI 序列（`\x1b[9991;...z` / `\x1b[9992;...z`）包裹控件，解析后建立带读写锁保护的精确包围盒注册表（`hitRegistry`，`-race` 零竞态）；统一驱动单击/双击/滚轮、`F2`/`ctrl+g` 鼠标与划词模式切换，以及 OSC 52 剪贴板复制。
- **自研可点弹窗（`modals.go`）**：统一承载动作菜单（`formKindActionMenu`）、二次确认（`formKindConfirm`）与标准表单（`huh/v2`），顶部/底部按钮均可直接鼠标点击；`theme.go` 驱动浅/深双主题自适应与 `ctrl+t` 切换；`help.go` 在 `m.form != nil` 前拦截 `F1` 实现零丢态上下文帮助。
- **跨页持久告警原语（`messages.go` / `model.go`）**：`notice` 与 `actionDoneMsg` 携带 `persistent` 标志；`setPersistentNotice(kind, text)` 写入持久告警，`clearNoticeLater()` 在 `m.notice.persistent == true` 时直接跳过自动清除（须由用户按 `Esc` 或新消息替换）；`joinActionWarnings(summary, warnings)` 将带告警操作自动升级为持久 `noticeWarn`；`runApplyAction` 与 `runActionWarnings` 统一透传 `*service.ApplyResult.Warnings` 或 `[]string` 告警切片，通知横幅对 `noticeWarn`/`noticeErr` 允许最多 2–3 行折行显示，仪表盘与内核页同时从 `status.Warnings` 渲染持久风险信息。

### 5.3 独立双栈自适应订阅守护服务（`internal/subserver/`）
- 以独立 `systemd` 或 OpenRC 服务运行，默认双栈监听 `:<port>`（`replaceListenPort` 与 `SubServerSetPort` 保留空 host，禁止静默回退到 `0.0.0.0`），支持 `SIGHUP` 热重载。
- 路由（未匹配路径统一返回 `404`）：
  - `GET /sub/<token>`：按 `User-Agent` 协商返回 Sing-box JSON、Mihomo YAML 或 Base64 URI；
  - `GET /sub/<token>/{singbox.json|mihomo.yaml|links.txt|base64.txt}`：显式格式；
  - `GET /rules/<token>/<name>.{srs|mrs}`：自托管本地规则集缓存分发（支持 `ETag` 协商）。
- **规范查询参数**（已移除历史别名，非法值返回 `400 Bad Request`）：
  - `?ipv6=auto|true|false`（兼容简写 `1/0/on/off/yes/no`）；
  - `?ip_mode=auto|v4|v6|both`；
  - `?proto=<协议列表>`（支持重复参数与逗号分隔）；
  - `?format=sbox|sing-box|singbox|mihomo|clash|uri|base64`。
- **源 IP 协议栈识别（`resolveClientIPFamily(r, behindProxy)` 与 `parseClientAddr`）**：
  - `behind_proxy` 模式下依次读取 `X-Forwarded-For` 首段 → `X-Real-IP` → `r.RemoteAddr`；非反代模式**严格忽略**转发头，仅读取 `r.RemoteAddr` 防伪造；
  - 经 `netip.Addr.Unmap()` 将 `::ffff:x.x.x.x` 映射地址归一化为 `ipv4`；
  - 仅全球单播 IPv6 判为 `ipv6`；回环（`::1`）、私网/ULA（`fc00::/7`）、链路本地（`fe80::/10`）、组播与未指定地址均保守判为 `ipv4`。
- **生效网络决策（`resolveEffectiveNetwork`）**：优先级为「显式查询参数 > `state.json` 显式值 > `auto` 自适应」。`auto` 下 `ipv4` 客户端解析为 `ipv6=false` + `ip_mode="v4"`，`ipv6` 客户端解析为 `ipv6=true` + `ip_mode="both"`；若宿主机仅单栈，`"both"` 会自动收敛为 `"v4"` 或 `"v6"`。静态渲染（无请求上下文）中 `"auto"` 按宿主机 `server.ipv4` / `server.ipv6` 存在性确定性解析。
- **全格式缓存策略**：`singbox`、`mihomo`、`links` 与 `base64` 四种格式**统一**受 `canUseCache` 约束（仅当无协议过滤、`eff.ipv6 == snap.defaultIPv6`、`eff.ipMode == snap.defaultIPMode` 且 `self-hosted` 模式下 `baseURL == snap.publicURL` 时命中内存缓存）。
- **观测响应头与 Mihomo YAML 注释**：所有 `/sub/` 200 响应携带 `Cache-Control: no-store`、`Vary: User-Agent, X-Forwarded-For, X-Real-IP`、`X-Sub-Client-IP-Family`、`X-Sub-Effective-IPv6`、`X-Sub-Effective-IP-Mode`、`Referrer-Policy: no-referrer` 与 `X-Content-Type-Options: nosniff`；Mihomo YAML 响应顶部注入 `# sing-box-aio: client_ip_family=... effective_ipv6=... effective_ip_mode=...` 单行诊断注释。
- 支持 `none`、`self_signed`/`cert_ref` 原生 HTTPS 与 `behind_proxy` 反代模式。
- **GitLab 静态产物**：`DefaultSubscriptionRenderer.RenderBundle` 在输出主产物（`sing-box.json`、`mihomo.yaml`、`sub.txt` 及非空 `links.txt`）的同时，固定补齐纯 IPv4 静态产物（`sing-box-v4.json`、`mihomo-v4.yaml`、`sub-v4.txt` 及非空 `links-v4.txt`）。

### 5.4 最小权限防火墙与 UDP 端口跳跃（`internal/sys/firewall.go` & `internal/service/service.go`）
- 探测与适配：`nftables` / `ufw` / `firewalld` / `iptables`（含 `ip6tables`）。
- 隔离命名空间：`nftables` 独占 `table inet sing_box_aio`；`iptables` 独占自定义链 `SING_BOX_AIO_IN` 与 `SING_BOX_AIO_NAT`。更新只 flush 自有链/表，卸载完整清理跳转与表/链。
- **`Status()` 外部 drop 基链告警**：当防火墙后端为 `nftables` 且注入了 `SysRunner` 时，`Service.Status()` 以 2 秒短超时调用 `detectNFTDropChainWarnings`（底层 `sys.DetectNFTDropChains`）检查外部 `policy drop` `input` 基链并写入 `StatusReport.Warnings`；非 root、命令失败或 `SysRunner == nil` 时静默返回 `nil`，绝不阻塞或导致状态查询失败。

### 5.5 统一证书中心（`internal/cert/`）
- 基于标准库实现 `http` / `webdav` / `s3`（纯 Go S3 Signature V4 `GET`/`HEAD`）拉取器，无重型云 SDK 依赖。
- 四重校验：`ETag`/`SHA256` 增量跳过 → `X509KeyPair`/防过期/防降级/拦截 Hy2 等 QUIC 拟态绑定 Ed25519 → 原子写入与预检重载 → 失败保留旧证并告警。
- 调度采用 `systemd timer` 或 Alpine `cron`，凭据仅落盘 `0600` 的 `state.json`。

### 5.6 双端分流规则、同源规则集与无环出口（`internal/routing/` & `internal/state/validate.go`）
- 以逻辑规则名对称映射 `dustinwin`（默认）/ `metacubex`（缺失条目如 `fakeip-filter` 显式回退至 `dustinwin` 防静默 404）/ `custom` 的 `.srs` 与 `.mrs` 地址。
- 客户端三档预设统一拆分 `cn`（域名）与 `cnip`（IP）为独立规则组，生效链严格为：`private/privateip` → `custom_rules` → `ads`（若开启）→ 专有服务与国内子集 → `cn` → `proxy` → `cnip` → `final`。
- 双核客户端 DNS 与规则集引导：`sing-box 1.14+` 省略 `http-client-direct` 的 `detour`（规避空 `direct` detour 运行时崩溃），非 `self-hosted` 镜像默认经 `http-client-proxy` 下载 `.srs`，在 `server.client_ipv6` 解析为 `false` 时通过 `predefined` `NOERROR` 直接阻断非私网 `AAAA` 解析防止纯 IPv4 网卡黑洞，并在 `eval-local` 前将海外域名规则集直走 `dns-fakeip`、在预设 `cnip` 前插入 `action: resolve, server: dns-local`；`Mihomo` 采用无 `fallback-filter` / 无 MMDB 的 DNS 架构（`fake-ip-range: 198.18.0.1/16` 避免 `tun` 拿到 `.0` 网络号、`respect-rules: true` + `direct-nameserver` / `proxy-server-nameserver` + 带 `#🚀 节点选择` 的海外 DoH）并启用零 MMDB 依赖的 `sniffer`（HTTP/TLS/QUIC + 私网/组网 `skip-dst-address`），非 `self-hosted` 规则集设置 `proxy: "🚀 节点选择"`，且仅 `cnip` 省略 `,no-resolve`。
- 客户端策略分组以 `internal/render/client_common.go` 为唯一事实源，保证 Sing-box 与 Mihomo 展示名称一致：`⚡ 自动选择`（双栈拆分为 IPv4 / IPv6）与按需生成的 `🛡️ 稳定 TCP` 均采用紧容差 `tolerance: 50`（`interval: 180` / `"3m"`），`☁️ CDN 优选` 采用 `tolerance: 150`（`300` / `"5m"`）；仅在直连 TCP 与 UDP/QUIC 协议并存时生成 `🛡️ 稳定 TCP` 与 `🚄 高速吞吐`（按 `Hysteria2` → `TUIC-v5` → `Naive(QUIC)` 排序，Mihomo 用 `fallback` 并以 `🛡️ 稳定 TCP` 兜底防禁 UDP 断网，Sing-box 用 `tolerance: 500` 的 `urltest` 仅含 UDP 节点），全部业务分流组默认指向 `🚀 节点选择` 并在候选项顶部暴露上述两个场景组供按需锁定。
- 外部出口 `detour` 链经 `ValidateExternalOutboundDetours` 执行存在性检查与三色 DFS 环路检测，严禁自引用、引用未启用的 `warp` 或任意长度循环。

### 5.7 并行验证流水线与 CI/Release（`scripts/verify.mjs` & `.github/workflows/`）
- `scripts/verify.mjs` 并行调度 5 组校验：`rulesync doctor & generate --check`、`openspec doctor`、`openspec validate --all --strict`、`openspec validate --archived`、`go vet ./... & go test ./...`；支持 `--only all|spec|agents|go` 与 `--race`（或 `VERIFY_RACE=1`）。
- `.github/workflows/ci.yml` 额外执行 `actionlint`、`gofmt`、`go test -race ./...`、官方 `sing-box` 实机 `TestLiveSingBoxCheck` 零弃用门禁、`scripts/install_test.sh` 与跨架构编译及安装冒烟。
- `.github/workflows/release.yml` 在 `v*` 标签推送（或手动触发）后完成验证、构建 `linux/amd64` + `linux/arm64` + `SHA256SUMS` + `install.sh` 并发布 GitHub Release（含 `-` 后缀自动标为 prerelease）。

---

## 六、演进路线图

项目阶段里程碑（M0–M5）、体验与实测深化记录及后续规划见 [ROADMAP.md](./ROADMAP.md)。
