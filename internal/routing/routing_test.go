package routing

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

func newTestState(t *testing.T) *state.State {
	t.Helper()
	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState() failed: %v", err)
	}
	return st
}

func TestResolveRulesetMatrix(t *testing.T) {
	coreNames := []string{
		"private", "privateip", "cn", "cnip", "fakeip-filter", "proxy", "ads",
		"ai", "media", "netflix", "disney", "youtube", "telegramip",
		"apple", "microsoft", "google", "games",
	}

	if got := len(LogicalRulesets()); got != len(coreNames) {
		t.Fatalf("expected %d core logical rulesets, got %d", len(coreNames), got)
	}

	customTemplates := state.RulesetTemplates{
		SRS: "https://raw.githubusercontent.com/acme/rules/main/sing/{tag}.srs",
		MRS: "https://raw.githubusercontent.com/acme/rules/main/meta/{tag}.mrs",
	}

	tests := []struct {
		name             string
		tag              string
		cfg              state.RulesetConfig
		baseURL          string
		token            string
		wantSRS          string
		wantMRS          string
		wantFallback     string
		wantErrSubstring string
	}{
		{
			name:    "dustinwin github ai",
			tag:     "ai",
			cfg:     state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorGitHub},
			wantSRS: "https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/ai.srs",
			wantMRS: "https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset/ai.mrs",
		},
		{
			name:    "dustinwin github apple maps to apple-cn",
			tag:     "apple",
			cfg:     state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorGitHub},
			wantSRS: "https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/apple-cn.srs",
			wantMRS: "https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset/apple-cn.mrs",
		},
		{
			name:    "dustinwin jsdelivr cnip",
			tag:     "cnip",
			cfg:     state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorJSDelivr},
			wantSRS: "https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@sing-box-ruleset/cnip.srs",
			wantMRS: "https://cdn.jsdelivr.net/gh/DustinWin/ruleset_geodata@mihomo-ruleset/cnip.mrs",
		},
		{
			name:    "dustinwin self-hosted",
			tag:     "media",
			cfg:     state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorSelfHosted},
			baseURL: "https://sub.example.com/",
			token:   "tok123",
			wantSRS: "https://sub.example.com/rules/tok123/media.srs",
			wantMRS: "https://sub.example.com/rules/tok123/media.mrs",
		},
		{
			name: "dustinwin custom_url without trailing slash",
			tag:  "proxy",
			cfg: state.RulesetConfig{
				Provider:           ProviderDustinWin,
				Mirror:             MirrorCustomURL,
				CustomMirrorPrefix: "https://ghproxy.example.com",
			},
			wantSRS: "https://ghproxy.example.com/https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/proxy.srs",
			wantMRS: "https://ghproxy.example.com/https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset/proxy.mrs",
		},
		{
			name: "dustinwin custom_url with query prefix",
			tag:  "ads",
			cfg: state.RulesetConfig{
				Provider:           ProviderDustinWin,
				Mirror:             MirrorCustomURL,
				CustomMirrorPrefix: "https://mirror.example.com/?url=",
			},
			wantSRS: "https://mirror.example.com/?url=https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/ads.srs",
			wantMRS: "https://mirror.example.com/?url=https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset/ads.mrs",
		},
		{
			name:    "metacubex github domain",
			tag:     "microsoft",
			cfg:     state.RulesetConfig{Provider: ProviderMetaCubeX, Mirror: MirrorGitHub},
			wantSRS: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/microsoft@cn.srs",
			wantMRS: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/microsoft@cn.mrs",
		},
		{
			name:    "metacubex github ip",
			tag:     "telegramip",
			cfg:     state.RulesetConfig{Provider: ProviderMetaCubeX, Mirror: MirrorGitHub},
			wantSRS: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/telegram.srs",
			wantMRS: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/telegram.mrs",
		},
		{
			name:    "metacubex jsdelivr",
			tag:     "games",
			cfg:     state.RulesetConfig{Provider: ProviderMetaCubeX, Mirror: MirrorJSDelivr},
			wantSRS: "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@sing/geo/geosite/category-games.srs",
			wantMRS: "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/category-games.mrs",
		},
		{
			name:         "metacubex fakeip-filter explicit fallback to dustinwin",
			tag:          "fakeip-filter",
			cfg:          state.RulesetConfig{Provider: ProviderMetaCubeX, Mirror: MirrorGitHub},
			wantSRS:      "https://github.com/DustinWin/ruleset_geodata/releases/download/sing-box-ruleset/fakeip-filter.srs",
			wantMRS:      "https://github.com/DustinWin/ruleset_geodata/releases/download/mihomo-ruleset/fakeip-filter.mrs",
			wantFallback: ProviderDustinWin,
		},
		{
			name:    "metacubex self-hosted",
			tag:     "netflix",
			cfg:     state.RulesetConfig{Provider: ProviderMetaCubeX, Mirror: MirrorSelfHosted},
			baseURL: "https://sub.example.com",
			token:   "abc",
			wantSRS: "https://sub.example.com/rules/abc/netflix.srs",
			wantMRS: "https://sub.example.com/rules/abc/netflix.mrs",
		},
		{
			name: "metacubex custom_url",
			tag:  "youtube",
			cfg: state.RulesetConfig{
				Provider:           ProviderMetaCubeX,
				Mirror:             MirrorCustomURL,
				CustomMirrorPrefix: "https://proxy.example.com/",
			},
			wantSRS: "https://proxy.example.com/https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/youtube.srs",
			wantMRS: "https://proxy.example.com/https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/youtube.mrs",
		},
		{
			name:    "custom github",
			tag:     "custom-svc",
			cfg:     state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorGitHub, CustomTemplates: customTemplates},
			wantSRS: "https://raw.githubusercontent.com/acme/rules/main/sing/custom-svc.srs",
			wantMRS: "https://raw.githubusercontent.com/acme/rules/main/meta/custom-svc.mrs",
		},
		{
			name:    "custom jsdelivr rewrites raw github",
			tag:     "custom-svc",
			cfg:     state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorJSDelivr, CustomTemplates: customTemplates},
			wantSRS: "https://cdn.jsdelivr.net/gh/acme/rules@main/sing/custom-svc.srs",
			wantMRS: "https://cdn.jsdelivr.net/gh/acme/rules@main/meta/custom-svc.mrs",
		},
		{
			name:    "custom self-hosted",
			tag:     "custom-svc",
			cfg:     state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorSelfHosted, CustomTemplates: customTemplates},
			baseURL: "https://sub.example.com",
			token:   "tok",
			wantSRS: "https://sub.example.com/rules/tok/custom-svc.srs",
			wantMRS: "https://sub.example.com/rules/tok/custom-svc.mrs",
		},
		{
			name: "custom custom_url",
			tag:  "custom-svc",
			cfg: state.RulesetConfig{
				Provider:           ProviderCustom,
				Mirror:             MirrorCustomURL,
				CustomMirrorPrefix: "https://cdn.example.com/",
				CustomTemplates:    customTemplates,
			},
			wantSRS: "https://cdn.example.com/https://raw.githubusercontent.com/acme/rules/main/sing/custom-svc.srs",
			wantMRS: "https://cdn.example.com/https://raw.githubusercontent.com/acme/rules/main/meta/custom-svc.mrs",
		},
		{
			name:             "error custom missing template",
			tag:              "ai",
			cfg:              state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorGitHub},
			wantErrSubstring: "requires both srs and mrs templates",
		},
		{
			name:             "error custom jsdelivr non-raw host",
			tag:              "ai",
			cfg:              state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorJSDelivr, CustomTemplates: state.RulesetTemplates{SRS: "https://example.com/{tag}.srs", MRS: "https://example.com/{tag}.mrs"}},
			wantErrSubstring: "only supports raw.githubusercontent.com",
		},
		{
			name:             "error self-hosted missing base url",
			tag:              "ai",
			cfg:              state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorSelfHosted},
			token:            "tok",
			wantErrSubstring: "public base URL",
		},
		{
			name:             "error custom_url empty prefix",
			tag:              "ai",
			cfg:              state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorCustomURL},
			wantErrSubstring: "custom_mirror_prefix",
		},
		{
			name:             "error unknown logical tag",
			tag:              "nonexistent",
			cfg:              state.RulesetConfig{Provider: ProviderDustinWin, Mirror: MirrorGitHub},
			wantErrSubstring: "unknown logical ruleset",
		},
		{
			name:             "error path traversal tag",
			tag:              "../secret",
			cfg:              state.RulesetConfig{Provider: ProviderCustom, Mirror: MirrorGitHub, CustomTemplates: customTemplates},
			wantErrSubstring: "invalid character",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveRuleset(tc.tag, tc.cfg, tc.baseURL, tc.token)
			if tc.wantErrSubstring != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSubstring) {
					t.Fatalf("expected error containing %q, got %v", tc.wantErrSubstring, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.SRSURL != tc.wantSRS || got.MRSURL != tc.wantMRS {
				t.Fatalf("URL mismatch:\ngot  SRS=%s MRS=%s\nwant SRS=%s MRS=%s", got.SRSURL, got.MRSURL, tc.wantSRS, tc.wantMRS)
			}
			if got.FallbackProvider != tc.wantFallback {
				t.Fatalf("FallbackProvider=%q, want %q", got.FallbackProvider, tc.wantFallback)
			}
		})
	}

	// 验证全部 17 个核心逻辑规则集在两个内置 Provider 下均可对称解析。
	for _, provider := range []string{ProviderDustinWin, ProviderMetaCubeX} {
		for _, mirror := range []string{MirrorGitHub, MirrorJSDelivr} {
			for _, name := range coreNames {
				got, err := ResolveRuleset(name, state.RulesetConfig{Provider: provider, Mirror: mirror}, "", "")
				if err != nil {
					t.Fatalf("resolve %s (%s/%s) failed: %v", name, provider, mirror, err)
				}
				if !strings.HasSuffix(got.SRSURL, ".srs") || !strings.HasSuffix(got.MRSURL, ".mrs") {
					t.Fatalf("expected symmetric .srs/.mrs suffixes for %s (%s/%s), got %q / %q", name, provider, mirror, got.SRSURL, got.MRSURL)
				}
			}
		}
	}
}

func TestPresetRulesAndRequiredLogicalSets(t *testing.T) {
	baseRequired := []string{"private", "privateip", "fakeip-filter", "cn", "cnip"}

	tests := []struct {
		name      string
		preset    string
		blockAds  bool
		wantSets  []string
		forbidSet string
	}{
		{name: "minimal no ads", preset: PresetMinimal, blockAds: false, wantSets: append(slices.Clone(baseRequired), "proxy"), forbidSet: "ads"},
		{name: "minimal with ads", preset: PresetMinimal, blockAds: true, wantSets: append(slices.Clone(baseRequired), "ads", "proxy")},
		{name: "balanced no ads", preset: PresetBalanced, blockAds: false, wantSets: append(slices.Clone(baseRequired), "ai", "media", "telegramip", "proxy"), forbidSet: "ads"},
		{name: "balanced with ads", preset: PresetBalanced, blockAds: true, wantSets: append(slices.Clone(baseRequired), "ads", "ai", "media", "telegramip", "proxy")},
		{name: "empty defaults balanced", preset: "", blockAds: false, wantSets: append(slices.Clone(baseRequired), "ai", "media", "telegramip", "proxy"), forbidSet: "ads"},
		{name: "full with ads", preset: PresetFull, blockAds: true, wantSets: append(slices.Clone(baseRequired), "ads", "ai", "netflix", "disney", "youtube", "media", "telegramip", "games", "apple", "microsoft", "google", "proxy")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			groups := PresetRules(tc.preset, tc.blockAds)
			if len(groups) == 0 {
				t.Fatalf("expected non-empty groups for preset %q", tc.preset)
			}
			var gotSets []string
			for _, g := range groups {
				gotSets = append(gotSets, g.RuleSets...)
			}
			for _, want := range tc.wantSets {
				if !slices.Contains(gotSets, want) {
					t.Errorf("preset %q (blockAds=%v) missing ruleset %q in %v", tc.preset, tc.blockAds, want, gotSets)
				}
			}
			if tc.forbidSet != "" && slices.Contains(gotSets, tc.forbidSet) {
				t.Errorf("preset %q (blockAds=%v) unexpectedly contained %q", tc.preset, tc.blockAds, tc.forbidSet)
			}
		})
	}

	if got := PresetRules("unknown", false); got != nil {
		t.Fatalf("expected nil for unknown preset, got %v", got)
	}

	st := newTestState(t)
	st.Routing.ClientProfile.Preset = PresetMinimal
	st.Routing.ClientProfile.BlockAds = true
	st.Routing.ServerRules = []state.ServerRule{
		{ID: "s1", Outbound: OutboundDirect, RuleSets: []string{"games"}, Enabled: true},
		{ID: "s2", Outbound: OutboundDirect, RuleSets: []string{"disney"}, Enabled: false},
	}
	st.Routing.CustomRules = []state.CustomRule{
		{ID: "c1", Scope: ScopeBoth, Outbound: OutboundDirect, RuleSets: []string{"netflix", "cn"}, Enabled: true},
		{ID: "c2", Scope: ScopeClient, Outbound: OutboundProxy, RuleSets: []string{"youtube"}, Enabled: false},
	}

	want := []string{"ads", "cn", "cnip", "fakeip-filter", "games", "netflix", "private", "privateip", "proxy"}
	if got := RequiredLogicalSets(st); !reflect.DeepEqual(got, want) {
		t.Fatalf("RequiredLogicalSets()=%v, want %v", got, want)
	}
}

func TestSyncRulesetsCacheBehavior(t *testing.T) {
	var hits atomic.Int32
	var failMode atomic.Bool
	var emptyMode atomic.Bool
	var payloadVersion atomic.Int32
	var lastIfNoneMatch atomic.Value
	payloadVersion.Store(1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if failMode.Load() && strings.Contains(r.URL.Path, "cn.srs") {
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		if emptyMode.Load() && strings.Contains(r.URL.Path, "cn.srs") {
			w.WriteHeader(http.StatusOK)
			return
		}
		inm := r.Header.Get("If-None-Match")
		lastIfNoneMatch.Store(inm)
		v := payloadVersion.Load()
		etag := `"v1"`
		body := "ruleset-body-v1:" + r.URL.Path
		if v == 2 {
			etag = `"v2"`
			body = "ruleset-body-v2:" + r.URL.Path
		}
		if inm == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	st := newTestState(t)
	st.Routing.Ruleset = state.RulesetConfig{
		Provider: ProviderCustom,
		Mirror:   MirrorGitHub,
		CustomTemplates: state.RulesetTemplates{
			SRS: srv.URL + "/srs/{tag}.srs",
			MRS: srv.URL + "/mrs/{tag}.mrs",
		},
		CacheDir: cacheDir,
	}

	fixedNow := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	opts := SyncOptions{
		HTTPClient: srv.Client(),
		Tags:       []string{"cn"},
		Formats:    []string{FormatSRS, FormatMRS},
		Now:        func() time.Time { return fixedNow },
	}

	// 首次同步：写入缓存与附属元数据。
	report, err := SyncRulesets(context.Background(), st, opts)
	if err != nil {
		t.Fatalf("initial sync failed: %v", err)
	}
	if report.Total != 2 || report.Updated != 2 || report.Failed != 0 {
		t.Fatalf("unexpected initial report: %+v", report)
	}
	if !HasLocalCache(cacheDir, "cn", FormatSRS) || !HasLocalCache(cacheDir, "cn", FormatMRS) {
		t.Fatalf("expected local cache files to exist")
	}

	// 二次同步：携带 If-None-Match 命中 304 跳过。
	report, err = SyncRulesets(context.Background(), st, opts)
	if err != nil {
		t.Fatalf("304 sync failed: %v", err)
	}
	if report.NotModified != 2 || report.Updated != 0 {
		t.Fatalf("expected 2 not_modified, got %+v", report)
	}
	if got := lastIfNoneMatch.Load(); got != `"v1"` {
		t.Fatalf("expected If-None-Match \"v1\", got %v", got)
	}

	// 失败场景（502 与空响应）：必须保留旧缓存。
	oldSRSBytes, err := os.ReadFile(LocalSRSPath(cacheDir, "cn"))
	if err != nil {
		t.Fatalf("read old srs: %v", err)
	}
	failMode.Store(true)
	optsForce := opts
	optsForce.Force = true
	report, err = SyncRulesets(context.Background(), st, optsForce)
	if err == nil {
		t.Fatalf("expected error on upstream 502")
	}
	if report.Failed != 1 || report.Updated != 1 {
		t.Fatalf("unexpected partial failure report: %+v", report)
	}
	afterFailBytes, _ := os.ReadFile(LocalSRSPath(cacheDir, "cn"))
	if string(afterFailBytes) != string(oldSRSBytes) {
		t.Fatalf("existing cache was corrupted after 502 failure")
	}
	failMode.Store(false)

	emptyMode.Store(true)
	report, err = SyncRulesets(context.Background(), st, optsForce)
	if err == nil || report.Failed != 1 {
		t.Fatalf("expected error on empty response, got report=%+v err=%v", report, err)
	}
	afterEmptyBytes, _ := os.ReadFile(LocalSRSPath(cacheDir, "cn"))
	if string(afterEmptyBytes) != string(oldSRSBytes) {
		t.Fatalf("existing cache was corrupted after empty response")
	}
	emptyMode.Store(false)

	// 新版本：原子替换缓存并更新附属元数据。
	payloadVersion.Store(2)
	report, err = SyncRulesets(context.Background(), st, opts)
	if err != nil {
		t.Fatalf("v2 sync failed: %v", err)
	}
	if report.Updated != 2 {
		t.Fatalf("expected 2 updated for v2, got %+v", report)
	}
	updatedBytes, _ := os.ReadFile(LocalSRSPath(cacheDir, "cn"))
	if !strings.HasPrefix(string(updatedBytes), "ruleset-body-v2:") {
		t.Fatalf("expected v2 body, got %q", string(updatedBytes))
	}
	metaRaw, err := os.ReadFile(LocalMetaPath(cacheDir, "cn", FormatSRS))
	if err != nil {
		t.Fatalf("read meta failed: %v", err)
	}
	var meta FileMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatalf("decode meta failed: %v", err)
	}
	if meta.ETag != `"v2"` || meta.UpdatedAt != fixedNow.Format(time.RFC3339) {
		t.Fatalf("unexpected sidecar meta: %+v", meta)
	}

	// HasLocalCache 边界检查。
	emptyFile := LocalSRSPath(cacheDir, "empty")
	if err := os.WriteFile(emptyFile, nil, 0o644); err != nil {
		t.Fatalf("create empty file: %v", err)
	}
	for _, tc := range []struct {
		tag  string
		ext  string
		want bool
	}{
		{"cn", FormatSRS, true},
		{"cn", ".mrs", true},
		{"missing", FormatSRS, false},
		{"empty", FormatSRS, false},
		{"../cn", FormatSRS, false},
		{"cn", "yaml", false},
	} {
		if got := HasLocalCache(cacheDir, tc.tag, tc.ext); got != tc.want {
			t.Errorf("HasLocalCache(%q, %q)=%v, want %v", tc.tag, tc.ext, got, tc.want)
		}
	}

	// self-hosted 防回环：同步时应自动改用 GitHub 源拉取。
	var capturedURL string
	roundTrip := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		capturedURL = req.URL.String()
		rec := httptest.NewRecorder()
		_, _ = rec.WriteString("ok-bytes")
		return rec.Result(), nil
	})
	stSelf := newTestState(t)
	stSelf.Routing.Ruleset.Provider = ProviderDustinWin
	stSelf.Routing.Ruleset.Mirror = MirrorSelfHosted
	stSelf.Routing.Ruleset.CacheDir = filepath.Join(t.TempDir(), "rulesets")
	if _, err := SyncRulesets(context.Background(), stSelf, SyncOptions{
		HTTPClient: &http.Client{Transport: roundTrip},
		Tags:       []string{"ai"},
		Formats:    []string{FormatSRS},
	}); err != nil {
		t.Fatalf("self-hosted sync failed: %v", err)
	}
	if !strings.HasPrefix(capturedURL, "https://github.com/DustinWin/ruleset_geodata/") {
		t.Fatalf("expected self-hosted sync to fetch from github upstream, got %q", capturedURL)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestWARPRegisterAndImport(t *testing.T) {
	// client_id Base64 解码测试。
	rawReserved := []byte{12, 34, 255}
	clientID := base64.StdEncoding.EncodeToString(rawReserved)
	gotReserved, err := DecodeWARPReserved(clientID)
	if err != nil {
		t.Fatalf("DecodeWARPReserved failed: %v", err)
	}
	if gotReserved != [3]int{12, 34, 255} {
		t.Fatalf("got reserved %v, want [12 34 255]", gotReserved)
	}
	if _, err := DecodeWARPReserved(base64.StdEncoding.EncodeToString([]byte{1, 2})); err == nil {
		t.Fatalf("expected error for 2-byte client_id")
	}

	// 成功注册测试。
	var receivedPubKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request failed: %v", err)
		}
		receivedPubKey, _ = req["key"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"config": {
				"client_id": "` + clientID + `",
				"peers": [{"endpoint": {"v4": "162.159.193.10:2408", "host": "engage.cloudflareclient.com:2408"}}],
				"interface": {"addresses": {"v4": "172.16.0.2", "v6": "2606:4700:110:8a1b::1"}}
			}
		}`))
	}))
	defer srv.Close()

	cfg, err := RegisterWARP(context.Background(), WARPRegisterOptions{
		HTTPClient:  srv.Client(),
		EndpointURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("RegisterWARP failed: %v", err)
	}
	if !cfg.Enabled || cfg.LocalV4 != "172.16.0.2/32" || cfg.LocalV6 != "2606:4700:110:8a1b::1/128" || cfg.Endpoint != "162.159.193.10:2408" || cfg.Reserved != [3]int{12, 34, 255} {
		t.Fatalf("unexpected WARP config: %+v", cfg)
	}
	privBytes, err := base64.StdEncoding.DecodeString(cfg.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		t.Fatalf("invalid generated private key: err=%v len=%d", err, len(privBytes))
	}
	parsedPriv, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		t.Fatalf("parse generated X25519 key: %v", err)
	}
	if gotPub := base64.StdEncoding.EncodeToString(parsedPriv.PublicKey().Bytes()); gotPub != receivedPubKey {
		t.Fatalf("sent pubkey %q does not match derived pubkey %q", receivedPubKey, gotPub)
	}

	// 失败场景：必须显式报错，不得返回硬编码回退凭据。
	failCases := []struct {
		name   string
		status int
		body   string
	}{
		{"http 429", http.StatusTooManyRequests, "rate limited"},
		{"invalid json", http.StatusOK, "{bad"},
		{"missing v4", http.StatusOK, `{"config":{"client_id":"` + clientID + `","interface":{"addresses":{}}}}`},
		{"bad client_id base64", http.StatusOK, `{"config":{"client_id":"not!base64","interface":{"addresses":{"v4":"172.16.0.2"}}}}`},
		{"short client_id", http.StatusOK, `{"config":{"client_id":"AA==","interface":{"addresses":{"v4":"172.16.0.2"}}}}`},
	}
	for _, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			fs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer fs.Close()

			res, err := RegisterWARP(context.Background(), WARPRegisterOptions{
				HTTPClient:  fs.Client(),
				EndpointURL: fs.URL,
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !errors.Is(err, ErrWARP) {
				t.Fatalf("expected ErrWARP, got %v", err)
			}
			if res.PrivateKey != "" || res.Enabled {
				t.Fatalf("must not return fallback WARP credentials on failure, got %+v", res)
			}
		})
	}

	// ImportWARP 表驱动校验。
	validPriv, _, err := GenerateWARPKeyPair()
	if err != nil {
		t.Fatalf("GenerateWARPKeyPair failed: %v", err)
	}
	importTests := []struct {
		name     string
		priv     string
		v4       string
		v6       string
		endpoint string
		reserved [3]int
		wantErr  bool
	}{
		{"valid cidr", validPriv, "172.16.0.2/32", "2606:4700:110::2/128", DefaultWARPEndpoint, [3]int{1, 2, 3}, false},
		{"valid bare ip without v6", validPriv, "172.16.0.2", "", "engage.cloudflareclient.com:2408", [3]int{0, 0, 0}, false},
		{"bad base64 key", "not!base64", "172.16.0.2", "", DefaultWARPEndpoint, [3]int{}, true},
		{"short key", base64.StdEncoding.EncodeToString([]byte("short")), "172.16.0.2", "", DefaultWARPEndpoint, [3]int{}, true},
		{"missing v4", validPriv, "", "", DefaultWARPEndpoint, [3]int{}, true},
		{"v6 in v4 field", validPriv, "2606:4700::1", "", DefaultWARPEndpoint, [3]int{}, true},
		{"bad endpoint", validPriv, "172.16.0.2", "", "no-port", [3]int{}, true},
		{"reserved out of range", validPriv, "172.16.0.2", "", DefaultWARPEndpoint, [3]int{0, 256, 0}, true},
	}
	for _, tc := range importTests {
		t.Run("import_"+tc.name, func(t *testing.T) {
			got, err := ImportWARP(tc.priv, tc.v4, tc.v6, tc.endpoint, tc.reserved)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !got.Enabled {
				t.Fatalf("expected Enabled=true")
			}
		})
	}
}

func TestRulesCRUDMoveAndPriority(t *testing.T) {
	st := newTestState(t)

	// 外部出口校验与增删改移动。
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: OutboundDirect, Type: "socks", Server: "127.0.0.1", ServerPort: 1080}); err == nil {
		t.Fatalf("expected reserved tag to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "home-socks", Type: "socks"}); err == nil {
		t.Fatalf("expected socks outbound without server/port to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "wg-ext", Type: "wireguard"}); err == nil {
		t.Fatalf("expected wireguard external outbound without required options to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "wg-bad-cidr",
		Type:       "wireguard",
		Server:     "198.51.100.20",
		ServerPort: 51820,
		Options: map[string]any{
			"private_key":     "wg-priv",
			"peer_public_key": "wg-pub",
			"local_address":   []string{"10.0.0.2"},
		},
	}); err == nil {
		t.Fatalf("expected wireguard external outbound with non-CIDR local_address to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "wg-ext",
		Type:       "wireguard",
		Server:     "198.51.100.20",
		ServerPort: 51820,
		Options: map[string]any{
			"private_key":     "wg-priv",
			"peer_public_key": "wg-pub",
			"local_address":   []string{"10.0.0.2/32", "fd00::2/128"},
		},
	}); err != nil {
		t.Fatalf("expected valid wireguard external outbound to succeed, got: %v", err)
	}
	if err := AddServerRule(st, state.ServerRule{ID: "sr-wg-ext", Outbound: "wg-ext", Domains: []string{"wg.example"}, Enabled: true}); err != nil {
		t.Fatalf("expected server rule referencing wg-ext to succeed, got: %v", err)
	}
	if err := DeleteExternalOutbound(st, "wg-ext"); err == nil {
		t.Fatalf("expected deleting referenced wg-ext to fail")
	}
	if err := DeleteServerRule(st, "sr-wg-ext"); err != nil {
		t.Fatalf("delete sr-wg-ext: %v", err)
	}
	if err := DeleteExternalOutbound(st, "wg-ext"); err != nil {
		t.Fatalf("delete unreferenced wg-ext: %v", err)
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "other-ext", Type: "vmess", Server: "10.0.0.3", ServerPort: 443}); err == nil {
		t.Fatalf("expected unsupported external outbound type to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "home-a", Type: "socks", Server: "10.0.0.1", ServerPort: 1080}); err != nil {
		t.Fatalf("add home-a: %v", err)
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "home-b", Type: "http", Server: "10.0.0.2", ServerPort: 8080}); err != nil {
		t.Fatalf("add home-b: %v", err)
	}
	// 幂等 upsert。
	if err := AddExternalOutbound(st, state.ExternalOutbound{Tag: "home-a", Type: "socks", Server: "10.0.0.9", ServerPort: 1080}); err != nil {
		t.Fatalf("upsert home-a: %v", err)
	}
	if obs := ListExternalOutbounds(st); len(obs) != 2 || obs[0].Server != "10.0.0.9" {
		t.Fatalf("unexpected outbounds after upsert: %+v", obs)
	}
	if err := MoveExternalOutbound(st, "home-b", 0); err != nil {
		t.Fatalf("move home-b: %v", err)
	}
	if obs := ListExternalOutbounds(st); obs[0].Tag != "home-b" {
		t.Fatalf("expected home-b at index 0, got %+v", obs)
	}

	// WARP 未启用时禁止引用 warp。
	if err := AddServerRule(st, state.ServerRule{ID: "sr-warp", Outbound: OutboundWARP, RuleSets: []string{"ai"}, Enabled: true}); err == nil {
		t.Fatalf("expected warp rule to fail when WARP is disabled")
	}
	st.Routing.WARP.Enabled = true
	if err := AddServerRule(st, state.ServerRule{ID: "sr-warp", Name: "AI via WARP", Outbound: OutboundWARP, RuleSets: []string{"ai"}, Enabled: true}); err != nil {
		t.Fatalf("add sr-warp: %v", err)
	}
	if err := AddServerRule(st, state.ServerRule{ID: "sr-home", Name: "Media via home", Outbound: "home-a", RuleSets: []string{"media"}, Enabled: true}); err != nil {
		t.Fatalf("add sr-home: %v", err)
	}
	if err := AddServerRule(st, state.ServerRule{ID: "sr-disabled", Outbound: OutboundDirect, Domains: []string{"skip.local"}, Enabled: false}); err != nil {
		t.Fatalf("add sr-disabled: %v", err)
	}
	// 引用保护：不可删除仍被规则引用的外部出口。
	if err := DeleteExternalOutbound(st, "home-a"); err == nil {
		t.Fatalf("expected deleting referenced outbound home-a to fail")
	}
	if err := MoveServerRule(st, "sr-home", 0); err != nil {
		t.Fatalf("move sr-home: %v", err)
	}
	if srs := ListServerRules(st); srs[0].ID != "sr-home" {
		t.Fatalf("expected sr-home moved to index 0, got %+v", srs)
	}
	if err := MoveServerRule(st, "sr-home", 99); err == nil {
		t.Fatalf("expected out-of-range move error")
	}
	if err := MoveServerRule(st, "missing", 0); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("expected ErrRuleNotFound, got %v", err)
	}

	// CustomRules 参数校验与增删改移动。
	if err := AddCustomRule(st, state.CustomRule{ID: "bad-scope", Scope: "invalid", Outbound: OutboundDirect, Domains: []string{"a.com"}, Enabled: true}); err == nil {
		t.Fatalf("expected invalid scope error")
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "bad-match", Scope: ScopeBoth, Outbound: OutboundDirect, Enabled: true}); err == nil {
		t.Fatalf("expected empty matcher error")
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "bad-ob", Scope: ScopeBoth, Outbound: OutboundProxy, Domains: []string{"a.com"}, Enabled: true}); err == nil {
		t.Fatalf("expected proxy outbound to be rejected for scope both")
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "cr-srv", Scope: ScopeServer, Outbound: OutboundBlock, Domains: []string{"block.srv"}, Enabled: true}); err != nil {
		t.Fatalf("add cr-srv: %v", err)
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "cr-cli", Scope: ScopeClient, Outbound: OutboundProxy, Domains: []string{"force.proxy"}, Enabled: true}); err != nil {
		t.Fatalf("add cr-cli: %v", err)
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "cr-both", Scope: ScopeBoth, Outbound: OutboundDirect, IPCIDRs: []string{"203.0.113.0/24"}, Enabled: true}); err != nil {
		t.Fatalf("add cr-both: %v", err)
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "cr-off", Scope: ScopeBoth, Outbound: OutboundDirect, Domains: []string{"off.local"}, Enabled: false}); err != nil {
		t.Fatalf("add cr-off: %v", err)
	}
	if err := MoveCustomRule(st, "cr-both", 0); err != nil {
		t.Fatalf("move cr-both: %v", err)
	}

	// 服务端规则优先级契约：custom(server/both) -> server_rules -> private 安全兜底 -> final(direct)。
	effSrv := EffectiveServerRules(st)
	wantSrvIDs := []string{"cr-both", "cr-srv", "sr-home", "sr-warp", "builtin-private", "builtin-final"}
	gotSrvIDs := make([]string, len(effSrv))
	for i, r := range effSrv {
		gotSrvIDs[i] = r.ID
	}
	if !reflect.DeepEqual(gotSrvIDs, wantSrvIDs) {
		t.Fatalf("EffectiveServerRules order=%v, want %v", gotSrvIDs, wantSrvIDs)
	}
	privRule := effSrv[len(effSrv)-2]
	if privRule.Source != SourcePrivate || privRule.Outbound != OutboundDirect {
		t.Fatalf("unexpected builtin private server rule: %+v", privRule)
	}
	if effSrv[len(effSrv)-1].Source != SourceFinal || !effSrv[len(effSrv)-1].Final || effSrv[len(effSrv)-1].Outbound != OutboundDirect {
		t.Fatalf("unexpected final server rule: %+v", effSrv[len(effSrv)-1])
	}

	// 客户端规则优先级契约：private -> custom(client/both) -> preset(ads -> 服务组 -> cn -> proxy -> cnip) -> final。
	st.Routing.ClientProfile.Preset = PresetBalanced
	st.Routing.ClientProfile.BlockAds = true
	st.Routing.ClientProfile.FinalPolicy = OutboundDirect
	effCli := EffectiveClientRules(st)
	wantCliIDs := []string{
		"builtin-private",
		"cr-both",
		"cr-cli",
		"preset-ads",
		"preset-ai",
		"preset-media",
		"preset-telegram",
		"preset-cn",
		"preset-proxy",
		"preset-cnip",
		"builtin-final",
	}
	gotCliIDs := make([]string, len(effCli))
	for i, r := range effCli {
		gotCliIDs[i] = r.ID
	}
	if !reflect.DeepEqual(gotCliIDs, wantCliIDs) {
		t.Fatalf("EffectiveClientRules order=%v, want %v", gotCliIDs, wantCliIDs)
	}
	if effCli[len(effCli)-1].Outbound != OutboundDirect || !effCli[len(effCli)-1].Final {
		t.Fatalf("unexpected final client rule: %+v", effCli[len(effCli)-1])
	}

	// 验证全部三档预设均将 cn 与 cnip 拆分为独立规则组，且 cn 在 proxy 前、cnip 在 proxy 后。
	presetOrderCases := []struct {
		preset  string
		wantIDs []string
	}{
		{
			preset: PresetMinimal,
			wantIDs: []string{
				"builtin-private", "cr-both", "cr-cli",
				"preset-ads", "preset-cn", "preset-proxy", "preset-cnip",
				"builtin-final",
			},
		},
		{
			preset: PresetBalanced,
			wantIDs: []string{
				"builtin-private", "cr-both", "cr-cli",
				"preset-ads", "preset-ai", "preset-media", "preset-telegram",
				"preset-cn", "preset-proxy", "preset-cnip",
				"builtin-final",
			},
		},
		{
			preset: PresetFull,
			wantIDs: []string{
				"builtin-private", "cr-both", "cr-cli",
				"preset-ads", "preset-ai", "preset-netflix", "preset-disney", "preset-youtube",
				"preset-media", "preset-telegram", "preset-games",
				"preset-apple", "preset-microsoft", "preset-google",
				"preset-cn", "preset-proxy", "preset-cnip",
				"builtin-final",
			},
		},
	}
	for _, tc := range presetOrderCases {
		st.Routing.ClientProfile.Preset = tc.preset
		rules := EffectiveClientRules(st)
		gotIDs := make([]string, len(rules))
		for i, r := range rules {
			gotIDs[i] = r.ID
			if r.ID == "preset-cn" && !reflect.DeepEqual(r.RuleSets, []string{"cn"}) {
				t.Fatalf("preset %s: preset-cn RuleSets=%v, want [cn]", tc.preset, r.RuleSets)
			}
			if r.ID == "preset-cnip" && !reflect.DeepEqual(r.RuleSets, []string{"cnip"}) {
				t.Fatalf("preset %s: preset-cnip RuleSets=%v, want [cnip]", tc.preset, r.RuleSets)
			}
		}
		if !reflect.DeepEqual(gotIDs, tc.wantIDs) {
			t.Fatalf("preset %s: EffectiveClientRules order=%v, want %v", tc.preset, gotIDs, tc.wantIDs)
		}
	}

	// 幂等删除与释放引用后可删除外部出口。
	if err := DeleteServerRule(st, "missing"); err != nil {
		t.Fatalf("idempotent delete missing server rule failed: %v", err)
	}
	if err := DeleteServerRule(st, "sr-home"); err != nil {
		t.Fatalf("delete sr-home: %v", err)
	}
	if err := DeleteExternalOutbound(st, "home-a"); err != nil {
		t.Fatalf("delete unreferenced home-a: %v", err)
	}
	if err := DeleteCustomRule(st, "missing"); err != nil {
		t.Fatalf("idempotent delete missing custom rule failed: %v", err)
	}
	if err := DeleteExternalOutbound(st, "missing"); err != nil {
		t.Fatalf("idempotent delete missing outbound failed: %v", err)
	}
}

func TestExternalOutboundDetourChainsAndTypes(t *testing.T) {
	st := newTestState(t)

	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "base-ss",
		Type:       "shadowsocks",
		Server:     "198.51.100.1",
		ServerPort: 8388,
		Password:   "pw",
		Options:    map[string]any{"method": "aes-256-gcm"},
	}); err != nil {
		t.Fatalf("add base-ss: %v", err)
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "mid-vless",
		Type:       "vless",
		Server:     "198.51.100.2",
		ServerPort: 443,
		Detour:     "base-ss",
		Options:    map[string]any{"uuid": "11111111-1111-1111-1111-111111111111"},
	}); err != nil {
		t.Fatalf("add mid-vless: %v", err)
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "top-hy2",
		Type:       "hysteria2",
		Server:     "198.51.100.3",
		ServerPort: 443,
		Password:   "pw",
		Detour:     "mid-vless",
	}); err != nil {
		t.Fatalf("add top-hy2: %v", err)
	}
	// 更新 base-ss 指向 top-hy2 应触发成环拦截，且不得破坏原状态。
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "base-ss",
		Type:       "shadowsocks",
		Server:     "198.51.100.1",
		ServerPort: 8388,
		Password:   "pw",
		Detour:     "top-hy2",
		Options:    map[string]any{"method": "aes-256-gcm"},
	}); err == nil {
		t.Fatalf("expected detour cycle to be rejected")
	}
	// 自引用与未定义目标应被拒绝。
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "self-anytls",
		Type:       "anytls",
		Server:     "198.51.100.4",
		ServerPort: 443,
		Password:   "pw",
		Detour:     "self-anytls",
	}); err == nil {
		t.Fatalf("expected self detour to be rejected")
	}
	if err := AddExternalOutbound(st, state.ExternalOutbound{
		Tag:        "bad-target",
		Type:       "anytls",
		Server:     "198.51.100.4",
		ServerPort: 443,
		Password:   "pw",
		Detour:     "warp",
	}); err == nil {
		t.Fatalf("expected detour to disabled warp to be rejected")
	}
	// 被 detour 引用的节点不可删除。
	if err := DeleteExternalOutbound(st, "base-ss"); err == nil {
		t.Fatalf("expected deleting detour-referenced outbound to fail")
	}
	if err := DeleteExternalOutbound(st, "top-hy2"); err != nil {
		t.Fatalf("delete top-hy2: %v", err)
	}
	if err := DeleteExternalOutbound(st, "mid-vless"); err != nil {
		t.Fatalf("delete mid-vless: %v", err)
	}
	if err := DeleteExternalOutbound(st, "base-ss"); err != nil {
		t.Fatalf("delete base-ss: %v", err)
	}
}

func TestWARPEndpointZeroPortFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"config": {
				"client_id": "AQID",
				"peers": [{
					"endpoint": {
						"v4": "162.159.192.1:0",
						"host": "engage.cloudflareclient.com:2408"
					}
				}],
				"interface": {
					"addresses": {
						"v4": "172.16.0.2",
						"v6": "2606:4700:110::2"
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	cfg, err := RegisterWARP(context.Background(), WARPRegisterOptions{
		HTTPClient:  srv.Client(),
		EndpointURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("RegisterWARP with :0 v4 endpoint failed: %v", err)
	}
	if cfg.Endpoint != "162.159.192.1:2408" {
		t.Fatalf("cfg.Endpoint = %q, want 162.159.192.1:2408", cfg.Endpoint)
	}

	cases := []struct {
		v4, host, want string
	}{
		{"162.159.192.1:0", "engage.cloudflareclient.com:4500", "162.159.192.1:4500"},
		{"162.159.192.1:0", "", "162.159.192.1:2408"},
		{"162.159.192.1:500", "engage.cloudflareclient.com:2408", "162.159.192.1:500"},
		{"", "engage.cloudflareclient.com:1701", "engage.cloudflareclient.com:1701"},
		{"", "", DefaultWARPEndpoint},
	}
	for _, tc := range cases {
		if got := resolveWARPEndpoint(tc.v4, tc.host); got != tc.want {
			t.Errorf("resolveWARPEndpoint(%q, %q) = %q, want %q", tc.v4, tc.host, got, tc.want)
		}
	}
}

func TestIsValidOutboundScopesAndDynamicPresets(t *testing.T) {
	st := newTestState(t)
	st.Routing.WARP.Enabled = true
	st.Routing.ExternalOutbounds = []state.ExternalOutbound{
		{Tag: "ext-socks", Type: "socks", Server: "198.51.100.1", ServerPort: 1080},
	}

	if !IsValidOutbound(st, ScopeServer, OutboundWARP) {
		t.Fatal("warp must be valid for ScopeServer when enabled")
	}
	if IsValidOutbound(st, ScopeBoth, OutboundWARP) || IsValidOutbound(st, ScopeClient, OutboundWARP) {
		t.Fatal("warp must be rejected for ScopeBoth and ScopeClient")
	}
	if !IsValidOutbound(st, ScopeServer, "ext-socks") {
		t.Fatal("external outbound must be valid for ScopeServer")
	}
	if IsValidOutbound(st, ScopeBoth, "ext-socks") || IsValidOutbound(st, ScopeClient, "ext-socks") {
		t.Fatal("external outbound must be rejected for ScopeBoth and ScopeClient")
	}

	st.Routing.ClientProfile.Preset = PresetMinimal
	if IsValidOutbound(st, ScopeClient, "ai") || IsValidOutbound(st, ScopeClient, "netflix") {
		t.Fatal("ai/netflix must be rejected under minimal preset")
	}
	st.Routing.ClientProfile.Preset = PresetBalanced
	if !IsValidOutbound(st, ScopeClient, "ai") || IsValidOutbound(st, ScopeClient, "netflix") {
		t.Fatal("balanced preset must allow ai and reject netflix")
	}
	st.Routing.ClientProfile.Preset = PresetFull
	if !IsValidOutbound(st, ScopeClient, "netflix") || !IsValidOutbound(st, ScopeClient, "games") {
		t.Fatal("full preset must allow netflix and games")
	}
}

func TestAddOutboundDeprecatedKeysAndRuleValidation(t *testing.T) {
	st := newTestState(t)
	for _, obType := range []string{"socks", "http"} {
		err := AddExternalOutbound(st, state.ExternalOutbound{
			Tag:        "bad-" + obType,
			Type:       obType,
			Server:     "198.51.100.1",
			ServerPort: 1080,
			Options:    map[string]any{"domain_strategy": "ipv4_only"},
		})
		if err == nil {
			t.Fatalf("expected deprecated domain_strategy rejected for %s", obType)
		}
	}

	if err := AddServerRule(st, state.ServerRule{ID: "bad-rs", Outbound: OutboundDirect, RuleSets: []string{"../evil"}, Enabled: true}); err == nil {
		t.Fatal("expected invalid ruleset tag rejected in AddServerRule")
	}
	if err := AddServerRule(st, state.ServerRule{ID: "bad-cidr", Outbound: OutboundDirect, IPCIDRs: []string{"not-a-cidr"}, Enabled: true}); err == nil {
		t.Fatal("expected invalid CIDR rejected in AddServerRule")
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "bad-crs", Scope: ScopeClient, Outbound: OutboundDirect, RuleSets: []string{"a/b"}, Enabled: true}); err == nil {
		t.Fatal("expected invalid ruleset tag rejected in AddCustomRule")
	}
	if err := AddCustomRule(st, state.CustomRule{ID: "bad-ccidr", Scope: ScopeServer, Outbound: OutboundDirect, IPCIDRs: []string{"999.0.0.1/24"}, Enabled: true}); err == nil {
		t.Fatal("expected invalid CIDR rejected in AddCustomRule")
	}
}

func TestRewriteRawGitHubRefsHeadsAndTags(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			"https://raw.githubusercontent.com/acme/rules/refs/heads/main/sing/ai.srs",
			"https://cdn.jsdelivr.net/gh/acme/rules@main/sing/ai.srs",
		},
		{
			"https://raw.githubusercontent.com/acme/rules/refs/tags/v1.2.3/meta/ai.mrs",
			"https://cdn.jsdelivr.net/gh/acme/rules@v1.2.3/meta/ai.mrs",
		},
		{
			"https://raw.githubusercontent.com/acme/rules/main/sing/ai.srs",
			"https://cdn.jsdelivr.net/gh/acme/rules@main/sing/ai.srs",
		},
	}
	for _, tc := range cases {
		got, err := rewriteRawGitHubToJSDelivr(tc.in)
		if err != nil {
			t.Fatalf("rewriteRawGitHubToJSDelivr(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("rewriteRawGitHubToJSDelivr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, err := rewriteRawGitHubToJSDelivr("https://raw.githubusercontent.com/acme/rules/refs/heads/main"); err == nil {
		t.Fatal("expected error for incomplete refs/heads path")
	}
}

func TestSyncRulesetsDedupAndPreserveETag(t *testing.T) {
	var hits atomic.Int32
	payload := []byte("srs-payload")
	firstReq := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if firstReq {
			w.Header().Set("ETag", `"etag-1"`)
			firstReq = false
		}
		// Second request intentionally omits ETag while returning identical bytes.
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	st := newTestState(t)
	st.Routing.Ruleset = state.RulesetConfig{
		Provider: ProviderCustom,
		Mirror:   MirrorGitHub,
		CustomTemplates: state.RulesetTemplates{
			SRS: srv.URL + "/{tag}.srs",
			MRS: srv.URL + "/{tag}.mrs",
		},
		CacheDir: t.TempDir(),
	}
	opts := SyncOptions{
		HTTPClient: srv.Client(),
		CacheDir:   st.Routing.Ruleset.CacheDir,
		Tags:       []string{"ai", "ai", " ai "},
		Formats:    []string{"srs", ".SRS"},
	}
	rep1, err := SyncRulesets(context.Background(), st, opts)
	if err != nil {
		t.Fatalf("first SyncRulesets: %v", err)
	}
	if rep1.Total != 1 || hits.Load() != 1 || rep1.Items[0].ETag != `"etag-1"` {
		t.Fatalf("unexpected first report: total=%d hits=%d item=%+v", rep1.Total, hits.Load(), rep1.Items)
	}

	rep2, err := SyncRulesets(context.Background(), st, opts)
	if err != nil {
		t.Fatalf("second SyncRulesets: %v", err)
	}
	if rep2.Items[0].Status != StatusNotModified || rep2.Items[0].ETag != `"etag-1"` {
		t.Fatalf("expected not_modified preserving previous ETag, got %+v", rep2.Items[0])
	}
}
