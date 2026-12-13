package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// exeFolder 是程序所在目录；keys.json 每次请求都从那里重读，改完不用重启。
var exeFolder string

// 文件缓存（readCachedJSON / loadKeys / loadTasks / loadLayerFile）与指纹计算
// （sourceStamp / rawSourceStamp）已收口到 assetstore.go 的 assetStore，这里只留
// 包级薄转发函数 —— 调用签名不变，未改动的文件零破坏。

// 图层开关存在 layers.json：电脑和手机共用，换设备不用重新勾。
var layerDefaults = map[string]bool{
	"extracts": true, "doors": true, "quests": true, "loot": false, "caches": true,
	"spawns": false, "switches": false, "transits": true, "weapons": false, "track": true,
	"yxpoi": false, "yxtask": true, "tasksteps": true, "yx_mark": true, "yx_key": true, "yx_doc": true, "yx_boss": true,
	"yx_side": true, "yx_misc": true,
	// 已完成任务的点位：默认不画（用户 m04995：做完的任务一直留在图上）。
	// 这个键必须在这里登记，否则 /layers 的 POST 只遍历 layerDefaults，
	// 前端勾了也存不下来，刷新就丢。
	"showdonepoi": false,
}

// 上一局识别到的地图（last-map.json）与手动选图 / 选层 / 当前局这 4 组状态
// 已迁进 internal/mapstate，见 mapstate_bridge.go 的薄转发。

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

	// 下面三样是 v1.1.69 起的「来源 / 代次」账本，老文件里没有，读到 nil 就当空。
	//   Sources：这个 id 是谁写进来的（manual / shot / log / prereq）
	//   Gens：这个 id 属于第几代（-1 = 说不清，清理旧代时不碰）
	//   At：写进来那一刻的日志时间，和 quest-gen.json 的 cutoff 直接字符串比大小
	Sources map[string]string `json:"sources,omitempty"`
	Gens    map[string]int    `json:"gens,omitempty"`
	At      map[string]string `json:"at,omitempty"`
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
//
// 三张账本表（sources / gens / at）在这里就初始化成空 map，**不留 nil**：
// 老文件里没有这几段，读出来是 nil map，任何一处 `state.Sources[id] = …` 的裸赋值
// 都会 panic（后台截图同步就在 goroutine 里，panic 直接带走整个进程）。
// 空 map 不会污染文件：字段都带 omitempty，空 map 序列化时整段省略，
// 所以「老文件读进来再写出去」的字节形状和以前一样。
func loadTaskState() taskState {
	state := taskState{
		IDs:     []string{},
		Done:    []string{},
		Sources: map[string]string{},
		Gens:    map[string]int{},
		At:      map[string]string{},
	}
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
	// 账本：老文件里没有这几段，读不到就留上面建好的空 map（表示「来源不明」）。
	if value, ok := stored["sources"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Sources = m
		}
	}
	if value, ok := stored["gens"]; ok {
		var m map[string]int
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Gens = m
		}
	}
	if value, ok := stored["at"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.At = m
		}
	}
	return state
}

const defaultFolder = `D:\TarkovScreenshots`

// 截图坐标解析（Position / parse / latest / scanLatestShot …）、手动选图与选层、
// 当前识别到的局这 4 组状态已迁进 internal/mapstate，见 mapstate_bridge.go 的薄转发。

func handler(folder, logs string, logConfigErr error, mobile bool) http.Handler {
	mux := http.NewServeMux()
	env := &appEnv{folder: folder, logs: logs, logConfigErr: logConfigErr, mobile: mobile,
		assets: defaultAssetStore, onStateMutated: notifyStateMutated}
	// 23 个路由分三组注册：系统（退出/开浏览器/置顶/图层/更新/自动截图/清理）、
	// 地图（选图/选层/定位/路线转发/小地图）、任务（数据/进度/前置/扫描）。
	// 原来这些全塞在这一个函数里，640 行，改一个接口要在里面翻半天。
	registerSystemRoutes(mux, env)
	registerMapRoutes(mux, env)
	registerTaskRoutes(mux, env)
	registerItemRoutes(mux, env)
	registerPhoneRoutes(mux, env)
	mux.Handle("/voice/", noCache(http.StripPrefix("/voice/",
		http.FileServer(http.FS(voiceFSFolder())))))
	// 根路径同时服务两套内容：web/（页面，摊到 /app.js 这种）与 assets（maps/、*.json、图标）。
	// 顺序是先页面后数据；multiFS 逐个 Open，命中即返回。
	subWeb, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("web 资源目录缺失: %v", err)
	}
	mux.Handle("/", noCache(http.FileServer(http.FS(multiFS{subWeb, assets}))))
	return mux
}

// registerMiniStateRoute 把 /mini/state 挂到 mux 上。
//
// 单独抽出来是给 routes_contract_test.go 用的：这段本来匿名写在 main() 的 desktop mux 里，
// 测试拿不到那份装配，于是「/mini/state 必须 200、/mini-window/state 必须 404」这条契约
// 只能靠重启 exe 手工敲 curl 验。抽成函数后 main() 与测试跑的是同一份代码，
// 运行期行为一字未改（desktop 里只多了一个调用点）。
//
// 注意：**只有这一个状态端点**。/mini-window/state 是错的路径，它必须继续 404 ——
// AGENTS.md 与 build 排障都写死了「/mini/state 不是 /mini-window/state」。
func registerMiniStateRoute(mux *http.ServeMux) {
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	mux.HandleFunc("/mini/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(loadMiniWindowState())
		case http.MethodPost:
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			// 用指针区分"没给这个字段"和"给了 0"：否则只改穿透会把透明度拉到底。
			// x/y 是小地图窗口拖完自己报上来的位置，缺省表示这次不涉及位置。
			var body struct {
				Opacity      *float64 `json:"opacity"`
				ClickThrough *bool    `json:"clickThrough"`
				X            *int     `json:"x"`
				Y            *int     `json:"y"`
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
			if err := decoder.Decode(&body); err != nil {
				http.Error(w, "Invalid body", 400)
				return
			}
			current := mergeMiniWindowState(loadMiniWindowState(), body.Opacity, body.ClickThrough, body.X, body.Y)
			saved, err := saveMiniWindowState(current)
			if err != nil {
				http.Error(w, "Cannot save", 500)
				return
			}
			json.NewEncoder(w).Encode(saved)
		default:
			http.Error(w, "Method not allowed", 405)
		}
	})
}

// noCache：静态资源是 embed 进二进制的，URL 又永远不变（/app.js），浏览器会按自己的
// 启发式缓存把旧脚本留很久 —— 于是改了 app.js、重编译、重启，界面还在跑上一版逻辑
// （本机实测：v1.0.4 里查看点位的过滤规则改了，页面里还是旧的）。
// 本地服务、体积又小，直接 no-cache 让它每次回来问一句，代价可以忽略。
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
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

	// 单实例一拿到就建激活事件，别等窗口起来：从 CreateMutex 成功到
	// runWindowUI 里 startActivationListener 之间有一整段（读配置、起 HTTP、
	// WebView2 初始化，几百毫秒到几秒）。这期间用户再双击一次，第二个实例
	// OpenEventW 拿不到句柄 → 走"已经在运行"的弹窗分支，第一次双击就白费了。
	// ensureActivationEvent 幂等，startActivationListener 里再调不会重复建。
	ensureActivationEvent()

	logEvent("start args=%q", os.Args)
	logEvent("version %s", versionLine())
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
	// os.Executable() 只调一次：以前这里调一次、下面 exeFolder 又调一次，而且两次都
	// `err == nil` / `err = _` 地把错误吞掉。拿不到自身路径时 exeFolder 会退化成 "."
	// （进程当前工作目录），于是所有「磁盘优先、embed 兜底」的覆盖层 JSON 全都落空、
	// 更新写进别的地方 —— 而且全程没有一行报错。这属于「静默退化」，直接拒绝启动。
	exePath, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	config := filepath.Join(filepath.Dir(exePath), "screenshots-folder.txt")
	if data, err := os.ReadFile(config); err == nil {
		folder = strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
	} else if !os.IsNotExist(err) {
		fatal(err)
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
	// windowsgui 子系统没有控制台，写 stdout 等于丢进黑洞；启动信息一律进 app.log。
	logEvent("ready url=%s", url)
	logEvent("screenshots %s", folder)
	exeFolder = filepath.Dir(exePath)
	writeURLFile(url)
	logEvent("listening %s", url)
	logs, logErr := logsFolder(filepath.Dir(exePath))
	if len(positional) > 1 {
		logs, logErr = positional[1], nil
	}
	logEvent("logs %s", logs)
	startAutoShot(folder, logs)
	// 任务日志同步：把上一局/本局已经交完的任务先读一遍缓存起来，
	// 网页第一次轮询只处理「之后新发生的」，不会把旧事件重新报一遍。
	go questStartupScan(logs)
	// 物品需求索引启动时就建好（5000 物品 × 3 个名字，约 200~400ms），省得第一次开物价面板干等。
	go loadItemNeeds(exeFolder)
	startShotCleaner(folder)
	// 截图目录里的任务界面会自动 OCR 并写回进度，不需要切窗口。
	startTaskSync(folder, exeFolder)
	// 显示器伽马：先把上次异常退出没还原的还原掉，再挂热键（Ctrl+Alt+0~7）。
	// defer 放在这里，窗口关掉、回退浏览器这两条正常退出路径都会执行还原。
	recoverGammaOnStart()
	defer gammaShutdown()
	// 退出前把内存里的自动截图标记落盘：markAutoShot 只在距上次落盘 10 秒以上才写，
	// 最后几次按键 otherwise 会随进程一起消失，那些截图以后被当成手动图、永远清不掉。
	defer flushShotMarks()
	// 全局快捷键（含伽马那几条）统一由 hotkeys.go 轮询；小地图开关这个动作要连主进程。
	hotkeyBase = url
	startGammaHotkeys()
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
	// 小地图「还原位置」：拖丢了、移到副屏找不回来时，一键摆回主屏右上角。
	desktop.HandleFunc("/mini-window/reset-position", func(w http.ResponseWriter, r *http.Request) {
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
		x, y, ok := resetMiniPosition()
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图标题条拖动：页面算出这次移动了多少（窗口像素），这里转给窗口执行。
	desktop.HandleFunc("/mini-window/nudge", func(w http.ResponseWriter, r *http.Request) {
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
		var body struct {
			DX int `json:"dx"`
			DY int `json:"dy"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		if body.DX < -4000 || body.DX > 4000 || body.DY < -4000 || body.DY > 4000 {
			http.Error(w, "Out of range", 400)
			return
		}
		x, y, ok := nudgeMiniWindow(body.DX, body.DY)
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	registerMiniStateRoute(desktop)
	// 小地图的透明由 WebView2 DirectComposition 视觉托管逐像素完成（Composition:true +
	// PutDefaultBackgroundColor(A=0) + WEBVIEW2_DEFAULT_BACKGROUND_COLOR=0x00000000，见 mini_window.go）：
	// 底板/建筑填充随 --panel-alpha / --fill-alpha 真透明，墙/路 stroke、房间号/地名 text、
	// 任务圈、红箭头与标题栏/底栏 100% 不透明；进程内不再截屏抓背景，窗口也不再对屏幕捕获隐身，
	// 所以这两个端点只剩兼容旧页面的作用 —— 不再截屏、不再 BitBlt。
	//
	// /mini/backdrop 保留是因为旧页面开窗时会先问一句"能不能抓背景"；
	// 现在一律回 excluded:false + mode:dwm-alpha，旧页面看到 false 会退回实心底盘（正是我们要的）。
	desktop.HandleFunc("/mini/backdrop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]interface{}{"excluded": false, "mode": "dwm-alpha"})
	})
	// /mini/backdrop.jpg 彻底停用：不再 BitBlt 抓"窗口背后的游戏"（那条"变色龙"假透明）。
	// 回 204 而不是 404 —— 旧缓存页面还在轮询它，204 是"没有内容"的合法答复，不会报错。
	desktop.HandleFunc("/mini/backdrop.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	var phoneURLs, phoneHosts []string
	if mobile {
		port, token := phoneConfig(filepath.Dir(exePath))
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
			// app.log 里不留明文令牌：打码只作用于这一行，phoneURLs 本身照旧是完整地址。
			logEvent("phone %s", redactTokens(url))
		}
		// phonePanelURL 已经由 mobileAccess 在**启动监听之前**写好（见 mobile.go 的注释：
		// 先 go server.Serve 再赋值，会和 /phone/open 的读点构成 data race），这里只读不写。
		if len(phoneURLs) > 0 {
			logEvent("phone panel %s", redactTokens(phonePanelURL))
		}
		if len(phoneURLs) == 0 {
			logEvent("phone: no private IPv4 network interface found")
			messageBox("手机端没找到可用的局域网地址：这台机器现在没有私有 IPv4（WiFi/网线都断了？）。\n地图本身不受影响。", "塔科夫本地地图")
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
	}), ReadHeaderTimeout: headerTimeout,
		// 只连不发的连接不能一直占着：页面每 3 秒轮询一次、小地图每 700ms 一次，
		// 断网或休眠后这些连接会僵在那儿，没有 IdleTimeout 就永远不回收。
		IdleTimeout: 120 * time.Second,
	}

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
			logEvent("open default browser failed: %v", err)
		}
	}
	select {}
}
