package agent

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nodecheck/internal/link"
	"nodecheck/internal/probe"
)

type fakeChecker struct {
	mu        sync.Mutex
	active    int
	maxActive int
	completed []int
	calls     []string
	delay     time.Duration
	delayFor  map[string]time.Duration
}

func (f *fakeChecker) CheckURL() string   { return "http://test.local/generate_204" }
func (f *fakeChecker) DNSAddress() string { return "223.5.5.5" }
func (f *fakeChecker) SampleCount() int   { return 3 }
func (f *fakeChecker) DialGuard() bool    { return true }

func (f *fakeChecker) TCP(ctx context.Context, node *link.Node) probe.CheckResult {
	return f.run(ctx, "tcp", node)
}

func (f *fakeChecker) Proxy(ctx context.Context, node *link.Node) probe.CheckResult {
	return f.run(ctx, "proxy", node)
}

func (f *fakeChecker) run(ctx context.Context, kind string, node *link.Node) probe.CheckResult {
	f.mu.Lock()
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.calls = append(f.calls, kind+":"+node.Name)
	delay := f.delay
	if f.delayFor != nil {
		if custom, ok := f.delayFor[node.Name]; ok {
			delay = custom
		}
	}
	f.mu.Unlock()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
		}
	}

	f.mu.Lock()
	f.active--
	f.completed = append(f.completed, node.Index)
	f.mu.Unlock()
	return probe.CheckResult{OK: true, LatencyMS: 1}
}

func (f *fakeChecker) stats() (maxActive int, completed []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxActive, append([]int(nil), f.completed...)
}

func newTestManager(t *testing.T, checker NodeChecker) (*Manager, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager, err := NewManager(store, ManagerOptions{
		AgentID:            "test-agent",
		DefaultConcurrency: 5,
		MaxConcurrency:     20,
		MaxActiveJobs:      4,
		MaxNodesPerJob:     100,
		Checker:            checker,
	})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	t.Cleanup(manager.Close)
	return manager, store
}

func waitTerminal(t *testing.T, manager *Manager, jobID string, timeout time.Duration) *Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		job, err := manager.GetJob(jobID)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if job.Status == StatusCompleted || job.Status == StatusInterrupted {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish in %v", jobID, timeout)
	return nil
}

func TestDefaultConcurrencyIsFive(t *testing.T) {
	checker := &fakeChecker{delay: 60 * time.Millisecond}
	manager, _ := newTestManager(t, checker)
	nodes := make([]string, 20)
	for i := range nodes {
		nodes[i] = "socks5://127.0.0.1:10" + string(rune('0'+i%10)) + "#n" + string(rune('a'+i))
	}
	job, err := manager.Submit(JobRequest{Nodes: nodes, Mode: "proxy"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if job.Concurrency != 5 {
		t.Fatalf("default concurrency = %d", job.Concurrency)
	}
	done := waitTerminal(t, manager, job.ID, 5*time.Second)
	if done.Completed != 20 {
		t.Fatalf("completed = %d", done.Completed)
	}
	maxActive, _ := checker.stats()
	if maxActive > 5 {
		t.Fatalf("max active = %d, want <= 5", maxActive)
	}
	if maxActive < 2 {
		t.Fatalf("max active = %d, want concurrent execution", maxActive)
	}
}

func TestConcurrencyOneIsSerialInInputOrder(t *testing.T) {
	checker := &fakeChecker{delay: 20 * time.Millisecond}
	manager, _ := newTestManager(t, checker)
	one := 1
	job, err := manager.Submit(JobRequest{
		Nodes:       []string{"socks5://127.0.0.1:1#a", "socks5://127.0.0.1:2#b", "socks5://127.0.0.1:3#c"},
		Mode:        "tcp",
		Concurrency: &one,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitTerminal(t, manager, job.ID, 5*time.Second)
	maxActive, completed := checker.stats()
	if maxActive != 1 {
		t.Fatalf("max active = %d, want 1", maxActive)
	}
	want := []int{1, 2, 3}
	if len(completed) != len(want) {
		t.Fatalf("completed = %v", completed)
	}
	for i := range want {
		if completed[i] != want[i] {
			t.Fatalf("completion order = %v, want %v", completed, want)
		}
	}
}

func TestIncrementalResultsVisibleBeforeCompletion(t *testing.T) {
	checker := &fakeChecker{
		delay:    20 * time.Millisecond,
		delayFor: map[string]time.Duration{"slow": 600 * time.Millisecond},
	}
	manager, _ := newTestManager(t, checker)
	three := 3
	job, err := manager.Submit(JobRequest{
		Nodes:       []string{"socks5://127.0.0.1:1#fast1", "socks5://127.0.0.1:2#fast2", "socks5://127.0.0.1:3#slow"},
		Mode:        "proxy",
		Concurrency: &three,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	var sawPartial *Job
	for time.Now().Before(deadline) {
		snapshot, err := manager.GetJob(job.ID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if snapshot.Completed == 2 && snapshot.Status == StatusRunning {
			sawPartial = snapshot
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sawPartial == nil {
		t.Fatalf("never observed partial results while job was running")
	}
	for _, result := range sawPartial.Results {
		if result.Index == 3 {
			t.Fatalf("slow node finished too early")
		}
	}
	done := waitTerminal(t, manager, job.ID, 5*time.Second)
	if done.Completed != 3 {
		t.Fatalf("final completed = %d", done.Completed)
	}
}

func TestMixedInvalidAndValidNodes(t *testing.T) {
	checker := &fakeChecker{delay: 5 * time.Millisecond}
	manager, _ := newTestManager(t, checker)
	job, err := manager.Submit(JobRequest{
		Nodes: []string{
			"socks5://127.0.0.1:1080#ok1",
			"1.2.3.4:443",
			"foo://example.com:443",
			"socks5://127.0.0.1:1081#ok2",
		},
		Mode: "tcp",
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	done := waitTerminal(t, manager, job.ID, 5*time.Second)
	if len(done.Results) != 4 {
		t.Fatalf("results = %d", len(done.Results))
	}
	byIndex := make(map[int]Result)
	for _, result := range done.Results {
		if _, exists := byIndex[result.Index]; exists {
			t.Fatalf("duplicate index %d", result.Index)
		}
		byIndex[result.Index] = result
	}
	if byIndex[2].ErrorCode != CodeInvalidLink {
		t.Fatalf("index 2 code = %s", byIndex[2].ErrorCode)
	}
	if byIndex[3].ErrorCode != CodeUnsupportedProtocol {
		t.Fatalf("index 3 code = %s", byIndex[3].ErrorCode)
	}
	if !byIndex[1].OK || !byIndex[4].OK {
		t.Fatalf("valid nodes did not pass: %+v %+v", byIndex[1], byIndex[4])
	}
	if byIndex[1].TCP == nil || !byIndex[1].TCP.OK {
		t.Fatalf("tcp detail missing")
	}
}

func TestBothModeOneSlotPerNode(t *testing.T) {
	checker := &fakeChecker{delay: 40 * time.Millisecond}
	manager, _ := newTestManager(t, checker)
	two := 2
	job, err := manager.Submit(JobRequest{
		Nodes: []string{
			"socks5://127.0.0.1:1#a", "socks5://127.0.0.1:2#b",
			"socks5://127.0.0.1:3#c", "socks5://127.0.0.1:4#d",
		},
		Mode:        "both",
		Concurrency: &two,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	done := waitTerminal(t, manager, job.ID, 5*time.Second)
	if done.Completed != 4 {
		t.Fatalf("completed = %d", done.Completed)
	}
	for _, result := range done.Results {
		if result.TCP == nil || result.Proxy == nil {
			t.Fatalf("both mode result missing detail: %+v", result)
		}
	}
	maxActive, _ := checker.stats()
	if maxActive > 2 {
		t.Fatalf("max active = %d, both mode should occupy one slot per node", maxActive)
	}
}

func TestInvalidJobRequest(t *testing.T) {
	manager, _ := newTestManager(t, &fakeChecker{})
	cases := []struct {
		name    string
		request JobRequest
		want    string
	}{
		{"empty", JobRequest{}, "empty_nodes"},
		{"bad mode", JobRequest{Nodes: []string{"x"}, Mode: "udp"}, "invalid_mode"},
		{"zero concurrency", JobRequest{Nodes: []string{"x"}, Concurrency: intPtr(0)}, "invalid_concurrency"},
		{"negative concurrency", JobRequest{Nodes: []string{"x"}, Concurrency: intPtr(-1)}, "invalid_concurrency"},
		{"too large concurrency", JobRequest{Nodes: []string{"x"}, Concurrency: intPtr(21)}, "invalid_concurrency"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := manager.Submit(tc.request)
			validation, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("error = %v", err)
			}
			if validation.Code != tc.want {
				t.Fatalf("code = %s, want %s", validation.Code, tc.want)
			}
		})
	}
}

func intPtr(value int) *int { return &value }

func TestQueuedJobsReported(t *testing.T) {
	checker := &fakeChecker{delay: 250 * time.Millisecond}
	store, err := OpenStore(filepath.Join(t.TempDir(), "queue.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	manager, err := NewManager(store, ManagerOptions{
		AgentID: "queue-test", DefaultConcurrency: 5, MaxConcurrency: 10,
		MaxActiveJobs: 1, MaxNodesPerJob: 10, Checker: checker,
	})
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	t.Cleanup(manager.Close)

	first, err := manager.Submit(JobRequest{Nodes: []string{"socks5://127.0.0.1:1#a"}, Mode: "proxy"})
	if err != nil {
		t.Fatalf("submit first: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		snapshot, _ := manager.GetJob(first.ID)
		if snapshot.Status == StatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first job did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	second, err := manager.Submit(JobRequest{Nodes: []string{"socks5://127.0.0.1:2#b"}, Mode: "proxy"})
	if err != nil {
		t.Fatalf("submit second: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	running, queued, err := manager.Stats()
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if running != 1 || queued != 1 {
		t.Fatalf("running=%d queued=%d, want 1/1", running, queued)
	}
	waitTerminal(t, manager, first.ID, 5*time.Second)
	waitTerminal(t, manager, second.ID, 5*time.Second)
	running, queued, _ = manager.Stats()
	if running != 0 || queued != 0 {
		t.Fatalf("after completion running=%d queued=%d", running, queued)
	}
}
