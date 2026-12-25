package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

func TestProtoReadinessGateAndSetEnableCLI(t *testing.T) {
	env := newCLITestEnv(t, true)
	store := state.NewStore(env.statePath)
	env.svc = service.NewService(service.Deps{
		Store:          store,
		Core:           env.coreMgr,
		Cert:           cert.NewManager(),
		ServiceManager: env.svcMgr,
		Firewall:       env.fw,
		SubRenderer:    service.DefaultSubscriptionRenderer{},
		CertDir:        env.certDir,
		PortAvailable:  func(string, int) bool { return true },
	})

	// 1. 人类模式下对未配置 vmess_ws 执行 enable 应返回 ExitValidation(3) 并输出缺失项与参考命令。
	code, out, errOut := env.exec("proto", "enable", "vmess_ws")
	if code != app.ExitValidation {
		t.Fatalf("proto enable vmess_ws exit = %d, want %d (stdout=%s stderr=%s)", code, app.ExitValidation, out, errOut)
	}
	if !strings.Contains(errOut, "protocol_not_ready") || !strings.Contains(errOut, "缺失/待配置项") || !strings.Contains(errOut, "sbaio proto set vmess_ws") {
		t.Fatalf("proto enable vmess_ws human stderr missing checklist/guide:\n%s", errOut)
	}

	// 2. --json 模式返回标准合法 JSON 错误信封。
	code, out, errOut = env.exec("proto", "enable", "naive", "--json")
	if code != app.ExitValidation {
		t.Fatalf("proto enable naive --json exit = %d, want %d (stdout=%s stderr=%s)", code, app.ExitValidation, out, errOut)
	}
	var errResp struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &errResp); err != nil {
		t.Fatalf("decode json error envelope: %v\nstdout=%s", err, out)
	}
	if errResp.OK || errResp.Error.Code != "protocol_not_ready" {
		t.Fatalf("unexpected json error envelope: %+v", errResp)
	}

	// 3. proto set --enable 一步配置并启用 vmess_ws 成功。
	code, out, errOut = env.exec("proto", "set", "vmess_ws",
		"--cdn-host", "example.com", "--tls", "--cert-ref", "self_signed", "--enable")
	mustOK(t, code, out, errOut, "proto set vmess_ws --enable")
	if !strings.Contains(out, "配置并启用协议 vmess_ws") {
		t.Fatalf("expected configure-and-enable confirmation message, got:\n%s", out)
	}

	st, err := store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if !st.Protocols.VMessWS.Enabled || !st.Protocols.VMessWS.TLS || st.Protocols.VMessWS.CertRef != "self_signed" {
		t.Fatalf("expected vmess_ws enabled via proto set --enable, got %+v", st.Protocols.VMessWS)
	}
}
