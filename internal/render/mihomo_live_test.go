package render

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func resolveLiveMihomoBinary(t *testing.T) string {
	t.Helper()
	if envBin := strings.TrimSpace(os.Getenv("MIHOMO_BIN")); envBin != "" {
		info, err := os.Stat(envBin)
		if err != nil {
			t.Fatalf("MIHOMO_BIN=%q is not accessible: %v", envBin, err)
		}
		if info.IsDir() {
			t.Fatalf("MIHOMO_BIN=%q is a directory, expected executable file", envBin)
		}
		if info.Mode()&0o111 == 0 {
			t.Fatalf("MIHOMO_BIN=%q is not executable (mode %v)", envBin, info.Mode())
		}
		out, err := exec.Command(envBin, "-v").CombinedOutput()
		if err != nil {
			t.Fatalf("MIHOMO_BIN=%q failed to run '-v': %v\n%s", envBin, err, string(out))
		}
		return envBin
	}

	bin, err := exec.LookPath("mihomo")
	if err != nil {
		t.Skip("MIHOMO_BIN not set and mihomo not found in PATH")
	}
	return bin
}

func runLiveMihomoTest(t *testing.T, bin, name string, raw []byte) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatalf("write %s config: %v", name, err)
	}
	out, err := exec.Command(bin, "-d", dir, "-f", cfgPath, "-t").CombinedOutput()
	combined := string(out)
	if err != nil {
		t.Fatalf("mihomo -t failed for %s: %v\noutput:\n%s\nconfig:\n%s", name, err, combined, string(raw))
	}
	lower := strings.ToLower(combined)
	if strings.Contains(lower, "deprecated") ||
		strings.Contains(lower, "level=fatal") ||
		strings.Contains(lower, "level=error") {
		t.Fatalf("mihomo -t output for %s contains forbidden warning/error:\n%s\nconfig:\n%s", name, combined, string(raw))
	}
}

func TestLiveMihomoCheck(t *testing.T) {
	bin := resolveLiveMihomoBinary(t)

	for _, tc := range []struct {
		name       string
		naiveQUIC  bool
		clientIPv6 bool
	}{
		{name: "full_protocols_naive_quic_ipv6_on", naiveQUIC: true, clientIPv6: true},
		{name: "full_protocols_naive_https_ipv6_off", naiveQUIC: false, clientIPv6: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := makeFullClientTestState(t)
			// Mihomo 跳过 gecko 混淆，此处显式清零以便同场校验全协议集合。
			st.Protocols.Hysteria2.Obfs.Type = ""
			st.Protocols.Naive.Enabled = true
			st.Protocols.Naive.QUIC = tc.naiveQUIC
			st.Protocols.Naive.CertRef = "acme-main"

			v6 := tc.clientIPv6
			raw, err := RenderClientMihomo(st, ClientRenderOptions{ClientIPv6: &v6})
			if err != nil {
				t.Fatalf("RenderClientMihomo (%s): %v", tc.name, err)
			}
			runLiveMihomoTest(t, bin, tc.name, raw)
		})
	}
}
