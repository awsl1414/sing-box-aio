---
name: project-context
description: "快速汇总 sing-box-aio 的规划文档、双层治理结构（rulesync + openspec）与核心命令"
targets: ["*"]
---

当需要快速了解本项目上下文时，请总结以下内容：
1. **架构与功能规划**：查看 `docs/FEATURE_TREE.md`（目标功能树与边界）与 `docs/ARCHITECTURE.md`（架构设计、state.json 模型、CLI/TUI 与 M0–M5 路线图）。
2. **Agent 管理层（rulesync）**：配置源位于 `.rulesync/` 与 `rulesync.jsonc`（在线技能由 `rulesync.lock` 锁定），生成产物已写入 `.gitignore`，通过 `make sync` 按需同步。
3. **项目迭代层（openspec）**：查看 `openspec/specs/`（已归档主规格）与 `openspec/changes/`（进行中变更）。
4. **Go 业务代码层**：遵循 `cmd/sing-box-aio/` 与 `internal/` 职责分层（按 OpenSpec 变更逐步交付）。
5. **统一校验入口**：`make verify`。
