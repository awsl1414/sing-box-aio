package routing

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// ProviderDustinWin 为默认规则集源（DustinWin/ruleset_geodata）。
	ProviderDustinWin = "dustinwin"
	// ProviderMetaCubeX 为内置备选规则集源（MetaCubeX/meta-rules-dat）。
	ProviderMetaCubeX = "metacubex"
	// ProviderCustom 为用户自定义 URL 模板规则集源。
	ProviderCustom = "custom"

	// MirrorGitHub 直接使用 GitHub Releases / raw.githubusercontent.com。
	MirrorGitHub = "github"
	// MirrorJSDelivr 使用 jsDelivr GitHub CDN。
	MirrorJSDelivr = "jsdelivr"
	// MirrorSelfHosted 使用本机 sub-server 托管的 /rules/<token>/ 入口。
	MirrorSelfHosted = "self-hosted"
	// MirrorCustomURL 在原始规则集 URL 前拼接用户自定义镜像前缀。
	MirrorCustomURL = "custom_url"

	// PresetMinimal 为极简分流预设（基础保护 + 国内直连 + 代理）。
	PresetMinimal = "minimal"
	// PresetBalanced 为标准分流预设（增加独立 AI、流媒体与 Telegram 分组）。
	PresetBalanced = "balanced"
	// PresetFull 为精细全分组预设。
	PresetFull = "full"

	// FormatSRS 为 sing-box 二进制规则集后缀。
	FormatSRS = "srs"
	// FormatMRS 为 Mihomo 二进制规则集后缀。
	FormatMRS = "mrs"

	// KindDomain 表示域名规则集。
	KindDomain = "domain"
	// KindIP 表示 IP CIDR 规则集。
	KindIP = "ip"

	// DefaultCacheDir 是规则集本地缓存默认目录。
	DefaultCacheDir = app.DefaultRulesetCacheDir
)

const (
	dustinWinSRSReleaseBase = "https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset"
	dustinWinMRSReleaseBase = "https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset"
	dustinWinSRSCDNBase     = "https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@sing-box-ruleset"
	dustinWinMRSCDNBase     = "https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@mihomo-ruleset"

	metaCubeXSingRawBase = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo"
	metaCubeXMetaRawBase = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo"
	metaCubeXSingCDNBase = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo"
	metaCubeXMetaCDNBase = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo"
)

// ErrInvalidRuleset 表示规则集逻辑名、Provider、模板或镜像参数不合法。
var ErrInvalidRuleset = errors.New("invalid ruleset configuration")

// LogicalRuleset 描述逻辑规则集名与双核上游仓库路径的对称映射。
type LogicalRuleset struct {
	Name      string
	Kind      string
	DustinWin string
	// MetaCubeX 为相对于 geo/ 目录的无后缀路径；留空表示上游未发布该规则集，需显式回退至 DustinWin。
	MetaCubeX string
}

// ResolvedRuleset 表示某个逻辑规则集在指定 Provider 与 Mirror 下的最终双端下载地址。
type ResolvedRuleset struct {
	LogicalName      string
	Provider         string
	Mirror           string
	Kind             string
	SRSURL           string
	MRSURL           string
	FallbackProvider string
}

// PresetGroup 描述客户端分流预设中的一条策略分组规则。
type PresetGroup struct {
	Name     string
	Outbound string
	RuleSets []string
	Action   string
}

var coreLogicalRulesets = []LogicalRuleset{
	{Name: "private", Kind: KindDomain, DustinWin: "private", MetaCubeX: "geosite/private"},
	{Name: "privateip", Kind: KindIP, DustinWin: "privateip", MetaCubeX: "geoip/private"},
	{Name: "cn", Kind: KindDomain, DustinWin: "cn", MetaCubeX: "geosite/cn"},
	{Name: "cnip", Kind: KindIP, DustinWin: "cnip", MetaCubeX: "geoip/cn"},
	// MetaCubeX/meta-rules-dat 未发布 fakeip-filter.{srs,mrs}，留空以显式回退至 DustinWin，避免静默 404。
	{Name: "fakeip-filter", Kind: KindDomain, DustinWin: "fakeip-filter", MetaCubeX: ""},
	{Name: "proxy", Kind: KindDomain, DustinWin: "proxy", MetaCubeX: "geosite/geolocation-!cn"},
	{Name: "ads", Kind: KindDomain, DustinWin: "ads", MetaCubeX: "geosite/category-ads-all"},
	{Name: "ai", Kind: KindDomain, DustinWin: "ai", MetaCubeX: "geosite/category-ai-!cn"},
	{Name: "media", Kind: KindDomain, DustinWin: "media", MetaCubeX: "geosite/category-media"},
	{Name: "netflix", Kind: KindDomain, DustinWin: "netflix", MetaCubeX: "geosite/netflix"},
	{Name: "disney", Kind: KindDomain, DustinWin: "disney", MetaCubeX: "geosite/disney"},
	{Name: "youtube", Kind: KindDomain, DustinWin: "youtube", MetaCubeX: "geosite/youtube"},
	{Name: "telegramip", Kind: KindIP, DustinWin: "telegramip", MetaCubeX: "geoip/telegram"},
	// 两个源的 apple/microsoft/google 均对应国内分流语义的 -cn/@cn 子集，避免误将境外服务直连。
	{Name: "apple", Kind: KindDomain, DustinWin: "apple-cn", MetaCubeX: "geosite/apple-cn"},
	{Name: "microsoft", Kind: KindDomain, DustinWin: "microsoft-cn", MetaCubeX: "geosite/microsoft@cn"},
	{Name: "google", Kind: KindDomain, DustinWin: "google-cn", MetaCubeX: "geosite/google-cn"},
	{Name: "games", Kind: KindDomain, DustinWin: "games", MetaCubeX: "geosite/category-games"},
}

var logicalRulesetIndex = buildLogicalRulesetIndex()

func buildLogicalRulesetIndex() map[string]LogicalRuleset {
	idx := make(map[string]LogicalRuleset, len(coreLogicalRulesets))
	for _, rs := range coreLogicalRulesets {
		idx[rs.Name] = rs
	}
	return idx
}

// LogicalRulesets 返回内置核心逻辑规则集的副本。
func LogicalRulesets() []LogicalRuleset {
	out := make([]LogicalRuleset, len(coreLogicalRulesets))
	copy(out, coreLogicalRulesets)
	return out
}

// LookupLogicalRuleset 查询内置核心逻辑规则集定义。
func LookupLogicalRuleset(name string) (LogicalRuleset, bool) {
	rs, ok := logicalRulesetIndex[strings.TrimSpace(name)]
	return rs, ok
}

// ValidateRulesetTag 校验规则集逻辑名不包含路径穿越或空白字符。
func ValidateRulesetTag(tag string) error {
	if tag == "" {
		return fmt.Errorf("%w: ruleset tag must not be empty", ErrInvalidRuleset)
	}
	if tag == "." || tag == ".." {
		return fmt.Errorf("%w: ruleset tag %q is forbidden", ErrInvalidRuleset, tag)
	}
	for _, r := range tag {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return fmt.Errorf("%w: ruleset tag %q contains invalid character", ErrInvalidRuleset, tag)
		}
	}
	return nil
}

// ResolveRuleset 将逻辑规则名按 Provider 与 Mirror 解析为对称的 .srs/.mrs URL。
func ResolveRuleset(logicalName string, cfg state.RulesetConfig, selfHostedBaseURL, selfHostedToken string) (ResolvedRuleset, error) {
	tag := strings.TrimSpace(logicalName)
	if err := ValidateRulesetTag(tag); err != nil {
		return ResolvedRuleset{}, err
	}

	provider := normalizeProvider(cfg.Provider)
	mirror := normalizeMirror(cfg.Mirror)

	res := ResolvedRuleset{
		LogicalName: tag,
		Provider:    provider,
		Mirror:      mirror,
	}

	if def, ok := logicalRulesetIndex[tag]; ok {
		res.Kind = def.Kind
	}

	if mirror == MirrorSelfHosted {
		base := strings.TrimRight(strings.TrimSpace(selfHostedBaseURL), "/")
		token := strings.TrimSpace(selfHostedToken)
		if base == "" {
			return ResolvedRuleset{}, fmt.Errorf("%w: self-hosted mirror requires non-empty public base URL", ErrInvalidRuleset)
		}
		if token == "" {
			return ResolvedRuleset{}, fmt.Errorf("%w: self-hosted mirror requires non-empty token", ErrInvalidRuleset)
		}
		if provider != ProviderDustinWin && provider != ProviderMetaCubeX && provider != ProviderCustom {
			return ResolvedRuleset{}, fmt.Errorf("%w: unsupported provider %q", ErrInvalidRuleset, provider)
		}
		if provider != ProviderCustom {
			if _, ok := logicalRulesetIndex[tag]; !ok {
				return ResolvedRuleset{}, fmt.Errorf("%w: unknown logical ruleset %q for provider %q", ErrInvalidRuleset, tag, provider)
			}
		}
		escapedToken := url.PathEscape(token)
		escapedTag := url.PathEscape(tag)
		res.SRSURL = fmt.Sprintf("%s/rules/%s/%s.%s", base, escapedToken, escapedTag, FormatSRS)
		res.MRSURL = fmt.Sprintf("%s/rules/%s/%s.%s", base, escapedToken, escapedTag, FormatMRS)
		return res, nil
	}

	srsURL, mrsURL, fallbackProvider, err := resolveOriginURLs(tag, provider, mirror, cfg.CustomTemplates)
	if err != nil {
		return ResolvedRuleset{}, err
	}
	res.FallbackProvider = fallbackProvider

	switch mirror {
	case MirrorGitHub, MirrorJSDelivr:
		res.SRSURL = srsURL
		res.MRSURL = mrsURL
	case MirrorCustomURL:
		prefix := strings.TrimSpace(cfg.CustomMirrorPrefix)
		if prefix == "" {
			return ResolvedRuleset{}, fmt.Errorf("%w: custom_url mirror requires non-empty custom_mirror_prefix", ErrInvalidRuleset)
		}
		res.SRSURL = applyMirrorPrefix(prefix, srsURL)
		res.MRSURL = applyMirrorPrefix(prefix, mrsURL)
	default:
		return ResolvedRuleset{}, fmt.Errorf("%w: unsupported mirror %q", ErrInvalidRuleset, mirror)
	}

	return res, nil
}

func resolveOriginURLs(tag, provider, mirror string, templates state.RulesetTemplates) (srsURL, mrsURL, fallbackProvider string, err error) {
	switch provider {
	case ProviderDustinWin:
		def, ok := logicalRulesetIndex[tag]
		if !ok {
			return "", "", "", fmt.Errorf("%w: unknown logical ruleset %q for provider %q", ErrInvalidRuleset, tag, provider)
		}
		srs, mrs := dustinWinURLs(def.DustinWin, mirror == MirrorJSDelivr)
		return srs, mrs, "", nil

	case ProviderMetaCubeX:
		def, ok := logicalRulesetIndex[tag]
		if !ok {
			return "", "", "", fmt.Errorf("%w: unknown logical ruleset %q for provider %q", ErrInvalidRuleset, tag, provider)
		}
		if def.MetaCubeX == "" {
			srs, mrs := dustinWinURLs(def.DustinWin, mirror == MirrorJSDelivr)
			return srs, mrs, ProviderDustinWin, nil
		}
		if mirror == MirrorJSDelivr {
			return fmt.Sprintf("%s/%s.%s", metaCubeXSingCDNBase, def.MetaCubeX, FormatSRS),
				fmt.Sprintf("%s/%s.%s", metaCubeXMetaCDNBase, def.MetaCubeX, FormatMRS),
				"", nil
		}
		return fmt.Sprintf("%s/%s.%s", metaCubeXSingRawBase, def.MetaCubeX, FormatSRS),
			fmt.Sprintf("%s/%s.%s", metaCubeXMetaRawBase, def.MetaCubeX, FormatMRS),
			"", nil

	case ProviderCustom:
		srsTmpl := strings.TrimSpace(templates.SRS)
		mrsTmpl := strings.TrimSpace(templates.MRS)
		if srsTmpl == "" || mrsTmpl == "" {
			return "", "", "", fmt.Errorf("%w: custom provider requires both srs and mrs templates", ErrInvalidRuleset)
		}
		srs := strings.ReplaceAll(srsTmpl, "{tag}", tag)
		mrs := strings.ReplaceAll(mrsTmpl, "{tag}", tag)
		if mirror == MirrorJSDelivr {
			srs, err = rewriteRawGitHubToJSDelivr(srs)
			if err != nil {
				return "", "", "", err
			}
			mrs, err = rewriteRawGitHubToJSDelivr(mrs)
			if err != nil {
				return "", "", "", err
			}
		}
		return srs, mrs, "", nil

	default:
		return "", "", "", fmt.Errorf("%w: unsupported provider %q", ErrInvalidRuleset, provider)
	}
}

func dustinWinURLs(assetName string, useJSDelivr bool) (srsURL, mrsURL string) {
	if useJSDelivr {
		return fmt.Sprintf("%s/%s.%s", dustinWinSRSCDNBase, assetName, FormatSRS),
			fmt.Sprintf("%s/%s.%s", dustinWinMRSCDNBase, assetName, FormatMRS)
	}
	return fmt.Sprintf("%s/%s.%s", dustinWinSRSReleaseBase, assetName, FormatSRS),
		fmt.Sprintf("%s/%s.%s", dustinWinMRSReleaseBase, assetName, FormatMRS)
}

func rewriteRawGitHubToJSDelivr(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%w: parse custom url %q: %v", ErrInvalidRuleset, rawURL, err)
	}
	if u.Host != "raw.githubusercontent.com" {
		return "", fmt.Errorf("%w: jsdelivr mirror only supports raw.githubusercontent.com for custom provider, got %q", ErrInvalidRuleset, rawURL)
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 4 {
		return "", fmt.Errorf("%w: cannot convert raw github url %q to jsdelivr", ErrInvalidRuleset, rawURL)
	}
	owner, repo := parts[0], parts[1]
	var ref, rest string
	if parts[2] == "refs" && (parts[3] == "heads" || parts[3] == "tags") {
		if len(parts) < 6 {
			return "", fmt.Errorf("%w: cannot convert raw github url %q to jsdelivr", ErrInvalidRuleset, rawURL)
		}
		ref = parts[4]
		rest = strings.Join(parts[5:], "/")
	} else {
		ref = parts[2]
		rest = strings.Join(parts[3:], "/")
	}
	return fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/%s", owner, repo, ref, rest), nil
}

func applyMirrorPrefix(prefix, originURL string) string {
	if strings.HasSuffix(prefix, "/") || strings.HasSuffix(prefix, "?") || strings.HasSuffix(prefix, "=") {
		return prefix + originURL
	}
	return prefix + "/" + originURL
}

func normalizeProvider(provider string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return ProviderDustinWin
	}
	return p
}

func normalizeMirror(mirror string) string {
	m := strings.ToLower(strings.TrimSpace(mirror))
	if m == "" {
		return MirrorGitHub
	}
	return m
}

// PresetRules 返回客户端三档预设（minimal / balanced / full）对应的规则组。
// 空 preset 默认使用 balanced；未知 preset 返回 nil。
func PresetRules(preset string, blockAds bool) []PresetGroup {
	p := strings.ToLower(strings.TrimSpace(preset))
	if p == "" {
		p = PresetBalanced
	}

	groups := []PresetGroup{
		{Name: "private", Outbound: OutboundDirect, RuleSets: []string{"private", "privateip"}, Action: "route"},
		{Name: "fakeip-filter", Outbound: OutboundDirect, RuleSets: []string{"fakeip-filter"}, Action: "fakeip_filter"},
	}
	if blockAds {
		groups = append(groups, PresetGroup{Name: "ads", Outbound: OutboundReject, RuleSets: []string{"ads"}, Action: "reject"})
	}

	switch p {
	case PresetMinimal:
		groups = append(groups,
			PresetGroup{Name: "cn", Outbound: OutboundDirect, RuleSets: []string{"cn"}, Action: "route"},
			PresetGroup{Name: "proxy", Outbound: OutboundProxy, RuleSets: []string{"proxy"}, Action: "route"},
			PresetGroup{Name: "cnip", Outbound: OutboundDirect, RuleSets: []string{"cnip"}, Action: "route"},
		)
	case PresetBalanced:
		groups = append(groups,
			PresetGroup{Name: "ai", Outbound: "ai", RuleSets: []string{"ai"}, Action: "route"},
			PresetGroup{Name: "media", Outbound: "media", RuleSets: []string{"media"}, Action: "route"},
			PresetGroup{Name: "telegram", Outbound: "telegram", RuleSets: []string{"telegramip"}, Action: "route"},
			PresetGroup{Name: "cn", Outbound: OutboundDirect, RuleSets: []string{"cn"}, Action: "route"},
			PresetGroup{Name: "proxy", Outbound: OutboundProxy, RuleSets: []string{"proxy"}, Action: "route"},
			PresetGroup{Name: "cnip", Outbound: OutboundDirect, RuleSets: []string{"cnip"}, Action: "route"},
		)
	case PresetFull:
		groups = append(groups,
			PresetGroup{Name: "ai", Outbound: "ai", RuleSets: []string{"ai"}, Action: "route"},
			PresetGroup{Name: "netflix", Outbound: "netflix", RuleSets: []string{"netflix"}, Action: "route"},
			PresetGroup{Name: "disney", Outbound: "disney", RuleSets: []string{"disney"}, Action: "route"},
			PresetGroup{Name: "youtube", Outbound: "youtube", RuleSets: []string{"youtube"}, Action: "route"},
			PresetGroup{Name: "media", Outbound: "media", RuleSets: []string{"media"}, Action: "route"},
			PresetGroup{Name: "telegram", Outbound: "telegram", RuleSets: []string{"telegramip"}, Action: "route"},
			PresetGroup{Name: "games", Outbound: "games", RuleSets: []string{"games"}, Action: "route"},
			PresetGroup{Name: "apple", Outbound: OutboundDirect, RuleSets: []string{"apple"}, Action: "route"},
			PresetGroup{Name: "microsoft", Outbound: OutboundDirect, RuleSets: []string{"microsoft"}, Action: "route"},
			PresetGroup{Name: "google", Outbound: OutboundDirect, RuleSets: []string{"google"}, Action: "route"},
			PresetGroup{Name: "cn", Outbound: OutboundDirect, RuleSets: []string{"cn"}, Action: "route"},
			PresetGroup{Name: "proxy", Outbound: OutboundProxy, RuleSets: []string{"proxy"}, Action: "route"},
			PresetGroup{Name: "cnip", Outbound: OutboundDirect, RuleSets: []string{"cnip"}, Action: "route"},
		)
	default:
		return nil
	}

	return groups
}

// RequiredLogicalSets 汇总当前状态所需的全部逻辑规则集（去重并按字典序排序）。
func RequiredLogicalSets(st *state.State) []string {
	if st == nil {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(tags []string) {
		for _, tag := range tags {
			t := strings.TrimSpace(tag)
			if t == "" {
				continue
			}
			seen[t] = struct{}{}
		}
	}

	for _, g := range PresetRules(st.Routing.ClientProfile.Preset, st.Routing.ClientProfile.BlockAds) {
		add(g.RuleSets)
	}
	for _, r := range st.Routing.ServerRules {
		if r.Enabled {
			add(r.RuleSets)
		}
	}
	for _, r := range st.Routing.CustomRules {
		if r.Enabled {
			add(r.RuleSets)
		}
	}

	out := make([]string, 0, len(seen))
	for tag := range seen {
		out = append(out, tag)
	}
	slices.Sort(out)
	return out
}
