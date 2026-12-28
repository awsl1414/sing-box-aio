package state

import (
	"encoding/json"
	"fmt"
	"strings"
)

var sensitiveOptionKeys = map[string]struct{}{
	"uuid":            {},
	"private_key":     {},
	"private_key_pem": {},
	"pre_shared_key":  {},
	"obfs_password":   {},
	"stls_password":   {},
	"ss_password":     {},
	"secret":          {},
	"secret_key":      {},
	"access_key":      {},
	"client_secret":   {},
	"password":        {},
	"passphrase":      {},
	"token":           {},
	"api_token":       {},
	"auth_token":      {},
	"dns_api_token":   {},
	"bot_token":       {},
	"origin_ca_key":   {},
	"short_id":        {},
	"ech_key":         {},
	"authorization":   {},
	"bearer":          {},
}

func maskIfSet(val string) string {
	if val == "" {
		return ""
	}
	return RedactedValue
}

func redactAny(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			if _, sensitive := sensitiveOptionKeys[strings.ToLower(strings.TrimSpace(k))]; sensitive {
				out[k] = redactSensitiveValue(item)
				continue
			}
			out[k] = redactAny(item)
		}
		return out
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = redactAny(item)
		}
		return out
	case []string:
		out := make([]string, len(tv))
		copy(out, tv)
		return out
	default:
		return v
	}
}

func redactSensitiveValue(v any) any {
	switch tv := v.(type) {
	case string:
		return maskIfSet(tv)
	case []string:
		out := make([]string, len(tv))
		for i, s := range tv {
			out[i] = maskIfSet(s)
		}
		return out
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = redactSensitiveValue(item)
		}
		return out
	case map[string]any:
		return redactAny(tv)
	default:
		return v
	}
}

// RedactedCopy 返回隐藏所有敏感凭据字段的深拷贝，不会修改原 State 实例。
func (s *State) RedactedCopy() (*State, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: state is nil", ErrValidation)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("marshal state for redaction: %w", err)
	}
	var cp State
	if err := json.Unmarshal(raw, &cp); err != nil {
		return nil, fmt.Errorf("unmarshal state copy for redaction: %w", err)
	}

	cp.Core.API.Secret = maskIfSet(cp.Core.API.Secret)

	for i := range cp.Certificates.Providers {
		cp.Certificates.Providers[i].DNSAPIToken = maskIfSet(cp.Certificates.Providers[i].DNSAPIToken)
		cp.Certificates.Providers[i].OriginCAKey = maskIfSet(cp.Certificates.Providers[i].OriginCAKey)
	}

	for i := range cp.Certificates.Managed {
		if cp.Certificates.Managed[i].Remote != nil {
			cp.Certificates.Managed[i].Remote.AccessKey = maskIfSet(cp.Certificates.Managed[i].Remote.AccessKey)
			cp.Certificates.Managed[i].Remote.SecretKey = maskIfSet(cp.Certificates.Managed[i].Remote.SecretKey)
		}
	}

	p := &cp.Protocols
	p.VLESSReality.UUID = maskIfSet(p.VLESSReality.UUID)
	p.VLESSReality.PrivateKey = maskIfSet(p.VLESSReality.PrivateKey)
	p.VLESSReality.ShortID = maskIfSet(p.VLESSReality.ShortID)

	p.Hysteria2.Password = maskIfSet(p.Hysteria2.Password)
	p.Hysteria2.Obfs.Password = maskIfSet(p.Hysteria2.Obfs.Password)

	p.AnyTLS.Password = maskIfSet(p.AnyTLS.Password)

	p.TUICv5.UUID = maskIfSet(p.TUICv5.UUID)
	p.TUICv5.Password = maskIfSet(p.TUICv5.Password)

	p.VMessWS.UUID = maskIfSet(p.VMessWS.UUID)

	p.Naive.Password = maskIfSet(p.Naive.Password)

	p.ShadowTLSSS2022.STLSPassword = maskIfSet(p.ShadowTLSSS2022.STLSPassword)
	p.ShadowTLSSS2022.SSPassword = maskIfSet(p.ShadowTLSSS2022.SSPassword)

	p.VLESSHTTPUpgradeECH.UUID = maskIfSet(p.VLESSHTTPUpgradeECH.UUID)
	p.VLESSHTTPUpgradeECH.ECHKey = maskIfSet(p.VLESSHTTPUpgradeECH.ECHKey)

	cp.Tunnel.Cloudflared.Token = maskIfSet(cp.Tunnel.Cloudflared.Token)

	cp.Routing.WARP.PrivateKey = maskIfSet(cp.Routing.WARP.PrivateKey)
	for i := range cp.Routing.ExternalOutbounds {
		cp.Routing.ExternalOutbounds[i].Password = maskIfSet(cp.Routing.ExternalOutbounds[i].Password)
		if len(cp.Routing.ExternalOutbounds[i].Options) > 0 {
			cp.Routing.ExternalOutbounds[i].Options = redactAny(cp.Routing.ExternalOutbounds[i].Options).(map[string]any)
		}
	}

	cp.Subscription.Server.Token = maskIfSet(cp.Subscription.Server.Token)
	cp.Subscription.GitLab.Token = maskIfSet(cp.Subscription.GitLab.Token)
	cp.Subscription.Telegram.BotToken = maskIfSet(cp.Subscription.Telegram.BotToken)

	if len(cp.CustomOverride) > 0 {
		cp.CustomOverride = redactAny(cp.CustomOverride).(map[string]any)
	}

	return &cp, nil
}
