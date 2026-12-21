package gym

import (
	"errors"
	"image"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var beep = syscall.NewLazyDLL("kernel32.dll").NewProc("Beep")

//go:uintptrescapes
func win(d *syscall.LazyDLL, n string, args ...uintptr) uintptr {
	r, _, _ := d.NewProc(n).Call(args...)
	return r
}

func foreground() (uintptr, image.Rectangle) {
	h := win(user, "GetForegroundWindow")
	var title [256]uint16
	win(user, "GetWindowTextW", h, uintptr(unsafe.Pointer(&title[0])), 256)
	if syscall.UTF16ToString(title[:]) != "Escape from Tarkov" {
		return 0, image.Rectangle{}
	}
	var rc [4]int32
	var pt [2]int32
	if win(user, "GetClientRect", h, uintptr(unsafe.Pointer(&rc))) == 0 || win(user, "ClientToScreen", h, uintptr(unsafe.Pointer(&pt))) == 0 {
		return 0, image.Rectangle{}
	}
	return h, image.Rect(0, 0, int(rc[2]), int(rc[3])).Add(image.Pt(int(pt[0]), int(pt[1])))
}

// Same SRCCOPY path as peek.grabScreenPixels. Only copy three center rows.
func strip(x, y, w int) *image.RGBA {
	dc := win(user, "GetDC", 0)
	if dc == 0 {
		return nil
	}
	defer win(user, "ReleaseDC", 0, dc)
	mem := win(gdi, "CreateCompatibleDC", dc)
	if mem == 0 {
		return nil
	}
	defer win(gdi, "DeleteDC", mem)
	header := [11]int32{40, int32(w), -3, 1 | 32<<16}
	var bits unsafe.Pointer
	bm := win(gdi, "CreateDIBSection", dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bm == 0 {
		return nil
	}
	defer win(gdi, "DeleteObject", bm)
	old := win(gdi, "SelectObject", mem, bm)
	if old == 0 || bits == nil {
		return nil
	}
	defer win(gdi, "SelectObject", mem, old)
	if win(gdi, "BitBlt", mem, 0, 0, uintptr(w), 3, dc, uintptr(x), uintptr(y), 0xcc0020) == 0 || win(gdi, "GdiFlush") == 0 {
		return nil
	}
	im := image.NewRGBA(image.Rect(0, 0, w, 3))
	p := unsafe.Slice((*byte)(bits), w*12)
	for i := 0; i < len(p); i += 4 {
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = p[i+2], p[i+1], p[i], 255
	}
	return im
}

// White STATIC popup: no activation, no input handling, outside the sample row.
func flash(r image.Rectangle) {
	class, _ := syscall.UTF16PtrFromString("STATIC")
	h := win(user, "CreateWindowExW", 0x080800A8, uintptr(unsafe.Pointer(class)), 0, 0x80000006, uintptr(r.Min.X+r.Dx()/2-48), uintptr(r.Min.Y+r.Dy()/4), 96, 16, 0, 0, 0, 0)
	if h == 0 {
		return
	}
	defer win(user, "DestroyWindow", h)
	win(user, "SetLayeredWindowAttributes", h, 0, 230, 2)
	win(user, "ShowWindow", h, 4)
	win(user, "UpdateWindow", h)
	time.Sleep(75 * time.Millisecond)
}

// RunRound waits for the game once, then cancels on any focus or geometry change.
func RunRound(args []string, rect func(int, int, int, int, int, int) (int, int, int, int)) error {
	cfg := DefaultConfig()
	if len(args) > 1 {
		return errors.New("用法 --gym [150ms]")
	}
	if len(args) == 1 {
		lead, err := time.ParseDuration(args[0])
		if err != nil {
			return err
		}
		cfg.ReactionLead = lead
	}
	e, err := New(cfg)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	e.Arm()
	var target uintptr
	var client image.Rectangle
	for end := time.Now().Add(45 * time.Second); time.Now().Before(end); {
		time.Sleep(8 * time.Millisecond)
		h, r := foreground()
		if target == 0 {
			if h == 0 || r.Dy() < 300 || r.Dx() < 300 {
				continue
			}
			target, client = h, r
		}
		if h != target || r != client {
			return nil
		}
		x, y, w, _ := rect(r.Dx()/2, r.Dy()/2, r.Dx(), r.Dy(), min(r.Dx(), r.Dy())/2, 3)
		start := time.Now()
		im := strip(x+r.Min.X, y+r.Min.Y, w)
		if im == nil {
			return errors.New("GDI 截取失败")
		}
		f := Frame{Image: im, Client: r, Focused: true, Started: start, Finished: time.Now()}
		cue, _ := e.Step(f, time.Now())
		if cue == nil {
			if e.fired {
				return nil
			}
			continue
		}
		time.Sleep(time.Until(cue.DispatchAt))
		h, r = foreground()
		if h != target || r != client || time.Since(cue.DispatchAt) > cfg.LateTolerance || !time.Now().Before(cue.Arrival) {
			return nil
		}
		done := make(chan struct{})
		go func() { defer close(done); beep.Call(1050, 55) }()
		flash(r)
		<-done
		return nil
	}
	return nil
}
