package link

import (
	"regexp"
	"strings"
)

var shareLinkPattern = regexp.MustCompile(`(?i)\b(vless|vmess|socks5|socks|ss|shadowsocks|http|https|trojan|anytls|hysteria2|hy2|tuic)://\S+`)

// Sanitize 从错误信息中移除原始链接、UUID、密码等敏感内容，并限制长度。
// 所有对外错误信息必须经过此方法。
func (n *Node) Sanitize(text string) string {
	if text == "" {
		return ""
	}
	if n != nil {
		if n.Raw != "" {
			text = strings.ReplaceAll(text, n.Raw, "<redacted-link>")
		}
		for _, secret := range n.secrets {
			if len(secret) >= 4 {
				text = strings.ReplaceAll(text, secret, "***")
			}
		}
	}
	text = shareLinkPattern.ReplaceAllString(text, "$1://<redacted>")
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

// SanitizeText 用于没有节点上下文时的兜底脱敏（例如只拿到了原始输入）。
func SanitizeText(text string) string {
	return shareLinkPattern.ReplaceAllString(text, "$1://<redacted>")
}
