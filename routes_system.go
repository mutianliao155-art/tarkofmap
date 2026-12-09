package main

// 系统类路由：退出、开外部浏览器、窗口置顶、图层开关、数据更新、自动截图、截图清理。
// 从 main.go 那个 640 行的 handler() 里搬出来的，逻辑没改。

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

func registerSystemRoutes(mux *http.ServeMux, env *appEnv) {
	// 手机端不给退出：退出的是桌面上那个进程，手机上点掉会让用户莫名其妙。
	if !env.mobile {
		mux.HandleFunc("POST /quit", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			logEvent("quit via http")
			w.WriteHeader(204)
			go func() {
				time.Sleep(200 * time.Millisecond)
				// os.Exit 不会跑 main 里的 defer，显示器得在这里先还原。
				gammaShutdown()
				// 小地图进程也得在这里收掉：它自己靠 3 秒 × 3 次的探活才反应，
				// 这段时间主进程已经没了、窗口还挂在那儿，就是用户看到的孤儿小窗。
				killMiniProcess()
				os.Exit(0)
			}()
		})
	}
	// 点任务卡里的「攻略」链接走这里：界面嵌在 WebView 里，<a target=_blank> 打不开系统浏览器。
	if !env.mobile {
		mux.HandleFunc("/open-external", func(w http.ResponseWriter, r *http.Request) {
			u := r.URL.Query().Get("u")
			if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
				http.Error(w, "only http(s) urls are allowed", 400)
				return
			}
			logEvent("open external %s", u)
			if err := openExternalURL(u); err != nil {
				logEvent("open external failed: %v", err)
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
		})
	}
	// 打开截图目录：旧截图一天几十 GB，手动清的时候用它直接跳过去。
	if !env.mobile {
		mux.HandleFunc("POST /open-screenshots", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			dir := env.folder
			st, err := os.Stat(dir)
			if err != nil || !st.IsDir() {
				logEvent("open screenshots failed: %v", err)
				http.Error(w, "screenshots folder not found", 404)
				return
			}
			logEvent("open screenshots %s", dir)
			if err := hideWindow(exec.Command("explorer.exe", dir)).Start(); err != nil {
				logEvent("open screenshots failed: %v", err)
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
		})
	}
	// 主窗口置顶：游戏是普通窗口，置顶之后地图一直压在游戏上面。
	// 独占全屏时任何窗口都盖不上去，要用无边框/窗口化。
	mux.HandleFunc("/topmost", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			if _, err := mainTopmost(r.URL.Query().Get("on") == "1"); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]bool{"on": mainTopmostState()})
	})
	mux.HandleFunc("/layers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(loadLayers())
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
		var body map[string]bool
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		current := loadLayers()
		for name := range layerDefaults {
			if on, ok := body[name]; ok {
				current[name] = on
			}
		}
		data, _ := json.Marshal(current)
		if err := writeFileAtomic(layersFilePath(), data); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("/update-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(updateStatusSnapshot())
	})
	// 拉取任务/物品数据是长任务（要连 tarkov.dev 好几个接口），这里只负责启动，
	// 进度靠 /update-status 轮询。
	mux.HandleFunc("POST /update-data", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		// 检查 + 置位必须是一次原子操作：分两步做时，双击「更新数据」的两个请求
		// 会各自看到 Running=false，各起一个更新协程（详见 tryStartDataUpdate 的注释）。
		if !tryStartDataUpdate() {
			http.Error(w, "Already running", 409)
			return
		}
		folder := exeFolder
		go func() {
			err := runDataUpdate(folder)
			updateMu.Lock()
			updateState.Running = false
			updateState.Done = err == nil
			if err != nil {
				updateState.Error = err.Error()
				updateState.Step = "更新失败"
			} else {
				updateState.Step = "更新完成"
				updateState.Percent = 100
				updateState.Updated = time.Now().Format("2006-01-02 15:04")
			}
			updateMu.Unlock()
			if err == nil {
				// 磁盘上的 items/tasks/guides 全换了一遍：所有进程内缓存都要立刻作废，
				// 别等下次重启 exe 才认新数据（按 sourceStamp 判重的那些自己会重建，
				// 这里清的是攻略图清单这类没有指纹的，外加手机面板的 3 秒缓存）。
				invalidateDataCaches()
			}
		}()
		w.WriteHeader(202)
	})
	mux.HandleFunc("/autoshot", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(autoShotSnapshot())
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
		var body autoShotConfig
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		if body.Seconds < 2 {
			body.Seconds = 2
		}
		if body.Seconds > 120 {
			body.Seconds = 120
		}
		if err := saveAutoShotConfig(body); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		shotState.Lock()
		shotState.Enabled, shotState.Seconds, shotState.Follow = body.Enabled, body.Seconds, body.Follow
		shotState.Skipped, shotState.Error = "", ""
		shotState.Unlock()
		follow.reset()
		refreshShotKey()
		// 关掉自动截图时后台循环是 2 秒一拍，这里捅一下让它立刻认新配置。
		pokeAutoShot()
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /autoshot/test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		ok, reason := tryAutoShot()
		json.NewEncoder(w).Encode(autoShotTestResult{ok, reason, func() int { shotState.Lock(); defer shotState.Unlock(); return shotState.Shots }()})
	})
	mux.HandleFunc("/shotclean", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(shotCleanSnapshot(env.folder))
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
		var body shotCleanConfig
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
		if err := decoder.Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		if body.Keep < 20 {
			body.Keep = 20
		}
		if body.Keep > 5000 {
			body.Keep = 5000
		}
		if err := saveShotCleanConfig(body); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		shotClean.Lock()
		shotClean.Scanned = time.Time{}
		shotClean.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /shotclean/run", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		json.NewEncoder(w).Encode(cleanShotNow(env.folder, true))
	})
	// 版本号：页面右上角、以及「数据」页里的排查信息都从这里取。
	// 不 embed 进 HTML，是因为同一个 exe 可能被换成不同版本，页面不该跟着缓存跑偏。
	mux.HandleFunc("/app-version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]string{
			"name":    appName,
			"version": appVersion,
			"build":   buildStamp,
			"line":    versionLine(),
		})
	})
	registerGammaRoutes(mux, env)
}