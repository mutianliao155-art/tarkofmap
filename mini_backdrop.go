//go:build windows

package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"unsafe"
)

// WebView2 的 windowed / 视觉托管合成面在 runtime 154+ 起恒定不透明（页面透明处 = 主题底色），
// 所以"窗口真透明"这条路走不通。这里换个做法：让窗口对屏幕捕获隐身
// （WDA_EXCLUDEFROMCAPTURE），主进程就能 BitBlt 到窗口**背后的游戏画面**，
// 页面再把这张图铺在最底层、把地图按真实 alpha 叠上去 —— 看起来就是真透明。

const (
	wdaNone               = 0x00000000
	wdaMonitor            = 0x00000001
	wdaExcludeFromCapture = 0x00000011
	biCaptureRGB          = 0
	captureSrcCopy        = 0x00CC0020
	captureSrcCopyBlend   = 0x00CC0020 | 0x40000000 // SRCCOPY | CAPTUREBLT
)

var procSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")

// miniCaptureExcluded 表示本进程创建的窗口已对屏幕捕获隐身（只有 mini 进程自己会用）。
var miniCaptureExcluded bool

var procGetWindowDisplayAffinity = user32.NewProc("GetWindowDisplayAffinity")

// miniCaptureReady 跨进程问"那个小地图窗口现在是不是隐身了"。
// 判据只能查窗口属性：主进程和 mini 进程是两个进程，各自的全局变量互不可见。
func miniCaptureReady() bool {
	hwnd := findMiniWindow()
	if hwnd == 0 {
		return false
	}
	var aff uint32
	ok, _, _ := procGetWindowDisplayAffinity.Call(hwnd, uintptr(unsafe.Pointer(&aff)))
	return ok != 0 && aff == uint32(wdaExcludeFromCapture)
}

// excludeFromCapture 让小地图窗口不出现在任何屏幕捕获里（含 BitBlt 抢屏）。
// 必须在窗口可见之后调用；失败只记日志，功能退化成"背景是自己"。
func excludeFromCapture(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	// 调试开关：设 TARKOV_MINI_CAPTURE=1 时不隐身，便于从外部截图核对合成结果。
	if os.Getenv("TARKOV_MINI_CAPTURE") == "1" {
		logEvent("mini capture visible (TARKOV_MINI_CAPTURE=1)")
		return
	}
	ok, _, err := procSetWindowDisplayAffinity.Call(hwnd, uintptr(wdaExcludeFromCapture))
	if ok == 0 {
		logEvent("mini exclude-from-capture failed hwnd=%v err=%v", hwnd, err)
		return
	}
	miniCaptureExcluded = true
	logEvent("mini excluded from screen capture hwnd=%v", hwnd)
}

// captureMiniBackdrop 抓小地图窗口所在矩形的屏幕内容（窗口自身已隐身），
// 返回 RGB 像素与宽高。抓不到返回错误。
func captureMiniBackdrop() (*image.RGBA, error) {
	hwnd := findMiniWindow()
	if hwnd == 0 {
		return nil, errors.New("mini window not found")
	}
	var r winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return nil, errors.New("GetWindowRect failed")
	}
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || h <= 0 || w > 4000 || h > 4000 {
		return nil, errors.New("bad mini rect")
	}

	memDC, _, _ := procCreateCompatibleDC.Call(0)
	if memDC == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	var bi struct {
		bitmapInfoHeader
		Colors [3]uint32
	}
	bi.BiSize = 40
	bi.BiWidth = int32(w)
	bi.BiHeight = -int32(h) // 负数 = 自上而下
	bi.BiPlanes = 1
	bi.BiBitCount = 32
	bi.BiCompression = biCaptureRGB
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil, errors.New("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(bmp)
	prev, _, _ := procSelectObject.Call(memDC, bmp)
	defer procSelectObject.Call(memDC, prev)

	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, screen)

	ok, _, _ := procBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screen, uintptr(r.Left), uintptr(r.Top), uintptr(captureSrcCopyBlend))
	if ok == 0 {
		ok, _, _ = procBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screen, uintptr(r.Left), uintptr(r.Top), uintptr(captureSrcCopy))
	}
	if ok == 0 {
		return nil, errors.New("BitBlt failed")
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i < w*h; i++ {
		b, g, rr := src[i*4], src[i*4+1], src[i*4+2]
		img.Pix[i*4] = rr
		img.Pix[i*4+1] = g
		img.Pix[i*4+2] = b
		img.Pix[i*4+3] = 0xFF
	}
	return img, nil
}


// captureMiniBackdropJPEG 把背后的画面编码成 JPEG（体积小、够用）。
// 同时返回**抓这帧时**窗口的屏幕坐标：页面要靠它把这帧精确摆到窗口当前位置
// （拖动时窗口一直在动，事后读坐标会差几十毫秒，那就是拖影）。
func captureMiniBackdropJPEG() ([]byte, int, int, error) {
	hwnd := findMiniWindow()
	if hwnd == 0 {
		return nil, 0, 0, errors.New("mini window not found")
	}
	var r winRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return nil, 0, 0, errors.New("GetWindowRect failed")
	}
	// 先抓坐标再抓像素：这一对必须来自同一时刻。
	img, err := captureMiniBackdrop()
	if err != nil {
		return nil, 0, 0, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 86}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), int(r.Left), int(r.Top), nil
}
