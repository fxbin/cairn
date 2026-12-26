// [INPUT]: 用户指定的公开 HTTPS 地址。
// [OUTPUT]: 单次无凭据请求得到的有界文本或 HTML 正文。
// [POS]: 仅供应用层显式取材。禁止代理、跳转、内网和工具自动发现。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Author: fxbin
package tools

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var errPublicSource = errors.New("仅支持可直接访问的公开 HTTPS 文本页面，地址不能携带参数或凭据")

// publicIPv4 仅放行公开单播。额外排除共享、协议保留、文档和基准测试地址。
func publicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, block := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return true
}

// dialPublicSource 在实际建连时解析一次，直接拨已核对的地址。TLS 仍验证原主机名。
func dialPublicSource(ctx context.Context, _, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, errPublicSource
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return nil, errPublicSource
	}
	for _, ip := range ips {
		if !publicIPv4(ip) {
			return nil, errPublicSource
		}
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp4", net.JoinHostPort(ips[0].String(), port))
}

// PublicSource 只读取用户明确指定的一个地址。不跟随正文链接，不保留会话。
func PublicSource(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Host != u.Hostname() || u.User != nil || strings.ContainsAny(address, "?#") || !strings.Contains(u.Hostname(), ".") {
		return nil, errPublicSource
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errPublicSource
	}
	client := http.Client{Timeout: WebFetchTimeout, Transport: &http.Transport{DialContext: dialPublicSource, DisableKeepAlives: true, MaxResponseHeaderBytes: WebFetchMaxBytes}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errPublicSource
	}
	defer resp.Body.Close()
	format, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, errPublicSource
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, WebFetchMaxBytes+1))
	if err != nil || len(raw) > WebFetchMaxBytes || !utf8.Valid(raw) {
		return nil, errors.New("网页须为不超过 256 KiB 的 UTF-8 文本")
	}
	switch format {
	case "text/plain", "text/markdown", "application/json", "text/csv":
		return raw, nil
	case "text/html":
		return sourceHTML(raw)
	default:
		return nil, errPublicSource
	}
}

// sourceHTML 只抽取静态文本节点。丢弃脚本、样式、导航和表单。
func sourceHTML(raw []byte) ([]byte, error) {
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, errPublicSource
	}
	var out bytes.Buffer
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "head", "script", "style", "noscript", "nav", "form", "svg", "template", "iframe":
				return
			}
		}
		if n.Type == html.TextNode {
			out.WriteString(n.Data)
			out.WriteByte(' ')
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return out.Bytes(), nil
}
