package testutil

import (
	"context"
	"fmt"
	"net/netip"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/anytls"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/http"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	"github.com/sagernet/sing-box/protocol/trojan"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/json/badoption"
)

// StartLocalShadowsocks 启动本地受控 Shadowsocks 服务端。
func StartLocalShadowsocks(method, password string) (*LocalProxyServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	addr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	inboundOptions := option.Inbound{
		Type: "shadowsocks",
		Tag:  "in",
		Options: &option.ShadowsocksInboundOptions{
			ListenOptions: option.ListenOptions{Listen: &addr, ListenPort: uint16(port)},
			Method:        method,
			Password:      password,
		},
	}
	return startInboundBox("shadowsocks", port, inboundOptions)
}

// StartLocalHTTP 启动本地受控 HTTP CONNECT 代理；withTLS=true 时为 HTTPS 代理。
func StartLocalHTTP(username, password string, withTLS bool) (*LocalProxyServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	addr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	options := &option.HTTPMixedInboundOptions{
		ListenOptions: option.ListenOptions{Listen: &addr, ListenPort: uint16(port)},
	}
	if username != "" {
		options.Users = []auth.User{{Username: username, Password: password}}
	}
	if withTLS {
		tlsOptions, err := selfSignedInboundTLS()
		if err != nil {
			return nil, err
		}
		options.TLS = tlsOptions
	}
	inboundOptions := option.Inbound{Type: "http", Tag: "in", Options: options}
	return startInboundBox("http", port, inboundOptions)
}

// StartLocalTrojan 启动本地受控 Trojan 服务端（默认 TLS）。
func StartLocalTrojan(password string) (*LocalProxyServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	tlsOptions, err := selfSignedInboundTLS()
	if err != nil {
		return nil, err
	}
	addr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	inboundOptions := option.Inbound{
		Type: "trojan",
		Tag:  "in",
		Options: &option.TrojanInboundOptions{
			ListenOptions:              option.ListenOptions{Listen: &addr, ListenPort: uint16(port)},
			Users:                      []option.TrojanUser{{Password: password}},
			InboundTLSOptionsContainer: option.InboundTLSOptionsContainer{TLS: tlsOptions},
		},
	}
	return startInboundBox("trojan", port, inboundOptions)
}

// StartLocalAnyTLS 启动本地受控 AnyTLS 服务端。
func StartLocalAnyTLS(password string) (*LocalProxyServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	tlsOptions, err := selfSignedInboundTLS()
	if err != nil {
		return nil, err
	}
	addr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	inboundOptions := option.Inbound{
		Type: "anytls",
		Tag:  "in",
		Options: &option.AnyTLSInboundOptions{
			ListenOptions:              option.ListenOptions{Listen: &addr, ListenPort: uint16(port)},
			Users:                      []option.AnyTLSUser{{Password: password}},
			InboundTLSOptionsContainer: option.InboundTLSOptionsContainer{TLS: tlsOptions},
		},
	}
	return startInboundBox("anytls", port, inboundOptions)
}

func selfSignedInboundTLS() (*option.InboundTLSOptions, error) {
	certPEM, keyPEM, err := selfSignedCert()
	if err != nil {
		return nil, err
	}
	return &option.InboundTLSOptions{
		Enabled:     true,
		ServerName:  "example.com",
		Certificate: badoption.Listable[string]{certPEM},
		Key:         badoption.Listable[string]{keyPEM},
	}, nil
}

func startInboundBox(protocol string, port int, inboundOptions option.Inbound) (*LocalProxyServer, error) {
	inboundRegistry := inbound.NewRegistry()
	anytls.RegisterInbound(inboundRegistry)
	http.RegisterInbound(inboundRegistry)
	shadowsocks.RegisterInbound(inboundRegistry)
	trojan.RegisterInbound(inboundRegistry)
	outboundRegistry := outbound.NewRegistry()
	direct.RegisterOutbound(outboundRegistry)
	endpointRegistry := endpoint.NewRegistry()
	dnsRegistry := dns.NewTransportRegistry()
	local.RegisterTransport(dnsRegistry)
	serviceRegistry := service.NewRegistry()
	certRegistry := certificate.NewRegistry()
	ctx := box.Context(context.Background(), inboundRegistry, outboundRegistry, endpointRegistry, dnsRegistry, serviceRegistry, certRegistry)

	instance, err := box.New(box.Options{Context: ctx, Options: option.Options{
		Log:       &option.LogOptions{Disabled: true},
		Inbounds:  []option.Inbound{inboundOptions},
		Outbounds: []option.Outbound{{Type: "direct", Tag: "direct", Options: &option.DirectOutboundOptions{}}},
		Route:     &option.RouteOptions{Final: "direct"},
	}})
	if err != nil {
		return nil, fmt.Errorf("start %s inbound: %w", protocol, err)
	}
	if err = instance.Start(); err != nil {
		_ = instance.Close()
		return nil, fmt.Errorf("start %s inbound: %w", protocol, err)
	}
	return &LocalProxyServer{box: instance, port: port, protocol: protocol}, nil
}
