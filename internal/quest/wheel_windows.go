//go:build windows

package quest

// wheel_windows.go —— 全扫翻页用的滚轮事件（平台实现）。
//
// 为什么单独一个文件、自己声明 user32 过程：本包是 L2 子包，不许依赖根目录，
// 而原来的实现借的是根目录 winui.go 的 `user32` 包级变量。这里独立声明一份，
// 与 automation / peek 两个子包的做法一致。
//
// mouse_event 的 dwFlags：MOUSEEVENTF_WHEEL = 0x0800，一格 = 120。
import "syscall"

const mouseeventfWheel = 0x0800

var procMouseEvent = syscall.NewLazyDLL("user32.dll").NewProc("mouse_event")

// scrollWheel 滚动滚轮：正数向上、负数向下，一格 = 120。
func scrollWheel(notches int) {
	if notches == 0 {
		return
	}
	delta := int32(notches * wheelNotch)
	procMouseEvent.Call(mouseeventfWheel, 0, 0, uintptr(uint32(delta)), 0)
}
