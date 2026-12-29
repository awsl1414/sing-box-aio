package render

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/routing"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	DefaultClientMixedPort = 7890
	DefaultURLTestURL      = "https://www.gstatic.com/generate_204"

	// DefaultProxyHTTPClientTag 是客户端经代理下载远程规则集时的显式 HTTP 客户端标签。
	DefaultProxyHTTPClientTag = "http-client-proxy"

	// ClientFakeIPRulesetTag 是客户端 DNS 防污染规则集的逻辑名。
	ClientFakeIPRulesetTag = "fakeip-filter"

	// 客户端策略分组与直连/拦截出站统一展示名称（Mihomo 与 sing-box 单一事实源）。
	ClientGroupProxy     = "🚀 节点选择"
	ClientGroupAuto      = "⚡ 自动选择"
	ClientGroupAutoV4    = "⚡ 自动选择 (IPv4)"
	ClientGroupAutoV6    = "⚡ 自动选择 (IPv6)"
	ClientGroupStableTCP = "🛡️ 稳定 TCP"
	ClientGroupHighSpeed = "🚄 高速吞吐"
	ClientGroupAutoCDN   = "☁️ CDN 优选"
	ClientGroupFallback  = "🔄 故障转移"
	ClientGroupAI        = "🤖 AI 服务"
	ClientGroupMedia     = "🎬 流媒体"
	ClientGroupYouTube   = "📹 YouTube"
	ClientGroupNetflix   = "🎬 Netflix"
	ClientGroupDisney    = "🏰 Disney+"
	ClientGroupTelegram  = "✈️ Telegram"
	ClientGroupGames     = "🎮 游戏平台"
	ClientGroupDirect    = "🎯 国内直连"
	ClientGroupFinal     = "🐟 漏网之鱼"
	ClientGroupReject    = "🛑 广告拦截"

	// 节点传输分类常量（直连 TCP 与直连高速 UDP/QUIC 池）。
	clientTransportTCP = "tcp"
	clientTransportUDP = "udp"

	// 双核统一测速策略常量（兼顾优质低丢包线路与拥塞弱网线路，Mihomo 与 sing-box 唯一真相源）。
	AutoURLTestIntervalSec       = 180
	AutoURLTestIntervalSB        = "3m"
	AutoURLTestTolerance         = 50
	HighSpeedFallbackIntervalSec = 300
	HighSpeedURLTestIntervalSB   = "5m"
	HighSpeedURLTestToleranceSB  = 500
	CDNURLTestIntervalSec        = 300
	CDNURLTestIntervalSB         = "5m"
	CDNURLTestTolerance          = 150
)

// clientGroupDisplayName 将内部逻辑分组键映射为统一的中文 + Emoji 客户端展示名称。
// 未知自定义标签原样保留，避免静默丢失显式配置。
func clientGroupDisplayName(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case routing.OutboundProxy:
		return ClientGroupProxy
	case "auto":
		return ClientGroupAuto
	case "auto_v4", "auto-v4":
		return ClientGroupAutoV4
	case "auto_v6", "auto-v6":
		return ClientGroupAutoV6
	case "stable_tcp", "stable-tcp":
		return ClientGroupStableTCP
	case "high_speed", "high-speed":
		return ClientGroupHighSpeed
	case "auto_cdn", "auto-cdn":
		return ClientGroupAutoCDN
	case "fallback":
		return ClientGroupFallback
	case "ai":
		return ClientGroupAI
	case "media":
		return ClientGroupMedia
	case "youtube":
		return ClientGroupYouTube
	case "netflix":
		return ClientGroupNetflix
	case "disney":
		return ClientGroupDisney
	case "telegram":
		return ClientGroupTelegram
	case "games":
		return ClientGroupGames
	case routing.OutboundDirect:
		return ClientGroupDirect
	case "final":
		return ClientGroupFinal
	case routing.OutboundReject, routing.OutboundBlock:
		return ClientGroupReject
	default:
		return strings.TrimSpace(tag)
	}
}

// clientGroupTarget 将路由逻辑出站键映射为客户端策略分组/出站展示名称。
// 空值按默认代理入口兜底至 ClientGroupProxy。
func clientGroupTarget(outbound string) string {
	trimmed := strings.TrimSpace(outbound)
	if trimmed == "" {
		return ClientGroupProxy
	}
	return clientGroupDisplayName(trimmed)
}

// hasRejectRule 判断客户端生效规则中是否存在目标为 reject / block 的非兜底拦截规则，
// 供 Mihomo 按需决定是否输出「🛑 广告拦截」分组，避免生成空置悬空组。
func hasRejectRule(rules []routing.RuleSpec) bool {
	for _, r := range rules {
		if r.Final {
			continue
		}
		ob := strings.ToLower(strings.TrimSpace(r.Outbound))
		if ob == routing.OutboundReject || ob == routing.OutboundBlock {
			return true
		}
	}
	return false
}

// ClientRenderOptions 控制客户端订阅渲染（Sing-box 1.14+ JSON、Mihomo YAML、分享 URI / Base64 / QR）。
type ClientRenderOptions struct {
	// ServerAddress 显式覆盖节点连接地址；留空时按 OutputIPMode 从 IPv4/IPv6 选择。
	ServerAddress string
	// PublicBaseURL 为 sub-server 对外可达基础 URL（如 https://sub.example.com），用于 mirror == "self-hosted"。
	PublicBaseURL string
	// Protocols 仅渲染指定协议名列表；留空表示输出全部已启用协议。
	Protocols []string
	// NodePrefix 可选节点名称前缀；留空时使用 state.Server.HostnameTag。
	NodePrefix string
	// RuleSetOverrides 可选覆盖指定逻辑规则集的下载 URL。
	RuleSetOverrides map[string]string
	// ClientIPv6 可选按本次渲染覆写客户端 TUN/DNS IPv6 开关；nil 时回退至 state.Server.ClientIPv6（auto 按宿主机 IPv6 存在性解析）。
	ClientIPv6 *bool
	// OutputIPMode 可选按本次渲染覆写节点 IP 输出模式；留空时回退至协议级 IPMode 与 state.Server.OutputIPMode（auto 按宿主机公网 IP 解析）。
	OutputIPMode string
}

func validateClientState(st *state.State) error {
	if st == nil {
		return app.ValidationError("state_nil", "state must not be nil", nil)
	}
	if err := st.Validate(); err != nil {
		return app.ValidationError("state_invalid", fmt.Sprintf("validate state: %v", err), err)
	}
	return nil
}

func resolveClientServerAddr(st *state.State, opts ClientRenderOptions) string {
	targets := resolveClientStackTargets(st, opts, "")
	return targets[0].addr
}

type stackTarget struct {
	suffix string
	addr   string
	stack  string
}

type clientNodeMeta struct {
	tag       string
	stack     string
	isCDN     bool
	proto     string
	transport string
}

type clientNodeClassification struct {
	allTags      []string
	v4Tags       []string
	v6Tags       []string
	cdnTags      []string
	tcpTags      []string
	udpTags      []string
	hasDualStack bool
}

func (c clientNodeClassification) emitCapabilityGroups() bool {
	return len(c.tcpTags) > 0 && len(c.udpTags) > 0
}

func naiveTransport(quic bool) string {
	if quic {
		return clientTransportUDP
	}
	return clientTransportTCP
}

func clientTCPProtoRank(proto string) int {
	switch proto {
	case "vless_reality":
		return 0
	case "anytls":
		return 1
	case "naive":
		return 2
	case "shadowtls_ss2022":
		return 3
	default:
		return 99
	}
}

func clientUDPProtoRank(proto string) int {
	switch proto {
	case "hysteria2":
		return 0
	case "tuic_v5":
		return 1
	case "naive":
		return 2
	default:
		return 99
	}
}

func clientStackRank(stack string) int {
	switch stack {
	case "v4":
		return 0
	case "v6":
		return 1
	default:
		return 2
	}
}

// ResolveClientIPv6 解析本次渲染最终生效的客户端 TUN/DNS IPv6 开关。
// 静态渲染下 "auto"（或空值）按宿主机是否具备公网 IPv6 确定性判定。
func ResolveClientIPv6(st *state.State, opts ClientRenderOptions) bool {
	if opts.ClientIPv6 != nil {
		return *opts.ClientIPv6
	}
	if st == nil {
		return false
	}
	switch state.NormalizeClientIPv6Mode(st.Server.ClientIPv6) {
	case state.ClientIPv6True:
		return true
	case state.ClientIPv6False:
		return false
	default:
		return strings.TrimSpace(st.Server.IPv6) != ""
	}
}

// ResolveEffectiveOutputIPMode 解析静态渲染下的节点 IP 输出模式（返回 "v4" / "v6" / "both"）。
// "auto" 或空值在双栈宿主机上返回 "both"，纯 IPv6 返回 "v6"，其余返回 "v4"。
func ResolveEffectiveOutputIPMode(st *state.State, override string) string {
	mode := state.NormalizeOutputIPMode(override)
	if mode == "" && st != nil {
		mode = state.NormalizeOutputIPMode(st.Server.OutputIPMode)
	}
	if mode != "" && mode != state.OutputIPModeAuto {
		return mode
	}
	var v4, v6 string
	if st != nil {
		v4 = strings.TrimSpace(st.Server.IPv4)
		v6 = strings.TrimSpace(st.Server.IPv6)
	}
	switch {
	case v4 != "" && v6 != "":
		return state.OutputIPModeBoth
	case v6 != "":
		return state.OutputIPModeV6
	default:
		return state.OutputIPModeV4
	}
}

func isClientIPv6Enabled(st *state.State, opts ClientRenderOptions) bool {
	return ResolveClientIPv6(st, opts)
}

func resolveClientStackTargets(st *state.State, opts ClientRenderOptions, protoIPMode string) []stackTarget {
	if addr := strings.TrimSpace(opts.ServerAddress); addr != "" {
		return []stackTarget{{suffix: "", addr: addr}}
	}
	mode := state.NormalizeOutputIPMode(opts.OutputIPMode)
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(protoIPMode))
	}
	if mode == "" {
		mode = state.NormalizeOutputIPMode(st.Server.OutputIPMode)
	}
	if mode == "" || mode == state.OutputIPModeAuto {
		mode = ResolveEffectiveOutputIPMode(st, "")
	}

	v4 := strings.TrimSpace(st.Server.IPv4)
	v6 := strings.TrimSpace(st.Server.IPv6)

	switch mode {
	case state.OutputIPModeBoth:
		if v4 != "" && v6 != "" {
			return []stackTarget{
				{suffix: "-v4", addr: v4, stack: "v4"},
				{suffix: "-v6", addr: v6, stack: "v6"},
			}
		}
		if v4 != "" {
			return []stackTarget{{suffix: "", addr: v4, stack: "v4"}}
		}
		if v6 != "" {
			return []stackTarget{{suffix: "", addr: v6, stack: "v6"}}
		}
		return []stackTarget{{suffix: "", addr: "127.0.0.1", stack: "v4"}}
	case state.OutputIPModeV6:
		if v6 != "" {
			return []stackTarget{{suffix: "", addr: v6, stack: "v6"}}
		}
		if v4 != "" {
			return []stackTarget{{suffix: "", addr: v4, stack: "v4"}}
		}
		return []stackTarget{{suffix: "", addr: "127.0.0.1", stack: "v4"}}
	default:
		if v4 != "" {
			return []stackTarget{{suffix: "", addr: v4, stack: "v4"}}
		}
		if v6 != "" {
			return []stackTarget{{suffix: "", addr: v6, stack: "v6"}}
		}
		return []stackTarget{{suffix: "", addr: "127.0.0.1", stack: "v4"}}
	}
}

func resolveCDNAddresses(list []string, fallback string) []string {
	var out []string
	seen := make(map[string]struct{}, len(list))
	for _, raw := range list {
		addr := strings.TrimSpace(raw)
		if addr == "" {
			continue
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		out = append(out, addr)
	}
	if len(out) > 0 {
		return out
	}
	if fb := strings.TrimSpace(fallback); fb != "" {
		return []string{fb}
	}
	return nil
}

func cdnNodeSuffix(base string, idx, total int) string {
	if total <= 1 {
		return base
	}
	return fmt.Sprintf("%s-cdn-%d", base, idx+1)
}

func classifyClientNodes(nodes []clientNodeMeta) clientNodeClassification {
	c := clientNodeClassification{
		allTags: make([]string, 0, len(nodes)),
	}
	var tcpNodes, udpNodes []clientNodeMeta
	for _, n := range nodes {
		c.allTags = append(c.allTags, n.tag)
		switch {
		case n.isCDN:
			c.cdnTags = append(c.cdnTags, n.tag)
		case n.stack == "v4":
			c.v4Tags = append(c.v4Tags, n.tag)
		case n.stack == "v6":
			c.v6Tags = append(c.v6Tags, n.tag)
		}
		if n.isCDN {
			continue
		}
		switch n.transport {
		case clientTransportTCP:
			tcpNodes = append(tcpNodes, n)
		case clientTransportUDP:
			udpNodes = append(udpNodes, n)
		}
	}
	slices.SortStableFunc(tcpNodes, func(a, b clientNodeMeta) int {
		if r := clientTCPProtoRank(a.proto) - clientTCPProtoRank(b.proto); r != 0 {
			return r
		}
		return clientStackRank(a.stack) - clientStackRank(b.stack)
	})
	slices.SortStableFunc(udpNodes, func(a, b clientNodeMeta) int {
		if r := clientUDPProtoRank(a.proto) - clientUDPProtoRank(b.proto); r != 0 {
			return r
		}
		return clientStackRank(a.stack) - clientStackRank(b.stack)
	})
	if len(tcpNodes) > 0 {
		c.tcpTags = make([]string, len(tcpNodes))
		for i, n := range tcpNodes {
			c.tcpTags[i] = n.tag
		}
	}
	if len(udpNodes) > 0 {
		c.udpTags = make([]string, len(udpNodes))
		for i, n := range udpNodes {
			c.udpTags[i] = n.tag
		}
	}
	c.hasDualStack = len(c.v4Tags) > 0 && len(c.v6Tags) > 0
	return c
}

func nodeLabel(st *state.State, opts ClientRenderOptions, suffix string) string {
	prefix := strings.TrimSpace(opts.NodePrefix)
	if prefix == "" {
		prefix = strings.TrimSpace(st.Server.HostnameTag)
	}
	if prefix == "" {
		return suffix
	}
	return prefix + "-" + suffix
}

func formatHostPort(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// resolveClientCertInfo 纯从 state.State 解析节点引用的 TLS 证书 SNI、叶子证书 SHA-256 指纹（小写无冒号 hex，供 Mihomo/URI）
// 以及 SPKI DER SHA-256 指纹（标准 Base64，供 sing-box 1.14+ certificate_public_key_sha256），不执行任何磁盘 I/O。
// 原生 ACME / Origin CA provider 及外部公信 CA 签发且具备有效 SNI 的托管证书不附加本地指纹钉扎，以兼容自动续期。
func resolveClientCertInfo(st *state.State, certRef string) (sni, sha256Hex, pubKeySHA256Base64 string) {
	ref := strings.TrimSpace(certRef)
	if ref == "" || ref == "self_signed" {
		ss := st.Certificates.SelfSigned
		return strings.TrimSpace(ss.SNI), normalizeSHA256Hex(ss.SHA256), normalizePubKeySHA256Base64(ss.PubKeySHA256)
	}
	for _, p := range st.Certificates.Providers {
		if p.Tag == ref {
			if len(p.Domains) > 0 {
				return strings.TrimSpace(p.Domains[0]), "", ""
			}
			return "", "", ""
		}
	}
	for _, m := range st.Certificates.Managed {
		if m.Tag != ref {
			continue
		}
		sni := strings.TrimSpace(m.Domain)
		// 外部 CA 签发且已确定合法 SNI 时省略叶子/公钥钉扎，避免 90 天自动续期后全员断网。
		if m.CAIssued && sni != "" {
			return sni, "", ""
		}
		return sni, normalizeSHA256Hex(m.SHA256), normalizePubKeySHA256Base64(m.PubKeySHA256)
	}
	return "", "", ""
}

// normalizePubKeySHA256Base64 校验并返回规范的 32 字节标准 Base64 字符串（44 字符），拒绝 hex 等非法值。
func normalizePubKeySHA256Base64(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil || len(decoded) != 32 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(decoded)
}

func normalizeSHA256Hex(raw string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), ":", "")
	return strings.ToLower(cleaned)
}

// normalizeHopPortsDash 将 "20000:30000" 形式的端口段统一规范化为 Mihomo / Hysteria2 URI 要求的连字符形式 "20000-30000"。
func normalizeHopPortsDash(ports []string) []string {
	if len(ports) == 0 {
		return nil
	}
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		out = append(out, strings.ReplaceAll(trimmed, ":", "-"))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeHopPortsColon 将 "20000-30000" 形式的端口段统一规范化为 sing-box 1.14+ Hysteria2 server_ports 要求的冒号形式 "20000:30000"。
func normalizeHopPortsColon(ports []string) []string {
	if len(ports) == 0 {
		return nil
	}
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		out = append(out, strings.ReplaceAll(trimmed, "-", ":"))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// resolveHopIntervals 根据 hop_interval_max 推导兼容 sing-box 1.14 的 (hop_interval, hop_interval_max) 对，确保 max >= interval。
func resolveHopIntervals(hopIntervalMax string) (interval, maxInterval string) {
	maxStr := strings.TrimSpace(hopIntervalMax)
	if maxStr == "" {
		return "", ""
	}
	d, err := time.ParseDuration(maxStr)
	if err != nil || d <= 0 {
		return "", ""
	}
	if d < 30*time.Second {
		return maxStr, maxStr
	}
	return "30s", maxStr
}

// NormalizeProtoName 将协议名或受支持别名归一化为唯一规范名称；未知协议返回 ok=false。
func NormalizeProtoName(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "vless_reality", "vless-reality", "reality":
		return "vless_reality", true
	case "hysteria2", "hy2", "hysteria-2":
		return "hysteria2", true
	case "anytls":
		return "anytls", true
	case "tuic_v5", "tuic-v5", "tuic":
		return "tuic_v5", true
	case "vmess_ws", "vmess-ws", "vmess":
		return "vmess_ws", true
	case "naive", "naiveproxy":
		return "naive", true
	case "shadowtls_ss2022", "shadowtls-ss2022", "shadowtls", "ss2022", "ss":
		return "shadowtls_ss2022", true
	case "vless_httpupgrade_ech", "vless-httpupgrade-ech", "httpupgrade", "ech":
		return "vless_httpupgrade_ech", true
	case "cloudflared", "cf", "tunnel":
		return "cloudflared", true
	default:
		return "", false
	}
}

func buildProtocolFilter(opts ClientRenderOptions) map[string]bool {
	if len(opts.Protocols) == 0 {
		return nil
	}
	filter := make(map[string]bool, len(opts.Protocols))
	for _, p := range opts.Protocols {
		if norm, ok := NormalizeProtoName(p); ok {
			filter[norm] = true
		} else if trimmed := strings.ToLower(strings.TrimSpace(p)); trimmed != "" {
			filter[trimmed] = true
		}
	}
	if len(filter) == 0 {
		return nil
	}
	return filter
}

func allowsProto(filter map[string]bool, name string) bool {
	if filter == nil {
		return true
	}
	return filter[name]
}

func collectClientRuleSetTags(st *state.State) []string {
	seen := make(map[string]struct{})
	tags := make([]string, 0, 12)
	add := func(tag string) {
		t := strings.TrimSpace(tag)
		if t == "" {
			return
		}
		if _, ok := seen[t]; ok {
			return
		}
		seen[t] = struct{}{}
		tags = append(tags, t)
	}
	add(ClientFakeIPRulesetTag)
	for _, r := range routing.EffectiveClientRules(st) {
		for _, tag := range r.RuleSets {
			add(tag)
		}
	}
	slices.Sort(tags)
	return tags
}

// collectClientDirectDomainRuleSets 从当前生效客户端规则派生需统一路由至国内 DNS 的直连域名规则集，
// 与 collectClientProxyDomainRuleSets 严格对称：排除内置保留集与 IP 规则集，排序去重并确保包含 "cn"。
func collectClientDirectDomainRuleSets(st *state.State) []string {
	seen := map[string]struct{}{"cn": {}}
	out := []string{"cn"}
	for _, r := range routing.EffectiveClientRules(st) {
		if r.Final {
			continue
		}
		if strings.ToLower(strings.TrimSpace(r.Outbound)) != routing.OutboundDirect {
			continue
		}
		for _, tag := range r.RuleSets {
			t := strings.TrimSpace(tag)
			if t == "" || t == "private" || t == "ads" || t == ClientFakeIPRulesetTag || isIPRuleset(t) {
				continue
			}
			if _, ok := seen[t]; ok {
				continue
			}
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// collectClientCustomDomainRules 从已启用的客户端/双端 CustomRules 中提取域名后缀，
// 按 direct 与 proxy 拆分（跳过 block/reject 规则），保留首条规则归属并排序去重。
func collectClientCustomDomainRules(st *state.State) (directDomains, proxyDomains []string) {
	if st == nil {
		return nil, nil
	}
	seen := make(map[string]struct{})
	for _, cr := range st.Routing.CustomRules {
		if !cr.Enabled || (cr.Scope != routing.ScopeClient && cr.Scope != routing.ScopeBoth) {
			continue
		}
		ob := strings.ToLower(strings.TrimSpace(cr.Outbound))
		if ob == routing.OutboundBlock || ob == routing.OutboundReject {
			continue
		}
		for _, raw := range cr.Domains {
			d := strings.TrimSpace(raw)
			if d == "" {
				continue
			}
			if _, dup := seen[d]; dup {
				continue
			}
			seen[d] = struct{}{}
			if ob == routing.OutboundDirect {
				directDomains = append(directDomains, d)
			} else {
				proxyDomains = append(proxyDomains, d)
			}
		}
	}
	slices.Sort(directDomains)
	slices.Sort(proxyDomains)
	return directDomains, proxyDomains
}

func resolveClientRulesets(st *state.State, opts ClientRenderOptions, tags []string) ([]routing.ResolvedRuleset, error) {
	baseURL := strings.TrimSpace(opts.PublicBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(st.Subscription.Server.PublicURL)
	}
	out := make([]routing.ResolvedRuleset, 0, len(tags))
	for _, tag := range tags {
		if opts.RuleSetOverrides != nil {
			if override := strings.TrimSpace(opts.RuleSetOverrides[tag]); override != "" {
				kind := routing.KindDomain
				if def, ok := routing.LookupLogicalRuleset(tag); ok {
					kind = def.Kind
				}
				out = append(out, routing.ResolvedRuleset{
					LogicalName: tag,
					Kind:        kind,
					SRSURL:      override,
					MRSURL:      override,
				})
				continue
			}
		}
		rs, err := routing.ResolveRuleset(tag, st.Routing.Ruleset, baseURL, st.Subscription.Server.Token)
		if err != nil {
			return nil, fmt.Errorf("resolve client ruleset %q: %w", tag, err)
		}
		out = append(out, rs)
	}
	return out, nil
}

func resolveCloudflaredMultiParams(st *state.State) (host string, edgeAddrs []string, uuid, wsPath, transport string, ok bool) {
	cf := st.Tunnel.Cloudflared
	if !cf.Enabled || strings.TrimSpace(cf.Domain) == "" {
		return "", nil, "", "", "", false
	}
	host = strings.TrimSpace(cf.Domain)
	edgeAddrs = resolveCDNAddresses(cf.CDNAddresses, "cloudflare-ech.com")
	switch {
	case st.Protocols.VMessWS.Enabled && strings.TrimSpace(st.Protocols.VMessWS.UUID) != "":
		p := strings.TrimSpace(st.Protocols.VMessWS.Path)
		if p == "" {
			p = "/ws"
		}
		return host, edgeAddrs, st.Protocols.VMessWS.UUID, p, "vmess-ws", true
	case st.Protocols.VLESSHTTPUpgradeECH.Enabled && strings.TrimSpace(st.Protocols.VLESSHTTPUpgradeECH.UUID) != "":
		p := strings.TrimSpace(st.Protocols.VLESSHTTPUpgradeECH.Path)
		if p == "" {
			p = "/hu"
		}
		return host, edgeAddrs, st.Protocols.VLESSHTTPUpgradeECH.UUID, p, "vless-httpupgrade", true
	default:
		return "", nil, "", "", "", false
	}
}

func normalizeClientFinalPolicy(st *state.State) string {
	switch strings.ToLower(strings.TrimSpace(st.Routing.ClientProfile.FinalPolicy)) {
	case routing.OutboundDirect:
		return routing.OutboundDirect
	default:
		return routing.OutboundProxy
	}
}

func presetServiceGroups(st *state.State) []string {
	seen := make(map[string]struct{})
	var groups []string
	for _, r := range routing.EffectiveClientRules(st) {
		if r.Source != routing.SourcePreset {
			continue
		}
		ob := strings.TrimSpace(r.Outbound)
		if ob == "" || ob == routing.OutboundDirect || ob == routing.OutboundProxy || ob == routing.OutboundReject || ob == routing.OutboundBlock {
			continue
		}
		if _, ok := seen[ob]; ok {
			continue
		}
		seen[ob] = struct{}{}
		groups = append(groups, ob)
	}
	return groups
}

// resolveSubscriptionDirectHost 提取订阅服务公开域名（排除空串、localhost 与裸 IP），
// 供客户端渲染器将其前置直连并绕过 FakeIP，防止开启 TUN 更新订阅时流量绕回代理或自环。
func resolveSubscriptionDirectHost(st *state.State, opts ClientRenderOptions) string {
	candidates := []string{opts.PublicBaseURL}
	if st != nil {
		candidates = append(candidates, st.Subscription.Server.PublicURL)
	}
	for _, raw := range candidates {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !strings.Contains(trimmed, "://") {
			trimmed = "https://" + trimmed
		}
		u, err := url.Parse(trimmed)
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
		if host == "" || host == "localhost" || net.ParseIP(host) != nil {
			continue
		}
		return host
	}
	return ""
}

func isIPRuleset(tag string) bool {
	if def, ok := routing.LookupLogicalRuleset(tag); ok {
		return def.Kind == routing.KindIP
	}
	return strings.HasSuffix(strings.ToLower(tag), "ip")
}

func buildClientTLS(serverName, pubKeySHA256Base64 string, alpn []string) map[string]any {
	tls := map[string]any{
		"enabled": true,
	}
	if serverName != "" {
		tls["server_name"] = serverName
	}
	if len(alpn) > 0 {
		tls["alpn"] = alpn
	}
	if pin := normalizePubKeySHA256Base64(pubKeySHA256Base64); pin != "" {
		tls["certificate_public_key_sha256"] = []string{pin}
	}
	return tls
}
