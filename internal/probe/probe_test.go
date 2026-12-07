package probe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nodecheck/internal/link"
	"nodecheck/internal/testutil"
)

const testUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

func newTestServer(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func newTestChecker(t *testing.T, testURL string, tcpTimeout, proxyTimeout time.Duration) *Checker {
	t.Helper()
	checker, err := NewWithOptions(Options{
		TestURL:             testURL,
		TCPTimeout:          tcpTimeout,
		ProxyTimeout:        proxyTimeout,
		AllowPrivateTargets: true,
	})
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	return checker
}

func mustParse(t *testing.T, raw string) *link.Node {
	t.Helper()
	node, parseErr := link.Parse(1, raw)
	if parseErr != nil {
		t.Fatalf("parse link: %v", parseErr)
	}
	return node
}

func TestTCPAndSocksProxyRealConnection(t *testing.T) {
	httpServer, hits := newTestServer(t)
	socks, err := testutil.StartSocks5("", "")
	if err != nil {
		t.Fatalf("start socks: %v", err)
	}
	t.Cleanup(socks.Close)

	host, port := testutil.ParseHostPort(socks.Addr())
	node := mustParse(t, fmt.Sprintf("socks5://%s:%d#local", host, port))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}

	tcpResult := checker.TCP(context.Background(), node)
	if !tcpResult.OK {
		t.Fatalf("TCP failed: %+v", tcpResult)
	}
	proxyResult := checker.Proxy(context.Background(), node)
	if !proxyResult.OK {
		t.Fatalf("proxy failed: %+v", proxyResult)
	}
	if !proxyResult.ReusedConnection {
		t.Fatalf("warm request did not reuse connection: %+v", proxyResult)
	}
	if atomic.LoadInt32(hits) < 2 {
		t.Fatalf("expected warm-up + timed request, hits=%d", hits)
	}
	targets := socks.ConnectTargets()
	if len(targets) == 0 || !strings.Contains(targets[0], strings.TrimPrefix(httpServer.URL, "http://")) {
		t.Fatalf("SOCKS5 connect targets = %v, want test server %s", targets, httpServer.URL)
	}
}

func TestSocksProxyWithAuth(t *testing.T) {
	httpServer, hits := newTestServer(t)
	socks, err := testutil.StartSocks5("user", "p@ss")
	if err != nil {
		t.Fatalf("start socks: %v", err)
	}
	t.Cleanup(socks.Close)
	host, port := testutil.ParseHostPort(socks.Addr())
	node := mustParse(t, fmt.Sprintf("socks5://user:p%%40ss@%s:%d", host, port))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("proxy with auth failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestTCPReachableButProxyFails(t *testing.T) {
	httpServer, _ := newTestServer(t)
	blackhole, err := testutil.StartBlackhole()
	if err != nil {
		t.Fatalf("start blackhole: %v", err)
	}
	t.Cleanup(blackhole.Close)

	linkText := fmt.Sprintf("socks5://127.0.0.1:%d", blackhole.Port())
	node := mustParse(t, linkText)
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 2*time.Second)

	tcpResult := checker.TCP(context.Background(), node)
	if !tcpResult.OK {
		t.Fatalf("TCP should succeed: %+v", tcpResult)
	}
	proxyResult := checker.Proxy(context.Background(), node)
	if proxyResult.OK {
		t.Fatalf("proxy should fail")
	}
	if proxyResult.ErrorCode != CodeProxyFailed {
		t.Fatalf("error code = %s, want %s (%s)", proxyResult.ErrorCode, CodeProxyFailed, proxyResult.Error)
	}
	if blackhole.Accepts() == 0 {
		t.Fatalf("blackhole should have accepted TCP connection")
	}
}

func TestProxyTimeoutClassification(t *testing.T) {
	httpServer, _ := newTestServer(t)
	silent, err := testutil.StartSilent()
	if err != nil {
		t.Fatalf("start silent: %v", err)
	}
	t.Cleanup(silent.Close)
	node := mustParse(t, fmt.Sprintf("socks5://127.0.0.1:%d", silent.Port()))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 400*time.Millisecond)

	start := time.Now()
	result := checker.Proxy(context.Background(), node)
	if result.OK {
		t.Fatalf("proxy should fail")
	}
	if result.ErrorCode != CodeTimeout {
		t.Fatalf("error code = %s, want timeout (%s)", result.ErrorCode, result.Error)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestVLESSProxyRealConnection(t *testing.T) {
	for _, transport := range []string{"tcp", "ws"} {
		t.Run(transport, func(t *testing.T) {
			proxyServer, err := testutil.StartLocalVLESS(testUUID, transport)
			if err != nil {
				t.Fatalf("start vless server: %v", err)
			}
			t.Cleanup(proxyServer.Close)
			httpServer, hits := newTestServer(t)

			linkText := fmt.Sprintf("vless://%s@127.0.0.1:%d?encryption=none&type=%s", testUUID, proxyServer.Port(), transport)
			if transport == "ws" {
				linkText += "&path=%2Fws&host=example.com"
			}
			node := mustParse(t, linkText)
			checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
			result := checker.Proxy(context.Background(), node)
			if !result.OK {
				t.Fatalf("vless %s proxy failed: %+v", transport, result)
			}
			if atomic.LoadInt32(hits) == 0 {
				t.Fatalf("test URL was not requested")
			}
		})
	}
}

func TestVMessProxyRealConnection(t *testing.T) {
	for _, transport := range []string{"tcp", "ws"} {
		t.Run(transport, func(t *testing.T) {
			proxyServer, err := testutil.StartLocalVMess(testUUID, transport)
			if err != nil {
				t.Fatalf("start vmess server: %v", err)
			}
			t.Cleanup(proxyServer.Close)
			httpServer, hits := newTestServer(t)

			payload := map[string]any{
				"v": "2", "ps": "local", "add": "127.0.0.1", "port": proxyServer.Port(),
				"id": testUUID, "aid": 0, "scy": "auto", "net": transport, "type": "none",
			}
			if transport == "ws" {
				payload["path"] = "/ws"
				payload["host"] = "example.com"
			}
			encoded, _ := json.Marshal(payload)
			node := mustParse(t, "vmess://"+base64.StdEncoding.EncodeToString(encoded))
			checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
			result := checker.Proxy(context.Background(), node)
			if !result.OK {
				t.Fatalf("vmess %s proxy failed: %+v", transport, result)
			}
			if atomic.LoadInt32(hits) == 0 {
				t.Fatalf("test URL was not requested")
			}
		})
	}
}

func TestProxyDoesNotFallBackToDirect(t *testing.T) {
	httpServer, hits := newTestServer(t)
	silent, err := testutil.StartSilent()
	if err != nil {
		t.Fatalf("start silent: %v", err)
	}
	t.Cleanup(silent.Close)
	node := mustParse(t, fmt.Sprintf("socks5://127.0.0.1:%d", silent.Port()))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 400*time.Millisecond)
	result := checker.Proxy(context.Background(), node)
	if result.OK {
		t.Fatalf("proxy must not fall back to direct")
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Fatalf("test URL was reached directly %d times", hits)
	}
}

func TestTCPConnectionRefused(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	node := mustParse(t, fmt.Sprintf("socks5://127.0.0.1:%d", port))
	checker := newTestChecker(t, "http://127.0.0.1:1", 1*time.Second, 1*time.Second)
	result := checker.TCP(context.Background(), node)
	if result.OK {
		t.Fatalf("TCP should fail")
	}
	if result.ErrorCode != CodeTCPFailed {
		t.Fatalf("code = %s, want tcp_failed", result.ErrorCode)
	}
}

func TestVLESSWebsocketTLSRealConnection(t *testing.T) {
	proxyServer, err := testutil.StartLocalVLESSTLS(testUUID, "ws")
	if err != nil {
		t.Fatalf("start vless tls server: %v", err)
	}
	t.Cleanup(proxyServer.Close)
	httpServer, hits := newTestServer(t)
	linkText := fmt.Sprintf("vless://%s@127.0.0.1:%d?encryption=none&security=tls&sni=example.com&allowInsecure=1&type=ws&path=%%2Fws&host=example.com",
		testUUID, proxyServer.Port())
	node := mustParse(t, linkText)
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("vless ws+tls proxy failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestVMessWebsocketTLSRealConnection(t *testing.T) {
	proxyServer, err := testutil.StartLocalVMessTLS(testUUID, "ws")
	if err != nil {
		t.Fatalf("start vmess tls server: %v", err)
	}
	t.Cleanup(proxyServer.Close)
	httpServer, hits := newTestServer(t)
	payload := map[string]any{
		"v": "2", "ps": "local-tls", "add": "127.0.0.1", "port": proxyServer.Port(),
		"id": testUUID, "aid": 0, "scy": "auto", "net": "ws", "type": "none",
		"host": "example.com", "path": "/ws", "tls": "tls", "sni": "example.com",
		"allowInsecure": true,
	}
	encoded, _ := json.Marshal(payload)
	node := mustParse(t, "vmess://"+base64.StdEncoding.EncodeToString(encoded))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("vmess ws+tls proxy failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestVMessURIProxyRealConnection(t *testing.T) {
	for _, transport := range []string{"tcp", "ws"} {
		t.Run(transport, func(t *testing.T) {
			proxyServer, err := testutil.StartLocalVMess(testUUID, transport)
			if err != nil {
				t.Fatalf("start vmess server: %v", err)
			}
			t.Cleanup(proxyServer.Close)
			httpServer, hits := newTestServer(t)

			linkText := fmt.Sprintf("vmess://%s@127.0.0.1:%d?type=%s&security=none&encryption=auto&packetEncoding=xudp",
				testUUID, proxyServer.Port(), transport)
			if transport == "ws" {
				linkText += "&path=%2Fws&host=example.com"
			}
			node := mustParse(t, linkText)
			checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
			result := checker.Proxy(context.Background(), node)
			if !result.OK {
				t.Fatalf("vmess uri %s proxy failed: %+v", transport, result)
			}
			if atomic.LoadInt32(hits) == 0 {
				t.Fatalf("test URL was not requested")
			}
		})
	}
}

func TestPrivateTargetsBlockedByDefault(t *testing.T) {
	checker, err := New("http://127.0.0.1:1", time.Second, time.Second)
	if err != nil {
		t.Fatalf("new checker: %v", err)
	}
	node := mustParse(t, "socks5://127.0.0.1:1080")
	result := checker.TCP(context.Background(), node)
	if result.OK {
		t.Fatalf("loopback TCP should be blocked")
	}
	if !strings.Contains(result.Error, "安全策略") {
		t.Fatalf("error should mention security policy: %+v", result)
	}
	proxyResult := checker.Proxy(context.Background(), node)
	if proxyResult.OK {
		t.Fatalf("loopback proxy should be blocked")
	}
	if !strings.Contains(proxyResult.Error, "安全策略") {
		t.Fatalf("proxy error should mention security policy: %+v", proxyResult)
	}
}

func TestShadowsocksProxyRealConnection(t *testing.T) {
	proxyServer, err := testutil.StartLocalShadowsocks("aes-128-gcm", "ss-password")
	if err != nil {
		t.Fatalf("start shadowsocks: %v", err)
	}
	t.Cleanup(proxyServer.Close)
	httpServer, hits := newTestServer(t)
	userinfo := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:ss-password"))
	node := mustParse(t, fmt.Sprintf("ss://%s@127.0.0.1:%d#ss", userinfo, proxyServer.Port()))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("ss proxy failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestHTTPProxyRealConnection(t *testing.T) {
	for _, withTLS := range []bool{false, true} {
		name := "http"
		if withTLS {
			name = "https"
		}
		t.Run(name, func(t *testing.T) {
			proxyServer, err := testutil.StartLocalHTTP("proxy-user", "proxy-pass", withTLS)
			if err != nil {
				t.Fatalf("start http proxy: %v", err)
			}
			t.Cleanup(proxyServer.Close)
			httpServer, hits := newTestServer(t)
			scheme := "http"
			query := ""
			if withTLS {
				scheme = "https"
				query = "?sni=example.com&allowInsecure=1"
			}
			node := mustParse(t, fmt.Sprintf("%s://proxy-user:proxy-pass@127.0.0.1:%d%s#proxy", scheme, proxyServer.Port(), query))
			checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
			result := checker.Proxy(context.Background(), node)
			if !result.OK {
				t.Fatalf("%s proxy failed: %+v", name, result)
			}
			if atomic.LoadInt32(hits) == 0 {
				t.Fatalf("test URL was not requested")
			}
		})
	}
}

func TestTrojanProxyRealConnection(t *testing.T) {
	proxyServer, err := testutil.StartLocalTrojan("trojan-password")
	if err != nil {
		t.Fatalf("start trojan: %v", err)
	}
	t.Cleanup(proxyServer.Close)
	httpServer, hits := newTestServer(t)
	node := mustParse(t, fmt.Sprintf("trojan://trojan-password@127.0.0.1:%d?security=tls&sni=example.com&allowInsecure=1#trojan", proxyServer.Port()))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("trojan proxy failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestAnyTLSProxyRealConnection(t *testing.T) {
	proxyServer, err := testutil.StartLocalAnyTLS("anytls-password")
	if err != nil {
		t.Fatalf("start anytls: %v", err)
	}
	t.Cleanup(proxyServer.Close)
	httpServer, hits := newTestServer(t)
	node := mustParse(t, fmt.Sprintf("anytls://anytls-password@127.0.0.1:%d?sni=example.com&allowInsecure=1#anytls", proxyServer.Port()))
	checker := newTestChecker(t, httpServer.URL, 2*time.Second, 5*time.Second)
	result := checker.Proxy(context.Background(), node)
	if !result.OK {
		t.Fatalf("anytls proxy failed: %+v", result)
	}
	if atomic.LoadInt32(hits) == 0 {
		t.Fatalf("test URL was not requested")
	}
}

func TestDialGuardReflectsAllowPrivateTargets(t *testing.T) {
	guarded, err := NewWithOptions(Options{TestURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("guarded checker: %v", err)
	}
	if !guarded.DialGuard() {
		t.Fatalf("default checker must report dial_guard=true")
	}
	unguarded, err := NewWithOptions(Options{TestURL: "http://127.0.0.1:1", AllowPrivateTargets: true})
	if err != nil {
		t.Fatalf("unguarded checker: %v", err)
	}
	if unguarded.DialGuard() {
		t.Fatalf("allow-private checker must report dial_guard=false")
	}
}
