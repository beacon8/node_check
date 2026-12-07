package probe

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultDNSServer 是检测时解析节点入口域名使用的 DNS。
	DefaultDNSServer = "223.5.5.5"
	defaultDNSTTL    = 5 * time.Minute
)

type dnsCacheEntry struct {
	ip      string
	expires time.Time
}

// entryResolver 负责解析节点入口域名，带进程内短缓存，避免每次检测都重新查询。
type entryResolver struct {
	server   string // host:port
	ttl      time.Duration
	resolver *net.Resolver

	mu    sync.Mutex
	cache map[string]dnsCacheEntry
}

func newEntryResolver(server string) (*entryResolver, error) {
	addr, err := normalizeDNSAddress(server)
	if err != nil {
		return nil, err
	}
	instance := &entryResolver{
		server: addr,
		ttl:    defaultDNSTTL,
		cache:  make(map[string]dnsCacheEntry),
	}
	instance.resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			dialer := &net.Dialer{Timeout: 5 * time.Second}
			return dialer.DialContext(ctx, "udp", instance.server)
		},
	}
	return instance, nil
}

func normalizeDNSAddress(server string) (string, error) {
	server = strings.TrimSpace(server)
	if server == "" {
		server = DefaultDNSServer
	}
	if host, port, err := net.SplitHostPort(server); err == nil {
		if net.ParseIP(host) == nil {
			return "", fmt.Errorf("DNS 地址必须是 IP，如 223.5.5.5")
		}
		parsedPort, portErr := strconv.Atoi(port)
		if portErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", fmt.Errorf("DNS 端口无效")
		}
		return net.JoinHostPort(host, strconv.Itoa(parsedPort)), nil
	}
	if net.ParseIP(server) == nil {
		return "", fmt.Errorf("DNS 地址必须是 IP，如 223.5.5.5")
	}
	return net.JoinHostPort(server, "53"), nil
}

// resolve 返回入口域名对应的 IP，优先 IPv4；IP 字面量直接返回。
func (r *entryResolver) resolve(ctx context.Context, host string) (string, error) {
	host = strings.TrimSpace(host)
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), nil
	}
	now := time.Now()
	r.mu.Lock()
	if entry, ok := r.cache[host]; ok && now.Before(entry.expires) {
		r.mu.Unlock()
		return entry.ip, nil
	}
	r.mu.Unlock()

	addresses, err := r.resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return "", err
	}
	if len(addresses) == 0 {
		return "", fmt.Errorf("DNS 未返回地址")
	}
	selected := addresses[0].IP.String()
	for _, address := range addresses {
		if address.IP.To4() != nil {
			selected = address.IP.String()
			break
		}
	}
	r.mu.Lock()
	r.cache[host] = dnsCacheEntry{ip: selected, expires: now.Add(r.ttl)}
	r.mu.Unlock()
	return selected, nil
}

func (r *entryResolver) invalidate(host string) {
	r.mu.Lock()
	delete(r.cache, host)
	r.mu.Unlock()
}
