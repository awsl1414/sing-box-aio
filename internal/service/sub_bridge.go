package service

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/notify"
	"github.com/awsl1414/sing-box-aio/internal/render"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

// DefaultSubscriptionRenderer 使用 internal/render 渲染全套客户端订阅产物。
type DefaultSubscriptionRenderer struct{}

// ResolveSubscriptionBaseURL 返回订阅服务对外可达基础 URL（不含尾斜杠）。
// 未显式配置 public_url 且 listen 为通配地址（0.0.0.0 / :: / [::] / 空 host）时，回退至宿主机公网 IP。
func ResolveSubscriptionBaseURL(st *state.State) string {
	if st == nil {
		return ""
	}
	srv := st.Subscription.Server
	if pub := strings.TrimRight(strings.TrimSpace(srv.PublicURL), "/"); pub != "" {
		return pub
	}
	listen := strings.TrimSpace(srv.Listen)
	if listen == "" {
		return ""
	}
	scheme := "http"
	if srv.TLSMode == "self_signed" || srv.TLSMode == "cert_ref" {
		scheme = "https"
	}
	if host, port, err := net.SplitHostPort(listen); err == nil {
		trimmedHost := strings.Trim(strings.TrimSpace(host), "[]")
		if trimmedHost == "" || trimmedHost == "0.0.0.0" || trimmedHost == "::" {
			if ip := preferredPublicIP(st); ip != "" {
				host = ip
			}
		}
		listen = net.JoinHostPort(host, port)
	}
	return scheme + "://" + listen
}

// ResolveSubscriptionURL 返回包含 token 的完整订阅地址；token 或基础地址为空时返回空字符串。
func ResolveSubscriptionURL(st *state.State) string {
	if st == nil {
		return ""
	}
	token := strings.TrimSpace(st.Subscription.Server.Token)
	if token == "" {
		return ""
	}
	base := ResolveSubscriptionBaseURL(st)
	if base == "" {
		return ""
	}
	return base + "/sub/" + token
}

func preferredPublicIP(st *state.State) string {
	if st == nil {
		return ""
	}
	v4 := strings.TrimSpace(st.Server.IPv4)
	v6 := strings.Trim(strings.TrimSpace(st.Server.IPv6), "[]")
	if st.Server.OutputIPMode == "v6" {
		if v6 != "" {
			return v6
		}
		return v4
	}
	if v4 != "" {
		return v4
	}
	return v6
}

// RenderBundle 生成 sing-box JSON、Mihomo YAML、分享链接、Base64 订阅、摘要与 GitLab 文件列表。
func (DefaultSubscriptionRenderer) RenderBundle(_ context.Context, st *state.State) (*SubscriptionBundle, error) {
	if st == nil {
		return nil, app.ValidationError("state_nil", "状态对象不能为空", nil)
	}
	publicBase := ResolveSubscriptionBaseURL(st)
	opts := render.ClientRenderOptions{
		PublicBaseURL: publicBase,
	}

	links, err := render.RenderShareLinks(st, opts)
	if err != nil {
		return nil, fmt.Errorf("render share links: %w", err)
	}
	urisText := strings.Join(links, "\n")

	b64, err := render.RenderBase64Subscription(st, opts)
	if err != nil {
		return nil, fmt.Errorf("render base64 subscription: %w", err)
	}
	sbJSON, err := render.RenderClientSingBox(st, opts)
	if err != nil {
		return nil, fmt.Errorf("render sing-box client config: %w", err)
	}
	mhYAML, err := render.RenderClientMihomo(st, opts)
	if err != nil {
		return nil, fmt.Errorf("render mihomo client config: %w", err)
	}

	subURL := ResolveSubscriptionURL(st)

	files := []notify.GitLabFile{
		{Path: "sing-box.json", Content: string(sbJSON)},
		{Path: "mihomo.yaml", Content: string(mhYAML)},
		{Path: "sub.txt", Content: b64},
	}
	if urisText != "" {
		files = append(files, notify.GitLabFile{Path: "links.txt", Content: urisText + "\n"})
	}

	// 固定补齐纯 IPv4 静态产物，保证 GitLab Raw 直链稳定可用（不因宿主机默认模式抖动而 404）。
	ipv6Off := false
	v4Opts := render.ClientRenderOptions{
		PublicBaseURL: publicBase,
		ClientIPv6:    &ipv6Off,
		OutputIPMode:  state.OutputIPModeV4,
	}
	v4Links, err := render.RenderShareLinks(st, v4Opts)
	if err != nil {
		return nil, fmt.Errorf("render ipv4 share links: %w", err)
	}
	v4URIsText := strings.Join(v4Links, "\n")
	v4B64, err := render.RenderBase64Subscription(st, v4Opts)
	if err != nil {
		return nil, fmt.Errorf("render ipv4 base64 subscription: %w", err)
	}
	v4SBJSON, err := render.RenderClientSingBox(st, v4Opts)
	if err != nil {
		return nil, fmt.Errorf("render ipv4 sing-box client config: %w", err)
	}
	v4MHYAML, err := render.RenderClientMihomo(st, v4Opts)
	if err != nil {
		return nil, fmt.Errorf("render ipv4 mihomo client config: %w", err)
	}
	files = append(files,
		notify.GitLabFile{Path: "sing-box-v4.json", Content: string(v4SBJSON)},
		notify.GitLabFile{Path: "mihomo-v4.yaml", Content: string(v4MHYAML)},
		notify.GitLabFile{Path: "sub-v4.txt", Content: v4B64},
	)
	if v4URIsText != "" {
		files = append(files, notify.GitLabFile{Path: "links-v4.txt", Content: v4URIsText + "\n"})
	}

	return &SubscriptionBundle{
		BaseURL:     subURL,
		URIsText:    urisText,
		URIsBase64:  b64,
		SingBoxJSON: sbJSON,
		MihomoYAML:  mhYAML,
		SummaryText: notify.FormatSubscriptionSummary(st.Server.HostnameTag, subURL, enabledProtocolNames(st)),
		Files:       files,
	}, nil
}

type subServerReloadRefresher struct {
	svcMgr sys.ServiceManager
}

func (r subServerReloadRefresher) Refresh(ctx context.Context, st *state.State) error {
	if r.svcMgr == nil || st == nil || !st.Subscription.Server.Enabled {
		return nil
	}
	status, err := r.svcMgr.Status(ctx, sys.SubServerServiceName)
	if err != nil || !status.Active {
		return nil
	}
	if err := r.svcMgr.Reload(ctx, sys.SubServerServiceName); err != nil {
		return fmt.Errorf("reload %s: %w", sys.SubServerServiceName, err)
	}
	return nil
}

// SubServerSetTLS 配置订阅服务 TLS 模式、cert_ref 与可选对外公网 URL。
func (s *Service) SubServerSetTLS(ctx context.Context, mode, certRef, publicURL string) (*SubServerActionResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	normalized := strings.ToLower(strings.TrimSpace(mode))
	ref := strings.TrimSpace(certRef)

	switch normalized {
	case "none", "behind_proxy", "self_signed":
		st.Subscription.Server.TLSMode = normalized
		st.Subscription.Server.CertRef = ""
	case "cert_ref":
		if ref == "" {
			return nil, app.ValidationError("cert_ref_required", "tls_mode 为 cert_ref 时必须通过 --cert-ref 指定证书标签", nil)
		}
		if s.deps.Cert != nil {
			if err := s.deps.Cert.Bind(st, "sub-server", ref); err != nil {
				return nil, err
			}
		} else {
			st.Subscription.Server.TLSMode = "cert_ref"
			st.Subscription.Server.CertRef = ref
		}
	default:
		return nil, app.ValidationError("invalid_tls_mode", fmt.Sprintf("无效 TLS 模式 %q（可选: none / self_signed / cert_ref / behind_proxy）", mode), nil)
	}

	if u := strings.TrimSpace(publicURL); u != "" {
		st.Subscription.Server.PublicURL = u
	}
	action := ""
	if st.Subscription.Server.Enabled {
		action = "restart_if_active"
	}
	return s.applySubServerChange(ctx, st, action)
}

// ProtoSet 修改指定协议任意可调参数（含凭据字段与可选同步启用）并原子生效。
func (s *Service) ProtoSet(ctx context.Context, name string, opts ProtoSetOptions) (*ApplyResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	proto := strings.TrimSpace(strings.ToLower(name))
	if err := rejectNonApplicablePoorNetOpts(proto, opts); err != nil {
		return nil, err
	}
	oldPort, wasEnabled, ok := protocolPortAndEnabled(st, proto)
	if !ok {
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", name), nil)
	}
	if opts.Port != nil && proto != "naive" {
		if err := s.checkPortConflict(st, proto, *opts.Port, false, wasEnabled && *opts.Port == oldPort); err != nil {
			return nil, err
		}
	}

	bindCertRef := func(rawRef string, setDirect func(string)) error {
		ref := strings.TrimSpace(rawRef)
		if ref != "" && s.deps.Cert != nil {
			return s.deps.Cert.Bind(st, proto, ref)
		}
		setDirect(ref)
		return nil
	}

	naiveQUICTurnedOn := false
	var extraWarnings []string
	switch proto {
	case "vless_reality":
		cfg := &st.Protocols.VLESSReality
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.SNI != nil {
			cfg.SNI = strings.TrimSpace(*opts.SNI)
		}
		if opts.UUID != nil {
			cfg.UUID = strings.TrimSpace(*opts.UUID)
		}
		if opts.IPMode != nil {
			mode, err := normalizeIPModeOption("protocols.vless_reality.ip_mode", *opts.IPMode)
			if err != nil {
				return nil, err
			}
			cfg.IPMode = mode
		}
	case "hysteria2":
		cfg := &st.Protocols.Hysteria2
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.Password != nil {
			cfg.Password = *opts.Password
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
		if opts.ObfsType != nil {
			cfg.Obfs.Type = strings.TrimSpace(*opts.ObfsType)
		}
		if opts.ObfsPassword != nil {
			cfg.Obfs.Password = *opts.ObfsPassword
		}
		if opts.ObfsMinPacketSize != nil {
			cfg.Obfs.MinPacketSize = *opts.ObfsMinPacketSize
		}
		if opts.ObfsMaxPacketSize != nil {
			cfg.Obfs.MaxPacketSize = *opts.ObfsMaxPacketSize
		}
		if opts.HopIntervalMax != nil {
			cfg.HopIntervalMax = strings.TrimSpace(*opts.HopIntervalMax)
		}
		if opts.BBRProfile != nil {
			cfg.BBRProfile = strings.TrimSpace(*opts.BBRProfile)
		}
		brutalOn, err := applyHysteria2Bandwidth(cfg, opts.UpMbps, opts.DownMbps)
		if err != nil {
			return nil, err
		}
		if brutalOn {
			extraWarnings = append(extraWarnings, hy2BrutalWarning)
		}
		if opts.IPMode != nil {
			mode, err := normalizeIPModeOption("protocols.hysteria2.ip_mode", *opts.IPMode)
			if err != nil {
				return nil, err
			}
			cfg.IPMode = mode
		}
	case "anytls":
		cfg := &st.Protocols.AnyTLS
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.Password != nil {
			cfg.Password = *opts.Password
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
		if opts.IPMode != nil {
			mode, err := normalizeIPModeOption("protocols.anytls.ip_mode", *opts.IPMode)
			if err != nil {
				return nil, err
			}
			cfg.IPMode = mode
		}
	case "tuic_v5":
		cfg := &st.Protocols.TUICv5
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.UUID != nil {
			cfg.UUID = strings.TrimSpace(*opts.UUID)
		}
		if opts.Password != nil {
			cfg.Password = *opts.Password
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
		if opts.IPMode != nil {
			mode, err := normalizeIPModeOption("protocols.tuic_v5.ip_mode", *opts.IPMode)
			if err != nil {
				return nil, err
			}
			cfg.IPMode = mode
		}
	case "vmess_ws":
		cfg := &st.Protocols.VMessWS
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.UUID != nil {
			cfg.UUID = strings.TrimSpace(*opts.UUID)
		}
		if opts.Path != nil {
			cfg.Path = strings.TrimSpace(*opts.Path)
		}
		if opts.TLS != nil {
			cfg.TLS = *opts.TLS
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
		if opts.CDNHost != nil {
			cfg.CDNHost = strings.TrimSpace(*opts.CDNHost)
		}
		if opts.CDNAddresses != nil {
			addrs, err := cleanCDNAddresses("protocols.vmess_ws.cdn_addresses", *opts.CDNAddresses)
			if err != nil {
				return nil, err
			}
			cfg.CDNAddresses = addrs
		}
	case "naive":
		cfg := &st.Protocols.Naive
		prevQUIC := cfg.QUIC
		if opts.QUIC != nil {
			cfg.QUIC = *opts.QUIC
		}
		naiveQUICTurnedOn = !prevQUIC && cfg.QUIC
		targetPort := cfg.Port
		if opts.Port != nil {
			targetPort = *opts.Port
		}
		if opts.Port != nil {
			exemptHost := wasEnabled && targetPort == oldPort && !naiveQUICTurnedOn
			if err := s.checkPortConflict(st, proto, targetPort, false, exemptHost); err != nil {
				return nil, err
			}
			cfg.Port = targetPort
		} else if naiveQUICTurnedOn && (wasEnabled || opts.Enable) {
			if err := s.checkPortConflict(st, proto, targetPort, false, false); err != nil {
				return nil, err
			}
		}
		if opts.Username != nil {
			cfg.Username = strings.TrimSpace(*opts.Username)
		}
		if opts.Password != nil {
			cfg.Password = *opts.Password
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
	case "shadowtls_ss2022":
		cfg := &st.Protocols.ShadowTLSSS2022
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.SNI != nil {
			cfg.SNI = strings.TrimSpace(*opts.SNI)
		}
		if opts.STLSPassword != nil {
			cfg.STLSPassword = *opts.STLSPassword
		}
		if opts.SSMethod != nil {
			cfg.SSMethod = strings.TrimSpace(*opts.SSMethod)
		}
		if opts.SSPassword != nil {
			cfg.SSPassword = *opts.SSPassword
		}
		if opts.IPMode != nil {
			mode, err := normalizeIPModeOption("protocols.shadowtls_ss2022.ip_mode", *opts.IPMode)
			if err != nil {
				return nil, err
			}
			cfg.IPMode = mode
		}
	case "vless_httpupgrade_ech":
		cfg := &st.Protocols.VLESSHTTPUpgradeECH
		if opts.Port != nil {
			cfg.Port = *opts.Port
		}
		if opts.UUID != nil {
			cfg.UUID = strings.TrimSpace(*opts.UUID)
		}
		if opts.Path != nil {
			cfg.Path = strings.TrimSpace(*opts.Path)
		}
		if opts.CertRef != nil {
			if err := bindCertRef(*opts.CertRef, func(ref string) { cfg.CertRef = ref }); err != nil {
				return nil, err
			}
		}
		if opts.ECHEnabled != nil {
			cfg.ECHEnabled = *opts.ECHEnabled
		}
		if opts.CDNHost != nil {
			cfg.CDNHost = strings.TrimSpace(*opts.CDNHost)
		}
		if opts.CDNAddresses != nil {
			addrs, err := cleanCDNAddresses("protocols.vless_httpupgrade_ech.cdn_addresses", *opts.CDNAddresses)
			if err != nil {
				return nil, err
			}
			cfg.CDNAddresses = addrs
		}
		if err := s.ensureECHKeypair(ctx, st); err != nil {
			return nil, err
		}
	default:
		return nil, app.NotFoundError("protocol_not_found", fmt.Sprintf("未知协议 %q", name), nil)
	}
	if opts.Enable {
		if err := checkProtocolReadiness(st, proto); err != nil {
			return nil, err
		}
		if opts.Port == nil && !naiveQUICTurnedOn {
			if curPort, _, exists := protocolPortAndEnabled(st, proto); exists {
				if err := s.checkPortConflict(st, proto, curPort, false, wasEnabled); err != nil {
					return nil, err
				}
			}
		}
		if err := setProtocolEnabledState(st, proto, true); err != nil {
			return nil, err
		}
	}
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	applyRes.Warnings = append(applyRes.Warnings, extraWarnings...)
	if curPort, _, ok := protocolPortAndEnabled(st, proto); ok {
		if warn := cdnPortWarning(st, proto, curPort); warn != "" {
			applyRes.Warnings = append(applyRes.Warnings, warn)
		}
	}
	return applyRes, nil
}

// ProtoResetAllResult 返回批量重置凭据后的协议列表与 Apply 结果。
type ProtoResetAllResult struct {
	Protocols []string     `json:"protocols"`
	Apply     *ApplyResult `json:"apply"`
}

// ProtoResetAll 在单次原子 Apply 中重置全部 8 个注册协议的凭据。
func (s *Service) ProtoResetAll(ctx context.Context) (*ProtoResetAllResult, error) {
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}
	list := s.registry().List()
	names := make([]string, 0, len(list))
	for _, d := range list {
		if err := d.ResetCredentials(st); err != nil {
			return nil, app.SystemError("protocol_reset_failed", fmt.Sprintf("重置协议 %s 凭据失败: %v", d.Name, err), err)
		}
		names = append(names, d.Name)
	}
	applyRes, err := s.Apply(ctx, st)
	if err != nil {
		return nil, err
	}
	return &ProtoResetAllResult{Protocols: names, Apply: applyRes}, nil
}
