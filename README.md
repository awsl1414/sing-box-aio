# sing-box-aio

面向 Linux VPS 的 **Go 单二进制**多协议代理部署、全本地化订阅与服务端分流套件（基于 `sing-box >= 1.14`，前瞻兼容 `1.15` 零弃用规范）。

本项目采用双层工程治理架构：**Agent 管理（`rulesync`）+ Spec 驱动迭代（`OpenSpec 2.x`）**。

## 核心文档

- [docs/FEATURE_TREE.md](docs/FEATURE_TREE.md)：目标功能树、协议矩阵与范围边界
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)：系统架构、`state.json` 模型、CLI/TUI 命令树与 M0–M5 迭代路线图

## 快速开始（工程治理与迭代）

```bash
make install          # 1. 安装 rulesync 与 openspec
make skills-install   # 2. 按 rulesync.lock 拉取在线 GitHub 技能
make sync             # 3. 生成各 AI 工具的本地配置（已写入 .gitignore）
make verify           # 4. 一站式校验（Agent + OpenSpec + Go）
```

> 运行 `make` 或 `make help` 查看全部常用命令。

## 治理结构

- **Agent 管理（`rulesync`）**：只修改 `.rulesync/` 与 `rulesync.jsonc`，运行 `make sync` 同步到 Claude Code / Cursor / Antigravity CLI / Codex CLI，运行 `make check` 防止漂移；通过 `.worktreeinclude` 确保新建 git worktree 的 worker 自动继承所有被忽略的 Agent 配置与 OpenSpec 技能。
- **项目迭代（`OpenSpec 2.x`）**：每轮需求遵循 `提案（proposal）→ 增量规格（Delta Spec）→ 设计（design）→ 任务（tasks）→ 编码与测试 → make verify → 归档（make spec-archive）`。
- **业务代码（Go）**：按 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) 的 M1–M5 里程碑经 OpenSpec 提案逐步交付至 `cmd/sing-box-aio/` 与 `internal/`。
