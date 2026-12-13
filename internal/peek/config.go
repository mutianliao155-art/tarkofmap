//go:build windows

package peek

// config.go —— 宿主注入点（临时目录 / 物品索引加载器）。
//
// 本包不许认识 exeFolder 这类根包全局：那是 package main 的东西，也是「鼠标取价 →
// 根目录」反向依赖的入口。改成两个函数式注入点：
//   - SetTempDirProvider：临时 PNG 落点。默认 TempDir() → os.Executable() 目录 → os.TempDir()。
//     根包在 init() 里注入「exeFolder 优先」，与迁移前 peekTempDir 的顺序逐条一致。
//   - SetItemLoader：物品索引来源。默认不加载（返回 nil），所以任何忘了注入的调用方
//     只会得到「没认出物品」，不会 panic，也不会偷偷去读磁盘。
//
// 加锁：注入发生在 init()，读取发生在热键 worker / HTTP handler，跨 goroutine。

import (
	"sync"

	"tarkovmap/internal/catalog"
)

var (
	providersMu sync.RWMutex
	tempDirFn   func() string
	itemLoadFn  func() *catalog.ItemIndex
)

// SetTempDirProvider 注入「局部截图落点目录」。fn 为空表示退回默认推断。
func SetTempDirProvider(fn func() string) {
	providersMu.Lock()
	tempDirFn = fn
	providersMu.Unlock()
}

// SetItemLoader 注入「物品索引加载器」。fn 为空表示没有可用索引。
func SetItemLoader(fn func() *catalog.ItemIndex) {
	providersMu.Lock()
	itemLoadFn = fn
	providersMu.Unlock()
}

func tempDirProvider() func() string {
	providersMu.RLock()
	fn := tempDirFn
	providersMu.RUnlock()
	return fn
}

func itemLoader() func() *catalog.ItemIndex {
	providersMu.RLock()
	fn := itemLoadFn
	providersMu.RUnlock()
	return fn
}

// loadItems 走注入的加载器；没注入就返回 nil（不猜、不读磁盘）。
func loadItems() *catalog.ItemIndex {
	if fn := itemLoader(); fn != nil {
		return fn()
	}
	return nil
}
