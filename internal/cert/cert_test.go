package cert

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

type testCertPair struct {
	certPEM []byte
	keyPEM  []byte
	leaf    *x509.Certificate
}

func makeTestCert(t *testing.T, keyType string, sni string, notBefore, notAfter time.Time) testCertPair {
	t.Helper()

	var pub any
	var priv any
	var err error

	switch keyType {
	case "ecdsa-p256":
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		pub, priv, err = &k.PublicKey, k, e
	case "rsa-2048":
		k, e := rsa.GenerateKey(rand.Reader, 2048)
		pub, priv, err = &k.PublicKey, k, e
	case "ed25519":
		p, k, e := ed25519.GenerateKey(rand.Reader)
		pub, priv, err = p, k, e
	default:
		t.Fatalf("unsupported test keyType: %s", keyType)
	}
	if err != nil {
		t.Fatalf("generate %s key: %v", keyType, err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		t.Fatalf("generate serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: sni},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if ip := net.ParseIP(sni); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else if sni != "" {
		tmpl.DNSNames = []string{sni}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatalf("create %s cert: %v", keyType, err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8 key: %v", err)
	}
	return testCertPair{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		leaf:    leaf,
	}
}

func assertAppErrorCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", wantCode)
	}
	var appErr *app.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *app.AppError with code %q, got %T: %v", wantCode, err, err)
	}
	if appErr.Code != wantCode {
		t.Fatalf("expected error code %q, got %q (msg=%s)", wantCode, appErr.Code, appErr.Message)
	}
}

func TestGenerateSelfSigned(t *testing.T) {
	fixedNow := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		sni       string
		validDays int
		sepKeyDir bool
		wantDNS   []string
		wantIP    []string
	}{
		{
			name:      "default domain sni shared dir",
			sni:       "www.bing.com",
			validDays: 0,
			sepKeyDir: false,
			wantDNS:   []string{"www.bing.com"},
		},
		{
			name:      "ip literal sni separate key dir",
			sni:       "192.0.2.10",
			validDays: 90,
			sepKeyDir: true,
			wantIP:    []string{"192.0.2.10"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			certDir := filepath.Join(tmpDir, "certs", "sub")
			keyDir := certDir
			if tc.sepKeyDir {
				keyDir = filepath.Join(tmpDir, "private")
			}
			certPath := filepath.Join(certDir, "self.pem")
			keyPath := filepath.Join(keyDir, "self.key")

			res, err := GenerateSelfSigned(SelfSignOptions{
				SNI:       tc.sni,
				ValidDays: tc.validDays,
				CertPath:  certPath,
				KeyPath:   keyPath,
				Now:       func() time.Time { return fixedNow },
			})
			if err != nil {
				t.Fatalf("GenerateSelfSigned failed: %v", err)
			}

			certStat, err := os.Stat(certPath)
			if err != nil {
				t.Fatalf("stat cert: %v", err)
			}
			if got := certStat.Mode().Perm(); got != CertFileMode {
				t.Errorf("cert mode = %o, want %o", got, CertFileMode)
			}
			keyStat, err := os.Stat(keyPath)
			if err != nil {
				t.Fatalf("stat key: %v", err)
			}
			if got := keyStat.Mode().Perm(); got != KeyFileMode {
				t.Errorf("key mode = %o, want %o", got, KeyFileMode)
			}

			if tc.sepKeyDir {
				keyDirStat, err := os.Stat(keyDir)
				if err != nil {
					t.Fatalf("stat key dir: %v", err)
				}
				if got := keyDirStat.Mode().Perm(); got != KeyDirMode {
					t.Errorf("separate key dir mode = %o, want %o", got, KeyDirMode)
				}
			}

			info, err := ParseAndInspectAt(res.CertPEM, res.KeyPEM, fixedNow)
			if err != nil {
				t.Fatalf("ParseAndInspectAt failed: %v", err)
			}
			if info.KeyAlgorithm != "ECDSA-P256" {
				t.Errorf("KeyAlgorithm = %q, want ECDSA-P256", info.KeyAlgorithm)
			}

			wantDays := tc.validDays
			if wantDays <= 0 {
				wantDays = DefaultSelfSignedValidDays
			}
			if info.DaysRemaining != wantDays {
				t.Errorf("DaysRemaining = %d, want %d", info.DaysRemaining, wantDays)
			}

			block, _ := pem.Decode(res.CertPEM)
			leaf, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				t.Fatalf("parse leaf: %v", err)
			}
			rawSum := sha256.Sum256(leaf.Raw)
			spkiSum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
			wantPubKeyPin := base64.StdEncoding.EncodeToString(spkiSum[:])
			if res.SHA256 != hex.EncodeToString(rawSum[:]) || info.CertSHA256 != res.SHA256 {
				t.Errorf("CertSHA256 mismatch: res=%q info=%q want=%q", res.SHA256, info.CertSHA256, hex.EncodeToString(rawSum[:]))
			}
			if res.PubKeySHA256 != wantPubKeyPin || info.PubKeySHA256 != res.PubKeySHA256 {
				t.Errorf("PubKeySHA256 mismatch: res=%q info=%q want=%q", res.PubKeySHA256, info.PubKeySHA256, wantPubKeyPin)
			}
			if len(res.PubKeySHA256) != 44 {
				t.Errorf("PubKeySHA256 should be 44-char standard base64, got len=%d (%q)", len(res.PubKeySHA256), res.PubKeySHA256)
			}
			if decoded, decErr := base64.StdEncoding.DecodeString(res.PubKeySHA256); decErr != nil || len(decoded) != 32 {
				t.Errorf("PubKeySHA256 base64 decode failed: len=%d err=%v", len(decoded), decErr)
			}
			if derived, dErr := PubKeySHA256Base64FromFile(res.CertPath); dErr != nil || derived != wantPubKeyPin {
				t.Errorf("PubKeySHA256Base64FromFile = %q (err=%v), want %q", derived, dErr, wantPubKeyPin)
			}
			if len(res.SHA256) != 64 || res.SHA256 != strings.ToLower(res.SHA256) {
				t.Errorf("SHA256 should be 64-char lowercase hex, got %q", res.SHA256)
			}
			if len(tc.wantDNS) > 0 && (len(info.DNSNames) != 1 || info.DNSNames[0] != tc.wantDNS[0]) {
				t.Errorf("DNSNames = %v, want %v", info.DNSNames, tc.wantDNS)
			}
			if len(tc.wantIP) > 0 && (len(info.IPAddresses) != 1 || info.IPAddresses[0] != tc.wantIP[0]) {
				t.Errorf("IPAddresses = %v, want %v", info.IPAddresses, tc.wantIP)
			}
		})
	}
}

func TestParseAndValidateCert(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	ecdsaValid := makeTestCert(t, "ecdsa-p256", "valid.example.com", now.Add(-time.Hour), now.Add(60*24*time.Hour))
	ecdsaOther := makeTestCert(t, "ecdsa-p256", "other.example.com", now.Add(-time.Hour), now.Add(60*24*time.Hour))
	rsaValid := makeTestCert(t, "rsa-2048", "rsa.example.com", now.Add(-time.Hour), now.Add(90*24*time.Hour))
	ed25519Valid := makeTestCert(t, "ed25519", "ed.example.com", now.Add(-time.Hour), now.Add(90*24*time.Hour))
	expired := makeTestCert(t, "ecdsa-p256", "exp.example.com", now.Add(-48*time.Hour), now.Add(-time.Minute))
	exactExpiry := makeTestCert(t, "ecdsa-p256", "boundary.example.com", now.Add(-48*time.Hour), now)

	t.Run("mismatch key pair rejected", func(t *testing.T) {
		_, err := ParseAndInspectAt(ecdsaValid.certPEM, ecdsaOther.keyPEM, now)
		assertAppErrorCode(t, err, "cert_key_mismatch")
	})

	t.Run("invalid pem rejected", func(t *testing.T) {
		_, err := ParseAndInspectAt([]byte("not-a-pem"), ecdsaValid.keyPEM, now)
		assertAppErrorCode(t, err, "cert_pem_invalid")
	})

	tests := []struct {
		name      string
		pair      testCertPair
		opts      ValidateOptions
		wantAlgo  string
		wantError string
	}{
		{
			name:     "valid ecdsa-p256",
			pair:     ecdsaValid,
			opts:     ValidateOptions{Now: now, ForbidEd25519: true},
			wantAlgo: "ECDSA-P256",
		},
		{
			name:     "valid rsa-2048",
			pair:     rsaValid,
			opts:     ValidateOptions{Now: now, ForbidEd25519: true},
			wantAlgo: "RSA-2048",
		},
		{
			name:      "expired cert rejected",
			pair:      expired,
			opts:      ValidateOptions{Now: now},
			wantError: "cert_expired",
		},
		{
			name:      "not_after equal now rejected",
			pair:      exactExpiry,
			opts:      ValidateOptions{Now: now},
			wantError: "cert_expired",
		},
		{
			name: "downgrade overwrite blocked",
			pair: ecdsaValid,
			opts: ValidateOptions{
				Now:              now,
				ExistingNotAfter: now.Add(120 * 24 * time.Hour),
				Force:            false,
			},
			wantError: "cert_downgrade",
		},
		{
			name: "downgrade overwrite allowed with force",
			pair: ecdsaValid,
			opts: ValidateOptions{
				Now:              now,
				ExistingNotAfter: now.Add(120 * 24 * time.Hour),
				Force:            true,
			},
			wantAlgo: "ECDSA-P256",
		},
		{
			name: "replacing expired existing cert is not downgrade",
			pair: ecdsaValid,
			opts: ValidateOptions{
				Now:              now,
				ExistingNotAfter: now.Add(-24 * time.Hour),
				Force:            false,
			},
			wantAlgo: "ECDSA-P256",
		},
		{
			name:      "ed25519 forbidden for hysteria2",
			pair:      ed25519Valid,
			opts:      ValidateOptions{Now: now, ForbidEd25519: true},
			wantError: "cert_ed25519_forbidden",
		},
		{
			name:     "ed25519 allowed when not forbidden",
			pair:     ed25519Valid,
			opts:     ValidateOptions{Now: now, ForbidEd25519: false},
			wantAlgo: "Ed25519",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ParseAndInspectAt(tc.pair.certPEM, tc.pair.keyPEM, now)
			if err != nil {
				t.Fatalf("ParseAndInspectAt failed: %v", err)
			}
			if tc.wantAlgo != "" && info.KeyAlgorithm != tc.wantAlgo {
				t.Errorf("KeyAlgorithm = %q, want %q", info.KeyAlgorithm, tc.wantAlgo)
			}
			err = ValidateCert(info, tc.opts)
			if tc.wantError != "" {
				assertAppErrorCode(t, err, tc.wantError)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestS3BuildURLAndSigV4(t *testing.T) {
	tests := []struct {
		name    string
		cfg     S3Config
		key     string
		wantURL string
	}{
		{
			name: "custom domain rustfs defaults to path style",
			cfg: S3Config{
				Endpoint: "https://rustfs.llz.asia",
				Bucket:   "certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://rustfs.llz.asia/certs/example.com/fullchain.pem",
		},
		{
			name: "custom domain minio defaults to path style",
			cfg: S3Config{
				Endpoint: "https://minio.example.com",
				Bucket:   "certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://minio.example.com/certs/example.com/fullchain.pem",
		},
		{
			name: "custom domain with port and subpath defaults to path style",
			cfg: S3Config{
				Endpoint: "https://s3.example.com:9443/storage/",
				Bucket:   "certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://s3.example.com:9443/storage/certs/example.com/fullchain.pem",
		},
		{
			name: "custom domain with bucket prefix subdomain still uses path style",
			cfg: S3Config{
				Endpoint: "https://mybucket.rustfs.llz.asia",
				Bucket:   "mybucket",
			},
			key:     "tls/cert.pem",
			wantURL: "https://mybucket.rustfs.llz.asia/mybucket/tls/cert.pem",
		},
		{
			name: "cloudflare r2 defaults to path style",
			cfg: S3Config{
				Endpoint: "https://acct.r2.cloudflarestorage.com",
				Bucket:   "certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://acct.r2.cloudflarestorage.com/certs/example.com/fullchain.pem",
		},
		{
			name: "ipv4 endpoint auto path style",
			cfg: S3Config{
				Endpoint: "http://100.113.199.8:9000",
				Bucket:   "certs",
			},
			key:     "site/key.pem",
			wantURL: "http://100.113.199.8:9000/certs/site/key.pem",
		},
		{
			name: "ipv6 endpoint auto path style",
			cfg: S3Config{
				Endpoint: "http://[::1]:9000",
				Bucket:   "certs",
			},
			key:     "site/key.pem",
			wantURL: "http://[::1]:9000/certs/site/key.pem",
		},
		{
			name: "localhost endpoint auto path style",
			cfg: S3Config{
				Endpoint: "http://localhost:9000",
				Bucket:   "certs",
			},
			key:     "site/key.pem",
			wantURL: "http://localhost:9000/certs/site/key.pem",
		},
		{
			name: "aws s3 defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://s3.us-east-1.amazonaws.com",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.s3.us-east-1.amazonaws.com/example.com/fullchain.pem",
		},
		{
			name: "aws s3 china defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://s3.cn-north-1.amazonaws.com.cn",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.s3.cn-north-1.amazonaws.com.cn/example.com/fullchain.pem",
		},
		{
			name: "aws s3 with trailing dot defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://s3.us-east-1.amazonaws.com.",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.s3.us-east-1.amazonaws.com./example.com/fullchain.pem",
		},
		{
			name: "aws s3 explicit path style overrides virtual hosted",
			cfg: S3Config{
				Endpoint:  "https://s3.us-east-1.amazonaws.com",
				Bucket:    "my-certs",
				PathStyle: true,
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://s3.us-east-1.amazonaws.com/my-certs/example.com/fullchain.pem",
		},
		{
			name: "aliyun oss defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.oss-cn-hangzhou.aliyuncs.com/example.com/fullchain.pem",
		},
		{
			name: "tencent cos defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://cos.ap-guangzhou.myqcloud.com",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.cos.ap-guangzhou.myqcloud.com/example.com/fullchain.pem",
		},
		{
			name: "tencent cos explicit path style overrides virtual hosted",
			cfg: S3Config{
				Endpoint:  "https://cos.ap-guangzhou.myqcloud.com",
				Bucket:    "my-certs",
				PathStyle: true,
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://cos.ap-guangzhou.myqcloud.com/my-certs/example.com/fullchain.pem",
		},
		{
			name: "huawei obs defaults to virtual hosted",
			cfg: S3Config{
				Endpoint: "https://obs.cn-north-4.myhuaweicloud.com",
				Bucket:   "my-certs",
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://my-certs.obs.cn-north-4.myhuaweicloud.com/example.com/fullchain.pem",
		},
		{
			name: "huawei obs explicit path style overrides virtual hosted",
			cfg: S3Config{
				Endpoint:  "https://obs.cn-north-4.myhuaweicloud.com",
				Bucket:    "my-certs",
				PathStyle: true,
			},
			key:     "example.com/fullchain.pem",
			wantURL: "https://obs.cn-north-4.myhuaweicloud.com/my-certs/example.com/fullchain.pem",
		},
		{
			name: "explicit path style with spaces on aliyun oss",
			cfg: S3Config{
				Endpoint:  "https://oss-cn-hangzhou.aliyuncs.com",
				Bucket:    "my-certs",
				PathStyle: true,
			},
			key:     "prod dir/full chain.pem",
			wantURL: "https://oss-cn-hangzhou.aliyuncs.com/my-certs/prod%20dir/full%20chain.pem",
		},
		{
			name: "bucket already in host avoids duplicate prefix",
			cfg: S3Config{
				Endpoint: "https://mybucket.s3.us-west-2.amazonaws.com",
				Bucket:   "mybucket",
			},
			key:     "tls/cert.pem",
			wantURL: "https://mybucket.s3.us-west-2.amazonaws.com/tls/cert.pem",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildS3ObjectURL(tc.cfg, tc.key)
			if err != nil {
				t.Fatalf("BuildS3ObjectURL failed: %v", err)
			}
			if got != tc.wantURL {
				t.Errorf("URL = %q, want %q", got, tc.wantURL)
			}
		})
	}

	t.Run("sigv4 signature vector matches independent hmac calculation", func(t *testing.T) {
		fixedTime := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
		cfg := S3Config{
			Endpoint:  "https://s3.amazonaws.com",
			Bucket:    "examplebucket",
			Region:    "us-east-1",
			AccessKey: "AKIAIOSFODNN7EXAMPLE",
			SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		}
		req, err := NewS3Request(context.Background(), http.MethodGet, cfg, "test file.txt", fixedTime, map[string]string{
			"If-None-Match": `"abc-123"`,
		})
		if err != nil {
			t.Fatalf("NewS3Request failed: %v", err)
		}

		// 按 AWS SigV4 规范独立计算预期签名。
		payloadHash := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		canonicalReq := "GET\n" +
			"/test%20file.txt\n" +
			"\n" +
			"host:examplebucket.s3.amazonaws.com\n" +
			"if-none-match:\"abc-123\"\n" +
			"x-amz-content-sha256:" + payloadHash + "\n" +
			"x-amz-date:20130524T000000Z\n" +
			"\n" +
			"host;if-none-match;x-amz-content-sha256;x-amz-date\n" +
			payloadHash
		crSum := sha256.Sum256([]byte(canonicalReq))
		stringToSign := "AWS4-HMAC-SHA256\n" +
			"20130524T000000Z\n" +
			"20130524/us-east-1/s3/aws4_request\n" +
			hex.EncodeToString(crSum[:])

		mac := func(key []byte, msg string) []byte {
			h := hmac.New(sha256.New, key)
			h.Write([]byte(msg))
			return h.Sum(nil)
		}
		kDate := mac([]byte("AWS4"+cfg.SecretKey), "20130524")
		kRegion := mac(kDate, "us-east-1")
		kService := mac(kRegion, "s3")
		kSigning := mac(kService, "aws4_request")
		wantSig := hex.EncodeToString(mac(kSigning, stringToSign))
		wantAuth := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;if-none-match;x-amz-content-sha256;x-amz-date, Signature=" + wantSig

		if got := req.Header.Get("X-Amz-Date"); got != "20130524T000000Z" {
			t.Errorf("X-Amz-Date = %q", got)
		}
		if got := req.Header.Get("X-Amz-Content-Sha256"); got != payloadHash {
			t.Errorf("X-Amz-Content-Sha256 = %q", got)
		}
		if got := req.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("Authorization mismatch:\n got: %s\nwant: %s", got, wantAuth)
		}
	})

	t.Run("unsupported method rejected", func(t *testing.T) {
		cfg := S3Config{
			Endpoint:  "https://s3.amazonaws.com",
			Bucket:    "certs",
			AccessKey: "ak",
			SecretKey: "sk",
		}
		_, err := NewS3Request(context.Background(), http.MethodPut, cfg, "a.pem", time.Now(), nil)
		assertAppErrorCode(t, err, "s3_method_unsupported")
	})
}

func TestFetchersAndSyncPipeline(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	certV1 := makeTestCert(t, "ecdsa-p256", "sync.example.com", now.Add(-time.Hour), now.Add(60*24*time.Hour))
	certV2 := makeTestCert(t, "ecdsa-p256", "sync.example.com", now.Add(-time.Hour), now.Add(120*24*time.Hour))
	certDowngrade := makeTestCert(t, "ecdsa-p256", "sync.example.com", now.Add(-time.Hour), now.Add(30*24*time.Hour))
	certEd25519 := makeTestCert(t, "ed25519", "sync.example.com", now.Add(-time.Hour), now.Add(180*24*time.Hour))

	t.Run("http and webdav reject plaintext http when insecure disabled", func(t *testing.T) {
		endpoints := []string{
			"http://example.com",
			"http://100.113.199.8:9000",
			"http://192.168.1.1:9000",
		}
		for _, sourceType := range []string{"http", "webdav", "s3"} {
			for _, ep := range endpoints {
				f, err := NewFetcher(sourceType, FetchOptions{})
				if err != nil {
					t.Fatalf("NewFetcher(%s): %v", sourceType, err)
				}
				_, err = f.Fetch(context.Background(), FetchRequest{
					Cert: state.ManagedCert{
						SourceType: sourceType,
						Remote: &state.ManagedCertRemote{
							Endpoint:  ep,
							Bucket:    "certs",
							CertKey:   "fullchain.pem",
							KeyKey:    "privkey.pem",
							AccessKey: "ak",
							SecretKey: "sk",
						},
					},
				})
				assertAppErrorCode(t, err, "cert_insecure_scheme")
				var appErr *app.AppError
				if !errors.As(err, &appErr) || !strings.Contains(appErr.Message, "--allow-insecure") {
					t.Errorf("%s %s insecure error should mention --allow-insecure, got %v", sourceType, ep, err)
				}
			}
		}
	})

	t.Run("http bearer auth, etag 304 skip, partial update, and 500 preserves disk", func(t *testing.T) {
		var (
			etagCert   atomic.Value
			etagKey    atomic.Value
			serverFail atomic.Bool
			getCount   atomic.Int32
		)
		certBody := &atomic.Value{}
		keyBody := &atomic.Value{}
		certBody.Store(certV1.certPEM)
		keyBody.Store(certV1.keyPEM)
		etagCert.Store(`"cert-v1"`)
		etagKey.Store(`"key-v1"`)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer secret-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if serverFail.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			var body []byte
			var etag string
			switch r.URL.Path {
			case "/fullchain.pem":
				body = certBody.Load().([]byte)
				etag = etagCert.Load().(string)
			case "/privkey.pem":
				body = keyBody.Load().([]byte)
				etag = etagKey.Load().(string)
			default:
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			getCount.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
		}))
		defer srv.Close()

		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		mgr := &Manager{
			ManagedDir: t.TempDir(),
			HTTPClient: srv.Client(),
			Now:        func() time.Time { return now },
		}

		info, err := mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
			Tag:        "http-main",
			SourceType: "http",
			Remote: state.ManagedCertRemote{
				Endpoint:      srv.URL,
				CertKey:       "fullchain.pem",
				KeyKey:        "privkey.pem",
				SecretKey:     "secret-token",
				AllowInsecure: true,
			},
		})
		if err != nil {
			t.Fatalf("ImportRemote failed: %v", err)
		}
		if info.KeyAlgorithm != "ECDSA-P256" {
			t.Fatalf("got algo %s", info.KeyAlgorithm)
		}
		if err := mgr.Bind(st, "anytls", "http-main"); err != nil {
			t.Fatalf("Bind failed: %v", err)
		}

		// ETag 未变：跳过 GET
		getBefore := getCount.Load()
		syncRes, err := mgr.SyncOne(context.Background(), st, "http-main", SyncOptions{})
		if err != nil {
			t.Fatalf("SyncOne unchanged failed: %v", err)
		}
		if syncRes.Changed || !syncRes.Skipped || syncRes.NeedsReload {
			t.Errorf("unexpected unchanged SyncResult: %+v", syncRes)
		}
		if getCount.Load() != getBefore {
			t.Errorf("expected no GET on unchanged ETag, delta=%d", getCount.Load()-getBefore)
		}

		// 远端 500：保留现有有效证书并记录 last_error
		mc := findManagedCert(st, "http-main")
		origCertBytes, _ := os.ReadFile(mc.CertPath)
		serverFail.Store(true)
		syncRes, err = mgr.SyncOne(context.Background(), st, "http-main", SyncOptions{})
		if err == nil || syncRes.Changed {
			t.Fatalf("expected error on 500, got res=%+v err=%v", syncRes, err)
		}
		afterCertBytes, _ := os.ReadFile(mc.CertPath)
		if !bytes.Equal(origCertBytes, afterCertBytes) {
			t.Fatalf("existing cert file was modified on remote 500 failure")
		}
		if mc.LastError == "" {
			t.Errorf("expected LastError to be populated")
		}
		serverFail.Store(false)

		// 远端推送降级证书：被拒绝且不破坏磁盘文件
		certBody.Store(certDowngrade.certPEM)
		keyBody.Store(certDowngrade.keyPEM)
		etagCert.Store(`"cert-down"`)
		etagKey.Store(`"key-down"`)
		_, err = mgr.SyncOne(context.Background(), st, "http-main", SyncOptions{})
		assertAppErrorCode(t, err, "cert_downgrade")
		afterCertBytes, _ = os.ReadFile(mc.CertPath)
		if !bytes.Equal(origCertBytes, afterCertBytes) {
			t.Fatalf("existing cert file was modified on downgrade failure")
		}

		// 远端更新为有效续期证书：原子更新且 NeedsReload=true
		certBody.Store(certV2.certPEM)
		keyBody.Store(certV2.keyPEM)
		etagCert.Store(`"cert-v2"`)
		etagKey.Store(`"key-v2"`)
		syncRes, err = mgr.SyncOne(context.Background(), st, "http-main", SyncOptions{})
		if err != nil {
			t.Fatalf("SyncOne v2 failed: %v", err)
		}
		if !syncRes.Changed || !syncRes.NeedsReload {
			t.Errorf("expected Changed=true NeedsReload=true, got %+v", syncRes)
		}
		if mc.LastError != "" {
			t.Errorf("expected LastError cleared, got %q", mc.LastError)
		}
		updatedBytes, _ := os.ReadFile(mc.CertPath)
		if !bytes.Equal(updatedBytes, certV2.certPEM) {
			t.Errorf("cert file content was not updated to v2")
		}
	})

	t.Run("s3 and webdav signed head skip and sync", func(t *testing.T) {
		var (
			s3Heads atomic.Int32
			s3Gets  atomic.Int32
		)
		s3Cert := &atomic.Value{}
		s3Key := &atomic.Value{}
		s3ETag := &atomic.Value{}
		s3Cert.Store(certV1.certPEM)
		s3Key.Store(certV1.keyPEM)
		s3ETag.Store(`"s3-v1"`)

		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") || r.Header.Get("X-Amz-Date") == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			etag := s3ETag.Load().(string)
			w.Header().Set("ETag", etag)
			if r.Method == http.MethodHead {
				s3Heads.Add(1)
				w.WriteHeader(http.StatusOK)
				return
			}
			s3Gets.Add(1)
			switch r.URL.Path {
			case "/certs/example.com/fullchain.pem":
				_, _ = w.Write(s3Cert.Load().([]byte))
			case "/certs/example.com/privkey.pem":
				_, _ = w.Write(s3Key.Load().([]byte))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer s3Srv.Close()

		davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, pass, ok := r.BasicAuth()
			if !ok || user != "davuser" || pass != "davpass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("ETag", `"dav-v1"`)
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.Header.Get("If-None-Match") == `"dav-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			switch r.URL.Path {
			case "/dav/fullchain.pem":
				_, _ = w.Write(certV1.certPEM)
			case "/dav/privkey.pem":
				_, _ = w.Write(certV1.keyPEM)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer davSrv.Close()

		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		mgr := &Manager{
			ManagedDir: t.TempDir(),
			HTTPClient: s3Srv.Client(),
			Now:        func() time.Time { return now },
		}

		if _, err := mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
			Tag:        "r2-main",
			SourceType: "s3",
			Remote: state.ManagedCertRemote{
				Endpoint:      s3Srv.URL,
				Bucket:        "certs",
				Region:        "auto",
				CertKey:       "example.com/fullchain.pem",
				KeyKey:        "example.com/privkey.pem",
				AccessKey:     "test-ak",
				SecretKey:     "test-sk",
				AllowInsecure: true,
				PathStyle:     true,
			},
		}); err != nil {
			t.Fatalf("ImportRemote s3 failed: %v", err)
		}
		if _, err := mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
			Tag:        "dav-main",
			SourceType: "webdav",
			Remote: state.ManagedCertRemote{
				Endpoint:      davSrv.URL + "/dav",
				CertKey:       "fullchain.pem",
				KeyKey:        "privkey.pem",
				AccessKey:     "davuser",
				SecretKey:     "davpass",
				AllowInsecure: true,
			},
		}); err != nil {
			t.Fatalf("ImportRemote webdav failed: %v", err)
		}

		// SyncAll：S3 走 HEAD 跳过无 GET，WebDAV HEAD 405 回退 GET 304 跳过。
		s3GetsBefore := s3Gets.Load()
		results := mgr.SyncAll(context.Background(), st, SyncOptions{})
		if len(results) != 2 {
			t.Fatalf("expected 2 results, got %d", len(results))
		}
		for _, r := range results {
			if r.Err != nil || !r.Skipped || r.Changed {
				t.Errorf("expected skipped result, got %+v", r)
			}
		}
		if s3Heads.Load() < 2 {
			t.Errorf("expected signed HEAD requests to S3, got %d", s3Heads.Load())
		}
		if s3Gets.Load() != s3GetsBefore {
			t.Errorf("expected zero S3 GETs on matching ETag")
		}

		// 将 S3 证书绑定到 Hysteria2 后，远端推 Ed25519 必须被拦截且磁盘保留旧证。
		if err := mgr.Bind(st, "hysteria2", "r2-main"); err != nil {
			t.Fatalf("Bind hysteria2 failed: %v", err)
		}
		mc := findManagedCert(st, "r2-main")
		origBytes, _ := os.ReadFile(mc.CertPath)

		s3Cert.Store(certEd25519.certPEM)
		s3Key.Store(certEd25519.keyPEM)
		s3ETag.Store(`"s3-ed25519"`)
		_, err = mgr.SyncOne(context.Background(), st, "r2-main", SyncOptions{})
		assertAppErrorCode(t, err, "cert_ed25519_forbidden")

		afterBytes, _ := os.ReadFile(mc.CertPath)
		if !bytes.Equal(origBytes, afterBytes) {
			t.Fatalf("existing cert file overwritten by rejected Ed25519 cert")
		}
	})

	t.Run("per-cert allow_insecure and path_style persist for sync", func(t *testing.T) {
		var (
			gotPaths       []string
			gotHosts       []string
			headCalls      atomic.Int32
			getCalls       atomic.Int32
			certETag       atomic.Value
			keyETag        atomic.Value
			currentCertPEM atomic.Value
			currentKeyPEM  atomic.Value
		)
		certETag.Store(`"ts-c-v1"`)
		keyETag.Store(`"ts-k-v1"`)
		currentCertPEM.Store(certV1.certPEM)
		currentKeyPEM.Store(certV1.keyPEM)

		rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			gotPaths = append(gotPaths, req.URL.Path)
			gotHosts = append(gotHosts, req.URL.Host)
			isKey := strings.HasSuffix(req.URL.Path, "privkey.pem")
			etag := certETag.Load().(string)
			body := currentCertPEM.Load().([]byte)
			if isKey {
				etag = keyETag.Load().(string)
				body = currentKeyPEM.Load().([]byte)
			}
			header := make(http.Header)
			header.Set("ETag", etag)
			if req.Method == http.MethodHead {
				headCalls.Add(1)
				if req.Header.Get("If-None-Match") == etag {
					return &http.Response{StatusCode: http.StatusNotModified, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			getCalls.Add(1)
			if inm := req.Header.Get("If-None-Match"); inm != "" && inm == etag {
				return &http.Response{StatusCode: http.StatusNotModified, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(body))}, nil
		})

		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		// 仅通过单证 Remote.AllowInsecure / PathStyle 显式控制行为。
		mgr := &Manager{
			ManagedDir: t.TempDir(),
			HTTPClient: &http.Client{Transport: rt},
			Now:        func() time.Time { return now },
		}

		// 1. Tailscale 内网 HTTP S3 导入并通过 state.json 持久化往返后，无需重新传参即可持续 SyncOne。
		if _, err := mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
			Tag:        "tailscale-s3",
			SourceType: "s3",
			Remote: state.ManagedCertRemote{
				Endpoint:      "http://100.113.199.8:9000",
				Bucket:        "certs",
				Region:        "auto",
				CertKey:       "site/fullchain.pem",
				KeyKey:        "site/privkey.pem",
				AccessKey:     "ak",
				SecretKey:     "sk",
				AllowInsecure: true,
				PathStyle:     true,
			},
		}); err != nil {
			t.Fatalf("ImportRemote tailscale-s3 failed: %v", err)
		}
		store := state.NewStore(filepath.Join(t.TempDir(), "state.json"))
		if err := store.Save(st); err != nil {
			t.Fatalf("save state: %v", err)
		}
		stReloaded, err := store.Load()
		if err != nil {
			t.Fatalf("reload state: %v", err)
		}
		// ETag 未变：走 HEAD 304 跳过，零 GET。
		getsBefore := getCalls.Load()
		syncRes, err := mgr.SyncOne(context.Background(), stReloaded, "tailscale-s3", SyncOptions{})
		if err != nil || !syncRes.Skipped || syncRes.Changed {
			t.Fatalf("SyncOne tailscale-s3 expected skipped without error, got res=%+v err=%v", syncRes, err)
		}
		if getCalls.Load() != getsBefore {
			t.Errorf("expected zero GET on 304 skip, delta=%d", getCalls.Load()-getsBefore)
		}
		if len(gotPaths) == 0 || gotPaths[0] != "/certs/site/fullchain.pem" || gotHosts[0] != "100.113.199.8:9000" {
			t.Errorf("unexpected tailscale path-style request: hosts=%v paths=%v", gotHosts, gotPaths)
		}

		// 单侧 304 补拉配对校验：仅更新 key ETag 并同时切到配对的 certV2/keyV2，
		// 模拟 cert 侧先返回 304、key 侧返回 200 后，fetcher 应无条件补拉 cert 并完成配对更新。
		var certGetCount atomic.Int32
		var keyGetCount atomic.Int32
		partialRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			isKey := strings.HasSuffix(req.URL.Path, "privkey.pem")
			header := make(http.Header)
			if req.Method == http.MethodHead {
				if isKey {
					header.Set("ETag", `"ts-k-v2"`)
					return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
				}
				header.Set("ETag", `"ts-c-v1"`)
				return &http.Response{StatusCode: http.StatusNotModified, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			if isKey {
				keyGetCount.Add(1)
				header.Set("ETag", `"ts-k-v2"`)
				return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(certV2.keyPEM))}, nil
			}
			n := certGetCount.Add(1)
			if n == 1 && req.Header.Get("If-None-Match") == `"ts-c-v1"` {
				header.Set("ETag", `"ts-c-v1"`)
				return &http.Response{StatusCode: http.StatusNotModified, Header: header, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			header.Set("ETag", `"ts-c-v2"`)
			return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(bytes.NewReader(certV2.certPEM))}, nil
		})
		mgrPartial := &Manager{
			ManagedDir: mgr.ManagedDir,
			HTTPClient: &http.Client{Transport: partialRT},
			Now:        func() time.Time { return now },
		}
		partialRes, err := mgrPartial.SyncOne(context.Background(), stReloaded, "tailscale-s3", SyncOptions{})
		if err != nil || !partialRes.Changed {
			t.Fatalf("expected partial 304 refetch to succeed and update, got res=%+v err=%v", partialRes, err)
		}
		if certGetCount.Load() != 2 || keyGetCount.Load() != 1 {
			t.Errorf("expected cert GET=2 (304 then refetch) and key GET=1, got cert=%d key=%d", certGetCount.Load(), keyGetCount.Load())
		}
		mc := findManagedCert(stReloaded, "tailscale-s3")
		updatedCert, _ := os.ReadFile(mc.CertPath)
		if !bytes.Equal(updatedCert, certV2.certPEM) {
			t.Errorf("expected persisted cert updated to v2 after partial 304 refetch")
		}

		// 2. 公有云域名显式 PathStyle=true 时，ImportRemote 与 SyncOne 均保持路径风格。
		gotPaths = nil
		gotHosts = nil
		if _, err := mgr.ImportRemote(context.Background(), stReloaded, ImportRemoteOptions{
			Tag:        "aws-pathstyle",
			SourceType: "s3",
			Remote: state.ManagedCertRemote{
				Endpoint:  "https://s3.us-east-1.amazonaws.com",
				Bucket:    "certs",
				Region:    "us-east-1",
				CertKey:   "site/fullchain.pem",
				KeyKey:    "site/privkey.pem",
				AccessKey: "ak",
				SecretKey: "sk",
				PathStyle: true,
			},
		}); err != nil {
			t.Fatalf("ImportRemote aws-pathstyle failed: %v", err)
		}
		if len(gotPaths) == 0 || gotPaths[0] != "/certs/site/fullchain.pem" || gotHosts[0] != "s3.us-east-1.amazonaws.com" {
			t.Errorf("expected explicit path-style on aws endpoint, got hosts=%v paths=%v", gotHosts, gotPaths)
		}
	})

	t.Run("remote fetch errors include root cause without leaking secret", func(t *testing.T) {
		const secret = "super-secret-key-do-not-leak"
		const rootCauseDNS = "dial tcp: lookup rustfs.llz.asia: no such host"
		const rootCauseRefused = "dial tcp 100.113.199.8:9000: connect: connection refused"
		const rootCauseRead = "unexpected EOF while reading body"

		cases := []struct {
			name      string
			etag      string
			wantCode  string
			wantCause string
			rt        roundTripFunc
		}{
			{
				name:      "head request dns error",
				etag:      `"v1"|"v1"`,
				wantCode:  "cert_fetch_failed",
				wantCause: rootCauseDNS,
				rt: func(req *http.Request) (*http.Response, error) {
					return nil, errors.New(rootCauseDNS)
				},
			},
			{
				name:      "get request connection refused",
				etag:      "",
				wantCode:  "cert_fetch_failed",
				wantCause: rootCauseRefused,
				rt: func(req *http.Request) (*http.Response, error) {
					return nil, errors.New(rootCauseRefused)
				},
			},
			{
				name:      "get http 403",
				etag:      "",
				wantCode:  "cert_fetch_http_status",
				wantCause: "403",
				rt: func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusForbidden,
						Header:     make(http.Header),
						Body:       io.NopCloser(bytes.NewReader(nil)),
					}, nil
				},
			},
			{
				name:      "get http 404",
				etag:      "",
				wantCode:  "cert_fetch_http_status",
				wantCause: "404",
				rt: func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusNotFound,
						Header:     make(http.Header),
						Body:       io.NopCloser(bytes.NewReader(nil)),
					}, nil
				},
			},
			{
				name:      "get body read error",
				etag:      "",
				wantCode:  "cert_fetch_read_failed",
				wantCause: rootCauseRead,
				rt: func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(errReader{err: errors.New(rootCauseRead)}),
					}, nil
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f, err := NewFetcher("s3", FetchOptions{
					HTTPClient: &http.Client{Transport: tc.rt},
				})
				if err != nil {
					t.Fatalf("NewFetcher: %v", err)
				}
				_, err = f.Fetch(context.Background(), FetchRequest{
					ExistingETag: tc.etag,
					Cert: state.ManagedCert{
						SourceType: "s3",
						Remote: &state.ManagedCertRemote{
							Endpoint:  "https://rustfs.llz.asia",
							Bucket:    "certs",
							Region:    "auto",
							CertKey:   "fullchain.pem",
							KeyKey:    "privkey.pem",
							AccessKey: "test-ak",
							SecretKey: secret,
						},
					},
				})
				assertAppErrorCode(t, err, tc.wantCode)
				var appErr *app.AppError
				if !errors.As(err, &appErr) {
					t.Fatalf("expected *app.AppError, got %T", err)
				}
				if !strings.Contains(appErr.Message, tc.wantCause) {
					t.Errorf("Message %q missing root cause %q", appErr.Message, tc.wantCause)
				}
				if strings.Contains(appErr.Error(), secret) || strings.Contains(appErr.Message, "Authorization") {
					t.Errorf("error leaked sensitive credential: %q", appErr.Error())
				}
			})
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type errReader struct {
	err error
}

func (r errReader) Read([]byte) (int, error) {
	return 0, r.err
}

func TestLocalModesBindingsWarningsAndRemoveProtection(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	extDir := t.TempDir()
	managedDir := t.TempDir()

	writePair := func(prefix string, pair testCertPair) (string, string) {
		c := filepath.Join(extDir, prefix+".pem")
		k := filepath.Join(extDir, prefix+".key")
		if err := os.WriteFile(c, pair.certPEM, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(k, pair.keyPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		return c, k
	}

	expSoon := makeTestCert(t, "ecdsa-p256", "soon.example.com", now.Add(-24*time.Hour), now.Add(10*24*time.Hour))
	renewed := makeTestCert(t, "ecdsa-p256", "soon.example.com", now.Add(-time.Hour), now.Add(90*24*time.Hour))
	edPair := makeTestCert(t, "ed25519", "ed.example.com", now.Add(-time.Hour), now.Add(90*24*time.Hour))

	srcCert, srcKey := writePair("src", expSoon)
	refCert, refKey := writePair("ref", expSoon)
	edCert, edKey := writePair("ed", edPair)

	st, err := state.DefaultState()
	if err != nil {
		t.Fatalf("DefaultState: %v", err)
	}
	st.Certificates.Providers = []state.CertProvider{
		{Tag: "acme-main", Type: "acme", Domains: []string{"example.com"}, KeyType: "ecdsa-p256", Challenge: "http01"},
	}
	st.Subscription.Server.TLSMode = "self_signed"

	mgr := &Manager{
		ManagedDir: managedDir,
		Now:        func() time.Time { return now },
	}

	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag:      "local-copy",
		CertPath: srcCert,
		KeyPath:  srcKey,
		Mode:     "copy",
	}); err != nil {
		t.Fatalf("ImportLocal copy failed: %v", err)
	}
	copyEntry := findManagedCert(st, "local-copy")
	if !strings.HasPrefix(copyEntry.CertPath, managedDir) {
		t.Errorf("copy mode should store inside managedDir, got %s", copyEntry.CertPath)
	}

	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag:      "local-ref",
		CertPath: refCert,
		KeyPath:  refKey,
		Mode:     "reference",
	}); err != nil {
		t.Fatalf("ImportLocal reference failed: %v", err)
	}
	refEntry := findManagedCert(st, "local-ref")
	if refEntry.CertPath != refCert {
		t.Errorf("reference mode should keep external path, got %s want %s", refEntry.CertPath, refCert)
	}

	// Ed25519 本地导入允许（未绑 Hysteria2），但绑定到 Hysteria2 时必须拦截。
	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag:      "ed-cert",
		CertPath: edCert,
		KeyPath:  edKey,
		Mode:     "copy",
	}); err != nil {
		t.Fatalf("ImportLocal ed25519 failed: %v", err)
	}
	err = mgr.Bind(st, "hysteria2", "ed-cert")
	assertAppErrorCode(t, err, "cert_ed25519_forbidden")

	for _, tc := range []struct {
		ref      string
		wantKind string
	}{
		{"self_signed", "self_signed"},
		{"acme-main", "provider"},
		{"local-copy", "managed"},
	} {
		r, err := mgr.ResolveCertRef(st, tc.ref)
		if err != nil {
			t.Fatalf("ResolveCertRef(%s): %v", tc.ref, err)
		}
		if r.Kind != tc.wantKind {
			t.Errorf("ResolveCertRef(%s).Kind = %q, want %q", tc.ref, r.Kind, tc.wantKind)
		}
	}
	_, err = mgr.ResolveCertRef(st, "missing-tag")
	assertAppErrorCode(t, err, "cert_ref_not_found")

	statuses := mgr.ListStatus(st)
	var foundSoon bool
	for _, s := range statuses {
		if s.Tag == "local-copy" {
			foundSoon = true
			if !s.ExpiringSoon || s.Expired || s.DaysRemaining != 10 {
				t.Errorf("unexpected expiring status for local-copy: %+v", s)
			}
		}
	}
	if !foundSoon {
		t.Fatalf("local-copy missing from ListStatus")
	}

	// 外部续期后 SyncOne：copy 模式拷贝新文件，reference 模式仅更新元数据。
	if err := os.WriteFile(srcCert, renewed.certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcKey, renewed.keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refCert, renewed.certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refKey, renewed.keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	copySync, err := mgr.SyncOne(context.Background(), st, "local-copy", SyncOptions{})
	if err != nil || !copySync.Changed {
		t.Fatalf("copy SyncOne failed: res=%+v err=%v", copySync, err)
	}
	copyEntry = findManagedCert(st, "local-copy")
	gotCopied, _ := os.ReadFile(copyEntry.CertPath)
	if !bytes.Equal(gotCopied, renewed.certPEM) {
		t.Errorf("copy mode did not copy renewed cert")
	}

	refSync, err := mgr.SyncOne(context.Background(), st, "local-ref", SyncOptions{})
	if err != nil || !refSync.Changed {
		t.Fatalf("reference SyncOne failed: res=%+v err=%v", refSync, err)
	}
	refEntry = findManagedCert(st, "local-ref")
	if refEntry.SHA256 != refSync.SHA256 {
		t.Errorf("reference metadata SHA256 not updated: got %q want %q", refEntry.SHA256, refSync.SHA256)
	}

	if err := mgr.Bind(st, "hysteria2", "local-copy"); err != nil {
		t.Fatalf("Bind hysteria2 local-copy failed: %v", err)
	}
	if !mgr.IsBoundToHysteria2(st, "local-copy") {
		t.Errorf("IsBoundToHysteria2 should be true")
	}
	err = mgr.Remove(st, "local-copy", false)
	assertAppErrorCode(t, err, "cert_in_use")

	err = mgr.Remove(st, "self_signed", false)
	assertAppErrorCode(t, err, "cert_builtin_protected")

	// sub-server 绑定托管证书应切换 tls_mode 为 cert_ref 并记录 cert_ref，且受删除引用保护。
	if err := mgr.Bind(st, "sub-server", "local-copy"); err != nil {
		t.Fatalf("Bind sub-server local-copy failed: %v", err)
	}
	if st.Subscription.Server.TLSMode != "cert_ref" || st.Subscription.Server.CertRef != "local-copy" {
		t.Errorf("unexpected sub-server cert binding: mode=%q ref=%q", st.Subscription.Server.TLSMode, st.Subscription.Server.CertRef)
	}
	if targets := mgr.BoundTargets(st, "local-copy"); !contains(targets, "sub-server") {
		t.Errorf("expected sub-server in BoundTargets(local-copy), got %v", targets)
	}
	err = mgr.Bind(st, "sub-server", "acme-main")
	assertAppErrorCode(t, err, "cert_sub_server_provider_unsupported")
	if err := mgr.Bind(st, "sub-server", "self_signed"); err != nil {
		t.Fatalf("Bind sub-server self_signed failed: %v", err)
	}
	if targets := mgr.BoundTargets(st, "self_signed"); !contains(targets, "sub-server") {
		t.Errorf("expected sub-server in BoundTargets(self_signed), got %v", targets)
	}
	// EnabledBoundTargets 仅返回当前处于启用状态的目标（如禁用的 naive 不应出现）。
	st.Protocols.Naive.Enabled = false
	st.Protocols.Naive.CertRef = "local-copy"
	if allTargets := mgr.BoundTargets(st, "local-copy"); !contains(allTargets, "naive") {
		t.Errorf("expected disabled naive in BoundTargets(local-copy), got %v", allTargets)
	}
	if activeTargets := mgr.EnabledBoundTargets(st, "local-copy"); contains(activeTargets, "naive") {
		t.Errorf("disabled naive must not appear in EnabledBoundTargets(local-copy), got %v", activeTargets)
	}
	st.Protocols.Naive.CertRef = ""

	// force 删除应清空悬空 cert_ref。
	if err := mgr.Bind(st, "sub-server", "local-copy"); err != nil {
		t.Fatalf("re-bind sub-server local-copy failed: %v", err)
	}
	if err := mgr.Remove(st, "local-copy", true); err != nil {
		t.Fatalf("force Remove failed: %v", err)
	}
	if st.Protocols.Hysteria2.CertRef != "" {
		t.Errorf("expected hysteria2.cert_ref cleared after force remove, got %q", st.Protocols.Hysteria2.CertRef)
	}
	if st.Subscription.Server.CertRef != "" || st.Subscription.Server.TLSMode != "none" {
		t.Errorf("expected sub-server cert_ref cleared and tls_mode reset to none, got mode=%q ref=%q", st.Subscription.Server.TLSMode, st.Subscription.Server.CertRef)
	}
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func makeTestCA(t *testing.T, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		t.Fatalf("generate CA serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Test Root CA"},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	return caCert, caKey
}

func makeCASignedCert(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, dnsNames []string, notBefore, notAfter time.Time) testCertPair {
	t.Helper()
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		t.Fatalf("generate leaf serial: %v", err)
	}
	cn := ""
	if len(dnsNames) > 0 {
		cn = dnsNames[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		DNSNames:              dnsNames,
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA-signed leaf cert: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse leaf cert: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatalf("marshal leaf key: %v", err)
	}
	return testCertPair{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		leaf:    leaf,
	}
}

func TestIsSelfSignedDetection(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	caCert, caKey := makeTestCA(t, now)

	selfGen, err := GenerateSelfSignedPEM("gen.local", 90, now)
	if err != nil {
		t.Fatalf("GenerateSelfSignedPEM: %v", err)
	}
	selfGenBlock, _ := pem.Decode(selfGen.CertPEM)
	selfGenLeaf, err := x509.ParseCertificate(selfGenBlock.Bytes)
	if err != nil {
		t.Fatalf("parse selfGen leaf: %v", err)
	}

	cases := []struct {
		name string
		pair testCertPair
		want bool
	}{
		{
			name: "GenerateSelfSignedPEM product",
			pair: testCertPair{certPEM: selfGen.CertPEM, keyPEM: selfGen.KeyPEM, leaf: selfGenLeaf},
			want: true,
		},
		{
			name: "self-signed ECDSA P-256",
			pair: makeTestCert(t, "ecdsa-p256", "self.example.com", now.Add(-time.Hour), now.Add(30*24*time.Hour)),
			want: true,
		},
		{
			name: "self-signed RSA 2048",
			pair: makeTestCert(t, "rsa-2048", "self-rsa.example.com", now.Add(-time.Hour), now.Add(30*24*time.Hour)),
			want: true,
		},
		{
			name: "CA-signed single domain",
			pair: makeCASignedCert(t, caCert, caKey, []string{"node1.llz.asia"}, now.Add(-time.Hour), now.Add(90*24*time.Hour)),
			want: false,
		},
		{
			name: "CA-signed wildcard domain",
			pair: makeCASignedCert(t, caCert, caKey, []string{"*.llz.asia"}, now.Add(-time.Hour), now.Add(90*24*time.Hour)),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := ParseAndInspectAt(tc.pair.certPEM, tc.pair.keyPEM, now)
			if err != nil {
				t.Fatalf("ParseAndInspectAt failed: %v", err)
			}
			if info.IsSelfSigned != tc.want {
				t.Errorf("IsSelfSigned = %v, want %v", info.IsSelfSigned, tc.want)
			}
			if got := IsSelfSignedCert(tc.pair.leaf); got != tc.want {
				t.Errorf("IsSelfSignedCert = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestManagedCertDomainAndCAImport(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	caCert, caKey := makeTestCA(t, now)
	wildcard := makeCASignedCert(t, caCert, caKey, []string{"*.llz.asia"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	single := makeCASignedCert(t, caCert, caKey, []string{"single.llz.asia"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	selfSigned := makeTestCert(t, "ecdsa-p256", "self.local", now.Add(-time.Hour), now.Add(90*24*time.Hour))

	srcDir := t.TempDir()
	writePair := func(name string, p testCertPair) (string, string) {
		cp := filepath.Join(srcDir, name+".pem")
		kp := filepath.Join(srcDir, name+".key")
		if err := os.WriteFile(cp, p.certPEM, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kp, p.keyPEM, 0o600); err != nil {
			t.Fatal(err)
		}
		return cp, kp
	}
	wcCert, wcKey := writePair("wc", wildcard)
	sgCert, sgKey := writePair("sg", single)
	ssCert, ssKey := writePair("ss", selfSigned)

	st, err := state.DefaultState()
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{ManagedDir: t.TempDir(), Now: func() time.Time { return now }}

	// 通配符 CA 证书 + 显式匹配域名 -> 成功写入 Domain + CAIssued=true。
	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag: "wc-ok", CertPath: wcCert, KeyPath: wcKey, Mode: "copy", Domain: " oracle-micro1.llz.asia ",
	}); err != nil {
		t.Fatalf("ImportLocal wildcard matching domain failed: %v", err)
	}
	mc := findManagedCert(st, "wc-ok")
	if mc == nil || mc.Domain != "oracle-micro1.llz.asia" || !mc.CAIssued {
		t.Fatalf("unexpected wc-ok managed cert: %+v", mc)
	}

	// 通配符 CA 证书 + 不匹配域名 -> 严格报错 cert_domain_mismatch 且不写入状态。
	_, err = mgr.ImportLocal(st, ImportLocalOptions{
		Tag: "wc-bad", CertPath: wcCert, KeyPath: wcKey, Mode: "copy", Domain: "other.example.com",
	})
	assertAppErrorCode(t, err, "cert_domain_mismatch")
	if findManagedCert(st, "wc-bad") != nil {
		t.Fatalf("mismatched domain cert must not be persisted")
	}

	// 通配符 CA 证书未传 Domain -> 严格返回 cert_domain_required 且不写入状态。
	_, err = mgr.ImportLocal(st, ImportLocalOptions{
		Tag: "wc-empty", CertPath: wcCert, KeyPath: wcKey, Mode: "copy",
	})
	assertAppErrorCode(t, err, "cert_domain_required")
	if findManagedCert(st, "wc-empty") != nil {
		t.Fatalf("wildcard cert without domain must not be persisted")
	}

	// 单域名 CA 证书未传 Domain -> 自动派生 Domain 且 CAIssued=true。
	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag: "sg-auto", CertPath: sgCert, KeyPath: sgKey, Mode: "copy",
	}); err != nil {
		t.Fatalf("ImportLocal single domain failed: %v", err)
	}
	if mc := findManagedCert(st, "sg-auto"); mc == nil || mc.Domain != "single.llz.asia" || !mc.CAIssued {
		t.Fatalf("unexpected sg-auto managed cert: %+v", mc)
	}

	// 自签托管证书 -> CAIssued=false。
	if _, err := mgr.ImportLocal(st, ImportLocalOptions{
		Tag: "ss-managed", CertPath: ssCert, KeyPath: ssKey, Mode: "copy",
	}); err != nil {
		t.Fatalf("ImportLocal self-signed failed: %v", err)
	}
	if mc := findManagedCert(st, "ss-managed"); mc == nil || mc.CAIssued || mc.Domain != "self.local" {
		t.Fatalf("unexpected ss-managed cert: %+v", mc)
	}
}

func TestSyncOneNotAfterBackfillAndDomainGuard(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	caCert, caKey := makeTestCA(t, now)
	v1 := makeCASignedCert(t, caCert, caKey, []string{"*.llz.asia"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	wrongDomain := makeCASignedCert(t, caCert, caKey, []string{"*.other.example"}, now.Add(-time.Hour), now.Add(150*24*time.Hour))
	v2 := makeCASignedCert(t, caCert, caKey, []string{"*.llz.asia"}, now.Add(-time.Hour), now.Add(180*24*time.Hour))

	var (
		certBody atomic.Value
		keyBody  atomic.Value
		etagCert atomic.Value
		etagKey  atomic.Value
	)
	certBody.Store(v1.certPEM)
	keyBody.Store(v1.keyPEM)
	etagCert.Store(`"c1"`)
	etagKey.Store(`"k1"`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		var etag string
		switch r.URL.Path {
		case "/fullchain.pem":
			body = certBody.Load().([]byte)
			etag = etagCert.Load().(string)
		case "/privkey.pem":
			body = keyBody.Load().([]byte)
			etag = etagKey.Load().(string)
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	st, err := state.DefaultState()
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{
		ManagedDir: t.TempDir(),
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return now },
	}

	// 远端通配符 CA 证书未传 Domain -> 严格返回 cert_domain_required。
	_, err = mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
		Tag:        "le-wildcard-missing-domain",
		SourceType: "http",
		Remote: state.ManagedCertRemote{
			Endpoint:      srv.URL,
			CertKey:       "fullchain.pem",
			KeyKey:        "privkey.pem",
			AllowInsecure: true,
		},
	})
	assertAppErrorCode(t, err, "cert_domain_required")

	if _, err := mgr.ImportRemote(context.Background(), st, ImportRemoteOptions{
		Tag:        "le-wildcard",
		SourceType: "http",
		Domain:     "oracle-micro1.llz.asia",
		Remote: state.ManagedCertRemote{
			Endpoint:      srv.URL,
			CertKey:       "fullchain.pem",
			KeyKey:        "privkey.pem",
			AllowInsecure: true,
		},
	}); err != nil {
		t.Fatalf("ImportRemote failed: %v", err)
	}
	mc := findManagedCert(st, "le-wildcard")
	if !mc.CAIssued || mc.Domain != "oracle-micro1.llz.asia" {
		t.Fatalf("expected CAIssued=true and Domain set, got %+v", mc)
	}

	// 1. etag_unchanged 跳过时必须回填既有 NotAfter（严禁零值 0001-01-01）。
	skipRes, err := mgr.SyncOne(context.Background(), st, "le-wildcard", SyncOptions{})
	if err != nil {
		t.Fatalf("SyncOne skip failed: %v", err)
	}
	if !skipRes.Skipped || skipRes.Reason != "etag_unchanged" {
		t.Fatalf("expected etag_unchanged skip, got %+v", skipRes)
	}
	wantNotAfter := v1.leaf.NotAfter.UTC().Truncate(time.Second)
	if skipRes.NotAfter.IsZero() || !skipRes.NotAfter.Equal(wantNotAfter) {
		t.Fatalf("skipRes.NotAfter = %v, want %v", skipRes.NotAfter, wantNotAfter)
	}

	// 2. 新证书不覆盖已绑定的 mc.Domain 时拒绝覆盖并保护磁盘现有证书。
	origBytes, _ := os.ReadFile(mc.CertPath)
	certBody.Store(wrongDomain.certPEM)
	keyBody.Store(wrongDomain.keyPEM)
	etagCert.Store(`"c-wrong"`)
	etagKey.Store(`"k-wrong"`)
	_, err = mgr.SyncOne(context.Background(), st, "le-wildcard", SyncOptions{})
	assertAppErrorCode(t, err, "cert_domain_mismatch")
	afterBytes, _ := os.ReadFile(mc.CertPath)
	if !bytes.Equal(origBytes, afterBytes) {
		t.Fatalf("disk cert must remain untouched when domain mismatch")
	}
	if mc.LastError == "" {
		t.Fatalf("expected LastError set on domain mismatch")
	}

	// 3. 新证书仍覆盖 mc.Domain 时原子更新并保持 CAIssued=true。
	certBody.Store(v2.certPEM)
	keyBody.Store(v2.keyPEM)
	etagCert.Store(`"c2"`)
	etagKey.Store(`"k2"`)
	okRes, err := mgr.SyncOne(context.Background(), st, "le-wildcard", SyncOptions{})
	if err != nil || !okRes.Changed {
		t.Fatalf("SyncOne v2 failed: res=%+v err=%v", okRes, err)
	}
	if !mc.CAIssued || mc.Domain != "oracle-micro1.llz.asia" || mc.LastError != "" {
		t.Fatalf("unexpected managed cert after v2 sync: %+v", mc)
	}
}

func TestCertSecurityAndLifecycleRemediation(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	t.Run("ValidateCert rejects future-dated NotBefore beyond 5m skew", func(t *testing.T) {
		future := &CertInfo{
			NotBefore:    now.Add(10 * time.Minute),
			NotAfter:     now.Add(24 * time.Hour),
			KeyAlgorithm: "ECDSA-P256",
		}
		assertAppErrorCode(t, ValidateCert(future, ValidateOptions{Now: now}), "cert_not_yet_valid")

		withinSkew := &CertInfo{
			NotBefore:    now.Add(3 * time.Minute),
			NotAfter:     now.Add(24 * time.Hour),
			KeyAlgorithm: "ECDSA-P256",
		}
		if err := ValidateCert(withinSkew, ValidateOptions{Now: now}); err != nil {
			t.Fatalf("expected 3m skew allowed, got %v", err)
		}
	})

	t.Run("forbidEd25519Binding fails closed on unreadable cert", func(t *testing.T) {
		mgr := NewManager()
		mgr.Now = func() time.Time { return now }
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Certificates.Managed = []state.ManagedCert{{
			Tag:      "broken",
			Mode:     "reference",
			CertPath: filepath.Join(t.TempDir(), "missing.pem"),
			KeyPath:  filepath.Join(t.TempDir(), "missing.key"),
		}}
		if err := mgr.Bind(st, "hysteria2", "broken"); err == nil {
			t.Fatalf("expected fail-closed error when binding unreadable cert to hysteria2")
		}
	})

	t.Run("SyncOne rejects copy-mode paths escaping managedDir", func(t *testing.T) {
		managedDir := filepath.Join(t.TempDir(), "managed")
		outsideDir := t.TempDir()
		srcCert := filepath.Join(outsideDir, "src.pem")
		srcKey := filepath.Join(outsideDir, "src.key")
		pair, err := GenerateSelfSignedPEM("example.com", 30, now)
		if err != nil {
			t.Fatalf("gen cert: %v", err)
		}
		if err := writeCertPairAtomic(srcCert, pair.CertPEM, srcKey, pair.KeyPEM); err != nil {
			t.Fatalf("write src: %v", err)
		}

		mgr := NewManager()
		mgr.ManagedDir = managedDir
		mgr.Now = func() time.Time { return now }
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}
		st.Certificates.Managed = []state.ManagedCert{{
			Tag:        "evil",
			SourceType: "local",
			Mode:       "copy",
			CertPath:   filepath.Join(outsideDir, "escape.pem"),
			KeyPath:    filepath.Join(outsideDir, "escape.key"),
			Remote:     &state.ManagedCertRemote{CertKey: srcCert, KeyKey: srcKey},
		}}
		_, err = mgr.SyncOne(context.Background(), st, "evil", SyncOptions{Force: true})
		assertAppErrorCode(t, err, "cert_path_outside_managed")
	})

	t.Run("Remove clears disabled protocol refs and deletes copy files but keeps reference files", func(t *testing.T) {
		managedDir := filepath.Join(t.TempDir(), "managed")
		extDir := t.TempDir()
		pair, err := GenerateSelfSignedPEM("example.com", 30, now)
		if err != nil {
			t.Fatalf("gen cert: %v", err)
		}
		extCert := filepath.Join(extDir, "ext.pem")
		extKey := filepath.Join(extDir, "ext.key")
		if err := writeCertPairAtomic(extCert, pair.CertPEM, extKey, pair.KeyPEM); err != nil {
			t.Fatalf("write ext: %v", err)
		}

		mgr := NewManager()
		mgr.ManagedDir = managedDir
		mgr.Now = func() time.Time { return now }
		st, err := state.DefaultState()
		if err != nil {
			t.Fatalf("DefaultState: %v", err)
		}

		if _, err := mgr.ImportLocal(st, ImportLocalOptions{
			Tag:      "  copied  ",
			CertPath: extCert,
			KeyPath:  extKey,
			Mode:     "copy",
		}); err != nil {
			t.Fatalf("ImportLocal copy: %v", err)
		}
		copiedCert := st.Certificates.Managed[0].CertPath
		copiedKey := st.Certificates.Managed[0].KeyPath
		st.Protocols.AnyTLS.Enabled = false
		st.Protocols.AnyTLS.CertRef = "copied"

		if err := mgr.Remove(st, " copied ", false); err != nil {
			t.Fatalf("Remove copy: %v", err)
		}
		if st.Protocols.AnyTLS.CertRef != "" {
			t.Fatalf("expected disabled protocol CertRef cleared, got %q", st.Protocols.AnyTLS.CertRef)
		}
		if _, err := os.Stat(copiedCert); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected managed cert removed, err=%v", err)
		}
		if _, err := os.Stat(copiedKey); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected managed key removed, err=%v", err)
		}

		if _, err := mgr.ImportLocal(st, ImportLocalOptions{
			Tag:      "refcert",
			CertPath: extCert,
			KeyPath:  extKey,
			Mode:     "reference",
		}); err != nil {
			t.Fatalf("ImportLocal reference: %v", err)
		}
		if err := mgr.Remove(st, "refcert", false); err != nil {
			t.Fatalf("Remove reference: %v", err)
		}
		if _, err := os.Stat(extCert); err != nil {
			t.Fatalf("reference mode external cert must NOT be deleted: %v", err)
		}
	})

	t.Run("S3 bucket prefix collision, dotted bucket HTTPS path style, and trimmed keys", func(t *testing.T) {
		gotS3, err := BuildS3ObjectURL(S3Config{
			Endpoint: "https://s3.us-east-1.amazonaws.com",
			Bucket:   "s3",
		}, "cert.pem")
		if err != nil {
			t.Fatalf("BuildS3ObjectURL s3: %v", err)
		}
		if gotS3 != "https://s3.s3.us-east-1.amazonaws.com/cert.pem" {
			t.Fatalf("bucket=s3 collision URL = %q", gotS3)
		}

		gotCOS, err := BuildS3ObjectURL(S3Config{
			Endpoint: "https://cos.ap-guangzhou.myqcloud.com",
			Bucket:   "cos",
		}, "cert.pem")
		if err != nil {
			t.Fatalf("BuildS3ObjectURL cos: %v", err)
		}
		if gotCOS != "https://cos.cos.ap-guangzhou.myqcloud.com/cert.pem" {
			t.Fatalf("bucket=cos collision URL = %q", gotCOS)
		}

		gotDotted, err := BuildS3ObjectURL(S3Config{
			Endpoint: "https://s3.us-east-1.amazonaws.com",
			Bucket:   "my.dotted.bucket",
		}, "cert.pem")
		if err != nil {
			t.Fatalf("BuildS3ObjectURL dotted: %v", err)
		}
		if gotDotted != "https://s3.us-east-1.amazonaws.com/my.dotted.bucket/cert.pem" {
			t.Fatalf("dotted bucket HTTPS must force path-style, got %q", gotDotted)
		}

		req, err := NewS3Request(context.Background(), http.MethodGet, S3Config{
			Endpoint:  "https://s3.us-east-1.amazonaws.com",
			Bucket:    "my-certs",
			AccessKey: "  AKID  ",
			SecretKey: "  SECRET  ",
		}, "cert.pem", now, nil)
		if err != nil {
			t.Fatalf("NewS3Request: %v", err)
		}
		if !strings.Contains(req.Header.Get("Authorization"), "Credential=AKID/") {
			t.Fatalf("expected trimmed access key in Authorization, got %q", req.Header.Get("Authorization"))
		}
	})

	t.Run("httpFetcher blocks https->http downgrade and strips Authorization cross-host", func(t *testing.T) {
		var sawAuthOnOther string
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case "https://origin.example/cert.pem":
				resp := &http.Response{StatusCode: http.StatusFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
				resp.Header.Set("Location", "http://origin.example/cert.pem")
				return resp, nil
			case "https://cross.example/cert.pem":
				resp := &http.Response{StatusCode: http.StatusFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
				resp.Header.Set("Location", "https://cdn.example/cert.pem")
				return resp, nil
			case "https://cdn.example/cert.pem":
				sawAuthOnOther = r.Header.Get("Authorization")
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("CERT"))}, nil
			case "https://cross.example/key.pem":
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("KEY"))}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})
		fetcher, err := NewFetcher("http", FetchOptions{HTTPClient: &http.Client{Transport: rt}})
		if err != nil {
			t.Fatalf("NewFetcher: %v", err)
		}

		// Downgrade rejected even when allow_insecure is false.
		_, err = fetcher.Fetch(context.Background(), FetchRequest{
			Force: true,
			Cert: state.ManagedCert{Remote: &state.ManagedCertRemote{
				Endpoint:  "https://origin.example",
				CertKey:   "cert.pem",
				KeyKey:    "key.pem",
				SecretKey: "tok",
			}},
		})
		if err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("expected https->http downgrade rejection, got %v", err)
		}

		// Cross-host redirect strips Authorization.
		if _, err := fetcher.Fetch(context.Background(), FetchRequest{
			Force: true,
			Cert: state.ManagedCert{Remote: &state.ManagedCertRemote{
				Endpoint:  "https://cross.example",
				CertKey:   "cert.pem",
				KeyKey:    "key.pem",
				SecretKey: "tok",
			}},
		}); err != nil {
			t.Fatalf("cross-host fetch: %v", err)
		}
		if sawAuthOnOther != "" {
			t.Fatalf("Authorization leaked to cross-host redirect: %q", sawAuthOnOther)
		}
	})

	t.Run("s3Fetcher re-signs 307 redirects and rejects https->http and >3 hops", func(t *testing.T) {
		var auths []string
		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			auths = append(auths, r.URL.Host+":"+r.Header.Get("Authorization"))
			switch r.URL.String() {
			case "https://my-certs.s3.us-east-1.amazonaws.com/cert.pem":
				resp := &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
				resp.Header.Set("Location", "https://my-certs.s3.us-west-2.amazonaws.com/cert.pem")
				resp.Header.Set("x-amz-bucket-region", "us-west-2")
				return resp, nil
			case "https://my-certs.s3.us-west-2.amazonaws.com/cert.pem":
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("CERT"))}, nil
			case "https://my-certs.s3.us-east-1.amazonaws.com/key.pem":
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("KEY"))}, nil
			case "https://my-certs.s3.us-east-1.amazonaws.com/loop.pem":
				resp := &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
				resp.Header.Set("Location", "https://my-certs.s3.us-east-1.amazonaws.com/loop.pem")
				return resp, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})
		fetcher, err := NewFetcher("s3", FetchOptions{
			HTTPClient: &http.Client{Transport: rt},
			Now:        func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewFetcher s3: %v", err)
		}
		if _, err := fetcher.Fetch(context.Background(), FetchRequest{
			Force: true,
			Cert: state.ManagedCert{Remote: &state.ManagedCertRemote{
				Endpoint:  "https://s3.us-east-1.amazonaws.com",
				Bucket:    "my-certs",
				Region:    "us-east-1",
				AccessKey: "AK",
				SecretKey: "SK",
				CertKey:   "cert.pem",
				KeyKey:    "key.pem",
			}},
		}); err != nil {
			t.Fatalf("s3 redirect fetch: %v", err)
		}
		if len(auths) < 2 || !strings.Contains(auths[1], "my-certs.s3.us-west-2.amazonaws.com:") || !strings.Contains(auths[1], "/us-west-2/s3/aws4_request") {
			t.Fatalf("expected re-signed redirect with updated region, got %v", auths)
		}

		// Redirect loop capped at 3 hops.
		_, err = fetcher.Fetch(context.Background(), FetchRequest{
			Force: true,
			Cert: state.ManagedCert{Remote: &state.ManagedCertRemote{
				Endpoint:  "https://s3.us-east-1.amazonaws.com",
				Bucket:    "my-certs",
				Region:    "us-east-1",
				AccessKey: "AK",
				SecretKey: "SK",
				CertKey:   "loop.pem",
				KeyKey:    "key.pem",
			}},
		})
		assertAppErrorCode(t, err, "s3_too_many_redirects")
	})
}
