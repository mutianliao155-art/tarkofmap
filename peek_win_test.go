//go:build windows

package main

// P3-1b 的摆位判据：placePeekCard 是纯函数，浮层贴哪儿全由它决定。
//
// 这条用例比「看起来对」严格的地方：
//   - 逐点比期望值（翻转与夹取发生在哪一侧是有的选的，写死才不会「改一行就悄悄换了行为」）；
//   - 一条不变式扫全屏：**卡片必须整块落在工作区里**。放宽一处夹取，浮层就会被画到屏幕外，
//     而肉眼看到的现象是「按了热键没反应」—— 卡片其实在，只是不在看得见的地方。
//
// 工作区一律用 peeks 手工构造：测试不碰真显示器（rcWork 随任务栏位置/多屏/缩放而变），
// 也不建窗、不调任何 Win32 过程。

import "testing"

// 主屏 1920×1080、任务栏在底下 40px 时 rcWork 的样子。
var peekWA1 = peekRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

// TestPlacePeekCard 覆盖中央、右下翻转、三个角贴边、任务栏偏移、多屏负坐标。
func TestPlacePeekCard(t *testing.T) {
	cases := []struct {
		name   string
		cx, cy int
		wa     peekRect
		w, h   int
		x, y   int
	}{
		// 12,20 是 peekCardGapX / peekCardGapY 的字面值：这里刻意写死数字而不是引用常量，
		// 否则有人把偏移改回 0、卡片压在光标上，用例还是绿的。
		{"中央：光标右下", 900, 500, peekWA1, peekCardW, peekCardH, 918, 520},

		// 右下翻转：右侧放不下（900+18+286 > 1912）→ 翻左；下方放不下 → 翻上。
		{"右下角：双向翻转回光标左上", 1900, 1000, peekWA1, peekCardW, peekCardH, 1596, 828},
		{"靠近右边界：只翻左右", 1700, 300, peekWA1, peekCardW, peekCardH, 1396, 320},
		{"靠近下边界：只翻上下", 500, 900, peekWA1, peekCardW, peekCardH, 518, 728},

		// 三个角：光标在 (0,0) / (1919,0) / (0,1039) 时，翻转/夹取之后卡片都要留在工作区里。
		// 注意左上角**不需要**夹取：18+286=304 没越界，卡片照规矩贴右下 —— 一律夹到 0,0
		// 反而是把「工作区有空间也贴着光标」这条规矩弄丢了。
		{"左上角：右下方向仍有空间", 0, 0, peekWA1, peekCardW, peekCardH, 18, 20},
		{"右上角：翻左后 y 不变", 1919, 0, peekWA1, peekCardW, peekCardH, 1615, 20},
		{"左下角：翻上后 x 不变", 0, 1039, peekWA1, peekCardW, peekCardH, 18, 867},

		// 任务栏：rcWork 底边是 1040 而不是 1080。光标停在任务栏上（cy=1060，已出工作区）时，
		// 卡片必须被夹到 1040-152=888，而不是按屏幕高 1080 算出 928（那 40px 会被任务栏盖住）。
		{"任务栏：光标在任务栏上", 800, 1060, peekWA1, peekCardW, peekCardH, 818, 888},
		// 任务栏在左边（rcWork.Left=64）：光标贴左边时下界是 64，不是 0。
		{"任务栏在左：下界是 rcWork.Left", 10, 400,
			peekRect{Left: 64, Top: 0, Right: 1920, Bottom: 1080}, peekCardW, peekCardH, 64, 420},

		// 多屏：副屏接在左边时整块虚拟桌面是负坐标（rcWork.Left=-1920）。
		// 这里最关键的不是「负数也能存」，而是夹取不能把负坐标当成越界再推回 0 ——
		// 推回去就是把卡片从副屏甩到主屏（小地图窗口踩过同一个坑）。
		{"左副屏：负坐标原样保留", -1800, 500,
			peekRect{Left: -1920, Top: 0, Right: 0, Bottom: 1040}, peekCardW, peekCardH, -1782, 520},
		{"左副屏右下角：翻转后仍在负坐标里", -100, 1000,
			peekRect{Left: -1920, Top: 0, Right: 0, Bottom: 1040}, peekCardW, peekCardH, -404, 828},
		// 上副屏（副屏放在主屏上面，rcWork.Top 为负）。cy=-900 时光标下方还有 900px 空间，
		// 卡片照规矩贴右下（-880），不会被负数边界误判成越界而推回 0。
		{"上副屏：负的上边界", 900, -900,
			peekRect{Left: 0, Top: -1080, Right: 1920, Bottom: 0}, peekCardW, peekCardH, 918, -880},

		// 工作区比卡片还小时，只能钉在左上角：不许出现负宽那种退化矩形。
		{"工作区比卡片小", 50, 50,
			peekRect{Left: 10, Top: 20, Right: 110, Bottom: 100}, peekCardW, peekCardH, 10, 20},

		// 宽高传 0 / 负数时退回默认尺寸（调用方漏填不该得到一张 0×0 的卡片）。
		{"宽高为 0 时退回默认", 300, 300, peekWA1, 0, 0, 318, 320},
	}
	for _, c := range cases {
		x, y := placePeekCard(c.cx, c.cy, c.wa, c.w, c.h)
		if x != c.x || y != c.y {
			t.Errorf("%s：placePeekCard(%d,%d,%+v,%d,%d) = (%d,%d)，want (%d,%d)",
				c.name, c.cx, c.cy, c.wa, c.w, c.h, x, y, c.x, c.y)
		}
	}
}

// TestPlacePeekCardStaysInWorkArea 是不变式扫描：任何光标位置下，卡片都整块在工作区里。
//
// 没有这一条，上面那些期望值可以靠「某处特意硬编码」通过，而漏掉的方向（比如只夹了右边
// 没夹上边）只在特定光标位置露出来 —— 那正是用户报「卡片跑屏幕外」时的现场。
func TestPlacePeekCardStaysInWorkArea(t *testing.T) {
	areas := []peekRect{
		peekWA1,                                              // 主屏 + 底任务栏
		{Left: 0, Top: 0, Right: 2560, Bottom: 1440},          // 2K 全屏
		{Left: -1920, Top: -200, Right: 0, Bottom: 880},       // 左副屏 + 上偏移
		{Left: 100, Top: 50, Right: 100+peekCardW, Bottom: 50 + peekCardH}, // 恰好一样大
	}
	for _, wa := range areas {
		for cy := wa.Top - 50; cy <= wa.Bottom+50; cy += 53 {
			for cx := wa.Left - 50; cx <= wa.Right+50; cx += 47 {
				x, y := placePeekCard(cx, cy, wa, peekCardW, peekCardH)
				if x < wa.Left || y < wa.Top || x+peekCardW > wa.Right || y+peekCardH > wa.Bottom {
					t.Fatalf("光标 (%d,%d) 工作区 %+v → 卡片 (%d,%d,%d,%d) 越出工作区",
						cx, cy, wa, x, y, x+peekCardW, y+peekCardH)
				}
			}
		}
	}

	// 判别力：工作区装得下时，卡片**不能**贴着光标左上角就完事 ——
	// 必须真的在光标右下（否则上一条不变式在「永远返回 wa 左上角」的实现下也是绿的）。
	if x, y := placePeekCard(900, 500, peekWA1, peekCardW, peekCardH); x <= 900 || y <= 500 {
		t.Fatalf("工作区有空间时卡片应在光标右下：得到 (%d,%d)", x, y)
	}
}

// TestPeekCardDurations 钉住三条自动隐藏时长与卡片尺寸。
// 这些数字是「浮层别赖在屏幕上」的唯一保障，被顺手改大就等于卡片永远不消失。
func TestPeekCardDurations(t *testing.T) {
	if peekCardW != 286 || peekCardH != 152 {
		t.Fatalf("卡片尺寸变了：%d×%d，want 286×152", peekCardW, peekCardH)
	}
	if peekCardTTL != 6e9 || peekMsgTTL != 2.6e9 || peekLoadTTL != 15e9 {
		t.Fatalf("三条 TTL 变了：result=%v msg=%v load=%v", peekCardTTL, peekMsgTTL, peekLoadTTL)
	}
	// 结果是「读完三个价」要的时间，必须比错误提示长；识别中要盖住整个 OCR 预算。
	if !(peekMsgTTL < peekCardTTL && peekLoadTTL >= peekCardTTL) {
		t.Fatalf("TTL 的层次不对：msg=%v result=%v load=%v", peekMsgTTL, peekCardTTL, peekLoadTTL)
	}
}

// TestPeekTimerOf 验三张卡片各挂哪个计时器 —— 挂错就是「结果卡 2.6 秒就没了」。
func TestPeekTimerOf(t *testing.T) {
	cases := []struct {
		kind peekCardKind
		id   uintptr
		ttl  int64 // 纳秒，方便直接和常量比
	}{
		{peekCardLoading, peekTimerLoad, int64(peekLoadTTL)},
		{peekCardResult, peekTimerResult, int64(peekCardTTL)},
		{peekCardError, peekTimerMsg, int64(peekMsgTTL)},
	}
	for _, c := range cases {
		id, ttl := peekTimerOf(c.kind)
		if id != c.id || int64(ttl) != c.ttl {
			t.Fatalf("kind=%d 挂的计时器是 id=%d ttl=%v，want id=%d ttl=%v",
				c.kind, id, ttl, c.id, c.ttl)
		}
	}
}

// TestPeekPrice 验浮层上的价格写法：0 要写破折号而不是 0，千分位不能少。
func TestPeekPrice(t *testing.T) {
	cases := map[int64]string{
		0:       "—",
		-5:      "—",
		7:       "7",
		999:     "999",
		1000:    "1,000",
		12000:   "12,000",
		1234567: "1,234,567",
	}
	for in, want := range cases {
		if got := peekPrice(in); got != want {
			t.Fatalf("peekPrice(%d) = %q，want %q", in, got, want)
		}
	}
}

// TestPeekResultCard 验三种结果各落到哪种卡片、以及标题/副标题的来源。
func TestPeekResultCard(t *testing.T) {
	item := &phoneItemInfo{ID: "x", Name: "灵芝提取物"}
	ok := peekResultCard(peekResult{Item: item, Flea: 12000, Avg24: 11000, Base: 9000,
		Text: "灵芝提取", Lines: 12, Ms: 480})
	if ok.Kind != peekCardResult || ok.Title != "灵芝提取物" || ok.Flea != 12000 ||
		ok.Avg24 != 11000 || ok.Base != 9000 || ok.Note != "灵芝提取" {
		t.Fatalf("结果卡内容不对：%+v", ok)
	}
	if ok.Sub == "" {
		t.Fatal("结果卡右下角应该带 OCR 行数与耗时")
	}

	bad := peekResultCard(peekResult{Err: "画面全黑：独占全屏下请改为无边框窗口化"})
	if bad.Kind != peekCardError || bad.Title == "" ||
		bad.Note != "画面全黑：独占全屏下请改为无边框窗口化" {
		t.Fatalf("错误卡内容不对：%+v", bad)
	}

	// Item 为 nil 但有 error 时绝不能崩（HTTP 那条路同样会走到这里）。
	if card := peekResultCard(peekResult{Item: nil, Err: "抓不到光标位置"}); card.Title == "" {
		t.Fatalf("错误卡没有标题：%+v", card)
	}
	// 识别成功但库里的名字是空串时，标题不能是空白（否则卡片看起来像没画出来）。
	if card := peekResultCard(peekResult{Item: &phoneItemInfo{ID: "y"}}); card.Title == "" {
		t.Fatalf("名字为空时标题不该为空：%+v", card)
	}
}
