package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	// DefaultSelfSignedValidDays 是内置自签证书的默认有效期（天）。
	DefaultSelfSignedValidDays = 3650

	// DefaultSelfSignedSNI 是内置自签证书的默认 SNI。
	DefaultSelfSignedSNI = "www.bing.com"

	// DefaultManagedCertDir 是托管证书的默认落盘根目录。
	DefaultManagedCertDir = "/etc/sing-box-aio/certs"

	// DefaultWarnBeforeDays 是证书到期预警的默认提前天数。
	DefaultWarnBeforeDays = 14

	// CertFileMode 与 KeyFileMode 为证书和私钥的强制文件权限。
	CertFileMode os.FileMode = 0o644
	KeyFileMode  os.FileMode = 0o600

	// CertDirMode 与 KeyDirMode 为自动创建父目录的默认权限。
	CertDirMode os.FileMode = 0o755
	KeyDirMode  os.FileMode = 0o700
)

// SelfSignOptions 控制 ECDSA P-256 自签证书的生成与落盘参数。
type SelfSignOptions struct {
	SNI       string
	ValidDays int
	CertPath  string
	KeyPath   string
	Now       func() time.Time
}

// SelfSignResult 返回自签证书生成结果与双 SHA-256 指纹。
//
// 指纹格式说明（兼容 sing-box 1.14+）：
//   - SHA256：叶子证书 DER 字节（leaf.Raw）的 SHA-256 小写十六进制字符串（64 位无冒号），供 Mihomo fingerprint / URI pinSHA256 与幂等校验使用。
//   - PubKeySHA256：叶子证书 SPKI DER 字节（leaf.RawSubjectPublicKeyInfo）的 SHA-256 标准 Base64 字符串（44 字符），对应 sing-box 1.14+ certificate_public_key_sha256。
type SelfSignResult struct {
	CertPath     string    `json:"cert_path"`
	KeyPath      string    `json:"key_path"`
	CertPEM      []byte    `json:"-"`
	KeyPEM       []byte    `json:"-"`
	SHA256       string    `json:"sha256"`
	PubKeySHA256 string    `json:"pubkey_sha256"`
	SNI          string    `json:"sni"`
	NotBefore    time.Time `json:"not_before"`
	NotAfter     time.Time `json:"not_after"`
	SerialNumber string    `json:"serial_number"`
}

// GenerateSelfSignedPEM 仅在内存中生成 ECDSA P-256 自签证书与 PKCS#8 私钥 PEM。
// sing-box 1.14 Hysteria-2 默认 Chrome QUIC 拟态下使用 Ed25519 会握手失败，因此固定采用 P-256。
func GenerateSelfSignedPEM(sni string, validDays int, now time.Time) (*SelfSignResult, error) {
	sni = strings.TrimSpace(sni)
	if sni == "" {
		sni = DefaultSelfSignedSNI
	}
	if validDays <= 0 {
		validDays = DefaultSelfSignedValidDays
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()

	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, app.SystemError("cert_keygen_failed", "生成 ECDSA P-256 私钥失败", err)
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, app.SystemError("cert_serial_failed", "生成证书序列号失败", err)
	}

	notBefore := now.Add(-5 * time.Minute)
	notAfter := now.Add(time.Duration(validDays) * 24 * time.Hour)

	tmpl := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName: sni,
		},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	if ip := net.ParseIP(sni); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{sni}
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &privKey.PublicKey, privKey)
	if err != nil {
		return nil, app.SystemError("cert_create_failed", "签发自签 X.509 证书失败", err)
	}

	leaf, err := x509.ParseCertificate(derBytes)
	if err != nil {
		return nil, app.SystemError("cert_parse_failed", "解析新生成自签证书失败", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		return nil, app.SystemError("cert_marshal_key_failed", "编码 PKCS#8 私钥失败", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	return &SelfSignResult{
		CertPEM:      certPEM,
		KeyPEM:       keyPEM,
		SHA256:       sha256Hex(leaf.Raw),
		PubKeySHA256: sha256Base64(leaf.RawSubjectPublicKeyInfo),
		SNI:          sni,
		NotBefore:    leaf.NotBefore,
		NotAfter:     leaf.NotAfter,
		SerialNumber: serialNumber.Text(16),
	}, nil
}

// GenerateSelfSigned 生成 ECDSA P-256 自签证书并原子落盘（cert 0644 / key 0600）。
func GenerateSelfSigned(opts SelfSignOptions) (*SelfSignResult, error) {
	if strings.TrimSpace(opts.CertPath) == "" {
		return nil, app.ValidationError("cert_path_empty", "cert_path 不能为空", nil)
	}
	if strings.TrimSpace(opts.KeyPath) == "" {
		return nil, app.ValidationError("key_path_empty", "key_path 不能为空", nil)
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	res, err := GenerateSelfSignedPEM(opts.SNI, opts.ValidDays, nowFn())
	if err != nil {
		return nil, err
	}

	if err := writeCertPairAtomic(opts.CertPath, res.CertPEM, opts.KeyPath, res.KeyPEM); err != nil {
		return nil, err
	}

	res.CertPath = opts.CertPath
	res.KeyPath = opts.KeyPath
	return res, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256Base64(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// writeCertPairAtomic 先在目标目录写好两个临时文件并锁定权限与 fsync，再依次原子替换；
// 若第二个 os.Rename 失败则尽量恢复第一个文件，避免证书与私钥半更新导致 TLS 启动失败。
func writeCertPairAtomic(certPath string, certPEM []byte, keyPath string, keyPEM []byte) error {
	certDir := filepath.Dir(certPath)
	keyDir := filepath.Dir(keyPath)

	// 证书与私钥共享父目录时保留 0755，以免非 root 运行的 sing-box 进程无法穿越读取 0644 证书；
	// 独立私钥目录使用 0700 收紧访问面。
	keyDirMode := KeyDirMode
	if filepath.Clean(certDir) == filepath.Clean(keyDir) {
		keyDirMode = CertDirMode
	}

	if err := os.MkdirAll(certDir, CertDirMode); err != nil {
		return app.SystemError("cert_mkdir_failed", fmt.Sprintf("创建证书目录 %s 失败", certDir), err)
	}
	if err := os.MkdirAll(keyDir, keyDirMode); err != nil {
		return app.SystemError("key_mkdir_failed", fmt.Sprintf("创建私钥目录 %s 失败", keyDir), err)
	}

	certTmp, err := writeTempFile(certDir, filepath.Base(certPath), certPEM, CertFileMode)
	if err != nil {
		return app.SystemError("cert_write_failed", fmt.Sprintf("写入证书临时文件失败: %s", certPath), err)
	}
	keyTmp, err := writeTempFile(keyDir, filepath.Base(keyPath), keyPEM, KeyFileMode)
	if err != nil {
		_ = os.Remove(certTmp)
		return app.SystemError("key_write_failed", fmt.Sprintf("写入私钥临时文件失败: %s", keyPath), err)
	}

	var prevCert []byte
	prevCertMode := CertFileMode
	hadPrevCert := false
	if info, statErr := os.Stat(certPath); statErr == nil && !info.IsDir() {
		if oldData, readErr := os.ReadFile(certPath); readErr == nil {
			prevCert = oldData
			prevCertMode = info.Mode().Perm()
			hadPrevCert = true
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		_ = os.Remove(certTmp)
		_ = os.Remove(keyTmp)
		return app.SystemError("cert_stat_failed", fmt.Sprintf("检查目标证书路径 %s 失败", certPath), statErr)
	}

	if err := os.Rename(certTmp, certPath); err != nil {
		_ = os.Remove(certTmp)
		_ = os.Remove(keyTmp)
		return app.SystemError("cert_rename_failed", fmt.Sprintf("原子替换证书文件 %s 失败", certPath), err)
	}

	if err := os.Rename(keyTmp, keyPath); err != nil {
		_ = os.Remove(keyTmp)
		// 回滚首个已替换的证书文件，保持磁盘上现有证书对一致。
		if hadPrevCert {
			if rbTmp, rbErr := writeTempFile(certDir, filepath.Base(certPath), prevCert, prevCertMode); rbErr == nil {
				_ = os.Rename(rbTmp, certPath)
			}
		} else {
			_ = os.Remove(certPath)
		}
		return app.SystemError("key_rename_failed", fmt.Sprintf("原子替换私钥文件 %s 失败", keyPath), err)
	}

	return nil
}

func writeTempFile(dir, base string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()

	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(data); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}
