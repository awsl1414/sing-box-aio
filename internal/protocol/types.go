package protocol

import (
	"fmt"
	"slices"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// GroupPrimary 表示初始化默认启用的主力 3 协议组。
	GroupPrimary = "primary"
	// GroupExtension 表示按需启停的扩展 5 协议组。
	GroupExtension = "extension"

	// TransportTCP 表示仅使用 TCP 传输层。
	TransportTCP = "tcp"
	// TransportUDP 表示仅使用 UDP 传输层。
	TransportUDP = "udp"
	// TransportBoth 表示同时支持 TCP 与 UDP 传输层。
	TransportBoth = "both"
)

// PortBinding 描述协议需要监听与放行的单个宿主机端口绑定。
type PortBinding struct {
	Port     int
	Protocol string
}

// ResolvedCert 是 CertResolver 返回的证书绑定结果（解耦 internal/cert）。
// ProviderTag 非空表示引用 sing-box 1.14+ 顶层 certificate_providers；否则使用本地文件路径。
type ResolvedCert struct {
	ProviderTag string
	CertPath    string
	KeyPath     string
	SNI         string
}

// IsProvider 判断当前解析结果是否为 certificate_provider 引用模式。
func (r ResolvedCert) IsProvider() bool {
	return r.ProviderTag != ""
}

// CertResolver 根据协议的 cert_ref 解析为 certificate_provider 引用或本地证书文件路径。
type CertResolver interface {
	Resolve(certRef string) (ResolvedCert, error)
}

// Descriptor 描述单个入站代理协议的元数据与核心行为契约。
type Descriptor struct {
	Name                 string
	DisplayName          string
	DefaultGroup         string
	Transport            string
	RequiresCert         bool
	CertMustNotBeEd25519 bool
	RequiredPorts        func(st *state.State) []PortBinding
	Validate             func(st *state.State) error
	BuildServerInbounds  func(st *state.State, resolver CertResolver) ([]map[string]any, error)
	ResetCredentials     func(st *state.State) error
}

// Registry 维护 8 大入站协议的插件化注册表，按注册顺序提供确定性遍历。
type Registry struct {
	order []string
	items map[string]Descriptor
}

// NewRegistry 创建并预注册全部 8 个标准入站协议。
func NewRegistry() *Registry {
	r := &Registry{
		items: make(map[string]Descriptor, 8),
	}
	for _, d := range defaultDescriptors() {
		if err := r.Register(d); err != nil {
			panic(err)
		}
	}
	return r
}

// Register 注册一个新的协议描述符；重名或缺少名称时返回错误。
func (r *Registry) Register(d Descriptor) error {
	if d.Name == "" {
		return app.UsageError("protocol_empty_name", "protocol descriptor name must not be empty", nil)
	}
	if _, exists := r.items[d.Name]; exists {
		return app.ValidationError("protocol_duplicate", fmt.Sprintf("protocol %q is already registered", d.Name), nil)
	}
	r.order = append(r.order, d.Name)
	r.items[d.Name] = d
	return nil
}

// Get 按协议标识查找描述符。
func (r *Registry) Get(name string) (Descriptor, bool) {
	d, ok := r.items[name]
	return d, ok
}

// Names 返回按注册顺序排列的协议名列表。
func (r *Registry) Names() []string {
	return slices.Clone(r.order)
}

// List 返回按注册顺序排列的全部协议描述符。
func (r *Registry) List() []Descriptor {
	out := make([]Descriptor, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.items[name])
	}
	return out
}

// ListByGroup 返回指定分组（primary / extension）的协议描述符。
func (r *Registry) ListByGroup(group string) []Descriptor {
	var out []Descriptor
	for _, name := range r.order {
		d := r.items[name]
		if d.DefaultGroup == group {
			out = append(out, d)
		}
	}
	return out
}
