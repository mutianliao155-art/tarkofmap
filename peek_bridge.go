//go:build windows

package main

// peek_bridge.go：根目录到 internal/peek 的薄桥接层（鼠标取价）。
//
// 迁移前 peek_capture.go / peek_match.go / peek_window.go 直接住在 package main 里，
// 于是它们必须借根目录的 exeFolder、loadPhoneItems、user32/gdi32 包级变量、
// winPoint/winRect、moduleHandle、procGetCursorPos …。现在这些依赖全部改成注入：
//   - 临时目录：TempDirProvider 优先返回 exeFolder（火绒只让写程序目录）；
//   - 物品索引：ItemLoader 直接转 loadPhoneItems（catalog_bridge.go）。
//
// 根目录剩下的调用点只有两处，一行都不用改签名：
//   - hotkeys.go 的热键 worker 调 peekInteractive()；
//   - routes_system.go 的 POST /peek 调 peekAtCursor()。
//
// 注意 init() 注入必须在任何一次取价之前完成：init 早于 main，也早于所有 handler。
import (
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/peek"
)

func init() {
	// 临时 PNG 落点：exeFolder 优先。peek.TempDir() 拿不到非空值时自己回退
	// 可执行文件目录 → os.TempDir()，与迁移前的顺序逐条一致。
	peek.SetTempDirProvider(func() string { return exeFolder })
	peek.SetItemLoader(func() *catalog.ItemIndex { return loadPhoneItems() })
}

// peekResult 是子包类型的别名（不是新类型）：hotkeys.go / routes_system.go 读
// res.Item / res.Flea / res.Avg24 / res.Base / res.Text / res.Lines / res.Ms / res.Err，
// 以及 /peek 回包的 JSON 字段名，全部保持原样。
type peekResult = peek.Result

// peekAtCursor 是 HTTP 版（不弹浮层）：抓图 → OCR → 选件 → 清理临时文件。
func peekAtCursor() peekResult {
	return peek.AtCursor()
}

// peekInteractive 是热键版：收起旧浮层 → 抓屏 → 亮识别中 → OCR 匹配 → 结果卡。
// 顺序由子包负责（见 internal/peek/window.go 的注释），这里只转发。
func peekInteractive() peekResult {
	return peek.Interactive()
}
