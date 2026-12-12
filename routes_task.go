package main

// 任务类路由：任务/物品数据、任务进度读写（含前置链补完成）、截图扫描。
// 从 main.go 那个 640 行的 handler() 里搬出来的，逻辑没改。

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// serveJSONWithETag 用「强 ETag + 304 Not Modified」发一份大 JSON。
//
// 白名单里这几份单件不小（task-guides.json 883 KB、items.json 4.5 MB），
// 页面每刷新一次、手机上每 3 秒一轮都在整份重下。带上 ETag 之后浏览器会发
// If-None-Match，内容没变就只回一个 304 空体 —— 省掉的是整份字节，而不是缓存语义。
//
// 两个必须记住的点：
//  1. ETag 来自 sourceStamp(raw)。loadLayerFile 是「磁盘优先」，所以根目录 JSON 一改内容就变、
//     ETag 立刻跟着变，客户端刷新必然拿到 200 + 新内容。**绝不能**把 ETag 建成「文件名+大小」
//     或者启动时算一次的常量 —— 那会变成「改了 JSON 却收到 304」这种陈旧返回。
//  2. Cache-Control 用 no-cache，不是 no-store：no-store 让浏览器连副本都不许存，
//     每次只能整份重下（ETag 白配）；no-cache 允许存，但每次使用前必须回来问一句，
//     正好配合 304。
func serveJSONWithETag(w http.ResponseWriter, r *http.Request, raw []byte) {
	etag := `"` + sourceStamp(raw) + `"`
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write(raw)
}

// etagMatches 判断 If-None-Match 里有没有当前 ETag。
// 请求头是逗号分隔的列表，还可能带 W/ 弱校验前缀（弱比较对 If-None-Match 是合法的）。
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "*" {
			// RFC 9110：`*` 表示「只要这份资源现在存在」。我们手里就有，按命中处理。
			return true
		}
		if strings.TrimPrefix(part, "W/") == want {
			return true
		}
	}
	return false
}

func registerTaskRoutes(mux *http.ServeMux, env *appEnv) {
	mux.HandleFunc("/keys.json", func(w http.ResponseWriter, r *http.Request) {
		serveJSONWithETag(w, r, loadKeys(exeFolder))
	})
	mux.HandleFunc("/tasks.json", func(w http.ResponseWriter, r *http.Request) {
		serveJSONWithETag(w, r, loadTasks(exeFolder))
	})
	// 白名单：前端会 fetch、或者 Go 内部走 loadLayerFile 取的 JSON。
	// task-steps.json / yx-taskpoints.json 已从这里摘掉 —— 它们是 tools/gen_point_merge.py
	// 的输入（只读磁盘），不是运行期数据；留在白名单里等于把 302 KB 白嵌进二进制，
	// 还提供一个没人调、内容还可能是旧版的接口。
	for _, name := range []string{"doors.json", "loot.json", "caches.json", "spawns.json", "switches.json", "transits.json", "weapons.json", "mapinfo.json", "extracts.json", "task-guides.json", "quest-locale.json", "yx-markers.json", "items.json", "yx-tree.json", "yx-tasks.json", "task-points.json", "task-fir.json", "task-unlock.json", "extract-switchneed.json"} {
		name := name
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			serveJSONWithETag(w, r, loadLayerFile(exeFolder, name))
		})
	}
	mux.HandleFunc("/tasks-selected", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(loadTaskState())
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		var body taskState
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		// 只覆盖这次带过来的字段：手机端 / 旧版页面只发 ids、done，不能把剧情进度清掉。
		//
		// 整段「读 → 改 → 写」放进 mutateTaskState（taskStateMu）：
		//   - 以前这里读了两次 loadTaskState()，一次当「当前状态」、一次当「改动前的样子」。
		//     两次读之间文件可能已经被日志同步 / 后台截图同步改过，于是「新勾了哪些」算错，
		//     补前置的种子就错；而且最后那次整份写回会把别人刚写的结论盖掉。
		//     现在只在锁里读一次，改之前先把 prev 快照出来，两次读合并成一次。
		//   - 写盘统一走 saveTaskState（备份 + 原子写），不再自己 Marshal + writeFileAtomic。
		var added []string
		var names []string
		graph := loadQuestGraph(exeFolder)
		err := mutateTaskState(func(state *taskState) (bool, error) {
			prevDone := map[string]bool{}
			for _, id := range state.Done {
				prevDone[id] = true
			}
			prevActive := map[string]bool{}
			for _, id := range state.IDs {
				prevActive[id] = true
			}
			// 只覆盖这次带过来的字段：IDs 与 Done 必须**各自**判 nil。
			// 写成 `if body.IDs != nil || body.Done != nil` 然后双双赋值，等于
			// 「发哪个都顺手清掉另一个」：只发 {ids:[...]} 时 body.Done 是 nil，
			// filterTaskIDs(nil) 变成空数组，done 被清成 0（AGENTS.md 里那条契约就是这么破的）。
			if body.IDs != nil {
				state.IDs = filterTaskIDs(body.IDs)
			}
			if body.Done != nil {
				state.Done = filterTaskIDs(body.Done)
			}
			if body.Story != nil {
				state.Story = filterStoryIDs(body.Story)
			}
			if body.StoryDone != nil {
				state.StoryDone = filterStoryIDs(body.StoryDone)
			}
			// 手动勾选也按前置链补完成：能接这个任务，说明它前面那串必然已经做完了。
			// 网页自己会先补一次（界面立刻能看到）；这里补的是手机端、旧页面和直接调接口的。
			//
			// 只用「这次新勾的」当证据，不拿文件里的历史当证据：否则把一个任务从已完成
			// 里撤销掉，它会被自己的后续任务立刻推回来，撤销就失效了。
			doneSet := map[string]bool{}
			for _, id := range state.Done {
				doneSet[id] = true
			}
			activeSet := map[string]bool{}
			for _, id := range state.IDs {
				activeSet[id] = true
			}
			seeds := map[string]bool{}
			for id := range doneSet {
				if !prevDone[id] {
					seeds[id] = true
				}
			}
			for id := range activeSet {
				if !prevActive[id] {
					seeds[id] = true
				}
			}
			added, _ = closePrereqs(graph, seeds, doneSet, activeSet)
			if added == nil {
				added = []string{}
			}
			state.Done = keysOf(doneSet)
			state.IDs = keysOf(activeSet)
			// 手动勾选是玩家自己点的，比任何自动来源都权威：记上来源和「此刻是哪一代」，
			// 以后转生清理旧代时**不会**动这些。
			gen := questCurrentGen()
			now := questNowStamp()
			// 把账本挂到「列表里真正存在的 id」上，而不是本次差异集：
			// 老用户的进度是在来源账本上线之前写进去的，来源为空。第一次走这个接口时
			// 如果只标记差异，整份老数据永远是「来源不明」—— 那转生时就分不清哪些是
			// 应该清掉的日志结论。这里按当前列表补一次：手点保存过的都算 manual。
			for _, id := range state.IDs {
				markSource(state, id, srcManual, now)
				if _, ok := state.Gens[id]; !ok || state.Gens[id] == genUnknown {
					state.Gens[id] = gen
				}
			}
			for _, id := range state.Done {
				markSource(state, id, srcManual, now)
				if _, ok := state.Gens[id]; !ok || state.Gens[id] == genUnknown {
					state.Gens[id] = gen
				}
			}
			for id := range seeds {
				markSource(state, id, srcManual, now)
				state.Gens[id] = gen
			}
			for _, id := range added {
				markSource(state, id, srcPrereq, now)
				if _, ok := state.Gens[id]; !ok || state.Gens[id] == genUnknown {
					state.Gens[id] = gen
				}
			}
			names = make([]string, 0, len(added))
			for _, id := range added {
				if n := graph.name[id]; n != "" {
					names = append(names, n)
				} else {
					names = append(names, id)
				}
			}
			return true, nil
		})
		if err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		env.notifyStateMutated()
		if len(added) > 0 {
			logEvent("task state: 勾选补前置 %d 个", len(added))
		}
		json.NewEncoder(w).Encode(map[string]any{"added": added, "names": names})
	})
	// /close-prereqs：按前置链把「必然已经做完」的任务补进 done。
	// 截图同步时会自动推；这个接口是给导入进度、或者想把存量一次补齐时手动调的。
	mux.HandleFunc("/close-prereqs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		graph := loadQuestGraph(exeFolder)
		// 和 /tasks-selected 一样：读 → 改 → 写在 taskStateMu 里一次做完。
		var added, cleared, names []string
		var result map[string]any
		unchanged := false
		err := mutateTaskState(func(state *taskState) (bool, error) {
			done := map[string]bool{}
			for _, id := range state.Done {
				done[id] = true
			}
			active := map[string]bool{}
			for _, id := range state.IDs {
				active[id] = true
			}
			added, cleared = closePrereqs(graph, nil, done, active)
			if added == nil {
				added = []string{}
			}
			if cleared == nil {
				cleared = []string{}
			}
			names = make([]string, 0, len(added))
			for _, id := range added {
				if n := graph.name[id]; n != "" {
					names = append(names, n)
				} else {
					names = append(names, id)
				}
			}
			result = map[string]any{"added": added, "names": names, "cleared": cleared}
			if len(added) == 0 && len(cleared) == 0 {
				result["unchanged"] = true
				unchanged = true
				return false, nil
			}
			state.Done = keysOf(done)
			state.IDs = keysOf(active)
			now := questNowStamp()
			gen := questCurrentGen()
			for _, id := range added {
				markSource(state, id, srcPrereq, now)
				state.Gens[id] = gen
			}
			return true, nil
		})
		if err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		if unchanged {
			json.NewEncoder(w).Encode(result)
			return
		}
		env.notifyStateMutated()
		logEvent("close prereqs: added=%d cleared=%d", len(added), len(cleared))
		if len(added) > 0 {
			logEvent("close prereqs: %s", graph.describe(added, 12))
		}
		json.NewEncoder(w).Encode(result)
	})
	// /quest-events：日志里的任务事件（交完 / 失败），网页每 3 秒拉一次。
	// 带 ?apply=1 时顺手把完成/失败写进 tasks-selected.json，返回这次改了哪些。
	mux.HandleFunc("/quest-events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if env.logs == "" {
			json.NewEncoder(w).Encode(map[string]any{"error": "没找到游戏日志目录", "events": []questEvent{}})
			return
		}
		if r.Method == http.MethodPost || r.URL.Query().Get("apply") != "" {
			result := questSyncApply(env.logs)
			if result.Added == nil {
				result.Added = []questEvent{}
			}
			if result.Failed == nil {
				result.Failed = []questEvent{}
			}
			json.NewEncoder(w).Encode(result)
			return
		}
		events := questEvents(env.logs)
		if events == nil {
			events = []questEvent{}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"events": events,
			"count":  len(events),
			"file":   limitedPath(env.logs),
		})
	})

	// /item-needs：每个物品「还有没有用」的画像（任务要不要、能不能换/造、是不是材料）。
	// 数据全在本地 items.json + tasks.json，第一次请求时建一次索引（约 5000 物品 × 3 个名字）。
	// 带 ?id=1 只出 id 列表，给前端做「有用的物品」集合用，省流量。
	mux.HandleFunc("/item-needs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		// 这里先同步建一次索引，再取 rows。
		//
		// 为什么要多这一行：main.go 里是 `go loadItemNeeds(exeFolder)` —— 后台起协程建索引，
		// 启动后头几百毫秒里如果前端就来拉 /item-needs（刷新页面、手机端一开就拉），
		// loadItemNeedRows() 拿到的是 nil，接口回 `{"items":[],"count":0}`，
		// 页面表现成「所有物品都没有需求」—— 一个不报错、不自愈（要等下次刷新）的静默空列表。
		// loadItemNeeds 按 sourceStamp 判重，已经建好就直接返回，重复调没有额外开销。
		loadItemNeeds(exeFolder)
		rows := loadItemNeedRows()
		rows = applyHideoutLevels(rows, loadHideoutLevels())
		if r.URL.Query().Get("id") != "" {
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			json.NewEncoder(w).Encode(map[string]any{"ids": ids, "count": len(ids)})
			return
		}
		if rows == nil {
			rows = []itemNeedRow{}
		}
		json.NewEncoder(w).Encode(map[string]any{"items": rows, "count": len(rows)})
	})


	// /task-points：合并后的任务点位库（我们自己 + 另一份现成数据）的元信息。
	// 全量点位用静态文件 /task-points.json（走上面的白名单），这里只给「有几张图、各几个点」，
	// 免得 2 万多个点的 JSON 每次刷新都过一遍 Go 的编码器。
	mux.HandleFunc("/task-points", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		tp := loadTaskPoints()
		info := tp.info()
		if taskID := r.URL.Query().Get("task"); taskID != "" {
			// ?task=<id> 只回这个任务的点，前端打开任务卡片时用。
			rows := tp.pointsOf(taskID, r.URL.Query().Get("map"))
			if rows == nil {
				rows = []*taskPoint{}
			}
			json.NewEncoder(w).Encode(map[string]any{"task": taskID, "name": tp.taskPointName(taskID), "points": rows})
			return
		}
		json.NewEncoder(w).Encode(info)
	})

	// /task-needs?id=<任务id>：这个任务要捡什么（物品名字 + 数量 + 在哪一步）。
	// 不带 id 时回全部任务的 id 列表，前端做「有物品清单」的角标用。
	mux.HandleFunc("/task-needs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if taskID := r.URL.Query().Get("id"); taskID != "" {
			name := loadTaskPoints().taskPointName(taskID)
			if lib := loadQuestLibrary(exeFolder); lib.name[taskID] != "" {
				name = lib.name[taskID]
			}
			json.NewEncoder(w).Encode(taskNeedsOf(taskID, name))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ids": taskNeedsWithItems()})
	})

	// /hideout-levels：玩家藏身处各设施已建到几级。
	// GET 回 {stations:[全部设施名], levels:{已设的}, filtering}；
	// POST {levels:{武器架:3,…}} 整份覆盖（没列的设施 = 0 级 = 不参与统计）。
	// 传空 {} = 回到「不过滤，显示全量」（老行为）。
	mux.HandleFunc("/hideout-levels", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if r.Method == http.MethodPost {
			var body struct {
				Levels map[string]int `json:"levels"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
				http.Error(w, "bad json", 400)
				return
			}
			if err := saveHideoutLevels(body.Levels); err != nil {
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			// 藏身处等级会改「藏身处还要什么」那一整块（手机面板的 bring/pick 都读它），
			// 写完必须立刻作废手机面板的 3 秒缓存，否则手机上还是按旧等级算的数字。
			// 走钩子喊一声，和别的写路径保持一致（不再直接依赖 phone 域）。
			env.notifyStateMutated()
		}
		levels := loadHideoutLevels()
		json.NewEncoder(w).Encode(hideoutLevelView{
			Stations:  hideoutStations(),
			Levels:    levels,
			Filtering: hideoutFilterOn(levels),
		})
	})

	// /task-fir?item=<物品id>：这件东西有没有任务要求「战局中找到」（FIR）。
	// 物价页拿它给物品打「必须自己带出来」的标 —— 买来的是不能用交任务的。
	// 不带 item 时回元信息（几个任务、几对），排查用。
	mux.HandleFunc("/task-fir", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		loadTaskFIR()
		if itemID := r.URL.Query().Get("item"); itemID != "" {
			// 走 firForItem（内部加锁读快照），别直接摸 taskFIRStore.byItem ——
			// 现在这张表会随源文件变化整体重建，裸读会和重建撞上。
			fir, tasks := firForItem(itemID)
			json.NewEncoder(w).Encode(map[string]any{
				"item":  itemID,
				"fir":   fir,
				"tasks": tasks,
			})
			return
		}
		tasks, pairs, items := firMeta()
		json.NewEncoder(w).Encode(map[string]any{
			"tasks": tasks,
			"pairs": pairs,
			"items": items,
		})
	})

	mux.HandleFunc("/scan-tasks", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		// 全扫正在跑时直接拒掉单张扫描：两边会同时起 OCR（runOcr 里还有一道闸门，
		// 但排队会把全扫的每一页都拖慢，慢到超时就被 forceKillTree 打掉 → 漏任务）。
		// 409 而不是排队等：全扫一跑就是十几页，等完用户早以为「点了没反应」。
		if allScan.isRunning() {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{"error": "全扫正在进行，先等它跑完再点「抓一张」"})
			return
		}
		shot, ok := newestShotFile(env.folder)
		if !ok {
			json.NewEncoder(w).Encode(map[string]string{"error": "截图目录里还没有 PNG：先在游戏里按一下截图键"})
			return
		}
		start := time.Now()
		path := filepath.Join(env.folder, shot.Name)
		names := taskNames(exeFolder)
		matches, unknown, lines, err := scanShot(path, names, 20*time.Second)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(scanReply{
			File:    shot.Name,
			Lines:   lines,
			Matches: matches,
			Unknown: unknown,
			Millis:  time.Since(start).Milliseconds(),
		})
	}))
	mux.HandleFunc("/scan-tasks-all", desktopWriteOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(allScan.snapshot())
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if !allScan.start("准备：把鼠标放到任务列表上") {
			json.NewEncoder(w).Encode(map[string]string{"error": "上一次全扫还没结束"})
			return
		}
		go runAllTaskScan(env.folder, exeFolder)
		json.NewEncoder(w).Encode(map[string]bool{"started": true})
	}))
}