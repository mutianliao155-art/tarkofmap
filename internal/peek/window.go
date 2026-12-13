//go:build windows

package peek

// window.go —— 鼠标取价的浮层：一块无焦点、不吃鼠标、永远压在最上面的原生 GDI 小卡片（L2）。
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
// 一条 LockOSThread 的 goroutine 里。外部（热键 worker / HTTP handler）只往 cmds
// 投一条命令，再 PostMessage 把窗口线程从 GetMessageW 里叫醒 —— 画面永远只在窗口线程动，
// 不存在跨线程改 hwnd 状态。
//
// 依赖：Win32 过程 / 结构 / 常量全在 win32.go 与 capture.go 里本包声明，
// 不引用根目录 ui_windows.go 或 mini_window.go 的任何包级变量。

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

	"tarkovmap/internal/fsutil"
)

// ===== 尺寸与时长 =====

const (
	// CardW / CardH 是卡片的逻辑尺寸（像素）。286 宽刚好放得下
	// 「跳蚤 1,234,567」这种七位数价格而不折行；152 高装得下名字 + 三个价 + 原文。
	CardW = 286
	CardH = 152

	// 光标右下偏移：贴着光标但不压住它指着的那一格。
	cardGapX = 18
	cardGapY = 20

	// 圆角半径 8px（SetWindowRgn 用的是直径，见 applyRoundRegion）。
	cardRadius = 8

	// 三条自动隐藏时长，按卡片种类各用一条。
	CardTTL = 6 * time.Second         // 正常结果：足够读完三个价
	msgTTL  = 2600 * time.Millisecond // 错误提示：一眼扫完就收
	loadTTL = 15 * time.Second        // 「识别中…」：与 OCRTimeout 同量级，卡住了也别永远挂着

	// hideSettle 是 hideCard() 隐藏之后额外等的时间。DWM 合成有延迟，
	// 刚 ShowWindow(SW_HIDE) 就 BitBlt 会把上一帧的浮层抓进 OCR 图（60Hz 一帧 16.7ms，
	// 25ms 是留了一帧余量）。
	hideSettle = 25 * time.Millisecond
	// hideWait 是 hideCard() 等窗口线程回话的上限。窗口线程要是卡住/正在销毁，
	// 取价链路不能陪它挂着 —— 超时就当已经隐藏。
	hideWait = 250 * time.Millisecond
	// windowReadyWait 是「窗口还没建好」时等待的上限（首次按热键）。
	windowReadyWait = 600 * time.Millisecond
)

// ===== Win32 常量 =====

const (
	wsPopup = 0x80000000

	wsExNoActivate  = 0x08000000
	wsExToolWindow  = 0x00000080
	wsExTopmost     = 0x00000008
	wsExTransparent = 0x00000020

	// MonitorFromPoint 的 dwFlags：取离这个点最近的那台显示器，
	// 光标落在屏幕缝隙/负坐标副屏时也能给出一个可用的工作区。
	monitorDefaultToNearest = 2

	bkTransparent = 1 // TRANSPARENT
	charSet       = 1 // DEFAULT_CHARSET
	clearType     = 5 // CLEARTYPE_QUALITY

	// 三个 SetTimer 的 id。每次显示前三个一起 KillTimer —— 这就是「连按刷新重置」。
	timerResult = 1
	timerMsg    = 2
	timerLoad   = 3
)

// ===== 配色（COLORREF 是 0x00BBGGRR，不是 RGB 顺序）=====

const (
	colorBG      uint32 = 0x16100C // #0c1016
	colorBorder  uint32 = 0x2E2318 // #18232e
	colorText    uint32 = 0xF6EEE8 // #e8eef6
	colorDim     uint32 = 0xA8988B // #8b98a8
	colorFaint   uint32 = 0x7D6B5D // #5d6b7d
	colorGreen   uint32 = 0x8AE035 // #35e08a 跳蚤价
	colorRed     uint32 = 0x6B6BFF // #ff6b6b 错误
	colorAccentL uint32 = 0xEB6F2F // #2f6feb 左侧强调条（识别中）
)

// ===== 用到的 Win32 过程 =====
//
// CreateCompatibleDC / CreateCompatibleBitmap / SelectObject / DeleteObject / DeleteDC /
// BitBlt / GetDC / ReleaseDC 已经在 capture.go 里声明过（同包），直接复用，
// 别再建一份同名句柄的 Proc —— 两份 Proc 指向同一个导出，白占内存还容易只改一处。

var (
	procMonitorFromPoint = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW  = user32.NewProc("GetMonitorInfoW")
	procSetWindowRgn     = user32.NewProc("SetWindowRgn")
	procBeginPaint       = user32.NewProc("BeginPaint")
	procEndPaint         = user32.NewProc("EndPaint")
	procSetTimer         = user32.NewProc("SetTimer")
	procKillTimer        = user32.NewProc("KillTimer")
	procFillRect         = user32.NewProc("FillRect")
	procFrameRect        = user32.NewProc("FrameRect")

	procCreateRoundRectRgn    = gdi32.NewProc("CreateRoundRectRgn")
	procCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW           = gdi32.NewProc("CreateFontW")
	procSetBkMode             = gdi32.NewProc("SetBkMode")
	procSetTextColor          = gdi32.NewProc("SetTextColor")
	procTextOutW              = gdi32.NewProc("TextOutW")
	procGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
)

// ===== 结构 =====

// Rect 是纯整数矩形。刻意不用 winRect（int32）：placeCard 是纯函数，
// 要能拿普通 int 做用例与边界推导，测试里也不必到处写 int32(...)。
type Rect struct {
	Left, Top, Right, Bottom int
}

// monitorInfo 对应 MONITORINFO（40 字节）。只要 rcWork，不需要 MONITORINFOEX 的
// 设备名 —— 我们不做「按屏记住位置」，每次都按光标当下所在的屏算。
type monitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// paintStruct 对应 PAINTSTRUCT。x64 下 72 字节；RgbReserved 是 32 字节保留区。
type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     winRect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type textSize struct {
	Cx, Cy int32
}

// cardKind 决定画什么、用哪条自动隐藏时长。
type cardKind int

const (
	cardLoading cardKind = iota // 「识别中…」
	cardResult                  // 物品名 + 三个价
	cardError                   // 失败原因
)

// card 是一帧要画的内容。只有窗口线程读它。
type card struct {
	Kind  cardKind
	Title string
	Flea  int64
	Avg24 int64
	Base  int64
	// Note 是副标题：结果卡里是 OCR 认出来的那行原文，错误卡里是失败原因。
	Note string
	// Sub 是右下角的统计信息（OCR 行数 / 耗时）。
	Sub string
}

type cmdKind int

const (
	cmdShow cmdKind = iota
	cmdHide
)

// cmd 是跨线程投递的一帧指令。ack 只给 hide 用：hideCard 要等到
// 窗口真的不可见了才去截屏。
type cmd struct {
	Kind   cmdKind
	Cx, Cy int
	Card   card
	Ack    chan struct{}
}

// ===== 纯函数：摆位 =====

// placeCard 算卡片的屏幕左上角。
//
// 规则按优先级：
//  1. 优先光标右下 (cx+18, cy+20) —— 那里通常没有正在读的物品名；
//  2. 右侧放不下就整体翻到左边 cx-cardW-18，下方放不下就翻到上边 cy-cardH-20；
//  3. 最后夹进工作区 wa（rcWork，已排除任务栏）。
//
// 第 3 步不是保险丝而是必需品：光标压在工作区右下角时，翻转后的卡片仍然会越过边界
// （光标在任务栏上时 cy 甚至大于 wa.Bottom），只翻转不夹取就会把卡片画到屏幕外。
func placeCard(cx, cy int, wa Rect, cardW, cardH int) (int, int) {
	if cardW <= 0 {
		cardW = CardW
	}
	if cardH <= 0 {
		cardH = CardH
	}
	x := cx + cardGapX
	if x+cardW > wa.Right {
		x = cx - cardW - cardGapX
	}
	y := cy + cardGapY
	if y+cardH > wa.Bottom {
		y = cy - cardH - cardGapY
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

// workArea 返回光标所在显示器的工作区（rcWork，已扣掉任务栏）。
// 取不到显示器信息时退回主屏，再退就返回一块刚好放下卡片的假工作区 ——
// 任何一层都不能返回空矩形，否则 placeCard 的夹取会把卡片钉在 (0,0)。
func workArea(cx, cy int) Rect {
	pt := winPoint{X: int32(cx), Y: int32(cy)}
	hmon, _, _ := procMonitorFromPoint.Call(uintptr(unsafe.Pointer(&pt)), monitorDefaultToNearest)
	if hmon != 0 {
		var mi monitorInfo
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			r := Rect{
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
	w, _, _ := procGetSystemMetrics.Call(smCxScreen)
	h, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if int(int32(w)) > 0 && int(int32(h)) > 0 {
		return Rect{Left: 0, Top: 0, Right: int(int32(w)), Bottom: int(int32(h))}
	}
	return Rect{Left: 0, Top: 0, Right: CardW, Bottom: CardH}
}

// ===== 状态与生命周期 =====

var (
	overlayMu       sync.Mutex
	overlayHwnd     uintptr
	overlayLaunched bool
	overlayReady    = make(chan struct{})
	overlayReadyOne sync.Once
	overlayCmds     = make(chan cmd, 8)

	// overlayShowing 只由窗口线程读写：命令处理和 WM_PAINT 都在同一条线程上，
	// 所以不需要加锁，也不许别处的 goroutine 碰它。
	overlayShowing card
)

func markReady() {
	overlayReadyOne.Do(func() { close(overlayReady) })
}

// startWindow 起窗口线程（幂等）。第一次按热键时才建窗：不按取价的人
// 不该为一张卡片多背一个窗口对象。
func startWindow() {
	overlayMu.Lock()
	if overlayLaunched {
		overlayMu.Unlock()
		return
	}
	overlayLaunched = true
	overlayMu.Unlock()
	go windowLoop()
}

func windowLoop() {
	// 窗口必须与消息循环同线程：GetMessageW 只给调用它的那条线程发消息。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer func() {
		if r := recover(); r != nil {
			fsutil.LogEvent("peek overlay window loop panic: %v\n%s", r, debug.Stack())
		}
		markReady()
		overlayMu.Lock()
		overlayHwnd = 0
		overlayMu.Unlock()
	}()

	hinst := moduleHandle()
	classPtr, err := syscall.UTF16PtrFromString("TarkovLocalMapPeekCard")
	if err != nil {
		return
	}
	wc := wndClassExW{
		LpfnWndProc:   syscall.NewCallback(cardWndProc),
		HInstance:     hinst,
		LpszClassName: classPtr,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	titlePtr, _ := syscall.UTF16PtrFromString("TarkovLocalMapPeekCard")
	hwnd, _, callErr := procCreateWindowExW.Call(
		uintptr(wsExNoActivate|wsExToolWindow|wsExTopmost|wsExTransparent),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(wsPopup),
		0, 0, CardW, CardH,
		0, 0, hinst, 0,
	)
	if hwnd == 0 {
		fsutil.LogEvent("peek overlay window not created: %v", callErr)
		return
	}
	applyRoundRegion(hwnd)

	overlayMu.Lock()
	overlayHwnd = hwnd
	overlayMu.Unlock()
	markReady()
	// 建窗期间投进来的命令（第一次按热键就是这个时序）在这里补处理。
	drainCmds(hwnd)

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

// applyRoundRegion 把窗口裁成 8px 圆角。
// SetWindowRgn 成功后这块 HRGN 归窗口所有，不许再 DeleteObject（删了窗口下次重绘会读到野句柄）。
func applyRoundRegion(hwnd uintptr) {
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, CardW+1, CardH+1,
		cardRadius*2, cardRadius*2)
	if rgn == 0 {
		return
	}
	if ok, _, _ := procSetWindowRgn.Call(hwnd, rgn, 1); ok == 0 {
		procDeleteObject.Call(rgn)
	}
}

// ===== 窗口过程 =====

func cardWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmEraseBkgnd:
		// 背景由 WM_PAINT 的双缓冲整幅贴上去。这里再擦一遍只会在两次提交之间
		// 闪一块不属于卡片的底色（小地图窗口踩过同一个坑）。
		return 1
	case wmPaint:
		paintCard(hwnd)
		return 0
	case wmTimer:
		// 6s / 2.6s / 15s 谁到点都只是收起卡片，不需要区分 id。
		hideCardWindow(hwnd)
		return 0
	case wmWake:
		drainCmds(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// ===== 命令处理（全在窗口线程）=====

func drainCmds(hwnd uintptr) {
	for {
		select {
		case c := <-overlayCmds:
			applyCmd(hwnd, c)
		default:
			return
		}
	}
}

func applyCmd(hwnd uintptr, c cmd) {
	if c.Kind == cmdHide {
		hideCardWindow(hwnd)
		if c.Ack != nil {
			close(c.Ack)
		}
		return
	}
	overlayShowing = c.Card
	x, y := placeCard(c.Cx, c.Cy, workArea(c.Cx, c.Cy), CardW, CardH)
	// 三个计时器一起清掉再只挂一个：连按时旧的那条（比如上一次的 6s）不会残留下来
	// 把刚显示的新卡片提前收走。
	killTimers(hwnd)
	procShowWindow.Call(hwnd, swShowNoActivate)
	procSetWindowPos.Call(hwnd, hwndTopmost,
		uintptr(uint32(int32(x))), uintptr(uint32(int32(y))),
		CardW, CardH,
		swpNoActivate|swpShowWindow)
	procInvalidateRect.Call(hwnd, 0, 1)
	if id, ttl := timerOf(c.Card.Kind); id != 0 {
		procSetTimer.Call(hwnd, uintptr(id), uintptr(ttl.Milliseconds()), 0)
	}
}

func timerOf(kind cardKind) (uintptr, time.Duration) {
	switch kind {
	case cardLoading:
		return timerLoad, loadTTL
	case cardError:
		return timerMsg, msgTTL
	default:
		return timerResult, CardTTL
	}
}

func killTimers(hwnd uintptr) {
	for _, id := range [...]uintptr{timerResult, timerMsg, timerLoad} {
		procKillTimer.Call(hwnd, id)
	}
}

func hideCardWindow(hwnd uintptr) {
	killTimers(hwnd)
	procShowWindow.Call(hwnd, swHide)
}

// ===== 对外接口 =====

// showLoading 在 (cx, cy) 旁亮一张「识别中…」卡片。
func showLoading(cx, cy int) {
	startWindow()
	post(cmd{Kind: cmdShow, Cx: cx, Cy: cy, Card: loadingCard()})
}

// showResult 显示一次取价的结果（或错误提示）。
func showResult(cx, cy int, res Result) {
	startWindow()
	post(cmd{Kind: cmdShow, Cx: cx, Cy: cy, Card: resultCard(res)})
}

// hideCard 同步收起卡片，并等一小会儿让 DWM 合成出没有浮层的下一帧 ——
// 取价的下一步就是 BitBlt 截屏，浮层要是还留在屏幕上就会被 OCR 认进图里。
//
// 窗口还没建起来时直接返回：那种情况下屏幕上本来就没有卡片，等也没意义。
func hideCard() {
	overlayMu.Lock()
	hwnd := overlayHwnd
	overlayMu.Unlock()
	if hwnd == 0 {
		return
	}
	ack := make(chan struct{})
	select {
	case overlayCmds <- cmd{Kind: cmdHide, Ack: ack}:
	default:
		// 队列满（连续狂按 / 窗口线程在慢慢画）：不陪它排队，
		// 反正下一次显示会先把计时器重置、把旧内容顶掉。
		time.Sleep(hideSettle)
		return
	}
	procPostMessageW.Call(hwnd, wmWake, 0, 0)
	select {
	case <-ack:
	case <-time.After(hideWait):
	}
	time.Sleep(hideSettle)
}

// post 投一条命令并叫醒窗口线程。
//
// 「窗口还在建」这一拍必须先等 overlayReady 再读 hwnd：否则命令已经躺在 channel 里，
// 而 PostMessage 因为读到 0 没发出去，窗口线程建完窗、drain 完、阻塞在 GetMessageW 上，
// 这条命令就一直没人处理（表现为第一次按热键「什么都没出现」）。
func post(c cmd) {
	select {
	case overlayCmds <- c:
	default:
		fsutil.LogEvent("peek overlay queue full, dropped card kind=%d", c.Kind)
		return
	}
	for i := 0; i < 2; i++ {
		overlayMu.Lock()
		hwnd := overlayHwnd
		overlayMu.Unlock()
		if hwnd != 0 {
			procPostMessageW.Call(hwnd, wmWake, 0, 0)
			return
		}
		select {
		case <-overlayReady:
		case <-time.After(windowReadyWait):
			return
		}
	}
}

// ===== 卡片内容 =====

func loadingCard() card {
	return card{
		Kind: cardLoading,
		Note: "抓图与识别一般 1 秒内完成，最长等 15 秒",
	}
}

func resultCard(res Result) card {
	if res.Err != "" {
		return card{
			Kind:  cardError,
			Title: "取价失败",
			Note:  res.Err,
			Sub:   stats(res),
		}
	}
	c := card{
		Kind:  cardResult,
		Flea:  res.Flea,
		Avg24: res.Avg24,
		Base:  res.Base,
		Note:  res.Text,
		Sub:   stats(res),
	}
	if res.Item != nil {
		c.Title = res.Item.Name
	}
	if c.Title == "" {
		c.Title = "未识别到物品"
	}
	return c
}

func stats(res Result) string {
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

// Price 把价格写成带千分位的整数。0 表示这一项没数（items.json 里三个口径各自
// 独立回退，缺一个就是 0），写 — 而不是 0 —— 0 会被读成「这东西一文不值」。
func Price(v int64) string {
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

// paintCard 双缓冲画一帧：先画进内存 DC，再整幅 BitBlt 到窗口。
// 直接画到窗口 DC 会在每行 TextOut 之间露出底色变化，字会闪。
func paintCard(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.Right), int(rc.Bottom)
	if w <= 0 || h <= 0 {
		return
	}

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(memDC, bmp)
	// 顺序固定「恢复原对象 → 删位图」：位图还选在 DC 里时 DeleteObject 只是标记待删，
	// 句柄会一直挂着（capture.go 里写了同一条规矩）。
	defer func() {
		if old != 0 && old != ^uintptr(0) {
			procSelectObject.Call(memDC, old)
		}
		procDeleteObject.Call(bmp)
	}()

	drawCard(memDC, w, h)
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, uintptr(srcCopy))
}

func drawCard(hdc uintptr, w, h int) {
	c := overlayShowing
	full := winRect{Right: int32(w), Bottom: int32(h)}
	fill(hdc, full, colorBG)
	frame(hdc, full, colorBorder)

	accent := colorAccentL
	switch c.Kind {
	case cardError:
		accent = colorRed
	case cardResult:
		accent = colorGreen
	}
	fill(hdc, winRect{Right: 3, Bottom: int32(h)}, accent)

	x := 16
	maxW := w - x - 14

	fontTitle := createFont(16, 700)
	fontPrice := createFont(22, 700)
	fontBody := createFont(13, 400)
	fontNote := createFont(12, 400)
	fontBadge := createFont(11, 400)
	defer func() {
		for _, f := range [...]uintptr{fontTitle, fontPrice, fontBody, fontNote, fontBadge} {
			if f != 0 {
				procDeleteObject.Call(f)
			}
		}
	}()

	switch c.Kind {
	case cardLoading:
		text(hdc, fontTitle, colorText, "识别中…", x, 30, maxW)
		text(hdc, fontBody, colorDim, "正在读取光标处的物品", x, 60, maxW)
		lines(hdc, fontNote, colorFaint, c.Note, x, 86, maxW, 3, 17)

	case cardError:
		text(hdc, fontTitle, colorRed, c.Title, x, 16, maxW)
		lines(hdc, fontNote, colorDim, c.Note, x, 46, maxW, 4, 18)
		text(hdc, fontBadge, colorFaint, c.Sub, x, h-22, maxW)

	default:
		text(hdc, fontTitle, colorText, c.Title, x, 12, maxW)
		text(hdc, fontPrice, colorGreen, "跳蚤 "+Price(c.Flea), x, 36, maxW)
		text(hdc, fontBody, colorDim, "24h 均价  "+Price(c.Avg24), x, 68, maxW)
		text(hdc, fontBody, colorDim, "基础价    "+Price(c.Base), x, 88, maxW)
		if c.Note != "" {
			text(hdc, fontNote, colorFaint, "「"+c.Note+"」", x, 112, maxW)
		}
		text(hdc, fontBadge, colorFaint, c.Sub, x, h-20, maxW)
	}
}

func fill(hdc uintptr, rc winRect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
}

// frame 用 FrameRect 画一圈 1px 边框。它按 brush 走、不看当前 pen，
// 所以不必 CreatePen / 选进 DC 再恢复。直角由 SetWindowRgn 的圆角裁掉。
func frame(hdc uintptr, rc winRect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
}

func createFont(height, weight int) uintptr {
	face, err := syscall.UTF16PtrFromString("Microsoft YaHei")
	if err != nil {
		return 0
	}
	f, _, _ := procCreateFontW.Call(
		uintptr(int32(-height)), // 负值 = 字符高度（不是格子高度）
		0, 0, 0,
		uintptr(weight),
		0, 0, 0, // italic / underline / strikeout
		uintptr(charSet),
		0, 0, // out precision / clip precision
		uintptr(clearType),
		0, // pitch & family
		uintptr(unsafe.Pointer(face)),
	)
	return f
}

// text 画一行。text 会按 maxW 截断并补「…」，绝不画出卡片外。
func text(hdc uintptr, font uintptr, color uint32, s string, x, y, maxW int) {
	if s == "" {
		return
	}
	if font != 0 {
		if old, _, _ := procSelectObject.Call(hdc, font); old != 0 && old != ^uintptr(0) {
			defer procSelectObject.Call(hdc, old)
		}
	}
	procSetBkMode.Call(hdc, bkTransparent)
	procSetTextColor.Call(hdc, uintptr(color))
	line := fit(hdc, s, maxW)
	u, err := syscall.UTF16FromString(line)
	if err != nil || len(u) <= 1 {
		return
	}
	procTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

// lines 按像素宽度折行，最多 maxLines 行（最后一行超出就截断补「…」）。
func lines(hdc uintptr, font uintptr, color uint32, s string, x, y, maxW, maxLines, lineH int) {
	if s == "" || maxLines <= 0 {
		return
	}
	if font != 0 {
		if old, _, _ := procSelectObject.Call(hdc, font); old != 0 && old != ^uintptr(0) {
			defer procSelectObject.Call(hdc, old)
		}
	}
	for i, line := range wrap(hdc, s, maxW, maxLines) {
		textLine(hdc, color, line, x, y+i*lineH, maxW)
	}
}

// textLine 是「字体已经选好」时的单行绘制，供 lines 用（避免每次重新选字体，
// 也避免 text 里的 defer 在循环里堆一叠）。
func textLine(hdc uintptr, color uint32, s string, x, y, maxW int) {
	if s == "" {
		return
	}
	procSetBkMode.Call(hdc, bkTransparent)
	procSetTextColor.Call(hdc, uintptr(color))
	line := fit(hdc, s, maxW)
	u, err := syscall.UTF16FromString(line)
	if err != nil || len(u) <= 1 {
		return
	}
	procTextOutW.Call(hdc, uintptr(x), uintptr(y), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

// wrap 按当前字体的像素宽度折行（中文没有空格，只能按字符收）。
func wrap(hdc uintptr, s string, maxW, maxLines int) []string {
	if s == "" || maxW <= 0 || maxLines <= 0 {
		return nil
	}
	runes := []rune(s)
	out := make([]string, 0, maxLines)
	start := 0
	for start < len(runes) {
		if len(out) == maxLines-1 {
			out = append(out, fit(hdc, string(runes[start:]), maxW))
			break
		}
		end := len(runes)
		for end > start+1 {
			if w, _ := textWidth(hdc, string(runes[start:end])); w <= maxW {
				break
			}
			end--
		}
		out = append(out, string(runes[start:end]))
		start = end
	}
	return out
}

// fit 按像素宽度截断一行，末尾补「…」。
func fit(hdc uintptr, s string, maxW int) string {
	if s == "" || maxW <= 0 {
		return s
	}
	if w, _ := textWidth(hdc, s); w <= maxW {
		return s
	}
	const ellipsis = "…"
	runes := []rune(s)
	for n := len(runes) - 1; n > 0; n-- {
		cand := string(runes[:n]) + ellipsis
		if w, _ := textWidth(hdc, cand); w <= maxW {
			return cand
		}
	}
	return ellipsis
}

func textWidth(hdc uintptr, s string) (int, int) {
	if s == "" {
		return 0, 0
	}
	u, err := syscall.UTF16FromString(s)
	if err != nil || len(u) <= 1 {
		return 0, 0
	}
	var sz textSize
	ok, _, _ := procGetTextExtentPoint32W.Call(hdc,
		uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 {
		return 0, 0
	}
	return int(sz.Cx), int(sz.Cy)
}
