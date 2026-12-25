# Design: tui-views-beginner-ux-overhaul

## 架构要点

本变更完全基于 Wave 1 已交付的设计系统底座（`theme.go`、`forms.go`、`help.go`、`messages.go`、`model.go`），只重构 6 个业务视图、`help.go` 文案、`model.go` 极小挂载钩子与 `tui_test.go`。

### 1. 小白欢迎引导页与成功闭环（`view_dashboard.go` + `model.go` 最小钩子）
- 在 `Model` 增加 `welcomeCursor int` 字段（0 = `★ 一键极速部署（推荐，全自动零配置）`，1 = `⚙ 自定义参数部署（进阶）`）。
- 极速部署调用 `m.runInitCmd(opts)`：通过 `m.beginBusy` 启动 5 步居中进度卡片；异步执行 `m.svc.Init(ctx, opts)` 成功后只读加载 `state.json`（优先 `res.StatePath`，回退 `m.statePath`），复用 `service.ResolveSubscriptionURL(st)` 与 `render.RenderQRCode(subURL)` 构建 `initSuccessMsg` 并返回。
- `renderInitSuccessCard` 委托给 `view_dashboard.go` 渲染：中文协议名与端口（由 `m.rawState`/`m.protocols` 解析）、黄色警告框（若含 443 自动避让提示则附安心说明）、完整可复制订阅链接、终端二维码（当 `m.height < 32` 时优雅降级为「终端高度不足，按 s 全屏查看二维码」）、3 步客户端导入指引。
- `handleKeyPress` 在 `m.initSuccess != nil` 时新增 `s` 分支，关闭成功卡片并直达 `viewSubscription`（同时调用 `m.refreshSubPreview()`）。

### 2. 动作菜单统一与危险操作确认
- 全部 6 视图以 `a` 打开 `m.openActionMenu(...)`，以中文标签 + 简短中文描述展示全部能力，替换 69 个冲突单字母键。
- 仅保留零冲突直达键：
  - `viewDashboard`（未初始化）：`↑/↓` 切换 2 个主按钮，`Enter` 执行，`d` 只读体检，`a` 快捷菜单；
  - `viewDashboard`（已初始化）：`Enter` 跳转订阅/二维码，`a` 快捷操作菜单；
  - `viewProtocols`：`↑/↓` 选行，`Enter`/`Space` 启停，`e` 编辑，`a` 更多操作（含重置凭据、随机端口、添加/移除跳跃端口）；
  - `viewCerts`：`↑/↓` 选行，`Backspace`/`Delete` 安全删除，`a` 证书操作（含重新生成自签、添加/删除 Provider、本地/远端导入、同步、定时周期、绑定、重载、删除）；
  - `viewRouting`：`←/→`（`h/l`）切 6 子页，`↑/↓` 选行，`Backspace`/`Delete` 安全删除规则或出口，`a` 更多操作（按当前子页优先列出最相关操作）；
  - `viewSubscription`：`←/→`（`h/l`）/ `Space` / `Enter` 切换订阅格式，`↑/↓` 滚动预览，`a` 订阅与推送菜单（启停服务、改端口、配置 TLS、轮换令牌、GitLab/Telegram 配置与推送、切换直链 token/QR）；
  - `viewCore`：`←/→`（`h/l`）切 4 子页，`↑/↓` 滚动，`a` 内核与维护菜单（启/停/重启/重载/静态校验/刷新日志/升级安装/配置 API/导入导出/编辑覆写/安全卸载）。
- 全部高危动作经 `openConfirmDialog(..., defaultYes=false)` 二次确认；卸载采用 3 项单选 + 二次确认；未绑定证书删除仅确认 1 次。

### 3. `huh.Group.WithHideFunc` 条件表单
- 自定义初始化向导：基础组（名称/安装/订阅/展开高级）→ 高级组（SNI/端口/IPv6 兼容）→ DNS64 组（高级且开启兼容）→ 覆盖组（仅 `!m.uninitialized` 时附加）。
- 外部出口表单：基础组（Tag/类型/地址/端口/前置出口）+ 6 个按 `obType` 显隐的协议专属组，TLS 改为正向「验证 TLS 证书」开关。
- 证书 Provider、远端导入、WARP、协议编辑（基础 + 可选展开进阶）、GitLab/Telegram（开关控制凭据组 + 已配置重填 Token 提示）全部完成条件收口。

### 4. 视觉与帮助一致性
- 统一表格列宽计算 `padVisualRight`，彻底替换 `fmt.Sprintf("%-Ns", ...)`。
- 统一中文状态词：`运行中`/`已停止`、`已启用`/`已禁用`、`正常`/`预警`/`异常`、`已缓存`/`未缓存`。
- `help.go` 注册 6 个业务页、欢迎引导页以及核心表单专属 `helpSpec`（全部零内部代码术语）。
