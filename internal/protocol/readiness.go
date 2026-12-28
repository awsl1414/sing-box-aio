package protocol

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/state"
)

type ReadinessStatus string

const (
	// ReadinessReady 表示前置条件已全部满足，可直接启用。
	ReadinessReady ReadinessStatus = "ready"
	// ReadinessNeedsConfig 表示缺少必要前置配置或证书不合规，需先配置后再启用。
	ReadinessNeedsConfig ReadinessStatus = "needs_config"
)

type ReadinessCheck struct {
	Label     string `json:"label"`
	Satisfied bool   `json:"satisfied"`
	Detail    string `json:"detail,omitempty"`
}

// ReadinessReport 聚合单个协议的就绪度、兼容性说明与可复制 CLI 引导命令。
type ReadinessReport struct {
	Protocol        string           `json:"protocol"`
	DisplayName     string           `json:"display_name"`
	Status          ReadinessStatus  `json:"status"`
	Ready           bool             `json:"ready"`
	NeedsConfig     bool             `json:"needs_config"`      // 该协议本身属于需显式配置后启用的扩展协议
	NeedsDomainCert bool             `json:"needs_domain_cert"` // 是否强依赖真实域名证书（非自签）
	ClientSupport   []string         `json:"client_support"`
	CompatNote      string           `json:"compat_note,omitempty"`
	Checks          []ReadinessCheck `json:"checks"`
	MissingItems    []string         `json:"missing_items,omitempty"`
	CLIGuide        string           `json:"cli_guide,omitempty"`
}

func (r *ReadinessReport) addCheck(label string, satisfied bool, detail string) {
	r.Checks = append(r.Checks, ReadinessCheck{
		Label:     label,
		Satisfied: satisfied,
		Detail:    detail,
	})
	if !satisfied {
		msg := label
		if strings.TrimSpace(detail) != "" {
			msg = label + "：" + strings.TrimSpace(detail)
		}
		r.MissingItems = append(r.MissingItems, msg)
	}
}

func (r *ReadinessReport) finalize() ReadinessReport {
	r.Ready = len(r.MissingItems) == 0
	if r.Ready {
		r.Status = ReadinessReady
	} else {
		r.Status = ReadinessNeedsConfig
	}
	return *r
}

// DomainCertTags 返回当前状态中所有已配置的真实域名证书标签（Providers 与 Managed）。
func DomainCertTags(st *state.State) []string {
	if st == nil {
		return nil
	}
	out := make([]string, 0, len(st.Certificates.Providers)+len(st.Certificates.Managed))
	for _, p := range st.Certificates.Providers {
		if tag := strings.TrimSpace(p.Tag); tag != "" {
			out = append(out, tag)
		}
	}
	for _, m := range st.Certificates.Managed {
		if tag := strings.TrimSpace(m.Tag); tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

var defaultRegistry = NewRegistry()

// CheckReadiness 作为单一事实源校验指定协议的启用前置边界与客户端兼容性。
func CheckReadiness(st *state.State, name string) ReadinessReport {
	proto := strings.TrimSpace(strings.ToLower(name))
	report := ReadinessReport{
		Protocol: proto,
		Status:   ReadinessNeedsConfig,
	}
	if d, ok := defaultRegistry.Get(proto); ok {
		report.DisplayName = d.DisplayName
	} else {
		report.DisplayName = name
		report.addCheck("协议注册", false, fmt.Sprintf("未知协议 %q", name))
		return report.finalize()
	}
	if st == nil {
		report.addCheck("系统状态", false, "未加载 state.json")
		return report.finalize()
	}

	switch proto {
	case "vless_reality":
		cfg := st.Protocols.VLESSReality
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket", "v2rayN"}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("用户 UUID", strings.TrimSpace(cfg.UUID) != "", "UUID 不能为空")
		report.addCheck("伪装域名 (SNI)", strings.TrimSpace(cfg.SNI) != "", "SNI 不能为空")
		keysOK := strings.TrimSpace(cfg.PrivateKey) != "" && strings.TrimSpace(cfg.PublicKey) != ""
		report.addCheck("Reality 密钥对", keysOK, "私钥与公钥不能为空")
		return report.finalize()

	case "hysteria2":
		cfg := st.Protocols.Hysteria2
		if cfg.Obfs.Type == "gecko" {
			report.ClientSupport = []string{"sing-box 1.14+"}
			report.CompatNote = "当前启用 gecko 混淆，仅 sing-box 1.14+ 支持；Clash/Mihomo 订阅会自动跳过该节点"
		} else {
			report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket", "v2rayN"}
		}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("认证密码", strings.TrimSpace(cfg.Password) != "", "密码不能为空")
		obfsOK, obfsDetail := checkHy2Obfs(cfg.Obfs)
		report.addCheck("混淆配置", obfsOK, obfsDetail)
		bwOK, bwDetail := checkHy2BandwidthAndBBR(cfg)
		report.addCheck("带宽与 BBR 配置", bwOK, bwDetail)
		certRef := strings.TrimSpace(cfg.CertRef)
		if certRef == "" {
			certRef = "self_signed"
		}
		ok, detail := checkCertForProtocol(st, certRef, true, true)
		report.addCheck("TLS 证书与算法", ok, detail)
		report.CLIGuide = "sudo sbaio proto set hysteria2 --cert-ref self_signed --obfs-type '' --enable"
		return report.finalize()

	case "anytls":
		cfg := st.Protocols.AnyTLS
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket"}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("认证密码", strings.TrimSpace(cfg.Password) != "", "密码不能为空")
		certRef := strings.TrimSpace(cfg.CertRef)
		if certRef == "" {
			certRef = "self_signed"
		}
		ok, detail := checkCertForProtocol(st, certRef, true, true)
		report.addCheck("TLS 证书与算法", ok, detail)
		return report.finalize()

	case "tuic_v5":
		cfg := st.Protocols.TUICv5
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket", "v2rayN"}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		extraOK := true
		for _, ep := range cfg.ExtraPorts {
			if !validPort(ep) {
				extraOK = false
				break
			}
		}
		if !extraOK {
			report.addCheck("额外复用端口", false, "extra_ports 中存在非法端口号")
		}
		credOK := strings.TrimSpace(cfg.UUID) != "" && strings.TrimSpace(cfg.Password) != ""
		report.addCheck("认证凭据", credOK, "UUID 与密码不能为空")
		certRef := strings.TrimSpace(cfg.CertRef)
		if certRef == "" {
			certRef = "self_signed"
		}
		ok, detail := checkCertForProtocol(st, certRef, true, true)
		report.addCheck("TLS 证书与算法", ok, detail)
		return report.finalize()

	case "shadowtls_ss2022":
		cfg := st.Protocols.ShadowTLSSS2022
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket"}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("伪装域名 (SNI)", strings.TrimSpace(cfg.SNI) != "", "SNI 不能为空")
		report.addCheck("ShadowTLS 密码", strings.TrimSpace(cfg.STLSPassword) != "", "stls_password 不能为空")
		ssOK, ssDetail := checkSS2022Key(cfg.SSMethod, cfg.SSPassword)
		report.addCheck("SS2022 密钥", ssOK, ssDetail)
		return report.finalize()

	case "naive":
		cfg := st.Protocols.Naive
		report.NeedsConfig = true
		report.NeedsDomainCert = true
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "NaiveProxy 客户端"}
		report.CompatNote = "需真实域名证书（不支持自签）；Clash/Mihomo 需内核 >= 1.19.36"
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		credOK := strings.TrimSpace(cfg.Username) != "" && strings.TrimSpace(cfg.Password) != ""
		report.addCheck("认证凭据", credOK, "用户名与密码不能为空")
		certOK, certDetail := checkCertForProtocol(st, strings.TrimSpace(cfg.CertRef), false, true)
		report.addCheck("真实域名证书", certOK, certDetail)
		if tags := DomainCertTags(st); len(tags) > 0 {
			report.CLIGuide = fmt.Sprintf("sudo sbaio proto set naive --cert-ref %s --enable", tags[0])
		} else {
			report.CLIGuide = "先在证书中心添加 ACME/导入真实域名证书，再运行：sudo sbaio proto set naive --cert-ref <证书标签> --enable"
		}
		return report.finalize()

	case "vmess_ws":
		cfg := st.Protocols.VMessWS
		report.NeedsConfig = true
		report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "Shadowrocket", "v2rayN"}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("用户 UUID", strings.TrimSpace(cfg.UUID) != "", "UUID 不能为空")
		pathOK := cfg.Path == "" || strings.HasPrefix(cfg.Path, "/")
		report.addCheck("WebSocket 路径", pathOK, "路径必须以 '/' 开头")
		cdnHost := strings.TrimSpace(cfg.CDNHost)
		certRef := strings.TrimSpace(cfg.CertRef)
		switch {
		case cfg.TLS:
			certOK, certDetail := checkCertForProtocol(st, certRef, true, true)
			report.addCheck("TLS 与证书绑定", certOK, certDetail)
			if cdnHost != "" {
				report.CompatNote = "已配置 CDN 域名与 TLS 回源，支持 Cloudflare CDN 优选接入"
			} else {
				report.CompatNote = "直连 TLS 模式（如走 Cloudflare CDN 请补充 cdn_host）"
			}
		case cdnHost != "":
			report.addCheck("CDN 或 TLS 传输安全", true, fmt.Sprintf("已配置 CDN 域名 %s（建议同时开启 TLS 回源）", cdnHost))
			report.CompatNote = "当前通过 CDN 域名接入，建议同时开启 TLS 与证书保护回源链路"
		default:
			report.addCheck("CDN 或 TLS 传输安全", false, "严禁裸开未加密直连节点：请配置 CDN 域名，或开启 TLS 并显式绑定有效证书")
		}
		report.CLIGuide = "sudo sbaio proto set vmess_ws --cdn-host example.com --tls --cert-ref self_signed --enable"
		return report.finalize()

	case "vless_httpupgrade_ech":
		cfg := st.Protocols.VLESSHTTPUpgradeECH
		report.NeedsConfig = true
		if cfg.ECHEnabled {
			report.ClientSupport = []string{"sing-box 1.14+", "Clash/Mihomo"}
			report.CompatNote = "完整 ECH 需 sing-box 1.14+，Clash/Mihomo 仅按普通 HTTPUpgrade TLS 连接"
		} else {
			report.ClientSupport = []string{"sing-box", "Clash/Mihomo", "v2rayN"}
			if strings.TrimSpace(cfg.CDNHost) == "" {
				report.CompatNote = "如经 Cloudflare CDN 接入，建议补充配置 cdn_host"
			}
		}
		report.addCheck("监听端口", validPort(cfg.Port), portDetail(cfg.Port))
		report.addCheck("用户 UUID", strings.TrimSpace(cfg.UUID) != "", "UUID 不能为空")
		pathOK := cfg.Path == "" || strings.HasPrefix(cfg.Path, "/")
		report.addCheck("HTTPUpgrade 路径", pathOK, "路径必须以 '/' 开头")
		certOK, certDetail := checkCertForProtocol(st, strings.TrimSpace(cfg.CertRef), true, true)
		report.addCheck("显式 TLS 证书绑定", certOK, certDetail)
		if cfg.ECHEnabled {
			report.addCheck("ECH 私钥", strings.TrimSpace(cfg.ECHKey) != "", "启用 ECH 时必须配置非空 ech_key")
		}
		guideCert := "self_signed"
		if tags := DomainCertTags(st); len(tags) > 0 {
			guideCert = tags[0]
		}
		report.CLIGuide = fmt.Sprintf("sudo sbaio proto set vless_httpupgrade_ech --cert-ref %s --cdn-host example.com --enable", guideCert)
		return report.finalize()

	default:
		report.addCheck("协议注册", false, fmt.Sprintf("未知协议 %q", name))
		return report.finalize()
	}
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

func portDetail(port int) string {
	if validPort(port) {
		return fmt.Sprintf("端口 %d 合法", port)
	}
	return fmt.Sprintf("端口 %d 无效（须在 1..65535 之间）", port)
}

func checkHy2Obfs(obfs state.Hysteria2Obfs) (bool, string) {
	if err := validateHysteria2Obfs(obfs); err != nil {
		return false, err.Error()
	}
	switch obfs.Type {
	case "":
		return true, "无混淆（全客户端通用）"
	case "salamander":
		return true, "salamander（跨客户端混淆）"
	case "gecko":
		return true, "gecko（仅 sing-box 1.14+ 支持）"
	default:
		return false, fmt.Sprintf("不支持的混淆类型 %q", obfs.Type)
	}
}

func checkHy2BandwidthAndBBR(cfg state.Hysteria2Config) (bool, string) {
	if err := validateHysteria2BandwidthAndBBR(cfg); err != nil {
		return false, err.Error()
	}
	if cfg.UpMbps > 0 && cfg.DownMbps > 0 {
		return true, fmt.Sprintf("Brutal %d/%d Mbps", cfg.UpMbps, cfg.DownMbps)
	}
	if cfg.BBRProfile != "" {
		return true, fmt.Sprintf("BBR profile: %s", cfg.BBRProfile)
	}
	return true, "默认拥塞控制"
}

func checkSS2022Key(method, password string) (bool, string) {
	wantLen, err := ss2022KeyLen(method)
	if err != nil {
		return false, fmt.Sprintf("不支持的 SS2022 加密方法 %q", method)
	}
	raw, err := base64.StdEncoding.DecodeString(password)
	if err != nil || len(raw) != wantLen {
		return false, fmt.Sprintf("%s 密钥须为 %d 字节标准 Base64", method, wantLen)
	}
	return true, fmt.Sprintf("密钥长度合法（%s）", method)
}

func checkCertForProtocol(st *state.State, certRef string, allowSelfSigned, forbidEd25519 bool) (bool, string) {
	ref := strings.TrimSpace(certRef)
	if ref == "" {
		if !allowSelfSigned {
			return false, "未绑定真实域名证书（严禁留空或回退自签）"
		}
		return false, "未显式绑定有效证书引用（cert_ref 为空）"
	}
	if ref == "self_signed" {
		if !allowSelfSigned {
			return false, "不支持内置自签证书 self_signed，请绑定真实域名证书"
		}
		ss := st.Certificates.SelfSigned
		if strings.TrimSpace(ss.CertPath) == "" || strings.TrimSpace(ss.KeyPath) == "" {
			return false, "内置自签证书 self_signed 缺少 cert_path 或 key_path"
		}
		return true, "已绑定内置自签证书 self_signed"
	}
	for _, p := range st.Certificates.Providers {
		if p.Tag == ref {
			hasDomain := false
			for _, d := range p.Domains {
				if strings.TrimSpace(d) != "" {
					hasDomain = true
					break
				}
			}
			if !hasDomain {
				return false, fmt.Sprintf("证书 Provider %q 缺少有效域名（domains 不能为空）", ref)
			}
			if forbidEd25519 && strings.Contains(strings.ToLower(p.KeyType), "ed25519") {
				return false, fmt.Sprintf("证书 %q 使用了 Ed25519 算法，QUIC 拟态下会导致握手失败，请改用 ECDSA P-256 或 RSA", ref)
			}
			return true, fmt.Sprintf("已绑定域名证书 Provider: %s", ref)
		}
	}
	for _, m := range st.Certificates.Managed {
		if m.Tag == ref {
			if strings.TrimSpace(m.CertPath) == "" || strings.TrimSpace(m.KeyPath) == "" {
				return false, fmt.Sprintf("托管证书 %q 缺少 cert_path 或 key_path", ref)
			}
			if forbidEd25519 {
				isEd, err := isCertFileEd25519(m.CertPath)
				if err != nil {
					return false, fmt.Sprintf("托管证书 %q 算法校验失败：%v", ref, err)
				}
				if isEd {
					return false, fmt.Sprintf("托管证书 %q 使用了 Ed25519 算法，QUIC 拟态下会导致握手失败，请改用 ECDSA P-256 或 RSA", ref)
				}
			}
			return true, fmt.Sprintf("已绑定托管域名证书: %s", ref)
		}
	}
	return false, fmt.Sprintf("证书引用 %q 不存在，请先在证书中心添加或改选已有证书", ref)
}

func isCertFileEd25519(certPath string) (bool, error) {
	p := strings.TrimSpace(certPath)
	if p == "" {
		return false, fmt.Errorf("cert_path 为空")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return false, fmt.Errorf("读取证书失败: %w", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return false, fmt.Errorf("解析证书 PEM 失败")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false, fmt.Errorf("解析 X.509 证书失败: %w", err)
	}
	_, isEd := cert.PublicKey.(ed25519.PublicKey)
	return isEd, nil
}
