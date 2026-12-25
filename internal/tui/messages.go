package tui

import (
	"time"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/service"
	"github.com/awsl1414/sing-box-aio/internal/state"
	"github.com/awsl1414/sing-box-aio/internal/sys"
)

type noticeKind int

const (
	noticeNone noticeKind = iota
	noticeOK
	noticeWarn
	noticeErr
)

type notice struct {
	kind noticeKind
	text string
}

// snapshotMsg 携带一次完整的只读业务状态快照，避免 TUI 在 View 中发起 I/O。
type snapshotMsg struct {
	uninitialized bool
	status        *service.StatusReport
	rawState      *state.State
	protocols     []service.ProtocolSummary
	certs         []cert.CertStatus
	providers     []state.CertProvider
	presets       []service.RoutePresetInfo
	rulesets      *service.RulesetListResult
	serverRules   []state.ServerRule
	customRules   []state.CustomRule
	outbounds     []state.ExternalOutbound
	dashboard     *service.DashboardInfo
	err           error
}

type actionDoneMsg struct {
	summary string
	kind    noticeKind
	refresh bool
	err     error
}

// initSuccessMsg 承载初始化完成结果，供 Wave 2 渲染「部署成功 · 立即连接」卡片。
type initSuccessMsg struct {
	Result *service.InitResult
	SubURL string
	QRCode string
	Err    error
}

type busyTickMsg struct {
	startedAt time.Time
}

type logsLoadedMsg struct {
	content string
	err     error
}

type stateExportedMsg struct {
	path   string
	redact bool
	err    error
}

type clearNoticeMsg struct {
	seq int
}

type gitlabPushedMsg struct {
	commitID string
	branch   string
	links    []service.GitLabDirectLink
	err      error
}

type gitlabLinksMsg struct {
	links     []service.GitLabDirectLink
	withToken bool
	showQR    bool
	err       error
}

type doctorLoadedMsg struct {
	report *sys.DoctorReport
	err    error
}
