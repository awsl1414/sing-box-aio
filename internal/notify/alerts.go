package notify

import (
	"fmt"
	"strings"
)

// CertAlertItem 描述单条临近到期或已过期的证书告警信息。
type CertAlertItem struct {
	Tag           string
	Domains       []string
	DaysRemaining int
	NotAfter      string
}

func normalizeLabel(raw string) string {
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	return "unknown"
}

// FormatCertExpiringAlert 生成证书到期预警纯文本消息；items 为空时返回空字符串。
func FormatCertExpiringAlert(hostTag string, items []CertAlertItem) string {
	if len(items) == 0 {
		return ""
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[证书到期预警] 主机: %s\n", normalizeLabel(hostTag))
	fmt.Fprintf(&b, "共 %d 张证书需要关注：\n", len(items))
	for _, item := range items {
		tag := normalizeLabel(item.Tag)
		var status string
		switch {
		case item.DaysRemaining < 0:
			status = fmt.Sprintf("已过期 %d 天", -item.DaysRemaining)
		case item.DaysRemaining == 0:
			status = "今日到期"
		default:
			status = fmt.Sprintf("剩余 %d 天", item.DaysRemaining)
		}

		fmt.Fprintf(&b, "- %s: %s", tag, status)
		if len(item.Domains) > 0 {
			domains := make([]string, 0, len(item.Domains))
			for _, d := range item.Domains {
				if td := strings.TrimSpace(d); td != "" {
					domains = append(domains, td)
				}
			}
			if len(domains) > 0 {
				fmt.Fprintf(&b, " | 域名: %s", strings.Join(domains, ", "))
			}
		}
		if notAfter := strings.TrimSpace(item.NotAfter); notAfter != "" {
			fmt.Fprintf(&b, " | 到期时间: %s", notAfter)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatCertSyncAlert 生成证书同步结果通知（失败告警、更新重载、无变化跳过）。
func FormatCertSyncAlert(hostTag string, tag string, changed bool, errMsg string) string {
	host := normalizeLabel(hostTag)
	certTag := normalizeLabel(tag)
	if trimmedErr := strings.TrimSpace(errMsg); trimmedErr != "" {
		return fmt.Sprintf(
			"[证书同步失败] 主机: %s\n证书: %s\n错误: %s\n状态: 已保留现用有效证书，服务未中断。",
			host,
			certTag,
			trimmedErr,
		)
	}
	if changed {
		return fmt.Sprintf(
			"[证书同步更新] 主机: %s\n证书: %s\n状态: 已通过校验并平滑重载受影响服务。",
			host,
			certTag,
		)
	}
	return fmt.Sprintf(
		"[证书同步检查] 主机: %s\n证书: %s\n状态: 证书无变化，跳过重载。",
		host,
		certTag,
	)
}

// FormatSubscriptionSummary 生成订阅地址与已启用协议摘要消息。
func FormatSubscriptionSummary(hostTag string, subURL string, protocols []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[订阅摘要] 主机: %s\n", normalizeLabel(hostTag))

	cleanProtocols := make([]string, 0, len(protocols))
	for _, p := range protocols {
		if tp := strings.TrimSpace(p); tp != "" {
			cleanProtocols = append(cleanProtocols, tp)
		}
	}
	if len(cleanProtocols) == 0 {
		b.WriteString("已启用协议: 无")
	} else {
		fmt.Fprintf(&b, "已启用协议 (%d): %s", len(cleanProtocols), strings.Join(cleanProtocols, ", "))
	}

	if trimmedURL := strings.TrimSpace(subURL); trimmedURL != "" {
		fmt.Fprintf(&b, "\n订阅地址: %s", trimmedURL)
	}
	return b.String()
}
