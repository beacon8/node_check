package agent

import (
	"time"
)

// 任务状态。
const (
	StatusQueued      = "queued"
	StatusRunning     = "running"
	StatusCompleted   = "completed"
	StatusInterrupted = "interrupted"
)

// 检测模式。
type Mode string

const (
	ModeTCP   Mode = "tcp"
	ModeProxy Mode = "proxy"
	ModeBoth  Mode = "both"
)

func ParseMode(raw string) (Mode, bool) {
	switch Mode(raw) {
	case "":
		return ModeBoth, true
	case ModeTCP, ModeProxy, ModeBoth:
		return Mode(raw), true
	default:
		return "", false
	}
}

// 任务级错误码。
const (
	CodeInvalidLink         = "invalid_link"
	CodeUnsupportedProtocol = "unsupported_protocol"
	CodeInterrupted         = "interrupted"
	CodeInternalError       = "internal_error"
	CodeNotApplicable       = "not_applicable"
	CodeBlockedTarget       = "blocked_target"
)

type Result struct {
	Index     int    `json:"index"`
	Protocol  string `json:"protocol,omitempty"`
	Transport string `json:"transport,omitempty"`
	Security  string `json:"security,omitempty"`
	Name      string `json:"name,omitempty"`
	Server    string `json:"server,omitempty"`
	Port      uint16 `json:"port,omitempty"`
	Input     string `json:"input,omitempty"` // 已脱敏，不含 UUID/密码
	OK        bool   `json:"ok"`

	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`

	TCP   *CheckDetail `json:"tcp,omitempty"`
	Proxy *CheckDetail `json:"proxy,omitempty"`

	FinishedAt time.Time `json:"finished_at"`
}

// CheckDetail 复用 probe.CheckResult 的 JSON 结构，便于 API 稳定。
type CheckDetail struct {
	OK               bool   `json:"ok"`
	LatencyMS        int64  `json:"latency_ms"`
	ColdLatencyMS    int64  `json:"cold_latency_ms,omitempty"`
	ReusedConnection bool   `json:"reused_connection,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	Error            string `json:"error,omitempty"`
}

type Job struct {
	ID          string     `json:"job_id"`
	AgentID     string     `json:"agent_id"`
	Mode        Mode       `json:"mode"`
	Concurrency int        `json:"concurrency"`
	Total       int        `json:"total"`
	Completed   int        `json:"completed"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	Results     []Result   `json:"results"`
}

type JobRequest struct {
	Nodes       []string `json:"nodes"`
	Mode        string   `json:"mode,omitempty"`
	Concurrency *int     `json:"concurrency,omitempty"`
}
