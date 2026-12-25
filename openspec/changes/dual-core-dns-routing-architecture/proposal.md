## Why

经本机 `sing-box 1.14.11` 与 `mihomo 1.19.36` 在国内真实网络下全链路实测，暴露出影响双核客户端可用性、启动稳定性与分流精度的 4 处系统性架构缺陷：

1. **路由预设捆绑 `cn` 与 `cnip` 导致海外域名误判与顺序失真**：原先三档预设将 `cn`（域名）与 `cnip`（IP）捆绑在同一个 `cn` 规则组并排在 `proxy` 之前，既干扰冷门海外域名精确命中 `proxy`，也无法清晰表达「已知国内域名零 DNS 秒直连 → 已知海外域名走代理 → 未知冷门域名按 `cnip` 兜底直连」的单一事实顺序。
2. **`sing-box 1.14` 空 `direct` 出站 `detour` 运行时致命崩溃**：`sing-box 1.14.11 run` 对 `http_clients` 中指向空 `direct` 出站的 `detour` 会直接报致命错误 `detour to an empty direct outbound makes no sense`（`sing-box check` 静态预检不会拦截，导致运行时必崩）；同时客户端默认直连下载 GitHub `.srs` 在国内冷启动易卡死。
3. **`sing-box 1.14` 客户端海外域名 DNS 泄漏与 Mixed/HTTP 代理模式 `cnip` 不解析**：DNS 层未先将已知海外域名规则集路由至 `dns-fakeip`，导致先发往国内本地 DNS 造成泄漏与延迟；路由层缺少 `cnip` 前的本地解析动作，致使 HTTP/SOCKS/Mixed 系统代理模式下冷门国内站无法命中 `cnip` 直连。
4. **`Mihomo` 客户端 DNS 5 秒超时、国内站绕海外与规则集冷启动阻塞**：旧版 `Mihomo` DNS 缺少 `respect-rules`、`direct-nameserver` 与带 `#🚀 节点选择` 的海外 DoH `nameserver`；规则集下载缺少 `proxy` 引导，在 `final_policy == "direct"` 模式下无法经代理拉取 `.mrs`；`cnip` 规则误加 `,no-resolve` 导致系统代理模式下冷门国内站无法识别国内 IP 直连。

本变更遵循「禁止写兼容代码，问题必须根本性解决」与「海外建梯 + 国内日常使用」第一性原理，从源头彻底重构双核客户端 DNS、分流顺序与规则集引导架构。

## What Changes

- **统一路由预设单一事实顺序（`internal/routing/ruleset.go`、`internal/routing/rules.go`）**：
  - 将 `PresetMinimal`、`PresetBalanced`、`PresetFull` 中的 `cn` 组拆分为独立的 `cn`（仅含 `["cn"]`，位于海外专有服务组与 `apple`/`microsoft`/`google` 国内子集之后、`proxy` 之前）与 `cnip`（仅含 `["cnip"]`，严格位于 `proxy` 之后、`final` 之前）。
  - 全部档位统一生效规则链：`private/privateip` → `custom_rules` → `ads`（若开启）→ `ai / media / youtube / netflix / disney / games / telegramip`（及 `full` 下的 `apple/microsoft/google`）→ `cn` → `proxy` → `cnip` → `final`。
- **修复 `sing-box 1.14` 空 `direct` `detour` 崩溃并优化规则集下载引导（`internal/render/server.go`、`internal/render/client_singbox.go`）**：
  - 服务端与客户端 `http_clients` 中的 `DefaultHTTPClientTag` 均移除 `detour` 字段，仅保留 `{"tag": DefaultHTTPClientTag}`。
  - 客户端 `route.default_http_client` 按 `st.Routing.Ruleset.Mirror` 动态选择：`self-hosted` 使用 `DefaultHTTPClientTag`（直连自有 VPS），其余镜像使用 `DefaultProxyHTTPClientTag`（`detour: ClientGroupProxy`）。
- **根治 `sing-box 1.14` 客户端 DNS 泄漏与代理模式 `cnip` 解析缺失（`internal/render/client_singbox.go`）**：
  - 在 `buildClientSingBoxDNS` 的 `eval-local` 规则之前，将生效客户端规则中所有海外域名规则集（排除 `direct`/`reject`/`block` 出站、排除 `private`/`cn`/`ads`/`fakeip-filter` 且排除 IP 规则集，字典序稳定去重）以 `query_type: fakeIPQueryTypes` 直接路由至 `dns-fakeip`。
  - 在 `buildClientSingBoxRoute` 的预设 `cnip` 规则条目正前方插入 `{"action": "resolve", "server": "dns-local"}`。
- **重构 `Mihomo` 零 MMDB DNS 架构、规则集代理引导与 `cnip` 解析（`internal/render/client_mihomo.go`）**：
  - `mihomoDNS` 新增 `RespectRules` 与 `DirectNameserver`，配置 `respect-rules: true`、`default-nameserver`（阿里 + 腾讯 IP）、`proxy-server-nameserver`（阿里 + 腾讯 DoH）、`direct-nameserver`（阿里 + 腾讯 DoH）、带 `#🚀 节点选择` 的海外 DoH `nameserver` 及 `rule-set:private,cn` 策略；严禁生成 `fallback-filter` / `geoip`。
  - `mihomoRuleProvider` 新增 `Proxy` 字段：当 `mirror != self-hosted` 时设为 `ClientGroupProxy`，`mirror == self-hosted` 时省略。
  - `buildMihomoRules` 中 `cnip` 严禁附带 `,no-resolve`，`privateip`/`telegramip` 与显式 `IP-CIDR`/`IP-CIDR6` 继续保留 `,no-resolve`。
- **文档与测试同步**：
  - 同步更新 `docs/ARCHITECTURE.md` 说明双核客户端 DNS 与规则集引导设计。
  - 更新并扩展 `internal/routing/routing_test.go`、`internal/render/server_test.go`、`internal/render/client_test.go` 的离线确定性单元测试，并完成 `make verify`、`go test -race ./...` 与 Linux 交叉编译。

## Impact

- 涉及模块：`internal/routing`、`internal/render`、`docs/ARCHITECTURE.md`。
- 不引入任何历史兼容层、双轨兜底或旧字段回退逻辑。
