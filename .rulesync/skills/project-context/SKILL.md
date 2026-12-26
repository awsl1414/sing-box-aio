---
name: project-context
description: "快速汇总 sing-box-aio 的单一职责文档地图、双层治理结构（rulesync + openspec）与核心命令"
targets: ["*"]
---

当需要快速了解本项目上下文时，按以下结构汇总：
1. **核心文档地图（单一职责）**：
   - `README.md`：项目总览、快速开始与导航；
   - `docs/FEATURE_TREE.md`：产品功能树、协议矩阵与能力边界；
   - `docs/ARCHITECTURE.md`：系统架构、代码模块分层、`state.json` 状态模型与子系统设计；
   - `docs/ROADMAP.md`：里程碑历史、演进阶段与后续路线。
2. **Agent 配置层（rulesync，唯一真相源）**：源配置位于 `.rulesync/` 与 `rulesync.jsonc`（在线技能由 `rulesync.lock` 锁定），生成产物已忽略入库，通过 `make sync` 同步。
3. **规格治理层（OpenSpec 2.x，行为唯一真相源）**：`openspec/specs/` 存放已归档主规格，`openspec/changes/` 存放进行中变更四件套。
4. **Go 业务代码层**：Go 1.26+ 单二进制，Cobra CLI 与 Bubble Tea v2 TUI 双一等公民，共享 `internal/` 编排层，`cmd/sing-box-aio/` 仅做装配与退出码处理。
5. **常用命令**：`make sync`（同步 Agent 配置）、`make verify`（一站式门禁）、`make spec-validate`（OpenSpec 校验）、`go test -race ./...`（并发测试）。
