package server

// 地图相关的路由：手动选图/楼层、当前位置、路线转发、小地图页面。
// 全部从根目录 main.go 那个 640 行的 handler() 里搬出来（T12 迁入本包），逻辑没改，
// 只是把闭包变量换成了 AppEnv 上的字段、把桥接调用换成子包导出符号。

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/mapstate"
)

func RegisterMapRoutes(mux *http.ServeMux, env *AppEnv) {
	mux.HandleFunc("POST /manual-map", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		id := r.URL.Query().Get("id")
		if _, ok := mapstate.Maps()[id]; id != "" && !ok {
			http.Error(w, "Unknown map", 400)
			return
		}
		// 手动选图 / 清手动楼层 / 记当前局：全部走 mapstate.DefaultManager 的并发安全方法，
		// 根目录与本包都不再持有任何需要调用方自己拿锁的匿名全局状态。
		mapstate.DefaultManager.SetManualMap(id)
		mapstate.DefaultManager.ClearManualFloor()
		// 手机面板的「本局」是跟着手动选图走的（BuildBoard 里读 PickedMap）：
		// 不作废这 3 秒缓存的话，桌面上点了「海关」，手机上还得等最多 3 秒才换过去 ——
		// 用户会以为没生效，反复点。走钩子喊一声，不直接依赖 phone 域。
		env.NotifyStateMutated()
		w.WriteHeader(204)
	})

	mux.HandleFunc("POST /manual-floor", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		image := r.URL.Query().Get("id")
		mapID, raidID := mapstate.DefaultManager.Active()
		if image != "" {
			m, ok := mapstate.Maps()[mapID]
			if !ok {
				http.Error(w, "No active map", 400)
				return
			}
			if _, ok := m.FloorByKey(image); !ok {
				http.Error(w, "Unknown floor", 400)
				return
			}
		}
		mapstate.DefaultManager.SetManualFloor(mapID, raidID, image)
		w.WriteHeader(204)
	})

	mux.HandleFunc("/position", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		var active mapstate.Raid
		var position *mapstate.Position
		var err error
		logError := env.logConfigErrOf()
		if logError == nil {
			active, logError = mapstate.DetectRaid(env.logsOf())
		}
		detected := active.ID
		if detected != "" {
			if lastID, lastRaid := mapstate.DefaultManager.RememberedMap(); lastID != active.ID || lastRaid != active.Raid {
				mapstate.DefaultManager.RememberMap(active.ID, active.Raid)
			}
		}
		// 手动选的图只对选时那一局有效：PickedMap 内部记下这局的 RaidId，换局自动交还给日志识别。
		// 「记 RaidId / 换局作废」这两步和手机面板共用 mapstate.DefaultManager.PickedMap，别再写第二份。
		manual := mapstate.DefaultManager.PickedMap(active.Raid)
		if manual != "" {
			// 只换图，别把战局阶段/会话模式/time 一起丢掉（那几项只由日志决定）。
			active.ID = manual
			logError = nil
		}
		previous := false
		if active.ID == "" && manual == "" {
			// 还没读到这一局的日志：先把上一局的图铺上，进局后自动切走。
			if lastID, _ := mapstate.DefaultManager.RememberedMap(); lastID != "" {
				if _, ok := mapstate.Maps()[lastID]; ok {
					active.ID, previous = lastID, true
				}
			}
		}
		m, supported := mapstate.Maps()[active.ID]
		var shotAt time.Time
		var shotDiag mapstate.ShotDiagnostic
		now := time.Now()
		if supported && logError == nil && !previous {
			position, shotAt, err = mapstate.LatestWithTime(env.folderOf(), m, active.Since)
			if position != nil {
				// 必须走三维判层，不能只看高度：储备站/街区同一 x/z 上叠着 6 层，
				// Floor(y) 只按高度带命中，同一栋楼的一楼与二楼、以及负一层管道与地面
				// 分不开（v1.3.11 审查实测：储备站 14/95、街区 3/14 个标定点与 FloorAt 不一致）。
				// FloorAt 内部在没有 FloorSamples 时原样退回 Floor(y)，所以无样本图零回归；
				// 与 mapstate.ParsePosition 用的是同一个方法，箭头投影与接口报的楼层不会再分叉。
				//
				// 再经楼层稳定器（清单 07）过一遍滞回容差与切层防抖：楼梯/坡道边界处
				// 一两厘米的高度抖动不会再让自动楼层来回跳。手动锁层在下面最后覆盖。
				m.Projection = mapstate.DefaultManager.StabilizeFloor(active.ID, active.Raid, m, *position, now)
				automation.UpdateLatestShot(position.Name)
			}
			// 定位失败或投影越界（地图不匹配）时给出细分原因与恢复建议（清单 08）。
			if position == nil || position.U < 0 || position.U > 1 || position.V < 0 || position.V > 1 {
				shotDiag = mapstate.InspectShotStatus(env.folderOf(), m, active.Since)
			}
		}
		mapstate.DefaultManager.SetActive(active.ID, active.Raid)
		manualFloor := ""
		if supported {
			// 手动选的楼层按「地图」记忆：换图才交还给按高度判断。
			// 不跟着 RaidId 走 —— 日志里的 RaidId 偶尔会抖动，跟着它会让选择无故丢失。
			manualFloor = mapstate.DefaultManager.ResolveManualFloor(active.ID)
			if manualFloor != "" {
				if floor, ok := m.FloorByKey(manualFloor); ok {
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
			Position                                  *mapstate.Position
			Map                                       mapstate.Map
			ID, Error, Folder, Logs, LogError, Manual string
			Floor, FloorKey, ManualFloor              string
			Floors                                    []mapstate.Projection
			Raid                                      string
			Previous                                  bool
			Side                                      string
			Phase, Session                            string
			RaidStarted, RaidEnded                    int64
			ShotAt                                    int64
			ShotIssue                                 string `json:"ShotIssue,omitempty"`
			ShotCode                                  string `json:"ShotCode,omitempty"`
			ShotHint                                  string `json:"ShotHint,omitempty"`
		}{position, m, active.ID, message, VisiblePath(env.folderOf(), env.isMobile()), VisiblePath(env.logsOf(), env.isMobile()), logMessage, manual, m.Image, mapstate.FloorKey(m.Projection), manualFloor, m.Floors, active.Raid, previous, active.Side,
			active.Phase, active.Session, mapstate.UnixMilli(active.Started), mapstate.UnixMilli(active.Ended), mapstate.UnixMilli(shotAt),
			shotDiag.Message, shotDiag.Code, shotDiag.Hint})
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

// routeStore 与 routeWant 的锁和状态：每个 AppEnv 一套。
type routeStoreState struct {
	sync.Mutex
	data []byte
}

type routeWantState struct {
	sync.Mutex
	at time.Time
}
