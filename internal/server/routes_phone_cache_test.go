package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

// 迁移说明（T12）：本文件从仓库根目录迁入 internal/server。桥接层拆除后，
// 原先的 phoneLootSaved / phoneLootFile / phoneBoard / phoneLootRow / phoneKeep /
// loadPhoneLoot / updatePhoneLoot / resetPhoneLootStore / loadHideoutLevels /
// invalidateDataCaches 一律改成对应子包的导出符号；断言一个字没改。

// resetPhoneBoardCache 把全局缓存恢复到「从没缓存过」的状态。
// 这些测试改的是包级变量，必须自己收拾干净，否则后面的测试会拿到上一个用例的缓存。
func resetPhoneBoardCache(t *testing.T) {
	t.Helper()
	oldTTL := phoneBoardCacheTTL
	phoneBoardCache.Lock()
	phoneBoardCache.entries = nil
	phoneBoardCache.Unlock()
	t.Cleanup(func() {
		phoneBoardCacheTTL = oldTTL
		phoneBoardCache.Lock()
		phoneBoardCache.entries = nil
		phoneBoardCache.Unlock()
	})
}

// seedPhoneBoardCache 往 LRU 里塞一条「预序列化好」的缓存项（和 handler 建出来的形状一致）。
func seedPhoneBoardCache(t *testing.T, key, mapName string, at time.Time) {
	t.Helper()
	body, err := json.Marshal(phone.Board{Map: mapName})
	if err != nil {
		t.Fatalf("序列化测试数据失败：%v", err)
	}
	phoneBoardCachePut(phoneBoardCacheEntry{key: key, at: at, body: body, etag: phoneBoardETag(body)})
}

// phoneCacheEntryAt 读某个 key 的缓存时间戳（没有这个 key 就是零值）。
func phoneCacheEntryAt(t *testing.T, key string) time.Time {
	t.Helper()
	phoneBoardCache.Lock()
	defer phoneBoardCache.Unlock()
	for _, e := range phoneBoardCache.entries {
		if e.key == key {
			return e.at
		}
	}
	return time.Time{}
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
	// 没有缓存过 → 不命中。
	if phoneBoardCacheHit("", now) {
		t.Fatal("还没缓存过就不该命中")
	}

	seedPhoneBoardCache(t, "", "", now)

	// 带空 key 且刚写过 → 必须命中。旧写法这里会返回 false。
	if !phoneBoardCacheHit("", now.Add(500*time.Millisecond)) {
		t.Fatal("默认模式（mapID 为空）应该命中缓存，否则每 3 秒重解析一次三份大 JSON")
	}
}

// TestPhoneBoardCacheKeyIsolation：带不同 map 参数不能互相串。
func TestPhoneBoardCacheKeyIsolation(t *testing.T) {
	resetPhoneBoardCache(t)
	now := time.Now()

	seedPhoneBoardCache(t, "bigmap", "bigmap", now)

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

// TestPhoneBoardCacheLRUMultiKey：多槽 LRU 的核心判据 —— 不同 key 共存、不互冲，
// 超出 4 个才淘汰，淘汰的是**最久未用**的那个而不是刚写进来的。
func TestPhoneBoardCacheLRUMultiKey(t *testing.T) {
	resetPhoneBoardCache(t)
	now := time.Now()
	keys := []string{"", "bigmap", "factory4_day", "woods"}
	for _, k := range keys {
		seedPhoneBoardCache(t, k, k, now)
	}

	// 不互冲：每个 key 取回的都是自己那份 body（不是最后一个写入的）。
	for _, k := range keys {
		e, ok := phoneBoardCached(k, now)
		if !ok {
			t.Fatalf("key %q 应该命中（多槽时 4 个 key 必须共存）", k)
		}
		var b phone.Board
		if err := json.Unmarshal(e.body, &b); err != nil {
			t.Fatalf("key %q 的缓存 body 不是合法 JSON：%v", k, err)
		}
		if b.Map != k {
			t.Fatalf("key %q 取回了 map=%q 的数据 —— 多 key 互相串了", k, b.Map)
		}
		if e.etag == "" {
			t.Fatalf("key %q 的缓存项没有 ETag", k)
		}
	}

	// 淘汰顺序另开一轮干净状态：seed 4 个 → 访问其中 3 个提升 → 插第 5 个淘汰最旧的。
	resetPhoneBoardCache(t)
	for _, k := range keys {
		seedPhoneBoardCache(t, k, k, now)
	}
	// 种子写入顺序让 factory4_day 变成末尾（最久未用）：每次都插到最前面。
	phoneBoardCacheHit("", now)
	phoneBoardCacheHit("bigmap", now)
	phoneBoardCacheHit("woods", now)

	seedPhoneBoardCache(t, "shoreline", "shoreline", now)

	if phoneBoardCacheHit("factory4_day", now) {
		t.Fatal("第 5 个 key 进来时应该淘汰最久未用的 factory4_day")
	}
	for _, k := range []string{"", "bigmap", "woods", "shoreline"} {
		if !phoneBoardCacheHit(k, now) {
			t.Fatalf("刚访问过/刚写入的 key %q 不该被淘汰", k)
		}
	}
}

// TestPhoneBoardCacheExpires：超过 TTL 必须重算。
func TestPhoneBoardCacheExpires(t *testing.T) {
	resetPhoneBoardCache(t)
	phoneBoardCacheTTL = 3 * time.Second
	now := time.Now()

	seedPhoneBoardCache(t, "", "", now)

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

	seedPhoneBoardCache(t, "", "", now)

	if !phoneBoardCacheHit("", now) {
		t.Fatal("前置条件：失效前应该命中")
	}
	InvalidatePhoneBoardCache()
	if phoneBoardCacheHit("", now) {
		t.Fatal("失效后不该命中（交了任务/勾了已带上/抓了图之后要立刻看到新状态）")
	}
	// 多槽：别的 key 也必须一起失效，不能只清一个槽。
	seedPhoneBoardCache(t, "bigmap", "bigmap", now)
	InvalidatePhoneBoardCache()
	if phoneBoardCacheHit("bigmap", now) {
		t.Fatal("失效必须清掉全部 key（多槽时不知道调用方之前命中的是哪张图）")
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
	RegisterPhoneRoutes(mux, &AppEnv{})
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
		var board phone.Board
		if err := json.NewDecoder(resp.Body).Decode(&board); err != nil {
			t.Fatalf("响应不是合法 JSON：%v", err)
		}
	}

	get()
	first := phoneCacheEntryAt(t, "")
	if first.IsZero() {
		t.Fatal("第一次请求后应该有缓存时间戳")
	}

	time.Sleep(30 * time.Millisecond)
	get()
	second := phoneCacheEntryAt(t, "")
	if !second.Equal(first) {
		t.Fatalf("第二次无参数请求穿透了缓存（at 被改写 %v → %v）—— 默认模式每 3 秒重解析三份大 JSON", first, second)
	}

	// 失效之后必须重算：at 被刷成新时间。
	InvalidatePhoneBoardCache()
	get()
	third := phoneCacheEntryAt(t, "")
	if third.Equal(first) {
		t.Fatal("调过 InvalidatePhoneBoardCache 之后应该重算并刷新时间戳")
	}
}

// TestPhoneBoardHandlerETag304：缓存项带预序列化 body + ETag，
// If-None-Match 命中时回 304 且不再发整屏 JSON。
func TestPhoneBoardHandlerETag304(t *testing.T) {
	resetPhoneBoardCache(t)
	oldTTL := phoneBoardCacheTTL
	phoneBoardCacheTTL = 10 * time.Second
	defer func() { phoneBoardCacheTTL = oldTTL }()

	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/phone/board")
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	body1, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("读响应失败：%v", err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("第一次状态码 %d", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("命中缓存必须带 ETag（否则手机没法走 304）")
	}
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag 形状不对（应当带引号）：%q", etag)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-cache") && !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control 必须是 no-cache / no-store，实际 %q", cc)
	}
	var board phone.Board
	if err := json.Unmarshal(body1, &board); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}

	// If-None-Match 命中 → 304，body 空，ETag 仍在。
	req, err := http.NewRequest("GET", srv.URL+"/phone/board", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("If-None-Match", etag)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("带 If-None-Match 请求失败：%v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match 匹配时应回 304，实际 %d", resp2.StatusCode)
	}
	if len(body2) != 0 {
		t.Fatalf("304 不该带 body，实际 %d 字节", len(body2))
	}
	if got := resp2.Header.Get("ETag"); got != etag {
		t.Fatalf("304 也要带同一个 ETag：%q != %q", got, etag)
	}

	// ETag 不匹配 → 200 全量，且 body 与第一次逐字节一致（预序列化的结果稳定）。
	req2, _ := http.NewRequest("GET", srv.URL+"/phone/board", nil)
	req2.Header.Set("If-None-Match", `"不匹配的-etag"`)
	resp3, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("带不匹配 If-None-Match 请求失败：%v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if resp3.StatusCode != 200 {
		t.Fatalf("ETag 不匹配时应回 200，实际 %d", resp3.StatusCode)
	}
	if string(body3) != string(body1) {
		t.Fatalf("同一个缓存项的 body 应逐字节一致：%d vs %d 字节", len(body3), len(body1))
	}
}

// TestPhoneMethodNotAllowedReturnsJSON：405 必须是合法 JSON，不是纯文本。
//
// 旧代码先设 Content-Type: application/json 再调 http.Error（纯文本），
// 手机端 resp.json() 直接抛异常，用户看到的是「请求失败」而不是真正的原因。
func TestPhoneMethodNotAllowedReturnsJSON(t *testing.T) {
	resetPhoneBoardCache(t)
	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cases := []struct{ path, method string }{
		{"/phone/snap", http.MethodGet},
		{"/phone/loot", http.MethodPut},
		{"/phone/open", http.MethodGet},
	}
	for _, c := range cases {
		req, err := http.NewRequest(c.method, srv.URL+c.path, nil)
		if err != nil {
			t.Fatalf("构造请求失败：%v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s 失败：%v", c.method, c.path, err)
		}
		var body struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s 应回 405，实际 %d", c.method, c.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s 405 的 Content-Type 应是 JSON，实际 %q", c.path, ct)
		}
		if decodeErr != nil {
			t.Fatalf("%s 405 响应不是合法 JSON：%v", c.path, decodeErr)
		}
		if body.OK || body.Error != "Method not allowed" {
			t.Fatalf("%s 405 JSON 内容不对：%+v", c.path, body)
		}
	}
}

// TestPhoneCrossSiteBlocked：Sec-Fetch-Site: cross-site 对读端点也要拦。
//
// 只用 Origin 校验会漏掉 no-cors 的 GET（Origin 可能缺失），
// 手机上 /phone/board、/phone/find 的数据就是这么被恶意页面读走的。
func TestPhoneCrossSiteBlocked(t *testing.T) {
	resetPhoneBoardCache(t)
	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cases := []struct{ path, method string }{
		{"/phone/board", http.MethodGet},
		{"/phone/find", http.MethodGet},
		{"/phone/snap", http.MethodPost},
		{"/phone/loot", http.MethodPost},
		{"/phone/open", http.MethodPost},
	}
	for _, c := range cases {
		var rdr io.Reader
		if c.method == http.MethodPost {
			rdr = strings.NewReader(`{"action":"add","name":"x"}`)
		}
		req, err := http.NewRequest(c.method, srv.URL+c.path, rdr)
		if err != nil {
			t.Fatalf("构造请求失败：%v", err)
		}
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s 失败：%v", c.method, c.path, err)
		}
		var body struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s 带 cross-site 应回 403，实际 %d", c.method, c.path, resp.StatusCode)
		}
		if decodeErr != nil {
			t.Fatalf("%s 403 响应不是合法 JSON：%v", c.path, decodeErr)
		}
		if body.OK || body.Error == "" {
			t.Fatalf("%s 403 JSON 内容不对：%+v", c.path, body)
		}
	}
}

// TestPhoneSameOriginAllowed：同源 Origin（等于 http://+Host）必须放行，
// 否则手机会把自己的正常轮询一起挡掉。
func TestPhoneSameOriginAllowed(t *testing.T) {
	resetPhoneBoardCache(t)
	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	req, err := http.NewRequest("GET", srv.URL+"/phone/board", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("Origin", srv.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("同源请求失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("同源 Origin 应放行，实际 %d", resp.StatusCode)
	}

	// 别的 Origin 必须拒（哪怕 Sec-Fetch-Site 没带）。
	req2, _ := http.NewRequest("GET", srv.URL+"/phone/board", nil)
	req2.Header.Set("Origin", "http://evil.example")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("异源请求失败：%v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("异源 Origin 应回 403，实际 %d", resp2.StatusCode)
	}
}

// TestPhoneFindLimitAndQueryClamp 是 /phone/find 两个细节的纯函数判据：
// limit 默认 20 / 上限 50，q 超过 100 rune 截断（中文按 rune 截，不能切出半个字）。
func TestPhoneFindLimitAndQueryClamp(t *testing.T) {
	limits := map[string]int{
		"": 20, "1": 1, "20": 20, "50": 50, "51": 50, "999": 50,
		"0": 20, "-3": 20, "abc": 20, " 7 ": 7,
	}
	for raw, want := range limits {
		if got := phoneFindLimit(raw); got != want {
			t.Errorf("phoneFindLimit(%q) = %d，期望 %d", raw, got, want)
		}
	}

	if got := phoneClampQuery("  螺丝刀  ", 100); got != "螺丝刀" {
		t.Errorf("phoneClampQuery 应去掉首尾空白：%q", got)
	}
	long := strings.Repeat("刀", 150)
	got := phoneClampQuery(long, 100)
	if n := utf8.RuneCountInString(got); n != 100 {
		t.Errorf("超长 q 应截到 100 rune，实际 %d", n)
	}
	if !utf8.ValidString(got) {
		t.Error("截断后不能出现半个 UTF-8 字符")
	}
	if got := phoneClampQuery(long, 0); got != long {
		t.Error("maxRunes<=0 表示不限长")
	}
}

// TestPhoneFindHandlerClampsQuery 走真实路由确认 q 的截断真的生效在响应里。
func TestPhoneFindHandlerClampsQuery(t *testing.T) {
	resetPhoneBoardCache(t)
	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	long := strings.Repeat("刀", 150)
	resp, err := http.Get(srv.URL + "/phone/find?q=" + long + "&limit=999")
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("状态码 %d", resp.StatusCode)
	}
	var out struct {
		Query string          `json:"q"`
		Rows  []phone.LootRow `json:"rows"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if n := utf8.RuneCountInString(out.Query); n != 100 {
		t.Fatalf("响应里的 q 应被截到 100 rune，实际 %d", n)
	}
}

// ---------------------------------------------------------------------------
// P1-B2：/phone/board 的「漏网写路径」—— 写盘之后必须立刻作废这份 3 秒缓存
// ---------------------------------------------------------------------------

// boardTestServer 起一个同时挂了任务/地图/手机三组路由的真 mux。
// 程序目录指到临时目录：/hideout-levels 会写盘，绝不能把 hideout-levels.json
// 写进仓库根（那是真实运行态文件）。
func boardTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	resetPhoneBoardCache(t)
	oldTTL := phoneBoardCacheTTL
	phoneBoardCacheTTL = 10 * time.Second
	t.Cleanup(func() { phoneBoardCacheTTL = oldTTL })

	dir := useTempExeFolder(t)

	env := &AppEnv{}
	mux := http.NewServeMux()
	RegisterTaskRoutes(mux, env)
	RegisterMapRoutes(mux, env)
	RegisterPhoneRoutes(mux, env)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, dir
}

// primeBoardCache 打一次 /phone/board 把缓存填上，并确认真的填上了（前置条件）。
func primeBoardCache(t *testing.T, url string) {
	t.Helper()
	resp, err := http.Get(url + "/phone/board")
	if err != nil {
		t.Fatalf("请求 /phone/board 失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("/phone/board 状态码 %d", resp.StatusCode)
	}
	var board phone.Board
	if err := json.NewDecoder(resp.Body).Decode(&board); err != nil {
		t.Fatalf("/phone/board 响应不是合法 JSON：%v", err)
	}
	if !phoneBoardCacheHit("", time.Now()) {
		t.Fatal("前置条件：刚请求过，缓存应该是热的")
	}
}

// postJSON 发一个不带 Origin 的 POST（Origin 为空时 handler 放行）。
func postJSON(t *testing.T, url, body string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s 失败：%v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("POST %s 状态码 %d", url, resp.StatusCode)
	}
}

// TestPhoneLootDeleteRemovesAllDuplicates：del 必须删掉**所有**匹配条目。
//
// 旧写法 `if !removed && …` 只跳第一条：同一件东西点两次 +1 会留下两条，
// 手机上点「删」只少一条，看着像没删掉。
func TestPhoneLootDeleteRemovesAllDuplicates(t *testing.T) {
	srv, _ := boardTestServer(t)
	// phone 的清单缓存只有一个槽、不带路径：boardTestServer 把程序目录换到临时目录后
	// 上一轮留下的数据仍会被 LoadLoot 返回（写到临时目录、读的却是旧内存），必须显式清。
	phone.ResetLootStore()
	t.Cleanup(phone.ResetLootStore)

	if _, err := phone.UpdateLoot(func(data *phone.LootFile) error {
		data.Items = []phone.LootSaved{
			{ID: "id-screwdriver", Name: "螺丝刀", Count: 1},
			{ID: "id-screwdriver", Name: "螺丝刀", Count: 2},
			{ID: "id-screwdriver", Name: "螺丝刀", Count: 3, Text: "螺丝刀 x3"},
			{ID: "id-tape", Name: "布带", Count: 4},
		}
		data.Packed = map[string][]string{}
		return nil
	}); err != nil {
		t.Fatalf("预置清单失败：%v", err)
	}

	postJSON(t, srv.URL+"/phone/loot", `{"action":"del","id":"id-screwdriver","name":"螺丝刀"}`)

	loot := phone.LoadLoot()
	if len(loot.Items) != 1 || loot.Items[0].Name != "布带" {
		t.Fatalf("del 应删掉全部 3 条同名条目、只留布带，实际 %+v", loot.Items)
	}

	// 只带名字（手机老按钮不传 id）也要删掉全部同名条目。
	postJSON(t, srv.URL+"/phone/loot", `{"action":"del","name":"布带"}`)
	if loot := phone.LoadLoot(); len(loot.Items) != 0 {
		t.Fatalf("按名字 del 应删掉全部同名条目，实际 %+v", loot.Items)
	}

	// 空 id + 空 name 不许把清单整份清掉（那是 clear 的语义）。
	postJSON(t, srv.URL+"/phone/loot", `{"action":"add","name":"布带"}`)
	postJSON(t, srv.URL+"/phone/loot", `{"action":"del"}`)
	if loot := phone.LoadLoot(); len(loot.Items) != 1 {
		t.Fatalf("del 不带 id/name 时不该删任何东西，实际 %+v", loot.Items)
	}
}

// TestPhoneBoardCacheInvalidatedByHideoutLevels：藏身处等级写盘之后，
// 手机面板的「藏身处还要」必须立刻重算 —— 否则手机上还是按旧等级算的件数。
func TestPhoneBoardCacheInvalidatedByHideoutLevels(t *testing.T) {
	srv, dir := boardTestServer(t)
	primeBoardCache(t, srv.URL)

	postJSON(t, srv.URL+"/hideout-levels", `{"levels":{"武器架":2}}`)

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("POST /hideout-levels 写盘成功后 board 缓存必须作废（这是漏网的写路径之一）")
	}
	// 顺手证明真的写进了临时目录，而不是被别的东西吞掉。
	if _, err := os.Stat(filepath.Join(dir, "hideout-levels.json")); err != nil {
		t.Fatalf("藏身处等级没写到临时目录：%v", err)
	}
	if levels := quest.LoadHideoutLevels(); levels["武器架"] != 2 {
		t.Fatalf("藏身处等级没生效：%v", levels)
	}
}

// TestPhoneBoardCacheInvalidatedByManualMap：桌面端手动选图之后，
// 手机面板的「本局」要跟着换（BuildBoard 读 PickedMap）。
func TestPhoneBoardCacheInvalidatedByManualMap(t *testing.T) {
	srv, _ := boardTestServer(t)
	// 手动选图是包级状态（现在收在 mapstate.DefaultManager 里）：用完还原，别影响别的用例。
	oldID, oldRaid := mapstate.DefaultManager.ManualMapState()
	mapstate.DefaultManager.RestoreManualMap("", "")
	t.Cleanup(func() {
		mapstate.DefaultManager.RestoreManualMap(oldID, oldRaid)
	})

	primeBoardCache(t, srv.URL)

	postJSON(t, srv.URL+"/manual-map?id=bigmap", "")

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("POST /manual-map 成功后 board 缓存必须作废（否则手机上要等最多 3 秒才换图）")
	}
	if got := mapstate.DefaultManager.PickedMap(""); got != "bigmap" {
		t.Fatalf("手动选图没生效：PickedMap = %q", got)
	}
}

// TestInvalidateDataCachesClearsEverything：/update-data 成功收尾调的那个集中失效入口，
// 必须同时清掉手机面板缓存和攻略图清单（后者没有 sourceStamp 指纹，只能显式清）。
func TestInvalidateDataCachesClearsEverything(t *testing.T) {
	dir := useTempExeFolder(t)
	resetPhoneBoardCache(t)

	// 建一份「已经扫过」的攻略图清单：里面这件文件在临时目录里并不存在，
	// 只要缓存被清掉，再查必然变成 false。
	phone.SetGuideImageCacheForTest(map[string]bool{"存在的图.png": true})
	if !phone.GuideImageExists("存在的图.png") {
		t.Fatal("前置条件：刚塞进去的名字应该命中")
	}

	seedPhoneBoardCache(t, "", "旧数据", time.Now())

	// updater.InvalidateDataCaches 是「数据变了，进程内的缓存全部作废」的唯一入口，
	// 它经 SetOnDataUpdated 注入的钩子（本包 TestMain 里注册的是 NotifyDataUpdated）
	// 调到本包的两个 dataHooks —— 所以这里直接走同一条链，别在用例里手抄一遍。
	updater.InvalidateDataCaches()

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("数据失效之后 board 缓存必须作废")
	}
	if phone.GuideImageExists("存在的图.png") {
		t.Fatalf("数据失效之后攻略图清单必须重扫（临时目录 %s 里没有这张图）", dir)
	}
}
