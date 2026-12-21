package server

// config.go：路由装配层的注入点、图层开关、静态资源组合与 Handler 入口
// （T12 方案 A：原根目录 appenv.go / main.go 里的这块装配逻辑整体迁入）。
//
// 分层铁律（L4）：本包可以 import Go 标准库与全部已有 internal/* 子包，
// **绝不 import 根目录**。根目录需要的东西（embed.FS、exeFolder、版本文案、
// 打开外链的实现）一律由根包在 init() 里用 Set* 注入进来。

import (
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/winos"
)

// assetsStore 是磁盘 JSON 的字节/指纹缓存类型（= internal/assets.Store，
// 用别名而不是新类型：根目录 defaultAssetStore 是同一种东西）。
type assetsStore = assets.Store

// HeaderTimeout 是 HTTP 服务与手机网关的 ReadHeaderTimeout。
const HeaderTimeout = 5 * time.Second

// ===== 注入点（全部由根包 init 调用一次） =====

var (
	injectMu sync.RWMutex

	assetStore *assetsStore
	appDirFn   func() string
	webAssets  fs.ReadFileFS
	assetsFS   fs.FS
	voiceFSFn  func() fs.FS
	versionFn  func() (name, version, build, line string)

	// openExternal 是真正执行「交给系统默认浏览器」的那一步。
	// 单测里可以替换它，别真去拉起浏览器窗口（会把跑测试的桌面搅乱）。
	openExternal = winos.OpenExternalURL
)

// SetAssetStore 注入磁盘 JSON 的缓存（根目录的 defaultAssetStore）。
func SetAssetStore(s *assets.Store) {
	injectMu.Lock()
	assetStore = s
	injectMu.Unlock()
}

// SetAppDirProvider 注入「程序所在目录」的取法。传函数而不是字符串快照：
// 根目录单测靠直接改 exeFolder 把 layers.json / 运行态文件指到临时目录，
// 快照会在那一刹那失准（与其余子包的 provider 同一个理由）。
func SetAppDirProvider(fn func() string) {
	injectMu.Lock()
	appDirFn = fn
	injectMu.Unlock()
}

// SetWebAssets 注入页面资源（根包 web/ 那份 embed.FS）。
func SetWebAssets(f fs.ReadFileFS) {
	injectMu.Lock()
	webAssets = f
	injectMu.Unlock()
}

// SetAssetsFS 注入数据与底图（根包 assets 那份 embed.FS）：
// 根路径 FileServer 要服务 maps/*.svg、maps/*.png、maps.json、图标。
func SetAssetsFS(f fs.FS) {
	injectMu.Lock()
	assetsFS = f
	injectMu.Unlock()
}

// SetVoiceFSProvider 注入语音包目录（程序目录下的 voice/ 优先，内置 embed 兜底）。
func SetVoiceFSProvider(fn func() fs.FS) {
	injectMu.Lock()
	voiceFSFn = fn
	injectMu.Unlock()
}

// SetVersionInfoProvider 注入版本信息（/app-version 与日志用）。
func SetVersionInfoProvider(fn func() (name, version, build, line string)) {
	injectMu.Lock()
	versionFn = fn
	injectMu.Unlock()
}

// SetOpenExternal 注入「打开系统浏览器」的实现（默认 winos.OpenExternalURL）。
func SetOpenExternal(fn func(string) error) {
	injectMu.Lock()
	if fn == nil {
		openExternal = winos.OpenExternalURL
	} else {
		openExternal = fn
	}
	injectMu.Unlock()
}

// OpenExternal 执行一次「打开外链」（POST /open-external 用）。
func OpenExternal(raw string) error {
	injectMu.RLock()
	fn := openExternal
	injectMu.RUnlock()
	return fn(raw)
}

// currentAssetStore 取注入的缓存；没注入时回落一个空 Store（不会 panic，只是没有内置数据）。
func currentAssetStore() *assets.Store {
	injectMu.RLock()
	s := assetStore
	injectMu.RUnlock()
	if s != nil {
		return s
	}
	return assets.NewStore(nil, nil)
}

// currentWebAssets 取注入的页面资源。
func currentWebAssets() fs.ReadFileFS {
	injectMu.RLock()
	defer injectMu.RUnlock()
	return webAssets
}

// currentAssetsFS 取注入的数据/底图资源。
func currentAssetsFS() fs.FS {
	injectMu.RLock()
	defer injectMu.RUnlock()
	return assetsFS
}

// currentVoiceFS 取语音包目录；没注入时返回一个空 fs。
func currentVoiceFS() fs.FS {
	injectMu.RLock()
	fn := voiceFSFn
	injectMu.RUnlock()
	if fn != nil {
		if f := fn(); f != nil {
			return f
		}
	}
	return fs.FS(emptyFS{})
}

// currentVersion 取版本四元组；没注入时全部回空串（/app-version 的键名不变）。
func currentVersion() (name, version, build, line string) {
	injectMu.RLock()
	fn := versionFn
	injectMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return "", "", "", ""
}

// appDir 现算程序目录；provider 没注入或返回空串时回落可执行文件所在目录
// （与其余子包的 appDir 同一条回落链）。
func appDir() string {
	injectMu.RLock()
	fn := appDirFn
	injectMu.RUnlock()
	if fn != nil {
		if dir := fn(); dir != "" {
			return dir
		}
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return ""
}

// emptyFS 是「什么都没有」的只读 fs（语音包没注入时的兜底，Open 一律 ErrNotExist）。
type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

// ===== 图层开关（layers.json） =====

// LayerDefaults 是每一种图层的默认开关。存盘只遍历这张表，所以新图层必须在这里登记，
// 否则前端勾了也存不下来，刷新就丢。
var LayerDefaults = map[string]bool{
	"extracts": true, "doors": true, "quests": true, "loot": false, "caches": true, "dolls": false,
	"spawns": false, "switches": false, "transits": true, "weapons": false, "track": true,
	"yxpoi": false, "yxtask": true, "tasksteps": true, "yx_mark": true, "yx_key": true, "yx_doc": true, "yx_boss": true,
	"yx_side": true, "yx_misc": true,
	// 已完成任务的点位：默认不画（用户 m04995：做完的任务一直留在图上）。
	"showdonepoi": false,
}

// LayersFilePath 是 layers.json 的落点（程序目录，取不到就是相对路径）。
func LayersFilePath() string {
	if dir := appDir(); dir != "" {
		return filepath.Join(dir, "layers.json")
	}
	return "layers.json"
}

// LoadLayers 读图层开关：默认表打底，磁盘上有的键覆盖之（坏文件按全默认处理）。
func LoadLayers() map[string]bool {
	out := make(map[string]bool, len(LayerDefaults))
	for name, on := range LayerDefaults {
		out[name] = on
	}
	data, err := os.ReadFile(LayersFilePath())
	if err != nil || !json.Valid(data) {
		return out
	}
	var stored map[string]bool
	if json.Unmarshal(data, &stored) == nil {
		for name := range LayerDefaults {
			if on, ok := stored[name]; ok {
				out[name] = on
			}
		}
	}
	return out
}

// ===== 静态资源中间件 / 手机端可见性 =====

// NoCache：静态资源是 embed 进二进制的，URL 又永远不变（/app.js），浏览器会按自己的
// 启发式缓存把旧脚本留很久 —— 于是改了 app.js、重编译、重启，界面还在跑上一版逻辑。
// 本地服务、体积又小，直接 no-cache 让它每次回来问一句，代价可以忽略。
func NoCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// VisiblePath 在手机端隐藏本机路径（不把截图目录 / 日志目录漏给局域网）。
func VisiblePath(path string, mobile bool) string {
	if mobile {
		return ""
	}
	return path
}

// readWebAsset 读 web/ 下的单个页面文件：给不走根路径 FileServer 的那几条路由用
// （/phone/ 的 manifest、/phone/ 的页面、/mini 的小地图页）。
func readWebAsset(name string) ([]byte, error) {
	f := currentWebAssets()
	if f == nil {
		return nil, fs.ErrNotExist
	}
	return f.ReadFile("web/" + name)
}

// multiFS 把多个只读 fs 按顺序串成一份：Open 依次尝试，第一个成功的就是结果。
//
// 为什么需要它：根路径要同时命中 web/ 里的页面和 maps/、*.json 里的数据，而
// http.FileServer 只吃一个 fs.FS。没有它就得把 13 个页面文件继续摊在根目录的 embed 清单里。
type multiFS []fs.FS

func (m multiFS) Open(name string) (fs.File, error) {
	var lastErr error
	for _, sub := range m {
		if sub == nil {
			continue
		}
		file, err := sub.Open(name)
		if err == nil {
			return file, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, fs.ErrNotExist
	}
	return nil, lastErr
}

// ===== Handler：全部业务路由 + 静态资源 =====

// Handler 装配一份完整的路由表（桌面端与手机端各调一次，各自一份 AppEnv）。
func Handler(folder, logs string, logConfigErr error, mobile bool) http.Handler {
	mux := http.NewServeMux()
	env := &AppEnv{Folder: folder, Logs: logs, LogConfigErr: logConfigErr, Mobile: mobile,
		Assets: currentAssetStore(), OnStateMutated: NotifyStateMutated}
	// 23 个路由分三组注册：系统（退出/开浏览器/置顶/图层/更新/自动截图/清理）、
	// 地图（选图/选层/定位/路线转发/小地图）、任务（数据/进度/前置/扫描）。
	RegisterSystemRoutes(mux, env)
	RegisterMapRoutes(mux, env)
	RegisterTaskRoutes(mux, env)
	RegisterItemRoutes(mux, env)
	RegisterPhoneRoutes(mux, env)
	mux.Handle("/voice/", NoCache(http.StripPrefix("/voice/",
		http.FileServer(http.FS(currentVoiceFS())))))
	// 根路径同时服务两套内容：web/（页面，摊到 /app.js 这种）与 assets（maps/、*.json、图标）。
	// 顺序是先页面后数据；multiFS 逐个 Open，命中即返回。
	web := currentWebAssets()
	if web == nil {
		log.Fatalf("web 资源目录缺失: webAssets 未注入")
	}
	subWeb, err := fs.Sub(web, "web")
	if err != nil {
		log.Fatalf("web 资源目录缺失: %v", err)
	}
	mux.Handle("/", NoCache(http.FileServer(http.FS(multiFS{subWeb, currentAssetsFS()}))))
	return mux
}

// RegisterMiniStateRoute 把 /mini/state 挂到 mux 上。
//
// 单独抽出来是给 routes_contract_test.go 用的：这段本来匿名写在 main() 的 desktop mux 里，
// 测试拿不到那份装配，于是「/mini/state 必须 200、/mini-window/state 必须 404」这条契约
// 只能靠重启 exe 手工敲 curl 验。抽成函数后 main() 与测试跑的是同一份代码，
// 运行期行为一字未改（desktop 里只多了一个调用点）。
//
// 注意：**只有这一个状态端点**。/mini-window/state 是错的路径，它必须继续 404 ——
// AGENTS.md 与 build 排障都写死了「/mini/state 不是 /mini-window/state」。
func RegisterMiniStateRoute(mux *http.ServeMux) {
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	mux.HandleFunc("/mini/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(winos.LoadMiniWindowState())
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
			current := winos.MergeMiniWindowState(winos.LoadMiniWindowState(), body.Opacity, body.ClickThrough, body.X, body.Y)
			saved, err := winos.SaveMiniWindowState(current)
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
