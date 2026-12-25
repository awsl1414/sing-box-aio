# sing-box-aio 系统架构、技术规范与迭代规划

> 本文档定义 `sing-box-aio` 的**技术架构、数据模型、接口契约、子系统设计与迭代路线图（How）**。  
> 产品功能全景见 [FEATURE_TREE.md](./FEATURE_TREE.md)；`sing-box` 逐字段零弃用红线以 [.rulesync/rules/singbox-schema.md](../.rulesync/rules/singbox-schema.md) 为单一约束源。

---

## 一、系统总体架构

### 1.1 分层架构图

```mermaid
flowchart TB
  subgraph Entry["交互与入口层 (cmd/) — CLI / TUI 双一等公民"]
    CLI["Cobra CLI<br/>(无交互 / --json / completion)"]
    TUI["Bubble Tea v2 TUI<br/>(仪表盘 / 向导 / 看板)"]
    SUB["sub-server 守护进程<br/>(订阅分发 + /rules/ 托管)"]
  end

  subgraph App["应用编排层 (internal/app & internal/state)"]
    STATE["State Manager<br/>(单一事实源 state.json)"]
    TX["Atomic Apply Pipeline<br/>(渲染 -> sing-box check -> 原子替换 -> reload -> 失败回滚)"]
    REG["Protocol Registry<br/>(8 协议插件化注册表)"]
  end

  subgraph Render["配置与订阅渲染层 (internal/render)"]
    SRV["Sing-box 1.14+ 服务端渲染器<br/>(合并 custom_override)"]
    CSB["Sing-box 客户端渲染器 (.srs)"]
    CMI["Mihomo YAML 渲染器 (.mrs)"]
    CURI["URI / Base64 / 终端 QR 渲染器"]
  end

  subgraph Infra["基础设施与系统适配层 (internal/)"]
    CORE["core: sing-box 内核管理与 API 客户端"]
    INIT["sys: systemd / Alpine OpenRC 守护与定时任务"]
    FW["sys: 最小权限防火墙 & UDP NAT 跳跃"]
    CERT["cert: 统一证书中心 (自签/原生 Provider/Local/HTTP/WebDAV/S3 SigV4)"]
    ROUTE["routing: 规则集源/缓存同步、WARP-WG 注册与双端规则"]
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

- **主语言**：Go `1.26+`，交叉编译单静态二进制（`linux/amd64`、`linux/arm64`）。
- **最小依赖原则**：优先使用 Go 标准库（`net/http`、`crypto/ecdsa`、`crypto/x509`、`crypto/hmac`、`encoding/json`、`os/exec`、`embed`）；仅引入以下精简成熟依赖：
  - CLI（一等公民）：`github.com/spf13/cobra`
  - TUI（一等公民）：`charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、`charm.land/lipgloss/v2`、`charm.land/huh/v2`（严禁混用旧版 v1 `github.com/charmbracelet/*`）
  - YAML（Mihomo 配置渲染）：`gopkg.in/yaml.v3`
  - 二维码终端渲染：纯 Go 轻量库（如 `github.com/skip2/go-qrcode` 或 `github.com/mdp/qrterminal/v3`）
- **非 Go 代码边界**：仅保留极简 POSIX `scripts/install.sh`（探测架构、下载二进制至 `/usr/local/bin/sing-box-aio`、建 `sbaio` 软链及可选 BBR 引导）；安装后全部逻辑 100% 由 Go 承担。

---

## 二、仓库目录结构规划

```text
sing-box-aio/
├── docs/                                # 规划与架构活文档
│   ├── FEATURE_TREE.md                  # What：产品功能树与范围边界
│   └── ARCHITECTURE.md                  # How：本文档
├── .rulesync/                           # Agent 单一配置源（禁止手改生成目录）
├── rulesync.jsonc / rulesync.lock       # 多 Agent 同步配置与在线技能锁
├── openspec/                            # OpenSpec 2.x 规格与变更目录
├── cmd/
│   └── sing-box-aio/                    # 二进制入口（薄壳：装配 CLI / TUI / sub-server）
├── internal/
│   ├── state/                           # state.json 模型、原子读写、版本迁移与导入导出
│   ├── protocol/                        # 8 协议注册表、参数校验与入站/出站模型
│   ├── render/                          # 服务端 config.json（含 custom_override）与客户端订阅渲染
│   ├── subserver/                       # 独立 HTTP/TLS 订阅服务、UA 协商与 /rules/ 静态托管
│   ├── core/                            # sing-box 下载、校验、check 执行与原生 API 客户端
│   ├── cert/                            # 统一证书中心（自签/1.14 provider/local/http/webdav/s3 SigV4）
│   ├── routing/                         # 规则集源/缓存同步（.srs/.mrs）、双端规则、WARP 与外部出口
│   ├── sys/                             # OS/网络探测、systemd/OpenRC/timer/cron、防火墙与 NAT
│   ├── notify/                          # 纯 Go GitLab REST API v4 与 Telegram Bot 客户端
│   ├── cli/                             # Cobra 一等 CLI 子命令树
│   └── tui/                             # Bubble Tea v2 一等交互界面与状态看板
├── scripts/
│   └── install.sh                       # 极简 POSIX 安装引导脚本
├── Makefile / package.json / pnpm-lock.yaml
├── go.mod
├── .gitignore
└── .worktreeinclude                     # Orca / worktree 继承 Agent 配置
```

---

## 三、核心数据模型与原子生效机制

### 3.1 单一事实来源：`state.json`

默认路径 `/etc/sing-box-aio/state.json`（权限 `0600`）。所有变更仅修改 `state.json` 后单向渲染运行态配置与订阅，禁止反向解析或文本拼接修改配置。

```jsonc
{
  "schema_version": 1,
  "server": {
    "ipv4": "1.2.3.4",
    "ipv6": "",
    "prefer_output_ip": "v4",           // v4 | v6
    "hostname_tag": "sg-vps-01",
    "ktls_enabled": false               // Linux 5.1+ TLS 1.3 kernel_tx/rx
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
      "sha256": "<der-sha256>",         // ECDSA P-256
      "sni": "www.bing.com"
    },
    "providers": [                      // 映射 sing-box 1.14+ certificate_providers
      {
        "tag": "acme-main",
        "type": "acme",                 // acme | cloudflare_origin_ca
        "domains": ["example.com"],
        "key_type": "ecdsa-p256",       // 强制非 Ed25519
        "challenge": "http01"           // http01 | dns01
      }
    ],
    "managed": [                        // 外部导入与网络拉取源（凭据仅存 0600 state.json）
      {
        "tag": "wildcard-r2",
        "source_type": "s3",            // local | http | webdav | s3
        "mode": "copy",                 // local 支持 reference | copy；网络源落盘至 /etc/sing-box-aio/certs/<tag>/
        "cert_path": "/etc/sing-box-aio/certs/wildcard-r2/fullchain.pem",
        "key_path": "/etc/sing-box-aio/certs/wildcard-r2/privkey.pem",
        "remote": {
          "endpoint": "https://<account>.r2.cloudflarestorage.com",
          "bucket": "certs",
          "region": "auto",
          "cert_key": "example.com/fullchain.pem",
          "key_key": "example.com/privkey.pem",
          "access_key": "...",
          "secret_key": "..."
        },
        "etag": "",
        "sha256": "",
        "not_after": "2027-03-01T00:00:00Z",
        "last_sync_at": "2026-12-25T08:00:00Z",
        "last_error": ""
      }
    ],
    "sync_schedule": {
      "enabled": true,
      "interval": "12h",
      "warn_before_days": 14
    }
  },
  "protocols": {
    "vless_reality":         { "enabled": true,  "port": 443,   "uuid": "...", "sni": "apple.com", "private_key": "...", "public_key": "...", "short_id": "..." },
    "hysteria2":             { "enabled": true,  "port": 18443, "password": "...", "cert_ref": "self_signed", "obfs": { "type": "gecko", "password": "...", "min_packet_size": 0, "max_packet_size": 0 }, "hop_ports": ["20000:30000"], "hop_interval_max": "60s", "bbr_profile": "standard" },
    "anytls":                { "enabled": true,  "port": 28443, "password": "...", "cert_ref": "self_signed" },
    "tuic_v5":               { "enabled": false, "port": 38443, "uuid": "...", "password": "...", "cert_ref": "self_signed", "extra_ports": [] },
    "vmess_ws":              { "enabled": false, "port": 8080,  "uuid": "...", "path": "/ws", "tls": false, "cert_ref": "", "cdn_host": "", "cdn_address": "" },
    "naive":                 { "enabled": false, "port": 48443, "username": "...", "password": "...", "cert_ref": "acme-main", "quic": true },
    "shadowtls_ss2022":      { "enabled": false, "port": 58443, "sni": "www.microsoft.com", "stls_password": "...", "ss_method": "2022-blake3-aes-128-gcm", "ss_password": "..." },
    "vless_httpupgrade_ech": { "enabled": false, "port": 2053,  "uuid": "...", "path": "/hu", "cert_ref": "acme-main", "ech_enabled": true, "cdn_host": "", "cdn_address": "" }
  },
  "tunnel": {
    "cloudflared": {
      "enabled": false,
      "token": "",
      "domain": "",
      "protocol": "auto",
      "post_quantum": true,
      "cdn_address": "cloudflare-ech.com"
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
    "client_profile": {
      "preset": "balanced",             // minimal | balanced | full
      "block_ads": false,
      "final_policy": "proxy"           // proxy | direct
    },
    "warp": {
      "enabled": false,
      "private_key": "",
      "local_v4": "",
      "local_v6": "",
      "reserved": [0, 0, 0],
      "endpoint": "162.159.192.1:2408"
    },
    "external_outbounds": [],
    "server_rules": [],
    "custom_rules": []                  // scope: server | client | both
  },
  "subscription": {
    "server": {
      "enabled": true,
      "listen": "0.0.0.0:39481",
      "token": "<32-byte-hex>",
      "tls_mode": "none",               // none | self_signed | cert_ref | behind_proxy
      "public_url": ""
    },
    "gitlab":   { "enabled": false, "base_url": "https://gitlab.com", "project_id": "", "branch": "main", "token": "" },
    "telegram": { "enabled": false, "bot_token": "", "chat_id": "" }
  },
  "custom_override": {}                 // JSON Merge Patch / 按块合并高级自定义片段
}
```

### 3.2 原子应用流水线 & 配置合规门禁

每次变更统一经 `Apply(ctx, state)` 事务执行：
1. **渲染与合并**：由 `state.json` 生成服务端配置（严格遵循 [.rulesync/rules/singbox-schema.md](../.rulesync/rules/singbox-schema.md) 的 `sing-box >= 1.14` 零弃用约束并注入 `$schema`），再合并 `custom_override`。
2. **静态预检**：写入 `/etc/sing-box/config.json.tmp` 并执行 `sing-box check -c ...`；失败即中止，不触碰线上配置与 `state.json`。
3. **原子替换与回滚**：备份 `config.json` → `config.json.bak` → `os.Rename` 原子替换并落盘 `state.json` → 同步防火墙规则 → reload/restart `sing-box` 并探活；启动失败自动回滚恢复 `config.json.bak`。
4. **下游联动**：刷新 `sub-server` 内存缓存，按配置触发 GitLab / Telegram 通知。

---

## 四、CLI 与 TUI 交互契约（双一等公民）

- **共享编排层、功能 100% 对等**：业务逻辑与状态事务全部沉淀在 `internal/`，TUI 禁止私有业务逻辑；所有能力均提供幂等、非交互的 Cobra CLI 子命令。
- **CLI 契约**：统一支持 `--json` 机器可读输出、稳定退出码（成功 / 参数错误 / 校验失败 / 系统错误）、`--yes` 跳过确认与 `completion bash|zsh|fish`；TTY 下无参运行 `sbaio` 进入 Bubble Tea v2 TUI，非 TTY 环境下无参运行直接输出帮助并退出。

```text
sbaio                                   # TTY 进入 Bubble Tea v2 TUI；非 TTY 输出帮助
├── completion bash|zsh|fish
├── init
├── status [--json]
├── proto
│   ├── list
│   ├── enable|disable <name> [flags]
│   ├── set <name> [flags]
│   └── reset-uuid [--proto <name>]
├── port
│   ├── set <proto> <port>
│   └── hop <add|del|list> <proto> ...
├── cert
│   ├── list [--json] | inspect <tag>
│   ├── self-sign [--sni ...]
│   ├── provider add|del|list ...
│   ├── import local|http|webdav|s3 <tag> ...
│   ├── sync [--tag <tag>] [--force]
│   ├── reload [--tag <tag>]
│   ├── schedule set|disable ...
│   ├── bind <proto|sub-server> <tag>
│   └── rm <tag>
├── tunnel
│   └── cloudflared set|enable|disable
├── route
│   ├── preset list | set <minimal|balanced|full>
│   ├── ruleset provider|list|sync|schedule ...
│   ├── server-rule add|del|list|move
│   ├── custom-rule add|del|list|move   # --scope server|client|both
│   ├── client-opt set ...              # --block-ads / --final
│   ├── warp register|import|enable|disable
│   ├── outbound add|del|list
│   └── ip-strategy <prefer_ipv4|prefer_ipv6|ipv4_only|ipv6_only>
├── sub
│   ├── show [--format uri|sbox|mihomo|qr] [--proto <name>]
│   ├── server enable|disable|rotate-token|set-port|set-tls
│   ├── gitlab set|push|disable
│   └── telegram set|push|disable
├── sub-server                          # 独立常驻订阅服务入口
├── core
│   ├── install|upgrade [--version ...|--beta]
│   ├── start|stop|restart|reload|check|logs [-f]
│   └── api enable|disable|dashboard
├── state
│   ├── export|import <file>
│   └── override edit|show|clear
└── uninstall [--purge]
```

---

## 五、关键子系统专项设计

### 5.1 独立 HTTP 订阅守护服务（`sub-server`）
- **运行形态**：以独立 `systemd`（`sing-box-aio-sub.service`）或 OpenRC 服务运行，与 `sing-box` 主进程解耦，常驻内存控制在 15 MB 以内。
- **路由与鉴权**（非匹配路径统一返回 `404`）：
  - `GET /sub/<token>`：按 `User-Agent` 内容协商（`sing-box`/`SFA`/`SFI`/`SFM`/`SFW`/`SFL` → Sing-box JSON；`clash`/`mihomo`/`stash`/`meta` → Mihomo YAML；其余 → Base64 URI）；
  - `GET /sub/<token>/{singbox.json|mihomo.yaml|links.txt|base64.txt}`：显式格式路由；
  - `GET /rules/<token>/<name>.{srs|mrs}`：自托管规则集路由（带 `ETag` / `If-None-Match` 协商），直接下发 `/var/lib/sing-box-aio/rulesets/` 本地缓存。
- **TLS 与反代**：支持 `none`、`self_signed`/`cert_ref`（Go 原生 HTTPS）及 `behind_proxy`（解析 `X-Forwarded-Proto/Host`）。

### 5.2 最小权限防火墙与 UDP 端口跳跃
- **探测优先级**：`nftables` > `ufw` / `firewalld`（端口放行）+ `iptables`/`ip6tables`（UDP DNAT 兜底）。
- **命名空间隔离**：`nftables` 仅操作独立表 `table inet sing_box_aio`（`input` 放行链 + `prerouting` UDP DNAT 链）；`iptables` 仅管理自定义链 `SING_BOX_AIO_IN` 与 `SING_BOX_AIO_NAT`。更新时只 flush 自有链/表，卸载时完整移除跳转与表/链，零污染宿主机既有规则。

### 5.3 统一证书管理中心与定时拉取
- **零重依赖实现**：`http` / `webdav` / `s3` 拉取器均基于 Go 标准库实现（含约 150 行纯 Go S3 Signature V4 `GET`/`HEAD`，不引入 `aws-sdk-go-v2`）。
- **四重校验与增量流水线**（`sbaio cert sync` / `sbaio cert reload` 共用）：
  1. **增量判断**：优先比对 `ETag` 或内容 `SHA256`，无变化跳过不重载；
  2. **合规体检**：`tls.X509KeyPair` 校验 PEM 与公私钥匹配；拒绝已过期或早于现用证书到期时间的降级覆盖；证书绑定 `Hysteria-2` 时严格拦截 Ed25519 公钥；
  3. **原子生效**：写入 `.tmp` → 锁定权限（`0644` cert / `0600` key）→ `os.Rename` → `sing-box check` → 平滑重载受影响的 `sing-box` 与 `sub-server`；
  4. **降级与告警**：失败保留现用有效证书不中断服务；支持到期前 14 天预警及同步变更/失败 Telegram 告警。
- **调度与安全**：定时同步由 `systemd timer`（`sing-box-aio-cert-sync.timer`，带 `RandomizedDelaySec` 抖动）或 Alpine `cron` 驱动，零常驻内存；网络源默认强制 HTTPS，只读拉取凭据仅落盘 `0600` 权限的 `state.json`，绝不写入 `sing-box` 配置或明文日志。

### 5.4 双端分流规则与同源规则集中心
- **逻辑名到双核二进制的对称映射**：以逻辑规则名（如 `ai`、`media`、`ads`、`fakeip-filter`、`cn`、`cnip`、`private`）为单一抽象，按 Provider 映射为对称 `.srs` 与 `.mrs`：
  - `dustinwin`（默认）：`DustinWin/ruleset_geodata`（`sing-box-ruleset/*.srs` & `mihomo-ruleset/*.mrs`）；
  - `metacubex`（内置备选）：`MetaCubeX/meta-rules-dat`（`sing` 分支 `.srs` & `meta` 分支 `.mrs`）；
  - `custom`：用户自定义 `{tag}` URL 模板或单条外部规则集链接。
- **缓存与双用途复用**：`sbaio route ruleset sync` 由 `systemd timer`（`sing-box-aio-ruleset-sync.timer`）或 Alpine `cron` 定期更新 `/var/lib/sing-box-aio/rulesets/`——本机 sing-box 用作 `rule_set.initial_path` 防启动阻塞，`sub-server` 开启 `mirror: self-hosted` 时用作客户端免 GitHub 下发源。
- **规则优先级契约**：`private`/`privateip` 保护 → 用户 `custom_rules`（按 `server`/`client`/`both` 作用域）→ 预设规则集（`minimal`/`balanced`/`full`）→ `final` 兜底。

---

## 六、OpenSpec 分阶段迭代路线图（M0–M5）

工程治理与验证门禁（`rulesync` + `OpenSpec 2.x` + `make verify`）操作说明见 [README.md](../README.md)；各阶段均以独立 OpenSpec 变更走完整闭环（提案 → Delta Spec → 设计 → 任务 → 实现与测试 → `make verify` → 归档）：

| 阶段 | OpenSpec Change 名称 | 核心交付目标 | 验收标准 |
| --- | --- | --- | --- |
| **M0** | `init-go-scaffold-and-state` | 初始化 `go.mod`、`cmd/`/`internal/` 目录骨架、`state.json` 读写与版本迁移、基础 Cobra 根命令与 `--json` 框架 | `make verify`（含 `go vet` / `go test`）全绿 |
| **M1** | `core-runtime-and-default-protocols` | `sing-box 1.14+` 内核管理、systemd/OpenRC 适配、原子校验流水线、`custom_override`、默认主力 3 协议（VLESS-Reality / Hysteria-2 + gecko / AnyTLS）、自签 P-256 证书及对应 CLI（`init`/`status`/`proto`/`core`/`state`/`completion`） | 配置渲染与 `sing-box check` 校验单测全绿；CLI 可一键拉起主力 3 协议 |
| **M2** | `certs-firewall-and-port-hopping` | 统一证书管理中心（原生 ACME/Origin CA + `local`/`http`/`webdav`/`s3` SigV4 + 四重校验与 `sync`/`reload` + timer/cron + 14 天预警）、最小权限防火墙适配器、UDP 多端口跳跃及 `cert`/`port` CLI | SigV4 与证书防错单测全绿；独立防火墙链/表增删幂等零残留；Hy2 跳跃端口自动联动 |
| **M3** | `subscription-server-and-clients` | 客户端渲染器（Sing-box `.srs` 零弃用 + Mihomo `.mrs` + 三档分流预设 + `fakeip-filter` + URI/QR）、独立 `sub-server`（UA 协商 + `/rules/<token>/` 自托管）及 `sub`/`sub-server` CLI | 客户端 Sing-box 配置通过 `sing-box check` 零警告；UA 协商与 `/rules/` 单测全通过 |
| **M4** | `ext-protocols-tunnel-and-routing` | 扩展 5 协议（TUIC-v5 / VMess-WS / NaiveProxy / ShadowTLS v3+SS2022 / VLESS-HTTPUpgrade+ECH）、原生 `cloudflared` inbound、规则集缓存同步与 `initial_path`、WARP-WG 注册 + 外部出口 + 服务端分流与双端自定义规则、原生 `sing-box API` & Dashboard 及 `tunnel`/`route` CLI | 8 协议均可通过 CLI 启停并过 `sing-box check`；规则集同步与自定义规则优先级单测全绿 |
| **M5** | `tui-integrations-and-release` | Bubble Tea v2 一等 TUI（与 CLI 功能 100% 对等）、纯 Go GitLab API v4 & Telegram Bot 推送、`uninstall`、POSIX `scripts/install.sh` 与跨架构 CI 发布 | CLI 与 TUI 端到端验收通过；产出 `linux/amd64` & `linux/arm64` 单二进制 |

---

## 七、进入 M0 编码前待确认的 2 个常量

1. **Go Module 路径**：默认推荐 `github.com/awsl1414/sing-box-aio`。
2. **快捷命令名**：主二进制 `sing-box-aio`，默认安装软链 `sbaio`。
