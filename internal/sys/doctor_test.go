package sys

import (
	"context"
	"errors"
	"math"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInspectKernelNetwork(t *testing.T) {
	t.Run("bbr fq ktls tls brutal from proc", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "6.8.0-45-generic\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "bbr\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/default_qdisc"), "fq\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/rmem_max"), "16777216\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/wmem_max"), "8388608\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_available_congestion_control"), "reno cubic bbr brutal\n")
		writeTestFile(t, filepath.Join(root, "proc/modules"), "tls 118784 2 - Live 0x0\ntcp_brutal 20480 0 - Live 0x0\n")

		r := newFakeRunner()
		info := InspectKernelNetwork(context.Background(), root, r)

		if info.KernelVersion != "6.8.0-45-generic" || !info.SupportsKTLS {
			t.Fatalf("unexpected kernel/kTLS: %+v", info)
		}
		if info.CongestionControl != "bbr" || !info.BBREnabled {
			t.Fatalf("expected BBR enabled, got %+v", info)
		}
		if info.DefaultQdisc != "fq" || !info.FQEnabled {
			t.Fatalf("expected fq enabled, got %+v", info)
		}
		if info.RmemMax != 16777216 || info.WmemMax != 8388608 {
			t.Fatalf("unexpected rmem/wmem: %+v", info)
		}
		if !info.TLSModuleLoaded || !info.TCPBrutalAvailable {
			t.Fatalf("expected tls and brutal available, got %+v", info)
		}
		if !slices.Equal(info.AvailableCongestion, []string{"reno", "cubic", "bbr", "brutal"}) {
			t.Fatalf("unexpected available congestion: %v", info.AvailableCongestion)
		}
		if len(r.calls) != 0 {
			t.Fatalf("expected zero runner calls when /proc has all data, got %+v", r.calls)
		}
	})

	t.Run("cubic fq_codel empty modinfo does not false positive", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "4.19.0-26-amd64\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "cubic\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/default_qdisc"), "fq_codel\n")
		writeTestFile(t, filepath.Join(root, "proc/modules"), "ip_tables 32768 0 - Live 0x0\n")

		info := InspectKernelNetwork(context.Background(), root, newFakeRunner())
		if info.SupportsKTLS || info.BBREnabled || info.FQEnabled || info.TLSModuleLoaded || info.TCPBrutalAvailable {
			t.Fatalf("expected all flags false, got %+v", info)
		}
	})

	t.Run("sys module tls, modules.builtin, and sysctl fallback", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "lib/modules/6.1.0-18-amd64/modules.builtin"), "kernel/net/tls/tls.ko\n")
		r := newFakeRunner("uname", "sysctl")
		r.handler = func(name string, args []string, _ string) (string, error) {
			switch {
			case name == "uname":
				return "6.1.0-18-amd64\n", nil
			case name == "sysctl" && slices.Equal(args, []string{"-n", "net.ipv4.tcp_congestion_control"}):
				return "bbr\n", nil
			case name == "sysctl" && slices.Equal(args, []string{"-n", "net.core.default_qdisc"}):
				return "fq\n", nil
			case name == "sysctl" && slices.Equal(args, []string{"-n", "net.core.rmem_max"}):
				return "4194304\n", nil
			case name == "sysctl" && slices.Equal(args, []string{"-n", "net.core.wmem_max"}):
				return "2097152\n", nil
			case name == "sysctl" && slices.Equal(args, []string{"-n", "net.ipv4.tcp_available_congestion_control"}):
				return "cubic bbr brutal\n", nil
			default:
				return "", errors.New("unexpected call")
			}
		}

		info := InspectKernelNetwork(context.Background(), root, r)
		if !info.SupportsKTLS || !info.BBREnabled || !info.FQEnabled || !info.TLSModuleLoaded || !info.TCPBrutalAvailable {
			t.Fatalf("unexpected fallback kernel info: %+v", info)
		}
		if info.RmemMax != 4194304 || info.WmemMax != 2097152 {
			t.Fatalf("unexpected fallback buffers: %+v", info)
		}

		// modinfo alone must NOT report TLSModuleLoaded when /proc/modules, /sys/module/tls, and modules.builtin lack tls.
		root2 := t.TempDir()
		r2 := newFakeRunner("uname", "modinfo")
		r2.handler = func(name string, _ []string, _ string) (string, error) {
			if name == "uname" {
				return "6.1.0-18-amd64\n", nil
			}
			return "filename: /lib/modules/6.1.0-18-amd64/kernel/net/tls/tls.ko\n", nil
		}
		info2 := InspectKernelNetwork(context.Background(), root2, r2)
		if info2.TLSModuleLoaded {
			t.Fatalf("modinfo tls must not cause false positive TLSModuleLoaded")
		}
	})
}

func TestProbeICMP(t *testing.T) {
	ctx := context.Background()

	t.Run("linux iputils-ping with mdev and errors", func(t *testing.T) {
		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name != "ping" || !slices.Equal(args, []string{"-4", "-c", "10", "-i", "0.2", "-W", "2", "198.51.100.1"}) {
				t.Fatalf("unexpected ping call: %s %v", name, args)
			}
			return `PING 198.51.100.1 (198.51.100.1) 56(84) bytes of data.
64 bytes from 198.51.100.1: icmp_seq=1 ttl=56 time=162 ms
--- 198.51.100.1 ping statistics ---
10 packets transmitted, 8 received, +2 errors, 20% packet loss, time 1805ms
rtt min/avg/max/mdev = 160.125/175.500/210.250/12.750 ms
`, nil
		}

		res := probeICMPWithOS(ctx, r, "linux", "198.51.100.1", "v4", 0)
		if !res.Available || res.Transmitted != 10 || res.Received != 8 || res.LossPercent != 20 {
			t.Fatalf("unexpected ICMP stats: %+v", res)
		}
		if res.MinMs != 160.125 || res.AvgMs != 175.5 || res.MaxMs != 210.25 || res.JitterMs != 12.75 {
			t.Fatalf("unexpected ICMP RTT: %+v", res)
		}
	})

	t.Run("linux 100 percent packet loss non-zero exit still available", func(t *testing.T) {
		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if !slices.Equal(args, []string{"-6", "-c", "50", "-i", "0.2", "-W", "2", "2001:db8::1"}) {
				t.Fatalf("expected clamped count 50 and -6, got %v", args)
			}
			return `--- 2001:db8::1 ping statistics ---
50 packets transmitted, 0 received, 100% packet loss, time 9800ms
`, errors.New("exit status 1")
		}

		res := probeICMPWithOS(ctx, r, "linux", "2001:db8::1", "v6", 99)
		if !res.Available || res.Transmitted != 50 || res.Received != 0 || res.LossPercent != 100 {
			t.Fatalf("expected available 100%% loss, got %+v", res)
		}
	})

	t.Run("darwin ping stddev and ping6 std-dev", func(t *testing.T) {
		r := newFakeRunner("ping", "ping6")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "ping" {
				if !slices.Equal(args, []string{"-c", "5", "-i", "0.2", "-W", "2000", "198.51.100.2"}) {
					t.Fatalf("unexpected darwin ping args: %v", args)
				}
				return `--- 198.51.100.2 ping statistics ---
5 packets transmitted, 5 packets received, 0.0% packet loss
round-trip min/avg/max/stddev = 10.1/12.2/15.3/1.8 ms
`, nil
			}
			if name == "ping6" {
				if !slices.Equal(args, []string{"-c", "5", "-i", "0.2", "2001:db8::2"}) {
					t.Fatalf("unexpected darwin ping6 args: %v", args)
				}
				return `--- 2001:db8::2 ping6 statistics ---
5 packets transmitted, 4 packets received, 20.0% packet loss
round-trip min/avg/max/std-dev = 20.0/25.0/35.0/5.5 ms
`, nil
			}
			return "", errors.New("unexpected")
		}

		v4 := probeICMPWithOS(ctx, r, "darwin", "198.51.100.2", "v4", 5)
		if !v4.Available || v4.Received != 5 || v4.AvgMs != 12.2 || v4.JitterMs != 1.8 {
			t.Fatalf("unexpected darwin v4 result: %+v", v4)
		}
		v6 := probeICMPWithOS(ctx, r, "darwin", "2001:db8::2", "v6", 5)
		if !v6.Available || v6.Received != 4 || v6.LossPercent != 20 || v6.JitterMs != 5.5 {
			t.Fatalf("unexpected darwin v6 result: %+v", v6)
		}
	})

	t.Run("darwin falls back to ping -6 when ping6 missing", func(t *testing.T) {
		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name != "ping" || !slices.Equal(args, []string{"-6", "-c", "3", "-i", "0.2", "-W", "2", "2001:db8::3"}) {
				t.Fatalf("unexpected fallback call: %s %v", name, args)
			}
			return `3 packets transmitted, 3 received, 0% packet loss
rtt min/avg/max/mdev = 10.0/11.0/12.0/0.8 ms
`, nil
		}
		res := probeICMPWithOS(ctx, r, "darwin", "2001:db8::3", "v6", 3)
		if !res.Available || res.Received != 3 {
			t.Fatalf("expected fallback v6 success, got %+v", res)
		}
	})

	t.Run("computes jitter from packet samples when summary lacks mdev", func(t *testing.T) {
		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			return `64 bytes from 198.51.100.1: seq=0 ttl=64 time=10.0 ms
64 bytes from 198.51.100.1: seq=1 ttl=64 time=16.0 ms
64 bytes from 198.51.100.1: seq=2 ttl=64 time=12.0 ms
3 packets transmitted, 3 packets received, 0% packet loss
round-trip min/avg/max = 10.0/12.66/16.0 ms
`, nil
		}
		res := probeICMPWithOS(ctx, r, "linux", "198.51.100.1", "v4", 3)
		if !res.Available || math.Abs(res.JitterMs-5.0) > 1e-6 {
			t.Fatalf("expected jitter 5.0 from samples, got %+v", res)
		}
	})

	t.Run("graceful degradation on errors and invalid inputs", func(t *testing.T) {
		noBin := probeICMPWithOS(ctx, newFakeRunner(), "linux", "198.51.100.1", "v4", 5)
		if noBin.Available || !strings.Contains(noBin.Error, "not found") {
			t.Fatalf("expected missing binary degradation, got %+v", noBin)
		}

		rPerm := newFakeRunner("ping")
		rPerm.handler = func(string, []string, string) (string, error) {
			return "", errors.New("ping: socket: Operation not permitted")
		}
		perm := probeICMPWithOS(ctx, rPerm, "linux", "198.51.100.1", "v4", 5)
		if perm.Available || !strings.Contains(perm.Error, "permission denied") {
			t.Fatalf("expected permission denied degradation, got %+v", perm)
		}

		rUnreach := newFakeRunner("ping")
		rUnreach.handler = func(string, []string, string) (string, error) {
			return "", errors.New("connect: Network is unreachable")
		}
		unreach := probeICMPWithOS(ctx, rUnreach, "linux", "2001:db8::1", "v6", 5)
		if unreach.Available || !strings.Contains(unreach.Error, "unreachable") {
			t.Fatalf("expected unreachable degradation, got %+v", unreach)
		}

		badFam := ProbeICMP(ctx, newFakeRunner("ping"), "198.51.100.1", "v5", 5)
		if badFam.Available || badFam.Error == "" {
			t.Fatalf("expected invalid family error, got %+v", badFam)
		}

		emptyTarget := ProbeICMP(ctx, newFakeRunner("ping"), "   ", "v4", 5)
		if emptyTarget.Available || emptyTarget.Error == "" {
			t.Fatalf("expected empty target error, got %+v", emptyTarget)
		}

		dashTarget := ProbeICMP(ctx, newFakeRunner("ping"), "-c1", "v4", 5)
		if dashTarget.Available || !strings.Contains(dashTarget.Error, "'-'") {
			t.Fatalf("expected leading dash target rejection, got %+v", dashTarget)
		}
	})

	t.Run("busybox ping retries without -i 0.2", func(t *testing.T) {
		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if slices.Contains(args, "-i") {
				return "BusyBox v1.36.1 multi-call binary.\nping: invalid option -- 'i'\n", errors.New("exit 1")
			}
			return "3 packets transmitted, 3 packets received, 0% packet loss\nround-trip min/avg/max = 10.0/12.0/15.0 ms\n", nil
		}
		res := probeICMPWithOS(ctx, r, "linux", "198.51.100.1", "v4", 3)
		if !res.Available || res.Received != 3 || res.AvgMs != 12.0 {
			t.Fatalf("expected busybox retry to succeed, got %+v", res)
		}
		if len(r.calls) != 2 {
			t.Fatalf("expected 2 ping calls (initial + retry), got %d", len(r.calls))
		}
	})

	t.Run("100 percent IPv6 TCP loss triggers unstable warning", func(t *testing.T) {
		report := DoctorReport{
			IPv6: &StackProbeSummary{
				Target: "2001:db8::1",
				TCP: TCPProbeResult{
					Addr:        "[2001:db8::1]:443",
					Family:      "v6",
					Available:   false,
					Attempts:    5,
					Failed:      5,
					LossPercent: 100,
				},
			},
		}
		advices := buildDoctorAdvices(report)
		found := false
		for _, a := range advices {
			if a.Code == "ipv6_unstable_avoid_single_urltest" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected ipv6_unstable_avoid_single_urltest warning for 100%% TCP loss, got %+v", advices)
		}
	})
}

func TestProbeTCPConnect(t *testing.T) {
	t.Run("real local net.Listen", func(t *testing.T) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		var accepted atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range 5 {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				accepted.Add(1)
				_ = c.Close()
			}
		}()

		res := ProbeTCPConnect(context.Background(), ln.Addr().String(), "v4", 5, 2*time.Second)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = ln.Close()
			<-done
		}
		if !res.Available || res.Attempts != 5 || res.Succeeded != 5 || res.Failed != 0 || res.LossPercent != 0 {
			t.Fatalf("unexpected real TCP probe result: %+v", res)
		}
		if res.MinMs < 0 || res.P90Ms < res.MinMs || res.MaxMs < res.P90Ms {
			t.Fatalf("invalid RTT ordering: %+v", res)
		}
		if accepted.Load() != 5 {
			t.Fatalf("expected 5 accepted connections, got %d", accepted.Load())
		}
	})

	t.Run("exact P90 and SYN retransmission boundary >= 1000ms", func(t *testing.T) {
		durations := []time.Duration{
			100 * time.Millisecond,
			110 * time.Millisecond,
			120 * time.Millisecond,
			130 * time.Millisecond,
			140 * time.Millisecond,
			150 * time.Millisecond,
			160 * time.Millisecond,
			999 * time.Millisecond,  // 边界：不应计为疑似 SYN 重传
			1000 * time.Millisecond, // 边界：应计为疑似 SYN 重传
			1150 * time.Millisecond, // 典型 1.15s SYN 重传陷阱
		}
		base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
		cur := base
		idx := 0
		toggle := false
		nowFn := func() time.Time {
			if !toggle {
				toggle = true
				return cur
			}
			toggle = false
			cur = cur.Add(durations[idx])
			idx++
			return cur
		}
		dialFn := func(_ context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp6" || addr != "[2001:db8::1]:443" {
				t.Fatalf("unexpected dial args: %s %s", network, addr)
			}
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}

		res := probeTCPConnectWithDialer(context.Background(), dialFn, nowFn, "[2001:db8::1]:443", "v6", 10, 3*time.Second)
		if !res.Available || res.Attempts != 10 || res.Succeeded != 10 || res.Failed != 0 {
			t.Fatalf("unexpected counts: %+v", res)
		}
		if res.SuspectedSYNRetrans != 2 {
			t.Fatalf("SuspectedSYNRetrans = %d, want 2 (1000ms and 1150ms only)", res.SuspectedSYNRetrans)
		}
		if res.MinMs != 100 || res.MaxMs != 1150 || res.P90Ms != 1000 {
			t.Fatalf("unexpected percentiles: %+v", res)
		}
		wantAvg := (100 + 110 + 120 + 130 + 140 + 150 + 160 + 999 + 1000 + 1150) / 10.0
		if math.Abs(res.AvgMs-wantAvg) > 1e-6 {
			t.Fatalf("AvgMs = %v, want %v", res.AvgMs, wantAvg)
		}
	})

	t.Run("partial and total failures", func(t *testing.T) {
		var calls int
		dialFn := func(_ context.Context, _, _ string) (net.Conn, error) {
			calls++
			if calls%2 == 0 {
				return nil, errors.New("connection timeout")
			}
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}
		partial := probeTCPConnectWithDialer(context.Background(), dialFn, time.Now, "198.51.100.1:443", "v4", 4, time.Second)
		if !partial.Available || partial.Succeeded != 2 || partial.Failed != 2 || partial.LossPercent != 50 {
			t.Fatalf("unexpected partial result: %+v", partial)
		}

		allFailDial := func(_ context.Context, _, _ string) (net.Conn, error) {
			return nil, errors.New("i/o timeout")
		}
		total := probeTCPConnectWithDialer(context.Background(), allFailDial, time.Now, "198.51.100.1:443", "v4", 3, time.Second)
		if total.Available || total.Attempts != 3 || total.Succeeded != 0 || total.Failed != 3 || total.LossPercent != 100 {
			t.Fatalf("unexpected total failure result: %+v", total)
		}
		if !strings.Contains(total.Error, "i/o timeout") {
			t.Fatalf("expected error message on total failure, got %q", total.Error)
		}
	})
}

func TestRunNetworkDoctorAndAdvices(t *testing.T) {
	ctx := context.Background()

	t.Run("poor dual-stack triggers all four empirical advices", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "proc/sys/kernel/osrelease"), "6.1.0\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "cubic\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/default_qdisc"), "fq_codel\n")
		writeTestFile(t, filepath.Join(root, "proc/modules"), "tls 118784 0 - Live 0x0\n")

		r := newFakeRunner("ping")
		r.handler = func(name string, args []string, _ string) (string, error) {
			if name == "ping6" || slices.Contains(args, "-6") {
				return `10 packets transmitted, 8 received, 20% packet loss
rtt min/avg/max/mdev = 140.0/155.0/190.0/12.0 ms
`, nil
			}
			return `10 packets transmitted, 9 received, 10% packet loss
rtt min/avg/max/mdev = 220.0/245.0/280.0/15.0 ms
`, nil
		}

		dialFn := func(_ context.Context, _, _ string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}

		report := RunNetworkDoctor(ctx, DoctorOptions{
			RootDir:     root,
			Runner:      r,
			DialContext: dialFn,
			Peer:        "vps.example.com",
			Count:       10,
		})

		if report.PeerPort != 443 {
			t.Fatalf("expected default PeerPort 443, got %d", report.PeerPort)
		}
		if report.IPv4 == nil || report.IPv6 == nil {
			t.Fatalf("expected both v4 and v6 summaries for hostname peer, got %+v", report)
		}

		assertHasAdvice(t, report.Advices, "warn", "ipv6_unstable_avoid_single_urltest", "output_ip_mode")
		assertHasAdvice(t, report.Advices, "recommend", "ipv4_high_rtt_loss_use_cdn", "cdn_addresses")
		assertHasAdvice(t, report.Advices, "recommend", "enable_bbr_fq", "BBR")
		assertHasAdvice(t, report.Advices, "info", "no_tcp_brutal_prefer_hy2", "Hysteria-2")
	})

	t.Run("ipv6 lower avg but higher tcp p90 warns against single urltest", func(t *testing.T) {
		report := DoctorReport{
			Kernel: KernelNetworkInfo{
				BBREnabled:         true,
				FQEnabled:          true,
				TCPBrutalAvailable: true,
			},
			IPv4: &StackProbeSummary{
				Target: "198.51.100.1",
				ICMP:   ICMPProbeResult{Available: true, Transmitted: 10, Received: 10, LossPercent: 0, AvgMs: 210},
				TCP:    TCPProbeResult{Available: true, Attempts: 10, Succeeded: 10, AvgMs: 210, P90Ms: 230},
			},
			IPv6: &StackProbeSummary{
				Target: "2001:db8::1",
				ICMP:   ICMPProbeResult{Available: true, Transmitted: 10, Received: 10, LossPercent: 0, AvgMs: 160},
				TCP:    TCPProbeResult{Available: true, Attempts: 10, Succeeded: 10, AvgMs: 185, P90Ms: 1150, SuspectedSYNRetrans: 2},
			},
		}
		advices := buildDoctorAdvices(report)
		assertHasAdvice(t, advices, "warn", "ipv6_unstable_avoid_single_urltest", "urltest")
		if hasAdviceCode(advices, "ipv4_high_rtt_loss_use_cdn") {
			t.Fatalf("did not expect CDN advice when IPv4 has 0%% loss: %+v", advices)
		}
		if hasAdviceCode(advices, "enable_bbr_fq") || hasAdviceCode(advices, "no_tcp_brutal_prefer_hy2") {
			t.Fatalf("did not expect kernel advices when BBR+fq+brutal enabled: %+v", advices)
		}
	})

	t.Run("healthy dual-stack with bbr fq brutal emits zero advices", func(t *testing.T) {
		report := DoctorReport{
			Kernel: KernelNetworkInfo{
				BBREnabled:         true,
				FQEnabled:          true,
				TCPBrutalAvailable: true,
			},
			IPv4: &StackProbeSummary{
				Target: "198.51.100.1",
				ICMP:   ICMPProbeResult{Available: true, Transmitted: 10, Received: 10, LossPercent: 0, AvgMs: 60},
				TCP:    TCPProbeResult{Available: true, Attempts: 10, Succeeded: 10, AvgMs: 65, P90Ms: 75},
			},
			IPv6: &StackProbeSummary{
				Target: "2001:db8::1",
				ICMP:   ICMPProbeResult{Available: true, Transmitted: 10, Received: 10, LossPercent: 0, AvgMs: 62},
				TCP:    TCPProbeResult{Available: true, Attempts: 10, Succeeded: 10, AvgMs: 68, P90Ms: 80},
			},
		}
		advices := buildDoctorAdvices(report)
		if len(advices) != 0 {
			t.Fatalf("expected 0 advices on healthy link, got %+v", advices)
		}
	})

	t.Run("single-stack ip literals and graceful icmp failure", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "proc/sys/net/ipv4/tcp_congestion_control"), "bbr\n")
		writeTestFile(t, filepath.Join(root, "proc/sys/net/core/default_qdisc"), "fq\n")
		writeTestFile(t, filepath.Join(root, "proc/modules"), "tcp_brutal 20480 0 - Live 0x0\n")

		dialFn := func(_ context.Context, _, _ string) (net.Conn, error) {
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}

		v4Only := RunNetworkDoctor(ctx, DoctorOptions{
			RootDir:     root,
			Runner:      newFakeRunner(), // 无 ping，验证降级不阻断 TCP
			DialContext: dialFn,
			Peer:        "203.0.113.10",
			Count:       3,
		})
		if v4Only.IPv4 == nil || v4Only.IPv6 != nil {
			t.Fatalf("expected only IPv4 probe for IPv4 literal, got v4=%v v6=%v", v4Only.IPv4, v4Only.IPv6)
		}
		if v4Only.IPv4.ICMP.Available {
			t.Fatalf("expected ICMP unavailable without ping binary")
		}
		if !v4Only.IPv4.TCP.Available || v4Only.IPv4.TCP.Succeeded != 3 {
			t.Fatalf("expected TCP probe to succeed despite ICMP failure: %+v", v4Only.IPv4.TCP)
		}

		v6Only := RunNetworkDoctor(ctx, DoctorOptions{
			RootDir:     root,
			Runner:      newFakeRunner(),
			DialContext: dialFn,
			Peer:        "2001:db8::9",
			Count:       2,
		})
		if v6Only.IPv6 == nil || v6Only.IPv4 != nil {
			t.Fatalf("expected only IPv6 probe for IPv6 literal, got v4=%v v6=%v", v6Only.IPv4, v6Only.IPv6)
		}
	})
}

func assertHasAdvice(t *testing.T, advices []DoctorAdvice, level, code, substr string) {
	t.Helper()
	for _, a := range advices {
		if a.Level == level && a.Code == code {
			if substr != "" && !strings.Contains(a.Message, substr) {
				t.Fatalf("advice %s message missing %q: %s", code, substr, a.Message)
			}
			return
		}
	}
	t.Fatalf("missing advice level=%q code=%q in %+v", level, code, advices)
}

func hasAdviceCode(advices []DoctorAdvice, code string) bool {
	for _, a := range advices {
		if a.Code == code {
			return true
		}
	}
	return false
}
