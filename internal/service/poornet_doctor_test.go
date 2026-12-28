package service

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type doctorFakeRunner struct {
	sys.Runner
	outputs map[string]string
}

func (f doctorFakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	key := name
	if len(args) > 0 {
		key = name + " " + strings.Join(args, " ")
	}
	if out, ok := f.outputs[key]; ok {
		return out, nil
	}
	return "", os.ErrNotExist
}

func (f doctorFakeRunner) LookPath(file string) (string, error) {
	return "/usr/bin/" + file, nil
}

func (f doctorFakeRunner) RunStream(_ context.Context, stdout, _ io.Writer, name string, args ...string) error {
	out, err := f.Run(context.Background(), name, args...)
	if err != nil {
		return err
	}
	if stdout != nil && out != "" {
		_, _ = io.WriteString(stdout, out)
	}
	return nil
}

func TestDoctorReadOnlyReusesRunner(t *testing.T) {
	dir := t.TempDir()
	missingState := filepath.Join(dir, "nonexistent-state.json")
	runner := doctorFakeRunner{
		outputs: map[string]string{
			"uname -r": "6.8.0-generic\n",
			"sysctl -n net.ipv4.tcp_congestion_control":           "cubic\n",
			"sysctl -n net.core.default_qdisc":                    "pfifo_fast\n",
			"sysctl -n net.ipv4.tcp_available_congestion_control": "cubic reno\n",
		},
	}
	svc := NewService(Deps{
		Store:      state.NewStore(missingState),
		SysRunner:  runner,
		SysRootDir: t.TempDir(),
	})

	report, err := svc.Doctor(context.Background(), sys.DoctorOptions{
		SkipICMP: true,
		SkipTCP:  true,
	})
	if err != nil {
		t.Fatalf("Doctor failed without state.json: %v", err)
	}
	if report.Kernel.KernelVersion != "6.8.0-generic" {
		t.Fatalf("expected runner kernel version, got %q", report.Kernel.KernelVersion)
	}
	if report.Kernel.BBREnabled || report.Kernel.FQEnabled {
		t.Fatalf("expected bbr/fq false, got bbr=%v fq=%v", report.Kernel.BBREnabled, report.Kernel.FQEnabled)
	}
	if !report.Kernel.SupportsKTLS {
		t.Fatalf("expected kTLS supported on 6.8.0")
	}
	if len(report.Advices) == 0 {
		t.Fatalf("expected doctor advices when bbr/fq disabled and no tcp_brutal")
	}
	if _, statErr := os.Stat(missingState); !os.IsNotExist(statErr) {
		t.Fatalf("Doctor must not create state.json, statErr=%v", statErr)
	}
}

func TestDoctorDialerInjectionAndPrecedence(t *testing.T) {
	depsCalls := 0
	overrideCalls := 0
	makeDialer := func(counter *int) sys.DialContextFunc {
		return func(_ context.Context, _, _ string) (net.Conn, error) {
			*counter++
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}
	}

	svc := NewService(Deps{
		Store:        state.NewStore(filepath.Join(t.TempDir(), "missing.json")),
		SysRunner:    doctorFakeRunner{},
		SysRootDir:   t.TempDir(),
		DoctorDialer: makeDialer(&depsCalls),
	})

	if _, err := svc.Doctor(context.Background(), sys.DoctorOptions{
		Peer:     "1.1.1.1",
		PeerPort: 443,
		Count:    2,
		SkipICMP: true,
	}); err != nil {
		t.Fatalf("Doctor with Deps.DoctorDialer: %v", err)
	}
	if depsCalls != 2 || overrideCalls != 0 {
		t.Fatalf("expected Deps.DoctorDialer called twice, got deps=%d override=%d", depsCalls, overrideCalls)
	}

	if _, err := svc.Doctor(context.Background(), sys.DoctorOptions{
		Peer:        "1.1.1.1",
		PeerPort:    443,
		Count:       2,
		SkipICMP:    true,
		DialContext: makeDialer(&overrideCalls),
	}); err != nil {
		t.Fatalf("Doctor with explicit DialContext: %v", err)
	}
	if depsCalls != 2 || overrideCalls != 2 {
		t.Fatalf("expected explicit DialContext precedence, got deps=%d override=%d", depsCalls, overrideCalls)
	}
}

func TestProtoEnablePortInUseHintUsesRandomPort(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)
	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	tuicPort := st.Protocols.TUICv5.Port
	vlessPort := st.Protocols.VLESSReality.Port

	env.svc.deps.PortAvailable = func(network string, port int) bool {
		return !(network == "udp" && port == tuicPort) && !(network == "tcp" && port == 19099)
	}

	// ProtoEnable 遇宿主机端口占用时应提示 --random-port（而非 --random）。
	_, err = env.svc.ProtoEnable(ctx, "tuic_v5", ProtoEnableOptions{})
	if err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use, got %v", err)
	}
	if !strings.Contains(err.Error(), "--random-port") {
		t.Fatalf("expected ProtoEnable host conflict error to mention --random-port, got %q", err.Error())
	}

	// ProtoEnable 遇 state.json 冲突时应提示 --random-port。
	st.Protocols.AnyTLS.Port = vlessPort
	if err := env.store.Save(st); err != nil {
		t.Fatalf("save state: %v", err)
	}
	_, err = env.svc.ProtoEnable(ctx, "anytls", ProtoEnableOptions{})
	if err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use for state conflict, got %v", err)
	}
	if !strings.Contains(err.Error(), "--random-port") {
		t.Fatalf("expected ProtoEnable state conflict error to mention --random-port, got %q", err.Error())
	}

	// PortSet 遇宿主机端口占用时应提示 --random（而非 --random-port）。
	_, err = env.svc.PortSet(ctx, "tuic_v5", 19099, PortSetOptions{})
	if err != nil && !strings.Contains(err.Error(), "--random") {
		t.Fatalf("expected PortSet conflict error to mention --random, got %q", err.Error())
	}
	_, err = env.svc.PortSet(ctx, "anytls", 19099, PortSetOptions{})
	if err == nil || app.AsAppError(err).Code != "port_in_use" {
		t.Fatalf("expected port_in_use for PortSet, got %v", err)
	}
	if !strings.Contains(err.Error(), "--random") || strings.Contains(err.Error(), "--random-port") {
		t.Fatalf("expected PortSet error to mention --random (not --random-port), got %q", err.Error())
	}
}

func TestServerNetworkSetAndPreferLinkage(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)
	refreshed := 0
	env.svc.deps.SubRefresher = subRefresherFunc(func(context.Context, *state.State) error {
		refreshed++
		return nil
	})

	modeBoth := state.OutputIPModeBoth
	ipv6Off := state.ClientIPv6False
	res, err := env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{
		OutputIPMode: &modeBoth,
		ClientIPv6:   &ipv6Off,
	})
	if err != nil {
		t.Fatalf("ServerNetworkSet both: %v", err)
	}
	if res.OutputIPMode != state.OutputIPModeBoth || res.ClientIPv6 != state.ClientIPv6False || !res.SubRefreshed || refreshed != 1 {
		t.Fatalf("unexpected ServerNetworkResult: %+v refreshed=%d", res, refreshed)
	}

	modeAuto := state.OutputIPModeAuto
	ipv6Auto := state.ClientIPv6Auto
	res, err = env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{
		OutputIPMode: &modeAuto,
		ClientIPv6:   &ipv6Auto,
	})
	if err != nil {
		t.Fatalf("ServerNetworkSet auto: %v", err)
	}
	if res.OutputIPMode != state.OutputIPModeAuto || res.ClientIPv6 != state.ClientIPv6Auto {
		t.Fatalf("unexpected auto ServerNetworkResult: %+v", res)
	}

	modeV6 := state.OutputIPModeV6
	ipv6False2 := state.ClientIPv6False
	res, err = env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{
		OutputIPMode: &modeV6,
		ClientIPv6:   &ipv6False2,
		Apply:        true,
	})
	if err != nil {
		t.Fatalf("ServerNetworkSet v6 apply: %v", err)
	}
	if res.OutputIPMode != state.OutputIPModeV6 || res.Apply == nil {
		t.Fatalf("expected OutputIPMode=v6 and Apply result, got %+v", res)
	}

	bad := "dualstack"
	if _, err := env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{OutputIPMode: &bad}); err == nil {
		t.Fatalf("expected validation error for invalid output_ip_mode")
	}
	emptyMode := ""
	if _, err := env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{OutputIPMode: &emptyMode}); err == nil {
		t.Fatalf("expected validation error for empty output_ip_mode")
	}
	badIPv6 := "1"
	if _, err := env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{ClientIPv6: &badIPv6}); err == nil {
		t.Fatalf("expected validation error for invalid client_ipv6")
	}
	if _, err := env.svc.ServerNetworkSet(ctx, ServerNetworkOptions{ClientIPv6: &emptyMode}); err == nil {
		t.Fatalf("expected validation error for empty client_ipv6")
	}

	st, err := env.store.Load()
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if st.Server.OutputIPMode != state.OutputIPModeV6 || st.Server.ClientIPv6 != state.ClientIPv6False {
		t.Fatalf("unexpected persisted server network state: %+v", st.Server)
	}
}

func TestPoorNetProtoAndCloudflaredOptions(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, true)

	// CDN 多地址设置与清空
	edges := []string{"edge1.example.com", "edge2.example.com"}
	if _, err := env.svc.ProtoSet(ctx, "vmess_ws", ProtoSetOptions{
		CDNAddresses: &edges,
	}); err != nil {
		t.Fatalf("ProtoSet vmess_ws cdn_addresses: %v", err)
	}
	st, _ := env.store.Load()
	if len(st.Protocols.VMessWS.CDNAddresses) != 2 {
		t.Fatalf("expected 2 vmess_ws cdn_addresses, got %v", st.Protocols.VMessWS.CDNAddresses)
	}
	empty := []string{}
	if _, err := env.svc.ProtoSet(ctx, "vmess_ws", ProtoSetOptions{
		CDNAddresses: &empty,
	}); err != nil {
		t.Fatalf("ProtoSet clear vmess_ws cdn_addresses: %v", err)
	}
	st, _ = env.store.Load()
	if len(st.Protocols.VMessWS.CDNAddresses) != 0 {
		t.Fatalf("expected cleared vmess_ws cdn_addresses, got %v", st.Protocols.VMessWS.CDNAddresses)
	}

	// Cloudflared CDN 多地址设置
	cfEdges := []string{"cf1.example.com", "cf2.example.com"}
	if _, err := env.svc.TunnelCloudflaredSet(ctx, CloudflaredSetOptions{CDNAddresses: &cfEdges}); err != nil {
		t.Fatalf("TunnelCloudflaredSet cdn_addresses: %v", err)
	}
	st, _ = env.store.Load()
	if len(st.Tunnel.Cloudflared.CDNAddresses) != 2 {
		t.Fatalf("expected 2 cloudflared cdn_addresses, got %v", st.Tunnel.Cloudflared.CDNAddresses)
	}

	// 协议级 ip_mode 覆写与非法协议拦截
	ipBoth := "both"
	if _, err := env.svc.ProtoSet(ctx, "hysteria2", ProtoSetOptions{
		IPMode: &ipBoth,
	}); err != nil {
		t.Fatalf("ProtoSet hysteria2 ip_mode: %v", err)
	}
	if _, err := env.svc.ProtoSet(ctx, "vmess_ws", ProtoSetOptions{
		IPMode: &ipBoth,
	}); err == nil {
		t.Fatalf("expected error setting ip_mode on vmess_ws")
	}

	// Hysteria2 Brutal 带宽设置（含风险警告）、单边清零拦截与关闭
	up, down := 50, 200
	res, err := env.svc.ProtoSet(ctx, "hysteria2", ProtoSetOptions{
		UpMbps: &up, DownMbps: &down,
	})
	if err != nil {
		t.Fatalf("ProtoSet hysteria2 brutal: %v", err)
	}
	joinedWarn := strings.Join(res.Warnings, " ")
	if !strings.Contains(joinedWarn, "1/(1-p)") {
		t.Fatalf("expected brutal warning with 1/(1-p), got %v", res.Warnings)
	}
	zero := 0
	if _, err := env.svc.ProtoSet(ctx, "hysteria2", ProtoSetOptions{
		UpMbps: &zero,
	}); err == nil {
		t.Fatalf("expected error when setting only up_mbps=0 while down_mbps=200")
	}
	if _, err := env.svc.ProtoSet(ctx, "hysteria2", ProtoSetOptions{
		UpMbps: &zero, DownMbps: &zero,
	}); err != nil {
		t.Fatalf("ProtoSet disable brutal: %v", err)
	}
	st, _ = env.store.Load()
	if st.Protocols.Hysteria2.UpMbps != 0 || st.Protocols.Hysteria2.DownMbps != 0 || st.Protocols.Hysteria2.IPMode != "both" {
		t.Fatalf("unexpected hysteria2 state: up=%d down=%d ip_mode=%q",
			st.Protocols.Hysteria2.UpMbps, st.Protocols.Hysteria2.DownMbps, st.Protocols.Hysteria2.IPMode)
	}

	// 占位引用，避免移除 net 与 time 导入。
	_ = net.Dialer{Timeout: time.Second}
}

type subRefresherFunc func(ctx context.Context, st *state.State) error

func (f subRefresherFunc) Refresh(ctx context.Context, st *state.State) error {
	return f(ctx, st)
}
