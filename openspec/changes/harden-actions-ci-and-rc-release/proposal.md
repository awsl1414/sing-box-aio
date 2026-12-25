## Why

推送 `dev @ b06819f` 至 GitHub 后，首个 Ubuntu Linux CI（Run `51803712880`）暴露了 `TestDoctorCLIJSONAndHuman` 直接读取宿主机 `/proc/sys/net/ipv4/tcp_congestion_control` 导致的跨平台测试隔离缺陷（Azure Ubuntu 默认 `cubic` + `fq_codel`，macOS 因缺少 `/proc` 走 mock 而通过）。同时，在发布首个 RC 预发布版本（`v0.1.0-rc.1`）前，CI 与 Release 流水线尚缺少 `gofmt` 检查、真实 `sing-box >= 1.14` 二进制 `sing-box check` 零弃用门禁、`actionlint` 校验、预发布 tag 自动识别（`--prerelease`）、幂等重跑上传（`--clobber`）、`install.sh` 产物端到端冒烟验证与 Dependabot 自动更新配置。

## What Changes

- **修复 Linux CI 单测环境隔离**：
  - 在 `internal/service.Deps` 增加 `SysRootDir string`，并在 `Service.Doctor` 中将其透传至 `sys.DoctorOptions.RootDir`（调用方未显式指定时生效）。
  - 在 `internal/cli/poornet_doctor_test.go`（`TestDoctorCLIJSONAndHuman`）与 `internal/service/poornet_doctor_test.go` 中注入隔离的 `t.TempDir()` 与模拟 `/proc` 文件，消除对宿主机 Linux `/proc` 的任何隐式依赖。
- **新增真实 `sing-box check` 零弃用集成测试**：
  - 新增 `internal/render/singbox_live_test.go`，当环境变量 `SING_BOX_BIN` 指定可执行文件或 `PATH` 中存在 `sing-box` 时执行；本地缺失时优雅 `t.Skip`；显式指定 `SING_BOX_BIN` 但不可执行时直接 `t.Fatalf` 确保 CI 门禁绝不静默跳过。
  - 覆盖服务端主力 3 协议、服务端全 8 协议（含 Hy2 Brutal `50/100`、NAT64 DNS64、WARP endpoint、外接 WireGuard endpoint + `detour` 链、`server_rules`、`custom_override`）以及客户端 Sing-box 矩阵（主力 3 协议、`cdn_addresses` 多优选展开、`output_ip_mode=both` 分栈隔离、`client_ipv6=false`/`true`、Hy2 Brutal；排除官方无 CGO Linux 二进制不支持的 `naive` 出站）。
- **补齐 GitHub Actions CI/Release 与 Dependabot 基础设施**：
  - 强化 `.github/workflows/ci.yml`：新增 `workflow_dispatch`、`gofmt -l .` 检查、下载并校验官方 `sing-box 1.14.11` 的真核零弃用门禁、编译产物配合 `scripts/install.sh` 的端到端安装冒烟测试以及 `actionlint` 校验作业。
  - 升级 `.github/workflows/release.yml`：`verify` 作业补齐 `gofmt` 与真实 `sing-box 1.14.11 check` 门禁；`release` 作业自动识别含 `-` 的预发布 tag 并附带 `--prerelease`、发布 `dist/install.sh`、在发布前执行 `scripts/install.sh` 真二进制安装冒烟验证并校验 `sbaio version --json`、使用 `--clobber` 支持幂等重跑。
  - 新增 `.github/dependabot.yml`：为 `gomod`、`npm` 与 `github-actions` 配置每周更新检查并限制并发 PR 上限为 5。

## 目标

- 确保 `sbaio doctor` 相关单测在 macOS 与 Ubuntu/Azure Linux 等任意宿主机内核配置下 100% 确定性通过。
- 在 CI 与 Release 发布前以真实 `sing-box 1.14.11` 内核强制校验服务端与客户端渲染产物的零弃用合规性。
- 让 `v*-rc.*`、`v*-beta.*`、`v*-alpha.*` 等预发布 tag 可安全、幂等地发布并附带经冒烟验证的 `install.sh` 与校验清单。

## 非目标（Out of Scope）

- 不修改 `go.mod`、`go.sum`、`scripts/**`、`.rulesync/**`、`docs/**` 与 `Makefile`。
- 不在官方无 CGO Linux `sing-box` 二进制下测试 `naive` 客户端出站（避免缺失 `cronet` 库误报）。
- 不改变既有 `sing-box-aio` 运行态 `state.json` 模型、CLI 命令契约或配置渲染语义。
