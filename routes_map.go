package main

// 地图相关的路由：手动选图/楼层、当前位置、路线转发、小地图页面。
// 全部从 main.go 那个 640 行的 handler() 里搬出来的，逻辑没改，
// 只是把闭包变量换成了 appEnv 上的字段。

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

func registerMapRoutes(mux *http.ServeMux, env *appEnv) {
	mux.HandleFunc("POST /manual-map", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		id := r.URL.Query().Get("id")
		if _, ok := maps[id]; id != "" && !ok {
			http.Error(w, "Unknown map", 400)
			return
		}
		mapChoice.Lock()
		mapChoice.ID = id
		mapChoice.Raid = ""
		mapChoice.Unlock()
		floorChoice.Lock()
		floorChoice.Map, floorChoice.Raid, floorChoice.Image = "", "", ""
		floorChoice.Unlock()
		// 手机面板的「本局」是跟着手动选图走的（buildPhoneBoard 里读 pickedMap）：
		// 不作废这 3 秒缓存的话，桌面上点了「海关」，手机上还得等最多 3 秒才换过去 ——
		// 用户会以为没生效，反复点。走钩子喊一声，不直接依赖 phone 域。
		env.notifyStateMutated()
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /manual-floor", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		image := r.URL.Query().Get("id")
		activeState.RLock()
		mapID, raidID := activeState.Map, activeState.Raid
		activeState.RUnlock()
		if image != "" {
			m, ok := maps[mapID]
			if !ok {
				http.Error(w, "No active map", 400)
				return
			}
			if _, ok := m.floorByKey(image); !ok {
				http.Error(w, "Unknown floor", 400)
				return
			}
		}
		floorChoice.Lock()
		floorChoice.Map, floorChoice.Raid, floorChoice.Image = mapID, raidID, image
		floorChoice.Unlock()
		w.WriteHeader(204)
	})

	mux.HandleFunc("/position", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var active raid
		var position *Position
		var err error
		logError := env.logConfigErr
		if logError == nil {
			active, logError = detectRaid(env.logs)
		}
		detected := active.ID
		if detected != "" {
			if lastID, lastRaid := rememberedMap(); lastID != active.ID || lastRaid != active.Raid {
				rememberMap(active.ID, active.Raid)
			}
		}
		// 手动选的图只对选时那一局有效：pickedMap 内部记下这局的 RaidId，换局自动交还给日志识别。
		// 「记 RaidId / 换局作废」这两步和手机面板共用 main.go 的 pickedMap，别再写第二份。
		manual := pickedMap(active.Raid)
		if manual != "" {
			// 只换图，别把战局阶段/会话模式/time 一起丢掉（那几项只由日志决定）。
			active.ID = manual
			logError = nil
		}
		previous := false
		if active.ID == "" && manual == "" {
			// 还没读到这一局的日志：先把上一局的图铺上，进局后自动切走。
			if lastID, _ := rememberedMap(); lastID != "" {
				if _, ok := maps[lastID]; ok {
					active.ID, previous = lastID, true
				}
			}
		}
		m, supported := maps[active.ID]
		var shotAt time.Time
		if supported && logError == nil && !previous {
			position, shotAt, err = latestWithTime(env.folder, m, active.Since)
			if position != nil {
				// 必须走三维判层，不能只看高度：储备站/街区同一 x/z 上叠着 6 层，
				// floor(y) 只按高度带命中，同一栋楼的一楼与二楼、以及负一层管道与地面
				// 分不开（v1.3.11 审查实测：储备站 14/95、街区 3/14 个标定点与 floorAt 不一致）。
				// floorAt 内部在没有 FloorSamples 时原样退回 floor(y)，所以无样本图零回归；
				// 与 main.go 的 parse() 用的是同一个函数，箭头投影与接口报的楼层不会再分叉。
				m.Projection = m.floorAt(position.Y, position.X, position.Z)
				updateLatestShot(position.Name)
			}
		}
		activeState.Lock()
		activeState.Map, activeState.Raid = active.ID, active.Raid
		activeState.Unlock()
		manualFloor := ""
		if supported {
			// 手动选的楼层按「地图」记忆：换图才交还给按高度判断。
			// 不跟着 RaidId 走 —— 日志里的 RaidId 偶尔会抖动，跟着它会让选择无故丢失。
			floorChoice.Lock()
			if floorChoice.Map != "" && floorChoice.Map != active.ID {
				floorChoice.Map, floorChoice.Raid, floorChoice.Image = "", "", ""
			} else if floorChoice.Image != "" && floorChoice.Map == active.ID {
				manualFloor = floorChoice.Image
			}
			floorChoice.Unlock()
			if manualFloor != "" {
				if floor, ok := m.floorByKey(manualFloor); ok {
					m.Projection = floor
				} else {
					manualFloor = ""
				}
			}
		}
		message, logMessage := "", ""
		if err != nil {
			message = "Screenshot folder unavailable"
		}
		if logError != nil {
			logMessage = "Game logs unavailable"
		}
		json.NewEncoder(w).Encode(struct {
			Position                                  *Position
			Map                                       Map
			ID, Error, Folder, Logs, LogError, Manual string
			Floor, FloorKey, ManualFloor              string
			Floors                                    []Projection
			Raid                                      string
			Previous                                  bool
			Side                                      string
			Phase, Session                            string
			RaidStarted, RaidEnded                    int64
			ShotAt                                    int64
		}{position, m, active.ID, message, visiblePath(env.folder, env.mobile), visiblePath(env.logs, env.mobile), logMessage, manual, m.Image, floorKey(m.Projection), manualFloor, m.Floors, active.Raid, previous, active.Side,
			active.Phase, active.Session, unixMilli(active.Started), unixMilli(active.Ended), unixMilli(shotAt)})
	})

	// /route 只做转发：主页面把算好的路线折线 POST 上来，小地图 GET 同一份画出来（手机也一样）。
	// store 挂在 env 上而不是包级：桌面端和手机端各自一份，互不覆盖。
	mux.HandleFunc("/route", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil || len(body) == 0 || !json.Valid(body) {
				http.Error(w, "Invalid body", 400)
				return
			}
			env.routeStore.Lock()
			env.routeStore.data = body
			env.routeStore.Unlock()
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		env.routeStore.Lock()
		data := env.routeStore.data
		env.routeStore.Unlock()
		if len(data) == 0 {
			data = []byte("null")
		}
		w.Write(data)
	})

	// 小地图（和手机）自己算不了路线：点「连线」时往这里打一下，
	// 主页面轮询到 want=true 就自己把路线开关打开，把折线 POST 到 /route。
	mux.HandleFunc("/route-want", func(w http.ResponseWriter, r *http.Request) {
		env.routeWant.Lock()
		defer env.routeWant.Unlock()
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			// 小地图点「关闭」时会带 on=0 过来：把标记清掉，主页面就不再自动开路线了。
			// 以前只有「打开」这一条路，主页面自己读到 want 又开回去，用户关不掉。
			if r.URL.Query().Get("on") == "0" {
				env.routeWant.at = time.Time{}
				w.WriteHeader(204)
				return
			}
			env.routeWant.at = time.Now()
			w.WriteHeader(204)
			return
		}
		// 读的时候绝对不要续期：主页面每 2.5 秒查一次，一续期这个标记就永远不过期，
		// 用户关掉路线两秒后又会被打开。只按写入时间算 3 分钟窗口。
		want := !env.routeWant.at.IsZero() && time.Since(env.routeWant.at) < 3*time.Minute
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]bool{"want": want})
	})

	mux.HandleFunc("/mini", func(w http.ResponseWriter, r *http.Request) {
		page, err := readWebAsset("mini.html")
		if err != nil {
			http.Error(w, "mini map unavailable", 404)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
}

// routeStore 与 routeWant 的锁和状态：每个 appEnv 一套。
type routeStoreState struct {
	sync.Mutex
	data []byte
}

type routeWantState struct {
	sync.Mutex
	at time.Time
}