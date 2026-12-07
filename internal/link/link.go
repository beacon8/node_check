package link

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/sagernet/sing-box/option"
)

// 支持的协议标识。协议名会出现在结果、能力矩阵和错误码中。
const (
	ProtocolVLESS       = "vless"
	ProtocolVMess       = "vmess"
	ProtocolSOCKS5      = "socks5"
	ProtocolShadowsocks = "shadowsocks"
	ProtocolHTTP        = "http"
	ProtocolHTTPS       = "https"
	ProtocolTrojan      = "trojan"
	ProtocolAnyTLS      = "anytls"
	ProtocolHysteria2   = "hysteria2"
	ProtocolTUIC        = "tuic"
)

// Node 是解析成功后的节点。Outbound 直接交给 sing-box 使用。
// 原始链接只保留在 Raw 中，禁止序列化到 API 响应或日志。
type Node struct {
	Index     int             `json:"index"`
	Protocol  string          `json:"protocol"`
	Transport string          `json:"transport,omitempty"`
	Security  string          `json:"security,omitempty"`
	Name      string          `json:"name,omitempty"`
	Server    string          `json:"server"`
	Port      uint16          `json:"port"`
	Redacted  string          `json:"input"`
	UDPOnly   bool            `json:"udp_only,omitempty"`
	Outbound  option.Outbound `json:"-"`
	Raw       string          `json:"-"`
	secrets   []string
}

// Parse 解析一条分享链接。index 为原始输入序号（从 1 开始）。
// 返回的 *ParseError 已脱敏，可直接给前端展示。
func Parse(index int, raw string) (*Node, *ParseError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errInvalid("链接为空")
	}
	if len(trimmed) > 8192 {
		return nil, errInvalid("链接过长")
	}
	if !strings.Contains(trimmed, "://") {
		return nil, errInvalid("缺少协议前缀，请提交完整分享链接（如 vless://、vmess://、socks5://），不接受裸 IP:端口")
	}
	scheme := strings.ToLower(trimmed[:strings.Index(trimmed, "://")])
	if scheme == "" {
		return nil, errInvalid("缺少协议前缀")
	}
	switch scheme {
	case ProtocolVLESS:
		return parseVLESS(index, trimmed)
	case ProtocolVMess:
		return parseVMess(index, trimmed)
	case ProtocolSOCKS5, "socks":
		return parseSOCKS5(index, trimmed)
	case ProtocolShadowsocks, "ss":
		return parseShadowsocks(index, trimmed)
	case ProtocolHTTP:
		return parseHTTP(index, trimmed, false)
	case ProtocolHTTPS:
		return parseHTTP(index, trimmed, true)
	case ProtocolTrojan:
		return parseTrojan(index, trimmed)
	case ProtocolAnyTLS:
		return parseAnyTLS(index, trimmed)
	case ProtocolHysteria2, "hy2":
		return parseHysteria2(index, trimmed)
	case ProtocolTUIC:
		return parseTUIC(index, trimmed)
	default:
		e := errUnsupported("暂不支持该协议：%s", scheme)
		e.Protocol = scheme
		return nil, e
	}
}

// parseServerPort 校验 host/port 组合。host 允许域名或 IP（含 IPv6）。
func parseServerPort(host, portText string) (string, uint16, *ParseError) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", 0, errInvalid("缺少服务器地址")
	}
	if strings.ContainsAny(host, " \t\r\n/") {
		return "", 0, errInvalid("服务器地址格式无效")
	}
	if len(host) > 253 {
		return "", 0, errInvalid("服务器地址过长")
	}
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return "", 0, errInvalid("服务器地址格式无效")
	}
	if portText == "" {
		return "", 0, errInvalid("缺少端口")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, errInvalid("端口无效，应为 1-65535")
	}
	return host, uint16(port), nil
}

// parseURL 统一处理 url.Parse，错误信息不回显原始链接。
func parseURL(raw string) (*url.URL, *ParseError) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errInvalid("分享链接格式无法解析")
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, errInvalid("分享链接缺少协议或服务器地址")
	}
	return u, nil
}

func queryBool(q url.Values, keys ...string) bool {
	for _, key := range keys {
		switch strings.ToLower(strings.TrimSpace(q.Get(key))) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

func queryALPN(q url.Values) []string {
	raw := strings.TrimSpace(q.Get("alpn"))
	if raw == "" {
		return nil
	}
	var alpn []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			alpn = append(alpn, part)
		}
	}
	return alpn
}

// sanitizeName 去掉控制字符并限制长度；若包含凭据片段则丢弃，避免回显敏感信息。
func sanitizeName(name string, secrets ...string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.Trim(name, "#")
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	for _, secret := range secrets {
		if len(secret) >= 4 && strings.Contains(strings.ToLower(name), strings.ToLower(secret)) {
			return ""
		}
	}
	return name
}

// buildRedacted 生成可安全返回给业务系统的入口标识，不含 userinfo、路径和查询参数。
func buildRedacted(protocol, host string, port uint16, hasCredential bool) string {
	addr := net.JoinHostPort(host, strconv.Itoa(int(port)))
	if hasCredential {
		return fmt.Sprintf("%s://***@%s", protocol, addr)
	}
	return fmt.Sprintf("%s://%s", protocol, addr)
}
