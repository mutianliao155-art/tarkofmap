package gym

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

// Synthetic pointy hexagons are generated locally; no screenshots or network.
func hexFrame(size int, target, moving float64, tint color.RGBA) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, size, size))
	center := float64(size/2)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := math.Abs(float64(x)-center), math.Abs(float64(y)-center)
			r := math.Max(dx, (dx+math.Sqrt(3)*dy)/2)
			v := uint8(18+(x*13+y*7)%5)
			c := color.RGBA{v, v, v, 255}
			if math.Abs(r-target) <= .55 || math.Abs(r-moving) <= .55 { c = tint }
			im.SetRGBA(x,y,c)
		}
	}
	return im
}

func TestSyntheticResolutionAndPostFX(t *testing.T) {
	for _, size := range []int{241, 481, 961} {
		for _, tint := range []color.RGBA{{230,230,230,255}, {90,140,190,255}, {105,85,65,255}} {
			inner, outer := float64(size)*.12, float64(size)*.30
			o, err := Detect(hexFrame(size,inner,outer,tint), DefaultConfig())
			if err != nil || math.Abs(o.Target-inner)>2 || math.Abs(o.Moving-outer)>2 {
				t.Fatalf("size=%d tint=%v observation=%+v err=%v",size,tint,o,err)
			}
		}
	}
}

func TestBlackAndOcclusionRejected(t *testing.T) {
	if _, err := Detect(image.NewRGBA(image.Rect(0,0,241,241)), DefaultConfig()); err == nil { t.Fatal("black frame accepted") }
	im := hexFrame(241,30,80,color.RGBA{220,220,220,255})
	for y:=119; y<=121; y++ { for x:=0; x<120; x++ { im.SetRGBA(x,y,color.RGBA{20,20,20,255}) } }
	if _, err := Detect(im,DefaultConfig()); err == nil { t.Fatal("occluded outlines accepted") }
}

func TestThreeRowFallback(t *testing.T) {
	im := hexFrame(241,30,80,color.RGBA{220,220,220,255})
	for x:=0; x<241; x++ { im.SetRGBA(x,120,color.RGBA{20,20,20,255}) }
	o, err := Detect(im,DefaultConfig())
	if err != nil || !o.Fallback { t.Fatalf("fallback=%+v err=%v",o,err) }
}

func TestLeadLatencyAndOncePerRound(t *testing.T) {
	for _, lead := range []time.Duration{150*time.Millisecond, 250*time.Millisecond, 0} {
		c:=DefaultConfig(); c.ReactionLead=lead; c.OutputLatency=20*time.Millisecond
		e,err:=New(c); if err!=nil { t.Fatal(err) }; e.Arm()
		base:=time.Unix(100,0)
		count:=0
		for ms:=0; ms<=700; ms+=10 {
			at:=base.Add(time.Duration(ms)*time.Millisecond)
			f:=Frame{Image:hexFrame(241,30,100-float64(ms)/10,color.RGBA{220,220,220,255}),Client:image.Rect(10,20,251,261),Started:at,Finished:at.Add(2*time.Millisecond),Focused:true}
			cue,_:=e.Step(f,at.Add(2*time.Millisecond))
			if cue!=nil {
				count++
				want:=base.Add(700*time.Millisecond-lead-c.OutputLatency)
				if d:=cue.DispatchAt.Sub(want); d < -time.Millisecond || d>time.Millisecond { t.Fatalf("deadline error %v",d) }
				if cue.Arrival.Sub(cue.PerceivedAt)!=lead { t.Fatal("incorrect lead") }
			}
		}
		// At zero reaction lead, the outlines merge before a reliable cue can
		// be produced. Conservative suppression is intentional.
		if lead>0 && count!=1 { t.Fatalf("lead=%v cues=%d",lead,count) }
		if count>1 { t.Fatal("duplicate cue") }
	}
}

func TestPredictorRejectsInvalidMotion(t *testing.T) {
	c:=DefaultConfig(); base:=time.Unix(100,0)
	for _, trajectory := range [][]float64{{100,100,100,100,100}, {80,82,84,86,88}, {100,98,96,75,50}} {
		p:=predictor{}
		for i,r:=range trajectory {
			if _,ok:=p.add(base.Add(time.Duration(i)*20*time.Millisecond),Observation{Target:30,Moving:r},c); ok { t.Fatalf("accepted invalid trajectory %v",trajectory) }
		}
	}
	p:=predictor{}
	for i:=0;i<3;i++ { p.add(base.Add(time.Duration(i)*20*time.Millisecond),Observation{Target:30,Moving:100-float64(i)*2},c) }
	if _,ok:=p.add(base.Add(time.Second),Observation{Target:30,Moving:60},c); ok { t.Fatal("gap accepted") }
}

func TestFocusGeometryAndFreshness(t *testing.T) {
	base:=time.Unix(100,0)
	frame:=func(at time.Time) Frame { return Frame{Image:hexFrame(241,30,80,color.RGBA{220,220,220,255}),Client:image.Rect(0,0,241,241),Started:at,Finished:at,Focused:true} }
	for _, mode:=range []string{"focus","geometry","stale","order"} {
		e,_:=New(DefaultConfig()); e.Arm()
		f:=frame(base); e.Step(f,base)
		f=frame(base.Add(20*time.Millisecond)); now:=f.Finished
		switch mode { case "focus": f.Focused=false; case "geometry": f.Client=f.Client.Add(image.Pt(1,0)); case "stale": now=now.Add(time.Second); case "order": f=frame(base) }
		cue,err:=e.Step(f,now)
		if cue!=nil || err==nil { t.Fatalf("%s was accepted",mode) }
		if (mode=="focus" || mode=="geometry") && e.armed { t.Fatalf("%s failed to disarm",mode) }
	}
}

func TestCaptureFailureAndGeometryChange(t *testing.T) {
	boom:=errors.New("capture failed")
	r:=image.Rect(0,0,241,241)
	a:=CaptureAdapter{Geometry:func(context.Context)(image.Rectangle,bool,error){return r,true,nil},Grab:func(context.Context,image.Rectangle)(image.Image,error){return nil,boom}}
	if _,err:=a.Capture(context.Background()); !errors.Is(err,boom) { t.Fatalf("lost capture error: %v",err) }
	a.Grab=func(context.Context,image.Rectangle)(image.Image,error){r=r.Add(image.Pt(1,0)); return hexFrame(241,30,80,color.RGBA{220,220,220,255}),nil}
	if _,err:=a.Capture(context.Background()); err==nil { t.Fatal("moving window accepted") }
}

func TestInvalidConfig(t *testing.T) {
	c:=DefaultConfig(); c.CenterX=math.NaN()
	if _,err:=New(c); err==nil { t.Fatal("NaN accepted") }
	c=DefaultConfig(); c.ReactionLead=-time.Millisecond
	if _,err:=New(c); err==nil { t.Fatal("negative reaction time accepted") }
}
