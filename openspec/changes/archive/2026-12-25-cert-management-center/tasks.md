# Tasks: cert-management-center

- [x] 编写 `openspec/changes/cert-management-center/` 变更产物（`.openspec.yaml`、`proposal.md`、`specs/cert-management-center/spec.md`、`design.md`、`tasks.md`）
- [x] 实现 `internal/cert/selfsign.go`：ECDSA P-256 自签证书生成、原子落盘（`0644`/`0600`）、`CertSHA256` 与 `PubKeySHA256` 计算
- [x] 实现 `internal/cert/validate.go`：PEM 证书链解析、`tls.X509KeyPair` 校验、过期/降级覆盖拦截与 Hysteria-2 禁用 Ed25519 校验
- [x] 实现 `internal/cert/s3_sigv4.go`：纯 Go AWS S3 Signature V4 `GET`/`HEAD` 请求签名（虚拟主机样式与路径样式）
- [x] 实现 `internal/cert/fetcher.go`：`local` / `http` / `webdav` / `s3` 多源拉取器、HTTPS 强制与 ETag 增量跳过
- [x] 实现 `internal/cert/manager.go`：`ResolveCertRef`、`InspectTag`、`ListStatus`（14 天预警）、`ImportLocal`、`ImportRemote`、`SyncOne`/`SyncAll`、`Bind`/`Remove`/`BoundTargets`/`IsBoundToHysteria2`
- [x] 编写 `internal/cert/cert_test.go` 表驱动单元测试并覆盖所有正常路径、安全拦截与远端故障回退场景
- [x] 运行 `gofmt -l .`、`make verify` 与 `go test -race ./...` 全部通过（不执行 `make spec-archive`）
