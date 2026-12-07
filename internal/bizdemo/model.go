package bizdemo

import (
	"time"

	"nodecheck/internal/capability"
)

type User struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

const RoleAdmin = "admin"
const RoleUser = "user"

type Agent struct {
	ID          string `json:"id"`
	AgentKey    string `json:"agent_id"`
	DisplayName string `json:"display_name"`
	Region      string `json:"region"`
	APIURL      string `json:"api_url"`
	Token       string `json:"-"`
	Enabled     bool   `json:"enabled"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	LastCheckAt *time.Time `json:"last_check_at,omitempty"`
	LastCheckOK *bool      `json:"last_check_ok,omitempty"`
	LastOKAt    *time.Time `json:"last_ok_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
}

type Job struct {
	ID           string     `json:"id"`
	UserID       string     `json:"user_id"`
	AgentRowID   string     `json:"agent_row_id"`
	AgentJobID   string     `json:"agent_job_id"`
	Mode         string     `json:"mode"`
	Concurrency  int        `json:"concurrency"`
	Total        int        `json:"total"`
	Completed    int        `json:"completed"`
	Status       string     `json:"status"`
	AgentError   string     `json:"agent_error,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
}

// Verification 是一次 /api/v1/info + AGENT_ID 校验的结构化结果。
// Code/Hint 用于区分“没装好、Token 错、标识不匹配”等原因，并给出下一步引导。
type Verification struct {
	OK              bool   `json:"ok"`
	Code            string `json:"code,omitempty"`
	Message         string `json:"message"`
	Hint            string `json:"hint,omitempty"`
	ExpectedAgentID string `json:"expected_agent_id,omitempty"`
	ActualAgentID   string `json:"actual_agent_id,omitempty"`
	AgentVersion    string `json:"agent_version,omitempty"`
	RunningJobs     int    `json:"running_jobs"`
	QueuedJobs      int    `json:"queued_jobs"`
}

// InstallCommand 是管理员可复制到目标 Linux 终端的安装命令。
// 命令中绝不包含 Token；安装脚本在目标终端用隐藏输入读取。
type InstallCommand struct {
	AgentID    string   `json:"agent_id"`
	Version    string   `json:"version"`
	Listen     string   `json:"listen"`
	ScriptURL  string   `json:"script_url"`
	BaseURL    string   `json:"base_url"`
	Command    string   `json:"command"`
	TokenNote  string   `json:"token_note"`
	Steps      []string `json:"steps"`
	AssetsHint string   `json:"assets_hint,omitempty"`
}

// AgentView 是管理端展示用的 Agent 信息，绝不返回 Token。
type AgentView struct {
	ID          string `json:"id"`
	AgentID     string `json:"agent_id"`
	DisplayName string `json:"display_name"`
	Region      string `json:"region"`
	APIURL      string `json:"api_url"`
	Enabled     bool   `json:"enabled"`
	HasToken    bool   `json:"has_token"`

	LastCheckAt *time.Time `json:"last_check_at,omitempty"`
	LastCheckOK *bool      `json:"last_check_ok,omitempty"`
	LastOKAt    *time.Time `json:"last_ok_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`

	// Reachable 为 nil 表示尚未检查；JobsKnown=false 时 Running/Queued 为 null，表示“未知”而不是 0。
	Reachable   *bool `json:"reachable"`
	JobsKnown   bool  `json:"jobs_known"`
	RunningJobs *int  `json:"running_jobs"`
	QueuedJobs  *int  `json:"queued_jobs"`

	Verification *Verification `json:"verification,omitempty"`
}

// JobView 用于列表与详情。详情才有 Results。
type JobView struct {
	ID           string     `json:"id"`
	UserID       string     `json:"user_id"`
	UserName     string     `json:"user_name"`
	AgentRowID   string     `json:"agent_row_id"`
	AgentID      string     `json:"agent_id"`
	AgentName    string     `json:"agent_name"`
	Region       string     `json:"region"`
	Mode         string     `json:"mode"`
	Concurrency  int        `json:"concurrency"`
	Total        int        `json:"total"`
	Completed    int        `json:"completed"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`

	Results    []RemoteResult `json:"results,omitempty"`
	Stale      bool           `json:"stale"`
	AgentError string         `json:"agent_error,omitempty"`
}

// 以下为 Agent API 的 DTO，字段与 Agent 响应保持一致。
type RemoteDetail struct {
	OK               bool   `json:"ok"`
	LatencyMS        int64  `json:"latency_ms"`
	ColdLatencyMS    int64  `json:"cold_latency_ms,omitempty"`
	ReusedConnection bool   `json:"reused_connection,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	Error            string `json:"error,omitempty"`
}

type RemoteResult struct {
	Index      int           `json:"index"`
	Protocol   string        `json:"protocol,omitempty"`
	Transport  string        `json:"transport,omitempty"`
	Security   string        `json:"security,omitempty"`
	Name       string        `json:"name,omitempty"`
	Server     string        `json:"server,omitempty"`
	Port       uint16        `json:"port,omitempty"`
	Input      string        `json:"input,omitempty"`
	OK         bool          `json:"ok"`
	ErrorCode  string        `json:"error_code,omitempty"`
	Error      string        `json:"error,omitempty"`
	TCP        *RemoteDetail `json:"tcp,omitempty"`
	Proxy      *RemoteDetail `json:"proxy,omitempty"`
	FinishedAt time.Time     `json:"finished_at"`
}

type RemoteJob struct {
	JobID       string         `json:"job_id"`
	AgentID     string         `json:"agent_id"`
	Mode        string         `json:"mode"`
	Concurrency int            `json:"concurrency"`
	Total       int            `json:"total"`
	Completed   int            `json:"completed"`
	Status      string         `json:"status"`
	CreatedAt   time.Time      `json:"created_at"`
	StartedAt   *time.Time     `json:"started_at,omitempty"`
	FinishedAt  *time.Time     `json:"finished_at,omitempty"`
	Results     []RemoteResult `json:"results"`
}

type RemoteInfo struct {
	AgentID string `json:"agent_id"`
	Version string `json:"version"`
	Jobs    struct {
		Running int `json:"running"`
		Queued  int `json:"queued"`
	} `json:"jobs"`
	Limits struct {
		DefaultConcurrency int `json:"default_concurrency"`
		MaxConcurrency     int `json:"max_concurrency"`
		MaxNodesPerJob     int `json:"max_nodes_per_job"`
	} `json:"limits"`
	SupportedProtocols []string             `json:"supported_protocols"`
	SupportedModes     []string             `json:"supported_modes"`
	Capabilities       *capability.AgentSet `json:"capabilities,omitempty"`
}
