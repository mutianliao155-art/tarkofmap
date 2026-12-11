//go:build windows

package main

// P3-1a 的三条判据：
//  1. peekCaptureRect —— 光标贴四角时裁剪矩形必须被夹回屏幕内，且**光标始终落在裁剪区里**
//     （夹取算错 = 取价认到鼠标旁边另一格的东西，肉眼看着像「认错了物品」）；
//  2. 中心优先 —— 光标旁认残一半的 A 必须压过远处完美短名的 B；超过 0.36 的候选一律不算；
//  3. items.json 的三个价 —— Flea/Avg24/Base 各自独立回退，而 Price 的老语义一位都不许变。
//
// 全部在 t.TempDir() 里跑（useTempExeFolder），不读也不写根目录的真实 items.json。

import (
	"math"
	"path/filepath"
	"testing"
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
		x, y, rw, rh := peekCaptureRect(c.cx, c.cy, sw, sh, w, h)
		if x != c.x || y != c.y || rw != c.rw || rh != c.rh {
			t.Fatalf("%s：peekCaptureRect(%d,%d,%d,%d,%d,%d) = (%d,%d,%d,%d)，want (%d,%d,%d,%d)",
				c.name, c.cx, c.cy, sw, sh, w, h, x, y, rw, rh, c.x, c.y, c.rw, c.rh)
		}
	}

	// 屏幕比窗口还小（小窗化 / 远程桌面小分辨率）：退化成整屏，不许出现负尺寸。
	if x, y, rw, rh := peekCaptureRect(200, 150, 400, 300, w, h); x != 0 || y != 0 || rw != 400 || rh != 300 {
		t.Fatalf("屏幕比窗口小时应退化成整屏，实际 (%d,%d,%d,%d)", x, y, rw, rh)
	}
	// w/h 传 0 时用默认 520×360（调用方漏填不该得到空矩形）。
	if _, _, rw, rh := peekCaptureRect(960, 540, sw, sh, 0, 0); rw != peekCaptureW || rh != peekCaptureH {
		t.Fatalf("w/h=0 时应退回默认尺寸 %d×%d，实际 %d×%d", peekCaptureW, peekCaptureH, rw, rh)
	}

	// 不变式（比逐点期望值更狠）：光标必须永远落在裁剪矩形里。
	// 一旦漏了某个方向的夹取，取价就会整体偏半格 —— 而肉眼看起来像「认错了物品」。
	for cy := 0; cy <= sh; cy += 37 {
		for cx := 0; cx <= sw; cx += 41 {
			x, y, rw, rh := peekCaptureRect(cx, cy, sw, sh, w, h)
			if cx < x || cx > x+rw || cy < y || cy > y+rh {
				t.Fatalf("光标 (%d,%d) 落在裁剪区 (%d,%d,%d,%d) 之外", cx, cy, x, y, rw, rh)
			}
			if x < 0 || y < 0 || x+rw > sw || y+rh > sh {
				t.Fatalf("裁剪区 (%d,%d,%d,%d) 越出屏幕 %d×%d", x, y, rw, rh, sw, sh)
			}
		}
	}
}

// peekTestIndex 往临时目录写一份 items.json 并把物品索引建起来。
// 每件物品都带完整三个价，供中心优先与三价两条用例共用。
func peekTestIndex(t *testing.T) *phoneItemIndex {
	t.Helper()
	dir := useTempExeFolder(t)
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			// A：光标旁边那件。OCR 只读到 4 个字（「灵芝提取」），名字被读残。
			"a1": map[string]any{
				"n": "灵芝提取物", "s": "灵芝",
				"pve": map[string]any{"f": 12000, "av": 11000, "b": 9000},
			},
			// B：画面另一头的完整短名，能拿满分（score=1）。
			"b1": map[string]any{
				"n": "Eagle 弹药", "s": "EA",
				"pve": map[string]any{"f": 5000, "av": 4800, "b": 4600},
			},
		},
	})
	// phoneItemStore 按 sourceStamp 判重，换了文件会自己重建；这里显式清一次，
	// 免得同包别的用例留下的索引与新文件撞 stamp（极端情况下时间戳同毫秒）。
	phoneItemStore.Lock()
	phoneItemStore.idx, phoneItemStore.stamp = nil, ""
	phoneItemStore.Unlock()
	t.Cleanup(func() {
		phoneItemStore.Lock()
		phoneItemStore.idx, phoneItemStore.stamp = nil, ""
		phoneItemStore.Unlock()
	})

	idx := loadPhoneItems()
	if idx == nil {
		t.Fatal("前置条件：peekTestIndex 的 items.json 没建出索引")
	}
	if idx.byID["a1"] == nil || idx.byID["b1"] == nil {
		t.Fatalf("前置条件：合成库里缺物品（a1=%v b1=%v）", idx.byID["a1"], idx.byID["b1"])
	}
	return idx
}

// peekRowAt 造一条 OCR 行，让它的**中心**落在 (cx, cy)。
func peekRowAt(text string, cx, cy float64) ocrRow {
	return ocrRow{X: cx - 20, Y: cy - 8, W: 40, H: 16, Text: text}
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

	info, text := peekMatchRows([]ocrRow{far, near}, imgW, imgH, curX, curY)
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
	if info2, _ := peekMatchRows([]ocrRow{near, far}, imgW, imgH, curX, curY); info2 == nil || info2.ID != "a1" {
		t.Fatalf("换一下行顺序结果就变了：%+v", info2)
	}

	// 对照组：把 A 挪出 0.36 之外，只剩 B 在范围内 → 必须返回 B。
	// 没有这一条，「永远返回 nil」也能让上面那条通过（判别力）。
	farOnly := peekRowAt("Eagle 弹药", curX+0.30*imgW, curY)
	if info3, _ := peekMatchRows([]ocrRow{farOnly}, imgW, imgH, curX, curY); info3 == nil || info3.ID != "b1" {
		t.Fatalf("范围内只剩 B 时应返回 b1，实际 %+v", info3)
	}

	// 距离超过 peekMaxDistance 一律丢弃：光标在正中，物品在画面角落（dist≈0.5）。
	corner := peekRowAt("Eagle 弹药", curX+0.5*imgW, curY+0.5*imgH)
	gotDist := math.Hypot((corner.X+corner.W/2-curX)/imgW, (corner.Y+corner.H/2-curY)/imgH)
	if gotDist <= peekMaxDistance {
		t.Fatalf("前置条件：这条用例的行应该在 0.36 之外，实际 dist=%.3f", gotDist)
	}
	if info4, text4 := peekMatchRows([]ocrRow{corner}, imgW, imgH, curX, curY); info4 != nil {
		t.Fatalf("距离 %.3f > %.2f 的候选必须丢弃，实际返回 %s（text=%q）",
			gotDist, peekMaxDistance, info4.Name, text4)
	}

	// imgW/imgH 为 0 时必须直接放弃，而不是拿 0 当除数算出 NaN 再「静默全丢」。
	if info5, _ := peekMatchRows([]ocrRow{near}, 0, 0, curX, curY); info5 != nil {
		t.Fatalf("imgW/imgH=0 时应返回 nil，实际 %+v", info5)
	}

	// 槽位标签不是物品：光标正压着「战术胸挂」，不许把它报成物品。
	if info6, _ := peekMatchRows([]ocrRow{peekRowAt("战术胸挂", curX, curY)}, imgW, imgH, curX, curY); info6 != nil {
		t.Fatalf("槽位标签被当成物品报出来了：%+v", info6)
	}
}

// TestPhoneItemsFleaAvg24Base 验三个价各自独立回退，同时把 Price 的老语义逐件对账。
//
// Price 的规矩（不许变）：PVE 的 跳蚤 → 均价 → 基础价，都没有才退 PVP 的同三条。
// Flea/Avg24/Base 的规矩（新增）：每个口径各自 pve 优先、没数退 pv 的**同一个口径**，
// 绝不跨口径补位 —— 所以「pve 没有跳蚤价、只有均价」时 Price 拿均价顶上，而 Flea 是 0。
func TestPhoneItemsFleaAvg24Base(t *testing.T) {
	raw := []byte(`{"items":{
		"all":{"n":"三价都有","pve":{"f":100,"av":90,"b":80},"pv":{"f":10,"av":9,"b":8}},
		"noFleaPve":{"n":"pve 缺跳蚤","pve":{"av":90,"b":80},"pv":{"f":10,"av":9,"b":8}},
		"pvOnly":{"n":"只有 pvp","pv":{"f":10,"av":9,"b":8}},
		"basePve":{"n":"pve 只有基础价","pve":{"b":80}},
		"empty":{"n":"一个价都没有"}
	}}`)
	idx, ok := buildPhoneItems(raw)
	if !ok {
		t.Fatal("合成 items.json 解析失败")
	}

	type want struct {
		price       int64
		mode        string
		flea, avg24 int64
		base        int64
	}
	cases := map[string]want{
		// pve 三段全有：Price 走 pve.f，三价全取 pve。
		"all": {100, "pve", 100, 90, 80},
		// pve 缺 f：Price 拿 pve.av 顶上（老语义），Flea 退到 pv.f（同口径回退）。
		"noFleaPve": {90, "pve", 10, 90, 80},
		// 只有 pvp：PriceMode 必须是空串（界面靠它标「这是 PVP 价」）。
		"pvOnly": {10, "", 10, 9, 8},
		// pve 只有基础价：Price=80，Flea/Avg24 都是 0（不许拿 pv 补，pv 本来也空）。
		"basePve": {80, "pve", 0, 0, 80},
		"empty":   {0, "", 0, 0, 0},
	}
	for id, w := range cases {
		info := idx.byID[id]
		if info == nil {
			t.Fatalf("合成库里缺 %s", id)
		}
		if info.Price != w.price || info.PriceMode != w.mode {
			t.Fatalf("%s 的 Price 语义变了：得到 Price=%d mode=%q，want %d/%q",
				id, info.Price, info.PriceMode, w.price, w.mode)
		}
		if info.Flea != w.flea || info.Avg24 != w.avg24 || info.Base != w.base {
			t.Fatalf("%s 的三个价不对：Flea=%d Avg24=%d Base=%d，want %d/%d/%d",
				id, info.Flea, info.Avg24, info.Base, w.flea, w.avg24, w.base)
		}
	}

	// 三价与 Price 必须能同时存在且不互相顶替：noFleaPve 就是活证据 ——
	// Price=90（均价顶位）而 Flea=10，两者差 9 倍，界面上要能分得清。
	if info := idx.byID["noFleaPve"]; info.Price == info.Flea {
		t.Fatalf("Price 与 Flea 被混成一个值了（都是 %d）：Price 会跨口径补位，Flea 不会", info.Price)
	}
}
