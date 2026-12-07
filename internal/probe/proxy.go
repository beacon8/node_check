package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"

	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"

	"nodecheck/internal/link"
	"nodecheck/internal/netguard"
)

const (
	DefaultTestURL      = "http://cp.cloudflare.com/generate_204"
	DefaultTCPTimeout   = 5 * time.Second
	DefaultProxyTimeout = 15 * time.Second
)

// Proxy 使用链接解析出的完整配置建立真实代理连接，再经节点访问测试网址。
// 返回的 latency_ms 为同连接复用请求耗时，更接近 V2RayN/Clash 等客户端的热连接延迟；
// cold_latency_ms 保留冷启动完整耗时，避免掩盖首次握手和目标连接的成本。
func (c *Checker) Proxy(ctx context.Context, node *link.Node) CheckResult {
	startedAt := time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.ProxyTimeout)
	defer cancel()

	entryIP, resolveErr := c.resolveEntry(ctx, node)
	if resolveErr != nil {
		code := CodeProxyFailed
		if isTimeout(resolveErr) || ctx.Err() == context.DeadlineExceeded {
			code = CodeTimeout
		} else if errors.Is(resolveErr, netguard.ErrBlockedTarget) {
			code = CodeBlockedTarget
		}
		return failedResult(startedAt, code, resolveErr, node)
	}
	outbound := rewriteOutboundServer(node.Outbound, entryIP, node.Server)
	boxInstance, err := newProxyBox(outbound)
	if err != nil {
		code := CodeProxyFailed
		if isTimeout(err) {
			code = CodeTimeout
		}
		return failedResult(startedAt, code, fmt.Errorf("初始化代理配置失败: %w", err), node)
	}
	defer boxInstance.Close()
	if err = boxInstance.Start(); err != nil {
		code := CodeProxyFailed
		if isTimeout(err) {
			code = CodeTimeout
		}
		return failedResult(startedAt, code, fmt.Errorf("启动代理失败: %w", err), node)
	}
	proxyOutbound, loaded := boxInstance.Outbound().Outbound("proxy")
	if !loaded {
		return failedResult(startedAt, CodeProxyFailed, fmt.Errorf("代理 outbound 未创建"), node)
	}

	transport := &http.Transport{
		// 显式禁用环境代理，避免请求绕过节点。
		Proxy:               nil,
		DialContext:         proxyDialContext(proxyOutbound),
		TLSHandshakeTimeout: c.ProxyTimeout,
		MaxIdleConns:        2,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   c.ProxyTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("重定向次数过多")
			}
			return nil
		},
	}

	doRequest := func() (statusCode int, latency time.Duration, reused bool, err error) {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, c.TestURL, nil)
		if requestErr != nil {
			return 0, 0, false, requestErr
		}
		request.Header.Set("User-Agent", "nodecheck-agent/1")
		request.Header.Set("Cache-Control", "no-cache")
		var reusedConnection bool
		trace := &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				reusedConnection = info.Reused
			},
		}
		request = request.WithContext(httptrace.WithClientTrace(request.Context(), trace))

		start := time.Now()
		response, doErr := client.Do(request)
		latency = time.Since(start)
		if doErr != nil {
			return 0, latency, reusedConnection, doErr
		}
		// 读掉响应体，使连接可以复用；限制大小避免异常响应占用内存。
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		_ = response.Body.Close()
		return response.StatusCode, latency, reusedConnection, nil
	}

	// 预热请求：建立代理连接、Reality/TLS 握手和节点到目标的连接，不计入 latency_ms。
	coldStatus, coldLatency, _, coldErr := doRequest()
	coldMS := coldLatency.Milliseconds()
	if coldErr != nil {
		c.resolver.invalidate(node.Server)
		code := CodeProxyFailed
		if isTimeout(coldErr) || ctx.Err() == context.DeadlineExceeded {
			code = CodeTimeout
		}
		result := failedResult(startedAt, code, coldErr, node)
		result.LatencyMS = coldMS
		return result
	}
	if coldStatus < 200 || coldStatus >= 400 {
		return CheckResult{
			OK:            false,
			LatencyMS:     coldMS,
			ColdLatencyMS: coldMS,
			ErrorCode:     CodeProxyFailed,
			Error:         fmt.Sprintf("测试网址返回 HTTP %d", coldStatus),
		}
	}

	// 计时请求：正常情况下会复用预热请求建立的连接；多次采样取最低热连接延迟。
	attempts := c.Samples
	if attempts <= 0 {
		attempts = DefaultSamples
	}
	bestLatency := int64(-1)
	bestReused := false
	lastLatency := int64(0)
	lastStatus := 0
	var lastErr error
	for i := 0; i < attempts; i++ {
		statusCode, latency, reused, err := doRequest()
		lastLatency = latency.Milliseconds()
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if statusCode < 200 || statusCode >= 400 {
			lastStatus = statusCode
			continue
		}
		elapsed := latency.Milliseconds()
		if bestLatency < 0 || elapsed < bestLatency {
			bestLatency = elapsed
			bestReused = reused
		}
	}
	if bestLatency < 0 {
		c.resolver.invalidate(node.Server)
		if lastErr != nil {
			code := CodeProxyFailed
			if isTimeout(lastErr) || ctx.Err() == context.DeadlineExceeded {
				code = CodeTimeout
			}
			result := failedResult(startedAt, code, lastErr, node)
			result.LatencyMS = lastLatency
			result.ColdLatencyMS = coldMS
			return result
		}
		return CheckResult{
			OK:            false,
			LatencyMS:     lastLatency,
			ColdLatencyMS: coldMS,
			ErrorCode:     CodeProxyFailed,
			Error:         fmt.Sprintf("测试网址返回 HTTP %d", lastStatus),
		}
	}
	return CheckResult{
		OK:               true,
		LatencyMS:        bestLatency,
		ColdLatencyMS:    coldMS,
		ReusedConnection: bestReused,
	}
}

func proxyDialContext(proxyOutbound interface {
	DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error)
}) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(dialCtx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" && network != "tcp6" {
			return nil, fmt.Errorf("unsupported network: %s", network)
		}
		return proxyOutbound.DialContext(dialCtx, "tcp", M.ParseSocksaddr(address))
	}
}

// rewriteOutboundServer 把基准域名替换为已解析 IP，避免 sing-box 再走系统 DNS。
// TLS/Reality 的 ServerName 仍保留原始域名，确保 SNI 和证书校验不受影响。
func rewriteOutboundServer(outbound option.Outbound, ip, originalHost string) option.Outbound {
	switch opts := outbound.Options.(type) {
	case *option.VLESSOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.VMessOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.SOCKSOutboundOptions:
		clone := *opts
		clone.Server = ip
		outbound.Options = &clone
	case *option.ShadowsocksOutboundOptions:
		clone := *opts
		clone.Server = ip
		outbound.Options = &clone
	case *option.HTTPOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.TrojanOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.AnyTLSOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.Hysteria2OutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	case *option.TUICOutboundOptions:
		clone := *opts
		clone.Server = ip
		clone.TLS = ensureTLSServerName(clone.TLS, originalHost)
		outbound.Options = &clone
	}
	return outbound
}

func ensureTLSServerName(tls *option.OutboundTLSOptions, originalHost string) *option.OutboundTLSOptions {
	if tls == nil || tls.ServerName != "" {
		return tls
	}
	clone := *tls
	clone.ServerName = originalHost
	return &clone
}
