package main

// 系统类路由：退出、开外部浏览器、窗口置顶、图层开关、数据更新、自动截图、截图清理。
// 从 main.go 那个 640 行的 handler() 里搬出来的，逻辑没改。

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"time"
)

// openExternal 是真正执行「交给系统默认浏览器」的那一步。
// 单测里替换它，别真去拉起浏览器窗口（会把跑测试的桌面搅乱）。
var openExternal = openExternalURL

func registerSystemRoutes(mux *http.ServeMux, env *appEnv) {
	// 手机端不给退出：退出的是桌面上那个进程，手机上点掉会让用户莫名其妙。
	if !env.mobile {
		mux.HandleFunc("POST /quit", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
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
				// 同理，自动截图标记也得在这里刷一次盘，否则最后几秒的标记丢掉。
				flushShotMarks()
				// 小地图进程也得在这里收掉：它自己靠 3 秒 × 3 次的探活才反应，
				// 这段时间主进程已经没了、窗口还挂在那儿，就是用户看到的孤儿小窗。
				killMiniProcess()
				os.Exit(0)
			}()
		}))
	}
	// 点任务卡里的「攻略」链接走这里：界面嵌在 WebView 里，<a target=_blank> 打不开系统浏览器。
	//
	// 只收 POST（GET 会被 mux 直接 405）：GET 是浏览器地址栏、<img>、预取都能随手触发的，
	// 而这是个「让本机去执行一个动作」的端点，不该被松耦合的 GET 打开。
	// 参数仍走 query 的 u=（前端 fetch 是 POST + query，没改协议形状）。
	// 目标地址只放行 http/https，scheme 大小写无关 —— 旧写法 HasPrefix 会放行
	// "HTTP://" 的写法差别不说，也从来没校验过主机名。
	if !env.mobile {
		mux.HandleFunc("POST /open-external", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			target, ok := safeExternalURL(r.URL.Query().Get("u"))
			if !ok {
				http.Error(w, "only http(s) urls are allowed", 400)
				return
			}
			logEvent("open external %s", target)
			if err := openExternal(target); err != nil {
				logEvent("open external failed: %v", err)
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
		}))
	}
	// 打开截图目录：旧截图一天几十 GB，手动清的时候用它直接跳过去。
	if !env.mobile {
		mux.HandleFunc("POST /open-screenshots", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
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
		}))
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
	mux.HandleFunc("POST /update-data", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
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
	}))
	mux.HandleFunc("/autoshot", desktopWriteOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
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
	}))
	mux.HandleFunc("POST /autoshot/test", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		ok, reason := tryAutoShot()
		json.NewEncoder(w).Encode(autoShotTestResult{ok, reason, func() int { shotState.Lock(); defer shotState.Unlock(); return shotState.Shots }()})
	}))
	// 与 /autoshot 同构：GET 读快照放行（手机/局域网都无害），POST 改配置是桌面写操作，非本机来源一律 403。
	// 漏掉这层时，局域网里的任何页面都能把 keep 改成 20 再顺手打 /shotclean/run 清用户截图。
	mux.HandleFunc("/shotclean", desktopWriteOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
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
	}))
	mux.HandleFunc("POST /shotclean/run", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		json.NewEncoder(w).Encode(cleanShotNow(env.folder, true))
	}))
	mux.HandleFunc("POST /peek", desktopOnlyHandler(env, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		res := peekAtCursor()
		if res.Err != "" {
			logEvent("peek via http failed: %s", res.Err)
		} else {
			logEvent("peek via http %s flea=%d avg24=%d base=%d %dms",
				res.Item.Name, res.Flea, res.Avg24, res.Base, res.Ms)
		}
		// 失败也回 200 + error 字段：这是「取价」不是「写操作」，
		// 前端拿到的是可显示的一句话（「画面全黑：独占全屏下请改为无边框窗口化」），
		// 回 4xx/5xx 只会让前端把这句话吞成「请求失败」。
		json.NewEncoder(w).Encode(res)
	}))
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
