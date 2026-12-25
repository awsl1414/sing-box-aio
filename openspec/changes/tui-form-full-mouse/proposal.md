# Proposal: tui-form-full-mouse

## Why

全应用约 30 个多字段表单（包括初始化「自定义参数部署」、协议编辑/配置并启用、证书导入/签发/绑定、分流/规则/出口/WARP/隧道、订阅/推送、内核/覆写/卸载）均基于 `charm.land/huh/v2@v2.0.3` 构建，而上游 `huh/v2` 源码完全不处理终端鼠标事件。用户在初始化向导中无法直接用鼠标点击输入框、开关按钮（如 `安装`/`跳过`、`开启`/`不开启`、`展开高级`/`直接开始`）、下拉选项以及提交/上一步/下一步按钮，体验割裂。

同时，需要以一套统一、零特判、工程化防回退的装饰器机制一次性覆盖全站全部表单，并对全站非表单页面（欢迎引导、部署成功卡片、帮助浮层、仪表盘与其余 5 大业务页）做一次零遗漏鼠标完整性巡检。

## What Changes

- **统一可点击 `huh.Field` 装饰器引擎**（新增 `internal/tui/form_mouse.go`，协同 `forms.go` / `modals.go`）：
  - 实现 `clickableField`（完整实现 `huh.Field` 接口、透传全部方法、在 `Update`/`With*` 中保持自身包装不丢失，在 `WithPosition` 中记录 `(Group, Field, FirstField, LastField, FirstGroup, LastGroup)`）。
  - 提供 `newFormGroup(fields ...huh.Field) *huh.Group` 统一分组构造器，通过 `formMouseTheme` 将同一 `*activeForm` 的 `*formMouseState` 自动绑定到全部组与字段，零全局状态、零并发竞态、nil-safe。
  - 在 `clickableField.View()` 中精确标注零宽私有 CSI 热区：
    - 通用字段区域：`form:field:<g>:<f>`（外层包裹，点击 `*huh.Input` / `*huh.Text` 等任意区域安全聚焦对应字段）；
    - `*huh.Confirm` 双按钮胶囊：`form:confirm:<g>:<f>:yes` 与 `form:confirm:<g>:<f>:no`（不改动按钮文本与 `MarginRight(2)` 左对齐排版；点击仅通过 `tea.KeyLeft` / `tea.KeyRight` 翻转布尔值，绝不使用会触发 `NextField` 误提交的 `y`/`n`）；
    - `*huh.Select[string]` 可见选项行：`form:select:<g>:<f>:<rowIdx>`（点击时聚焦该字段并按行差发送精确 `tea.KeyDown` / `tea.KeyUp`，立即选中且绝不误提交）。
  - 将 `internal/tui/` 中除 `form_mouse.go` 外全部 `huh.NewGroup(...)` 全量迁移为 `newFormGroup(...)`，并新增 AST 静态守卫测试 `TestNoRawHuhGroupCalls`。
- **标准表单弹窗底部统一闭环操作栏**（`internal/tui/modals.go` / `forms.go`）：
  - 为 `formKindStandard` 底部新增主按钮 `modal:submit`（多步非末步显示 `"下一步 Enter"`，单步或末步显示 `"确认提交 Enter"`；先校验当前聚焦字段与组错误，未通过时停留并立即刷新错误提示，通过则调用 `NextGroup()` 推进或触发 `onSubmit`）与第 2 步及以后的次按钮 `modal:prev`（`"← 上一步"`，调用 `PrevGroup()` 安全回退并保留已填草稿）。
  - 保留 `modal:help`（`"帮助 F1"`）与 `modal:cancel`（`"取消 Esc"`），支持纯鼠标完成表单全部操作。
- **全站其他页面鼠标完整性巡检与补齐**：
  - 欢迎引导页去除与按钮重复的裸文字操作提示，统一为可点击胶囊按钮（补齐 `welcome:help` 胶囊）。
  - 帮助浮层顶部上下文页签胶囊补齐可点击跳转（`help:tab:<idx>`）。
  - 核查部署成功卡片、仪表盘及协议/证书/分流/订阅/内核全部子页热区与交互闭环。
- **全面自动化测试**（`internal/tui/form_mouse_test.go`）：
  - 新增 `TestNoRawHuhGroupCalls`、`TestInitFormFullMouseInteraction`、`TestFormSelectMouseClickAndValidationSubmit` 及欢迎页/帮助浮层页签点击验证。

### Non-Goals

- 不引入任何新的第三方 Go 依赖，严禁引入旧版 v1 路径。
- 不修改 `internal/service/`、`internal/state/`、`internal/render/` 等非 TUI 业务逻辑。
- 不逐页为表单打补丁，所有表单必须通过统一的 `newFormGroup` 装饰器架构自动获得鼠标能力。
