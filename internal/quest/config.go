package quest

// config.go —— internal/quest 的依赖注入入口（L2 子包）。
//
// 依赖分层铁律：本包只许 import Go 标准库、tarkovmap/internal/assets 与
// tarkovmap/internal/fsutil。所以「数据从哪来、程序目录是谁」这两件事只能由根包注入：
//
//   - SetAssetStore：根包传 defaultAssetStore（带两份 embed FS，兜底语义与迁移前逐字一致）。
//     本包拿它调 LoadTasks / LoadLayerFile / SourceStamp。
//   - SetAppDirProvider：根包传 func() string { return exeFolder }。为什么是函数不是字符串
//     快照：根目录单测（useTempExeFolder / withTaskState）靠直接改 exeFolder 把数据指到
//     临时目录，传快照会在那一刹那失准 —— 与 fsutil.SetAppDirProvider 是同一个理由。
//
// 未注入时退回「磁盘优先、没有 embed 兜底」的空 store：宁可读不到（判据退化成「不知道」），
// 也不在这里 import 根包造出循环依赖。测试因此也是显式注入（见 main_test.go 的 TestMain）。

import (
	"sync"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/fsutil"
)

var (
	mu sync.RWMutex
	// assetStore 未注入时用一份没有 embed 兜底的 store：LoadLayerFile 回落 "{}"、
	// LoadTasks 回落 nil，不会 panic。
	assetStore = assets.NewStore(nil, nil)
	appDirFn   func() string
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
// hideoutLevelsPath 退回相对文件名，绝不隐式读进程工作目录。
func AppDir() string {
	mu.RLock()
	fn := appDirFn
	mu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn()
}

// loadTasks 读 tasks.json（磁盘优先、embed 兜底），与根包 assets_bridge.go 同名同义。
func loadTasks(dir string) []byte { return currentStore().LoadTasks(dir) }

// loadLayerFile 读图层数据（磁盘优先、embed 兜底）。
func loadLayerFile(dir, name string) []byte { return currentStore().LoadLayerFile(dir, name) }

// sourceStamp 算一份字节的指纹（长度 + sha256 前 16 字节），带缓存复用。
func sourceStamp(raw []byte) string { return currentStore().SourceStamp(raw) }

// logEvent 往 app.log 写一行。落点由根包注入（fsutil.SetAppDirProvider），
// 本包只管内容 —— 与迁移前根包的 logEvent 同一份实现，不是第二套写文件的代码。
func logEvent(format string, a ...any) { fsutil.LogEvent(format, a...) }
