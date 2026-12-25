# Design: explicit-init-port-conflict

## Context

`state.DefaultState()` 定义的真实初始化默认端口为：
- `vless_reality` (`tcp`): `443`
- `hysteria2` (`udp`): `18443`
- `anytls` (`tcp`): `28443`
- `sub-server` (`tcp`): `39481`

此前 `Service.Init` 仅检测 `VLESSPort == 0` 时的 `443/tcp` 宿主机占用并静默回退到 `14443+`，不仅违反项目禁止不透明静默行为的原则，而且遗漏了：
1. 显式传入 `VLESSPort` 时未做宿主机占用检查；
2. `hysteria2`、`anytls`、`sub-server` 初始化前未做端口占用检查；
3. 同批初始化端口在相同传输层（如 TCP `vless_reality` 与 `anytls`）上的互撞检查。

## Key Design Decisions

### 1. 保持真实默认端口不变，杜绝文案与实际不一致
本次变更不修改 `internal/state/defaults.go` 中的默认端口（`443` / `18443` / `28443` / `39481`），以免破坏已有测试、`docs/ARCHITECTURE.md` 契约及既有用户预期。CLI flag 说明和 TUI 表单 placeholder 均准确展示实际默认值（`443` / `18443` / `28443` / `39481`）。

### 2. 结构化冲突模型与前置无副作用检测
在 `internal/service/ports.go` 定义：
- `InitPortConflict`：`Target`、`DisplayName`、`Network`、`Port`、`SuggestedPort`、`Reason`（`host_in_use` | `internal_conflict`）。
- `InitPortConflictError`：承载 `Conflicts []InitPortConflict`，实现 `Error() string`，便于 CLI 与 TUI 通过 `errors.As(err, &conflictErr)` 精确提取。

`CheckInitPorts` 与 `Init` 共用内部辅助函数 `buildInitCandidatePorts` 与 `detectInitPortConflicts`：
- 先校验 `VLESSPort`、`HY2Port`、`AnyTLSPort`、`SubPort` 均在 `0..65535` 范围内；
- 构造候选端口列表（顺序固定：`vless_reality`、`hysteria2`、`anytls`，未禁用时包含 `sub-server`）；
- 先记录各传输层（`tcp` / `udp`）已占用端口集合（包含全部候选端口，避免建议端口撞上本批其他未冲突端口）；
- 依次检查每项：
  - 若同一传输层中已有**先前**候选条目占用了相同端口，标记为 `internal_conflict`；
  - 否则若 `portAvail(network, port)` 返回 `false`，标记为 `host_in_use`；
- 对每项冲突分配 `SuggestedPort`：
  - 对于 `vless_reality` 默认首选从 `14443` 起顺延探测（保留原有熟知高位段习惯）；其他目标（及 `14443..65535` 耗尽时）在安全高位端口池 `10000..60000`（以及必要时 `1024..65535` 兜底）探测空闲端口；
  - 每分配一个建议端口立即写入对应传输层的 `reserved` 集合，保证多个冲突项拿到的建议端口彼此互不碰撞且均通过 `portAvail` 实时探测。

`Init` 在**任何副作用之前**（在 `HostProber`、`Core.Install`、`SelfSign`、`Apply`、`ServiceManager` 之前）执行端口预检！
- 若 `len(conflicts) > 0 && !opts.AutoResolvePorts`：立即返回 `app.ValidationError("port_in_use", friendlyMessage, &InitPortConflictError{Conflicts: conflicts})`，零副作用（不写 `state.json`、不装内核、不生成证书、不启服务）。
- 若 `len(conflicts) > 0 && opts.AutoResolvePorts`：逐项写入 `SuggestedPort` 并向 `res.Warnings` 追加中文变更记录，然后继续正常初始化流程。

### 3. CLI 冲突输出与 JSON 信封
在 `internal/cli/init_status.go` 中：
- `sbaio init` 遇错时，若 `errors.As(err, &conflictErr)` 成立：
  - 构造包含逐条中文冲突与两条可执行命令（手动 `--*-port` 与 `--auto-ports`）的说明；
  - 非 `--json` 模式写入人类可读 stderr（通过保留 `errorHint` / 专用格式化输出，避免与 `error [port_in_use]:` 重复冗长）；
  - `--json` 模式把完整冲突详情和解决参数放入 `appErr.Message`，保持标准 JSON 错误信封 `{ok:false, error:{code:"port_in_use", message:"..."}}` 与退出码 `3`。

### 4. TUI 交互式决策闭环
- 在 `internal/tui/model.go` 的 `case initSuccessMsg:` 中，若 `errors.As(msg.Err, &conflictErr)` 成立，保存 `pendingInitOpts` 与冲突列表，调用 `m.openInitPortConflictMenu(opts, conflictErr.Conflicts)`，而非停留在红色报错提示。
- `initSuccessMsg` 新增 `Opts service.InitOptions` 字段，确保「使用建议空闲端口并继续部署」和「手动指定端口」均完整保留用户之前填写的 `HostnameTag`、`SelfSignSNI`、`NAT64DNS`、`Force`、`ConfigPath` 等全部选项。
- 菜单 3 个选项均复用统一 `m.openActionMenu`（原生支持鼠标单击、滚轮、数字快选与 Esc 取消）：
  1. 使用建议空闲端口并继续部署：将各冲突项的 `SuggestedPort` 回填到 `opts` 并置 `opts.AutoResolvePorts = true`，立即再次调用 `runInitCmd(opts)`；
  2. 手动指定端口：打开简洁表单 `openInitPortEditForm(opts, conflicts)`，预填 4 个端口（冲突项预填建议空闲端口并在标题标注「原 X 被占用」），复用 `validateOptionalPort`，提交后回写 `opts` 并置 `opts.AutoResolvePorts = false`（让服务端再次严格校验用户手填端口）；
  3. 取消部署（先自行处理端口占用）：提示安全取消并返回，不做任何宿主机修改。
- 额外注意：`m.openInitPortConflictMenu` 中如果用户选择「使用建议空闲端口」，我们在 `opts` 中既回填了 `SuggestedPort` 又置 `AutoResolvePorts: true`，这样即使在并发竞态下某建议端口刚被占走也能优雅顺延并记录告警。
