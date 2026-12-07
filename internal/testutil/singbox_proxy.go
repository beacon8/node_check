package testutil

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/vless"
	"github.com/sagernet/sing-box/protocol/vmess"
	"github.com/sagernet/sing/common/json/badoption"
)

// LocalProxyServer 是测试用的真实 sing-box 入站代理，用于验证“经节点访问测试网址”。
type LocalProxyServer struct {
	box      *box.Box
	port     int
	protocol string
}

func StartLocalVLESS(uuid, transport string) (*LocalProxyServer, error) {
	return startLocalProxy("vless", uuid, transport, false)
}

func StartLocalVMess(uuid, transport string) (*LocalProxyServer, error) {
	return startLocalProxy("vmess", uuid, transport, false)
}

func StartLocalVLESSTLS(uuid, transport string) (*LocalProxyServer, error) {
	return startLocalProxy("vless", uuid, transport, true)
}

func StartLocalVMessTLS(uuid, transport string) (*LocalProxyServer, error) {
	return startLocalProxy("vmess", uuid, transport, true)
}

func startLocalProxy(protocol, uuid, transport string, withTLS bool) (*LocalProxyServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	inboundRegistry := inbound.NewRegistry()
	vless.RegisterInbound(inboundRegistry)
	vmess.RegisterInbound(inboundRegistry)
	outboundRegistry := outbound.NewRegistry()
	direct.RegisterOutbound(outboundRegistry)
	endpointRegistry := endpoint.NewRegistry()
	dnsRegistry := dns.NewTransportRegistry()
	local.RegisterTransport(dnsRegistry)
	serviceRegistry := service.NewRegistry()
	certRegistry := certificate.NewRegistry()
	ctx := box.Context(context.Background(), inboundRegistry, outboundRegistry, endpointRegistry, dnsRegistry, serviceRegistry, certRegistry)

	addr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	listenOptions := option.ListenOptions{Listen: &addr, ListenPort: uint16(port)}

	certPEM, keyPEM, err := selfSignedCert()
	if err != nil {
		return nil, err
	}
	var tlsOptions *option.InboundTLSOptions
	if withTLS {
		tlsOptions = &option.InboundTLSOptions{
			Enabled:     true,
			ServerName:  "example.com",
			Certificate: badoption.Listable[string]{certPEM},
			Key:         badoption.Listable[string]{keyPEM},
		}
	}

	var inboundOptions option.Inbound
	switch protocol {
	case "vless":
		opts := &option.VLESSInboundOptions{
			ListenOptions: listenOptions,
			Users:         []option.VLESSUser{{UUID: uuid}},
		}
		if transport == "ws" {
			opts.Transport = &option.V2RayTransportOptions{
				Type:             "ws",
				WebsocketOptions: option.V2RayWebsocketOptions{Path: "/ws"},
			}
		}
		if tlsOptions != nil {
			opts.TLS = tlsOptions
		}
		inboundOptions = option.Inbound{Type: "vless", Tag: "in", Options: opts}
	case "vmess":
		opts := &option.VMessInboundOptions{
			ListenOptions: listenOptions,
			Users:         []option.VMessUser{{UUID: uuid}},
		}
		if transport == "ws" {
			opts.Transport = &option.V2RayTransportOptions{
				Type:             "ws",
				WebsocketOptions: option.V2RayWebsocketOptions{Path: "/ws"},
			}
		}
		if tlsOptions != nil {
			opts.TLS = tlsOptions
		}
		inboundOptions = option.Inbound{Type: "vmess", Tag: "in", Options: opts}
	default:
		return nil, fmt.Errorf("unsupported protocol %s", protocol)
	}

	instance, err := box.New(box.Options{Context: ctx, Options: option.Options{
		Log:       &option.LogOptions{Disabled: true},
		Inbounds:  []option.Inbound{inboundOptions},
		Outbounds: []option.Outbound{{Type: "direct", Tag: "direct", Options: &option.DirectOutboundOptions{}}},
		Route:     &option.RouteOptions{Final: "direct"},
	}})
	if err != nil {
		return nil, err
	}
	if err = instance.Start(); err != nil {
		_ = instance.Close()
		return nil, err
	}
	return &LocalProxyServer{box: instance, port: port, protocol: protocol}, nil
}

func (s *LocalProxyServer) Port() int { return s.port }

func (s *LocalProxyServer) Close() { _ = s.box.Close() }

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port, nil
}

func selfSignedCert() (string, string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		DNSNames:     []string{"example.com", "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return string(certPEM), string(keyPEM), nil
}
