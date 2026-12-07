package probe

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/sagernet/sing-box/option"

	"nodecheck/internal/link"
)

// startTestDNS 启动一个只返回固定 A 记录的最小 UDP DNS 服务端。
func startTestDNS(t *testing.T, ip net.IP) (string, func()) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen dns: %v", err)
	}
	stop := func() { _ = conn.Close() }
	t.Cleanup(stop)
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, readErr := conn.ReadFrom(buf)
			if readErr != nil {
				return
			}
			if n < 12 {
				continue
			}
			offset := 12
			for offset < n && buf[offset] != 0 {
				offset += int(buf[offset]) + 1
			}
			questionEnd := offset + 1 + 4
			if questionEnd > n {
				continue
			}
			response := make([]byte, 0, questionEnd+16)
			response = append(response, buf[0], buf[1], 0x81, 0x80)
			response = append(response, 0, 1, 0, 1, 0, 0, 0, 0)
			response = append(response, buf[12:questionEnd]...)
			response = append(response, 0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
			response = append(response, ip.To4()...)
			_, _ = conn.WriteTo(response, addr)
		}
	}()
	return conn.LocalAddr().String(), stop
}

func TestEntryResolverUsesConfiguredDNSAndCache(t *testing.T) {
	dnsAddr, stopDNS := startTestDNS(t, net.IPv4(1, 2, 3, 4))
	checker, err := NewWithOptions(Options{DNSServer: dnsAddr, Samples: 1})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ip, err := checker.resolver.resolve(ctx, "node.example")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if ip != "1.2.3.4" {
		t.Fatalf("ip = %s", ip)
	}
	// 关闭 DNS 服务端后仍应从缓存命中，证明缓存生效。
	stopDNS()
	ip, err = checker.resolver.resolve(ctx, "node.example")
	if err != nil || ip != "1.2.3.4" {
		t.Fatalf("cache resolve ip=%s err=%v", ip, err)
	}
}

func TestInvalidDNSServer(t *testing.T) {
	if _, err := NewWithOptions(Options{DNSServer: "dns.example.com"}); err == nil {
		t.Fatalf("hostname DNS should be rejected")
	}
	if _, err := NewWithOptions(Options{DNSServer: "223.5.5.5:notaport"}); err == nil {
		t.Fatalf("invalid port should be rejected")
	}
}

func TestRewriteOutboundServerKeepsTLSServerName(t *testing.T) {
	node, parseErr := link.Parse(1, "vless://b831381d-6324-4d53-ad4f-8cda48b30811@node.example:443?encryption=none&security=tls&sni=www.example.com&type=tcp")
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	rewritten := rewriteOutboundServer(node.Outbound, "1.2.3.4", node.Server)
	options, ok := rewritten.Options.(*option.VLESSOutboundOptions)
	if !ok {
		t.Fatalf("unexpected options %T", rewritten.Options)
	}
	if options.Server != "1.2.3.4" {
		t.Fatalf("server = %s", options.Server)
	}
	if options.TLS == nil || options.TLS.ServerName != "www.example.com" {
		t.Fatalf("tls server name = %+v", options.TLS)
	}
}
