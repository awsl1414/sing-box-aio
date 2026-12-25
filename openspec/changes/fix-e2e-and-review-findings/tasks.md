# Tasks: fix-e2e-and-review-findings

- [x] 更新 `.rulesync/rules/singbox-schema.md` 并执行 `make sync` 同步受管文件
- [x] 修复 `internal/state`：新增 `PubKeySHA256`、`ECHKey`/`ECHConfig`、`CertProvider` 扩展字段，默认 `ECHEnabled: false`，脱敏与 `wireguard`/`cloudflared` 互斥校验
- [x] 修复 `internal/cert`：`PubKeySHA256` 统一为标准 Base64 SPKI SHA-256，新增 `PubKeySHA256Base64FromFile`、`EnabledBoundTargets`，导入/同步落盘 `PubKeySHA256`
- [x] 修复 `internal/render`：移除 `route_only`、客户端改用 `certificate_public_key_sha256`、Hysteria-2 `server_ports` 冒号规范化、ECH 密钥安全边界、WARP 标签统一为 `warp`、拒绝 `wireguard` 外部出口、透传 `CertProvider` 字段、`cloudflared` 互斥校验、复用 `routing.ResolveRuleset`、Mihomo gecko 透传
- [x] 修复 `internal/routing`：`AddExternalOutbound` 拒绝 `wireguard` 并仅允许 `socks`/`http`
- [x] 修复 `internal/sys`：`DefaultSubServerServiceSpec` 增加 `ExecReload` 与路径安全引用
- [x] 修复 `internal/subserver`：放宽规则文件名正则以兼容 `routing.ValidateRulesetTag` 合法字符并维持严格穿越拦截
- [x] 补齐全部受影响包的回归单元测试并运行 `make sync`、`gofmt -l .`、`make verify`、`go test -race ./...`
