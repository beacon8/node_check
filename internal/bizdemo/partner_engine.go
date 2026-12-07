package bizdemo

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"nodecheck/internal/capability"
	"nodecheck/internal/link"
	"nodecheck/internal/netguard"
)

const (
	DefaultPartnerConcurrency    = 10
	DefaultPartnerMaxConcurrency = 64
	DefaultPartnerMaxNodes       = 500
	DefaultPartnerPerAgentLimit  = 10
	DefaultPartnerChildTimeout   = 10 * time.Minute
	DefaultPartnerPollInterval   = 500 * time.Millisecond
)

// PartnerAPIError 直接映射为第三方 API 的 HTTP 错误。
type PartnerAPIError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *PartnerAPIError) Error() string { return e.Message }

func partnerError(status int, code, message string) *PartnerAPIError {
	return &PartnerAPIError{Status: status, Code: code, Message: message}
}

type PartnerEngineOptions struct {
	DefaultConcurrency  int
	MaxConcurrency      int
	MaxNodesPerCheck    int
	PerAgentNodeLimit   int
	ChildTimeout        time.Duration
	PollInterval        time.Duration
	AllowPrivateTargets bool
	// AllowUnsafeTestAgents 仅用于受控本地测试：允许 dial_guard=false 的
	// Agent 进入第三方调度池。生产必须保持 false（默认），否则会绕过 /info
	// 暴露的有效运行配置。
	AllowUnsafeTestAgents bool
}

type PartnerEngine struct {
	store  *Store
	client *AgentClient
	logger *slog.Logger
	opts   PartnerEngineOptions

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	submitMu sync.Mutex
	mu       sync.Mutex
	active   map[string]int
	running  map[string]context.CancelFunc
}

func NewPartnerEngine(store *Store, client *AgentClient, logger *slog.Logger, opts PartnerEngineOptions) *PartnerEngine {
	if logger == nil {
		logger = slog.Default()
	}
	if client == nil {
		client = NewAgentClient()
	}
	if opts.DefaultConcurrency <= 0 {
		opts.DefaultConcurrency = DefaultPartnerConcurrency
	}
	if opts.MaxConcurrency <= 0 {
		opts.MaxConcurrency = DefaultPartnerMaxConcurrency
	}
	if opts.MaxNodesPerCheck <= 0 {
		opts.MaxNodesPerCheck = DefaultPartnerMaxNodes
	}
	if opts.PerAgentNodeLimit <= 0 {
		opts.PerAgentNodeLimit = DefaultPartnerPerAgentLimit
	}
	if opts.ChildTimeout <= 0 {
		opts.ChildTimeout = DefaultPartnerChildTimeout
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = DefaultPartnerPollInterval
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &PartnerEngine{
		store: store, client: client, logger: logger, opts: opts,
		ctx: ctx, cancel: cancel,
		active: make(map[string]int), running: make(map[string]context.CancelFunc),
	}
}

// Submit 校验请求、做幂等/在途检查、落库父任务与序号映射，然后异步执行。
func (e *PartnerEngine) Submit(ctx context.Context, app *PartnerApp, request PartnerCreateRequest, idempotencyKey string) (*PartnerCheckView, error) {
	mode, concurrency, err := e.validate(request)
	if err != nil {
		return nil, err
	}
	// 串行化“查重 + 在途计数 + 落库”，保证在途上限和幂等键在并发提交下仍准确。
	e.submitMu.Lock()
	defer e.submitMu.Unlock()
	requestHash := hashPartnerRequest(request.Nodes, mode, concurrency)
	if idempotencyKey != "" {
		existing, lookupErr := e.store.PartnerCheckByIdempotency(app.ID, idempotencyKey)
		if lookupErr == nil {
			if existing.RequestHash != requestHash {
				return nil, partnerError(http.StatusConflict, PartnerCodeIdempotency, "同一 Idempotency-Key 对应了不同的请求内容")
			}
			return e.store.PartnerCheckView(existing.ID)
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return nil, partnerError(http.StatusInternalServerError, "internal_error", "读取幂等任务失败")
		}
	}
	active, countErr := e.store.CountActivePartnerChecks(app.ID)
	if countErr != nil {
		return nil, partnerError(http.StatusInternalServerError, "internal_error", "读取在途任务失败")
	}
	if app.MaxInFlight > 0 && active >= app.MaxInFlight {
		return nil, partnerError(http.StatusTooManyRequests, PartnerCodeTooManyInFlight, "该应用在途任务数已达上限，请等待已提交任务完成")
	}

	snapshots, agentsErr := e.healthyAgents()
	if agentsErr != nil {
		return nil, partnerError(http.StatusInternalServerError, "internal_error", "读取 Agent 池失败")
	}
	if len(snapshots) == 0 {
		return nil, partnerError(http.StatusServiceUnavailable, PartnerCodeNoHealthyAgent, "当前没有健康且启用的检测 Agent，请稍后重试")
	}

	now := time.Now().UTC()
	check := &PartnerCheck{
		ID:             "chk_" + randomID(),
		AppID:          app.ID,
		AppName:        app.Name,
		IdempotencyKey: idempotencyKey,
		RequestHash:    requestHash,
		Mode:           mode,
		Concurrency:    concurrency,
		Total:          len(request.Nodes),
		CreatedAt:      now,
	}
	nodes := make(map[int]*link.Node)
	items := make([]PartnerItemSeed, 0, len(request.Nodes))
	pending := 0
	for index, raw := range request.Nodes {
		globalIndex := index + 1
		node, parseErr := link.Parse(globalIndex, raw)
		if parseErr != nil {
			items = append(items, PartnerItemSeed{Index: globalIndex, Status: "completed", Result: &PartnerResult{
				Index: globalIndex, Status: "completed", OK: false,
				ErrorCode: parseErr.Code, Error: parseErr.Message, FinishedAt: now,
			}})
			continue
		}
		if !e.opts.AllowPrivateTargets {
			if guardErr := netguard.CheckHost(node.Server, false); guardErr != nil {
				items = append(items, PartnerItemSeed{Index: globalIndex, Status: "completed", Result: &PartnerResult{
					Index: globalIndex, Status: "completed", Protocol: node.Protocol, Input: node.Redacted,
					Server: node.Server, Port: node.Port, OK: false,
					ErrorCode: PartnerCodeBlockedTarget, Error: guardErr.Error(), FinishedAt: now,
				}})
				continue
			}
		}
		if mode == "tcp" && node.UDPOnly {
			items = append(items, PartnerItemSeed{Index: globalIndex, Status: "completed", Result: &PartnerResult{
				Index: globalIndex, Status: "completed", Protocol: node.Protocol, Transport: node.Transport,
				Security: node.Security, Input: node.Redacted, Server: node.Server, Port: node.Port,
				OK: false, ErrorCode: PartnerCodeNotApplicable, Error: "UDP 型协议不支持 TCP 检测；请使用 proxy 或 both",
				FinishedAt: now,
			}})
			continue
		}
		if !hasCapableAgent(snapshots, node) {
			items = append(items, PartnerItemSeed{Index: globalIndex, Status: "completed", Result: &PartnerResult{
				Index: globalIndex, Status: "completed", Protocol: node.Protocol, Transport: node.Transport,
				Security: node.Security, Input: node.Redacted, Server: node.Server, Port: node.Port,
				OK: false, ErrorCode: PartnerCodeNoCapableAgent,
				Error:      fmt.Sprintf("当前没有支持 %s/%s/%s 的健康 Agent", node.Protocol, node.Transport, node.Security),
				FinishedAt: now,
			}})
			continue
		}
		nodes[globalIndex] = node
		items = append(items, PartnerItemSeed{Index: globalIndex, Status: "pending"})
		pending++
	}
	check.Completed = len(items) - pending
	check.FailedItems = check.Completed
	check.OKItems = 0
	if pending == 0 {
		check.Status = PartnerCheckCompleted
		check.FinishedAt = &now
	} else {
		check.Status = PartnerCheckQueued
	}

	if createErr := e.store.CreatePartnerCheck(check, items); createErr != nil {
		if errors.Is(createErr, errPartnerIdempotencyConflict) && idempotencyKey != "" {
			existing, lookupErr := e.store.PartnerCheckByIdempotency(app.ID, idempotencyKey)
			if lookupErr == nil {
				if existing.RequestHash != requestHash {
					return nil, partnerError(http.StatusConflict, PartnerCodeIdempotency, "同一 Idempotency-Key 对应了不同的请求内容")
				}
				return e.store.PartnerCheckView(existing.ID)
			}
		}
		e.logger.Error("保存第三方检查失败", "app_id", app.ID, "error", createErr)
		return nil, partnerError(http.StatusInternalServerError, "internal_error", "保存检查任务失败")
	}
	if pending > 0 {
		e.wg.Add(1)
		go e.runCheck(check.ID, nodes, mode, concurrency)
	}
	return e.store.PartnerCheckView(check.ID)
}

func (e *PartnerEngine) validate(request PartnerCreateRequest) (string, int, error) {
	if len(request.Nodes) == 0 {
		return "", 0, partnerError(http.StatusBadRequest, "empty_nodes", "nodes 不能为空")
	}
	if len(request.Nodes) > e.opts.MaxNodesPerCheck {
		return "", 0, partnerError(http.StatusBadRequest, "too_many_nodes", fmt.Sprintf("单次最多提交 %d 个节点", e.opts.MaxNodesPerCheck))
	}
	mode := strings.TrimSpace(request.Mode)
	if mode == "" {
		mode = "both"
	}
	switch mode {
	case "tcp", "proxy", "both":
	default:
		return "", 0, partnerError(http.StatusBadRequest, "invalid_mode", "mode 只支持 tcp、proxy、both")
	}
	concurrency := e.opts.DefaultConcurrency
	if request.Concurrency != nil {
		concurrency = *request.Concurrency
	}
	if concurrency < 1 || concurrency > e.opts.MaxConcurrency {
		return "", 0, partnerError(http.StatusBadRequest, "invalid_concurrency",
			fmt.Sprintf("concurrency 必须是 1-%d 的正整数", e.opts.MaxConcurrency))
	}
	return mode, concurrency, nil
}

func hashPartnerRequest(nodes []string, mode string, concurrency int) string {
	hash := sha256.New()
	for _, node := range nodes {
		_, _ = hash.Write([]byte(node))
		_, _ = hash.Write([]byte{0})
	}
	_, _ = fmt.Fprintf(hash, "|%s|%d", mode, concurrency)
	return hex.EncodeToString(hash.Sum(nil))
}

func randomID() string {
	const alphabet = "0123456789abcdef"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf)
}

func (e *PartnerEngine) healthyAgents() ([]PartnerAgentSnapshot, error) {
	all, err := e.store.ListHealthyPartnerAgents()
	if err != nil {
		return nil, err
	}
	// fail closed：没有能力快照、JSON 无效、或未声明 dial_guard 的 Agent
	// 一律不进入第三方调度池。旧版 v0.2.0 没有拨号防护，不能被外部请求使用。
	eligible := make([]PartnerAgentSnapshot, 0, len(all))
	for _, snapshot := range all {
		set, ok := agentCapabilitySet(snapshot)
		if !ok {
			continue
		}
		if !set.DialGuard && !e.opts.AllowUnsafeTestAgents {
			continue
		}
		eligible = append(eligible, snapshot)
	}
	return eligible, nil
}

func agentCapabilitySet(snapshot PartnerAgentSnapshot) (capability.AgentSet, bool) {
	if strings.TrimSpace(snapshot.Capabilities) == "" {
		return capability.AgentSet{}, false
	}
	var set capability.AgentSet
	if err := json.Unmarshal([]byte(snapshot.Capabilities), &set); err != nil {
		return capability.AgentSet{}, false
	}
	if len(set.Protocols) == 0 {
		return capability.AgentSet{}, false
	}
	return set, true
}

func hasCapableAgent(snapshots []PartnerAgentSnapshot, node *link.Node) bool {
	for _, snapshot := range snapshots {
		set, ok := agentCapabilitySet(snapshot)
		if !ok {
			continue
		}
		if capability.Supports(set.Protocols, node.Protocol, node.Transport, node.Security) {
			return true
		}
	}
	return false
}

func (e *PartnerEngine) runCheck(checkID string, nodes map[int]*link.Node, mode string, concurrency int) {
	defer e.wg.Done()
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	e.mu.Lock()
	e.running[checkID] = cancel
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.running, checkID)
		e.mu.Unlock()
	}()

	_ = e.store.MarkPartnerCheckRunning(checkID, time.Now().UTC())
	for {
		if ctx.Err() != nil {
			e.finishInterrupted(checkID, "网关停止，任务已中断")
			return
		}
		pending, err := e.pendingItems(checkID)
		if err != nil {
			e.logger.Error("读取待检测条目失败", "check_id", checkID, "error", err)
			e.finishInterrupted(checkID, "读取任务状态失败")
			return
		}
		if len(pending) == 0 {
			_ = e.store.FinishPartnerCheck(checkID, PartnerCheckCompleted, "", time.Now().UTC())
			return
		}
		snapshots, err := e.healthyAgents()
		if err != nil {
			e.logger.Error("读取 Agent 池失败", "check_id", checkID, "error", err)
			e.markItems(checkID, pending, PartnerCodeAgentUnavailable, "读取 Agent 池失败")
			_ = e.store.FinishPartnerCheck(checkID, PartnerCheckCompleted, "", time.Now().UTC())
			return
		}
		if len(snapshots) == 0 {
			e.markItems(checkID, pending, PartnerCodeAgentUnavailable, "当前没有健康且启用的检测 Agent")
			_ = e.store.FinishPartnerCheck(checkID, PartnerCheckCompleted, "", time.Now().UTC())
			return
		}
		assigned, unassignable, capacityBlocked := e.assign(pending, nodes, snapshots, concurrency)
		for index, reason := range unassignable {
			e.setItemResult(checkID, index, PartnerResult{
				Index: index, Status: "completed", OK: false,
				ErrorCode: PartnerCodeNoCapableAgent, Error: reason, FinishedAt: time.Now().UTC(),
			})
		}
		if len(assigned) == 0 {
			remaining, pendingErr := e.pendingItems(checkID)
			if pendingErr == nil && len(remaining) == 0 {
				_ = e.store.FinishPartnerCheck(checkID, PartnerCheckCompleted, "", time.Now().UTC())
				return
			}
			if capacityBlocked {
				if !sleepContext(ctx, 200*time.Millisecond) {
					e.finishInterrupted(checkID, "网关停止，任务已中断")
					return
				}
				continue
			}
			e.markItems(checkID, remaining, PartnerCodeAgentUnavailable, "没有可承接该批节点的 Agent")
			_ = e.store.FinishPartnerCheck(checkID, PartnerCheckCompleted, "", time.Now().UTC())
			return
		}
		e.dispatchAndWait(ctx, checkID, assigned, nodes, mode)
	}
}

func (e *PartnerEngine) pendingItems(checkID string) ([]int, error) {
	items, err := e.store.PartnerItems(checkID)
	if err != nil {
		return nil, err
	}
	pending := make([]int, 0)
	for _, item := range items {
		if item.Status == "pending" {
			pending = append(pending, item.Index)
		}
	}
	return pending, nil
}

type agentAssignment struct {
	snapshot PartnerAgentSnapshot
	indexes  []int
}

// assign 在一批最多 concurrency 个节点内做轮转选择：先打乱 Agent 顺序，
// 再按节点输入顺序挑选下一个支持该协议且未超过单机在途限额的 Agent。
func (e *PartnerEngine) assign(pending []int, nodes map[int]*link.Node, snapshots []PartnerAgentSnapshot, concurrency int) ([]agentAssignment, map[int]string, bool) {
	shuffled := append([]PartnerAgentSnapshot(nil), snapshots...)
	rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	assigned := make(map[string][]int)
	unassignable := make(map[int]string)
	limits := make(map[string]int)
	cursor := 0
	assignedCount := 0
	for _, index := range pending {
		if assignedCount >= concurrency {
			break
		}
		node := nodes[index]
		if node == nil {
			continue
		}
		found := false
		for attempts := 0; attempts < len(shuffled); attempts++ {
			snapshot := shuffled[(cursor+attempts)%len(shuffled)]
			set, capabilityOK := agentCapabilitySet(snapshot)
			if !capabilityOK || !capability.Supports(set.Protocols, node.Protocol, node.Transport, node.Security) {
				continue
			}
			if !e.hasCapacity(snapshot.Agent.ID, limits[snapshot.Agent.ID]) {
				continue
			}
			assigned[snapshot.Agent.ID] = append(assigned[snapshot.Agent.ID], index)
			limits[snapshot.Agent.ID]++
			assignedCount++
			cursor = (cursor + attempts + 1) % len(shuffled)
			found = true
			break
		}
		if !found {
			// 没有能力匹配的 Agent 与“能力匹配但都在途”需要区分：
			// 若所有 Agent 都不支持该协议，直接逐条报告；否则等待容量。
			if !hasCapableAgent(snapshots, node) {
				unassignable[index] = fmt.Sprintf("当前没有支持 %s/%s/%s 的健康 Agent", node.Protocol, node.Transport, node.Security)
			}
		}
	}
	groups := make([]agentAssignment, 0, len(assigned))
	byID := make(map[string]PartnerAgentSnapshot)
	for _, snapshot := range snapshots {
		byID[snapshot.Agent.ID] = snapshot
	}
	for agentID, indexes := range assigned {
		groups = append(groups, agentAssignment{snapshot: byID[agentID], indexes: indexes})
	}
	capacityBlocked := false
	if len(groups) == 0 {
		for _, index := range pending {
			node := nodes[index]
			if node != nil && hasCapableAgent(snapshots, node) {
				capacityBlocked = true
				break
			}
		}
	}
	return groups, unassignable, capacityBlocked
}

func (e *PartnerEngine) hasCapacity(agentID string, localCount int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.active[agentID]+localCount < e.opts.PerAgentNodeLimit
}

func (e *PartnerEngine) tryReserve(agentID string, count int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active[agentID]+count > e.opts.PerAgentNodeLimit {
		return false
	}
	e.active[agentID] += count
	return true
}

func (e *PartnerEngine) release(agentID string, count int) {
	e.mu.Lock()
	e.active[agentID] -= count
	if e.active[agentID] <= 0 {
		delete(e.active, agentID)
	}
	e.mu.Unlock()
}

func (e *PartnerEngine) dispatchAndWait(ctx context.Context, checkID string, assignments []agentAssignment, nodes map[int]*link.Node, mode string) {
	type childRuntime struct {
		child         PartnerChild
		agent         Agent
		globalByLocal map[int]int
	}
	runtimes := make([]*childRuntime, 0, len(assignments))
	for _, assignment := range assignments {
		child := PartnerChild{
			ID:          "child_" + randomID(),
			CheckID:     checkID,
			AgentRowID:  assignment.snapshot.Agent.ID,
			AgentKey:    assignment.snapshot.Agent.AgentKey,
			Region:      assignment.snapshot.Agent.Region,
			AgentName:   assignment.snapshot.Agent.DisplayName,
			DispatchKey: "dispatch_" + randomID(),
			BatchSize:   len(assignment.indexes),
			Status:      "dispatching",
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		}
		if !e.tryReserve(child.AgentRowID, child.BatchSize) {
			// 并发检查占满了该 Agent 的单机在途额度；保持 pending，下一轮再试。
			continue
		}
		if err := e.store.CreatePartnerChild(&child); err != nil {
			e.release(child.AgentRowID, child.BatchSize)
			e.logger.Error("保存子任务失败", "check_id", checkID, "error", err)
			for _, index := range assignment.indexes {
				e.setItemResult(checkID, index, PartnerResult{
					Index: index, Status: "completed", OK: false,
					ErrorCode: PartnerCodeAgentUnavailable, Error: "保存子任务失败", FinishedAt: time.Now().UTC(),
				})
			}
			continue
		}
		rawNodes := make([]string, 0, len(assignment.indexes))
		globalByLocal := make(map[int]int, len(assignment.indexes))
		for localIndex, globalIndex := range assignment.indexes {
			node := nodes[globalIndex]
			if node == nil {
				continue
			}
			rawNodes = append(rawNodes, node.Raw)
			globalByLocal[localIndex+1] = globalIndex
		}
		runtimes = append(runtimes, &childRuntime{child: child, agent: assignment.snapshot.Agent, globalByLocal: globalByLocal})

		concurrency := len(rawNodes)
		if concurrency < 1 {
			concurrency = 1
		}
		job, err := e.dispatchChild(ctx, assignment.snapshot.Agent, rawNodes, mode, concurrency, child.DispatchKey)
		if err != nil {
			e.release(child.AgentRowID, child.BatchSize)
			e.markAgentUnhealthy(assignment.snapshot.Agent.ID, err)
			code := PartnerCodeAgentUnreachable
			if isUncertainRemoteError(err) {
				code = PartnerCodeDispatchUncertain
			}
			_ = e.store.UpdatePartnerChild(child.ID, "failed", "", err.Error(), time.Now().UTC())
			for _, index := range assignment.indexes {
				e.setItemResult(checkID, index, PartnerResult{
					Index: index, Status: "completed", OK: false,
					ErrorCode: code, Error: err.Error(), FinishedAt: time.Now().UTC(),
				})
			}
			runtimes = runtimes[:len(runtimes)-1]
			continue
		}
		now := time.Now().UTC()
		_ = e.store.UpdatePartnerChild(child.ID, "running", job.JobID, "", now)
		for localIndex, globalIndex := range assignment.indexes {
			_ = e.store.MarkPartnerItemRunning(checkID, globalIndex, child.ID, localIndex+1, now)
		}
		runtimes[len(runtimes)-1].child.AgentJobID = job.JobID
	}

	// 并行观察同一波次的所有子任务：快组结果可以先落库，慢组不会阻塞查询。
	var watchers sync.WaitGroup
	for _, runtime := range runtimes {
		watchers.Add(1)
		go func(rt *childRuntime) {
			defer watchers.Done()
			if err := e.waitChild(ctx, checkID, rt.child, rt.agent, rt.globalByLocal); err != nil {
				e.logger.Warn("子任务未正常完成", "check_id", checkID, "child_id", rt.child.ID, "error", err)
			}
		}(runtime)
	}
	watchers.Wait()
}

func (e *PartnerEngine) dispatchChild(ctx context.Context, agent Agent, rawNodes []string, mode string, concurrency int, dispatchKey string) (*RemoteJob, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		job, err := e.client.CreateJobWithKey(ctx, &agent, rawNodes, mode, &concurrency, dispatchKey)
		if err == nil {
			return job, nil
		}
		lastErr = err
		if !isUncertainRemoteError(err) || attempt == 1 {
			break
		}
		if !sleepContext(ctx, 120*time.Millisecond) {
			break
		}
	}
	return nil, lastErr
}

func (e *PartnerEngine) waitChild(ctx context.Context, checkID string, child PartnerChild, agent Agent, globalByLocal map[int]int) error {
	deadline := time.Now().Add(e.opts.ChildTimeout)
	failures := 0
	for {
		if ctx.Err() != nil {
			e.abandonChild(checkID, child, globalByLocal, PartnerCodePartnerInterrupted, "网关停止，子任务未完成")
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			e.abandonChild(checkID, child, globalByLocal, PartnerCodeAgentUnreachable, "子任务超过有界等待时间，Agent 失联；未重新派发以避免重复检测")
			e.markAgentUnhealthy(child.AgentRowID, fmt.Errorf("子任务超时"))
			return fmt.Errorf("child timeout")
		}
		remote, err := e.client.GetJob(ctx, &agent, url.PathEscape(child.AgentJobID))
		if err != nil {
			failures++
			if failures >= 5 {
				e.abandonChild(checkID, child, globalByLocal, PartnerCodeAgentUnreachable, "无法查询子任务状态："+err.Error())
				e.markAgentUnhealthy(child.AgentRowID, err)
				return err
			}
			if !sleepContext(ctx, e.opts.PollInterval) {
				return ctx.Err()
			}
			continue
		}
		failures = 0
		now := time.Now().UTC()
		for _, result := range remote.Results {
			globalIndex, ok := globalByLocal[result.Index]
			if !ok {
				continue
			}
			e.setItemResult(checkID, globalIndex, partnerResultFromRemote(result, child, globalIndex, now))
		}
		switch remote.Status {
		case "completed":
			// Agent 正常完成但缺少某些序号时，补一条可解释结果，避免 completed 永远小于 total。
			for localIndex, globalIndex := range globalByLocal {
				_ = localIndex
				e.ensureItemCompleted(checkID, globalIndex, child, "Agent 完成但未返回该序号结果")
			}
			_ = e.store.UpdatePartnerChild(child.ID, "completed", remote.JobID, "", now)
			e.release(child.AgentRowID, child.BatchSize)
			return nil
		case "interrupted":
			for _, globalIndex := range globalByLocal {
				e.ensureItemCompleted(checkID, globalIndex, child, "Agent 中断，未返回该序号结果")
			}
			_ = e.store.UpdatePartnerChild(child.ID, "interrupted", remote.JobID, "Agent 任务被中断", now)
			e.release(child.AgentRowID, child.BatchSize)
			return nil
		}
		if !sleepContext(ctx, e.opts.PollInterval) {
			return ctx.Err()
		}
	}
}

func (e *PartnerEngine) abandonChild(checkID string, child PartnerChild, globalByLocal map[int]int, code, message string) {
	now := time.Now().UTC()
	_ = e.store.UpdatePartnerChild(child.ID, "lost", child.AgentJobID, message, now)
	indexes := make([]int, 0, len(globalByLocal))
	for _, globalIndex := range globalByLocal {
		indexes = append(indexes, globalIndex)
	}
	e.markItems(checkID, indexes, code, message)
	e.release(child.AgentRowID, child.BatchSize)
}

func (e *PartnerEngine) ensureItemCompleted(checkID string, index int, child PartnerChild, message string) {
	items, err := e.store.PartnerItems(checkID)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Index != index || item.Status == "completed" {
			continue
		}
		e.setItemResult(checkID, index, PartnerResult{
			Index: index, Status: "completed", OK: false,
			ErrorCode: "interrupted", Error: message,
			AgentID: child.AgentKey, AgentName: child.AgentName, Region: child.Region,
			FinishedAt: time.Now().UTC(),
		})
	}
}

func (e *PartnerEngine) markItems(checkID string, indexes []int, code, message string) {
	now := time.Now().UTC()
	for _, index := range indexes {
		e.setItemResult(checkID, index, PartnerResult{
			Index: index, Status: "completed", OK: false, ErrorCode: code, Error: message, FinishedAt: now,
		})
	}
}

func (e *PartnerEngine) setItemResult(checkID string, index int, result PartnerResult) {
	if err := e.store.SetPartnerItemResult(checkID, index, result); err != nil {
		e.logger.Error("保存条目结果失败", "check_id", checkID, "index", index, "error", err)
	}
}

func (e *PartnerEngine) markAgentUnhealthy(agentID string, err error) {
	_ = e.store.MarkAgentContact(agentID, false, truncate(err.Error(), 240), time.Now().UTC())
}

func (e *PartnerEngine) finishInterrupted(checkID, message string) {
	items, err := e.store.PartnerItems(checkID)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Status == "completed" {
			continue
		}
		e.setItemResult(checkID, item.Index, PartnerResult{
			Index: item.Index, Status: "completed", OK: false,
			ErrorCode: PartnerCodePartnerInterrupted, Error: message, FinishedAt: time.Now().UTC(),
		})
	}
	_ = e.store.FinishPartnerCheck(checkID, PartnerCheckInterrupted, message, time.Now().UTC())
}

func partnerResultFromRemote(result RemoteResult, child PartnerChild, globalIndex int, now time.Time) PartnerResult {
	return PartnerResult{
		Index: globalIndex, Status: "completed",
		Protocol: result.Protocol, Transport: result.Transport, Security: result.Security,
		Name: result.Name, Server: result.Server, Port: result.Port, Input: result.Input,
		OK: result.OK, ErrorCode: result.ErrorCode, Error: result.Error,
		TCP: convertRemoteDetail(result.TCP), Proxy: convertRemoteDetail(result.Proxy),
		AgentID: child.AgentKey, AgentName: child.AgentName, Region: child.Region,
		FinishedAt: now,
	}
}

func convertRemoteDetail(detail *RemoteDetail) *RemoteDetail {
	if detail == nil {
		return nil
	}
	clone := *detail
	return &clone
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func isUncertainRemoteError(err error) bool {
	var remoteErr *RemoteError
	if errors.As(err, &remoteErr) {
		switch remoteErr.Code {
		case VerifyTimeout, VerifyUnreachable, VerifyAgentError, VerifyInvalidResponse:
			return true
		}
	}
	return false
}

// Close 取消所有运行中的父任务并等待退出；未完成条目按 interrupted 收尾。
func (e *PartnerEngine) Close() {
	e.cancel()
	e.mu.Lock()
	for _, cancel := range e.running {
		cancel()
	}
	e.mu.Unlock()
	e.wg.Wait()
}

// Reconcile 在启动时处理上次进程遗留的未完成任务，不重新派发。
func (e *PartnerEngine) Reconcile(now time.Time) (int, error) {
	return e.store.ReconcilePartnerChecks(now)
}

func (e *PartnerEngine) SnapshotOptions() map[string]int {
	return map[string]int{
		"default_concurrency":  e.opts.DefaultConcurrency,
		"max_concurrency":      e.opts.MaxConcurrency,
		"max_nodes_per_check":  e.opts.MaxNodesPerCheck,
		"per_agent_node_limit": e.opts.PerAgentNodeLimit,
	}
}
