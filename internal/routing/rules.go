package routing

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// OutboundDirect 表示直连出口。
	OutboundDirect = "direct"
	// OutboundBlock 表示服务端阻断出口。
	OutboundBlock = "block"
	// OutboundReject 表示客户端拒绝/拦截出口。
	OutboundReject = "reject"
	// OutboundProxy 表示客户端默认代理出口。
	OutboundProxy = "proxy"
	// OutboundWARP 表示 Cloudflare WARP WireGuard 出口。
	OutboundWARP = "warp"

	// ScopeServer 表示仅作用于服务端分流。
	ScopeServer = "server"
	// ScopeClient 表示仅作用于客户端分流。
	ScopeClient = "client"
	// ScopeBoth 表示同时作用于服务端与客户端分流。
	ScopeBoth = "both"

	// SourcePrivate 表示内置 private/privateip 保护层。
	SourcePrivate = "private"
	// SourceCustom 表示用户高优先级自定义规则层。
	SourceCustom = "custom"
	// SourceServer 表示服务端业务分流规则层。
	SourceServer = "server"
	// SourcePreset 表示客户端预设规则集层。
	SourcePreset = "preset"
	// SourceFinal 表示默认兜底规则层。
	SourceFinal = "final"
)

var (
	// ErrInvalidRule 表示规则或外部出口参数校验失败。
	ErrInvalidRule = errors.New("invalid routing rule")
	// ErrRuleNotFound 表示 Move 操作指定的规则或外部出口不存在。
	ErrRuleNotFound = errors.New("routing entry not found")
)

var reservedOutboundTags = map[string]struct{}{
	OutboundDirect: {},
	OutboundBlock:  {},
	OutboundReject: {},
	OutboundProxy:  {},
	OutboundWARP:   {},
}

// RuleSpec 描述经优先级排序后的单条生效分流规则。
type RuleSpec struct {
	ID       string
	Name     string
	Source   string
	Outbound string
	RuleSets []string
	Domains  []string
	IPCIDRs  []string
	Final    bool
}

// AddExternalOutbound 幂等添加或更新外部出口；禁止覆盖内置保留标签。
func AddExternalOutbound(st *state.State, ob state.ExternalOutbound) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	ob.Tag = strings.TrimSpace(ob.Tag)
	ob.Type = strings.ToLower(strings.TrimSpace(ob.Type))
	ob.Server = strings.TrimSpace(ob.Server)
	ob.Detour = strings.TrimSpace(ob.Detour)
	if ob.Tag == "" {
		return fmt.Errorf("%w: external outbound tag must not be empty", ErrInvalidRule)
	}
	if _, reserved := reservedOutboundTags[ob.Tag]; reserved {
		return fmt.Errorf("%w: external outbound tag %q is reserved", ErrInvalidRule, ob.Tag)
	}
	if ob.Type == "" {
		return fmt.Errorf("%w: external outbound type must not be empty", ErrInvalidRule)
	}
	if ob.ServerPort < 0 || ob.ServerPort > 65535 {
		return fmt.Errorf("%w: external outbound server_port %d out of range", ErrInvalidRule, ob.ServerPort)
	}
	switch ob.Type {
	case "socks", "http", "wireguard", "vless", "hysteria2", "anytls", "shadowsocks":
		if err := state.ValidateExternalOutbound(ob); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidRule, err)
		}
	default:
		return fmt.Errorf("%w: unsupported external outbound type %q (allowed: socks, http, wireguard, vless, hysteria2, anytls, shadowsocks)", ErrInvalidRule, ob.Type)
	}

	candidate := make([]state.ExternalOutbound, len(st.Routing.ExternalOutbounds))
	copy(candidate, st.Routing.ExternalOutbounds)
	replaced := false
	for i, existing := range candidate {
		if existing.Tag == ob.Tag {
			candidate[i] = ob
			replaced = true
			break
		}
	}
	if !replaced {
		candidate = append(candidate, ob)
	}
	if err := state.ValidateExternalOutboundDetours(candidate, st.Routing.WARP.Enabled); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidRule, err)
	}
	st.Routing.ExternalOutbounds = candidate
	return nil
}

// DeleteExternalOutbound 幂等删除外部出口；若仍被规则引用则拒绝删除。
func DeleteExternalOutbound(st *state.State, tag string) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	t := strings.TrimSpace(tag)
	if t == "" {
		return fmt.Errorf("%w: external outbound tag must not be empty", ErrInvalidRule)
	}
	for _, r := range st.Routing.ServerRules {
		if r.Outbound == t {
			return fmt.Errorf("%w: external outbound %q is referenced by server rule %q", ErrInvalidRule, t, r.ID)
		}
	}
	for _, r := range st.Routing.CustomRules {
		if r.Outbound == t {
			return fmt.Errorf("%w: external outbound %q is referenced by custom rule %q", ErrInvalidRule, t, r.ID)
		}
	}
	for _, ob := range st.Routing.ExternalOutbounds {
		if strings.TrimSpace(ob.Detour) == t {
			return fmt.Errorf("%w: external outbound %q is referenced as detour by %q", ErrInvalidRule, t, ob.Tag)
		}
	}
	for i, existing := range st.Routing.ExternalOutbounds {
		if existing.Tag == t {
			st.Routing.ExternalOutbounds = slices.Delete(st.Routing.ExternalOutbounds, i, i+1)
			return nil
		}
	}
	return nil
}

// ListExternalOutbounds 返回外部出口列表副本。
func ListExternalOutbounds(st *state.State) []state.ExternalOutbound {
	if st == nil {
		return nil
	}
	out := make([]state.ExternalOutbound, len(st.Routing.ExternalOutbounds))
	copy(out, st.Routing.ExternalOutbounds)
	return out
}

// MoveExternalOutbound 将指定外部出口移动到目标索引位置。
func MoveExternalOutbound(st *state.State, tag string, index int) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	t := strings.TrimSpace(tag)
	items := st.Routing.ExternalOutbounds
	from := -1
	for i, ob := range items {
		if ob.Tag == t {
			from = i
			break
		}
	}
	if from == -1 {
		return fmt.Errorf("%w: external outbound %q", ErrRuleNotFound, t)
	}
	if index < 0 || index >= len(items) {
		return fmt.Errorf("%w: target index %d out of range [0, %d)", ErrInvalidRule, index, len(items))
	}
	st.Routing.ExternalOutbounds = moveSliceItem(items, from, index)
	return nil
}

// AddServerRule 幂等添加或更新服务端出站分流规则。
func AddServerRule(st *state.State, rule state.ServerRule) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	rule.ID = strings.TrimSpace(rule.ID)
	rule.Name = strings.TrimSpace(rule.Name)
	rule.Outbound = strings.TrimSpace(rule.Outbound)
	rule.RuleSets = cleanStringSlice(rule.RuleSets)
	rule.Domains = cleanStringSlice(rule.Domains)
	rule.IPCIDRs = cleanStringSlice(rule.IPCIDRs)

	if rule.ID == "" {
		return fmt.Errorf("%w: server rule id must not be empty", ErrInvalidRule)
	}
	if !hasMatcher(rule.RuleSets, rule.Domains, rule.IPCIDRs) {
		return fmt.Errorf("%w: server rule %q must specify at least one rule_set, domain, or ip_cidr", ErrInvalidRule, rule.ID)
	}
	if err := validateRuleMatchers("server rule", rule.ID, rule.RuleSets, rule.IPCIDRs); err != nil {
		return err
	}
	if !IsValidOutbound(st, ScopeServer, rule.Outbound) {
		return fmt.Errorf("%w: server rule %q references unavailable outbound %q", ErrInvalidRule, rule.ID, rule.Outbound)
	}

	for i, existing := range st.Routing.ServerRules {
		if existing.ID == rule.ID {
			st.Routing.ServerRules[i] = rule
			return nil
		}
	}
	st.Routing.ServerRules = append(st.Routing.ServerRules, rule)
	return nil
}

// DeleteServerRule 幂等删除服务端分流规则。
func DeleteServerRule(st *state.State, id string) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	target := strings.TrimSpace(id)
	if target == "" {
		return fmt.Errorf("%w: server rule id must not be empty", ErrInvalidRule)
	}
	for i, r := range st.Routing.ServerRules {
		if r.ID == target {
			st.Routing.ServerRules = slices.Delete(st.Routing.ServerRules, i, i+1)
			return nil
		}
	}
	return nil
}

// ListServerRules 返回服务端分流规则列表副本。
func ListServerRules(st *state.State) []state.ServerRule {
	if st == nil {
		return nil
	}
	out := make([]state.ServerRule, len(st.Routing.ServerRules))
	copy(out, st.Routing.ServerRules)
	return out
}

// MoveServerRule 将指定服务端分流规则移动到目标索引位置。
func MoveServerRule(st *state.State, id string, index int) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	target := strings.TrimSpace(id)
	items := st.Routing.ServerRules
	from := -1
	for i, r := range items {
		if r.ID == target {
			from = i
			break
		}
	}
	if from == -1 {
		return fmt.Errorf("%w: server rule %q", ErrRuleNotFound, target)
	}
	if index < 0 || index >= len(items) {
		return fmt.Errorf("%w: target index %d out of range [0, %d)", ErrInvalidRule, index, len(items))
	}
	st.Routing.ServerRules = moveSliceItem(items, from, index)
	return nil
}

// AddCustomRule 幂等添加或更新用户高优先级自定义规则。
func AddCustomRule(st *state.State, rule state.CustomRule) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	rule.ID = strings.TrimSpace(rule.ID)
	rule.Name = strings.TrimSpace(rule.Name)
	rule.Scope = strings.ToLower(strings.TrimSpace(rule.Scope))
	rule.Outbound = strings.TrimSpace(rule.Outbound)
	rule.RuleSets = cleanStringSlice(rule.RuleSets)
	rule.Domains = cleanStringSlice(rule.Domains)
	rule.IPCIDRs = cleanStringSlice(rule.IPCIDRs)

	if rule.ID == "" {
		return fmt.Errorf("%w: custom rule id must not be empty", ErrInvalidRule)
	}
	if rule.Scope != ScopeServer && rule.Scope != ScopeClient && rule.Scope != ScopeBoth {
		return fmt.Errorf("%w: custom rule %q has invalid scope %q (must be server, client, or both)", ErrInvalidRule, rule.ID, rule.Scope)
	}
	if !hasMatcher(rule.RuleSets, rule.Domains, rule.IPCIDRs) {
		return fmt.Errorf("%w: custom rule %q must specify at least one rule_set, domain, or ip_cidr", ErrInvalidRule, rule.ID)
	}
	if err := validateRuleMatchers("custom rule", rule.ID, rule.RuleSets, rule.IPCIDRs); err != nil {
		return err
	}
	if !IsValidOutbound(st, rule.Scope, rule.Outbound) {
		return fmt.Errorf("%w: custom rule %q references unavailable outbound %q for scope %q", ErrInvalidRule, rule.ID, rule.Outbound, rule.Scope)
	}

	for i, existing := range st.Routing.CustomRules {
		if existing.ID == rule.ID {
			st.Routing.CustomRules[i] = rule
			return nil
		}
	}
	st.Routing.CustomRules = append(st.Routing.CustomRules, rule)
	return nil
}

// DeleteCustomRule 幂等删除用户自定义规则。
func DeleteCustomRule(st *state.State, id string) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	target := strings.TrimSpace(id)
	if target == "" {
		return fmt.Errorf("%w: custom rule id must not be empty", ErrInvalidRule)
	}
	for i, r := range st.Routing.CustomRules {
		if r.ID == target {
			st.Routing.CustomRules = slices.Delete(st.Routing.CustomRules, i, i+1)
			return nil
		}
	}
	return nil
}

// ListCustomRules 返回用户自定义规则列表副本。
func ListCustomRules(st *state.State) []state.CustomRule {
	if st == nil {
		return nil
	}
	out := make([]state.CustomRule, len(st.Routing.CustomRules))
	copy(out, st.Routing.CustomRules)
	return out
}

// MoveCustomRule 将指定用户自定义规则移动到目标索引位置。
func MoveCustomRule(st *state.State, id string, index int) error {
	if st == nil {
		return fmt.Errorf("%w: state is nil", ErrInvalidRule)
	}
	target := strings.TrimSpace(id)
	items := st.Routing.CustomRules
	from := -1
	for i, r := range items {
		if r.ID == target {
			from = i
			break
		}
	}
	if from == -1 {
		return fmt.Errorf("%w: custom rule %q", ErrRuleNotFound, target)
	}
	if index < 0 || index >= len(items) {
		return fmt.Errorf("%w: target index %d out of range [0, %d)", ErrInvalidRule, index, len(items))
	}
	st.Routing.CustomRules = moveSliceItem(items, from, index)
	return nil
}

// IsValidOutbound 检查目标 outbound tag 在给定作用域下是否可用。
func IsValidOutbound(st *state.State, scope, tag string) bool {
	if st == nil {
		return false
	}
	t := strings.TrimSpace(tag)
	if t == "" {
		return false
	}
	switch t {
	case OutboundDirect, OutboundBlock, OutboundReject:
		return true
	case OutboundWARP:
		return scope == ScopeServer && st.Routing.WARP.Enabled
	case OutboundProxy:
		return scope == ScopeClient
	}
	if scope == ScopeClient {
		for _, g := range PresetRules(st.Routing.ClientProfile.Preset, st.Routing.ClientProfile.BlockAds) {
			if g.Action == "fakeip_filter" || g.Name == "private" {
				continue
			}
			if g.Outbound == t {
				return true
			}
		}
		return false
	}
	if scope == ScopeServer {
		for _, ob := range st.Routing.ExternalOutbounds {
			if ob.Tag == t {
				return true
			}
		}
	}
	return false
}

// EffectiveServerRules 输出严格排序后的服务端生效规则链：
// 已启用的 custom_rules(server/both) -> 已启用的 server_rules -> 内置 private 安全兜底 -> final(direct)。
func EffectiveServerRules(st *state.State) []RuleSpec {
	if st == nil {
		return nil
	}
	rules := make([]RuleSpec, 0, 2+len(st.Routing.CustomRules)+len(st.Routing.ServerRules))

	for _, cr := range st.Routing.CustomRules {
		if !cr.Enabled || (cr.Scope != ScopeServer && cr.Scope != ScopeBoth) {
			continue
		}
		rules = append(rules, RuleSpec{
			ID:       cr.ID,
			Name:     cr.Name,
			Source:   SourceCustom,
			Outbound: cr.Outbound,
			RuleSets: slices.Clone(cr.RuleSets),
			Domains:  slices.Clone(cr.Domains),
			IPCIDRs:  slices.Clone(cr.IPCIDRs),
		})
	}

	for _, sr := range st.Routing.ServerRules {
		if !sr.Enabled {
			continue
		}
		rules = append(rules, RuleSpec{
			ID:       sr.ID,
			Name:     sr.Name,
			Source:   SourceServer,
			Outbound: sr.Outbound,
			RuleSets: slices.Clone(sr.RuleSets),
			Domains:  slices.Clone(sr.Domains),
			IPCIDRs:  slices.Clone(sr.IPCIDRs),
		})
	}

	rules = append(rules, RuleSpec{
		ID:       "builtin-private",
		Name:     "private",
		Source:   SourcePrivate,
		Outbound: OutboundDirect,
	})

	rules = append(rules, RuleSpec{
		ID:       "builtin-final",
		Name:     "final",
		Source:   SourceFinal,
		Outbound: OutboundDirect,
		Final:    true,
	})
	return rules
}

// EffectiveClientRules 输出严格排序后的客户端生效规则链：
// private/privateip -> 已启用的 custom_rules(client/both) -> 预设规则组（cn 在 proxy 前，cnip 在 proxy 后）-> final。
// fakeip-filter 仅用于 DNS 层过滤，不进入数据面路由规则链。
func EffectiveClientRules(st *state.State) []RuleSpec {
	if st == nil {
		return nil
	}
	preset := PresetRules(st.Routing.ClientProfile.Preset, st.Routing.ClientProfile.BlockAds)
	rules := make([]RuleSpec, 0, 2+len(st.Routing.CustomRules)+len(preset))
	rules = append(rules, RuleSpec{
		ID:       "builtin-private",
		Name:     "private",
		Source:   SourcePrivate,
		Outbound: OutboundDirect,
		RuleSets: []string{"private", "privateip"},
	})

	for _, cr := range st.Routing.CustomRules {
		if !cr.Enabled || (cr.Scope != ScopeClient && cr.Scope != ScopeBoth) {
			continue
		}
		rules = append(rules, RuleSpec{
			ID:       cr.ID,
			Name:     cr.Name,
			Source:   SourceCustom,
			Outbound: cr.Outbound,
			RuleSets: slices.Clone(cr.RuleSets),
			Domains:  slices.Clone(cr.Domains),
			IPCIDRs:  slices.Clone(cr.IPCIDRs),
		})
	}

	for _, g := range preset {
		if g.Name == "private" || g.Action == "fakeip_filter" {
			continue
		}
		rules = append(rules, RuleSpec{
			ID:       "preset-" + g.Name,
			Name:     g.Name,
			Source:   SourcePreset,
			Outbound: g.Outbound,
			RuleSets: slices.Clone(g.RuleSets),
		})
	}

	finalOutbound := strings.TrimSpace(st.Routing.ClientProfile.FinalPolicy)
	if finalOutbound == "" {
		finalOutbound = OutboundProxy
	}
	rules = append(rules, RuleSpec{
		ID:       "builtin-final",
		Name:     "final",
		Source:   SourceFinal,
		Outbound: finalOutbound,
		Final:    true,
	})
	return rules
}

func hasMatcher(ruleSets, domains, ipCIDRs []string) bool {
	return len(ruleSets) > 0 || len(domains) > 0 || len(ipCIDRs) > 0
}

func validateRuleMatchers(kind, id string, ruleSets, ipCIDRs []string) error {
	for _, tag := range ruleSets {
		if err := ValidateRulesetTag(tag); err != nil {
			return fmt.Errorf("%w: %s %q has invalid rule_set %q: %v", ErrInvalidRule, kind, id, tag, err)
		}
	}
	for _, cidr := range ipCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("%w: %s %q has invalid ip_cidr %q: %v", ErrInvalidRule, kind, id, cidr, err)
		}
	}
	return nil
}

func cleanStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func moveSliceItem[T any](items []T, from, to int) []T {
	if from == to {
		return items
	}
	item := items[from]
	items = slices.Delete(items, from, from+1)
	items = slices.Insert(items, to, item)
	return items
}
