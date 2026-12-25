# Design: L1/L2/L3 功能展示层级与高频直达原语

## 1. 统一三级展示规范

| 级别 | 定位 | 承载形式 | 典型动作 | 安全边界 |
| :--- | :--- | :--- | :--- | :--- |
| **L1** | 高频常用安全操作 | 卡片/工作区底部直出胶囊按钮（`renderToolbarWrap`）：每区唯一 `btnPrimary` 主动作 + 1~3 个 `btnSecondary` 高频次动作 | 复制订阅链接、切换分流档位、重载配置、编辑参数、换随机端口、导入/签发/绑定/同步证书、开关去广告、切兜底策略、刷新日志、导出备份 | 全部支持鼠标单击与快捷键；写操作统一遵守 `busyWrite` 写锁防重入 |
| **L2** | 中低频专业配置项 | 统一收口于 `更多操作 a` 动作菜单（保留完整专业能力不阉割） | 端口跳跃、证书定时调度、规则集自动刷新周期、服务端口/TLS 设置、GitLab/Telegram 凭据配置、内核指定版本安装、导入恢复 | 不占据首屏视觉焦点，保持主界面清爽 |
| **L3** | 高危/破坏性操作 | 仅置于菜单（或受保护的 `Del`）且必须经过默认选中「取消」的安全确认框 | 停止服务、安全卸载、删除证书/规则/外部出口、覆盖导入配置、重置协议凭据、轮换订阅 Token | 绝不放在误触即发的一键直出按钮位 |

## 2. 自动折行工具栏原语 (`renderToolbarWrap`)

在 `internal/tui/layout.go` 新增：

```go
func renderToolbarWrap(maxW int, btns ...string) string
```

- 按 `toolbarGap`（2 列空格）计算视觉列宽（`lipgloss.Width` 对私有零宽 CSI Hitbox 标记返回真实宽度）。
- 当追加下一个按钮会超出 `maxW` 且当前行已有至少 1 个按钮时，自动换行。
- 每个按钮作为原子单元，绝不在按钮中间截断文字或拆断 hit marker。
- `renderSidebarWorkspace` 侧边栏下方的 `actionBtn` 统一为 `btnSecondary("更多操作 a")`，把主视觉权重让给右侧当前子页的 L1 主操作胶囊。

## 3. 共享快捷选择器

- **`openQuickPresetMenu()`**：复用 `openActionMenu`，供仪表盘 `dash:preset` 与订阅页 `sub:preset` 共同调用，展示「极简 (minimal) / 均衡推荐 (balanced) / 精细全分组 (full)」三档并标记当前生效项。选中后异步调用 `svc.RoutePresetSet` 并触发全量快照刷新，从而自动调用 `refreshSubPreview()` 更新右侧订阅预览。
- **`openCertAddMenu()`**：供证书中心 `cert:add` 调用，精简聚合「ACME / Origin CA 自动签发」「导入本地证书文件」「导入远端托管证书」「重新生成内置安全证书」4 个高频添加入口。
- **`pushSubscriptionFromSubView()`**：当订阅页检测到 GitLab 或 Telegram 任一启用时直出 `sub:push`：单通道启用直接推送，双通道同时启用弹出精简选择菜单（GitLab / Telegram / 全部）。

## 4. 关键布局与兼容性权衡

- **仪表盘高度与等高齐平**：保持既有 2×2 网格与 `renderSplitPanes` 等高机制，在「已启用协议与端口」卡片底部通过 `pinBottomInCard` 放置 `renderToolbarWrap` 行动栏，既保持首行/末行边框全宽齐平，又能在 `80×24` 窄屏与 `220×52` 超宽屏间优雅折行与展开。
- **运行日志视口扣除**：`coreSubLogs` 底部增加 `刷新日志` 按钮栏后，`renderCore` 与 `syncViewports` 统一增加 `extraChromeLines`（+2 行），确保超长日志绝不挤出底栏。
- **订阅页二维码居中与零重复标题**：左栏新增「分流档位」与折行按钮栏后，`headerUsed` 仍通过实际 `lipgloss.Height` 计算剩余高度，保证 `160×44` 与 `220×52` 下二维码依旧水平居中且完整订阅 URL 零截断。
- **严禁触碰 `internal/render/`**：所有配置与订阅渲染逻辑保持原样只读调用。
