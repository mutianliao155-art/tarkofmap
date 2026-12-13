package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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
