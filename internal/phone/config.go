package phone

// config.go —— internal/phone 的依赖注入入口（T10，L3 子包）。
//
// 依赖分层铁律：本包只许 import Go 标准库与 internal/{assets, fsutil, ocr, catalog,
// mapstate, automation, updater, quest}。所以「数据从哪来、程序目录是谁、令牌写不进
// 文件时弹哪个框、网关读头超时多少」这四件事只能由根包注入：
//
//   - SetAssetStore：根包传 defaultAssetStore（带两份 embed FS，兜底语义与迁移前逐字一致）。
//     本包拿它调 LoadTasks / LoadKeys / LoadLayerFile / SourceStamp。
//   - SetAppDirProvider：根包传 func() string { return exeFolder }。为什么是函数不是字符串
//     快照：根目录单测（useTempExeFolder / withPhoneLootDir）靠直接改 exeFolder 把数据与
//     运行态文件（phone-loot.json、task-guides.json）指到临时目录，传快照会在那一刹那失准
//     —— 与 fsutil.SetAppDirProvider / quest.SetAppDirProvider 是同一个理由。
//   - SetAlertFunc：mobile.go 里令牌落盘失败要弹一下原生消息框（只留 app.log 没人看得见）。
//     根包传 messageBox。未注入时静默跳过 —— 宁可少一次弹窗，也不在这里 import 根目录。
//   - SetHeaderTimeout：手机网关的 http.Server.ReadHeaderTimeout。根包的 headerTimeout 是 5s，
//     这里默认 10s（与迁移前 mobile.go 直接用根包变量的值无关，未被注入时仍能起服务）。
//
// 未注入数据加载器时退回「磁盘优先、没有 embed 兜底」的空 store：宁可读不到（判据退化成
// 「不知道」），也不在这里 import 根包造出循环依赖。测试因此也是显式注入（见 main_test.go）。

import (
	"strconv"
	"sync"
	"time"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/fsutil"
)

var (
	mu sync.RWMutex
	// assetStore 未注入时用一份没有 embed 兜底的 store：LoadLayerFile 回落 "{}"、
	// LoadTasks 回落 nil，不会 panic。
	assetStore    = assets.NewStore(nil, nil)
	appDirFn      func() string
	alertFn       func(text, title string)
	headerTimeout = 10 * time.Second
)

// SetAssetStore 注入数据加载器（根包的 defaultAssetStore）。
func SetAssetStore(s *assets.Store) {
	if s == nil {
		return // nil 会让 LoadTasks / SourceStamp 直接崩，按「没注入」处理
	}
	mu.Lock()
	assetStore = s
	mu.Unlock()
}

// SetAppDirProvider 注入「运行态目录」的来源（根包的 exeFolder）。
func SetAppDirProvider(fn func() string) {
	mu.Lock()
	appDirFn = fn
	mu.Unlock()
}

// SetAlertFunc 注入原生消息框（根包的 messageBox）。传 nil 等于取消注册。
func SetAlertFunc(fn func(text, title string)) {
	mu.Lock()
	alertFn = fn
	mu.Unlock()
}

// SetHeaderTimeout 注入手机网关的 ReadHeaderTimeout。非正值按「没注入」处理，保留默认。
func SetHeaderTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	mu.Lock()
	headerTimeout = d
	mu.Unlock()
}

// alert 弹一次消息框；没注入时什么都不做。
func alert(text, title string) {
	mu.RLock()
	fn := alertFn
	mu.RUnlock()
	if fn != nil {
		fn(text, title)
	}
}

// currentHeaderTimeout 取当前注入的读头超时（每次现读，注入前后都能用）。
func currentHeaderTimeout() time.Duration {
	mu.RLock()
	d := headerTimeout
	mu.RUnlock()
	return d
}

// currentStore 取当前注入的加载器（每次现读，注入前后都能用）。
func currentStore() *assets.Store {
	mu.RLock()
	s := assetStore
	mu.RUnlock()
	return s
}

// AppDir 现算运行态目录：没注入时返回空串。
//
// 空串的语义与迁移前 exeFolder == "" 完全一致 —— 加载器**跳过磁盘那一路**、
// phone-loot.json 退回相对文件名，绝不隐式读进程工作目录。
func AppDir() string {
	mu.RLock()
	fn := appDirFn
	mu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn()
}

// loadItems 读程序目录下的 items.json（磁盘优先、embed 兜底）并缓存。
// 迁移前是根目录 catalog_bridge.go 的 loadPhoneItems。
func loadItems() *catalog.ItemIndex {
	return catalog.LoadItems(currentStore(), AppDir())
}

// loadTasks 读 tasks.json（磁盘优先、embed 兜底），与根包 assets_bridge.go 同名同义。
func loadTasks(dir string) []byte { return currentStore().LoadTasks(dir) }

// loadKeys 读 keys.json（手机面板的「这张图的钥匙」用它）。
func loadKeys(dir string) []byte { return currentStore().LoadKeys(dir) }

// loadLayerFile 读图层数据（磁盘优先、embed 兜底）。
func loadLayerFile(dir, name string) []byte { return currentStore().LoadLayerFile(dir, name) }

// sourceStamp 算一份字节的指纹（长度 + sha256 前 16 字节），带缓存复用。
func sourceStamp(raw []byte) string { return currentStore().SourceStamp(raw) }

// logEvent 往 app.log 写一行。落点由根包注入（fsutil.SetAppDirProvider），
// 本包只管内容 —— 与迁移前根包的 logEvent 同一份实现，不是第二套写文件的代码。
func logEvent(format string, a ...any) { fsutil.LogEvent(format, a...) }

// itoa 是本包内部的十进制整数拼接。
//
// 迁移前 phone 域用的是根包的 itoa（automation_bridge.go 里的一行 strconv.Itoa）：
// 两者对非负整数的输出逐字节一致，负数在新旧两边都没有调用点。子包不反向依赖根目录，
// 所以这里直接走标准库。
func itoa(n int) string { return strconv.Itoa(n) }
