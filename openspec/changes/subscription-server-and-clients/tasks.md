# Tasks: subscription-server-and-clients

- [x] 1. 创建 OpenSpec 变更产物（`.openspec.yaml`、`proposal.md`、`specs/subscription-server-and-clients/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 引入规划内精简依赖 `gopkg.in/yaml.v3` 与 `github.com/skip2/go-qrcode`。
- [x] 3. 在 `internal/state/model.go` 新增 `SubServerConfig.CertRef`，更新 `internal/state/validate.go` 与 `internal/cert/manager.go`（及对应单测）支持 `sub-server` 绑定托管证书。
- [x] 4. 实现 `internal/render/client_common.go`、`client_singbox.go`、`client_mihomo.go`、`client_uri.go` 客户端全本地化渲染层。
- [x] 5. 编写 `internal/render/client_test.go`，覆盖全协议矩阵、预设与规则优先级、`self-hosted` 镜像替换、Sing-box 1.14+ 递归禁词断言、Mihomo YAML `.mrs` 断言与 URI/Base64/QR 合规校验。
- [x] 6. 实现 `internal/subserver/server.go` 独立 HTTP/TLS 订阅守护服务（UA 协商、显式格式路由、`/rules/<token>/` 自托管与 `ETag`/防穿越、4 种 TLS/反代模式、动态证书热加载与内存缓存热刷新）。
- [x] 7. 编写 `internal/subserver/server_test.go`，覆盖 404 防护、UA 协商、显式路由、规则集缓存与 `304`/防穿越、`behind_proxy` 转发头推导、动态 `GetCertificate` 热加载与并发安全。
- [x] 8. 运行 `make sync`（如缺少生成目录）、`gofmt -l .`、`make verify`、`go test -race ./...`，勾选全部任务并提交原子 Conventional Commit（不执行 `make spec-archive` 与 `git push`）。
