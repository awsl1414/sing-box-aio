## 实施清单

- [x] 1. 扩展 `state.ManagedCert` 新增向后兼容字段 `Domain` 与 `CAIssued`
- [x] 2. 在 `internal/cert` 中实现 `IsSelfSigned`、`Domain` 校验与派生、`SyncOne` 域名保护与 `NotAfter` 跳过回填
- [x] 3. 修复 `internal/render/client_common.go` 的 `resolveClientCertInfo` 托管证书 SNI 推导与公信 CA 零指纹钉扎，并核对全协议渲染路径
- [x] 4. 新增 `Service.CertSetDomain`、CLI `--domain` 与 `cert set-domain` 子命令、TUI 表单与操作菜单对等入口
- [x] 5. 修复 `internal/subserver` `/sub/<token>?format=` 与 CLI `--format` 别名对齐
- [x] 6. 补充 `cert`、`render`、`subserver`、`cli`、`tui` 离线确定性单元测试
- [x] 7. 运行 `gofmt -w .`、`make verify`、`go test -race ./...` 与 `linux/amd64` 交叉构建验证
