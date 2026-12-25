package state

import (
	"encoding/json"
	"fmt"
	"strings"
)

var sensitiveOptionKeys = map[string]struct{}{
	"uuid":           {},
	"private_key":    {},
	"preshared_key":  {},
	"pre_shared_key": {},
	"obfs_password":  {},
	"secret":         {},
	"password":       {},
	"token":          {},
}

func maskIfSet(val string) string {
	if val == "" {
		return ""
	}
	return RedactedValue
}

func redactOptionsMap(m map[string]any) {
	for k, v := range m {
		if _, sensitive := sensitiveOptionKeys[strings.ToLower(strings.TrimSpace(k))]; sensitive {
			if s, ok := v.(string); ok {
				m[k] = maskIfSet(s)
			}
			continue
		}
		if nested, ok := v.(map[string]any); ok {
			redactOptionsMap(nested)
		}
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
			redactOptionsMap(cp.Routing.ExternalOutbounds[i].Options)
		}
	}

	cp.Subscription.Server.Token = maskIfSet(cp.Subscription.Server.Token)
	cp.Subscription.GitLab.Token = maskIfSet(cp.Subscription.GitLab.Token)
	cp.Subscription.Telegram.BotToken = maskIfSet(cp.Subscription.Telegram.BotToken)

	return &cp, nil
}
