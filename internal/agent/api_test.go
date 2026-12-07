package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestAPI(t *testing.T) (*httptest.Server, *Manager, string) {
	t.Helper()
	checker := &fakeChecker{delay: 10 * time.Millisecond}
	manager, _ := newTestManager(t, checker)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := NewServer(manager, "test-token", "test", logger)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	return httpServer, manager, "test-token"
}

func doJSON(t *testing.T, method, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer response.Body.Close()
	payload, _ := io.ReadAll(response.Body)
	return response, payload
}

func TestAPIAuthAndHealth(t *testing.T) {
	httpServer, _, token := newTestAPI(t)

	response, payload := doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/health", "", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", response.StatusCode)
	}
	if !strings.Contains(string(payload), `"ok"`) {
		t.Fatalf("health payload = %s", payload)
	}

	response, _ = doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/info", "", nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("info without token = %d", response.StatusCode)
	}
	response, _ = doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/info", "wrong", nil)
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("info wrong token = %d", response.StatusCode)
	}
	response, payload = doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/info", token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("info status = %d", response.StatusCode)
	}
	if !strings.Contains(string(payload), `"agent_id":"test-agent"`) || !strings.Contains(string(payload), `"running":0`) {
		t.Fatalf("info payload = %s", payload)
	}
}

func TestAPICreateAndQueryJob(t *testing.T) {
	httpServer, manager, token := newTestAPI(t)
	response, payload := doJSON(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, map[string]any{
		"nodes": []string{"socks5://127.0.0.1:1080#a", "socks5://127.0.0.1:1081#b"},
		"mode":  "both",
	})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("create status = %d body=%s", response.StatusCode, payload)
	}
	var created Job
	if err := json.Unmarshal(payload, &created); err != nil {
		t.Fatalf("decode job: %v", err)
	}
	if created.ID == "" || created.Status != StatusQueued || created.Total != 2 {
		t.Fatalf("created = %+v", created)
	}
	if location := response.Header.Get("Location"); location != "/api/v1/jobs/"+created.ID {
		t.Fatalf("Location = %q", location)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		response, payload = doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/jobs/"+created.ID, token, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("get status = %d", response.StatusCode)
		}
		var snapshot Job
		_ = json.Unmarshal(payload, &snapshot)
		if snapshot.Status == StatusCompleted {
			if snapshot.Completed != 2 || len(snapshot.Results) != 2 {
				t.Fatalf("completed snapshot = %+v", snapshot)
			}
			if snapshot.Results[0].TCP == nil || snapshot.Results[0].Proxy == nil {
				t.Fatalf("both details missing: %+v", snapshot.Results[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job not completed: %s", payload)
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = manager
}

func TestAPIValidationAndNotFound(t *testing.T) {
	httpServer, _, token := newTestAPI(t)
	cases := []struct {
		name string
		body map[string]any
		code string
	}{
		{"empty", map[string]any{"nodes": []string{}}, "empty_nodes"},
		{"mode", map[string]any{"nodes": []string{"socks5://127.0.0.1:1"}, "mode": "udp"}, "invalid_mode"},
		{"concurrency zero", map[string]any{"nodes": []string{"socks5://127.0.0.1:1"}, "concurrency": 0}, "invalid_concurrency"},
		{"unknown field", map[string]any{"nodes": []string{"socks5://127.0.0.1:1"}, "foo": 1}, "invalid_json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response, payload := doJSON(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, tc.body)
			if response.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", response.StatusCode, payload)
			}
			if !strings.Contains(string(payload), `"code":"`+tc.code+`"`) {
				t.Fatalf("payload = %s, want code %s", payload, tc.code)
			}
		})
	}
	response, _ := doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/jobs/job_missing", token, nil)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("missing job status = %d", response.StatusCode)
	}
}

func TestAPIResultRedactsCredentials(t *testing.T) {
	httpServer, _, token := newTestAPI(t)
	response, payload := doJSON(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, map[string]any{
		"nodes": []string{"socks5://alice:supersecret@127.0.0.1:1080#cred", "not-a-link"},
		"mode":  "tcp",
	})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("create = %d %s", response.StatusCode, payload)
	}
	var created Job
	_ = json.Unmarshal(payload, &created)
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, payload = doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/jobs/"+created.ID, token, nil)
		var snapshot Job
		_ = json.Unmarshal(payload, &snapshot)
		if snapshot.Status == StatusCompleted {
			text := string(payload)
			if strings.Contains(text, "supersecret") || strings.Contains(text, "alice") {
				t.Fatalf("response leaks credential: %s", text)
			}
			if !strings.Contains(text, "***@127.0.0.1:1080") {
				t.Fatalf("expected redacted input: %s", text)
			}
			if !strings.Contains(text, "invalid_link") {
				t.Fatalf("expected invalid link result: %s", text)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job not completed: %s", payload)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStoreReconcileInterrupted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	job := &Job{
		ID: "job_restart", AgentID: "a", Mode: ModeTCP, Concurrency: 1,
		Total: 3, Status: StatusRunning, CreatedAt: time.Now().UTC(), Results: []Result{},
	}
	_ = store.CreateJob(job)
	_ = store.AppendResult(job.ID, 1, Result{Index: 1, OK: true, FinishedAt: time.Now().UTC()})
	_ = store.Close()

	store, err = OpenStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()
	count, err := store.ReconcileInterrupted(time.Now().UTC())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if count != 1 {
		t.Fatalf("reconciled = %d", count)
	}
	snapshot, err := store.GetJob(job.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if snapshot.Status != StatusInterrupted || snapshot.Completed != 3 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	for _, result := range snapshot.Results {
		if result.Index == 1 && !result.OK {
			t.Fatalf("completed result was overwritten")
		}
		if result.Index != 1 && result.ErrorCode != CodeInterrupted {
			t.Fatalf("missing result not marked interrupted: %+v", result)
		}
	}
}

func doJSONWithHeaders(t *testing.T, method, url, token string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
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

func TestAPIIdempotencyKey(t *testing.T) {
	httpServer, _, token := newTestAPI(t)
	body := map[string]any{
		"nodes": []string{"socks5://127.0.0.1:1080#a"},
		"mode":  "tcp",
	}
	response, payload := doJSONWithHeaders(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, body, map[string]string{"Idempotency-Key": "check-1"})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("first status = %d body=%s", response.StatusCode, payload)
	}
	var first Job
	_ = json.Unmarshal(payload, &first)

	response, payload = doJSONWithHeaders(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, body, map[string]string{"Idempotency-Key": "check-1"})
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("repeat status = %d body=%s", response.StatusCode, payload)
	}
	var second Job
	_ = json.Unmarshal(payload, &second)
	if first.ID != second.ID {
		t.Fatalf("idempotent job id changed: %s != %s", first.ID, second.ID)
	}

	changed := map[string]any{
		"nodes": []string{"socks5://127.0.0.1:1080#a"},
		"mode":  "proxy",
	}
	response, payload = doJSONWithHeaders(t, http.MethodPost, httpServer.URL+"/api/v1/jobs", token, changed, map[string]string{"Idempotency-Key": "check-1"})
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("changed body status = %d body=%s", response.StatusCode, payload)
	}
	if !strings.Contains(string(payload), "idempotency_conflict") {
		t.Fatalf("changed body payload = %s", payload)
	}
}

func TestInfoIncludesCapabilities(t *testing.T) {
	httpServer, _, token := newTestAPI(t)
	_, payload := doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/info", token, nil)
	text := string(payload)
	for _, want := range []string{`"capabilities"`, `"sing_box_version":"1.14.4"`, `"dial_guard":true`, `"anytls"`, `"hysteria2"`, `"tuic"`, `"tcp_applicable":false`} {
		if !strings.Contains(text, want) {
			t.Fatalf("info missing %s: %s", want, text)
		}
	}
}

type noGuardChecker struct{ *fakeChecker }

func (n noGuardChecker) DialGuard() bool { return false }

func TestInfoDialGuardReflectsRuntimeConfig(t *testing.T) {
	manager, _ := newTestManager(t, noGuardChecker{&fakeChecker{delay: 10 * time.Millisecond}})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := NewServer(manager, "test-token", "test", logger)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	httpServer := httptest.NewServer(server.Handler())
	t.Cleanup(httpServer.Close)
	_, payload := doJSON(t, http.MethodGet, httpServer.URL+"/api/v1/info", "test-token", nil)
	if !strings.Contains(string(payload), `"dial_guard":false`) {
		t.Fatalf("/info must reflect effective dial_guard=false: %s", payload)
	}
}
