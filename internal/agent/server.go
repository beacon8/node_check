package agent

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"nodecheck/internal/capability"
)

type Server struct {
	manager *Manager
	token   string
	version string
	logger  *slog.Logger
}

func NewServer(manager *Manager, token, version string, logger *slog.Logger) (*Server, error) {
	if manager == nil {
		return nil, errors.New("manager 不能为空")
	}
	if token == "" {
		return nil, errors.New("访问凭据不能为空")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if version == "" {
		version = "dev"
	}
	return &Server{manager: manager, token: token, version: version, logger: logger}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/info", s.auth(s.handleInfo))
	mux.HandleFunc("POST /api/v1/jobs", s.auth(s.handleCreateJob))
	mux.HandleFunc("GET /api/v1/jobs/{jobID}", s.auth(s.handleGetJob))
	return s.logRequests(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"agent_id": s.manager.agentID,
		"version":  s.version,
		"time":     time.Now().UTC(),
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	running, queued, err := s.manager.Stats()
	if err != nil {
		s.logger.Error("统计任务失败", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务统计失败")
		return
	}
	checker := s.manager.Checker()
	capabilities := capability.Snapshot()
	capabilities.DialGuard = checker.DialGuard()
	protocols := make([]string, 0, len(capabilities.Protocols))
	for name := range capabilities.Protocols {
		protocols = append(protocols, name)
	}
	sort.Strings(protocols)
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id": s.manager.agentID,
		"version":  s.version,
		"time":     time.Now().UTC(),
		"jobs": map[string]int{
			"running": running,
			"queued":  queued,
		},
		"limits": map[string]int{
			"default_concurrency": s.manager.DefaultConcurrency(),
			"max_concurrency":     s.manager.MaxConcurrency(),
			"max_nodes_per_job":   s.manager.MaxNodesPerJob(),
		},
		"check_url":           checker.CheckURL(),
		"dns_server":          checker.DNSAddress(),
		"samples":             checker.SampleCount(),
		"supported_protocols": protocols,
		"supported_modes":     []string{"tcp", "proxy", "both"},
		"capabilities":        capabilities,
	})
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	defer r.Body.Close()
	var request JobRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON 或包含未知字段")
		return
	}
	if err := ensureEOF(decoder); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "请求体包含多余内容")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	job, err := s.manager.SubmitWithKey(request, idempotencyKey)
	if err != nil {
		var validation *ValidationError
		if errors.As(err, &validation) {
			status := http.StatusBadRequest
			if validation.Code == "idempotency_conflict" {
				status = http.StatusConflict
			}
			writeAPIError(w, status, validation.Code, validation.Message)
			return
		}
		s.logger.Error("创建任务失败", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "创建任务失败")
		return
	}
	w.Header().Set("Location", "/api/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	jobID := strings.TrimSpace(r.PathValue("jobID"))
	if jobID == "" {
		writeAPIError(w, http.StatusBadRequest, "invalid_job_id", "缺少 job_id")
		return
	}
	job, err := s.manager.GetJob(jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeAPIError(w, http.StatusNotFound, "job_not_found", "任务不存在")
			return
		}
		s.logger.Error("读取任务失败", "job_id", jobID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "读取任务失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(s.token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, "unauthorized", "访问凭据无效")
			return
		}
		next(w, r)
	}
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
		s.logger.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", wrapped.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"remote", r.RemoteAddr,
		)
	})
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{
		"code":  code,
		"error": message,
	})
}

// Serve 启动 HTTP 服务，ctx 取消时优雅关闭。
func (s *Server) Serve(ctx context.Context, address string) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", address, err)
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
		s.logger.Info("Agent 已启动", "listen", listener.Addr().String(), "agent_id", s.manager.agentID, "version", s.version)
		errCh <- httpServer.Serve(listener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		s.manager.Close()
		return nil
	case err = <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
