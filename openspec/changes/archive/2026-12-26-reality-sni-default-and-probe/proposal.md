# Proposal: reality-sni-default-and-probe

## Why

基于海外 `oracle-x64-1` 与纯国内电信裸机 `tianhuo` 零代理双端实测发现：

1. 项目原默认 Reality 伪装域名 `apple.com` **仅协商 `http/1.1`（不支持 `h2`）**，属于不合格默认伪装目标。
2. `itunes/apps/tv/music.apple.com` 在国内会解析至中国电信国内边缘 IP，不具备理想的海外边缘直连特征。
3. `learn.microsoft.com`、`www.nvidia.com`、`www.icloud.com`、`addons.mozilla.org`、`www.amd.com`、`www.sony.co.jp` 在纯国内无代理环境下均稳定支持 **`TLSv1.3 + h2`** 且天然解析至海外 IP；其中 `learn.microsoft.com` 兼具海外 IP 特征、极低脚本撞车概率与海外 VPS 极速握手（约 24ms）。
4. 现有 CLI 与 TUI 缺乏本机到候选域名的只读实时 TLS 1.3 + h2 实测推荐能力，用户切换 Reality SNI 只能盲填域名，排障与调优门槛较高。

## What Changes

- **全局默认值升级**：
  - 在 `internal/state/defaults.go` 新增常量 `DefaultRealitySNI = "learn.microsoft.com"`，并将 `DefaultState().Protocols.VLESSReality.SNI` 从 `"apple.com"` 更新为 `DefaultRealitySNI`。
  - 同步更新 `docs/ARCHITECTURE.md` 中的默认 SNI 示例。
- **纯 Go 本机 Reality SNI 实测探针（`internal/sys/sni_probe.go`）**：
  - 定义 `SNIProbeResult` 结构体与 `DefaultRealitySNICandidates` 实测候选池（8 个域名）。
  - 提供 `ProbeRealitySNI`、`ProbeRealitySNIWithDialer` 与并发 `ProbeRealitySNIs`：请求 `NextProtos: []string{"h2", "http/1.1"}`、`MinVersion: tls.VersionTLS12`，严格判定 `OK = (cs.Version == tls.VersionTLS13 && cs.NegotiatedProtocol == "h2")`，对不合格项给出通俗中文原因，并按 `OK` 优先 + 握手延迟升序排列。
- **服务层、CLI 与 TUI 双一等公民闭环**：
  - `internal/service`：在 `Deps` 新增可注入 `SNIProber`，提供只读方法 `CheckRealitySNI(ctx, hosts)`（不依赖 `state.json`，`hosts` 为空时使用 `sys.DefaultRealitySNICandidates`）。
  - `internal/cli`：新增免 root 只读子命令 `sbaio proto check-sni [domain...]`（`markPrivilegeNone`），支持 `--json` 与中文排名表，底部附可直接复制的 `sudo sbaio proto set vless_reality --sni <最快合格域名>` 命令。
  - `internal/tui`：在 `2 协议与端口` 选中 `VLESS-Reality-Vision` 时，动作菜单新增「实测推荐伪装域名 (SNI)」；后台并发探测完成后弹出可点击菜单展示延迟与协议详情，选中任意合格项即可一键保存并重载生效；同步更新 `internal/tui/help.go` 协议页帮助。
- **100% 离线确定性单测**：
  - 新增 `internal/sys/sni_probe_test.go`（本地 mock dialer / 本地 TLS 服务，零外网访问）以及 CLI、TUI 与默认状态单测。

## Non-Goals (Out of Scope)

- 不修改既有用户的 `state.json` 中已配置的自定义 SNI（仅升级新建/初始化默认状态）。
- 不引入任何外部二进制依赖（如 `openssl` 或 `curl`），全部基于 Go 标准库实现。
- 不在单元测试中访问真实公网域名。
