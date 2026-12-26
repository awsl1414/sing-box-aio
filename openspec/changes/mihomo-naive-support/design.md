# 技术设计：mihomo-naive-support

## 关键决策

1. **采用 Mihomo 官方最新原生字段**
   - 根据 `wiki.metacubex.one` 文档及本机 `mihomo 1.19.36` 对真实节点的实测验证（`HTTP 204` 且零告警），`type: naive` 代理节点使用字符串字段 `protocol: "quic" | "https"` 而非布尔字段 `quic`。
   - 统一开启 `udp: true`、`udp-over-tcp: true`、`udp-over-tcp-version: 2`，对齐双栈 UDP-over-TCP 实测可用配置。
2. **不输出 `fingerprint` 字段**
   - `NaiveProxy` 强依赖公信 CA 签发的真实域名证书（`protocol.CheckReadiness` 已拦截空证书与 `self_signed`）。Mihomo 侧不输出 `fingerprint`，走标准 CA 校验，确保证书自动续期后客户端不断流。
3. **复用既有双栈与分组原语**
   - 复用 `resolveClientStackTargets(st, opts, "")`、`nodeLabel(st, opts, "naive"+target.suffix)` 与 `appendProxy(name, target.stack, false, p)`，确保单栈、双栈分离（`-v4`/`-v6`）、`⚡ 自动选择 (IPv4)`/`(IPv6)`、`🔄 故障转移` 与 `🚀 节点选择` 行为与其他直连协议完全一致，零重复逻辑。
4. **真机 `mihomo -t` 校验完全隔离**
   - 在 `internal/render/mihomo_live_test.go` 中参考 `singbox_live_test.go` 的 `MIHOMO_BIN` / `exec.LookPath("mihomo")` 探测逻辑，使用 `t.TempDir()` 作为 `-d` 目录，避免污染宿主机配置目录；无 `mihomo` 时 `t.Skip`，确保离线/CI 环境稳定。

## 影响范围

- `internal/render/client_mihomo.go`
- `internal/render/client_test.go`
- `internal/render/mihomo_live_test.go`（新增）
- `internal/protocol/readiness.go`
- `internal/protocol/readiness_test.go`
- `internal/tui/view_protocols.go`
- `docs/FEATURE_TREE.md`
- `README.md`
