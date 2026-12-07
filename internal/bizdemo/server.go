package bizdemo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/uuid/v5"
)

type Server struct {
	store   *Store
	client  *AgentClient
	logger  *slog.Logger
	version string
	webDir  string

	installBaseURL string
	installListen  string
	releaseDir     string
	releaseVersion string

	partnerLimiter *partnerRateLimiter
	partnerMu      sync.Mutex
	partnerEngine  *PartnerEngine
	healthRunning  atomic.Bool
}

func NewServer(store *Store, client *AgentClient, version string, logger *slog.Logger) (*Server, error) {
	if store == nil {
		return nil, errors.New("store 不能为空")
	}
	if client == nil {
		client = NewAgentClient()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		store: store, client: client, version: version, logger: logger,
		installListen: "127.0.0.1:8787", releaseVersion: version,
		partnerLimiter: newPartnerRateLimiter(),
	}, nil
}

// SetInstaller 配置安装命令与发行文件托管。
// baseURL 为空时，若 releaseDir 下有 v<version>/install.sh，则用当前请求的地址拼出本机下载地址。
func (s *Server) SetInstaller(releaseDir, baseURL, listen, version string) {
	s.releaseDir = strings.TrimSpace(releaseDir)
	s.installBaseURL = strings.TrimSpace(baseURL)
	if value := strings.TrimSpace(listen); value != "" {
		s.installListen = value
	}
	if value := strings.TrimSpace(version); value != "" {
		s.releaseVersion = value
	}
}

type userContextKey struct{}

func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/agents", s.handleListEnabledAgents)
	api.HandleFunc("POST /api/v1/jobs", s.handleCreateJob)
	api.HandleFunc("GET /api/v1/jobs", s.handleListJobs)
	api.HandleFunc("GET /api/v1/jobs/{jobID}", s.handleGetJob)

	api.HandleFunc("GET /api/v1/admin/agents", s.adminOnly(s.handleAdminListAgents))
	api.HandleFunc("POST /api/v1/admin/agents", s.adminOnly(s.handleAdminCreateAgent))
	api.HandleFunc("PUT /api/v1/admin/agents/{agentID}", s.adminOnly(s.handleAdminUpdateAgent))
	api.HandleFunc("POST /api/v1/admin/agents/{agentID}/test", s.adminOnly(s.handleAdminTestAgent))
	api.HandleFunc("POST /api/v1/admin/agents/{agentID}/enabled", s.adminOnly(s.handleAdminSetEnabled))
	api.HandleFunc("GET /api/v1/admin/agents/{agentID}/install", s.adminOnly(s.handleAdminInstallAgent))
	api.HandleFunc("GET /api/v1/admin/jobs", s.adminOnly(s.handleAdminListJobs))
	api.HandleFunc("GET /api/v1/admin/users", s.adminOnly(s.handleAdminListUsers))
	api.HandleFunc("GET /api/v1/admin/partner-apps", s.adminOnly(s.handleAdminListPartnerApps))
	api.HandleFunc("POST /api/v1/admin/partner-apps", s.adminOnly(s.handleAdminCreatePartnerApp))
	api.HandleFunc("PATCH /api/v1/admin/partner-apps/{appID}", s.adminOnly(s.handleAdminUpdatePartnerApp))
	api.HandleFunc("POST /api/v1/admin/partner-apps/{appID}/keys", s.adminOnly(s.handleAdminIssuePartnerKey))
	api.HandleFunc("POST /api/v1/admin/partner-apps/{appID}/revoke", s.adminOnly(s.handleAdminRevokePartnerKeys))
	api.HandleFunc("GET /api/v1/admin/partner-checks", s.adminOnly(s.handleAdminListPartnerChecks))
	api.HandleFunc("GET /api/v1/admin/partner-checks/{checkID}", s.adminOnly(s.handleAdminGetPartnerCheck))

	root := http.NewServeMux()
	root.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.version, "time": time.Now().UTC()})
	})
	root.HandleFunc("/downloads/", s.handleDownloads)
	root.HandleFunc("GET /api/v1/capabilities", s.requirePartnerApp(s.handlePartnerCapabilities))
	root.HandleFunc("POST /api/v1/node-checks", s.requirePartnerApp(s.handlePartnerCreateCheck))
	root.HandleFunc("GET /api/v1/node-checks/{checkID}", s.requirePartnerApp(s.handlePartnerGetCheck))
	root.Handle("/api/v1/", s.requireUser(api))
	root.HandleFunc("/", s.handleSPA)
	return s.logRequests(root)
}

// SetWebDir 配置前端构建产物目录；为空时根路径返回未构建提示。
// 前端是本仓库的演示页面，正式环境可由现有业务系统自行托管。
func (s *Server) SetWebDir(dir string) {
	if dir == "" {
		s.webDir = ""
		return
	}
	if abs, err := filepath.Abs(dir); err == nil {
		s.webDir = abs
	} else {
		s.webDir = dir
	}
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if s.webDir == "" {
		writeAPIError(w, http.StatusNotFound, "web_not_built", "前端未构建或未配置 -web 目录")
		return
	}
	indexPath := filepath.Join(s.webDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		writeAPIError(w, http.StatusNotFound, "web_not_built", "前端构建产物不存在，请先在 web/ 执行 npm install && npm run build")
		return
	}
	cleanPath := filepath.Clean("/" + r.URL.Path)
	filePath := filepath.Join(s.webDir, cleanPath)
	if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
		if strings.HasPrefix(cleanPath, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, filePath)
		return
	}
	// 带扩展名的静态资源缺失时直接 404，避免把 HTML 当作 JS 返回。
	if filepath.Ext(cleanPath) != "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, indexPath)
}

// handleDownloads 只读托管发版目录（/downloads/v<version>/...），不返回目录列表。
// 安装脚本和二进制包不含凭据，因此允许目标机在未登录状态下下载。
func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	if s.releaseDir == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	relative := strings.TrimPrefix(r.URL.Path, "/downloads/")
	clean := strings.TrimPrefix(path.Clean("/"+relative), "/")
	if clean == "" || clean == "." || strings.HasSuffix(relative, "/") {
		http.NotFound(w, r)
		return
	}
	full := filepath.Join(s.releaseDir, filepath.FromSlash(clean))
	base, err := filepath.Abs(s.releaseDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	target, err := filepath.Abs(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if rel, err := filepath.Rel(base, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasSuffix(clean, ".tar.gz") || strings.HasSuffix(clean, "SHA256SUMS") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeFile(w, r, target)
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID := strings.TrimSpace(r.Header.Get("X-User-Id"))
		if userID == "" {
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "缺少演示用户头 X-User-Id")
			return
		}
		user, err := s.store.User(userID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeAPIError(w, http.StatusUnauthorized, "unauthorized", "用户不存在")
				return
			}
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取用户失败")
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r)
		if user == nil || user.Role != RoleAdmin {
			writeAPIError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
			return
		}
		next(w, r)
	}
}

func currentUser(r *http.Request) *User {
	user, _ := r.Context().Value(userContextKey{}).(*User)
	return user
}

func (s *Server) handleListEnabledAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.ListAgents()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 列表失败")
		return
	}
	items := make([]map[string]string, 0, len(agents))
	for _, agent := range agents {
		if !agent.Enabled {
			continue
		}
		items = append(items, map[string]string{
			"id":           agent.ID,
			"agent_id":     agent.AgentKey,
			"display_name": agent.DisplayName,
			"region":       agent.Region,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type createJobPayload struct {
	AgentID     string   `json:"agent_id"`
	Nodes       []string `json:"nodes"`
	Mode        string   `json:"mode,omitempty"`
	Concurrency *int     `json:"concurrency,omitempty"`
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	var payload createJobPayload
	if !decodeJSON(w, r, &payload) {
		return
	}
	payload.AgentID = strings.TrimSpace(payload.AgentID)
	if payload.AgentID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_agent", "请选择检测服务器")
		return
	}
	if len(payload.Nodes) == 0 {
		writeAPIError(w, http.StatusBadRequest, "empty_nodes", "节点列表不能为空")
		return
	}
	if len(payload.Nodes) > 500 {
		writeAPIError(w, http.StatusBadRequest, "too_many_nodes", "单次最多提交 500 个节点")
		return
	}
	switch payload.Mode {
	case "", "tcp", "proxy", "both":
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_mode", "mode 只支持 tcp、proxy、both")
		return
	}
	if payload.Concurrency != nil && *payload.Concurrency < 1 {
		writeAPIError(w, http.StatusBadRequest, "invalid_concurrency", "并发数必须是正整数")
		return
	}

	agent, err := s.store.Agent(payload.AgentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "agent_not_found", "检测服务器不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	if !agent.Enabled {
		writeAPIError(w, http.StatusConflict, "agent_disabled", "该检测服务器已停用，不能提交新任务")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	remote, err := s.client.CreateJob(ctx, agent, payload.Nodes, payload.Mode, payload.Concurrency)
	now := time.Now().UTC()
	if err != nil {
		_ = s.store.MarkAgentContact(agent.ID, false, err.Error(), now)
		s.logger.Warn("提交 Agent 任务失败", "agent_id", agent.AgentKey, "error", err)
		writeAPIError(w, http.StatusBadGateway, "agent_unreachable", err.Error())
		return
	}
	_ = s.store.MarkAgentContact(agent.ID, true, "", now)

	job := &Job{
		ID:           "bj_" + uuid.Must(uuid.NewV4()).String(),
		UserID:       user.ID,
		AgentRowID:   agent.ID,
		AgentJobID:   remote.JobID,
		Mode:         remote.Mode,
		Concurrency:  remote.Concurrency,
		Total:        remote.Total,
		Completed:    remote.Completed,
		Status:       remote.Status,
		CreatedAt:    now,
		UpdatedAt:    now,
		LastSyncedAt: &now,
	}
	if job.Mode == "" {
		job.Mode = payload.Mode
		if job.Mode == "" {
			job.Mode = "both"
		}
	}
	if job.Concurrency == 0 {
		job.Concurrency = 5
		if payload.Concurrency != nil {
			job.Concurrency = *payload.Concurrency
		}
	}
	if job.Total == 0 {
		job.Total = len(payload.Nodes)
	}
	if err := s.store.CreateJob(job); err != nil {
		s.logger.Error("保存任务失败（Agent 已接收任务）", "agent_job_id", remote.JobID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "Agent 已接收任务，但业务系统保存任务映射失败")
		return
	}
	view, err := s.store.JobView(job.ID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务失败")
		return
	}
	view.Results = []RemoteResult{}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, view)
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	s.listJobs(w, r, currentUser(r))
}

func (s *Server) handleAdminListJobs(w http.ResponseWriter, r *http.Request) {
	s.listJobs(w, r, currentUser(r))
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request, user *User) {
	filter := JobFilter{
		UserID:     strings.TrimSpace(r.URL.Query().Get("user_id")),
		AgentRowID: strings.TrimSpace(r.URL.Query().Get("agent_id")),
		Limit:      queryInt(r, "limit", 100),
		Offset:     queryInt(r, "offset", 0),
	}
	if user.Role != RoleAdmin {
		filter.UserID = user.ID
		filter.AgentRowID = ""
	}
	items, total, err := s.store.ListJobs(filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	jobID := strings.TrimSpace(r.PathValue("jobID"))
	job, err := s.store.Job(jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "job_not_found", "任务不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务失败")
		return
	}
	// 非管理员只能读取自己的任务；返回 404 避免泄露任务是否存在。
	if job.UserID != user.ID && user.Role != RoleAdmin {
		writeAPIError(w, http.StatusNotFound, "job_not_found", "任务不存在")
		return
	}
	agent, err := s.store.Agent(job.AgentRowID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	view, err := s.store.JobView(job.ID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务失败")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	remoteJob, remoteErr := s.client.GetJob(ctx, agent, url.PathEscape(job.AgentJobID))
	now := time.Now().UTC()
	if remoteErr != nil {
		_ = s.store.MarkAgentContact(agent.ID, false, remoteErr.Error(), now)
		_ = s.store.UpdateJobError(job.ID, remoteErr.Error(), now)
		view.Stale = true
		view.AgentError = remoteErr.Error()
		view.Results = nil
		writeJSON(w, http.StatusOK, view)
		return
	}
	_ = s.store.MarkAgentContact(agent.ID, true, "", now)
	_ = s.store.UpdateJobProgress(job.ID, remoteJob.Total, remoteJob.Completed, remoteJob.Status, now)
	view.Total = remoteJob.Total
	view.Completed = remoteJob.Completed
	view.Status = remoteJob.Status
	view.LastSyncedAt = &now
	view.UpdatedAt = now
	view.Stale = false
	view.AgentError = ""
	view.Results = remoteJob.Results
	if view.Results == nil {
		view.Results = []RemoteResult{}
	}
	writeJSON(w, http.StatusOK, view)
}

// ---- 管理员 Agent 管理 ----

func (s *Server) handleAdminListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.ListAgents()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 列表失败")
		return
	}
	views := make([]AgentView, len(agents))
	var wg sync.WaitGroup
	for i := range agents {
		wg.Add(1)
		go func(index int, agent Agent) {
			defer wg.Done()
			views[index] = s.probeAgent(agent, 4*time.Second)
		}(i, agents[i])
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"items": views})
}

func (s *Server) probeAgent(agent Agent, timeout time.Duration) AgentView {
	verification, _ := s.verifyAgent(&agent, timeout)
	view := buildAgentView(&agent)
	applyVerification(&view, verification, time.Now().UTC())
	return view
}

// verifyAgent 调用 /api/v1/info、核对 AGENT_ID，并记录最近一次联系结果。
// 失败原因用 Verification.Code 区分；成功时返回运行/排队数。
func (s *Server) verifyAgent(agent *Agent, timeout time.Duration) (*Verification, *RemoteInfo) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	info, err := s.client.Info(ctx, agent)
	now := time.Now().UTC()
	verification := &Verification{ExpectedAgentID: agent.AgentKey}
	if err != nil {
		verification.Message = err.Error()
		var remoteErr *RemoteError
		if errors.As(err, &remoteErr) {
			verification.Code = remoteErr.Code
			verification.Hint = remoteErr.Hint
			verification.ActualAgentID = remoteErr.Actual
			if remoteErr.Message != "" {
				verification.Message = remoteErr.Message
			}
			if verification.Hint == "" {
				verification.Hint = verifyHint(verification.Code)
			}
		} else {
			verification.Code = VerifyHTTPError
			verification.Hint = verifyHint(verification.Code)
		}
		_ = s.store.MarkAgentContact(agent.ID, false, verification.Message, now)
		return verification, nil
	}
	verification.OK = true
	verification.Message = fmt.Sprintf("连接成功：Agent %s，版本 %s，运行 %d，排队 %d", info.AgentID, info.Version, info.Jobs.Running, info.Jobs.Queued)
	verification.AgentVersion = info.Version
	verification.RunningJobs = info.Jobs.Running
	verification.QueuedJobs = info.Jobs.Queued
	_ = s.store.MarkAgentContact(agent.ID, true, "", now)
	if info.Capabilities != nil {
		if payload, marshalErr := json.Marshal(info.Capabilities); marshalErr == nil {
			_ = s.store.SetAgentCapabilities(agent.ID, string(payload), now)
		}
	}
	return verification, info
}

func applyVerification(view *AgentView, verification *Verification, now time.Time) {
	if verification == nil {
		return
	}
	view.Verification = verification
	reachable := verification.OK
	checkOK := verification.OK
	view.Reachable = &reachable
	view.LastCheckAt = &now
	view.LastCheckOK = &checkOK
	if verification.OK {
		running := verification.RunningJobs
		queued := verification.QueuedJobs
		view.JobsKnown = true
		view.RunningJobs = &running
		view.QueuedJobs = &queued
		view.LastOKAt = &now
		view.LastError = ""
		view.LastErrorAt = nil
		return
	}
	view.JobsKnown = false
	view.RunningJobs = nil
	view.QueuedJobs = nil
	view.LastError = verification.Message
	view.LastErrorAt = &now
}

func appendHint(hint, extra string) string {
	hint = strings.TrimSpace(hint)
	extra = strings.TrimSpace(extra)
	if hint == "" {
		return extra
	}
	return hint + " " + extra
}

type agentPayload struct {
	AgentID     string `json:"agent_id"`
	DisplayName string `json:"display_name"`
	Region      string `json:"region"`
	APIURL      string `json:"api_url"`
	Token       string `json:"token"`
	Enabled     *bool  `json:"enabled,omitempty"`
}

var agentKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func (s *Server) handleAdminCreateAgent(w http.ResponseWriter, r *http.Request) {
	var payload agentPayload
	if !decodeJSON(w, r, &payload) {
		return
	}
	payload.AgentID = strings.TrimSpace(payload.AgentID)
	payload.DisplayName = strings.TrimSpace(payload.DisplayName)
	payload.Region = strings.TrimSpace(payload.Region)
	payload.APIURL = strings.TrimSpace(payload.APIURL)
	if !agentKeyPattern.MatchString(payload.AgentID) {
		writeAPIError(w, http.StatusBadRequest, "invalid_agent_id", "Agent 标识只能包含字母、数字、点、下划线、短横线，长度 1-64")
		return
	}
	if payload.DisplayName == "" || payload.Region == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_agent", "显示名和地区不能为空")
		return
	}
	if err := validateAgentURL(payload.APIURL); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_api_url", err.Error())
		return
	}
	if payload.Token == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_token", "访问凭据不能为空")
		return
	}
	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}
	now := time.Now().UTC()
	agent := &Agent{
		ID:          "agent_" + uuid.Must(uuid.NewV4()).String(),
		AgentKey:    payload.AgentID,
		DisplayName: payload.DisplayName,
		Region:      payload.Region,
		APIURL:      payload.APIURL,
		Token:       payload.Token,
		Enabled:     enabled,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.store.CreateAgent(agent); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeAPIError(w, http.StatusConflict, "agent_exists", "该 Agent 标识已存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存 Agent 失败")
		return
	}

	// 新增后立即用管理员填写的 API 地址和 Token 验证 /info 与 AGENT_ID。
	// 验证失败的新 Agent 强制保持停用，避免用户选中一台尚未安装的服务器。
	verification, _ := s.verifyAgent(agent, 6*time.Second)
	if !verification.OK {
		_ = s.store.SetAgentEnabled(agent.ID, false)
		agent.Enabled = false
		verification.Hint = appendHint(verification.Hint, "Agent 已保存但保持停用。请先在目标机执行安装命令，再用「测试连接」验证；通过后手动开启「启用」。")
	} else if !agent.Enabled {
		verification.Hint = appendHint(verification.Hint, "连接验证通过；该 Agent 当前为停用状态，请手动开启「启用」后才会接收新任务。")
	}
	view := buildAgentView(agent)
	applyVerification(&view, verification, time.Now().UTC())
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) handleAdminUpdateAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.store.Agent(strings.TrimSpace(r.PathValue("agentID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "agent_not_found", "Agent 不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	var payload struct {
		DisplayName *string `json:"display_name,omitempty"`
		Region      *string `json:"region,omitempty"`
		APIURL      *string `json:"api_url,omitempty"`
		Token       *string `json:"token,omitempty"`
		Enabled     *bool   `json:"enabled,omitempty"`
	}
	if !decodeJSON(w, r, &payload) {
		return
	}
	if payload.DisplayName != nil {
		value := strings.TrimSpace(*payload.DisplayName)
		if value == "" {
			writeAPIError(w, http.StatusBadRequest, "invalid_agent", "显示名不能为空")
			return
		}
		agent.DisplayName = value
	}
	if payload.Region != nil {
		value := strings.TrimSpace(*payload.Region)
		if value == "" {
			writeAPIError(w, http.StatusBadRequest, "invalid_agent", "地区不能为空")
			return
		}
		agent.Region = value
	}
	if payload.APIURL != nil {
		value := strings.TrimSpace(*payload.APIURL)
		if err := validateAgentURL(value); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_api_url", err.Error())
			return
		}
		agent.APIURL = value
	}
	if payload.Token != nil && strings.TrimSpace(*payload.Token) != "" {
		agent.Token = strings.TrimSpace(*payload.Token)
	}
	agent.UpdatedAt = time.Now().UTC()
	if err := s.store.UpdateAgent(agent); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存 Agent 失败")
		return
	}
	if payload.Enabled != nil {
		if err := s.store.SetAgentEnabled(agent.ID, *payload.Enabled); err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "更新 Agent 状态失败")
			return
		}
		agent.Enabled = *payload.Enabled
	}
	writeJSON(w, http.StatusOK, buildAgentView(agent))
}

func (s *Server) handleAdminTestAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.store.Agent(strings.TrimSpace(r.PathValue("agentID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "agent_not_found", "Agent 不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	view := s.probeAgent(*agent, 6*time.Second)
	verification := view.Verification
	ok := verification != nil && verification.OK
	response := map[string]any{"ok": ok, "agent": view, "verification": verification}
	if verification != nil {
		response["code"] = verification.Code
		response["message"] = verification.Message
		response["hint"] = verification.Hint
		if !verification.OK && !strings.Contains(verification.Hint, "手动开启") {
			verification.Hint = appendHint(verification.Hint, "完成安装后点击「测试连接」；验证通过且需要接单时，再手动开启「启用」。")
			response["hint"] = verification.Hint
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleAdminInstallAgent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.store.Agent(strings.TrimSpace(r.PathValue("agentID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "agent_not_found", "Agent 不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	baseURL, err := s.resolveInstallBaseURL(r)
	if err != nil {
		writeAPIError(w, http.StatusConflict, "installer_unavailable", err.Error())
		return
	}
	version := s.releaseVersion
	if version == "" {
		version = s.version
	}
	scriptURL := strings.TrimRight(baseURL, "/") + "/install.sh"
	listen := s.installListen
	command := fmt.Sprintf("curl -fsSL %s -o /tmp/nodecheck-install.sh && sudo bash /tmp/nodecheck-install.sh --version %s --base-url %s --agent-id %s",
		shellQuote(scriptURL), shellQuote(version), shellQuote(baseURL), shellQuote(agent.AgentKey))
	if listen != "" {
		command += " --listen " + shellQuote(listen)
	}
	result := InstallCommand{
		AgentID:   agent.AgentKey,
		Version:   version,
		Listen:    listen,
		ScriptURL: scriptURL,
		BaseURL:   baseURL,
		Command:   command,
		TokenNote: "命令中不包含 Token。安装脚本会在目标终端用隐藏输入读取 Token（不回显、不写入 shell 历史），请输入创建该 Agent 时填写的访问凭据。",
		Steps: []string{
			"把命令复制到目标 Linux（amd64/arm64）终端执行。",
			"按提示隐藏输入 Token：粘贴创建 Agent 时填写的凭据，输入不会回显。",
			"脚本校验 SHA256 后安装 systemd 服务，并回读 /info 与 AGENT_ID；校验或启动失败会保留旧服务。",
			"回到本页点击「测试连接」。验证通过后，如 Agent 仍为停用状态，请手动开启「启用」再首次建单。",
		},
		AssetsHint: "发行资产：" + version + " 的 nodecheck-agent-linux-amd64.tar.gz、nodecheck-agent-linux-arm64.tar.gz 与 SHA256SUMS。",
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) resolveInstallBaseURL(r *http.Request) (string, error) {
	if s.installBaseURL != "" {
		return strings.TrimRight(s.installBaseURL, "/"), nil
	}
	version := s.releaseVersion
	if version == "" {
		version = s.version
	}
	if s.releaseDir != "" && version != "" {
		script := filepath.Join(s.releaseDir, "v"+version, "install.sh")
		if info, err := os.Stat(script); err == nil && !info.IsDir() {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); forwarded == "http" || forwarded == "https" {
				scheme = forwarded
			}
			if r.Host == "" {
				return "", errors.New("无法从请求推导发行地址；请配置 -install-base-url")
			}
			return fmt.Sprintf("%s://%s/downloads/v%s", scheme, r.Host, version), nil
		}
	}
	return "", errors.New("未配置 Agent 发行地址：请设置 -install-base-url（如 GitHub Release 固定版本 URL），或准备 -release-dir 下的 v<version>/install.sh 后重试")
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (s *Server) handleAdminSetEnabled(w http.ResponseWriter, r *http.Request) {
	agent, err := s.store.Agent(strings.TrimSpace(r.PathValue("agentID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "agent_not_found", "Agent 不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取 Agent 失败")
		return
	}
	var payload struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &payload) {
		return
	}
	if payload.Enabled == nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_enabled", "缺少 enabled 字段")
		return
	}
	if err := s.store.SetAgentEnabled(agent.ID, *payload.Enabled); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "更新 Agent 状态失败")
		return
	}
	agent.Enabled = *payload.Enabled
	writeJSON(w, http.StatusOK, buildAgentView(agent))
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取用户失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func buildAgentView(agent *Agent) AgentView {
	view := AgentView{
		ID:          agent.ID,
		AgentID:     agent.AgentKey,
		DisplayName: agent.DisplayName,
		Region:      agent.Region,
		APIURL:      agent.APIURL,
		Enabled:     agent.Enabled,
		HasToken:    agent.Token != "",
		LastCheckAt: agent.LastCheckAt,
		LastCheckOK: agent.LastCheckOK,
		LastOKAt:    agent.LastOKAt,
		LastError:   agent.LastError,
		LastErrorAt: agent.LastErrorAt,
	}
	if agent.LastCheckOK != nil {
		reachable := *agent.LastCheckOK
		view.Reachable = &reachable
	}
	return view
}

func validateAgentURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("API 地址必须是合法的 http(s) URL")
	}
	return nil
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON 或包含未知字段")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "请求体包含多余内容")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "error": message})
}

type loggingResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *loggingResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		wrapped := &loggingResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(wrapped, r)
		s.logger.Info("http", "method", r.Method, "path", r.URL.Path, "status", wrapped.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) Serve(ctx context.Context, address string) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("业务对接示例已启动", "listen", listener.Addr().String(), "version", s.version)
		errCh <- httpServer.Serve(listener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		return nil
	case err = <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
