## 关键技术设计与权衡

### 1. 为什么将 `cn` 与 `cnip` 拆分并让 `cnip` 排在 `proxy` 之后

- 国内日常场景下，域名匹配零 DNS 开销、零泄漏；因此先匹配已知国内域名（`cn` → 直连），再匹配已知海外域名（`proxy` → 代理）。
- 只有同时未命中 `cn` 与 `proxy` 的未知冷门域名，才值得执行本地 IP 解析并匹配 `cnip` 兜底识别冷门国内站（如自建内网/国内 CDN 子域 `rustfs.llz.asia`）。
- 若 `cnip` 与 `cn` 捆绑排在 `proxy` 之前，则会迫使代理判断提前依赖本地 IP 解析结果，既增加延迟也容易误导海外 CDN 站点。

### 2. 为什么 `http-client-direct` 必须省略 `detour`

- `sing-box 1.14.11` 的 `check` 子命令不报错，但 `run` 在初始化 `http_clients` 时对显式指向无额外参数的空 `direct` 出站（`type: "direct"`）会直接 fatal：`detour to an empty direct outbound makes no sense`。
- 省略 `detour` 即表示使用默认直连拨号，既符合 `sing-box 1.14+` 运行时语义，又避免空 `direct` detour 崩溃。
- 客户端除 `self-hosted`（自有海外 VPS）外，默认将 `route.default_http_client` 指向 `http-client-proxy`（`detour: 🚀 节点选择`），确保国内冷启动拉取 `.srs` 不卡死。

### 3. `sing-box` 海外域名规则集提取策略

- `collectClientProxyDomainRuleSets(st)` 从 `routing.EffectiveClientRules(st)` 单一事实源派生：
  - 跳过 `Final` 规则；
  - 跳过 `Outbound` 为 `direct`、`reject`、`block` 的规则（从而自然排除 `private`、`cn`、`ads` 以及 `full` 预设中属于 `-cn`/`@cn` 国内直连子集的 `apple`/`microsoft`/`google`）；
  - 跳过 `private`/`cn`/`ads`/`fakeip-filter` 与所有 IP 规则集（`isIPRuleset(tag)`）；
  - 按字典序去重排序。
- 将得到的 `rule_set` 与当前 `query_type` 放在 `eval-local` 之前直接路由至 `dns-fakeip`，杜绝已知海外域名先查询国内本地 DNS。
- 在 `buildClientSingBoxRoute` 中仅当 `r.Source == routing.SourcePreset && slices.Contains(r.RuleSets, "cnip")` 时在其正前方插入 `{"action": "resolve", "server": "dns-local"}`，确保即使存在高优先级引用 `cnip` 的用户自定义规则也不会提前解析海外域名。

### 4. `Mihomo` 零 MMDB DNS 与代理引导设计

- 严禁输出 `fallback-filter: { geoip: true }`，避免国内直连 GitHub 拉取 `geoip.metadb` 超时失败。
- 通过 `respect-rules: true`、`direct-nameserver`（阿里 + 腾讯 DoH）、`proxy-server-nameserver`（阿里 + 腾讯 DoH）、带 `#🚀 节点选择` 的海外 DoH `nameserver` 及 `nameserver-policy["rule-set:private,cn"]` 实现双模式（`FINAL_PROXY` 与 `FINAL_DIRECT`）零超时分流解析。
- 为非 `self-hosted` 的 HTTP `rule-providers` 设置 `proxy: "🚀 节点选择"`，避免 `final_policy == "direct"` 时冷启动直连 GitHub 卡死。
- `buildMihomoRules` 中仅跳过 `cnip` 的 `,no-resolve`，使其在 `proxy` 之后触发本地 DNS 解析并匹配国内 IP 直连，其余 IP 规则集与显式 `IP-CIDR`/`IP-CIDR6` 保留 `,no-resolve`。
