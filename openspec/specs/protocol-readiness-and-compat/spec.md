# protocol-readiness-and-compat Specification

## Purpose

建立全系统统一的协议就绪度与启用边界规范，消除未经配置即可启用死节点与静默证书回退行为，并修复默认 kTLS、Hysteria2 gecko 混淆与 TUIC-v5 认证超时导致的真实客户端连通性故障。

## Requirements

### Requirement: 实测连通性默认值与兼容性安全边界
系统 SHALL 在默认初始化与配置渲染中避免已知会导致真实客户端超时或性能降级的配置组合。

#### Scenario: 初始化默认关闭 kTLS
- **WHEN** 用户执行 `Service.Init` 且未显式传入 `EnableKTLS=true`
- **THEN** `state.Server.KTLSEnabled` MUST 保持为 `false`
- **AND** 即使全局显式开启 `KTLSEnabled=true`，`anytls` 与 `vless_httpupgrade_ech` 的服务端入站 TLS 配置 MUST NOT 输出 `kernel_tx` 或 `kernel_rx`

#### Scenario: Hysteria2 默认无混淆且 Mihomo 跳过不支持的 gecko 节点
- **WHEN** 调用 `state.DefaultState()` 生成初始状态
- **THEN** `Hysteria2.Obfs.Type` MUST 为空字符串 `""`
- **AND** 当用户显式将 `Hysteria2.Obfs.Type` 设为 `"gecko"` 时，Mihomo YAML 渲染 MUST 跳过该不兼容节点且不包含 `obfs: gecko`，而 sing-box 客户端渲染 MUST 保留该 `gecko` 节点

#### Scenario: TUIC-v5 跨境 UDP 认证超时放宽
- **WHEN** 渲染 `tuic_v5` 服务端入站配置
- **THEN** `auth_timeout` MUST 为 `"10s"` 且 `heartbeat` MUST 保持 `"10s"`

### Requirement: 统一协议就绪度模型与禁止静默证书回退
系统 SHALL 提供单一事实源 `protocol.CheckReadiness` 对 8 大协议进行前置边界检查，并在配置渲染阶段拒绝不合法的空证书/自签证书回退。

#### Scenario: naive 强依赖真实域名证书
- **WHEN** `naive` 的 `cert_ref` 为空、为 `"self_signed"` 或未存在于 `certificates.providers` / `certificates.managed`
- **THEN** `CheckReadiness` MUST 返回 `Status="needs_config"` 且 `Ready=false`、`NeedsDomainCert=true`
- **AND** `BuildServerInbounds` MUST 拒绝构建并返回校验错误，严禁静默回退内置自签证书

#### Scenario: vmess_ws 严禁裸开明文直连节点
- **WHEN** `vmess_ws` 满足 `TLS == false && CDNHost == ""`（或 `TLS == true` 但 `cert_ref` 为空/不存在）
- **THEN** `CheckReadiness` MUST 返回 `Status="needs_config"` 且 `Ready=false`
- **AND** 当配置了有效 `cdn_host` 或启用 TLS 且显式绑定有效 `cert_ref` 时，`CheckReadiness` MUST 返回 `Ready=true`

#### Scenario: vless_httpupgrade_ech 必须显式绑定有效证书
- **WHEN** `vless_httpupgrade_ech` 的 `cert_ref` 为空或引用不存在
- **THEN** `CheckReadiness` MUST 返回 `Status="needs_config"` 且 `Ready=false`
- **AND** `BuildServerInbounds` MUST 拒绝构建并返回校验错误，严禁静默回退内置自签证书

#### Scenario: 证书算法合规校验
- **WHEN** `hysteria2` 引用的证书（Provider `key_type` 或本地可读托管证书公钥）为 Ed25519
- **THEN** `CheckReadiness` MUST 标记对应检查项未满足且返回 `Ready=false`

### Requirement: 服务层与 CLI 启用拦截及一步配置启用闭环
服务层与 CLI SHALL 复用 `protocol.CheckReadiness`，拦截未就绪协议的裸启用，并支持 `proto set --enable` 一步配置并启用。

#### Scenario: 未就绪协议调用 ProtoEnable / CLI proto enable 被拒绝
- **WHEN** 对未配置前置条件的 `naive`、`vmess_ws` 或 `vless_httpupgrade_ech` 执行 `ProtoEnable` 或 `sbaio proto enable`
- **THEN** 服务层 MUST 返回包含 `*ProtocolReadinessError` 的 `protocol_not_ready` 校验错误（退出码 `3`），且状态文件中 `Enabled` MUST 保持 `false`
- **AND** CLI 人类模式 MUST 输出中文缺失项清单与可直接复制执行的 `sbaio proto set ... --enable` 引导命令，`--json` 模式 MUST 输出合法 JSON 错误信封

#### Scenario: proto set --enable 一步配置并启用
- **WHEN** 用户执行 `sbaio proto set vmess_ws --cdn-host example.com --tls --cert-ref self_signed --enable`
- **THEN** 系统 MUST 在单次原子校验与应用流程中保存配置并置 `Enabled=true`

#### Scenario: proto list 区分三态
- **WHEN** 用户执行 `sbaio proto list`
- **THEN** 列表 MUST 明确区分 `已启用`、`可启用` 与 `待配置` 三种状态，并展示缺失提示或兼容说明

### Requirement: TUI 三态展示、条件清单与配置启用引导
TUI 协议页面 SHALL 清晰呈现协议三态、前置条件清单与客户端兼容性，并在用户尝试启用 `待配置` 协议时提供一站式引导。

#### Scenario: 协议列表三态徽章与详情清单
- **WHEN** 渲染 TUI 协议与端口页面
- **THEN** 列表 MUST 使用绿色 `已启用`、灰色 `可启用`、黄色 `待配置` 徽章
- **AND** 右侧详情卡片 MUST 展示「启用条件」（`✓`/`✗`）与「客户端兼容」说明

#### Scenario: 待配置协议启用引导分流
- **WHEN** 用户在 `naive` 且当前无任何真实域名证书时按下启用快捷键或点击启用
- **THEN** TUI MUST 弹出引导菜单并提供跳转到「3 证书中心」的选项，不得直接裸启
- **WHEN** 用户在 `vmess_ws`、`vless_httpupgrade_ech` 或已有真实域名证书的 `naive` 上触发启用
- **THEN** TUI MUST 弹出「配置并启用 · <协议名>」表单（含已有证书下拉选择器），提交后一步保存并启用
