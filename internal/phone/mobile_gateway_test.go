package phone

// 手机网关（Gateway / PathAllowed）的回归测试。
//
// 网关后面挂的是**整张桌面路由表**，desktopOnly 只挡写操作。这里的判据只有两条：
//  1. 手机行动面板真正会拉的路径（phone.html 的 fetch、../item-icons/、../guide-images/、
//     PWA 的 manifest 与图标）必须放行；
//  2. 桌面控制端点（/quit、/shotclean、/update-data、/layers、/tasks-selected…）与
//     /phone/open（会在电脑上跑 adb）必须 404，且请求**不许到达内层 handler**。
//
// 内层用 fence handler 而不是真 mux：一旦被调用就记下路径，能区分「404 是网关给的」
// 与「404 是内层 handler 自己给的」—— 后者说明白名单漏了，测试不该绿。

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testMobileHost  = "192.168.1.5:8769"
	testMobileToken = "0123456789abcdef0123456789abcdef01234567" // 与 Config 的 48 位 hex 同形
)

// mobileFence 是内层 handler：记下最后一次被调到的路径，然后回 200。
func mobileFence(seen *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.URL.Path
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})
}

// mobileGatewayForTest 建一个只认 testMobileHost 的网关。
func mobileGatewayForTest(t *testing.T, seen *string) http.Handler {
	t.Helper()
	return Gateway(mobileFence(seen), "/"+testMobileToken, []string{testMobileHost})
}

func mobileDo(h http.Handler, method, target, host string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// urlPath 把剥离令牌前缀后的路径拼成网关收到的完整 target。
func urlPath(p string) string { return "/" + testMobileToken + p }

// TestMobileGatewayAllowsPhonePanel 是正控：手机页要的东西全部 200，且真的穿过了网关。
func TestMobileGatewayAllowsPhonePanel(t *testing.T) {
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/phone"},
		{http.MethodGet, "/phone/"},
		{http.MethodGet, "/phone/board"},
		{http.MethodGet, "/phone/board?map=bigmap"},
		{http.MethodGet, "/phone/map"},
		{http.MethodGet, "/maps/Customs.svg"},
		{http.MethodPost, "/phone/snap"},
		{http.MethodGet, "/phone/loot"},
		{http.MethodPost, "/phone/loot"},
		{http.MethodGet, "/phone/find?q=salewa"},
		{http.MethodGet, "/phone/manifest.webmanifest"},
		{http.MethodGet, "/phone/icon-192.svg"},
		{http.MethodGet, "/phone/icon-512.svg"},
		{http.MethodGet, "/item-icons/test.webp"},
		{http.MethodGet, "/guide-images/guide-1.png"},
		{http.MethodGet, "/voice/voice-1.ogg"},
		{http.MethodGet, "/manifest.webmanifest"},
		{http.MethodGet, "/app-version"},
	}
	for _, c := range cases {
		var seen string
		h := mobileGatewayForTest(t, &seen)
		w := mobileDo(h, c.method, urlPath(c.path), testMobileHost)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s 应该放行（200），实际 %d", c.method, c.path, w.Code)
		}
		// 内层收到的应该是剥离令牌前缀、去掉 query 的路径：这证明网关既放行了、
		// 又没有把 "/<token>" 一起交给 mux（那样所有手机请求都会 404）。
		want := c.path
		if i := strings.Index(want, "?"); i >= 0 {
			want = want[:i]
		}
		if seen != want {
			t.Fatalf("%s 透到内层 handler 的路径是 %q，应该是 %q", c.path, seen, want)
		}
	}
}

// TestMobileGatewayRejectsDesktopAndPhoneOpen：桌面控制端点、/phone/open 与非白名单
// 路径一律 404，并且**不许**透到内层 handler（否则等于白名单没生效，只是内层自己 404）。
func TestMobileGatewayRejectsDesktopAndPhoneOpen(t *testing.T) {
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/quit"},
		{http.MethodGet, "/shotclean"},
		{http.MethodPost, "/shotclean"},
		{http.MethodPost, "/shotclean/run"},
		{http.MethodPost, "/update-data"},
		{http.MethodGet, "/update-status"},
		{http.MethodGet, "/layers"},
		{http.MethodGet, "/tasks-selected"},
		{http.MethodPost, "/tasks-selected"},
		{http.MethodPost, "/phone/open"}, // 会在电脑上跑 adb，必须挡住
		{http.MethodGet, "/position"},
		{http.MethodPost, "/manual-map"},
		{http.MethodPost, "/manual-floor"},
		{http.MethodGet, "/phone/scan"}, // 旧抓图端点：手机页不调，也不放行
		{http.MethodPost, "/open-external"},
		{http.MethodPost, "/scan-tasks"},
		{http.MethodGet, "/scan-tasks-all"},
		{http.MethodGet, "/mobile-links"},
		{http.MethodGet, "/task-points"},
		{http.MethodGet, "/item-needs"},
		// 桌面页的静态资源同样不在手机端白名单里：手机首页只认 /phone/。
		{http.MethodGet, "/"},
		{http.MethodGet, "/index.html"},
		{http.MethodGet, "/app.js"},
		{http.MethodGet, "/app.css"},
		// 前缀看着像白名单、实际不存在的路径。
		{http.MethodGet, "/phonely"},
		{http.MethodGet, "/item-iconsfake/x.webp"},
	}
	for _, c := range cases {
		var seen string
		h := mobileGatewayForTest(t, &seen)
		w := mobileDo(h, c.method, urlPath(c.path), testMobileHost)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s 应该 404，实际 %d", c.method, c.path, w.Code)
		}
		if seen != "" {
			t.Fatalf("%s %s 被挡了但请求已经到达内层 handler（path=%q）", c.method, c.path, seen)
		}
	}
}

// TestMobileGatewayRejectsPathTraversal：/phone/../quit 这类「折叠之后落在桌面端点」
// 的路径必须被网关直接拒，不能靠内层 mux 的路径清理兜底。
func TestMobileGatewayRejectsPathTraversal(t *testing.T) {
	cases := []string{
		"/phone/../quit",
		"/phone/../update-data",
		"/item-icons/../quit",
		"/guide-images/../shotclean",
		"/phone/./board",
		"//quit",
		"/phone/%2e%2e/quit",
		"/phone/open/../board", // 折叠后是 /phone/board，但原文带 ..，同样拒
		"/maps/../quit",
		"/maps/../manual-floor",
	}
	for _, p := range cases {
		var seen string
		h := mobileGatewayForTest(t, &seen)
		w := mobileDo(h, http.MethodGet, urlPath(p), testMobileHost)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s 应该 404，实际 %d", p, w.Code)
		}
		if seen != "" {
			t.Fatalf("%s 透到了内层 handler（path=%q）", p, seen)
		}
	}
}

// TestMobileGatewayRequiresHostAndPrefix：Host 与令牌前缀是网关的第一道门。
func TestMobileGatewayRequiresHostAndPrefix(t *testing.T) {
	var seen string
	h := mobileGatewayForTest(t, &seen)

	// 正确 host、正确前缀 → 通。
	if w := mobileDo(h, http.MethodGet, urlPath("/phone/board"), testMobileHost); w.Code != http.StatusOK {
		t.Fatalf("正控应该 200，实际 %d", w.Code)
	}
	// 换一个 Host（DNS rebinding / 直连别的网卡）→ 404。
	if w := mobileDo(h, http.MethodGet, urlPath("/phone/board"), "evil.example:8769"); w.Code != http.StatusNotFound {
		t.Fatalf("陌生 Host 应该 404，实际 %d", w.Code)
	}
	// 不带令牌前缀 → 404。
	seen = ""
	if w := mobileDo(h, http.MethodGet, "/phone/board", testMobileHost); w.Code != http.StatusNotFound {
		t.Fatalf("不带令牌前缀应该 404，实际 %d", w.Code)
	}
	// 前缀只是相似（多一个字符）→ 404。
	if w := mobileDo(h, http.MethodGet, "/"+testMobileToken+"x/phone/board", testMobileHost); w.Code != http.StatusNotFound {
		t.Fatalf("相似前缀应该 404，实际 %d", w.Code)
	}
	if seen != "" {
		t.Fatalf("被挡的请求透到了内层 handler（path=%q）", seen)
	}
}

// TestMobilePathAllowed 是白名单纯函数的边界用例：
// 尾斜杠允许，其余规范化差异（"."、".."、"//"、缺前导斜杠）一律拒。
func TestMobilePathAllowed(t *testing.T) {
	allowed := []string{
		"/phone", "/phone/", "/phone/board", "/phone/map", "/phone/find",
		"/maps/Customs.svg", "/maps/floor-18.png",
		"/item-icons/a.webp", "/guide-images/b.png", "/voice/c.ogg",
		"/app-version", "/manifest.webmanifest", "/phone/manifest.webmanifest",
		"/phone/icon-192.svg", "/phone/icon-512.svg",
	}
	for _, p := range allowed {
		if !PathAllowed(p) {
			t.Fatalf("%q 应该放行", p)
		}
	}
	rejected := []string{
		"", "/", "phone", "/phone/open", "/phone/scan",
		"/phone/../quit", "/phone/./board", "//quit",
		"/item-icons", "/item-icons/", // 目录本身不列
		"/voice", "/phonely", "/item-iconsfake/x.webp",
		"/quit", "/layers", "/tasks-selected",
		"/position", "/manual-map", "/manual-floor", "/maps/../quit",
	}
	for _, p := range rejected {
		if PathAllowed(p) {
			t.Fatalf("%q 应该被拒", p)
		}
	}
}

// TestMobileAccessWiresGatewayAndPanelURL 走一次真监听：
// Access 必须先把 PanelURL 写好再起服务（/phone/open 的读点在服务 goroutine 里），
// 并且网关真的挂在监听上。这里验的是行为顺序，不是 data race 本身
// （race 由「写在 go 语句之前」的代码结构保证，见 mobile.go 的注释）。
func TestMobileAccessWiresGatewayAndPanelURL(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机起不了回环监听：%v", err)
	}
	host := ln.Addr().String()
	oldPanel := PanelURL()
	t.Cleanup(func() {
		SetPanelURL(oldPanel)
		ln.Close() // 关监听让 server.Serve 退出
	})

	urls := Access(mobileFence(nil), []net.Listener{ln}, "/"+testMobileToken, []string{host})
	if len(urls) != 1 || urls[0] != "http://"+host+"/"+testMobileToken+"/" {
		t.Fatalf("手机地址算错：%v", urls)
	}
	want := "http://" + host + "/" + testMobileToken + "/phone/"
	if got := PanelURL(); got != want {
		t.Fatalf("PanelURL 应该是 %q（启动监听前就写好），实际 %q", want, got)
	}

	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	get := func(p string) int {
		t.Helper()
		resp, err := client.Get("http://" + host + p)
		if err != nil {
			t.Fatalf("GET %s 失败：%v", p, err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(urlPath("/phone/board")); code != http.StatusOK {
		t.Fatalf("真监听下 /phone/board 应该 200，实际 %d", code)
	}
	if code := get(urlPath("/phone/open")); code != http.StatusNotFound {
		t.Fatalf("真监听下 /phone/open 应该 404，实际 %d", code)
	}
	if code := get(urlPath("/quit")); code != http.StatusNotFound {
		t.Fatalf("真监听下 /quit 应该 404，实际 %d", code)
	}
}
