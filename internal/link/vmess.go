package link

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/option"
)

var supportedVMessSecurity = map[string]bool{
	"":                  true,
	"auto":              true,
	"none":              true,
	"zero":              true,
	"aes-128-cfb":       true,
	"aes-128-gcm":       true,
	"chacha20-poly1305": true,
}

// parseVMess 同时支持两种 VMess 分享链接：
//  1. 旧格式：vmess://<Base64(JSON)>（v2rayN 等）
//  2. 新 URI 格式：vmess://<uuid>@<host>:<port>?type=ws&security=tls&...#备注
//
// 两种格式最终都落到 buildVMessNode，避免行为分叉。
func parseVMess(index int, raw string) (*Node, *ParseError) {
	schemeEnd := strings.Index(raw, "://")
	payload := strings.TrimSpace(raw[schemeEnd+3:])
	nameFromFragment := ""
	if hash := strings.Index(payload, "#"); hash >= 0 {
		if fragment, err := urlFragmentDecode(payload[hash+1:]); err == nil {
			nameFromFragment = fragment
		}
		payload = payload[:hash]
	}
	if payload == "" {
		return nil, errInvalid("VMess 链接缺少内容")
	}
	// Base64 字母表不含 @，出现 @ 说明是新的 VMess URI 格式。
	if strings.Contains(payload, "@") {
		return parseVMessURI(index, raw)
	}

	decoded, decodeErr := decodeBase64Loose(payload)
	if decodeErr != nil {
		return nil, errInvalid("VMess 链接内容不是有效的 Base64 或 VMess URI")
	}
	decoder := json.NewDecoder(bytes.NewReader(decoded))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		return nil, errInvalid("VMess 链接内容不是有效的 JSON")
	}

	host, port, portErr := parseServerPort(strings.TrimSpace(mapString(fields, "add")), strings.TrimSpace(mapString(fields, "port")))
	if portErr != nil {
		return nil, portErr
	}
	uuidText := strings.TrimSpace(mapString(fields, "id"))
	parsedUUID, uuidErr := parseNodeUUID(uuidText)
	if uuidErr != nil {
		return nil, uuidErr
	}
	alterID, alterErr := mapInt(fields, "aid", "alterId")
	if alterErr != nil || alterID < 0 {
		return nil, errInvalid("VMess alterId 无效")
	}
	security := strings.ToLower(strings.TrimSpace(mapString(fields, "scy", "security")))
	network := strings.ToLower(strings.TrimSpace(mapString(fields, "net")))
	headerType := strings.ToLower(strings.TrimSpace(mapString(fields, "type")))
	packetEncoding := strings.ToLower(strings.TrimSpace(mapString(fields, "packetEncoding", "packet_encoding")))

	tlsField := strings.ToLower(strings.TrimSpace(mapString(fields, "tls")))
	var tlsOptions *option.OutboundTLSOptions
	if tlsField != "" && tlsField != "none" {
		if tlsField != "tls" {
			return nil, errInvalid("暂不支持 VMess TLS 类型：%s", tlsField)
		}
		serverName := strings.TrimSpace(mapString(fields, "sni"))
		if serverName == "" {
			serverName = strings.TrimSpace(mapString(fields, "host"))
		}
		if serverName == "" {
			serverName = host
		}
		tlsOptions = buildTLS(tlsParams{
			enabled:     true,
			serverName:  serverName,
			insecure:    mapBool(fields, "allowInsecure", "insecure"),
			alpn:        alpnFromValue(fields["alpn"]),
			fingerprint: strings.TrimSpace(mapString(fields, "fp")),
		})
	}

	tlsMode := "none"
	if tlsField == "tls" {
		tlsMode = "tls"
	}
	params := vmessParams{
		host:           host,
		port:           port,
		uuidText:       uuidText,
		parsedUUID:     parsedUUID,
		alterID:        alterID,
		security:       security,
		network:        network,
		headerType:     headerType,
		tls:            tlsOptions,
		tlsMode:        tlsMode,
		packetEncoding: packetEncoding,
		name:           mapString(fields, "ps"),
		nameFallback:   nameFromFragment,
	}
	params.transport = buildVMessTransport(params.network, func(key string, fallbacks ...string) string {
		return mapString(fields, append([]string{key}, fallbacks...)...)
	})
	return buildVMessNode(index, raw, params)
}

// parseVMessURI 解析 vmess://<uuid>@<host>:<port>?type=ws&security=tls&... 形式。
func parseVMessURI(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("VMess URI 缺少 UUID")
	}
	uuidText := strings.TrimSpace(u.User.Username())
	if _, hasPassword := u.User.Password(); hasPassword {
		return nil, errInvalid("VMess URI 不应包含密码字段")
	}
	parsedUUID, uuidErr := parseNodeUUID(uuidText)
	if uuidErr != nil {
		return nil, uuidErr
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}

	q := u.Query()
	network := strings.ToLower(strings.TrimSpace(q.Get("type")))
	if network == "" {
		network = strings.ToLower(strings.TrimSpace(q.Get("network")))
	}
	headerType := strings.ToLower(strings.TrimSpace(q.Get("headerType")))
	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	encryption := strings.ToLower(strings.TrimSpace(q.Get("encryption")))
	if encryption == "" {
		encryption = strings.ToLower(strings.TrimSpace(q.Get("scy")))
	}
	if encryption == "" {
		encryption = "auto"
	}
	packetEncoding := strings.ToLower(strings.TrimSpace(q.Get("packetEncoding")))
	if packetEncoding == "" {
		packetEncoding = strings.ToLower(strings.TrimSpace(q.Get("packet_encoding")))
	}
	alterID := 0
	if rawAlterID := strings.TrimSpace(q.Get("aid")); rawAlterID != "" {
		parsed, err := strconv.Atoi(rawAlterID)
		if err != nil || parsed < 0 {
			return nil, errInvalid("VMess alterId 无效")
		}
		alterID = parsed
	}

	hostHeader := strings.TrimSpace(q.Get("host"))
	var tlsOptions *option.OutboundTLSOptions
	switch security {
	case "", "none":
	case "tls", "reality":
		serverName := strings.TrimSpace(q.Get("sni"))
		if serverName == "" {
			serverName = hostHeader
		}
		if serverName == "" {
			serverName = host
		}
		tlsParams := tlsParams{
			enabled:     true,
			serverName:  serverName,
			insecure:    queryBool(q, "allowInsecure", "insecure"),
			alpn:        queryALPN(q),
			fingerprint: strings.TrimSpace(q.Get("fp")),
			reality:     security == "reality",
			publicKey:   strings.TrimSpace(q.Get("pbk")),
			shortID:     strings.TrimSpace(q.Get("sid")),
		}
		if tlsParams.reality && tlsParams.publicKey == "" {
			return nil, errInvalid("VMess Reality 链接缺少 pbk")
		}
		tlsOptions = buildTLS(tlsParams)
	default:
		return nil, errInvalid("暂不支持 VMess 安全类型：%s", security)
	}

	tlsMode := "none"
	if security == "tls" || security == "reality" {
		tlsMode = security
	}
	params := vmessParams{
		host:           host,
		port:           port,
		uuidText:       uuidText,
		parsedUUID:     parsedUUID,
		alterID:        alterID,
		security:       encryption,
		network:        network,
		headerType:     headerType,
		tls:            tlsOptions,
		tlsMode:        tlsMode,
		packetEncoding: packetEncoding,
		name:           u.Fragment,
	}
	params.transport = buildVMessTransport(normalizeTransportType(network), func(key string, fallbacks ...string) string {
		return q.Get(key)
	})
	return buildVMessNode(index, raw, params)
}

type vmessParams struct {
	host           string
	port           uint16
	uuidText       string
	parsedUUID     uuid.UUID
	alterID        int
	security       string
	network        string
	headerType     string
	tls            *option.OutboundTLSOptions
	tlsMode        string
	transport      *option.V2RayTransportOptions
	packetEncoding string
	name           string
	nameFallback   string
}

func buildVMessNode(index int, raw string, p vmessParams) (*Node, *ParseError) {
	security := strings.ToLower(strings.TrimSpace(p.security))
	if security == "" {
		security = "auto"
	}
	if !supportedVMessSecurity[security] {
		return nil, errInvalid("暂不支持 VMess 加密方式：%s", security)
	}
	packetEncoding := strings.ToLower(strings.TrimSpace(p.packetEncoding))
	switch packetEncoding {
	case "", "xudp", "packetaddr":
	default:
		return nil, errInvalid("暂不支持 VMess packetEncoding：%s", packetEncoding)
	}
	transportType := normalizeTransportType(p.network)
	switch transportType {
	case "tcp":
		if p.headerType != "" && p.headerType != "none" {
			return nil, errInvalid("暂不支持 VMess TCP headerType：%s", p.headerType)
		}
	case "ws", "grpc", "httpupgrade":
	default:
		return nil, errInvalid("暂不支持 VMess 传输方式：%s", p.network)
	}

	outboundOptions := &option.VMessOutboundOptions{
		ServerOptions: option.ServerOptions{
			Server:     p.host,
			ServerPort: p.port,
		},
		UUID:           p.parsedUUID.String(),
		Security:       security,
		AlterId:        p.alterID,
		PacketEncoding: packetEncoding,
		Transport:      p.transport,
	}
	if p.tls != nil {
		outboundOptions.TLS = p.tls
	}

	name := sanitizeName(p.name, p.uuidText, p.parsedUUID.String())
	if name == "" {
		name = sanitizeName(p.nameFallback, p.uuidText, p.parsedUUID.String())
	}
	return &Node{
		Index:     index,
		Protocol:  ProtocolVMess,
		Transport: transportType,
		Security:  p.tlsMode,
		Name:      name,
		Server:    p.host,
		Port:      p.port,
		Redacted:  buildRedacted(ProtocolVMess, p.host, p.port, true),
		Outbound: option.Outbound{
			Type:    "vmess",
			Tag:     "proxy",
			Options: outboundOptions,
		},
		Raw:     raw,
		secrets: []string{p.uuidText},
	}, nil
}

// buildVMessTransport 根据传输类型生成 transport；getter 让旧 JSON 与新 URI 共用。
func buildVMessTransport(network string, getter func(key string, fallbacks ...string) string) *option.V2RayTransportOptions {
	switch normalizeTransportType(network) {
	case "ws":
		path := getter("path")
		if path == "" {
			path = "/"
		}
		return buildWebsocket(path, strings.TrimSpace(getter("host")))
	case "grpc":
		serviceName := getter("serviceName")
		if serviceName == "" {
			serviceName = getter("path")
		}
		return buildGRPC(strings.TrimSpace(serviceName))
	case "httpupgrade":
		path := getter("path")
		if path == "" {
			path = "/"
		}
		return buildHTTPUpgrade(path, strings.TrimSpace(getter("host")))
	default:
		return nil
	}
}

func parseNodeUUID(raw string) (uuid.UUID, *ParseError) {
	if raw == "" {
		return uuid.Nil, errInvalid("VMess 链接缺少 UUID")
	}
	parsed, err := uuid.FromString(raw)
	if err != nil {
		return uuid.Nil, errInvalid("UUID 格式无效")
	}
	return parsed, nil
}

func decodeBase64Loose(payload string) ([]byte, error) {
	payload = strings.TrimSpace(payload)
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var lastErr error
	for _, encoding := range encodings {
		decoded, err := encoding.DecodeString(payload)
		if err == nil {
			return decoded, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func mapString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case string:
			return typed
		case json.Number:
			return typed.String()
		case float64:
			return strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(typed)
		}
	}
	return ""
}

func mapBool(fields map[string]any, keys ...string) bool {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok || value == nil {
			continue
		}
		switch typed := value.(type) {
		case bool:
			return typed
		case string:
			switch strings.ToLower(strings.TrimSpace(typed)) {
			case "1", "true", "yes", "on":
				return true
			}
		case json.Number:
			return typed.String() == "1"
		}
	}
	return false
}

func mapInt(fields map[string]any, keys ...string) (int, error) {
	value := strings.TrimSpace(mapString(fields, keys...))
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid int")
	}
	return parsed, nil
}

func alpnFromValue(value any) []string {
	switch typed := value.(type) {
	case string:
		var result []string
		for _, part := range strings.Split(typed, ",") {
			if part = strings.TrimSpace(part); part != "" {
				result = append(result, part)
			}
		}
		return result
	case []any:
		var result []string
		for _, item := range typed {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				result = append(result, strings.TrimSpace(text))
			}
		}
		return result
	default:
		return nil
	}
}

func urlFragmentDecode(value string) (string, error) {
	// Fragment 只用于显示名，按 URL 转义规则宽松解码即可。
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return value, nil
	}
	return decoded, nil
}
