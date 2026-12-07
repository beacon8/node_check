package bizdemo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"nodecheck/internal/bizdemo"
	"nodecheck/internal/capability"
)

func partnerRequest(t *testing.T, f *fixture, method, path, apiKey string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, f.biz.URL+path, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+apiKey)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	return response, payload
}

func createPartnerApp(t *testing.T, f *fixture, name string, rateLimit, maxInFlight int) (string, string) {
	t.Helper()
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/partner-apps", "admin", map[string]any{
		"name": name, "rate_limit_per_minute": rateLimit, "max_in_flight": maxInFlight,
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create app: %d %s", response.StatusCode, payload)
	}
	var created struct {
		App struct {
			ID string `json:"id"`
		} `json:"app"`
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(payload, &created); err != nil {
		t.Fatalf("decode app: %v", err)
	}
	if created.App.ID == "" || created.APIKey == "" {
		t.Fatalf("created app = %s", payload)
	}
	if !bytes.Contains(payload, []byte("api_key")) {
		t.Fatalf("create response missing api_key")
	}
	keys, err := f.bizStore.ListPartnerKeys(created.App.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("stored keys = %+v, %v", keys, err)
	}
	if keys[0].Hash == created.APIKey || keys[0].Hash == "" {
		t.Fatalf("db must store only hash, not plaintext key")
	}
	return created.App.ID, created.APIKey
}

func (f *fixture) submitPartner(t *testing.T, apiKey string, nodes []string, mode string, idempotencyKey string) (*http.Response, []byte) {
	t.Helper()
	body := map[string]any{"nodes": nodes, "mode": mode}
	headers := map[string]string{}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	return partnerRequest(t, f, http.MethodPost, "/api/v1/node-checks", apiKey, body, headers)
}

func (f *fixture) waitPartnerCheck(t *testing.T, apiKey, checkID string, timeout time.Duration) bizdemo.PartnerCheckView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		response, payload := partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+checkID, apiKey, nil, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("get check: %d %s", response.StatusCode, payload)
		}
		var view bizdemo.PartnerCheckView
		_ = json.Unmarshal(payload, &view)
		if view.Status == bizdemo.PartnerCheckCompleted || view.Status == bizdemo.PartnerCheckInterrupted {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("check not terminal: %s", payload)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func setAgentEnabled(t *testing.T, f *fixture, agentID string, enabled bool) {
	t.Helper()
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+agentID+"/enabled", "admin", map[string]any{"enabled": enabled})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("set agent enabled=%v: %d %s", enabled, response.StatusCode, payload)
	}
}

func TestPartnerCapabilitiesRequiresAppKeyAndListsFormats(t *testing.T) {
	f := setup(t)
	response, _ := partnerRequest(t, f, http.MethodGet, "/api/v1/capabilities", "", nil, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("capabilities without key = %d", response.StatusCode)
	}
	_, key := createPartnerApp(t, f, "能力查询", 600, 5)
	response, payload := partnerRequest(t, f, http.MethodGet, "/api/v1/capabilities", key, nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("capabilities status = %d %s", response.StatusCode, payload)
	}
	text := string(payload)
	for _, want := range []string{
		`"api_version":"v1"`, `"sing_box_version":"1.14.4"`, `"default_concurrency":10`,
		`"vless"`, `"shadowsocks"`, `"http"`, `"https"`, `"trojan"`, `"anytls"`,
		`"hysteria2"`, `"tuic"`, `"verified"`, `"unverified"`,
	} {
		if !bytes.Contains(payload, []byte(want)) {
			t.Fatalf("capabilities missing %s: %s", want, text)
		}
	}
}

func TestPartnerAuthOwnershipAndRevocation(t *testing.T) {
	f := setup(t)
	app1ID, key1 := createPartnerApp(t, f, "应用A", 600, 5)
	_, key2 := createPartnerApp(t, f, "应用B", 600, 5)

	response, payload := f.submitPartner(t, key1, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	if created.CheckID == "" || created.Status == "" {
		t.Fatalf("created = %s", payload)
	}
	f.waitPartnerCheck(t, key1, created.CheckID, 10*time.Second)

	response, _ = partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+created.CheckID, key2, nil, nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-app read = %d", response.StatusCode)
	}
	response, _ = partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+created.CheckID, "", nil, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing key = %d", response.StatusCode)
	}

	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/partner-apps/"+app1ID+"/revoke", "admin", map[string]any{})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", response.StatusCode, payload)
	}
	response, _ = partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+created.CheckID, key1, nil, nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked key read = %d", response.StatusCode)
	}

	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/partner-apps/"+app1ID+"/keys", "admin", map[string]any{})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("issue key: %d %s", response.StatusCode, payload)
	}
	var issued struct {
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(payload, &issued)
	if issued.APIKey == "" {
		t.Fatalf("issue response = %s", payload)
	}
	response, _ = partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+created.CheckID, issued.APIKey, nil, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("new key read = %d", response.StatusCode)
	}
}

func TestPartnerMixedInputPerItemFailure(t *testing.T) {
	f := setup(t)
	_, key := createPartnerApp(t, f, "混合输入", 600, 5)
	nodes := []string{
		f.socksLink(),
		"1.2.3.4:443",
		"foo://example.com:443",
		"hysteria2://pass@example.com:443?sni=example.com",
	}
	response, payload := f.submitPartner(t, key, nodes, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	view := f.waitPartnerCheck(t, key, created.CheckID, 10*time.Second)
	if view.Completed != 4 || view.Total != 4 || len(view.Results) != 4 {
		t.Fatalf("view = %+v", view)
	}
	byIndex := make(map[int]bizdemo.PartnerResult)
	for _, result := range view.Results {
		byIndex[result.Index] = result
	}
	if byIndex[1].OK != true {
		t.Fatalf("index 1 = %+v", byIndex[1])
	}
	if byIndex[2].ErrorCode != "invalid_link" {
		t.Fatalf("index 2 = %+v", byIndex[2])
	}
	if byIndex[3].ErrorCode != "unsupported_protocol" {
		t.Fatalf("index 3 = %+v", byIndex[3])
	}
	if byIndex[4].ErrorCode != "not_applicable" {
		t.Fatalf("index 4 = %+v", byIndex[4])
	}
}

func TestPartnerIdempotencyKey(t *testing.T) {
	f := setup(t)
	_, key := createPartnerApp(t, f, "幂等", 600, 5)
	nodes := []string{f.socksLink()}
	response, payload := f.submitPartner(t, key, nodes, "tcp", "idem-1")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("first: %d %s", response.StatusCode, payload)
	}
	var first bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &first)
	response, payload = f.submitPartner(t, key, nodes, "tcp", "idem-1")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("repeat: %d %s", response.StatusCode, payload)
	}
	var second bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &second)
	if first.CheckID != second.CheckID {
		t.Fatalf("idempotent check id changed: %s != %s", first.CheckID, second.CheckID)
	}
	response, payload = f.submitPartner(t, key, nodes, "proxy", "idem-1")
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("changed body = %d %s", response.StatusCode, payload)
	}
	if !bytes.Contains(payload, []byte("idempotency_conflict")) {
		t.Fatalf("changed body payload = %s", payload)
	}
}

func TestPartnerInFlightAndRateLimits(t *testing.T) {
	f := setup(t)
	_, key := createPartnerApp(t, f, "在途限制", 600, 1)
	slow := fmt.Sprintf("socks5://127.0.0.1:%d#slow", f.silent.Port())
	response, payload := f.submitPartner(t, key, []string{slow}, "proxy", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("first: %d %s", response.StatusCode, payload)
	}
	var first bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &first)
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusTooManyRequests || !bytes.Contains(payload, []byte("too_many_in_flight")) {
		t.Fatalf("in-flight = %d %s", response.StatusCode, payload)
	}
	f.waitPartnerCheck(t, key, first.CheckID, 5*time.Second)

	_, limitedKey := createPartnerApp(t, f, "限流", 1, 5)
	response, payload = f.submitPartner(t, limitedKey, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("rate first: %d %s", response.StatusCode, payload)
	}
	response, payload = f.submitPartner(t, limitedKey, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusTooManyRequests || !bytes.Contains(payload, []byte("rate_limited")) {
		t.Fatalf("rate limit = %d %s", response.StatusCode, payload)
	}
}

func TestPartnerManualDisableRemovalAndRecovery(t *testing.T) {
	f := setup(t)
	_, key := createPartnerApp(t, f, "摘除恢复", 600, 5)
	// 让两个 Agent 都不可用，验证 503。
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+f.hk1ID+"/test", "admin", map[string]any{})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("test hk1: %d %s", response.StatusCode, payload)
	}
	_ = disableAgentForPartnerTest(t, f, f.hk1ID)
	_ = disableAgentForPartnerTest(t, f, f.hk2ID)
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusServiceUnavailable || !bytes.Contains(payload, []byte("no_healthy_agent")) {
		t.Fatalf("no healthy = %d %s", response.StatusCode, payload)
	}
	// 重新启用后恢复；手动停用仍优先。
	setAgentEnabled(t, f, f.hk1ID, true)
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("recovered submit: %d %s", response.StatusCode, payload)
	}
	setAgentEnabled(t, f, f.hk1ID, false)
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("manual disable should win: %d %s", response.StatusCode, payload)
	}
}

func disableAgentForPartnerTest(t *testing.T, f *fixture, agentID string) string {
	t.Helper()
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+agentID+"/enabled", "admin", map[string]any{"enabled": false})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("disable %s: %d %s", agentID, response.StatusCode, payload)
	}
	return agentID
}

// ---- 受控假 Agent，用于精确观测多 Agent 总并发 ----

type fakeAgent struct {
	key              string
	token            string
	server           *httptest.Server
	delay            time.Duration
	mu               sync.Mutex
	healthy          bool
	legacyCaps       bool
	failGets         bool
	omitCapabilities bool
	dialGuard        bool
	maxActive        int
	active           int
	next             int
	jobs             map[string]*fakeJob
	idem             map[string]string
	created          int
}

type fakeJob struct {
	ID        string
	Nodes     []string
	CreatedAt time.Time
	Done      bool
}

func newFakeAgent(t *testing.T, key string, delay time.Duration) *fakeAgent {
	return newFakeAgentOptions(t, key, delay, false, false)
}

func newFakeAgentOptions(t *testing.T, key string, delay time.Duration, legacyCaps, failGets bool) *fakeAgent {
	t.Helper()
	agent := &fakeAgent{
		key: key, token: "fake-token-" + key, delay: delay, healthy: true,
		legacyCaps: legacyCaps, failGets: failGets, dialGuard: true,
		jobs: make(map[string]*fakeJob), idem: make(map[string]string),
	}
	agent.server = httptest.NewServer(http.HandlerFunc(agent.serveHTTP))
	t.Cleanup(agent.server.Close)
	return agent
}

func newFakeAgentNoCapabilities(t *testing.T, key string) *fakeAgent {
	agent := newFakeAgentOptions(t, key, 10*time.Millisecond, false, false)
	agent.mu.Lock()
	agent.omitCapabilities = true
	agent.mu.Unlock()
	return agent
}

func newFakeAgentNoDialGuard(t *testing.T, key string) *fakeAgent {
	agent := newFakeAgentOptions(t, key, 10*time.Millisecond, false, false)
	agent.mu.Lock()
	agent.dialGuard = false
	agent.mu.Unlock()
	return agent
}

func (a *fakeAgent) fixture() *agentFixture {
	return &agentFixture{key: a.key, token: a.token, server: a.server}
}

func (a *fakeAgent) setHealthy(healthy bool) {
	a.mu.Lock()
	a.healthy = healthy
	a.mu.Unlock()
}

func (a *fakeAgent) maxActiveNodes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.maxActive
}

func (a *fakeAgent) createdJobs() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.created
}

func (a *fakeAgent) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/info":
		a.mu.Lock()
		healthy := a.healthy
		omitCapabilities := a.omitCapabilities
		dialGuard := a.dialGuard
		legacyCaps := a.legacyCaps
		a.mu.Unlock()
		if !healthy {
			http.Error(w, `{"code":"agent_error","error":"fake unavailable"}`, http.StatusInternalServerError)
			return
		}
		caps := capability.Snapshot()
		caps.DialGuard = dialGuard
		if legacyCaps {
			caps.Protocols = map[string]capability.Protocol{
				"socks5": {Name: "socks5", Status: capability.StatusVerified, TCPApplicable: true, Transports: []string{"tcp"}, Security: []string{"none"}},
			}
			caps.Formats = nil
		}
		info := map[string]any{
			"agent_id": a.key, "version": "fake", "jobs": map[string]int{"running": 0, "queued": 0},
			"limits":              map[string]int{"default_concurrency": 5, "max_concurrency": 10, "max_nodes_per_job": 100},
			"supported_protocols": []string{"vless", "vmess", "socks5"},
		}
		if !omitCapabilities {
			info["capabilities"] = caps
		}
		writeFakeJSON(w, http.StatusOK, info)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs":
		var body struct {
			Nodes []string `json:"nodes"`
		}
		payload, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		_ = json.Unmarshal(payload, &body)
		a.mu.Lock()
		idempotency := r.Header.Get("Idempotency-Key")
		if idempotency != "" {
			if jobID, ok := a.idem[idempotency]; ok {
				job := a.jobs[jobID]
				if job != nil {
					jobCopy := *job
					a.mu.Unlock()
					writeFakeJSON(w, http.StatusAccepted, map[string]any{
						"job_id": jobCopy.ID, "status": "running", "total": len(jobCopy.Nodes), "results": []any{},
					})
					return
				}
			}
		}
		a.next++
		jobID := fmt.Sprintf("fakejob_%s_%d", a.key, a.next)
		job := &fakeJob{ID: jobID, Nodes: append([]string(nil), body.Nodes...), CreatedAt: time.Now()}
		a.jobs[jobID] = job
		if idempotency != "" {
			a.idem[idempotency] = jobID
		}
		a.created++
		a.active += len(body.Nodes)
		if a.active > a.maxActive {
			a.maxActive = a.active
		}
		a.mu.Unlock()
		writeFakeJSON(w, http.StatusAccepted, map[string]any{
			"job_id": jobID, "status": "running", "total": len(body.Nodes), "results": []any{},
		})
	case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/jobs/"):
		a.mu.Lock()
		failGets := a.failGets
		a.mu.Unlock()
		if failGets {
			http.Error(w, `{"code":"agent_error","error":"fake query failure"}`, http.StatusInternalServerError)
			return
		}
		jobID := r.URL.Path[len("/api/v1/jobs/"):]
		a.mu.Lock()
		job := a.jobs[jobID]
		if job == nil {
			a.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		if !job.Done && time.Since(job.CreatedAt) < a.delay {
			total := len(job.Nodes)
			a.mu.Unlock()
			writeFakeJSON(w, http.StatusOK, map[string]any{
				"job_id": jobID, "status": "running", "total": total, "completed": 0, "results": []any{},
			})
			return
		}
		if !job.Done {
			job.Done = true
			a.active -= len(job.Nodes)
			if a.active < 0 {
				a.active = 0
			}
		}
		results := make([]map[string]any, 0, len(job.Nodes))
		for index := range job.Nodes {
			results = append(results, map[string]any{
				"index": index + 1, "protocol": "socks5", "name": "fake", "server": "203.0.113.10",
				"port": 1080, "input": "socks5://***@203.0.113.10:1080", "ok": true,
				"tcp":         map[string]any{"ok": true, "latency_ms": 1},
				"finished_at": time.Now().UTC(),
			})
		}
		total := len(job.Nodes)
		a.mu.Unlock()
		writeFakeJSON(w, http.StatusOK, map[string]any{
			"job_id": jobID, "status": "completed", "total": total, "completed": total, "results": results,
		})
	default:
		http.NotFound(w, r)
	}
}

func writeFakeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func TestPartnerMultiAgentTotalConcurrencyTenAndOrdering(t *testing.T) {
	f := setup(t)
	// 只保留两个受控假 Agent，便于精确观测并发。
	setAgentEnabled(t, f, f.hk1ID, false)
	setAgentEnabled(t, f, f.hk2ID, false)
	fake1 := newFakeAgent(t, "fake-1", 120*time.Millisecond)
	fake2 := newFakeAgent(t, "fake-2", 120*time.Millisecond)
	createAgent(t, f, "fake-1", "假香港1", "香港", fake1.fixture())
	createAgent(t, f, "fake-2", "假香港2", "香港", fake2.fixture())

	_, key := createPartnerApp(t, f, "并发10", 600, 5)
	nodes := make([]string, 20)
	for i := range nodes {
		nodes[i] = f.socksLink()
	}
	response, payload := f.submitPartner(t, key, nodes, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	view := f.waitPartnerCheck(t, key, created.CheckID, 15*time.Second)
	if view.Total != 20 || view.Completed != 20 || len(view.Results) != 20 {
		t.Fatalf("view = %+v", view)
	}
	indices := make([]int, 0, len(view.Results))
	for _, result := range view.Results {
		indices = append(indices, result.Index)
		if !result.OK {
			t.Fatalf("result %d failed: %+v", result.Index, result)
		}
	}
	sort.Ints(indices)
	for i, index := range indices {
		if index != i+1 {
			t.Fatalf("global index order = %v", indices)
		}
	}
	totalMax := fake1.maxActiveNodes() + fake2.maxActiveNodes()
	if totalMax > 10 {
		t.Fatalf("global node concurrency = %d, want <= 10", totalMax)
	}
	if totalMax < 10 {
		t.Fatalf("global node concurrency = %d, want 10 for 20 nodes", totalMax)
	}
	if fake1.createdJobs() == 0 || fake2.createdJobs() == 0 {
		t.Fatalf("nodes were not distributed across agents: fake1=%d fake2=%d", fake1.createdJobs(), fake2.createdJobs())
	}
}

func TestPartnerRealProxyPathThroughAgent(t *testing.T) {
	f := setup(t)
	_, key := createPartnerApp(t, f, "真实代理", 600, 5)
	response, payload := f.submitPartner(t, key, []string{f.socksLink()}, "both", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	view := f.waitPartnerCheck(t, key, created.CheckID, 10*time.Second)
	if len(view.Results) != 1 {
		t.Fatalf("results = %+v", view.Results)
	}
	result := view.Results[0]
	if !result.OK || result.Proxy == nil || !result.Proxy.OK || result.TCP == nil || !result.TCP.OK {
		t.Fatalf("real proxy result = %+v", result)
	}
	if result.AgentID == "" || result.Region == "" {
		t.Fatalf("result missing agent/region: %+v", result)
	}
}

func TestPartnerNoCapableAgentReportsPerItem(t *testing.T) {
	f := setup(t)
	setAgentEnabled(t, f, f.hk1ID, false)
	setAgentEnabled(t, f, f.hk2ID, false)
	fake := newFakeAgentOptions(t, "legacy-only", 10*time.Millisecond, true, false)
	createAgent(t, f, "legacy-only", "旧能力", "香港", fake.fixture())
	_, key := createPartnerApp(t, f, "缺能力", 600, 5)

	ssUserInfo := "YWVzLTEyOC1nY206cGFzcw" // aes-128-gcm:pass
	response, payload := f.submitPartner(t, key, []string{"ss://" + ssUserInfo + "@203.0.113.10:8388#ss"}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	view := f.waitPartnerCheck(t, key, created.CheckID, 5*time.Second)
	if len(view.Results) != 1 || view.Results[0].ErrorCode != "no_capable_agent" {
		t.Fatalf("result = %+v", view.Results)
	}
}

func TestPartnerAgentQueryFailureDistinguishedFromNodeFailure(t *testing.T) {
	f := setup(t)
	setAgentEnabled(t, f, f.hk1ID, false)
	setAgentEnabled(t, f, f.hk2ID, false)
	fake := newFakeAgentOptions(t, "broken-query", 10*time.Millisecond, false, true)
	createAgent(t, f, "broken-query", "查询故障", "香港", fake.fixture())
	_, key := createPartnerApp(t, f, "Agent故障", 600, 5)
	response, payload := f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)
	view := f.waitPartnerCheck(t, key, created.CheckID, 10*time.Second)
	if len(view.Results) != 1 {
		t.Fatalf("results = %+v", view.Results)
	}
	if view.Results[0].ErrorCode != "agent_unreachable" {
		t.Fatalf("agent failure should be agent_unreachable, got %+v", view.Results[0])
	}
}

func TestPartnerReconcileInterruptedDoesNotRedispatch(t *testing.T) {
	f := setup(t)
	now := time.Now().UTC()
	check := &bizdemo.PartnerCheck{
		ID: "chk_reconcile", AppID: "app_missing", Mode: "tcp", Concurrency: 10, Total: 2,
		Status: bizdemo.PartnerCheckRunning, CreatedAt: now,
	}
	items := []bizdemo.PartnerItemSeed{
		{Index: 1, Status: "finished"},
		{Index: 2, Status: "pending"},
	}
	// 直接通过 Store 写入需要合法 app；先建一个应用。
	_, key := createPartnerApp(t, f, "恢复测试", 600, 5)
	appID := ""
	apps, _ := f.bizStore.ListPartnerApps()
	for _, app := range apps {
		if app.Name == "恢复测试" {
			appID = app.ID
		}
	}
	if appID == "" {
		t.Fatalf("app not found")
	}
	_ = key
	check.AppID = appID
	// 条目 1 已完成，条目 2 在途；子任务在途。
	if err := f.bizStore.CreatePartnerCheck(check, items); err != nil {
		t.Fatalf("create check: %v", err)
	}
	child := &bizdemo.PartnerChild{
		ID: "child_reconcile", CheckID: check.ID, AgentRowID: "a", AgentKey: "hk", Region: "香港",
		DispatchKey: "d", BatchSize: 1, Status: "running", CreatedAt: now, UpdatedAt: now,
	}
	if err := f.bizStore.CreatePartnerChild(child); err != nil {
		t.Fatalf("create child: %v", err)
	}
	count, err := f.bizStore.ReconcilePartnerChecks(now)
	if err != nil || count < 1 {
		t.Fatalf("reconcile = %d, %v", count, err)
	}
	view, err := f.bizStore.PartnerCheckView(check.ID)
	if err != nil {
		t.Fatalf("view: %v", err)
	}
	if view.Status != bizdemo.PartnerCheckInterrupted {
		t.Fatalf("status = %s", view.Status)
	}
	if len(view.Results) != 2 || view.Results[1].ErrorCode != "partner_interrupted" {
		t.Fatalf("results = %+v", view.Results)
	}
	children, _ := f.bizStore.ListPartnerChildren(check.ID)
	if len(children) != 1 || children[0].Status != "lost" {
		t.Fatalf("children = %+v", children)
	}
}

func TestPartnerHealthMonitorAutoRemoveAndRecover(t *testing.T) {
	f := setup(t)
	setAgentEnabled(t, f, f.hk1ID, false)
	setAgentEnabled(t, f, f.hk2ID, false)
	fake := newFakeAgent(t, "monitor-agent", 10*time.Millisecond)
	agentID := createAgent(t, f, "monitor-agent", "巡检", "香港", fake.fixture())
	_, key := createPartnerApp(t, f, "巡检应用", 600, 5)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.bizServer.StartHealthMonitor(ctx, 40*time.Millisecond)
	// 初始健康：可以接单。
	response, payload := f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("healthy submit: %d %s", response.StatusCode, payload)
	}
	var first bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &first)
	f.waitPartnerCheck(t, key, first.CheckID, 5*time.Second)

	fake.setHealthy(false)
	deadline := time.Now().Add(3 * time.Second)
	for {
		agent, _ := f.bizStore.Agent(agentID)
		if agent != nil && agent.LastCheckOK != nil && !*agent.LastCheckOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("health monitor did not remove unhealthy agent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unhealthy submit: %d %s", response.StatusCode, payload)
	}

	fake.setHealthy(true)
	deadline = time.Now().Add(3 * time.Second)
	for {
		agent, _ := f.bizStore.Agent(agentID)
		if agent != nil && agent.LastCheckOK != nil && *agent.LastCheckOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("health monitor did not recover healthy agent")
		}
		time.Sleep(20 * time.Millisecond)
	}
	response, payload = f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("recovered submit: %d %s", response.StatusCode, payload)
	}
}

func TestPartnerFastChildResultsVisibleWhileSlowChildRuns(t *testing.T) {
	f := setup(t)
	setAgentEnabled(t, f, f.hk1ID, false)
	setAgentEnabled(t, f, f.hk2ID, false)
	fast := newFakeAgent(t, "fast-child", 20*time.Millisecond)
	slow := newFakeAgent(t, "slow-child", 500*time.Millisecond)
	createAgent(t, f, "fast-child", "快组", "香港", fast.fixture())
	createAgent(t, f, "slow-child", "慢组", "日本", slow.fixture())
	_, key := createPartnerApp(t, f, "增量可见", 600, 5)

	response, payload := f.submitPartner(t, key, []string{f.socksLink(), f.socksLink()}, "tcp", "")
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var created bizdemo.PartnerCreateResponse
	_ = json.Unmarshal(payload, &created)

	deadline := time.Now().Add(5 * time.Second)
	sawPartial := false
	for {
		response, payload = partnerRequest(t, f, http.MethodGet, "/api/v1/node-checks/"+created.CheckID, key, nil, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("get: %d %s", response.StatusCode, payload)
		}
		var view bizdemo.PartnerCheckView
		_ = json.Unmarshal(payload, &view)
		if view.Completed == 1 && view.Status == bizdemo.PartnerCheckRunning {
			// 快组结果必须在慢组仍运行时已经可见。
			completedIndex := -1
			for _, result := range view.Results {
				if result.Status == "completed" {
					completedIndex = result.Index
				}
			}
			if completedIndex < 0 {
				t.Fatalf("completed count is 1 but no completed result: %+v", view.Results)
			}
			sawPartial = true
		}
		if view.Status == bizdemo.PartnerCheckCompleted {
			if view.Completed != 2 {
				t.Fatalf("final completed = %d", view.Completed)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("check not completed: %s", payload)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sawPartial {
		t.Fatalf("never observed fast child result before slow child completed")
	}
}

func TestPartnerFailClosedOnMissingOrUnsafeCapabilities(t *testing.T) {
	cases := []struct {
		name string
		make func(*testing.T, string) *fakeAgent
	}{
		{"missing capabilities", func(t *testing.T, key string) *fakeAgent {
			return newFakeAgentNoCapabilities(t, key)
		}},
		{"missing dial_guard", func(t *testing.T, key string) *fakeAgent {
			return newFakeAgentNoDialGuard(t, key)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			// 显式切到生产策略：不允许 dial_guard=false 的测试 Agent。
			strict := bizdemo.NewPartnerEngine(f.bizStore, bizdemo.NewAgentClient(), discardLogger, bizdemo.PartnerEngineOptions{
				AllowPrivateTargets: true,
				PollInterval:        20 * time.Millisecond,
			})
			f.bizServer.SetPartnerEngine(strict)
			t.Cleanup(strict.Close)
			setAgentEnabled(t, f, f.hk1ID, false)
			setAgentEnabled(t, f, f.hk2ID, false)
			fake := tc.make(t, "unsafe-agent")
			agentID := createAgent(t, f, "unsafe-agent", "无防护", "香港", fake.fixture())
			_, key := createPartnerApp(t, f, "fail-closed", 600, 5)
			response, payload := f.submitPartner(t, key, []string{f.socksLink()}, "tcp", "")
			if response.StatusCode != http.StatusServiceUnavailable || !bytes.Contains(payload, []byte("no_healthy_agent")) {
				t.Fatalf("partner must fail closed, got %d %s", response.StatusCode, payload)
			}
			if fake.createdJobs() != 0 {
				t.Fatalf("external check must not be dispatched to unsafe agent, jobs=%d", fake.createdJobs())
			}

			// 原业务接口仍兼容：不依赖 capabilities，只按管理员选择的 Agent 转发。
			job := f.submit(t, "u_alice", agentID, []string{f.socksLink()}, "tcp", nil)
			done := f.waitJob(t, "u_alice", job.ID, 5*time.Second)
			if done.Status != "completed" || len(done.Results) != 1 {
				t.Fatalf("legacy job failed: %+v", done)
			}
			if fake.createdJobs() != 1 {
				t.Fatalf("legacy job should still reach agent, jobs=%d", fake.createdJobs())
			}
		})
	}
}
