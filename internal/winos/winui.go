//go:build windows

package winos

// winui.go —— Windows 原生交互层最底下的那几件东西：Win32 DLL 句柄、消息框、
// 致命错误出口、无黑框的子进程助手、单实例互斥。
//
// 这一份原来住在根目录 winui.go，并且**没有** build tag（根包只有 Windows 才编得出来）；
// 迁进 L3 子包后统一带上 //go:build windows —— 本包一行非 Windows 代码都没有，
// 不带 tag 会让 GOOS=linux 的 go vet 在这里炸掉。
//
// user32 / kernel32 / ntdll / procCloseHandle 也在本文件里声明：迁移前它们是根包的
// 包级变量，automation_bridge.go 还得为此留一份 procCloseHandle 专供 mini_remote.go
// 与 ui_windows.go 用。现在四个 DLL 句柄只属于本包，根桥接不再需要自己的那一份。

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"tarkovmap/internal/automation"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW  = user32.NewProc("MessageBoxW")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	procCloseHandle  = kernel32.NewProc("CloseHandle")
	ntdll            = syscall.NewLazyDLL("ntdll.dll")
	instanceMutex    uintptr
)

// MessageBox shows a native message box, used instead of printf because the
// program is built as a GUI binary and has no console window.
func MessageBox(text, title string) {
	textPtr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(textPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x40)
}

// Fatal reports an unrecoverable error to the user and exits.
func Fatal(v ...any) {
	logEvent("fatal: %v", fmt.Sprint(v...))
	MessageBox(fmt.Sprint(v...), appName)
	// os.Exit 不会跑 main 里的 defer GammaShutdown()，这里得自己还原一次：
	// 走到 fatal 的常见路径是启动早期失败，而上一轮可能已经套过伽马。
	GammaShutdown()
	// 同一个理由：os.Exit 不跑 main 的 defer，自动截图标记在这里补一次落盘。
	// 迁移前这里调的是根目录的 flushShotMarks()，它本来也是
	// automation.FlushShotMarks 的一行转发。
	automation.FlushShotMarks()
	os.Exit(1)
}

// HideWindow keeps a console program launched from this GUI binary (reg.exe and
// friends) from flashing a black window: CREATE_NO_WINDOW.
//
// 不再带 HideWindow（STARTF_USESHOWWINDOW + SW_HIDE）：它把子进程的"首次显示"
// 强制成隐藏，注册表/命令行工具本身无所谓，但这条 helper 也被别的子进程复用，
// 一旦哪个需要窗口的进程走这里就永远显示不出来。本程序是 windowsgui 子系统，
// 子进程不带控制台也不会自己弹黑框，CREATE_NO_WINDOW 已经够。
func HideWindow(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	return cmd
}

// SingleInstance reports whether this process is the only running copy.
// The handle is kept for the lifetime of the process so the named mutex stays alive.
func SingleInstance() bool {
	namePtr, err := syscall.UTF16PtrFromString("TarkovLocalMap.SingleInstance")
	if err != nil {
		return true
	}
	handle, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	if handle == 0 {
		return true
	}
	instanceMutex = handle
	if errno, ok := callErr.(syscall.Errno); ok && errno == 183 { // ERROR_ALREADY_EXISTS
		return false
	}
	return true
}
