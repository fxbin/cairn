// [INPUT]: 保留地址、非法地址和静态网页片段。
// [OUTPUT]: 验证取材边界与脚本过滤。
// [POS]: 全部离线。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package tools

import (
	"net/netip"
	"strings"
	"testing"
)

func TestDiscoveryPublicSource(t *testing.T) {
	for _, ip := range []string{"::1", "::ffff:127.0.0.1", "169.254.169.254", "127.0.0.1", "10.0.0.1", "192.168.1.2", "100.64.0.1", "198.18.1.1", "203.0.113.1", "224.0.0.1", "240.0.0.1"} {
		if publicIPv4(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	if !publicIPv4(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public IPv4 rejected")
	}
	for _, addr := range []string{"http://example.org", "https://user@example.org", "https://example.org?id=1", "https://example.org:8443", "https://localhost", "https://127.0.0.1"} {
		if _, e := PublicSource(t.Context(), addr); e == nil {
			t.Fatal(addr)
		}
	}
	raw, e := sourceHTML([]byte("<head><title>忽略</title></head><script>忽略</script><nav>忽略</nav><p>实测 &amp; 反馈</p>"))
	if e != nil || strings.TrimSpace(string(raw)) != "实测 & 反馈" {
		t.Fatal(string(raw), e)
	}
}
