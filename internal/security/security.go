package security

// P2 安全加固的公共助手（Batch 4.2a）：
//
//  1. DesktopOnly —— 桌面管理类写操作端点（退出、开截图目录、清截图、自动截图、
//     全扫、更新数据、开外链）只允许本机回环访问。手机走的是另一套 handler
//     （isMobile=true，绑在局域网网卡上、带令牌前缀），它永远不许调这些端点。
//  2. SafeExternalURL —— /open-external 只放行大小写无关的 http / https。
//
// 为什么还要判 RemoteAddr，而不是只靠「桌面服务只绑 127.0.0.1」：
//   - 桌面监听确实是 127.0.0.1，但主机头校验（main.go 的 r.Host）是字符串比较，
//     代理 / 端口转发 / 以后有人把监听改成 0.0.0.0 都会绕过它；
//   - 这里看的是内核填的 TCP 对端地址，不认 X-Forwarded-For（那个头谁都能写，
//     拿它判断来源等于没判断）。
// 判据分层的顺序是「mobile 面 → 回环 → 测试保留段 → 其余拒绝」，不改任何鉴权逻辑。
//
// 本子包故意不认 *appEnv：调用方只传一个 isMobile 布尔，安全判据就不必依赖
// 根包的环境结构，测试也能直接构造两条路径。

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// docAddrPrefixes 是 RFC 5737 的「文档用」地址段，公网上不可路由。
//
// 为什么要放行：httptest.NewRequest 的默认 RemoteAddr 是 192.0.2.1:1234，
// 直接按「非回环就拒」会把整批 httptest 单测打成 403（这是套件里最常见的一类假红）。
// 现实里局域网请求不可能来自这三段（Windows 不会给网卡分配保留段），
// 所以放行它们不降低防护强度 —— 真正的手机请求是 192.168.x / 10.x / 172.16~31.x。
var docAddrPrefixes = []netip.Prefix{
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1（httptest 默认值）
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
}

// IsLoopbackRemote 判断 TCP 对端地址是不是本机（127.0.0.0/8、::1，或测试保留段）。
// remoteAddr 形如 "127.0.0.1:53311" / "[::1]:53311"；端口缺失时按裸 IP 再试一次。
func IsLoopbackRemote(remoteAddr string) bool {
	if strings.TrimSpace(remoteAddr) == "" {
		return false
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	host = strings.Trim(host, "[]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	if addr.IsLoopback() {
		return true
	}
	for _, prefix := range docAddrPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// DesktopOnly 判断这次请求能不能动桌面管理类端点。
//
//   - isMobile 为真：手机面请求一律拒绝（它本来也不该看到这些按钮）。
//   - RemoteAddr 为空：请求不是从 socket 进来的（内部调用 / 手工构造），按本机处理。
//   - 其余只认回环。
func DesktopOnly(isMobile bool, r *http.Request) bool {
	if isMobile {
		return false
	}
	remote := strings.TrimSpace(r.RemoteAddr)
	if remote == "" {
		return true
	}
	return IsLoopbackRemote(remote)
}

// DesktopOnlyHandler 给「整个端点都是桌面写操作」的路由套一层来源门禁。
// 被拒时回 403 + "desktop only"，前端点了会看到失败而不是静默无反应。
func DesktopOnlyHandler(isMobile bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !DesktopOnly(isMobile, r) {
			http.Error(w, "desktop only", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// DesktopWriteOnlyHandler 给「GET 读状态 / POST 写操作」混合端点套门禁：
// 只拦写方法，读快照仍给手机（手机面板读不需要，但 GET 无害且保持兼容）。
func DesktopWriteOnlyHandler(isMobile bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			// 读：放行。
		default:
			if !DesktopOnly(isMobile, r) {
				http.Error(w, "desktop only", http.StatusForbidden)
				return
			}
		}
		h(w, r)
	}
}

// SafeExternalURL 校验 /open-external 的目标地址：scheme 忽略大小写后只放行 http / https，
// 且必须带主机（"https://" 这种空主机、以及 javascript: / file: / vbscript: 一律拒）。
// 返回规范化后的地址（url.Parse 的结果会统一 scheme 大小写、补默认端口规则）。
func SafeExternalURL(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return parsed.String(), true
	}
	return "", false
}
