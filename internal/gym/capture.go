package gym

import (
	"context"
	"fmt"
	"image"
	"time"
)

// Frame contains pixels only. Client is the physical screen rectangle of the
// client area; moving/resizing it invalidates the current trajectory.
// Started and Finished must come from the same monotonic clock as Engine.Step.
type Frame struct {
	Image             image.Image
	Client            image.Rectangle
	Started, Finished time.Time
	Focused           bool
}

// RectFunc computes a clamped local capture rectangle (matching peek.CaptureRect).
type RectFunc func(cx, cy, sw, sh, w, h int) (x, y, rw, rh int)

// GrabFunc captures a physical screen region as RGBA (matching peek.GrabRegion).
type GrabFunc func(x, y, w, h int) (*image.RGBA, error)

// StripGrabArgs 把条带 ROI 换算成传给 rect 的参数，返回实际截图矩形 (x,y,w,h)。
//
// rect 的语义是 peek.CaptureRect：前两个参数是「中心点」，截图矩形 = 中心 ± 宽高/2。
// 所以必须交 ROI 的中心；交 ROI.Min 的话整块图会偏出去半个条带（3440x1440 实测偏左 134px、
// 偏上 32px），读到的「目标线」变成鼠标图标、「移动线」变成固定粗边框，一辈子点不中。
func StripGrabArgs(lay Layout, screenW, screenH int, rect RectFunc) (x, y, w, h int) {
	cx := lay.ROI.Min.X + lay.ROI.Dx()/2
	cy := lay.ROI.Min.Y + lay.ROI.Dy()/2
	return rect(cx, cy, screenW, screenH, lay.ROI.Dx(), lay.ROI.Dy())
}

// CaptureAdapter accepts an existing, read-only screenshot implementation.
// Geometry must query current client coordinates and foreground status without
// cached focus results. Grab must return a local ROI image, without resampling.
type CaptureAdapter struct {
	Geometry func(context.Context) (image.Rectangle, bool, error)
	Grab     func(context.Context, image.Rectangle) (image.Image, error)
	Now      func() time.Time
}

func (a CaptureAdapter) Capture(ctx context.Context) (Frame, error) {
	if a.Geometry == nil || a.Grab == nil {
		return Frame{}, fmt.Errorf("gym: capture adapter is not connected")
	}
	now := a.Now
	if now == nil {
		now = time.Now
	}
	if err := ctx.Err(); err != nil {
		return Frame{}, err
	}
	r, focused, err := a.Geometry(ctx)
	if err != nil {
		return Frame{}, err
	}
	if !focused || r.Empty() {
		return Frame{}, fmt.Errorf("gym: game client unavailable or unfocused")
	}
	f := Frame{Client: r, Started: now(), Focused: true}
	f.Image, err = a.Grab(ctx, r)
	f.Finished = now()
	if err != nil {
		return Frame{}, err
	}
	if err := ctx.Err(); err != nil {
		return Frame{}, err
	}
	after, active, err := a.Geometry(ctx)
	if err != nil {
		return Frame{}, err
	}
	if !active || after != r {
		return Frame{}, fmt.Errorf("gym: client changed during capture")
	}
	if f.Image == nil || f.Image.Bounds().Empty() {
		return Frame{}, fmt.Errorf("gym: empty capture")
	}
	return f, nil
}
