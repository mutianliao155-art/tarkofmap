//go:build windows

package gym

// 健身房 QTE 自动点击（Windows 宿主）。
//
// 流程参照 TarkBot 的 gym_bot：前台是塔科夫 → 连续抓取右侧条带像素 →
// 读出固定内边框与外环两条亮线 → 线性预测两条边中心重合的时刻 →
// 提前 ClickLead 用系统鼠标输入（SetCursorPos + SendInput）点一下左键。
// 只在 塔科夫窗口前台 时工作；失焦、窗口尺寸/位置变化立即停止。

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	gymFocusWait                 = 45 * time.Second
	gymSessionTimeout            = 30 * time.Minute
	gymMinClientDim              = 300
	gymInitialSettle             = 150 * time.Millisecond
	gymMaxConsecutiveBadCaptures = 120
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	winmm    = syscall.NewLazyDLL("winmm.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procGetWindowTextW      = user32.NewProc("GetWindowTextW")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procClientToScreen      = user32.NewProc("ClientToScreen")
	procSetCursorPos        = user32.NewProc("SetCursorPos")
	procSendInput           = user32.NewProc("SendInput")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procTimeBeginPeriod     = winmm.NewProc("timeBeginPeriod")
	procTimeEndPeriod       = winmm.NewProc("timeEndPeriod")
	procGetCurrentThread    = kernel32.NewProc("GetCurrentThread")
	procGetThreadPriority   = kernel32.NewProc("GetThreadPriority")
	procSetThreadPriority   = kernel32.NewProc("SetThreadPriority")
)

const (
	smCXScreen = 0
	smCYScreen = 1

	inputMouse         = 0
	mouseEventLeftDown = 0x0002
	mouseEventLeftUp   = 0x0004
)

type winRect struct {
	left, top, right, bottom int32
}

type winPoint struct {
	x, y int32
}

func windowTitle(hwnd uintptr) string {
	var buf [512]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// isTarkovWindowTitle 认的是游戏客户端窗口标题（EscapeFromTarkov / Escape from Tarkov）。
func isTarkovWindowTitle(title string) bool {
	compact := strings.ReplaceAll(strings.TrimSpace(title), " ", "")
	return strings.EqualFold(compact, "escapefromtarkov")
}

// foreground 返回当前前台窗口（仅当它是塔科夫时）及其客户区在屏幕上的物理矩形。
func foreground() (uintptr, image.Rectangle) {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, image.Rectangle{}
	}
	if !isTarkovWindowTitle(windowTitle(hwnd)) {
		return 0, image.Rectangle{}
	}
	var rc winRect
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
		return 0, image.Rectangle{}
	}
	var pt winPoint
	if ok, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0, image.Rectangle{}
	}
	return hwnd, image.Rect(int(pt.x)+int(rc.left), int(pt.y)+int(rc.top), int(pt.x)+int(rc.right), int(pt.y)+int(rc.bottom))
}

// mouseInputLayout 与 Win32 MOUSEINPUT 在 64 位下等长（32 字节）：
// dx,dy,mouseData,dwFlags,time 各 4 字节 + 4 字节对齐填充 + dwExtraInfo 8 字节。
type mouseInputLayout struct {
	dx          int32
	dy          int32
	mouseData   uint32
	dwFlags     uint32
	time        uint32
	_           uint32
	dwExtraInfo uintptr
}

// sendInputLayout 与 Win32 INPUT 在 64 位下等长（40 字节）。
type sendInputLayout struct {
	kind uint32
	_    uint32
	mi   mouseInputLayout
}

// gymClickHold 按下左键后保持多久再松开。对齐 Tarkov-Gym-AHK 的 Sleep 43.2ms：
// 按下状态跨过约 6 帧（144fps），末尾薄目标带（约 ±10ms）也有帧落在判定窗口里。
const gymClickHold = 43 * time.Millisecond

// mouseDownLeft 把光标移到 pt 并按下左键，返回按下调用返回后的时刻（迟到的基准）。
func mouseDownLeft(pt image.Point) (time.Time, error) {
	if r, _, _ := procSetCursorPos.Call(uintptr(int32(pt.X)), uintptr(int32(pt.Y))); r == 0 {
		return time.Time{}, errors.New("无法移动鼠标光标（目标可能被权限更高的窗口占用）")
	}
	down := sendInputLayout{kind: inputMouse, mi: mouseInputLayout{dwFlags: mouseEventLeftDown}}
	if r, _, e := procSendInput.Call(1, uintptr(unsafe.Pointer(&down)), unsafe.Sizeof(down)); int(r) != 1 {
		return time.Time{}, fmt.Errorf("鼠标按下输入被系统拒绝：%v", e)
	}
	return time.Now(), nil
}

// mouseUpLeft 松开左键。
func mouseUpLeft() error {
	up := sendInputLayout{kind: inputMouse, mi: mouseInputLayout{dwFlags: mouseEventLeftUp}}
	if r, _, e := procSendInput.Call(1, uintptr(unsafe.Pointer(&up)), unsafe.Sizeof(up)); int(r) != 1 {
		return fmt.Errorf("鼠标松开输入被系统拒绝：%v", e)
	}
	return nil
}

// sendLeftClick 按下左键、保持 gymClickHold 再松开（SendInput 注入，走系统鼠标输入队列），
// 返回按下的时刻。迟到的测量用按下时刻，不用松开的时刻。
func sendLeftClick(pt image.Point) (time.Time, error) {
	pressedAt, err := mouseDownLeft(pt)
	if err != nil {
		return time.Time{}, err
	}
	waitUntil(pressedAt.Add(gymClickHold))
	if err := mouseUpLeft(); err != nil {
		return pressedAt, err
	}
	return pressedAt, nil
}

// waitUntil 等到 due：远的时候用睡眠，最后 3ms 纯忙等，并把本线程临时提到
// THREAD_PRIORITY_HIGHEST。不能用 runtime.Gosched 自旋：它把 CPU 让给游戏和抓帧
// 线程，调度回来时已经晚 5~20ms（21:17 轮 overshoot 0.1~17.4ms 就是这么来的）。
func waitUntil(due time.Time) {
	for {
		d := time.Until(due)
		if d <= 0 {
			return
		}
		if d > 3*time.Millisecond {
			time.Sleep(d - 2*time.Millisecond)
			continue
		}
		break
	}
	tid, _, _ := procGetCurrentThread.Call()
	old, _, _ := procGetThreadPriority.Call(tid)
	procSetThreadPriority.Call(tid, 2) // THREAD_PRIORITY_HIGHEST
	for time.Until(due) > 0 {
		// 忙等：最后几毫秒必须占着 CPU，让 time.Now 的读数和 SendInput 之间不再被调度插入。
	}
	if old <= 15 {
		procSetThreadPriority.Call(tid, old)
	}
}

// RunRound 是 `TarkovLocalMap.exe --gym [20ms]` 的全部逻辑：
// 最多等 45 秒让玩家切回塔科夫窗口，然后连续自动点击健身房 QTE，直到
// 失焦 / 窗口几何变化 / 30 分钟上限 / 被父进程结束。
func RunRound(args []string, rect RectFunc, grab GrabFunc) error {
	if rect == nil || grab == nil {
		return errors.New("gym: 截图适配函数未注入")
	}
	lead, err := ParseArgs(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if os.Getenv("TARKOV_GYM_PARENT_PIPE") == "1" {
		go func() {
			var b [1]byte
			_, _ = os.Stdin.Read(b[:])
			cancel()
		}()
	}
	cfg := DefaultConfig()
	cfg.ClickLead = lead
	engine, err := New(cfg)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	if r, _, _ := procTimeBeginPeriod.Call(1); r == 0 {
		defer procTimeEndPeriod.Call(1)
	}

	// 1) 等玩家切回塔科夫（前台窗口）。
	var hwnd uintptr
	var client image.Rectangle
	waitDeadline := time.Now().Add(gymFocusWait)
	for {
		if ctx.Err() != nil {
			return nil
		}
		h, r := foreground()
		if h != 0 && r.Dx() >= gymMinClientDim && r.Dy() >= gymMinClientDim {
			hwnd, client = h, r
			break
		}
		if time.Now().After(waitDeadline) {
			fmt.Fprintln(os.Stderr, "等待超时：45 秒内未检测到前台塔科夫窗口（EscapeFromTarkov）")
			return nil
		}
		time.Sleep(8 * time.Millisecond)
	}
	time.Sleep(gymInitialSettle)
	if h, r := foreground(); h != 0 && r.Dx() >= gymMinClientDim && r.Dy() >= gymMinClientDim {
		hwnd, client = h, r
	}

	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)

	adapter := CaptureAdapter{
		Now: time.Now,
		Geometry: func(context.Context) (image.Rectangle, bool, error) {
			h, r := foreground()
			if h == 0 || h != hwnd {
				return image.Rectangle{}, false, nil
			}
			return r, true, nil
		},
		Grab: func(_ context.Context, cl image.Rectangle) (image.Image, error) {
			lay := LayoutFor(cl, cfg)
			x, y, w, h := StripGrabArgs(lay, int(screenW), int(screenH), rect)
			if w <= 0 || h <= 0 {
				return nil, errors.New("gym: 条带落在屏幕外")
			}
			return grab(x, y, w, h)
		},
	}
	var clicks, misses, captures, staleFrames, badCaptures int
	var hits, reds, toneUnknown int
	debug := openDebugLog()
	defer debug.Close()
	var dump *frameDump
	if strings.TrimSpace(os.Getenv("TARKOV_GYM_DUMP")) != "" {
		dump = openFrameDump()
		defer dump.Close()
	}
	var lastDiag string
	engine.Trace = func(s string) {
		lastDiag = s
		debug.Trace(s)
	}
	{
		lay := LayoutFor(client, cfg)
		gx, gy, gw, gh := StripGrabArgs(lay, int(screenW), int(screenH), rect)
		debug.Note(fmt.Sprintf("START hwnd=%#x client=%v screen=%dx%d roi=%v grabrect=(%d,%d %dx%d) click=%v lead=%v commit=%v dump=%v",
			hwnd, client, int(screenW), int(screenH), lay.ROI, gx, gy, gw, gh, lay.Click, cfg.ClickLead, cfg.CommitWindow, dump != nil))
	}
	report := func(reason string) {
		debug.Note("END " + reason)
		extra := ""
		if dump == nil {
			extra = fmt.Sprintf("；命中 %d、落空 %d、未判读 %d", hits, reds, toneUnknown)
		}
		fmt.Fprintf(os.Stderr, "%s（已点击 %d 次%s；窗口跳过 %d 次，抓帧 %d 次，失效帧 %d）\n", reason, clicks, extra, misses, captures, staleFrames)
	}

	started := time.Now()

	for {
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) >= gymSessionTimeout {
			report("已结束：达到 30 分钟自动点击上限")
			return nil
		}
		f, cerr := adapter.Capture(ctx)
		if cerr != nil {
			msg := cerr.Error()
			debug.Trace("capture error: " + msg)
			switch {
			case strings.Contains(msg, "unavailable or unfocused"):
				report("已结束：游戏窗口失焦或切换")
				return nil
			case strings.Contains(msg, "client changed during capture"):
				h, r := foreground()
				if h != hwnd {
					report("已结束：游戏窗口失焦或切换")
					return nil
				}
				if r != client {
					report("已结束：游戏窗口尺寸或位置变化")
					return nil
				}
				badCaptures++
				if badCaptures >= gymMaxConsecutiveBadCaptures {
					report("抓屏中断：窗口状态持续不稳定")
					return nil
				}
				time.Sleep(8 * time.Millisecond)
				continue
			default:
				badCaptures++
				if badCaptures >= gymMaxConsecutiveBadCaptures {
					report("抓屏中断：" + msg)
					return nil
				}
				time.Sleep(8 * time.Millisecond)
				continue
			}
		}
		if f.Client != client {
			report("已结束：游戏窗口尺寸或位置变化")
			return nil
		}
		badCaptures = 0
		captures++

		plan, serr := engine.Step(f, time.Now())
		if dump != nil {
			dump.Add(f.Image, lastDiag)
			if dump.WantsContext() {
				lay0 := LayoutFor(client, cfg)
				ctxRect := image.Rect(lay0.ROI.Min.X-200, lay0.ROI.Min.Y-110, lay0.ROI.Max.X+60, lay0.ROI.Max.Y+80)
				if ctxImg, gerr := grab(ctxRect.Min.X, ctxRect.Min.Y, ctxRect.Dx(), ctxRect.Dy()); gerr == nil {
					dump.AddContext(ctxImg, lastDiag)
				}
			}
		}
		if serr != nil {
			if errors.Is(serr, ErrFocusLost) || errors.Is(serr, ErrGeometryChanged) {
				report("已结束：" + serr.Error())
				return nil
			}
			staleFrames++
			continue
		}
		if plan == nil {
			continue
		}

		// 排障落盘：等拍子的时候继续逐帧记录（不进引擎），能看到环一路收到目标的全过程。
		// 必须比 Due 提前 35ms 收手：dump.Add 会同步编码写 PNG（5~20ms），最后一帧若跨过
		// Due 就会把按键推迟十几毫秒——20:58 与 21:11 两轮薄带落空的主因之一。
		if dump != nil {
			stopAt := plan.Due.Add(-35 * time.Millisecond)
			for time.Now().Before(stopAt) {
				lay := LayoutFor(client, cfg)
				gx, gy, gw, gh := StripGrabArgs(lay, int(screenW), int(screenH), rect)
				img, gerr := grab(gx, gy, gw, gh)
				if gerr != nil {
					break
				}
				dump.Add(img, dumpLineDiag(img, cfg, client.Dy(), "wait "))
			}
		}
		// 等到应点时刻。
		if wait := time.Until(plan.Due); wait > 0 {
			debug.Trace(fmt.Sprintf("waiting %.1fms until Due", float64(wait)/float64(time.Millisecond)))
			waitUntil(plan.Due)
		}
		// 按下去之前最后核对一次：还是同一个前台塔科夫窗口、客户区没变。
		h, r := foreground()
		if h != hwnd || r != client {
			report("已结束：触发前游戏窗口失焦或位置变化")
			return nil
		}
		if late := time.Since(plan.Contact); late > cfg.LateTolerance {
			debug.Note(fmt.Sprintf("MISS late=%.1fms", float64(late)/float64(time.Millisecond)))
			misses++
			engine.Reset()
			time.Sleep(80 * time.Millisecond)
			continue
		}
		lay := LayoutFor(client, cfg)
		if ctx.Err() != nil {
			return nil
		}
		pressedAt, err := sendLeftClick(lay.Click)
		if err != nil {
			debug.Note("CLICK FAILED " + err.Error())
			report("点击失败：" + err.Error())
			return err
		}
		clicks++
		lateMs := float64(pressedAt.Sub(plan.Contact)) / float64(time.Millisecond)
		dueMs := float64(pressedAt.Sub(plan.Due)) / float64(time.Millisecond)
		tone := ""
		if dump == nil {
			// 正式路径不落盘：点完约 70ms 回读条带颜色，自己数命中/落空，结果写进 CLICK 日志与结束摘要。
			time.Sleep(70 * time.Millisecond)
			gx, gy, gw, gh := StripGrabArgs(lay, int(screenW), int(screenH), rect)
			if img, gerr := grab(gx, gy, gw, gh); gerr == nil {
				gr, rd := StripTone(img)
				switch {
				case gr > rd && gr > 20:
					hits++
					tone = ", 结果=命中"
				case rd > gr && rd > 20:
					reds++
					tone = ", 结果=落空"
				default:
					toneUnknown++
					tone = ", 结果=未判读"
				}
			} else {
				toneUnknown++
				tone = ", 结果=未判读"
			}
		}
		debug.Note(fmt.Sprintf("CLICK #%d at %v (late=%.1fms, v=%.0fpx/s, hold=%v, overshoot=%.1fms%s)", clicks, lay.Click, lateMs, plan.Speed, gymClickHold, dueMs, tone))
		if dump != nil {
			dump.Mark(fmt.Sprintf("CLICK #%d late=%.1fms v=%.0f hold=%v", clicks, lateMs, plan.Speed, gymClickHold))
		}
		engine.Reset()
		if dump != nil {
			// 排障落盘：点完之后继续录一段，看环是被游戏消掉（命中）还是继续越过目标（落空）。
			postUntil := time.Now().Add(420 * time.Millisecond)
			for time.Now().Before(postUntil) {
				lay := LayoutFor(client, cfg)
				gx, gy, gw, gh := StripGrabArgs(lay, int(screenW), int(screenH), rect)
				img, gerr := grab(gx, gy, gw, gh)
				if gerr != nil {
					break
				}
				dump.Add(img, dumpLineDiag(img, cfg, client.Dy(), "post "))
				time.Sleep(time.Millisecond)
			}
		} else if rest := cfg.Cooldown - 70*time.Millisecond; rest > 0 {
			time.Sleep(rest)
		}
	}
}

// dumpLineDiag 只给排障落盘用：把一帧条带读成诊断文字。
func dumpLineDiag(img image.Image, cfg Config, clientH int, prefix string) string {
	r, err := DetectLines(img, cfg, clientH)
	if err != nil {
		return prefix + "read: " + err.Error()
	}
	return fmt.Sprintf("%sgap=%.2f target=%.2f moving=%.2f wT=%.1f wM=%.1f touch=%.1f merged=%v",
		prefix, r.Gap, r.Target, r.Moving, r.TargetW, r.MovingW, r.Touch, r.Merged)
}
