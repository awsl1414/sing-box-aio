package notify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/awsl1414/sing-box-aio/internal/app"
	"github.com/awsl1414/sing-box-aio/internal/state"
)

const (
	// DefaultGitLabBaseURL 是 GitLab REST API v4 的默认实例地址。
	DefaultGitLabBaseURL = "https://gitlab.com"
	defaultGitLabBranch  = "main"
	defaultCommitMessage = "chore(sub): update subscription files"
)

// GitLabFile 描述待推送到 GitLab 仓库的单个订阅文件。
type GitLabFile struct {
	Path    string
	Content string
}

// GitLabFileLink 描述订阅文件对应的标准 GitLab REST API v4 Raw 直链。
type GitLabFileLink struct {
	Path       string `json:"path"`
	RawURL     string `json:"raw_url"`
	AuthRawURL string `json:"auth_raw_url,omitempty"`
}

// GitLabPushResult 描述一次 GitLab 批量提交的结果摘要。
type GitLabPushResult struct {
	CommitID     string
	ShortID      string
	Branch       string
	Created      []string
	Updated      []string
	SkippedFiles []string
	Skipped      bool
	FileLinks    []GitLabFileLink `json:"file_links,omitempty"`
}

// GitLabOption 用于自定义 GitLabClient 行为。
type GitLabOption func(*GitLabClient)

// WithGitLabHTTPClient 注入自定义 *http.Client（便于离线 httptest 或代理配置）。
func WithGitLabHTTPClient(client *http.Client) GitLabOption {
	return func(c *GitLabClient) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// GitLabClient 是纯 Go 实现的 GitLab REST API v4 客户端，不依赖外部 git CLI。
type GitLabClient struct {
	baseURL    string
	projectID  string
	branch     string
	token      string
	httpClient *http.Client
}

// NewGitLabClient 根据配置构造并校验 GitLabClient。
func NewGitLabClient(cfg state.GitLabConfig, opts ...GitLabOption) (*GitLabClient, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultGitLabBaseURL
	}
	normalizedBaseURL, err := validateHTTPBaseURL(baseURL, "gitlab.base_url")
	if err != nil {
		return nil, err
	}

	projectID := strings.TrimSpace(cfg.ProjectID)
	if projectID == "" {
		return nil, app.ValidationError("gitlab_invalid_config", "gitlab.project_id 不能为空", nil)
	}

	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch = defaultGitLabBranch
	}

	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return nil, app.ValidationError("gitlab_invalid_config", "gitlab.token 不能为空", nil)
	}
	if containsWhitespaceOrControl(token) {
		return nil, app.ValidationError("gitlab_invalid_config", "gitlab.token 包含非法空白或控制字符", nil)
	}

	client := &GitLabClient{
		baseURL:    normalizedBaseURL,
		projectID:  projectID,
		branch:     branch,
		token:      token,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}
	return client, nil
}

type gitLabFileResponse struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

type gitLabCommitRequest struct {
	Branch        string               `json:"branch"`
	CommitMessage string               `json:"commit_message"`
	Actions       []gitLabCommitAction `json:"actions"`
}

type gitLabCommitAction struct {
	Action   string `json:"action"`
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty"`
}

type gitLabCommitResponse struct {
	ID      string `json:"id"`
	ShortID string `json:"short_id"`
}

type gitLabAPIError struct {
	Message          json.RawMessage `json:"message"`
	Error            string          `json:"error"`
	ErrorDescription string          `json:"error_description"`
}

// BuildGitLabRawURL 为指定仓库文件构造标准 GitLab REST API v4 Raw 直链。
// 默认 withToken=false 时绝不读取或嵌入 token；仅在显式传入 true 时附加 private_token 查询参数。
func BuildGitLabRawURL(cfg state.GitLabConfig, filePath string, withToken bool) (string, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultGitLabBaseURL
	}
	normalizedBaseURL, err := validateHTTPBaseURL(baseURL, "gitlab.base_url")
	if err != nil {
		return "", err
	}

	projectID := strings.TrimSpace(cfg.ProjectID)
	if projectID == "" {
		return "", app.ValidationError("gitlab_invalid_config", "gitlab.project_id 不能为空", nil)
	}

	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch = defaultGitLabBranch
	}

	cleanPath, err := validateGitLabFilePath(filePath)
	if err != nil {
		return "", err
	}

	rawURL := buildGitLabRawURL(normalizedBaseURL, projectID, branch, cleanPath)
	if !withToken {
		return rawURL, nil
	}

	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return "", app.ValidationError("gitlab_invalid_config", "gitlab.token 不能为空", nil)
	}
	if containsWhitespaceOrControl(token) {
		return "", app.ValidationError("gitlab_invalid_config", "gitlab.token 包含非法空白或控制字符", nil)
	}
	return rawURL + "&private_token=" + url.QueryEscape(token), nil
}

func buildGitLabRawURL(baseURL, projectID, branch, cleanPath string) string {
	return fmt.Sprintf(
		"%s/api/v4/projects/%s/repository/files/%s/raw?ref=%s",
		baseURL,
		url.PathEscape(projectID),
		url.PathEscape(cleanPath),
		url.QueryEscape(branch),
	)
}

// PushFiles 先逐文件探测仓库现状以区分 create/update 并跳过未变更文件，
// 随后通过 GitLab Commits API 原子批量提交所有变更。
func (c *GitLabClient) PushFiles(ctx context.Context, files []GitLabFile, commitMessage string) (*GitLabPushResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(files) == 0 {
		return nil, app.ValidationError("gitlab_empty_files", "待推送文件列表不能为空", nil)
	}

	normalizedFiles := make([]GitLabFile, 0, len(files))
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		cleanPath, err := validateGitLabFilePath(f.Path)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[cleanPath]; exists {
			return nil, app.ValidationError("gitlab_duplicate_path", fmt.Sprintf("重复的文件路径: %s", cleanPath), nil)
		}
		seen[cleanPath] = struct{}{}
		normalizedFiles = append(normalizedFiles, GitLabFile{
			Path:    cleanPath,
			Content: f.Content,
		})
	}

	msg := strings.TrimSpace(commitMessage)
	if msg == "" {
		msg = defaultCommitMessage
	}

	result := &GitLabPushResult{
		Branch: c.branch,
	}
	actions := make([]gitLabCommitAction, 0, len(normalizedFiles))

	for _, f := range normalizedFiles {
		action, err := c.probeFileAction(ctx, f)
		if err != nil {
			return nil, err
		}
		if action == "" {
			result.SkippedFiles = append(result.SkippedFiles, f.Path)
			continue
		}
		encoding := "text"
		content := f.Content
		if !utf8.ValidString(content) {
			encoding = "base64"
			content = base64.StdEncoding.EncodeToString([]byte(content))
		}
		actions = append(actions, gitLabCommitAction{
			Action:   action,
			FilePath: f.Path,
			Content:  content,
			Encoding: encoding,
		})
		if action == "create" {
			result.Created = append(result.Created, f.Path)
		} else {
			result.Updated = append(result.Updated, f.Path)
		}
	}

	result.FileLinks = make([]GitLabFileLink, 0, len(normalizedFiles))
	for _, f := range normalizedFiles {
		result.FileLinks = append(result.FileLinks, GitLabFileLink{
			Path:   f.Path,
			RawURL: buildGitLabRawURL(c.baseURL, c.projectID, c.branch, f.Path),
		})
	}

	if len(actions) == 0 {
		result.Skipped = true
		return result, nil
	}

	commitResp, err := c.createCommit(ctx, msg, actions)
	if err != nil {
		return nil, err
	}
	result.CommitID = commitResp.ID
	result.ShortID = commitResp.ShortID
	return result, nil
}

func (c *GitLabClient) probeFileAction(ctx context.Context, file GitLabFile) (string, error) {
	endpoint := fmt.Sprintf(
		"%s/api/v4/projects/%s/repository/files/%s?ref=%s",
		c.baseURL,
		url.PathEscape(c.projectID),
		url.PathEscape(file.Path),
		url.QueryEscape(c.branch),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", sanitizeTransportError("gitlab_request_build", "构建 GitLab 文件探测请求失败", err, c.token)
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", sanitizeTransportError("gitlab_request_failed", "探测 GitLab 文件失败", err, c.token)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotFound:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return "create", nil
	case http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxFileReadBytes))
		if err != nil {
			return "", sanitizeTransportError("gitlab_read_failed", "读取 GitLab 文件响应失败", err, c.token)
		}
		if existing, ok := decodeGitLabFileContent(body); ok && existing == file.Content {
			return "", nil
		}
		return "update", nil
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return "", c.apiError("gitlab_probe_failed", "探测 GitLab 文件", resp.StatusCode, body)
	}
}

func (c *GitLabClient) createCommit(ctx context.Context, message string, actions []gitLabCommitAction) (*gitLabCommitResponse, error) {
	endpoint := fmt.Sprintf(
		"%s/api/v4/projects/%s/repository/commits",
		c.baseURL,
		url.PathEscape(c.projectID),
	)
	payload, err := json.Marshal(gitLabCommitRequest{
		Branch:        c.branch,
		CommitMessage: message,
		Actions:       actions,
	})
	if err != nil {
		return nil, app.SystemError("gitlab_marshal_failed", "序列化 GitLab 提交载荷失败", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, sanitizeTransportError("gitlab_request_build", "构建 GitLab 提交请求失败", err, c.token)
	}
	req.Header.Set("PRIVATE-TOKEN", c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, sanitizeTransportError("gitlab_request_failed", "提交 GitLab 变更失败", err, c.token)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	if err != nil {
		return nil, sanitizeTransportError("gitlab_read_failed", "读取 GitLab 提交响应失败", err, c.token)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.apiError("gitlab_commit_failed", "提交 GitLab 变更", resp.StatusCode, body)
	}

	var commitResp gitLabCommitResponse
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &commitResp); err != nil {
			return nil, app.SystemError(
				"gitlab_decode_failed",
				redactSecrets(fmt.Sprintf("解析 GitLab 提交响应失败: %v", err), c.token),
				nil,
			)
		}
	}
	return &commitResp, nil
}

func (c *GitLabClient) apiError(code, action string, statusCode int, body []byte) *app.AppError {
	detail := extractGitLabErrorDetail(body)
	var msg string
	if detail != "" {
		msg = fmt.Sprintf("%s失败 (HTTP %d): %s", action, statusCode, detail)
	} else {
		msg = fmt.Sprintf("%s失败 (HTTP %d)", action, statusCode)
	}
	return app.SystemError(code, redactSecrets(msg, c.token), nil)
}

func extractGitLabErrorDetail(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var apiErr gitLabAPIError
	if err := json.Unmarshal(trimmed, &apiErr); err == nil {
		if len(apiErr.Message) > 0 {
			var strMsg string
			if err := json.Unmarshal(apiErr.Message, &strMsg); err == nil && strMsg != "" {
				return strMsg
			}
			return string(bytes.TrimSpace(apiErr.Message))
		}
		if apiErr.ErrorDescription != "" {
			return apiErr.ErrorDescription
		}
		if apiErr.Error != "" {
			return apiErr.Error
		}
	}
	s := string(trimmed)
	if len(s) > 256 {
		return s[:256] + "..."
	}
	return s
}

func decodeGitLabFileContent(body []byte) (string, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "", false
	}
	var fileResp gitLabFileResponse
	if err := json.Unmarshal(trimmed, &fileResp); err != nil {
		return "", false
	}
	if fileResp.Encoding == "" && fileResp.Content == "" {
		return "", false
	}
	switch fileResp.Encoding {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(fileResp.Content)
		if err != nil {
			return "", false
		}
		return string(decoded), true
	case "text", "":
		return fileResp.Content, true
	default:
		return "", false
	}
}

func validateGitLabFilePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", app.ValidationError("gitlab_invalid_path", "文件路径不能为空", nil)
	}
	if strings.ContainsRune(p, '\x00') || strings.ContainsAny(p, "\r\n\\") {
		return "", app.ValidationError("gitlab_invalid_path", fmt.Sprintf("文件路径包含非法字符: %s", p), nil)
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return "", app.ValidationError("gitlab_invalid_path", fmt.Sprintf("文件路径不能以 / 开头或结尾: %s", p), nil)
	}
	segments := strings.Split(p, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", app.ValidationError("gitlab_invalid_path", fmt.Sprintf("文件路径包含非法路径段: %s", p), nil)
		}
	}
	return p, nil
}
