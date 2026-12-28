package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// DefaultTelegramAPIBaseURL 是 Telegram Bot API 的默认基地址。
	DefaultTelegramAPIBaseURL = "https://api.telegram.org"

	maxTelegramMessageUTF16 = 4096
	maxTelegramCaptionUTF16 = 1024
)

// TelegramOption 用于自定义 TelegramClient 行为。
type TelegramOption func(*TelegramClient)

// WithTelegramAPIBaseURL 指定自定义 Telegram Bot API 基地址（便于离线 httptest 或反代）。
func WithTelegramAPIBaseURL(baseURL string) TelegramOption {
	return func(c *TelegramClient) {
		c.rawBaseURL = baseURL
	}
}

// WithTelegramHTTPClient 注入自定义 *http.Client。
func WithTelegramHTTPClient(client *http.Client) TelegramOption {
	return func(c *TelegramClient) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// TelegramClient 是纯 Go 实现的 Telegram Bot API 客户端。
type TelegramClient struct {
	rawBaseURL string
	apiBaseURL string
	botToken   string
	chatID     string
	httpClient *http.Client
}

// NewTelegramClient 根据配置构造并校验 TelegramClient。
func NewTelegramClient(cfg state.TelegramConfig, opts ...TelegramOption) (*TelegramClient, error) {
	botToken := strings.TrimSpace(cfg.BotToken)
	if botToken == "" {
		return nil, app.ValidationError("telegram_invalid_config", "telegram.bot_token 不能为空", nil)
	}
	if containsWhitespaceOrControl(botToken) {
		return nil, app.ValidationError("telegram_invalid_config", "telegram.bot_token 包含非法空白或控制字符", nil)
	}

	chatID := strings.TrimSpace(cfg.ChatID)
	if chatID == "" {
		return nil, app.ValidationError("telegram_invalid_config", "telegram.chat_id 不能为空", nil)
	}

	client := &TelegramClient{
		rawBaseURL: DefaultTelegramAPIBaseURL,
		botToken:   botToken,
		chatID:     chatID,
		httpClient: newDefaultHTTPClient(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}

	normalizedBaseURL, err := validateHTTPBaseURL(client.rawBaseURL, "telegram.api_base_url")
	if err != nil {
		return nil, err
	}
	client.apiBaseURL = normalizedBaseURL
	return client, nil
}

type telegramSendMessageRequest struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode,omitempty"`
}

type telegramAPIResponse struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
}

// SendMessage 推送文本消息；当长度超过 Telegram 4096 UTF-16 码元上限时自动顺序分段发送。
func (c *TelegramClient) SendMessage(ctx context.Context, text, parseMode string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(text) == "" {
		return app.ValidationError("telegram_empty_message", "Telegram 消息内容不能为空", nil)
	}

	chunks := splitTelegramMessage(text, maxTelegramMessageUTF16)
	mode := strings.TrimSpace(parseMode)
	for i, chunk := range chunks {
		payload, err := json.Marshal(telegramSendMessageRequest{
			ChatID:    c.chatID,
			Text:      chunk,
			ParseMode: mode,
		})
		if err != nil {
			return app.SystemError("telegram_marshal_failed", "序列化 Telegram 消息载荷失败", err)
		}
		if err := c.doPost(ctx, "sendMessage", "application/json", bytes.NewReader(payload)); err != nil {
			if len(chunks) > 1 {
				return app.SystemError(
					"telegram_send_failed",
					fmt.Sprintf("发送 Telegram 分段消息 (%d/%d) 失败: %s", i+1, len(chunks), redactSecrets(err.Error(), c.botToken)),
					err,
				)
			}
			return err
		}
	}
	return nil
}

// SendDocument 基于 mime/multipart 纯 Go 上传推送配置文件附件。
func (c *TelegramClient) SendDocument(ctx context.Context, filename string, content []byte, caption string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanName := strings.TrimSpace(filename)
	if cleanName == "" {
		return app.ValidationError("telegram_invalid_filename", "Telegram 文档文件名不能为空", nil)
	}
	baseName := filepath.Base(cleanName)
	if baseName == "." || baseName == ".." || baseName == string(filepath.Separator) || baseName == "" {
		return app.ValidationError("telegram_invalid_filename", fmt.Sprintf("Telegram 文档文件名非法: %s", cleanName), nil)
	}
	if len(content) == 0 {
		return app.ValidationError("telegram_empty_document", "Telegram 文档内容不能为空", nil)
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	if err := writer.WriteField("chat_id", c.chatID); err != nil {
		return app.SystemError("telegram_multipart_failed", "写入 Telegram chat_id 字段失败", err)
	}
	if trimmedCaption := strings.TrimSpace(caption); trimmedCaption != "" {
		safeCaption := truncateUTF16(trimmedCaption, maxTelegramCaptionUTF16)
		if err := writer.WriteField("caption", safeCaption); err != nil {
			return app.SystemError("telegram_multipart_failed", "写入 Telegram caption 字段失败", err)
		}
	}
	part, err := writer.CreateFormFile("document", baseName)
	if err != nil {
		return app.SystemError("telegram_multipart_failed", "创建 Telegram document 文件字段失败", err)
	}
	if _, err := part.Write(content); err != nil {
		return app.SystemError("telegram_multipart_failed", "写入 Telegram document 文件内容失败", err)
	}
	if err := writer.Close(); err != nil {
		return app.SystemError("telegram_multipart_failed", "关闭 Telegram multipart 载荷失败", err)
	}

	return c.doPost(ctx, "sendDocument", writer.FormDataContentType(), &buf)
}

func (c *TelegramClient) doPost(ctx context.Context, method, contentType string, body io.Reader) error {
	endpoint := fmt.Sprintf("%s/bot%s/%s", c.apiBaseURL, c.botToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return sanitizeTransportError("telegram_request_build", fmt.Sprintf("构建 Telegram %s 请求失败", method), err, c.botToken)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return sanitizeTransportError("telegram_request_failed", fmt.Sprintf("调用 Telegram %s 失败", method), err, c.botToken)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	if err != nil {
		return sanitizeTransportError("telegram_read_failed", fmt.Sprintf("读取 Telegram %s 响应失败", method), err, c.botToken)
	}

	var apiResp telegramAPIResponse
	decoded := json.Unmarshal(bytes.TrimSpace(respBody), &apiResp) == nil

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return c.apiError(method, resp.StatusCode, apiResp, decoded, respBody)
	}
	if decoded && !apiResp.OK {
		return c.apiError(method, resp.StatusCode, apiResp, true, respBody)
	}
	if !decoded {
		return app.SystemError(
			"telegram_decode_failed",
			redactSecrets(fmt.Sprintf("解析 Telegram %s 响应失败 (HTTP %d)", method, resp.StatusCode), c.botToken),
			nil,
		)
	}
	return nil
}

func (c *TelegramClient) apiError(method string, statusCode int, apiResp telegramAPIResponse, decoded bool, rawBody []byte) *app.AppError {
	var msg string
	switch {
	case decoded && apiResp.Description != "":
		code := apiResp.ErrorCode
		if code == 0 {
			code = statusCode
		}
		msg = fmt.Sprintf("Telegram %s 失败 (code %d): %s", method, code, apiResp.Description)
	case decoded && apiResp.ErrorCode != 0:
		msg = fmt.Sprintf("Telegram %s 失败 (code %d)", method, apiResp.ErrorCode)
	default:
		snippet := strings.TrimSpace(string(rawBody))
		if len(snippet) > 256 {
			snippet = snippet[:256] + "..."
		}
		if snippet != "" {
			msg = fmt.Sprintf("Telegram %s 失败 (HTTP %d): %s", method, statusCode, snippet)
		} else {
			msg = fmt.Sprintf("Telegram %s 失败 (HTTP %d)", method, statusCode)
		}
	}
	return app.SystemError("telegram_api_failed", redactSecrets(msg, c.botToken), nil)
}

func runeUTF16Len(r rune) int {
	if n := utf16.RuneLen(r); n > 0 {
		return n
	}
	return 1
}

func utf16Len(s string) int {
	total := 0
	for _, r := range s {
		total += runeUTF16Len(r)
	}
	return total
}

func splitTelegramMessage(text string, maxUnits int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if maxUnits <= 0 || utf16Len(text) <= maxUnits {
		return []string{text}
	}

	var chunks []string
	rem := text
	for rem != "" {
		rem = strings.TrimLeftFunc(rem, unicode.IsSpace)
		if rem == "" {
			break
		}
		if utf16Len(rem) <= maxUnits {
			chunks = append(chunks, strings.TrimRightFunc(rem, unicode.IsSpace))
			break
		}

		units := 0
		cut := 0
		lastNewline := -1
		lastSpace := -1
		for idx, r := range rem {
			ru := runeUTF16Len(r)
			if units+ru > maxUnits {
				cut = idx
				break
			}
			if r == '\n' {
				lastNewline = idx
			} else if r == ' ' || r == '\t' {
				lastSpace = idx
			}
			units += ru
			cut = idx + utf8.RuneLen(r)
		}

		if cut == 0 {
			_, size := utf8.DecodeRuneInString(rem)
			cut = size
			if chunk := strings.TrimRightFunc(rem[:cut], unicode.IsSpace); chunk != "" {
				chunks = append(chunks, chunk)
			}
			rem = rem[cut:]
			continue
		}

		var chunk string
		var next string
		switch {
		case lastNewline > 0 && strings.TrimSpace(rem[:lastNewline]) != "":
			chunk = rem[:lastNewline]
			next = rem[lastNewline+1:]
		case lastSpace > 0 && strings.TrimSpace(rem[:lastSpace]) != "":
			chunk = rem[:lastSpace]
			next = rem[lastSpace+1:]
		default:
			chunk = rem[:cut]
			next = rem[cut:]
		}

		if trimmed := strings.TrimRightFunc(chunk, unicode.IsSpace); trimmed != "" {
			chunks = append(chunks, trimmed)
		}
		rem = next
	}
	return chunks
}

func truncateUTF16(text string, maxUnits int) string {
	if maxUnits <= 0 || utf16Len(text) <= maxUnits {
		return text
	}
	ellipsis := "..."
	limit := maxUnits
	if maxUnits > len(ellipsis) {
		limit = maxUnits - len(ellipsis)
	} else {
		ellipsis = ""
	}

	units := 0
	cut := 0
	for idx, r := range text {
		ru := runeUTF16Len(r)
		if units+ru > limit {
			break
		}
		units += ru
		cut = idx + utf8.RuneLen(r)
	}
	return text[:cut] + ellipsis
}
