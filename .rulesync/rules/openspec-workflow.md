---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "OpenSpec 2.x 迭代与规格管理规范"
globs: ["openspec/**"]
---

# OpenSpec 迭代规范

本项目使用 **OpenSpec 2.x** 管理功能演进与活文档（Living Specs），所有提案、规格与任务文案均统一使用简体中文：

- `openspec/specs/`：当前已交付并归档的系统规格（单一事实源）。
- `openspec/changes/<change-name>/`：进行中的变更提案，包含：
  - `proposal.md`：背景、目标、范围与非目标（必须包含 `## Why` 与 `## What Changes` 标准章节）
  - `specs/<capability>/spec.md`：相对主规格的增量（Delta Spec，必须包含非占位的 `## Purpose` 章节）
  - `design.md`：关键技术设计与权衡
  - `tasks.md`：可勾选的实施任务清单
- `openspec/changes/archive/`：已归档的历史迭代记录。

## 操作约定

- 迭代顺序与阶段目标参考 `docs/ROADMAP.md`。
- 每次变更完成后运行 `make spec-validate` 确保格式、严格模式与归档规格均合规。
- 只有代码实现、测试通过且 `tasks.md` 全部勾选后，才允许执行 `make spec-archive CHANGE=<change-name>` 将增量合并进 `openspec/specs/`。
