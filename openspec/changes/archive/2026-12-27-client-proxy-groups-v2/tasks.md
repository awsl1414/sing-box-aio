# 任务清单：client-proxy-groups-v2

- [x] 创建 `openspec/changes/client-proxy-groups-v2/` 变更四件套并通过 `make spec-validate`
- [x] 更新 `internal/render/client_common.go`：正名 `ClientGroupDirect`、新增 `ClientGroupFinal` 与 `hasRejectRule`
- [x] 更新 `internal/render/client_mihomo.go`：接入 `🎯 国内直连`、独立 `🐟 漏网之鱼` 与按需 `🛑 广告拦截`
- [x] 更新 `internal/render/client_singbox.go`：接入 `🎯 国内直连`、独立 `🐟 漏网之鱼` 与 `route.final`
- [x] 更新 `docs/FEATURE_TREE.md`、`internal/render/client_test.go`、`internal/tui/logs_sub_wrap_test.go` 并补齐表驱动断言
- [x] 运行全套校验（`gofmt`、`make spec-validate`、`make sync`、`make verify`、`go test -race ./...`、`gopls check`、`linux/amd64` 编译与双核真机校验）
- [x] 提交全部变更到本地分支（不归档、不推送）
