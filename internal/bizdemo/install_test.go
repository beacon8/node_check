package bizdemo_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nodecheck/internal/bizdemo"
)

func TestVerifyErrorClassification(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		delay      time.Duration
		wantCode   string
		wantInText string
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"error":"访问凭据无效"}`, wantCode: bizdemo.VerifyUnauthorized},
		{name: "not_found", status: http.StatusNotFound, body: `404 page not found`, wantCode: bizdemo.VerifyEndpointNotFound},
		{name: "server_error", status: http.StatusBadGateway, body: `bad gateway`, wantCode: bizdemo.VerifyAgentError},
		{name: "agent_id_mismatch", status: http.StatusOK, body: `{"agent_id":"another-id","version":"0.2.0"}`, wantCode: bizdemo.VerifyAgentIDMismatch, wantInText: "another-id"},
		{name: "invalid_json", status: http.StatusOK, body: `not-json`, wantCode: bizdemo.VerifyInvalidResponse},
		{name: "empty_agent_id", status: http.StatusOK, body: `{"version":"0.2.0"}`, wantCode: bizdemo.VerifyInvalidResponse},
		{name: "timeout", status: http.StatusOK, body: `{"agent_id":"hk-9","version":"0.2.0"}`, delay: 300 * time.Millisecond, wantCode: bizdemo.VerifyTimeout},
	}
	client := bizdemo.NewAgentClient()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.delay > 0 {
					time.Sleep(tc.delay)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			agent := &bizdemo.Agent{AgentKey: "hk-9", APIURL: server.URL, Token: "x"}
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			_, err := client.Info(ctx, agent)
			if err == nil {
				t.Fatal("expected error")
			}
			var remoteErr *bizdemo.RemoteError
			if !errors.As(err, &remoteErr) {
				t.Fatalf("expected RemoteError, got %T: %v", err, err)
			}
			if remoteErr.Code != tc.wantCode {
				t.Fatalf("code = %q, want %q (%v)", remoteErr.Code, tc.wantCode, err)
			}
			if remoteErr.Hint == "" {
				t.Fatalf("missing hint for %s", remoteErr.Code)
			}
			if tc.wantInText != "" && !strings.Contains(err.Error(), tc.wantInText) {
				t.Fatalf("error %q missing %q", err, tc.wantInText)
			}
		})
	}

	// 连接被拒绝要能归为 unreachable，而不是笼统的 HTTP 错误。
	agent := &bizdemo.Agent{AgentKey: "dead", APIURL: "http://127.0.0.1:1", Token: "x"}
	_, err := client.Info(context.Background(), agent)
	var remoteErr *bizdemo.RemoteError
	if !errors.As(err, &remoteErr) || remoteErr.Code != bizdemo.VerifyUnreachable {
		t.Fatalf("unreachable = %v", err)
	}
}

func TestCreateAgentVerifyFailureDisablesUntilManualEnable(t *testing.T) {
	f := setup(t)
	badAgent := startAgent(t, "hk-bad", f.testURL)

	response, payload := bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents", "admin", map[string]any{
		"agent_id": "hk-bad", "display_name": "香港待装", "region": "香港",
		"api_url": badAgent.server.URL, "token": "definitely-wrong-token", "enabled": true,
	})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", response.StatusCode, payload)
	}
	var view bizdemo.AgentView
	_ = json.Unmarshal(payload, &view)
	if view.Enabled {
		t.Fatalf("verification failed but agent is enabled: %+v", view)
	}
	if view.Verification == nil || view.Verification.OK || view.Verification.Code != bizdemo.VerifyUnauthorized {
		t.Fatalf("verification = %+v", view.Verification)
	}
	if !strings.Contains(view.Verification.Hint, "停用") || !strings.Contains(view.Verification.Hint, "测试连接") {
		t.Fatalf("missing manual-enable guidance: %q", view.Verification.Hint)
	}

	// 未验证通过的 Agent 不能被普通用户选中建单。
	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/jobs", "u_alice", map[string]any{
		"agent_id": view.ID, "nodes": []string{f.socksLink()}, "mode": "tcp",
	})
	if response.StatusCode != http.StatusConflict || !bytes.Contains(payload, []byte("agent_disabled")) {
		t.Fatalf("submit before enable = %d %s", response.StatusCode, payload)
	}

	// 修正 Token 后测试连接成功，但仍保持停用，由管理员手动启用。
	response, payload = bizRequest(t, f, http.MethodPut, "/api/v1/admin/agents/"+view.ID, "admin", map[string]any{
		"token": badAgent.token,
	})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("update token = %d %s", response.StatusCode, payload)
	}
	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+view.ID+"/test", "admin", nil)
	if response.StatusCode != http.StatusOK || !bytes.Contains(payload, []byte(`"ok":true`)) {
		t.Fatalf("test = %d %s", response.StatusCode, payload)
	}
	var testResult struct {
		OK           bool                  `json:"ok"`
		Verification *bizdemo.Verification `json:"verification"`
		Agent        bizdemo.AgentView     `json:"agent"`
	}
	_ = json.Unmarshal(payload, &testResult)
	if !testResult.OK || testResult.Verification == nil || !testResult.Verification.OK {
		t.Fatalf("test result = %s", payload)
	}
	if testResult.Agent.Enabled {
		t.Fatalf("test should not auto-enable: %s", payload)
	}

	response, payload = bizRequest(t, f, http.MethodPost, "/api/v1/admin/agents/"+view.ID+"/enabled", "admin", map[string]any{"enabled": true})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("enable = %d %s", response.StatusCode, payload)
	}
	job := f.submit(t, "u_alice", view.ID, []string{f.socksLink()}, "tcp", nil)
	done := f.waitJob(t, "u_alice", job.ID, 5*time.Second)
	if done.Status != "completed" || len(done.Results) != 1 || !done.Results[0].OK {
		t.Fatalf("first job after manual enable = %+v", done)
	}
}

func TestInstallCommandAndPublicDownloads(t *testing.T) {
	f := setup(t)
	releaseDir := t.TempDir()
	versionDir := filepath.Join(releaseDir, "v0.2.0")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/usr/bin/env bash\necho test\n")
	if err := os.WriteFile(filepath.Join(versionDir, "install.sh"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "SHA256SUMS"), []byte("hash  nodecheck-agent-linux-amd64.tar.gz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.bizServer.SetInstaller(releaseDir, "", "0.0.0.0:8787", "0.2.0")

	response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/admin/agents/"+f.hk2ID+"/install", "admin", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("install = %d %s", response.StatusCode, payload)
	}
	if bytes.Contains(payload, []byte(f.hk2.token)) || bytes.Contains(payload, []byte("AGENT_TOKEN")) {
		t.Fatalf("install response leaks token: %s", payload)
	}
	var install bizdemo.InstallCommand
	if err := json.Unmarshal(payload, &install); err != nil {
		t.Fatal(err)
	}
	if install.AgentID != "hk-2" || install.Version != "0.2.0" || install.Listen != "0.0.0.0:8787" {
		t.Fatalf("install = %+v", install)
	}
	if !strings.Contains(install.Command, "install.sh") || !strings.Contains(install.Command, "--agent-id 'hk-2'") {
		t.Fatalf("command = %s", install.Command)
	}
	if !strings.Contains(install.Command, "--base-url 'http://") {
		t.Fatalf("command missing base url: %s", install.Command)
	}
	if !strings.Contains(install.TokenNote, "隐藏") {
		t.Fatalf("token note = %s", install.TokenNote)
	}

	// 下载地址公开，目标机安装时无需业务登录。
	resp, err := http.Get(f.biz.URL + "/downloads/v0.2.0/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := ioReadAll(resp)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("echo test")) {
		t.Fatalf("download = %d %s", resp.StatusCode, body)
	}

	// 不存在的文件、目录索引和路径穿越都不能返回文件内容。
	for _, path := range []string{
		"/downloads/v0.2.0/",
		"/downloads/v0.2.0/missing",
		"/downloads/%2e%2e/biz.db",
		"/downloads/v0.2.0/%2e%2e/%2e%2e/etc/passwd",
	} {
		resp, err := http.Get(f.biz.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = ioReadAll(resp)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("path %s should not be served", path)
		}
	}

	// 非管理员不能拿到安装命令。
	response, payload = bizRequest(t, f, http.MethodGet, "/api/v1/admin/agents/"+f.hk2ID+"/install", "u_alice", nil)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin install = %d %s", response.StatusCode, payload)
	}

	// 无发行目录且未配置 base URL 时给出可行动错误，而不是空命令。
	f.bizServer.SetInstaller("", "", "127.0.0.1:8787", "0.2.0")
	response, payload = bizRequest(t, f, http.MethodGet, "/api/v1/admin/agents/"+f.hk2ID+"/install", "admin", nil)
	if response.StatusCode != http.StatusConflict || !bytes.Contains(payload, []byte("installer_unavailable")) {
		t.Fatalf("unconfigured installer = %d %s", response.StatusCode, payload)
	}
}

func ioReadAll(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(resp.Body)
	return buf.Bytes(), err
}

func TestCreateAgentVerifiedStaysEnabled(t *testing.T) {
	f := setup(t)
	response, payload := bizRequest(t, f, http.MethodGet, "/api/v1/admin/agents", "admin", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("list = %d %s", response.StatusCode, payload)
	}
	var list struct {
		Items []bizdemo.AgentView `json:"items"`
	}
	_ = json.Unmarshal(payload, &list)
	for _, agent := range list.Items {
		if agent.AgentID != "hk-2" {
			continue
		}
		if !agent.Enabled || agent.Verification == nil || !agent.Verification.OK {
			t.Fatalf("hk-2 should be enabled and verified: %+v", agent)
		}
		if agent.Verification.AgentVersion != "test" {
			t.Fatalf("agent version = %q", agent.Verification.AgentVersion)
		}
		return
	}
	t.Fatalf("hk-2 not found: %s", payload)
}
