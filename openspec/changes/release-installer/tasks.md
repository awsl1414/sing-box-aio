# Tasks: release-installer

- [x] 1. 创建 OpenSpec 变更产物（`proposal.md`、`specs/release-installer/spec.md`、`design.md`、`tasks.md`）。
- [x] 2. 编写极简 POSIX 安装引导脚本 `scripts/install.sh`（`chmod +x`），支持 OS/架构探测、参数与环境变量覆盖、`curl`/`wget`、SHA256 校验、原子安装与 `sbaio` 软链及可选独立 BBR 引导。
- [x] 3. 编写离线 POSIX 验证脚本 `scripts/install_test.sh`（`chmod +x`），覆盖语法检查、架构映射、`--dry-run` 零写入、SHA256 成功安装与失败不覆盖、`wget` 回退与 BBR 隔离。
- [x] 4. 运行验证：`sh -n scripts/install.sh && sh scripts/install_test.sh`（及可选 `dash -n`、`shellcheck -s sh`）。
- [x] 5. 运行 `make verify` 确保 Agent 同步、OpenSpec 全面校验与 Go 检查/测试全绿。
- [x] 6. 在当前分支提交原子 Conventional Commit（`feat(m5): 实现极简 POSIX 安装引导脚本 scripts/install.sh`），保持工作树干净。
