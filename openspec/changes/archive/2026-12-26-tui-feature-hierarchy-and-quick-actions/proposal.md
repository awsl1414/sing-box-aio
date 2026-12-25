# Change Proposal: 全站功能点展示级别分级（L1/L2/L3）与高频常用功能直达优化

## Why

当前 6 大业务视图虽然已完成全终端满屏布局与左侧竖排二级导航重构，但操作入口仍然普遍采用「所有高频与低频动作统统收进单个 `快捷操作 a` 菜单」的扁平隐藏设计：

- 新手与日常用户打开仪表盘后，看不到当前订阅的**分流档位**与通用订阅链接，也无法一键复制订阅、切换分流档位、重载服务或发起网络体检。
- 在「协议与端口」「证书中心」「分流与隧道」「订阅与通知」「内核与维护」中，最常执行的编辑参数、换随机端口、导入/签发证书、绑定服务、同步规则集、开关去广告、切换兜底策略、重载/重启/校验/刷新日志/导出备份等高频安全动作都被藏在菜单里，增加了心智负担与按键层级。
- 窄屏卡片下如果直接横排多个直出按钮，缺少统一的自动折行工具栏原语，容易导致按钮被截断或鼠标热区错位。

## What Changes

1. **在 `internal/tui/layout.go` 建立统一 L1/L2/L3 展示规范与自动折行工具栏原语**：
   - 新增 `renderToolbarWrap(maxW int, btns ...string) string`，按终端视觉列宽原子折行排列胶囊按钮，保证窄屏不截断按钮、不破坏私有 CSI 鼠标热区标记。
   - 保持 `btnPrimary`（每区唯一主动作）与 `btnSecondary`（高频次动作）作为 L1 直出按钮原语，中低频专业配置收口至 `更多操作 a`（L2），破坏性操作隔离在菜单并经默认取消确认框保护（L3）。
2. **6 大业务视图逐页落地 L1 高频直出按钮与热区/快捷键**：
   - **1 仪表盘**：订阅卡片直显通用订阅链接与当前分流档位（含去广告状态）；新增 `dash:copy`（`c`）、`dash:sub`、`dash:preset`、`dash:reload`、`dash:doctor`（`d`）、`dash:menu`（`a`）。
   - **2 协议与端口**：主按钮随选中协议状态动态切换（`配置并启用 Space` / `启停切换 Space`）；直出 `proto:edit`（`e`）、`proto:randport`、`proto:menu`（`a`）。
   - **3 证书中心**：直出 `cert:add`（精简添加/导入子菜单）、`cert:bind`、`cert:sync`、`cert:menu`（`a`）。
   - **4 分流与隧道**：侧边栏首项由「分流预设」更名为「分流档位」；各子页按需直出 `route:adblock`、`route:final`、`route:ipmode`、`route:rs:sync`、`route:rs:source`、`route:add`、`route:warp`、`route:tunnel` 与 `route:menu`（`a`）。
   - **5 订阅与通知**：左栏直显当前分流档位与去广告状态；直出 `sub:copy`（`c`）、`sub:preset`（弹出三档选择并在切换后自动刷新预览）、按启用状态条件直出 `sub:push`、以及 `sub:menu`（`a`）。
   - **6 内核与维护**：各子页直出 `core:reload`、`core:restart`、`core:check`、`core:upgrade`、`core:logs`、`core:api`、`core:export`、`core:override` 与 `core:menu`（`a`）；停服与卸载保留在 L3 二次确认保护中。
3. **同步帮助文案、底栏提示与回归测试**：
   - 更新 `internal/tui/help.go` 与 `internal/tui/model.go` 底栏提示，统一「分流档位」「更多操作 a」口径。
   - 在 `internal/tui/layout_test.go` 与 `internal/tui/mouse_test.go` 扩充全尺寸布局、自动折行、热区命中、档位切换与 L3 安全确认回归测试。
   - 本次变更严禁修改 `internal/render/`。
