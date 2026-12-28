package cert

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

type CertInfo struct {
	Subject       string    `json:"subject"`
	Issuer        string    `json:"issuer"`
	DNSNames      []string  `json:"dns_names,omitempty"`
	IPAddresses   []string  `json:"ip_addresses,omitempty"`
	NotBefore     time.Time `json:"not_before"`
	NotAfter      time.Time `json:"not_after"`
	KeyAlgorithm  string    `json:"key_algorithm"`
	CertSHA256    string    `json:"cert_sha256"`
	PubKeySHA256  string    `json:"pubkey_sha256"`
	DaysRemaining int       `json:"days_remaining"`
	SerialNumber  string    `json:"serial_number,omitempty"`
	ChainLength   int       `json:"chain_length"`
	IsSelfSigned  bool      `json:"is_self_signed"`
}

type ValidateOptions struct {
	Now              time.Time
	ExistingNotAfter time.Time
	Force            bool
	ForbidEd25519    bool
}

// ParseAndInspect 解析 PEM 证书链与私钥，使用 tls.X509KeyPair 校验严格匹配并提取证书元信息。
func ParseAndInspect(certPEM, keyPEM []byte) (*CertInfo, error) {
	return ParseAndInspectAt(certPEM, keyPEM, time.Now())
}

// ParseAndInspectAt 与 ParseAndInspect 相同，但允许注入确定性时钟便于测试。
func ParseAndInspectAt(certPEM, keyPEM []byte, now time.Time) (*CertInfo, error) {
	if len(certPEM) == 0 {
		return nil, app.ValidationError("cert_pem_empty", "证书 PEM 内容为空", nil)
	}
	if len(keyPEM) == 0 {
		return nil, app.ValidationError("key_pem_empty", "私钥 PEM 内容为空", nil)
	}
	if now.IsZero() {
		now = time.Now()
	}

	chain, err := parseCertChain(certPEM)
	if err != nil {
		return nil, err
	}

	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, app.ValidationError("cert_key_mismatch", fmt.Sprintf("证书与私钥解析或不匹配: %v", err), err)
	}

	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, app.ValidationError("cert_parse_failed", fmt.Sprintf("解析叶子证书失败: %v", err), err)
	}

	return buildCertInfoFromLeaf(leaf, len(chain), now), nil
}

func buildCertInfoFromLeaf(leaf *x509.Certificate, chainLen int, now time.Time) *CertInfo {
	ips := make([]string, 0, len(leaf.IPAddresses))
	for _, ip := range leaf.IPAddresses {
		ips = append(ips, ip.String())
	}

	dnsNames := make([]string, len(leaf.DNSNames))
	copy(dnsNames, leaf.DNSNames)

	return &CertInfo{
		Subject:       leaf.Subject.String(),
		Issuer:        leaf.Issuer.String(),
		DNSNames:      dnsNames,
		IPAddresses:   ips,
		NotBefore:     leaf.NotBefore.UTC(),
		NotAfter:      leaf.NotAfter.UTC(),
		KeyAlgorithm:  DetectKeyAlgorithm(leaf.PublicKey),
		CertSHA256:    sha256Hex(leaf.Raw),
		PubKeySHA256:  sha256Base64(leaf.RawSubjectPublicKeyInfo),
		DaysRemaining: daysRemaining(leaf.NotAfter, now),
		SerialNumber:  leaf.SerialNumber.Text(16),
		ChainLength:   chainLen,
		IsSelfSigned:  IsSelfSignedCert(leaf),
	}
}

// IsSelfSignedCert 判定叶子证书是否为自签证书（签发者与主体原始 DER 相同且可自验签）。
// 使用 CheckSignature 而非 CheckSignatureFrom，避免未设置 KeyUsageCertSign 的自签终端证书
// （如本工具 GenerateSelfSignedPEM 与 openssl req -x509 默认产物）被误判为外部 CA 签发。
func IsSelfSignedCert(leaf *x509.Certificate) bool {
	if leaf == nil {
		return false
	}
	return bytes.Equal(leaf.RawIssuer, leaf.RawSubject) &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

// ParseLeafCertFile 从磁盘 PEM 文件解析叶子证书（不要求私钥），用于域名校验与证书元信息检查。
func ParseLeafCertFile(certPath string) (*x509.Certificate, error) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return nil, app.SystemError("cert_read_failed", fmt.Sprintf("读取证书文件 %s 失败", certPath), err)
	}
	chain, err := parseCertChain(data)
	if err != nil {
		return nil, err
	}
	return chain[0], nil
}

// InspectCertFile 仅读取证书 PEM 文件并返回元信息（含自签判定），供无私钥场景复用。
func InspectCertFile(certPath string) (*CertInfo, error) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return nil, app.SystemError("cert_read_failed", fmt.Sprintf("读取证书文件 %s 失败", certPath), err)
	}
	chain, err := parseCertChain(data)
	if err != nil {
		return nil, err
	}
	return buildCertInfoFromLeaf(chain[0], len(chain), time.Now()), nil
}

// FirstNonWildcardDNSName 返回 SAN 中首个不含通配符的非空域名，全部为通配符时返回空字符串。
func FirstNonWildcardDNSName(dnsNames []string) string {
	for _, raw := range dnsNames {
		d := strings.TrimSpace(raw)
		if d == "" || strings.Contains(d, "*") {
			continue
		}
		return d
	}
	return ""
}

// VerifyCertDomain 校验叶子证书 SAN 是否覆盖指定域名（支持通配符证书匹配子域名）。
func VerifyCertDomain(leaf *x509.Certificate, domain string) error {
	if leaf == nil {
		return app.ValidationError("cert_leaf_nil", "叶子证书为空", nil)
	}
	trimmed := strings.TrimSpace(domain)
	if trimmed == "" {
		return app.ValidationError("cert_domain_empty", "绑定域名 (SNI) 不能为空", nil)
	}
	if err := leaf.VerifyHostname(trimmed); err != nil {
		covered := strings.Join(leaf.DNSNames, ", ")
		if covered == "" {
			covered = "无 DNS SAN"
		}
		return app.ValidationError(
			"cert_domain_mismatch",
			fmt.Sprintf("绑定域名 %q 与证书覆盖范围（%s）不匹配: %v", trimmed, covered, err),
			err,
		)
	}
	return nil
}

// VerifyCertPEMDomain 解析 PEM 证书链并校验叶子证书是否覆盖指定域名。
func VerifyCertPEMDomain(certPEM []byte, domain string) error {
	chain, err := parseCertChain(certPEM)
	if err != nil {
		return err
	}
	return VerifyCertDomain(chain[0], domain)
}

// PubKeySHA256Base64FromFile 从磁盘上的 PEM 证书文件读取叶子证书并派生标准 Base64 SPKI SHA-256 指纹。
func PubKeySHA256Base64FromFile(certPath string) (string, error) {
	data, err := os.ReadFile(certPath)
	if err != nil {
		return "", app.SystemError("cert_read_failed", fmt.Sprintf("读取证书文件 %s 失败", certPath), err)
	}
	return ExtractPubKeySHA256Base64(data)
}

// ExtractPubKeySHA256Base64 解析 PEM 证书链并返回叶子证书 SPKI DER 的标准 Base64 SHA-256 指纹。
func ExtractPubKeySHA256Base64(certPEM []byte) (string, error) {
	chain, err := parseCertChain(certPEM)
	if err != nil {
		return "", err
	}
	return sha256Base64(chain[0].RawSubjectPublicKeyInfo), nil
}

func ParseKeyPairFile(certPath, keyPath string, now time.Time) (*CertInfo, []byte, []byte, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, nil, app.SystemError("cert_read_failed", fmt.Sprintf("读取证书文件 %s 失败", certPath), err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, nil, app.SystemError("key_read_failed", fmt.Sprintf("读取私钥文件 %s 失败", keyPath), err)
	}
	info, err := ParseAndInspectAt(certPEM, keyPEM, now)
	if err != nil {
		return nil, nil, nil, err
	}
	return info, certPEM, keyPEM, nil
}

// ValidateCert 按顺序执行过期检测、防降级覆盖检测与 Hysteria2 禁 Ed25519 校验。
func ValidateCert(info *CertInfo, opts ValidateOptions) error {
	if info == nil {
		return app.ValidationError("cert_info_nil", "证书信息为空", nil)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	if !info.NotAfter.After(now) {
		return app.ValidationError(
			"cert_expired",
			fmt.Sprintf("证书已过期（not_after=%s, now=%s）", info.NotAfter.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339)),
			nil,
		)
	}

	// 允许 5 分钟时钟偏差，拒绝明显尚未生效的未来证书。
	if info.NotBefore.After(now.Add(5 * time.Minute)) {
		return app.ValidationError(
			"cert_not_yet_valid",
			fmt.Sprintf("证书尚未生效（not_before=%s, now=%s）", info.NotBefore.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339)),
			nil,
		)
	}

	// 仅在现用证书仍有效时拦截更早到期的降级覆盖；现用证书已过期则允许任意有效新证替换。
	if !opts.Force && !opts.ExistingNotAfter.IsZero() && opts.ExistingNotAfter.After(now) && info.NotAfter.Before(opts.ExistingNotAfter) {
		return app.ValidationError(
			"cert_downgrade",
			fmt.Sprintf("拒绝降级覆盖：新证书到期时间 %s 早于现用有效证书 %s（如需强制覆盖请指定 Force）",
				info.NotAfter.UTC().Format(time.RFC3339), opts.ExistingNotAfter.UTC().Format(time.RFC3339)),
			nil,
		)
	}

	if opts.ForbidEd25519 && IsEd25519(info) {
		return app.ValidationError(
			"cert_ed25519_forbidden",
			"Hysteria-2 严禁使用 Ed25519 证书（sing-box 1.14 默认 Chrome QUIC 拟态握手会失败），请改用 ECDSA P-256 或 RSA 证书",
			nil,
		)
	}

	return nil
}

// DetectKeyAlgorithm 返回可读的公钥算法标识（如 ECDSA-P256、RSA-2048、Ed25519）。
func DetectKeyAlgorithm(pub crypto.PublicKey) string {
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			return "ECDSA-P256"
		case elliptic.P384():
			return "ECDSA-P384"
		case elliptic.P521():
			return "ECDSA-P521"
		case elliptic.P224():
			return "ECDSA-P224"
		default:
			if k.Curve != nil && k.Curve.Params() != nil {
				return "ECDSA-" + k.Curve.Params().Name
			}
			return "ECDSA"
		}
	case *rsa.PublicKey:
		if k.N != nil {
			return fmt.Sprintf("RSA-%d", k.N.BitLen())
		}
		return "RSA"
	case ed25519.PublicKey:
		return "Ed25519"
	case *ecdh.PublicKey:
		return fmt.Sprintf("ECDH-%v", k.Curve())
	default:
		return fmt.Sprintf("%T", pub)
	}
}

func IsEd25519(info *CertInfo) bool {
	if info == nil {
		return false
	}
	return strings.Contains(strings.ToLower(info.KeyAlgorithm), "ed25519")
}

func parseCertChain(certPEM []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, app.ValidationError("cert_parse_failed", fmt.Sprintf("解析证书链第 %d 张证书失败: %v", len(certs)+1, err), err)
		}
		certs = append(certs, c)
	}
	if len(certs) == 0 {
		return nil, app.ValidationError("cert_pem_invalid", "未在 PEM 数据中找到有效的 CERTIFICATE 块", nil)
	}
	return certs, nil
}

func daysRemaining(notAfter, now time.Time) int {
	return int(math.Floor(notAfter.Sub(now).Hours() / 24))
}
