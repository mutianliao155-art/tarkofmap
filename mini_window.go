//go:build windows

package main

// 小地图窗口的透明度、鼠标穿透与位置。
//
// 做法是把窗口扩展样式改成 WS_EX_LAYERED（整窗按 alpha 混合）+ WS_EX_TRANSPARENT
// （鼠标消息穿透给底下的窗口）。WebView2 的子控件照旧渲染，只是合成时按透明度混、
// 点击不再落在这扇窗上，于是能当"贴在游戏画面上的一层"用。
//
// 穿透的代价是整扇窗收不到鼠标，连自己都拖不动。所以这里留了两条路：
//   1. 光标移到窗口标题栏那一条上时临时取消穿透 —— 想挪位置就把鼠标甩到标题栏拖；
//      光标一离开标题栏，穿透自动恢复。用 GetCursorPos 轮询判断，不需要窗口收到消息。
//   2. Ctrl+Alt+M 全局切换穿透 / 可操作（穿透时键盘是唯一的出口）。
// 窗口位置跟着存进 mini-window.json，下次开在原来的地方。
//
// 状态文件主进程是唯一的写者：页面和热键都 POST 给主进程，小地图进程轮询再应用。
// 两个进程各写一份会互相覆盖。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
)

const (
	gwlExStyle      = ^uintptr(19) // -20（GWL_EXSTYLE）在 uintptr 下的补码
	gwlStyle        = ^uintptr(15) // -16（GWL_STYLE）
	wsChild         = 0x40000000
	wsPopup         = 0x80000000
	wsExLayered     = 0x00080000
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020

	// 鼠标消息：视觉托管下要自己转发给页面（值同时是 COREWEBVIEW2_MOUSE_EVENT_KIND）。
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmRButtonDown   = 0x0204
	wmMouseWheel    = 0x020A
	wmMouseHWheel   = 0x020E

	lwaAlpha          = 0x00000002
	lwaColorKey       = 0x00000001

	// 客户区那一层是透明的：WebView2 放掉自己 wait-for-background 的刷子后，
	// 页面里的透明像素就真的透出桌面/游戏。剩下的问题是分层窗口（WS_EX_LAYERED）
	// + SetLayeredWindowAttributes 会把整窗按同一个 alpha 混，页面再透明也没用。
	// 所以整窗 alpha 固定成全不透明（仅充当"分层窗口"开关），
	// 用户看到的不透明度改由页面自己给地图面板上色时算进颜色 alpha（见 mapAlpha）。
	lwaAlphaConst     = 0x00000001
	miniToolbarClient = 27 // mini.html #bar 的高度（CSS 像素），客户区底部这一条不参与不透明度
	miniTitleCSS      = 22 // mini.html #title 的高度（CSS 像素），客户区顶部这一条同样不参与不透明度

	miniOpacityMin = 0.05
	miniOpacityMax = 1.0

	smCxScreen  = 0
	smCyScreen  = 1
	smCyCaption = 4
	smCyFrame   = 33 // SM_CYFRAME = 33；32 是 SM_CXFRAME（横向边框），取错会把纵向边框算成横向的厚度
)

var (
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = user32.NewProc("SetWindowLongPtrW")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procSetClassLongPtrW           = user32.NewProc("SetClassLongPtrW")
	procInvalidateRect             = user32.NewProc("InvalidateRect")
	procEnumChildWindows           = user32.NewProc("EnumChildWindows")
	procUpdateWindow               = user32.NewProc("UpdateWindow")
)

// 用到的 Win32 过程。GetCursorPos / GetSystemMetrics / SetWindowPos / EnumWindows
// / GetClassNameW 在 ui_windows.go 已经声明过，直接用。
var (
	procCallWindowProcW  = user32.NewProc("CallWindowProcW")
	procScreenToClient   = user32.NewProc("ScreenToClient")
	procRedrawWindow     = user32.NewProc("RedrawWindow")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procGetClassLongPtrW = user32.NewProc("GetClassLongPtrW")
	procGetDC            = user32.NewProc("GetDC")
	procReleaseDC        = user32.NewProc("ReleaseDC")
	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procFillRect         = user32.NewProc("FillRect")
)

// 逐像素透明这条路（UpdateLayeredWindow）要用到的过程，单独一组：
// 只有小窗进程里真的去抓帧时才调，主进程不会碰。
var (
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procPrintWindow         = user32.NewProc("PrintWindow")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	// GetObjectW 是 gdi32 的导出（user32 里没有同名函数，NewProc 在这里是 LazyProc，
	// 直到 Call 才 mustFind，找不到就 panic —— 那会把整个 tick 循环炸掉）。
	procGetObjectW = gdi32.NewProc("GetObjectW")
	procSelectObject        = gdi32.NewProc("SelectObject")
	// procDeleteDC 在 gamma.go 里已经声明过（gamma 校正也要用），这里直接复用。
	procGetDIBits     = gdi32.NewProc("GetDIBits")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procAlphaBlend          = gdi32.NewProc("GdiAlphaBlend")
	procGetDeviceCaps       = gdi32.NewProc("GetDeviceCaps")
	procGetAncestor         = user32.NewProc("GetAncestor")
	// GetDpiForWindow / GetDpiForSystem 用来把页面里的 CSS 像素（标题条 22px、
	// 底栏 27px）换算成窗口物理像素。Win10 1607 以前没有这两个导出，
	// NewProc 不会 panic，Call 会返回 err —— 调用方只看返回值即可。
	procGetDpiForWindow = user32.NewProc("GetDpiForWindow")
	procGetDpiForSystem = user32.NewProc("GetDpiForSystem")
	// RtlZeroMemory 只用来整块清 DIB 像素内存，省一次 Go 侧切片遍历。
	procRtlZeroMemory = ntdll.NewProc("RtlZeroMemory"))

const (
	ulwAlpha        = 0x00000002
	acSrcAlpha      = 0x00000001
	acSrcOver       = 0x00000000
	biRGB           = 0
	dibRGBColors    = 0
	pwRenderFull    = 0x00000002
	srccopy         = 0x00CC0020
	gaRoot          = 2
	gaParent        = 1
	layeredPollTick = 4 // 每 N 个状态 tick 抓一帧（tick 间隔 50ms 上下）
)

// layeredBlend 是 BLENDFUNCTION，UpdateLayeredWindow 要它的指针。
type layeredBlend struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

// bitmapInfoHeader 只用到 BITMAPINFOHEADER 那一截，后面颜色表按需补 3 个 DWORD。
type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

// 抓帧用的那块离屏 DIB：CreateDIBSection 之后 bits 指向可写的 32 位像素。
// bits 直接存成 *byte 而不是 uintptr：DIB 内存本就在 Go 堆之外，用指针包住
// 之后切片只是 unsafe.Slice(bits, n)，不必再从 uintptr 反推 Pointer。
type layeredSurface struct {
	dc        uintptr
	bmp       uintptr
	bits      *byte
	width     int32
	height    int32
	prevBmp   uintptr
	dibBits   uint32 // GetObject(DIBSECTION).dsBm.bmBitsPixel，ULW 会校验它是否 32
	dibPlanes uint32 // .dsBm.bmPlanes
	brushed   bool   // 已把整块上成透明
	supported bool   // 第一次失败就不再尝试
}

// dibSection 是 GetObject(bmp, DIBSECTION) 关心的前几个字段：
// BITMAP(18 字节) → dsBmih → dsBitfields[3] → dshSection → dsOffset。
// 只读 bm 的 6 字节（字符，对应 Windows 上 BYTE 布局：bmType/Width/Height/
// WidthBytes/Planes/BitCount）和后面的头尺寸即可判断位深。
type dibSectionObj struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
}

// dibDepthOf 读回位图的位深 / 平面数，用来确认 ULW 看到的确实是 32bpp。
func dibDepthOf(bmp uintptr) (bits uint32, planes uint32) {
	var obj dibSectionObj
	ok, _, _ := procGetObjectW.Call(bmp, unsafe.Sizeof(obj), uintptr(unsafe.Pointer(&obj)))
	if ok == 0 {
		return 0, 0
	}
	return uint32(obj.BmBitsPixel), uint32(obj.BmPlanes)
}

// RedrawWindow 的 flag：重画 = 重算无效区 + 擦背景 + 连带子窗。
const (
	rdwInvalidate  = 0x0001
	rdwErase       = 0x0004
	rdwAllChildren = 0x0080
)

// webviewCanvasClassPrefix 是 Edge 渲染画布的窗口类名前缀。
const webviewCanvasClassPrefix = "Chrome_WidgetWin_"

// 自己用到的窗口消息号。w32 是依赖包的 internal 包，项目侧不引入。
const (
	wmEraseBkgnd = 0x0014
	wmNCHitTest  = 0x0084        // 鼠标落点归谁：只有答 HTCAPTION 才能让系统帮我们拖窗口
	wmMiniPatch  = 0x8000 + 0x4B // 自绘补丁准备就绪后让窗口重画一次
	// wmMiniDrag 由主进程转发页面的标题条拖动：wParam=dx、lParam=dy（int32）。
	//
	// 为什么要走这条路：窗口是 WS_POPUP 无边框，整个客户区被 WebView2 的子窗
	// 盖满，WM_NCHITTEST 根本轮不到父窗口回答，HTCAPTION 永远不会生效（实测：
	// 按住标题条拖，窗口一动不动，app.log 里也没有 `mini window moved`）。
	// 所以整窗移动由页面自己算位移，交主进程 PostMessage 到这里执行。
	wmMiniDrag = 0x8000 + 0x4C
)

// WM_NCHITTEST 的返回值。非客户区（标题栏/边框）默认由系统处理拖动和缩放，
// 客户区（HTCLIENT）留给页面自己画和收点击。
const (
	htClient  = 1
	htCaption = 2
)

// 地图面板底色，与 mini.html 里 #inner svg 的 rgba(18,29,35) 对齐。
// 整窗 alpha 已固定不透明，面板浓淡只能画在这一层上。
const (
	miniPanelR = 18
	miniPanelG = 29
	miniPanelB = 35
)

// gclpHbrBackground = -10（GCLP_HBRBACKGROUND）在 uintptr 下的补码：^uintptr(9)。
// 注意不是 -16：-16 是 GCLP_HMODULE，拿它去 SetClassLongPtr 改的是"模块句柄"那一格，
// 背景刷子一位都不动（返回值也恒为 0），子窗照旧自己刷底色 —— 留白永远透不出来。
const gclpHbrBackground = ^uintptr(9)

// gwlWndProc = -4（GWL_WNDPROC）在 uintptr 下的补码，用来子类化窗口。
const gwlWndProc = ^uintptr(3)

// errClassAlreadyExists：RegisterClassExW 撞类名时 GetLastError 的返回值。
const errClassAlreadyExists = 1410

// 常量：子类化后自己给窗口发一条消息，让重画走一遍新的窗口过程。
const miniWindowWatcherReady = wmMiniPatch

// webviewBkgCleared 表示"给 WebView2 去掉底色"这件事至少跑过一次。
var webviewBkgCleared bool

// WebView2 子窗是异步补出来的，每轮重扫后记一份统计，值变了才写日志。
var (
	webviewPatched         bool
	webviewPatchedCount    int
	webviewPatchedCanvases int
	webviewPatchedBrushes  int
)

// ── 回调函数槽位：这是小地图「开一会儿就自己没了」的真正死因 ──────────────
//
// Go 的 syscall.NewCallback 不是"随便建"：它在 runtime 里占一个全局槽位，上限
// cb_max = 2000（runtime/zcallback_windows.go），用完直接
//
//	fatal error: too many callback functions
//
// 这是 throw，不是 panic —— recover() 抓不到，进程当场消失、日志一行都不留
// （所以 app.log 里只有 "mini window process started"，从来没有 failed / gone）。
//
// 旧代码在两条高频路径里现建现丢闭包，闭包捕获了变量 → 每个闭包都是不同的
// funcval → NewCallback 的 key 不同 → 每次都吃一个新槽位：
//   mini_window.go wakeMiniWebview()        —— 每 tick%4（≈160ms）一次
//   mini_window.go flagNoHitRediscover()    —— 递归里每个子窗一次
// 小地图开着 ≈ 7 分钟就把 2000 个吃完，与日志里「开 10 分钟内必换个新 pid」
// 完全对上（23:06/23:17/23:31/23:37 四个 pid，每段都不超过 15 分钟）。
//
// 修法：闭包在包初始化时只建一次，用包级变量承接捕获值。两个回调各有自己的
// 参数，不能共用一个（否则并发扫描会互相踩），所以各留一个。
var (
	// enumChildMu 串行化「设置工作区 → EnumChildWindows → 收工」这一段，
	// 防止两个调用方（wakeMiniWebview 与别的扫描）互相覆盖工作区。
	// 注意：回调指针本身由 enumChildOnce 的 sync.Once 管，不能再借这把锁，
	// 否则 outer 已经持锁时进去就是自己锁自己。
	enumChildMu      sync.Mutex
	enumChildFn      func(uintptr) uintptr
	enumChildWrapped uintptr // 只建一次的回调指针
	enumChildInit    sync.Once

	// walkMu 同理，给 flagNoHitRediscover 的逐层枚举用。
	walkMu      sync.Mutex
	walkFn      func(uintptr) uintptr
	walkWrapped uintptr
	walkInit    sync.Once
)

// enumChildOnce 把 enumChildFn 包成 C 可调回调；整个进程只调一次 NewCallback。
func enumChildOnce() uintptr {
	enumChildInit.Do(func() {
		enumChildWrapped = syscall.NewCallback(func(child, _ uintptr) uintptr {
			if enumChildFn == nil {
				return 1
			}
			return enumChildFn(child)
		})
	})
	return enumChildWrapped
}

// walkOnce 同 enumChildOnce，供 flagNoHitRediscover 的逐层枚举用。
func walkOnce() uintptr {
	walkInit.Do(func() {
		walkWrapped = syscall.NewCallback(func(child, _ uintptr) uintptr {
			if walkFn == nil {
				return 1
			}
			return walkFn(child)
		})
	})
	return walkWrapped
}

// miniWindowProc 子类化后要回链的原始窗口过程。
var miniWindowProc uintptr

// miniWindowSubclassed 保证 GWL_WNDPROC 只替换一次（重复替换会自己套自己）。
var miniWindowSubclassed bool

// miniWindowPrevProc 是子类化之前的原窗口过程，未知消息全部回链给它。
var miniWindowPrevProc uintptr

// 子类化回调跑在窗口线程上；打补丁失败就停手，别每次重画都试一遍。
var (
	miniPatchMu   sync.Mutex
	miniPatchDone bool
)

// miniLayeredEngine 是小窗进程里那块离屏 DIB（每秒最多重建一次，见 engineLayeredFrame）。
var miniLayeredEngine *layeredSurface

// miniLayeredOn 表示已经切到 UpdateLayeredWindow 逐像素合成。
// 一旦打开，applyMiniWindowState 不能再把整窗 alpha 设回 255 —— 那一步会
// 让系统重新按"整窗一个 alpha"合成，等于把逐像素结果盖掉。
var miniLayeredOn bool

// miniAlpha 是整窗不透明度，0.25 ~ 1，由滑块（miniWindowState.Opacity）驱动。
// punchSentinel 每帧把非透明像素的 alpha 乘上它，所以整扇小窗（地图、工具栏、
// 文字）会一起变淡；页面自己的 --map-alpha 只管地图底色，两层相乘。
// 拖滑块时主循环每轮都会重算一次，不需要额外通知。
var miniAlpha float64 = 1

type miniWindowState struct {
	Opacity      float64 `json:"opacity"`      // 0.25 ~ 1
	ClickThrough bool    `json:"clickThrough"` // true = 鼠标穿透（默认）
	X            int     `json:"x,omitempty"`  // 窗口左上角，0 表示还没拖过（用居中）
	Y            int     `json:"y,omitempty"`
	// Capture 是调试开关：true 时窗口临时取消"对捕获隐身"，好让外部截图核对页面画成什么样
	// （此时后台抓帧会拿到窗口自己，所以主进程同时把 /mini/backdrop.jpg 关掉，页面停在最后一帧）。
	Capture bool `json:"capture,omitempty"`
}

// 默认走"实心"（Capture=true）：串流/远控/截图里也一定看得见。
// 本机直连屏幕想玩真透明，点小地图标题栏的「透明/实心」按钮切过去即可（写回 mini-window.json）。
var defaultMiniWindowState = miniWindowState{Opacity: 0.92, ClickThrough: true, Capture: false}

var miniState struct {
	sync.Mutex
	value miniWindowState
	set   bool
}

func miniStatePath() string {
	if exeFolder == "" {
		return "mini-window.json"
	}
	return filepath.Join(exeFolder, "mini-window.json")
}

func loadMiniWindowState() miniWindowState {
	miniState.Lock()
	defer miniState.Unlock()
	if miniState.set {
		return miniState.value
	}
	st := defaultMiniWindowState
	if data, err := os.ReadFile(miniStatePath()); err == nil && json.Valid(data) {
		var stored miniWindowState
		if json.Unmarshal(data, &stored) == nil {
			st = stored
		}
	}
	st.Opacity = clampRange(st.Opacity, miniOpacityMin, miniOpacityMax)
	miniState.value, miniState.set = st, true
	return st
}

func saveMiniWindowState(st miniWindowState) (miniWindowState, error) {
	st.Opacity = clampRange(st.Opacity, miniOpacityMin, miniOpacityMax)
	miniState.Lock()
	miniState.value, miniState.set = st, true
	miniState.Unlock()
	if exeFolder == "" {
		return st, nil
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return st, err
	}
	// 拖动热路径：每秒十几次，走不带 fsync 的变体（丢的只是"最后一次位置"）。
	return st, writeFileAtomicNoSync(miniStatePath(), data)
}

// mergeMiniWindowState 把请求里带了的那几项盖到现有状态上。
// 页面只改透明度、热键只改穿透、拖动只改位置，各自只发自己那一段，
// 缺项保持原值 —— 否则"只改穿透"会把透明度一起拉回默认。
func mergeMiniWindowState(cur miniWindowState, opacity *float64, clickThrough *bool, x, y *int, capture ...*bool) miniWindowState {
	next := cur
	if len(capture) > 0 && capture[0] != nil {
		next.Capture = *capture[0]
	}
	if opacity != nil {
		next.Opacity = *opacity
	}
	if clickThrough != nil {
		next.ClickThrough = *clickThrough
	}
	if x != nil {
		next.X = *x
	}
	if y != nil {
		next.Y = *y
	}
	return next
}

// mapAlpha 把"不透明度"换算成给页面用的数：0.25~1 只影响地图面板，不影响工具栏。
// 页面拿它画底色（#inner svg 的 background 用 rgba，alpha 就是它），
// 这样窗口是真透明、面板才是半透明的，不会连留白和工具栏一起变亮变暗。
func mapAlpha(opacity float64) float64 {
	return clampRange(opacity, miniOpacityMin, miniOpacityMax)
}

// enableWebviewTransparency 尽量让 WebView2 自己的底不挡住页面透明像素。
//
// 分层窗口 + 页面透明只能解决"窗口客户区"这一层：WebView2 的 host 控件默认自己
// 画一块不透明底（白/浅灰），页面里再透明也被它盖住。go-webview2 没暴露
// Controller2（put_DefaultBackgroundColor 才是一劳永逸的办法），所以这里逐个子窗
// 硬清：先把 class brush 置 NULL，扫清单个窗口 brush，把它们全刷掉。
// 做不到时页面仍然会显示成深色板 —— 不会崩，只是透明程度取决于 WebView2 版本。
//
// 关键：WebView2 是异步建子窗的，第一次调用时画布往往还没出来，
// 所以这里不能"只做一次就收工"。改成可重入：每次都重扫，
// 只在子窗数/画布数/刷子数发生变化时写日志，避免 40ms 一条把日志刷爆。
func enableWebviewTransparency(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	webviewBkgCleared = true
	count, canvases, brushed := wakeMiniWebview(hwnd)
	if !webviewPatched || count != webviewPatchedCount || canvases != webviewPatchedCanvases || brushed != webviewPatchedBrushes {
		webviewPatched = true
		webviewPatchedCount, webviewPatchedCanvases, webviewPatchedBrushes = count, canvases, brushed
		logEvent("mini webview transparency pass, child windows=%d canvases=%d brushes=%d", count, canvases, brushed)
	}
}

// wakeMiniWebview 走一遍 WebView2 的子窗：清 class brush + 单个窗口 brush，
// 再把它自己的红校正打开。wmeRedraw 也用来补后续新出现的子窗。
func wakeMiniWebview(hwnd uintptr) (count, canvases, brushed int) {
	if hwnd == 0 {
		return
	}
	// 回调只建一次（见 enumChildOnce），捕获值走包级变量。
	//
	// 锁必须一直持有到 EnumChildWindows 返回：回调是**同步**在枚举过程中被调的，
	// 提前解锁等于把工作区（enumChildFn / 计数变量）交给别人覆盖 —— 另一个调用方
	// 进来重设 enumChildFn 时，本轮枚举还在跑，回调里数到的 count/canvases 就串了。
	enumChildMu.Lock()
	defer enumChildMu.Unlock()
	enumChildFn = func(child uintptr) uintptr {
		name := make([]uint16, 256)
		n, _, _ := procGetClassNameW.Call(child, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		cls := syscall.UTF16ToString(name[:n])
		isCanvas := len(cls) >= len(webviewCanvasClassPrefix) && cls[:len(webviewCanvasClassPrefix)] == webviewCanvasClassPrefix
		// 背景刷子置空：子窗不再自己刷底色，父窗画什么就透出什么。
		// class brush 是"类共享"的，不能 DeleteObject；只统计有多少个类自带底色。
		oldBrush, _, _ := procSetClassLongPtrW.Call(child, gclpHbrBackground, 0)
		if oldBrush != 0 {
			brushed++
		}
		// 只在真的清掉了 class brush 时才强制重绘：那一刻子窗底色语义变了，
		// 不重画会留下旧底色。没清到 brush 就说明这个子窗早就处理过了，
		// 每 160ms 再 Invalidate+RedrawWindow(rdwErase|rdwAllChildren) 等于
		// 反复把整棵子树擦掉重画，表现出来就是一直闪。
		if oldBrush != 0 {
			procInvalidateRect.Call(child, 0, 1)
			procRedrawWindow.Call(child, 0, 0, rdwInvalidate|rdwErase|rdwAllChildren)
		}
		if isCanvas {
			canvases++
		}
		count++
		return 1
	}
	cb := enumChildOnce()

	procEnumChildWindows.Call(hwnd, cb, 0)
	return count, canvases, brushed
}

// ── 逐像素透明：UpdateLayeredWindow ────────────────────────────────────────
//
// 为什么非得走这条路：
//   WebView2 的合成面是"不透明的一张画"。Controller2 的
//   put_DefaultBackgroundColor(0,0,0,0) 只让控件不刷底色，它交出去的合成结果
//   的像素仍然没有 alpha；而 SetLayeredWindowAttributes 的 alpha 是"整窗一个值"，
//   DWM 拿不到每像素 alpha，页面留白处最终就被父窗 WM_ERASEBKGND 擦的那块面板色填满
//   —— 表现出来就是一块半透明板，永远透不出游戏画面。
//
// 所以换一条路：把窗口整张内容先抓进 32 位 DIB，再按像素 alpha 交给 UpdateLayeredWindow。
// 页面画过的地方是实色，页面没画的地方 alpha=0，DWM 才会真的按像素混合。
//
// 代价：每帧一次 CPU 拷贝。所以只在开着小窗时按 layeredPollTick 抽帧，且尺寸变了才重建 DIB。

// initLayered 给窗口挂上分层标记，并把合成方式交给 UpdateLayeredWindow。
// 必须在 SetLayeredWindowAttributes 之后再调 —— 两种方式互斥，后设置的赢。
func initLayered(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	// 子类化要早于任何绘制：WM_ERASEBKGND 若还是原过程在擦，每帧都会先被一块
	// 面板色填满再被覆盖，浪费且会闪。
	installMiniWindowProc(hwnd)
	// 子窗清刷这里先跑一次，后面 loopMiniWindowState 每轮还会重扫（WebView2 异步建窗）。
	enableWebviewTransparency(hwnd)
	// 色键模式：运行时的视觉托管/DComp 合成的底色恒不透明（158 回归），
	// 换成"窗口分层 + 把页面底色的纯白当透明色键"，让游戏从留白处透出来。
	// 只有带重定向表面的 windows 模式窗口才吃 LWA_COLORKEY，所以这里要求非视觉托管。
	if miniColorKey {
		setColorKeyMode(hwnd)
		logEvent("mini color key mode: key=#FFFFFF")
		return
	}
	if miniNativeComposite {
		// 交给 WebView2 自己的 DComp 合成：真实像素、页面自带的 #title/#bar 实色、
		// rgba(18,29,35,--map-alpha) 的面板底，全都不用我们抓帧去猜。
		logEvent("mini native composite mode: skip capture/layered frames")
		return
	}
	setLayeredPaintMode(hwnd)
	// 先按窗口当前大小兜一帧，避免切换瞬间露黑底。
	if engineLayeredFrame(hwnd) {
		miniLayeredOn = true
	} else {
		logEvent("mini layered window: capture failed, keep window alpha path")
	}
}

// miniNativeComposite 走 WebView2 原生合成（推荐）。
//
// 为什么必须有这个开关：WebView2 自己会挂 WS_EX_LAYERED 并用
// UpdateLayeredWindowIndirect 把 DComp 的合成结果推进宿主窗。我们那条
// PrintWindow→UpdateLayeredWindow 的快照链路也在往**同一个**分层面推帧，
// 两边每 160ms 交替覆盖，表现出来就是"小地图背后多出一层（连标题栏一起）
// 在闪"——抓到的那层盖上时界面发灰，WebView2 那层盖上时恢复正常。
// 关掉抓帧，窗口只保留页面的真实渲染，闪烁从根上消失。
var miniNativeComposite = true

// miniColorKey 用窗口色键（LWA_COLORKEY）把页面底色的纯白当透明色。
// 背景：WebView2 运行时 158 起，视觉托管与 windowed 两种形态的合成底色都是
// 不透明的（跟随主题，亮色=纯白），put_DefaultBackgroundColor(A=0) 与 CDP
// Emulation.setDefaultBackgroundColorOverride 都被忽略（微软 issue #5752）。
// 页面自己怎么调 alpha 都混在这块白底上，于是滑块越淡越白。
// 色键是唯一能让"留白真透明、线保持原色"的路子：它要求窗口是 LAYERED 且
// **有重定向表面**，所以这条路径下必须关闭视觉托管（Composition: false）。
var miniColorKey = false

// setColorKeyMode 把窗口设成分层 + 白色透明色键。
// 与 UpdateLayeredWindow 互斥（调过 SetLayeredWindowAttributes 后 ULW 会失败），
// 所以这条路径下不能再走 engineLayeredFrame / punchSentinel。
func setColorKeyMode(hwnd uintptr) {
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	next := ex | uintptr(wsExLayered)
	if next != ex {
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), next)
	}
	// COLORREF 是 0x00BBGGRR，纯白就是 0x00FFFFFF；bAlpha 只在 LWA_ALPHA 生效时有用。
	procSetLayeredWindowAttributes.Call(hwnd, 0x00FFFFFF, 255, uintptr(lwaColorKey))
}


// ensureLayeredSurface 按需要重建 DIB。返回 nil 表示这条路在这台机器上不可用。
func ensureLayeredSurface(eng *layeredSurface, dc uintptr, w, h int32) *layeredSurface {
	if eng != nil && eng.supported && eng.width == w && eng.height == h {
		return eng
	}
	if eng != nil && !eng.supported {
		return nil
	}
	if eng == nil {
		eng = &layeredSurface{}
	}
	if eng.dc != 0 {
		if eng.prevBmp != 0 {
			procSelectObject.Call(eng.dc, eng.prevBmp)
		}
		if eng.bmp != 0 {
			procDeleteObject.Call(eng.bmp)
		}
		procDeleteDC.Call(eng.dc)
	}
	eng.dc, eng.bmp, eng.bits, eng.prevBmp = 0, 0, nil, 0
	eng.width, eng.height, eng.brushed = 0, 0, false

	memDC, _, _ := procCreateCompatibleDC.Call(dc)
	if memDC == 0 {
		eng.supported = false
		return nil
	}
	var bi struct {
		bitmapInfoHeader
		Colors [3]uint32
	}
	bi.BiSize = 40
	bi.BiWidth = w
	bi.BiHeight = -h // 负高度 = 自上而下，和窗口坐标一致
	bi.BiPlanes = 1
	bi.BiBitCount = 32
	// 必须是 BI_RGB：UpdateLayeredWindow 的约定是"32bpp 的 BI_RGB 区段，alpha 在
	// 每像素第 4 字节"。写成 BI_BITFIELDS 反而会被判非法而整帧拒收。
	bi.BiCompression = biRGB
	bmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&eng.bits)), 0, 0)
	if bmp == 0 || eng.bits == nil {
		procDeleteDC.Call(memDC)
		eng.supported = false
		return nil
	}
	prev, _, _ := procSelectObject.Call(memDC, bmp)
	eng.dc, eng.bmp, eng.prevBmp = memDC, bmp, prev
	eng.dibBits, eng.dibPlanes = dibDepthOf(bmp)
	eng.width, eng.height = w, h
	eng.supported = true
	return eng
}

// clearLayeredSurface 把整块 DIB 清成全透明（BGRA 全 0）。
func clearLayeredSurface(eng *layeredSurface) {
	if eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return
	}
	// DIB 的像素内存是 CreateDIBSection 分出来的，不属于 Go 堆；整块清 0
	// 就是在给每个像素写 A=0（BGRA 全透明）。
	procRtlZeroMemory.Call(uintptr(unsafe.Pointer(eng.bits)), uintptr(int(eng.width)*int(eng.height)*4))
	eng.brushed = true
}

// captureIntoSurface 把 hwnd 窗口内容画进 DIB。
//
// 优先 PW_RENDERFULLCONTENT（WebView2 这种自绘子窗只有带这个 flag 才会被画出来），
// 不行再退回普通 PrintWindow，再不行用 BitBlt 抢屏。三种方式拿到的都是不透明像素，
// 页面留白处会被画成黑洞，所以下面还有一步"认出底色再捅成透明"。
//
// 关键：抓帧**不能**直接画进 eng.dc —— eng.dc 就是马上要交给 UpdateLayeredWindow
// 的那块 DIB，PrintWindow 的矩形填充会把哨兵色整块盖掉（哨兵只在被覆盖处才看得见，
// 盖掉之后就一个哨兵像素都认不出来，透明区永远是 0）。所以先建一块同尺寸的
// 离屏哨兵 DC：先刷哨兵色，再让 PrintWindow 往上画，画完按行连同 alpha 一起搬进 eng。
var captureDC struct {
	dc    uintptr
	bmp   uintptr
	prev  uintptr
	bits  *byte
	w, h  int32
}

func ensureCaptureDC(w, h int32) bool {
	if captureDC.dc != 0 && captureDC.w == w && captureDC.h == h {
		return true
	}
	clearCaptureDC()
	memDC, _, _ := procCreateCompatibleDC.Call(0)
	if memDC == 0 {
		return false
	}
	var bi struct {
		bitmapInfoHeader
		Colors [3]uint32
	}
	bi.BiSize = 40
	bi.BiWidth = w
	bi.BiHeight = -h
	bi.BiPlanes = 1
	bi.BiBitCount = 32
	bi.BiCompression = biRGB
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		procDeleteDC.Call(memDC)
		return false
	}
	prev, _, _ := procSelectObject.Call(memDC, bmp)
	captureDC = struct {
		dc    uintptr
		bmp   uintptr
		prev  uintptr
		bits  *byte
		w, h  int32
	}{memDC, bmp, prev, (*byte)(bits), w, h}
	return true
}

func clearCaptureDC() {
	if captureDC.dc == 0 {
		return
	}
	if captureDC.prev != 0 {
		procSelectObject.Call(captureDC.dc, captureDC.prev)
	}
	if captureDC.bmp != 0 {
		procDeleteObject.Call(captureDC.bmp)
	}
	procDeleteDC.Call(captureDC.dc)
	captureDC = struct {
		dc    uintptr
		bmp   uintptr
		prev  uintptr
		bits  *byte
		w, h  int32
	}{}
}

// alphaSourceDC 记录最近一次真正成功的 "flatten" 回读 DC（含树形窗口被压平的结果）。
// 用于下一帧抓帧失败时重投上一帧，避免整帧丢掉变成透明/空白闪一下。
var alphaSourceDC uintptr

// blitCaptureIntoSurface 把 captureDC 的像素搬进提交用的 eng。
//
// 用 BitBlt(SRCCOPY)：源和目标都是 32bpp DIB 段，SRCCOPY 会把颜色三个字节
// 原样拷过来。以前用 AlphaBlend 是想"把源 alpha 合过去"，但 PrintWindow 产出的
// 源 alpha 恒为 255（实测 `mini capture alpha: clear 0/210000`），AlphaBlend 之后
// 目标 DIB 的 RGB 也会被 AC_SRC_ALPHA 的预乘语义搅坏：实测最终 DIB 上一个
// #121D23 都认不出来（`transparent px 0/210000`），整窗退化成不透明板。
// 现在 alpha 字节一律由 punchSentinel 重写，搬像素只要求 RGB 准确。
func blitCaptureIntoSurface(eng *layeredSurface) bool {
	if eng == nil || eng.dc == 0 || captureDC.dc == 0 {
		return false
	}
	if captureDC.w != eng.width || captureDC.h != eng.height {
		return false
	}
	ok, _, _ := procBitBlt.Call(eng.dc, 0, 0, uintptr(eng.width), uintptr(eng.height),
		captureDC.dc, 0, 0, srccopy)
	return ok != 0
}

func captureIntoSurface(hwnd uintptr, eng *layeredSurface) bool {
	if eng == nil || eng.dc == 0 {
		return false
	}
	// 先把离屏 DC 刷成哨兵色，PrintWindow 只覆盖有内容的区域，露出来的就是留白。
	if !ensureCaptureDC(eng.width, eng.height) {
		logEvent("mini capture: ensureCaptureDC failed (%dx%d)", eng.width, eng.height)
		return false
	}
	fillCaptureDC(sentinelR, sentinelG, sentinelB)
	target := captureDC.dc
	ok, _, _ := procPrintWindow.Call(hwnd, target, pwRenderFull)
	if ok == 0 {
		fillCaptureDC(sentinelR, sentinelG, sentinelB)
		ok, _, _ = procPrintWindow.Call(hwnd, target, 0)
	}
	if ok == 0 {
		// 兜底：从屏幕 DC 直接把窗口区域拷过来。这条路拿到的是屏幕上真实的合成结果，
		// 没有哨兵，所以不留透明区——至少画面是对的。
		if screen, _, _ := procGetDC.Call(0); screen != 0 {
			defer procReleaseDC.Call(0, screen)
			var r winRect
			if got, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); got != 0 {
				x, y := int32(r.Left), int32(r.Top)
				if blt, _, _ := procBitBlt.Call(target, 0, 0, uintptr(eng.width), uintptr(eng.height), screen, uintptr(x), uintptr(y), srccopy); blt != 0 {
					ok = 1
				}
			}
		}
	}
	if ok != 0 {
		// 整块搬进提交用的 DIB（SRCCOPY 连 alpha 字节一起搬，哨兵和页面像素都在）。
		// 抓帧本身就是"这一帧成功"的判据：PrintWindow 成功即返回 true，
		// 不能再依赖 blit 结果（AlphaBlend 在 32bpp 源 alpha 全 255 时也恒成功，
		// 但早期版本会被这里误判成整帧失败）。
		blitCaptureIntoSurface(eng)
	}
	// 压平补帧（flattenForAlpha）会把整帧盖成 WebView2 抓帧的白底
	// （实测 `patched 210000/210000 px`，全帧变白 → 用户看到一层白蒙版在背后闪），
	// 所以它不参与合成，只留作诊断函数。
	if ok == 0 {
		return false
	}
	if !captureDiagLogged && captureDC.bits != nil {
		captureDiagLogged = true
		// 抓完立刻数一遍哨兵色：>0 说明 PrintWindow 只画了有内容的区域，
		// ==0 说明它把整帧都盖了（WebView2 常见），后面只能靠颜色推断留白。
		w := captureDC.w * captureDC.h * 4
		px := unsafe.Slice(captureDC.bits, int(w))
		sent := 0
		for i := 0; i+3 < len(px); i += 4 {
			if px[i] == sentinelB && px[i+1] == sentinelG && px[i+2] == sentinelR {
				sent++
			}
		}
			// 前 3 个采样点的 BGRA：看清 WebView2 把"透明留白"拍成了什么颜色。
		sample := ""
		for _, i := range []int{0, 4 * 210, 4 * 105000} {
			if i+3 < len(px) {
				sample += fmt.Sprintf(" [%d]=B%dG%dR%dA%d", i/4, px[i], px[i+1], px[i+2], px[i+3])
			}
		}
			// 抓到的帧里不透明像素的分布：按颜色桶统计，用来判断"留白区"是不是被
		// PrintWindow 拍成了某个固定色（可据此反推该把哪个颜色当透明）。
		bucket := map[uint32]int{}
		for i := 0; i+3 < len(px); i += 4 {
			key := uint32(px[i+2])<<16 | uint32(px[i+1])<<8 | uint32(px[i])
			bucket[key]++
		}
		type kv struct {
			k uint32
			n int
		}
		top := make([]kv, 0, len(bucket))
		for k, n := range bucket {
			top = append(top, kv{k, n})
		}
		sort.Slice(top, func(a, b int) bool { return top[a].n > top[b].n })
		line := ""
		for i := 0; i < len(top) && i < 8; i++ {
			line += fmt.Sprintf(" #%06X:%d", top[i].k, top[i].n)
		}
		logEvent("mini capture colors:%s", line)
		// 顶部/底部逐行取中列颜色，用来判断"页面到没画到窗口第 0 行"：
		// 若前若干行是桌面壁纸色而不是 #0B1418，说明 WebView2 视口比窗口矮/偏移。
		cw, ch := int(captureDC.w), int(captureDC.h)
		if cw > 0 && ch > 0 {
			col := cw / 2
			for row := 0; row < 40 && row < ch; row++ {
				o := (row*cw + col) * 4
				if o+3 >= len(px) {
					break
				}
				if row%4 == 0 {
					logEvent("mini row %d = #%02X%02X%02X", row, px[o+2], px[o+1], px[o])
				}
			}
		}
	}
	if ok != 0 && !layerReadyLogged {
		layerReadyLogged = true
		logEvent("mini layered window on, per-pixel alpha enabled")
	}
	if ok == 0 && !captureFailLogged {
		captureFailLogged = true
		logEvent("mini layered capture failed: PrintWindow(1/0) and screen BitBlt all returned 0")
	}
	return ok != 0
}

// flattenForAlphaDC 是一块和 captureDC 同尺寸的离屏 DC，用来抓"压平整棵树"的结果
// （去掉 WS_EX_TRANSPARENT 之后标题条 / 按钮栏会自己画出来）。
var flattenDC struct {
	dc    uintptr
	bmp   uintptr
	prev  uintptr
	bits  *byte
	w, h  int32
}

// flagNoHitRediscover 把 "点穿"（WS_EX_TRANSPARENT）子窗临时恢复成可绘制，
// 抓一帧压平的整窗，再原样还原扩展样式。返回 true 表示这一趟抓到了。
//
// 为什么需要它：标题条 / 按钮栏所在的子窗带 WS_EX_TRANSPARENT，PrintWindow 对
// 这类窗口一律输出"没有内容"（不是黑就是哨兵色），所以分层合成面顶部永远缺一块。
// 之前靠 punchSentinelBars 写死 #0B1418 去遮，遮住的是颜色，遮不住**窗口背后的
// 那层**：DWM 每帧把这条重画一遍，用户看到的就是标题栏背后有一层在闪。
// 真正的解法是让这两条也被抓进 DIB——临时摘掉点穿位，它们就老老实实画进目标 DC。
func flagNoHitRediscover(hwnd uintptr, eng *layeredSurface) bool {
	if hwnd == 0 || eng == nil || eng.width <= 0 || eng.height <= 0 {
		return false
	}
	if flattenDC.bits == nil || flattenDC.w != eng.width || flattenDC.h != eng.height {
		if flattenDC.dc != 0 {
			if flattenDC.bmp != 0 {
				procSelectObject.Call(flattenDC.dc, flattenDC.prev)
				procDeleteObject.Call(flattenDC.bmp)
			}
			procDeleteDC.Call(flattenDC.dc)
		}
		flattenDC = struct {
			dc    uintptr
			bmp   uintptr
			prev  uintptr
			bits  *byte
			w, h  int32
		}{}
		memDC, _, _ := procCreateCompatibleDC.Call(0)
		if memDC == 0 {
			return false
		}
		var bi struct {
			bitmapInfoHeader
			Colors [3]uint32
		}
		bi.BiSize = 40
		bi.BiWidth = eng.width
		bi.BiHeight = -eng.height
		bi.BiPlanes = 1
		bi.BiBitCount = 32
		bi.BiCompression = biRGB
		var bits unsafe.Pointer
		bmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
		if bmp == 0 || bits == nil {
			procDeleteDC.Call(memDC)
			return false
		}
		prev, _, _ := procSelectObject.Call(memDC, bmp)
		flattenDC = struct {
			dc    uintptr
			bmp   uintptr
			prev  uintptr
			bits  *byte
			w, h  int32
		}{dc: memDC, bmp: bmp, prev: prev, bits: (*byte)(bits), w: eng.width, h: eng.height}
	}

	// 收集整棵树里带 WS_EX_TRANSPARENT 的子窗，记下原样式，统一摘掉。
	type saved struct {
		hwnd uintptr
		ex   uintptr
	}
	toggled := make([]saved, 0, 8)
	// 迭代式逐层枚举（不递归）：callback 只负责"记一笔 + 把这层的子窗压栈"。
	// 回调指针只建一次（walkOnce）：以前这里每递归一层就 NewCallback 一个新闭包，
	// 而闭包捕获了变量 → 每个都是不同的 funcval → 每次吃一个新槽位。外层还是
	// 每 160ms 调一次，几千个 callback 槽位几分钟就见底，进程 fatal error 消失。
	// EnumChildWindows 第二个参数必须是**回调函数指针**，不能传数组地址：
	// 传错了系统会把它当函数入口调用，进程当场死掉（mini 子进程就是这么死的）。
	var stack []uintptr
	stack = append(stack, hwnd)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if ex, _, _ := procGetWindowLongPtrW.Call(cur, uintptr(gwlExStyle)); ex&wsExTransparent != 0 {
			toggled = append(toggled, saved{hwnd: cur, ex: ex})
			procSetWindowLongPtrW.Call(cur, uintptr(gwlExStyle), ex&^wsExTransparent)
		}
		walkFn = func(child uintptr) uintptr {
			stack = append(stack, child)
			return 1
		}
		procEnumChildWindows.Call(cur, walkOnce(), 0)
	}
	// 无论成功失败都要还原——点穿是交互行为，丢了这层窗口会开始吃鼠标。
	if len(toggled) > 0 {
		defer func() {
			for _, s := range toggled {
				procSetWindowLongPtrW.Call(s.hwnd, uintptr(gwlExStyle), s.ex)
			}
		}()
	}

	// 摘掉点穿位以后窗口不再自动重绘，先按客户区尺寸 InvalidRect 一次再抓。
	var cr winRect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ok != 0 && cr.Right > cr.Left {
		procInvalidateRect.Call(hwnd, 0, 1)
		procUpdateWindow.Call(hwnd)
	}

	brush, _, _ := procCreateSolidBrush.Call(uintptr(rgb(sentinelR, sentinelG, sentinelB)))
	if brush != 0 {
		rect := winRect{Left: 0, Top: 0, Right: flattenDC.w, Bottom: flattenDC.h}
		procFillRect.Call(flattenDC.dc, uintptr(unsafe.Pointer(&rect)), brush)
		procDeleteObject.Call(brush)
	}
	ok, _, _ := procPrintWindow.Call(hwnd, flattenDC.dc, pwRenderFull)
	if ok == 0 {
		ok, _, _ = procPrintWindow.Call(hwnd, flattenDC.dc, 0)
	}
	if ok == 0 {
		alphaSourceDC = 0
		return false
	}
	alphaSourceDC = flattenDC.dc
	return true
}

// flattenForAlpha 把压平结果里"抓到了真内容"的像素补进提交用的 DIB。
//
// 判据：抓帧前整块刷了哨兵色，所以目标里仍是哨兵色的像素 = 这一层没画；
// 只要不是哨兵色就一定拿到了真像素（标题条底色 #0B1418、按钮栏、文字……），
// 原样搬过来，比对 punchSentinelBars 写死一个颜色要准得多。
func flattenForAlpha(hwnd uintptr, eng *layeredSurface) {
	if eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return
	}
	if !flagNoHitRediscover(hwnd, eng) || flattenDC.bits == nil {
		return
	}
	w, h := int(eng.width), int(eng.height)
	dst := unsafe.Slice(eng.bits, w*h*4)
	src := unsafe.Slice(flattenDC.bits, w*h*4)
	patched := 0
	for i := 0; i+3 < len(dst); i += 4 {
		b, g, r := src[i], src[i+1], src[i+2]
		if b == sentinelB && g == sentinelG && r == sentinelR {
			continue
		}
		dst[i], dst[i+1], dst[i+2] = b, g, r
		// 压平层也参与"留白判据"：页面透明背景在这里同样被拍成面板底，
		// 交给后面统一的 punchSentinelBars 处理，不在这里下 alpha 结论。
		if !isPunchColor(r, g, b) {
			dst[i+3] = contentAlpha
		}
		patched++
	}
	if !flattenDiagLogged {
		flattenDiagLogged = true
		logEvent("mini flatten pass: patched %d/%d px from no-hit rediscover", patched, w*h)
	}
}

// flattenDiagLogged 让压平补帧的统计只打一条。
var flattenDiagLogged bool

// captureDiagLogged 让抓帧诊断只打一条。
var captureDiagLogged bool

// layerReadyLogged 让"逐像素半透明已生效"只打一条。
var layerReadyLogged bool

// fillCaptureDC 把离屏 DC 整块刷成指定颜色（用 PatBlt 的 BLACKNESS/WHITENESS 不够，
// 这里直接 CreateSolidBrush + FillRect，离屏 DC 没有窗口也能用）。
func fillCaptureDC(r, g, b uint8) {
	if captureDC.dc == 0 {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(uintptr(rgb(r, g, b)))
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	rect := winRect{Left: 0, Top: 0, Right: captureDC.w, Bottom: captureDC.h}
	procFillRect.Call(captureDC.dc, uintptr(unsafe.Pointer(&rect)), brush)
}

// captureFailLogged 让"抓帧三档全败"只写一条日志，别每 160ms 刷一遍。
var captureFailLogged bool

// 页面留白被 PrintWindow 画成了什么颜色，各版本 WebView2 不一样：
// 有的是纯黑，有的是透明色被"拍平"成不透明黑，个别主题下是白。
// 这里只做一个保守判断：和"未被页面覆盖的标志色"相同的像素才捅成透明 ——
// 具体做法是抓帧前把窗口客户区刷成一个页面里绝不出现的哨兵色，
// 抓完把等于哨兵色的像素 alpha 归零。哨兵色只当背景，肉眼只在首帧一闪而过。
const (
	sentinelR = 0x01
	sentinelG = 0x02
	sentinelB = 0x03

	// punchColorR/G/B 是页面"留白"被抓帧拍平后的实测颜色，来自像素分布诊断：
	// `mini capture colors: #121D23:186244 #F3F3F3:12241 ...` —— 186244 个像素
	// 是 #121D23（19,29,35，深蓝黑面板底），12241 个是 #F3F3F3（页面白字块）。
	// PrintWindow 把页面透明背景合成了面板底 #121D23（不是黑也不是哨兵色），
	// 所以哨兵法一定 0 命中。这里改成"把面板底主色当透明"。
	punchColorR = 0x13
	punchColorG = 0x1D
	punchColorB = 0x23

	// punchTol 允许的每通道偏差。原来是 ±2，实测 #131C23、#151E27 这类
	// 抗锯齿边缘 / 半透明边框像素漏判成"内容"，于是窗口边缘留着一条条
	// 不透明的 #121D23 色带，看着又脏又挡画面。±8 足够盖住边缘抖动，
	// 又不会吃到地图主体（地图道路/建筑都是比面板底亮几十级的实色）。
	punchTol = 8

	// punchBarR/G/B 是标题条与按钮栏写死用的实色 #0B1418（mini.html 里
	// #title / #bar 的 background）。抓帧拿不到这两条的真实像素时用它们兜底。
	punchBarR = 0x0B
	punchBarG = 0x14
	punchBarB = 0x18

	// contentAlpha 是"内容像素"（地图主体/线/点/文字/工具栏）落地的不透明度。
	// 满值 255：留白已经 alpha 0 真透明了，内容再被压半透只会让地图糊在
	// 游戏画面上、字也看不清。整窗浓淡交给页面 --map-alpha，见 punchSentinel 注释。
	contentAlpha = 0xFF
)

// isPunchColor 判断这个像素是不是"页面留白"：既认哨兵色（抓帧成功清到哨兵时），
// 也认 WebView2 把透明背景拍平后的面板底主色 #121D23（实测占 88% 像素）。
func isPunchColor(r, g, b uint8) bool {
	if r == sentinelR && g == sentinelG && b == sentinelB {
		return true
	}
	return absDiff(r, punchColorR) <= punchTol &&
		absDiff(g, punchColorG) <= punchTol &&
		absDiff(b, punchColorB) <= punchTol
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// punchSentinel 把颜色等于哨兵色（或面板底留白色）的像素改成全透明，
// 其余像素（地图主体、线、点、文字、工具栏）一律给满不透明 255。
//
// 为什么内容像素不给 miniAlpha：早先这里把整帧都乘上滑块系数，结果是
// 地图建筑/街道/文字也一起变淡 —— 滑块越小，地图越糊成一片底色，
// 而游戏画面该透的地方（面板留白）反而是靠颜色判据单独处理的。
// 正确做法是分成两类：留白 → alpha 0（真透明），内容 → alpha 255（真不透明），
// 整窗浓淡只由页面那边的 --map-alpha 决定（它管面板底色和 svg 底）。
func punchSentinel(eng *layeredSurface, scanline bool) int {
	return punchSentinelBars(eng, scanline, 0, 0)
}

// punchSentinelBars 是 punchSentinel 的完整版：额外把窗口顶部的 titlePx 行和
// 底部的 barPx 行整条强制成不透明。
//
// 为什么需要这两个数字：mini.html 顶部的 #title（22px）和底部 #bar（27px）
// 是实色操作条，用户明确要求它们不跟着地图一起变淡，也不参与"留白穿透"。
// 但它们在抓帧里只表现为一片深色像素，颜色恰好落在 panel 底留白色的容差内的话，
// 就会被当成"页面没画到"捅成 alpha 0 —— 于是标题条和按钮栏一起消失。
// 这里按行兜底：这两条只可能是 UI，不可能是"游戏画面该透出来的地方"。
//
// titlePx / barPx 传的是物理像素（调用方按 DPI 换算后再传）。
func punchSentinelBars(eng *layeredSurface, scanline bool, titlePx, barPx int) int {
	if eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return 0
	}
	w, h := int(eng.width), int(eng.height)
	// 兜底条不能吃掉整窗：各留至少一半给地图。
	if titlePx < 0 {
		titlePx = 0
	}
	if barPx < 0 {
		barPx = 0
	}
	if titlePx > h/2 {
		titlePx = h / 2
	}
	if barPx > h/2 {
		barPx = h / 2
	}
	barTop := h - barPx
	// DIB 像素就在 bits 指向的那块内存里，直接按切片戳；不再从 uintptr 反推指针。
	px := unsafe.Slice(eng.bits, w*h*4)
	hits := 0
	for i := 0; i+3 < len(px); i += 4 {
		p := i / 4
		row := p / w
		if row < titlePx || row >= barTop {
			// 标题条 / 按钮栏：不采信抓帧颜色，直接写死成条子的实色。
			// 原因：WebView2 的合成面并不覆盖客户区顶部（实测 PrintWindow 抓到的
			// row 0..31 全是 fillCaptureDC 刷的哨兵色），页面实际从标题条下沿才开始画。
			// 抓帧颜色原样保留的话，顶部就会推一条浅色带上去；写死 #0B1418 后，
			// 无论页面画没画到，这两条永远是它们自己的底色。
			px[i], px[i+1], px[i+2] = punchBarB, punchBarG, punchBarR
			px[i+3] = contentAlpha
			continue
		}
		b, g, r := px[i], px[i+1], px[i+2]
		if isPunchColor(r, g, b) {
			// 留白 = 没有被页面画到的区域（或者页面自己就是透明）
			px[i], px[i+1], px[i+2], px[i+3] = 0, 0, 0, 0
			hits++
			continue
		}
		if scanline && row == 0 {
			continue
		}
		// 内容像素：PrintWindow/GetDIBits 给的 alpha 不可信（恒 255），
		// 统一按"不透明"落地，免得半透明的内容糊在游戏画面上。
		px[i+3] = contentAlpha
	}
	return hits
}

// layeredFrame 抓一帧并按像素 alpha 提交。
// 返回 true 表示这一帧成功送进 DWM。
func layeredFrame(hwnd uintptr, eng *layeredSurface) bool {
	if hwnd == 0 || eng == nil || eng.dc == 0 || eng.bits == nil {
		return false
	}
	clearLayeredSurface(eng)
	// 这里**不再**对真窗口 eraseSentinel：离屏 captureDC 在抓帧前已经整片刷过
	// 哨兵色（见 captureIntoSurface→fillCaptureDC），认留白完全够用；而每帧对真
	// 窗口 FillRect 一次 rgb(1,2,3)，会让客户区先变成一个可见的浅色块再被
	// UpdateLayeredWindow 换掉 —— 这就是用户看到的"一直闪"。
	if !captureIntoSurface(hwnd, eng) {
		return false
	}

	// 全帧逐像素：scanline=false。PrintWindow 抓到的 alpha 恒为 255（实测
	// `mini capture alpha: clear 0/210000`），所有"留白"都靠 punchColor 认；
	// 传 true 只会跳过除首行以外的全部像素，统计出 420/210000 的假透明率。
	// 顶部标题条和底部按钮栏整条钉死不透明（见 punchSentinelBars）。
	// WebView2 的抓帧并不从客户区第 0 行开始：实测 `mini row 0..28 = 哨兵色`、
	// `row 32` 才是页面底色，即合成面上方少了约一个标题条高度（22 CSS px）。
	// 那条缝里是哨兵/边缘残影，颜色五花八门且会随光标重绘闪现，靠 punchColor
	// 认不出来。所以钉死区间要比标题条本体更宽，一直盖到页面真正起画的那一行。
	punchSentinelBars(eng, false, int(miniTitleBarHeight(hwnd, miniWindowRectOf(hwnd)))+int(miniTitleCSS), miniBarPixels(hwnd, miniToolbarClient))
	// 抓帧前整窗刷的哨兵色是 rgb(1,2,3) —— 亮度和监控器掉电时一样，DWM 合成出来
	// 就是一块纯黑，整窗立刻变黑再被换掉，这就是"一直在闪"的来源。
	// 哨兵法本来也没命中过（`mini capture colors` 里从来没有 #010203），
	// 所以把残留的哨兵像素一律按"页面留白"处理：alpha 归零，露出背后的游戏画面。
	punchResidualSentinel(eng)
	recordPunchStats(eng)

	var r winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	w, h := int32(r.Right-r.Left), int32(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return false
	}
	if w != eng.width || h != eng.height {
		// 尺寸对不上说明窗口刚被拉过，这一帧丢掉，下一帧重建再送。
		return false
	}

	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screen)

	src := winPoint{X: 0, Y: 0}
	var size struct{ CX, CY int32 }
	size.CX, size.CY = w, h
	var dst winPoint
	// 目标位置必须是屏幕坐标。GetWindowRect 对顶层窗返回的就是屏幕坐标，
	// 之前误用 ClientToScreen 再换算一次，结果 dst 跑到 (5746,743)、整帧越界被拒。
	dst = winPoint{X: r.Left, Y: r.Top}
	fixZeroAlpha(eng)
	blend := layeredBlend{BlendOp: acSrcOver, BlendFlags: 0, SourceConstantAlpha: 0xFF, AlphaFormat: acSrcAlpha}
	ok, _, lastErr := procUpdateLayeredWindow.Call(hwnd, screen,
		uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)),
		eng.dc, uintptr(unsafe.Pointer(&src)), 0,
		uintptr(unsafe.Pointer(&blend)), ulwAlpha)
	if ok == 0 && !ulwFailLogged {
		ulwFailLogged = true
		logEvent("mini UpdateLayeredWindow failed err=%v hwnd=%v ex=%v dst=(%d,%d) size=%dx%d",
			lastErr, hwnd, windowExStyle(hwnd), dst.X, dst.Y, w, h)
	}
	return ok != 0
}

// windowExStyle 读窗口扩展样式（WS_EX_LAYERED 位在 UpdateLayeredWindow 前必须为 1）。
func windowExStyle(hwnd uintptr) uintptr {
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	return ex
}

// ulwFailLogged 让 UpdateLayeredWindow 失败只记一条。
var ulwFailLogged bool

// fixZeroAlpha 把"本该不透明却是 0"的像素补回 contentAlpha。
// 哨兵像素已经被置成 (0,0,0,0)，这里跳过它们，只补 RGB 有内容但 alpha 为 0 的像素。
func fixZeroAlpha(eng *layeredSurface) {
	if eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return
	}
	px := unsafe.Slice(eng.bits, int(eng.width)*int(eng.height)*4)
	for i := 0; i+3 < len(px); i += 4 {
		if px[i+3] != 0 {
			continue
		}
		if px[i] == 0 && px[i+1] == 0 && px[i+2] == 0 {
			continue // 真正的透明像素（哨兵或页面留白）
		}
		px[i+3] = contentAlpha
	}
}

// punchResidualSentinel 把仍是哨兵色 rgb(1,2,3) 的像素打成全透明。
//
// 哨兵只出现在"这一块没有任何窗口画过"的位置（PrintWindow 没覆盖到），
// 而哨兵本身亮度极低，DWM 合成出来就是一块黑——留着它就是标题栏背后那层
// 一闪一闪的黑底。既然那是空白，就该让它透出去看游戏画面。
func punchResidualSentinel(eng *layeredSurface) int {
	if eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return 0
	}
	px := unsafe.Slice(eng.bits, int(eng.width)*int(eng.height)*4)
	hit := 0
	for i := 0; i+3 < len(px); i += 4 {
		if px[i] == sentinelB && px[i+1] == sentinelG && px[i+2] == sentinelR {
			px[i], px[i+1], px[i+2], px[i+3] = 0, 0, 0, 0
			hit++
		}
	}
	if !residualLogged {
		residualLogged = true
		logEvent("mini residual sentinel punched: %d/%d px", hit, int(eng.width)*int(eng.height))
	}
	return hit
}

// residualLogged 让残留哨兵的统计只打一条。
var residualLogged bool

// recordPunchStats 只在第一次成功提交后记一条透明比例，用来判断
// "页面留白确实被打成透明" 还是 "整帧都是实色"（后者说明哨兵被覆盖了）。
func recordPunchStats(eng *layeredSurface) {
	if punchLogged || eng == nil || eng.bits == nil || eng.width <= 0 || eng.height <= 0 {
		return
	}
	punchLogged = true
	w, h := int(eng.width), int(eng.height)
	px := unsafe.Slice(eng.bits, w*h*4)
	clear := 0
	for i := 3; i < len(px); i += 4 {
		if px[i] == 0 {
			clear++
		}
	}
	total := w * h
	logEvent("mini layered frame: %dx%d, transparent px %d/%d (%.1f%%)", w, h, clear, total, float64(clear)*100/float64(total))
}

// punchLogged 保证透明比例只统计一次。
var punchLogged bool

// engineLayeredFrame 是分层引擎的对外入口：按窗口当前尺寸准备 DIB 再抓帧。
// 注意 DIB 尺寸必须和窗口一致（UpdateLayeredWindow 不接受缩放），
// 抓完再用 GetWindowRect 校一次，不一致就当这一帧作废。
func engineLayeredFrame(hwnd uintptr) bool {
	var r winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	w, h := int32(r.Right-r.Left), int32(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return false
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screen)

	eng := ensureLayeredSurface(miniLayeredEngine, screen, w, h)
	miniLayeredEngine = eng
	if eng == nil {
		return false
	}
	return layeredFrame(hwnd, eng)
}

// eraseSentinel 用哨兵色铺满客户区，供抓帧后识别留白。
func eraseSentinel(hwnd uintptr) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(rgb(sentinelR, sentinelG, sentinelB)))
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	hdc, _, _ := procGetDC.Call(hwnd)
	if hdc == 0 {
		return
	}
	defer procReleaseDC.Call(hwnd, hdc)
	var cr winRect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ok == 0 {
		return
	}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&cr)), brush)
}

// setLayeredPaintMode 把分层合成从 SetLayeredWindowAttributes 切到 UpdateLayeredWindow。
//
// 关键：WebView2 自己会给宿主窗挂 WS_EX_LAYERED（它要用
// UpdateLayeredWindowIndirect 把 DComp 的合成结果推进来）。此时若该位**本来就在**，
// 我们只再调一次 SetLayeredWindowAttributes 是没用的 —— 窗口已有的分层参数
// （LWA_COLORKEY / LWA_ALPHA 那套）还挂着，UpdateLayeredWindow 会一律返回
// ERROR_INVALID_PARAMETER(87)，连 32x32 的最小探针都过不去。
//
// 唯一可靠的清法是把 WS_EX_LAYERED 关掉、让系统彻底销毁分层面，
// 再用 SetWindowPos(SWP_FRAMECHANGED) 强制应用新样式，最后才重新挂上。
func setLayeredPaintMode(hwnd uintptr) {
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	if ex&uintptr(wsExLayered) != 0 {
		// 先摘掉，系统会把旧的 color-key/alpha 设置连同分层面一起丢掉。
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), ex&^uintptr(wsExLayered))
		procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
			swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
		ex &^= uintptr(wsExLayered)
	}
	procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), ex|uintptr(wsExLayered))
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	// 这里**不能**再调 SetLayeredWindowAttributes：一旦窗口以 LWA_ALPHA/LWA_COLORKEY
	// 方式被 SetLayeredWindowAttributes 设过分层参数，后续 UpdateLayeredWindow 会
	// 一律返回 ERROR_INVALID_PARAMETER(87)，连最小探针都过不去（实测）。
	// 重新挂 WS_EX_LAYERED 时系统已经丢弃旧的分层面，直接交给 ULW 即可。
}

// 每帧重设 WS_EX_TRANSPARENT 会让窗口重绘一次，表现出来就是画面抖。
//
// 分层窗口必须调 SetLayeredWindowAttributes 才会"生效"，但这里固定用不透明
// （LWA_ALPHA + 255）：真正的透明来自页面自己的透明像素，整窗再乘一层 alpha
// 只会把工具栏和留白一起糊暗 —— 那正是改造前的效果。
func applyMiniWindowState(hwnd uintptr, st miniWindowState) {
	if hwnd == 0 {
		return
	}
	// miniAlpha 现在只服务非分层分支的擦底颜色（eraseMiniBackground 的 k 系数）；
	// 逐像素模式下内容像素固定 contentAlpha=255、留白固定 0，滑块浓淡由页面
	// 那边的 --map-alpha 负责，这里保留赋值只是为了两条路径共用同一状态来源。
	miniAlpha = mapAlpha(st.Opacity)
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	next := ex | uintptr(wsExLayered)
	if miniColorKey {
		// 色键模式必须保持 LAYERED（而且不能动 ULW），穿透只切 WS_EX_TRANSPARENT。
		if st.ClickThrough {
			next |= uintptr(wsExTransparent)
		} else {
			next &^= uintptr(wsExTransparent)
		}
		if next != ex {
			procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), next)
		}
		procSetLayeredWindowAttributes.Call(hwnd, 0x00FFFFFF, 255, uintptr(lwaColorKey))
		return
	}
	if st.ClickThrough {
		next |= uintptr(wsExTransparent)
	} else {
		next &^= uintptr(wsExTransparent)
	}
	if next != ex {
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), next)
	}
	// 关键：ULW 与 SetLayeredWindowAttributes 互斥。只要对同一窗口调过一次
	// SetLayeredWindowAttributes，之后 UpdateLayeredWindow 就一律 87（实测：
	// 独立探针里没调过 SWA 的窗口三种 flag 全成功，本程序调过就全失败）。
	// 所以这里只在**还没切到逐像素合成**时才用 SWA 撑整窗 alpha；
	// 一旦 miniLayeredOn 为真，就再也不碰 SWA，连"重设 0 alpha"都不行。
	if miniNativeComposite {
		// 原生合成：窗口的 WS_EX_LAYERED / 分层参数归 WebView2，我们一个都不碰，
		// 否则每改一次透明度都会重建分层面并把 WebView2 那帧丢掉，画面跟着闪。
	} else if !miniLayeredOn {
		procSetLayeredWindowAttributes.Call(hwnd, 0, 255, lwaAlphaConst)
	} else {
		// 逐像素模式下若窗口的 ex style 被重设过（分层参数被系统丢弃），
		// 需要重新交给 ULW：摘掉再挂回 WS_EX_LAYERED 会让 DWM 重建分层面，
		// 但**不能**用 SWA 去"激活"它。
		setLayeredPaintMode(hwnd)
	}
	// 子类化和子窗清刷不在这里做：本函数只在 opacity/clickThrough 真变化时才被调用，
	// 挂在尾部就会因为"状态没变"而整场一次都不跑（首轮状态读取失败时更是如此）。
	// 现在由 runMiniWindow / loopMiniWindowState 每轮显式推进。
}

// installMiniWindowProc 把主窗口的窗口过程换成 miniWindowProc，
// 用来接管 WM_ERASEBKGND：整窗不透明之后，"透明感"必须由父窗口自己擦出来。
//
// 依赖包（go-webview2）的 wndproc 在 default 分支只走 DefWindowProcW，
// WM_ERASEBKGND / WM_PAINT 完全不管，所以子类化不会和它打架；
// 非自己处理的消息一律 CallWindowProcW 回链到原过程。
func installMiniWindowProc(hwnd uintptr) {
	if miniWindowSubclassed || hwnd == 0 {
		return
	}
	if miniWindowProc == 0 {
		miniWindowProc = syscall.NewCallback(miniWindowWndProc)
	}
	old, _, _ := procSetWindowLongPtrW.Call(hwnd, uintptr(gwlWndProc), miniWindowProc)
	if old == 0 {
		logEvent("mini wndproc subclass failed")
		return
	}
	miniWindowPrevProc = old
	miniWindowSubclassed = true
	procInvalidateRect.Call(hwnd, 0, 1)
	logEvent("mini wndproc subclassed, prev=0x%x", old)
}

// miniHitTest 回答 WM_NCHITTEST：光标落在顶部标题条上就交回 HTCAPTION，
// 让系统自己接管"按住拖窗口"。平时整窗 WS_EX_TRANSPARENT 把鼠标漏给游戏，
// 只有光标进热区时 loopMiniWindowState 临时撤掉穿透，那一刻窗口才开始收消息。
//
// 这里不去读消息里的坐标：消息坐标是屏幕坐标，16 位有符号，而窗口可能被摆到
// 负坐标的副屏上；但对本窗口只有一个判据，就是"光标在不在窗口的顶部那一条"，
// 用 GetCursorPos 现取一次屏幕坐标更稳，也不用拆位。
func miniHitTest(hwnd, lp uintptr) uintptr {
	if hwnd == 0 {
		return htClient
	}
	var pt winPoint
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return htClient
	}
	r, ok := getMiniWindowRect(hwnd)
	if !ok || r.Right <= r.Left || r.Bottom <= r.Top {
		return htClient
	}
	if pt.X < r.Left || pt.X >= r.Right || pt.Y < r.Top || pt.Y >= r.Bottom {
		return htClient
	}
	if pt.Y < r.Top+miniTitleBarHeight(hwnd, r) {
		return htCaption
	}
	return htClient
}

// miniBarPixels 把页面里的 CSS 像素高度换成窗口物理像素行数。
// 抓帧尺寸就是窗口物理尺寸，所以 22px 的标题条在 150% 缩放下要占 33 行。
func miniBarPixels(hwnd uintptr, css int32) int {
	return int(float64(css) * miniDPI(hwnd))
}

// miniTitleBarHeight 是页面顶部那条实色标题条的高度，和 mini.html 里
// #title 的 height:22px 对应。页面 CSS 像素和窗口物理像素的比在 WebView2
// 里跟随显示器缩放，这里按窗口宽度反推不可靠，直接问系统要窗口所在 DPI。
func miniTitleBarHeight(hwnd uintptr, r winRect) int32 {
	h := int32(float64(miniTitleCSS) * miniDPI(hwnd))
	if h < miniTitleCSS {
		h = miniTitleCSS
	}
	if limit := (r.Bottom - r.Top) / 3; h > limit && limit > 0 {
		h = limit
	}
	return h
}

// miniDPI 返回窗口所在显示器的缩放倍数（1.0 = 96 DPI）。
// GetDpiForWindow 是 Win10 1607+ 的 API，拿不到就退回 GetDpiForSystem，
// 再不行按 100% 处理 —— 宁可标题条矮一点，也不要把地图整片当标题条吞掉。
func miniDPI(hwnd uintptr) float64 {
	if hwnd != 0 {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi >= 96 && dpi <= 480 {
			return float64(dpi) / 96.0
		}
	}
	if dpi, _, _ := procGetDpiForSystem.Call(); dpi >= 96 && dpi <= 480 {
		return float64(dpi) / 96.0
	}
	return 1
}

// miniWindowWndProc 负责两件事：
//  1. WM_ERASEBKGND：按 miniAlpha 用纯色把客户区擦一遍。
//     窗口本身不透明（分层窗口 alpha=255），所以留白区擦成面板色而不是黑；
//     真正露出的透明由 WebView2 子窗（draw-to-transparent）负责。
//  2. wmMiniPatch：子窗背景刷子清完之后，强制父窗重画一次，避免首帧黑底。
func miniWindowWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmNCHitTest:
		return miniHitTest(hwnd, lp)
	case wmEraseBkgnd:
		if hdc := wp; hdc != 0 {
			// 分层逐像素模式下整幅画面由 UpdateLayeredWindow 提交，真窗口的擦底
			// 留在 DWM 看不见的那层；但 WM_ERASEBKGND 期间屏幕上也还是旧帧，
			// 若这里真的用面板色（或任何不透明色）填一遍，就会在两次提交之间
			// 闪出一块不属于地图的底色。所以只返回"已处理"，不画。
			return 1
		}
	case wmMiniDrag:
		if r, ok := getMiniWindowRect(hwnd); ok {
			dx, dy := int(int32(wp)), int(int32(lp))
			procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(int(r.Left)+dx), uintptr(int(r.Top)+dy), 0, 0, swpNoSize|swpNoActivate)
		}
		return 0
	case wmMiniPatch:
		// 首帧之后 WebView2 还会补建子窗（画布、输入层），新子窗自带底色刷子。
		// 这里重扫一遍把它们也清掉，再标脏让父窗重擦一次，避免首帧黑底。
		if count, canvases, brushed := wakeMiniWebview(hwnd); count > 0 {
			logEvent("mini webview repatch, child windows=%d canvases=%d brushes=%d", count, canvases, brushed)
		}
		procInvalidateRect.Call(hwnd, 0, 1)
		return 0
	case wmMouseMove, wmLButtonDown, wmLButtonUp, wmLButtonDblClk,
		wmRButtonDown, wmRButtonUp, wmMouseWheel, wmMouseHWheel:
		// 视觉托管下 WebView2 不自己吃鼠标，页面拿不到 hover / 点击 —— 必须转发。
		// 坐标：move/button 的 lParam 是客户区坐标；滚轮的 lParam 是屏幕坐标，要换算。
		if forwardMiniMouse(hwnd, msg, wp, lp) {
			if msg != wmMouseMove {
				return 0
			}
		}
	}
	if miniWindowPrevProc != 0 {
		r, _, _ := procCallWindowProcW.Call(miniWindowPrevProc, hwnd, msg, wp, lp)
		return r
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// forwardMiniMouse 把一条鼠标消息交给视觉托管控制器，页面才能 hover / 点击 / 拖。
// 返回 false 表示当前不是视觉托管模式（或还没就绪），调用方照旧走原来的链路。
func forwardMiniMouse(hwnd, msg, wp, lp uintptr) bool {
	win := miniCompositionWin
	if win == nil || hwnd == 0 {
		return false
	}
	c := webview.Chromium(win)
	if c == nil || !c.CompositionReady() {
		return false
	}
	x := int32(int16(lp & 0xFFFF))
	y := int32(int16((lp >> 16) & 0xFFFF))
	var data uint32
	if msg == wmMouseWheel || msg == wmMouseHWheel {
		var pt winPoint
		pt.X, pt.Y = x, y
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		x, y = pt.X, pt.Y
		data = uint32(int16((wp >> 16) & 0xFFFF))
	}
	c.SendMouse(msg, wp&0xFFFF, data, x, y)
	return true
}

// eraseMiniBackground 用面板底色填满客户区。
//
// 窗口这一层已经不透明（分层 alpha 固定 255），所以擦的不是透明而是"底色"：
// 面板浓淡（opacity）越暗，擦出来越接近黑，视觉上就像更透 —— 真正透出游戏
// 的部分靠 WebView2 子窗自己让出背景。winRect 的字段是 Left/Top/Right/Bottom，
// 对 FillRect 来说就是 RECT，可以直接复用。
func eraseMiniBackground(hwnd, hdc uintptr) {
	if miniLayeredOn {
		// 逐像素合成已经接管：ULW 每帧直接把抓到的整张 surface 推给 DWM，
		// 这里什么都不用画。以前是每帧 eraseSentinel 刷一遍哨兵色 —— FillRect
		// 先把客户区涂成 (1,2,3) 再等 PrintWindow 覆盖，两次重绘之间就是一条
		// 闪烁的彩色边（看得见的"边框在闪"）。哨兵色现在只在 layeredFrame 里
		// 抓帧前刷一次（首帧一闪而过），这里直接放行。
		return
	}
	var cr winRect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ok == 0 {
		return
	}
	a := clampRange(miniAlpha, miniOpacityMin, miniOpacityMax)
	// 0.25 → 更暗（贴近黑底），1 → 面板原色
	k := 0.35 + 0.65*a
	r := byte(float64(miniPanelR) * k)
	g := byte(float64(miniPanelG) * k)
	b := byte(float64(miniPanelB) * k)
	brush, _, _ := procCreateSolidBrush.Call(uintptr(rgb(r, g, b)))
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&cr)), brush)
}

// rgb 打包成 COLORREF（0x00BBGGRR）。
func rgb(r, g, b byte) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

func getMiniWindowRect(hwnd uintptr) (winRect, bool) {
	var r winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

// miniWindowRectOf 给"只要一个矩形、拿不到就退回空矩形"的调用方用。
// punchSentinelBars 的 titlePx 需要通过 miniTitleBarHeight 算，而它要一个 rect，
// 这里把取矩形的失败吞掉（空矩形时 miniTitleBarHeight 只会走到上限分支）。
func miniWindowRectOf(hwnd uintptr) winRect {
	r, _ := getMiniWindowRect(hwnd)
	return r
}

// miniCaptionHeight 是"能拖窗口"的那一条的高度。窗口有系统边框，
// 标题栏实际高度是 SM_CYCAPTION 加上下边框，再留几像素容错。
func miniCaptionHeight(r winRect) int32 {
	cap, _, _ := procGetSystemMetrics.Call(smCyCaption)
	frame, _, _ := procGetSystemMetrics.Call(smCyFrame)
	h := int32(cap) + int32(frame)*2
	if h < 12 {
		h = int32(cap) + 10
	}
	if h < 12 {
		h = 26
	}
	// 别把整扇窗都算成标题栏，最多算到窗口高度的三分之一
	if limit := (r.Bottom - r.Top) / 3; h > limit && limit > 0 {
		h = limit
	}
	return h
}

// cursorInHotZone 判断光标是否落在窗口里"要接收鼠标"的两条带上：
// 顶部标题栏（用来拖窗口）和底部工具栏（用来点按钮、拖透明度滑块）。
//
// WS_EX_TRANSPARENT 是整窗开关，没有"按区域穿透"这回事，所以只能反过来做：
// 平时整窗穿透（鼠标都漏给游戏），光标进入这两条带时轮询发现、临时撤掉穿透，
// 让那一小块真正收到点击；光标回到地图区就恢复穿透。
func cursorInHotZone(hwnd uintptr) (bool, winRect, bool) {
	r, ok := getMiniWindowRect(hwnd)
	if !ok || r.Right <= r.Left || r.Bottom <= r.Top {
		return false, r, false
	}
	var pt winPoint
	ok2, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ok2 == 0 {
		return false, r, false
	}
	if pt.X < r.Left || pt.X >= r.Right || pt.Y < r.Top || pt.Y >= r.Bottom {
		return false, r, true
	}
	if pt.Y < r.Top+miniCaptionHeight(r) {
		return true, r, true
	}
	// 底部工具栏：客户区 27px + 下边框 + 一点容错，免得刚碰到按钮边缘就闪回穿透。
	frame, _, _ := procGetSystemMetrics.Call(smCyFrame)
	barH := int32(miniToolbarH) + int32(frame) + 8
	if limit := (r.Bottom - r.Top) / 3; barH > limit {
		barH = limit
	}
	if pt.Y >= r.Bottom-barH {
		return true, r, true
	}
	return false, r, true
}

// clampMiniPosition 把存下来的位置收回到屏幕内（换过分辨率/拔过副屏时不至于开在墙外）。
func clampMiniPosition(st miniWindowState) (int, int) {
	cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
	cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
	w, h := int(cx), int(cy)
	if w <= 0 || h <= 0 {
		return st.X, st.Y
	}
	x, y := st.X, st.Y
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x > w-120 {
		x = w - 120
	}
	if y > h-120 {
		y = h - 120
	}
	return x, y
}

// findMiniWindow 找小地图窗口。主进程靠它在「还原位置」时把窗口摆回默认角落。
// findMiniWindow 取小地图窗口句柄。
//
// 注意：进程里能拿到的最外层窗口不是 "webview" 那个类 —— 那是 WebView2 的
// 宿主子窗。UpdateLayeredWindow 只接受**顶层**窗口（哪怕子窗也读得出
// WS_EX_LAYERED 位，调用照样返回 ERROR_INVALID_PARAMETER），所以这里必须
// 一路 GetParent / GetWindow(GW_OWNER) 爬到根，再返回根窗口。
func findMiniWindow() uintptr {
	cls, err := syscall.UTF16PtrFromString("webview")
	if err != nil {
		return 0
	}
	title, err := syscall.UTF16PtrFromString("塔科夫小地图")
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)))
	if hwnd == 0 {
		// 类名不同的宿主也兜一下：只按标题找。
		hwnd, _, _ = procFindWindowW.Call(0, uintptr(unsafe.Pointer(title)))
	}
	if hwnd == 0 {
		return 0
	}
	// 爬到根：GetParent 对顶层窗返回 0，正好当循环终止条件。
	for i := 0; i < 8; i++ {
		parent, _, _ := procGetParent.Call(hwnd)
		if parent == 0 {
			break
		}
		hwnd = parent
	}
	return hwnd
}

// nudgeMiniWindow 把一次位移交给小地图窗口执行（标题条拖动用）。
//
// 主进程收到页面的 POST /mini-window/nudge 后调这里：找到小地图窗口，
// PostMessage 一个 wmMiniDrag，由窗口自己的 wndproc 做 SetWindowPos。
// 不走 MoveWindow 是因为窗口属于子进程，跨进程 SetWindowPos 也成，
// 但让窗口自己动能顺带把位置变化记进状态（它的监视循环会读 rect 并保存）。
func nudgeMiniWindow(dx, dy int) (x, y int, ok bool) {
	hwnd := findMiniWindow()
	if hwnd == 0 {
		return 0, 0, false
	}
	if dx != 0 || dy != 0 {
		procPostMessageW.Call(hwnd, wmMiniDrag, uintptr(int32(dx)), uintptr(int32(dy)))
	}
	if r, got := getMiniWindowRect(hwnd); got {
		x, y = int(r.Left), int(r.Top)
	}
	return x, y, true
}

// resetMiniPosition 把小地图摆回右上角并记进状态文件。
func resetMiniPosition() (x, y int, ok bool) {
	hwnd := findMiniWindow()
	if hwnd == 0 {
		return 0, 0, false
	}
	cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
	r, _ := getMiniWindowRect(hwnd)
	w := int(r.Right - r.Left)
	if w <= 0 {
		w = 420
	}
	x = int(cx) - w - 24
	y = 24
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate)
	st := loadMiniWindowState()
	st.X, st.Y = x, y
	saveMiniWindowState(st)
	logEvent("mini position reset %d,%d", x, y)
	return x, y, true
}

// hasMiniPosition 判断状态里有没有记住过位置。
func hasMiniPosition(st miniWindowState) bool {
	return st.X != 0 || st.Y != 0
}

// miniStateClient 是小地图进程用来读主进程状态的最小客户端。
type miniStateClient struct {
	base string
	http *http.Client
}

func newMiniStateClient(base string) *miniStateClient {
	return &miniStateClient{base: base, http: &http.Client{Timeout: 1500 * time.Millisecond}}
}

func (c *miniStateClient) get() (miniWindowState, error) {
	res, err := c.http.Get(c.base + "/mini/state")
	if err != nil {
		return miniWindowState{}, err
	}
	defer res.Body.Close()
	var st miniWindowState
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil {
		return miniWindowState{}, err
	}
	return st, nil
}

func (c *miniStateClient) post(st miniWindowState) (miniWindowState, error) {
	body, err := json.Marshal(st)
	if err != nil {
		return st, err
	}
	res, err := c.http.Post(c.base+"/mini/state", "application/json", bytes.NewReader(body))
	if err != nil {
		return st, err
	}
	defer res.Body.Close()
	var out miniWindowState
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return st, err
	}
	return out, nil
}

const (
	miniTickMs      = 40   // 光标/位置/热键的轮询间隔
	miniSyncTicks   = 8    // 每 8 个 tick（≈320ms）跟主进程对一次状态
	miniMoveCornerM = 700  // 拖完静默这么久才把位置写回主进程
	miniToolbarH    = 27   // mini.html 底部工具栏 #bar 的高度，菜单按钮都在这一条上
	vkLButton       = 0x01 // 鼠标左键（GetAsyncKeyState），按住时冻结热区判定
)

// loopMiniWindowState 是小地图进程里的主循环：
//   - 跟主进程对状态（透明度、穿透）；
//   - 光标落在标题栏或底部工具栏时临时取消穿透：前者好拖窗口，后者好点按钮；
//   - 拖完之后把新位置写回主进程；
//   - 监听 Ctrl+Alt+M —— 穿透开着时窗口点不动，必须留一个键盘出口。
func loopMiniWindowState(base string, hwnd uintptr) {
	client := newMiniStateClient(base)
	var st miniWindowState // 主进程认可的权威状态
	var last miniWindowState
	var have bool
	var prevM bool

	var captureVisible bool
	var lastRect winRect
	var haveRect bool
	var rectDirty bool
	var lastMoveAt time.Time
	alignTries := 0
	tick := 0
	hotZone := false // 光标是否停在要接收鼠标的那两条带上（标题栏 / 底部工具栏）

	for {
		if tick%miniSyncTicks == 0 {
			if got, err := client.get(); err == nil {
				if !have || got.Opacity != st.Opacity || got.ClickThrough != st.ClickThrough || got.X != st.X || got.Y != st.Y || got.Capture != st.Capture {
					st = got
					if !have {
						have = true
						logEvent("mini window state opacity=%.2f clickThrough=%v pos=%d,%d", st.Opacity, st.ClickThrough, st.X, st.Y)
					}
				}
			}
		}

		// 窗口刚建出来时 WebView2 可能先把它摆回自己记住的位置，把创建时的 SetWindowPos 盖掉。
		// 这里在开头一秒内反复以状态文件为准对齐一次，之后就不再插手（拖动由用户说了算）。
		if have && hasMiniPosition(st) && alignTries < 25 {
			if r, ok := getMiniWindowRect(hwnd); ok {
				x, y := clampMiniPosition(st)
				if int(r.Left) != x || int(r.Top) != y {
					procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoActivate)
					alignTries++
				} else {
					alignTries = 25
				}
			}
		}

		// 穿透时整窗不收鼠标，只能按光标位置临时开口子：标题栏给拖动、底部工具栏给按钮。
		// 按住左键期间冻结判定 —— 拖透明度滑块时手会上下飘出那一条，一松判定就闪回穿透、拖动断掉。
		if inHot, _, ok := cursorInHotZone(hwnd); ok && !keyDown(vkLButton) {
			hotZone = inHot
		}
		effective := st
		if st.ClickThrough && hotZone {
			effective.ClickThrough = false
		}
		if !have || effective.Opacity != last.Opacity || effective.ClickThrough != last.ClickThrough {
			applyMiniWindowState(hwnd, effective)
			last = effective
		}
		// 抓帧周期里滑块可能已经被页面写回状态（change 事件 → mini/state → st），
		// 但"状态没变就不重设窗口样式"那条分支会跳过 applyMiniWindowState，
		// 所以这里每轮都把整窗不透明度对齐一次，保证拖完滑块下一帧就生效。
		miniAlpha = mapAlpha(st.Opacity)

		// 窗口被拖走了 → 记下来，静默 700ms 之后写回主进程
		if r, ok := getMiniWindowRect(hwnd); ok && r.Right > r.Left {
			if !haveRect {
				lastRect, haveRect = r, true
			} else if r.Left != lastRect.Left || r.Top != lastRect.Top || r.Right != lastRect.Right || r.Bottom != lastRect.Bottom {
				lastRect = r
				lastMoveAt = time.Now()
				rectDirty = true
			} else if rectDirty && time.Since(lastMoveAt) > miniMoveCornerM*time.Millisecond {
				next := st
				next.X, next.Y = int(r.Left), int(r.Top)
				if saved, err := client.post(next); err == nil {
					st = saved
					logEvent("mini window moved %d,%d", saved.X, saved.Y)
				}
				rectDirty = false
			}
		}

		if keyDown(vkControl) && keyDown(vkMenu) {
			down := keyDown(0x4D) // 'M'
			if down && !prevM && have {
				next := st
				next.ClickThrough = !next.ClickThrough
				if saved, err := client.post(next); err == nil {
					st = saved
					applyMiniWindowState(hwnd, saved)
					last = saved
					logEvent("mini window hotkey clickThrough=%v", saved.ClickThrough)
				}
			}
			prevM = down
		} else {
			prevM = false
		}

		// 调试截图：主进程要求临时可见时才撤掉隐身。
		if st.Capture != captureVisible {
			captureVisible = st.Capture
			if st.Capture {
				procSetWindowDisplayAffinity.Call(hwnd, uintptr(wdaNone))
				logEvent("mini capture visible (debug) hwnd=%v", hwnd)
			} else {
				procSetWindowDisplayAffinity.Call(hwnd, uintptr(wdaExcludeFromCapture))
				logEvent("mini capture excluded again hwnd=%v", hwnd)
			}
		}

		// 置顶保活：全屏游戏、其它 topmost 窗口出现、样式重挂都可能把 WS_EX_TOPMOST 弄掉，
		// 一掉小地图就被压在游戏/浏览器下面，表现就是"小地图不见了"。每 ~1.5s 纠一次。
		if tick%38 == 0 {
			if ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle)); ex&uintptr(wsExTopmost) == 0 {
				procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
				logEvent("mini window topmost re-asserted hwnd=%v", hwnd)
			}
		}

		// 子窗清刷：WebView2 的画布/输入层是随页面加载陆续建出来的，
		// 首轮扫到的往往只有一个空壳 host 窗。这里每个抓帧周期重扫一次，
		// 新冒出来的子窗也能被清掉 class brush，否则它自己那块不透明底会
		// 一直被 PrintWindow 抓进去，表现就是"页面能透明、四周却是一块板"。
		if tick == 0 || tick%layeredPollTick == 0 {
			installMiniWindowProc(hwnd)
			enableWebviewTransparency(hwnd)
		}

		// 逐像素合成：每 layeredPollTick 个 tick 抓一帧交给 UpdateLayeredWindow。
		// 走通了 miniLayeredOn 就置位，此后父窗 WM_ERASEBKGND 不再画面板色
		// （那块颜色会被抓进 DIB 变成实心块，反而挡住游戏画面）。
		if !miniColorKey && !miniNativeComposite && (!miniLayeredOn || tick%layeredPollTick == 0) {
			if engineLayeredFrame(hwnd) {
				miniLayeredOn = true
			}
		}

		time.Sleep(miniTickMs * time.Millisecond)
		tick++
	}
}
