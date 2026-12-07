package link

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
)

const testUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

func TestParseVLESS(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantName    string
		wantTLS     bool
		wantReality bool
		wantType    string
	}{
		{
			name:     "tcp tls",
			raw:      "vless://" + testUUID + "@example.com:443?encryption=none&security=tls&sni=example.com&type=tcp#HK-1",
			wantName: "HK-1",
			wantTLS:  true,
			wantType: "tcp",
		},
		{
			name:     "ws tls",
			raw:      "vless://" + testUUID + "@example.com:8443?encryption=none&security=tls&sni=cdn.example.com&type=ws&host=cdn.example.com&path=%2Fws#HK-WS",
			wantName: "HK-WS",
			wantTLS:  true,
			wantType: "ws",
		},
		{
			name:        "reality vision",
			raw:         "vless://" + testUUID + "@192.0.2.10:443?encryption=none&security=reality&sni=www.example.com&fp=chrome&pbk=testPublicKey&sid=ab12&type=tcp&flow=xtls-rprx-vision#JP-Reality",
			wantName:    "JP-Reality",
			wantTLS:     true,
			wantReality: true,
			wantType:    "tcp",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node, parseErr := Parse(1, tc.raw)
			if parseErr != nil {
				t.Fatalf("Parse() error = %v", parseErr)
			}
			if node.Protocol != ProtocolVLESS {
				t.Fatalf("protocol = %s", node.Protocol)
			}
			if node.Name != tc.wantName {
				t.Fatalf("name = %q, want %q", node.Name, tc.wantName)
			}
			if strings.Contains(node.Redacted, testUUID) {
				t.Fatalf("redacted input leaks UUID: %s", node.Redacted)
			}
			if !strings.Contains(node.Redacted, "example.com") && !strings.Contains(node.Redacted, "192.0.2.10") {
				t.Fatalf("redacted input missing endpoint: %s", node.Redacted)
			}
			options, ok := node.Outbound.Options.(*option.VLESSOutboundOptions)
			if !ok {
				t.Fatalf("unexpected outbound options type %T", node.Outbound.Options)
			}
			if (options.TLS != nil) != tc.wantTLS {
				t.Fatalf("TLS present = %v, want %v", options.TLS != nil, tc.wantTLS)
			}
			if tc.wantReality && (options.TLS.Reality == nil || !options.TLS.Reality.Enabled) {
				t.Fatalf("reality options missing")
			}
			if tc.wantType == "ws" {
				if options.Transport == nil || options.Transport.Type != "ws" {
					t.Fatalf("ws transport missing: %+v", options.Transport)
				}
				if got := options.Transport.WebsocketOptions.Headers["Host"]; len(got) != 1 || got[0] != "cdn.example.com" {
					t.Fatalf("ws Host header = %v", got)
				}
			}
			if node.Port != 443 && node.Port != 8443 {
				t.Fatalf("port = %d", node.Port)
			}
		})
	}
}

func TestParseVMess(t *testing.T) {
	payload := map[string]any{
		"v":    "2",
		"ps":   "US-1",
		"add":  "example.com",
		"port": "443",
		"id":   testUUID,
		"aid":  "0",
		"scy":  "auto",
		"net":  "ws",
		"type": "none",
		"host": "cdn.example.com",
		"path": "/ray",
		"tls":  "tls",
		"sni":  "cdn.example.com",
	}
	encoded, _ := json.Marshal(payload)
	raw := "vmess://" + base64.StdEncoding.EncodeToString(encoded)
	node, parseErr := Parse(2, raw)
	if parseErr != nil {
		t.Fatalf("Parse() error = %v", parseErr)
	}
	if node.Protocol != ProtocolVMess || node.Port != 443 || node.Server != "example.com" {
		t.Fatalf("node = %+v", node)
	}
	if node.Name != "US-1" {
		t.Fatalf("name = %q", node.Name)
	}
	if strings.Contains(node.Redacted, testUUID) {
		t.Fatalf("redacted leaks UUID: %s", node.Redacted)
	}
	options, ok := node.Outbound.Options.(*option.VMessOutboundOptions)
	if !ok {
		t.Fatalf("unexpected options %T", node.Outbound.Options)
	}
	if options.Security != "auto" || options.Transport == nil || options.Transport.Type != "ws" {
		t.Fatalf("vmess options = %+v", options)
	}
}

func TestParseVMessUnpaddedURLBase64(t *testing.T) {
	payload := `{"add":"192.0.2.20","port":8080,"id":"` + testUUID + `","aid":0,"net":"tcp","tls":""}`
	raw := "vmess://" + base64.RawURLEncoding.EncodeToString([]byte(payload))
	node, parseErr := Parse(3, raw)
	if parseErr != nil {
		t.Fatalf("Parse() error = %v", parseErr)
	}
	if node.Port != 8080 || node.Server != "192.0.2.20" {
		t.Fatalf("node = %+v", node)
	}
}

func TestParseSOCKS5(t *testing.T) {
	node, parseErr := Parse(4, "socks5://demo:p%40ssword@127.0.0.1:1080#Local")
	if parseErr != nil {
		t.Fatalf("Parse() error = %v", parseErr)
	}
	if node.Protocol != ProtocolSOCKS5 || node.Server != "127.0.0.1" || node.Port != 1080 {
		t.Fatalf("node = %+v", node)
	}
	if strings.Contains(node.Redacted, "p@ssword") || strings.Contains(node.Redacted, "demo") {
		t.Fatalf("redacted leaks credentials: %s", node.Redacted)
	}
	options, ok := node.Outbound.Options.(*option.SOCKSOutboundOptions)
	if !ok {
		t.Fatalf("unexpected options %T", node.Outbound.Options)
	}
	if options.Username != "demo" || options.Password != "p@ssword" || options.Version != "5" {
		t.Fatalf("socks options = %+v", options)
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantCode string
	}{
		{"bare ip port", "1.2.3.4:443", CodeInvalidLink},
		{"bare domain port", "example.com:443", CodeInvalidLink},
		{"unsupported protocol", "foo://example.com:80", CodeUnsupportedProtocol},
		{"ss plugin unsupported", "ss://YWVzLTEyOC1nY206cGFzcw@example.com:8388?plugin=obfs-local", CodeInvalidLink},
		{"trojan missing password", "trojan://example.com:443", CodeInvalidLink},
		{"empty", "   ", CodeInvalidLink},
		{"vless missing uuid", "vless://example.com:443?security=tls", CodeInvalidLink},
		{"vless bad uuid", "vless://not-a-uuid@example.com:443", CodeInvalidLink},
		{"vless missing port", "vless://" + testUUID + "@example.com", CodeInvalidLink},
		{"vless bad port", "vless://" + testUUID + "@example.com:70000", CodeInvalidLink},
		{"vless unsupported transport", "vless://" + testUUID + "@example.com:443?type=kcp", CodeInvalidLink},
		{"vless reality missing pbk", "vless://" + testUUID + "@example.com:443?security=reality&sni=x.com", CodeInvalidLink},
		{"vmess invalid base64", "vmess://!!!!", CodeInvalidLink},
		{"vmess missing port", "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"example.com","id":"`+testUUID+`"}`)), CodeInvalidLink},
		{"socks missing port", "socks5://127.0.0.1", CodeInvalidLink},
		{"socks password without user", "socks5://:pass@127.0.0.1:1080", CodeInvalidLink},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, parseErr := Parse(1, tc.raw)
			if parseErr == nil {
				t.Fatalf("expected error")
			}
			if parseErr.Code != tc.wantCode {
				t.Fatalf("code = %s, want %s (message: %s)", parseErr.Code, tc.wantCode, parseErr.Message)
			}
			if strings.Contains(parseErr.Message, testUUID) {
				t.Fatalf("error leaks UUID: %s", parseErr.Message)
			}
			if strings.Contains(parseErr.Message, "p@ssword") {
				t.Fatalf("error leaks password: %s", parseErr.Message)
			}
		})
	}
}

func TestNodeSanitize(t *testing.T) {
	node, err := Parse(1, "vless://"+testUUID+"@example.com:443?security=tls#secret-"+testUUID)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	message := node.Sanitize("dial failed for vless://" + testUUID + "@example.com:443 and uuid " + testUUID)
	if strings.Contains(message, testUUID) {
		t.Fatalf("sanitize leaked UUID: %s", message)
	}
	if !strings.Contains(message, "<redacted>") {
		t.Fatalf("sanitize did not mask link: %s", message)
	}
}

func TestParseVMessURIFormat(t *testing.T) {
	raw := "vmess://" + testUUID + "@example.com:20523?type=ws&security=tls&encryption=auto&sni=cdn.example.com&host=cdn.example.com&path=%2Fws&packetEncoding=xudp#US-0726"
	node, parseErr := Parse(6, raw)
	if parseErr != nil {
		t.Fatalf("Parse() error = %v", parseErr)
	}
	if node.Protocol != ProtocolVMess || node.Server != "example.com" || node.Port != 20523 {
		t.Fatalf("node = %+v", node)
	}
	if node.Name != "US-0726" {
		t.Fatalf("name = %q", node.Name)
	}
	if strings.Contains(node.Redacted, testUUID) {
		t.Fatalf("redacted leaks UUID: %s", node.Redacted)
	}
	options, ok := node.Outbound.Options.(*option.VMessOutboundOptions)
	if !ok {
		t.Fatalf("unexpected options %T", node.Outbound.Options)
	}
	if options.Security != "auto" || options.PacketEncoding != "xudp" {
		t.Fatalf("options = %+v", options)
	}
	if options.TLS == nil || !options.TLS.Enabled || options.TLS.ServerName != "cdn.example.com" {
		t.Fatalf("tls = %+v", options.TLS)
	}
	if options.Transport == nil || options.Transport.Type != "ws" {
		t.Fatalf("transport = %+v", options.Transport)
	}
	if got := options.Transport.WebsocketOptions.Headers["Host"]; len(got) != 1 || got[0] != "cdn.example.com" {
		t.Fatalf("ws host = %v", got)
	}
}

func TestParseVMessURIReality(t *testing.T) {
	publicKey := base64.RawURLEncoding.EncodeToString([]byte("01234567890123456789012345678901"))
	raw := "vmess://" + testUUID + "@example.com:443?type=tcp&security=reality&sni=www.example.com&fp=chrome&pbk=" + publicKey + "&sid=ab12&encryption=auto#Reality"
	node, parseErr := Parse(7, raw)
	if parseErr != nil {
		t.Fatalf("Parse() error = %v", parseErr)
	}
	options := node.Outbound.Options.(*option.VMessOutboundOptions)
	if options.TLS == nil || options.TLS.Reality == nil || !options.TLS.Reality.Enabled {
		t.Fatalf("reality options missing: %+v", options.TLS)
	}
	if options.TLS.Reality.PublicKey != publicKey {
		t.Fatalf("public key mismatch")
	}
}

func TestParseVMessURIRejects(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"missing uuid", "vmess://example.com:443?type=tcp"},
		{"invalid uuid", "vmess://not-a-uuid@example.com:443"},
		{"password", "vmess://" + testUUID + ":pass@example.com:443"},
		{"bad packet encoding", "vmess://" + testUUID + "@example.com:443?packetEncoding=uot-v2"},
		{"bad cipher", "vmess://" + testUUID + "@example.com:443?encryption=rc4"},
		{"reality missing pbk", "vmess://" + testUUID + "@example.com:443?security=reality&sni=x.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, parseErr := Parse(1, tc.raw)
			if parseErr == nil {
				t.Fatalf("expected error")
			}
			if parseErr.Code != CodeInvalidLink {
				t.Fatalf("code = %s", parseErr.Code)
			}
		})
	}
}

func TestParseShadowsocks(t *testing.T) {
	userinfo := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:test-password"))
	for name, raw := range map[string]string{
		"sip002": "ss://" + userinfo + "@example.com:8388#SS-1",
		"legacy": "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:test-password@example.com:8388")) + "#SS-2",
	} {
		t.Run(name, func(t *testing.T) {
			node, parseErr := Parse(1, raw)
			if parseErr != nil {
				t.Fatalf("parse: %v", parseErr)
			}
			if node.Protocol != ProtocolShadowsocks || node.Server != "example.com" || node.Port != 8388 {
				t.Fatalf("node = %+v", node)
			}
			options, ok := node.Outbound.Options.(*option.ShadowsocksOutboundOptions)
			if !ok {
				t.Fatalf("options = %T", node.Outbound.Options)
			}
			if options.Method != "aes-128-gcm" || options.Password != "test-password" {
				t.Fatalf("options = %+v", options)
			}
			if strings.Contains(node.Redacted, "test-password") {
				t.Fatalf("redacted leaks password: %s", node.Redacted)
			}
		})
	}
}

func TestParseHTTPAndHTTPS(t *testing.T) {
	cases := []struct {
		raw      string
		protocol string
		tls      bool
		user     string
		pass     string
	}{
		{"http://example.com:8080", ProtocolHTTP, false, "", ""},
		{"http://user:p%40ss@example.com:8080#HTTP", ProtocolHTTP, false, "user", "p@ss"},
		{"https://example.com:8443?sni=proxy.example.com&allowInsecure=1", ProtocolHTTPS, true, "", ""},
	}
	for _, tc := range cases {
		node, parseErr := Parse(1, tc.raw)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", tc.raw, parseErr)
		}
		if node.Protocol != tc.protocol || node.Security != map[bool]string{true: "tls", false: "none"}[tc.tls] {
			t.Fatalf("node = %+v", node)
		}
		options, ok := node.Outbound.Options.(*option.HTTPOutboundOptions)
		if !ok {
			t.Fatalf("options = %T", node.Outbound.Options)
		}
		if (options.TLS != nil) != tc.tls {
			t.Fatalf("tls = %+v", options.TLS)
		}
		if options.Username != tc.user || options.Password != tc.pass {
			t.Fatalf("credentials = %q/%q", options.Username, options.Password)
		}
	}
}

func TestParseTrojanAnyTLSHysteria2TUIC(t *testing.T) {
	trojan, parseErr := Parse(1, "trojan://p%40ss@example.com:443?security=tls&sni=example.com&type=ws&path=%2Fws#T")
	if parseErr != nil {
		t.Fatalf("trojan: %v", parseErr)
	}
	if trojan.Protocol != ProtocolTrojan || trojan.Security != "tls" || trojan.Transport != "ws" {
		t.Fatalf("trojan node = %+v", trojan)
	}
	if _, ok := trojan.Outbound.Options.(*option.TrojanOutboundOptions); !ok {
		t.Fatalf("trojan options = %T", trojan.Outbound.Options)
	}

	anytls, parseErr := Parse(2, "anytls://p%40ss@example.com:443?sni=example.com&allowInsecure=1#A")
	if parseErr != nil {
		t.Fatalf("anytls: %v", parseErr)
	}
	if anytls.Protocol != ProtocolAnyTLS || !anytls.Outbound.Options.(*option.AnyTLSOutboundOptions).TLS.Enabled {
		t.Fatalf("anytls node = %+v", anytls)
	}

	hy2, parseErr := Parse(3, "hysteria2://p%40ss@example.com:443?sni=example.com&insecure=1#H")
	if parseErr != nil {
		t.Fatalf("hysteria2: %v", parseErr)
	}
	if hy2.Protocol != ProtocolHysteria2 || !hy2.UDPOnly {
		t.Fatalf("hysteria2 node = %+v", hy2)
	}
	if _, ok := hy2.Outbound.Options.(*option.Hysteria2OutboundOptions); !ok {
		t.Fatalf("hysteria2 options = %T", hy2.Outbound.Options)
	}

	tuic, parseErr := Parse(4, "tuic://"+testUUID+":pass@example.com:443?congestion_control=bbr&sni=example.com#TUIC")
	if parseErr != nil {
		t.Fatalf("tuic: %v", parseErr)
	}
	if tuic.Protocol != ProtocolTUIC || !tuic.UDPOnly {
		t.Fatalf("tuic node = %+v", tuic)
	}
	if _, ok := tuic.Outbound.Options.(*option.TUICOutboundOptions); !ok {
		t.Fatalf("tuic options = %T", tuic.Outbound.Options)
	}
}
