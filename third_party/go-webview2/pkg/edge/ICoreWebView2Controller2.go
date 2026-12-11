package edge

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

type _ICoreWebView2Controller2Vtbl struct {
	_IUnknownVtbl
	GetIsVisible                      ComProc
	PutIsVisible                      ComProc
	GetBounds                         ComProc
	PutBounds                         ComProc
	GetZoomFactor                     ComProc
	PutZoomFactor                     ComProc
	AddZoomFactorChanged              ComProc
	RemoveZoomFactorChanged           ComProc
	SetBoundsAndZoomFactor            ComProc
	MoveFocus                         ComProc
	AddMoveFocusRequested             ComProc
	RemoveMoveFocusRequested          ComProc
	AddGotFocus                       ComProc
	RemoveGotFocus                    ComProc
	AddLostFocus                      ComProc
	RemoveLostFocus                   ComProc
	AddAcceleratorKeyPressed          ComProc
	RemoveAcceleratorKeyPressed       ComProc
	GetParentWindow                   ComProc
	PutParentWindow                   ComProc
	NotifyParentWindowPositionChanged ComProc
	Close                             ComProc
	GetCoreWebView2                   ComProc
	GetDefaultBackgroundColor         ComProc
	PutDefaultBackgroundColor         ComProc
}

type ICoreWebView2Controller2 struct {
	vtbl *_ICoreWebView2Controller2Vtbl
}

func (i *ICoreWebView2Controller2) AddRef() uintptr {
	r, _, _ := i.vtbl.AddRef.Call()
	return r
}

func (i *ICoreWebView2Controller2) GetDefaultBackgroundColor() (*COREWEBVIEW2_COLOR, error) {
	var err error
	var backgroundColor *COREWEBVIEW2_COLOR
	_, _, err = i.vtbl.GetDefaultBackgroundColor.Call(
		uintptr(unsafe.Pointer(i)),
		uintptr(unsafe.Pointer(&backgroundColor)),
	)
	if err != windows.ERROR_SUCCESS {
		return nil, err
	}
	return backgroundColor, nil
}

// PutDefaultBackgroundColor sets the color the WebView2 control paints behind
// page content. A fully transparent color (A=0) lets the host window show
// through where the page itself is transparent.
func (i *ICoreWebView2Controller2) PutDefaultBackgroundColor(backgroundColor COREWEBVIEW2_COLOR) error {
	if i == nil {
		return errors.New("edge: ICoreWebView2Controller2 为空")
	}
	var err error

	// Cast to a uint32 as that's what the call is expecting
	col := *(*uint32)(unsafe.Pointer(&backgroundColor))

	_, _, err = i.vtbl.PutDefaultBackgroundColor.Call(
		uintptr(unsafe.Pointer(i)),
		uintptr(col),
	)
	if err != windows.ERROR_SUCCESS {
		return err
	}
	return nil
}

// GetICoreWebView2Controller2 is a shortcut to the controller's
// ICoreWebView2Controller2 interface.
func (e *Chromium) GetICoreWebView2Controller2() *ICoreWebView2Controller2 {
	return e.controller.GetICoreWebView2Controller2()
}

// SetTransparentBackground makes the WebView2 control paint nothing behind the
// page, so a page with a transparent body shows the host window through it.
// It returns an error when the installed WebView2 runtime has no
// ICoreWebView2Controller2, in which case the caller should fall back to an
// opaque background.
func (e *Chromium) SetTransparentBackground() error {
	c2 := e.GetICoreWebView2Controller2()
	if c2 == nil {
		CompositionLog("SetTransparentBackground: ICoreWebView2Controller2 unavailable")
		return errors.New("edge: ICoreWebView2Controller2 不可用（WebView2 运行时过旧）")
	}
	err := c2.PutDefaultBackgroundColor(COREWEBVIEW2_COLOR{A: 0, R: 0, G: 0, B: 0})
	if err != nil {
		CompositionLog("PutDefaultBackgroundColor(A=0) failed: " + err.Error())
	} else {
		CompositionLog("PutDefaultBackgroundColor(A=0) ok")
	}
	return err
}
