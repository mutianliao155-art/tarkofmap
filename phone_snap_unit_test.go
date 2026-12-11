package main

// 这组测试锁 phone_snap.go 本轮改造的判据，不碰游戏窗口、不真的按截图键：
//   - P0-3 抓图防重入：在途锁必须原子独占，抢不到直接回「正在识别上一张」且**不按截图键**；
//   - P0-4 截图目录读失败：直接报错返回，不许带着空 before 继续（那就可能拿旧图顶包）；
//   - P1-13 Context 取消：等待新截图期间取消要立即退出；
//   - P0-2/P1-9/P1-10 跨局事务 + 400 条截断：换局清空与写入在同一事务里，
//     滑出 400 条窗口的旧物品再被认出来不许复活成「刚拿到」；
//   - P1-4 预计算长度：bestPhoneMatch 必须读建库时算好的字数，不再现算 runeLen(Short)；
//   - P2 槽位标签：全局页签（任务/地图/健康/技能…）不许再被当成背包槽位。
//
// 全部在 t.TempDir() 里跑，exeFolder 用 withPhoneLootDir 指过去 —— 绝不碰用户根目录的
// 真实 phone-loot.json（项目红线）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// withPhoneSnapHooks 把「判前台 / 按截图键」两步换成可控替身，并把在途锁清零。
// 返回的计数器记「按了几次截图键」—— 防重入失败时它必须一直是 0。
func withPhoneSnapHooks(t *testing.T, foreground bool) *atomic.Int32 {
	t.Helper()
	var presses atomic.Int32
	oldFg, oldPress := phoneForegroundFn, phonePressShotFn
	phoneForegroundFn = func() bool { return foreground }
	phonePressShotFn = func() { presses.Add(1) }
	endPhoneSnap()
	t.Cleanup(func() {
		phoneForegroundFn, phonePressShotFn = oldFg, oldPress
		endPhoneSnap()
	})
	return &presses
}

// P0-3：已经有抓图在途时，第二次调用必须立刻被挡回去。
// 判据是「在 listShotFiles / 按截图键之前」—— 所以这里给一个**有效**目录：
// 锁要是被放到了目录读取之后、按键之后，测试就会按到键、还会白等 6 秒超时。
func TestPhoneSnapReentryBlocked(t *testing.T) {
	presses := withPhoneSnapHooks(t, true)
	dir := t.TempDir()

	if !tryBeginPhoneSnap() {
		t.Fatal("测试开始时在途锁应该是空的")
	}
	defer endPhoneSnap()

	start := time.Now()
	path, rows, err := phoneSnapCtx(context.Background(), dir)
	if err == nil {
		t.Fatalf("已经有抓图在途，第二次调用居然放行了：path=%q rows=%d", path, len(rows))
	}
	if path != "" || rows != nil {
		t.Fatalf("被挡住时不许回任何截图 / OCR 行：path=%q rows=%v", path, rows)
	}
	if got := err.Error(); got != errPhoneSnapBusy {
		t.Fatalf("回包文案不对：%q，want %q", got, errPhoneSnapBusy)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("被挡住却没有立即返回：等了 %v（说明它进了等待新截图的循环）", took)
	}
	if n := presses.Load(); n != 0 {
		t.Fatalf("被挡住时按了 %d 次截图键 —— 防重入要求绝不按键", n)
	}
}

// P0-3：锁必须是「恰好一个赢家」。32 个 goroutine 同时抢，只能有 1 个成功；
// 释放之后必须能重新抢到（否则一次失败就把抓图永久焊死）。
func TestPhoneSnapTryLockExactlyOneWinner(t *testing.T) {
	withPhoneSnapHooks(t, false)

	const n = 32
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if tryBeginPhoneSnap() {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := wins.Load(); got != 1 {
		t.Fatalf("%d 个并发抢锁里有 %d 个成功，应该恰好 1 个", n, got)
	}
	endPhoneSnap()
	if !tryBeginPhoneSnap() {
		t.Fatal("释放之后抢不到锁：一次退出就会让抓图永久不可用")
	}
	endPhoneSnap()
}

// P0-4：截图目录读不出来必须直接报错，且不许按截图键。
// 反向看：只要它走到 pressShotKey，就说明错误被吞掉、拿空 before 继续了 ——
// 那种情况下目录一旦恢复一瞬，最近那张旧图就会被当成「这次新出的」去 OCR。
func TestPhoneSnapShotDirErrorNotOldImage(t *testing.T) {
	presses := withPhoneSnapHooks(t, true)
	missing := filepath.Join(t.TempDir(), "没有这个截图目录")

	path, rows, err := phoneSnapCtx(context.Background(), missing)
	if err == nil {
		t.Fatalf("截图目录不存在却没有报错：path=%q rows=%d", path, len(rows))
	}
	if path != "" || rows != nil {
		t.Fatalf("目录错误路径不许回截图 / 行：path=%q rows=%v", path, rows)
	}
	if got := err.Error(); !strings.Contains(got, "读不到截图目录") {
		t.Fatalf("错误文案没说清是目录读不到：%q", got)
	}
	if n := presses.Load(); n != 0 {
		t.Fatalf("目录读不到还按了 %d 次截图键：错误必须发生在按键之前", n)
	}

	// 在途锁必须已经释放：紧接着再抓一次应报同一个目录错误，而不是「正在识别上一张」。
	_, _, err2 := phoneSnapCtx(context.Background(), missing)
	if err2 == nil || !strings.Contains(err2.Error(), "读不到截图目录") {
		t.Fatalf("第二次调用没走到目录读取（锁没释放？）：%v", err2)
	}
}

// P1-13：等新截图期间 ctx 到期要立即退出，而不是傻等满 6 秒；
// 已经取消的 ctx 在入口就该退出，连截图键都不按。
func TestPhoneSnapCtxCancel(t *testing.T) {
	presses := withPhoneSnapHooks(t, true)
	dir := t.TempDir() // 空目录：按了键也不会出现新图

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	path, rows, err := phoneSnapCtx(ctx, dir)
	took := time.Since(start)
	if err == nil {
		t.Fatalf("ctx 到期了居然报成功：path=%q rows=%d", path, len(rows))
	}
	if rows != nil {
		t.Fatalf("取消时不许把任何 OCR 行交回去：%v", rows)
	}
	if msg := err.Error(); !strings.Contains(msg, "超时") && !strings.Contains(msg, "取消") {
		t.Fatalf("错误文案没说清是被取消 / 超时：%q", msg)
	}
	if took > 2*time.Second {
		t.Fatalf("ctx 到期后没有立即退出：等了 %v（内置预算是 %v）", took, phoneSnapWait)
	}
	if got := presses.Load(); got != 1 {
		t.Fatalf("等在途期间按了 %d 次截图键，want 1", got)
	}
	// 取消路径必须把锁放掉，否则下一次「抓一张」永远回「正在识别上一张」。
	if !tryBeginPhoneSnap() {
		t.Fatal("取消之后在途锁没释放")
	}
	endPhoneSnap()

	// 入口就是已取消的 ctx：连目录 / 截图键都不该碰。
	dead, cancelDead := context.WithCancel(context.Background())
	cancelDead()
	_, _, err = phoneSnapCtx(dead, dir)
	if err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatalf("已取消的 ctx 没有立即退出：%v", err)
	}
	if got := presses.Load(); got != 1 {
		t.Fatalf("已取消的 ctx 还按了截图键（累计 %d 次）", got)
	}
}

// P0-2 + 新字段：换局判断 / 清空 / 写入必须在同一次事务里完成，
// 回包要能分辨「进来前已有基线」和「这次新建了基线」。
func TestPhoneIngestRaidSwitchAndBaselineFlags(t *testing.T) {
	withPhoneLootDir(t, "")
	resetPhoneSeen()
	t.Cleanup(resetPhoneSeen)

	// 新局第一张：建基线，不报新增；老字段 Baseline 仍是 false（前端靠它说「第一次只建基线」）。
	first := ingestPhoneRows("raid-1", nil, nil, taskState{})
	if !first.OK {
		t.Fatalf("第一次抓图失败：%s", first.Error)
	}
	if first.Baseline || first.BaselineBefore || !first.BaselineCreated {
		t.Fatalf("第一次抓图的基线标记不对：baseline=%v before=%v created=%v",
			first.Baseline, first.BaselineBefore, first.BaselineCreated)
	}
	if len(first.New) != 0 {
		t.Fatalf("建基线这一轮不该报新增：%+v", first.New)
	}
	loot := loadPhoneLoot()
	if loot.Raid != "raid-1" || !loot.Baseline || len(loot.Items) != 0 {
		t.Fatalf("事务落盘后的清单不对：%+v", loot)
	}

	// 同局第二张：进来前基线已经建好。
	second := ingestPhoneRows("raid-1", nil, nil, taskState{})
	if !second.Baseline || !second.BaselineBefore || second.BaselineCreated {
		t.Fatalf("同局第二张的基线标记不对：baseline=%v before=%v created=%v",
			second.Baseline, second.BaselineBefore, second.BaselineCreated)
	}

	// 换局：清空 + 重写 Raid 由同一事务完成，回包看到的是「换局之后」的基线状态。
	third := ingestPhoneRows("raid-2", nil, nil, taskState{})
	if third.Baseline || third.BaselineBefore || !third.BaselineCreated {
		t.Fatalf("换局后第一次抓图的基线标记不对：baseline=%v before=%v created=%v",
			third.Baseline, third.BaselineBefore, third.BaselineCreated)
	}
	loot = loadPhoneLoot()
	if loot.Raid != "raid-2" {
		t.Fatalf("换局没写进清单：Raid=%q", loot.Raid)
	}
	if !loot.Baseline {
		t.Fatal("换局后这次就是基线，文件里 Baseline 应该是 true")
	}
}

// P1-9 / P1-10：400 条滑动窗口截断后，滑出窗口的旧物品再被认出来
// **不许**重新报一次「刚拿到」（复活），而真正的新物品仍要报。
//
// 判别力：旧实现只拿文件里的条目当「已知」，第一轮 450 条被截到 400 条后，
// 最前面 50 条从文件里消失；第二轮再认到它们就会 append 一遍并标 Fresh ——
// 用户会在「拿到」页看到早就捡过的东西第二次冒出来。
func TestPhoneIngestTruncationNoRevival(t *testing.T) {
	dir := withPhoneLootDir(t, "")
	resetPhoneSeen()
	t.Cleanup(resetPhoneSeen)

	const total = 450
	const freshName = "全新物品"
	items := map[string]any{}
	var round1 []ocrRow
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("t%04d", i)
		name := fmt.Sprintf("测试物品%04d", i)
		// 简称特意与全名不同：同名会让 buildPhoneItems 的别名表出现两条同 id 记录，
		// exact 就不建了，测试会绕到包含规则上，判据变得不直接。
		items[id] = map[string]string{"n": name, "s": fmt.Sprintf("测品%04d", i), "c": "其他"}
		round1 = append(round1, ocrRow{X: 10, Y: float64(i * 20), W: 120, H: 12, Text: name})
	}
	// 第二轮才出现的那件：必须在库里，但第一轮的行里不能有。
	items["x0001"] = map[string]string{"n": freshName, "s": "新品", "c": "其他"}
	raw, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		t.Fatalf("构造测试物品库失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "items.json"), raw, 0o644); err != nil {
		t.Fatalf("写测试物品库失败：%v", err)
	}

	base := ingestPhoneRows("raid-1", round1, nil, taskState{})
	if !base.OK || !base.BaselineCreated {
		t.Fatalf("第一轮应该建基线：ok=%v created=%v err=%s", base.OK, base.BaselineCreated, base.Error)
	}
	if base.Total != total {
		t.Fatalf("第一轮认到 %d 件，want %d（测试物品库没生效？）", base.Total, total)
	}
	loot := loadPhoneLoot()
	if len(loot.Items) != phoneLootMaxItems {
		t.Fatalf("清单应该被截到 %d 条，实际 %d 条", phoneLootMaxItems, len(loot.Items))
	}
	if hasPhoneLootItem(loot, "t0000") {
		t.Fatal("最早那条应该已经滑出 400 条窗口，却还在文件里")
	}
	if !hasPhoneLootItem(loot, fmt.Sprintf("t%04d", total-1)) {
		t.Fatal("最新那条不该被截掉")
	}

	// 第二轮：窗口外的前 10 件 + 一件真正的新物品。
	round2 := make([]ocrRow, 0, 11)
	for i := 0; i < 10; i++ {
		round2 = append(round2, ocrRow{X: 10, Y: float64(i * 20), W: 120, H: 12, Text: fmt.Sprintf("测试物品%04d", i)})
	}
	round2 = append(round2, ocrRow{X: 10, Y: 400, W: 120, H: 12, Text: freshName})

	second := ingestPhoneRows("raid-1", round2, nil, taskState{})
	if !second.OK || second.Error != "" {
		t.Fatalf("第二轮抓图失败：%s", second.Error)
	}
	if len(second.New) != 1 || second.New[0].Name != freshName {
		var got []string
		for _, n := range second.New {
			got = append(got, n.Name)
		}
		t.Fatalf("新增应该只有 %q 一件，实际 %d 件：%v", freshName, len(second.New), got)
	}
	fresh := map[string]bool{}
	for _, row := range second.Items {
		fresh[row.Name] = row.Fresh
	}
	if fresh["测试物品0000"] {
		t.Fatal("滑出 400 条窗口的旧物品被重新标成「刚拿到」（复活）")
	}
	if !fresh[freshName] {
		t.Fatalf("%q 是真正的新物品，却没标 Fresh", freshName)
	}

	loot = loadPhoneLoot()
	if len(loot.Items) > phoneLootMaxItems {
		t.Fatalf("清单超过 %d 条上限：%d", phoneLootMaxItems, len(loot.Items))
	}
	if !hasPhoneLootItem(loot, "x0001") {
		t.Fatal("新物品没写进清单")
	}

	// 第三轮：再抓同一批（含刚写过的新物品），一件都不该报新增。
	third := ingestPhoneRows("raid-1", round2, nil, taskState{})
	if len(third.New) != 0 {
		t.Fatalf("同一批物品第二次抓图又报了 %d 件新增（已见集合没生效）", len(third.New))
	}
}

func hasPhoneLootItem(loot phoneLootFile, id string) bool {
	for _, it := range loot.Items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// P1-4：bestPhoneMatch 必须读建库时算好的字数（NormLen），不再每条现算 runeLen(Short)。
//
// 这里故意把两个候选的 NormLen 与 Short 的实际字数写成相反的：
// 只有真的读 NormLen，才会挑中 a（NormLen=6）而不是 Short 更长的 b。
// 如果以后改成同样预计算的 NormShortLen，把期望值换一下即可 —— 目的只是证明不再现算。
func TestPhoneBestMatchUsesPrecomputedLen(t *testing.T) {
	a := &phoneItemInfo{ID: "a", Name: "甲"}
	b := &phoneItemInfo{ID: "b", Name: "乙"}
	idx := &phoneItemIndex{
		byID:    map[string]*phoneItemInfo{"a": a, "b": b},
		exact:   map[string]*phoneItemInfo{},
		aliases: map[string][]string{},
		sorted: []*phoneItemInfo{
			// Short 4 字，但预计算长度 6。
			{ID: "a", Short: "abcd", NormLen: 6},
			// Short 6 字，但预计算长度 4。
			{ID: "b", Short: "abcdef", NormLen: 4},
		},
	}
	got := bestPhoneMatch(idx, "abcdef加上")
	if got == nil {
		t.Fatal("包含规则一个都没命中")
	}
	if got.ID != "a" {
		t.Fatalf("挑中了 %q：说明还在用 runeLen(Short) 现算，没有读预计算的 NormLen", got.ID)
	}
}

// P2：槽位标签只收背包/装备界面自己的词。全局页签被收进来时，
// phoneSlotHint 会算出「任务/地图/健康/技能」这种 hint，把非背包界面的行误归属。
func TestPhoneSlotLabelsExcludeGlobalTabs(t *testing.T) {
	initPhoneSlotLabels()
	for _, s := range []string{"任务", "地图", "健康", "技能", "成就", "转生", "返回", "买入", "卖出", "全部", "商城"} {
		if lab := phoneSlotLabelOf(s); lab != "" {
			t.Errorf("全局页签 / 交易筛选词 %q 仍被当成槽位标签（%q）", s, lab)
		}
	}
	// 背包/装备界面真正的槽位与分区必须还在，否则装备界面的行会被当物品认。
	for _, s := range []string{"背包", "口袋", "战术胸挂", "特殊装备栏", "身体护甲"} {
		if lab := phoneSlotLabelOf(s); lab == "" {
			t.Errorf("背包槽位 %q 不再被识别成槽位标签", s)
		}
	}
}

// ---------------------------------------------------------------------------
// P2-2：按词间距拆并排标签
// ---------------------------------------------------------------------------

// rowsText 拼一行 ---ROWS--- 记录，words 为 nil 时就是老 5 列格式。
// 词表格式与 ocr.ps1 严格一致：第 5 列内部 `\x1e W:x,y,w,h \x1f 词`。
func rowsText(x, y, w, h float64, text string, words []ocrWord) string {
	line := fmt.Sprintf("%.1f\t%.1f\t%.1f\t%.1f\t%s", x, y, w, h, text)
	if len(words) == 0 {
		return line
	}
	var b strings.Builder
	b.WriteString(line)
	for _, wd := range words {
		b.WriteString("\x1eW:")
		b.WriteString(fmt.Sprintf("%.1f,%.1f,%.1f,%.1f", wd.X, wd.Y, wd.W, wd.H))
		b.WriteString("\x1f")
		b.WriteString(wd.Text)
	}
	return b.String()
}

// P2-2：新格式要解析出词表并取第一段为 Text；畸形词表整体回退到旧 5 列语义
// （Text = 第 5 列原文、Words = nil）；旧 5 列格式照旧。
//
// 畸形必须**整体**回退，不能半解析：只要有一段不合法却仍填了 Words，
// phoneLabelSegments 就会在一半真一半假的坐标上切一刀，比不拆更糟。
func TestOcrRowsWordsParsing(t *testing.T) {
	words := []ocrWord{
		{X: 10, Y: 20, W: 30, H: 12, Text: "绳索"},
		{X: 200, Y: 20, W: 30, H: 12, Text: "螺钉"},
	}
	good := "---ROWS---\n" + rowsText(10, 20, 220, 12, "绳索 螺钉", words) + "\n"
	rows := parseOcrRows(good)
	if len(rows) != 1 {
		t.Fatalf("新格式应该解析出 1 行，实际 %d", len(rows))
	}
	r := rows[0]
	if len(r.Words) != 2 {
		t.Fatalf("词表没解析出来：%+v", r.Words)
	}
	if r.Text != "绳索 螺钉" {
		t.Fatalf("Text 应该取第一段并去首尾空白，实际 %q", r.Text)
	}
	if r.Words[0] != words[0] || r.Words[1] != words[1] {
		t.Fatalf("词框/词文本解析错了：%+v", r.Words)
	}
	if r.X != 10 || r.Y != 20 || r.W != 220 || r.H != 12 {
		t.Fatalf("5 列坐标被词表污染了：%+v", r)
	}

	// 畸形：第二段的坐标只有 3 个数 —— 整行回退，Words 必须是 nil。
	bad := "---ROWS---\n" + "10.0\t20.0\t220.0\t12.0\t绳索 螺钉" +
		"\x1eW:10.0,20.0,30.0,12.0\x1f绳索" + "\x1eW:200.0,20.0,30.0\x1f螺钉" + "\n"
	rows = parseOcrRows(bad)
	if len(rows) != 1 {
		t.Fatalf("畸形词表不该丢整行，实际解析出 %d 行", len(rows))
	}
	if rows[0].Words != nil {
		t.Fatalf("畸形词表必须整体回退（Words=nil），实际 %+v", rows[0].Words)
	}
	if want := "绳索 螺钉\x1eW:10.0,20.0,30.0,12.0\x1f绳索\x1eW:200.0,20.0,30.0\x1f螺钉"; rows[0].Text != want {
		t.Fatalf("回退时 Text 必须是第 5 列原文：%q", rows[0].Text)
	}

	// 其他畸形：词文本为空、缺 \x1f、坐标不是数字 —— 一律整体回退。
	for _, tail := range []string{
		"\x1eW:1.0,2.0,3.0,4.0\x1f绳索" + "\x1eW:5.0,6.0,7.0,8.0\x1f",
		"\x1eW:1.0,2.0,3.0,4.0\x1f绳索" + "\x1eW:5.0,6.0,7.0,8.0",
		"\x1eW:1.0,2.0,3.0,4.0\x1f绳索" + "\x1eW:a,6.0,7.0,8.0\x1f螺钉",
		"\x1eW:1.0,2.0,3.0,4.0\x1f绳索" + "\x1eX:5.0,6.0,7.0,8.0\x1f螺钉",
	} {
		rows := parseOcrRows("---ROWS---\n10.0\t20.0\t220.0\t12.0\t绳索 螺钉" + tail + "\n")
		if len(rows) != 1 || rows[0].Words != nil {
			t.Fatalf("畸形词表 %q 没有被整体回退：%+v", tail, rows)
		}
	}

	// 旧 5 列格式：Words 恒为 nil，Text 原样（去首尾空白）。
	rows = parseOcrRows("---ROWS---\n10.0\t20.0\t220.0\t12.0\t  6L23 弹匣  \n")
	if len(rows) != 1 || rows[0].Words != nil || rows[0].Text != "6L23 弹匣" {
		t.Fatalf("旧 5 列格式解析变了：%+v", rows)
	}
	// 只有 1 个词的词表（脚本端 `$words.Count -ge 2` 不会产生，但解析端要能容忍）：
	// 解析成功但只得到 1 个词，后续拆词闸门会拒绝它。
	rows = parseOcrRows("---ROWS---\n10.0\t20.0\t30.0\t12.0\t绳索\x1eW:1.0,2.0,3.0,4.0\x1f绳索\n")
	if len(rows) != 1 || len(rows[0].Words) != 1 || rows[0].Words[0].Text != "绳索" {
		t.Fatalf("单词词表解析不对：%+v", rows)
	}
}

// P2-2：拆词判据。正常并排要拆开；间距不足不拆；含纯数字段整行回退；
// 词数 / 整行长度超限不拆。
func TestPhoneLabelSegments(t *testing.T) {
	// 正常：两段之间 120px 空隙（远大于 max(6, 12*0.8)=9.6）。
	side := ocrRow{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 螺钉", Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	segs := phoneLabelSegments(side)
	if len(segs) != 2 || segs[0] != "绳索" || segs[1] != "螺钉" {
		t.Fatalf("并排标签没拆开：%v", segs)
	}

	// 词顺序被打乱也要按 X 升序切，而不是按数组顺序。
	shuffled := side
	shuffled.Words = []ocrWord{side.Words[1], side.Words[0]}
	segs = phoneLabelSegments(shuffled)
	if len(segs) != 2 || segs[0] != "绳索" || segs[1] != "螺钉" {
		t.Fatalf("词表没按 X 升序排序：%v", segs)
	}

	// 间距不足：空隙 3px（小于 6px 下限，也小于 12*0.8）→ 不拆。
	tight := ocrRow{X: 10, Y: 20, W: 130, H: 12, Text: "绳索螺钉", Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 73, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	if segs := phoneLabelSegments(tight); segs != nil {
		t.Fatalf("间距不足却拆开了：%v", segs)
	}

	// 含纯数字段：空隙够大，但第二段是「54」—— 那是耐久/数量，不是第二个标签。
	numeric := ocrRow{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 54", Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "54"},
	}}
	if segs := phoneLabelSegments(numeric); segs != nil {
		t.Fatalf("含纯数字段必须整行回退：%v", segs)
	}
	// 单字段同理（「绳索 A」里的 A 不足 2 字）。
	short := ocrRow{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 A", Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "A"},
	}}
	if segs := phoneLabelSegments(short); segs != nil {
		t.Fatalf("单字段必须整行回退：%v", segs)
	}

	// 词数超限：13 个词不拆（那是整段句子，不是并排标签）。
	many := ocrRow{X: 10, Y: 20, W: 1000, H: 12, Text: strings.Repeat("绳", 13)}
	for i := 0; i < 13; i++ {
		many.Words = append(many.Words, ocrWord{X: float64(i * 70), Y: 20, W: 60, H: 12, Text: "绳索"})
	}
	if segs := phoneLabelSegments(many); segs != nil {
		t.Fatalf("词数 13 超限却拆开了：%v", segs)
	}
	// 词数 1 也不拆。
	one := ocrRow{X: 10, Y: 20, W: 60, H: 12, Text: "绳索", Words: []ocrWord{{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"}}}
	if segs := phoneLabelSegments(one); segs != nil {
		t.Fatalf("单个词没有可拆的：%v", segs)
	}
	// 整行超过 40 字不拆（长句/描述行）。
	long := ocrRow{X: 10, Y: 20, W: 900, H: 12, Text: strings.Repeat("说", 41), Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	if segs := phoneLabelSegments(long); segs != nil {
		t.Fatalf("整行超 40 字却拆开了：%v", segs)
	}
}

// P2-2：整行认不出时拆词命中；整行能认出时优先整行，不被拆词抢走。
func TestPhoneMatchRowsSplitLabel(t *testing.T) {
	dir := useTempExeFolder(t)
	// 第一轮库里**没有**「绳索 螺钉」这个名字：整行原文必然对不上，只能靠拆词兜底。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			"rope01":  map[string]any{"n": "绳索", "e": "Rope", "c": "其他"},
			"screw01": map[string]any{"n": "螺钉", "e": "Screw", "c": "其他"},
		},
	})

	split := ocrRow{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 螺钉", Words: []ocrWord{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	// 前提：整行确实认不出（否则下面的命中的是整行规则，不是拆词）。
	if idx := loadPhoneItems(); idx == nil || bestPhoneMatchWithSlot(idx, normPhoneName(split.Text), nil, split) != nil {
		t.Fatal("测试前提不成立：整行原文在库里居然认出来了")
	}
	// 拆词命中：两段都是完整物品名 —— 一行仍然只出一件，取第一段。
	got := phoneMatchRows([]ocrRow{split})
	if len(got) != 1 {
		t.Fatalf("拆词兜底应该认出 1 件，实际 %d 件：%+v", len(got), got)
	}
	if got[0].Name != "绳索" {
		t.Fatalf("应该认第一段「绳索」，实际 %q", got[0].Name)
	}
	if got[0].Text != "绳索" {
		t.Fatalf("Text 必须是认出来的那一段原文，实际 %q（整行原文会让排查时误判）", got[0].Text)
	}

	// 整行优先：把整行原文也放进库里，整行规则能认出「绳索 螺钉」，
	// 这时不许拆词抢走（否则会认成「绳索」，把整件名字读残）。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			"rope01":  map[string]any{"n": "绳索", "e": "Rope", "c": "其他"},
			"screw01": map[string]any{"n": "螺钉", "e": "Screw", "c": "其他"},
			"whole01": map[string]any{"n": "绳索 螺钉", "e": "Whole", "c": "其他"},
		},
	})
	idx := loadPhoneItems()
	if idx == nil || bestPhoneMatchWithSlot(idx, normPhoneName(split.Text), nil, split) == nil {
		t.Fatalf("测试前提不成立：整行原文「%s」在库里认不出来", split.Text)
	}
	got = phoneMatchRows([]ocrRow{split})
	if len(got) != 1 {
		t.Fatalf("整行能认出时应该只出 1 件，实际 %d 件：%+v", len(got), got)
	}
	if got[0].ID != "whole01" {
		t.Fatalf("整行能认出时被拆词抢走了：认成 %q（id=%s），want whole01", got[0].Name, got[0].ID)
	}
	if got[0].Text != split.Text {
		t.Fatalf("整行命中时 Text 应是整行原文，实际 %q", got[0].Text)
	}
}
