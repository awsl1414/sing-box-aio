# 任务清单

- [x] 1. 在 `openspec/changes/b44-client-protocol-dns-tun-fixes/` 创建完整 OpenSpec 变更四件套（`proposal.md`、`design.md`、`tasks.md` 与两份增量 `spec.md`）。
- [x] 2. 在 `internal/render/client_common.go` 新增 `collectClientDirectDomainRuleSets(st)`（对称于 `collectClientProxyDomainRuleSets(st)`）。
- [x] 3. 修改 `internal/render/client_singbox.go`：
  - [x] 3.1 `naive` 与 `shadowtls_ss2022`（`shadowsocks` 出站）补齐 `udp_over_tcp: {enabled: true, version: 2}`；
  - [x] 3.2 `buildClientSingBoxDNS` 支持 `directDomainSets`、`proxyDomainSets` 非 A/AAAA 直走 `dns-remote`、`eval-local` 限定 `query_type: fakeIPQueryTypes`；
  - [x] 3.3 `buildClientSingBoxInbounds` 的 `tun-in` 增加 `route_exclude_address`（安全私网/组网 IPv4 及按需 IPv6 网段，避开 TUN 与 FakeIP 网段）；
  - [x] 3.4 `vless_httpupgrade_ech` 仅在无内联 `ech.config` 时输出 `query_server_name`。
- [x] 4. 修改 `internal/render/client_mihomo.go`：
  - [x] 4.1 `shadowtls_ss2022` 的 `ss` 节点补齐 `udp-over-tcp: true` 与 `udp-over-tcp-version: 2`；
  - [x] 4.2 `dns.nameserver-policy` 使用 `collectClientDirectDomainRuleSets(st)` 动态拼接规则集键。
- [x] 5. 更新并补充 `internal/render/client_test.go`（覆盖全部 5 项修复、`client_ipv6=false`、三档预设、`ech_config` 有/无、`naive` 与 `shadowtls_ss2022` 双端 UoT v2）并通过本机 `sing-box check` / `mihomo -t` 校验。
- [x] 6. 更新 `.rulesync/rules/singbox-schema.md` 并运行 `make sync`。
- [x] 7. 运行 `make verify && go test -race ./...` 全绿通过，提交 Conventional Commit（不 push、不切换分支、不归档 OpenSpec）。
