package capability

import "testing"

func TestAgentSetAndSupports(t *testing.T) {
	set := Snapshot()
	if set.SingBoxVersion != SingBoxVersion {
		t.Fatalf("sing-box version = %q", set.SingBoxVersion)
	}
	if set.DialGuard {
		t.Fatalf("base capability snapshot must fail closed (dial_guard=false)")
	}
	if _, ok := set.Protocols["vless"]; !ok {
		t.Fatalf("vless missing")
	}
	if !Supports(set.Protocols, "vless", "ws", "tls") {
		t.Fatalf("vless ws+tls should be supported")
	}
	if !Supports(set.Protocols, "vless", "tcp", "reality") {
		t.Fatalf("vless reality should be supported")
	}
	if Supports(set.Protocols, "vless", "kcp", "none") {
		t.Fatalf("vless kcp should not be supported")
	}
	if !Supports(set.Protocols, "socks5", "", "") {
		t.Fatalf("socks5 defaults should be supported")
	}
	if Supports(set.Protocols, "trojan", "tcp", "reality") {
		t.Fatalf("trojan reality should not be supported")
	}
	if !Supports(set.Protocols, "hysteria2", "udp", "tls") {
		t.Fatalf("hysteria2 udp+tls should be supported")
	}
	if set.Protocols["hysteria2"].TCPApplicable {
		t.Fatalf("hysteria2 must not be TCP-applicable")
	}
}

func TestFormatsHaveExamples(t *testing.T) {
	for _, format := range Formats() {
		if format.Protocol == "" || format.Variant == "" || format.Example == "" {
			t.Errorf("incomplete format: %+v", format)
		}
		if format.Status == "" {
			t.Errorf("format %s missing status", format.Variant)
		}
	}
}
