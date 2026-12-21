package gym

import (
	"errors"
	"fmt"
	"image"
	"time"
)

// ErrFocusLost / ErrGeometryChanged 表示这一轮不能再继续，宿主应停止并报告。
var (
	ErrFocusLost       = errors.New("gym: focus lost; rearm required")
	ErrGeometryChanged = errors.New("gym: geometry changed; recalibrate and rearm")
)

// ClickPlan 是引擎给出的「什么时候按左键」。
type ClickPlan struct {
	Due     time.Time // 应按下左键的时刻 = Contact - ClickLead
	Contact time.Time // 预测两条边中心重合（gap=0）的时刻
	Speed   float64   // 拟合得到的外环收拢速度（像素/秒）
}

// Engine 消费一帧帧的条带画面，只在轨迹证据充分时给出一次点击计划；
// 真正的按键由宿主（host_windows.go）在 Due 时刻用系统鼠标输入完成。
type Engine struct {
	cfg    Config
	p      predictor
	client image.Rectangle
	hasCli bool
	fired  bool

	// Trace 非 nil 时，每次 Step 都会收到一行诊断（读到了什么、预测成不成、是否拍板）。
	// 只用于排障；是否节流由调用方决定。
	Trace func(line string)
}

// New 校验参数并返回一个未点过的引擎。
func New(c Config) (*Engine, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &Engine{cfg: c}, nil
}

// Reset 清空轨迹与「本轮已出手」闩锁（点击后 / 冷却后调用）。
func (e *Engine) Reset() {
	e.p.reset()
	e.fired = false
}

// Step 喂入一帧。
//   - 返回 (nil, nil)：这一帧没有可点的东西，或预测还不够近（继续采样）；
//   - 返回 (plan, nil)：证据已足且距预测碰线 ≤ CommitWindow，宿主应在 plan.Due 按左键；
//     每个 plan 只发放一次，宿主必须随后调用 Reset；
//   - 返回 error：帧失效（过期、乱序、失焦、几何变化）。失焦/几何变化属终止类。
func (e *Engine) Step(f Frame, now time.Time) (*ClickPlan, error) {
	plan, diag, err := e.step(f, now)
	if e.Trace != nil {
		e.Trace(diag)
	}
	return plan, err
}

func (e *Engine) step(f Frame, now time.Time) (*ClickPlan, string, error) {
	if e.fired {
		return nil, "fired; waiting reset", nil
	}
	if !f.Focused {
		e.Reset()
		return nil, "unfocused", ErrFocusLost
	}
	if f.Client.Empty() {
		e.Reset()
		return nil, "empty client rectangle", errors.New("gym: empty client rectangle")
	}
	if f.Finished.Before(f.Started) {
		e.Reset()
		return nil, "out-of-order frame", errors.New("gym: out-of-order frame")
	}
	if age := now.Sub(f.Finished); age > e.cfg.MaxFrameAge || age < -5*time.Millisecond {
		e.p.reset()
		return nil, fmt.Sprintf("stale frame age=%.1fms", float64(age)/float64(time.Millisecond)), errors.New("gym: stale or invalid capture timestamps")
	}
	if !e.hasCli {
		e.client = f.Client
		e.hasCli = true
	} else if f.Client != e.client {
		e.Reset()
		e.client = f.Client
		return nil, "geometry changed", ErrGeometryChanged
	}
	scale := float64(f.Client.Dy()) / 1080.0
	r, derr := DetectLines(f.Image, e.cfg, f.Client.Dy())
	if derr != nil {
		// 这一帧读不出两条收敛的边（没有 UI、已并合、背景干扰）：轨迹作废，不点。
		e.p.reset()
		return nil, "read: " + derr.Error(), nil
	}
	b := f.Image.Bounds()
	head := fmt.Sprintf("gap=%.2f target=%.2f moving=%.2f wT=%.1f wM=%.1f touch=%.1f merged=%v img=%dx%d", r.Gap, r.Target, r.Moving, r.TargetW, r.MovingW, r.Touch, r.Merged, b.Dx(), b.Dy())
	fc, ok := e.p.add(f.Finished, r, e.cfg, scale)
	if !ok {
		return nil, head + fmt.Sprintf(" predict=no n=%d", len(e.p.samples)), nil
	}
	remain := fc.contact.Sub(now)
	remTouch := fc.touchAt.Sub(now)
	tail := fmt.Sprintf(" predict=yes v=%.1f remain=%.1fms remTouch=%.1fms n=%d", fc.speed,
		float64(remain)/float64(time.Millisecond), float64(remTouch)/float64(time.Millisecond), len(e.p.samples))
	// 拍板条件照 TarkBot：距「边沿相碰」≤ CommitWindow（约一个帧周期）就定下这一拍。
	// 不能用「距 gap=0 还剩多少」当条件——真机上外环碰到粗边后两段会并成一段，
	// 读数直接变成 Merged，那样等到 gap=0 前 60ms 时轨迹早被清空了。
	if remTouch > e.cfg.CommitWindow {
		// 还没到「最后一拍」：继续采样，下一次读数会让速度与碰线时刻更准。
		return nil, head + tail, nil
	}
	e.fired = true
	return &ClickPlan{
		Due:     fc.contact.Add(-e.cfg.ClickLead),
		Contact: fc.contact,
		Speed:   fc.speed,
	}, head + tail + " PLAN", nil
}
