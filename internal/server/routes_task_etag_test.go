package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// 这组测试锁的是 P1-A3：大 JSON 数据路由的强 ETag + 304。
//
// 三条不能破的性质：
//  1. 同一份内容 → ETag 恒定，带匹配的 If-None-Match 就回 304 空体；
//  2. 磁盘文件一改 → 内容变 → ETag 立刻变 → 带旧 If-None-Match 也必须回 200 + 新内容。
//     这一条是根目录 JSON 热替换的命门：把 ETag 建成「文件名 + 大小」或者启动时算一次的常量，
//     就会退化成「改了数据客户端却拿到 304 + 旧内容」。
//  3. 动态状态接口（/tasks-selected 等）必须继续 no-store，不许被顺手改成 no-cache。
//
// 迁移说明（T12）：本文件从仓库根目录迁入 internal/server；registerTaskRoutes →
// RegisterTaskRoutes、appEnv → AppEnv，断言一个字没改。
func TestServeJSONWithETag(t *testing.T) {
	dir := useTempExeFolder(t)
	layerPath := filepath.Join(dir, "loot.json")
	first := map[string]any{"v": 1}
	writeJSON(t, layerPath, first)

	mux := http.NewServeMux()
	RegisterTaskRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	get := func(path, ifNoneMatch string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s 失败：%v", path, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("读 %s 响应失败：%v", path, err)
		}
		return resp.StatusCode, resp.Header, string(body)
	}

	status, header, body := get("/loot.json", "")
	if status != http.StatusOK {
		t.Fatalf("首次请求应该 200，实际 %d", status)
	}
	if ct := header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type 不对：%q", ct)
	}
	// no-cache 而不是 no-store：允许浏览器存副本，但每次用之前必须回来问一句。
	// 写成 no-store 的话浏览器根本不留副本，每次都整份重下，ETag 白配。
	if cc := header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control 应该是 no-cache，实际 %q", cc)
	}
	etag := header.Get("ETag")
	if etag == "" {
		t.Fatal("缺 ETag")
	}
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag 必须是带引号的强校验值，实际 %q", etag)
	}
	if body != `{"v":1}` {
		t.Fatalf("首次响应体不对：%q", body)
	}

	// 同一份内容 + 匹配的 If-None-Match → 304 且响应体为空。
	status, header2, body2 := get("/loot.json", etag)
	if status != http.StatusNotModified {
		t.Fatalf("带匹配 If-None-Match 应该 304，实际 %d", status)
	}
	if body2 != "" {
		t.Fatalf("304 必须是空体，实际 %q", body2)
	}
	if header2.Get("ETag") != etag {
		t.Fatalf("304 也要带同一个 ETag：%q vs %q", header2.Get("ETag"), etag)
	}

	// 弱校验前缀 W/ 也要认（RFC 9110 对 If-None-Match 用弱比较）。
	if status, _, _ = get("/loot.json", "W/"+etag); status != http.StatusNotModified {
		t.Fatalf("W/ 前缀的 If-None-Match 应该也 304，实际 %d", status)
	}
	// 不匹配的 If-None-Match → 200 全量。
	if status, _, _ = get("/loot.json", `"deadbeef"`); status != http.StatusOK {
		t.Fatalf("不匹配的 If-None-Match 应该 200，实际 %d", status)
	}

	// 热替换：改磁盘文件（大小不同，保证读缓存也失效）。
	writeJSON(t, layerPath, map[string]any{"v": 2, "extra": true})
	status, header3, body3 := get("/loot.json", etag)
	if status != http.StatusOK {
		t.Fatalf("磁盘内容变了以后，带旧 If-None-Match 必须回 200 + 新内容（304 就是返回陈旧数据），实际 %d", status)
	}
	if !strings.Contains(body3, `"v":2`) {
		t.Fatalf("热替换后拿到的还是旧内容：%q", body3)
	}
	newETag := header3.Get("ETag")
	if newETag == "" || newETag == etag {
		t.Fatalf("内容变了 ETag 必须跟着变：旧 %q 新 %q", etag, newETag)
	}
	// 新 ETag 再验证一次，确保它指向的是新内容。
	if status, _, _ = get("/loot.json", newETag); status != http.StatusNotModified {
		t.Fatalf("新 ETag 应该能命中 304，实际 %d", status)
	}
}

// TestServeJSONWithETagCoversAllDataRoutes：白名单里的图层路由和 /tasks.json、/keys.json
// 都得带上 ETag —— 漏一条就等于那份大 JSON 每次刷新都要整份重下。
func TestServeJSONWithETagCoversAllDataRoutes(t *testing.T) {
	useTempExeFolder(t)
	mux := http.NewServeMux()
	RegisterTaskRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	paths := []string{"/tasks.json", "/keys.json", "/items.json", "/task-guides.json", "/yx-markers.json"}
	for _, path := range paths {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s 失败：%v", path, err)
		}
		etag, cc := resp.Header.Get("ETag"), resp.Header.Get("Cache-Control")
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s 状态码 %d", path, resp.StatusCode)
		}
		if etag == "" {
			t.Fatalf("%s 没有 ETag（这份数据每次刷新都得整份重下）", path)
		}
		if cc != "no-cache" {
			t.Fatalf("%s 的 Cache-Control 应该 no-cache，实际 %q", path, cc)
		}
	}
}

// TestDynamicRoutesStayNoStore：动态状态接口必须继续 no-store。
// 它们每一拍的答案都不一样（位置、进度、事件），一旦被改成 no-cache/可缓存，
// 浏览器会拿旧状态糊弄人，而且加了 ETag 反而更容易出错。
func TestDynamicRoutesStayNoStore(t *testing.T) {
	useTempExeFolder(t)
	mux := http.NewServeMux()
	RegisterTaskRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	for _, path := range []string{"/tasks-selected", "/task-points", "/hideout-levels", "/task-fir"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s 失败：%v", path, err)
		}
		cc, etag := resp.Header.Get("Cache-Control"), resp.Header.Get("ETag")
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s 状态码 %d", path, resp.StatusCode)
		}
		if cc != "no-store" {
			t.Fatalf("%s 必须保持 Cache-Control: no-store，实际 %q", path, cc)
		}
		if etag != "" {
			t.Fatalf("%s 是动态接口，不该有 ETag（会被当成可条件验证的静态资源）", path)
		}
	}
}
