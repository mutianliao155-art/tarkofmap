package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// ---------------------------------------------------------------------------
// P1-B2：/phone/board 的「漏网写路径」—— 写盘之后必须立刻作废这份 3 秒缓存
// ---------------------------------------------------------------------------

// boardTestServer 起一个同时挂了任务/地图/手机三组路由的真 mux。
// exeFolder 指到临时目录：/hideout-levels 会写盘，绝不能把 hideout-levels.json
// 写进程序目录（那是真实运行态文件）。
func boardTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	resetPhoneBoardCache(t)
	oldTTL := phoneBoardCacheTTL
	phoneBoardCacheTTL = 10 * time.Second
	t.Cleanup(func() { phoneBoardCacheTTL = oldTTL })

	oldFolder := exeFolder
	dir := t.TempDir()
	exeFolder = dir
	t.Cleanup(func() { exeFolder = oldFolder })

	env := &appEnv{}
	mux := http.NewServeMux()
	registerTaskRoutes(mux, env)
	registerMapRoutes(mux, env)
	registerPhoneRoutes(mux, env)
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
	var board phoneBoard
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

// TestPhoneBoardCacheInvalidatedByHideoutLevels：藏身处等级写盘之后，
// 手机面板的「藏身处还要」必须立刻重算 —— 否则手机上还是按旧等级算的件数。
func TestPhoneBoardCacheInvalidatedByHideoutLevels(t *testing.T) {
	srv, dir := boardTestServer(t)
	primeBoardCache(t, srv.URL)

	postJSON(t, srv.URL+"/hideout-levels", `{"levels":{"武器架":2}}`)

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("POST /hideout-levels 写盘成功后 board 缓存必须作废（这是漏网的写路径之一）")
	}
	// 顺手证明真的写进了临时目录，而不是被 beforeEach 吞掉。
	if _, err := os.Stat(filepath.Join(dir, "hideout-levels.json")); err != nil {
		t.Fatalf("藏身处等级没写到临时目录：%v", err)
	}
	if levels := loadHideoutLevels(); levels["武器架"] != 2 {
		t.Fatalf("藏身处等级没生效：%v", levels)
	}
}

// TestPhoneBoardCacheInvalidatedByManualMap：桌面端手动选图之后，
// 手机面板的「本局」要跟着换（buildPhoneBoard 读 pickedMap）。
func TestPhoneBoardCacheInvalidatedByManualMap(t *testing.T) {
	srv, _ := boardTestServer(t)
	// 手动选图是包级状态：用完还原，别影响别的用例。
	mapChoice.Lock()
	oldID, oldRaid := mapChoice.ID, mapChoice.Raid
	mapChoice.ID, mapChoice.Raid = "", ""
	mapChoice.Unlock()
	t.Cleanup(func() {
		mapChoice.Lock()
		mapChoice.ID, mapChoice.Raid = oldID, oldRaid
		mapChoice.Unlock()
	})

	primeBoardCache(t, srv.URL)

	postJSON(t, srv.URL+"/manual-map?id=bigmap", "")

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("POST /manual-map 成功后 board 缓存必须作废（否则手机上要等最多 3 秒才换图）")
	}
	if got := pickedMap(""); got != "bigmap" {
		t.Fatalf("手动选图没生效：pickedMap = %q", got)
	}
}

// TestInvalidateDataCachesClearsEverything：/update-data 成功收尾调的那个集中失效入口，
// 必须同时清掉手机面板缓存和攻略图清单（后者没有 sourceStamp 指纹，只能显式清）。
func TestInvalidateDataCachesClearsEverything(t *testing.T) {
	dir := useTempExeFolder(t)
	resetPhoneBoardCache(t)

	// 建一份「已经扫过」的攻略图清单：里面这件文件在临时目录里并不存在，
	// 只要缓存被清掉，再查必然变成 false。
	phoneGuideImgMu.Lock()
	phoneGuideImgSet = map[string]bool{"存在的图.png": true}
	phoneGuideImgMu.Unlock()
	if !phoneGuideImgExists("存在的图.png") {
		t.Fatal("前置条件：刚塞进去的名字应该命中")
	}

	phoneBoardCache.Lock()
	phoneBoardCache.key = ""
	phoneBoardCache.at = time.Now()
	phoneBoardCache.data = phoneBoard{Map: "旧数据"}
	phoneBoardCache.Unlock()

	invalidateDataCaches()

	if phoneBoardCacheHit("", time.Now()) {
		t.Fatal("invalidateDataCaches 之后 board 缓存必须作废")
	}
	if phoneGuideImgExists("存在的图.png") {
		t.Fatalf("invalidateDataCaches 之后攻略图清单必须重扫（临时目录 %s 里没有这张图）", dir)
	}
}
