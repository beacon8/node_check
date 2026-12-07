// Package netguard 统一拒绝可能造成 SSRF 的拨号目标。
//
// 规则面向“节点入口地址”：节点链接由第三方提交，Agent 会主动拨号。
// 因此必须拒绝私网、回环、链路本地、元数据地址、组播和保留/文档地址。
// 受控测试通过 AllowPrivate 显式放开，默认生产路径绝不放开。
package netguard

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// ErrBlockedTarget 是目标被安全策略拒绝时的哨兵错误。
var ErrBlockedTarget = fmt.Errorf("目标地址被安全策略拒绝")

var blockedPrefixes = mustPrefixes(
	// IPv4 特殊用途与私网。
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10", // CGNAT
	"127.0.0.0/8",
	"169.254.0.0/16", // 链路本地，含云元数据 169.254.169.254
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.88.99.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"255.255.255.255/32",
	// IPv6 特殊用途。
	"::/128",
	"::1/128",
	"64:ff9b::/96", // NAT64，可能映射到内网
	"100::/64",
	"2001:db8::/32",
	"2002::/16", // 6to4
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
)

func mustPrefixes(values ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			panic(err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes
}

// IsDisallowed 判断一个 IP 是否不能作为节点拨号目标。
// IPv4-mapped IPv6 会先还原为 IPv4 再判断。
func IsDisallowed(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// CheckIPString 校验已解析的 IP 字符串。allowPrivate=true 时放行（仅受控测试）。
func CheckIPString(raw string, allowPrivate bool) error {
	if allowPrivate {
		return nil
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: 无法识别的 IP 地址", ErrBlockedTarget)
	}
	if IsDisallowed(addr) {
		return fmt.Errorf("%w: %s 属于私网/回环/链路本地/保留地址", ErrBlockedTarget, addr.String())
	}
	return nil
}

// CheckHost 对字面量 IP 做校验；域名留给 DNS 解析后的 CheckIPString 校验。
// 这样既能拒绝明显的 127.0.0.1/10.x，也能在解析后阻止 DNS rebinding。
func CheckHost(host string, allowPrivate bool) error {
	if allowPrivate {
		return nil
	}
	trimmed := strings.Trim(strings.TrimSpace(host), "[]")
	if trimmed == "" {
		return fmt.Errorf("%w: 缺少目标地址", ErrBlockedTarget)
	}
	// 只有字面量 IP 才能在这里判断；域名在解析后必须再次调用 CheckIPString。
	if _, err := netip.ParseAddr(trimmed); err != nil {
		return nil
	}
	return CheckIPString(trimmed, allowPrivate)
}

// CheckDialAddress 校验 host:port 形式的拨号地址中的 host。
func CheckDialAddress(address string, allowPrivate bool) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: 拨号地址格式无效", ErrBlockedTarget)
	}
	return CheckHost(host, allowPrivate)
}
