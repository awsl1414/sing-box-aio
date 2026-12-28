package sys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

type FirewallBackend string

const (
	FirewallNFTables  FirewallBackend = "nftables"
	FirewallUFW       FirewallBackend = "ufw"
	FirewallFirewalld FirewallBackend = "firewalld"
	FirewallIPTables  FirewallBackend = "iptables"
	FirewallNone      FirewallBackend = "none"

	// NFTTableName 是 nftables 独占的命名空间表名（绝不操作其他表）。
	NFTTableName = "sing_box_aio"

	// NFTNatTableName 是在 ufw/firewalld 缺少 iptables 二进制时的纯 nftables UDP 跳跃 DNAT 隔离表名。
	NFTNatTableName = "sing_box_aio_nat"

	// IPTablesInChain / IPTablesNatChain 是 iptables/ip6tables 独占的自定义链。
	IPTablesInChain  = "SING_BOX_AIO_IN"
	IPTablesNatChain = "SING_BOX_AIO_NAT"

	ufwRuleComment       = "sing-box-aio"
	firewalldServiceName = "sing-box-aio"
	maxJumpDeleteLoop    = 16
)

// PortRule 描述需要放行的单端口或连续端口区间。
type PortRule struct {
	Proto string `json:"proto"`
	From  int    `json:"from"`
	To    int    `json:"to"`
}

// UDPHopRule 描述 UDP 目的端口（或区间）到主监听端口的 DNAT 跳跃规则。
type UDPHopRule struct {
	From       int `json:"from"`
	To         int `json:"to"`
	TargetPort int `json:"target_port"`
}

// FirewallPlan 描述待原子应用的最小权限防火墙规则集。
type FirewallPlan struct {
	AllowRules []PortRule   `json:"allow_rules"`
	UDPHops    []UDPHopRule `json:"udp_hops"`
}

// FirewallManager 统一抽象各防火墙后端的幂等应用与零残留清理。
type FirewallManager interface {
	Backend() FirewallBackend
	Apply(ctx context.Context, plan FirewallPlan) error
	Cleanup(ctx context.Context) error
}

// ParsePortRange 解析单端口（"20000"）或端口区间（"20000:30000" / "20000-30000"）。
func ParsePortRange(spec string) (from, to int, err error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, 0, errors.New("port range must not be empty")
	}

	var sep string
	switch {
	case strings.Contains(s, ":"):
		sep = ":"
	case strings.Contains(s, "-"):
		sep = "-"
	}

	if sep == "" {
		p, parseErr := strconv.Atoi(s)
		if parseErr != nil || !isValidPort(p) {
			return 0, 0, fmt.Errorf("invalid port %q", spec)
		}
		return p, p, nil
	}

	left, right, _ := strings.Cut(s, sep)
	if strings.Contains(right, sep) {
		return 0, 0, fmt.Errorf("invalid port range %q", spec)
	}
	from, err = strconv.Atoi(strings.TrimSpace(left))
	if err != nil || !isValidPort(from) {
		return 0, 0, fmt.Errorf("invalid start port in %q", spec)
	}
	to, err = strconv.Atoi(strings.TrimSpace(right))
	if err != nil || !isValidPort(to) {
		return 0, 0, fmt.Errorf("invalid end port in %q", spec)
	}
	if from > to {
		return 0, 0, fmt.Errorf("port range %q start exceeds end", spec)
	}
	return from, to, nil
}

// ValidateFirewallPlan 严格校验端口协议与范围合法性（1..65535）。
func ValidateFirewallPlan(plan FirewallPlan) error {
	for i, r := range plan.AllowRules {
		proto := strings.ToLower(strings.TrimSpace(r.Proto))
		if proto != "tcp" && proto != "udp" {
			return fmt.Errorf("allow_rules[%d]: unsupported protocol %q", i, r.Proto)
		}
		if !isValidPort(r.From) || !isValidPort(r.To) || r.From > r.To {
			return fmt.Errorf("allow_rules[%d]: invalid port range %d-%d", i, r.From, r.To)
		}
	}
	for i, h := range plan.UDPHops {
		if !isValidPort(h.From) || !isValidPort(h.To) || h.From > h.To {
			return fmt.Errorf("udp_hops[%d]: invalid hop port range %d-%d", i, h.From, h.To)
		}
		if !isValidPort(h.TargetPort) {
			return fmt.Errorf("udp_hops[%d]: invalid target port %d", i, h.TargetPort)
		}
	}
	return nil
}

// NormalizeFirewallPlan 规范化规则：自动补齐 UDP 跳跃区间放行、去重、排序并合并相邻/重叠端口区间。
func NormalizeFirewallPlan(plan FirewallPlan) FirewallPlan {
	hops := make([]UDPHopRule, 0, len(plan.UDPHops))
	seenHops := make(map[UDPHopRule]struct{}, len(plan.UDPHops))
	allows := make([]PortRule, 0, len(plan.AllowRules)+len(plan.UDPHops)*2)

	for _, r := range plan.AllowRules {
		proto := strings.ToLower(strings.TrimSpace(r.Proto))
		if (proto != "tcp" && proto != "udp") || !isValidPort(r.From) || !isValidPort(r.To) || r.From > r.To {
			continue
		}
		allows = append(allows, PortRule{Proto: proto, From: r.From, To: r.To})
	}
	for _, h := range plan.UDPHops {
		if !isValidPort(h.From) || !isValidPort(h.To) || h.From > h.To || !isValidPort(h.TargetPort) {
			continue
		}
		if _, dup := seenHops[h]; dup {
			continue
		}
		seenHops[h] = struct{}{}
		hops = append(hops, h)
		allows = append(allows,
			PortRule{Proto: "udp", From: h.From, To: h.To},
			PortRule{Proto: "udp", From: h.TargetPort, To: h.TargetPort},
		)
	}

	sort.Slice(hops, func(i, j int) bool {
		if hops[i].From != hops[j].From {
			return hops[i].From < hops[j].From
		}
		if hops[i].To != hops[j].To {
			return hops[i].To < hops[j].To
		}
		return hops[i].TargetPort < hops[j].TargetPort
	})

	allows = mergePortRules(allows)
	return FirewallPlan{
		AllowRules: allows,
		UDPHops:    hops,
	}
}

// BuildFirewallPlan 从 state.State 汇总所有启用协议、sub-server、Hysteria2 hop_ports 与 TUIC-v5 extra_ports。
// 回环地址监听（如 core.api 与 127.0.0.1 的 sub-server）不会暴露到宿主机防火墙。
func BuildFirewallPlan(st *state.State) FirewallPlan {
	if st == nil {
		return FirewallPlan{}
	}

	var plan FirewallPlan
	addPort := func(proto string, port int) {
		if isValidPort(port) {
			plan.AllowRules = append(plan.AllowRules, PortRule{Proto: proto, From: port, To: port})
		}
	}

	p := st.Protocols
	if p.VLESSReality.Enabled {
		addPort("tcp", p.VLESSReality.Port)
	}
	if p.Hysteria2.Enabled && isValidPort(p.Hysteria2.Port) {
		addPort("udp", p.Hysteria2.Port)
		for _, spec := range p.Hysteria2.HopPorts {
			from, to, err := ParsePortRange(spec)
			if err != nil {
				continue
			}
			plan.UDPHops = append(plan.UDPHops, UDPHopRule{
				From:       from,
				To:         to,
				TargetPort: p.Hysteria2.Port,
			})
		}
	}
	if p.AnyTLS.Enabled {
		addPort("tcp", p.AnyTLS.Port)
	}
	if p.TUICv5.Enabled {
		addPort("udp", p.TUICv5.Port)
		for _, ep := range p.TUICv5.ExtraPorts {
			addPort("udp", ep)
		}
	}
	if p.VMessWS.Enabled {
		addPort("tcp", p.VMessWS.Port)
	}
	if p.Naive.Enabled {
		addPort("tcp", p.Naive.Port)
		if p.Naive.QUIC {
			addPort("udp", p.Naive.Port)
		}
	}
	if p.ShadowTLSSS2022.Enabled {
		addPort("tcp", p.ShadowTLSSS2022.Port)
	}
	if p.VLESSHTTPUpgradeECH.Enabled {
		addPort("tcp", p.VLESSHTTPUpgradeECH.Port)
	}

	if st.Subscription.Server.Enabled {
		if port, ok := parsePublicListenPort(st.Subscription.Server.Listen); ok {
			addPort("tcp", port)
		}
	}

	if hasEnabledACMEHTTP01(st) {
		addPort("tcp", 80)
	}

	return NormalizeFirewallPlan(plan)
}

func hasEnabledACMEHTTP01(st *state.State) bool {
	if st == nil || len(st.Certificates.Providers) == 0 {
		return false
	}
	activeRefs := make(map[string]struct{})
	p := st.Protocols
	addRef := func(ref string) {
		if r := strings.TrimSpace(ref); r != "" {
			activeRefs[r] = struct{}{}
		}
	}
	if p.Hysteria2.Enabled {
		addRef(p.Hysteria2.CertRef)
	}
	if p.AnyTLS.Enabled {
		addRef(p.AnyTLS.CertRef)
	}
	if p.TUICv5.Enabled {
		addRef(p.TUICv5.CertRef)
	}
	if p.VMessWS.Enabled && p.VMessWS.TLS {
		addRef(p.VMessWS.CertRef)
	}
	if p.Naive.Enabled {
		addRef(p.Naive.CertRef)
	}
	if p.VLESSHTTPUpgradeECH.Enabled {
		addRef(p.VLESSHTTPUpgradeECH.CertRef)
	}
	if len(activeRefs) == 0 {
		return false
	}
	for _, prov := range st.Certificates.Providers {
		if _, ok := activeRefs[strings.TrimSpace(prov.Tag)]; !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(prov.Type), "acme") {
			ch := strings.ToLower(strings.TrimSpace(prov.Challenge))
			if ch == "" || ch == "http01" {
				return true
			}
		}
	}
	return false
}

// DetectFirewallBackend 按运行态优先探测防火墙后端：
// 活跃的 ufw / firewalld 优先于仅静态安装但未接管的 nftables / iptables；命令报错或未激活时安全回落。
func DetectFirewallBackend(runner Runner) FirewallBackend {
	r := defaultRunner(runner)
	ctx := context.Background()
	if hasCmd(r, "ufw") {
		if out, err := r.Run(ctx, "ufw", "status"); err == nil && isUFWActiveOutput(out) {
			return FirewallUFW
		}
	}
	if hasCmd(r, "firewall-cmd") {
		if out, err := r.Run(ctx, "firewall-cmd", "--state"); err == nil && isFirewalldRunningOutput(out) {
			return FirewallFirewalld
		}
	}
	switch {
	case hasCmd(r, "nft"):
		return FirewallNFTables
	case hasCmd(r, "iptables"):
		return FirewallIPTables
	default:
		return FirewallNone
	}
}

func isUFWActiveOutput(out string) bool {
	return strings.Contains(strings.ToLower(out), "status: active")
}

func isFirewalldRunningOutput(out string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(out))
	if trimmed == "running" {
		return true
	}
	for _, line := range strings.Split(trimmed, "\n") {
		if strings.TrimSpace(line) == "running" {
			return true
		}
	}
	return false
}

// CleanupAllManagedFirewalls 跨所有可用防火墙后端清理本程序独占命名空间，
// 防止运行期切换过 UFW / firewalld 后卸载留下孤儿规则，绝不触碰非托管规则。
func CleanupAllManagedFirewalls(ctx context.Context, runner Runner, rootDir string) error {
	r := defaultRunner(runner)
	root := normalizeRootDir(rootDir)
	var errs []error

	if hasCmd(r, "nft") {
		if err := NewNFTablesManager(r).Cleanup(ctx); err != nil {
			errs = append(errs, err)
		}
		if err := cleanupNFTTable(ctx, r, NFTNatTableName); err != nil {
			errs = append(errs, err)
		}
	}

	iptMgr := NewIPTablesManager(r, WithFirewallRootDir(root))
	if hasCmd(r, "ufw") {
		if _, err := r.Run(ctx, "ufw", "status"); err == nil {
			if err := iptMgr.cleanupUFWAllows(ctx); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if hasCmd(r, "firewall-cmd") && fileExists(iptMgr.firewalldServicePath()) {
		if err := iptMgr.cleanupFirewalldAllows(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	for _, tool := range []string{"iptables", "ip6tables"} {
		if !hasCmd(r, tool) {
			continue
		}
		if err := iptMgr.cleanupChain(ctx, tool, "", "INPUT", IPTablesInChain); err != nil {
			errs = append(errs, err)
		}
		if err := iptMgr.cleanupChain(ctx, tool, "nat", "PREROUTING", IPTablesNatChain); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// NewFirewallManager 根据宿主机探测结果创建对应的隔离防火墙管理器。
func NewFirewallManager(runner Runner) (FirewallManager, error) {
	r := defaultRunner(runner)
	switch b := DetectFirewallBackend(r); b {
	case FirewallNFTables:
		return NewNFTablesManager(r), nil
	case FirewallUFW:
		return NewIPTablesManager(r, WithFirewallFrontEnd(FirewallUFW)), nil
	case FirewallFirewalld:
		return NewIPTablesManager(r, WithFirewallFrontEnd(FirewallFirewalld)), nil
	case FirewallIPTables:
		return NewIPTablesManager(r), nil
	default:
		return nil, errors.New("no supported firewall backend found (tried nft, ufw, firewall-cmd, iptables)")
	}
}

// NFTablesManager 仅操作独立表 table inet sing_box_aio，绝不执行 flush ruleset。
type NFTablesManager struct {
	runner Runner
}

func NewNFTablesManager(runner Runner) *NFTablesManager {
	return &NFTablesManager{runner: defaultRunner(runner)}
}

func (m *NFTablesManager) Backend() FirewallBackend { return FirewallNFTables }

// RenderNFTablesScript 生成幂等且隔离于 table inet sing_box_aio 的原子 nft 脚本。
func RenderNFTablesScript(plan FirewallPlan) (string, error) {
	if err := ValidateFirewallPlan(plan); err != nil {
		return "", err
	}
	norm := NormalizeFirewallPlan(plan)

	var b strings.Builder
	// 先 add 再 delete 保证首次运行表不存在时 delete 不会中断原子事务，且仅重建自有命名空间表。
	fmt.Fprintf(&b, "add table inet %s\n", NFTTableName)
	fmt.Fprintf(&b, "delete table inet %s\n", NFTTableName)
	if len(norm.AllowRules) == 0 && len(norm.UDPHops) == 0 {
		return b.String(), nil
	}

	fmt.Fprintf(&b, "table inet %s {\n", NFTTableName)
	if len(norm.AllowRules) > 0 {
		b.WriteString("\tchain input {\n")
		b.WriteString("\t\ttype filter hook input priority 0; policy accept;\n")
		for _, r := range norm.AllowRules {
			fmt.Fprintf(&b, "\t\t%s dport %s accept\n", r.Proto, formatNFTPort(r.From, r.To))
		}
		b.WriteString("\t}\n")
	}
	if len(norm.UDPHops) > 0 {
		b.WriteString("\tchain prerouting {\n")
		b.WriteString("\t\ttype nat hook prerouting priority dstnat; policy accept;\n")
		for _, h := range norm.UDPHops {
			// 限定非回环且目的地址为本机，防止劫持 lo 或 Docker / Tailscale 等转发流量。
			fmt.Fprintf(&b, "\t\tiifname != \"lo\" fib daddr type local udp dport %s redirect to :%d\n", formatNFTPort(h.From, h.To), h.TargetPort)
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// Apply 通过 nft -f - 原子提交 table inet sing_box_aio。
func (m *NFTablesManager) Apply(ctx context.Context, plan FirewallPlan) error {
	script, err := RenderNFTablesScript(plan)
	if err != nil {
		return err
	}
	if _, err := m.runner.RunWithStdin(ctx, strings.NewReader(script), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("apply nftables table %s: %w", NFTTableName, err)
	}
	return nil
}

// Cleanup 幂等删除 table inet sing_box_aio；表不存在时返回 nil。
func (m *NFTablesManager) Cleanup(ctx context.Context) error {
	return cleanupNFTTable(ctx, m.runner, NFTTableName)
}

func cleanupNFTTable(ctx context.Context, r Runner, tableName string) error {
	if _, err := r.Run(ctx, "nft", "delete", "table", "inet", tableName); err != nil {
		if isNFTTableMissingError(err) {
			return nil
		}
		return fmt.Errorf("cleanup nftables table %s: %w", tableName, err)
	}
	return nil
}

// RenderNFTablesNATScript 生成隔离于 table inet sing_box_aio_nat 的纯 DNAT 原子脚本。
func RenderNFTablesNATScript(hops []UDPHopRule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "add table inet %s\n", NFTNatTableName)
	fmt.Fprintf(&b, "delete table inet %s\n", NFTNatTableName)
	if len(hops) == 0 {
		return b.String()
	}
	fmt.Fprintf(&b, "table inet %s {\n", NFTNatTableName)
	b.WriteString("\tchain prerouting {\n")
	b.WriteString("\t\ttype nat hook prerouting priority dstnat; policy accept;\n")
	for _, h := range hops {
		fmt.Fprintf(&b, "\t\tiifname != \"lo\" fib daddr type local udp dport %s redirect to :%d\n", formatNFTPort(h.From, h.To), h.TargetPort)
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n")
	return b.String()
}

// DetectNFTDropChains 使用只读 nft -j list ruleset 探测外部表中 policy drop 的 input 基链。
func DetectNFTDropChains(ctx context.Context, r Runner) ([]string, error) {
	runner := defaultRunner(r)
	if !hasCmd(runner, "nft") {
		return nil, nil
	}
	out, err := runner.Run(ctx, "nft", "-j", "list", "ruleset")
	if err != nil {
		return nil, fmt.Errorf("list nftables ruleset: %w", err)
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}

	var doc struct {
		NFTables []struct {
			Chain *struct {
				Family string `json:"family"`
				Table  string `json:"table"`
				Name   string `json:"name"`
				Hook   string `json:"hook"`
				Policy string `json:"policy"`
			} `json:"chain"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, fmt.Errorf("decode nftables ruleset json: %w", err)
	}

	seen := make(map[string]struct{})
	var chains []string
	for _, item := range doc.NFTables {
		c := item.Chain
		if c == nil {
			continue
		}
		if c.Table == NFTTableName || c.Table == NFTNatTableName {
			continue
		}
		if !strings.EqualFold(c.Hook, "input") || !strings.EqualFold(c.Policy, "drop") {
			continue
		}
		label := strings.TrimSpace(fmt.Sprintf("%s %s %s", c.Family, c.Table, c.Name))
		if _, dup := seen[label]; dup {
			continue
		}
		seen[label] = struct{}{}
		chains = append(chains, label)
	}
	sort.Strings(chains)
	return chains, nil
}

// IPTablesOption 配置 iptables 兜底管理器的前端放行适配与测试根目录。
type IPTablesOption func(*IPTablesManager)

// WithFirewallFrontEnd 指定端口放行前端（ufw 或 firewalld）；UDP DNAT 仍由 iptables/ip6tables 自定义链承担。
func WithFirewallFrontEnd(frontend FirewallBackend) IPTablesOption {
	return func(m *IPTablesManager) {
		m.frontend = frontend
	}
}

// WithFirewallRootDir 设置 firewalld 自定义服务 XML 文件的根目录前缀（主要用于离线单测）。
func WithFirewallRootDir(rootDir string) IPTablesOption {
	return func(m *IPTablesManager) {
		m.rootDir = normalizeRootDir(rootDir)
	}
}

// IPTablesManager 通过专属自定义链 SING_BOX_AIO_IN 与 SING_BOX_AIO_NAT 实现最小权限隔离。
type IPTablesManager struct {
	runner   Runner
	frontend FirewallBackend
	rootDir  string
}

func NewIPTablesManager(runner Runner, opts ...IPTablesOption) *IPTablesManager {
	m := &IPTablesManager{
		runner:   defaultRunner(runner),
		frontend: FirewallIPTables,
		rootDir:  "/",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

func (m *IPTablesManager) Backend() FirewallBackend {
	if m.frontend == "" {
		return FirewallIPTables
	}
	return m.frontend
}

func (m *IPTablesManager) ipTools() []string {
	tools := []string{"iptables"}
	if hasCmd(m.runner, "ip6tables") {
		tools = append(tools, "ip6tables")
	}
	return tools
}

func (m *IPTablesManager) useNFTNatFallback() bool {
	return (m.frontend == FirewallUFW || m.frontend == FirewallFirewalld) &&
		!hasCmd(m.runner, "iptables") &&
		hasCmd(m.runner, "nft")
}

// Apply 仅刷新并重建自有链 SING_BOX_AIO_IN / SING_BOX_AIO_NAT，确保主链有且仅有一条跳转规则。
func (m *IPTablesManager) Apply(ctx context.Context, plan FirewallPlan) error {
	if err := ValidateFirewallPlan(plan); err != nil {
		return err
	}
	norm := NormalizeFirewallPlan(plan)

	switch m.frontend {
	case FirewallUFW:
		if err := m.applyUFWAllows(ctx, norm.AllowRules); err != nil {
			return err
		}
	case FirewallFirewalld:
		if err := m.applyFirewalldAllows(ctx, norm.AllowRules); err != nil {
			return err
		}
	}

	if m.useNFTNatFallback() {
		return m.applyNFTNatFallback(ctx, norm.UDPHops)
	}

	manageFilterChain := m.frontend == "" || m.frontend == FirewallIPTables
	for _, tool := range m.ipTools() {
		if manageFilterChain {
			if err := m.applyFilterChain(ctx, tool, norm.AllowRules); err != nil {
				if tool == "ip6tables" && isIPv6UnavailableError(err) {
					continue
				}
				return err
			}
		}
		if err := m.applyNatChain(ctx, tool, norm.UDPHops); err != nil {
			if tool == "ip6tables" && isIPv6UnavailableError(err) {
				continue
			}
			return err
		}
	}
	return nil
}

// Cleanup 仅移除指向自有链的跳转规则并清空删除自有链，严禁执行全局 flush。
func (m *IPTablesManager) Cleanup(ctx context.Context) error {
	var errs []error

	switch m.frontend {
	case FirewallUFW:
		if err := m.cleanupUFWAllows(ctx); err != nil {
			errs = append(errs, err)
		}
	case FirewallFirewalld:
		if err := m.cleanupFirewalldAllows(ctx); err != nil {
			errs = append(errs, err)
		}
	}

	if m.useNFTNatFallback() {
		if err := cleanupNFTTable(ctx, m.runner, NFTNatTableName); err != nil {
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	}

	for _, tool := range m.ipTools() {
		if err := m.cleanupChain(ctx, tool, "", "INPUT", IPTablesInChain); err != nil {
			if !(tool == "ip6tables" && isIPv6UnavailableError(err)) {
				errs = append(errs, err)
			}
		}
		if err := m.cleanupChain(ctx, tool, "nat", "PREROUTING", IPTablesNatChain); err != nil {
			if !(tool == "ip6tables" && isIPv6UnavailableError(err)) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (m *IPTablesManager) applyNFTNatFallback(ctx context.Context, hops []UDPHopRule) error {
	script := RenderNFTablesNATScript(hops)
	if _, err := m.runner.RunWithStdin(ctx, strings.NewReader(script), "nft", "-f", "-"); err != nil {
		return fmt.Errorf("apply nftables nat fallback table %s: %w", NFTNatTableName, err)
	}
	return nil
}

func (m *IPTablesManager) applyFilterChain(ctx context.Context, tool string, rules []PortRule) error {
	if len(rules) == 0 {
		return m.cleanupChain(ctx, tool, "", "INPUT", IPTablesInChain)
	}
	ruleLines := make([]string, 0, len(rules))
	ruleArgs := make([][]string, 0, len(rules))
	for _, r := range rules {
		portSpec := formatIPTablesPort(r.From, r.To)
		ruleLines = append(ruleLines, fmt.Sprintf("-A %s -p %s --dport %s -j ACCEPT", IPTablesInChain, r.Proto, portSpec))
		ruleArgs = append(ruleArgs, []string{"-p", r.Proto, "--dport", portSpec, "-j", "ACCEPT"})
	}
	return m.applyChainAtomic(ctx, tool, "", "INPUT", IPTablesInChain, ruleLines, ruleArgs)
}

func (m *IPTablesManager) applyNatChain(ctx context.Context, tool string, hops []UDPHopRule) error {
	if len(hops) == 0 {
		return m.cleanupChain(ctx, tool, "nat", "PREROUTING", IPTablesNatChain)
	}
	ruleLines := make([]string, 0, len(hops))
	ruleArgs := make([][]string, 0, len(hops))
	for _, h := range hops {
		portSpec := formatIPTablesPort(h.From, h.To)
		ruleLines = append(ruleLines, fmt.Sprintf("-A %s ! -i lo -m addrtype --dst-type LOCAL -p udp --dport %s -j REDIRECT --to-ports %d", IPTablesNatChain, portSpec, h.TargetPort))
		ruleArgs = append(ruleArgs, []string{
			"!", "-i", "lo",
			"-m", "addrtype",
			"--dst-type", "LOCAL",
			"-p", "udp",
			"--dport", portSpec,
			"-j", "REDIRECT",
			"--to-ports", strconv.Itoa(h.TargetPort),
		})
	}
	return m.applyChainAtomic(ctx, tool, "nat", "PREROUTING", IPTablesNatChain, ruleLines, ruleArgs)
}

func (m *IPTablesManager) applyChainAtomic(ctx context.Context, tool, table, parent, chain string, restoreRules []string, ruleArgs [][]string) error {
	restoreTool := tool + "-restore"
	if hasCmd(m.runner, restoreTool) {
		tbl := table
		if tbl == "" {
			tbl = "filter"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "*%s\n", tbl)
		fmt.Fprintf(&b, ":%s - [0:0]\n", chain)
		fmt.Fprintf(&b, "-F %s\n", chain)
		for _, line := range restoreRules {
			b.WriteString(line)
			b.WriteByte('\n')
		}
		b.WriteString("COMMIT\n")
		if _, err := m.runner.RunWithStdin(ctx, strings.NewReader(b.String()), restoreTool, "--noflush"); err != nil {
			return fmt.Errorf("%s --noflush %s/%s: %w", restoreTool, tbl, chain, err)
		}
		return m.ensureJump(ctx, tool, table, parent, chain)
	}

	// 回退到临时链交换（_NEW -> 切换跳转 -> 删除旧链 -> 重命名），消除清空-追加窗口。
	staging := chain + "_NEW"
	if err := m.cleanupChain(ctx, tool, table, parent, staging); err != nil {
		return err
	}
	if err := m.ensureChain(ctx, tool, table, staging); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-F", staging)...); err != nil {
		return fmt.Errorf("%s flush %s: %w", tool, staging, err)
	}
	for _, ra := range ruleArgs {
		args := append([]string{"-A", staging}, ra...)
		if _, err := m.runner.Run(ctx, tool, tableArgs(table, args...)...); err != nil {
			_ = m.cleanupChain(ctx, tool, table, parent, staging)
			return fmt.Errorf("%s append %s: %w", tool, staging, err)
		}
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-I", parent, "1", "-j", staging)...); err != nil {
		_ = m.cleanupChain(ctx, tool, table, parent, staging)
		return fmt.Errorf("%s insert jump %s -> %s: %w", tool, parent, staging, err)
	}
	if err := m.cleanupChain(ctx, tool, table, parent, chain); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-E", staging, chain)...); err != nil {
		return fmt.Errorf("%s rename %s -> %s: %w", tool, staging, chain, err)
	}
	return nil
}

func (m *IPTablesManager) ensureChain(ctx context.Context, tool, table, chain string) error {
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-n", "-L", chain)...); err == nil {
		return nil
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-N", chain)...); err != nil {
		return fmt.Errorf("%s create chain %s: %w", tool, chain, err)
	}
	return nil
}

func (m *IPTablesManager) ensureJump(ctx context.Context, tool, table, parent, chain string) error {
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-C", parent, "-j", chain)...); err == nil {
		return nil
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-I", parent, "1", "-j", chain)...); err != nil {
		return fmt.Errorf("%s insert jump %s -> %s: %w", tool, parent, chain, err)
	}
	return nil
}

func (m *IPTablesManager) cleanupChain(ctx context.Context, tool, table, parent, chain string) error {
	for i := 0; i < maxJumpDeleteLoop; i++ {
		if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-C", parent, "-j", chain)...); err != nil {
			break
		}
		if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-D", parent, "-j", chain)...); err != nil {
			return fmt.Errorf("%s delete jump %s -> %s: %w", tool, parent, chain, err)
		}
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-n", "-L", chain)...); err != nil {
		return nil
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-F", chain)...); err != nil {
		return fmt.Errorf("%s flush chain %s: %w", tool, chain, err)
	}
	if _, err := m.runner.Run(ctx, tool, tableArgs(table, "-X", chain)...); err != nil {
		return fmt.Errorf("%s delete chain %s: %w", tool, chain, err)
	}
	return nil
}

func (m *IPTablesManager) applyUFWAllows(ctx context.Context, rules []PortRule) error {
	if err := m.cleanupUFWAllows(ctx); err != nil {
		return err
	}
	for _, r := range rules {
		spec := fmt.Sprintf("%s/%s", formatIPTablesPort(r.From, r.To), r.Proto)
		if _, err := m.runner.Run(ctx, "ufw", "allow", spec, "comment", ufwRuleComment); err != nil {
			return fmt.Errorf("ufw allow %s: %w", spec, err)
		}
	}
	return nil
}

func (m *IPTablesManager) cleanupUFWAllows(ctx context.Context) error {
	out, err := m.runner.Run(ctx, "ufw", "status", "numbered")
	if err != nil {
		return fmt.Errorf("ufw status numbered: %w", err)
	}
	nums := parseUFWCommentedRuleNumbers(out, ufwRuleComment)
	// 逆序删除编号，防止前一条删除导致后续规则编号偏移。
	for i := len(nums) - 1; i >= 0; i-- {
		if _, err := m.runner.Run(ctx, "ufw", "--force", "delete", strconv.Itoa(nums[i])); err != nil {
			return fmt.Errorf("ufw delete rule %d: %w", nums[i], err)
		}
	}
	return nil
}

func (m *IPTablesManager) firewalldServicePath() string {
	return filepath.Join(m.rootDir, "etc/firewalld/services", firewalldServiceName+".xml")
}

func (m *IPTablesManager) applyFirewalldAllows(ctx context.Context, rules []PortRule) error {
	if len(rules) == 0 {
		return m.cleanupFirewalldAllows(ctx)
	}
	path := m.firewalldServicePath()
	xml := renderFirewalldServiceXML(rules)
	if err := atomicWriteFile(path, []byte(xml), 0o644); err != nil {
		return fmt.Errorf("write firewalld service %s: %w", path, err)
	}
	// 先 reload 让 firewalld 加载新写入的服务 XML，避免首次 --add-service 报 INVALID_SERVICE。
	if _, err := m.runner.Run(ctx, "firewall-cmd", "--reload"); err != nil {
		return fmt.Errorf("firewalld reload before add-service: %w", err)
	}
	if _, err := m.runner.Run(ctx, "firewall-cmd", "--permanent", "--query-service="+firewalldServiceName); err != nil {
		if _, addErr := m.runner.Run(ctx, "firewall-cmd", "--permanent", "--add-service="+firewalldServiceName); addErr != nil {
			return fmt.Errorf("firewalld add service %s: %w", firewalldServiceName, addErr)
		}
	}
	if _, err := m.runner.Run(ctx, "firewall-cmd", "--reload"); err != nil {
		return fmt.Errorf("firewalld reload: %w", err)
	}
	return nil
}

func (m *IPTablesManager) cleanupFirewalldAllows(ctx context.Context) error {
	path := m.firewalldServicePath()
	existed := fileExists(path)
	if existed {
		_, _ = m.runner.Run(ctx, "firewall-cmd", "--permanent", "--remove-service="+firewalldServiceName)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove firewalld service %s: %w", path, err)
		}
		if _, err := m.runner.Run(ctx, "firewall-cmd", "--reload"); err != nil {
			return fmt.Errorf("firewalld reload after cleanup: %w", err)
		}
	}
	return nil
}

func renderFirewalldServiceXML(rules []PortRule) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	b.WriteString("<service>\n")
	b.WriteString("  <short>sing-box-aio</short>\n")
	b.WriteString("  <description>Managed by sing-box-aio</description>\n")
	for _, r := range rules {
		fmt.Fprintf(&b, "  <port protocol=\"%s\" port=\"%s\"/>\n", r.Proto, formatNFTPort(r.From, r.To))
	}
	b.WriteString("</service>\n")
	return b.String()
}

func parseUFWCommentedRuleNumbers(output, comment string) []int {
	var nums []int
	marker := "# " + comment
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") || !strings.Contains(trimmed, marker) {
			continue
		}
		end := strings.Index(trimmed, "]")
		if end <= 1 {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(trimmed[1:end]))
		if err == nil && n > 0 {
			nums = append(nums, n)
		}
	}
	sort.Ints(nums)
	return nums
}

func tableArgs(table string, args ...string) []string {
	if table == "" {
		return args
	}
	out := make([]string, 0, len(args)+2)
	out = append(out, "-t", table)
	return append(out, args...)
}

func mergePortRules(rules []PortRule) []PortRule {
	if len(rules) == 0 {
		return nil
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Proto != rules[j].Proto {
			return rules[i].Proto < rules[j].Proto
		}
		if rules[i].From != rules[j].From {
			return rules[i].From < rules[j].From
		}
		return rules[i].To < rules[j].To
	})

	out := []PortRule{rules[0]}
	for _, r := range rules[1:] {
		last := &out[len(out)-1]
		if last.Proto == r.Proto && r.From <= last.To+1 {
			if r.To > last.To {
				last.To = r.To
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func parsePublicListenPort(listen string) (int, bool) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return 0, false
	}
	if host != "" {
		if addr, parseErr := netip.ParseAddr(host); parseErr == nil && addr.IsLoopback() {
			return 0, false
		}
		if strings.EqualFold(host, "localhost") {
			return 0, false
		}
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || !isValidPort(p) {
		return 0, false
	}
	return p, true
}

func formatNFTPort(from, to int) string {
	if from == to {
		return strconv.Itoa(from)
	}
	return fmt.Sprintf("%d-%d", from, to)
}

func formatIPTablesPort(from, to int) string {
	if from == to {
		return strconv.Itoa(from)
	}
	return fmt.Sprintf("%d:%d", from, to)
}

func isValidPort(p int) bool {
	return p >= 1 && p <= 65535
}

func hasCmd(r Runner, name string) bool {
	_, err := r.LookPath(name)
	return err == nil
}

func isNFTTableMissingError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such file or directory") || strings.Contains(msg, "does not exist")
}

func isIPv6UnavailableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "can't initialize ip6tables table") ||
		strings.Contains(msg, "unable to initialize table") ||
		strings.Contains(msg, "address family not supported") ||
		strings.Contains(msg, "protocol not supported") ||
		strings.Contains(msg, "ipv6 is disabled")
}
