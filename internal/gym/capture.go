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
