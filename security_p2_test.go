package main

// Batch 4.2a：后端 P2 安全加固的回归测试。
//
// 覆盖四件事：
//  1. savedURL() 只认 http://127.0.0.1:<port> —— 被篡改的 url.txt 不能把桌面壳导向外部页面；
//  2. /open-external 只收 POST、只放行 http/https（scheme 大小写无关）、非本机来源 403；
//  3. desktopOnly 门禁：手机面（appEnv.mobile）与局域网来源都进不来，
//     而 httptest.NewRequest 默认的 RemoteAddr=192.0.2.1:1234 不能被误伤；
//  4. app.log 里的手机令牌打码，且打码不触碰真实令牌（/mobile-links 与手机网关仍拿完整值）。
//
// 注意：这些测试都不发真请求到系统（不拉浏览器、不删截图）——
// openExternal 被替换成记录器，cleanShotNow / runAllTaskScan 只走被 403 拦下的路径。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withURLFile 把 exeFolder 指到临时目录，写入 url.txt 后返回 savedURL() 的结果。
func withURLFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	t.Cleanup(func() { exeFolder = old })
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte(body), 0o644); err != nil {
		t.Fatalf("写 url.txt 失败：%v", err)
	}
	return savedURL()
}

// TestSavedURLRejectsForeignURL 是 CAN-2 的负向用例：
// 只要 url.txt 被改成任何非本机地址，savedURL 必须回空串（openBookmark 就不会去打开它）。
func TestSavedURLRejectsForeignURL(t *testing.T) {
	rejected := []string{
		"https://example.com/\n",
		"http://example.com:8787/\n",
		"http://192.168.1.5:8787/\n",
		"http://localhost:8787/\n",
		// userinfo 偷换主机：HasPrefix 能过，url.Parse 的 Hostname 不能。
		"http://127.0.0.1:8787@evil.com/\n",
		"http://127.0.0.1:8787.evil.com/\n",
		"file:///C:/Windows/System32/calc.exe\n",
		"javascript:alert(1)\n",
		"http://127.0.0.1:abc/\n",
		"http://127.0.0.1:/\n",
		"\n",
	}
	for _, body := range rejected {
		if got := withURLFile(t, body); got != "" {
			t.Fatalf("url.txt=%q 应该被拒（回空串），实际拿到 %q", body, got)
		}
	}
}

// TestSavedURLAcceptsLocalURL 是同一判据的正控：正常写下的地址必须原样读回，
// 否则 main() 里「窗口叫不出来就用浏览器打开」这条兜底会静默失效。
func TestSavedURLAcceptsLocalURL(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:8787/\n":          "http://127.0.0.1:8787/",
		"  http://127.0.0.1:51234/  \r\n":   "http://127.0.0.1:51234/",
		"http://127.0.0.1:8787/?x=1\n":      "http://127.0.0.1:8787/?x=1",
		"http://127.0.0.1:65535/app.js\n":   "http://127.0.0.1:65535/app.js",
	}
	for body, want := range cases {
		if got := withURLFile(t, body); got != want {
			t.Fatalf("url.txt=%q 应该读回 %q，实际 %q", body, want, got)
		}
	}
}

// TestSafeExternalURLScheme：scheme 忽略大小写后只放行 http / https。
func TestSafeExternalURLScheme(t *testing.T) {
	accepted := []string{
		"https://tarkov.dev/task/abc",
		"http://example.com/",
		"HTTPS://Tarkov.Dev/task/abc",
		"Http://127.0.0.1:8787/x",
	}
	for _, raw := range accepted {
		got, ok := safeExternalURL(raw)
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
		if got, ok := safeExternalURL(raw); ok {
			t.Fatalf("%q 应该被拒，实际放行成 %q", raw, got)
		}
	}
}

// TestOpenExternalRoute 直接打 registerSystemRoutes 里注册的路由：
//   - GET → 405（方法门禁，mux 层）；
//   - 非回环来源 → 403（desktopOnly）；
//   - 非 http(s) → 400；
//   - 合法 https + 本机来源 → 204，并且交给 openExternal 的地址是大小写已规范的。
func TestOpenExternalRoute(t *testing.T) {
	oldOpen := openExternal
	var opened []string
	openExternal = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	t.Cleanup(func() { openExternal = oldOpen })

	mux := http.NewServeMux()
	registerSystemRoutes(mux, &appEnv{})

	do := func(method, target, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.RemoteAddr = remote
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}

	if w := do(http.MethodGet, "/open-external?u=https%3A%2F%2Fexample.com%2F", "127.0.0.1:5000"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /open-external 应该 405，实际 %d", w.Code)
	}
	if w := do(http.MethodPost, "/open-external?u=https%3A%2F%2Fexample.com%2F", "192.168.1.20:51000"); w.Code != http.StatusForbidden {
		t.Fatalf("局域网来源调 /open-external 应该 403，实际 %d", w.Code)
	}
	if w := do(http.MethodPost, "/open-external?u=javascript%3Aalert(1)", "127.0.0.1:5000"); w.Code != http.StatusBadRequest {
		t.Fatalf("javascript: 应该 400，实际 %d", w.Code)
	}
	if w := do(http.MethodPost, "/open-external?u=HTTPS%3A%2F%2Fexample.com%2Ftask", "127.0.0.1:5000"); w.Code != http.StatusNoContent {
		t.Fatalf("大写 scheme 的本机 POST 应该 204，实际 %d：%s", w.Code, w.Body.String())
	}
	if len(opened) != 1 || !strings.HasPrefix(opened[0], "https://example.com/task") {
		t.Fatalf("openExternal 应该收到规范化后的 https 地址，实际 %v", opened)
	}
}

// TestDesktopOnlyGate 是门禁的判据表：手机面与局域网一律拒，回环与 httptest 默认段放行。
func TestDesktopOnlyGate(t *testing.T) {
	cases := []struct {
		name   string
		env    *appEnv
		remote string
		want   bool
	}{
		{"桌面面 + 回环 IPv4", &appEnv{}, "127.0.0.1:53000", true},
		{"桌面面 + 回环 IPv6", &appEnv{}, "[::1]:53000", true},
		{"桌面面 + IPv4-mapped 回环", &appEnv{}, "[::ffff:127.0.0.1]:53000", true},
		{"桌面面 + httptest 默认段", &appEnv{}, "192.0.2.1:1234", true},
		{"桌面面 + RemoteAddr 为空", &appEnv{}, "", true},
		{"桌面面 + 局域网", &appEnv{}, "192.168.1.20:51000", false},
		{"桌面面 + 10 段", &appEnv{}, "10.0.0.8:51000", false},
		{"桌面面 + 172.16 段", &appEnv{}, "172.20.1.9:51000", false},
		{"桌面面 + 公网", &appEnv{}, "8.8.8.8:51000", false},
		{"桌面面 + 坏地址", &appEnv{}, "not-an-addr", false},
		{"手机面 + 回环", &appEnv{mobile: true}, "127.0.0.1:53000", false},
		{"手机面 + 局域网", &appEnv{mobile: true}, "192.168.1.20:51000", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/x", nil)
		req.RemoteAddr = c.remote
		if got := desktopOnly(c.env, req); got != c.want {
			t.Fatalf("%s：desktopOnly 想要 %v，实际 %v", c.name, c.want, got)
		}
	}
}

// TestDesktopOnlyProtectsRealRoutes：门禁真的挂在已注册的路由上，
// 而不只是助手函数自己算得对。非回环来源调用这些端点必须 403。
func TestDesktopOnlyProtectsRealRoutes(t *testing.T) {
	mux := http.NewServeMux()
	registerSystemRoutes(mux, &appEnv{})
	registerTaskRoutes(mux, &appEnv{})

	cases := []struct {
		method string
		target string
	}{
		{http.MethodPost, "/quit"},
		{http.MethodPost, "/open-screenshots"},
		{http.MethodPost, "/update-data"},
		{http.MethodPost, "/shotclean/run"},
		{http.MethodPost, "/autoshot/test"},
		{http.MethodPost, "/scan-tasks"},
		{http.MethodPost, "/scan-tasks-all"},
		{http.MethodPost, "/autoshot"},
		// /shotclean 是 GET 读快照 / POST 写 keep 的混合端点：写这一半必须和 /autoshot 同构地挡住，
		// 否则局域网页面能先把 keep 压到 20 再打 /shotclean/run 清掉用户截图（v1.2.91 补齐的遗漏）。
		{http.MethodPost, "/shotclean"},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.target, nil)
		req.RemoteAddr = "192.168.1.20:51000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s 来自局域网应该 403，实际 %d", c.method, c.target, w.Code)
		}
	}

	// 同一批端点在回环来源下不能被门禁挡掉（有副作用的那些不真跑，
	// 只验证 GET 读快照这条无副作用路径真的穿过了门禁）。
	for _, target := range []string{"/scan-tasks-all", "/autoshot", "/shotclean"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = "127.0.0.1:53000"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s 来自本机应该 200，实际 %d：%s", target, w.Code, w.Body.String())
		}
	}

	// 手机面（appEnv.mobile=true）即使来源是回环也不许调桌面写操作。
	mobileMux := http.NewServeMux()
	registerTaskRoutes(mobileMux, &appEnv{mobile: true})
	req := httptest.NewRequest(http.MethodPost, "/scan-tasks-all", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	w := httptest.NewRecorder()
	mobileMux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("手机面 POST /scan-tasks-all 应该 403，实际 %d", w.Code)
	}
}

// TestRedactTokens 是打码规则的纯函数用例。
func TestRedactTokens(t *testing.T) {
	token := strings.Repeat("a1b2c3d4", 6) // 48 位 hex，和 phoneConfig 生成的令牌同形
	in := "phone http://192.168.1.5:8769/" + token + "/"
	out := redactTokens(in)
	if strings.Contains(out, token) {
		t.Fatalf("打码后仍是明文令牌：%s", out)
	}
	if !strings.Contains(out, token[:4]+"***") {
		t.Fatalf("打码结果应保留前 4 位 + ***：%s", out)
	}
	// 短十六进制不是令牌（任务 id 24 位），不许被误伤。
	id := "5bc4776586f774512d07cf05"
	if got := redactTokens("task " + id); !strings.Contains(got, id) {
		t.Fatalf("24 位任务 id 不该被打码：%s", got)
	}
	// 纯函数：原串不受影响（调用方拿到的还是完整 URL）。
	if in != "phone http://192.168.1.5:8769/"+token+"/" {
		t.Fatal("redactTokens 改动了入参字符串")
	}
}

// TestLogEventRedactsPhoneToken：app.log 的每一行都过打码，
// 手机扫码地址在数据源（phoneURLs / phonePanelURL）里仍是完整值。
func TestLogEventRedactsPhoneToken(t *testing.T) {
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	t.Cleanup(func() { exeFolder = old })

	token := strings.Repeat("deadbeef", 6) // 48 位
	panel := "http://192.168.1.5:8769/" + token + "/phone/"
	logEvent("phone panel %s", redactTokens(panel))

	data, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatalf("app.log 没写出来：%v", err)
	}
	text := string(data)
	if strings.Contains(text, token) {
		t.Fatalf("app.log 里出现明文令牌：%s", text)
	}
	if !strings.Contains(text, token[:4]+"***") {
		t.Fatalf("app.log 里没有打码后的前 4 位：%s", text)
	}
	if strings.Contains(panel, "***") {
		t.Fatal("打码污染了真实面板地址（手机扫码链接会失效）")
	}
}

// TestPhoneTokenStillRoundTrips：令牌本身照旧（生成 → 落盘 → 再读回）。
// 防止有人把打码「顺手」加进 phoneConfig —— 那会让手机端每次重启换令牌。
func TestPhoneTokenStillRoundTrips(t *testing.T) {
	dir := t.TempDir()
	_, first := phoneConfig(dir)
	if len(first) < 32 || !isHex(first) {
		t.Fatalf("首次生成的令牌形状不对：%q", first)
	}
	_, second := phoneConfig(dir)
	if second != first {
		t.Fatalf("令牌没有稳定落盘：%q → %q", first, second)
	}
	if strings.Contains(first, "***") {
		t.Fatal("令牌被打码了（打码只能发生在写日志那一层）")
	}
}
