package state

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// DefaultRealitySNI 是经海外与纯国内无代理双端实测验证支持 TLSv1.3 + h2 的默认 Reality 伪装域名。
const DefaultRealitySNI = "learn.microsoft.com"

// DefaultState 生成包含主力 3 协议与合规随机凭据的默认初始状态。
func DefaultState() (*State, error) {
	apiSecret, err := RandomHex(16)
	if err != nil {
		return nil, fmt.Errorf("generate api secret: %w", err)
	}
	subToken, err := RandomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generate subscription token: %w", err)
	}
	vlessUUID, err := RandomUUID()
	if err != nil {
		return nil, fmt.Errorf("generate vless reality uuid: %w", err)
	}
	realityPriv, realityPub, err := GenerateRealityKeyPair()
	if err != nil {
		return nil, fmt.Errorf("generate reality keypair: %w", err)
	}
	shortID, err := RandomHex(8)
	if err != nil {
		return nil, fmt.Errorf("generate reality short id: %w", err)
	}
	hy2Password, err := RandomPassword(24)
	if err != nil {
		return nil, fmt.Errorf("generate hysteria2 password: %w", err)
	}
	hy2ObfsPassword, err := RandomPassword(24)
	if err != nil {
		return nil, fmt.Errorf("generate hysteria2 obfs password: %w", err)
	}
	anytlsPassword, err := RandomPassword(24)
	if err != nil {
		return nil, fmt.Errorf("generate anytls password: %w", err)
	}
	tuicUUID, err := RandomUUID()
	if err != nil {
		return nil, fmt.Errorf("generate tuic uuid: %w", err)
	}
	tuicPassword, err := RandomPassword(24)
	if err != nil {
		return nil, fmt.Errorf("generate tuic password: %w", err)
	}
	vmessUUID, err := RandomUUID()
	if err != nil {
		return nil, fmt.Errorf("generate vmess uuid: %w", err)
	}
	naiveUser, err := RandomHex(6)
	if err != nil {
		return nil, fmt.Errorf("generate naive username: %w", err)
	}
	naivePassword, err := RandomPassword(24)
	if err != nil {
		return nil, fmt.Errorf("generate naive password: %w", err)
	}
	stlsPassword, err := RandomBase64(16)
	if err != nil {
		return nil, fmt.Errorf("generate shadowtls password: %w", err)
	}
	ssPassword, err := RandomBase64(16)
	if err != nil {
		return nil, fmt.Errorf("generate ss2022 password: %w", err)
	}
	huUUID, err := RandomUUID()
	if err != nil {
		return nil, fmt.Errorf("generate vless httpupgrade uuid: %w", err)
	}

	return &State{
		SchemaVersion: CurrentSchemaVersion,
		Server: ServerConfig{
			PreferOutputIP: "v4",
			KTLSEnabled:    false,
		},
		Core: CoreConfig{
			Version:    "1.14.11",
			BinaryPath: "/usr/local/bin/sing-box",
			ConfigPath: "/etc/sing-box/config.json",
			API: CoreAPIConfig{
				Enabled:          true,
				Listen:           "127.0.0.1:9090",
				Secret:           apiSecret,
				DashboardEnabled: false,
			},
		},
		Certificates: CertificatesConfig{
			SelfSigned: SelfSignedCertConfig{
				CertPath: "/etc/sing-box-aio/certs/self.pem",
				KeyPath:  "/etc/sing-box-aio/certs/self.key",
				SNI:      "www.bing.com",
			},
			Providers: []CertProvider{},
			Managed:   []ManagedCert{},
			SyncSchedule: CertSyncSchedule{
				Enabled:        true,
				Interval:       "12h",
				WarnBeforeDays: 14,
			},
		},
		Protocols: ProtocolsConfig{
			VLESSReality: VLESSRealityConfig{
				Enabled:    true,
				Port:       443,
				UUID:       vlessUUID,
				SNI:        DefaultRealitySNI,
				PrivateKey: realityPriv,
				PublicKey:  realityPub,
				ShortID:    shortID,
			},
			Hysteria2: Hysteria2Config{
				Enabled:  true,
				Port:     18443,
				Password: hy2Password,
				CertRef:  "self_signed",
				Obfs: Hysteria2Obfs{
					Type:          "",
					Password:      hy2ObfsPassword,
					MinPacketSize: 0,
					MaxPacketSize: 0,
				},
				HopPorts:       []string{"20000:30000"},
				HopIntervalMax: "60s",
				BBRProfile:     "standard",
			},
			AnyTLS: AnyTLSConfig{
				Enabled:  true,
				Port:     28443,
				Password: anytlsPassword,
				CertRef:  "self_signed",
			},
			TUICv5: TUICv5Config{
				Enabled:    false,
				Port:       38443,
				UUID:       tuicUUID,
				Password:   tuicPassword,
				CertRef:    "self_signed",
				ExtraPorts: []int{},
			},
			VMessWS: VMessWSConfig{
				Enabled: false,
				Port:    8080,
				UUID:    vmessUUID,
				Path:    "/ws",
				TLS:     false,
			},
			Naive: NaiveConfig{
				Enabled:  false,
				Port:     48443,
				Username: naiveUser,
				Password: naivePassword,
				QUIC:     true,
			},
			ShadowTLSSS2022: ShadowTLSSS2022Config{
				Enabled:      false,
				Port:         58443,
				SNI:          "www.microsoft.com",
				STLSPassword: stlsPassword,
				SSMethod:     "2022-blake3-aes-128-gcm",
				SSPassword:   ssPassword,
			},
			VLESSHTTPUpgradeECH: VLESSHTTPUpgradeECHEntry{
				Enabled:    false,
				Port:       2053,
				UUID:       huUUID,
				Path:       "/hu",
				ECHEnabled: false,
			},
		},
		Tunnel: TunnelConfig{
			Cloudflared: CloudflaredConfig{
				Enabled:     false,
				Protocol:    "auto",
				PostQuantum: true,
				CDNAddress:  "cloudflare-ech.com",
			},
		},
		Routing: RoutingConfig{
			IPStrategy: "prefer_ipv4",
			Ruleset: RulesetConfig{
				Provider: "dustinwin",
				Mirror:   "github",
				CacheDir: "/var/lib/sing-box-aio/rulesets",
				Schedule: RulesetSchedule{
					Enabled:  true,
					Interval: "24h",
				},
			},
			ClientProfile: ClientProfile{
				Preset:      "balanced",
				BlockAds:    false,
				FinalPolicy: "proxy",
			},
			WARP: WARPConfig{
				Enabled:  false,
				Reserved: [3]int{0, 0, 0},
				Endpoint: "162.159.192.1:2408",
			},
			ExternalOutbounds: []ExternalOutbound{},
			ServerRules:       []ServerRule{},
			CustomRules:       []CustomRule{},
		},
		Subscription: SubscriptionConfig{
			Server: SubServerConfig{
				Enabled: true,
				Listen:  "0.0.0.0:39481",
				Token:   subToken,
				TLSMode: "none",
			},
			GitLab: GitLabConfig{
				Enabled: false,
				BaseURL: "https://gitlab.com",
				Branch:  "main",
			},
			Telegram: TelegramConfig{
				Enabled: false,
			},
		},
		CustomOverride: map[string]any{},
	}, nil
}

// RandomHex 生成 numBytes 字节的密码学安全随机十六进制字符串。
func RandomHex(numBytes int) (string, error) {
	if numBytes <= 0 {
		return "", fmt.Errorf("numBytes must be positive, got %d", numBytes)
	}
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// RandomBase64 生成 numBytes 字节的标准 Base64 随机字符串（适用于 SS2022 等密钥）。
func RandomBase64(numBytes int) (string, error) {
	if numBytes <= 0 {
		return "", fmt.Errorf("numBytes must be positive, got %d", numBytes)
	}
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// RandomPassword 生成指定长度的 URL 安全随机密码。
func RandomPassword(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("length must be positive, got %d", length)
	}
	byteLen := (length*6 + 7) / 8
	b := make([]byte, byteLen)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b)[:length], nil
}

// RandomUUID 生成符合 RFC 4122 的随机 UUIDv4。
func RandomUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("read random uuid bytes: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// GenerateRealityKeyPair 生成兼容 sing-box Reality 的 X25519 密钥对（RawURLEncoding）。
func GenerateRealityKeyPair() (privateKey, publicKey string, err error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate x25519 key: %w", err)
	}
	privateKey = base64.RawURLEncoding.EncodeToString(priv.Bytes())
	publicKey = base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	return privateKey, publicKey, nil
}
