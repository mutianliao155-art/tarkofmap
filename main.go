package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed maps/*.svg maps/*.png maps.json extracts.json index.html mini.html qr.js keys.json tasks.json taskgear.json story.json TarkovLocalMap.ico
var assets embed.FS

//go:embed doors.json loot.json caches.json spawns.json switches.json transits.json weapons.json mapinfo.json extracts.json
var layerAssets embed.FS

//go:embed keys.json
var keysEmbedded []byte

//go:embed tasks.json
var tasksEmbedded []byte

var keyData = keysEmbedded

// exeFolder 是程序所在目录；keys.json 每次请求都从那里重读，改完不用重启。
var exeFolder string

// loadKeys 优先用程序目录下的 keys.json，方便随时改；没有或格式不对就用内置的。
// 这几个 JSON 都是几百 KB 的大文件，页面每刷新一次都要重新读一遍：
// tasks.json 356KB、task-guides.json 883KB、loot.json 209KB……而且读完还要
// json.Valid 扫一遍全部字节。按「大小 + 修改时间」缓存住，文件被 update.go
// 重写了就自动重新读，改标注（手工编辑 tasks.json）同样能立刻生效。
type fileCacheEntry struct {
	data  []byte
	mtime time.Time
	size  int64
}

var fileCache struct {
	sync.RWMutex
	entries map[string]fileCacheEntry
}

// readCachedJSON 读一个 JSON 文件并缓存；文件不存在或不是合法 JSON 时返回 ok=false。
func readCachedJSON(path string) ([]byte, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	fileCache.RLock()
	hit, ok := fileCache.entries[path]
	fileCache.RUnlock()
	if ok && hit.size == fi.Size() && hit.mtime.Equal(fi.ModTime()) {
		return hit.data, true
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		return nil, false
	}
	fileCache.Lock()
	if fileCache.entries == nil {
		fileCache.entries = make(map[string]fileCacheEntry)
	}
	fileCache.entries[path] = fileCacheEntry{data: data, mtime: fi.ModTime(), size: fi.Size()}
	fileCache.Unlock()
	return data, true
}

func loadKeys(dir string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, "keys.json")); ok {
		return data
	}
	return keysEmbedded
}

// loadTasks 同样优先生效程序目录下的 tasks.json，方便补任务/改标注。
func loadTasks(dir string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, "tasks.json")); ok {
		return data
	}
	return tasksEmbedded
}

// 图层数据（钥匙门、资源点、散落物资）同样优先用程序目录下的文件，方便以后替换。
func loadLayerFile(dir, name string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, name)); ok {
		return data
	}
	if data, err := layerAssets.ReadFile(name); err == nil {
		return data
	}
	return []byte("{}")
}

// 图层开关存在 layers.json：电脑和手机共用，换设备不用重新勾。
var layerDefaults = map[string]bool{
	"extracts": true, "doors": true, "quests": true, "loot": false, "caches": true,
	"spawns": false, "switches": false, "transits": true, "weapons": false, "track": true,
}

// 上一局识别到的地图存在 last-map.json：还没进战局时先把那张图铺上，进局自动切换。
var lastMap struct {
	sync.RWMutex
	ID, Raid string
	loaded   bool
}

func lastMapPath() string {
	if exeFolder == "" {
		return "last-map.json"
	}
	return filepath.Join(exeFolder, "last-map.json")
}

func rememberedMap() (string, string) {
	lastMap.Lock()
	defer lastMap.Unlock()
	if !lastMap.loaded {
		lastMap.loaded = true
		if data, err := os.ReadFile(lastMapPath()); err == nil {
			var stored struct{ ID, Raid string }
			if json.Unmarshal(data, &stored) == nil {
				lastMap.ID, lastMap.Raid = stored.ID, stored.Raid
			}
		}
	}
	return lastMap.ID, lastMap.Raid
}

func rememberMap(id, raid string) {
	if id == "" {
		return
	}
	lastMap.Lock()
	lastMap.ID, lastMap.Raid = id, raid
	lastMap.Unlock()
	if data, err := json.Marshal(struct{ ID, Raid string }{id, raid}); err == nil {
		_ = os.WriteFile(lastMapPath(), data, 0o644)
	}
}

func layersFilePath() string {
	if exeFolder == "" {
		return "layers.json"
	}
	return filepath.Join(exeFolder, "layers.json")
}

func loadLayers() map[string]bool {
	out := make(map[string]bool, len(layerDefaults))
	for name, on := range layerDefaults {
		out[name] = on
	}
	data, err := os.ReadFile(layersFilePath())
	if err != nil || !json.Valid(data) {
		return out
	}
	var stored map[string]bool
	if json.Unmarshal(data, &stored) == nil {
		for name := range layerDefaults {
			if on, ok := stored[name]; ok {
				out[name] = on
			}
		}
	}
	return out
}

// 任务勾选保存在 tasks-selected.json：电脑和手机共用同一份，换设备不用重新勾。
var taskIDs = regexp.MustCompile(`^[0-9a-f]{24}$`)

func selectedTasksPath() string {
	if exeFolder == "" {
		return "tasks-selected.json"
	}
	return filepath.Join(exeFolder, "tasks-selected.json")
}

type taskState struct {
	IDs       []string `json:"ids"`
	Done      []string `json:"done"`
	Story     []string `json:"story,omitempty"`
	StoryDone []string `json:"storyDone,omitempty"`
}

func filterTaskIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if taskIDs.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// 剧情章节目录：id 是 story.json 里的小写短名，story = 进行中，storyDone = 已完成。
var storyIDs = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

func filterStoryIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if storyIDs.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// loadTaskState 读任务状态：ids = 进行中，done = 已完成。旧文件只有 ids 也能正常读。
func loadTaskState() taskState {
	state := taskState{IDs: []string{}, Done: []string{}}
	data, err := os.ReadFile(selectedTasksPath())
	if err != nil || !json.Valid(data) {
		return state
	}
	var stored map[string]json.RawMessage
	if json.Unmarshal(data, &stored) != nil {
		return state
	}
	for _, key := range []string{"ids", "IDs"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.IDs = append(state.IDs, raw...)
		}
	}
	for _, key := range []string{"done", "Done"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Done = append(state.Done, raw...)
		}
	}
	for _, key := range []string{"story", "Story"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Story = append(state.Story, raw...)
		}
	}
	for _, key := range []string{"storyDone", "StoryDone"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.StoryDone = append(state.StoryDone, raw...)
		}
	}
	state.IDs = filterTaskIDs(state.IDs)
	state.Done = filterTaskIDs(state.Done)
	state.Story = filterStoryIDs(state.Story)
	state.StoryDone = filterStoryIDs(state.StoryDone)
	return state
}

const defaultFolder = `C:\Users\XOS\Documents\Escape from Tarkov\Screenshots`
const number = `([+-]?\d+(?:\.\d+)?)`

var filename = regexp.MustCompile(`(?i)^\d{4}-\d{2}-\d{2}\[\d{2}-\d{2}\]_` + strings.Repeat(number+`,\s*`, 2) + number + "_" + strings.Repeat(number+`,\s*`, 3) + number + `_[^_]+?(?:\.png)?$`)

type Position struct {
	Name                 string
	X, Y, Z, U, V, Angle float64
}

func parse(name string, m Map) *Position {
	fields := filename.FindStringSubmatch(name)
	if fields == nil {
		return nil
	}
	var values [7]float64
	for i := range values {
		value, err := strconv.ParseFloat(fields[i+1], 64)
		if err != nil {
			return nil
		}
		values[i] = value
	}
	x, y, z, a, b, c, d := values[0], values[1], values[2], values[3], values[4], values[5], values[6]
	norm := math.Sqrt(a*a + b*b + c*c + d*d)
	if norm == 0 || math.IsInf(norm, 0) {
		return nil
	}
	a, b, c, d = a/norm, b/norm, c/norm, d/norm
	p := m.floor(y)
	fx, fz := 2*(a*c+b*d), 1-2*(a*a+b*b)
	dx, dy := (p.A*fx+p.B*fz)*p.Width, (p.D*fx+p.E*fz)*p.Height
	return &Position{name, x, y, z, p.A*x + p.B*z + p.C, p.D*x + p.E*z + p.F, math.Atan2(dx, -dy) * 180 / math.Pi}
}

func latest(folder string, m Map, since time.Time) (*Position, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var result *Position
	var newest time.Time
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(entry.Name()), ".png") {
			continue
		}
		position := parse(entry.Name(), m)
		if position == nil {
			continue
		}
		info, err := entry.Info()
		if err == nil && !info.ModTime().Before(since) && (result == nil || info.ModTime().After(newest) || (info.ModTime().Equal(newest) && entry.Name() > result.Name)) {
			result, newest = position, info.ModTime()
		}
	}
	return result, nil
}

var mapChoice struct {
	sync.RWMutex
	ID   string
	Raid string
}

// floorChoice 记住"手动切的楼层"：只对当时那张图那一局有效，换图或换局自动交还给按高度判断。
var floorChoice struct {
	sync.RWMutex
	Map, Raid, Image string
}

// activeState 只记录最近一次 /position 识别到的图和局，供切换楼层时绑定。
var activeState struct {
	sync.RWMutex
	Map, Raid string
}

func handler(folder, logs string, logConfigErr error, mobile bool) http.Handler {
	mux := http.NewServeMux()
	if !mobile {
		mux.HandleFunc("POST /quit", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Origin") != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			logEvent("quit via http")
			w.WriteHeader(204)
			go func() {
				time.Sleep(200 * time.Millisecond)
				os.Exit(0)
			}()
		})
	}
	if !mobile {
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
		logError := logConfigErr
		if logError == nil {
			active, logError = detectRaid(logs)
		}
		detected := active.ID
		if detected != "" {
			if lastID, lastRaid := rememberedMap(); lastID != active.ID || lastRaid != active.Raid {
				rememberMap(active.ID, active.Raid)
			}
		}
		mapChoice.Lock()
		manual := mapChoice.ID
		if manual != "" {
			// 手动选的图只对选时那一局有效：记下这局的 RaidId，换局就自动交还给日志识别。
			if mapChoice.Raid == "" && active.Raid != "" {
				mapChoice.Raid = active.Raid
			}
			if mapChoice.Raid != "" && active.Raid != "" && mapChoice.Raid != active.Raid {
				mapChoice.ID, mapChoice.Raid, manual = "", "", ""
			}
		}
		mapChoice.Unlock()
		if manual != "" {
			active = raid{ID: manual, Raid: active.Raid, Since: active.Since, Side: active.Side}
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
		if supported && logError == nil && !previous {
			position, err = latest(folder, m, active.Since)
			if position != nil {
				m.Projection = m.floor(position.Y)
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
		}{position, m, active.ID, message, visiblePath(folder, mobile), visiblePath(logs, mobile), logMessage, manual, m.Image, floorKey(m.Projection), manualFloor, m.Floors, active.Raid, previous, active.Side})
	})
	// /route 只做转发：主页面把算好的路线折线 POST 上来，小地图 GET 同一份画出来（手机也一样）。
	var routeStore struct {
		sync.Mutex
		data []byte
	}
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
			routeStore.Lock()
			routeStore.data = body
			routeStore.Unlock()
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		routeStore.Lock()
		data := routeStore.data
		routeStore.Unlock()
		if len(data) == 0 {
			data = []byte("null")
		}
		w.Write(data)
	})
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
	// 小地图（和手机）自己算不了路线：点「连线」时往这里打一下，
	// 主页面轮询到 want=true 就自己把路线开关打开，把折线 POST 到 /route。
	var routeWant struct {
		sync.Mutex
		at time.Time
	}
	mux.HandleFunc("/route-want", func(w http.ResponseWriter, r *http.Request) {
		routeWant.Lock()
		defer routeWant.Unlock()
		if r.Method == http.MethodPost {
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			// 小地图点「关闭」时会带 on=0 过来：把标记清掉，主页面就不再自动开路线了。
			// 以前只有「打开」这一条路，主页面自己读到 want 又开回去，用户关不掉。
			if r.URL.Query().Get("on") == "0" {
				routeWant.at = time.Time{}
				w.WriteHeader(204)
				return
			}
			routeWant.at = time.Now()
			w.WriteHeader(204)
			return
		}
		// 读的时候绝对不要续期：主页面每 2.5 秒查一次，一续期这个标记就永远不过期，
		// 用户关掉路线两秒后又会被打开。只按写入时间算 3 分钟窗口。
		want := !routeWant.at.IsZero() && time.Since(routeWant.at) < 3*time.Minute
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]bool{"want": want})
	})
	mux.HandleFunc("/mini", func(w http.ResponseWriter, r *http.Request) {
		page, err := assets.ReadFile("mini.html")
		if err != nil {
			http.Error(w, "mini map unavailable", 404)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	})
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
	for _, name := range []string{"doors.json", "loot.json", "caches.json", "spawns.json", "switches.json", "transits.json", "weapons.json", "mapinfo.json", "extracts.json", "task-guides.json", "quest-locale.json"} {
		name := name
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(loadLayerFile(exeFolder, name))
		})
	}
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
		if err := os.WriteFile(layersFilePath(), data, 0o644); err != nil {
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
	mux.HandleFunc("POST /update-data", func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		if updateStatusSnapshot().Running {
			http.Error(w, "Already running", 409)
			return
		}
		resetUpdateState()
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
				updateState.Updated = time.Now().Format("2006-01-02 15:04")
			}
			updateMu.Unlock()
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
			json.NewEncoder(w).Encode(shotCleanSnapshot(folder))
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
		json.NewEncoder(w).Encode(cleanShotNow(folder, true))
	})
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
		shot, ok := newestShotFile(folder)
		if !ok {
			json.NewEncoder(w).Encode(map[string]string{"error": "截图目录里还没有 PNG：先在游戏里按一下截图键"})
			return
		}
		start := time.Now()
		path := filepath.Join(folder, shot.Name)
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
		go runAllTaskScan(folder, exeFolder)
		json.NewEncoder(w).Encode(map[string]bool{"started": true})
	})
	mux.Handle("/", http.FileServer(http.FS(assets)))
	return mux
}

const headerTimeout = 5 * time.Second

func visiblePath(path string, mobile bool) string {
	if mobile {
		return ""
	}
	return path
}

func main() {
	// --mini：小地图独立置顶窗口（由主进程的 /mini-window/toggle 拉起，不参与单实例检查）。
	if len(os.Args) > 2 && os.Args[1] == "--mini" {
		runMiniWindow(os.Args[2])
		return
	}

	if !singleInstance() {
		// 已经有一份在跑：把它的窗口叫到前面来，不再弹「已经在运行」。
		if !activateRunningInstance() {
			// 窗口叫不出来（WebView2 崩过就不再恢复）：用浏览器打开上次的地址。
			if savedURL() != "" && probeURL(savedURL()) {
				openBookmark()
			} else {
				messageBox("塔科夫本地地图已经在运行，请使用已经打开的页面。", "塔科夫本地地图")
			}
		}
		return
	}

	logEvent("start args=%q", os.Args)
	startHeartbeat()
	defer logEvent("main returned")

	// 手机同步默认开启；桌面独享时传 --desktop。
	mobile := true
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--mobile":
			os.Args = append(os.Args[:1], os.Args[2:]...)
		case "--desktop", "--no-mobile":
			mobile = false
			os.Args = append(os.Args[:1], os.Args[2:]...)
		}
	}

	// --browser 这类开关不算截图目录：只把不以 - 开头的参数当路径。
	positional := make([]string, 0, len(os.Args))
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		positional = append(positional, arg)
	}
	folder := defaultFolder
	if exe, err := os.Executable(); err == nil {
		config := filepath.Join(filepath.Dir(exe), "screenshots-folder.txt")
		if data, err := os.ReadFile(config); err == nil {
			folder = strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
		} else if !os.IsNotExist(err) {
			fatal(err)
		}
	}
	if len(positional) > 0 {
		folder = positional[0]
	}
	if folder == "" {
		fatal("Screenshot folder is empty.")
	}
	listener, err := listenLocal()
	if err != nil {
		fatal(err)
	}
	url := "http://" + listener.Addr().String() + "/"
	fmt.Println(url)
	fmt.Println("Screenshots:", folder)
	fmt.Println("Close this window to stop Tarkov Local Map.")
	exe, _ := os.Executable()
	exeFolder = filepath.Dir(exe)
	writeURLFile(url)
	logEvent("listening %s", url)
	keyData = loadKeys(exeFolder)
	logs, logErr := logsFolder(filepath.Dir(exe))
	if len(positional) > 1 {
		logs, logErr = positional[1], nil
	}
	fmt.Println("Logs:", logs)
	startAutoShot(folder, logs)
	startShotCleaner(folder)
	// 截图目录里的任务界面会自动 OCR 并写回进度，不需要切窗口。
	startTaskSync(folder, exeFolder)
	app := handler(folder, logs, logErr, false)
	desktop := http.NewServeMux()
	desktop.Handle("/", app)
	// 小地图置顶窗口：窗口模式下页面点「小地图」时调这里，起/停独立的置顶小窗进程。
	desktop.HandleFunc("/mini-window/toggle", func(w http.ResponseWriter, r *http.Request) {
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
		open, err := toggleMiniWindow(url)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"open": open})
	})
	var phoneURLs, phoneHosts []string
	if mobile {
		port, token := phoneConfig(filepath.Dir(exe))
		name, _ := os.Hostname()
		listeners, listenErr := mobileListeners(port)
		if listenErr != nil {
			log.Print(listenErr)
			messageBox(fmt.Sprintf("手机端口 %s 打不开：%v\n可以修改程序目录下的 %s 换一个端口后重开。", port, listenErr, phonePortFile), "塔科夫本地地图")
		}
		hosts := []string{}
		if name != "" {
			hosts = append(hosts, name+":"+port)
		}
		for _, listener := range listeners {
			hosts = append(hosts, listener.Addr().String())
		}
		phoneURLs = mobileAccess(handler(folder, logs, logErr, true), listeners, "/"+token, hosts)
		if name != "" && len(phoneURLs) > 0 {
			phoneHosts = append(phoneHosts, "http://"+name+":"+port+"/"+token+"/")
		}
		for _, url := range phoneURLs {
			fmt.Println("Phone:", url)
		}
		if len(phoneURLs) == 0 {
			fmt.Println("No private IPv4 network interface found.")
		}
	}
	desktop.HandleFunc("/mobile-links", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Enabled  bool
			URLs     []string
			HostURLs []string
		}{mobile, phoneURLs, phoneHosts})
	})
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != listener.Addr().String() {
			http.Error(w, "Invalid host", http.StatusBadRequest)
			return
		}
		desktop.ServeHTTP(w, r)
	}), ReadHeaderTimeout: headerTimeout}

	// 后台起本地服务；界面用原生窗口显示，窗口关掉进程就结束。
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			fatal(err)
		}
	}()
	if windowMode() && runWindowUI(url) {
		logEvent("native window closed")
		return
	}
	logEvent("fallback to browser url=%s", url)
	// 回退：没有 WebView2 或传了 --browser 时按老办法用默认浏览器打开。
	if runtime.GOOS == "windows" {
		if err := hideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)).Start(); err != nil {
			fmt.Println(err)
		}
	}
	select {}
}
