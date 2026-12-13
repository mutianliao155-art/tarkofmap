//go:build windows

package peek

// win32.go —— internal/peek 自己需要的那一小撮 Win32 过程、结构与常量（L2）。
//
// 为什么在这里独立声明而不是从根目录借：本单要切断「鼠标取价 → phone 域 / ui_windows」
// 的反向依赖。以前 peek_window.go 直接用根包的 user32 / gdi32 / wmApp / winPoint / winRect /
// procGetCursorPos / procGetSystemMetrics / smCXScreen / moduleHandle / wndClassExW / winMsg /
// procCreateWindowExW …，于是 peek 永远出不了根包。现在这些全部在包内自成一份：
// 与根目录指向同一份系统 DLL 导出，但源码上没有任何跨层引用。
//
// 两份声明同名不同包不会冲突（不同 package），代价为零：LazyDLL 是惰性加载的，
// 进程里同一个导出被两个 LazyProc 指向也只是多一个函数指针。

import (
	"syscall"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
)

// ===== 常量 =====

const (
	// GetSystemMetrics 的索引：主屏宽高（虚拟桌面那四个在 capture.go 里）。
	smCxScreen = 0
	smCyScreen = 1

	// 窗口消息：wmApp 是托盘消息基址（根目录 trayCallbackMsg = wmApp+1 用的同一个数），
	// 本包的「有一条命令到了」信号取 wmApp+2。
	wmApp        = 0x8000
	wmWake       = wmApp + 2
	wmDestroy    = 0x0002
	wmPaint      = 0x000F
	wmTimer      = 0x0113
	wmEraseBkgnd = 0x0014

	swShowNoActivate = 4 // SW_SHOWNOACTIVATE
	swHide           = 0 // SW_HIDE

	swpNoActivate = 0x0010
	swpShowWindow = 0x0040
	swpNoMove     = 0x0002
	swpNoSize     = 0x0001

	hwndTopmost = ^uintptr(0) // (HWND)-1
)

// ===== 过程 =====

var (
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")

	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procShowWindow       = user32.NewProc("ShowWindow")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procGetClientRect    = user32.NewProc("GetClientRect")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

// ===== 结构 =====

// winPoint 对应 Win32 的 POINT。刻意不用根目录 mini_window.go 的 winPoint：
// 那份是 package main 的，跨包不可见，也不该被本包依赖。
type winPoint struct {
	X, Y int32
}

// winRect 对应 Win32 的 RECT（int32 版），只给 MONITORINFO / 客户区用。
type winRect struct {
	Left, Top, Right, Bottom int32
}

// point 是 MSG 结构里的 POINT（与 winPoint 同形，但 MSG 的字段尺寸必须逐字对应）。
type point struct {
	X, Y int32
}

// wndClassExW 对应 WNDCLASSEXW。字段顺序不能改（x64 下 80 字节）。
type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

// winMsg 对应 MSG。字段顺序不能改（x64 下 48 字节）。
type winMsg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

// moduleHandle 取本进程的 HINSTANCE（CreateWindowExW / RegisterClassExW 都要求它）。
// 以前借的是根目录 ui_windows.go 的 moduleHandle。
func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}
