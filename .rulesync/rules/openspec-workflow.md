---
root: false
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "OpenSpec 2.x 规格驱动迭代与归档规范"
globs: ["openspec/**"]
---

# OpenSpec 迭代规范

本项目通过 **OpenSpec 2.x** 维护活文档（Living Specs），自然语言统一使用简体中文，保留 OpenSpec 要求的英文结构标题与 `SHALL` / `MUST` 关键词：

| 目录 | 职责与要求 |
|---|---|
| `openspec/specs/` | 已交付并归档的系统级主规格（行为唯一真相源） |
| `openspec/changes/<change-name>/` | 进行中的变更四件套：`proposal.md`（必含 `## Why` 与 `## What Changes`）、`specs/<capability>/spec.md`（必含非占位 `## Purpose`）、`design.md`、`tasks.md` |
| `openspec/changes/archive/` | 已归档历史迭代记录 |

## 门禁约定

- 阶段顺序参考 `docs/ROADMAP.md`，提案对照 `docs/FEATURE_TREE.md` 与 `docs/ARCHITECTURE.md` 划清范围与非目标。
- 变更起草与调整后运行 `make spec-validate`，确保格式、严格模式与归档规格均通过。
- 仅在代码实现完成、`make verify` 通过且 `tasks.md` 全部勾选后，方可执行 `make spec-archive CHANGE=<change-name>` 合并进主规格。
