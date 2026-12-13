//go:build windows

package winos

// 这个文件把页面装进一个原生窗口：用系统的 WebView2 内核渲染，不再拉起浏览器。
// 另外加一个托盘图标（右键菜单：打开窗口 / 退出），关窗口就退出程序。

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"

	"tarkovmap/internal/automation"
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmSetIcon       = 0x0080
	wmNull          = 0x0000
	wmSysCommand    = 0x0112
	wmContextMenu   = 0x007B
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmApp           = 0x8000
	trayCallbackMsg = wmApp + 1

	iconSmall = 0
	iconBig   = 1

	lrDefaultColor = 0x0000

	nimAdd    = 0
	nimDelete = 2

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100

	swShow      = 5
	swRestore   = 9
	swShowNa    = 8
	swpNoZOrder = 0x0004

	smCXScreen = 0
	smCYScreen = 1

	eventModifyState = 0x0002

	ninSelect = 0x0400

	trayIDShow = 1
	trayIDQuit = 2
)

var (
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procLoadImageW               = user32.NewProc("LoadImageW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procGetParent                = user32.NewProc("GetParent")
	procClientToScreen           = user32.NewProc("ClientToScreen")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = user32.NewProc("GetClassNameW")

	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procCreateEventW        = kernel32.NewProc("CreateEventW")
	procOpenEventW          = kernel32.NewProc("OpenEventW")
	procSetEvent            = kernel32.NewProc("SetEvent")
	procWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	procGetCurrentProcessId = kernel32.NewProc("GetCurrentProcessId")

	shell32DLL           = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIconW = shell32DLL.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = shell32DLL.NewProc("ShellExecuteW")
)

// OpenExternalURL 用系统默认程序打开一个链接（窗口模式下 <a> 链接不能把页面本身导航走）。
func OpenExternalURL(url string) error {
	target, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if ret <= 32 {
		return fmt.Errorf("ShellExecuteW(%q) returned %d: %v", url, ret, callErr)
	}
	// ShellExecuteW 把链接交给已经在运行的浏览器时，浏览器只会在后台加一个标签页；
	// 那个窗口如果最小化或落在别的窗口后面，用户看到的就是「点了没反应」。
	// 所以打开之后把浏览器窗口还原并提到前面来。放到 goroutine 里做，不挡这个请求。
	go focusBrowserWindow()
	return nil
}

var (
	procIsWindowVisible      = user32.NewProc("IsWindowVisible")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
)

var (
	browserWinMu       sync.Mutex
	browserWinCallback uintptr
	browserWinFound    uintptr
)

func initBrowserWinCallback() {
	if browserWinCallback != 0 {
		return
	}
	browserWinCallback = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		// 没有标题的是浏览器内部宿主窗口，不是用户能看见的那个。
		if n, _, _ := procGetWindowTextLengthW.Call(hwnd); n == 0 {
			return 1
		}
		var class [64]uint16
		k, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
		if k == 0 {
			return 1
		}
		switch syscall.UTF16ToString(class[:k]) {
		case "Chrome_WidgetWin_1", "MozillaWindowClass":
			browserWinFound = hwnd
			return 0 // 找到就停
		}
		return 1
	})
}

// focusBrowserWindow 把浏览器的窗口还原并提到前台（新建窗口要一会儿才出现，所以重试到 1.5 秒）。
func focusBrowserWindow() {
	browserWinMu.Lock()
	defer browserWinMu.Unlock()
	initBrowserWinCallback()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		browserWinFound = 0
		procEnumWindows.Call(browserWinCallback, 0)
		if browserWinFound != 0 {
			break
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	hwnd := browserWinFound
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	procSetForegroundWindow.Call(hwnd)
}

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

type winMsg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

type point struct {
	X, Y int32
}

type notifyIconDataW struct {
	CbSize            uint32
	HWnd              uintptr
	UID               uint32
	UFlags            uint32
	UCallbackMessage  uint32
	HIcon             uintptr
	SzTip             [128]uint16
	DwState           uint32
	DwStateMask       uint32
	SzInfo            [256]uint16
	UTimeoutOrVersion uint32
	SzInfoTitle       [64]uint16
	DwInfoFlags       uint32
	GuidItem          [16]byte
	HBalloonIcon      uintptr
}

var desktop struct {
	sync.Mutex
	win      webview.WebView
	hwnd     uintptr
	trayHwnd uintptr
	trayIcon uintptr
	winIcon  uintptr
	bigIcon  uintptr
	topmost  bool
}

// WindowMode 判断这次要不要用原生窗口。--browser / --no-window 走原来的浏览器方式。
func WindowMode() bool {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--browser", "--no-window", "--browser-mode":
			return false
		}
	}
	return runtime.GOOS == "windows"
}

// copyUTF16 把 Go 字符串写进定长的 UTF-16 缓冲区。
func copyUTF16(dst []uint16, text string) {
	if len(dst) == 0 {
		return
	}
	encoded, err := syscall.UTF16FromString(text)
	if err != nil || len(encoded) > len(dst) {
		return
	}
	copy(dst, encoded)
}

func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

// iconFromAssets 从内嵌的 ico 里直接取一帧图标，全程不落地文件。
// 以前是先把 ico 写到临时目录再 LoadImage，但临时目录在受限环境里可能写不进去，
// 图标就静默变成默认图标；改成从内存重建图标（PNG 压缩的 ico 帧也支持）。
// WebView2 的窗口创建接口只认资源 ID，所以窗口图标要先建好窗口再用 WM_SETICON 换上。
//
// ico 字节由根桥接注入（SetIconProvider → assets.ReadFile("TarkovLocalMap.ico")）：
// 子包不许 import 根包的 embed，也不能自己去读磁盘（那是另一份过期副本）。
func iconFromAssets(size int) uintptr {
	data := iconBytes()
	if len(data) == 0 {
		logEvent("icon: read embedded ico: %v", "no icon provider or empty data")
		return 0
	}
	if len(data) < 6 || binary.LittleEndian.Uint16(data[2:4]) != 1 {
		logEvent("icon: embedded ico is not an icon file")
		return 0
	}
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	best := -1
	bestDelta := 1 << 30
	for i := 0; i < count; i++ {
		off := 6 + i*16
		if off+16 > len(data) {
			break
		}
		w, h := int(data[off]), int(data[off+1])
		if w == 0 || h == 0 {
			w, h = 256, 256
		}
		delta := w - size
		if delta < 0 {
			delta = -delta
		}
		if w >= size && delta < bestDelta {
			best, bestDelta = i, delta
		}
	}
	if best < 0 {
		for i := 0; i < count; i++ {
			off := 6 + i*16
			if off+16 <= len(data) && binary.LittleEndian.Uint32(data[off+8:]) != 0 {
				best = i
			}
		}
	}
	if best < 0 {
		logEvent("icon: no usable frame in embedded ico")
		return 0
	}
	off := 6 + best*16
	blobSize := binary.LittleEndian.Uint32(data[off+8:])
	blobStart := binary.LittleEndian.Uint32(data[off+12:])
	if int(blobStart)+int(blobSize) > len(data) || blobSize == 0 {
		logEvent("icon: ico frame %d out of range", best)
		return 0
	}
	blob := data[blobStart : blobStart+blobSize]
	icon, _, errno := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&blob[0])), uintptr(len(blob)), 1, 0x00030000,
		uintptr(size), uintptr(size), lrDefaultColor)
	if icon == 0 {
		logEvent("icon: CreateIconFromResourceEx failed: %v", errno)
	}
	return icon
}

func showMainWindow() {
	desktop.Lock()
	hwnd := desktop.hwnd
	desktop.Unlock()
	if hwnd == 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	procSetForegroundWindow.Call(hwnd)
}

// quitProgram 关掉原生窗口；窗口销毁后 Run 返回、进程退出。
func quitProgram() {
	desktop.Lock()
	hwnd := desktop.hwnd
	desktop.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
		return
	}
	KillMiniProcess()
	logEvent("quit via tray")
	// os.Exit 不走 main 的 defer：自动截图标记在这里补一次落盘。
	// 迁移前这里调的是根目录的 flushShotMarks()，它本来也是
	// automation.FlushShotMarks 的一行转发。
	automation.FlushShotMarks()
	os.Exit(0)
}

func showTrayMenu() {
	desktop.Lock()
	trayHwnd := desktop.trayHwnd
	desktop.Unlock()
	if trayHwnd == 0 {
		return
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	showText, _ := syscall.UTF16PtrFromString("打开地图窗口")
	quitText, _ := syscall.UTF16PtrFromString("退出")
	procAppendMenuW.Call(menu, mfString, trayIDShow, uintptr(unsafe.Pointer(showText)))
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	procAppendMenuW.Call(menu, mfString, trayIDQuit, uintptr(unsafe.Pointer(quitText)))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(trayHwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign|tpmReturnCmd,
		uintptr(pt.X), uintptr(pt.Y), 0, trayHwnd, 0)
	// 没选菜单时也要把菜单关掉，否则点别处菜单不消失。
	procPostMessageW.Call(trayHwnd, wmNull, 0, 0)
	switch cmd {
	case trayIDShow:
		showMainWindow()
	case trayIDQuit:
		quitProgram()
	}
}

func trayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case trayCallbackMsg:
		// 不同版本的托盘协议把事件放在 lParam 的高/低位，取低 16 位都能对上；
		// NIN_SELECT 是新版协议里「左键单击」的替代事件。
		switch uint32(lParam) & 0xFFFF {
		case wmRButtonUp, wmContextMenu:
			showTrayMenu()
		case wmLButtonDblClk, ninSelect:
			showMainWindow()
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

// startTray 在独立线程里建一个隐藏窗口接收托盘消息。
func startTray(icon uintptr) {
	if icon == 0 {
		return
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hinstance := moduleHandle()
		className := "TarkovLocalMapTrayWindow"
		classNamePtr, _ := syscall.UTF16PtrFromString(className)
		wc := wndClassExW{
			LpfnWndProc:   syscall.NewCallback(trayWndProc),
			HInstance:     hinstance,
			HIcon:         icon,
			HIconSm:       icon,
			LpszClassName: classNamePtr,
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		titlePtr, _ := syscall.UTF16PtrFromString("TarkovLocalMapTray")
		hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(classNamePtr)),
			uintptr(unsafe.Pointer(titlePtr)), 0, 0, 0, 0, 0, 0, 0, hinstance, 0)
		if hwnd == 0 {
			return
		}
		desktop.Lock()
		desktop.trayHwnd = hwnd
		desktop.Unlock()

		data := notifyIconDataW{
			HWnd:             hwnd,
			UID:              1,
			UFlags:           nifMessage | nifIcon | nifTip,
			UCallbackMessage: trayCallbackMsg,
			HIcon:            icon,
		}
		data.CbSize = uint32(unsafe.Sizeof(data))
		copyUTF16(data.SzTip[:], "塔科夫本地地图：双击打开，右键退出")
		added, _, addErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&data)))
		if added == 0 {
			logEvent("tray icon not added: %v", addErr)
		} else {
			logEvent("tray icon added hwnd=%d icon=%d", hwnd, icon)
		}

		for {
			var msg winMsg
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()
}

func stopTray() {
	desktop.Lock()
	hwnd := desktop.trayHwnd
	icon := desktop.trayIcon
	desktop.trayHwnd = 0
	desktop.trayIcon = 0
	desktop.Unlock()
	// 托盘窗口没建起来（hwnd==0）时图标照样是我们建的，一样要收。
	if hwnd != 0 {
		iconData := notifyIconDataW{HWnd: hwnd, UID: 1}
		iconData.CbSize = uint32(unsafe.Sizeof(iconData))
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&iconData)))
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
	// CreateIconFromResourceEx 建的是**我们自己持有**的 HICON，系统不会替我们收：
	// Shell_NotifyIcon 只是把它画进托盘。不 DestroyIcon 就每启动一次漏一个。
	// 顺序放在 NIM_DELETE 之后 —— 先销毁再删托盘项，托盘里会留一格空白。
	if icon != 0 {
		procDestroyIcon.Call(icon)
	}
}

// windowDataPaths 返回依次尝试的 WebView2 用户数据目录。
// 优先级：程序自己目录（便携，跟着程序走、卸载即干净）→ 系统缓存目录 → 临时目录。
// 程序目录排第一是有原因的：这台机器上有安全软件（sysdiag 过滤驱动）会拦掉
// C:\Users\<user>\AppData\Local 下的写操作，缓存目录必然失败，先试它只是白跑一趟。
func windowDataPaths() []string {
	paths := make([]string, 0, 3)
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "webview2-data"))
	}
	if dir, err := os.UserCacheDir(); err == nil {
		paths = append(paths, filepath.Join(dir, "TarkovLocalMap", "webview2"))
	}
	paths = append(paths, filepath.Join(os.TempDir(), "TarkovLocalMap-webview2"))
	return paths
}

// dataPathWritable 先试一下这个目录能不能写。
// WebView2 对用户数据目录只写失败会以 COM 回调报错收场，库在那儿不判空就崩，
// 所以宁可提前发现，直接跳到下一个候选目录，别去建注定失败的窗口。
func dataPathWritable(path string) bool {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return false
	}
	probe := filepath.Join(path, ".write-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}

// createWebview 建一次 WebView2 窗口。
// 内核组件出问题时库会在 COM 回调里空指针 panic，这里兜住并转成 error，让调用方换一个数据目录重试。
func createWebview(dataPath string, width, height int) (win webview.WebView, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("webview2 初始化失败: %v", r)
		}
	}()
	win = webview.NewWithOptions(webview.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview.WindowOptions{
			// 标题保持迁移前的拼法（程序名 + 版本文案），版本文案由根桥接注入
			// （SetVersionLabelProvider → versionLine()），子包不认识 appVersion 变量。
			Title:  windowTitle(),
			Width:  uint(width),
			Height: uint(height),
			Center: true,
		},
	})
	if win == nil {
		return nil, fmt.Errorf("webview2 初始化失败，用户数据目录不可用: %s", dataPath)
	}
	return win, nil
}

// enumWindowsCallback 只建一次：syscall.NewCallback 在 runtime 里占全局槽位
// （上限 2000，用完直接 throw），而闭包捕获变量会让每次调用都变成新的 funcval、
// 每次都吃一个新槽位。这里把捕获值挪到包级变量，回调指针用 sync.Once 缓存。
var (
	enumWindowsOnce     sync.Once
	enumWindowsCallback uintptr
	enumWindowsPid      uintptr
	enumWindowsOrphans  []uintptr
)

func enumWindowsOncePtr() uintptr {
	enumWindowsOnce.Do(func() {
		enumWindowsCallback = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
			var owner uint32
			procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
			if uintptr(owner) != enumWindowsPid {
				return 1
			}
			var class [64]uint16
			n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
			if n > 0 && syscall.UTF16ToString(class[:n]) == "webview" {
				enumWindowsOrphans = append(enumWindowsOrphans, hwnd)
			}
			return 1
		})
	})
	return enumWindowsCallback
}

// destroyOrphanWindows 收拾上一次失败尝试留下的空窗口：
// 库是先建窗口再嵌入内核的，嵌入失败时那个窗口没人管，会留一个白框在桌面上。
func destroyOrphanWindows() {
	pid, _, _ := procGetCurrentProcessId.Call()
	enumWindowsPid = pid
	enumWindowsOrphans = nil
	procEnumWindows.Call(enumWindowsOncePtr(), 0)
	orphans := enumWindowsOrphans
	enumWindowsOrphans = nil
	// 枚举结束后再销毁：DestroyWindow 会泵消息，在回调里调用会把
	// 别处挂着的 COM 完成回调提前放出来，撞上未初始化完的 Chromium。
	for _, hwnd := range orphans {
		procDestroyWindow.Call(hwnd)
	}
}

// defaultWindowSize 按屏幕大小收一下默认窗口，避免小屏上窗口比桌面还大。
func defaultWindowSize() (int, int) {
	width := 1500
	height := 950
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if int(w) > 0 && width > int(w)*9/10 {
		width = int(w) * 9 / 10
	}
	if int(h) > 0 && height > int(h)*9/10 {
		height = int(h) * 9 / 10
	}
	if width < 900 {
		width = 900
	}
	if height < 600 {
		height = 600
	}
	return width, height
}

// RunWindowUI 创建原生窗口并进入消息循环；返回 true 表示正常退出。
// 创建失败时返回 false，由调用方回退到浏览器方式。

// logWindowFailure 把窗口创建失败写进程序目录下的 webview-error.log。
// windowsgui 版本没有控制台，双击启动时 stderr 谁也看不见；留一行文件至少下次能查原因。
func logWindowFailure(reason any) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	path := filepath.Join(filepath.Dir(exe), "webview-error.log")
	line := time.Now().Format("2006-01-02 15:04:05") + " " + fmt.Sprint(reason) + " (回退到浏览器打开)" + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func RunWindowUI(url string) (ok bool) {
	// WebView2 初始化是在 COM 回调里跑的，环境坏掉（内核组件更新、用户数据目录被锁）时会直接空指针 panic。
	// windowsgui 版本没有控制台，崩了就等于程序消失，所以这里兜住：失败就当没窗口，回退到浏览器打开。
	defer func() {
		if r := recover(); r != nil {
			trace := fmt.Sprintf("%v\n%s", r, debug.Stack())
			logWindowFailure(trace)
			ok = false
		}
	}()
	width, height := defaultWindowSize()
	var win webview.WebView
	// 上一次失败尝试留下的空窗口只在这里清一次：此时还没有任何待回调的
	// WebView2 COM 请求，DestroyWindow 不会把半初始化的完成回调泵出来。
	destroyOrphanWindows()
	var lastErr error
	usedPath := ""
	for _, dataPath := range windowDataPaths() {
		if !dataPathWritable(dataPath) {
			lastErr = fmt.Errorf("用户数据目录不可写: %s", dataPath)
			logEvent("native window data dir skipped: %s", dataPath)
			continue
		}
		win, lastErr = createWebview(dataPath, width, height)
		if win != nil {
			usedPath = dataPath
			break
		}
		logEvent("native window data dir failed: %s (%v)", dataPath, lastErr)
	}
	if win == nil {
		logWindowFailure(lastErr)
		MessageBox("原生窗口创建失败：WebView2 内核没能启动。\n这次改用浏览器打开，可以先把 Edge/WebView2 运行库升级后重试。", "塔科夫本地地图")
		return false
	}

	hwnd := uintptr(win.Window())
	logEvent("native window hwnd=%d size=%dx%d data=%s", hwnd, width, height, usedPath)
	desktop.Lock()
	desktop.win = win
	desktop.hwnd = hwnd
	desktop.Unlock()

	bigIcon := iconFromAssets(32)
	smallIcon := iconFromAssets(16)
	if bigIcon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, bigIcon)
	}
	if smallIcon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, smallIcon)
	}

	trayIcon := iconFromAssets(16)
	desktop.Lock()
	desktop.trayIcon = trayIcon
	desktop.Unlock()
	startTray(trayIcon)

	// 第二份 exe 被双击时，第一个实例收到事件把窗口叫到前面来。
	startActivationListener()

	// 带上 app=window，页面据此把「小地图」按钮切成原生置顶小窗（Document PiP 只在浏览器里有）。
	win.Navigate(url + "?app=window")
	win.Run()
	KillMiniProcess()

	// 窗口图标也是我们自己 CreateIconFromResourceEx 建的，窗口销毁后系统不会再替我们
	// 释放；三个 HICON（大/小/托盘）各自独立，逐个收。托盘图标已在 stopTray 里收掉，
	// 这里只管窗口上那两个。放在 win.Run() 之后：窗口还活着时销毁图标会让标题栏变白块。
	for _, icon := range []uintptr{bigIcon, smallIcon} {
		if icon != 0 {
			procDestroyIcon.Call(icon)
		}
	}

	desktop.Lock()
	desktop.hwnd = 0
	desktop.win = nil
	desktop.Unlock()
	stopTray()
	return true
}

const activationEventName = "Local\\TarkovLocalMap.Activate"

// activationHandle 是第一个实例创建的命名事件；后来的实例只负责点它一下。
var activationHandle uintptr

// EnsureActivationEvent 建（或复用）命名激活事件。幂等：已经建过就直接返回。
//
// 幂等是必须的：main 在单实例检查通过后立刻调一次（抢在窗口/WebView2 起来之前，
// 免得第二个实例在这段空窗期里 OpenEvent 不到、只能弹"已经在运行"），
// RunWindowUI 里的 startActivationListener 还会再调一次。不判空就会每调一次
// CreateEventW 拿一个新句柄覆盖旧句柄 —— 同一个内核对象多一个引用，旧句柄永远不关。
func EnsureActivationEvent() {
	if activationHandle != 0 {
		return
	}
	name, err := syscall.UTF16PtrFromString(activationEventName)
	if err != nil {
		return
	}
	h, _, _ := procCreateEventW.Call(0, 0, 0, uintptr(unsafe.Pointer(name)))
	activationHandle = h
}

func startActivationListener() {
	EnsureActivationEvent()
	handle := activationHandle
	if handle == 0 {
		return
	}
	go func() {
		runtime.LockOSThread()
		for {
			if r, _, _ := procWaitForSingleObject.Call(handle, 0xFFFFFFFF); r != 0 {
				return
			}
			showMainWindow()
		}
	}()
}

// ActivateRunningInstance 在已经有一份在跑时叫它把窗口显示出来。
func ActivateRunningInstance() bool {
	name, err := syscall.UTF16PtrFromString(activationEventName)
	if err != nil {
		return false
	}
	h, _, _ := procOpenEventW.Call(eventModifyState, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)
	if r, _, _ := procSetEvent.Call(h); r == 0 {
		return false
	}
	return true
}

// MainTopmost 让主窗口置顶 / 取消置顶，返回当前状态。
// 浏览器模式（--browser）没有 native 窗口，hwnd 是 0，这里直接报「不支持」。
func MainTopmost(on bool) (bool, error) {
	desktop.Lock()
	hwnd := desktop.hwnd
	desktop.Unlock()
	if hwnd == 0 {
		return false, fmt.Errorf("当前不是窗口模式，置顶要在 exe 窗口里用")
	}
	// HWND_NOTOPMOST = -2：取消置顶后回到普通窗口层级，不会压在游戏上面。
	target := ^uintptr(1)
	if on {
		target = hwndTopmost
	}
	procSetWindowPos.Call(hwnd, target, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	desktop.Lock()
	desktop.topmost = on
	desktop.Unlock()
	logEvent("main window topmost=%v hwnd=%d", on, hwnd)
	return on, nil
}

func MainTopmostState() bool {
	desktop.Lock()
	defer desktop.Unlock()
	return desktop.topmost
}

// ===== 小地图置顶窗口 =====
// 浏览器里用 Document PiP 的小窗是天生置顶的；窗口模式（WebView2）里没有这套机制，
// 所以小地图改成第二个进程开一个置顶（WS_EX_TOPMOST）窗口：主进程点「小地图」时拉起
// 本程序 --mini <主进程地址>，再点一次就把它关掉。
// 第二个进程使用自己的 WebView2 数据目录，避免两个进程抢同一个用户数据目录。
const (
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
	hwndTopmost     = ^uintptr(0) // (HWND)-1
	createNoWindow  = 0x08000000
)

// miniWebViewBrowserPath 找程序目录旁边那份固定版本（Fixed Version）WebView2 运行时。
//
// 小地图窗要的逐像素真透明只有「视觉托管 + 一份没被微软回归改坏的运行时」同时成立才稳定；
// 系统 Evergreen 会自己升级，某天升到带白底回归的版本，代码一个字没改小地图就开始发白。
// 所以运行时版本钉在这里：<exe 目录>\webview2-runtime\msedgewebview2.exe。
//
// 找不到就返回 ""，调用方照旧用系统装的 Evergreen（零破坏，老目录/精简包都能跑）。
func miniWebViewBrowserPath() string {
	// --mini 子进程早退进 RunMiniWindow 时，appDir() 这个包级变量还是 ""（它由主窗口
	// 初始化流程填），拿它去拼路径会直接早退、静默落回系统 Evergreen（158 上白底）。
	// 所以这里自带回退：拿不到就自己问 os.Executable()。
	base := appDir()
	if base == "" {
		if exe, err := os.Executable(); err == nil {
			base = filepath.Dir(exe)
		}
	}
	dir := resolveMiniRuntimeDir(base)
	if dir == "" {
		logEvent("mini webview fixed runtime not found under %s, fallback to evergreen", base)
		return ""
	}
	logEvent("mini webview fixed runtime: %s", dir)
	return dir
}

// miniRuntimeOverrideFile 是运行期本地覆盖文件：里面写一行目录（或 msedgewebview2.exe 全路径），
// 优先级高于所有自动探测。它属于运行态，已列进 .gitignore，不进仓库。
const miniRuntimeOverrideFile = "webview2-runtime.txt"

// defaultMiniRuntimeExtraDirs 是「共享安全目录」候选。
//
// 为什么要搬出程序目录：Chromium 的 LPAC GPU 沙箱要从运行时的祖先目录逐级遍历并
// 打开每一层（为了给沙箱进程算 ACL），桌面父目录 C:\Users\<user>\Desktop 上那条
// 阻断性 ACE 会让整条遍历失败，表现为 FATAL: GPU process isn't usable。
// 所以固定版运行时优先放在与桌面无关的干净 ACL 分区里（D 盘同盘还省一次跨盘拷贝），
// 数据目录跟着运行时走（browserPath-data），同样落在这块干净分区。
var defaultMiniRuntimeExtraDirs = []string{
	`D:\TarkovWebView2Runtime`,
	`C:\ProgramData\TarkovLocalMap\webview2-runtime`,
}

// miniRuntimeDirUsable 判断 dir 里有没有可用的 msedgewebview2.exe（存在且不是目录）。
func miniRuntimeDirUsable(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "msedgewebview2.exe"))
	if err != nil || st.IsDir() {
		return false
	}
	return true
}

// resolveMiniRuntimeDir 用默认的 extraDirs 探测固定版运行时（供 RunMiniWindow 调用）。
func resolveMiniRuntimeDir(baseDir string) string {
	return resolveMiniRuntimeDirWithFallbacks(baseDir, defaultMiniRuntimeExtraDirs)
}

// resolveMiniRuntimeDirWithFallbacks 按优先级返回一份可用的 Fixed Version 运行时目录，都没有回 ""：
//
//	a) <baseDir>\webview2-runtime.txt 里的首行（运行期本地覆盖，可写目录也可写 exe 全路径）；
//	b) <baseDir>\webview2-runtime（项目整体放在 D 盘时仍然自包含）；
//	c) extraDirs 里的共享安全目录（默认见 defaultMiniRuntimeExtraDirs）。
//
// 判据统一是「该目录下 msedgewebview2.exe 存在且不是目录」。抽成纯函数 + 显式 extraDirs
// 是为了单测能完全隔离，不去碰本机真实的 D:\TarkovWebView2Runtime。
func resolveMiniRuntimeDirWithFallbacks(baseDir string, extraDirs []string) string {
	if baseDir != "" {
		if data, err := os.ReadFile(filepath.Join(baseDir, miniRuntimeOverrideFile)); err == nil {
			line := strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
			if line != "" {
				// 允许直接写 exe 全路径：写到那个程度的人通常是从别处复制来的。
				if strings.EqualFold(filepath.Base(line), "msedgewebview2.exe") {
					if st, err := os.Stat(line); err == nil && !st.IsDir() {
						return filepath.Dir(line)
					}
				}
				if miniRuntimeDirUsable(line) {
					return line
				}
			}
		}
		if dir := filepath.Join(baseDir, "webview2-runtime"); miniRuntimeDirUsable(dir) {
			return dir
		}
	}
	for _, dir := range extraDirs {
		if miniRuntimeDirUsable(dir) {
			return dir
		}
	}
	return ""
}

// miniDataPaths 给出小地图进程依次尝试的 WebView2 用户数据目录。
//
// browserPath 是固定版运行时的目录（miniWebViewBrowserPath 的返回值）：
//   - 非空：第一候选是 browserPath + "-data"，即 D:\TarkovWebView2Runtime-data —— 与运行时
//     同处一块干净 ACL 分区，绝不落在桌面目录下面（桌面父目录会阻断 Chromium LPAC GPU
//     沙箱的逐级遍历）。后面才是 LOCALAPPDATA / 程序目录 / TEMP 的 fixed 备份。
//   - 为空（回落系统 Evergreen）：保持原有便携顺序 <exeDir> → %LOCALAPPDATA% → %TEMP%。
//
// 固定版（133）和系统 Evergreen（158）不能共用同一个数据目录：158 写过的高版本
// Profile 会被 133 判成「版本过高」直接建不出 WebView2 环境，所以两套目录名必须分开。
func miniDataPaths(browserPath string) []string {
	browserPath = strings.TrimRight(browserPath, `\/`)
	if browserPath != "" {
		paths := []string{browserPath + "-data"}
		if dir, err := os.UserCacheDir(); err == nil {
			paths = append(paths, filepath.Join(dir, "TarkovLocalMap", "webview2-mini-fixed"))
		}
		if exe, err := os.Executable(); err == nil {
			paths = append(paths, filepath.Join(filepath.Dir(exe), "webview2-mini-fixed-data"))
		}
		paths = append(paths, filepath.Join(os.TempDir(), "TarkovLocalMap-webview2-mini-fixed"))
		return paths
	}
	paths := make([]string, 0, 3)
	if exe, err := os.Executable(); err == nil {
		paths = append(paths, filepath.Join(filepath.Dir(exe), "webview2-mini-data"))
	}
	if dir, err := os.UserCacheDir(); err == nil {
		paths = append(paths, filepath.Join(dir, "TarkovLocalMap", "webview2-mini"))
	}
	paths = append(paths, filepath.Join(os.TempDir(), "TarkovLocalMap-webview2-mini"))
	return paths
}

// miniCompositionWin 是小地图的视觉托管窗口句柄载体：
// 视觉托管下页面收不到系统鼠标消息，得由 miniWindowWndProc 转发给它。
var miniCompositionWin webview.WebView

func createMiniWebview(dataPath, browserPath string) (win webview.WebView, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("webview2 初始化失败: %v", r)
		}
	}()
	win = webview.NewWithOptions(webview.WebViewOptions{
		AutoFocus: true,
		DataPath:  dataPath,
		// 固定版本运行时（见 miniWebViewBrowserPath）。为空时退回系统 Evergreen。
		BrowserPath: browserPath,
		WindowOptions: webview.WindowOptions{
			Title:  "塔科夫小地图",
			Width:  420,
			Height: 500,
			Center: true,
			// 无边框：叠在游戏画面上的小窗不能带系统标题栏。
			// 有标题栏时窗口顶部会多出约 32px 的浅色系统条（跟着主题走），正好压在
			// 页面自己的 #title 上面 —— 用户看到的就是"多出一层，连标题栏一起在闪"。
			Frameless: true,
			// 视觉托管（DirectComposition）：页面里的透明像素才会真的透出背后的游戏画面，
			// 且由 DWM 在合成层做 —— 零延迟、零截屏。窗口因此带 WS_EX_NOREDIRECTIONBITMAP，
			// 所以 mini_window.go **不能**再给顶层窗叠 WS_EX_LAYERED/LWA_ALPHA（两条合成
			// 路径互相打架，表现为整块变暗或画面消失）。
			Composition: true,
		},
	})
	if win == nil {
		return nil, fmt.Errorf("webview2 初始化失败，用户数据目录不可用: %s", dataPath)
	}
	// 页面（mini.html/app.css）里该透明的地方是真 alpha，控制器的默认底色必须先擦成
	// 全透明，否则页面透明像素透出的是 WebView2 自己的白底/深色底。
	// 两条路都走：
	//  1. SetTransparentBackground（ICoreWebView2Controller2.PutDefaultBackgroundColor）；
	//  2. SetTransparentBackgroundViaCDP（CDP Emulation.setDefaultBackgroundColorOverride）
	//     —— 渲染器随页面重建，只设 1 会在重新导航后失效（chromium.go 的
	//     NavigationCompleted 会重设，但首帧早于那次回调）。
	// 两者都只作用在这个进程/这个控制器上，主窗口完全不受影响。
	if c := webview.Chromium(win); c != nil {
		if err := c.SetTransparentBackground(); err != nil {
			logEvent("mini webview transparent background: %v", err)
		} else {
			logEvent("mini webview transparent background enabled")
		}
		if err := c.SetTransparentBackgroundViaCDP(); err != nil {
			logEvent("mini webview CDP transparent background: %v", err)
		} else {
			logEvent("mini webview CDP transparent background enabled")
		}
	} else {
		logEvent("mini webview transparent background: no chromium backend")
	}
	return win, nil
}

// RunMiniWindow 是小地图窗口进程的入口：开一个置顶窗口加载 /mini，主进程没了就自己退出。
func RunMiniWindow(base string) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			trace := fmt.Sprintf("%v\n%s", r, debug.Stack())
			logEvent("mini window failed: %s", trace)
			ok = false
		}
	}()
	base = strings.TrimRight(base, "/")
	if base == "" {
		return false
	}
	// 首帧白闪的双保险：环境变量让 WebView2 自己把默认底色起成全透明。
	// 只在本进程（--mini 子进程）里设，主窗口的 WebView2 已经在跑且读不到这份环境，
	// 所以绝不影响主窗口。控制器建好之后还会再走 SetTransparentBackground/ViaCDP。
	// 值必须是 0xAARRGGBB 形式（alpha 在最前）；0x00000000 = 全透明。
	_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "0x00000000")
	destroyOrphanWindows()
	edge.CompositionLog = func(msg string) { logEvent("composition: %s", msg) }
	var win webview.WebView
	var lastErr error
	usedPath := ""
	// 固定版运行时决定数据目录名（133 不能读 158 写的高版本 Profile），所以只算一次、
	// 同时喂给 miniDataPaths 和 createMiniWebview，两处不能各算一次。
	browserPath := miniWebViewBrowserPath()
	for _, dataPath := range miniDataPaths(browserPath) {
		if !dataPathWritable(dataPath) {
			lastErr = fmt.Errorf("用户数据目录不可写: %s", dataPath)
			continue
		}
		win, lastErr = createMiniWebview(dataPath, browserPath)
		if win != nil {
			usedPath = dataPath
			break
		}
	}
	if win == nil {
		logEvent("mini window not created: %v", lastErr)
		return false
	}

	hwnd := uintptr(win.Window())
	// 视觉托管下 WebView2 不再自己吃鼠标，窗口过程要把它转发进页面。
	// （windowed 模式下 CompositionReady() 为 false，鼠标走 WebView2 自己的子窗，
	// 转发的分支不会命中 —— 留着是给旧数据目录/旧运行时兼容。）
	miniCompositionWin = win
	// 这里**不再**调 excludeFromCapture：小地图不再对屏幕捕获隐身，录屏/串流里正常可见。
	if icon := iconFromAssets(32); icon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, icon)
	}
	if icon := iconFromAssets(16); icon != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, icon)
	}
	// 置顶：盖在游戏（无边框/窗口化）上面；独占全屏时任何窗口都盖不上去。
	// 位置：上次拖到哪儿就开在哪儿（mini-window.json 没记过位置就保持居中）。
	if st := LoadMiniWindowState(); hasMiniPosition(st) {
		x, y := clampMiniPosition(st, 0, 0)
		procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpShowWindow|swpNoActivate)
	} else {
		procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow|swpNoActivate)
	}
	logEvent("mini window hwnd=%d data=%s", hwnd, usedPath)

	win.Navigate(base + "/mini")
	go watchMainServer(base, win)
	// 透明：视觉托管 + 页面自己的 alpha（见 createMiniWebview 的 Composition:true）。
	// 这里只挂窗口子类化（接管 WM_ERASEBKGND / 转发鼠标）与子窗底色清刷，
	// **不**再给顶层窗加 WS_EX_LAYERED / LWA_ALPHA —— 带 WS_EX_NOREDIRECTIONBITMAP 的
	// 视觉托管窗再叠分层样式，两条合成路径会互相打架。
	// 必须在 win.Run() 之后：Run 才是消息循环，WebView2 的子窗是消息循环跑起来
	// 之后才异步建出来的；在它之前改样式，子窗会被重建、丢掉刚挂上的语义。
	// 所以挪进 goroutine（与热区轮询同一个，避免两处同时改窗口样式）。
	go func() {
		// 这条 goroutine 死掉不会带走进程，也不会有人再报错：initLayered 里的
		// NewProc/Call、状态循环里的页面请求，任何一处 panic 都会让它静默消失，
		// 用户看到的是"小地图开着但再也不跟随/不透明了"。兜住并留栈。
		defer func() {
			if r := recover(); r != nil {
				logEvent("mini window loop failed: %v\n%s", r, debug.Stack())
			}
		}()
		initLayered(hwnd)
		// 透明度/穿透跟着主进程的状态走（主进程是唯一写者），顺带挂 Ctrl+Alt+M。
		loopMiniWindowState(base, hwnd)
	}()
	win.Run()
	return true
}

// watchMainServer 让置顶小窗跟着主程序走：主进程退出后自己关掉，不留孤儿窗口。
//
// 关窗口要**定向**发 WM_CLOSE，不能只靠 win.Terminate()：Terminate 内部是
// PostQuitMessage，它投递的是「调用线程」的消息队列 —— 这里是探测用的 goroutine，
// 不是建窗口的那个 UI 线程，投出去的 WM_QUIT 永远没人取，小窗照旧活着。
// WM_CLOSE 走窗口自己的 wndproc：DestroyWindow → WM_DESTROY → PostQuitMessage，
// 三步都在 UI 线程上，Run() 才会真的返回。
func watchMainServer(base string, win webview.WebView) {
	client := &http.Client{Timeout: 2 * time.Second}
	fails := 0
	for {
		time.Sleep(3 * time.Second)
		res, err := client.Get(base + "/route")
		if err != nil {
			fails++
			if fails >= 3 {
				logEvent("mini window: main server gone, closing")
				if hwnd := uintptr(win.Window()); hwnd != 0 {
					procPostMessageW.Call(hwnd, wmClose, 0, 0)
				} else {
					// 拿不到句柄（窗口还没建出来）时退回原路径，总比什么都不做要好。
					win.Terminate()
				}
				return
			}
			continue
		}
		_ = res.Body.Close()
		fails = 0
	}
}

var (
	miniProcMu sync.Mutex
	miniProc   *os.Process
)

// ToggleMiniWindow 起/停置顶小窗进程，返回切换后「是否打开」。
// KillMiniProcess 在主程序退出时顺手杀掉小地图进程，省得它等探测超时才自己关。
func KillMiniProcess() {
	miniProcMu.Lock()
	proc := miniProc
	miniProc = nil
	miniProcMu.Unlock()
	if proc != nil {
		if err := proc.Kill(); err == nil {
			logEvent("mini window killed on exit pid=%d", proc.Pid)
		}
	}
}

func ToggleMiniWindow(base string) (bool, error) {
	miniProcMu.Lock()
	defer miniProcMu.Unlock()
	if miniProc != nil {
		proc := miniProc
		miniProc = nil
		if err := proc.Kill(); err != nil {
			return false, err
		}
		logEvent("mini window process killed pid=%d", proc.Pid)
		return false, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	cmd := exec.Command(exe, "--mini", base)
	// 不能用 SysProcAttr.HideWindow：STARTF_USESHOWWINDOW 会让子进程第一次 ShowWindow 被
	// 强制成 SW_HIDE，WebView2 控件创建在隐藏窗口上，之后即使强行显示也一直是白屏。
	// 本程序是 windowsgui，不设它也不会弹控制台窗口。
	if err := cmd.Start(); err != nil {
		return false, err
	}
	proc := cmd.Process
	miniProc = proc
	logEvent("mini window process started pid=%d", proc.Pid)
	go func() {
		_, _ = proc.Wait()
		miniProcMu.Lock()
		if miniProc == proc {
			miniProc = nil
		}
		miniProcMu.Unlock()
	}()
	return true, nil
}
