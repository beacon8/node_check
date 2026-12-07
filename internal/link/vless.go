package link

import (
	"strings"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/option"
)

var supportedVLESSFlows = map[string]bool{
	"":                        true,
	"xtls-rprx-vision":        true,
	"xtls-rprx-vision-udp443": true,
}

func parseVLESS(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	if u.User == nil {
		return nil, errInvalid("VLESS 链接缺少 UUID")
	}
	uuidText := strings.TrimSpace(u.User.Username())
	if uuidText == "" {
		return nil, errInvalid("VLESS 链接缺少 UUID")
	}
	if _, hasPassword := u.User.Password(); hasPassword {
		return nil, errInvalid("VLESS 链接不应包含密码字段")
	}
	parsedUUID, err := uuid.FromString(uuidText)
	if err != nil {
		return nil, errInvalid("UUID 格式无效")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}

	q := u.Query()
	if encryption := strings.TrimSpace(q.Get("encryption")); encryption != "" && !strings.EqualFold(encryption, "none") {
		return nil, errInvalid("暂不支持 VLESS encryption=%s", encryption)
	}
	flow := strings.TrimSpace(q.Get("flow"))
	if !supportedVLESSFlows[flow] {
		return nil, errInvalid("暂不支持 VLESS flow=%s", flow)
	}

	security := strings.ToLower(strings.TrimSpace(q.Get("security")))
	if security == "" {
		security = "none"
	}
	transportType := normalizeTransportType(q.Get("type"))
	hostHeader := strings.TrimSpace(q.Get("host"))
	switch transportType {
	case "tcp", "ws", "grpc", "httpupgrade":
	default:
		return nil, errInvalid("暂不支持 VLESS 传输方式：%s", transportType)
	}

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
		params := tlsParams{
			enabled:     true,
			serverName:  serverName,
			insecure:    queryBool(q, "allowInsecure", "insecure"),
			alpn:        queryALPN(q),
			fingerprint: strings.TrimSpace(q.Get("fp")),
			reality:     security == "reality",
			publicKey:   strings.TrimSpace(q.Get("pbk")),
			shortID:     strings.TrimSpace(q.Get("sid")),
		}
		if params.reality && params.publicKey == "" {
			return nil, errInvalid("VLESS Reality 链接缺少 pbk")
		}
		tlsOptions = buildTLS(params)
	default:
		return nil, errInvalid("暂不支持 VLESS 安全类型：%s", security)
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

	outboundOptions := &option.VLESSOutboundOptions{
		ServerOptions: option.ServerOptions{
			Server:     host,
			ServerPort: port,
		},
		UUID:      parsedUUID.String(),
		Flow:      flow,
		Transport: transport,
	}
	if tlsOptions != nil {
		outboundOptions.TLS = tlsOptions
	}

	name := sanitizeName(u.Fragment, uuidText, parsedUUID.String())
	return &Node{
		Index:     index,
		Protocol:  ProtocolVLESS,
		Transport: transportType,
		Security:  security,
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolVLESS, host, port, true),
		Outbound: option.Outbound{
			Type:    "vless",
			Tag:     "proxy",
			Options: outboundOptions,
		},
		Raw:     raw,
		secrets: []string{uuidText},
	}, nil
}
