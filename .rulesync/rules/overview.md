---
root: true
targets: ["cursor", "antigravity-cli", "codexcli"]
description: "sing-box-aio 项目总览与 Agent 协作规范"
globs: ["**/*"]
---

# sing-box-aio 项目总览

`sing-box-aio` 是面向 Linux VPS 的 Go 单二进制多协议代理管理、全本地化订阅与服务端分流套件（底层采用 `sing-box >= 1.14`，前瞻兼容 `1.15`）。项目使用 **rulesync** 统一管理多 AI Agent 配置，使用 **OpenSpec 2.x** 管理 Spec 驱动迭代。

## 关键文档

- 目标功能树与范围边界：`docs/FEATURE_TREE.md`
- 架构设计、状态模型与迭代路线图：`docs/ARCHITECTURE.md`

## 核心原则

- **易用优先（零门槛体验第一）**：所有功能设计、交互路径、默认参数、安装引导、TUI/CLI 排版、鼠标与键盘交互、浅/深双终端适配、权限门禁与错误恢复，均以「小白开箱即用、老手高效可控」为最高优先级；保持全局交互逻辑统一不割裂，禁止堆砌双重否定开关、裸底层报错、内部实现术语或无引导的死胡同；危险操作必须默认安全取消并提供清晰二次确认，且关键操作完成后必须给出可直接执行的下一步闭环指引。
- **中文优先（全链路中文体验）**：任何面向用户的环节均以自然、清晰、通俗的简体中文为默认语言，覆盖 TUI 界面、按钮、徽章、表单标签、上下文帮助、CLI 人类可读输出、错误原因与修复建议、安装引导提示、规则、Spec、文档与提交说明；遇到必要技术名词时采用「通俗中文 + 括号术语」过渡（如「伪装域名 (SNI)」），绝不向普通用户直接抛英文报错或生僻缩写。
- **单一配置源（Agent）**：所有 Agent 规则、技能、命令、子代理、Hook、权限与 MCP 配置只修改 `.rulesync/` 与 `rulesync.jsonc`，禁止手改生成的工具目录（如 `CLAUDE.md`、`AGENTS.md`、`.claude/`、`.cursor/`、`.codex/`、`.agents/`）。
- **Spec 优先**：新增或修改行为前，先在 `openspec/changes/` 中编写或更新变更提案（`proposal.md`、`specs/`、`design.md`、`tasks.md`），校验通过后再写代码。
- **Go 全栈优先**：除极简 POSIX `scripts/install.sh` 引导脚本外，配置渲染、订阅服务、证书自签、WARP 注册、GitLab/Telegram 集成、防火墙适配与 CLI/TUI 均由 Go 原生实现。
- **单一事实状态模型**：所有运行态配置与订阅由 `state.json` 单向渲染并经 `sing-box check` 原子校验后生效，禁止通过 `sed` 或文本拼接修改配置。
- **最小侵入原则**：防火墙仅操作独立表/链精准放行所需端口，严禁清空宿主机防火墙、关闭 SELinux 或停用既有 Web 服务。
- **Git 与工位隔离约束**：禁止在工作目录执行 `git switch`、`git checkout <branch>` 等切换当前分支的操作；禁止未经用户显式授权执行 `git push` 或任何远端发布动作。
- **统一验证**：完成任何改动后，运行 `make verify`（Agent 同步检查 + OpenSpec 全面校验 + Go 静态检查与测试）。

## 语言约定

- 面向用户的全部输出与文案（TUI 界面、按钮、状态徽章、表单、帮助页、CLI 人类输出、错误与权限提示、安装脚本引导）以及规则、Spec、文档、提交说明一律**中文优先**。
- 代码标识符、CLI 命令名/子命令/flag、文件路径、协议标准字段及 `--json` 机器键名保持英文。
