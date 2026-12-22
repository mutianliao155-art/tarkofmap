package server

// 系统类路由：退出、开外部浏览器、窗口置顶、图层开关、数据更新、自动截图、截图清理。
// 从根目录 main.go 那个 640 行的 handler() 里搬出来的（T12 迁入本包），逻辑没改。

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/peek"
	"tarkovmap/internal/security"
	"tarkovmap/internal/updater"
	"tarkovmap/internal/winos"
)

func RegisterSystemRoutes(mux *http.ServeMux, env *AppEnv) {
	// 手机端不给退出：退出的是桌面上那个进程，手机上点掉会让用户莫名其妙。
	if !env.isMobile() {
		mux.HandleFunc("POST /quit", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			fsutil.LogEvent("quit via http")
			w.WriteHeader(204)
			go func() {
				time.Sleep(200 * time.Millisecond)
				// os.Exit 不会跑 main 里的 defer，显示器得在这里先还原。
				winos.GammaShutdown()
				// 同理，自动截图标记也得在这里刷一次盘，否则最后几秒的标记丢掉。
				automation.FlushShotMarks()
				// 小地图进程也得在这里收掉：它自己靠 3 秒 × 3 次的探活才反应，
				// 这段时间主进程已经没了、窗口还挂在那儿，就是用户看到的孤儿小窗。
				winos.KillMiniProcess()
				StopGymProcess()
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
	if !env.isMobile() {
		mux.HandleFunc("POST /open-external", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			target, ok := security.SafeExternalURL(r.URL.Query().Get("u"))
			if !ok {
				http.Error(w, "only http(s) urls are allowed", 400)
				return
			}
			fsutil.LogEvent("open external %s", target)
			if err := OpenExternal(target); err != nil {
				fsutil.LogEvent("open external failed: %v", err)
				http.Error(w, err.Error(), 500)
				return
			}
			w.WriteHeader(204)
		}))
	}
	// 打开截图目录：旧截图一天几十 GB，手动清的时候用它直接跳过去。
	if !env.isMobile() {
		mux.HandleFunc("POST /open-screenshots", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			dir := env.folderOf()
			st, err := os.Stat(dir)
			if err != nil || !st.IsDir() {
				fsutil.LogEvent("open screenshots failed: %v", err)
				http.Error(w, "screenshots folder not found", 404)
				return
			}
			fsutil.LogEvent("open screenshots %s", dir)
			if err := winos.HideWindow(exec.Command("explorer.exe", dir)).Start(); err != nil {
				fsutil.LogEvent("open screenshots failed: %v", err)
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
			if _, err := winos.MainTopmost(r.URL.Query().Get("on") == "1"); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
		}
		json.NewEncoder(w).Encode(map[string]bool{"on": winos.MainTopmostState()})
	})
	mux.HandleFunc("/layers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(LoadLayers())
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
		current := LoadLayers()
		for name := range LayerDefaults {
			if on, ok := body[name]; ok {
				current[name] = on
			}
		}
		data, _ := json.Marshal(current)
		if err := fsutil.WriteFileAtomic(LayersFilePath(), data); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("/update-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(updater.StatusSnapshot())
	})
	// 拉取任务/物品数据是长任务（要连 tarkov.dev 好几个接口），这里只负责启动，
	// 进度靠 /update-status 轮询。
	mux.HandleFunc("POST /update-data", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		// 检查 + 置位必须是一次原子操作：分两步做时，双击「更新数据」的两个请求
		// 会各自看到 Running=false，各起一个更新协程（详见 updater.TryStart 的注释）。
		if !updater.TryStart() {
			http.Error(w, "Already running", 409)
			return
		}
		folder := appDir()
		go func() {
			err := updater.Run(folder)
			// 收尾（Running/Done/Error/Step/Percent/Updated + 成功时的缓存作废）
			// 全部收口在 updater.Finish 里，路由不再直接摸 updateMu/updateState。
			updater.Finish(err)
		}()
		w.WriteHeader(202)
	}))
	mux.HandleFunc("/autoshot", security.DesktopWriteOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(automation.AutoShotSnapshot())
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
		var body automation.AutoShotConfig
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
		if err := automation.SaveAutoShotConfig(body); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		// 内存状态的更新（含 follow 状态机 Reset、刷新快捷键、叫醒后台循环）
		// 收口在 automation.ApplyAutoShotConfig 里，路由不再直接摸 shotState。
		automation.ApplyAutoShotConfig(body)
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /autoshot/test", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		ok, reason := automation.TryAutoShot()
		json.NewEncoder(w).Encode(automation.AutoShotTestResult{OK: ok, Reason: reason, Shots: automation.AutoShotShots()})
	}))
	// 与 /autoshot 同构：GET 读快照放行（手机/局域网都无害），POST 改配置是桌面写操作，非本机来源一律 403。
	// 漏掉这层时，局域网里的任何页面都能把 keep 改成 20 再顺手打 /shotclean/run 清用户截图。
	mux.HandleFunc("/shotclean", security.DesktopWriteOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(automation.ShotCleanSnapshot(env.folderOf()))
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
		var body automation.ShotCleanConfig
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
		if err := automation.SaveShotCleanConfig(body); err != nil {
			http.Error(w, "Cannot save", 500)
			return
		}
		// 配置变了就强制重数目录（shotClean 的内部锁只在子包里，路由不再直接摸）。
		automation.InvalidateShotCleanScan()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("POST /shotclean/run", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		json.NewEncoder(w).Encode(automation.CleanShotNow(env.folderOf(), true))
	}))
	mux.HandleFunc("POST /shotclean/purge-trash", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		json.NewEncoder(w).Encode(automation.PurgeStagedShotsNow(env.folderOf()))
	}))
	mux.HandleFunc("POST /peek", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		res := peek.AtCursor()
		if res.Err != "" {
			fsutil.LogEvent("peek via http failed: %s", res.Err)
		} else {
			fsutil.LogEvent("peek via http %s flea=%d avg24=%d base=%d %dms",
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
		name, version, build, line := currentVersion()
		json.NewEncoder(w).Encode(map[string]string{
			"name":    name,
			"version": version,
			"build":   build,
			"line":    line,
		})
	})
	// 清单 23：各核心数据文件当前实际生效的来源（disk/embed）、回退原因、版本号与校验值。
	// 只给本机桌面看，且响应里只有文件名与元数据，不含本机目录绝对路径。
	mux.HandleFunc("GET /data-sources", security.DesktopOnlyHandler(env.isMobile(), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]any{
			"assets": currentAssetStore().InspectCoreAssets(appDir()),
		})
	}))
	RegisterGammaRoutes(mux, env)
	RegisterGymRoutes(mux, env)
	RegisterDiagnoseRoute(mux, env)
}
