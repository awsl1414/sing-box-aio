# Proposal: release-installer

## Why

`sing-box-aio` 已确立“除极简 POSIX 引导脚本外全部逻辑由 Go 单二进制承担”的架构边界（见 `docs/FEATURE_TREE.md` §一 与 `docs/ARCHITECTURE.md` §1.2、§2、§6 M5）。当前仓库尚缺少面向 Linux VPS 的首次下载安装入口 `scripts/install.sh` 及其离线自动化验证脚本 `scripts/install_test.sh`，无法在主流 Linux 发行版上通过 POSIX `sh` 安全完成架构探测、SHA256 校验、原子安装 `sing-box-aio` 与 `sbaio` 软链及可选 BBR 引导。

## What Changes

### 目标

- 新增极简 POSIX 引导脚本 `scripts/install.sh`（`#!/bin/sh`、`set -eu`、`chmod +x`），兼容 Debian/Ubuntu/RHEL/CentOS/Rocky/Alma/Alpine 的 `ash`/`dash`/`bash`。
- 严格限定引导职责：仅做 OS（仅 Linux）与 CPU 架构探测（`x86_64`/`amd64` → `amd64`，`aarch64`/`arm64` → `arm64`）、下载单二进制、SHA256 完整性校验、原子落盘至 `<install-dir>/sing-box-aio`（默认 `/usr/local/bin/sing-box-aio`，权限 `0755`）、原子创建/更新 `<install-dir>/sbaio` 软链（相对目标 `sing-box-aio`）与可选独立 BBR sysctl 引导。
- 支持 CLI 参数与环境变量覆盖：`--version <tag|latest>`、`--repo <owner/repo>`（默认 `awsl1414/sing-box-aio`）、`--install-dir <dir>`、`--binary-url <url>`、`--checksum-url <url>`、`--enable-bbr`、`--dry-run`（以及 `SBAIO_*` 环境变量）；下载器兼容 `curl` 与 `wget`，校验器兼容 `sha256sum` 与 `shasum -a 256`。
- 可选 `--enable-bbr` 仅以原子方式写入独立配置文件 `/etc/sysctl.d/99-sing-box-aio-bbr.conf` 并安全调用 `sysctl --system`，绝不修改 `/etc/sysctl.conf`，在只读/容器环境下优雅降级告警。
- 新增可离线运行的 POSIX 验证脚本 `scripts/install_test.sh`（`chmod +x`），覆盖语法检查、架构与 OS 映射、默认 URL、`--dry-run` 零写入、SHA256 校验成功安装与软链创建、SHA256 不匹配拦截不覆盖旧二进制、多行校验清单与 `wget` 回退、以及 `--enable-bbr` 独立文件隔离。

### 非目标（Out of Scope）

- 不在 `scripts/install.sh` 中包含任何 `sing-box` 配置渲染、文本拼接或代理业务逻辑。
- 不修改 `go.mod`、`go.sum`、`cmd/**`、`internal/**`、`.rulesync/**`、`docs/**`、`Makefile` 或 `package.json`。
- 不实现 GitHub Actions 发布流水线或跨架构 Go 编译脚本（留待后续发布阶段统一接入）。
- 不执行 `make spec-archive`，归档由后续合并统一处理。
