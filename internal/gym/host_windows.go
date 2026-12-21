//go:build windows

package gym

import (
	"context"
	"errors"
	"image"
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW             = user32.NewProc("GetWindowTextW")
	procGetClientRect              = user32.NewProc("GetClientRect")
	procClientToScreen             = user32.NewProc("ClientToScreen")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procUpdateWindow               = user32.NewProc("UpdateWindow")
	procBeep                       = kernel32.NewProc("Beep")
)

func foreground() (uintptr, image.Rectangle) {
	h, _, _ := procGetForegroundWindow.Call()
	if h == 0 {
		return 0, image.Rectangle{}
	}
	var title [256]uint16
	procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&title[0])), 256)
	if syscall.UTF16ToString(title[:]) != "Escape from Tarkov" {
		return 0, image.Rectangle{}
	}
	var rc [4]int32
	var pt [2]int32
	okRect, _, _ := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&rc)))
	okPt, _, _ := procClientToScreen.Call(h, uintptr(unsafe.Pointer(&pt)))
	if okRect == 0 || okPt == 0 {
		return 0, image.Rectangle{}
	}
	return h, image.Rect(0, 0, int(rc[2]), int(rc[3])).Add(image.Pt(int(pt[0]), int(pt[1])))
}

// White STATIC popup: no activation, no input handling, positioned outside the sample row.
func flash(r image.Rectangle) {
	class, _ := syscall.UTF16PtrFromString("STATIC")
	h, _, _ := procCreateWindowExW.Call(
		0x080800A8,
		uintptr(unsafe.Pointer(class)),
		0,
		0x80000006,
		uintptr(r.Min.X+r.Dx()/2-48),
		uintptr(r.Min.Y+r.Dy()/4),
		96,
		16,
		0, 0, 0, 0,
	)
	if h == 0 {
		return
	}
	defer procDestroyWindow.Call(h)
	procSetLayeredWindowAttributes.Call(h, 0, 230, 2)
	procShowWindow.Call(h, 4)
	procUpdateWindow.Call(h)
	time.Sleep(75 * time.Millisecond)
}

// isFatalCaptureError distinguishes blank/exclusive-fullscreen or focus/geometry
// failures (which should abort with feedback) from transient single-frame detection misses.
func isFatalCaptureError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "画面全黑") ||
		strings.Contains(msg, "纯色") ||
		strings.Contains(msg, "focus lost") ||
		strings.Contains(msg, "geometry changed") ||
		strings.Contains(msg, "client changed")
}

// RunRound waits for the game window once, captures read-only 3-row strips via CaptureAdapter
// backed by the injected peek.CaptureRect + peek.GrabRegion functions, and plays one audio/visual
// cue before returning. Never generates input or reads game memory.
func RunRound(args []string, rect RectFunc, grab GrabFunc) error {
	if rect == nil || grab == nil {
		return errors.New("gym: 截图适配函数未注入")
	}
	lead, err := parseGymArgs(args)
	if err != nil {
		return err
	}
	cfg := DefaultConfig()
	cfg.ReactionLead = lead
	e, err := New(cfg)
	if err != nil {
		return err
	}
	// Strip captures are already centered vertically on cfg.CenterY of the game client rect,
	// so Detect scans the middle row (0.5) of the 3-row strip.
	detectCfg := cfg
	detectCfg.CenterY = 0.5

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var target uintptr
	var client image.Rectangle

	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		h, r := foreground()
		if h != 0 && r.Dy() >= 300 && r.Dx() >= 300 {
			target, client = h, r
			break
		}
		time.Sleep(8 * time.Millisecond)
	}
	if target == 0 {
		return nil
	}

	adapter := CaptureAdapter{
		Now: time.Now,
		Geometry: func(context.Context) (image.Rectangle, bool, error) {
			h, r := foreground()
			if h == 0 || h != target {
				return image.Rectangle{}, false, nil
			}
			return r, true, nil
		},
		Grab: func(_ context.Context, r image.Rectangle) (image.Image, error) {
			cy := int(math.Round(cfg.CenterY * float64(r.Dy()-1)))
			cx := int(math.Round(cfg.CenterX * float64(r.Dx()-1)))
			x, y, w, h := rect(cx, cy, r.Dx(), r.Dy(), min(r.Dx(), r.Dy())/2, 3)
			return grab(x+r.Min.X, y+r.Min.Y, w, h)
		},
	}

	e.Arm()
	e.cfg.CenterY = detectCfg.CenterY

	for time.Now().Before(deadline) {
		time.Sleep(8 * time.Millisecond)
		f, cerr := adapter.Capture(context.Background())
		if cerr != nil {
			if isFatalCaptureError(cerr) {
				return cerr
			}
			h, r := foreground()
			if h != target || r != client {
				return nil
			}
			continue
		}
		if f.Client != client {
			return nil
		}
		cue, serr := e.Step(f, time.Now())
		if isFatalCaptureError(serr) {
			return serr
		}
		if cue == nil {
			if e.fired {
				return nil
			}
			continue
		}
		if wait := time.Until(cue.DispatchAt); wait > 0 {
			time.Sleep(wait)
		}
		h, r := foreground()
		if h != target || r != client || time.Since(cue.DispatchAt) > cfg.LateTolerance || !time.Now().Before(cue.Arrival) {
			return nil
		}
		done := make(chan struct{})
		go func() { defer close(done); procBeep.Call(1050, 55) }()
		flash(r)
		<-done
		return nil
	}
	return nil
}
