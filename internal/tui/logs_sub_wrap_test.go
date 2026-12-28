package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/awsl1414/sing-box-aio/internal/render"
)

func TestWrapTextVisualWordBoundariesAndKinsoku(t *testing.T) {
	t.Run("technical_words_not_split", func(t *testing.T) {
		input := "兼容提示：当前已支持 NaiveProxy 与 HTTPUpgrade 以及 VLESS-Reality 协议。"
		got := wrapTextVisual(input, 22)
		lines := strings.Split(got, "\n")
		for _, word := range []string{"NaiveProxy", "HTTPUpgrade", "VLESS-Reality"} {
			if !strings.Contains(got, word) {
				t.Fatalf("word %q was broken across lines at width 22:\n%s", word, got)
			}
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > 22 {
				t.Fatalf("line %d width %d > 22: %q", i, w, l)
			}
		}
	})

	t.Run("chinese_kinsoku_no_orphan_punctuation", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			width int
		}{
			{"period", "请先在管理面板中选择要启用的协议选项。", 12},
			{"comma", "支持多协议部署，含自动续期证书与智能分流。", 14},
			{"colon_and_bang", "注意：当前配置尚未生效！请执行重载操作。", 16},
			{"closing_brackets", "请确认（仅限高级用户使用）。", 14},
			{"quote_and_angle", "详见《部署说明》与「快速开始」”！", 14},
		}
		forbidden := "。，、；：！？）】》」”"
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := wrapTextVisual(tc.input, tc.width)
				lines := strings.Split(got, "\n")
				for i, l := range lines {
					if w := lipgloss.Width(l); w > tc.width {
						t.Fatalf("line %d width %d > %d: %q", i, w, tc.width, l)
					}
					if i > 0 && l != "" {
						first, _ := utf8.DecodeRuneInString(l)
						if strings.ContainsRune(forbidden, first) {
							t.Fatalf("orphan kinsoku punctuation %q at start of line %d:\n%s", string(first), i, got)
						}
					}
				}
			})
		}
	})

	t.Run("url_and_long_base64_and_ansi", func(t *testing.T) {
		rawURL := "https://oracle-a1.llz.asia:45935/sub/0123456789abcdef0123456789abcdef?format=yaml&flag=1#oracle-a1-v4"
		wrappedURL := wrapTextVisual(rawURL, 38)
		lines := strings.Split(wrappedURL, "\n")
		if strings.Join(lines, "") != rawURL {
			t.Fatalf("URL wrapping lost or altered characters:\ngot:  %q\nwant: %q", strings.Join(lines, ""), rawURL)
		}
		if !strings.Contains(wrappedURL, "oracle-a1-v4") {
			t.Fatalf("URL fragment should stay intact:\n%s", wrappedURL)
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > 38 {
				t.Fatalf("URL line %d width %d > 38: %q", i, w, l)
			}
		}

		b64 := strings.Repeat("QWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXowMTIzNDU2Nzg5", 2)
		wrappedB64 := wrapTextVisual(b64, 28)
		b64Lines := strings.Split(wrappedB64, "\n")
		if strings.Join(b64Lines, "") != b64 {
			t.Fatalf("base64 wrapping lost characters")
		}
		for i, l := range b64Lines {
			if w := lipgloss.Width(l); w > 28 {
				t.Fatalf("base64 line %d width %d > 28: %q", i, w, l)
			}
		}

		ansiIn := "\x1b[36mNaiveProxy\x1b[0m 与 \x1b[33mHTTPUpgrade\x1b[0m 已就绪。"
		wrappedANSI := wrapTextVisual(ansiIn, 18)
		if !strings.Contains(stripDesignANSI(wrappedANSI), "NaiveProxy") || !strings.Contains(stripDesignANSI(wrappedANSI), "HTTPUpgrade") {
			t.Fatalf("ANSI wrapped text broke words:\n%q", stripDesignANSI(wrappedANSI))
		}
		for i, l := range strings.Split(wrappedANSI, "\n") {
			if w := lipgloss.Width(l); w > 18 {
				t.Fatalf("ANSI line %d width %d > 18: %q", i, w, stripDesignANSI(l))
			}
		}
	})
}

func TestFormatLogContentAndToggle(t *testing.T) {
	rawLog := strings.Join([]string{
		"Dec 26 16:46:07 oracle-a1 sing-box[1075575]: +0000 2026-12-26 16:46:07 INFO [3905346438 152ms] dns: lookup succeed for api.streams-apple.com",
		"2026-12-26T16:46:08+00:00 oracle-a1 sing-box[1075575]: +0000 2026-12-26 16:46:08 ERROR outbound/direct: connection refused to example-backend.internal:443",
		"Dec 26 16:46:09 oracle-a1 systemd[1]: Reloaded sing-box.service.",
		"+0000 2026-12-26 16:46:10 WARN router: rule match timeout on target.example.org",
	}, "\n")

	compact := formatLogContent(rawLog, true, 0)
	for _, want := range []string{
		"[16:46:07] INFO [3905346438 152ms] dns: lookup succeed for api.streams-apple.com",
		"[16:46:08] ERROR outbound/direct: connection refused to example-backend.internal:443",
		"[16:46:09] systemd: Reloaded sing-box.service.",
		"[16:46:10] WARN router: rule match timeout on target.example.org",
	} {
		if !strings.Contains(compact, want) {
			t.Fatalf("compact log missing %q:\n%s", want, compact)
		}
	}
	if strings.Contains(compact, "oracle-a1 sing-box[") || strings.Contains(compact, "+0000 2026-12-26") {
		t.Fatalf("compact log should strip redundant dual timestamps:\n%s", compact)
	}

	if gotRaw := formatLogContent(rawLog, false, 40); gotRaw != rawLog {
		t.Fatalf("raw mode should preserve log verbatim")
	}

	statePath, svc, _, _ := newTestFixture(t, true)
	for _, sz := range []struct{ w, h int }{{80, 24}, {160, 45}} {
		m := NewModel(Options{StatePath: statePath, Service: svc})
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = loadSnapshot(t, m)
		m.activeTab = viewCore
		m.coreSub = coreSubLogs
		m, _ = updateWithCmd(m, logsLoadedMsg{content: rawLog})

		rendered := stripDesignANSI(m.View().Content)
		if !strings.Contains(rendered, "精简折行") {
			t.Fatalf("logs @ %dx%d should show compact wrap title:\n%s", sz.w, sz.h, rendered)
		}
		if !strings.Contains(m.logViewport.View(), "api.streams-apple.com") {
			t.Fatalf("logs @ %dx%d should display full domain tail without truncation:\n%s", sz.w, sz.h, m.logViewport.View())
		}
		if !strings.Contains(m.logViewport.View(), "target.example.org") {
			t.Fatalf("logs @ %dx%d should display warn tail without truncation:\n%s", sz.w, sz.h, m.logViewport.View())
		}

		// 按 w 切换为原始单行，再按 w 切回精简折行。
		m, _ = updateWithCmd(m, keyMsg("w"))
		if !m.logRawMode {
			t.Fatalf("logs @ %dx%d pressing w should enable raw mode", sz.w, sz.h)
		}
		renderedRaw := stripDesignANSI(m.View().Content)
		if !strings.Contains(renderedRaw, "原始单行") {
			t.Fatalf("logs @ %dx%d should show raw mode title after pressing w:\n%s", sz.w, sz.h, renderedRaw)
		}
		if !strings.Contains(m.logViewport.View(), "Dec 26 16:46:07 oracle-a1") {
			t.Fatalf("logs @ %dx%d raw mode should show original journalctl prefix", sz.w, sz.h)
		}

		m, _ = updateWithCmd(m, keyMsg("w"))
		if m.logRawMode {
			t.Fatalf("logs @ %dx%d pressing w again should return to compact wrap mode", sz.w, sz.h)
		}
	}
}

func TestSubscriptionPreviewWrapEmojiAndRawCopy(t *testing.T) {
	// 1) Mihomo YAML Unicode Emoji 预览安全还原（保留 \\ 转义与 ASCII）。
	yamlSample := "nameserver:\n  - \"https://1.1.1.1/dns-query#\\U0001F680 节点选择\"\n  - \"ai:\\U0001F916 AI \\u2600\"\n  - \"direct:\\U0001F3AF 国内直连\"\n  - \"literal:\\\\U0001F680\""
	gotYAML := formatSubPreview(yamlSample, subFmtMihomo, true, 60)
	for _, want := range []string{"🚀 节点选择", "🤖 AI ☀", "🎯 国内直连", `\\U0001F680`} {
		if !strings.Contains(gotYAML, want) {
			t.Fatalf("Mihomo YAML preview missing %q:\n%s", want, gotYAML)
		}
	}

	// 2) 分享 URI 默认软折行，完整展示 -v4/-v6 后缀，且按 w 切换单行、按 c 复制原始未折行内容。
	uris := strings.Join([]string{
		"naive+https://user123456:pass123456@oracle-a1.example.com:443?padding=true#oracle-a1-naive-v4",
		"naive+https://user123456:pass123456@oracle-a1.example.com:443?padding=true#oracle-a1-naive-v6",
	}, "\n")
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 28})
	m = loadSnapshot(t, m)
	m.activeTab = viewSubscription
	m.subFmt = subFmtURI
	m.subPreview = uris
	m.syncViewports()
	m.applySubViewportContent()

	vpText := m.subViewport.View()
	if !strings.Contains(vpText, "oracle-a1-naive-v4") || !strings.Contains(vpText, "oracle-a1-naive-v6") {
		t.Fatalf("wrapped URI preview should keep both -v4 and -v6 suffixes visible:\n%s", vpText)
	}
	if !strings.Contains(stripDesignANSI(m.View().Content), "软折行") {
		t.Fatalf("URI preview title should indicate soft-wrap mode")
	}

	// 按 w 切换原始单行后，m.subPreview 始终保持原始文本不变。
	m, _ = updateWithCmd(m, keyMsg("w"))
	if !m.subRawMode {
		t.Fatal("expected subRawMode=true after pressing w on URI view")
	}
	if m.subPreview != uris {
		t.Fatal("toggling wrap must never mutate raw m.subPreview")
	}
	// 复制命令仍然针对未折行原始 uris。
	if m.copySubscriptionFromSubView() == nil {
		t.Fatal("expected copy cmd to be returned for URI preview")
	}
	if strings.Contains(m.subPreview, "\n\n") || len(strings.Split(m.subPreview, "\n")) != 2 {
		t.Fatalf("raw copy payload should stay 2 unwrapped lines, got %q", m.subPreview)
	}
}

func TestSubscriptionQRDedupeAndFullscreenModal(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)

	// 1) 宽屏下左栏常驻居中二维码且右侧仅保留 4 个订阅文本格式（不再有重复的终端 QR 子页）。
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m = loadSnapshot(t, m)
	m.activeTab = viewSubscription
	m.subFmt = subFmtMihomo
	m.refreshSubPreview()

	subURL := m.subEndpointURL()
	qrRaw, err := render.RenderQRCodeWithVersion(subURL, m.subQRMinVersion())
	if err != nil {
		t.Fatalf("RenderQRCodeWithVersion failed: %v", err)
	}
	qrFirstLine := strings.Split(strings.TrimRight(qrRaw, "\n"), "\n")[0]
	cleanWide := stripDesignANSI(m.View().Content)
	if count := strings.Count(cleanWide, qrFirstLine); count != 1 {
		t.Fatalf("wide subscription view should render embedded QR exactly once, got %d:\n%s", count, cleanWide)
	}
	if strings.Contains(cleanWide, "终端 QR 二维码") {
		t.Fatalf("redundant right-pane QR sub-tab should be removed:\n%s", cleanWide)
	}

	// 2) 按 z 打开全屏居中二维码弹窗，按 Esc 关闭并保留原状态。
	m, _ = updateWithCmd(m, keyMsg("z"))
	if !m.subQRModal {
		t.Fatal("pressing z on subscription view should open fullscreen QR modal")
	}
	modalWideRaw := m.View().Content
	assertNoHitMarkerResidue(t, "qr-modal-wide", modalWideRaw)
	modalWide := stripDesignANSI(modalWideRaw)
	if !strings.Contains(modalWide, qrFirstLine) {
		t.Fatalf("fullscreen QR modal should render QR matrix:\n%s", modalWide)
	}
	m, _ = updateWithCmd(m, keyMsg("esc"))
	if m.subQRModal {
		t.Fatal("pressing Esc should close fullscreen QR modal")
	}
	if m.activeTab != viewSubscription || m.subFmt != subFmtMihomo {
		t.Fatalf("closing QR modal should preserve tab/format state, got tab=%d fmt=%d", m.activeTab, m.subFmt)
	}

	// 3) 窄屏 80x24 下按 z 打开全屏二维码弹窗，完整呈现 QR 且行数不越界。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m, _ = updateWithCmd(m, keyMsg("z"))
	if !m.subQRModal {
		t.Fatal("pressing z should open fullscreen QR modal at 80x24")
	}
	modalNarrowRaw := m.View().Content
	assertNoHitMarkerResidue(t, "qr-modal-80x24", modalNarrowRaw)
	modalNarrow := stripDesignANSI(modalNarrowRaw)
	narrowLines := strings.Split(modalNarrow, "\n")
	if len(narrowLines) != 24 {
		t.Fatalf("80x24 QR modal lines = %d, want 24", len(narrowLines))
	}
	for _, ql := range strings.Split(strings.TrimRight(qrRaw, "\n"), "\n") {
		if !strings.Contains(modalNarrow, ql) {
			t.Fatalf("80x24 fullscreen QR modal truncated QR row %q:\n%s", ql, modalNarrow)
		}
	}
	m, _ = updateWithCmd(m, keyMsg("z"))
	if m.subQRModal {
		t.Fatal("pressing z again should close fullscreen QR modal")
	}

	// 4) 极矮终端 80x16 下弹出友好尺寸提示与复制按钮。
	m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: 80, Height: 16})
	m, _ = updateWithCmd(m, keyMsg("z"))
	tinyClean := stripDesignANSI(m.View().Content)
	if !strings.Contains(tinyClean, "空间不足") && !strings.Contains(tinyClean, qrFirstLine) {
		t.Fatalf("tiny 80x16 QR modal should either show full QR or recommend min size:\n%s", tinyClean)
	}
}

func TestProtocolReadinessDetailWrapped(t *testing.T) {
	statePath, svc, _, _ := newTestFixture(t, true)
	m := NewModel(Options{StatePath: statePath, Service: svc})
	m = loadSnapshot(t, m)

	vmessIdx := -1
	for i, p := range m.protocols {
		if p.Name == "vmess_ws" {
			vmessIdx = i
			break
		}
	}
	if vmessIdx < 0 {
		t.Fatal("fixture missing vmess_ws protocol")
	}
	m.protoCursor = vmessIdx

	longDetail := "严禁裸开未加密直连节点：请配置 CDN 域名、反向代理或绑定有效 TLS 证书后再启用该协议。"
	m.protocols[vmessIdx].Ready = false
	if len(m.protocols[vmessIdx].Checks) == 0 {
		t.Fatal("vmess_ws fixture missing readiness checks")
	}
	m.protocols[vmessIdx].Checks[0].Satisfied = false
	m.protocols[vmessIdx].Checks[0].Detail = longDetail

	for _, sz := range []struct{ w, h int }{{160, 45}, {80, 24}} {
		m, _ = updateWithCmd(m, tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		rendered := stripDesignANSI(m.renderProtocols(sz.w))
		if strings.Contains(rendered, "请配置 CDN 域名…") {
			t.Fatalf("vmess_ws @ %dx%d should not truncate readiness detail:\n%s", sz.w, sz.h, rendered)
		}
		var joined strings.Builder
		for _, line := range strings.Split(rendered, "\n") {
			line = strings.TrimSpace(strings.Trim(line, "│"))
			joined.WriteString(line)
		}
		if !strings.Contains(joined.String(), "请配置CDN域名") && !strings.Contains(joined.String(), "请配置 CDN 域名") {
			t.Fatalf("vmess_ws @ %dx%d should contain full CDN prompt:\n%s", sz.w, sz.h, rendered)
		}
		if !strings.Contains(joined.String(), "后再启用该协议。") {
			t.Fatalf("vmess_ws @ %dx%d should wrap and show complete readiness detail:\n%s", sz.w, sz.h, rendered)
		}
	}
}
