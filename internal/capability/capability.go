// Package capability 是 Agent / 网关共享的协议能力矩阵。
//
// 这里只声明代码真实支持、且经过至少一层验证的能力；未端到端验证的写法
// 标为 unverified，UDP-only 协议在 TCP 模式下标为 tcp_not_applicable。
// 第三方 API 的 /capabilities 直接从这里生成，避免文档与实现漂移。
package capability

import "strings"

// sing-box 是当前 go.mod 锁定的版本。能力矩阵与它绑定。
const SingBoxVersion = "1.14.4"

type Status string

const (
	StatusVerified         Status = "verified"
	StatusUnverified       Status = "unverified"
	StatusUnsupported      Status = "unsupported"
	StatusTCPNotApplicable Status = "tcp_not_applicable"
)

// Protocol 描述一个协议的入口能力。
type Protocol struct {
	Name          string   `json:"name"`
	Status        Status   `json:"status"`
	TCPApplicable bool     `json:"tcp_applicable"`
	Transports    []string `json:"transports,omitempty"`
	Security      []string `json:"security,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

// Format 是 /capabilities 中明列的“实测格式”。
type Format struct {
	Protocol      string   `json:"protocol"`
	Variant       string   `json:"variant"`
	Example       string   `json:"example"`
	Transports    []string `json:"transports,omitempty"`
	Security      []string `json:"security,omitempty"`
	Status        Status   `json:"status"`
	TCPApplicable bool     `json:"tcp_applicable"`
	Notes         string   `json:"notes,omitempty"`
}

// AgentSet 由 Agent /api/v1/info 返回，供网关筛选有能力的 Agent。
type AgentSet struct {
	SingBoxVersion string `json:"sing_box_version"`
	// DialGuard 表示该 Agent 具备拨号目标安全校验（拒绝私网/回环/元数据，
	// 并在 DNS 解析后再次校验）。网关只把第三方请求派给 DialGuard=true 的
	// Agent，避免把外部节点链接交给没有防护的旧版本。
	DialGuard bool                `json:"dial_guard"`
	Protocols map[string]Protocol `json:"protocols"`
	Formats   []Format            `json:"formats"`
}

func protocol(name string, status Status, tcp bool, transports, security []string, notes string) Protocol {
	return Protocol{Name: name, Status: status, TCPApplicable: tcp, Transports: transports, Security: security, Notes: notes}
}

// AgentProtocols 返回当前代码可尝试解析并交给 sing-box 的协议集合。
func AgentProtocols() map[string]Protocol {
	return map[string]Protocol{
		"vless": protocol("vless", StatusVerified, true,
			[]string{"tcp", "ws", "grpc", "httpupgrade"}, []string{"none", "tls", "reality"},
			"TCP/WS/WS+TLS/Reality 已端到端验证；gRPC/HTTPUpgrade 仅配置级验证"),
		"vmess": protocol("vmess", StatusVerified, true,
			[]string{"tcp", "ws", "grpc", "httpupgrade"}, []string{"none", "tls", "reality"},
			"旧 Base64 JSON 与新 URI 的 TCP/WS/WS+TLS 已验证；Reality/gRPC/HTTPUpgrade 未端到端验证"),
		"socks5": protocol("socks5", StatusVerified, true,
			[]string{"tcp"}, []string{"none"},
			"支持无认证与用户名密码"),
		"shadowsocks": protocol("shadowsocks", StatusVerified, true,
			[]string{"tcp"}, []string{"none"},
			"支持 SIP002 与常见 AEAD/stream method；插件不解析"),
		"http": protocol("http", StatusVerified, true,
			[]string{"tcp"}, []string{"none"},
			"HTTP CONNECT 代理，可选 Basic 认证"),
		"https": protocol("https", StatusVerified, true,
			[]string{"tcp"}, []string{"tls"},
			"TLS 包裹的 HTTP CONNECT 代理"),
		"trojan": protocol("trojan", StatusVerified, true,
			[]string{"tcp", "ws", "grpc", "httpupgrade"}, []string{"tls", "none"},
			"TLS 直连已验证；WS/gRPC/HTTPUpgrade 仅配置级验证"),
		"anytls": protocol("anytls", StatusVerified, true,
			[]string{"tcp"}, []string{"tls"},
			"sing-box 1.14.4 anytls outbound，本地受控服务验证"),
		"hysteria2": protocol("hysteria2", StatusUnverified, false,
			[]string{"udp"}, []string{"tls"},
			"UDP/QUIC；TCP 检测不适用，代理链路未在 CI 端到端验证"),
		"tuic": protocol("tuic", StatusUnverified, false,
			[]string{"udp"}, []string{"tls"},
			"UDP/QUIC；TCP 检测不适用，代理链路未在 CI 端到端验证"),
	}
}

// Formats 返回 /capabilities 的格式清单。只有实际跑过受控或真实节点的写法
// 才标 verified；配置级支持标 unverified；UDP-only 的 TCP 能力标 tcp_not_applicable。
func Formats() []Format {
	return []Format{
		{
			Protocol: "vless", Variant: "vless-tcp",
			Example:    "vless://<uuid>@<host>:<port>?encryption=none&type=tcp",
			Transports: []string{"tcp"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 sing-box 服务端验证 TCP + 代理真实连接",
		},
		{
			Protocol: "vless", Variant: "vless-ws",
			Example:    "vless://<uuid>@<host>:<port>?encryption=none&type=ws&path=%2Fws&host=<sni>",
			Transports: []string{"ws"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 sing-box 服务端验证 WS",
		},
		{
			Protocol: "vless", Variant: "vless-ws-tls",
			Example:    "vless://<uuid>@<host>:<port>?encryption=none&security=tls&type=ws&sni=<sni>&path=%2Fws",
			Transports: []string{"ws"}, Security: []string{"tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控自签 TLS 验证 WS+TLS",
		},
		{
			Protocol: "vless", Variant: "vless-reality",
			Example:    "vless://<uuid>@<host>:<port>?encryption=none&security=reality&pbk=<pbk>&sid=<sid>&fp=chrome&sni=<sni>",
			Transports: []string{"tcp"}, Security: []string{"reality"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "真实 VLESS Reality 节点端到端验证；构建需 with_utls",
		},
		{
			Protocol: "vless", Variant: "vless-grpc-httpupgrade",
			Example:    "vless://<uuid>@<host>:<port>?encryption=none&type=grpc&serviceName=<name>",
			Transports: []string{"grpc", "httpupgrade"}, Security: []string{"none", "tls", "reality"},
			Status: StatusUnverified, TCPApplicable: true,
			Notes: "解析与 sing-box 配置映射已实现，未做端到端连接验证",
		},
		{
			Protocol: "vmess", Variant: "vmess-base64-json",
			Example:    "vmess://<base64(JSON)>",
			Transports: []string{"tcp", "ws"}, Security: []string{"none", "tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "旧 Base64 JSON；本地受控服务端验证 TCP/WS/WS+TLS",
		},
		{
			Protocol: "vmess", Variant: "vmess-uri",
			Example:    "vmess://<uuid>@<host>:<port>?type=ws&security=tls&sni=<sni>&path=%2Fws",
			Transports: []string{"tcp", "ws"}, Security: []string{"none", "tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "新 URI 格式；本地受控服务端验证 TCP/WS",
		},
		{
			Protocol: "vmess", Variant: "vmess-grpc-httpupgrade-reality",
			Example:    "vmess://<uuid>@<host>:<port>?type=grpc&security=reality&pbk=<pbk>",
			Transports: []string{"grpc", "httpupgrade"}, Security: []string{"reality"},
			Status: StatusUnverified, TCPApplicable: true,
			Notes: "解析与配置映射已实现，未做端到端连接验证",
		},
		{
			Protocol: "socks5", Variant: "socks5",
			Example:    "socks5://[user:pass@]<host>:<port>",
			Transports: []string{"tcp"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 SOCKS5 服务验证，含用户名密码；socks:// 同义",
		},
		{
			Protocol: "shadowsocks", Variant: "ss-sip002",
			Example:    "ss://<base64(method:password)>@<host>:<port>#name",
			Transports: []string{"tcp"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 sing-box SS 服务验证 AEAD TCP；插件写法返回 unsupported",
		},
		{
			Protocol: "shadowsocks", Variant: "ss-legacy",
			Example:    "ss://<base64(method:password@host:port)>#name",
			Transports: []string{"tcp"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "旧 Base64 整串格式；与 SIP002 共用解析",
		},
		{
			Protocol: "http", Variant: "http-proxy",
			Example:    "http://[user:pass@]<host>:<port>",
			Transports: []string{"tcp"}, Security: []string{"none"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 HTTP CONNECT 代理验证，可选 Basic 认证",
		},
		{
			Protocol: "https", Variant: "https-proxy",
			Example:    "https://[user:pass@]<host>:<port>?sni=<sni>",
			Transports: []string{"tcp"}, Security: []string{"tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 TLS HTTP CONNECT 代理验证",
		},
		{
			Protocol: "trojan", Variant: "trojan-tls",
			Example:    "trojan://<password>@<host>:<port>?security=tls&sni=<sni>",
			Transports: []string{"tcp"}, Security: []string{"tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 sing-box Trojan TLS 服务验证；WS/gRPC 未端到端",
		},
		{
			Protocol: "anytls", Variant: "anytls",
			Example:    "anytls://<password>@<host>:<port>?sni=<sni>",
			Transports: []string{"tcp"}, Security: []string{"tls"},
			Status: StatusVerified, TCPApplicable: true,
			Notes: "本地受控 sing-box AnyTLS 服务验证",
		},
		{
			Protocol: "hysteria2", Variant: "hysteria2",
			Example:    "hysteria2://<password>@<host>:<port>?sni=<sni>&insecure=1",
			Transports: []string{"udp"}, Security: []string{"tls"},
			Status: StatusUnverified, TCPApplicable: false,
			Notes: "UDP/QUIC；TCP 检测返回 tcp_not_applicable，代理链路待真实节点验证",
		},
		{
			Protocol: "tuic", Variant: "tuic-v5",
			Example:    "tuic://<uuid>:<password>@<host>:<port>?congestion_control=bbr&sni=<sni>",
			Transports: []string{"udp"}, Security: []string{"tls"},
			Status: StatusUnverified, TCPApplicable: false,
			Notes: "UDP/QUIC；TCP 检测返回 tcp_not_applicable，代理链路待真实节点验证",
		},
	}
}

// AgentSet 生成 Agent 的完整能力快照。
func Snapshot() AgentSet {
	return AgentSet{SingBoxVersion: SingBoxVersion, DialGuard: false, Protocols: AgentProtocols(), Formats: Formats()}
}

// Supports 判断协议能力是否覆盖节点所需的协议/传输/安全类型。
// 不认识的 transport/security 由调用方决定是否按 unverified 处理。
func Supports(protocols map[string]Protocol, protocol, transport, security string) bool {
	entry, ok := protocols[protocol]
	if !ok || entry.Status == StatusUnsupported {
		return false
	}
	transport = normalize(transport, "tcp")
	security = normalize(security, "none")
	if len(entry.Transports) > 0 && !contains(entry.Transports, transport) {
		return false
	}
	if len(entry.Security) > 0 && !contains(entry.Security, security) {
		return false
	}
	return true
}

func normalize(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return fallback
	}
	return value
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
