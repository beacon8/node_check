package probe

import (
	"context"
	"sync"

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
	"github.com/sagernet/sing-box/protocol/http"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/shadowsocks"
	"github.com/sagernet/sing-box/protocol/socks"
	"github.com/sagernet/sing-box/protocol/trojan"
	"github.com/sagernet/sing-box/protocol/tuic"
	"github.com/sagernet/sing-box/protocol/vless"
	"github.com/sagernet/sing-box/protocol/vmess"
)

var (
	singboxOnce    sync.Once
	singboxBaseCtx context.Context
)

// singboxBaseContext 构建最小 sing-box registry 上下文：
// 只注册首版用到的 vless / vmess / socks outbound 和本地 DNS，避免引入完整发行版依赖。
func singboxBaseContext() context.Context {
	singboxOnce.Do(func() {
		inboundRegistry := inbound.NewRegistry()
		outboundRegistry := outbound.NewRegistry()
		vless.RegisterOutbound(outboundRegistry)
		vmess.RegisterOutbound(outboundRegistry)
		socks.RegisterOutbound(outboundRegistry)
		shadowsocks.RegisterOutbound(outboundRegistry)
		http.RegisterOutbound(outboundRegistry)
		trojan.RegisterOutbound(outboundRegistry)
		anytls.RegisterOutbound(outboundRegistry)
		hysteria2.RegisterOutbound(outboundRegistry)
		tuic.RegisterOutbound(outboundRegistry)
		endpointRegistry := endpoint.NewRegistry()
		dnsRegistry := dns.NewTransportRegistry()
		local.RegisterTransport(dnsRegistry)
		serviceRegistry := service.NewRegistry()
		certRegistry := certificate.NewRegistry()
		singboxBaseCtx = box.Context(context.Background(),
			inboundRegistry,
			outboundRegistry,
			endpointRegistry,
			dnsRegistry,
			serviceRegistry,
			certRegistry,
		)
	})
	return singboxBaseCtx
}

// newProxyBox 为单个节点创建独立 box。路由 final 固定为该节点 outbound，
// 配置中不存在 direct 兜底，确保代理失败时不会回退直连。
func newProxyBox(nodeOutbound option.Outbound) (*box.Box, error) {
	return box.New(box.Options{
		Context: singboxBaseContext(),
		Options: option.Options{
			Log:       &option.LogOptions{Disabled: true},
			Outbounds: []option.Outbound{nodeOutbound},
			Route:     &option.RouteOptions{Final: "proxy"},
		},
	})
}
