package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const hy2BrutalWarning = "Hysteria-2 Brutal 已启用：请勿超过实测瓶颈带宽，且在高丢包率 p 下会按约 1/(1-p) 消耗额外流量"

// ServerNetworkOptions 描述双栈输出模式与客户端 IPv6 开关配置。
type ServerNetworkOptions struct {
	OutputIPMode *string
	ClientIPv6   *bool
	Apply        bool
}

// ServerNetworkResult 返回更新后的服务端网络输出选项与刷新/应用结果。
type ServerNetworkResult struct {
	OutputIPMode   string       `json:"output_ip_mode"`
	PreferOutputIP string       `json:"prefer_output_ip"`
	ClientIPv6     bool         `json:"client_ipv6"`
	SubRefreshed   bool         `json:"sub_refreshed"`
	Apply          *ApplyResult `json:"apply,omitempty"`
	Warnings       []string     `json:"warnings,omitempty"`
}

// ServerNetworkSet 更新 state.Server.OutputIPMode（v4/v6 时联动 PreferOutputIP）与 ClientIPv6，
// 默认保存并刷新订阅缓存；Apply 为 true 时同步执行原子 Apply 流水线。
func (s *Service) ServerNetworkSet(ctx context.Context, opts ServerNetworkOptions) (*ServerNetworkResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := s.loadState()
	if err != nil {
		return nil, err
	}

	if opts.OutputIPMode != nil {
		mode, err := normalizeIPModeOption("output_ip_mode", *opts.OutputIPMode)
		if err != nil {
			return nil, err
		}
		st.Server.OutputIPMode = mode
		if mode == "v4" || mode == "v6" {
			st.Server.PreferOutputIP = mode
		}
	}
	if opts.ClientIPv6 != nil {
		v := *opts.ClientIPv6
		st.Server.ClientIPv6 = &v
	}

	clientIPv6 := true
	if st.Server.ClientIPv6 != nil {
		clientIPv6 = *st.Server.ClientIPv6
	}
	res := &ServerNetworkResult{
		OutputIPMode:   st.Server.OutputIPMode,
		PreferOutputIP: st.Server.PreferOutputIP,
		ClientIPv6:     clientIPv6,
	}

	if opts.Apply {
		applyRes, err := s.Apply(ctx, st)
		if err != nil {
			return nil, err
		}
		res.Apply = applyRes
		res.SubRefreshed = applyRes.SubRefreshed
		res.Warnings = append(res.Warnings, applyRes.Warnings...)
		return res, nil
	}

	if err := s.saveState(st); err != nil {
		return nil, err
	}
	if s.deps.SubRefresher != nil {
		if err := s.deps.SubRefresher.Refresh(ctx, st); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("订阅缓存刷新失败: %v", err))
		} else {
			res.SubRefreshed = true
		}
	}
	return res, nil
}

func normalizeIPModeOption(field, raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", "v4", "v6", "both":
		return mode, nil
	default:
		return "", app.ValidationError("invalid_ip_mode", fmt.Sprintf("%s 无效: %q（可选: 空 / v4 / v6 / both）", field, raw), nil)
	}
}

func cleanCDNAddresses(field string, addrs []string) ([]string, error) {
	if len(addrs) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.ContainsAny(trimmed, " \t\r\n") {
			return nil, app.ValidationError("invalid_cdn_address", fmt.Sprintf("%s 条目 %q 不能包含空白字符", field, raw), nil)
		}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func applyHysteria2Bandwidth(cfg *state.Hysteria2Config, upOpt, downOpt *int) (enabled bool, err error) {
	if upOpt == nil && downOpt == nil {
		return false, nil
	}
	nextUp := cfg.UpMbps
	nextDown := cfg.DownMbps
	if upOpt != nil {
		nextUp = *upOpt
	}
	if downOpt != nil {
		nextDown = *downOpt
	}
	if nextUp < 0 || nextDown < 0 {
		return false, app.ValidationError("invalid_bandwidth", fmt.Sprintf("hysteria2 up_mbps (%d) 与 down_mbps (%d) 必须为非负整数", nextUp, nextDown), nil)
	}
	if (nextUp > 0) != (nextDown > 0) {
		return false, app.ValidationError("invalid_bandwidth", fmt.Sprintf("hysteria2 up_mbps (%d) 与 down_mbps (%d) 必须同时为 0 或同时大于 0", nextUp, nextDown), nil)
	}
	cfg.UpMbps = nextUp
	cfg.DownMbps = nextDown
	return nextUp > 0 && nextDown > 0, nil
}

func rejectNonApplicablePoorNetOpts(proto string, opts ProtoSetOptions) error {
	if opts.CDNAddresses != nil && proto != "vmess_ws" && proto != "vless_httpupgrade_ech" {
		return app.ValidationError("unsupported_option", fmt.Sprintf("协议 %s 不支持 cdn_addresses", proto), nil)
	}
	if opts.IPMode != nil {
		switch proto {
		case "vless_reality", "hysteria2", "anytls", "tuic_v5", "shadowtls_ss2022":
		default:
			return app.ValidationError("unsupported_option", fmt.Sprintf("协议 %s 不支持 ip_mode 覆写", proto), nil)
		}
	}
	if (opts.UpMbps != nil || opts.DownMbps != nil) && proto != "hysteria2" {
		return app.ValidationError("unsupported_option", fmt.Sprintf("协议 %s 不支持 up_mbps/down_mbps", proto), nil)
	}
	return nil
}
