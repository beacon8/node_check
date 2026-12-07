package link

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/option"
)

// ---- Shadowsocks ----

var supportedShadowsocksMethods = map[string]bool{
	"none":        true,
	"aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true,
	"2022-blake3-chacha20-poly1305": true,
	"aes-128-ctr":                   true, "aes-192-ctr": true, "aes-256-ctr": true,
	"aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"rc4-md5": true, "chacha20-ietf": true, "xchacha20": true,
}

// parseShadowsocks 支持 SIP002（ss://base64(method:password)@host:port）和
// 旧式（ss://base64(method:password@host:port)）两种完整分享链接。
func parseShadowsocks(index int, raw string) (*Node, *ParseError) {
	schemeEnd := strings.Index(raw, "://")
	payload := strings.TrimSpace(raw[schemeEnd+3:])
	nameFromFragment := ""
	if hash := strings.Index(payload, "#"); hash >= 0 {
		if fragment, err := urlFragmentDecode(payload[hash+1:]); err == nil {
			nameFromFragment = fragment
		}
		payload = payload[:hash]
	}
	plugin := ""
	if question := strings.Index(payload, "?"); question >= 0 {
		values, _ := url.ParseQuery(payload[question+1:])
		plugin = strings.TrimSpace(values.Get("plugin"))
		payload = payload[:question]
	}
	payload = strings.TrimSuffix(strings.TrimSpace(payload), "/")
	if payload == "" {
		return nil, errInvalid("Shadowsocks 链接缺少内容")
	}
	if plugin != "" {
		return nil, errInvalid("暂不支持 Shadowsocks 插件：%s", sanitizePluginName(plugin))
	}

	var userinfo, hostport string
	if at := strings.LastIndex(payload, "@"); at >= 0 {
		userinfo = payload[:at]
		hostport = payload[at+1:]
	} else {
		decoded, err := decodeBase64Loose(payload)
		if err != nil {
			return nil, errInvalid("Shadowsocks 链接内容不是有效的 Base64 或 SIP002")
		}
		text := strings.TrimSpace(string(decoded))
		at := strings.LastIndex(text, "@")
		if at < 0 {
			return nil, errInvalid("Shadowsocks 链接缺少 method:password 或服务器地址")
		}
		userinfo = text[:at]
		hostport = text[at+1:]
	}
	host, portText, splitErr := splitHostPortLoose(hostport)
	if splitErr != nil {
		return nil, errInvalid("Shadowsocks 服务器地址格式无效")
	}
	host, port, portErr := parseServerPort(host, portText)
	if portErr != nil {
		return nil, portErr
	}
	method, password, credentialErr := parseShadowsocksUserInfo(userinfo)
	if credentialErr != nil {
		return nil, credentialErr
	}
	if !supportedShadowsocksMethods[method] {
		return nil, errInvalid("暂不支持 Shadowsocks 加密方式：%s", method)
	}
	if password == "" {
		return nil, errInvalid("Shadowsocks 链接缺少密码")
	}

	name := sanitizeName(nameFromFragment, password)
	outbound := &option.ShadowsocksOutboundOptions{
		ServerOptions: option.ServerOptions{Server: host, ServerPort: port},
		Method:        method,
		Password:      password,
	}
	return &Node{
		Index:     index,
		Protocol:  ProtocolShadowsocks,
		Transport: "tcp",
		Security:  "none",
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolShadowsocks, host, port, true),
		Outbound: option.Outbound{
			Type:    "shadowsocks",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{password},
	}, nil
}

func parseShadowsocksUserInfo(raw string) (method, password string, parseErr *ParseError) {
	decoded, err := decodeBase64Loose(raw)
	if err == nil {
		if index := strings.Index(string(decoded), ":"); index > 0 {
			return strings.ToLower(strings.TrimSpace(string(decoded[:index]))), string(decoded[index+1:]), nil
		}
	}
	unescaped, unescapeErr := url.PathUnescape(raw)
	if unescapeErr == nil {
		raw = unescaped
	}
	index := strings.Index(raw, ":")
	if index <= 0 {
		return "", "", errInvalid("Shadowsocks 凭据格式无效")
	}
	return strings.ToLower(strings.TrimSpace(raw[:index])), raw[index+1:], nil
}

func sanitizePluginName(raw string) string {
	raw = strings.TrimSpace(strings.Split(raw, ";")[0])
	if len(raw) > 40 {
		raw = raw[:40] + "…"
	}
	return raw
}

func splitHostPortLoose(value string) (string, string, error) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "//")
	value = strings.TrimSuffix(value, "/")
	if host, port, err := splitHostPort(value); err == nil {
		return host, port, nil
	}
	index := strings.LastIndex(value, ":")
	if index < 0 {
		return "", "", errInvalid("缺少端口")
	}
	return value[:index], value[index+1:], nil
}

func splitHostPort(value string) (string, string, error) {
	return net.SplitHostPort(value)
}

// ---- HTTP / HTTPS ----

func parseHTTP(index int, raw string, isHTTPS bool) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	q := u.Query()
	security := "none"
	if isHTTPS || strings.EqualFold(strings.TrimSpace(q.Get("security")), "tls") {
		security = "tls"
	}
	username := ""
	password := ""
	hasCredential := false
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
		hasCredential = username != "" || password != ""
	}
	if password != "" && username == "" {
		return nil, errInvalid("HTTP 代理密码缺少用户名")
	}

	outbound := &option.HTTPOutboundOptions{
		ServerOptions: option.ServerOptions{Server: host, ServerPort: port},
		Username:      username,
		Password:      password,
	}
	if security == "tls" {
		serverName := strings.TrimSpace(q.Get("sni"))
		if serverName == "" {
			serverName = host
		}
		outbound.TLS = buildTLS(tlsParams{
			enabled:     true,
			serverName:  serverName,
			insecure:    queryBool(q, "allowInsecure", "insecure"),
			alpn:        queryALPN(q),
			fingerprint: strings.TrimSpace(q.Get("fp")),
		})
	}

	protocol := ProtocolHTTP
	if isHTTPS {
		protocol = ProtocolHTTPS
	}
	name := sanitizeName(u.Fragment, username, password)
	return &Node{
		Index:     index,
		Protocol:  protocol,
		Transport: "tcp",
		Security:  security,
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(protocol, host, port, hasCredential),
		Outbound: option.Outbound{
			Type:    "http",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{username, password},
	}, nil
}

// ---- Trojan ----

func parseTrojan(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("Trojan 链接缺少密码")
	}
	password := u.User.Username()
	if password == "" {
		return nil, errInvalid("Trojan 链接缺少密码")
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		return nil, errInvalid("Trojan 链接的密码不应包含冒号")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	q := u.Query()
	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if security == "" {
		security = "tls"
	}
	if security != "tls" && security != "none" {
		return nil, errInvalid("暂不支持 Trojan 安全类型：%s", security)
	}
	transportType := normalizeTransportType(q.Get("type"))
	switch transportType {
	case "tcp", "ws", "grpc", "httpupgrade":
	default:
		return nil, errInvalid("暂不支持 Trojan 传输方式：%s", transportType)
	}
	hostHeader := strings.TrimSpace(q.Get("host"))
	var tlsOptions *option.OutboundTLSOptions
	if security == "tls" {
		serverName := strings.TrimSpace(q.Get("sni"))
		if serverName == "" {
			serverName = hostHeader
		}
		if serverName == "" {
			serverName = host
		}
		tlsOptions = buildTLS(tlsParams{
			enabled:     true,
			serverName:  serverName,
			insecure:    queryBool(q, "allowInsecure", "insecure"),
			alpn:        queryALPN(q),
			fingerprint: strings.TrimSpace(q.Get("fp")),
		})
	}
	var transport *option.V2RayTransportOptions
	switch transportType {
	case "ws":
		path := q.Get("path")
		if path == "" {
			path = "/"
		}
		transport = buildWebsocket(path, hostHeader)
	case "grpc":
		serviceName := strings.TrimSpace(q.Get("serviceName"))
		if serviceName == "" {
			serviceName = strings.TrimSpace(q.Get("path"))
		}
		transport = buildGRPC(serviceName)
	case "httpupgrade":
		path := q.Get("path")
		if path == "" {
			path = "/"
		}
		transport = buildHTTPUpgrade(path, hostHeader)
	}
	outbound := &option.TrojanOutboundOptions{
		ServerOptions: option.ServerOptions{Server: host, ServerPort: port},
		Password:      password,
		Transport:     transport,
	}
	if tlsOptions != nil {
		outbound.TLS = tlsOptions
	}
	name := sanitizeName(u.Fragment, password)
	return &Node{
		Index:     index,
		Protocol:  ProtocolTrojan,
		Transport: transportType,
		Security:  security,
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolTrojan, host, port, true),
		Outbound: option.Outbound{
			Type:    "trojan",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{password},
	}, nil
}

// ---- AnyTLS ----

func parseAnyTLS(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("AnyTLS 链接缺少密码")
	}
	password := u.User.Username()
	if password == "" {
		return nil, errInvalid("AnyTLS 链接缺少密码")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	q := u.Query()
	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if security != "" && security != "tls" {
		return nil, errInvalid("暂不支持 AnyTLS 安全类型：%s", security)
	}
	serverName := strings.TrimSpace(q.Get("sni"))
	if serverName == "" {
		serverName = host
	}
	tlsOptions := buildTLS(tlsParams{
		enabled:     true,
		serverName:  serverName,
		insecure:    queryBool(q, "allowInsecure", "insecure"),
		alpn:        queryALPN(q),
		fingerprint: strings.TrimSpace(q.Get("fp")),
	})
	outbound := &option.AnyTLSOutboundOptions{
		ServerOptions: option.ServerOptions{Server: host, ServerPort: port},
		Password:      password,
	}
	outbound.TLS = tlsOptions
	name := sanitizeName(u.Fragment, password)
	return &Node{
		Index:     index,
		Protocol:  ProtocolAnyTLS,
		Transport: "tcp",
		Security:  "tls",
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolAnyTLS, host, port, true),
		Outbound: option.Outbound{
			Type:    "anytls",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{password},
	}, nil
}

// ---- Hysteria2 ----

func parseHysteria2(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("Hysteria2 链接缺少密码")
	}
	password := u.User.Username()
	if password == "" {
		return nil, errInvalid("Hysteria2 链接缺少密码")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	q := u.Query()
	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if security != "" && security != "tls" {
		return nil, errInvalid("暂不支持 Hysteria2 安全类型：%s", security)
	}
	serverName := strings.TrimSpace(q.Get("sni"))
	if serverName == "" {
		serverName = host
	}
	alpn := queryALPN(q)
	if len(alpn) == 0 {
		alpn = []string{"h3"}
	}
	outbound := &option.Hysteria2OutboundOptions{
		ServerOptions: option.ServerOptions{Server: host, ServerPort: port},
		Password:      password,
	}
	outbound.TLS = buildTLS(tlsParams{
		enabled:     true,
		serverName:  serverName,
		insecure:    queryBool(q, "allowInsecure", "insecure"),
		alpn:        alpn,
		fingerprint: strings.TrimSpace(q.Get("fp")),
	})
	if obfsType := strings.ToLower(strings.TrimSpace(q.Get("obfs"))); obfsType != "" {
		if obfsType != "salamander" && obfsType != "gecko" {
			return nil, errInvalid("暂不支持 Hysteria2 obfs：%s", obfsType)
		}
		outbound.Obfs = &option.Hysteria2Obfs{Type: obfsType, Password: strings.TrimSpace(q.Get("obfs-password"))}
	}
	if value := strings.TrimSpace(q.Get("upmbps")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed >= 0 {
			outbound.UpMbps = parsed
		}
	}
	if value := strings.TrimSpace(q.Get("downmbps")); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed >= 0 {
			outbound.DownMbps = parsed
		}
	}
	name := sanitizeName(u.Fragment, password)
	return &Node{
		Index:     index,
		Protocol:  ProtocolHysteria2,
		Transport: "udp",
		Security:  "tls",
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolHysteria2, host, port, true),
		UDPOnly:   true,
		Outbound: option.Outbound{
			Type:    "hysteria2",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{password},
	}, nil
}

// ---- TUIC ----

func parseTUIC(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("TUIC 链接缺少 UUID 和密码")
	}
	uuidText := strings.TrimSpace(u.User.Username())
	if uuidText == "" {
		return nil, errInvalid("TUIC 链接缺少 UUID")
	}
	parsedUUID, uuidErr := uuid.FromString(uuidText)
	if uuidErr != nil {
		return nil, errInvalid("UUID 格式无效")
	}
	password, _ := u.User.Password()
	if password == "" {
		return nil, errInvalid("TUIC 链接缺少密码")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	q := u.Query()
	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if security != "" && security != "tls" {
		return nil, errInvalid("暂不支持 TUIC 安全类型：%s", security)
	}
	serverName := strings.TrimSpace(q.Get("sni"))
	if serverName == "" {
		serverName = host
	}
	alpn := queryALPN(q)
	if len(alpn) == 0 {
		alpn = []string{"h3"}
	}
	congestion := strings.ToLower(strings.TrimSpace(q.Get("congestion_control")))
	switch congestion {
	case "", "cubic", "new_reno", "bbr":
	default:
		return nil, errInvalid("暂不支持 TUIC 拥塞控制：%s", congestion)
	}
	udpRelayMode := strings.ToLower(strings.TrimSpace(q.Get("udp_relay_mode")))
	switch udpRelayMode {
	case "", "native", "quic":
	default:
		return nil, errInvalid("暂不支持 TUIC UDP relay mode：%s", udpRelayMode)
	}
	outbound := &option.TUICOutboundOptions{
		ServerOptions:     option.ServerOptions{Server: host, ServerPort: port},
		UUID:              parsedUUID.String(),
		Password:          password,
		CongestionControl: congestion,
		UDPRelayMode:      udpRelayMode,
		ZeroRTTHandshake:  queryBool(q, "zero_rtt_handshake"),
	}
	outbound.TLS = buildTLS(tlsParams{
		enabled:     true,
		serverName:  serverName,
		insecure:    queryBool(q, "allowInsecure", "insecure"),
		alpn:        alpn,
		fingerprint: strings.TrimSpace(q.Get("fp")),
	})
	name := sanitizeName(u.Fragment, uuidText, password, parsedUUID.String())
	return &Node{
		Index:     index,
		Protocol:  ProtocolTUIC,
		Transport: "udp",
		Security:  "tls",
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolTUIC, host, port, true),
		UDPOnly:   true,
		Outbound: option.Outbound{
			Type:    "tuic",
			Tag:     "proxy",
			Options: outbound,
		},
		Raw:     raw,
		secrets: []string{uuidText, password, parsedUUID.String()},
	}, nil
}
