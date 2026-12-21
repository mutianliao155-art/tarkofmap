package gym

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// frameDump 是排障用的逐帧落盘：环境变量 TARKOV_GYM_DUMP=1 时，
// 把抓到的每个条带帧（269x64 左右）存成 PNG，并同步写一份全速 index.tsv
// （文件名、相对开始的毫秒、引擎那一刻的诊断行）；另外每 20 帧抓一张更大的
// 上下文图（条带周围 ±200/±110 像素），用来认「那些亮线到底是什么」。
type frameDump struct {
	dir       string
	index     *os.File
	start     time.Time
	written   int
	ctxMax    int
	ctxWrote  int
	dirErrMsg string
}

const (
	dumpMaxFrames     = 4000
	dumpMaxContext    = 150
	dumpContextEveryN = 25
)

func openFrameDump() *frameDump {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	dir := filepath.Join(filepath.Dir(exe), "gym-frames")
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	idx, err := os.OpenFile(filepath.Join(dir, "index.tsv"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil
	}
	return &frameDump{dir: dir, index: idx, start: time.Now(), ctxMax: dumpMaxContext}
}

func (d *frameDump) Close() {
	if d == nil || d.index == nil {
		return
	}
	_ = d.index.Close()
}

// Mark 往 index.tsv 写一行事件标记（CLICK 等），不带图片。
func (d *frameDump) Mark(text string) {
	if d == nil || d.index == nil {
		return
	}
	ms := float64(time.Since(d.start)) / float64(time.Millisecond)
	_, _ = fmt.Fprintf(d.index, "@\t%.1f\t%s\n", ms, strings.ReplaceAll(text, "\n", " "))
}

// Add 记一帧条带图（写满 dumpMaxFrames 后不再写图，但仍计数）。
func (d *frameDump) Add(img image.Image, diag string) {
	if d == nil || d.index == nil {
		return
	}
	ms := float64(time.Since(d.start)) / float64(time.Millisecond)
	if d.written < dumpMaxFrames && img != nil {
		name := fmt.Sprintf("f%04d.png", d.written)
		if f, err := os.Create(filepath.Join(d.dir, name)); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
			_, _ = fmt.Fprintf(d.index, "%s\t%.1f\t%s\n", name, ms, strings.ReplaceAll(diag, "\n", " "))
		}
	}
	d.written++
}

// AddContext 记一张较大的上下文图（只在还没写满 ctxMax 时调用）。
func (d *frameDump) AddContext(img image.Image, note string) {
	if d == nil || d.index == nil || img == nil || d.ctxWrote >= d.ctxMax {
		return
	}
	name := fmt.Sprintf("c%03d.png", d.ctxWrote)
	if f, err := os.Create(filepath.Join(d.dir, name)); err == nil {
		_ = png.Encode(f, img)
		_ = f.Close()
		d.ctxWrote++
		ms := float64(time.Since(d.start)) / float64(time.Millisecond)
		_, _ = fmt.Fprintf(d.index, "%s\t%.1f\tcontext %s\n", name, ms, strings.ReplaceAll(note, "\n", " "))
	}
}

// WantsContext 是否要在这一帧顺带抓一张上下文图。
func (d *frameDump) WantsContext() bool {
	return d != nil && d.index != nil && d.ctxWrote < d.ctxMax && d.written%dumpContextEveryN == 0
}
