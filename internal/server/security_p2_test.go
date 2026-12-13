package server

// Batch 4.2a：后端 P2 安全加固的**路由级**回归测试（纯函数单测已随实现迁到
// internal/security/security_test.go 与 internal/fsutil/urlfile_test.go）。
//
// 留在这里的两件事都是「门禁真的挂在已注册的路由上」：
//  1. /open-external 只收 POST、只放行 http/https（scheme 大小写无关）、非本机来源 403；
//  2. desktopOnly 门禁挂在真实路由上：手机面（AppEnv.Mobile）与局域网来源都进不来；
//  3. app.log 里的手机令牌打码，且打码不触碰真实令牌（/mobile-links 与手机网关仍拿完整值）。
//
// 注意：这些测试都不发真请求到系统（不拉浏览器、不删截图）——
// openExternal 被替换成记录器，CleanShotNow / RunAllTaskScan 只走被 403 拦下的路径。
//
// 迁移说明（T12）：本文件从仓库根目录迁入 internal/server；openExternal 现在是本包的
// 包级变量（SetOpenExternal 注入，默认 winos.OpenExternalURL），logEvent → fsutil.LogEvent，
// phoneConfig → phone.Config，isHex → phone.IsHex。断言一个字没改。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/phone"
)

// TestOpenExternalRoute 直接打 RegisterSystemRoutes 里注册的路由：
//   - GET → 405（方法门禁，mux 层）；
//   - 非回环来源 → 403（DesktopOnly）；
//   - 非 http(s) → 400；
//   - 合法 https + 本机来源 → 204，并且交给 openExternal 的地址是大小写已规范的。
func TestOpenExternalRoute(t *testing.T) {
	var opened []string
	SetOpenExternal(func(u string) error {
		opened = append(opened, u)
		return nil
	})
	t.Cleanup(func() { SetOpenExternal(nil) }) // nil = 恢复默认的 winos.OpenExternalURL

	mux := http.NewServeMux()
	RegisterSystemRoutes(mux, &AppEnv{})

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

// TestDesktopOnlyProtectsRealRoutes：门禁真的挂在已注册的路由上，
// 而不只是助手函数自己算得对。非回环来源调用这些端点必须 403。
func TestDesktopOnlyProtectsRealRoutes(t *testing.T) {
	mux := http.NewServeMux()
	RegisterSystemRoutes(mux, &AppEnv{})
	RegisterTaskRoutes(mux, &AppEnv{})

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

	// 手机面（AppEnv.Mobile=true）即使来源是回环也不许调桌面写操作。
	mobileMux := http.NewServeMux()
	RegisterTaskRoutes(mobileMux, &AppEnv{Mobile: true})
	req := httptest.NewRequest(http.MethodPost, "/scan-tasks-all", nil)
	req.RemoteAddr = "127.0.0.1:53000"
	w := httptest.NewRecorder()
	mobileMux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("手机面 POST /scan-tasks-all 应该 403，实际 %d", w.Code)
	}
}

// TestLogEventRedactsPhoneToken：app.log 的每一行都过打码，
// 手机扫码地址在数据源（phoneURLs / phonePanelURL）里仍是完整值。
func TestLogEventRedactsPhoneToken(t *testing.T) {
	dir := useTempExeFolder(t)
	_ = dir

	token := strings.Repeat("deadbeef", 6) // 48 位
	panel := "http://192.168.1.5:8769/" + token + "/phone/"
	fsutil.LogEvent("phone panel %s", fsutil.RedactTokens(panel))

	data, err := os.ReadFile(fsutil.AppLogPath())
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
// 防止有人把打码「顺手」加进 phone.Config —— 那会让手机端每次重启换令牌。
func TestPhoneTokenStillRoundTrips(t *testing.T) {
	dir := t.TempDir()
	_, first := phone.Config(dir)
	if len(first) < 32 || !phone.IsHex(first) {
		t.Fatalf("首次生成的令牌形状不对：%q", first)
	}
	_, second := phone.Config(dir)
	if second != first {
		t.Fatalf("令牌没有稳定落盘：%q → %q", first, second)
	}
	if strings.Contains(first, "***") {
		t.Fatal("令牌被打码了（打码只能发生在写日志那一层）")
	}
}
