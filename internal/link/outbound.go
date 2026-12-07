package link

import (
	"strings"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
)

type tlsParams struct {
	enabled     bool
	serverName  string
	insecure    bool
	alpn        []string
	fingerprint string
	reality     bool
	publicKey   string
	shortID     string
}

func buildTLS(p tlsParams) *option.OutboundTLSOptions {
	if !p.enabled {
		return nil
	}
	tlsOptions := &option.OutboundTLSOptions{
		Enabled:    true,
		ServerName: p.serverName,
		Insecure:   p.insecure,
	}
	if len(p.alpn) > 0 {
		tlsOptions.ALPN = badoption.Listable[string](p.alpn)
	}
	if p.fingerprint != "" {
		tlsOptions.UTLS = &option.OutboundUTLSOptions{
			Enabled:     true,
			Fingerprint: p.fingerprint,
		}
	}
	if p.reality {
		tlsOptions.Reality = &option.OutboundRealityOptions{
			Enabled:   true,
			PublicKey: p.publicKey,
			ShortID:   p.shortID,
		}
		if tlsOptions.UTLS == nil {
			tlsOptions.UTLS = &option.OutboundUTLSOptions{
				Enabled:     true,
				Fingerprint: "chrome",
			}
		}
	}
	return tlsOptions
}

func buildWebsocket(path, host string) *option.V2RayTransportOptions {
	options := option.V2RayWebsocketOptions{Path: path}
	if host != "" {
		options.Headers = badoption.HTTPHeader{"Host": badoption.Listable[string]{host}}
	}
	return &option.V2RayTransportOptions{
		Type:             "ws",
		WebsocketOptions: options,
	}
}

func buildGRPC(serviceName string) *option.V2RayTransportOptions {
	return &option.V2RayTransportOptions{
		Type:        "grpc",
		GRPCOptions: option.V2RayGRPCOptions{ServiceName: serviceName},
	}
}

func buildHTTPUpgrade(path, host string) *option.V2RayTransportOptions {
	return &option.V2RayTransportOptions{
		Type: "httpupgrade",
		HTTPUpgradeOptions: option.V2RayHTTPUpgradeOptions{
			Host: host,
			Path: path,
		},
	}
}

func normalizeTransportType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "tcp", "raw", "none":
		return "tcp"
	case "ws", "websocket":
		return "ws"
	case "grpc", "gun":
		return "grpc"
	case "httpupgrade":
		return "httpupgrade"
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}
