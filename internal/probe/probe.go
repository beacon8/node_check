package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"time"

	"nodecheck/internal/link"
	"nodecheck/internal/netguard"
)

// 分层错误码，业务前端据此区分失败原因。
const (
	CodeOK            = ""
	CodeTCPFailed     = "tcp_failed"
	CodeProxyFailed   = "proxy_failed"
	CodeTimeout       = "timeout"
	CodeBlockedTarget = "blocked_target"
)

// 延迟采样：每个节点做多次，取最低值，降低首次 DNS、线路抖动的干扰。
const DefaultSamples = 3

// CheckResult 是单项检测结果。
type CheckResult struct {
	OK               bool   `json:"ok"`
	LatencyMS        int64  `json:"latency_ms"`
	ColdLatencyMS    int64  `json:"cold_latency_ms,omitempty"`
	ReusedConnection bool   `json:"reused_connection,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
	Error            string `json:"error,omitempty"`
}

type Options struct {
	TestURL             string
	TCPTimeout          time.Duration
	ProxyTimeout        time.Duration
	DNSServer           string
	Samples             int
	AllowPrivateTargets bool
}

// Checker 的计时口径：
//   - TCP：先通过配置的 DNS 解析入口（带缓存），再对入口 IP 做多次三次握手，取最低耗时。
//   - Proxy：先预热一次连接，再在同一连接上做多次请求，取最低热连接耗时；
//     cold_latency_ms 是首次完整请求耗时。sing-box 初始化不计入。
//
// 代理成功条件：预热请求和至少一次计时请求都收到 HTTP 200-399。
type Checker struct {
	TestURL             string
	TCPTimeout          time.Duration
	ProxyTimeout        time.Duration
	DNSServer           string
	Samples             int
	AllowPrivateTargets bool

	resolver *entryResolver
}

func New(testURL string, tcpTimeout, proxyTimeout time.Duration) (*Checker, error) {
	return NewWithOptions(Options{
		TestURL:      testURL,
		TCPTimeout:   tcpTimeout,
		ProxyTimeout: proxyTimeout,
	})
}

func NewWithOptions(options Options) (*Checker, error) {
	if options.TestURL == "" {
		options.TestURL = DefaultTestURL
	}
	if err := validateTestURL(options.TestURL); err != nil {
		return nil, err
	}
	if options.TCPTimeout <= 0 {
		options.TCPTimeout = DefaultTCPTimeout
	}
	if options.ProxyTimeout <= 0 {
		options.ProxyTimeout = DefaultProxyTimeout
	}
	if options.DNSServer == "" {
		options.DNSServer = DefaultDNSServer
	}
	if options.Samples <= 0 {
		options.Samples = DefaultSamples
	}
	if options.Samples > 10 {
		return nil, fmt.Errorf("采样次数不能大于 10")
	}
	resolver, err := newEntryResolver(options.DNSServer)
	if err != nil {
		return nil, err
	}
	return &Checker{
		TestURL:             options.TestURL,
		TCPTimeout:          options.TCPTimeout,
		ProxyTimeout:        options.ProxyTimeout,
		DNSServer:           options.DNSServer,
		Samples:             options.Samples,
		AllowPrivateTargets: options.AllowPrivateTargets,
		resolver:            resolver,
	}, nil
}

func (c *Checker) CheckURL() string   { return c.TestURL }
func (c *Checker) DNSAddress() string { return c.DNSServer }
func (c *Checker) SampleCount() int   { return c.Samples }
func (c *Checker) DialGuard() bool    { return !c.AllowPrivateTargets }

func validateTestURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("测试网址必须是合法的 http(s) URL")
	}
	return nil
}

func failedResult(start time.Time, code string, err error, node *link.Node) CheckResult {
	message := ""
	if err != nil {
		message = node.Sanitize(err.Error())
	}
	return CheckResult{
		OK:        false,
		LatencyMS: time.Since(start).Milliseconds(),
		ErrorCode: code,
		Error:     message,
	}
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// entryAddress 通过配置的 DNS 解析入口域名并缓存，返回可直接拨号的 IP:port。
func (c *Checker) entryAddress(ctx context.Context, node *link.Node) (string, error) {
	ip, err := c.resolveEntry(ctx, node)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(ip, strconv.Itoa(int(node.Port))), nil
}

// resolveEntry 先校验字面量地址，再解析域名并校验解析结果。
// 解析后直接使用该 IP 拨号，因此 DNS 在解析后被改写也无法触发 rebinding。
func (c *Checker) resolveEntry(ctx context.Context, node *link.Node) (string, error) {
	if err := netguard.CheckHost(node.Server, c.AllowPrivateTargets); err != nil {
		return "", err
	}
	ip, err := c.resolver.resolve(ctx, node.Server)
	if err != nil {
		return "", fmt.Errorf("解析入口域名失败: %w", err)
	}
	if err = netguard.CheckIPString(ip, c.AllowPrivateTargets); err != nil {
		return "", err
	}
	return ip, nil
}

// TCP 从本 Agent 向节点入口发起多次 TCP 连接，返回最低握手耗时。
func (c *Checker) TCP(ctx context.Context, node *link.Node) CheckResult {
	timeout := c.TCPTimeout
	if timeout <= 0 {
		timeout = DefaultTCPTimeout
	}
	startedAt := time.Now()
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	address, err := c.entryAddress(dialCtx, node)
	if err != nil {
		code := CodeTCPFailed
		if isTimeout(err) || dialCtx.Err() == context.DeadlineExceeded {
			code = CodeTimeout
		} else if errors.Is(err, netguard.ErrBlockedTarget) {
			code = CodeBlockedTarget
		}
		return failedResult(startedAt, code, err, node)
	}

	dialer := &net.Dialer{}
	best := int64(-1)
	var lastErr error
	attempts := c.Samples
	if attempts <= 0 {
		attempts = DefaultSamples
	}
	for i := 0; i < attempts; i++ {
		start := time.Now()
		conn, dialErr := dialer.DialContext(dialCtx, "tcp", address)
		elapsed := time.Since(start).Milliseconds()
		if dialErr != nil {
			lastErr = dialErr
			if dialCtx.Err() != nil {
				break
			}
			continue
		}
		_ = conn.Close()
		if best < 0 || elapsed < best {
			best = elapsed
		}
	}
	if best >= 0 {
		return CheckResult{OK: true, LatencyMS: best}
	}
	c.resolver.invalidate(node.Server)
	code := CodeTCPFailed
	if isTimeout(lastErr) || dialCtx.Err() == context.DeadlineExceeded {
		code = CodeTimeout
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("TCP 握手失败")
	}
	return failedResult(startedAt, code, lastErr, node)
}
