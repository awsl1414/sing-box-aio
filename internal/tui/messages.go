package tui

import (
	"time"

	"github.com/awsl1414/sing-box-aio/internal/cert"
	"github.com/awsl1414/sing-box-aio/internal/selfupdate"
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
	kind       noticeKind
	text       string
	persistent bool // true 时不被 clearNoticeLater() 自动清除，须由用户按 Esc 或后续消息替换。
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
	summary    string
	kind       noticeKind
	refresh    bool
	persistent bool
	err        error
}

// initSuccessMsg 承载初始化完成结果，供渲染「部署成功 · 立即连接」卡片或触发端口冲突决策菜单。
type initSuccessMsg struct {
	Opts   service.InitOptions
	Result *service.InitResult
	SubURL string
	QRCode string
	Err    error
}

type initPortConflictActionMsg struct {
	action    string
	opts      service.InitOptions
	conflicts []service.InitPortConflict
}

type initPortManualSubmitMsg struct {
	opts service.InitOptions
}

type busyTickMsg struct {
	startedAt time.Time
}

type busyStepState struct {
	title     string
	status    string // "pending" | "running" | "done" | "warn" | "error"
	startedAt time.Time
	elapsed   time.Duration
	detail    string
}

type initProgressMsg struct {
	event service.ProgressEvent
}

type initProgressClosedMsg struct{}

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

type switchTabMsg struct {
	tab viewTab
}

type openProtoReadinessGuideMsg struct {
	proto service.ProtocolSummary
}

type doctorLoadedMsg struct {
	report *sys.DoctorReport
	err    error
}

type sniProbeLoadedMsg struct {
	protoDisplay string
	results      []sys.SNIProbeResult
	err          error
}

type selfUpdateCheckedMsg struct {
	res *selfupdate.CheckResult
	err error
}

type selfUpdateAppliedMsg struct {
	res          *selfupdate.UpdateResult
	noRestartSub bool
	err          error
}
