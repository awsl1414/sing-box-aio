# Tasks: port-allocation-and-feature-wiring

- [x] 1. 编写 OpenSpec 变更提案与规格（`proposal.md`、`specs/port-allocation-and-feature-wiring/spec.md`、`design.md`、`tasks.md`）
- [x] 2. 在 `internal/service/` 实现 `Deps.PortAvailable`（TCP/UDP 实测）、实时端口冲突拦截（含自身放行与 `Force`）、`AllocateRandomPort`、`PortSetRandom` 与 CDN 标准端口非阻断提示
- [x] 3. 在 `internal/service/` 接入 `Init` 公网归属地/纯 IPv6 NAT64 探测、`StatusReport` 字段与 `SetNAT64` 运行时配置
- [x] 4. 在 `internal/service/` 新增 `SubGitLabPushWithOptions`、`BuildGitLabLinks`（默认无 token、显式 `--with-token` 与 `--qr`）
- [x] 5. 在 `internal/cli/` 接入 `port set --random --cdn-port --force`、`proto enable --random-port --cdn-port --force`、`init --nat64-dns --disable-nat64`、`status` 归属地/NAT64、`route nat64 set`、`route outbound add --type wireguard` 与 `sub gitlab push --with-token --qr`
- [x] 6. 在 `internal/tui/` 接入仪表盘归属地/NAT64 展示、协议视图 `R` 随机端口与警告提示、分流视图 `N` NAT64 表单与 `wireguard` 外部出口表单、订阅视图 GitLab 直链与 `v`/`Q` 切换
- [x] 7. 补充 `internal/service`、`internal/cli`、`internal/tui` 回归单元测试并更新既有受影响的断言
- [x] 8. 执行 `gofmt -l .`、`make sync && make verify`、`go test -race ./...` 与 Linux amd64/arm64 交叉编译验证并提交原子 Commit
