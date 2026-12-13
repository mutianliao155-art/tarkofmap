package quest

// config.go —— internal/quest 的依赖注入入口（L2 子包）。
//
// 依赖分层铁律：本包只许 import Go 标准库、tarkovmap/internal/assets、
// tarkovmap/internal/fsutil、tarkovmap/internal/mapstate、tarkovmap/internal/ocr 与
// tarkovmap/internal/automation。所以「数据从哪来、程序目录是谁、状态变了通知谁、
// 官方商人 id 怎么翻中文」这几件事只能由根包注入：
//
//   - SetAssetStore：根包传 defaultAssetStore（带两份 embed FS，兜底语义与迁移前逐字一致）。
//     本包拿它调 LoadTasks / LoadLayerFile / SourceStamp。
//   - SetAppDirProvider：根包传 func() string { return exeFolder }。为什么是函数不是字符串
//     快照：根目录单测（useTempExeFolder / withTaskState）靠直接改 exeFolder 把数据指到
//     临时目录，传快照会在那一刹那失准 —— 与 fsutil.SetAppDirProvider 是同一个理由。
//   - SetOnStateMutated（T09b）：任务进度/代次账本被改写后的失效通知。迁移前 questlog.go 与
//     tasksync.go 直接调根目录的 notifyStateMutated()；现在只喊这一声，根包在 quest_bridge.go
//     的 init() 里接上。没注入时是空操作 —— 宁可少清一次缓存，也不在这里 import 根包。
//   - SetTraderNamesProvider（T09b）：官方商人 id → 中文名。迁移前查的是根目录
//     updater_bridge.go 的 traderNames（= updater.TraderNames），本包不能 import updater。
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
	assetStore    = assets.NewStore(nil, nil)
	appDirFn      func() string
	onStateMutate func()
	traderNamesFn func() map[string]string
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

// SetOnStateMutated 注入「任务进度变了」的失效通知（根包的 notifyStateMutated）。
// 传 nil 等于取消注册。
func SetOnStateMutated(fn func()) {
	mu.Lock()
	onStateMutate = fn
	mu.Unlock()
}

// notifyStateMutated 喊一声「任务进度 / 代次账本变了」，没注入时什么都不做。
// 迁移前这行代码在根目录，questlog.go 与 tasksync.go 直接调的就是根包的函数。
func notifyStateMutated() {
	mu.RLock()
	fn := onStateMutate
	mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SetTraderNamesProvider 注入「官方商人 id → 中文名」的对照表取法（根包的 traderNames）。
// 传函数而不是 map 快照：与上面几个 provider 同一个理由 —— 测试可以随时换。
func SetTraderNamesProvider(fn func() map[string]string) {
	mu.Lock()
	traderNamesFn = fn
	mu.Unlock()
}

// currentTraderNames 取当前注入的商人对照表；没注入时返回空表（日志里就留原 id）。
func currentTraderNames() map[string]string {
	mu.RLock()
	fn := traderNamesFn
	mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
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
