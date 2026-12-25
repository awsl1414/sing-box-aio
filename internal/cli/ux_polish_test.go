package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestInitHumanLoopAndPortFallbackWarning(t *testing.T) {
	env := newCLITestEnv(t, false)
	env.svc = service.NewService(service.Deps{
		Store:          state.NewStore(env.statePath),
		Core:           env.coreMgr,
		Cert:           cert.NewManager(),
		ServiceManager: env.svcMgr,
		Firewall:       env.fw,
		SubRenderer:    service.DefaultSubscriptionRenderer{},
		CertDir:        env.certDir,
		// 模拟 443 被宿主机既有网站占用，触发自动避让警告
		PortAvailable: func(network string, port int) bool {
			return !(network == "tcp" && port == 443)
		},
		HostProber: func(_ context.Context, _ sys.ProbeOptions) (sys.HostInfo, error) {
			return sys.HostInfo{
				Arch:           "amd64",
				PublicIPv4:     "203.0.113.42",
				PreferOutputIP: "v4",
				Geo: sys.GeoInfo{
					Country: "SG",
					Region:  "Singapore",
					ASN:     "AS13335",
					Org:     "Cloudflare",
				},
			}, nil
		},
	})

	code, out, errOut := env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40123")
	mustOK(t, code, out, errOut, "init human")

	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load init state: %v", err)
	}
	subURL := service.ResolveSubscriptionURL(st)
	if subURL == "" {
		t.Fatalf("expected non-empty resolved subscription URL")
	}

	wants := []string{
		"✓ 初始化完成",
		"IPv4 203.0.113.42",
		"SG / Singapore / AS13335 / Cloudflare",
		"VLESS-Reality（推荐主力）",
		fmt.Sprintf("端口 %d", st.Protocols.VLESSReality.Port),
		fmt.Sprintf("端口 %d", st.Protocols.Hysteria2.Port),
		fmt.Sprintf("端口 %d", st.Protocols.AnyTLS.Port),
		subURL,
		"⚠ 注意事项:",
		"不影响宿主机既有网站服务",
		"下一步:",
		"sbaio sub show --format qr",
		"sbaio sub show --format sbox",
		"--format mihomo",
		"sudo sbaio",
	}
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("init human output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sing-box=true") || strings.Contains(out, "sub-server=true") {
		t.Fatalf("init human output still contains raw boolean status:\n%s", out)
	}
}

func TestStatusProtoAndDashboardHumanTermsPreserveJSON(t *testing.T) {
	env := newCLITestEnv(t, true)

	// status human vs json
	code, out, errOut := env.exec("status")
	mustOK(t, code, out, errOut, "status human")
	for _, forbidden := range []string{"enabled=true", "enabled=false", "available=false", "active=true", "active=false"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("status human output leaked raw token %q:\n%s", forbidden, out)
		}
	}
	for _, want := range []string{"运行中", "已启用", "已禁用"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status human output missing %q:\n%s", want, out)
		}
	}

	code, out, errOut = env.exec("status", "--json")
	mustOK(t, code, out, errOut, "status --json")
	var statusResp struct {
		OK   bool `json:"ok"`
		Data struct {
			SingBoxService struct {
				Active bool `json:"active"`
			} `json:"sing_box_service"`
			API struct {
				Enabled   bool `json:"enabled"`
				Available bool `json:"available"`
			} `json:"api"`
			Subscription struct {
				Enabled bool `json:"enabled"`
			} `json:"subscription"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &statusResp); err != nil {
		t.Fatalf("decode status json: %v\n%s", err, out)
	}
	if !statusResp.OK || !statusResp.Data.SingBoxService.Active || !statusResp.Data.API.Enabled || !statusResp.Data.Subscription.Enabled {
		t.Fatalf("status --json must preserve boolean fields: %+v\n%s", statusResp, out)
	}

	// proto list human vs json
	code, out, errOut = env.exec("proto", "list")
	mustOK(t, code, out, errOut, "proto list human")
	if !strings.Contains(out, "已启用") || !strings.Contains(out, "已禁用") || !strings.Contains(out, "STATUS") {
		t.Fatalf("proto list human output missing Chinese status labels:\n%s", out)
	}
	if strings.Contains(out, "\ttrue\t") || strings.Contains(out, "\tfalse\t") {
		t.Fatalf("proto list human output leaked raw booleans:\n%s", out)
	}

	code, out, errOut = env.exec("proto", "list", "--json")
	mustOK(t, code, out, errOut, "proto list --json")
	var protoResp struct {
		OK   bool `json:"ok"`
		Data []struct {
			Enabled bool `json:"enabled"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &protoResp); err != nil {
		t.Fatalf("decode proto list json: %v", err)
	}
	if !protoResp.OK || len(protoResp.Data) == 0 {
		t.Fatalf("unexpected proto list json: %s", out)
	}

	// core api dashboard human
	code, out, errOut = env.exec("core", "api", "dashboard")
	mustOK(t, code, out, errOut, "core api dashboard")
	if !strings.Contains(out, "管理接口 (Control API):") || strings.Contains(out, "enabled=") {
		t.Fatalf("unexpected dashboard human output:\n%s", out)
	}
}

func TestStateNotFoundFriendlyHint(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "missing.json")

	// Human mode prints hint to stderr
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), testOptions(statePath, false), []string{"status"}, &out, &errBuf)
	if code != app.ExitNotFound {
		t.Fatalf("exit code = %d, want %d", code, app.ExitNotFound)
	}
	if !strings.Contains(errBuf.String(), "state_not_found") || !strings.Contains(errBuf.String(), "sudo sbaio init") {
		t.Fatalf("expected friendly init hint on stderr, got %q", errBuf.String())
	}

	// JSON mode keeps stdout envelope clean and stderr empty
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), testOptions(statePath, false), []string{"status", "--json"}, &out, &errBuf)
	if code != app.ExitNotFound {
		t.Fatalf("json exit code = %d, want %d", code, app.ExitNotFound)
	}
	if errBuf.Len() != 0 {
		t.Fatalf("expected empty stderr in --json mode, got %q", errBuf.String())
	}
	env := decodeEnvelope(t, out.Bytes())
	if env.OK || env.Error == nil || env.Error.Code != "state_not_found" {
		t.Fatalf("unexpected json error envelope: %+v", env)
	}
}

func TestCLIBackwardCompatibleAliases(t *testing.T) {
	env := newCLITestEnv(t, true)

	// cert rm aliases: del / delete / remove
	srcDir := t.TempDir()
	for i, alias := range []string{"del", "delete", "remove"} {
		tag := fmt.Sprintf("alias-cert-%d", i)
		ss, err := cert.GenerateSelfSigned(cert.SelfSignOptions{
			SNI:       fmt.Sprintf("%s.example.com", tag),
			ValidDays: 90,
			CertPath:  filepath.Join(srcDir, tag+".pem"),
			KeyPath:   filepath.Join(srcDir, tag+".key"),
		})
		if err != nil {
			t.Fatalf("GenerateSelfSigned: %v", err)
		}
		code, out, errOut := env.exec("cert", "import", "local", tag, "--cert", ss.CertPath, "--key", ss.KeyPath)
		mustOK(t, code, out, errOut, "cert import local")
		code, out, errOut = env.exec("cert", alias, tag)
		mustOK(t, code, out, errOut, "cert "+alias)
	}

	// cert provider rm / delete
	for i, alias := range []string{"rm", "delete"} {
		tag := fmt.Sprintf("prov-%d", i)
		code, out, errOut := env.exec("cert", "provider", "add", tag, "--type", "acme", "--domain", tag+".example.com")
		mustOK(t, code, out, errOut, "cert provider add")
		code, out, errOut = env.exec("cert", "provider", alias, tag)
		mustOK(t, code, out, errOut, "cert provider "+alias)
	}

	// port hop rm / delete
	for i, alias := range []string{"rm", "delete"} {
		rng := fmt.Sprintf("210%d0:210%d5", i, i)
		code, out, errOut := env.exec("port", "hop", "add", "hysteria2", rng)
		mustOK(t, code, out, errOut, "port hop add")
		code, out, errOut = env.exec("port", "hop", alias, "hysteria2", rng)
		mustOK(t, code, out, errOut, "port hop "+alias)
	}

	// route server-rule / custom-rule / outbound rm & delete aliases
	for i, alias := range []string{"rm", "delete"} {
		id := fmt.Sprintf("sr-%d", i)
		code, out, errOut := env.exec("route", "server-rule", "add", "--id", id, "--name", id, "--outbound", "direct", "--domain", id+".example")
		mustOK(t, code, out, errOut, "server-rule add")
		code, out, errOut = env.exec("route", "server-rule", alias, id)
		mustOK(t, code, out, errOut, "server-rule "+alias)

		cid := fmt.Sprintf("cr-%d", i)
		code, out, errOut = env.exec("route", "custom-rule", "add", "--id", cid, "--scope", "both", "--outbound", "direct", "--domain", cid+".example")
		mustOK(t, code, out, errOut, "custom-rule add")
		code, out, errOut = env.exec("route", "custom-rule", alias, cid)
		mustOK(t, code, out, errOut, "custom-rule "+alias)

		ob := fmt.Sprintf("ob-%d", i)
		code, out, errOut = env.exec("route", "outbound", "add", "--tag", ob, "--type", "socks", "--server", "198.51.100.2", "--port", "1080")
		mustOK(t, code, out, errOut, "outbound add")
		code, out, errOut = env.exec("route", "outbound", alias, ob)
		mustOK(t, code, out, errOut, "outbound "+alias)
	}

	// proto enable --random alias
	code, out, errOut := env.exec("proto", "enable", "tuic_v5", "--random", "--cdn-port", "--json")
	mustOK(t, code, out, errOut, "proto enable --random")

	// sub show --format sing-box / singbox / clash aliases preserve canonical JSON format
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"sing-box", "sbox"},
		{"singbox", "sbox"},
		{"clash", "mihomo"},
	} {
		code, out, errOut := env.exec("sub", "show", "--format", tc.input, "--json")
		mustOK(t, code, out, errOut, "sub show --format "+tc.input)
		var resp struct {
			OK   bool `json:"ok"`
			Data struct {
				Format string `json:"format"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(out), &resp); err != nil {
			t.Fatalf("decode sub show json: %v", err)
		}
		if !resp.OK || resp.Data.Format != tc.want {
			t.Fatalf("format alias %q -> got %q, want %q", tc.input, resp.Data.Format, tc.want)
		}
	}
}

func TestStateExportPlaintextReminder(t *testing.T) {
	env := newCLITestEnv(t, true)
	outFile := filepath.Join(t.TempDir(), "export.json")

	// Default human export writes reminder to stderr without altering file contents.
	code, out, errOut := env.exec("state", "export", "--output", outFile)
	mustOK(t, code, out, errOut, "state export plaintext")
	if !strings.Contains(errOut, "--redact") || !strings.Contains(errOut, "密钥") {
		t.Fatalf("expected plaintext export warning on stderr, got %q", errOut)
	}
	if _, err := os.Stat(outFile); err != nil {
		t.Fatalf("expected export file written: %v", err)
	}

	// --redact suppresses reminder.
	code, out, errOut = env.exec("state", "export", "--output", outFile, "--redact")
	mustOK(t, code, out, errOut, "state export --redact")
	if errOut != "" {
		t.Fatalf("expected no stderr warning with --redact, got %q", errOut)
	}

	// --json suppresses reminder.
	code, out, errOut = env.exec("state", "export", "--output", outFile, "--json")
	mustOK(t, code, out, errOut, "state export --json")
	if errOut != "" {
		t.Fatalf("expected no stderr warning with --json, got %q", errOut)
	}
}
