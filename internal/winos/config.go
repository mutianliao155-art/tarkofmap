//go:build windows

package winos

// config.go —— 宿主（根包）注入点与包内薄辅助。
//
// 这里的每条依赖都是「根包才知道」的事实，子包不许反向 import：
//   - SetAppDirProvider：程序目录。gamma-state.json / hotkeys.json / mini-window.json
//     以及 WebView2 用户数据目录的候选顺序都从这里取。传函数而不是字符串快照 ——
//     根目录单测靠直接改 exeFolder 把落点指到临时目录，快照会在那一刹那失准。
//   - SetIconProvider：窗口与托盘图标。原来 ui_windows.go 直接读根包 embed 的
//     assets.ReadFile("TarkovLocalMap.ico")，现在由根桥接注入同一份字节。
//   - SetVersionLabelProvider：窗口标题里那一截版本文案（根包版 versionLine()）。
//
// 包内辅助（logEvent / writeFileAtomic / writeFileAtomicNoSync）只是 fsutil 的一层
// 短名字：迁移前它们就是根目录的同名薄转发，行为逐字一致。
//
// 加锁：注入发生在根包 init()，读取发生在窗口线程 / 热键 worker / HTTP handler，跨 goroutine。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"tarkovmap/internal/fsutil"
)

var (
	providersMu sync.RWMutex
	appDirFn    func() string
	iconFn      func() []byte
	versionFn   func() string
)

// SetAppDirProvider 注入「程序所在目录」的取法（根包传的是 exeFolder）。
func SetAppDirProvider(fn func() string) {
	providersMu.Lock()
	appDirFn = fn
	providersMu.Unlock()
}

// SetIconProvider 注入内嵌的 ico 字节（根包传 assets.ReadFile("TarkovLocalMap.ico")）。
// 没注入时返回空，图标静默退回系统默认 —— 窗口照样能开，不 panic。
func SetIconProvider(fn func() []byte) {
	providersMu.Lock()
	iconFn = fn
	providersMu.Unlock()
}

// SetVersionLabelProvider 注入版本文案（根包传 versionLine）。
func SetVersionLabelProvider(fn func() string) {
	providersMu.Lock()
	versionFn = fn
	providersMu.Unlock()
}

// appName 是窗口标题里的程序名。根包的 appName 只给 /app-version 用，
// 两处同名常量各自独立：子包不许 import 根包，也不能为此把标题改成空串。
const appName = "塔科夫本地地图"

// appDir 现算程序目录；provider 没注入或返回空串时回落 os.Executable() 的目录，
// 与 internal/fsutil 的同名逻辑一致（测试二进制、--mini 子进程都能找到落点）。
func appDir() string {
	providersMu.RLock()
	fn := appDirFn
	providersMu.RUnlock()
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

// iconBytes 取注入的内嵌图标；没注入时返回 nil。
func iconBytes() []byte {
	providersMu.RLock()
	fn := iconFn
	providersMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// versionLabel 取注入的版本文案；没注入时退化成空串（标题就是「程序名」）。
func versionLabel() string {
	providersMu.RLock()
	fn := versionFn
	providersMu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn()
}

// windowTitle 是主窗口标题：迁移前是 appName + " v" + appVersion。
// 现在程序名留在本包、版本那一截由根桥接注入的 versionLine() 提供，
// 但标题栏里**不带** buildStamp —— versionLine 在正式构建里是
// "v1.3.12 (2026-12-13T22:45)"，而迁移前的标题只有 "v1.3.12"。
// 不剥掉括号那一段就不是「零行为变更」，用户看到的标题会凭空多一截时间戳。
func windowTitle() string {
	label := strings.TrimSpace(versionLabel())
	if i := strings.Index(label, " ("); i > 0 {
		label = label[:i]
	}
	if label == "" {
		return appName
	}
	return appName + " " + label
}

// logEvent 写一行 app.log（唯一写入口仍在 fsutil，令牌打码那一层也跟着走）。
func logEvent(format string, a ...any) {
	fsutil.LogEvent(format, a...)
}

// writeFileAtomic 原子落盘（gamma-state.json / hotkeys.json）。
func writeFileAtomic(path string, data []byte) error {
	return fsutil.WriteFileAtomic(path, data)
}

// writeFileAtomicNoSync 不带 fsync 的变体：mini-window.json 在拖动热路径上
// 每秒十几次，丢的只是"最后一次位置"，不值得每次等磁盘。
func writeFileAtomicNoSync(path string, data []byte) error {
	return fsutil.WriteFileAtomicNoSync(path, data)
}
