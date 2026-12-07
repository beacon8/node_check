//go:build with_utls

package probe

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"nodecheck/internal/link"
)

// Reality 依赖 sing-box 的 with_utls 构建标签。该用例在带标签的测试中确认
// 代理配置可以创建并启动，不会出现 “uTLS ... not included in this build”。
func TestRealityConfigBuildsWithUTLS(t *testing.T) {
	publicKey := base64.RawURLEncoding.EncodeToString([]byte("01234567890123456789012345678901"))
	rawLink := fmt.Sprintf("vless://b831381d-6324-4d53-ad4f-8cda48b30811@127.0.0.1:1?encryption=none&security=reality&sni=www.example.com&fp=chrome&pbk=%s&sid=abcd&type=tcp&flow=xtls-rprx-vision", publicKey)
	node, parseErr := link.Parse(1, rawLink)
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	boxInstance, err := newProxyBox(node.Outbound)
	if err != nil {
		if strings.Contains(err.Error(), "uTLS") {
			t.Fatalf("binary built without with_utls: %v", err)
		}
		t.Fatalf("create reality box: %v", err)
	}
	defer boxInstance.Close()
	if err = boxInstance.Start(); err != nil {
		if strings.Contains(err.Error(), "uTLS") {
			t.Fatalf("binary built without with_utls: %v", err)
		}
		t.Fatalf("start reality box: %v", err)
	}
}
