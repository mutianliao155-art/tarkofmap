package ocr

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// rowText 拼一行 ---ROWS--- 记录，words 为 nil 时就是老 5 列格式。
func rowText(x, y, w, h float64, text string, words []Word) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	out := f(x) + "\t" + f(y) + "\t" + f(w) + "\t" + f(h) + "\t" + text
	for _, wd := range words {
		out += "\x1eW:" + f(wd.X) + "," + f(wd.Y) + "," + f(wd.W) + "," + f(wd.H) + "\x1f" + wd.Text
	}
	return out
}

// TestParseRowsLegacyColumns：老 5 列（没有词表）必须原样解析出坐标与文本。
func TestParseRowsLegacyColumns(t *testing.T) {
	rows := ParseRows("---ROWS---\n10\t20\t220\t12\t绳索 螺钉\n\n  30\t40\t50\t12\t  6L23 弹匣  \n")
	if len(rows) != 2 {
		t.Fatalf("应该解析出 2 行，实际 %d", len(rows))
	}
	if rows[0].X != 10 || rows[0].Y != 20 || rows[0].W != 220 || rows[0].H != 12 {
		t.Fatalf("坐标不对：%+v", rows[0])
	}
	if rows[0].Text != "绳索 螺钉" {
		t.Fatalf("文本不对：%q", rows[0].Text)
	}
	if rows[0].Words != nil {
		t.Fatalf("老格式不该带词表：%+v", rows[0].Words)
	}
	if rows[1].Text != "6L23 弹匣" {
		t.Fatalf("首尾空白必须去掉：%q", rows[1].Text)
	}
}

// TestParseRowsMalformedLines：列数不对 / 数字解不开 / 文本为空的行整条丢掉，不许造出半个行。
func TestParseRowsMalformedLines(t *testing.T) {
	text := strings.Join([]string{
		"---ROWS---",
		"10\t20\t30\t40",        // 只有 4 列
		"a\t20\t30\t40\t文本",     // x 不是数字
		"10\t20\t30\t40\t   ",   // 文本空
		"10\t20\t30\t40\t保留这一行", // 唯一合法
	}, "\n")
	rows := ParseRows(text)
	if len(rows) != 1 || rows[0].Text != "保留这一行" {
		t.Fatalf("只该留下唯一合法行，实际 %+v", rows)
	}
}

// TestParseRowsWordsAllOrNothing：词表解析是「全有或全无」。
//
// 词表用来把「并排画在同一行的两个标签」按词间距拆开；半解析出来的词表会在
// 错误的坐标上切一刀（凭空造物品），比不拆更糟，所以一段不合法就整行回退成老格式。
func TestParseRowsWordsAllOrNothing(t *testing.T) {
	words := []Word{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 100, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}
	good := "---ROWS---\n" + rowText(10, 20, 220, 12, "绳索 螺钉", words) + "\n"
	rows := ParseRows(good)
	if len(rows) != 1 {
		t.Fatalf("应该 1 行，实际 %d", len(rows))
	}
	if len(rows[0].Words) != 2 {
		t.Fatalf("应该解析出 2 个词，实际 %d：%+v", len(rows[0].Words), rows[0].Words)
	}
	if rows[0].Words[1].Text != "螺钉" || rows[0].Words[1].X != 100 {
		t.Fatalf("词框/文本不对：%+v", rows[0].Words[1])
	}
	if rows[0].Text != "绳索 螺钉" {
		t.Fatalf("整行原文不该被词表改变：%q", rows[0].Text)
	}

	// 第二段词框坏掉：整行按老格式处理，Text 保留整串原文（含控制符）。
	bad := "---ROWS---\n10\t20\t220\t12\t绳索 螺钉" +
		"\x1eW:10,20,60,12\x1f绳索" +
		"\x1eW:100,20,oops,12\x1f螺钉\n"
	rows = ParseRows(bad)
	if len(rows) != 1 {
		t.Fatalf("畸形行仍应保留 1 行，实际 %d", len(rows))
	}
	if rows[0].Words != nil {
		t.Fatalf("畸形词表必须整体放弃，实际 %+v", rows[0].Words)
	}
	if !strings.Contains(rows[0].Text, "\x1e") {
		t.Fatalf("回退时 Text 应保留整串原文，实际 %q", rows[0].Text)
	}

	// 词文本为空 / 缺 W: 前缀 / 坐标不足 4 个 / NaN：都算畸形，整行回退。
	for _, tail := range []string{
		"\x1eW:10,20,60,12\x1f",
		"\x1e10,20,60,12\x1f绳索",
		"\x1eW:10,20,60\x1f绳索",
		"\x1eW:0,0,NaN,0\x1f绳索",
		"\x1eW:0,0,+Inf,0\x1f绳索",
	} {
		rows = ParseRows("---ROWS---\n10\t20\t220\t12\t绳索 螺钉" + tail + "\n")
		if len(rows) != 1 || rows[0].Words != nil {
			t.Fatalf("畸形词表 %q 应整体回退，实际 %+v", tail, rows)
		}
	}

	// 只有一个词也照解析（词数 1 合法，只是拆标签那边不用它）。
	rows = ParseRows("---ROWS---\n10\t20\t30\t12\t绳索\x1eW:1,2,3,4\x1f绳索\n")
	if len(rows) != 1 || len(rows[0].Words) != 1 {
		t.Fatalf("单词语表应该被解析，实际 %+v", rows)
	}
}

// TestMergeRowScales：±24px 内取「分数更高」的文本，跨位置全留，边界 24 算重复、25 算不同。
func TestMergeRowScales(t *testing.T) {
	a := []Row{
		{X: 10, Y: 20, W: 100, H: 12, Text: "6L2"},
		{X: 200, Y: 20, W: 100, H: 12, Text: "只有 1.0 有"},
	}
	b := []Row{
		{X: 12, Y: 22, W: 100, H: 12, Text: "6L23"}, // 同位置，更长 → 替换
		{X: 300, Y: 20, W: 100, H: 12, Text: "绳索"},  // 新位置 → 保留
		{X: 14, Y: 24, W: 100, H: 12, Text: "6L"},   // 同位置但更短 → 不替换
	}
	got := MergeRowScales(a, b, nil)
	if len(got) != 3 {
		t.Fatalf("应该合并成 3 行，实际 %d：%+v", len(got), got)
	}
	if got[0].Text != "6L23" {
		t.Fatalf("同位置应取字数多的那条，实际 %q", got[0].Text)
	}
	if got[1].Text != "只有 1.0 有" {
		t.Fatalf("跨位置的行必须全留，实际 %q", got[1].Text)
	}
	if got[2].Text != "绳索" {
		t.Fatalf("2.0 独有的行必须补进来，实际 %q", got[2].Text)
	}

	// 边界：dx=dy=24 算重复；25 算不同位置。
	edge := MergeRowScales(
		[]Row{{X: 0, Y: 0, Text: "AB"}},
		[]Row{{X: 24, Y: 24, Text: "ABC"}, {X: 25, Y: 100, Text: "ABCD"}},
		nil,
	)
	if len(edge) != 2 {
		t.Fatalf("24px 内算重复、25px 算不同：期望 2 行，实际 %d：%+v", len(edge), edge)
	}
	if edge[0].Text != "ABC" {
		t.Fatalf("24px 内应替换成更长的，实际 %q", edge[0].Text)
	}

	// 字数相同（trim 之后）不替换：保留 1.0 档的原始行，结果可复现。
	same := MergeRowScales(
		[]Row{{X: 0, Y: 0, Text: "AB "}},
		[]Row{{X: 5, Y: 5, Text: " AB"}},
		nil,
	)
	if len(same) != 1 || same[0].Text != "AB " {
		t.Fatalf("同分不该替换：%+v", same)
	}

	if out := MergeRowScales(nil, nil, nil); len(out) != 0 {
		t.Fatalf("两档都空应该回空，实际 %d", len(out))
	}
	onlyB := MergeRowScales(nil, []Row{{X: 1, Y: 2, Text: "绳索"}, {X: 100, Y: 100, Text: "螺钉"}}, nil)
	if len(onlyB) != 2 {
		t.Fatalf("只有 2.0 时应该全留，实际 %d", len(onlyB))
	}
}

// TestMergeRowScalesScoreFn：注入的判分函数必须真的被用来择优（根包注入的是
// 「normPhoneName 之后的字数」，与迁移前逐字等价）。
func TestMergeRowScalesScoreFn(t *testing.T) {
	a := []Row{{X: 0, Y: 0, Text: "aaaa"}}
	b := []Row{{X: 1, Y: 1, Text: "zz"}}
	// 默认判据是字数：1.0 更长，保留 a。
	if got := MergeRowScales(a, b, nil); got[0].Text != "aaaa" {
		t.Fatalf("默认判据应按字数：%+v", got)
	}
	// 注入「数 z 的个数」：2.0 胜出。
	score := func(s string) int { return strings.Count(s, "z") }
	if got := MergeRowScales(a, b, score); got[0].Text != "zz" {
		t.Fatalf("注入的 scoreFn 没生效：%+v", got)
	}
	// 同分时保留先到的（1.0 档）。
	tie := func(string) int { return 1 }
	if got := MergeRowScales(a, b, tie); got[0].Text != "aaaa" {
		t.Fatalf("同分应保留 1.0 档：%+v", got)
	}
}

func TestUTF16LEBase64(t *testing.T) {
	if got := UTF16LEBase64(""); got != "" {
		t.Fatalf("空串应该编码成空串，实际 %q", got)
	}
	// "A" = U+0041 → 41 00 → base64 "QQA="
	if got := UTF16LEBase64("A"); got != "QQA=" {
		t.Fatalf("ASCII 的 UTF-16LE 编码不对：%q", got)
	}
	// "中" = U+4E2D → 2D 4E → base64 "LU4="
	if got := UTF16LEBase64("中"); got != "LU4=" {
		t.Fatalf("汉字的 UTF-16LE 编码不对：%q", got)
	}
	// 非 BMP 字符（emoji）走代理对：U+1F600 → D83D DE00 → 3D D8 00 DE。
	if got := UTF16LEBase64("😀"); got != "PdgA3g==" {
		t.Fatalf("代理对编码不对：%q", got)
	}
}

func TestFirstLine(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"  单行  ", "单行"},
		{"第一行\r\n第二行", "第一行"},
		{"第一行\n第二行", "第一行"},
		{"\n\n第三行\n第四行", "第三行"},
		{"  首行带空格  \n尾巴", "首行带空格"},
	}
	for _, c := range cases {
		if got := FirstLine(c.in); got != c.want {
			t.Fatalf("FirstLine(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestSetScript(t *testing.T) {
	SetScript("write-host hello")
	if got := currentScript(); got != "write-host hello" {
		t.Fatalf("脚本注入没生效：%q", got)
	}
	SetScript("")
	if got := currentScript(); got != "" {
		t.Fatalf("清空脚本没生效：%q", got)
	}
}

// TestMultiMinBudget：双档合并的剩余预算下限是 3 秒（改它会改变「抓一张」最坏耗时）。
func TestMultiMinBudget(t *testing.T) {
	if MultiMinBudget != 3*time.Second {
		t.Fatalf("MultiMinBudget 必须是 3s，实际 %v", MultiMinBudget)
	}
}

// TestImageWidth：读不到 / 不是图 时一律返回 0（调用方据此退回整行路径）。
func TestImageWidth(t *testing.T) {
	if got := ImageWidth("no-such-file.png"); got != 0 {
		t.Fatalf("文件不存在应返回 0，实际 %d", got)
	}
}
