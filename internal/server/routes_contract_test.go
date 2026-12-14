package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
)

// 这组测试锁的是「核心 HTTP 路由的返回形状」，不是内容对不对 —— 形状一漂，
// 前端就是静默错位：`hideout` 从数组变对象，物价页排序直接读不到；
// `/tasks-selected` 少判一个 nil，勾了「进行中」就把「已完成」清零。
//
// 全部跑在 useTempExeFolder 的临时目录里：不读、不写根目录（现在是仓库根）的
// tasks-selected.json / hotkeys.json / mini-window.json 等运行态文件，
// 也不会因为本机真实进度而红绿不定。
//
// 三条已被真实踩过的契约（写在这里当索引，改代码前先看）：
//  1. /item-needs 的 hideout 是**字符串数组**，/task-needs?id= 的是**对象**（map）；
//  2. POST /hotkeys 的回包必须带 `enabled` 布尔键，否则前端 Object.assign 后勾选框按旧值弹回；
//  3. POST /tasks-selected 只覆盖带过来的字段，只发 ids 不许把 done 清空。
//
// 迁移说明（T12）：本文件从仓库根目录迁到 internal/server，handler() →
// Handler()、registerMiniStateRoute → RegisterMiniStateRoute、appEnv → AppEnv，
// resetHideoutLevelStoreForTest 里的 quest.ResetHideoutLevels 已经是子包导出符号。

const (
	contractItemPliers = "590c2b4386f77425357b6123" // 钳子：同一条数据既有任务需求又有藏身处需求
	contractTaskID     = "t1"
	contractDoneID     = "bbbbbbbbbbbbbbbbbbbbbbbb"
	contractActiveID   = "aaaaaaaaaaaaaaaaaaaaaaaa"
	contractActiveID2  = "cccccccccccccccccccccccc"
)

// contractMux 铺一份最小数据集并返回「生产同款」的 mux：
// Handler() 提供全部业务路由，RegisterMiniStateRoute 提供 main() 里那份 /mini/state。
func contractMux(t *testing.T) http.Handler {
	t.Helper()
	dir := useTempExeFolder(t)

	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			contractItemPliers: map[string]any{
				"n": "钳子", "e": "Pliers",
				// q 是精确到物品 id 的任务需求（t=任务 id、c=数量），/task-needs 靠它建索引。
				"q": []any{map[string]any{"t": contractTaskID, "c": 2}},
			},
		},
		// 顶层 hideout 是「物品 id → {tot, src:[{st,lv,c}]}」，/item-needs 的字符串数组由它拼出来。
		"hideout": map[string]any{
			contractItemPliers: map[string]any{
				"tot": 2,
				"src": []any{map[string]any{"st": "工作台", "lv": 1, "c": 2}},
			},
		},
		"barters": []any{},
		"crafts":  []any{},
	})
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{
			map[string]any{"id": contractTaskID, "name": "钳子测试", "trader": "测试商人"},
		},
	})
	writeJSON(t, filepath.Join(dir, "task-guides.json"), map[string]any{})
	// FIR 表：t1 要求「战局中找到」钳子，带 ?item= 时必须能查回来。
	writeJSON(t, filepath.Join(dir, "task-fir.json"), map[string]any{
		"pairs": map[string]any{contractTaskID: []any{contractItemPliers}},
	})
	// 空对象 = 不过滤藏身处等级（全量），否则 /item-needs 的 hideout 会被按 0 级滤掉。
	writeJSON(t, filepath.Join(dir, "hideout-levels.json"), map[string]any{})
	// LoadHideoutLevels 是「一次性读盘 + 内存副本」，不重置会拿到别的用例留下的等级。
	resetHideoutLevelStoreForTest(t)
	// 任务物品索引按文件 stamp 判重；显式建一次，免得第一条请求拿到空表。
	quest.LoadTaskNeedIndex()

	mux := http.NewServeMux()
	mux.Handle("/", Handler(dir, "", nil, false))
	RegisterMiniStateRoute(mux)
	return mux
}

// resetHideoutLevelStoreForTest 清掉藏身处等级的进程内副本（进入与退出各一次）。
//
// 迁移说明（T09a）：hideoutLevelStore 已随 hideoutlevels.go 迁进 internal/quest；
// quest.ResetHideoutLevels() 就是原来那三行赋值（once=false + levels=nil →
// 下一次 LoadHideoutLevels 重读磁盘），语义逐字等价。
func resetHideoutLevelStoreForTest(t *testing.T) {
	t.Helper()
	quest.ResetHideoutLevels()
	t.Cleanup(quest.ResetHideoutLevels)
}

// contractDo 发一条请求并返回 recorder。
func contractDo(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// contractDecode 把回包解析成通用 JSON 值，顺手校验 200 + JSON Content-Type。
func contractDecode(t *testing.T, rec *httptest.ResponseRecorder, path string) any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("%s 状态码 %d，body=%q", path, rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("%s 的 Content-Type 不是 JSON：%q", path, ct)
	}
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%s 回包不是合法 JSON：%v，body=%q", path, err, rec.Body.String())
	}
	return v
}

// contractCollectKey 递归收集所有同名键的值。响应外层形状可能演进（任务外壳换名字），
// 但「hideout 是什么类型」这条不能变，所以按键名找而不是钉死路径。
func contractCollectKey(v any, key string) []any {
	var out []any
	switch t := v.(type) {
	case map[string]any:
		for k, sub := range t {
			if k == key {
				out = append(out, sub)
				continue
			}
			out = append(out, contractCollectKey(sub, key)...)
		}
	case []any:
		for _, sub := range t {
			out = append(out, contractCollectKey(sub, key)...)
		}
	}
	return out
}

// TestItemNeedsHideoutIsStringArray：/item-needs 的 hideout 必须是**字符串数组**。
// 前端 keepScore / 物价页按数组遍历；换成对象就是「所有物品都没需求」，且不报错。
func TestItemNeedsHideoutIsStringArray(t *testing.T) {
	h := contractMux(t)
	rec := contractDo(t, h, http.MethodGet, "/item-needs", "")
	v := contractDecode(t, rec, "/item-needs")

	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("/item-needs 顶层应该是对象，实际 %T", v)
	}
	items, ok := obj["items"].([]any)
	if !ok {
		t.Fatalf("/item-needs 缺少 items 数组：%v", obj)
	}
	var sawHideout bool
	for _, it := range items {
		row, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("items 里应该是对象，实际 %T", it)
		}
		raw, ok := row["hideout"]
		if !ok {
			continue
		}
		arr, ok := raw.([]any)
		if !ok {
			t.Fatalf("物品 %v 的 hideout 应该是字符串数组，实际 %T（%v）", row["id"], raw, raw)
		}
		for _, el := range arr {
			s, ok := el.(string)
			if !ok {
				t.Fatalf("hideout 数组元素应该是字符串，实际 %T（%v）", el, el)
			}
			if s == "" {
				t.Fatalf("hideout 里有空字符串：%v", arr)
			}
		}
		if len(arr) > 0 {
			sawHideout = true
		}
	}
	if !sawHideout {
		t.Fatalf("夹具里的钳子有藏身处需求，/item-needs 却没给出任何非空 hideout（数据没喂进去？）")
	}
}

// TestTaskNeedsHideoutIsObject：/task-needs?id= 的 hideout 必须是**对象**（map）。
// 任务卡片按设施名分组渲染 chip；照 /item-needs 的数组去遍历会静默拿到 0 条。
func TestTaskNeedsHideoutIsObject(t *testing.T) {
	h := contractMux(t)
	rec := contractDo(t, h, http.MethodGet, "/task-needs?id="+contractTaskID, "")
	v := contractDecode(t, rec, "/task-needs?id="+contractTaskID)

	vals := contractCollectKey(v, "hideout")
	if len(vals) == 0 {
		t.Fatalf("/task-needs 里没有 hideout 字段（夹具里 t1 要钳子、钳子有藏身处需求）：%v", v)
	}
	var sawNonEmpty bool
	for _, raw := range vals {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("hideout 应该是对象（map），实际 %T（%v）", raw, raw)
		}
		for st, lv := range m {
			arr, ok := lv.([]any)
			if !ok {
				t.Fatalf("hideout[%q] 应该是数组，实际 %T", st, lv)
			}
			for _, el := range arr {
				if _, ok := el.(map[string]any); !ok {
					t.Fatalf("hideout[%q] 的元素应该是对象（{st,lv,qty}），实际 %T", st, el)
				}
			}
			if len(arr) > 0 {
				sawNonEmpty = true
			}
		}
	}
	if !sawNonEmpty {
		t.Fatalf("hideout 对象里一条设施需求都没有：%v", vals)
	}
}

// TestTaskFirShape：/task-fir 不带 item 回元信息（三个数字），带 item 回 {item,fir,tasks}。
func TestTaskFirShape(t *testing.T) {
	h := contractMux(t)

	meta := contractDecode(t, contractDo(t, h, http.MethodGet, "/task-fir", ""), "/task-fir")
	obj, ok := meta.(map[string]any)
	if !ok {
		t.Fatalf("/task-fir 顶层应该是对象，实际 %T", meta)
	}
	for _, key := range []string{"tasks", "pairs", "items"} {
		n, ok := obj[key].(float64)
		if !ok {
			t.Fatalf("/task-fir 的 %q 应该是数字，实际 %T（%v）", key, obj[key], obj[key])
		}
		if n < 0 {
			t.Fatalf("/task-fir 的 %q 是负数：%v", key, n)
		}
	}

	got := contractDecode(t, contractDo(t, h, http.MethodGet, "/task-fir?item="+contractItemPliers, ""), "/task-fir?item=")
	item, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("/task-fir?item= 顶层应该是对象，实际 %T", got)
	}
	if item["item"] != contractItemPliers {
		t.Fatalf("回包里的 item 应该是请求的物品 id，实际 %v", item["item"])
	}
	fir, ok := item["fir"].(bool)
	if !ok {
		t.Fatalf("fir 应该是布尔，实际 %T（%v）", item["fir"], item["fir"])
	}
	if !fir {
		t.Fatalf("夹具里 t1 要求 FIR 钳子，fir 却是 false")
	}
	tasks, ok := item["tasks"].([]any)
	if !ok {
		t.Fatalf("tasks 应该是数组，实际 %T（%v）", item["tasks"], item["tasks"])
	}
	if len(tasks) == 0 {
		t.Fatalf("fir=true 时 tasks 不该为空：%v", item)
	}
}

// TestHotkeysPostReturnsEnabled：GET 与 POST 的回包都必须带 `enabled` 布尔键。
// 这是 AGENTS.md 的红线：前端 `Object.assign(data, body)` 后重渲染，少了它就按旧值弹回，
// 用户看到的是「点了没反应」，而后端其实已经改了。
func TestHotkeysPostReturnsEnabled(t *testing.T) {
	h := contractMux(t)

	getState := func() map[string]any {
		t.Helper()
		v := contractDecode(t, contractDo(t, h, http.MethodGet, "/hotkeys", ""), "/hotkeys")
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("/hotkeys 顶层应该是对象，实际 %T", v)
		}
		if _, ok := m["actions"]; !ok {
			t.Fatalf("/hotkeys 缺少 actions：%v", m)
		}
		enabled, ok := m["enabled"].(bool)
		if !ok {
			t.Fatalf("GET /hotkeys 的 enabled 应该是布尔，实际 %T（%v）", m["enabled"], m["enabled"])
		}
		_ = enabled
		return m
	}

	before := getState()
	prior := before["enabled"].(bool)
	t.Cleanup(func() {
		// 把总开关改回去：hotkeys 状态是进程内全局，别把别的用例带偏。
		body := `{"enable":` + boolJSON(prior) + `}`
		contractDo(t, h, http.MethodPost, "/hotkeys", body)
	})

	body := `{"enable":` + boolJSON(!prior) + `}`
	rec := contractDo(t, h, http.MethodPost, "/hotkeys", body)
	v := contractDecode(t, rec, "POST /hotkeys")
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("POST /hotkeys 顶层应该是对象，实际 %T", v)
	}
	enabled, ok := m["enabled"].(bool)
	if !ok {
		t.Fatalf("POST /hotkeys 回包必须带 enabled 布尔键（否则前端勾选框按旧值弹回），实际 %T（%v）", m["enabled"], m["enabled"])
	}
	if enabled != !prior {
		t.Fatalf("POST 后 enabled 应该是 %v，实际 %v", !prior, enabled)
	}
	if again := getState(); again["enabled"] != enabled {
		t.Fatalf("GET 回的 enabled 与 POST 不一致：%v vs %v", again["enabled"], enabled)
	}
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// TestMiniStateRouteAndWrongPath：/mini/state 是唯一状态端点，必须 200 JSON；
// /mini-window/state 是错的路径，必须 404（build 排障文档里写死了这一对）。
func TestMiniStateRouteAndWrongPath(t *testing.T) {
	h := contractMux(t)

	rec := contractDo(t, h, http.MethodGet, "/mini/state", "")
	v := contractDecode(t, rec, "/mini/state")
	if _, ok := v.(map[string]any); !ok {
		t.Fatalf("/mini/state 应该回状态对象，实际 %T（%v）", v, v)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("/mini/state 必须 no-store（每拍都变），实际 %q", cc)
	}

	if got := contractDo(t, h, http.MethodGet, "/mini-window/state", ""); got.Code != http.StatusNotFound {
		t.Fatalf("/mini-window/state 必须是 404（正确路径是 /mini/state），实际 %d", got.Code)
	}
}

// TestPhoneRedirectsToSlash：/phone 是 302 到 /phone/ 的上帝入口，
// 直接 200 渲染会让页面里的相对路径（manifest、fetch）解析错一层。
func TestPhoneRedirectsToSlash(t *testing.T) {
	h := contractMux(t)
	rec := contractDo(t, h, http.MethodGet, "/phone", "")
	if rec.Code != http.StatusFound {
		t.Fatalf("/phone 应该 302，实际 %d，body=%q", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/phone/" {
		t.Fatalf("/phone 的 Location 应该是 /phone/，实际 %q", loc)
	}
}

// TestTasksSelectedPartialPostKeepsDone：只覆盖带过来的字段。
// 先写 ids+done，再只 POST ids —— done 必须原样保留（前端手机端/旧页面只发 ids）。
func TestTasksSelectedPartialPostKeepsDone(t *testing.T) {
	h := contractMux(t)

	readState := func() (ids, done []string) {
		t.Helper()
		v := contractDecode(t, contractDo(t, h, http.MethodGet, "/tasks-selected", ""), "GET /tasks-selected")
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("/tasks-selected 顶层应该是对象，实际 %T", v)
		}
		return jsonStrings(m["ids"]), jsonStrings(m["done"])
	}

	// 第一步：ids + done 一起发。
	contractDo(t, h, http.MethodPost, "/tasks-selected",
		`{"ids":["`+contractActiveID+`"],"done":["`+contractDoneID+`"]}`)
	ids, done := readState()
	if len(ids) != 1 || ids[0] != contractActiveID {
		t.Fatalf("第一步后 ids 应该是 [%s]，实际 %v", contractActiveID, ids)
	}
	if len(done) != 1 || done[0] != contractDoneID {
		t.Fatalf("第一步后 done 应该是 [%s]，实际 %v", contractDoneID, done)
	}

	// 第二步：只发 ids，不带 done。done 不许被清成 0。
	contractDo(t, h, http.MethodPost, "/tasks-selected", `{"ids":["`+contractActiveID2+`"]}`)
	ids, done = readState()
	if len(ids) != 1 || ids[0] != contractActiveID2 {
		t.Fatalf("第二步后 ids 应该换成 [%s]，实际 %v", contractActiveID2, ids)
	}
	if len(done) != 1 || done[0] != contractDoneID {
		t.Fatalf("只 POST ids 时 done 被清空了（必须是 [%s]），实际 %v", contractDoneID, done)
	}

	// 第三步：只发 done，ids 也不许被清空。
	contractDo(t, h, http.MethodPost, "/tasks-selected", `{"done":["`+contractDoneID+`"]}`)
	ids, done = readState()
	if len(ids) != 1 || ids[0] != contractActiveID2 {
		t.Fatalf("只 POST done 时 ids 被清空了（必须是 [%s]），实际 %v", contractActiveID2, ids)
	}
	if len(done) != 1 || done[0] != contractDoneID {
		t.Fatalf("第三步后 done 应该保持 [%s]，实际 %v", contractDoneID, done)
	}
}

// jsonStrings 把 JSON 字符串数组转成 []string（null 与缺省都算空）。
func jsonStrings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, el := range arr {
		if s, ok := el.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// ===== 清单 04：状态版本号 + 按任务增量合并 =====
//
// 这一组锁的是「旧轮询晚到 / 手动勾选与后台完成同时发生」时两条改动都不许丢。
// 关键前提：POST /tasks-selected 的回包必须带权威状态（version/ids/done/story/
// storyDone/merged），否则前端只能拿自己那份旧集合当基准 —— 那正是清单 04 要收口
// 的「掩盖未落盘改动」。

const (
	conflictTaskB = "dddddddddddddddddddddddd" // 玩家手动勾成「进行中」
	conflictTaskC = "eeeeeeeeeeeeeeeeeeeeeeee" // 后台日志同步标成「已完成」
)

// postSelected 发一条保存请求并把回包解析成对象（要求 200 + JSON）。
func postSelected(t *testing.T, h http.Handler, body string) map[string]any {
	t.Helper()
	v := contractDecode(t, contractDo(t, h, http.MethodPost, "/tasks-selected", body), "POST /tasks-selected")
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("POST /tasks-selected 顶层应该是对象，实际 %T（%v）", v, v)
	}
	return m
}

// stateOf 读 GET /tasks-selected 的 ids / done / version。
func stateOf(t *testing.T, h http.Handler) (ids, done []string, version int64) {
	t.Helper()
	m := contractDecode(t, contractDo(t, h, http.MethodGet, "/tasks-selected", ""),
		"GET /tasks-selected").(map[string]any)
	ver, ok := m["version"].(float64)
	if !ok && m["version"] != nil {
		t.Fatalf("version 应该是数字，实际 %T（%v）", m["version"], m["version"])
	}
	return jsonStrings(m["ids"]), jsonStrings(m["done"]), int64(ver)
}

// idSet 把数组折成集合，方便断言「在不在里面」。
func idSet(list []string) map[string]bool {
	out := map[string]bool{}
	for _, id := range list {
		out[id] = true
	}
	return out
}

// TestTasksSelectedConflictMergeKeepsBoth 是清单 04 的主回归：
// 客户端基于 baseVersion=1 手动把 B 勾成进行中；与此同时后台写者（日志同步 /
// 截图同步，这里直接调 quest.MutateTaskState 走同一条锁）已经把 C 标为完成，
// 磁盘推进到 version=2。客户端那条旧 POST 到的时候不许把 C 抹掉。
func TestTasksSelectedConflictMergeKeepsBoth(t *testing.T) {
	h := contractMux(t)

	// 第一步：建基线，拿到 version=1。
	base := postSelected(t, h, `{"ids":["`+contractActiveID+`"],"done":[]}`)
	if v, _ := base["version"].(float64); v != 1 {
		t.Fatalf("第一次保存后 version 应该是 1，实际 %v（回包 %v）", base["version"], base)
	}

	// 第二步：模拟后台写者（日志同步）在这期间把 C 标成已完成 —— 走的是同一个
	// quest.MutateTaskState，所以版本号一定跟着推进到 2。
	if err := quest.MutateTaskState(func(state *quest.TaskState) (bool, error) {
		state.Done = append(state.Done, conflictTaskC)
		return true, nil
	}); err != nil {
		t.Fatalf("模拟后台写者失败：%v", err)
	}
	if _, _, v := stateOf(t, h); v != 2 {
		t.Fatalf("后台写者落盘后 version 应该是 2，实际 %d", v)
	}

	// 第三步：客户端那条「基于 version=1、把 B 勾上」的 POST 才到。
	// 它同时带全量 ids/done（模拟旧前端的发包形状）与 baseVersion+delta。
	res := postSelected(t, h, `{"ids":["`+contractActiveID+`","`+conflictTaskB+`"],`+
		`"done":["`+contractDoneID+`"],`+
		`"baseVersion":1,`+
		`"delta":{"addIds":["`+conflictTaskB+`"]}}`)
	if merged, _ := res["merged"].(bool); !merged {
		t.Fatalf("baseVersion 落后于磁盘版本时必须报 merged=true，实际 %v（回包 %v）", res["merged"], res)
	}
	if v, _ := res["version"].(float64); v != 3 {
		t.Fatalf("冲突合并后 version 应该是 3，实际 %v（回包 %v）", res["version"], res)
	}
	resIDs := idSet(jsonStrings(res["ids"]))
	resDone := idSet(jsonStrings(res["done"]))
	if !resIDs[conflictTaskB] {
		t.Fatalf("回包 ids 里应该有玩家刚勾的 B：%v", res["ids"])
	}
	if !resDone[conflictTaskC] {
		t.Fatalf("回包 done 里必须有后台刚完成的 C（整份覆盖就会把它抹掉）：%v", res["done"])
	}
	if resIDs[conflictTaskC] {
		t.Fatalf("C 已完成，不该同时挂在 ids 里：%v", res["ids"])
	}

	// 重新 GET：落盘的结论必须和回包一致。
	ids, done, version := stateOf(t, h)
	if !idSet(ids)[conflictTaskB] || !idSet(done)[conflictTaskC] {
		t.Fatalf("GET 回的磁盘状态丢了改动：ids=%v done=%v", ids, done)
	}
	if version != 3 {
		t.Fatalf("GET 回的 version 应该是 3，实际 %d", version)
	}

	// 模拟重启：直接重新 LoadTaskState 读一遍文件（listener/内存状态全部丢掉）。
	restarted := quest.LoadTaskState()
	if !idSet(restarted.IDs)[conflictTaskB] {
		t.Fatalf("重启后 B（进行中）丢了：ids=%v done=%v", restarted.IDs, restarted.Done)
	}
	if !idSet(restarted.Done)[conflictTaskC] {
		t.Fatalf("重启后 C（已完成）丢了：ids=%v done=%v", restarted.IDs, restarted.Done)
	}
	if restarted.Version != 3 {
		t.Fatalf("重启后 version 应该是 3，实际 %d", restarted.Version)
	}
}

// TestTasksSelectedStaleAddIdsDoesNotUndoDone：后台已完成的任务不会被旧界面
// 「只是还挂在 addIds 里」倒退成进行中。规则是 done 优先、id 从 ids 里消失。
func TestTasksSelectedStaleAddIdsDoesNotUndoDone(t *testing.T) {
	h := contractMux(t)

	// version=1：空基线。
	postSelected(t, h, `{"ids":[],"done":[]}`)
	// version=2：后台把 C 标成完成。
	if err := quest.MutateTaskState(func(state *quest.TaskState) (bool, error) {
		state.Done = append(state.Done, conflictTaskC)
		return true, nil
	}); err != nil {
		t.Fatalf("模拟后台写者失败：%v", err)
	}

	// 旧界面的这份状态里 C 还在「进行中」（它没见过那次完成），于是 delta 里带着 addIds:[C]。
	res := postSelected(t, h, `{"baseVersion":1,"delta":{"addIds":["`+conflictTaskC+`"]}}`)
	if merged, _ := res["merged"].(bool); !merged {
		t.Fatalf("应该走冲突合并（merged=true），实际 %v", res["merged"])
	}
	if idSet(jsonStrings(res["ids"]))[conflictTaskC] {
		t.Fatalf("C 已被后台标成完成，旧界面的 addIds 不许把它倒退成进行中：%v", res["ids"])
	}
	if !idSet(jsonStrings(res["done"]))[conflictTaskC] {
		t.Fatalf("C 的完成状态必须保留：%v", res["done"])
	}

	// 落盘 + 重启都要保住。
	if !idSet(quest.LoadTaskState().Done)[conflictTaskC] {
		t.Fatalf("重启后 C 的完成状态丢了：%v", quest.LoadTaskState())
	}
}

// TestTasksSelectedExplicitRemoveDoneWins：玩家显式撤销完成（removeDone）必须生效，
// 不能被「磁盘上它还完成着」反过来压住 —— 这是上一条的另一半，缺了就等于撤销永久失效。
func TestTasksSelectedExplicitRemoveDoneWins(t *testing.T) {
	h := contractMux(t)

	// version=1：C 已完成。
	postSelected(t, h, `{"ids":[],"done":["`+conflictTaskC+`"]}`)
	// version=2：后台写者动别的任务，把版本推上去（制造冲突条件）。
	if err := quest.MutateTaskState(func(state *quest.TaskState) (bool, error) {
		state.Done = append(state.Done, contractDoneID)
		return true, nil
	}); err != nil {
		t.Fatalf("模拟后台写者失败：%v", err)
	}

	// 客户端基于 version=1 撤销 C 的完成。
	res := postSelected(t, h, `{"baseVersion":1,"delta":{"removeDone":["`+conflictTaskC+`"]}}`)
	if merged, _ := res["merged"].(bool); !merged {
		t.Fatalf("应该走冲突合并（merged=true），实际 %v", res["merged"])
	}
	if idSet(jsonStrings(res["done"]))[conflictTaskC] {
		t.Fatalf("显式 removeDone 没生效，C 还在 completed 里：%v", res["done"])
	}
	// 后台那位写进去的 contractDoneID 不许被这次撤销连带抹掉。
	if !idSet(jsonStrings(res["done"]))[contractDoneID] {
		t.Fatalf("后台刚写进去的完成被这次合并抹掉了：%v", res["done"])
	}
	if idSet(quest.LoadTaskState().Done)[conflictTaskC] {
		t.Fatalf("重启后 C 又被判成完成：%v", quest.LoadTaskState().Done)
	}
}

// ===== 清单 54：手机端局域网只读实时地图（GET /phone/map）=====

// phoneMapFixture 在临时程序目录里建一局「工厂二楼」夹具，返回 mux 与临时目录。
func phoneMapFixture(t *testing.T) (*http.ServeMux, string) {
	t.Helper()
	dir := useTempExeFolder(t)
	withMapChoice(t, "factory4_day")
	// 进行中任务：往事速递在工厂有点位（task-points.json 的 factory4_day）。
	writeJSON(t, filepath.Join(dir, "tasks-selected.json"), map[string]any{
		"ids":  []string{"59674eb386f774539f14813a"},
		"done": []string{},
	})
	// 工厂二楼高度带 3.2~6.3：y=4.5 应判「二楼」。
	syncShot(t, dir, 10, 4.5, 20)
	mux := http.NewServeMux()
	RegisterPhoneRoutes(mux, &AppEnv{Folder: dir, Logs: filepath.Join(dir, "missing-logs")})
	return mux, dir
}

type phoneMapTestReply struct {
	HasMap   bool   `json:"hasMap"`
	MapID    string `json:"mapId"`
	MapName  string `json:"mapName"`
	FloorKey string `json:"floorKey"`
	Floor    string `json:"floorName"`
	ShotAt   int64  `json:"shotAt"`
	Position *struct {
		U     float64 `json:"u"`
		V     float64 `json:"v"`
		Angle float64 `json:"angle"`
	} `json:"position"`
	Floors   []map[string]any `json:"floors"`
	Extracts []map[string]any `json:"extracts"`
	Tasks    []map[string]any `json:"tasks"`
}

// TestPhoneMapRouteReadOnlyPayload：GET /phone/map 必须是 200 JSON，
// 带正确的位置/朝向/楼层/撤离点/任务点，且 **绝不泄露** 截图目录或日志目录路径。
func TestPhoneMapRouteReadOnlyPayload(t *testing.T) {
	mux, dir := phoneMapFixture(t)
	rec := contractDo(t, mux, http.MethodGet, "/phone/map", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /phone/map 状态码 %d，body=%q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("/phone/map 的 Content-Type 不是 JSON：%q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("/phone/map 必须 no-store，实际 %q", cc)
	}
	var got phoneMapTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("/phone/map 回包不是合法 JSON：%v body=%q", err, rec.Body.String())
	}
	if !got.HasMap || got.MapID != "factory4_day" || got.MapName != "工厂" {
		t.Fatalf("地图识别不对：%+v", got)
	}
	if got.Position == nil {
		t.Fatalf("/phone/map 应带实时位置：%q", rec.Body.String())
	}
	m, ok := mapstate.Maps()["factory4_day"]
	if !ok {
		t.Fatal("maps.json 缺少 factory4_day")
	}
	wantU := m.A*10 + m.B*20 + m.C
	wantV := m.D*10 + m.E*20 + m.F
	if abs64(got.Position.U-wantU) > 1e-6 || abs64(got.Position.V-wantV) > 1e-6 {
		t.Fatalf("位置投影不对：got=(%v,%v) want=(%v,%v)", got.Position.U, got.Position.V, wantU, wantV)
	}
	if got.Position.Angle == 0 {
		t.Fatalf("朝向角度不应为 0（朝向箭头会指错）：%+v", got.Position)
	}
	if got.ShotAt <= 0 {
		t.Fatalf("shotAt 应是毫秒时间戳，实际 %d", got.ShotAt)
	}
	if got.Floor != "二楼" {
		t.Fatalf("y=4.5 应判二楼，实际 %q（floorKey=%q）", got.Floor, got.FloorKey)
	}
	if len(got.Floors) != 4 {
		t.Fatalf("工厂应有 4 层元数据，实际 %d：%v", len(got.Floors), got.Floors)
	}
	for _, key := range []string{"name", "image", "key", "group", "floorKey"} {
		if _, ok := got.Floors[0][key]; !ok {
			t.Fatalf("floors[0] 缺少字段 %q：%v", key, got.Floors[0])
		}
	}
	// 底图组切换要靠 svgGroup（工厂四层共用 Factory.svg）：缺了它手机端只能看到整张叠图。
	if got.Floors[1]["svgGroup"] != "main" {
		t.Fatalf("floors[1] 应带 svgGroup=main（工厂地面层），实际 %v", got.Floors[1]["svgGroup"])
	}
	if len(got.Extracts) == 0 {
		t.Fatal("factory4_day 应返回撤离点清单")
	}
	for _, key := range []string{"name", "image", "u", "v", "faction"} {
		if _, ok := got.Extracts[0][key]; !ok {
			t.Fatalf("extracts[0] 缺少字段 %q：%v", key, got.Extracts[0])
		}
	}
	if len(got.Tasks) == 0 {
		t.Fatal("进行中任务「往事速递」在工厂应有点位")
	}
	for _, key := range []string{"name", "u", "v", "floor"} {
		if _, ok := got.Tasks[0][key]; !ok {
			t.Fatalf("tasks[0] 缺少字段 %q：%v", key, got.Tasks[0])
		}
	}

	// 隐私红线：响应体绝不能包含本机目录路径。
	body := rec.Body.String()
	for _, leak := range []string{dir, strings.ReplaceAll(dir, `\`, `\\`), "missing-logs"} {
		if leak != "" && strings.Contains(body, leak) {
			t.Fatalf("/phone/map 泄露了本机路径 %q：%s", leak, body)
		}
	}
	if strings.Contains(body, `"Folder"`) || strings.Contains(body, `"Logs"`) {
		t.Fatalf("/phone/map 不应有 Folder/Logs 字段：%s", body)
	}
}

func abs64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// TestPhoneMapMethodAndCrossSite：写方法 405 JSON，跨站请求 403 JSON。
func TestPhoneMapMethodAndCrossSite(t *testing.T) {
	mux, _ := phoneMapFixture(t)

	post := contractDo(t, mux, http.MethodPost, "/phone/map", `{}`)
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /phone/map 应 405，实际 %d", post.Code)
	}
	var errBody struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(post.Body.Bytes(), &errBody); err != nil || errBody.OK || errBody.Error == "" {
		t.Fatalf("POST /phone/map 405 应是 JSON 错误：%q（%v）", post.Body.String(), err)
	}

	req := httptest.NewRequest(http.MethodGet, "/phone/map", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("跨站 GET /phone/map 应 403，实际 %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.OK || errBody.Error == "" {
		t.Fatalf("/phone/map 403 应是 JSON 错误：%q（%v）", rec.Body.String(), err)
	}
}

// TestPhoneMapThroughMobileGateway：完整手机网关（phone.Gateway + Handler(..., mobile=true)）下，
// /<token>/phone/map 与 /<token>/maps/... 可访问，桌面写端点仍被网关挡住。
func TestPhoneMapThroughMobileGateway(t *testing.T) {
	dir := useTempExeFolder(t)
	withMapChoice(t, "bigmap")
	const token = "0123456789abcdef0123456789abcdef01234567"
	const host = "192.168.1.5:8769"
	app := Handler(dir, filepath.Join(dir, "no-logs"), nil, true)
	gw := phone.Gateway(app, "/"+token, []string{host})
	do := func(method, suffix string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/"+token+suffix, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodGet, "/phone/map")
	if rec.Code != http.StatusOK {
		t.Fatalf("手机网关 GET /phone/map 应 200，实际 %d body=%q", rec.Code, rec.Body.String())
	}
	var got phoneMapTestReply
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("手机网关 /phone/map 回包不是合法 JSON：%v", err)
	}
	if !got.HasMap || got.MapID != "bigmap" {
		t.Fatalf("手机网关 /phone/map 应识别到 bigmap：%+v", got)
	}
	if mapRec := do(http.MethodGet, "/maps/Customs.svg"); mapRec.Code != http.StatusOK {
		t.Fatalf("手机网关 GET /maps/Customs.svg 应 200，实际 %d", mapRec.Code)
	}
	for _, suffix := range []string{"/manual-map", "/manual-floor", "/quit"} {
		if r := do(http.MethodPost, suffix); r.Code != http.StatusNotFound {
			t.Fatalf("手机网关 POST %s 应 404，实际 %d", suffix, r.Code)
		}
	}
}

// TestTasksSelectedWithoutDeltaKeepsLegacySemantics：不带 delta / baseVersion 的请求
// （手机端、旧页面）必须逐字沿用「各自判 nil、只覆盖带过来的字段」的老语义，
// 版本号照常推进，merged 恒为 false。这是零破坏那条红线的直接断言。
func TestTasksSelectedWithoutDeltaKeepsLegacySemantics(t *testing.T) {
	h := contractMux(t)

	postSelected(t, h, `{"ids":["`+contractActiveID+`"],"done":["`+contractDoneID+`"]}`)
	res := postSelected(t, h, `{"ids":["`+contractActiveID2+`"]}`)
	if merged, _ := res["merged"].(bool); merged {
		t.Fatalf("没有 delta/baseVersion 的请求不该走冲突合并，实际 merged=%v", merged)
	}
	if !idSet(jsonStrings(res["ids"]))[contractActiveID2] {
		t.Fatalf("ids 没被覆盖成新的：%v", res["ids"])
	}
	if !idSet(jsonStrings(res["done"]))[contractDoneID] {
		t.Fatalf("只发 ids 时 done 被清空了：%v", res["done"])
	}
	if v, _ := res["version"].(float64); v != 2 {
		t.Fatalf("每次有效写盘 version 都要 +1（第二次应是 2），实际 %v", res["version"])
	}
}
