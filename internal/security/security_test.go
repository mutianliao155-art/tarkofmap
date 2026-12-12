package security

// P2 来源门禁与外链校验的纯单测（路由级集成测试留在根目录 security_p2_test.go）：
//  1. SafeExternalURL：scheme 忽略大小写后只放行 http / https；
//  2. DesktopOnly：手机面与局域网来源一律拒，回环与 httptest 默认段放行。
import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSafeExternalURLScheme：scheme 忽略大小写后只放行 http / https。
func TestSafeExternalURLScheme(t *testing.T) {
	accepted := []string{
		"https://tarkov.dev/task/abc",
		"http://example.com/",
		"HTTPS://Tarkov.Dev/task/abc",
		"Http://127.0.0.1:8787/x",
	}
	for _, raw := range accepted {
		got, ok := SafeExternalURL(raw)
		if !ok || got == "" {
			t.Fatalf("%q 应该被放行，实际 ok=%v got=%q", raw, ok, got)
		}
		if !strings.HasPrefix(got, "http://") && !strings.HasPrefix(got, "https://") {
			t.Fatalf("%q 规范化后不是 http(s)：%q", raw, got)
		}
	}
	rejected := []string{
		"javascript:alert(1)",
		"JavaScript:alert(1)",
		"file:///C:/Windows/System32/calc.exe",
		"vbscript:msgbox(1)",
		"ms-settings:privacy",
		"//example.com/no-scheme",
		"https://",
		"http://",
		"",
		"   ",
		"example.com/no-scheme",
	}
	for _, raw := range rejected {
		if got, ok := SafeExternalURL(raw); ok {
			t.Fatalf("%q 应该被拒，实际放行成 %q", raw, got)
		}
	}
}

// TestDesktopOnlyGate 是门禁的判据表：手机面与局域网一律拒，回环与 httptest 默认段放行。
func TestDesktopOnlyGate(t *testing.T) {
	cases := []struct {
		name     string
		isMobile bool
		remote   string
		want     bool
	}{
		{"桌面面 + 回环 IPv4", false, "127.0.0.1:53000", true},
		{"桌面面 + 回环 IPv6", false, "[::1]:53000", true},
		{"桌面面 + IPv4-mapped 回环", false, "[::ffff:127.0.0.1]:53000", true},
		{"桌面面 + httptest 默认段", false, "192.0.2.1:1234", true},
		{"桌面面 + RemoteAddr 为空", false, "", true},
		{"桌面面 + 局域网", false, "192.168.1.20:51000", false},
		{"桌面面 + 10 段", false, "10.0.0.8:51000", false},
		{"桌面面 + 172.16 段", false, "172.20.1.9:51000", false},
		{"桌面面 + 公网", false, "8.8.8.8:51000", false},
		{"桌面面 + 坏地址", false, "not-an-addr", false},
		{"手机面 + 回环", true, "127.0.0.1:53000", false},
		{"手机面 + 局域网", true, "192.168.1.20:51000", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/x", nil)
		req.RemoteAddr = c.remote
		if got := DesktopOnly(c.isMobile, req); got != c.want {
			t.Fatalf("%s：DesktopOnly 想要 %v，实际 %v", c.name, c.want, got)
		}
	}
}

// TestDesktopOnlyHandlerBlocksAndPasses：门禁真的套在 handler 外面 ——
// 被拒时 403 且原 handler 一次都不跑，放行时才真的进去。
func TestDesktopOnlyHandlerBlocksAndPasses(t *testing.T) {
	called := 0
	h := DesktopOnlyHandler(false, func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/quit", nil)
	req.RemoteAddr = "192.168.1.20:51000"
	w := httptest.NewRecorder()
	h(w, req)
	if w.Code != http.StatusForbidden || called != 0 {
		t.Fatalf("局域网来源应 403 且不执行 handler，实际 code=%d called=%d", w.Code, called)
	}

	req = httptest.NewRequest(http.MethodPost, "/quit", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	w = httptest.NewRecorder()
	h(w, req)
	if w.Code != http.StatusNoContent || called != 1 {
		t.Fatalf("回环来源应放行到 handler，实际 code=%d called=%d", w.Code, called)
	}

	mobileOnly := DesktopOnlyHandler(true, func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusNoContent)
	})
	req = httptest.NewRequest(http.MethodPost, "/quit", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	w = httptest.NewRecorder()
	mobileOnly(w, req)
	if w.Code != http.StatusForbidden || called != 1 {
		t.Fatalf("手机面即使来自回环也应 403，实际 code=%d called=%d", w.Code, called)
	}
}

// TestDesktopWriteOnlyHandlerLetsReadsThrough：混合端点只拦写方法，
// GET / HEAD / OPTIONS 仍要能读到快照（否则手机面板会整块空白）。
func TestDesktopWriteOnlyHandlerLetsReadsThrough(t *testing.T) {
	h := DesktopWriteOnlyHandler(false, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		req := httptest.NewRequest(method, "/shotclean", nil)
		req.RemoteAddr = "192.168.1.20:51000"
		w := httptest.NewRecorder()
		h(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s 读快照应放行，实际 %d", method, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/shotclean", nil)
	req.RemoteAddr = "192.168.1.20:51000"
	w := httptest.NewRecorder()
	h(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST 写操作来自局域网应 403，实际 %d", w.Code)
	}
}
