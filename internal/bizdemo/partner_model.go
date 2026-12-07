package bizdemo

import "time"

// 第三方应用检查状态。
const (
	PartnerCheckQueued      = "queued"
	PartnerCheckRunning     = "running"
	PartnerCheckCompleted   = "completed"
	PartnerCheckInterrupted = "interrupted"
	PartnerCheckFailed      = "failed"
)

// 第三方应用 Key / 检查的错误码，作为 API 契约的一部分。
const (
	PartnerCodeUnauthorized       = "unauthorized"
	PartnerCodeForbidden          = "forbidden"
	PartnerCodeAppDisabled        = "app_disabled"
	PartnerCodeRateLimited        = "rate_limited"
	PartnerCodeTooManyInFlight    = "too_many_in_flight"
	PartnerCodeIdempotency        = "idempotency_conflict"
	PartnerCodeNoHealthyAgent     = "no_healthy_agent"
	PartnerCodeCheckNotFound      = "check_not_found"
	PartnerCodeNoCapableAgent     = "no_capable_agent"
	PartnerCodeAgentUnavailable   = "agent_unavailable"
	PartnerCodeAgentUnreachable   = "agent_unreachable"
	PartnerCodeDispatchUncertain  = "dispatch_uncertain"
	PartnerCodePartnerInterrupted = "partner_interrupted"
	PartnerCodeNotApplicable      = "not_applicable"
	PartnerCodeBlockedTarget      = "blocked_target"
	PartnerCodeInvalidRequest     = "invalid_request"
)

// PartnerApp 是第三方应用。Admin/API 响应只返回 Key 前缀，不返回明文或哈希。
type PartnerApp struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	Description        string           `json:"description,omitempty"`
	Enabled            bool             `json:"enabled"`
	RateLimitPerMinute int              `json:"rate_limit_per_minute"`
	MaxInFlight        int              `json:"max_in_flight"`
	CreatedAt          time.Time        `json:"created_at"`
	UpdatedAt          time.Time        `json:"updated_at"`
	Keys               []PartnerKeyView `json:"keys,omitempty"`
	CheckCount         int              `json:"check_count"`
}

// PartnerKey 是数据库中的 Key 记录；Hash 只在内部分使用。
type PartnerKey struct {
	ID         string
	AppID      string
	Hash       string
	Prefix     string
	CreatedAt  time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
}

type PartnerKeyView struct {
	ID         string     `json:"id"`
	Prefix     string     `json:"prefix"`
	Active     bool       `json:"active"`
	CreatedAt  time.Time  `json:"created_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// PartnerCheck 是父任务。
type PartnerCheck struct {
	ID             string
	AppID          string
	AppName        string
	IdempotencyKey string
	RequestHash    string
	Mode           string
	Concurrency    int
	Total          int
	Completed      int
	OKItems        int
	FailedItems    int
	Status         string
	Error          string
	CreatedAt      time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
}

// PartnerChild 是一次派发到具体 Agent 的子任务。
type PartnerChild struct {
	ID          string
	CheckID     string
	AgentRowID  string
	AgentKey    string
	Region      string
	AgentName   string
	AgentJobID  string
	DispatchKey string
	BatchSize   int
	Status      string
	Error       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	FinishedAt  *time.Time
}

// PartnerResult 是单条节点结果。Index 始终是父任务原始输入序号（全局 1-based）。
type PartnerResult struct {
	Index     int           `json:"index"`
	Status    string        `json:"status,omitempty"`
	Protocol  string        `json:"protocol,omitempty"`
	Transport string        `json:"transport,omitempty"`
	Security  string        `json:"security,omitempty"`
	Name      string        `json:"name,omitempty"`
	Server    string        `json:"server,omitempty"`
	Port      uint16        `json:"port,omitempty"`
	Input     string        `json:"input,omitempty"`
	OK        bool          `json:"ok"`
	ErrorCode string        `json:"error_code,omitempty"`
	Error     string        `json:"error,omitempty"`
	TCP       *RemoteDetail `json:"tcp,omitempty"`
	Proxy     *RemoteDetail `json:"proxy,omitempty"`

	AgentID   string `json:"agent_id,omitempty"`
	AgentName string `json:"agent_name,omitempty"`
	Region    string `json:"region,omitempty"`

	FinishedAt time.Time `json:"finished_at"`
}

// PartnerAgentRef 是详情里的 Agent 摘要，明确返回地区。
type PartnerAgentRef struct {
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name,omitempty"`
	Region    string `json:"region,omitempty"`
	JobID     string `json:"job_id,omitempty"`
}

// PartnerCheckView 是 GET /api/v1/node-checks/{id} 的响应。
type PartnerCheckView struct {
	CheckID     string            `json:"check_id"`
	AppID       string            `json:"app_id"`
	AppName     string            `json:"app_name,omitempty"`
	Status      string            `json:"status"`
	Mode        string            `json:"mode"`
	Concurrency int               `json:"concurrency"`
	Total       int               `json:"total"`
	Completed   int               `json:"completed"`
	OKItems     int               `json:"ok_items"`
	FailedItems int               `json:"failed_items"`
	CreatedAt   time.Time         `json:"created_at"`
	StartedAt   *time.Time        `json:"started_at,omitempty"`
	FinishedAt  *time.Time        `json:"finished_at,omitempty"`
	Error       string            `json:"error,omitempty"`
	Agents      []PartnerAgentRef `json:"agents"`
	Results     []PartnerResult   `json:"results"`
}

// PartnerCreateRequest 是 POST /api/v1/node-checks 的请求体。
type PartnerCreateRequest struct {
	Nodes       []string `json:"nodes"`
	Mode        string   `json:"mode,omitempty"`
	Concurrency *int     `json:"concurrency,omitempty"`
}

// PartnerCreateResponse 是 202 响应；完整进度通过 GET 查询。
type PartnerCreateResponse struct {
	CheckID   string    `json:"check_id"`
	Status    string    `json:"status"`
	Total     int       `json:"total"`
	Completed int       `json:"completed"`
	CreatedAt time.Time `json:"created_at"`
	Self      string    `json:"self"`
}
