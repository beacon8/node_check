package bizdemo_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nodecheck/internal/agent"
	"nodecheck/internal/bizdemo"
	"nodecheck/internal/probe"
	"nodecheck/internal/testutil"
)

type countingAgent struct {
	handler http.Handler
	mu      sync.Mutex
	creates int
	gets    int
}

func (c *countingAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/jobs":
		c.creates++
	case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/jobs/"):
		c.gets++
	}
	c.mu.Unlock()
	c.handler.ServeHTTP(w, r)
}

func (c *countingAgent) counts() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.creates, c.gets
}

type agentFixture struct {
	key      string
	token    string
	server   *httptest.Server
	counting *countingAgent
	manager  *agent.Manager
	store    *agent.Store
}

type fixture struct {
	biz       *httptest.Server
	bizServer *bizdemo.Server
	bizStore  *bizdemo.Store
	hk1       *agentFixture
	hk2       *agentFixture
	socks     *testutil.Socks5Server
	silent    *testutil.SilentServer
	testURL   string
	hk1ID     string
	hk2ID     string
}

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func startAgent(t *testing.T, key, testURL string) *agentFixture {
	t.Helper()
	store, err := agent.OpenStore(filepath.Join(t.TempDir(), key+".db"))
	if err != nil {
		t.Fatalf("open agent store: %v", err)
	}
	checker, err := probe.NewWithOptions(probe.Options{
		TestURL: testURL, TCPTimeout: 2 * time.Second, ProxyTimeout: 1500 * time.Millisecond,
		AllowPrivateTargets: true,
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	manager, err := agent.NewManager(store, agent.ManagerOptions{
		AgentID: key, DefaultConcurrency: 5, MaxConcurrency: 10,
		MaxActiveJobs: 4, MaxNodesPerJob: 100, Checker: checker, Logger: discardLogger,
	})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	t.Cleanup(func() {
		manager.Close()
		_ = store.Close()
	})
	token := "token-" + key
	server, err := agent.NewServer(manager, token, "test", discardLogger)
	if err != nil {
		t.Fatalf("new agent server: %v", err)
	}
	counting := &countingAgent{handler: server.Handler()}
	httpServer := httptest.NewServer(counting)
	t.Cleanup(httpServer.Close)
	return &agentFixture{key: key, token: token, server: httpServer, counting: counting, manager: manager, store: store}
}

func setup(t *testing.T) *fixture {
	t.Helper()
	httpTest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(httpTest.Close)
	socks, err := testutil.StartSocks5("demo", "s3cret")
	if err != nil {
		t.Fatalf("start socks: %v", err)
	}
	t.Cleanup(socks.Close)
	silent, err := testutil.StartSilent()
	if err != nil {
		t.Fatalf("start silent: %v", err)
	}
	t.Cleanup(silent.Close)

	hk1 := startAgent(t, "hk-1", httpTest.URL)
	hk2 := startAgent(t, "hk-2", httpTest.URL)

	bizStore, err := bizdemo.OpenStore(filepath.Join(t.TempDir(), "biz.db"))
	if err != nil {
		t.Fatalf("open biz store: %v", err)
	}
	t.Cleanup(func() { _ = bizStore.Close() })
	if err = bizStore.SeedDemoUsers(); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	bizServer, err := bizdemo.NewServer(bizStore, bizdemo.NewAgentClient(), "test", discardLogger)
	if err != nil {
		t.Fatalf("new biz server: %v", err)
	}
	engine := bizdemo.NewPartnerEngine(bizStore, bizdemo.NewAgentClient(), discardLogger, bizdemo.PartnerEngineOptions{
		AllowPrivateTargets:   true,
		AllowUnsafeTestAgents: true,
		PollInterval:          20 * time.Millisecond,
	})
	bizServer.SetPartnerEngine(engine)
	t.Cleanup(engine.Close)
	bizHTTP := httptest.NewServer(bizServer.Handler())
	t.Cleanup(bizHTTP.Close)

	f := &fixture{biz: bizHTTP, bizServer: bizServer, bizStore: bizStore, hk1: hk1, hk2: hk2, socks: socks, silent: silent, testURL: httpTest.URL}
	f.hk1ID = createAgent(t, f, "hk-1", "香港1", "香港", hk1)
	f.hk2ID = createAgent(t, f, "hk-2", "香港2", "香港", hk2)
	return f
}

func createAgent(t *testing.T, f *fixture, key, name, region string, af *agentFixture) string {
	t.Helper()
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents", "admin", map[string]any{
		"agent_id": key, "display_name": name, "region": region,
		"api_url": af.server.URL, "token": af.token,
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create agent %s: %d %s", key, response.StatusCode, payload)
	}
	var view bizdemo.AgentView
	_ = json.Unmarshal(payload, &view)
	return view.ID
}

func bizRequest(t *testing.T, f *fixture, method, path, userID string, body any) (*http.Response, []byte) {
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
	if userID != "" {
		request.Header.Set("X-User-Id", userID)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	return response, payload
}

func (f *fixture) submit(t *testing.T, userID, agentID string, nodes []string, mode string, concurrency *int) bizdemo.JobView {
	t.Helper()
	body := map[string]any{"agent_id": agentID, "nodes": nodes, "mode": mode}
	if concurrency != nil {
		body["concurrency"] = *concurrency
	}
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/jobs", userID, body)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit: %d %s", response.StatusCode, payload)
	}
	var view bizdemo.JobView
	if err := json.Unmarshal(payload, &view); err != nil {
		t.Fatalf("decode job: %v", err)
	}
	return view
}

func (f *fixture) waitJob(t *testing.T, userID, jobID string, timeout time.Duration) bizdemo.JobView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/jobs/"+jobID, userID, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("get job: %d %s", response.StatusCode, payload)
		}
		var view bizdemo.JobView
		_ = json.Unmarshal(payload, &view)
		if view.Stale && view.Completed == 0 && view.Total > 0 {
			t.Fatalf("job became stale before completion: %s", payload)
		}
		if view.Status == "completed" || view.Status == "interrupted" {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("job not completed: %s", payload)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (f *fixture) socksLink() string {
	return fmt.Sprintf("socks5://demo:s3cret@127.0.0.1:%d#HK", f.socks.Port())
}

func TestSelectHongKong2RoutesSubmitAndQueryToHongKong2(t *testing.T) {
	f := setup(t)
	job := f.submit(t, "u_alice", f.hk2ID, []string{f.socksLink()}, "both", nil)
	if job.AgentName != "香港2" || job.AgentID != "hk-2" {
		t.Fatalf("job agent = %s/%s", job.AgentID, job.AgentName)
	}
	done := f.waitJob(t, "u_alice", job.ID, 10*time.Second)
	if done.Status != "completed" || len(done.Results) != 1 {
		t.Fatalf("done = %+v", done)
	}
	if !done.Results[0].OK || done.Results[0].Proxy == nil || !done.Results[0].Proxy.OK {
		t.Fatalf("result = %+v", done.Results[0])
	}
	creates1, gets1 := f.hk1.counting.counts()
	creates2, gets2 := f.hk2.counting.counts()
	if creates2 != 1 || creates1 != 0 {
		t.Fatalf("create counts hk1=%d hk2=%d", creates1, creates2)
	}
	if gets2 == 0 || gets1 != 0 {
		t.Fatalf("query counts hk1=%d hk2=%d", gets1, gets2)
	}
}

func TestOwnershipAndAdminFilters(t *testing.T) {
	f := setup(t)
	aliceJob := f.submit(t, "u_alice", f.hk2ID, []string{f.socksLink()}, "tcp", nil)
	bobJob := f.submit(t, "u_bob", f.hk1ID, []string{f.socksLink()}, "tcp", nil)
	f.waitJob(t, "u_alice", aliceJob.ID, 5*time.Second)
	f.waitJob(t, "u_bob", bobJob.ID, 5*time.Second)

	response, _ := bizRequest(t, f, http.MethodGet, "/api/v1/jobs/"+bobJob.ID, "u_alice", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("alice reading bob job = %d", response.StatusCode)
	}
	response, _ = bizRequest(t, f, http.MethodGet, "/api/v1/jobs/"+aliceJob.ID, "u_bob", nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("bob reading alice job = %d", response.StatusCode)
	}
	response, _ = bizRequest(t, f, http.MethodGet, "/api/v1/jobs/"+aliceJob.ID, "admin", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("admin reading alice job = %d", response.StatusCode)
	}

	type jobList struct {
		Items []bizdemo.JobView `json:"items"`
		Total int               `json:"total"`
	}
	checkFilter := func(query string, wantIDs ...string) {
		t.Helper()
		response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/admin/jobs"+query, "admin", nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("filter %s: %d %s", query, response.StatusCode, payload)
		}
		var list jobList
		_ = json.Unmarshal(payload, &list)
		if list.Total != len(wantIDs) {
			t.Fatalf("filter %s total = %d, want %d (%s)", query, list.Total, len(wantIDs), payload)
		}
		seen := make(map[string]bool)
		for _, item := range list.Items {
			seen[item.ID] = true
		}
		for _, id := range wantIDs {
			if !seen[id] {
				t.Fatalf("filter %s missing %s", query, id)
			}
		}
	}
	checkFilter("?user_id=u_bob", bobJob.ID)
	checkFilter("?agent_id="+f.hk1ID, bobJob.ID)
	checkFilter("?agent_id="+f.hk2ID, aliceJob.ID)
	checkFilter("?user_id=u_alice&agent_id="+f.hk2ID, aliceJob.ID)

	response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/jobs", "u_alice", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("alice list = %d", response.StatusCode)
	}
	var list jobList
	_ = json.Unmarshal(payload, &list)
	if list.Total != 1 || list.Items[0].ID != aliceJob.ID {
		t.Fatalf("alice list = %s", payload)
	}

	response, _ = bizRequest(t, f, http.MethodGet, "/api/v1/admin/jobs", "u_alice", nil)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin admin list = %d", response.StatusCode)
	}
}

func TestDisableAgentRejectsNewButOldJobCompletes(t *testing.T) {
	f := setup(t)
	slowLink := fmt.Sprintf("socks5://127.0.0.1:%d#slow", f.silent.Port())
	job := f.submit(t, "u_alice", f.hk1ID, []string{slowLink}, "proxy", nil)

	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+f.hk1ID+"/enabled", "admin", map[string]any{"enabled": false})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("disable: %d %s", response.StatusCode, payload)
	}
	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/jobs", "u_alice", map[string]any{
		"agent_id": f.hk1ID, "nodes": []string{f.socksLink()}, "mode": "tcp",
	})
	if response.StatusCode != http.StatusConflict || !bytes.Contains(payload, []byte("agent_disabled")) {
		t.Fatalf("submit to disabled agent = %d %s", response.StatusCode, payload)
	}

	done := f.waitJob(t, "u_alice", job.ID, 10*time.Second)
	if done.Status != "completed" {
		t.Fatalf("old job status = %s (%+v)", done.Status, done)
	}
	if len(done.Results) != 1 || done.Results[0].Proxy == nil {
		t.Fatalf("old job result missing: %+v", done)
	}
	if done.Results[0].Proxy.OK {
		t.Fatalf("slow node should fail, not succeed")
	}

	response, _ = bizRequest(t, f, http.MethodGet, "/health", "", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("biz health = %d", response.StatusCode)
	}
	agentHealth, err := http.Get(f.hk1.server.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("agent health: %v", err)
	}
	_ = agentHealth.Body.Close()
	if agentHealth.StatusCode != http.StatusOK {
		t.Fatalf("agent process was interrupted: %d", agentHealth.StatusCode)
	}

	response, payload = bizRequest(t, f, http.MethodGet, "/api/v1/agents", "u_alice", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("agent list = %d", response.StatusCode)
	}
	if bytes.Contains(payload, []byte(`"hk-1"`)) || !bytes.Contains(payload, []byte(`"hk-2"`)) {
		t.Fatalf("enabled agent list = %s", payload)
	}
}

func TestAdminAgentStatusUnknownVersusZero(t *testing.T) {
	f := setup(t)
	dead := f.createDeadAgent(t, "dead-1", "http://127.0.0.1:1")
	_ = dead

	response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/admin/agents", "admin", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("admin agents = %d %s", response.StatusCode, payload)
	}
	var list struct {
		Items []bizdemo.AgentView `json:"items"`
	}
	_ = json.Unmarshal(payload, &list)
	var hk2, deadView *bizdemo.AgentView
	for i := range list.Items {
		switch list.Items[i].AgentID {
		case "hk-2":
			hk2 = &list.Items[i]
		case "dead-1":
			deadView = &list.Items[i]
		}
	}
	if hk2 == nil || deadView == nil {
		t.Fatalf("agents missing: %s", payload)
	}
	if hk2.Reachable == nil || !*hk2.Reachable || !hk2.JobsKnown {
		t.Fatalf("hk2 status = %+v", hk2)
	}
	if hk2.RunningJobs == nil || *hk2.RunningJobs != 0 || hk2.QueuedJobs == nil || *hk2.QueuedJobs != 0 {
		t.Fatalf("hk2 should have known zero jobs: %+v", hk2)
	}
	if deadView.Reachable == nil || *deadView.Reachable {
		t.Fatalf("dead reachable = %+v", deadView.Reachable)
	}
	if deadView.JobsKnown || deadView.RunningJobs != nil || deadView.QueuedJobs != nil {
		t.Fatalf("dead jobs should be unknown: %+v", deadView)
	}
	if deadView.LastCheckOK == nil || *deadView.LastCheckOK {
		t.Fatalf("dead last check = %+v", deadView.LastCheckOK)
	}

	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+f.hk2ID+"/test", "admin", nil)
	if response.StatusCode != http.StatusOK || !bytes.Contains(payload, []byte(`"ok":true`)) {
		t.Fatalf("test hk2 = %d %s", response.StatusCode, payload)
	}
	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+dead+"/test", "admin", nil)
	if response.StatusCode != http.StatusOK || !bytes.Contains(payload, []byte(`"ok":false`)) {
		t.Fatalf("test dead = %d %s", response.StatusCode, payload)
	}
}

func (f *fixture) createDeadAgent(t *testing.T, key, apiURL string) string {
	t.Helper()
	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents", "admin", map[string]any{
		"agent_id": key, "display_name": "失联节点", "region": "美国",
		"api_url": apiURL, "token": "dead-token",
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create dead agent: %d %s", response.StatusCode, payload)
	}
	var view bizdemo.AgentView
	_ = json.Unmarshal(payload, &view)
	return view.ID
}

func TestBusinessRejectsCredentialLeak(t *testing.T) {
	f := setup(t)
	job := f.submit(t, "u_alice", f.hk2ID, []string{f.socksLink()}, "tcp", nil)
	done := f.waitJob(t, "u_alice", job.ID, 5*time.Second)
	encoded, _ := json.Marshal(done)
	if bytes.Contains(encoded, []byte("s3cret")) || bytes.Contains(encoded, []byte("demo@")) {
		t.Fatalf("business response leaks credentials: %s", encoded)
	}
	if len(done.Results) != 1 || !bytes.Contains(encoded, []byte("***@127.0.0.1")) {
		t.Fatalf("expected redacted input: %s", encoded)
	}
}

func TestAdminUpdateAgentDisplayAndRegion(t *testing.T) {
	f := setup(t)
	response, payload := bizRequest(t, f, http.MethodPut, "/api/v1/admin/agents/"+f.hk1ID, "admin", map[string]any{
		"display_name": "香港1-新", "region": "香港-新界",
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("update = %d %s", response.StatusCode, payload)
	}
	var view bizdemo.AgentView
	_ = json.Unmarshal(payload, &view)
	if view.DisplayName != "香港1-新" || view.Region != "香港-新界" || !view.HasToken {
		t.Fatalf("updated view = %+v", view)
	}
	if bytes.Contains(payload, []byte("token-hk-1")) {
		t.Fatalf("update response leaks token: %s", payload)
	}
	// 显示名变更不影响任务选择与执行。
	job := f.submit(t, "u_alice", f.hk1ID, []string{f.socksLink()}, "tcp", nil)
	done := f.waitJob(t, "u_alice", job.ID, 5*time.Second)
	if done.AgentName != "香港1-新" || len(done.Results) != 1 || !done.Results[0].OK {
		t.Fatalf("job after update = %+v", done)
	}

	// 重复的 Agent 标识应被拒绝。
	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents", "admin", map[string]any{
		"agent_id": "hk-1", "display_name": "重复", "region": "香港",
		"api_url": f.hk1.server.URL, "token": "x",
	})
	if response.StatusCode != http.StatusConflict || !bytes.Contains(payload, []byte("agent_exists")) {
		t.Fatalf("duplicate agent = %d %s", response.StatusCode, payload)
	}
}
