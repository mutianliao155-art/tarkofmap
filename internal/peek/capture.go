//go:build windows

package peek

// capture.go —— 鼠标取价的后台链路第一步：以光标为中心局部截屏（L2）。
//
// 走 GDI 的 BitBlt（GetDC(0) → CreateCompatibleDC → CreateCompatibleBitmap → BitBlt），
// 而不是 PrintWindow / 窗口抓帧：
//   - 我们要的是「光标周围那块屏幕」，跟哪个窗口在前台无关，也没有要抓的特定窗口；
//   - GetDC(0) 抓的是整个桌面的合成结果，无边框窗口化下游戏画面、HUD、物品格子全在里面。
//
// 独占全屏（fullscreen exclusive）下 DWM 不合成，BitBlt 拿到的是一片黑 —— 这是
// 系统行为，不是我们的 bug。所以抓完必须做一次「全黑 / 全同色」检测，把这句话明确
// 告诉用户，而不是让 OCR 去认一片黑、然后报「没认出字」。
//
// 依赖分层铁律：本包只许 import Go 标准库与 tarkovmap/internal/fsutil、internal/ocr、
// internal/catalog。Win32 过程与结构体在 win32.go 里**独立声明**，不再借用根目录
// ui_windows.go / mini_window.go 的包级变量（那是本单要切断的反向依赖）。

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

const (
	// captureW / captureH 是取价浮层要认的那块区域的逻辑尺寸（像素）。
	// 520×360 大约覆盖背包里 4×5 个格子 + 物品名，再大会把旁边无关的格子也喂进 OCR，
	// 中心优先的判据就没那么锋利了。
	CaptureW = 520
	CaptureH = 360

	// SRCCOPY 原样拷贝；CAPTUREBLT 把分层窗口（游戏 HUD、浮层）也一起拉进来。
	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000

	dibRGBColors = 0

	// 虚拟桌面四个指标：左/上副屏时原点是负数，只认 SM_CXSCREEN 会把副屏上的
	// 合法坐标夹回主屏（mini_window.go 踩过同一个坑）。
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79
)

var (
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
)

// bitmapInfoHeader 对应 Win32 的 BITMAPINFOHEADER，字段顺序不能改。
type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// bitmapInfo 是 BITMAPINFO：头 + 一张颜色表。BI_RGB 32bpp 不用颜色表，
// 但 GetDIBits 的签名要求能读到那张表，所以留一格占位。
type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

// CaptureRect 算出「以光标为中心、w×h 的裁剪矩形」，并夹进屏幕边界。
//
// cx/cy 是光标相对屏幕左上角的坐标，sw/sh 是屏幕（或虚拟桌面）宽高。
// 返回矩形左上角 x/y 与**实际**宽高 rw/rh —— 光标贴边时窗口会变小，
// 调用方必须用 rw/rh（而不是 w/h）去算光标在画面里的相对位置，
// 否则贴边取价会整体偏移。
//
// 夹取规则：先按中心对折，再整体推回 [0, sw-rw] × [0, sh-rh]。
// 屏幕比窗口还小时直接退化成整屏（rw=sw），不做负尺寸。
func CaptureRect(cx, cy, sw, sh, w, h int) (x, y, rw, rh int) {
	if w <= 0 {
		w = CaptureW
	}
	if h <= 0 {
		h = CaptureH
	}
	rw, rh = w, h
	if sw > 0 && rw > sw {
		rw = sw
	}
	if sh > 0 && rh > sh {
		rh = sh
	}
	if rw < 1 {
		rw = 1
	}
	if rh < 1 {
		rh = 1
	}
	x = cx - rw/2
	y = cy - rh/2
	if sw > 0 {
		if max := sw - rw; x > max {
			x = max
		}
	}
	if sh > 0 {
		if max := sh - rh; y > max {
			y = max
		}
	}
	// 副屏可能落在负坐标，只有「屏幕原点为 0」时下界才是 0；
	// 这里的 sw/sh 是尺寸而不是右下角，所以下界恒为 0。
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return x, y, rw, rh
}

// GrabRegion 抓取屏幕指定物理矩形（x, y, w, h）并返回 RGBA 图像。
// 内部直接复用 grabScreenPixels（含 CAPTUREBLT 与零 GDI 泄漏 defer）及 checkNotBlank，
// 独占全屏全黑或纯色时返回明确错误，不写磁盘。
func GrabRegion(x, y, w, h int) (*image.RGBA, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("无效截图尺寸（%d×%d）", w, h)
	}
	rgba, err := grabScreenPixels(x, y, w, h)
	if err != nil {
		return nil, err
	}
	if err := checkNotBlank(rgba, w, h); err != nil {
		return nil, err
	}
	return &image.RGBA{Pix: rgba, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
}

// captureAroundCursor 以光标为中心抓一块 w×h 的屏幕，编码成 PNG 落到临时目录。
//
// 返回的 cursorRelX / cursorRelY 是[光标在**这张图**里的相对位置]（0~1）。
// 下游 MatchRows 拿它算「这行字离鼠标有多远」——用相对比例而不是像素，
// 是因为截图被夹取后尺寸会变（贴边、屏幕比窗口小），像素距离就不再可比了。
func captureAroundCursor(w, h int) (pngPath string, cursorRelX, cursorRelY float64, err error) {
	if w <= 0 {
		w = CaptureW
	}
	if h <= 0 {
		h = CaptureH
	}
	var pt winPoint
	if ok, _, callErr := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return "", 0, 0, fmt.Errorf("取不到光标位置：%v", callErr)
	}
	cx, cy := int(pt.X), int(pt.Y)

	// 虚拟桌面：多屏拼起来的那块矩形，左上角在左/上副屏时是负数。
	orgX, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	orgY, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
	orgXi, orgYi, vwi, vhi := int(int32(orgX)), int(int32(orgY)), int(int32(vw)), int(int32(vh))
	if vwi <= 0 || vhi <= 0 {
		// 取不到虚拟桌面（极老系统 / GDI 被拒）时退回主屏。
		cx0, _, _ := procGetSystemMetrics.Call(smCxScreen)
		cy0, _, _ := procGetSystemMetrics.Call(smCyScreen)
		orgXi, orgYi, vwi, vhi = 0, 0, int(int32(cx0)), int(int32(cy0))
	}
	if vwi <= 0 || vhi <= 0 {
		return "", 0, 0, fmt.Errorf("取不到屏幕尺寸，无法局部截屏")
	}

	rx, ry, rw, rh := CaptureRect(cx-orgXi, cy-orgYi, vwi, vhi, w, h)
	if rw <= 0 || rh <= 0 {
		return "", 0, 0, fmt.Errorf("裁剪矩形算出来是空的（%d×%d）", rw, rh)
	}

	rgba, err := grabScreenPixels(orgXi+rx, orgYi+ry, rw, rh)
	if err != nil {
		return "", 0, 0, err
	}
	if err := checkNotBlank(rgba, rw, rh); err != nil {
		return "", 0, 0, err
	}

	img := &image.RGBA{Pix: rgba, Stride: rw * 4, Rect: image.Rect(0, 0, rw, rh)}
	dir := TempDir()
	path, werr := writePNG(dir, img)
	if werr != nil {
		return "", 0, 0, werr
	}
	// 相对位置按**实际**宽高算：贴边时 rw/rh 比 w/h 小，用 w/h 会偏。
	return path, float64(cx-orgXi-rx) / float64(rw), float64(cy-orgYi-ry) / float64(rh), nil
}

// grabScreenPixels 抓一块屏幕区域，返回 RGBA（每像素 4 字节，行优先）。
//
// 零 GDI 泄漏是硬要求：这个函数每次按热键都会跑一遍，漏一个 HDC/HBITMAP
// 就是整局的句柄泄漏（GDI 对象上限 10000，一局几百次就爆）。
// 所以三件东西（屏幕 DC、内存 DC、位图）各配一条 defer，位图还要先恢复原来的选中对象，
// 否则 DeleteObject 在位图仍被 DC 选中时不会真正释放。
func grabScreenPixels(x, y, w, h int) ([]byte, error) {
	hScreen, _, dcErr := procGetDC.Call(0)
	if hScreen == 0 {
		return nil, fmt.Errorf("GetDC(0) 失败：%v", dcErr)
	}
	defer procReleaseDC.Call(0, hScreen)

	hMem, _, memErr := procCreateCompatibleDC.Call(hScreen)
	if hMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC 失败：%v", memErr)
	}
	defer procDeleteDC.Call(hMem)

	hBmp, _, bmpErr := procCreateCompatibleBitmap.Call(hScreen, uintptr(w), uintptr(h))
	if hBmp == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap 失败：%v", bmpErr)
	}

	old, _, _ := procSelectObject.Call(hMem, hBmp)
	// 先把原对象选回去，再删位图：位图还留在 DC 里时 DeleteObject 只是「标记待删」，
	// 句柄会一直挂着 —— 这是最常见的 GDI 泄漏写法。两条清理合成一条 defer，
	// 顺序固定为「恢复原对象 → 删位图」，别拆成两条互相赛跑。
	defer func() {
		if old != 0 && old != ^uintptr(0) {
			procSelectObject.Call(hMem, old)
		}
		procDeleteObject.Call(hBmp)
	}()

	if ok, _, bltErr := procBitBlt.Call(
		hMem, 0, 0, uintptr(w), uintptr(h),
		hScreen, uintptr(uint32(x)), uintptr(uint32(y)),
		uintptr(srcCopy|captureBlt),
	); ok == 0 {
		return nil, fmt.Errorf("BitBlt 失败：%v", bltErr)
	}

	buf := make([]byte, w*h*4)
	info := bitmapInfo{}
	info.Header.Size = uint32(unsafe.Sizeof(info.Header))
	info.Header.Width = int32(w)
	// 负高度 = 自上而下：不这么写，GetDIBits 会给一张上下颠倒的图，
	// 光标相对坐标与行位置全反过来（取价会认到鼠标正下方之外的东西）。
	info.Header.Height = -int32(h)
	info.Header.Planes = 1
	info.Header.BitCount = 32
	info.Header.Compression = 0 // BI_RGB

	got, _, dibErr := procGetDIBits.Call(
		hMem, hBmp, 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&info)),
		dibRGBColors,
	)
	if got == 0 {
		return nil, fmt.Errorf("GetDIBits 失败：%v", dibErr)
	}

	// BGRA → RGBA：GDI 给的是 BMP 字节序，image.RGBA 要 R 在前。
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 0xFF // 桌面没有 alpha 通道，读到的是 0，必须补成不透明
	}
	return buf, nil
}

// checkNotBlank 判断这张图是不是「没抓到东西」：全黑，或者全是同一个颜色。
//
// 独占全屏下 DWM 停止合成，BitBlt 拿到整片黑；切到别的桌面 / 锁屏 / 显示器休眠
// 也可能是纯色。这两种情况 OCR 一条都认不出来，却在日志里长得像「识别失败」，
// 所以要在这一步就把原因说清楚。
func checkNotBlank(pix []byte, w, h int) error {
	if len(pix) < 4 || w <= 0 || h <= 0 {
		return fmt.Errorf("截图是空的（%d×%d）", w, h)
	}
	first := pix[:4]
	uniform := true
	black := first[0] == 0 && first[1] == 0 && first[2] == 0
	for i := 4; i+3 < len(pix); i += 4 {
		if pix[i] != first[0] || pix[i+1] != first[1] || pix[i+2] != first[2] {
			uniform = false
			black = false
			break
		}
	}
	switch {
	case uniform && black:
		return fmt.Errorf("画面全黑：独占全屏下请改为无边框窗口化")
	case uniform:
		return fmt.Errorf("画面是一片纯色（#%02x%02x%02x）：游戏可能没在前台，或显示器已休眠",
			first[0], first[1], first[2])
	}
	return nil
}

// writePNG 把图编码成 PNG 写进 dir，返回完整路径。
//
// 文件名前缀固定 peek-tmp-：AtCursor 用完立刻 os.Remove，
// 万一进程被杀留下孤儿，用户也能一眼看出这是临时文件而不是截图。
func writePNG(dir string, img image.Image) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("没有可写的临时目录")
	}
	name := fmt.Sprintf("peek-tmp-%d.png", time.Now().UnixNano())
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("写不了临时图（%s）：%v", dir, err)
	}
	encErr := png.Encode(f, img)
	closeErr := f.Close()
	if encErr != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("PNG 编码失败：%v", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("PNG 落盘失败：%v", closeErr)
	}
	return path, nil
}

// cleanupStale 清掉上一次被强杀留下的 peek-tmp-*.png。
// 只清自己的前缀，不碰任何别的文件；失败就静默（清不掉也不影响这次取价）。
func cleanupStale(dir string) {
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "peek-tmp-") || !strings.HasSuffix(name, ".png") {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// TempDir 返回局部截图的落点目录。
//
// 必须避开 %TEMP%：火绒 6.0 把本程序的进程树关进「只许写自己 exe 所在目录」的笼子，
// 往 %LOCALAPPDATA%\Temp 写会被 Access is denied（cleaner_purge.go 有完整实测清单）。
// 所以顺序照那份范式：注入的 Provider（根包给 exeFolder）→ os.Executable() 的目录
// （测试二进制走这条）→ 最后才 TEMP。
//
// Provider 由宿主注入（SetTempDirProvider），本包不认识 exeFolder 这个包级变量。
func TempDir() string {
	if fn := tempDirProvider(); fn != nil {
		if dir := fn(); dir != "" {
			return dir
		}
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return os.TempDir()
}
