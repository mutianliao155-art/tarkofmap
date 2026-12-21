package gym

import (
	"fmt"
	"image"
	"time"
)

// Cue is an output-only notification. A host may play a preloaded short sound
// and/or flash an overlay outside the capture ROI. It must not generate input.
// DispatchAt includes OutputLatency compensation; PerceivedAt is the desired
// audible/visible onset. Both outputs should use the same calibrated latency,
// or the host must compensate each output independently.
type Cue struct{ DispatchAt, PerceivedAt, Arrival time.Time }

// Engine is single-owner: serialize Arm, Pause and Step on one goroutine.
// No background timers survive invalid frames. Step should receive fresh frames
// at <=25ms intervals; actual OS capture/output latency requires measurement.
type Engine struct {
	cfg            Config
	p              predictor
	armed, fired   bool
	client, bounds image.Rectangle
	last           time.Time
}

func New(c Config) (*Engine, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &Engine{cfg: c}, nil
}

// Arm explicitly starts one QTE round. Do not call it on every frame or after
// transient detection failures: the fired latch must survive those failures.
func (e *Engine) Arm() {
	e.armed, e.fired = true, false
	e.clearTrajectory()
}

func (e *Engine) Pause() { e.armed = false; e.clearTrajectory() }

func (e *Engine) clearTrajectory() {
	e.p.samples = nil
	e.client, e.bounds, e.last = image.Rectangle{}, image.Rectangle{}, time.Time{}
}

// Step returns at most one cue per explicitly armed round. No cue is returned
// on capture errors, focus loss, stale frames, geometry changes or failed fits.
// Capture start is a conservative timestamp: processing/capture time is already
// accounted for by comparing the absolute deadline against now, not subtracted
// a second time. Reject missed deadlines instead of issuing delayed cues.
func (e *Engine) Step(f Frame, now time.Time) (*Cue, error) {
	if !e.armed || e.fired {
		return nil, nil
	}
	fail := func(msg string) (*Cue, error) { e.clearTrajectory(); return nil, fmt.Errorf("gym: %s", msg) }
	if !f.Focused {
		e.Pause()
		return nil, fmt.Errorf("gym: focus lost; rearm required")
	}
	if f.Image == nil || f.Client.Empty() {
		return fail("missing capture")
	}
	if f.Started.IsZero() || f.Finished.Before(f.Started) || now.Before(f.Finished) || now.Sub(f.Started) > e.cfg.MaxFrameAge {
		return fail("stale or invalid capture timestamps")
	}
	if !e.last.IsZero() && !f.Started.After(e.last) {
		return fail("out-of-order frame")
	}
	b := f.Image.Bounds()
	if !e.bounds.Empty() && (e.bounds != b || e.client != f.Client) {
		e.Pause()
		return nil, fmt.Errorf("gym: geometry changed; recalibrate and rearm")
	}
	e.bounds, e.client, e.last = b, f.Client, f.Started
	o, err := Detect(f.Image, e.cfg)
	if err != nil {
		if s := e.p.samples; len(s) > 0 && f.Started.Sub(s[len(s)-1].at) > e.cfg.MaxGap {
			e.p.samples = nil
		}
		return nil, err
	}
	arrival, ok := e.p.add(f.Started, o, scaled(e.cfg, b.Dx()))
	if !ok {
		return nil, nil
	}
	perceived := arrival.Add(-e.cfg.ReactionLead)
	due := perceived.Add(-e.cfg.OutputLatency)
	if now.Add(35 * time.Millisecond).Before(due) {
		return nil, nil
	}
	if now.Sub(due) > e.cfg.LateTolerance || !now.Before(arrival) {
		e.fired = true // Consume a missed round; never emit a late replacement.
		return nil, fmt.Errorf("gym: cue deadline missed")
	}
	e.fired = true
	return &Cue{DispatchAt: due, PerceivedAt: perceived, Arrival: arrival}, nil
}
