package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

func TestInitHumanLoopAndExplicitPortConflict(t *testing.T) {
	newBusy443Env := func(t *testing.T) *cliTestEnv {
		t.Helper()
		env := newCLITestEnv(t, false)
		env.svc = service.NewService(service.Deps{
			Store:          state.NewStore(env.statePath),
			Core:           env.coreMgr,
			Cert:           cert.NewManager(),
			ServiceManager: env.svcMgr,
			Firewall:       env.fw,
			SubRenderer:    service.DefaultSubscriptionRenderer{},
			CertDir:        env.certDir,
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
		return env
	}

	// 默认（无 --auto-ports）遇 443 占用：退出码 3、清晰中文方案提示且不生成 state.json。
	env := newBusy443Env(t)
	code, out, errOut := env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40123")
	if code != app.ExitValidation {
		t.Fatalf("expected exit %d on port conflict, got %d (stdout=%s stderr=%s)", app.ExitValidation, code, out, errOut)
	}
	for _, want := range []string{
		"port_in_use",
		"VLESS-Reality 443/tcp",
		"--vless-port ",
		"--auto-ports",
		"方案 1",
		"方案 2",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("init conflict stderr missing %q:\n%s", want, errOut)
		}
	}
	reSuggested := regexp.MustCompile(`--vless-port (\d+)`)
	m := reSuggested.FindStringSubmatch(errOut)
	if len(m) != 2 {
		t.Fatalf("expected --vless-port <suggested> in stderr:\n%s", errOut)
	}
	suggestedPort, err := strconv.Atoi(m[1])
	if err != nil || suggestedPort < state.RandomPortMin || suggestedPort > state.RandomPortMax {
		t.Fatalf("expected suggested port in %d..%d, got %q", state.RandomPortMin, state.RandomPortMax, m[1])
	}
	if _, statErr := os.Stat(env.statePath); !os.IsNotExist(statErr) {
		t.Fatalf("expected state.json not created on init conflict, statErr=%v", statErr)
	}

	// --json 模式遇 443 占用：合法 JSON 错误信封、code=port_in_use、退出码 3。
	code, out, errOut = env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40123", "--json")
	if code != app.ExitValidation {
		t.Fatalf("expected exit %d on json port conflict, got %d (stdout=%s stderr=%s)", app.ExitValidation, code, out, errOut)
	}
	var errResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &errResp); err != nil {
		t.Fatalf("decode init conflict json: %v (raw=%s)", err, out)
	}
	if errResp.OK || errResp.Error.Code != "port_in_use" {
		t.Fatalf("unexpected json error envelope: %+v", errResp)
	}
	jm := reSuggested.FindStringSubmatch(errResp.Error.Message)
	if len(jm) != 2 || !strings.Contains(errResp.Error.Message, "--auto-ports") {
		t.Fatalf("json error message missing actionable flags: %q", errResp.Error.Message)
	}
	if jPort, convErr := strconv.Atoi(jm[1]); convErr != nil || jPort < state.RandomPortMin || jPort > state.RandomPortMax {
		t.Fatalf("expected json suggested port in %d..%d, got %q", state.RandomPortMin, state.RandomPortMax, jm[1])
	}

	// 显式传入 --auto-ports：按随机建议端口完成初始化并输出客观调整记录（不再宣称静默避让）。
	code, out, errOut = env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40123", "--auto-ports")
	mustOK(t, code, out, errOut, "init --auto-ports human")

	st, err := state.NewStore(env.statePath).Load()
	if err != nil {
		t.Fatalf("load init state: %v", err)
	}
	if st.Protocols.VLESSReality.Port < state.RandomPortMin || st.Protocols.VLESSReality.Port > state.RandomPortMax {
		t.Fatalf("expected auto-resolved vless port in %d..%d, got %d", state.RandomPortMin, state.RandomPortMax, st.Protocols.VLESSReality.Port)
	}
	if st.Protocols.Hysteria2.Port < state.RandomPortMin || st.Protocols.Hysteria2.Port > state.RandomPortMax ||
		st.Protocols.AnyTLS.Port < state.RandomPortMin || st.Protocols.AnyTLS.Port > state.RandomPortMax {
		t.Fatalf("expected random high ports for hysteria2/anytls, got hy2=%d anytls=%d", st.Protocols.Hysteria2.Port, st.Protocols.AnyTLS.Port)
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
		"经你授权",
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
	if strings.Contains(out, "自动避让") {
		t.Fatalf("init human output should no longer claim silent auto-avoidance:\n%s", out)
	}
	if strings.Contains(out, "sing-box=true") || strings.Contains(out, "sub-server=true") {
		t.Fatalf("init human output still contains raw boolean status:\n%s", out)
	}

	// 显式传入全部 4 个自定义端口（--vless-port / --hy2-port / --anytls-port / --sub-port）。
	envCustom := newBusy443Env(t)
	code, out, errOut = envCustom.exec(
		"init", "--skip-core-install", "--config", envCustom.cfgPath,
		"--vless-port", "14443", "--hy2-port", "18444", "--anytls-port", "28444", "--sub-port", "40124", "--json",
	)
	mustOK(t, code, out, errOut, "init custom 4 ports")
	stCustom, err := state.NewStore(envCustom.statePath).Load()
	if err != nil {
		t.Fatalf("load custom init state: %v", err)
	}
	if stCustom.Protocols.VLESSReality.Port != 14443 ||
		stCustom.Protocols.Hysteria2.Port != 18444 ||
		stCustom.Protocols.AnyTLS.Port != 28444 ||
		stCustom.Subscription.Server.Listen != "0.0.0.0:40124" {
		t.Fatalf("unexpected custom ports: vless=%d hy2=%d anytls=%d sub=%s",
			stCustom.Protocols.VLESSReality.Port, stCustom.Protocols.Hysteria2.Port, stCustom.Protocols.AnyTLS.Port, stCustom.Subscription.Server.Listen)
	}
}

func TestStatusProtoAndDashboardHumanTermsPreserveJSON(t *testing.T) {
	env := newCLITestEnv(t, true)

	// status 人类输出与 --json 对比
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

	// proto list 人类输出与 --json 对比
	code, out, errOut = env.exec("proto", "list")
	mustOK(t, code, out, errOut, "proto list human")
	if !strings.Contains(out, "已启用") || !strings.Contains(out, "可启用") || !strings.Contains(out, "待配置") || !strings.Contains(out, "STATUS") {
		t.Fatalf("proto list human output missing Chinese three-state status labels:\n%s", out)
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

	// core api dashboard 人类输出
	code, out, errOut = env.exec("core", "api", "dashboard")
	mustOK(t, code, out, errOut, "core api dashboard")
	if !strings.Contains(out, "管理接口 (Control API):") || strings.Contains(out, "enabled=") {
		t.Fatalf("unexpected dashboard human output:\n%s", out)
	}
}

func TestStateNotFoundFriendlyHint(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "missing.json")

	// 人类模式向 stderr 输出友好初始化提示
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), testOptions(statePath, false), []string{"status"}, &out, &errBuf)
	if code != app.ExitNotFound {
		t.Fatalf("exit code = %d, want %d", code, app.ExitNotFound)
	}
	if !strings.Contains(errBuf.String(), "state_not_found") || !strings.Contains(errBuf.String(), "sudo sbaio init") {
		t.Fatalf("expected friendly init hint on stderr, got %q", errBuf.String())
	}

	// --json 模式保持 stdout 信封纯净且 stderr 为空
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

	// cert rm 兼容别名：del / delete / remove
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

	// cert provider rm / delete 兼容别名
	for i, alias := range []string{"rm", "delete"} {
		tag := fmt.Sprintf("prov-%d", i)
		code, out, errOut := env.exec("cert", "provider", "add", tag, "--type", "acme", "--domain", tag+".example.com")
		mustOK(t, code, out, errOut, "cert provider add")
		code, out, errOut = env.exec("cert", "provider", alias, tag)
		mustOK(t, code, out, errOut, "cert provider "+alias)
	}

	// port hop rm / delete 兼容别名
	for i, alias := range []string{"rm", "delete"} {
		rng := fmt.Sprintf("210%d0:210%d5", i, i)
		code, out, errOut := env.exec("port", "hop", "add", "hysteria2", rng)
		mustOK(t, code, out, errOut, "port hop add")
		code, out, errOut = env.exec("port", "hop", alias, "hysteria2", rng)
		mustOK(t, code, out, errOut, "port hop "+alias)
	}

	// route server-rule / custom-rule / outbound 的 rm 与 delete 兼容别名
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

	// proto enable --random 兼容别名
	code, out, errOut := env.exec("proto", "enable", "tuic_v5", "--random", "--cdn-port", "--json")
	mustOK(t, code, out, errOut, "proto enable --random")

	// sub show --format 的 sing-box / singbox / clash 别名仍归一化为标准 JSON format 值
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

	// 默认人类模式导出时在 stderr 写入明文风险提醒，且不改动文件内容。
	code, out, errOut := env.exec("state", "export", "--output", outFile)
	mustOK(t, code, out, errOut, "state export plaintext")
	if !strings.Contains(errOut, "--redact") || !strings.Contains(errOut, "密钥") {
		t.Fatalf("expected plaintext export warning on stderr, got %q", errOut)
	}
	if _, err := os.Stat(outFile); err != nil {
		t.Fatalf("expected export file written: %v", err)
	}

	// --redact 模式不输出明文风险提醒。
	code, out, errOut = env.exec("state", "export", "--output", outFile, "--redact")
	mustOK(t, code, out, errOut, "state export --redact")
	if errOut != "" {
		t.Fatalf("expected no stderr warning with --redact, got %q", errOut)
	}

	// --json 模式不输出明文风险提醒。
	code, out, errOut = env.exec("state", "export", "--output", outFile, "--json")
	mustOK(t, code, out, errOut, "state export --json")
	if errOut != "" {
		t.Fatalf("expected no stderr warning with --json, got %q", errOut)
	}
}
