package main

// 任务类路由：任务/物品数据、任务进度读写（含前置链补完成）、截图扫描。
// 从 main.go 那个 640 行的 handler() 里搬出来的，逻辑没改。

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func registerTaskRoutes(mux *http.ServeMux, env *appEnv) {
	mux.HandleFunc("/keys.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(loadKeys(exeFolder))
	})
	mux.HandleFunc("/tasks.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(loadTasks(exeFolder))
	})
	for _, name := range []string{"doors.json", "loot.json", "caches.json", "spawns.json", "switches.json", "transits.json", "weapons.json", "mapinfo.json", "extracts.json", "task-guides.json", "quest-locale.json", "yx-markers.json", "yx-taskpoints.json", "items.json", "yx-tree.json", "yx-tasks.json", "task-steps.json"} {
		name := name
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(loadLayerFile(exeFolder, name))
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
		state := loadTaskState()
		if body.IDs != nil || body.Done != nil {
			state.IDs = filterTaskIDs(body.IDs)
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
		prev := loadTaskState()
		prevDone := map[string]bool{}
		for _, id := range prev.Done {
			prevDone[id] = true
		}
		prevActive := map[string]bool{}
		for _, id := range prev.IDs {
			prevActive[id] = true
		}
		graph := loadQuestGraph(exeFolder)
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
		added, _ := closePrereqs(graph, seeds, doneSet, activeSet)
		if added == nil {
			added = []string{}
		}
		state.Done = keysOf(doneSet)
		state.IDs = keysOf(activeSet)
		data, _ := json.Marshal(state)
		if err := os.WriteFile(selectedTasksPath(), data, 0o644); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		names := make([]string, 0, len(added))
		for _, id := range added {
			if n := graph.name[id]; n != "" {
				names = append(names, n)
			} else {
				names = append(names, id)
			}
		}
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
		state := loadTaskState()
		done := map[string]bool{}
		for _, id := range state.Done {
			done[id] = true
		}
		active := map[string]bool{}
		for _, id := range state.IDs {
			active[id] = true
		}
		added, cleared := closePrereqs(graph, nil, done, active)
		if added == nil {
			added = []string{}
		}
		if cleared == nil {
			cleared = []string{}
		}
		names := make([]string, 0, len(added))
		for _, id := range added {
			if n := graph.name[id]; n != "" {
				names = append(names, n)
			} else {
				names = append(names, id)
			}
		}
		result := map[string]any{"added": added, "names": names, "cleared": cleared}
		if len(added) == 0 && len(cleared) == 0 {
			result["unchanged"] = true
			json.NewEncoder(w).Encode(result)
			return
		}
		state.Done = keysOf(done)
		state.IDs = keysOf(active)
		if err := saveTaskState(state); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		logEvent("close prereqs: added=%d cleared=%d", len(added), len(cleared))
		if len(added) > 0 {
			logEvent("close prereqs: %s", graph.describe(added, 12))
		}
		json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("/scan-tasks", func(w http.ResponseWriter, r *http.Request) {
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
	})
	mux.HandleFunc("/scan-tasks-all", func(w http.ResponseWriter, r *http.Request) {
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
	})
}