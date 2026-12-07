package bizdemo

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Agent 连接验证失败分类。前端按 code 展示不同原因和引导。
const (
	VerifyUnreachable      = "unreachable"
	VerifyTimeout          = "timeout"
	VerifyDNSFailure       = "dns_failure"
	VerifyTLSError         = "tls_error"
	VerifyUnauthorized     = "unauthorized"
	VerifyEndpointNotFound = "endpoint_not_found"
	VerifyAgentError       = "agent_error"
	VerifyHTTPError        = "http_error"
	VerifyInvalidResponse  = "invalid_response"
	VerifyAgentIDMismatch  = "agent_id_mismatch"
)

// RemoteError 是业务后端调用 Agent 或校验 Agent 身份失败时的结构化错误。
// Code 用于前端区分原因，Hint 给出可执行的排查/引导文案。
type RemoteError struct {
	Code       string
	StatusCode int
	Message    string
	Hint       string
	Expected   string
	Actual     string
}

func (e *RemoteError) Error() string {
	return e.Message
}

func verifyHint(code string) string {
	switch code {
	case VerifyUnreachable:
		return "无法建立 TCP 连接。请确认目标机已执行安装命令并启动 nodecheck-agent，且 API 地址、端口、防火墙/安全组允许业务后端访问。"
	case VerifyTimeout:
		return "连接超时。请检查网络、安全组、反向代理超时，以及 Agent 是否卡在启动阶段（journalctl -u nodecheck-agent -n 100）。"
	case VerifyDNSFailure:
		return "API 地址域名解析失败。请检查域名拼写、DNS 与内网解析设置。"
	case VerifyTLSError:
		return "TLS 校验失败。请检查证书域名、有效期和系统信任链；内网自签证书应由反向代理使用受信证书。"
	case VerifyUnauthorized:
		return "访问凭据不匹配。请确认这里填写的 Token 与目标机 /etc/nodecheck-agent/agent.env 中的 AGENT_TOKEN 完全一致，修改后重新测试。"
	case VerifyEndpointNotFound:
		return "API 地址没有返回 /api/v1/info。请确认地址指向 nodecheck Agent（不是网页或错误页），并确认安装版本包含该接口。"
	case VerifyAgentIDMismatch:
		return "目标 Agent 的 AGENT_ID 与页面填写的不一致。请把 Agent 标识改成目标实际值（如 hk-2），或在目标机使用该标识重装；标识创建后不可修改。"
	case VerifyAgentError:
		return "Agent 返回 5xx。请查看目标机 journalctl -u nodecheck-agent -n 100，确认数据库目录权限和配置正确。"
	case VerifyHTTPError:
		return "Agent 返回了非预期 HTTP 状态。请确认 API 地址指向正确的 Agent，并检查反向代理配置。"
	case VerifyInvalidResponse:
		return "目标返回的不是合法的 nodecheck /api/v1/info 响应。请确认 API 地址、端口和安装版本正确。"
	default:
		return "请检查 Agent 安装、API 地址、Token 和 AGENT_ID。"
	}
}

func newRemoteError(code, message string) *RemoteError {
	return &RemoteError{Code: code, Message: message, Hint: verifyHint(code)}
}

type AgentClient struct {
	HTTP *http.Client
}

func NewAgentClient() *AgentClient {
	return &AgentClient{HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *AgentClient) CreateJob(ctx context.Context, agent *Agent, nodes []string, mode string, concurrency *int) (*RemoteJob, error) {
	return c.CreateJobWithKey(ctx, agent, nodes, mode, concurrency, "")
}

// CreateJobWithKey 对 Agent 建单，并带上可选幂等键。
// 网关在“请求已发出但响应丢失”的场景复用同一个键重试，避免重复检测。
func (c *AgentClient) CreateJobWithKey(ctx context.Context, agent *Agent, nodes []string, mode string, concurrency *int, idempotencyKey string) (*RemoteJob, error) {
	body := map[string]any{"nodes": nodes}
	if mode != "" {
		body["mode"] = mode
	}
	if concurrency != nil {
		body["concurrency"] = *concurrency
	}
	var job RemoteJob
	if err := c.doWithHeaders(ctx, agent, http.MethodPost, "/api/v1/jobs", body, &job, map[string]string{
		"Idempotency-Key": idempotencyKey,
	}); err != nil {
		return nil, err
	}
	if job.JobID == "" {
		return nil, newRemoteError(VerifyInvalidResponse, "Agent 返回的 job_id 为空")
	}
	return &job, nil
}

func (c *AgentClient) GetJob(ctx context.Context, agent *Agent, agentJobID string) (*RemoteJob, error) {
	var job RemoteJob
	if err := c.do(ctx, agent, http.MethodGet, "/api/v1/jobs/"+agentJobID, nil, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

// Info 校验 /api/v1/info 并核对 AGENT_ID；失败时返回带 code/hint 的 RemoteError。
func (c *AgentClient) Info(ctx context.Context, agent *Agent) (*RemoteInfo, error) {
	var info RemoteInfo
	if err := c.do(ctx, agent, http.MethodGet, "/api/v1/info", nil, &info); err != nil {
		return nil, err
	}
	actual := strings.TrimSpace(info.AgentID)
	if actual == "" {
		return nil, newRemoteError(VerifyInvalidResponse, "Agent /info 响应缺少 agent_id")
	}
	if actual != agent.AgentKey {
		return nil, &RemoteError{
			Code:     VerifyAgentIDMismatch,
			Message:  fmt.Sprintf("Agent 标识不匹配：期望 %s，实际 %s", agent.AgentKey, actual),
			Hint:     verifyHint(VerifyAgentIDMismatch),
			Expected: agent.AgentKey,
			Actual:   actual,
		}
	}
	return &info, nil
}

func (c *AgentClient) do(ctx context.Context, agent *Agent, method, path string, requestBody any, responseBody any) error {
	return c.doWithHeaders(ctx, agent, method, path, requestBody, responseBody, nil)
}

func (c *AgentClient) doWithHeaders(ctx context.Context, agent *Agent, method, path string, requestBody any, responseBody any, headers map[string]string) error {
	var reader io.Reader
	if requestBody != nil {
		encoded, err := json.Marshal(requestBody)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	url := strings.TrimRight(agent.APIURL, "/") + path
	request, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return newRemoteError(VerifyHTTPError, "Agent 地址无效")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+agent.Token)
	for key, value := range headers {
		if strings.TrimSpace(value) != "" {
			request.Header.Set(key, value)
		}
	}
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return transportError(ctx, err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return newRemoteError(VerifyInvalidResponse, "读取 Agent 响应失败")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		message := ""
		var errorBody struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(payload, &errorBody) == nil {
			message = errorBody.Error
		}
		if message == "" {
			message = strings.TrimSpace(string(payload))
		}
		code := VerifyHTTPError
		switch {
		case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
			code = VerifyUnauthorized
		case response.StatusCode == http.StatusNotFound:
			code = VerifyEndpointNotFound
		case response.StatusCode >= 500:
			code = VerifyAgentError
		}
		return &RemoteError{
			Code:       code,
			StatusCode: response.StatusCode,
			Message:    fmt.Sprintf("Agent 返回 HTTP %d：%s", response.StatusCode, truncate(message, 240)),
			Hint:       verifyHint(code),
		}
	}
	if responseBody == nil {
		return nil
	}
	if err = json.Unmarshal(payload, responseBody); err != nil {
		return newRemoteError(VerifyInvalidResponse, "Agent 响应格式错误")
	}
	return nil
}

func transportError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return newRemoteError(VerifyTimeout, "请求 Agent 超时")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newRemoteError(VerifyTimeout, "请求 Agent 超时")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return newRemoteError(VerifyDNSFailure, "无法解析 Agent 地址："+truncate(dnsErr.Error(), 180))
	}
	var certErr *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var invalidCert x509.CertificateInvalidError
	if errors.As(err, &certErr) || errors.As(err, &unknownAuthority) || errors.As(err, &hostnameErr) || errors.As(err, &invalidCert) {
		return newRemoteError(VerifyTLSError, "TLS 校验失败："+truncate(err.Error(), 200))
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		msg := strings.ToLower(urlErr.Err.Error())
		switch {
		case strings.Contains(msg, "certificate"), strings.Contains(msg, "x509"):
			return newRemoteError(VerifyTLSError, "TLS 校验失败："+truncate(err.Error(), 200))
		case strings.Contains(msg, "no such host"):
			return newRemoteError(VerifyDNSFailure, "无法解析 Agent 地址："+truncate(err.Error(), 200))
		}
	}
	return newRemoteError(VerifyUnreachable, "无法连接 Agent："+truncate(err.Error(), 200))
}

func truncate(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}
