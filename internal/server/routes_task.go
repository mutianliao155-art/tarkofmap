package server

// 任务类路由：任务/物品数据、任务进度读写（含前置链补完成）、截图扫描。
// 从根目录 main.go 那个 640 行的 handler() 里搬出来的（T12 迁入本包），逻辑没改。

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/security"
)

// serveJSONWithETag / etagMatches 已搬到 internal/assets/etag.go（强 ETag + 304 的语义
// 与指纹来源 SourceStamp 放在同一个包里），这里直接用子包的导出方法。
func serveJSONWithETag(w http.ResponseWriter, r *http.Request, raw []byte) {
	currentAssetStore().ServeJSONWithETag(w, r, raw)
}

// loadKeys / loadTasks / loadLayerFile 同样是子包的一行调用（磁盘优先、embed 兜底）。
func loadKeys(dir string) []byte { return currentAssetStore().LoadKeys(dir) }

func loadTasks(dir string) []byte { return currentAssetStore().LoadTasks(dir) }

func loadLayerFile(dir, name string) []byte { return currentAssetStore().LoadLayerFile(dir, name) }

// taskDelta 是「按任务增量」的改动集（清单 04）：只描述这一轮玩家动了哪几个 id，
// 而不是整组覆盖。前端基于自己上次对齐时的集合算出它，后端在 taskStateMu 里把它
// 叠到**磁盘最新状态**上 —— 这样在防抖窗口里被日志同步 / 截图同步 / 手机端写进去的
// 任务不会被整份 POST 抹掉。
//
// 八个字段都走 quest.FilterTaskIDs / FilterStoryIDs，与整份字段同一道闸门。
type taskDelta struct {
	AddIDs          []string `json:"addIds,omitempty"`
	RemoveIDs       []string `json:"removeIds,omitempty"`
	AddDone         []string `json:"addDone,omitempty"`
	RemoveDone      []string `json:"removeDone,omitempty"`
	AddStory        []string `json:"addStory,omitempty"`
	RemoveStory     []string `json:"removeStory,omitempty"`
	AddStoryDone    []string `json:"addStoryDone,omitempty"`
	RemoveStoryDone []string `json:"removeStoryDone,omitempty"`
}

// apply 把增量叠到给定集合上。旧集合就地改，增删顺序固定为「先加后删」——
// 同一个 id 同时出现在 add 与 remove 里时按删除算（玩家的最后一次点击是撤销）。
func (d *taskDelta) apply(taskIDs map[string]bool, done map[string]bool, story map[string]bool, storyDone map[string]bool) {
	if d == nil {
		return
	}
	for _, id := range quest.FilterTaskIDs(d.AddIDs) {
		taskIDs[id] = true
	}
	for _, id := range quest.FilterTaskIDs(d.RemoveIDs) {
		delete(taskIDs, id)
	}
	for _, id := range quest.FilterTaskIDs(d.AddDone) {
		done[id] = true
	}
	for _, id := range quest.FilterTaskIDs(d.RemoveDone) {
		delete(done, id)
	}
	for _, id := range quest.FilterStoryIDs(d.AddStory) {
		story[id] = true
	}
	for _, id := range quest.FilterStoryIDs(d.RemoveStory) {
		delete(story, id)
	}
	for _, id := range quest.FilterStoryIDs(d.AddStoryDone) {
		storyDone[id] = true
	}
	for _, id := range quest.FilterStoryIDs(d.RemoveStoryDone) {
		delete(storyDone, id)
	}
}

// taskSelectedBody 是 POST /tasks-selected 的请求体。
//
// 向后兼容是硬要求：手机端、旧页面、TestTasksSelectedPartialPostKeepsDone 发的就是
// {"ids":[...]} / {"done":[...]} / 整份四个字段，这些必须按「各自判 nil、只覆盖带过来的字段」
// 的老语义走。新前端额外带 baseVersion + delta，走按任务增量合并那条路。
type taskSelectedBody struct {
	IDs       []string `json:"ids"`
	Done      []string `json:"done"`
	Story     []string `json:"story"`
	StoryDone []string `json:"storyDone"`

	// BaseVersion 是前端保存时看到的版本号；nil = 老客户端，不做冲突判定。
	BaseVersion *int64     `json:"baseVersion,omitempty"`
	Delta       *taskDelta `json:"delta,omitempty"`
}

// RegisterTaskRoutes 铺任务类路由。
//
// 程序目录每一拍现算（迁移前是直接在 handler 里读根包的 exeFolder）：
// 单测靠改 provider 把数据指到临时目录，注册时抓一次快照会在那一刻失准。
func RegisterTaskRoutes(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("/keys.json", func(w http.ResponseWriter, r *http.Request) {
		serveJSONWithETag(w, r, loadKeys(appDir()))
	})
	mux.HandleFunc("/tasks.json", func(w http.ResponseWriter, r *http.Request) {
		serveJSONWithETag(w, r, loadTasks(appDir()))
	})
	// 白名单：前端会 fetch、或者 Go 内部走 loadLayerFile 取的 JSON。
	// task-steps.json / yx-taskpoints.json 已从这里摘掉 —— 它们是 tools/gen_point_merge.py
	// 的输入（只读磁盘），不是运行期数据；留在白名单里等于把 302 KB 白嵌进二进制，
	// 还提供一个没人调、内容还可能是旧版的接口。
	for _, name := range []string{"doors.json", "loot.json", "caches.json", "dolls.json", "spawns.json", "switches.json", "transits.json", "weapons.json", "mapinfo.json", "extracts.json", "task-guides.json", "quest-locale.json", "yx-markers.json", "items.json", "yx-tree.json", "yx-tasks.json", "task-points.json", "task-fir.json", "task-unlock.json", "extract-switchneed.json"} {
		name := name
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			serveJSONWithETag(w, r, loadLayerFile(appDir(), name))
		})
	}
	mux.HandleFunc("/tasks-selected", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(quest.LoadTaskState())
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
		var body taskSelectedBody
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		// 只覆盖这次带过来的字段：手机端 / 旧版页面只发 ids、done，不能把剧情进度清掉。
		//
		// 整段「读 → 改 → 写」放进 quest.MutateTaskState（taskStateMu）：
		//   - 以前这里读了两次 loadTaskState()，一次当「当前状态」、一次当「改动前的样子」。
		//     两次读之间文件可能已经被日志同步 / 后台截图同步改过，于是「新勾了哪些」算错，
		//     补前置的种子就错；而且最后那次整份写回会把别人刚写的结论盖掉。
		//     现在只在锁里读一次，改之前先把 prev 快照出来，两次读合并成一次。
		//   - 写盘统一走 quest.SaveTaskState（备份 + 原子写），不再自己 Marshal + writeFileAtomic。
		var added []string
		var names []string
		// merged 表示「这次请求撞上了并发写者，走的是按任务增量合并」，回给前端用来判断
		// 要不要刷新任务列表与点位层（合并后本地看到的东西可能和提交时不一样了）。
		var merged bool
		// final 是落盘后的权威状态（闭包里拷出来，后面只把 Version 补上 +1）。
		var final quest.TaskState
		graph := quest.LoadQuestGraph(appDir())
		err := quest.MutateTaskState(func(state *quest.TaskState) (bool, error) {
			prevDone := map[string]bool{}
			for _, id := range state.Done {
				prevDone[id] = true
			}
			prevActive := map[string]bool{}
			for _, id := range state.IDs {
				prevActive[id] = true
			}
			// 情况 A 的冲突判据：带了 delta 与 baseVersion，但磁盘上的版本已经不是
			// 前端看到的那一个 —— 说明这期间有别的写者（日志同步 / 截图同步 / 手机端 /
			// 另一个窗口）落过盘。这时候**绝不能用整份 ids/done 覆盖**：那会把别人
			// 刚写进去的任务整份抹掉（清单 04 要收口的那条）。
			conflict := body.Delta != nil && body.BaseVersion != nil && *body.BaseVersion != state.Version
			if conflict {
				merged = true
			}

			// 四个集合是本次写盘的工作副本：先在磁盘最新状态上建，再按请求叠改动。
			activeSet := quest.CopyIDSet(prevActive)
			doneSet := quest.CopyIDSet(prevDone)
			storySet := map[string]bool{}
			for _, id := range state.Story {
				storySet[id] = true
			}
			storyDoneSet := map[string]bool{}
			for _, id := range state.StoryDone {
				storyDoneSet[id] = true
			}
			storyTouched, storyDoneTouched := false, false

			if !conflict {
				// 只覆盖这次带过来的字段：IDs 与 Done 必须**各自**判 nil。
				// 写成 `if body.IDs != nil || body.Done != nil` 然后双双赋值，等于
				// 「发哪个都顺手清掉另一个」：只发 {ids:[...]} 时 body.Done 是 nil，
				// quest.FilterTaskIDs(nil) 变成空数组，done 被清成 0（AGENTS.md 里那条契约就是这么破的）。
				if body.IDs != nil {
					activeSet = map[string]bool{}
					for _, id := range quest.FilterTaskIDs(body.IDs) {
						activeSet[id] = true
					}
				}
				if body.Done != nil {
					doneSet = map[string]bool{}
					for _, id := range quest.FilterTaskIDs(body.Done) {
						doneSet[id] = true
					}
				}
				if body.Story != nil {
					storySet = map[string]bool{}
					for _, id := range quest.FilterStoryIDs(body.Story) {
						storySet[id] = true
					}
					storyTouched = true
				}
				if body.StoryDone != nil {
					storyDoneSet = map[string]bool{}
					for _, id := range quest.FilterStoryIDs(body.StoryDone) {
						storyDoneSet[id] = true
					}
					storyDoneTouched = true
				}
			}
			// delta 一律叠在上面（冲突时它是**唯一**的改动来源）。同一个 id 同时在
			// add 与 remove 里按删除算 —— 玩家的最后一次点击是撤销。
			if body.Delta != nil {
				body.Delta.apply(activeSet, doneSet, storySet, storyDoneSet)
				if len(quest.FilterStoryIDs(body.Delta.AddStory))+len(quest.FilterStoryIDs(body.Delta.RemoveStory)) > 0 {
					storyTouched = true
				}
				if len(quest.FilterStoryIDs(body.Delta.AddStoryDone))+len(quest.FilterStoryIDs(body.Delta.RemoveStoryDone)) > 0 {
					storyDoneTouched = true
				}
			}

			// 手动勾选也按前置链补完成：能接这个任务，说明它前面那串必然已经做完了。
			// 网页自己会先补一次（界面立刻能看到）；这里补的是手机端、旧页面和直接调接口的。
			//
			// 只用「这次新勾的」当证据，不拿文件里的历史当证据：否则把一个任务从已完成
			// 里撤销掉，它会被自己的后续任务立刻推回来，撤销就失效了。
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
			// 冲突合并时 seeds 只能来自 delta 动过的 id：磁盘上「后台刚完成的任务」
			// 对这份旧界面来说是没见过的，把它当新种子会拿它去推一串前置，
			// 那是别人的结论、不是这次玩家的操作。
			if conflict {
				fromDelta := map[string]bool{}
				for _, id := range quest.FilterTaskIDs(body.Delta.AddIDs) {
					fromDelta[id] = true
				}
				for _, id := range quest.FilterTaskIDs(body.Delta.AddDone) {
					fromDelta[id] = true
				}
				for id := range seeds {
					if !fromDelta[id] {
						delete(seeds, id)
					}
				}
			}
			// ClosePrereqs 开头就会把「已完成却又挂在进行中」的剔掉 —— 这正好是清单 04
			// 要的「后台已完成的任务不被旧界面 addIds 倒退」：旧界面只 addIds、没显式
			// removeDone 时，done 优先，id 只从 ids 里消失，完成状态保留。
			added, _ = quest.ClosePrereqs(graph, seeds, doneSet, activeSet)
			if added == nil {
				added = []string{}
			}
			state.Done = quest.KeysOf(doneSet)
			state.IDs = quest.KeysOf(activeSet)
			if storyTouched {
				state.Story = quest.KeysOf(storySet)
			}
			if storyDoneTouched {
				state.StoryDone = quest.KeysOf(storyDoneSet)
			}
			// 手动勾选是玩家自己点的，比任何自动来源都权威：记上来源和「此刻是哪一代」，
			// 以后转生清理旧代时**不会**动这些。
			gen := quest.QuestCurrentGen()
			now := quest.QuestNowStamp()
			// 把账本挂到「列表里真正存在的 id」上，而不是本次差异集：
			// 老用户的进度是在来源账本上线之前写进去的，来源为空。第一次走这个接口时
			// 如果只标记差异，整份老数据永远是「来源不明」—— 那转生时就分不清哪些是
			// 应该清掉的日志结论。这里按当前列表补一次：手点保存过的都算 manual。
			//
			// 例外是冲突合并：合并后的列表里混着磁盘上别人写的条目（后台日志刚完成的
			// 任务、截图同步刚勾的），把它们标成 manual 会让转生清理永远摘不掉。
			// 那条路上只认 delta 动过的 id。
			manualIDs := map[string]bool{}
			if conflict {
				for _, id := range quest.FilterTaskIDs(body.Delta.AddIDs) {
					manualIDs[id] = true
				}
				for _, id := range quest.FilterTaskIDs(body.Delta.AddDone) {
					manualIDs[id] = true
				}
				for id := range seeds {
					manualIDs[id] = true
				}
			} else {
				for _, id := range state.IDs {
					manualIDs[id] = true
				}
				for _, id := range state.Done {
					manualIDs[id] = true
				}
				for id := range seeds {
					manualIDs[id] = true
				}
			}
			for id := range manualIDs {
				quest.MarkSource(state, id, quest.SrcManual, now)
				if _, ok := state.Gens[id]; !ok || state.Gens[id] == quest.GenUnknown {
					state.Gens[id] = gen
				}
			}
			for _, id := range added {
				quest.MarkSource(state, id, quest.SrcPrereq, now)
				if _, ok := state.Gens[id]; !ok || state.Gens[id] == quest.GenUnknown {
					state.Gens[id] = gen
				}
			}
			names = make([]string, 0, len(added))
			for _, id := range added {
				if n := graph.NameOf(id); n != "" {
					names = append(names, n)
				} else {
					names = append(names, id)
				}
			}
			// 权威状态就在手边，拷一份给回包用（Version 由 MutateTaskState 递增，
			// 出锁后补上 +1，不在这里自己动它）。
			final = *state
			return true, nil
		})
		if err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		env.NotifyStateMutated()
		if len(added) > 0 {
			fsutil.LogEvent("task state: 勾选补前置 %d 个", len(added))
		}
		// 回包：added / names 是老字段（前端一直靠它把补前置并进界面），后面这几个是
		// 清单 04 新增的权威状态 —— 一次往返就拿到落盘后的版本号与合并结果，
		// 前端不必再 GET 一遍就能对齐本地集合与 sync.base*（也就没有「用自己那份旧集合
		// 覆写基准」那个漏洞）。
		//
		// version 是落盘后的版本号：闭包里拿到的是写盘前的 state.Version，
		// MutateTaskState 在锁内 ++ 之后才写，所以这里 +1 才是权威值。
		if final.IDs == nil {
			final.IDs = []string{}
		}
		if final.Done == nil {
			final.Done = []string{}
		}
		if final.Story == nil {
			final.Story = []string{}
		}
		if final.StoryDone == nil {
			final.StoryDone = []string{}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"added":     added,
			"names":     names,
			"version":   final.Version + 1,
			"ids":       final.IDs,
			"done":      final.Done,
			"story":     final.Story,
			"storyDone": final.StoryDone,
			"merged":    merged,
		})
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
		graph := quest.LoadQuestGraph(appDir())
		// 和 /tasks-selected 一样：读 → 改 → 写在 taskStateMu 里一次做完。
		var added, cleared, names []string
		var result map[string]any
		unchanged := false
		err := quest.MutateTaskState(func(state *quest.TaskState) (bool, error) {
			done := map[string]bool{}
			for _, id := range state.Done {
				done[id] = true
			}
			active := map[string]bool{}
			for _, id := range state.IDs {
				active[id] = true
			}
			added, cleared = quest.ClosePrereqs(graph, nil, done, active)
			if added == nil {
				added = []string{}
			}
			if cleared == nil {
				cleared = []string{}
			}
			names = make([]string, 0, len(added))
			for _, id := range added {
				if n := graph.NameOf(id); n != "" {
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
			state.Done = quest.KeysOf(done)
			state.IDs = quest.KeysOf(active)
			now := quest.QuestNowStamp()
			gen := quest.QuestCurrentGen()
			for _, id := range added {
				quest.MarkSource(state, id, quest.SrcPrereq, now)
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
		env.NotifyStateMutated()
		fsutil.LogEvent("close prereqs: added=%d cleared=%d", len(added), len(cleared))
		if len(added) > 0 {
			fsutil.LogEvent("close prereqs: %s", graph.Describe(added, 12))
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
		if env.logsOf() == "" {
			json.NewEncoder(w).Encode(map[string]any{"error": "没找到游戏日志目录", "events": []quest.QuestEvent{}})
			return
		}
		if r.Method == http.MethodPost || r.URL.Query().Get("apply") != "" {
			result := quest.QuestSyncApply(env.logsOf())
			if result.Added == nil {
				result.Added = []quest.QuestEvent{}
			}
			if result.Failed == nil {
				result.Failed = []quest.QuestEvent{}
			}
			json.NewEncoder(w).Encode(result)
			return
		}
		events := quest.QuestEvents(env.logsOf())
		if events == nil {
			events = []quest.QuestEvent{}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"events": events,
			"count":  len(events),
			"file":   quest.LimitedPath(env.logsOf()),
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
		// 为什么要多这一行：main.go 里是 `go quest.LoadItemNeeds(appDir())` —— 后台起协程建索引，
		// 启动后头几百毫秒里如果前端就来拉 /item-needs（刷新页面、手机端一开就拉），
		// quest.LoadItemNeedRows() 拿到的是 nil，接口回 `{"items":[],"count":0}`，
		// 页面表现成「所有物品都没有需求」—— 一个不报错、不自愈（要等下次刷新）的静默空列表。
		// LoadItemNeeds 按 sourceStamp 判重，已经建好就直接返回，重复调没有额外开销。
		quest.LoadItemNeeds(appDir())
		rows := quest.LoadItemNeedRows()
		rows = quest.ApplyHideoutLevels(rows, quest.LoadHideoutLevels())
		if r.URL.Query().Get("id") != "" {
			ids := make([]string, 0, len(rows))
			for _, row := range rows {
				ids = append(ids, row.ID)
			}
			json.NewEncoder(w).Encode(map[string]any{"ids": ids, "count": len(ids)})
			return
		}
		if rows == nil {
			rows = []quest.ItemNeedRow{}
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
		tp := quest.LoadTaskPoints()
		info := tp.Info()
		if taskID := r.URL.Query().Get("task"); taskID != "" {
			// ?task=<id> 只回这个任务的点，前端打开任务卡片时用。
			rows := tp.PointsOf(taskID, r.URL.Query().Get("map"))
			if rows == nil {
				rows = []*quest.TaskPoint{}
			}
			json.NewEncoder(w).Encode(map[string]any{"task": taskID, "name": tp.TaskPointName(taskID), "points": rows})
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
			name := quest.LoadTaskPoints().TaskPointName(taskID)
			if lib := quest.LoadQuestLibrary(appDir()); lib.NameOf(taskID) != "" {
				name = lib.NameOf(taskID)
			}
			json.NewEncoder(w).Encode(quest.TaskNeedsOf(taskID, name))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ids": quest.TaskNeedsWithItems()})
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
			if err := quest.SaveHideoutLevels(body.Levels); err != nil {
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			// 藏身处等级会改「藏身处还要什么」那一整块（手机面板的 bring/pick 都读它），
			// 写完必须立刻作废手机面板的 3 秒缓存，否则手机上还是按旧等级算的数字。
			// 走钩子喊一声，和别的写路径保持一致（不再直接依赖 phone 域）。
			env.NotifyStateMutated()
		}
		levels := quest.LoadHideoutLevels()
		json.NewEncoder(w).Encode(quest.HideoutLevelView{
			Stations:  quest.HideoutStations(),
			Levels:    levels,
			Filtering: quest.HideoutFilterOn(levels),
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
		quest.LoadTaskFIR()
		if itemID := r.URL.Query().Get("item"); itemID != "" {
			// 走 quest.FIRForItem（内部加锁读快照），别直接摸内部表 ——
			// 这张表会随源文件变化整体重建，裸读会和重建撞上。
			fir, tasks := quest.FIRForItem(itemID)
			json.NewEncoder(w).Encode(map[string]any{
				"item":  itemID,
				"fir":   fir,
				"tasks": tasks,
			})
			return
		}
		tasks, pairs, items := quest.FIRStats()
		json.NewEncoder(w).Encode(map[string]any{
			"tasks": tasks,
			"pairs": pairs,
			"items": items,
		})
	})

	mux.HandleFunc("/scan-tasks", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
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
		// 全扫正在跑时直接拒掉单张扫描：两边会同时起 OCR（ocr.Run 里还有一道闸门，
		// 但排队会把全扫的每一页都拖慢，慢到超时就被 forceKillTree 打掉 → 漏任务）。
		// 409 而不是排队等：全扫一跑就是十几页，等完用户早以为「点了没反应」。
		if quest.AllScan.IsRunning() {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{"error": "全扫正在进行，先等它跑完再点「抓一张」"})
			return
		}
		shot, ok := newestShotFile(env.folderOf())
		if !ok {
			json.NewEncoder(w).Encode(map[string]string{"error": "截图目录里还没有 PNG：先在游戏里按一下截图键"})
			return
		}
		start := time.Now()
		path := filepath.Join(env.folderOf(), shot.Name)
		names := quest.TaskNames(appDir())
		matches, unknown, lines, err := quest.ScanShot(path, names, 20*time.Second)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(quest.ScanReply{
			File:    shot.Name,
			Lines:   lines,
			Matches: matches,
			Unknown: unknown,
			Millis:  time.Since(start).Milliseconds(),
		})
	}))
	mux.HandleFunc("/scan-tasks-all", security.DesktopWriteOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(quest.AllScan.Snapshot())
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
		if !quest.AllScan.Start("准备：把鼠标放到任务列表上") {
			json.NewEncoder(w).Encode(map[string]string{"error": "上一次全扫还没结束"})
			return
		}
		go quest.RunAllTaskScan(env.folderOf(), appDir())
		json.NewEncoder(w).Encode(map[string]bool{"started": true})
	}))
}

// newestShotFile 返回目录里最新的 PNG 与是否找到（/scan-tasks 用它挑这一张）。
func newestShotFile(dir string) (mapstate.ShotFile, bool) {
	files, err := automation.ListShotFiles(dir)
	if err != nil || len(files) == 0 {
		return mapstate.ShotFile{}, false
	}
	return files[len(files)-1], true
}
