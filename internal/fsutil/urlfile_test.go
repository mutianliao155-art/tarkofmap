package fsutil

// url.txt 的解析与端口挑选（CAN-2）：
//   - SavedURL 只认 http://127.0.0.1:<port> —— 被篡改的 url.txt 不能把桌面壳导向外部页面；
//   - 正控：正常写下的地址必须原样读回，否则「窗口叫不出来就用浏览器打开」这条兜底会静默失效。
import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// withURLFile 把落点指到临时目录，写入 url.txt 后返回 SavedURL 的结果。
func withURLFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "url.txt"), []byte(body), 0o644); err != nil {
		t.Fatalf("写 url.txt 失败：%v", err)
	}
	return SavedURL(dir)
}

// TestSavedURLRejectsForeignURL 是 CAN-2 的负向用例：
// 只要 url.txt 被改成任何非本机地址，SavedURL 必须回空串（openBookmark 就不会去打开它）。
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

// TestSavedURLAcceptsLocalURL 是同一判据的正控：正常写下的地址必须原样读回。
func TestSavedURLAcceptsLocalURL(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:8787/\n":        "http://127.0.0.1:8787/",
		"  http://127.0.0.1:51234/  \r\n": "http://127.0.0.1:51234/",
		"http://127.0.0.1:8787/?x=1\n":    "http://127.0.0.1:8787/?x=1",
		"http://127.0.0.1:65535/app.js\n": "http://127.0.0.1:65535/app.js",
	}
	for body, want := range cases {
		if got := withURLFile(t, body); got != want {
			t.Fatalf("url.txt=%q 应该读回 %q，实际 %q", body, want, got)
		}
	}
}

// TestWriteURLFileRoundTrip：写下去的形状必须是 SavedURL 认得的形状，
// 否则「写一次都读不回来」，兜底地址永远为空。
func TestWriteURLFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	WriteURLFile(dir, "http://127.0.0.1:9123/")
	if got := SavedURL(dir); got != "http://127.0.0.1:9123/" {
		t.Fatalf("写进去的地址应该原样读回，实际 %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "url.txt.tmp*")); len(left) > 0 {
		t.Fatalf("原子写不该留下临时文件，实际 %v", left)
	}
}

// TestPreferredPortFallsBackToDefault：port.txt 缺失/空值都必须回落 DefaultPort，
// 而且带 BOM 或空白的端口文件要能读出来（程序写文件不写 BOM，但用户可能手改）。
func TestPreferredPortFallsBackToDefault(t *testing.T) {
	dir := t.TempDir()
	if got := PreferredPort(dir); got != DefaultPort {
		t.Fatalf("没有 port.txt 时应回落 %q，实际 %q", DefaultPort, got)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.txt"), []byte("  \r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := PreferredPort(dir); got != DefaultPort {
		t.Fatalf("port.txt 全是空白时应回落 %q，实际 %q", DefaultPort, got)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.txt"), []byte("\uFEFF9123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := PreferredPort(dir); got != "9123" {
		t.Fatalf("应去掉 BOM 与换行后取到 9123，实际 %q", got)
	}
}

// TestListenLocalBindsLoopback：端口挑出来必须是回环地址，不许绑到局域网上。
func TestListenLocalBindsLoopback(t *testing.T) {
	dir := t.TempDir()
	ln, err := ListenLocal(dir)
	if err != nil {
		t.Fatalf("监听失败：%v", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		t.Fatalf("监听地址应是回环，实际 %v", ln.Addr())
	}
	if addr.Port <= 0 {
		t.Fatalf("端口应有效，实际 %d", addr.Port)
	}
}

// newLocalServer 起一个只认 /position 的本地服务，用作 ProbeURL 的正控。
func newLocalServer(t *testing.T, path string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux)
}

// TestProbeURLSeesLiveServer：ProbeURL 的判据是 /position 回 <400；
// 起一个 httptest 服务做正控，关掉之后必须回 false（负控）。
func TestProbeURLSeesLiveServer(t *testing.T) {
	srv := newLocalServer(t, "/position")
	if !ProbeURL(srv.URL) {
		t.Fatalf("服务在应答时应回 true")
	}
	srv.Close()
	if ProbeURL(srv.URL) {
		t.Fatalf("服务关掉后应回 false")
	}
	if ProbeURL("http://127.0.0.1:1/") {
		t.Fatalf("连不上的地址应回 false")
	}
}
