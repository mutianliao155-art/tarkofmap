package gym

import (
	"image"
	"image/png"
	"math"
	"os"
	"testing"
)

// TestRealGymFrame 用实拍的 3440x1440 健身房 QTE 帧复核条带读数。
// 需要显式设置 TARKOV_GYM_SHOT 指向全屏 PNG（未设置就跳过）。
//
// 实拍帧：2026-12-21[21-24]…(0).png（3440x1440，外环已收拢贴近内边框，尚未碰线）。
// 读数基线：固定内边框右边 abs x 1859..1881（中心 1869.71），外环右边 1914..1918（中心 1915.70），
// Gap 46.0，Touch 14.0。
func TestRealGymFrame(t *testing.T) {
	path := os.Getenv("TARKOV_GYM_SHOT")
	if path == "" {
		t.Skip("TARKOV_GYM_SHOT 未设置")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	client := image.Rect(0, 0, 3440, 1440)
	if img.Bounds() != image.Rect(0, 0, 3440, 1440) {
		t.Fatalf("画面尺寸 %v，期望 3440x1440 全屏帧", img.Bounds())
	}
	cfg := DefaultConfig()
	lay := LayoutFor(client, cfg)
	if want := image.Rect(1773, 1044, 2042, 1108); lay.ROI != want {
		t.Fatalf("ROI = %v, want %v", lay.ROI, want)
	}
	sub, ok := img.(interface {
		SubImage(r image.Rectangle) image.Image
	})
	if !ok {
		t.Fatalf("PNG 解码结果 %T 不支持 SubImage", img)
	}
	r, err := DetectLines(sub.SubImage(lay.ROI), cfg, client.Dy())
	if err != nil {
		t.Fatalf("DetectLines: %v", err)
	}
	if r.Merged {
		t.Fatalf("实拍帧两条边尚未并合，不该读成单线")
	}
	if math.Abs(r.Target-96.71) > 0.6 {
		t.Fatalf("Target = %.2f（相对条带），期望约 96.71（abs 1869.71）", r.Target)
	}
	if math.Abs(r.Moving-142.70) > 0.6 {
		t.Fatalf("Moving = %.2f（相对条带），期望约 142.70（abs 1915.70）", r.Moving)
	}
	if math.Abs(r.Gap-46.0) > 1.2 {
		t.Fatalf("Gap = %.2f，期望约 46.0", r.Gap)
	}
	if math.Abs(r.TargetW-23) > 1 || math.Abs(r.MovingW-5) > 1 || math.Abs(r.Touch-14) > 1 {
		t.Fatalf("宽度 = %.1f / %.1f，Touch = %.1f，期望约 23 / 5 / 14", r.TargetW, r.MovingW, r.Touch)
	}
}
