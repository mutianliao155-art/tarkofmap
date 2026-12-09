package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// resetPhoneBoardCache 把全局缓存恢复到「从没缓存过」的状态。
// 这些测试改的是包级变量，必须自己收拾干净，否则后面的测试会拿到上一个用例的 at。
func resetPhoneBoardCache(t *testing.T) {
	t.Helper()
	oldTTL := phoneBoardCacheTTL
	phoneBoardCache.Lock()
	phoneBoardCache.key = ""
	phoneBoardCache.at = time.Time{}
	phoneBoardCache.data = phoneBoard{}
	phoneBoardCache.Unlock()
	t.Cleanup(func() {
		phoneBoardCacheTTL = oldTTL
		phoneBoardCache.Lock()
		phoneBoardCache.key = ""
		phoneBoardCache.at = time.Time{}
		phoneBoardCache.data = phoneBoard{}
		phoneBoardCache.Unlock()
	})
}

// TestPhoneBoardCacheHitDefaultMode 是本轮修的 bug 本身。
//
// phone.html 默认每 3 秒请求**不带参数**的 /phone/board，此时 key 是空串。
// 旧代码把命中条件写成 `key != "" && …`，空串永远不命中 —— 缓存形同虚设，
// 默认模式（也就是绝大多数时间）每 3 秒重解析 tasks/items/guides 三份大 JSON。
//
// 判据直接盯住旧条件的要害：**空 key 必须能命中**。
func TestPhoneBoardCacheHitDefaultMode(t *testing.T) {
	resetPhoneBoardCache(t)

	now := time.Now()
	// 没有缓存过 → 不命中（at 是零值）。
	if phoneBoardCacheHit("", now) {
		t.Fatal("还没缓存过就不该命中")
	}

	phoneBoardCache.Lock()
	phoneBoardCache.key = ""
	phoneBoardCache.at = now
	phoneBoardCache.Unlock()

	// 带空 key 且刚写过 → 必须命中。旧写法这里会返回 false。
	if !phoneBoardCacheHit("", now.Add(500*time.Millisecond)) {
		t.Fatal("默认模式（mapID 为空）应该命中缓存，否则每 3 秒重解析一次三份大 JSON")
	}
}

// TestPhoneBoardCacheKeyIsolation：带不同 map 参数不能互相串。
func TestPhoneBoardCacheKeyIsolation(t *testing.T) {
	resetPhoneBoardCache(t)
	now := time.Now()

	phoneBoardCache.Lock()
	phoneBoardCache.key = "bigmap"
	phoneBoardCache.at = now
	phoneBoardCache.Unlock()

	if !phoneBoardCacheHit("bigmap", now) {
		t.Fatal("同一个 map 应该命中")
	}
	if phoneBoardCacheHit("factory4_day", now) {
		t.Fatal("换了 map 参数就不该命中（否则会把别的图的数据返回给这个图）")
	}
	if phoneBoardCacheHit("", now) {
		t.Fatal("带参数的缓存不该被无参数请求命中（否则默认模式拿到的是上一次指定图的数据）")
	}
}

// TestPhoneBoardCacheExpires：超过 TTL 必须重算。
func TestPhoneBoardCacheExpires(t *testing.T) {
	resetPhoneBoardCache(t)
	phoneBoardCacheTTL = 3 * time.Second
	now := time.Now()

	phoneBoardCache.Lock()
	phoneBoardCache.key = ""
	phoneBoardCache.at = now
	phoneBoardCache.Unlock()

	if !phoneBoardCacheHit("", now.Add(2*time.Second)) {
		t.Fatal("2 秒内应该命中")
	}
	if phoneBoardCacheHit("", now.Add(3*time.Second)) {
		t.Fatal("满 3 秒应该过期重算（用的是 < TTL，不是 <=，边界按过期处理更安全）")
	}
}

// TestInvalidatePhoneBoardCache：失效后必须重算，不管 key 是什么。
func TestInvalidatePhoneBoardCache(t *testing.T) {
	resetPhoneBoardCache(t)
	now := time.Now()

	phoneBoardCache.Lock()
	phoneBoardCache.key = ""
	phoneBoardCache.at = now
	phoneBoardCache.data = phoneBoard{Map: "旧数据"}
	phoneBoardCache.Unlock()

	if !phoneBoardCacheHit("", now) {
		t.Fatal("前置条件：失效前应该命中")
	}
	invalidatePhoneBoardCache()
	if phoneBoardCacheHit("", now) {
		t.Fatal("失效后不该命中（交了任务/勾了已带上/抓了图之后要立刻看到新状态）")
	}
}

// TestPhoneBoardHandlerDefaultModeUsesCache 走真实路由，证明 handler 层真的命中了。
//
// 判据用缓存时间戳：命中时 at 不被改写，穿透时 at 会被刷成新时间。
// 这比「两次响应体一样」强得多 —— 数据没变时两者响应体本来就一样，看不出有没有重算。
func TestPhoneBoardHandlerDefaultModeUsesCache(t *testing.T) {
	resetPhoneBoardCache(t)
	oldTTL := phoneBoardCacheTTL
	phoneBoardCacheTTL = 10 * time.Second
	defer func() { phoneBoardCacheTTL = oldTTL }()

	mux := http.NewServeMux()
	registerPhoneRoutes(mux, &appEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func() {
		resp, err := http.Get(srv.URL + "/phone/board")
		if err != nil {
			t.Fatalf("请求失败：%v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("状态码 %d", resp.StatusCode)
		}
		var board phoneBoard
		if err := json.NewDecoder(resp.Body).Decode(&board); err != nil {
			t.Fatalf("响应不是合法 JSON：%v", err)
		}
	}

	get()
	phoneBoardCache.Lock()
	first := phoneBoardCache.at
	phoneBoardCache.Unlock()
	if first.IsZero() {
		t.Fatal("第一次请求后应该有缓存时间戳")
	}

	time.Sleep(30 * time.Millisecond)
	get()
	phoneBoardCache.Lock()
	second := phoneBoardCache.at
	phoneBoardCache.Unlock()

	if !second.Equal(first) {
		t.Fatalf("第二次无参数请求穿透了缓存（at 被改写 %v → %v）—— 默认模式每 3 秒重解析三份大 JSON", first, second)
	}

	// 失效之后必须重算：at 被刷成新时间。
	invalidatePhoneBoardCache()
	get()
	phoneBoardCache.Lock()
	third := phoneBoardCache.at
	phoneBoardCache.Unlock()
	if third.Equal(first) {
		t.Fatal("调过 invalidatePhoneBoardCache 之后应该重算并刷新时间戳")
	}
}
