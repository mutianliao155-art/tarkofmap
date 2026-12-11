package edge

// 视觉托管（ICoreWebView2CompositionController + DirectComposition）。
//
// 为什么需要它：windowed 的 CreateCoreWebView2Controller 交给 DWM 的合成面
// 恒定不透明（实测 PutDefaultBackgroundColor 的 alpha 和 CDP
// Emulation.setDefaultBackgroundColorOverride 两条路都改不动那层白）。
// 只有视觉托管这条路，页面里 rgba/alpha 才会真的透出下面的游戏画面。
//
// 用法（宿主窗口侧）：
//  1. 建窗时 exStyle 要带 WS_EX_NOREDIRECTIONBITMAP，否则 DComp 视觉画不出来；
//  2. Chromium.Composition = true 再 Embed；
//  3. 宿主窗口过程把鼠标消息转给 Chromium.SendMouse —— 视觉托管下 WebView2
//     不自己吃鼠标，不转发页面就收不到 hover/点击。
//
// 下面用到的 IID 与 vtbl 索引都按 WebView2.h / dcomp.h 的接口声明顺序推导，
// 并与公开的 Go 视觉托管实现（golet）逐一核对过。

import (
	"errors"
	"fmt"
	"log"
	"syscall"
	"unsafe"
)

// CompositionLog 由宿主注入（项目里接到 app.log）。默认走标准 log。
var CompositionLog = func(msg string) { log.Printf("%s", msg) }

// Windows GUID 的内存布局。
type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

func mustGUID(s string) comGUID {
	clean := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '{' || ch == '}' || ch == '-' {
			continue
		}
		clean = append(clean, ch)
	}
	if len(clean) != 32 {
		panic("edge: 非法 GUID " + s)
	}
	hex := func(p []byte) uint32 {
		var v uint32
		for _, ch := range p {
			v <<= 4
			switch {
			case ch >= '0' && ch <= '9':
				v |= uint32(ch - '0')
			case ch >= 'a' && ch <= 'f':
				v |= uint32(ch-'a') + 10
			case ch >= 'A' && ch <= 'F':
				v |= uint32(ch-'A') + 10
			}
		}
		return v
	}
	var g comGUID
	g.Data1 = hex(clean[0:8])
	g.Data2 = uint16(hex(clean[8:12]))
	g.Data3 = uint16(hex(clean[12:16]))
	for i := 0; i < 8; i++ {
		g.Data4[i] = byte(hex(clean[16+i*2 : 18+i*2]))
	}
	return g
}

var (
	dcompDLL  = syscall.NewLazyDLL("dcomp.dll")
	user32DLL = syscall.NewLazyDLL("user32.dll")

	procDCompositionCreateDevice2 = dcompDLL.NewProc("DCompositionCreateDevice2")
	procGetClientRect             = user32DLL.NewProc("GetClientRect")

	iidICoreWebView2Environment3          = mustGUID("80a22ae3-be7c-4ce2-afe1-5a50056cdeeb")
	iidICoreWebView2Controller            = mustGUID("4d00c0d1-9434-4eb6-8078-8697a560334f")
	iidICoreWebView2CompositionController = mustGUID("3df9b733-b9ae-4a15-86b4-eb9ee9826469")
	iidIDCompositionDevice                = mustGUID("c37ea93a-e7aa-450d-b16f-9746cb0407f3")

	errCompositionUnsupported = errors.New("edge: 当前 WebView2 运行时没有视觉托管（ICoreWebView2Environment3）")
)

// comRect 与 Win32 RECT 同布局。
type comRect struct {
	Left, Top, Right, Bottom int32
}

// vtbl 索引（0..2 是 IUnknown）
const (
	// ICoreWebView2Environment3
	env3CreateCompositionController = 9

	// ICoreWebView2CompositionController
	compGetRootVisualTarget = 3
	compPutRootVisualTarget = 4
	compSendMouseInput      = 5
	compSendPointerInput    = 6
	compGetCursor           = 7

	// ICoreWebView2Controller
	ctlPutIsVisible = 4
	ctlPutBounds    = 6
	ctlMoveFocus    = 12

	// IDCompositionDevice
	dcompDevCommit            = 3
	dcompDevCreateTargetForHwnd = 6
	dcompDevCreateVisual        = 7

	// IDCompositionTarget
	dcompTargetSetRoot = 3

	// IDCompositionVisual
	dcompVisualSetTransform = 8  // D2D_MATRIX_3X2_F 那个重载
	dcompVisualSetClip      = 14 // D2D_RECT_F 那个重载
	dcompVisualSetContent   = 15
	dcompVisualAddVisual    = 16

	// COREWEBVIEW2_MOVE_FOCUS_REASON
	moveFocusNext = 0
)

// dcompLayer 是挂在宿主窗口上的 DirectComposition 设备与视觉树。
type dcompLayer struct {
	device uintptr
	target uintptr
	root   uintptr
	webVis uintptr
}

func newDCompLayer(hwnd uintptr) (*dcompLayer, error) {
	if err := procDCompositionCreateDevice2.Find(); err != nil {
		return nil, fmt.Errorf("dcomp.dll 不可用: %w", err)
	}
	l := &dcompLayer{}
	hr, _, _ := procDCompositionCreateDevice2.Call(
		0,
		uintptr(unsafe.Pointer(&iidIDCompositionDevice)),
		uintptr(unsafe.Pointer(&l.device)),
	)
	if failedHR(hr) || l.device == 0 {
		return nil, fmt.Errorf("DCompositionCreateDevice2 失败: 0x%08x", hr)
	}
	if hr := comCall(l.device, dcompDevCreateTargetForHwnd, hwnd, 0, uintptr(unsafe.Pointer(&l.target))); failedHR(hr) {
		l.free()
		return nil, fmt.Errorf("CreateTargetForHwnd 失败: 0x%08x", hr)
	}
	if hr := comCall(l.device, dcompDevCreateVisual, uintptr(unsafe.Pointer(&l.root))); failedHR(hr) {
		l.free()
		return nil, fmt.Errorf("CreateVisual(root) 失败: 0x%08x", hr)
	}
	if hr := comCall(l.device, dcompDevCreateVisual, uintptr(unsafe.Pointer(&l.webVis))); failedHR(hr) {
		l.free()
		return nil, fmt.Errorf("CreateVisual(web) 失败: 0x%08x", hr)
	}
	if hr := comCall(l.root, dcompVisualAddVisual, l.webVis, 1, 0); failedHR(hr) {
		l.free()
		return nil, fmt.Errorf("AddVisual 失败: 0x%08x", hr)
	}
	if hr := comCall(l.target, dcompTargetSetRoot, l.root); failedHR(hr) {
		l.free()
		return nil, fmt.Errorf("SetRoot 失败: 0x%08x", hr)
	}
	l.commit()
	return l, nil
}

func (l *dcompLayer) commit() {
	if l != nil && l.device != 0 {
		comCall(l.device, dcompDevCommit)
	}
}

func (l *dcompLayer) free() {
	if l == nil {
		return
	}
	for _, p := range []*uintptr{&l.webVis, &l.root, &l.target, &l.device} {
		if *p != 0 {
			comRelease(*p)
			*p = 0
		}
	}
}

// clipVisual 把视觉裁到 0,0 - w,h，避免页面画到客户区外面。
func clipVisual(visual uintptr, w, h float32) {
	r := [4]float32{0, 0, w, h} // D2D_RECT_F
	comCall(visual, dcompVisualSetClip, uintptr(unsafe.Pointer(&r)))
}

func failedHR(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func comRelease(p uintptr) {
	if p != 0 {
		comCall(p, 2)
	}
}

// comAddRef 给 p 加一个引用（IUnknown::AddRef，vtbl 索引 1），与 comRelease 成对。
// 需要它的地方：回调里拿到的接口指针要留到窗口销毁，就得自己持一份引用 ——
// 运行时在 Invoke 返回后可能把回调给的那份放掉，留下的就是悬空指针。
func comAddRef(p uintptr) {
	if p != 0 {
		comCall(p, 1)
	}
}

// comCall 调用 p 的第 index 个虚函数。
func comCall(p uintptr, index int, args ...uintptr) uintptr {
	if p == 0 {
		return 0x80004003 // E_POINTER
	}
	vtbl := *(*uintptr)(unsafe.Pointer(p))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(index)*unsafe.Sizeof(uintptr(0))))
	if fn == 0 {
		return 0x80004001 // E_NOTIMPL
	}
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, p)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

// queryInterface 在 p 上取 iid 对应的接口，失败返回 0。
func queryInterface(p uintptr, iid comGUID) uintptr {
	if p == 0 {
		return 0
	}
	var out uintptr
	hr := comCall(p, 0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&out)))
	if failedHR(hr) {
		return 0
	}
	return out
}

// ---------------------------------------------------------------------------
// 视觉托管完成回调
// ---------------------------------------------------------------------------

type _ICompositionControllerCompletedHandlerVtbl struct {
	_IUnknownVtbl
	Invoke ComProc
}

type iCompositionControllerCompletedHandler struct {
	vtbl *_ICompositionControllerCompletedHandlerVtbl
	impl compositionControllerCompletedImpl
}

type compositionControllerCompletedImpl interface {
	_IUnknownImpl
	CompositionControllerCompleted(errorCode uintptr, controller uintptr) uintptr
}

func _compCompletedQueryInterface(this *iCompositionControllerCompletedHandler, refiid, object uintptr) uintptr {
	return this.impl.QueryInterface(refiid, object)
}

func _compCompletedAddRef(this *iCompositionControllerCompletedHandler) uintptr {
	return this.impl.AddRef()
}

func _compCompletedRelease(this *iCompositionControllerCompletedHandler) uintptr {
	return this.impl.Release()
}

func _compCompletedInvoke(this *iCompositionControllerCompletedHandler, errorCode uintptr, controller uintptr) uintptr {
	return this.impl.CompositionControllerCompleted(errorCode, controller)
}

var _ICompositionControllerCompletedHandlerFn = _ICompositionControllerCompletedHandlerVtbl{
	_IUnknownVtbl{
		NewComProc(_compCompletedQueryInterface),
		NewComProc(_compCompletedAddRef),
		NewComProc(_compCompletedRelease),
	},
	NewComProc(_compCompletedInvoke),
}

func newICompositionControllerCompletedHandler(impl compositionControllerCompletedImpl) *iCompositionControllerCompletedHandler {
	return &iCompositionControllerCompletedHandler{
		vtbl: &_ICompositionControllerCompletedHandlerFn,
		impl: impl,
	}
}

// ---------------------------------------------------------------------------
// Chromium 侧
// ---------------------------------------------------------------------------

// SendMouse 把一条鼠标消息转给页面。
//
// kind 直接用 WM_MOUSEMOVE / WM_LBUTTONDOWN 这类常量 ——
// COREWEBVIEW2_MOUSE_EVENT_KIND 的值就是它们；keys 是 MK_* 位；x,y 是客户区像素。
func (e *Chromium) SendMouse(kind, keys uintptr, data uint32, x, y int32) {
	if e == nil || e.compositionController == 0 {
		return
	}
	pt := uintptr(uint32(x)) | uintptr(uint32(y))<<32
	comCall(e.compositionController, compSendMouseInput, kind, keys, uintptr(data), pt)
}

// CompositionReady 报告视觉托管控制器是否已就绪。
func (e *Chromium) CompositionReady() bool {
	return e != nil && e.compositionController != 0 && e.controller != nil
}

// SendMouseLeave 通知页面指针已离开。
func (e *Chromium) SendMouseLeave() {
	e.SendMouse(0x02A3, 0, 0, 0, 0) // WM_MOUSELEAVE
}

// setupComposition 建 DComp 层并请求视觉托管控制器。
func (e *Chromium) setupComposition() bool {
	layer, err := newDCompLayer(e.hwnd)
	if err != nil {
		e.compositionErr = err
		CompositionLog(fmt.Sprintf("dcomp layer failed: %v", err))
		return false
	}
	e.layer = layer
	CompositionLog("dcomp layer ready")

	env3 := queryInterface(uintptr(unsafe.Pointer(e.environment)), iidICoreWebView2Environment3)
	if env3 == 0 {
		e.compositionErr = errCompositionUnsupported
		CompositionLog("QueryInterface(ICoreWebView2Environment3) failed")
		return false
	}
	e.environment3 = env3

	if e.compositionCompleted == nil {
		e.compositionCompleted = newICompositionControllerCompletedHandler(e)
	}
	hr := comCall(env3, env3CreateCompositionController, e.hwnd, uintptr(unsafe.Pointer(e.compositionCompleted)))
	CompositionLog(fmt.Sprintf("CreateCoreWebView2CompositionController hr=0x%08x", hr))
	if hr != 0 && hr != 1 { // S_OK=0, S_FALSE=1
		e.compositionErr = fmt.Errorf("CreateCoreWebView2CompositionController hr=0x%08x", hr)
		return false
	}
	return true
}

// CompositionControllerCompleted 是 CreateCoreWebView2CompositionController 的回调。
func (e *Chromium) CompositionControllerCompleted(res uintptr, compositionController uintptr) uintptr {
	CompositionLog(fmt.Sprintf("CompositionControllerCompleted res=0x%08x ctl=0x%x", res, compositionController))
	if int64(res) < 0 || compositionController == 0 {
		e.compositionErr = fmt.Errorf("CreateCoreWebView2CompositionController 失败: 0x%08x", res)
		return 0
	}
	// 先自己 AddRef 再存：e.compositionController 要活到窗口销毁
	// （SendMouse / PutRootVisualTarget / CompositionReady 都在读它），
	// 而回调参数里那份引用归"回调期间"所有 —— 运行时在 Invoke 返回后放掉它，
	// 之后再用就是悬空指针（表现是随机的 SendMouseInput 崩溃/无效参数）。
	// ICoreWebView2CompositionController 只继承 IUnknown，索引 1 就是 AddRef；
	// 与 chromium.go 里 windowed controller 的 initController 是同一个做法。
	comAddRef(compositionController)
	e.compositionController = compositionController

	// 同一个对象也实现 ICoreWebView2Controller，尺寸/可见性/焦点都走它。
	controller := queryInterface(compositionController, iidICoreWebView2Controller)
	if controller == 0 {
		e.compositionErr = errors.New("edge: 视觉托管控制器取不到 ICoreWebView2Controller")
		CompositionLog("QueryInterface(ICoreWebView2Controller) on composition controller failed")
		return 0
	}

	// DefaultBackgroundColor 必须在挂 RootVisualTarget 之前设好：
	// 挂完之后再改，视觉托管这条路径不会重新合成底色（实测底色始终是白的）。
	typed := (*ICoreWebView2Controller)(unsafe.Pointer(controller))
	if c2 := typed.GetICoreWebView2Controller2(); c2 != nil {
		if err := c2.PutDefaultBackgroundColor(COREWEBVIEW2_COLOR{A: 0, R: 0, G: 0, B: 0}); err != nil {
			CompositionLog("pre-root PutDefaultBackgroundColor failed: " + err.Error())
		} else {
			CompositionLog("pre-root PutDefaultBackgroundColor(A=0) ok")
		}
	} else {
		CompositionLog("pre-root: ICoreWebView2Controller2 unavailable")
	}

	// 把页面的视觉挂到 DComp 树上。
	hr := comCall(compositionController, compPutRootVisualTarget, e.layer.webVis)
	CompositionLog(fmt.Sprintf("put_RootVisualTarget hr=0x%08x", hr))
	e.layer.commit()

	e.initController(typed)
	CompositionLog("composition controller init done")
	return 0
}
