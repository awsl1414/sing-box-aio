package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestProtoCheckSNINonRootHumanAndJSON(t *testing.T) {
	var seenHosts []string
	offlineResults := []sys.SNIProbeResult{
		{
			Host:        "learn.microsoft.com",
			OK:          true,
			TLSVersion:  "TLSv1.3",
			ALPN:        "h2",
			HandshakeMS: 24,
			ResolvedIP:  "13.107.246.45",
			Note:        "支持 TLS 1.3 与 h2",
		},
		{
			Host:        "apple.com",
			OK:          false,
			TLSVersion:  "TLSv1.3",
			ALPN:        "http/1.1",
			HandshakeMS: 18,
			Note:        "仅协商 http/1.1，不支持 h2（不建议用于 Reality）",
		},
	}

	opts := &Options{
		StatePath:    state.DefaultStatePath,
		IsTTY:        func() bool { return false },
		EffectiveUID: func() int { return 1000 },
		RuntimeGOOS:  "linux",
		ServiceFactory: func(statePath string) *service.Service {
			return service.NewService(service.Deps{
				Store: state.NewStore(statePath),
				SNIProber: func(_ context.Context, hosts []string) []sys.SNIProbeResult {
					seenHosts = append([]string(nil), hosts...)
					return offlineResults
				},
			})
		},
	}

	// 1. Default candidates human ranking table (non-root on default system path).
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), opts, []string{"proto", "check-sni"}, &out, &errBuf)
	if code != app.ExitOK {
		t.Fatalf("proto check-sni exit = %d, want 0 (stderr=%s)", code, errBuf.String())
	}
	if !slices.Equal(seenHosts, sys.DefaultRealitySNICandidates) {
		t.Fatalf("expected default candidates %v, got %v", sys.DefaultRealitySNICandidates, seenHosts)
	}
	text := out.String()
	for _, want := range []string{
		"域名",
		"结论",
		"learn.microsoft.com",
		"推荐",
		"TLSv1.3",
		"h2",
		"24",
		"apple.com",
		"不合格",
		"http/1.1",
		"sudo sbaio proto set vless_reality --sni learn.microsoft.com",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("human output missing %q:\n%s", want, text)
		}
	}

	// 2. Custom domains with --json output.
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), opts, []string{"proto", "check-sni", "learn.microsoft.com", " apple.com ", "APPLE.COM", "--json"}, &out, &errBuf)
	if code != app.ExitOK {
		t.Fatalf("proto check-sni --json exit = %d, want 0 (stderr=%s)", code, errBuf.String())
	}
	if !slices.Equal(seenHosts, []string{"learn.microsoft.com", "apple.com"}) {
		t.Fatalf("expected deduplicated custom hosts, got %v", seenHosts)
	}
	var envelope struct {
		OK   bool                 `json:"ok"`
		Data []sys.SNIProbeResult `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if !envelope.OK {
		t.Fatalf("expected ok=true envelope, got %+v", envelope)
	}
	got := envelope.Data
	if len(got) != 2 || got[0].Host != "learn.microsoft.com" || !got[0].OK || got[1].OK {
		t.Fatalf("unexpected json results: %+v", got)
	}
}

func TestProtoCheckSNIAllUnqualifiedHint(t *testing.T) {
	opts := &Options{
		StatePath:    state.DefaultStatePath,
		IsTTY:        func() bool { return false },
		EffectiveUID: func() int { return 1000 },
		RuntimeGOOS:  "linux",
		ServiceFactory: func(statePath string) *service.Service {
			return service.NewService(service.Deps{
				Store: state.NewStore(statePath),
				SNIProber: func(_ context.Context, _ []string) []sys.SNIProbeResult {
					return []sys.SNIProbeResult{
						{
							Host:        "apple.com",
							OK:          false,
							TLSVersion:  "TLSv1.3",
							ALPN:        "http/1.1",
							HandshakeMS: 20,
							Note:        "仅协商 http/1.1，不支持 h2（不建议用于 Reality）",
						},
					}
				},
			})
		},
	}

	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), opts, []string{"proto", "check-sni", "apple.com"}, &out, &errBuf)
	if code != app.ExitOK {
		t.Fatalf("exit = %d, want 0 (stderr=%s)", code, errBuf.String())
	}
	text := out.String()
	if strings.Contains(text, "sudo sbaio proto set vless_reality --sni") {
		t.Fatalf("must not recommend applying unqualified host:\n%s", text)
	}
	if !strings.Contains(text, "未发现满足 TLSv1.3 + h2 的合格域名") {
		t.Fatalf("expected retry hint, got:\n%s", text)
	}
}
