# Tasks: tui-views-beginner-ux-overhaul

- [x] 1. 编写 OpenSpec 变更提案、规格、设计与任务清单
- [x] 2. 在 `internal/tui/model.go` 补充最小欢迎页光标、中文顶栏状态徽章与成功卡片 `s` 跳转钩子
- [x] 3. 在 `internal/tui/help.go` 更新 6 页与欢迎页帮助文案，并补充核心表单专属 `helpSpec`
- [x] 4. 重构 `internal/tui/view_dashboard.go`：小白欢迎引导页、一键极速部署进度卡片、两步正向自定义表单、「部署成功 · 立即连接」卡片与仪表盘动作菜单
- [x] 5. 重构 `internal/tui/view_protocols.go`：动作菜单化、CJK 对齐、中文状态徽章、基础/进阶条件编辑表单与重置凭据确认框
- [x] 6. 重构 `internal/tui/view_certs.go`：动作菜单化、CJK 对齐、中文徽章、Provider/远端导入条件表单与按绑定状态智能删除确认
- [x] 7. 重构 `internal/tui/view_routing.go`：动作菜单化、CJK 对齐、中文徽章、外部出口 7 协议条件分组表单、WARP 条件表单与删除确认
- [x] 8. 重构 `internal/tui/view_subscription.go`：突出订阅链接+二维码+格式切换主路径、动作菜单收口推送与运维操作、Token 提示与高危确认
- [x] 9. 重构 `internal/tui/view_core.go`：动作菜单化、中文徽章、停服确认、覆盖导入确认、3 项单选安全卸载流程
- [x] 10. 更新并扩充 `internal/tui/tui_test.go` 全面回归测试（欢迎部署闭环、浅/深双主题、防透传、表单 F1 零丢失、动作菜单、确认框默认取消）
- [x] 11. 运行 `gofmt`、`make sync`、`make verify`、`go test -race ./...` 与 Linux amd64/arm64 交叉编译验证
- [x] 12. 勾选全部任务并提交原子 Conventional Commit
