package service

import (
	"context"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// CheckRealitySNI 只读实测候选 Reality 伪装域名的 TLS 1.3、h2 ALPN 与握手延迟，不依赖 state.json。
func (s *Service) CheckRealitySNI(ctx context.Context, hosts []string) ([]sys.SNIProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidates := cleanSNICandidates(hosts)
	if len(candidates) == 0 {
		candidates = append([]string(nil), sys.DefaultRealitySNICandidates...)
	}
	prober := s.deps.SNIProber
	if prober == nil {
		prober = func(c context.Context, hs []string) []sys.SNIProbeResult {
			return sys.ProbeRealitySNIs(c, hs, sys.DefaultSNIProbeTimeout)
		}
	}
	results := prober(ctx, candidates)
	if results == nil {
		return []sys.SNIProbeResult{}, nil
	}
	return results, nil
}

func cleanSNICandidates(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	seen := make(map[string]struct{}, len(hosts))
	for _, raw := range hosts {
		h := strings.TrimSpace(raw)
		if h == "" {
			continue
		}
		key := strings.ToLower(h)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, h)
	}
	return out
}
