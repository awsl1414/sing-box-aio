package state

const (
	// DefaultStatePath 是 state.json 的默认落盘路径。
	DefaultStatePath = "/etc/sing-box-aio/state.json"

	// CurrentSchemaVersion 是当前支持的最新状态 schema 版本。
	CurrentSchemaVersion = 1

	// RedactedValue 是脱敏输出时替换敏感字段的占位符。
	RedactedValue = "***REDACTED***"
)

// State 是 sing-box-aio 的单一事实状态模型（对应 docs/ARCHITECTURE.md §3.1）。
type State struct {
	SchemaVersion  int                `json:"schema_version"`
	Server         ServerConfig       `json:"server"`
	Core           CoreConfig         `json:"core"`
	Certificates   CertificatesConfig `json:"certificates"`
	Protocols      ProtocolsConfig    `json:"protocols"`
	Tunnel         TunnelConfig       `json:"tunnel"`
	Routing        RoutingConfig      `json:"routing"`
	Subscription   SubscriptionConfig `json:"subscription"`
	CustomOverride map[string]any     `json:"custom_override"`
}

// ServerConfig 描述宿主机网络与运行环境标识。
type ServerConfig struct {
	IPv4           string `json:"ipv4"`
	IPv6           string `json:"ipv6"`
	PreferOutputIP string `json:"prefer_output_ip"`
	OutputIPMode   string `json:"output_ip_mode,omitempty"`
	ClientIPv6     *bool  `json:"client_ipv6,omitempty"`
	HostnameTag    string `json:"hostname_tag"`
	KTLSEnabled    bool   `json:"ktls_enabled"`
	GeoCountry     string `json:"geo_country,omitempty"`
	GeoRegion      string `json:"geo_region,omitempty"`
	GeoASN         string `json:"geo_asn,omitempty"`
	GeoOrg         string `json:"geo_org,omitempty"`
	NAT64Enabled   bool   `json:"nat64_enabled,omitempty"`
	NAT64DNS       string `json:"nat64_dns,omitempty"`
}

// CoreConfig 描述 sing-box 内核与原生控制 API 配置。
type CoreConfig struct {
	Version    string        `json:"version"`
	BinaryPath string        `json:"binary_path"`
	ConfigPath string        `json:"config_path"`
	API        CoreAPIConfig `json:"api"`
}

// CoreAPIConfig 描述 sing-box 原生控制 API 与 Dashboard 开关。
type CoreAPIConfig struct {
	Enabled          bool   `json:"enabled"`
	Listen           string `json:"listen"`
	Secret           string `json:"secret"`
	DashboardEnabled bool   `json:"dashboard_enabled"`
}

// CertificatesConfig 统一管理自签证书、原生 Provider 与外部/网络托管证书。
type CertificatesConfig struct {
	SelfSigned   SelfSignedCertConfig `json:"self_signed"`
	Providers    []CertProvider       `json:"providers"`
	Managed      []ManagedCert        `json:"managed"`
	SyncSchedule CertSyncSchedule     `json:"sync_schedule"`
}

// SelfSignedCertConfig 描述内置 ECDSA P-256 自签证书信息。
type SelfSignedCertConfig struct {
	CertPath     string `json:"cert_path"`
	KeyPath      string `json:"key_path"`
	SHA256       string `json:"sha256"`
	PubKeySHA256 string `json:"pubkey_sha256,omitempty"`
	SNI          string `json:"sni"`
}

// CertProvider 对应 sing-box 1.14+ 顶层 certificate_providers 条目。
type CertProvider struct {
	Tag           string   `json:"tag"`
	Type          string   `json:"type"`
	Domains       []string `json:"domains"`
	KeyType       string   `json:"key_type"`
	Challenge     string   `json:"challenge"`
	Email         string   `json:"email,omitempty"`
	DataDirectory string   `json:"data_directory,omitempty"`
	DNSProvider   string   `json:"dns_provider,omitempty"`
	DNSAPIToken   string   `json:"dns_api_token,omitempty"`
	OriginCAKey   string   `json:"origin_ca_key,omitempty"`
}

// ManagedCert 描述本地导入或 HTTP/WebDAV/S3 网络拉取的托管证书。
type ManagedCert struct {
	Tag          string             `json:"tag"`
	SourceType   string             `json:"source_type"`
	Mode         string             `json:"mode"`
	CertPath     string             `json:"cert_path"`
	KeyPath      string             `json:"key_path"`
	Remote       *ManagedCertRemote `json:"remote,omitempty"`
	ETag         string             `json:"etag"`
	SHA256       string             `json:"sha256"`
	PubKeySHA256 string             `json:"pubkey_sha256,omitempty"`
	NotAfter     string             `json:"not_after"`
	LastSyncAt   string             `json:"last_sync_at"`
	LastError    string             `json:"last_error"`
}

// ManagedCertRemote 描述远端证书拉取参数；敏感凭据仅落盘于 0600 的 state.json。
type ManagedCertRemote struct {
	Endpoint  string `json:"endpoint"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	CertKey   string `json:"cert_key"`
	KeyKey    string `json:"key_key"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
}

// CertSyncSchedule 描述证书定时同步与到期预警周期。
type CertSyncSchedule struct {
	Enabled        bool   `json:"enabled"`
	Interval       string `json:"interval"`
	WarnBeforeDays int    `json:"warn_before_days"`
}

// ProtocolsConfig 涵盖全部 8 个入站代理协议的配置。
type ProtocolsConfig struct {
	VLESSReality        VLESSRealityConfig       `json:"vless_reality"`
	Hysteria2           Hysteria2Config          `json:"hysteria2"`
	AnyTLS              AnyTLSConfig             `json:"anytls"`
	TUICv5              TUICv5Config             `json:"tuic_v5"`
	VMessWS             VMessWSConfig            `json:"vmess_ws"`
	Naive               NaiveConfig              `json:"naive"`
	ShadowTLSSS2022     ShadowTLSSS2022Config    `json:"shadowtls_ss2022"`
	VLESSHTTPUpgradeECH VLESSHTTPUpgradeECHEntry `json:"vless_httpupgrade_ech"`
}

// VLESSRealityConfig 描述 VLESS-Reality-Vision 入站配置。
type VLESSRealityConfig struct {
	Enabled    bool   `json:"enabled"`
	Port       int    `json:"port"`
	UUID       string `json:"uuid"`
	SNI        string `json:"sni"`
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
	ShortID    string `json:"short_id"`
	IPMode     string `json:"ip_mode,omitempty"`
}

// Hysteria2Config 描述 Hysteria-2 入站配置（含 gecko 混淆、端口跳跃、BBR profile 与可选 Brutal 带宽）。
type Hysteria2Config struct {
	Enabled        bool          `json:"enabled"`
	Port           int           `json:"port"`
	Password       string        `json:"password"`
	CertRef        string        `json:"cert_ref"`
	Obfs           Hysteria2Obfs `json:"obfs"`
	HopPorts       []string      `json:"hop_ports"`
	HopIntervalMax string        `json:"hop_interval_max"`
	BBRProfile     string        `json:"bbr_profile"`
	UpMbps         int           `json:"up_mbps,omitempty"`
	DownMbps       int           `json:"down_mbps,omitempty"`
	IPMode         string        `json:"ip_mode,omitempty"`
}

// Hysteria2Obfs 描述 Hysteria-2 混淆参数。
type Hysteria2Obfs struct {
	Type          string `json:"type"`
	Password      string `json:"password"`
	MinPacketSize int    `json:"min_packet_size"`
	MaxPacketSize int    `json:"max_packet_size"`
}

// AnyTLSConfig 描述 AnyTLS 入站配置。
type AnyTLSConfig struct {
	Enabled  bool   `json:"enabled"`
	Port     int    `json:"port"`
	Password string `json:"password"`
	CertRef  string `json:"cert_ref"`
	IPMode   string `json:"ip_mode,omitempty"`
}

// TUICv5Config 描述 TUIC-v5 入站配置。
type TUICv5Config struct {
	Enabled    bool   `json:"enabled"`
	Port       int    `json:"port"`
	UUID       string `json:"uuid"`
	Password   string `json:"password"`
	CertRef    string `json:"cert_ref"`
	ExtraPorts []int  `json:"extra_ports"`
	IPMode     string `json:"ip_mode,omitempty"`
}

// VMessWSConfig 描述 VMess-WS(TLS) 入站配置。
type VMessWSConfig struct {
	Enabled      bool     `json:"enabled"`
	Port         int      `json:"port"`
	UUID         string   `json:"uuid"`
	Path         string   `json:"path"`
	TLS          bool     `json:"tls"`
	CertRef      string   `json:"cert_ref"`
	CDNHost      string   `json:"cdn_host"`
	CDNAddress   string   `json:"cdn_address"`
	CDNAddresses []string `json:"cdn_addresses,omitempty"`
}

// NaiveConfig 描述 NaiveProxy 入站配置。
type NaiveConfig struct {
	Enabled  bool   `json:"enabled"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	CertRef  string `json:"cert_ref"`
	QUIC     bool   `json:"quic"`
}

// ShadowTLSSS2022Config 描述 ShadowTLS v3 + Shadowsocks 2022 组合入站配置。
type ShadowTLSSS2022Config struct {
	Enabled      bool   `json:"enabled"`
	Port         int    `json:"port"`
	SNI          string `json:"sni"`
	STLSPassword string `json:"stls_password"`
	SSMethod     string `json:"ss_method"`
	SSPassword   string `json:"ss_password"`
	IPMode       string `json:"ip_mode,omitempty"`
}

// VLESSHTTPUpgradeECHEntry 描述 VLESS-HTTPUpgrade + ECH 入站配置。
type VLESSHTTPUpgradeECHEntry struct {
	Enabled      bool     `json:"enabled"`
	Port         int      `json:"port"`
	UUID         string   `json:"uuid"`
	Path         string   `json:"path"`
	CertRef      string   `json:"cert_ref"`
	ECHEnabled   bool     `json:"ech_enabled"`
	ECHKey       string   `json:"ech_key,omitempty"`
	ECHConfig    string   `json:"ech_config,omitempty"`
	CDNHost      string   `json:"cdn_host"`
	CDNAddress   string   `json:"cdn_address"`
	CDNAddresses []string `json:"cdn_addresses,omitempty"`
}

// TunnelConfig 描述内建隧道配置。
type TunnelConfig struct {
	Cloudflared CloudflaredConfig `json:"cloudflared"`
}

// CloudflaredConfig 描述 sing-box 原生 cloudflared 固定隧道配置。
type CloudflaredConfig struct {
	Enabled      bool     `json:"enabled"`
	Token        string   `json:"token"`
	Domain       string   `json:"domain"`
	Protocol     string   `json:"protocol"`
	PostQuantum  bool     `json:"post_quantum"`
	CDNAddress   string   `json:"cdn_address"`
	CDNAddresses []string `json:"cdn_addresses,omitempty"`
}

// RoutingConfig 描述双端分流、规则集、WARP 与外部出口配置。
type RoutingConfig struct {
	IPStrategy        string             `json:"ip_strategy"`
	Ruleset           RulesetConfig      `json:"ruleset"`
	ClientProfile     ClientProfile      `json:"client_profile"`
	WARP              WARPConfig         `json:"warp"`
	ExternalOutbounds []ExternalOutbound `json:"external_outbounds"`
	ServerRules       []ServerRule       `json:"server_rules"`
	CustomRules       []CustomRule       `json:"custom_rules"`
}

// RulesetConfig 描述统一规则集源、镜像加速与本地缓存调度。
type RulesetConfig struct {
	Provider           string           `json:"provider"`
	Mirror             string           `json:"mirror"`
	CustomMirrorPrefix string           `json:"custom_mirror_prefix"`
	CustomTemplates    RulesetTemplates `json:"custom_templates"`
	CacheDir           string           `json:"cache_dir"`
	Schedule           RulesetSchedule  `json:"schedule"`
}

// RulesetTemplates 描述自定义规则集 URL 模板（支持 {tag} 占位符）。
type RulesetTemplates struct {
	SRS string `json:"srs"`
	MRS string `json:"mrs"`
}

// RulesetSchedule 描述规则集自动刷新调度。
type RulesetSchedule struct {
	Enabled  bool   `json:"enabled"`
	Interval string `json:"interval"`
}

// ClientProfile 描述客户端订阅默认分流档位与策略。
type ClientProfile struct {
	Preset      string `json:"preset"`
	BlockAds    bool   `json:"block_ads"`
	FinalPolicy string `json:"final_policy"`
}

// WARPConfig 描述 Cloudflare WARP WireGuard 出口配置。
type WARPConfig struct {
	Enabled    bool   `json:"enabled"`
	PrivateKey string `json:"private_key"`
	LocalV4    string `json:"local_v4"`
	LocalV6    string `json:"local_v6"`
	Reserved   [3]int `json:"reserved"`
	Endpoint   string `json:"endpoint"`
}

// ExternalOutbound 描述用户接入的自定义外部出口（支持 socks/http/vless/hysteria2/anytls/shadowsocks，以及渲染至顶层 endpoints 的 wireguard）。
type ExternalOutbound struct {
	Tag        string         `json:"tag"`
	Type       string         `json:"type"`
	Server     string         `json:"server"`
	ServerPort int            `json:"server_port"`
	Username   string         `json:"username,omitempty"`
	Password   string         `json:"password,omitempty"`
	Detour     string         `json:"detour,omitempty"`
	Options    map[string]any `json:"options,omitempty"`
}

// ServerRule 描述服务端出站分流规则。
type ServerRule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Outbound string   `json:"outbound"`
	RuleSets []string `json:"rule_sets,omitempty"`
	Domains  []string `json:"domains,omitempty"`
	IPCIDRs  []string `json:"ip_cidrs,omitempty"`
	Enabled  bool     `json:"enabled"`
}

// CustomRule 描述高优先级用户自定义规则（按 server/client/both 作用域生效）。
type CustomRule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Scope    string   `json:"scope"`
	Outbound string   `json:"outbound"`
	RuleSets []string `json:"rule_sets,omitempty"`
	Domains  []string `json:"domains,omitempty"`
	IPCIDRs  []string `json:"ip_cidrs,omitempty"`
	Enabled  bool     `json:"enabled"`
}

// SubscriptionConfig 描述本地订阅服务与外部推送通道。
type SubscriptionConfig struct {
	Server   SubServerConfig `json:"server"`
	GitLab   GitLabConfig    `json:"gitlab"`
	Telegram TelegramConfig  `json:"telegram"`
}

// SubServerConfig 描述独立 HTTP/TLS 订阅服务配置。
type SubServerConfig struct {
	Enabled   bool   `json:"enabled"`
	Listen    string `json:"listen"`
	Token     string `json:"token"`
	TLSMode   string `json:"tls_mode"`
	CertRef   string `json:"cert_ref"`
	PublicURL string `json:"public_url"`
}

// GitLabConfig 描述 GitLab 私有仓库订阅推送配置。
type GitLabConfig struct {
	Enabled   bool   `json:"enabled"`
	BaseURL   string `json:"base_url"`
	ProjectID string `json:"project_id"`
	Branch    string `json:"branch"`
	Token     string `json:"token"`
}

// TelegramConfig 描述 Telegram Bot 推送与告警配置。
type TelegramConfig struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
}
