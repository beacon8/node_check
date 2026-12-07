package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/uuid/v5"

	"nodecheck/internal/link"
	"nodecheck/internal/probe"
)

const (
	DefaultConcurrency    = 5
	DefaultMaxConcurrency = 64
	DefaultMaxActiveJobs  = 4
	DefaultMaxNodes       = 500
)

type ValidationError struct {
	Code    string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// NodeChecker 抽象 TCP/代理检测，生产实现为 probe.Checker，测试可注入假实现。
type NodeChecker interface {
	TCP(ctx context.Context, node *link.Node) probe.CheckResult
	Proxy(ctx context.Context, node *link.Node) probe.CheckResult
	CheckURL() string
	DNSAddress() string
	SampleCount() int
	// DialGuard 表示当前运行配置是否启用了拨号目标安全校验。
	// Agent /info 会把它写入 capabilities.dial_guard，供第三方网关 fail closed。
	DialGuard() bool
}

type ManagerOptions struct {
	AgentID            string
	DefaultConcurrency int
	MaxConcurrency     int
	MaxActiveJobs      int
	MaxNodesPerJob     int
	Checker            NodeChecker
	Logger             *slog.Logger
}

type Manager struct {
	store       *Store
	checker     NodeChecker
	logger      *slog.Logger
	agentID     string
	defaultConc int
	maxConc     int
	maxNodes    int

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup
	closed atomic.Bool
}

func NewManager(store *Store, options ManagerOptions) (*Manager, error) {
	if store == nil {
		return nil, fmt.Errorf("store 不能为空")
	}
	if options.AgentID == "" {
		return nil, fmt.Errorf("agent_id 不能为空")
	}
	if options.Checker == nil {
		return nil, fmt.Errorf("checker 不能为空")
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.DefaultConcurrency <= 0 {
		options.DefaultConcurrency = DefaultConcurrency
	}
	if options.MaxConcurrency <= 0 {
		options.MaxConcurrency = DefaultMaxConcurrency
	}
	if options.MaxActiveJobs <= 0 {
		options.MaxActiveJobs = DefaultMaxActiveJobs
	}
	if options.MaxNodesPerJob <= 0 {
		options.MaxNodesPerJob = DefaultMaxNodes
	}
	if options.DefaultConcurrency > options.MaxConcurrency {
		return nil, fmt.Errorf("默认并发数不能大于最大并发数")
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		store:       store,
		checker:     options.Checker,
		logger:      options.Logger,
		agentID:     options.AgentID,
		defaultConc: options.DefaultConcurrency,
		maxConc:     options.MaxConcurrency,
		maxNodes:    options.MaxNodesPerJob,
		ctx:         ctx,
		cancel:      cancel,
		sem:         make(chan struct{}, options.MaxActiveJobs),
	}, nil
}

// Submit 校验建单参数并立即返回 job_id；检测在后台进行。
func (m *Manager) Submit(request JobRequest) (*Job, error) {
	return m.SubmitWithKey(request, "")
}

// SubmitWithKey 支持可选的幂等键。key 为空时行为与 Submit 完全一致。
func (m *Manager) SubmitWithKey(request JobRequest, key string) (*Job, error) {
	if len(key) > 128 {
		return nil, &ValidationError{Code: "invalid_idempotency_key", Message: "幂等键长度不能超过 128 个字符"}
	}
	if m.closed.Load() {
		return nil, &ValidationError{Code: "agent_stopping", Message: "Agent 正在停止，暂不接受新任务"}
	}
	mode, ok := ParseMode(request.Mode)
	if !ok {
		return nil, &ValidationError{Code: "invalid_mode", Message: "mode 只支持 tcp、proxy、both"}
	}
	if len(request.Nodes) == 0 {
		return nil, &ValidationError{Code: "empty_nodes", Message: "节点列表不能为空"}
	}
	if len(request.Nodes) > m.maxNodes {
		return nil, &ValidationError{Code: "too_many_nodes", Message: fmt.Sprintf("单次最多提交 %d 个节点", m.maxNodes)}
	}
	concurrency := m.defaultConc
	if request.Concurrency != nil {
		concurrency = *request.Concurrency
		if concurrency < 1 {
			return nil, &ValidationError{Code: "invalid_concurrency", Message: "并发数必须是正整数"}
		}
		if concurrency > m.maxConc {
			return nil, &ValidationError{Code: "invalid_concurrency", Message: fmt.Sprintf("并发数不能大于 %d", m.maxConc)}
		}
	}

	now := time.Now().UTC()
	job := &Job{
		ID:          "job_" + uuid.Must(uuid.NewV4()).String(),
		AgentID:     m.agentID,
		Mode:        mode,
		Concurrency: concurrency,
		Total:       len(request.Nodes),
		Completed:   0,
		Status:      StatusQueued,
		CreatedAt:   now,
		Results:     []Result{},
	}
	existingID, conflict, err := m.store.CreateJobIdempotent(job, key, hashJobRequest(request.Nodes, mode, concurrency))
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, &ValidationError{Code: "idempotency_conflict", Message: "同一幂等键对应了不同的请求内容"}
	}
	if existingID != "" {
		existing, getErr := m.store.GetJob(existingID)
		if getErr != nil {
			return nil, getErr
		}
		return existing, nil
	}

	nodes := append([]string(nil), request.Nodes...)
	m.wg.Add(1)
	go m.run(job.ID, nodes, mode, concurrency)
	return job, nil
}

func hashJobRequest(nodes []string, mode Mode, concurrency int) string {
	hash := sha256.New()
	for _, node := range nodes {
		_, _ = hash.Write([]byte(node))
		_, _ = hash.Write([]byte{0})
	}
	_, _ = fmt.Fprintf(hash, "|%s|%d", mode, concurrency)
	return hex.EncodeToString(hash.Sum(nil))
}

func (m *Manager) run(jobID string, nodes []string, mode Mode, concurrency int) {
	defer m.wg.Done()

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-m.ctx.Done():
		_ = m.store.MarkInterrupted(jobID, len(nodes), time.Now().UTC())
		return
	}
	if m.ctx.Err() != nil {
		_ = m.store.MarkInterrupted(jobID, len(nodes), time.Now().UTC())
		return
	}

	startedAt := time.Now().UTC()
	if err := m.store.MarkRunning(jobID, startedAt); err != nil {
		m.logger.Error("标记任务运行失败", "job_id", jobID, "error", err)
	}
	m.logger.Info("任务开始", "job_id", jobID, "total", len(nodes), "mode", mode, "concurrency", concurrency)

	tasks := make(chan task, len(nodes))
	for index, raw := range nodes {
		tasks <- task{index: index + 1, raw: raw}
	}
	close(tasks)

	workerCount := concurrency
	if workerCount > len(nodes) {
		workerCount = len(nodes)
	}
	resultCh := make(chan Result, workerCount)
	var (
		persistErr error
		seq        int
		collector  = make(chan struct{})
	)
	go func() {
		defer close(collector)
		for result := range resultCh {
			seq++
			if err := m.store.AppendResult(jobID, seq, result); err != nil {
				if persistErr == nil {
					persistErr = err
				}
				m.logger.Error("保存检测结果失败", "job_id", jobID, "index", result.Index, "error", err)
			}
		}
	}()

	var workers sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for task := range tasks {
				resultCh <- m.checkOne(m.ctx, task, mode)
			}
		}()
	}
	workers.Wait()
	close(resultCh)
	<-collector

	finishedAt := time.Now().UTC()
	if m.ctx.Err() != nil || persistErr != nil {
		if err := m.store.MarkInterrupted(jobID, len(nodes), finishedAt); err != nil {
			m.logger.Error("标记任务中断失败", "job_id", jobID, "error", err)
		}
		m.logger.Warn("任务中断", "job_id", jobID, "total", len(nodes))
		return
	}
	if err := m.store.FinishJob(jobID, StatusCompleted, finishedAt); err != nil {
		m.logger.Error("标记任务完成失败", "job_id", jobID, "error", err)
	}
	m.logger.Info("任务完成", "job_id", jobID, "total", len(nodes), "duration_ms", finishedAt.Sub(startedAt).Milliseconds())
}

type task struct {
	index int
	raw   string
}

func (m *Manager) checkOne(ctx context.Context, t task, mode Mode) (result Result) {
	result = Result{Index: t.index, FinishedAt: time.Now().UTC()}
	defer func() {
		result.FinishedAt = time.Now().UTC()
		if recovered := recover(); recovered != nil {
			m.logger.Error("检测节点发生 panic", "index", t.index, "panic", fmt.Sprint(recovered))
			result = Result{
				Index:      t.index,
				OK:         false,
				ErrorCode:  CodeInternalError,
				Error:      "内部错误",
				FinishedAt: time.Now().UTC(),
			}
		}
	}()

	node, parseErr := link.Parse(t.index, t.raw)
	if parseErr != nil {
		return Result{
			Index:      t.index,
			Protocol:   parseErr.Protocol,
			OK:         false,
			ErrorCode:  parseErr.Code,
			Error:      parseErr.Message,
			FinishedAt: time.Now().UTC(),
		}
	}

	result.Protocol = node.Protocol
	result.Transport = node.Transport
	result.Security = node.Security
	result.Name = node.Name
	result.Server = node.Server
	result.Port = node.Port
	result.Input = node.Redacted
	result.OK = true

	if mode == ModeTCP || mode == ModeBoth {
		if node.UDPOnly {
			detail := CheckDetail{
				OK:        false,
				ErrorCode: CodeNotApplicable,
				Error:     "UDP 型协议不支持 TCP 检测",
			}
			result.TCP = &detail
			if mode == ModeTCP {
				result.OK = false
				result.ErrorCode = CodeNotApplicable
				result.Error = detail.Error
			}
		} else {
			checked := m.checker.TCP(ctx, node)
			detail := toDetail(checked)
			result.TCP = &detail
			if !checked.OK {
				result.OK = false
				result.ErrorCode = checked.ErrorCode
				result.Error = checked.Error
			}
		}
	}
	if mode == ModeProxy || mode == ModeBoth {
		checked := m.checker.Proxy(ctx, node)
		detail := toDetail(checked)
		result.Proxy = &detail
		if !checked.OK {
			result.OK = false
			if result.ErrorCode == "" || result.ErrorCode == CodeNotApplicable {
				result.ErrorCode = checked.ErrorCode
				result.Error = checked.Error
			}
		}
	}
	return result
}

func toDetail(result probe.CheckResult) CheckDetail {
	return CheckDetail{
		OK:               result.OK,
		LatencyMS:        result.LatencyMS,
		ColdLatencyMS:    result.ColdLatencyMS,
		ReusedConnection: result.ReusedConnection,
		ErrorCode:        result.ErrorCode,
		Error:            result.Error,
	}
}

func (m *Manager) GetJob(jobID string) (*Job, error) {
	return m.store.GetJob(jobID)
}

func (m *Manager) Stats() (running int, queued int, err error) {
	return m.store.CountByStatus()
}

func (m *Manager) Checker() NodeChecker {
	return m.checker
}

func (m *Manager) DefaultConcurrency() int { return m.defaultConc }
func (m *Manager) MaxConcurrency() int     { return m.maxConc }
func (m *Manager) MaxNodesPerJob() int     { return m.maxNodes }

// Close 取消后台检测并等待退出。已接收任务会以 interrupted 状态收尾。
func (m *Manager) Close() {
	if !m.closed.CompareAndSwap(false, true) {
		return
	}
	m.cancel()
	m.wg.Wait()
}
