package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestInitCLIHumanModeStreamsLiveProgress(t *testing.T) {
	env := newCLITestEnv(t, false)
	code, out, errOut := env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40221")
	mustOK(t, code, out, errOut, "init human live progress")

	summaryIdx := strings.Index(out, "✓ 初始化完成")
	if summaryIdx < 0 {
		t.Fatalf("missing final summary in stdout:\n%s", out)
	}
	progressPart := out[:summaryIdx]
	for _, tag := range []string{"[1/6]", "[2/6]", "[3/6]", "[4/6]", "[5/6]", "[6/6]"} {
		if !strings.Contains(progressPart, tag) {
			t.Fatalf("human init stdout missing live step tag %q before summary:\n%s", tag, out)
		}
	}
	for _, want := range []string{"检查端口可用性", "探测服务器环境与公网网络", "渲染服务端配置并静态校验"} {
		if !strings.Contains(progressPart, want) {
			t.Fatalf("human init stdout missing step title %q:\n%s", want, progressPart)
		}
	}
}

func TestInitCLIJSONModeKeepsStdoutPureJSON(t *testing.T) {
	env := newCLITestEnv(t, false)
	code, out, errOut := env.exec("init", "--skip-core-install", "--config", env.cfgPath, "--sub-port", "40222", "--json")
	mustOK(t, code, out, errOut, "init json pure")

	if strings.Contains(out, "[1/6]") || strings.Contains(out, "检查端口可用性") {
		t.Fatalf("json init stdout must not contain live progress lines:\n%s", out)
	}
	var envResp struct {
		OK   bool `json:"ok"`
		Data struct {
			EnabledProtocols []string `json:"enabled_protocols"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envResp); err != nil {
		t.Fatalf("decode init json failed: %v\nraw=%s", err, out)
	}
	if !envResp.OK || len(envResp.Data.EnabledProtocols) != 3 {
		t.Fatalf("unexpected json envelope: %+v", envResp)
	}
}
