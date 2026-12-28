package state

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"

	"github.com/awsl1414/sing-box-aio/internal/app"
)

const (
	// DefaultRealitySNI 是经海外与纯国内无代理双端实测验证支持 TLSv1.3 + h2 的默认 Reality 伪装域名。
	DefaultRealitySNI = "learn.microsoft.com"

	// RandomPortMin 与 RandomPortMax 定义默认真随机高位端口分配范围。
	RandomPortMin = 10000
	RandomPortMax = 60000

	defaultHopStartMin = 20000
	defaultHopStartMax = 49000
	defaultHopWidthMin = 5000
	defaultHopWidthMax = 10000
)

var (
	// CloudflareHTTPOriginPorts 是避开 80 端口后的 Cloudflare 标准 HTTP 兼容回源端口池。
	CloudflareHTTPOriginPorts = []int{8080, 8880, 2052, 2082, 2086, 2095}
	// CloudflareHTTPSOriginPorts 是避开 443 端口后的 Cloudflare 标准 HTTPS 兼容回源端口池。
	CloudflareHTTPSOriginPorts = []int{2053, 2083, 2087, 2096, 8443}

	// 避开 10000..60000 区间内常见管理面板、数据库、缓存与消息队列默认端口，降低撞车概率。
	commonReservedPorts = map[int]struct{}{
		10000: {}, // Webmin
		10050: {}, // Zabbix Agent
		10051: {}, // Zabbix Server
		10080: {}, // Amanda / 浏览器屏蔽端口
		11211: {}, // Memcached
		15672: {}, // RabbitMQ 管理端
		16010: {}, // HBase
		25565: {}, // Minecraft
		27017: {}, // MongoDB
		27018: {}, // MongoDB shard
		27019: {}, // MongoDB config
		28017: {}, // MongoDB HTTP
		50000: {}, // 常见 RPC / 管理预留
	}
)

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

	// 预留 443 给 VLESS-Reality，其余直连协议与订阅服务共享去重集合确保跨协议零冲突。
	usedPorts := map[int]struct{}{443: {}}
	allocHighPort := func(name string) (int, error) {
		p, err := RandomHighPort(usedPorts)
		if err != nil {
			return 0, fmt.Errorf("generate %s port: %w", name, err)
		}
		usedPorts[p] = struct{}{}
		return p, nil
	}
	hy2Port, err := allocHighPort("hysteria2")
	if err != nil {
		return nil, err
	}
	anytlsPort, err := allocHighPort("anytls")
	if err != nil {
		return nil, err
	}
	tuicPort, err := allocHighPort("tuic_v5")
	if err != nil {
		return nil, err
	}
	naivePort, err := allocHighPort("naive")
	if err != nil {
		return nil, err
	}
	stlsPort, err := allocHighPort("shadowtls_ss2022")
	if err != nil {
		return nil, err
	}
	subPort, err := allocHighPort("sub-server")
	if err != nil {
		return nil, err
	}
	vmessPort, err := pickRandomPort(CloudflareHTTPOriginPorts)
	if err != nil {
		return nil, fmt.Errorf("generate vmess_ws port: %w", err)
	}
	huPort, err := pickRandomPort(CloudflareHTTPSOriginPorts)
	if err != nil {
		return nil, fmt.Errorf("generate vless_httpupgrade_ech port: %w", err)
	}
	hy2HopRange, err := RandomHopPortRange(hy2Port, anytlsPort, tuicPort, naivePort, stlsPort, subPort, vmessPort, huPort)
	if err != nil {
		return nil, fmt.Errorf("generate hysteria2 hop ports: %w", err)
	}

	return &State{
		SchemaVersion: CurrentSchemaVersion,
		Server: ServerConfig{
			OutputIPMode: OutputIPModeAuto,
			ClientIPv6:   ClientIPv6Auto,
			KTLSEnabled:  false,
		},
		Core: CoreConfig{
			Version:    "1.14.11",
			BinaryPath: app.DefaultCoreBinaryPath,
			ConfigPath: app.DefaultConfigPath,
			API: CoreAPIConfig{
				Enabled:          true,
				Listen:           "127.0.0.1:9090",
				Secret:           apiSecret,
				DashboardEnabled: false,
			},
		},
		Certificates: CertificatesConfig{
			SelfSigned: SelfSignedCertConfig{
				CertPath: app.DefaultCertsDir + "/self.pem",
				KeyPath:  app.DefaultCertsDir + "/self.key",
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
				Port:     hy2Port,
				Password: hy2Password,
				CertRef:  "self_signed",
				Obfs: Hysteria2Obfs{
					Type:          "",
					Password:      hy2ObfsPassword,
					MinPacketSize: 0,
					MaxPacketSize: 0,
				},
				HopPorts:       []string{hy2HopRange},
				HopIntervalMax: "60s",
				BBRProfile:     "standard",
			},
			AnyTLS: AnyTLSConfig{
				Enabled:  true,
				Port:     anytlsPort,
				Password: anytlsPassword,
				CertRef:  "self_signed",
			},
			TUICv5: TUICv5Config{
				Enabled:    false,
				Port:       tuicPort,
				UUID:       tuicUUID,
				Password:   tuicPassword,
				CertRef:    "self_signed",
				ExtraPorts: []int{},
			},
			VMessWS: VMessWSConfig{
				Enabled: false,
				Port:    vmessPort,
				UUID:    vmessUUID,
				Path:    "/ws",
				TLS:     false,
			},
			Naive: NaiveConfig{
				Enabled:  false,
				Port:     naivePort,
				Username: naiveUser,
				Password: naivePassword,
				QUIC:     true,
			},
			ShadowTLSSS2022: ShadowTLSSS2022Config{
				Enabled:      false,
				Port:         stlsPort,
				SNI:          "www.microsoft.com",
				STLSPassword: stlsPassword,
				SSMethod:     "2022-blake3-aes-128-gcm",
				SSPassword:   ssPassword,
			},
			VLESSHTTPUpgradeECH: VLESSHTTPUpgradeECHEntry{
				Enabled:    false,
				Port:       huPort,
				UUID:       huUUID,
				Path:       "/hu",
				ECHEnabled: false,
			},
		},
		Tunnel: TunnelConfig{
			Cloudflared: CloudflaredConfig{
				Enabled:      false,
				Protocol:     "auto",
				PostQuantum:  true,
				CDNAddresses: []string{"cloudflare-ech.com"},
			},
		},
		Routing: RoutingConfig{
			IPStrategy: "prefer_ipv4",
			Ruleset: RulesetConfig{
				Provider: "dustinwin",
				Mirror:   "github",
				CacheDir: app.DefaultRulesetCacheDir,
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
				Listen:  fmt.Sprintf(":%d", subPort),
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

// IsReservedPort 判断端口是否属于默认随机分配需避开的常见服务保留端口。
func IsReservedPort(port int) bool {
	_, reserved := commonReservedPorts[port]
	return reserved
}

// RandomHighPort 通过 crypto/rand 在 [RandomPortMin, RandomPortMax] 区间内分配非保留且不在 exclude 中的端口。
func RandomHighPort(exclude map[int]struct{}) (int, error) {
	span := RandomPortMax - RandomPortMin + 1
	isExcluded := func(p int, skipReserved bool) bool {
		if _, exists := exclude[p]; exists {
			return true
		}
		return skipReserved && IsReservedPort(p)
	}
	for range 64 {
		offset, err := cryptoRandIntErr(span)
		if err != nil {
			return 0, err
		}
		p := RandomPortMin + offset
		if !isExcluded(p, true) {
			return p, nil
		}
	}
	startOffset, err := cryptoRandIntErr(span)
	if err != nil {
		return 0, err
	}
	for _, skipReserved := range []bool{true, false} {
		for i := range span {
			p := RandomPortMin + (startOffset+i)%span
			if !isExcluded(p, skipReserved) {
				return p, nil
			}
		}
	}
	return 0, fmt.Errorf("no available random port in %d..%d", RandomPortMin, RandomPortMax)
}

// RandomHopPortRange 随机生成宽度 5000..10000 的 UDP 跳跃端口区间（格式 "start:end"），确保不覆盖 exclude 中的任意端口。
func RandomHopPortRange(exclude ...int) (string, error) {
	overlaps := func(start, end int) bool {
		for _, p := range exclude {
			if p >= start && p <= end {
				return true
			}
		}
		return false
	}
	startSpan := defaultHopStartMax - defaultHopStartMin + 1
	widthSpan := defaultHopWidthMax - defaultHopWidthMin + 1
	for range 512 {
		startOff, err := cryptoRandIntErr(startSpan)
		if err != nil {
			return "", err
		}
		widthOff, err := cryptoRandIntErr(widthSpan)
		if err != nil {
			return "", err
		}
		start := defaultHopStartMin + startOff
		end := start + defaultHopWidthMin + widthOff
		if !overlaps(start, end) {
			return fmt.Sprintf("%d:%d", start, end), nil
		}
	}
	// 随机采样均撞上排除端口时，使用最小宽度 5000 线性扫掠兜底。
	for start := defaultHopStartMin; start <= defaultHopStartMax; start++ {
		end := start + defaultHopWidthMin
		if !overlaps(start, end) {
			return fmt.Sprintf("%d:%d", start, end), nil
		}
	}
	for start := RandomPortMin; start <= RandomPortMax-defaultHopWidthMin; start++ {
		end := start + defaultHopWidthMin
		if !overlaps(start, end) {
			return fmt.Sprintf("%d:%d", start, end), nil
		}
	}
	return "", fmt.Errorf("no available hop port range avoiding %v", exclude)
}

func pickRandomPort(pool []int) (int, error) {
	if len(pool) == 0 {
		return 0, fmt.Errorf("port pool must not be empty")
	}
	idx, err := cryptoRandIntErr(len(pool))
	if err != nil {
		return 0, err
	}
	return pool[idx], nil
}

func cryptoRandIntErr(n int) (int, error) {
	if n <= 1 {
		return 0, nil
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, fmt.Errorf("read crypto random int: %w", err)
	}
	return int(v.Int64()), nil
}
