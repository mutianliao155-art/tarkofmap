package gym

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestContextProbe 是可选的现场复算：读排障落盘的上下文图（c*.png，529x254，左上角 =
// ROI.Min - (200,110)），裁出真正的扫描条带后跑 DetectLines + Engine，看会不会拍板。
// 只在 TARKOV_CTX_DIR 指向 gym-frames 目录时运行。
func TestContextProbe(t *testing.T) {
	dir := os.Getenv("TARKOV_CTX_DIR")
	if dir == "" {
		t.Skip("TARKOV_CTX_DIR not set")
	}
	names, _ := filepath.Glob(filepath.Join(dir, "c*.png"))
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("no context frames")
	}
	ms := map[string]float64{}
	if raw, err := os.ReadFile(filepath.Join(dir, "index.tsv")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			p := strings.Split(line, "\t")
			if len(p) >= 2 {
				if v, e := strconv.ParseFloat(p[1], 64); e == nil {
					ms[p[0]] = v
				}
			}
		}
	}
	cfg := DefaultConfig()
	client := image.Rect(0, 0, 3440, 1440)
	lay := LayoutFor(client, cfg)
	// 上下文图左上角 = ROI.Min - (200,110)，所以 ROI 在这张图里的位置固定是 (200,110)。
	off := image.Pt(200, 110)
	eng, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Unix(0, 0)
	last := time.Time{}
	for _, n := range names {
		f, err := os.Open(n)
		if err != nil {
			continue
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			continue
		}
		crop := image.NewRGBA(image.Rect(0, 0, lay.ROI.Dx(), lay.ROI.Dy()))
		for y := 0; y < lay.ROI.Dy(); y++ {
			for x := 0; x < lay.ROI.Dx(); x++ {
				crop.Set(x, y, img.At(off.X+x, off.Y+y))
			}
		}
		file := filepath.Base(n)
		ts := base.Add(time.Duration(ms[file] * float64(time.Millisecond)))
		if last.IsZero() || ts.Sub(last) > cfg.MaxGap {
			eng.Reset()
		}
		last = ts
		// 用 155ms 间隔的稀疏样本：只验读数几何，预测允许因为采样过稀而不成立。
		eng.cfg.MaxGap = time.Second
		fr := Frame{Image: crop, Client: client, Started: ts, Finished: ts, Focused: true}
		plan, serr := eng.Step(fr, ts.Add(20*time.Millisecond))
		rd, derr := DetectLines(crop, cfg, 1440)
		t.Logf("%s t=%.0fs read=%+v err=%v | step plan=%v serr=%v", file, ms[file]/1000, rd, derr, plan != nil, serr)
	}
}
