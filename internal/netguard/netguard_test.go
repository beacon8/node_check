package netguard

import (
	"errors"
	"net/netip"
	"testing"
)

func mustAddr(t *testing.T, raw string) netip.Addr {
	t.Helper()
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		t.Fatalf("parse addr %s: %v", raw, err)
	}
	return addr
}

func TestIsDisallowed(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1",
		"192.0.2.10", "198.51.100.10", "203.0.113.10",
		"::1", "::", "fe80::1", "fc00::1", "2001:db8::1",
		"::ffff:127.0.0.1", "64:ff9b::a00:1",
	}
	for _, raw := range blocked {
		addr := mustAddr(t, raw)
		if !IsDisallowed(addr) {
			t.Errorf("IsDisallowed(%s) = false, want true", raw)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"}
	for _, raw := range allowed {
		addr := mustAddr(t, raw)
		if IsDisallowed(addr) {
			t.Errorf("IsDisallowed(%s) = true, want false", raw)
		}
	}
}

func TestCheckHostAndResolved(t *testing.T) {
	if err := CheckHost("example.com", false); err != nil {
		t.Fatalf("domain should pass literal check: %v", err)
	}
	if err := CheckHost("127.0.0.1", false); !errors.Is(err, ErrBlockedTarget) {
		t.Fatalf("loopback err = %v, want blocked", err)
	}
	if err := CheckHost("127.0.0.1", true); err != nil {
		t.Fatalf("allowPrivate should pass: %v", err)
	}
	if err := CheckIPString("10.1.2.3", false); !errors.Is(err, ErrBlockedTarget) {
		t.Fatalf("private resolved err = %v, want blocked", err)
	}
	if err := CheckIPString("1.1.1.1", false); err != nil {
		t.Fatalf("public resolved should pass: %v", err)
	}
}
