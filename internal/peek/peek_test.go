//go:build windows

package peek

// peek_test.go —— 两条判据（从根目录 peek_test.go 整段迁入，去掉对 exeFolder 的依赖）：
//  1. CaptureRect —— 光标贴四角时裁剪矩形必须被夹回屏幕内，且**光标始终落在裁剪区里**
//     （夹取算错 = 取价认到鼠标旁边另一格的东西，肉眼看着像「认错了物品」）；
//  2. 中心优先 —— 光标旁认残一半的 A 必须压过远处完美短名的 B；超过 0.36 的候选一律不算。
//
// 与迁移前的唯一差别：物品索引不再靠 useTempExeFolder + 根目录 items.json，
// 而是用 SetItemLoader 注入一份合成索引 —— 于是这条用例不碰磁盘、不碰 exeFolder，
// 也证明了「peek 对物品库只有注入依赖」这条分层约束真的成立。

import (
	"math"
	"testing"

	"tarkovmap/internal/catalog"
	"tarkovmap/internal/ocr"
)

// TestPeekCaptureRect 验夹取：四角 + 中央 + 「屏幕比窗口还小」+ 光标贴边。
func TestPeekCaptureRect(t *testing.T) {
	const (
		sw, sh = 1920, 1080
		w, h   = 520, 360
	)
	cases := []struct {
		name         string
		cx, cy       int
		x, y, rw, rh int
	}{
		{"中央", 960, 540, 700, 360, 520, 360},
		{"左上角", 0, 0, 0, 0, 520, 360},
		{"右上角", sw, 0, 1400, 0, 520, 360},
		{"左下角", 0, sh, 0, 720, 520, 360},
		{"右下角", sw, sh, 1400, 720, 520, 360},
		// 半个窗口越界：只推回不缩小，宽高还是 520×360。
		{"贴左上边", 100, 100, 0, 0, 520, 360},
		{"贴右下边", sw - 100, sh - 100, 1400, 720, 520, 360},
	}
	for _, c := range cases {
		x, y, rw, rh := CaptureRect(c.cx, c.cy, sw, sh, w, h)
		if x != c.x || y != c.y || rw != c.rw || rh != c.rh {
			t.Fatalf("%s：CaptureRect(%d,%d,%d,%d,%d,%d) = (%d,%d,%d,%d)，want (%d,%d,%d,%d)",
				c.name, c.cx, c.cy, sw, sh, w, h, x, y, rw, rh, c.x, c.y, c.rw, c.rh)
		}
	}

	// 屏幕比窗口还小（小窗化 / 远程桌面小分辨率）：退化成整屏，不许出现负尺寸。
	if x, y, rw, rh := CaptureRect(200, 150, 400, 300, w, h); x != 0 || y != 0 || rw != 400 || rh != 300 {
		t.Fatalf("屏幕比窗口小时应退化成整屏，实际 (%d,%d,%d,%d)", x, y, rw, rh)
	}
	// w/h 传 0 时用默认 520×360（调用方漏填不该得到空矩形）。
	if _, _, rw, rh := CaptureRect(960, 540, sw, sh, 0, 0); rw != CaptureW || rh != CaptureH {
		t.Fatalf("w/h=0 时应退回默认尺寸 %d×%d，实际 %d×%d", CaptureW, CaptureH, rw, rh)
	}

	// 不变式（比逐点期望值更狠）：光标必须永远落在裁剪矩形里。
	// 一旦漏了某个方向的夹取，取价就会整体偏半格 —— 而肉眼看起来像「认错了物品」。
	for cy := 0; cy <= sh; cy += 37 {
		for cx := 0; cx <= sw; cx += 41 {
			x, y, rw, rh := CaptureRect(cx, cy, sw, sh, w, h)
			if cx < x || cx > x+rw || cy < y || cy > y+rh {
				t.Fatalf("光标 (%d,%d) 落在裁剪区 (%d,%d,%d,%d) 之外", cx, cy, x, y, rw, rh)
			}
			if x < 0 || y < 0 || x+rw > sw || y+rh > sh {
				t.Fatalf("裁剪区 (%d,%d,%d,%d) 越出屏幕 %d×%d", x, y, rw, rh, sw, sh)
			}
		}
	}
}

// peekTestIndex 注入一份合成物品索引，并恢复原注入器。
// 每件物品都带完整三个价，供中心优先与三价两条用例共用。
func peekTestIndex(t *testing.T) *catalog.ItemIndex {
	t.Helper()
	raw := []byte(`{"items":{
		"a1":{"n":"灵芝提取物","s":"灵芝","pve":{"f":12000,"av":11000,"b":9000}},
		"b1":{"n":"Eagle 弹药","s":"EA","pve":{"f":5000,"av":4800,"b":4600}}
	}}`)
	idx, ok := catalog.BuildItems(raw)
	if !ok {
		t.Fatal("前置条件：peekTestIndex 的合成 items.json 没建出索引")
	}
	if idx.ByID["a1"] == nil || idx.ByID["b1"] == nil {
		t.Fatalf("前置条件：合成库里缺物品（a1=%v b1=%v）", idx.ByID["a1"], idx.ByID["b1"])
	}
	prev := itemLoader()
	SetItemLoader(func() *catalog.ItemIndex { return idx })
	t.Cleanup(func() { SetItemLoader(prev) })
	return idx
}

// peekRowAt 造一条 OCR 行，让它的**中心**落在 (cx, cy)。
func peekRowAt(text string, cx, cy float64) ocr.Row {
	return ocr.Row{X: cx - 20, Y: cy - 8, W: 40, H: 16, Text: text}
}

// TestPeekMatchCenterPriority：中心优先的核心判据。
//
// 场景：光标在 (260,180)，A（名字被 OCR 读残成「灵芝提取」，score≈0.76）就在光标旁 0.024 处，
// B（「Eagle 弹药」满分 1.0）在 0.30 处。按「谁认得最全」选会挑 B —— 那是错的，
// 用户指着 A 问价，报 B 的价等于报错货。
func TestPeekMatchCenterPriority(t *testing.T) {
	peekTestIndex(t)
	const (
		imgW, imgH = 520.0, 360.0
		curX, curY = 260.0, 180.0
	)

	near := peekRowAt("灵芝提取", curX+10, curY+5)         // 读残的 A，紧贴光标
	far := peekRowAt("Eagle 弹药", curX+0.30*imgW, curY) // 满分的 B，0.30 处

	info, text := MatchRows([]ocr.Row{far, near}, imgW, imgH, curX, curY)
	if info == nil {
		t.Fatal("光标旁有可识别物品，却一件都没选出来")
	}
	if info.ID != "a1" {
		t.Fatalf("中心优先失败：应该选光标旁的 a1（灵芝提取物），实际选了 %s（%q，text=%q）",
			info.ID, info.Name, text)
	}
	if text != "灵芝提取" {
		t.Fatalf("回的行原文应该是认出来的那一段，实际 %q", text)
	}

	// 顺序无关：把远处的行放前面，结果必须一样（不许「先到先得」抢走）。
	if info2, _ := MatchRows([]ocr.Row{near, far}, imgW, imgH, curX, curY); info2 == nil || info2.ID != "a1" {
		t.Fatalf("换一下行顺序结果就变了：%+v", info2)
	}

	// 对照组：把 A 挪出 0.36 之外，只剩 B 在范围内 → 必须返回 B。
	// 没有这一条，「永远返回 nil」也能让上面那条通过（判别力）。
	farOnly := peekRowAt("Eagle 弹药", curX+0.30*imgW, curY)
	if info3, _ := MatchRows([]ocr.Row{farOnly}, imgW, imgH, curX, curY); info3 == nil || info3.ID != "b1" {
		t.Fatalf("范围内只剩 B 时应返回 b1，实际 %+v", info3)
	}

	// 距离超过 MaxDistance 一律丢弃：光标在正中，物品在画面角落（dist≈0.5）。
	corner := peekRowAt("Eagle 弹药", curX+0.5*imgW, curY+0.5*imgH)
	gotDist := math.Hypot((corner.X+corner.W/2-curX)/imgW, (corner.Y+corner.H/2-curY)/imgH)
	if gotDist <= MaxDistance {
		t.Fatalf("前置条件：这条用例的行应该在 0.36 之外，实际 dist=%.3f", gotDist)
	}
	if info4, text4 := MatchRows([]ocr.Row{corner}, imgW, imgH, curX, curY); info4 != nil {
		t.Fatalf("距离 %.3f > %.2f 的候选必须丢弃，实际返回 %s（text=%q）",
			gotDist, MaxDistance, info4.Name, text4)
	}

	// imgW/imgH 为 0 时必须直接放弃，而不是拿 0 当除数算出 NaN 再「静默全丢」。
	if info5, _ := MatchRows([]ocr.Row{near}, 0, 0, curX, curY); info5 != nil {
		t.Fatalf("imgW/imgH=0 时应返回 nil，实际 %+v", info5)
	}

	// 槽位标签不是物品：光标正压着「战术胸挂」，不许把它报成物品。
	if info6, _ := MatchRows([]ocr.Row{peekRowAt("战术胸挂", curX, curY)}, imgW, imgH, curX, curY); info6 != nil {
		t.Fatalf("槽位标签被当成物品报出来了：%+v", info6)
	}
}

// TestPeekMatchRowsWithoutLoader 没注入加载器时必须干净地返回 nil：
// 本包不许偷偷去读磁盘、也不许借根目录的 loadPhoneItems。
func TestPeekMatchRowsWithoutLoader(t *testing.T) {
	prev := itemLoader()
	SetItemLoader(nil)
	t.Cleanup(func() { SetItemLoader(prev) })

	if info, text := MatchRows([]ocr.Row{peekRowAt("灵芝提取物", 260, 180)}, 520, 360, 260, 180); info != nil || text != "" {
		t.Fatalf("没有注入物品加载器时不该认出任何物品：%+v %q", info, text)
	}
}

// TestPeekTempDirFallback 临时目录的回退顺序：注入的 Provider 优先，
// 没注入时退到可执行文件目录（测试二进制走这条），绝不是空串。
func TestPeekTempDirFallback(t *testing.T) {
	prev := tempDirProvider()
	t.Cleanup(func() { SetTempDirProvider(prev) })

	SetTempDirProvider(func() string { return "" })
	if dir := TempDir(); dir == "" {
		t.Fatal("Provider 返回空串时应回退到可执行文件目录 / TEMP，而不是空串")
	}
	SetTempDirProvider(func() string { return "X:\\注入的临时目录" })
	if dir := TempDir(); dir != "X:\\注入的临时目录" {
		t.Fatalf("注入的临时目录没生效：%q", dir)
	}
}
