package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// routes_phone.go —— 手机「行动面板」的接口与页面。
//
// 页面走 /phone/（带斜杠）：这样页面里所有 fetch 都能写成相对路径 board / snap / find，
// 桌面端是 /phone/board，手机端是 /<token>/phone/board，同一份 HTML 两边都能用。
// 别忘了 /phone/ 是子树匹配，具体接口要各自注册，Go 1.22 的 mux 会优先挑更长的模式。

// phoneBoardCache 把一屏数据缓存 3 秒：手机每 3 秒轮询一次，而一屏要解析 tasks/items/guides
// 三份大 JSON，不缓存会让单核一直烧着。detectRaid 本来也是每 3 秒扫一次新日志，这个间隔对得上。
var phoneBoardCache struct {
	sync.Mutex
	key  string
	at   time.Time
	data phoneBoard
}

// phoneBoardCacheTTL 是缓存有效期。抽成常量是为了测试能改小，生产仍是 3 秒。
var phoneBoardCacheTTL = 3 * time.Second

// invalidatePhoneBoardCache 立刻作废缓存。
//
// 为什么要它：3 秒缓存本身只挡「同一屏连点刷新」，但**状态一变就必须立刻看到**。
// 交了任务、勾了已带上、抓了一张图之后，如果还要等最多 3 秒才反映，用户会以为没生效
// 再点一次 —— 那才是真正的「点了没反应」。所以凡是改动任务状态或战利品清单的地方，
// 写完立刻把 at 清零（key 留着无所谓，at 为零值就不会命中）。
func invalidatePhoneBoardCache() {
	phoneBoardCache.Lock()
	phoneBoardCache.at = time.Time{}
	phoneBoardCache.Unlock()
}

// phoneBoardCacheHit 判断能不能直接返回缓存。
//
// **`key == ""` 也要能命中**：phone.html 默认每 3 秒请求不带参数的 /phone/board，
// 那时 mapID 是空串。旧写法 `if key != "" && …` 让默认模式（也就是绝大多数时间）
// 永远穿透缓存，每 3 秒重解析三份大 JSON —— 缓存形同虚设。
// 现在只要求「有缓存过（at 非零）且 key 相同且未过期」。
func phoneBoardCacheHit(key string, now time.Time) bool {
	_, ok := phoneBoardCached(key, now)
	return ok
}

// phoneBoardCached 取缓存里那份（命中才 ok）。命中的判据只有一处，别在 handler 里再写一遍。
func phoneBoardCached(key string, now time.Time) (phoneBoard, bool) {
	phoneBoardCache.Lock()
	defer phoneBoardCache.Unlock()
	if phoneBoardCache.at.IsZero() ||
		phoneBoardCache.key != key ||
		now.Sub(phoneBoardCache.at) >= phoneBoardCacheTTL {
		return phoneBoard{}, false
	}
	return phoneBoardCache.data, true
}

// phoneBoardCachedBuild 在构建锁里建一份并写进缓存。
//
// 锁内**二次检查缓存**（double-checked locking）：在门口排队的那几个请求，
// 等别人建好之后直接吃现成结果，不会各自把整份 board 再建一遍。
// defer 解锁是必须的 —— 构建里要解析三份大 JSON，中途 panic 也得把锁放下，
// 否则一次 panic 就让手机面板永久卡死（Go 的 http 会 recover 单个请求，不会替你解锁）。
func phoneBoardCachedBuild(env *appEnv, key, mapID string) phoneBoard {
	phoneBoardBuildMu.Lock()
	defer phoneBoardBuildMu.Unlock()
	if data, ok := phoneBoardCached(key, time.Now()); ok {
		return data
	}
	data := buildPhoneBoard(env, mapID)
	phoneBoardCache.Lock()
	phoneBoardCache.key = key
	phoneBoardCache.at = time.Now()
	phoneBoardCache.data = data
	phoneBoardCache.Unlock()
	return data
}

// phoneBoardBuildMu 把「缓存没命中 → 整份构建」这一段串起来。
//
// 只靠 3 秒缓存挡不住并发击穿：手机连点两下刷新、电脑和手机同时拉、或者开了多个标签页，
// 都会在缓存写入前同时 miss，于是几份 buildPhoneBoard 并行跑（每份都要解析 tasks/items/guides
// 三份大 JSON）。拿到锁之后**再查一次缓存**（double-checked locking）：等在门口的那些
// 请求直接吃刚建好的结果。
//
// 锁顺序固定：先 phoneBoardBuildMu，再 phoneBoardCache，绝不反过来
// （invalidatePhoneBoardCache 只碰后者，所以随时可调、不会死锁）。
var phoneBoardBuildMu sync.Mutex

// phoneIconSVG 是 PWA manifest 里 icons 的图形（ZIP 里不另存二进制图标）。
// 深底 + 青色圆环 + 一个 T，纯矢量、任何 DPI 都清楚；两份只差 width/height 属性。
// 内容全部落在中心 80% 的内切圆里，purpose 写 maskable 也能过安卓的裁切安全区。
const phoneIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="{{N}}" height="{{N}}" viewBox="0 0 512 512">` +
	`<rect width="512" height="512" rx="112" fill="#0d1114"/>` +
	`<circle cx="256" cy="262" r="156" fill="none" stroke="#5cc9f5" stroke-width="26"/>` +
	`<path d="M150 176h212v52h-80v160h-52V228h-80z" fill="#9fe4ff"/></svg>`

// phoneIcon 把模板里的 {{N}} 换成一个尺寸。只认 "192" / "512"（调用点在 handler 里写死），
// 不接任意字符串，免得变成反射式的「参数进响应体」。
func phoneIcon(size string) string {
	return strings.ReplaceAll(phoneIconSVG, "{{N}}", size)
}

func registerPhoneRoutes(mux *http.ServeMux, env *appEnv) {
	mux.HandleFunc("/phone/", func(w http.ResponseWriter, r *http.Request) {
		// 清单文件必须和页面同源同目录：手机「添加到主屏幕」后按 standalone 打开，
		// 就没有地址栏那一条了。
		if r.URL.Path == "/phone/manifest.webmanifest" {
			page, err := assets.ReadFile("manifest.webmanifest")
			if err != nil {
				http.Error(w, "manifest 缺失", 500)
				return
			}
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(page)
			return
		}
		// PWA 图标：manifest 的相对 icons（./icon-192.svg / ./icon-512.svg）解析到这里。
		// 这两条必须 200，否则手机「添加到主屏幕」拿不到图标，manifest 形同没写。
		if r.URL.Path == "/phone/icon-192.svg" || r.URL.Path == "/phone/icon-512.svg" {
			size := "192"
			if strings.HasSuffix(r.URL.Path, "-512.svg") {
				size = "512"
			}
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.Write([]byte(phoneIcon(size)))
			return
		}
		if r.URL.Path != "/phone/" {
			http.NotFound(w, r)
			return
		}
		page, err := assets.ReadFile("phone.html")
		if err != nil {
			http.Error(w, "phone.html 缺失", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})

	mux.HandleFunc("/phone", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "phone/", http.StatusFound)
	})

	mux.HandleFunc("/phone/board", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		mapID := strings.TrimSpace(r.URL.Query().Get("map"))
		key := mapID
		if data, ok := phoneBoardCached(key, time.Now()); ok {
			json.NewEncoder(w).Encode(data)
			return
		}
		json.NewEncoder(w).Encode(phoneBoardCachedBuild(env, key, mapID))
	})

	// 「抓一张」：按一次游戏截图键 → OCR → 判留不留。整条链路在电脑上跑，手机只拿结果。
	mux.HandleFunc("/phone/snap", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		path, rows, err := phoneSnap(env.folder)
		if err != nil {
			json.NewEncoder(w).Encode(phoneSnapReply{OK: false, Error: err.Error(), At: time.Now().Unix()})
			return
		}
		var raidID string
		if active, err := detectRaid(env.logs); err == nil {
			raidID = active.Raid
		}
		reply := ingestPhoneRows(raidID, rows, parsePhoneTasks(), loadTaskState())
		reply.File = path[strings.LastIndexAny(path, `\/`)+1:]
		if reply.Total == 0 && reply.Rows > 0 {
			reply.Error = "这张图上没有物品名：背包格子只显示图标。抓图请在能看到名字的界面用（改装、交易、查看物品），平时直接点清单里的「＋1」。"
		}
		// 抓一张会往清单里加东西，下一屏必须是新的。
		invalidatePhoneBoardCache()
		json.NewEncoder(w).Encode(reply)
	})

	// 手动记账：已在清单里点 +1 / 删掉 / 清空 / 勾「已带上」。
	mux.HandleFunc("/phone/loot", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(loadPhoneLoot())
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
		var body struct {
			Action string `json:"action"`
			ID     string `json:"id"`
			Name   string `json:"name"`
			Count  int    `json:"count"`
			TaskID string `json:"taskId"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		// 全部写动作（add / del / clear / pack / unpack）都走 updatePhoneLoot：
		// 持同一把锁完成「读最新 → 改 → 写盘 → 更新缓存」。以前这里是
		// loadPhoneLoot() 拿一份快照、改完 savePhoneLoot()，手机连点两下 +1
		// 或者「抓一张」同时在跑时，后写的那次会把前一次的改动整份盖掉。
		data, err := updatePhoneLoot(func(data *phoneLootFile) error {
			if data.Packed == nil {
				data.Packed = map[string][]string{}
			}
			switch body.Action {
			case "add":
				if body.Name == "" {
					return phoneLootBadRequest("缺少 name")
				}
				n := body.Count
				if n <= 0 {
					n = 1
				}
				found := false
				for i := range data.Items {
					if data.Items[i].ID == body.ID && data.Items[i].Name == body.Name {
						data.Items[i].Count += n
						data.Items[i].At = time.Now().Unix()
						found = true
						break
					}
				}
				if !found {
					data.Items = append(data.Items, phoneLootSaved{ID: body.ID, Name: body.Name, Count: n, At: time.Now().Unix()})
				}
			case "del":
				out := data.Items[:0]
				removed := false
				for _, it := range data.Items {
					if !removed && it.ID == body.ID && it.Name == body.Name {
						removed = true
						continue
					}
					out = append(out, it)
				}
				data.Items = out
			case "clear":
				data.Items = []phoneLootSaved{}
				data.Baseline = false
			case "pack", "unpack":
				if body.TaskID == "" || body.Name == "" {
					return phoneLootBadRequest("缺少 taskId/name")
				}
				list := data.Packed[body.TaskID]
				next := make([]string, 0, len(list)+1)
				hit := false
				for _, n := range list {
					if n == body.Name {
						hit = true
						if body.Action == "unpack" {
							continue
						}
					}
					next = append(next, n)
				}
				if body.Action == "pack" && !hit {
					next = append(next, body.Name)
				}
				data.Packed[body.TaskID] = next
			default:
				return phoneLootBadRequest("未知 action")
			}
			return nil
		})
		if err != nil {
			var bad phoneLootBadRequest
			if errors.As(err, &bad) {
				http.Error(w, string(bad), 400)
				return
			}
			http.Error(w, "保存失败: "+err.Error(), 500)
			return
		}
		invalidatePhoneBoardCache()
		json.NewEncoder(w).Encode(data)
	})

	mux.HandleFunc("/phone/find", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		q := r.URL.Query().Get("q")
		rows := phoneFindItems(parsePhoneTasks(), loadTaskState(), q, 8)
		if rows == nil {
			rows = []phoneLootRow{}
		}
		json.NewEncoder(w).Encode(struct {
			Query string         `json:"q"`
			Rows  []phoneLootRow `json:"rows"`
		}{q, rows})
	})

	// 在手机上打开面板：靠无线调试（adb）把 URL 直接推到手机浏览器，
	// 顺便点亮屏幕、让屏幕别自动灭。电脑和手机都不用动手点。
	mux.HandleFunc("/phone/open", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		url := phonePanelURL
		if url == "" {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "没有可用的局域网地址（手机端地址还没算出来）"})
			return
		}
		out, err := phoneOpenOnDevice(url)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error(), "output": out, "url": url})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": url, "output": out})
	})
}
