//go:build windows

package main

// 小地图窗口的透明度、鼠标穿透与位置。
//
// 透明是**逐像素**的：WebView2 走视觉托管（DirectComposition，见 ui_windows.go 的
// createMiniWebview Composition:true），页面里画成透明的像素立刻透出背后的游戏画面 ——
// DWM 在合成层直接做，0 延迟、0 截屏、录屏/串流里照常可见。所以：
//   - 底板与楼体填充的浓淡由页面自己的 CSS 变量决定（--panel-alpha / --fill-alpha），
//     墙线/道路/房间号/任务圈/箭头/标题栏/底栏恒定 100% 不透明；
//   - 我们**不**再抓帧（PrintWindow / BitBlt / UpdateLayeredWindow 全删了）；
//   - 也**不**在顶层窗上叠 WS_EX_LAYERED + LWA_ALPHA：视觉托管窗带
//     WS_EX_NOREDIRECTIONBITMAP，再叠分层样式等于把两条合成路径拧在一起
//     （整窗被二次混合 = 地图发灰、或画面直接消失）。窗口透明度**只**由页面像素决定。
//
// 鼠标穿透靠另一个扩展样式 WS_EX_TRANSPARENT：WebView2 的合成面照旧渲染，只是点击
// 不再落在这扇窗上，于是能当"贴在游戏画面上的一层"用。
//
// 穿透的代价是整扇窗收不到鼠标，连自己都拖不动。所以这里留了两条路：
//   1. 光标移到窗口标题栏或底部按钮栏（两条"热区"）时临时取消穿透 —— 想挪位置就把
//      鼠标甩到标题栏拖；光标一离开热区，穿透自动恢复。用 GetCursorPos 轮询判断，
//      不需要窗口收到消息。
//   2. Ctrl+Alt+M 全局切换穿透 / 可操作（穿透时键盘是唯一的出口）。
// 窗口位置跟着存进 mini-window.json，下次开在原来的地方。
//
// 状态文件主进程是唯一的写者：页面和热键都 POST 给主进程，小地图进程轮询再应用。
// 两个进程各写一份会互相覆盖。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
)

const (
	gwlExStyle      = ^uintptr(19) // -20（GWL_EXSTYLE）在 uintptr 下的补码
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020

	// 鼠标消息：视觉托管下要自己转发给页面（值同时是 COREWEBVIEW2_MOUSE_EVENT_KIND）。
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	wmMouseWheel  = 0x020A
	wmMouseHWheel = 0x020E

	miniToolbarClient = 27 // mini.html #bar 的高度（CSS 像素），客户区底部这一条
	miniTitleCSS      = 22 // mini.html #title 的高度（CSS 像素），客户区顶部这一条

	// 不透明度下限 0：滑块允许拖到 0% —— 底板与楼体填充全透，
	// 只剩墙线/道路/文字/任务圈/箭头这些 100% 不透明的线框，等于一张"透视地形图"。
	// 上限 1.0 = 实心板。浓淡只作用于页面填充，不再乘整窗 alpha。
	miniOpacityMin = 0.0
	miniOpacityMax = 1.0

	smCxScreen  = 0
	smCyScreen  = 1
	smCyCaption = 4
	smCyFrame   = 33 // SM_CYFRAME = 33；32 是 SM_CXFRAME（横向边框），取错会把纵向边框算成横向的厚度

	// 虚拟桌面：整组显示器拼起来的那块矩形，左上角在左/上副屏时是负数。
	// 只认 SM_CXSCREEN/SM_CYSCREEN 会把副屏上的合法负坐标夹回主屏，
	// 表现就是「窗口拖到副屏立刻跳回来」。
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79

	// miniClampKeep 是「至少留在虚拟桌面里」的像素：标题条在窗口顶部，
	// 这一条露出来用户才拖得回来，所以横向纵向都保这么多。
	miniClampKeep = 120
)

var (
	procGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procSetClassLongPtrW  = user32.NewProc("SetClassLongPtrW")
	procInvalidateRect    = user32.NewProc("InvalidateRect")
	procEnumChildWindows  = user32.NewProc("EnumChildWindows")
	procUpdateWindow      = user32.NewProc("UpdateWindow")
)

// 用到的 Win32 过程。GetCursorPos / GetSystemMetrics / SetWindowPos / EnumWindows
// / GetClassNameW 在 ui_windows.go 已经声明过，直接用。
//
// 以前这里还挂着 SetLayeredWindowAttributes 与
// GetDC/ReleaseDC/DeleteObject/CreateCompatibleDC/CreateDIBSection/SelectObject/BitBlt
// —— 前者是"整窗一个 alpha"那条路，后者是"抓帧做背景"那条路，
// 两条都已被「视觉托管逐像素透明」取代，别再建回来。
var (
	procCallWindowProcW  = user32.NewProc("CallWindowProcW")
	procScreenToClient   = user32.NewProc("ScreenToClient")
	procRedrawWindow     = user32.NewProc("RedrawWindow")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procGetClassLongPtrW = user32.NewProc("GetClassLongPtrW")
	// GetDpiForWindow / GetDpiForSystem 用来把页面里的 CSS 像素（标题条 22px、
	// 底栏 27px）换算成窗口物理像素。Win10 1607 以前没有这两个导出，
	// NewProc 不会 panic，Call 会返回 err —— 调用方只看返回值即可。
	procGetDpiForWindow = user32.NewProc("GetDpiForWindow")
	procGetDpiForSystem = user32.NewProc("GetDpiForSystem")
)

const (
	// layeredPollTick 是"每 N 个状态 tick 做一次子窗清刷"的步长（tick 间隔 50ms）。
	layeredPollTick = 4
)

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
//
//	mini_window.go wakeMiniWebview()        —— 每 tick%4（≈160ms）一次
//	mini_window.go flagNoHitRediscover()    —— 递归里每个子窗一次（该函数已随
//	                                           UpdateLayeredWindow 旧链路删除）
//
// 小地图开着 ≈ 7 分钟就把 2000 个吃完，与日志里「开 10 分钟内必换个新 pid」
// 完全对上（23:06/23:17/23:31/23:37 四个 pid，每段都不超过 15 分钟）。
//
// 修法：闭包在包初始化时只建一次，用包级变量承接捕获值。
var (
	// enumChildMu 串行化「设置工作区 → EnumChildWindows → 收工」这一段，
	// 防止两个调用方（wakeMiniWebview 与别的扫描）互相覆盖工作区。
	// 注意：回调指针本身由 enumChildOnce 的 sync.Once 管，不能再借这把锁，
	// 否则 outer 已经持锁时进去就是自己锁自己。
	enumChildMu      sync.Mutex
	enumChildFn      func(uintptr) uintptr
	enumChildWrapped uintptr // 只建一次的回调指针
	enumChildInit    sync.Once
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

type miniWindowState struct {
	Opacity      float64 `json:"opacity"`      // 0.15 ~ 1
	ClickThrough bool    `json:"clickThrough"` // true = 鼠标穿透（默认）
	X            int     `json:"x,omitempty"`  // 窗口左上角，0 表示还没拖过（用居中）
	Y            int     `json:"y,omitempty"`
}

// 默认 0.92 且穿透：0.92 时底板几乎不透明但楼体填充还透出一点地形，
// 滑块可以从 0%（纯线框透视）一路拖到 100%（实心板），写回 mini-window.json。
var defaultMiniWindowState = miniWindowState{Opacity: 0.92, ClickThrough: true}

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
func mergeMiniWindowState(cur miniWindowState, opacity *float64, clickThrough *bool, x, y *int) miniWindowState {
	next := cur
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

// ── 逐像素透明（视觉托管）────────────────────────────────────────────────
//
// 合成方式只有一条：**页面自己画 alpha**。WebView2 走 DirectComposition 视觉托管，
// 页面里透明的像素在合成到桌面的那一刻就是透明的，DWM 不再对整窗做任何 alpha 混合。
// 所以窗口的浓淡 100% 由 mini.html → iframe 的 --panel-alpha / --fill-alpha 决定，
// Go 侧一个像素都不参与 —— 改成整窗 alpha 会把"墙线 100% 不透明"这条约定一起毁掉。
//
// 早先三条路都失败了，别再走：
//   1. 页面自己乘 opacity —— 楼体/墙/房间号一起糊成灰；
//   2. 整窗 WS_EX_LAYERED + LWA_ALPHA —— 与视觉托管的 WS_EX_NOREDIRECTIONBITMAP
//      互斥，叠上去要么整窗被二次混合发灰、要么合成面直接不显示；
//   3. PrintWindow → UpdateLayeredWindow 自绘 —— 与 WebView2 抢同一个分层面，闪。
//
// initLayered 因此只管"子类化 + 子窗底色清刷"两件事（名字留着，调用点不变）。

// initLayered 是小地图窗口的样式总入口（名字保留，调用点不变）：
//   - 子类化窗口过程：接管 WM_ERASEBKGND（父窗一个像素都不画，画面全由 WebView2 的
//     DComp 合成提交）并转发鼠标；
//   - 清一遍 WebView2 子窗的底色刷子，页面透明像素才不会被控件自己的底色盖住。
//
// **不挂 WS_EX_LAYERED / 不调 SetLayeredWindowAttributes**：视觉托管窗带
// WS_EX_NOREDIRECTIONBITMAP，分层样式与它互斥（见上面"逐像素透明"一段）。
func initLayered(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	// 子类化要早于任何绘制：WM_ERASEBKGND 若还是原过程在擦，每帧都会先被一块
	// 面板色填满再被覆盖，浪费且会闪。
	installMiniWindowProc(hwnd)
	// 子窗清刷这里先跑一次，后面 loopMiniWindowState 每轮还会重扫（WebView2 异步建窗）。
	enableWebviewTransparency(hwnd)
	logEvent("mini pixel transparency mode: opacity=%.2f (page alpha, no layered style)", loadMiniWindowState().Opacity)
}

// miniExStyleNeedsFix 回答「扩展样式里的鼠标穿透位是不是跟期望状态对不上」。
//
// 抽成纯函数是为了能脱离 Win32 单测（TestMiniExStyleNeedsFix）。用它的看门狗在
// loopMiniWindowState 里每 ~2s 复核一次：WebView2 重建合成面、进出全屏、样式被别处
// 重挂，都可能把 WS_EX_TRANSPARENT 弄丢或弄反 —— 丢了是「想穿透却挡住游戏准星」，
// 多了是「点热区没反应」。
//
// 只看 wsExTransparent 这一位，其余扩展样式位（WS_EX_TOPMOST、NOREDIRECTIONBITMAP …）
// 一律不参与判定：置顶由上面那条 tick%38 保活单独负责，混进来会让本函数常态为 true，
// 变成每 2s 白刷一次窗口样式（每次重挂样式 WebView2 都会重建合成面 → 画面闪）。
func miniExStyleNeedsFix(ex uintptr, clickThrough bool) bool {
	return (ex&uintptr(wsExTransparent) != 0) != clickThrough
}

// applyMiniWindowState 只切鼠标穿透（WS_EX_TRANSPARENT）。
//
// **绝不在这里碰分层样式**：窗口是视觉托管窗（WS_EX_NOREDIRECTIONBITMAP），
// 加 WS_EX_LAYERED 会把两条合成路径拧在一起。每改一次窗口样式，WebView2 都会重建
// 合成面、把已经合成的那帧丢掉，表现出来就是画面跟着闪。
// 透明度的浓淡由页面 CSS 变量负责，Go 侧不下发任何整窗 alpha。
func applyMiniWindowState(hwnd uintptr, st miniWindowState) {
	if hwnd == 0 {
		return
	}
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	next := ex
	// 只动穿透位；其余扩展样式原样保留。
	if st.ClickThrough {
		next |= uintptr(wsExTransparent)
	} else {
		next &^= uintptr(wsExTransparent)
	}
	if next != ex {
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), next)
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
//  1. WM_ERASEBKGND：直接答"已处理"，一个像素都不画。整幅画面由 WebView2 自己
//     的 DComp 合成提交，父窗再擦一遍底色就会在两次提交之间闪出一块面板色。
//  2. wmMiniPatch：子窗背景刷子清完之后，强制父窗重画一次，避免首帧黑底。
func miniWindowWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmNCHitTest:
		return miniHitTest(hwnd, lp)
	case wmEraseBkgnd:
		if hdc := wp; hdc != 0 {
			// 合成面由 WebView2 负责，真窗口的擦底留在 DWM 看不见的那层；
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

// cursorInHotZone 判断光标是否落在窗口里"要接收鼠标"的两条带（热区）上：
// 顶部标题栏（用来拖窗口）和底部工具栏（用来点按钮、拖透明度滑块）；
// 同一次轮询顺带回答"光标在不在窗口矩形内"，给悬停提亮用（省一次 GetCursorPos）。
//
// WS_EX_TRANSPARENT 是整窗开关，没有"按区域穿透"这回事，所以只能反过来做：
// 平时整窗穿透（鼠标都漏给游戏），光标进入这两条带时轮询发现、临时撤掉穿透，
// 让那一小块真正收到点击；光标回到地图区就恢复穿透。
//
// ok=false 表示窗口矩形或光标位置这次读不到，调用方应保持上一次判定（别抖）。
func cursorInHotZone(hwnd uintptr) (inHot, inWindow bool, r winRect, ok bool) {
	r, ok = getMiniWindowRect(hwnd)
	if !ok || r.Right <= r.Left || r.Bottom <= r.Top {
		return false, false, r, false
	}
	var pt winPoint
	ok2, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ok2 == 0 {
		return false, false, r, false
	}
	if pt.X < r.Left || pt.X >= r.Right || pt.Y < r.Top || pt.Y >= r.Bottom {
		return false, false, r, true
	}
	inWindow = true
	if pt.Y < r.Top+miniCaptionHeight(r) {
		return true, true, r, true
	}
	// 底部工具栏：客户区 27px + 下边框 + 一点容错，免得刚碰到按钮边缘就闪回穿透。
	frame, _, _ := procGetSystemMetrics.Call(smCyFrame)
	barH := int32(miniToolbarH) + int32(frame) + 8
	if limit := (r.Bottom - r.Top) / 3; barH > limit {
		barH = limit
	}
	if pt.Y >= r.Bottom-barH {
		return true, true, r, true
	}
	return false, true, r, true
}

// clampMiniRect 把窗口左上角夹进虚拟桌面 [vx, vx+vw) × [vy, vy+vh)。
//
// 纯函数，不碰 Win32：调用方从 virtualScreenRect() 拿桌面矩形，测试可以随便构造。
// 允许负坐标（主屏左侧/上方的副屏，窗口坐标可能就是 -1920 这类值），
// 只要求横竖各至少有 miniClampKeep 像素留在桌面内 —— 标题条在顶部，
// 保住了这一条，窗口就永远拖得回来。
//
// w/h 传 0（窗口还没建出来、量不到尺寸）时按「左上角不出界」处理，与旧行为一致。
func clampMiniRect(x, y, w, h, vx, vy, vw, vh int) (int, int) {
	if vw <= 0 || vh <= 0 {
		// 桌面矩形不可信：原样返回，别把好坐标改成 0。
		return x, y
	}
	keepW, keepH := miniClampKeep, miniClampKeep
	if w > 0 && w < keepW {
		keepW = w
	}
	if h > 0 && h < keepH {
		keepH = h
	}
	// 右下角至少留 keepW：x+w >= vx+keepW；左边距不超过 vx+vw-keepW。
	minX, maxX := vx+keepW-w, vx+vw-keepW
	if w <= 0 {
		minX = vx
	}
	if minX > maxX {
		// 窗口比虚拟桌面还宽：退回「左上角贴桌面左上角」，至少不是完全看不见的位置。
		minX, maxX = vx, vx
	}
	minY, maxY := vy+keepH-h, vy+vh-keepH
	if h <= 0 {
		minY = vy
	}
	if minY > maxY {
		minY, maxY = vy, vy
	}
	return clampInt(x, minX, maxX), clampInt(y, minY, maxY)
}

// clampInt 把 v 夹到 [low, high]。low 比 high 大时返回 low（窗口比桌面还大那种极端情况）。
func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

// virtualScreenRect 返回虚拟桌面矩形 (x, y, w, h)，左/上副屏时 x/y 是负数。
// 四个指标拿不到（0 或负）时退回主屏 (0, 0, cxScreen, cyScreen)；
// 主屏也拿不到就返回全 0，clampMiniRect 见到 vw<=0 会原样放行。
func virtualScreenRect() (int, int, int, int) {
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
	if int32(vw) <= 0 || int32(vh) <= 0 {
		cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
		cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
		if int32(cx) <= 0 || int32(cy) <= 0 {
			return 0, 0, 0, 0
		}
		return 0, 0, int(int32(cx)), int(int32(cy))
	}
	return int(int32(vx)), int(int32(vy)), int(int32(vw)), int(int32(vh))
}

// clampMiniPosition 把存下来的位置收回到虚拟桌面内（换过分辨率/拔过副屏时不至于开在墙外）。
// w/h 是窗口尺寸，量不到就传 0。
func clampMiniPosition(st miniWindowState, w, h int) (int, int) {
	vx, vy, vw, vh := virtualScreenRect()
	return clampMiniRect(st.X, st.Y, w, h, vx, vy, vw, vh)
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
	miniTickMs      = 50   // 光标/位置/热键/alpha 的轮询间隔（20Hz，够跟手又不烧 CPU）
	miniSyncTicks   = 8    // 每 8 个 tick（≈400ms）跟主进程对一次状态
	miniMoveCornerM = 700  // 拖完静默这么久才把位置写回主进程
	miniToolbarH    = 27   // mini.html 底部工具栏 #bar 的高度，菜单按钮都在这一条上
	vkLButton       = 0x01 // 鼠标左键（GetAsyncKeyState），按住时冻结热区判定
)

// loopMiniWindowState 是小地图进程里的主循环（50ms 一拍）：
//   - 跟主进程对状态（不透明度、穿透）；
//   - 光标落在标题栏或底部工具栏时临时取消穿透：前者好拖窗口，后者好点按钮；
//   - 拖完之后把新位置写回主进程；
//   - 监听 Ctrl+Alt+M —— 穿透开着时窗口点不动，必须留一个键盘出口。
//
// 不透明度只当作"状态"转发给页面（页面自己拉 /mini/state 或用本进程 POST 的结果），
// 这里**不**做任何整窗 alpha 计算与下发：窗口是视觉托管窗，浓淡由页面像素决定。
func loopMiniWindowState(base string, hwnd uintptr) {
	client := newMiniStateClient(base)
	var st miniWindowState // 主进程认可的权威状态
	var last miniWindowState
	var have bool
	var prevM bool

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
				if !have || got.Opacity != st.Opacity || got.ClickThrough != st.ClickThrough || got.X != st.X || got.Y != st.Y {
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
				x, y := clampMiniPosition(st, int(r.Right-r.Left), int(r.Bottom-r.Top))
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
		if inHot, _, _, ok := cursorInHotZone(hwnd); ok && !keyDown(vkLButton) {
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

		// 置顶保活：全屏游戏、其它 topmost 窗口出现、样式重挂都可能把 WS_EX_TOPMOST 弄掉，
		// 一掉小地图就被压在游戏/浏览器下面，表现就是"小地图不见了"。每 ~1.5s 纠一次。
		if tick%38 == 0 {
			if ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle)); ex&uintptr(wsExTopmost) == 0 {
				procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
				logEvent("mini window topmost re-asserted hwnd=%v", hwnd)
			}
		}

		// 穿透位保活（≈2s）：热区开口子、WebView2 重建合成面、别的程序重挂样式，
		// 都可能让 WS_EX_TRANSPARENT 与期望状态不一致。只在真的对不上时才写一次 ——
		// 每写一次 SetWindowLongPtrW 窗口都会重画，无条件重写就是画面持续闪。
		// 注意这里判的是 effective（热区已把穿透临时收起的那个），不是 st：
		// 拿 st 判会在光标停在标题条上时把窗口推回穿透，拖动当场断掉。
		if tick%40 == 0 {
			if ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle)); miniExStyleNeedsFix(ex, effective.ClickThrough) {
				applyMiniWindowState(hwnd, effective)
				logEvent("mini window exstyle re-asserted clickThrough=%v hwnd=%v", effective.ClickThrough, hwnd)
			}
		}

		// 子窗清刷：WebView2 的画布/输入层是随页面加载陆续建出来的，
		// 首轮扫到的往往只有一个空壳 host 窗。这里每个 layeredPollTick 重扫一次，
		// 新冒出来的子窗也能被清掉 class brush，否则它自己那块不透明底会
		// 盖住页面留白，表现就是"页面能透明、四周却是一块板"。
		if tick == 0 || tick%layeredPollTick == 0 {
			installMiniWindowProc(hwnd)
			enableWebviewTransparency(hwnd)
		}

		time.Sleep(miniTickMs * time.Millisecond)
		tick++
	}
}
