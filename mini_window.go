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
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	gwlExStyle      = ^uintptr(19) // -20（GWL_EXSTYLE）在 uintptr 下的补码
	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	lwaAlpha        = 0x00000002

	miniOpacityMin = 0.25
	miniOpacityMax = 1.0

	smCxScreen  = 0
	smCyScreen  = 1
	smCyCaption = 4
	smCyFrame   = 32
)

var (
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = user32.NewProc("SetWindowLongPtrW")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	// GetCursorPos / GetSystemMetrics / SetWindowPos 在 ui_windows.go 已经声明过，直接用。
)

type miniWindowState struct {
	Opacity      float64 `json:"opacity"`      // 0.25 ~ 1
	ClickThrough bool    `json:"clickThrough"` // true = 鼠标穿透（默认）
	X            int     `json:"x,omitempty"`  // 窗口左上角，0 表示还没拖过（用居中）
	Y            int     `json:"y,omitempty"`
}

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
	return st, os.WriteFile(miniStatePath(), data, 0o644)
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

// applyMiniWindowState 把透明度/穿透写到窗口上。重复设同一组值会被跳过：
// 每帧重设 WS_EX_TRANSPARENT 会让窗口重绘一次，表现出来就是画面抖。
func applyMiniWindowState(hwnd uintptr, st miniWindowState) {
	if hwnd == 0 {
		return
	}
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle))
	next := ex | uintptr(wsExLayered)
	if st.ClickThrough {
		next |= uintptr(wsExTransparent)
	} else {
		next &^= uintptr(wsExTransparent)
	}
	if next != ex {
		procSetWindowLongPtrW.Call(hwnd, uintptr(gwlExStyle), next)
	}
	alpha := uintptr(clampRange(st.Opacity, miniOpacityMin, miniOpacityMax)*255 + 0.5)
	procSetLayeredWindowAttributes.Call(hwnd, 0, alpha, lwaAlpha)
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
	return hwnd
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

		time.Sleep(miniTickMs * time.Millisecond)
		tick++
	}
}