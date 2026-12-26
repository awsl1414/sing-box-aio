# Tasks

- [x] 1. OpenSpec 提案与严格校验通过（`make spec-validate`）
- [x] 2. P0：迁移 `gopkg.in/yaml.v3` → `go.yaml.in/yaml/v3`，删除 `client_mihomo.go` 不可达 `gecko` 分支
- [x] 3. P1：合并 `ProtoSet`、`SubServerSetTLS`、`NewWiredService`、`ProtoEnable`、`PortSet`、`CertReload` 与 `setProtocolEnabledState`，更新全部调用方与测试
- [x] 4. P1：收敛外部出口规范键（`pre_shared_key`、顶层 `Password`、`obfs` 对象、`tls` 对象），移除渲染期静默剥离并改为 `state.ValidateExternalOutbound` 显式拒绝
- [x] 5. P1：清除 `mapACMEKeyType` 冗余分支、`schema_version == 0` 隐式迁移、`sub_server` 归一、`proto enable --random` 双 Flag，统一删除子命令主命令为 `del`（`type theme = uiTheme` 按协调者决议留待 Wave 3 `b40-tui-polish-theme-and-consistency` 与 `view_dashboard.go:1084` 一并清除）
- [x] 6. P2：`RenderShareLinks` 跳过 Hysteria2 `gecko` 并为 NaiveProxy QUIC 输出 `naive+quic://`，同步更新测试
- [x] 7. 全量门禁校验（`gofmt -w .`、`make spec-validate`、`make verify`、`go test -race ./...`、Linux amd64 构建）与本地提交
