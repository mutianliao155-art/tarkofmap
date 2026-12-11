//go:build windows

package main

// 鼠标取价的浮层：一块无焦点、不吃鼠标、永远压在最上面的原生 GDI 小卡片。
//
// 为什么不用 WebView2：
//   - 取价是「按一次键、眼睛盯着游戏」的瞬时反馈，起一个 WebView2 要几百毫秒、
//     常驻又是另一个渲染进程；小地图那套视觉托管（DirectComposition）只该有一个。
//   - 这里要画的是一张 286×152 的文字卡：底色 + 一圈边框 + 四行字，GDI 足够，
//     而且建窗到出画可以控制在几毫秒内。
//
// 为什么不许 LWA_ALPHA：整窗乘 alpha 会把文字一起冲淡（小地图 v1.3.1 就是这么翻车的），
// 而且 SetLayeredWindowAttributes 要求 WS_EX_LAYERED —— 分层窗与游戏的独占/半独占合成
// 叠在一起时会出现「卡片变半透明鬼影」。要圆角就用 SetWindowRgn 真裁一块。
//
// 无焦点的四个条件缺一不可：
//  1. WS_EX_NOACTIVATE —— 点它也不抢前台（热键按下时游戏必须继续吃输入）；
//  2. WS_EX_TOOLWINDOW —— 不出现在 Alt+Tab / 任务栏里；
//  3. WS_EX_TRANSPARENT —— 鼠标穿透，卡片压在准星上也不会挡住射击；
//  4. 显示只走 SW_SHOWNOACTIVATE + SetWindowPos(SWP_NOACTIVATE)，绝不 SetForegroundWindow。
//
// 线程模型：Win32 窗口与它的消息循环必须同线程，所以建窗和 GetMessageW 循环都在
// 一条 LockOSThread 的 goroutine 里。外部（热键 worker / HTTP handler）只往 peekCmds
// 投一条命令，再 PostMessage 把窗口线程从 GetMessageW 里叫醒 —— 画面永远只在窗口线程动，
// 不存在跨线程改 hwnd 状态。

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// ===== 尺寸与时长 =====

const (
	// peekCardW / peekCardH 是卡片的逻辑尺寸（像素）。286 宽刚好放得下
	// 「跳蚤 1,234,567」这种七位数价格而不折行；152 高装得下名字 + 三个价 + 原文。
	peekCardW = 286
	peekCardH = 152

	// 光标右下偏移：贴着光标但不压住它指着的那一格。
	peekCardGapX = 18
	peekCardGapY = 20

	// 圆角半径 8px（SetWindowRgn 用的是直径，见 applyPeekRoundRegion）。
	peekCardRadius = 8

	// 三条自动隐藏时长，按卡片种类各用一条。
	peekCardTTL = 6 * time.Second         // 正常结果：足够读完三个价
	peekMsgTTL  = 2600 * time.Millisecond // 错误提示：一眼扫完就收
	peekLoadTTL = 15 * time.Second        // 「识别中…」：与 peekOCRTimeout 同量级，卡住了也别永远挂着

	// peekHideSettle 是 hidePeekCard() 隐藏之后额外等的时间。DWM 合成有延迟，
	// 刚 ShowWindow(SW_HIDE) 就 BitBlt 会把上一帧的浮层抓进 OCR 图（60Hz 一帧 16.7ms，
	// 25ms 是留了一帧余量）。
	peekHideSettle = 25 * time.Millisecond
	// peekHideWait 是 hidePeekCard() 等窗口线程回话的上限。窗口线程要是卡住/正在销毁，
	// 取价链路不能陪它挂着 —— 超时就当已经隐藏。
	peekHideWait = 250 * time.Millisecond
	// peekWindowReadyWait 是「窗口还没建好」时等待的上限（首次按热键）。
	peekWindowReadyWait = 600 * time.Millisecond
)

// ===== Win32 常量 =====

const (
	peekWSPopup = 0x80000000

	peekWSExNoActivate  = 0x08000000
	peekWSExToolWindow  = 0x00000080
	peekWSExTopmost     = 0x00000008
	peekWSExTransparent = 0x00000020

	peekSWShowNoActivate = 4 // SW_SHOWNOACTIVATE
	peekSWHide           = 0 // SW_HIDE

	peekWMPaint      = 0x000F
	peekWMTimer      = 0x0113
	peekWMEraseBkgnd = 0x0014
	// peekWMWake 是我们自己的「有一条命令到了」信号（wmApp 在 ui_windows.go 里，
	// 托盘消息占了 +1，这里用 +2）。
	peekWMWake = wmApp + 2

	// MonitorFromPoint 的 dwFlags：取离这个点最近的那台显示器，
	// 光标落在屏幕缝隙/负坐标副屏时也能给出一个可用的工作区。
	peekMonitorDefaultToNearest = 2

	peekBkTransparent = 1 // TRANSPARENT
	peekCharSet       = 1 // DEFAULT_CHARSET
	peekClearType     = 5 // CLEARTYPE_QUALITY

	// 三个 SetTimer 的 id。每次显示前三个一起 KillTimer —— 这就是「连按刷新重置」。
	peekTimerResult = 1
	peekTimerMsg    = 2
	peekTimerLoad   = 3
)

// ===== 配色（COLORREF 是 0x00BBGGRR，不是 RGB 顺序）=====

const (
	peekColorBG      uint32 = 0x16100C // #0c1016
	peekColorBorder  uint32 = 0x2E2318 // #18232e
	peekColorText    uint32 = 0xF6EEE8 // #e8eef6
	peekColorDim     uint32 = 0xA8988B // #8b98a8
	peekColorFaint   uint32 = 0x7D6B5D // #5d6b7d
	peekColorGreen   uint32 = 0x8AE035 // #35e08a 跳蚤价
	peekColorRed     uint32 = 0x6B6BFF // #ff6b6b 错误
	peekColorAccentL uint32 = 0xEB6F2F // #2f6feb 左侧强调条（识别中）
)

// ===== 用到的 Win32 过程 =====
//
// CreateCompatibleDC / CreateCompatibleBitmap / SelectObject / DeleteObject / DeleteDC /
// BitBlt / GetDC / ReleaseDC 已经在 peek_capture.go 里声明过（同包），直接复用，
// 别再建一份同名句柄的 Proc —— 两份 Proc 指向同一个导出，白占内存还容易只改一处。

var (
	procPeekMonitorFromPoint = user32.NewProc("MonitorFromPoint")
	procPeekGetMonitorInfoW  = user32.NewProc("GetMonitorInfoW")
	procPeekSetWindowRgn     = user32.NewProc("SetWindowRgn")
	procPeekBeginPaint       = user32.NewProc("BeginPaint")
	procPeekEndPaint         = user32.NewProc("EndPaint")
	procPeekSetTimer         = user32.NewProc("SetTimer")
	procPeekKillTimer        = user32.NewProc("KillTimer")
	procPeekFillRect         = user32.NewProc("FillRect")
	procPeekFrameRect        = user32.NewProc("FrameRect")

	procPeekCreateRoundRectRgn    = gdi32.NewProc("CreateRoundRectRgn")
	procPeekCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	procPeekCreateFontW           = gdi32.NewProc("CreateFontW")
	procPeekSetBkMode             = gdi32.NewProc("SetBkMode")
	procPeekSetTextColor          = gdi32.NewProc("SetTextColor")
	procPeekTextOutW              = gdi32.NewProc("TextOutW")
	procPeekGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
)

// ===== 结构 =====

// peekRect 是纯整数矩形。刻意不用 winRect（int32）：placePeekCard 是纯函数，
// 要能拿普通 int 做用例与边界推导，测试里也不必到处写 int32(...)。
type peekRect struct {
	Left, Top, Right, Bottom int
}

// peekMonitorInfo 对应 MONITORINFO（40 字节）。只要 rcWork，不需要 MONITORINFOEX 的
// 设备名 —— 我们不做「按屏记住位置」，每次都按光标当下所在的屏算。
type peekMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// peekPaintStruct 对应 PAINTSTRUCT。x64 下 72 字节；RgbReserved 是 32 字节保留区。
type peekPaintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     winRect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type peekTextSize struct {
	Cx, Cy int32
}

// peekCardKind 决定画什么、用哪条自动隐藏时长。
type peekCardKind int

const (
	peekCardLoading peekCardKind = iota // 「识别中…」
	peekCardResult                      // 物品名 + 三个价
	peekCardError                       // 失败原因
)

// peekCard 是一帧要画的内容。只有窗口线程读它。
type peekCard struct {
	Kind  peekCardKind
	Title string
	Flea  int64
	Avg24 int64
	Base  int64
	// Note 是副标题：结果卡里是 OCR 认出来的那行原文，错误卡里是失败原因。
	Note string
	// Sub 是右下角的统计信息（OCR 行数 / 耗时）。
	Sub string
}

type peekCmdKind int

const (
	peekCmdShow peekCmdKind = iota
	peekCmdHide
)

// peekCmd 是跨线程投递的一帧指令。ack 只给 hide 用：hidePeekCard 要等到
// 窗口真的不可见了才去截屏。
type peekCmd struct {
	Kind   peekCmdKind
	Cx, Cy int
	Card   peekCard
	Ack    chan struct{}
}

// ===== 纯函数：摆位 =====

// placePeekCard 算卡片的屏幕左上角。
//
// 规则按优先级：
//  1. 优先光标右下 (cx+18, cy+20) —— 那里通常没有正在读的物品名；
//  2. 右侧放不下就整体翻到左边 cx-cardW-18，下方放不下就翻到上边 cy-cardH-20；
//  3. 最后夹进工作区 wa（rcWork，已排除任务栏）。
//
// 第 3 步不是保险丝而是必需品：光标压在工作区右下角时，翻转后的卡片仍然会越过边界
// （光标在任务栏上时 cy 甚至大于 wa.Bottom），只翻转不夹取就会把卡片画到屏幕外。
func placePeekCard(cx, cy int, wa peekRect, cardW, cardH int) (int, int) {
	if cardW <= 0 {
		cardW = peekCardW
	}
	if cardH <= 0 {
		cardH = peekCardH
	}
	x := cx + peekCardGapX
	if x+cardW > wa.Right {
		x = cx - cardW - peekCardGapX
	}
	y := cy + peekCardGapY
	if y+cardH > wa.Bottom {
		y = cy - cardH - peekCardGapY
	}
	// 先夹上界再夹下界：工作区比卡片还窄时，最终落在 wa.Left / wa.Top，
	// 不会出现「负宽」那种右上角比左上角还靠左的退化矩形。
	if maxX := wa.Right - cardW; x > maxX {
		x = maxX
	}
	if x < wa.Left {
		x = wa.Left
	}
	if maxY := wa.Bottom - cardH; y > maxY {
		y = maxY
	}
	if y < wa.Top {
		y = wa.Top
	}
	return x, y
}

// ===== 工作区 =====

// peekWorkArea 返回光标所在显示器的工作区（rcWork，已扣掉任务栏）。
// 取不到显示器信息时退回主屏，再退就返回一块刚好放下卡片的假工作区 ——
// 任何一层都不能返回空矩形，否则 placePeekCard 的夹取会把卡片钉在 (0,0)。
func peekWorkArea(cx, cy int) peekRect {
	pt := winPoint{X: int32(cx), Y: int32(cy)}
	hmon, _, _ := procPeekMonitorFromPoint.Call(uintptr(unsafe.Pointer(&pt)), peekMonitorDefaultToNearest)
	if hmon != 0 {
		var mi peekMonitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procPeekGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			r := peekRect{
				Left:   int(mi.RcWork.Left),
				Top:    int(mi.RcWork.Top),
				Right:  int(mi.RcWork.Right),
				Bottom: int(mi.RcWork.Bottom),
			}
			if r.Right > r.Left && r.Bottom > r.Top {
				return r
			}
		}
	}
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if int(int32(w)) > 0 && int(int32(h)) > 0 {
		return peekRect{Left: 0, Top: 0, Right: int(int32(w)), Bottom: int(int32(h))}
	}
	return peekRect{Left: 0, Top: 0, Right: peekCardW, Bottom: peekCardH}
}

// ===== 状态与生命周期 =====

var (
	peekMu       sync.Mutex
	peekHwnd     uintptr
	peekLaunched bool
	peekReady    = make(chan struct{})
	peekReadyOne sync.Once
	peekCmds     = make(chan peekCmd, 8)

	// peekShowing 只由窗口线程读写：命令处理和 WM_PAINT 都在同一条线程上，
	// 所以不需要加锁，也不许别处的 goroutine 碰它。
	peekShowing peekCard
)

func peekMarkReady() {
	peekReadyOne.Do(func() { close(peekReady) })
}

// startPeekWindow 起窗口线程（幂等）。第一次按热键时才建窗：不按取价的人
// 不该为一张卡片多背一个窗口对象。
func startPeekWindow() {
	peekMu.Lock()
	if peekLaunched {
		peekMu.Unlock()
		return
	}
	peekLaunched = true
	peekMu.Unlock()
	go peekWindowLoop()
}

func peekWindowLoop() {
	// 窗口必须与消息循环同线程：GetMessageW 只给调用它的那条线程发消息。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		if r := recover(); r != nil {
			logEvent("peek overlay window loop panic: %v\n%s", r, debug.Stack())
		}
		peekMarkReady()
		peekMu.Lock()
		peekHwnd = 0
		peekMu.Unlock()
	}()

	hinst := moduleHandle()
	classPtr, err := syscall.UTF16PtrFromString("TarkovLocalMapPeekCard")
	if err != nil {
		return
	}
	wc := wndClassExW{
		LpfnWndProc:   syscall.NewCallback(peekCardWndProc),
		HInstance:     hinst,
		LpszClassName: classPtr,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	titlePtr, _ := syscall.UTF16PtrFromString("TarkovLocalMapPeekCard")
	hwnd, _, callErr := procCreateWindowExW.Call(
		uintptr(peekWSExNoActivate|peekWSExToolWindow|peekWSExTopmost|peekWSExTransparent),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(peekWSPopup),
		0, 0, peekCardW, peekCardH,
		0, 0, hinst, 0,
	)
	if hwnd == 0 {
		logEvent("peek overlay window not created: %v", callErr)
		return
	}
	applyPeekRoundRegion(hwnd)

	peekMu.Lock()
	peekHwnd = hwnd
	peekMu.Unlock()
	peekMarkReady()
	// 建窗期间投进来的命令（第一次按热键就是这个时序）在这里补处理。
	peekDrainCmds(hwnd)

	for {
		var msg winMsg
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// applyPeekRoundRegion 把窗口裁成 8px 圆角。
// SetWindowRgn 成功后这块 HRGN 归窗口所有，不许再 DeleteObject（删了窗口下次重绘会读到野句柄）。
func applyPeekRoundRegion(hwnd uintptr) {
	rgn, _, _ := procPeekCreateRoundRectRgn.Call(0, 0, peekCardW+1, peekCardH+1,
		peekCardRadius*2, peekCardRadius*2)
	if rgn == 0 {
		return
	}
	if ok, _, _ := procPeekSetWindowRgn.Call(hwnd, rgn, 1); ok == 0 {
		procPeekDeleteObject.Call(rgn)
	}
}

// ===== 窗口过程 =====

func peekCardWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case peekWMEraseBkgnd:
		// 背景由 WM_PAINT 的双缓冲整幅贴上去。这里再擦一遍只会在两次提交之间
		// 闪一块不属于卡片的底色（小地图窗口踩过同一个坑）。
		return 1
	case peekWMPaint:
		peekPaintCard(hwnd)
		return 0
	case peekWMTimer:
		// 6s / 2.6s / 15s 谁到点都只是收起卡片，不需要区分 id。
		peekHideCardWindow(hwnd)
		return 0
	case peekWMWake:
		peekDrainCmds(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// ===== 命令处理（全在窗口线程）=====

func peekDrainCmds(hwnd uintptr) {
	for {
		select {
		case c := <-peekCmds:
			peekApplyCmd(hwnd, c)
		default:
			return
		}
	}
}

func peekApplyCmd(hwnd uintptr, c peekCmd) {
	if c.Kind == peekCmdHide {
		peekHideCardWindow(hwnd)
		if c.Ack != nil {
			close(c.Ack)
		}
		return
	}
	peekShowing = c.Card
	x, y := placePeekCard(c.Cx, c.Cy, peekWorkArea(c.Cx, c.Cy), peekCardW, peekCardH)
	// 三个计时器一起清掉再只挂一个：连按时旧的那条（比如上一次的 6s）不会残留下来
	// 把刚显示的新卡片提前收走。
	peekKillTimers(hwnd)
	procShowWindow.Call(hwnd, peekSWShowNoActivate)
	procSetWindowPos.Call(hwnd, hwndTopmost,
		uintptr(uint32(int32(x))), uintptr(uint32(int32(y))),
		peekCardW, peekCardH,
		swpNoActivate|swpShowWindow)
	procInvalidateRect.Call(hwnd, 0, 1)
	if id, ttl := peekTimerOf(c.Card.Kind); id != 0 {
		procPeekSetTimer.Call(hwnd, uintptr(id), uintptr(ttl.Milliseconds()), 0)
	}
}

func peekTimerOf(kind peekCardKind) (uintptr, time.Duration) {
	switch kind {
	case peekCardLoading:
		return peekTimerLoad, peekLoadTTL
	case peekCardError:
		return peekTimerMsg, peekMsgTTL
	default:
		return peekTimerResult, peekCardTTL
	}
}

func peekKillTimers(hwnd uintptr) {
	for _, id := range [...]uintptr{peekTimerResult, peekTimerMsg, peekTimerLoad} {
		procPeekKillTimer.Call(hwnd, id)
	}
}

func peekHideCardWindow(hwnd uintptr) {
	peekKillTimers(hwnd)
	procShowWindow.Call(hwnd, peekSWHide)
}

// ===== 对外接口 =====

// showPeekLoading 在 (cx, cy) 旁亮一张「识别中…」卡片。
func showPeekLoading(cx, cy int) {
	startPeekWindow()
	peekPost(peekCmd{Kind: peekCmdShow, Cx: cx, Cy: cy, Card: peekLoadingCard()})
}

// showPeekResult 显示一次取价的结果（或错误提示）。
func showPeekResult(cx, cy int, res peekResult) {
	startPeekWindow()
	peekPost(peekCmd{Kind: peekCmdShow, Cx: cx, Cy: cy, Card: peekResultCard(res)})
}

// hidePeekCard 同步收起卡片，并等一小会儿让 DWM 合成出没有浮层的下一帧 ——
// 取价的下一步就是 BitBlt 截屏，浮层要是还留在屏幕上就会被 OCR 认进图里。
//
// 窗口还没建起来时直接返回：那种情况下屏幕上本来就没有卡片，等也没意义。
func hidePeekCard() {
	peekMu.Lock()
	hwnd := peekHwnd
	peekMu.Unlock()
	if hwnd == 0 {
		return
	}
	ack := make(chan struct{})
	select {
	case peekCmds <- peekCmd{Kind: peekCmdHide, Ack: ack}:
	default:
		// 队列满（连续狂按 / 窗口线程在慢慢画）：不陪它排队，
		// 反正下一次显示会先把计时器重置、把旧内容顶掉。
		time.Sleep(peekHideSettle)
		return
	}
	procPostMessageW.Call(hwnd, peekWMWake, 0, 0)
	select {
	case <-ack:
	case <-time.After(peekHideWait):
	}
	time.Sleep(peekHideSettle)
}

// peekPost 投一条命令并叫醒窗口线程。
//
// 「窗口还在建」这一拍必须先等 peekReady 再读 hwnd：否则命令已经躺在 channel 里，
// 而 PostMessage 因为读到 0 没发出去，窗口线程建完窗、drain 完、阻塞在 GetMessageW 上，
// 这条命令就一直没人处理（表现为第一次按热键「什么都没出现」）。
func peekPost(c peekCmd) {
	select {
	case peekCmds <- c:
	default:
		logEvent("peek overlay queue full, dropped card kind=%d", c.Kind)
		return
	}
	for i := 0; i < 2; i++ {
		peekMu.Lock()
		hwnd := peekHwnd
		peekMu.Unlock()
		if hwnd != 0 {
			procPostMessageW.Call(hwnd, peekWMWake, 0, 0)
			return
		}
		select {
		case <-peekReady:
		case <-time.After(peekWindowReadyWait):
			return
		}
	}
}

// ===== 卡片内容 =====

func peekLoadingCard() peekCard {
	return peekCard{
		Kind: peekCardLoading,
		Note: "抓图与识别一般 1 秒内完成，最长等 15 秒",
	}
}

func peekResultCard(res peekResult) peekCard {
	if res.Err != "" {
		return peekCard{
			Kind:  peekCardError,
			Title: "取价失败",
			Note:  res.Err,
			Sub:   peekStats(res),
		}
	}
	card := peekCard{
		Kind:  peekCardResult,
		Flea:  res.Flea,
		Avg24: res.Avg24,
		Base:  res.Base,
		Note:  res.Text,
		Sub:   peekStats(res),
	}
	if res.Item != nil {
		card.Title = res.Item.Name
	}
	if card.Title == "" {
		card.Title = "未识别到物品"
	}
	return card
}

func peekStats(res peekResult) string {
	switch {
	case res.Lines > 0 && res.Ms > 0:
		return fmt.Sprintf("OCR %d 行 · %dms", res.Lines, res.Ms)
	case res.Lines > 0:
		return fmt.Sprintf("OCR %d 行", res.Lines)
	case res.Ms > 0:
		return fmt.Sprintf("%dms", res.Ms)
	}
	return ""
}

// peekPrice 把价格写成带千分位的整数。0 表示这一项没数（items.json 里三个口径各自
// 独立回退，缺一个就是 0），写 — 而不是 0 —— 0 会被读成「这东西一文不值」。
func peekPrice(v int64) string {
	if v <= 0 {
		return "—"
	}
	digits := strconv.FormatInt(v, 10)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	b.WriteString(sign)
	for i, ch := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// ===== 绘制 =====

// peekPaintCard 双缓冲画一帧：先画进内存 DC，再整幅 BitBlt 到窗口。
// 直接画到窗口 DC 会在每行 TextOut 之间露出底色变化，字会闪。
func peekPaintCard(hwnd uintptr) {
	var ps peekPaintStruct
	hdc, _, _ := procPeekBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procPeekEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.Right), int(rc.Bottom)
	if w <= 0 || h <= 0 {
		return
	}

	memDC, _, _ := procPeekCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procPeekDeleteDC.Call(memDC)
	bmp, _, _ := procPeekCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return
	}
	old, _, _ := procPeekSelectObject.Call(memDC, bmp)
	// 顺序固定「恢复原对象 → 删位图」：位图还选在 DC 里时 DeleteObject 只是标记待删，
	// 句柄会一直挂着（peek_capture.go 里写了同一条规矩）。
	defer func() {
		if old != 0 && old != ^uintptr(0) {
			procPeekSelectObject.Call(memDC, old)
		}
		procPeekDeleteObject.Call(bmp)
	}()

	peekDrawCard(memDC, w, h)
	procPeekBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, uintptr(peekSrcCopy))
}

func peekDrawCard(hdc uintptr, w, h int) {
	card := peekShowing
	full := winRect{Right: int32(w), Bottom: int32(h)}
	peekFill(hdc, full, peekColorBG)
	peekFrame(hdc, full, peekColorBorder)

	accent := peekColorAccentL
	switch card.Kind {
	case peekCardError:
		accent = peekColorRed
	case peekCardResult:
		accent = peekColorGreen
	}
	peekFill(hdc, winRect{Right: 3, Bottom: int32(h)}, accent)

	x := 16
	maxW := w - x - 14

	fontTitle := peekCreateFont(16, 700)
	fontPrice := peekCreateFont(22, 700)
	fontBody := peekCreateFont(13, 400)
	fontNote := peekCreateFont(12, 400)
	fontBadge := peekCreateFont(11, 400)
	defer func() {
		for _, f := range [...]uintptr{fontTitle, fontPrice, fontBody, fontNote, fontBadge} {
			if f != 0 {
				procPeekDeleteObject.Call(f)
			}
		}
	}()

	switch card.Kind {
	case peekCardLoading:
		peekText(hdc, fontTitle, peekColorText, "识别中…", x, 30, maxW)
		peekText(hdc, fontBody, peekColorDim, "正在读取光标处的物品", x, 60, maxW)
		peekLines(hdc, fontNote, peekColorFaint, card.Note, x, 86, maxW, 3, 17)

	case peekCardError:
		peekText(hdc, fontTitle, peekColorRed, card.Title, x, 16, maxW)
		peekLines(hdc, fontNote, peekColorDim, card.Note, x, 46, maxW, 4, 18)
		peekText(hdc, fontBadge, peekColorFaint, card.Sub, x, h-22, maxW)

	default:
		peekText(hdc, fontTitle, peekColorText, card.Title, x, 12, maxW)
		peekText(hdc, fontPrice, peekColorGreen, "跳蚤 "+peekPrice(card.Flea), x, 36, maxW)
		peekText(hdc, fontBody, peekColorDim, "24h 均价  "+peekPrice(card.Avg24), x, 68, maxW)
		peekText(hdc, fontBody, peekColorDim, "基础价    "+peekPrice(card.Base), x, 88, maxW)
		if card.Note != "" {
			peekText(hdc, fontNote, peekColorFaint, "「"+card.Note+"」", x, 112, maxW)
		}
		peekText(hdc, fontBadge, peekColorFaint, card.Sub, x, h-20, maxW)
	}
}

func peekFill(hdc uintptr, rc winRect, color uint32) {
	brush, _, _ := procPeekCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	defer procPeekDeleteObject.Call(brush)
	procPeekFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
}

// peekFrame 用 FrameRect 画一圈 1px 边框。它按 brush 走、不看当前 pen，
// 所以不必 CreatePen / 选进 DC 再恢复。直角由 SetWindowRgn 的圆角裁掉。
func peekFrame(hdc uintptr, rc winRect, color uint32) {
	brush, _, _ := procPeekCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	defer procPeekDeleteObject.Call(brush)
	procPeekFrameRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
}

func peekCreateFont(height, weight int) uintptr {
	face, err := syscall.UTF16PtrFromString("Microsoft YaHei")
	if err != nil {
		return 0
	}
	f, _, _ := procPeekCreateFontW.Call(
		uintptr(int32(-height)), // 负值 = 字符高度（不是格子高度）
		0, 0, 0,
		uintptr(weight),
		0, 0, 0, // italic / underline / strikeout
		uintptr(peekCharSet),
		0, 0, // out precision / clip precision
		uintptr(peekClearType),
		0, // pitch & family
		uintptr(unsafe.Pointer(face)),
	)
	return f
}

// peekText 画一行。text 会按 maxW 截断并补「…」，绝不画出卡片外。
func peekText(hdc uintptr, font uintptr, color uint32, text string, x, y, maxW int) {
	if text == "" {
		return
	}
	if font != 0 {
		if old, _, _ := procPeekSelectObject.Call(hdc, font); old != 0 && old != ^uintptr(0) {
			defer procPeekSelectObject.Call(hdc, old)
		}
	}
	procPeekSetBkMode.Call(hdc, peekBkTransparent)
	procPeekSetTextColor.Call(hdc, uintptr(color))
	line := peekFit(hdc, text, maxW)
	u, err := syscall.UTF16FromString(line)
	if err != nil || len(u) <= 1 {
		return
	}
	procPeekTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

// peekLines 按像素宽度折行，最多 maxLines 行（最后一行超出就截断补「…」）。
func peekLines(hdc uintptr, font uintptr, color uint32, text string, x, y, maxW, maxLines, lineH int) {
	if text == "" || maxLines <= 0 {
		return
	}
	if font != 0 {
		if old, _, _ := procPeekSelectObject.Call(hdc, font); old != 0 && old != ^uintptr(0) {
			defer procPeekSelectObject.Call(hdc, old)
		}
	}
	for i, line := range peekWrap(hdc, text, maxW, maxLines) {
		peekTextLine(hdc, color, line, x, y+i*lineH, maxW)
	}
}

// peekTextLine 是「字体已经选好」时的单行绘制，供 peekLines 用（避免每次重新选字体，
// 也避免 peekText 里的 defer 在循环里堆一叠）。
func peekTextLine(hdc uintptr, color uint32, text string, x, y, maxW int) {
	if text == "" {
		return
	}
	procPeekSetBkMode.Call(hdc, peekBkTransparent)
	procPeekSetTextColor.Call(hdc, uintptr(color))
	line := peekFit(hdc, text, maxW)
	u, err := syscall.UTF16FromString(line)
	if err != nil || len(u) <= 1 {
		return
	}
	procPeekTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

// peekWrap 按当前字体的像素宽度折行（中文没有空格，只能按字符收）。
func peekWrap(hdc uintptr, text string, maxW, maxLines int) []string {
	if text == "" || maxW <= 0 || maxLines <= 0 {
		return nil
	}
	runes := []rune(text)
	out := make([]string, 0, maxLines)
	start := 0
	for start < len(runes) {
		if len(out) == maxLines-1 {
			out = append(out, peekFit(hdc, string(runes[start:]), maxW))
			break
		}
		end := len(runes)
		for end > start+1 {
			if w, _ := peekTextWidth(hdc, string(runes[start:end])); w <= maxW {
				break
			}
			end--
		}
		out = append(out, string(runes[start:end]))
		start = end
	}
	return out
}

// peekFit 按像素宽度截断一行，末尾补「…」。
func peekFit(hdc uintptr, text string, maxW int) string {
	if text == "" || maxW <= 0 {
		return text
	}
	if w, _ := peekTextWidth(hdc, text); w <= maxW {
		return text
	}
	const ellipsis = "…"
	runes := []rune(text)
	for n := len(runes) - 1; n > 0; n-- {
		cand := string(runes[:n]) + ellipsis
		if w, _ := peekTextWidth(hdc, cand); w <= maxW {
			return cand
		}
	}
	return ellipsis
}

func peekTextWidth(hdc uintptr, text string) (int, int) {
	if text == "" {
		return 0, 0
	}
	u, err := syscall.UTF16FromString(text)
	if err != nil || len(u) <= 1 {
		return 0, 0
	}
	var sz peekTextSize
	ok, _, _ := procPeekGetTextExtentPoint32W.Call(hdc,
		uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 {
		return 0, 0
	}
	return int(sz.Cx), int(sz.Cy)
}
