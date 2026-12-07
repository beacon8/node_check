package link

import (
	"strings"

	"github.com/sagernet/sing-box/option"
)

func parseSOCKS5(index int, raw string) (*Node, *ParseError) {
	u, parseErr := parseURL(raw)
	if parseErr != nil {
		return nil, parseErr
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != ProtocolSOCKS5 && scheme != "socks" {
		return nil, errInvalid("SOCKS 链接协议无效")
	}
	host, port, portErr := parseServerPort(u.Hostname(), u.Port())
	if portErr != nil {
		return nil, portErr
	}
	username := ""
	password := ""
	hasCredential := false
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
		hasCredential = username != "" || password != ""
	}
	if password != "" && username == "" {
		return nil, errInvalid("SOCKS5 密码缺少用户名")
	}

	name := sanitizeName(u.Fragment, username, password)
	outboundOptions := &option.SOCKSOutboundOptions{
		ServerOptions: option.ServerOptions{
			Server:     host,
			ServerPort: port,
		},
		Version:  "5",
		Username: username,
		Password: password,
	}
	return &Node{
		Index:     index,
		Protocol:  ProtocolSOCKS5,
		Transport: "tcp",
		Security:  "none",
		Name:      name,
		Server:    host,
		Port:      port,
		Redacted:  buildRedacted(ProtocolSOCKS5, host, port, hasCredential),
		Outbound: option.Outbound{
			Type:    "socks",
			Tag:     "proxy",
			Options: outboundOptions,
		},
		Raw:     raw,
		secrets: []string{username, password},
	}, nil
}
