package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	defaultHTTPTimeout = 30 * time.Second
	maxErrorBodyBytes  = 1 << 20 // 1 MiB
	maxFileReadBytes   = 8 << 20 // 8 MiB
)

var telegramBotPathPattern = regexp.MustCompile(`/bot[^/?#\s]+`)

func redactSecrets(s string, secrets ...string) string {
	if s == "" {
		return s
	}
	redacted := telegramBotPathPattern.ReplaceAllString(s, "/bot"+state.RedactedValue)
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		redacted = strings.ReplaceAll(redacted, secret, state.RedactedValue)
		if q := url.QueryEscape(secret); q != secret {
			redacted = strings.ReplaceAll(redacted, q, state.RedactedValue)
		}
		if p := url.PathEscape(secret); p != secret {
			redacted = strings.ReplaceAll(redacted, p, state.RedactedValue)
		}
	}
	return redacted
}

// sanitizeTransportError 丢弃可能携带敏感 URL（如 /bot<token>/）的底层 *url.Error，
// 仅在取消或超时时保留 context 哨兵错误供调用方判定。
func sanitizeTransportError(code, prefix string, err error, secrets ...string) *app.AppError {
	msg := fmt.Sprintf("%s: %s", prefix, redactSecrets(err.Error(), secrets...))
	var sentinel error
	switch {
	case errors.Is(err, context.Canceled):
		sentinel = context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		sentinel = context.DeadlineExceeded
	}
	return app.SystemError(code, msg, sentinel)
}

func containsWhitespaceOrControl(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func newDefaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout: defaultHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func validateHTTPBaseURL(raw, fieldName string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 不能为空", fieldName), nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 格式非法: %v", fieldName, err), err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 仅支持 http 或 https 协议", fieldName), nil)
	}
	if u.Host == "" {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 缺少主机地址", fieldName), nil)
	}
	if u.User != nil {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 不允许包含用户信息凭据", fieldName), nil)
	}
	if u.ForceQuery || u.RawQuery != "" {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 不允许包含查询参数", fieldName), nil)
	}
	if u.RawFragment != "" || u.Fragment != "" || strings.Contains(trimmed, "#") {
		return "", app.ValidationError("invalid_url", fmt.Sprintf("%s 不允许包含片段标识", fieldName), nil)
	}
	return trimmed, nil
}
