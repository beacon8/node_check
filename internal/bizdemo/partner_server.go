package bizdemo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"nodecheck/internal/capability"
)

// SetPartnerEngine 注入第三方 API 引擎；为空时创建默认引擎。
func (s *Server) SetPartnerEngine(engine *PartnerEngine) {
	if engine != nil {
		s.partnerEngine = engine
	}
}

func (s *Server) partner() *PartnerEngine {
	s.partnerMu.Lock()
	defer s.partnerMu.Unlock()
	if s.partnerEngine == nil {
		s.partnerEngine = NewPartnerEngine(s.store, s.client, s.logger, PartnerEngineOptions{
			AllowPrivateTargets: false,
		})
	}
	return s.partnerEngine
}

// handlePartnerCapabilities 返回当前应用可见的能力矩阵。
// 按已确认设计，该接口也要求应用 Bearer Key；响应不包含 Token、Key 或节点凭据。
func (s *Server) handlePartnerCapabilities(w http.ResponseWriter, r *http.Request) {
	app := partnerAppFromContext(r)
	engine := s.partner()
	writeJSON(w, http.StatusOK, map[string]any{
		"api_version":      "v1",
		"app_id":           app.ID,
		"sing_box_version": capability.SingBoxVersion,
		"limits":           engine.SnapshotOptions(),
		"modes":            []string{"tcp", "proxy", "both"},
		"formats":          capability.Formats(),
		"status_legend": map[string]string{
			"verified":           "已用受控服务或真实节点端到端验证",
			"unverified":         "解析/配置级支持，未端到端验证",
			"tcp_not_applicable": "UDP 型协议，TCP 模式不适用；请用 proxy/both",
			"unsupported":        "未实现",
		},
		"headers": map[string]string{
			"Authorization":   "Bearer <app_key>，Key 只在创建/轮换时返回一次",
			"Idempotency-Key": "可选；同一应用下相同 Key+相同请求返回同一 check_id",
		},
		"notes": []string{
			"单次最多 500 个节点；默认总节点并发 10，both 每个节点占一个名额。",
			"节点只接受完整分享链接；裸 IP:端口、未知协议和缺少能力会逐条失败，不影响其他节点。",
			"UDP 型协议（Hysteria2/TUIC）没有 TCP 检测；TCP 模式会返回 tcp_not_applicable。",
			"Agent 会拒绝私网/回环/链路本地/元数据地址和 DNS rebinding；受控测试需显式放开。",
			"详细调用说明见 docs/partner-api.md。",
		},
	})
}

func (s *Server) handlePartnerCreateCheck(w http.ResponseWriter, r *http.Request) {
	app := partnerAppFromContext(r)
	if app == nil {
		writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "未认证的第三方应用")
		return
	}
	var payload PartnerCreateRequest
	if !decodeJSON(w, r, &payload) {
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(idempotencyKey) > 128 {
		writeAPIError(w, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key 长度不能超过 128")
		return
	}
	view, err := s.partner().Submit(r.Context(), app, payload, idempotencyKey)
	if err != nil {
		var apiErr *PartnerAPIError
		if errors.As(err, &apiErr) {
			if apiErr.RetryAfter > 0 {
				seconds := int(apiErr.RetryAfter.Seconds())
				if seconds < 1 {
					seconds = 1
				}
				w.Header().Set("Retry-After", fmt.Sprintf("%d", seconds))
			}
			writeAPIError(w, apiErr.Status, apiErr.Code, apiErr.Message)
			return
		}
		s.logger.Error("创建第三方检查失败", "app_id", app.ID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "创建检查失败")
		return
	}
	w.Header().Set("Location", "/api/v1/node-checks/"+view.CheckID)
	writeJSON(w, http.StatusAccepted, PartnerCreateResponse{
		CheckID: view.CheckID, Status: view.Status, Total: view.Total, Completed: view.Completed,
		CreatedAt: view.CreatedAt, Self: "/api/v1/node-checks/" + view.CheckID,
	})
}

func (s *Server) handlePartnerGetCheck(w http.ResponseWriter, r *http.Request) {
	app := partnerAppFromContext(r)
	if app == nil {
		writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "未认证的第三方应用")
		return
	}
	checkID := strings.TrimSpace(r.PathValue("checkID"))
	check, err := s.store.PartnerCheckByID(checkID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, PartnerCodeCheckNotFound, "检查任务不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取检查任务失败")
		return
	}
	// 任务归属：非本应用的检查统一返回 404，避免泄露任务是否存在。
	if check.AppID != app.ID {
		writeAPIError(w, http.StatusNotFound, PartnerCodeCheckNotFound, "检查任务不存在")
		return
	}
	view, err := s.store.PartnerCheckView(checkID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取检查详情失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

// ---- 管理员 Key 操作 ----

type partnerAppPayload struct {
	Name               string `json:"name"`
	Description        string `json:"description,omitempty"`
	Enabled            *bool  `json:"enabled,omitempty"`
	RateLimitPerMinute *int   `json:"rate_limit_per_minute,omitempty"`
	MaxInFlight        *int   `json:"max_in_flight,omitempty"`
}

func (s *Server) handleAdminListPartnerApps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.store.ListPartnerApps()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方应用失败")
		return
	}
	items := make([]map[string]any, 0, len(apps))
	for _, app := range apps {
		view, viewErr := s.partnerAppView(&app)
		if viewErr != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方 Key 失败")
			return
		}
		items = append(items, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) partnerAppView(app *PartnerApp) (map[string]any, error) {
	keys, err := s.store.ListPartnerKeys(app.ID)
	if err != nil {
		return nil, err
	}
	views := make([]PartnerKeyView, 0, len(keys))
	for _, key := range keys {
		views = append(views, PartnerKeyView{
			ID: key.ID, Prefix: key.Prefix, Active: key.RevokedAt == nil,
			CreatedAt: key.CreatedAt, RevokedAt: key.RevokedAt, LastUsedAt: key.LastUsedAt,
		})
	}
	var checkCount int
	_ = s.store.db.QueryRow(`SELECT COUNT(*) FROM partner_checks WHERE app_id = ?`, app.ID).Scan(&checkCount)
	return map[string]any{
		"id": app.ID, "name": app.Name, "description": app.Description, "enabled": app.Enabled,
		"rate_limit_per_minute": app.RateLimitPerMinute, "max_in_flight": app.MaxInFlight,
		"created_at": app.CreatedAt, "updated_at": app.UpdatedAt,
		"keys": views, "check_count": checkCount,
	}, nil
}

func (s *Server) handleAdminCreatePartnerApp(w http.ResponseWriter, r *http.Request) {
	var payload partnerAppPayload
	if !decodeJSON(w, r, &payload) {
		return
	}
	payload.Name = strings.TrimSpace(payload.Name)
	if payload.Name == "" || len([]rune(payload.Name)) > 120 {
		writeAPIError(w, http.StatusBadRequest, "invalid_name", "应用名称不能为空且不超过 120 字")
		return
	}
	rateLimit := 60
	if payload.RateLimitPerMinute != nil {
		rateLimit = *payload.RateLimitPerMinute
	}
	if rateLimit < 1 || rateLimit > 6000 {
		writeAPIError(w, http.StatusBadRequest, "invalid_rate_limit", "每分钟请求上限必须在 1-6000")
		return
	}
	maxInFlight := 3
	if payload.MaxInFlight != nil {
		maxInFlight = *payload.MaxInFlight
	}
	if maxInFlight < 1 || maxInFlight > 100 {
		writeAPIError(w, http.StatusBadRequest, "invalid_max_in_flight", "在途任务上限必须在 1-100")
		return
	}
	enabled := true
	if payload.Enabled != nil {
		enabled = *payload.Enabled
	}
	now := time.Now().UTC()
	app := &PartnerApp{
		ID: "app_" + randomID(), Name: payload.Name, Description: strings.TrimSpace(payload.Description),
		Enabled: enabled, RateLimitPerMinute: rateLimit, MaxInFlight: maxInFlight, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreatePartnerApp(app); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存第三方应用失败")
		return
	}
	token, keyID, prefix, hash, err := generatePartnerToken()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "生成第三方 Key 失败")
		return
	}
	key := &PartnerKey{ID: keyID, AppID: app.ID, Hash: hash, Prefix: prefix, CreatedAt: now}
	if err := s.store.CreatePartnerKey(key); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存第三方 Key 失败")
		return
	}
	view, _ := s.partnerAppView(app)
	writeJSON(w, http.StatusCreated, map[string]any{
		"app": view, "api_key": token,
		"warning": "api_key 仅在本次响应中返回一次。服务端只保存 SHA-256 哈希；请立即存入调用方密钥管理系统，不要写入日志或前端持久化。",
	})
}

func (s *Server) handleAdminUpdatePartnerApp(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.PartnerApp(strings.TrimSpace(r.PathValue("appID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "app_not_found", "第三方应用不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方应用失败")
		return
	}
	var payload partnerAppPayload
	if !decodeJSON(w, r, &payload) {
		return
	}
	if value := strings.TrimSpace(payload.Name); value != "" {
		app.Name = value
	}
	if payload.Description != "" {
		app.Description = strings.TrimSpace(payload.Description)
	}
	if payload.Enabled != nil {
		app.Enabled = *payload.Enabled
	}
	if payload.RateLimitPerMinute != nil {
		if *payload.RateLimitPerMinute < 1 || *payload.RateLimitPerMinute > 6000 {
			writeAPIError(w, http.StatusBadRequest, "invalid_rate_limit", "每分钟请求上限必须在 1-6000")
			return
		}
		app.RateLimitPerMinute = *payload.RateLimitPerMinute
	}
	if payload.MaxInFlight != nil {
		if *payload.MaxInFlight < 1 || *payload.MaxInFlight > 100 {
			writeAPIError(w, http.StatusBadRequest, "invalid_max_in_flight", "在途任务上限必须在 1-100")
			return
		}
		app.MaxInFlight = *payload.MaxInFlight
	}
	app.UpdatedAt = time.Now().UTC()
	if err := s.store.UpdatePartnerApp(app); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存第三方应用失败")
		return
	}
	view, _ := s.partnerAppView(app)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleAdminIssuePartnerKey(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.PartnerApp(strings.TrimSpace(r.PathValue("appID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "app_not_found", "第三方应用不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方应用失败")
		return
	}
	now := time.Now().UTC()
	if err := s.store.RevokeAllPartnerKeys(app.ID, now); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "撤销旧 Key 失败")
		return
	}
	token, keyID, prefix, hash, err := generatePartnerToken()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "生成第三方 Key 失败")
		return
	}
	key := &PartnerKey{ID: keyID, AppID: app.ID, Hash: hash, Prefix: prefix, CreatedAt: now}
	if err := s.store.CreatePartnerKey(key); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "保存第三方 Key 失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"api_key": token, "key_id": keyID, "prefix": prefix,
		"warning": "新 Key 已签发，旧 Key 已撤销；api_key 只在本次响应返回一次。",
	})
}

func (s *Server) handleAdminRevokePartnerKeys(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.PartnerApp(strings.TrimSpace(r.PathValue("appID")))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "app_not_found", "第三方应用不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方应用失败")
		return
	}
	if err := s.store.RevokeAllPartnerKeys(app.ID, time.Now().UTC()); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "撤销 Key 失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "app_id": app.ID, "message": "该应用所有未撤销 Key 已失效"})
}

func (s *Server) handleAdminListPartnerChecks(w http.ResponseWriter, r *http.Request) {
	filter := PartnerCheckFilter{
		AppID:  strings.TrimSpace(r.URL.Query().Get("app_id")),
		Status: strings.TrimSpace(r.URL.Query().Get("status")),
		Limit:  queryInt(r, "limit", 100),
		Offset: queryInt(r, "offset", 0),
	}
	items, total, err := s.store.ListPartnerChecks(filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取第三方检查列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (s *Server) handleAdminGetPartnerCheck(w http.ResponseWriter, r *http.Request) {
	checkID := strings.TrimSpace(r.PathValue("checkID"))
	view, err := s.store.PartnerCheckView(checkID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, PartnerCodeCheckNotFound, "检查任务不存在")
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取检查详情失败")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// ---- 周期健康巡检 ----

// StartHealthMonitor 启动周期 /info + AGENT_ID + 能力校验。
// 失败立即摘除（last_check_ok=0），成功自动回池；enabled=false 的手动停用优先。
func (s *Server) StartHealthMonitor(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go func() {
		s.runHealthCheck()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runHealthCheck()
			}
		}
	}()
}

func (s *Server) runHealthCheck() {
	if !s.healthRunning.CompareAndSwap(false, true) {
		return
	}
	defer s.healthRunning.Store(false)
	agents, err := s.store.ListAgents()
	if err != nil {
		s.logger.Warn("健康巡检读取 Agent 失败", "error", err)
		return
	}
	for i := range agents {
		agent := &agents[i]
		verification, info := s.verifyAgent(agent, 4*time.Second)
		if verification.OK && info != nil && info.Capabilities != nil {
			if payload, marshalErr := json.Marshal(info.Capabilities); marshalErr == nil {
				_ = s.store.SetAgentCapabilities(agent.ID, string(payload), time.Now().UTC())
			}
		}
	}
}
