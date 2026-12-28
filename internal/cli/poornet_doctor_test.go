package cli

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type cliDoctorFakeRunner struct {
	sys.Runner
}

func (cliDoctorFakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	switch key {
	case "uname -r":
		return "6.6.12\n", nil
	case "sysctl -n net.ipv4.tcp_congestion_control":
		return "cubic\n", nil
	case "sysctl -n net.core.default_qdisc":
		return "pfifo_fast\n", nil
	case "sysctl -n net.ipv4.tcp_available_congestion_control":
		return "cubic reno\n", nil
	default:
		if name == "ping" || name == "ping6" {
			return "4 packets transmitted, 2 received, 50% packet loss\nrtt min/avg/max/mdev = 210.0/240.0/290.0/20.0 ms\n", nil
		}
		return "", os.ErrNotExist
	}
}

func (cliDoctorFakeRunner) LookPath(file string) (string, error) {
	return "/usr/bin/" + file, nil
}

func TestDoctorCLIJSONAndHuman(t *testing.T) {
	// 未初始化状态下 doctor 仍应只读正常工作且不创建 state.json。
	env := newCLITestEnv(t, false)
	rootDir := t.TempDir()
	for rel, content := range map[string]string{
		"proc/sys/kernel/osrelease":                          "6.6.12\n",
		"proc/sys/net/ipv4/tcp_congestion_control":           "cubic\n",
		"proc/sys/net/core/default_qdisc":                    "pfifo_fast\n",
		"proc/sys/net/ipv4/tcp_available_congestion_control": "cubic reno\n",
	} {
		fullPath := filepath.Join(rootDir, rel)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", fullPath, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", fullPath, err)
		}
	}
	offlineDialer := func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	env.svc = service.NewService(service.Deps{
		Store:        state.NewStore(env.statePath),
		SysRunner:    cliDoctorFakeRunner{},
		SysRootDir:   rootDir,
		DoctorDialer: offlineDialer,
	})

	// --json 输出
	code, out, errOut := env.exec("doctor", "--peer", "1.1.1.1", "--port", "443", "--count", "4", "--json")
	mustOK(t, code, out, errOut, "doctor --json")
	var resp struct {
		OK   bool             `json:"ok"`
		Data sys.DoctorReport `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("decode doctor json: %v\n%s", err, out)
	}
	if !resp.OK || resp.Data.Kernel.KernelVersion != "6.6.12" || resp.Data.IPv4 == nil {
		t.Fatalf("unexpected doctor json: %+v", resp)
	}
	if !resp.Data.IPv4.TCP.Available || resp.Data.IPv4.TCP.Succeeded != 4 {
		t.Fatalf("expected deterministic offline TCP success, got %+v", resp.Data.IPv4.TCP)
	}
	if len(resp.Data.Advices) == 0 {
		t.Fatalf("expected advices in doctor json")
	}

	// 人类可读输出
	code, out, errOut = env.exec("doctor", "--peer", "1.1.1.1", "--port", "443", "--count", "4")
	mustOK(t, code, out, errOut, "doctor human")
	for _, want := range []string{"内核能力", "bbr=false", "kTLS=true", "tcp_brutal=false", "[RECOMMEND]", "[INFO]", "ICMP:", "TCP"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in doctor human output:\n%s", want, out)
		}
	}

	// 非法端口与探测次数
	code, _, _ = env.exec("doctor", "--port", "70000")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for invalid port, got %d", code)
	}
	code, _, _ = env.exec("doctor", "--count", "-1")
	if code != app.ExitUsage {
		t.Fatalf("expected ExitUsage for negative count, got %d", code)
	}

	if _, err := os.Stat(env.statePath); !os.IsNotExist(err) {
		t.Fatalf("doctor must not create state.json, err=%v", err)
	}
}

func TestPoorNetCLICommandsAndDetourCycle(t *testing.T) {
	env := newCLITestEnv(t, true)
	store := state.NewStore(env.statePath)

	// CDN 多地址设置与清空
	code, out, errOut := env.exec("proto", "set", "vmess_ws", "--cdn-addresses", "edge1.example.com,edge2.example.com")
	mustOK(t, code, out, errOut, "proto set vmess_ws --cdn-addresses")
	st, _ := store.Load()
	if len(st.Protocols.VMessWS.CDNAddresses) != 2 {
		t.Fatalf("expected 2 vmess_ws cdn_addresses, got %v", st.Protocols.VMessWS.CDNAddresses)
	}
	code, out, errOut = env.exec("proto", "set", "vmess_ws", "--cdn-addresses", "")
	mustOK(t, code, out, errOut, "proto set vmess_ws clear cdn-addresses")
	st, _ = store.Load()
	if len(st.Protocols.VMessWS.CDNAddresses) != 0 {
		t.Fatalf("expected empty vmess_ws cdn_addresses, got %v", st.Protocols.VMessWS.CDNAddresses)
	}

	code, out, errOut = env.exec("tunnel", "cloudflared", "set", "--cdn-addresses", "cf1.example.com", "--cdn-addresses", "cf2.example.com")
	mustOK(t, code, out, errOut, "tunnel cloudflared set --cdn-addresses")
	st, _ = store.Load()
	if len(st.Tunnel.Cloudflared.CDNAddresses) != 2 {
		t.Fatalf("expected 2 cloudflared cdn_addresses, got %v", st.Tunnel.Cloudflared.CDNAddresses)
	}

	// 双栈输出模式（output_ip_mode=both 且关闭 client_ipv6）
	code, out, errOut = env.exec("route", "client-opt", "set", "--output-ip-mode=both", "--client-ipv6=false", "--json")
	mustOK(t, code, out, errOut, "route client-opt set dual-stack")
	st, _ = store.Load()
	if st.Server.OutputIPMode != state.OutputIPModeBoth || st.Server.ClientIPv6 != state.ClientIPv6False {
		t.Fatalf("unexpected server network state: %+v", st.Server)
	}

	// 三态/四态 auto 模式设置
	code, out, errOut = env.exec("route", "client-opt", "set", "--output-ip-mode=auto", "--client-ipv6=auto", "--json")
	mustOK(t, code, out, errOut, "route client-opt set auto")
	st, _ = store.Load()
	if st.Server.OutputIPMode != state.OutputIPModeAuto || st.Server.ClientIPv6 != state.ClientIPv6Auto {
		t.Fatalf("unexpected auto server network state: %+v", st.Server)
	}

	// 非法参数统一返回 ExitUsage (2)
	code, _, errOut = env.exec("route", "client-opt", "set", "--output-ip-mode=invalid")
	if code != app.ExitUsage {
		t.Fatalf("expected exit code %d for invalid --output-ip-mode, got %d (stderr=%q)", app.ExitUsage, code, errOut)
	}
	code, _, errOut = env.exec("route", "client-opt", "set", "--client-ipv6=invalid")
	if code != app.ExitUsage {
		t.Fatalf("expected exit code %d for invalid --client-ipv6, got %d (stderr=%q)", app.ExitUsage, code, errOut)
	}

	// Hysteria2 Brutal 带宽与 ip-mode（人类输出必须打印警告）
	code, out, errOut = env.exec("proto", "set", "hysteria2", "--up-mbps", "50", "--down-mbps", "200", "--ip-mode", "both")
	mustOK(t, code, out, errOut, "proto set hysteria2 brutal")
	if !strings.Contains(out, "1/(1-p)") || !strings.Contains(out, "瓶颈带宽") {
		t.Fatalf("expected Brutal warning in human output:\n%s", out)
	}
	st, _ = store.Load()
	if st.Protocols.Hysteria2.UpMbps != 50 || st.Protocols.Hysteria2.DownMbps != 200 || st.Protocols.Hysteria2.IPMode != "both" {
		t.Fatalf("unexpected hysteria2 state: %+v", st.Protocols.Hysteria2)
	}

	// 泛化外部出口、detour 链式代理与成环拦截
	code, out, errOut = env.exec("route", "outbound", "add",
		"--tag", "hop-hy2", "--type", "hysteria2",
		"--server", "2.2.2.2", "--port", "443",
		"--password", "hy2pass", "--sni", "hy2.example.com", "--insecure",
		"--obfs-type", "salamander", "--obfs-password", "obfspass")
	mustOK(t, code, out, errOut, "route outbound add hysteria2")

	code, out, errOut = env.exec("route", "outbound", "add",
		"--tag", "exit-vless", "--type", "vless",
		"--server", "1.1.1.1", "--port", "443",
		"--uuid", "11111111-1111-1111-1111-111111111111",
		"--sni", "www.example.com", "--public-key", "pubKey123", "--short-id", "abcd",
		"--flow", "xtls-rprx-vision", "--detour", "hop-hy2")
	mustOK(t, code, out, errOut, "route outbound add vless with detour")

	code, out, errOut = env.exec("route", "outbound", "list")
	mustOK(t, code, out, errOut, "route outbound list")
	if !strings.Contains(out, "DETOUR") || !strings.Contains(out, "hop-hy2") {
		t.Fatalf("expected DETOUR column in outbound list:\n%s", out)
	}

	// 拒绝 detour 成环引用
	code, _, errOut = env.exec("route", "outbound", "add",
		"--tag", "hop-hy2", "--type", "hysteria2",
		"--server", "2.2.2.2", "--port", "443",
		"--password", "hy2pass", "--detour", "exit-vless")
	if code == 0 || !strings.Contains(errOut, "cycle") {
		t.Fatalf("expected detour cycle rejection, got code=%d stderr=%q", code, errOut)
	}

	// proto enable 报端口占用时必须提示 --random-port
	st, _ = store.Load()
	vlessPort := st.Protocols.VLESSReality.Port
	st.Protocols.AnyTLS.Port = vlessPort
	if err := store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	code, _, errOut = env.exec("proto", "enable", "anytls")
	if code == 0 || !strings.Contains(errOut, "--random-port") {
		t.Fatalf("expected proto enable error mentioning --random-port, got code=%d stderr=%q", code, errOut)
	}
}
