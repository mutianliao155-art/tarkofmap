package gym

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"
)

type testRun struct {
	first, last int
	v           uint8
}

func stripCanvas(w, h int, runs []testRun) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{12, 12, 12, 255})
		}
	}
	for _, r := range runs {
		for y := 0; y < h; y++ {
			for x := r.first; x <= r.last; x++ {
				img.SetRGBA(x, y, color.RGBA{r.v, r.v, r.v, 255})
			}
		}
	}
	return img
}

// makeStrip 生成和实拍帧同形状的条带：固定内边框右边（21 列）在 targetCentre，
// 外环右边（5 列）在 targetCentre + gap。
func makeStrip(targetCentre float64, gap float64) *image.RGBA {
	tc := int(math.Round(targetCentre))
	mc := int(math.Round(targetCentre + gap))
	return stripCanvas(269, 64, []testRun{
		{tc - 10, tc + 10, 200},
		{mc - 2, mc + 2, 190},
	})
}

func TestLayoutMatchesCalibratedFrames(t *testing.T) {
	cfg := DefaultConfig()
	lay := LayoutFor(image.Rect(0, 0, 3440, 1440), cfg)
	wantROI := image.Rect(1773, 1044, 2042, 1108)
	if lay.ROI != wantROI {
		t.Fatalf("3440x1440 ROI = %v, want %v", lay.ROI, wantROI)
	}
	if lay.Click != image.Pt(1907, 1076) {
		t.Fatalf("3440x1440 click = %v, want (1907,1076)", lay.Click)
	}
	// 1440p 实拍帧上量到的两条线都要落在条带里。
	for _, absX := range []int{1859, 1881, 1914, 1918} {
		if absX < lay.ROI.Min.X || absX >= lay.ROI.Max.X {
			t.Fatalf("实拍亮线 x=%d 不在条带 %v 内", absX, lay.ROI)
		}
	}

	lay = LayoutFor(image.Rect(0, 0, 1920, 1080), cfg)
	if want := image.Rect(1000, 783, 1202, 831); lay.ROI != want {
		t.Fatalf("1920x1080 ROI = %v, want %v", lay.ROI, want)
	}
	if lay.Click != image.Pt(1101, 807) {
		t.Fatalf("1920x1080 click = %v, want (1101,807)", lay.Click)
	}
}

func TestDetectLinesSynthetic(t *testing.T) {
	// 和 3440x1440 实拍帧同一组亮线位置与宽度。
	img := stripCanvas(269, 64, []testRun{{86, 108, 200}, {141, 145, 190}})
	r, err := DetectLines(img, DefaultConfig(), 1440)
	if err != nil {
		t.Fatalf("DetectLines: %v", err)
	}
	if math.Abs(r.Target-97.0) > 1e-6 || math.Abs(r.Moving-143.0) > 1e-6 {
		t.Fatalf("centres = %.3f / %.3f, want 97 / 143", r.Target, r.Moving)
	}
	if math.Abs(r.Gap-46.0) > 1e-6 {
		t.Fatalf("gap = %.3f, want 46", r.Gap)
	}
	if math.Abs(r.TargetW-23) > 1e-6 || math.Abs(r.MovingW-5) > 1e-6 || math.Abs(r.Touch-14) > 1e-6 {
		t.Fatalf("widths = %.1f / %.1f touch = %.1f, want 23 / 5 / 14", r.TargetW, r.MovingW, r.Touch)
	}
	if r.Merged {
		t.Fatalf("two runs must not be Merged")
	}
}

func TestDetectLinesDropsNarrowNoiseAndUsesOuterRuns(t *testing.T) {
	// 1080p 条带：一段 1 列噪点应被丢弃；最左与最右之外的中间亮段不参与。
	img := stripCanvas(202, 48, []testRun{{50, 50, 250}, {25, 42, 200}, {70, 72, 180}, {120, 124, 190}})
	r, err := DetectLines(img, DefaultConfig(), 1080)
	if err != nil {
		t.Fatalf("DetectLines: %v", err)
	}
	if math.Abs(r.Target-33.5) > 1e-6 || math.Abs(r.Moving-122.0) > 1e-6 {
		t.Fatalf("centres = %.3f / %.3f, want 33.5 / 122", r.Target, r.Moving)
	}
	if math.Abs(r.Gap-88.5) > 1e-6 {
		t.Fatalf("gap = %.3f, want 88.5", r.Gap)
	}
	if math.Abs(r.Touch-11.5) > 1e-6 {
		t.Fatalf("touch = %.3f, want 11.5", r.Touch)
	}
}

func TestDetectLinesMergedSingleRun(t *testing.T) {
	img := stripCanvas(269, 64, []testRun{{40, 62, 200}})
	r, err := DetectLines(img, DefaultConfig(), 1440)
	if err != nil {
		t.Fatalf("single run must be readable as merged: %v", err)
	}
	if !r.Merged || r.Gap != 0 || r.Touch != 0 || r.Target != r.Moving {
		t.Fatalf("unexpected merged reading: %+v", r)
	}
}

func TestDetectLinesRejectsUnusableFrames(t *testing.T) {
	cfg := DefaultConfig()
	if _, err := DetectLines(nil, cfg, 1440); err == nil {
		t.Fatalf("nil image must error")
	}
	dark := stripCanvas(269, 64, nil)
	if _, err := DetectLines(dark, cfg, 1440); err == nil {
		t.Fatalf("empty strip must error")
	}
	// 亮线被左边缘截断。
	clipped := stripCanvas(269, 64, []testRun{{0, 10, 200}, {100, 104, 190}})
	if _, err := DetectLines(clipped, cfg, 1440); err == nil {
		t.Fatalf("edge-clipped line must error")
	}
	// 大片亮背景（宽 > 6% 高度）。
	wide := stripCanvas(269, 64, []testRun{{20, 140, 200}})
	if _, err := DetectLines(wide, cfg, 1440); err == nil {
		t.Fatalf("oversized bright area must error")
	}
	// 单列噪点在 1080p 下不足 MinWidth=2。
	noise := stripCanvas(202, 48, []testRun{{60, 60, 250}})
	if _, err := DetectLines(noise, cfg, 1080); err == nil {
		t.Fatalf("single-column noise must be dropped")
	}
}

func TestPredictorLinearForecast(t *testing.T) {
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	p := &predictor{}
	var fc forecast
	var ok bool
	for k := 0; k < 6; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 80 - 250*at.Sub(t0).Seconds()
		r := Reading{Target: 100, Moving: 100 + gap, Gap: gap, Touch: 10}
		fc, ok = p.add(at, r, cfg, 1)
		if k < 2 && ok {
			t.Fatalf("sample %d: forecast with %d samples", k, k+1)
		}
	}
	if !ok {
		t.Fatalf("expected a forecast after 6 clean samples")
	}
	want := t0.Add(320 * time.Millisecond)
	if d := fc.contact.Sub(want); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("contact = %v, want %v (diff %v)", fc.contact, want, d)
	}
	if math.Abs(fc.speed-250) > 1e-6 {
		t.Fatalf("speed = %v, want 250 px/s", fc.speed)
	}
}

func TestPredictorRejectsBadMotion(t *testing.T) {
	cfg := DefaultConfig()
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)

	// 1) 内边框跑位（画面抖动/不是同一个 UI）。
	p := &predictor{}
	for k := 0; k < 15; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 80 - 250*at.Sub(t0).Seconds()
		r := Reading{Target: 100 + float64(k)*2, Moving: 100 + float64(k)*2 + gap, Gap: gap, Touch: 10}
		if _, ok := p.add(at, r, cfg, 1); ok {
			t.Fatalf("target drift must not produce a forecast (k=%d)", k)
		}
	}

	// 2) gap 在变大（回弹 / 新一轮展开）。
	p = &predictor{}
	for k := 0; k < 10; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 40 + float64(k)*4
		r := Reading{Target: 100, Moving: 100 + gap, Gap: gap, Touch: 10}
		if _, ok := p.add(at, r, cfg, 1); ok {
			t.Fatalf("expanding gap must not produce a forecast (k=%d)", k)
		}
	}

	// 3) 非线性（跳变）轨迹。
	p = &predictor{}
	fgaps := []float64{80, 75, 55, 40, 39}
	for k, gap := range fgaps {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		r := Reading{Target: 100, Moving: 100 + gap, Gap: gap, Touch: 10}
		if _, ok := p.add(at, r, cfg, 1); ok {
			t.Fatalf("non-linear gap must not produce a forecast (k=%d)", k)
		}
	}

	// 4) 单条亮线（并合）清空轨迹。
	p = &predictor{}
	for k := 0; k < 3; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 60 - 250*at.Sub(t0).Seconds()
		p.add(at, Reading{Target: 100, Moving: 100 + gap, Gap: gap, Touch: 10}, cfg, 1)
	}
	if _, ok := p.add(t0.Add(60*time.Millisecond), Reading{Target: 100, Moving: 100, Merged: true}, cfg, 1); ok {
		t.Fatalf("merged reading must not forecast")
	}
	if len(p.samples) != 0 {
		t.Fatalf("merged reading must clear trajectory, got %d samples", len(p.samples))
	}
}

// 末段加速：固定长窗口的残差会超标，必须从最老样本开始丢、用短窗口跟住瞬时速度。
// 数据：gap(t) = 80 − 100t − 3000t²（px），t = 0,20,…,100ms。
func TestPredictorAdaptsToAcceleratingRing(t *testing.T) {
	cfg := DefaultConfig()
	p := &predictor{}
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	gaps := []float64{80, 76.8, 71.2, 63.2, 52.8, 40}
	var fc forecast
	var ok bool
	for k, gap := range gaps {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		r := Reading{Target: 100, Moving: 100 + gap, Gap: gap, Touch: 10}
		fc, ok = p.add(at, r, cfg, 1)
	}
	if !ok {
		t.Fatalf("accelerating ring must still forecast after dropping stale samples")
	}
	if d := fc.speed - 580; d < -1 || d > 1 {
		t.Fatalf("speed = %.1f px/s, want ~580 (fresh 3-sample window)", fc.speed)
	}
	remSec := 40.0 / 580.0
	wantContact := t0.Add(100*time.Millisecond + time.Duration(remSec*float64(time.Second)))
	if d := fc.contact.Sub(wantContact); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("contact = %v, want ~%v", fc.contact, wantContact)
	}
}

func TestEngineEmitsPlanNearContact(t *testing.T) {
	cfg := DefaultConfig() // ClickLead 15ms, CommitWindow 60ms
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client := image.Rect(0, 0, 3440, 1440)
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	var plan *ClickPlan
	var planAt time.Time
	for k := 0; k <= 14; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 80 - 250*at.Sub(t0).Seconds()
		f := Frame{
			Image:    makeStrip(97, gap),
			Client:   client,
			Started:  at.Add(-time.Millisecond),
			Finished: at,
			Focused:  true,
		}
		p, err := e.Step(f, at)
		if err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
		if p != nil {
			plan, planAt = p, at
			break
		}
	}
	if plan == nil {
		t.Fatalf("engine never emitted a plan")
	}
	// 中心重合（gap=0）在 0.32s；外环边沿碰到内边外沿（gap=Touch=13）在 0.32-13/250=0.268s；
	// 拍板条件是「距边沿相碰 ≤ CommitWindow(60ms)」→ 最早 0.208s，落在 20ms 采样格上是 220ms。
	// （旧条件「距 gap=0 ≤ 60ms」要等到 260ms，真机上那时两条线早已并成一段、轨迹被清空，永远点不出来。）
	if planAt.Sub(t0) != 220*time.Millisecond {
		t.Fatalf("plan emitted at %v, want 220ms", planAt.Sub(t0))
	}
	wantContact := t0.Add(320 * time.Millisecond)
	if d := plan.Contact.Sub(wantContact); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("Contact = %v, want %v", plan.Contact, wantContact)
	}
	wantDue := wantContact.Add(-cfg.ClickLead)
	if d := plan.Due.Sub(wantDue); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("Due = %v, want %v", plan.Due, wantDue)
	}
	// 同一个计划只能发放一次：未 Reset 前再喂帧不再出手。
	next := Frame{Image: makeStrip(97, 14), Client: client, Started: planAt, Finished: planAt.Add(time.Millisecond), Focused: true}
	if p, err := e.Step(next, planAt.Add(time.Millisecond)); p != nil || err != nil {
		t.Fatalf("after firing expected (nil,nil), got (%v,%v)", p, err)
	}
	// Reset 之后回到采样状态（不会立刻点）。
	e.Reset()
	if p, err := e.Step(next, planAt.Add(2*time.Millisecond)); p != nil || err != nil {
		t.Fatalf("after Reset expected (nil,nil), got (%v,%v)", p, err)
	}
}

// 高速末拍：读数抖一下（gap 回弹）会让 predictor 重建轨迹，等不到 3 个样本两条线就并合。
// 只要旧拟合还新鲜、还没到碰线、当前帧没有 Merged，必须沿用旧预测出手。
func TestEngineFallsBackToLastForecastNearTouch(t *testing.T) {
	cfg := DefaultConfig()
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client := image.Rect(0, 0, 3440, 1440)
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	contact := t0.Add(320 * time.Millisecond)
	// 0..200ms 正常线性收敛：此刻 remTouch=68ms > CommitWindow(60ms)，不拍板。
	for k := 0; k <= 10; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 80 - 250*at.Sub(t0).Seconds()
		f := Frame{Image: makeStrip(97, gap), Client: client, Started: at.Add(-time.Millisecond), Finished: at, Focused: true}
		p, err := e.Step(f, at)
		if err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
		if p != nil {
			t.Fatalf("k=%d: fired before commit window: %+v", k, p)
		}
	}
	// 220ms：gap 从 30 回弹到 34（> 30+2px@1080p×1.333）→ predictor reset、新样本只有 1 个。
	// 旧预测 20ms 前才拟合，此刻 remTouch=48ms ≤ 60ms → 必须沿用旧预测出手。
	at := t0.Add(220 * time.Millisecond)
	f := Frame{Image: makeStrip(97, 34), Client: client, Started: at.Add(-time.Millisecond), Finished: at, Focused: true}
	plan, err := e.Step(f, at)
	if err != nil {
		t.Fatalf("bounce frame: %v", err)
	}
	if plan == nil {
		t.Fatalf("stale forecast not used: fast late beats would never fire (21:17 run beats 12/13)")
	}
	if d := plan.Contact.Sub(contact); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("Contact=%v, want %v", plan.Contact, contact)
	}
	wantDue := contact.Add(-cfg.ClickLead)
	if d := plan.Due.Sub(wantDue); d < -time.Millisecond || d > time.Millisecond {
		t.Fatalf("Due=%v, want %v", plan.Due, wantDue)
	}
	next := Frame{Image: makeStrip(97, 14), Client: client, Started: at, Finished: at.Add(time.Millisecond), Focused: true}
	if p, err := e.Step(next, at.Add(time.Millisecond)); p != nil || err != nil {
		t.Fatalf("after stale plan expected (nil,nil), got (%v,%v)", p, err)
	}
}

// 并合（两条线已碰）之后旧预测不能再用：必须等下一拍重新拟合。
func TestEngineStaleForecastNotUsedAfterMerge(t *testing.T) {
	cfg := DefaultConfig()
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client := image.Rect(0, 0, 3440, 1440)
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	for k := 0; k <= 10; k++ {
		at := t0.Add(time.Duration(k) * 20 * time.Millisecond)
		gap := 80 - 250*at.Sub(t0).Seconds()
		f := Frame{Image: makeStrip(97, gap), Client: client, Started: at.Add(-time.Millisecond), Finished: at, Focused: true}
		if _, err := e.Step(f, at); err != nil {
			t.Fatalf("k=%d: %v", k, err)
		}
	}
	at := t0.Add(220 * time.Millisecond)
	f := Frame{Image: stripCanvas(269, 64, []testRun{{40, 62, 220}}), Client: client, Started: at.Add(-time.Millisecond), Finished: at, Focused: true}
	if p, err := e.Step(f, at); p != nil || err != nil {
		t.Fatalf("merged frame must not fire with stale forecast: plan=%v err=%v", p, err)
	}
}

func TestEngineDoesNotFireOnMergedOrNoise(t *testing.T) {
	cfg := DefaultConfig()
	client := image.Rect(0, 0, 3440, 1440)
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	e, _ := New(cfg)
	for k := 0; k < 60; k++ {
		at := t0.Add(time.Duration(k) * 16 * time.Millisecond)
		img := stripCanvas(269, 64, []testRun{{40, 62, 220}}) // 一条宽亮线 = 并合/单边
		f := Frame{Image: img, Client: client, Started: at, Finished: at, Focused: true}
		if p, err := e.Step(f, at); p != nil || err != nil {
			t.Fatalf("merged frame must not fire: plan=%v err=%v", p, err)
		}
	}
}

func TestEngineFrameValidation(t *testing.T) {
	cfg := DefaultConfig()
	client := image.Rect(0, 0, 3440, 1440)
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	good := Frame{Image: makeStrip(97, 60), Client: client, Started: t0.Add(-time.Millisecond), Finished: t0, Focused: true}

	e, _ := New(cfg)
	if _, err := e.Step(good, t0.Add(200*time.Millisecond)); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale frame err = %v", err)
	}
	e, _ = New(cfg)
	bad := good
	bad.Focused = false
	if _, err := e.Step(bad, t0); !errors.Is(err, ErrFocusLost) {
		t.Fatalf("unfocused err = %v, want ErrFocusLost", err)
	}
	e, _ = New(cfg)
	bad = good
	bad.Client = image.Rectangle{}
	if _, err := e.Step(bad, t0); err == nil {
		t.Fatalf("empty client must error")
	}
	e, _ = New(cfg)
	bad = good
	bad.Started = t0.Add(time.Millisecond)
	if _, err := e.Step(bad, t0.Add(time.Millisecond)); err == nil {
		t.Fatalf("out-of-order frame must error")
	}
	e, _ = New(cfg)
	if _, err := e.Step(good, t0); err != nil {
		t.Fatalf("good frame: %v", err)
	}
	moved := good
	moved.Client = image.Rect(100, 0, 3540, 1440)
	if _, err := e.Step(moved, t0.Add(10*time.Millisecond)); !errors.Is(err, ErrGeometryChanged) {
		t.Fatalf("geometry change err = %v, want ErrGeometryChanged", err)
	}
}

func TestParseArgsAndConfigValidation(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if d, err := ParseArgs(nil); err != nil || d != DefaultClickLead {
		t.Fatalf("ParseArgs(nil) = %v, %v", d, err)
	}
	for _, s := range []string{"0ms", "20ms", "55ms", "500ms"} {
		d, err := ParseArgs([]string{s})
		if err != nil || d != mustDuration(t, s) {
			t.Fatalf("ParseArgs(%q) = %v, %v", s, d, err)
		}
	}
	for _, bad := range [][]string{{"-1ms"}, {"abc"}, {"600ms"}, {"1ms", "2ms"}} {
		if _, err := ParseArgs(bad); err == nil {
			t.Fatalf("ParseArgs(%v) must error", bad)
		}
	}
	if _, err := New(Config{}); err == nil {
		t.Fatalf("zero config must be rejected")
	}
	c := DefaultConfig()
	c.ClickLead = 600 * time.Millisecond
	if err := c.Validate(); err == nil {
		t.Fatalf("ClickLead 600ms must be rejected")
	}
	c = DefaultConfig()
	c.Samples = 2
	if err := c.Validate(); err == nil {
		t.Fatalf("Samples 2 must be rejected")
	}
	c = DefaultConfig()
	c.MaxWidth = 0
	if err := c.Validate(); err == nil {
		t.Fatalf("MaxWidth 0 must be rejected")
	}
}

func mustDuration(t *testing.T, s string) time.Duration {
	t.Helper()
	d, err := time.ParseDuration(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func TestCaptureAdapterBasics(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
	client := image.Rect(10, 20, 650, 500)
	clk := &fakeClock{t: t0}
	grabs := 0
	ad := CaptureAdapter{
		Now: clk.now,
		Geometry: func(context.Context) (image.Rectangle, bool, error) {
			return client, true, nil
		},
		Grab: func(context.Context, image.Rectangle) (image.Image, error) {
			grabs++
			clk.t = clk.t.Add(3 * time.Millisecond)
			return image.NewRGBA(image.Rect(0, 0, 8, 4)), nil
		},
	}
	f, err := ad.Capture(context.Background())
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if f.Client != client || !f.Focused || grabs != 1 {
		t.Fatalf("unexpected frame: %+v grabs=%d", f, grabs)
	}
	if !f.Started.Equal(t0) || !f.Finished.Equal(t0.Add(3*time.Millisecond)) {
		t.Fatalf("timestamps started=%v finished=%v", f.Started, f.Finished)
	}

	ad.Geometry = func(context.Context) (image.Rectangle, bool, error) {
		return client, false, nil
	}
	if _, err := ad.Capture(context.Background()); err == nil || !strings.Contains(err.Error(), "unavailable or unfocused") {
		t.Fatalf("unfocused err = %v", err)
	}

	first := true
	ad.Geometry = func(context.Context) (image.Rectangle, bool, error) {
		if first {
			first = false
			return client, true, nil
		}
		return image.Rect(0, 0, 10, 10), true, nil
	}
	if _, err := ad.Capture(context.Background()); err == nil || !strings.Contains(err.Error(), "client changed during capture") {
		t.Fatalf("geometry change err = %v", err)
	}
}
