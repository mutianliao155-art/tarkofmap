package phone

import (
	"strings"
	"testing"
	"unicode/utf8"

	"tarkovmap/internal/catalog"
	"tarkovmap/internal/ocr"
	"tarkovmap/internal/quest"
)

// 这组测试锁 phone 域纯函数的边界，不碰磁盘、不读根目录运行态 JSON：
//   - catalog.NormName：OCR 原文 → 库内归一化名的唯一入口（全角数字、中英大小写、
//     标点、空格、被 OCR 认成汉字「一」的连字符）；
//   - ocr.MergeRowScales：1.0 + 2.0 两档 OCR 合并的「±24px 同位置取字数多者」；
//   - JudgeWithCtx：任务需要 / 藏身处需要 / 都不需要三条判定主干。
//
// phone_item_index_test.go 已经从 BuildItems 侧面覆盖了归一化，这里直接对函数本身
// 下断言，补的是它没管到的字符类别与合并顺序。

// TestNormPhoneNameEdges 逐类钉住归一化规则。
func TestNormPhoneNameEdges(t *testing.T) {
	cases := []struct{ in, want, why string }{
		{"车 载 急 救 包", "车载急救包", "空格全部丢掉"},
		{"PR-MK2突击型", "prmk2突击型", "大写降小写、ASCII 之间的连字符丢掉"},
		{"车载急救包 ２", "车载急救包2", "全角数字折成半角（否则整位被滤掉）"},
		{"SanDisk Extreme PRO", "sandiskextremepro", "英文名连空格一起压平"},
		{"6L2·3", "6l23", "间隔号 · 丢掉"},
		{"6L2・3", "6l23", "片假名中点 ・ 丢掉"},
		{"Eagle 弹药（红）", "eagle弹药红", "全角括号不是汉字/字母数字，丢掉"},
		{"一线希望", "一线希望", "汉字「一」不在 ASCII 邻居之间，保留"},
		// 假连字符判断必须在写汉字分支之前：`一` 也在 0x4e00~0x9fff 里，
		// 先写进 builder 再 continue 撤销不了 —— 那是「CR一MK2」多一个字的来源。
		{"CR一MK2", "crmk2", "OCR 把连字符认成「一」、两边都是 ASCII 时丢掉"},
		{"CR一MK2 突击型", "crmk2突击型", "同上，后面还有汉字时也只丢那一个「一」"},
		{"一A", "一a", "「一」左边不是 ASCII，按汉字保留"},
		{"A—B", "ab", "破折号 — 当连字符丢掉"},
		{"A–B", "ab", "短破折号 – 当连字符丢掉"},
		{"A－B", "ab", "全角连字符 － 当连字符丢掉"},
		{"", "", "空串"},
		{"   ", "", "全空格"},
		{"％＃＠", "", "纯标点"},
		{"Salewa 急救包", "salewa急救包", "中英混排"},
	}
	for _, c := range cases {
		got := catalog.NormName(c.in)
		if got != c.want {
			t.Errorf("NormName(%q) = %q，want %q（%s）", c.in, got, c.want, c.why)
		}
		if !utf8.ValidString(got) {
			t.Errorf("NormName(%q) 输出了非法 UTF-8：%q", c.in, got)
		}
	}
}

// TestMergeOCRRowScalesDedupAndOrder 覆盖两档合并的三条规则：
// 同位置（±24px）取归一化字数多的那条、位置不同全留、同字数时保留 1.0 档原样。
//
// 判分函数必须与生产路径同一份（quest.RuneLen(catalog.NormName(s))），
// 否则这里绿了、手机上仍然是另一套结果。
func TestMergeOCRRowScalesDedupAndOrder(t *testing.T) {
	score := func(s string) int { return quest.RuneLen(catalog.NormName(s)) }
	a := []ocr.Row{
		{X: 100, Y: 200, W: 40, H: 12, Text: "6L2ø"},
		{X: 400, Y: 400, W: 30, H: 12, Text: "甲"},
	}
	b := []ocr.Row{
		{X: 110, Y: 210, W: 42, H: 12, Text: "6L23"}, // 与 a[0] 相距 (10,10) → 同位置，字数多，替换
		{X: 600, Y: 600, W: 30, H: 12, Text: "绳索"},   // 远处的新行，保留
		{X: 100, Y: 200, W: 40, H: 12, Text: "6L2"},  // 同位置但字数少，丢掉
	}
	got := ocr.MergeRowScales(a, b, score)
	if len(got) != 3 {
		t.Fatalf("合并后应有 3 行，实际 %d：%+v", len(got), got)
	}
	if got[0].Text != "6L23" {
		t.Errorf("同位置应保留字数多的「6L23」，实际 %q", got[0].Text)
	}
	if got[0].X != 110 || got[0].Y != 210 {
		t.Errorf("替换时要连 2.0 档的坐标一起保留，实际 (%v,%v)", got[0].X, got[0].Y)
	}
	if got[1].Text != "甲" {
		t.Errorf("1.0 档原有行不该被改写，实际 %q", got[1].Text)
	}
	if got[2].Text != "绳索" || got[2].X != 600 {
		t.Errorf("远处的新行要原样追加，实际 %+v", got[2])
	}

	// 边界：dx=dy=24 算同位置（<=24），25 就不算。
	edge := ocr.MergeRowScales(
		[]ocr.Row{{X: 0, Y: 0, Text: "AB"}},
		[]ocr.Row{{X: 24, Y: 24, Text: "ABC"}, {X: 25, Y: 100, Text: "ABCD"}},
		score,
	)
	if len(edge) != 2 {
		t.Fatalf("±24px 内应合并、25px 应保留，实际 %d 行：%+v", len(edge), edge)
	}
	if edge[0].Text != "ABC" || edge[1].Text != "ABCD" {
		t.Errorf("边界合并结果不对：%+v", edge)
	}

	// 同字数时不替换（保留 a 的顺序与坐标，保证同一张图重复跑结果稳定）。
	same := ocr.MergeRowScales(
		[]ocr.Row{{X: 0, Y: 0, Text: "AB "}},
		[]ocr.Row{{X: 5, Y: 5, Text: " AB"}},
		score,
	)
	if len(same) != 1 || same[0].X != 0 || same[0].Text != "AB " {
		t.Errorf("同字数应保留 1.0 档那条，实际 %+v", same)
	}

	// 空输入：不能返回 nil 以外的异常，长度就是 0。
	if out := ocr.MergeRowScales(nil, nil, score); len(out) != 0 {
		t.Errorf("两档都空时应返回空切片，实际 %d 行", len(out))
	}
	// 只有 2.0 档：全部保留（2.0 确实能读到 1.0 漏掉的格子）。
	onlyB := ocr.MergeRowScales(nil, []ocr.Row{{X: 1, Y: 2, Text: "绳索"}, {X: 100, Y: 100, Text: "螺钉"}}, score)
	if len(onlyB) != 2 {
		t.Errorf("只有 2.0 档时应全留，实际 %d 行", len(onlyB))
	}
}

const (
	pureItemTask  = "pure-item-task"
	pureItemFir   = "pure-item-fir"
	pureItemPend  = "pure-item-pend"
	pureItemBoth  = "pure-item-both"
	pureItemDone  = "pure-item-done"
	pureItemHouse = "pure-item-house"
	pureItemNone  = "pure-item-none"
)

// pureJudgeCtx 手搓一份判定上下文：不读 items.json / task-needs / hideout-levels，
// 所有输入都由本文件给定，断言只反映 JudgeWithCtx 的逻辑本身。
func pureJudgeCtx() *JudgeCtx {
	info := func(id, name string) *catalog.ItemInfo {
		return &catalog.ItemInfo{ID: id, Name: name}
	}
	taskInfo := &catalog.ItemInfo{
		ID: pureItemTask, Name: "任务物品", Icon: "/item-icons/task.png",
		Slot: 2, Price: 100000,
	}
	return &JudgeCtx{
		selected: map[string]bool{"t1": true},
		done:     map[string]bool{"t2": true},
		nameOf: map[string]string{
			"t1": "进行中任务", "t2": "已完成任务", "t3": "未接任务",
		},
		byItem: map[string][]string{
			pureItemTask:  {"t1"},
			pureItemFir:   {"t1"},
			pureItemPend:  {"t3"},
			pureItemBoth:  {"t1", "t3"},
			pureItemDone:  {"t2"},
			pureItemHouse: {},
			pureItemNone:  {},
			"ghost-item":  {"t1"}, // byTask 里没有这一条：必须跳过而不是 panic
		},
		byTask: map[string]map[string]*quest.TaskNeedItem{
			"t1": {
				pureItemTask: {ID: pureItemTask, Count: 2},
				pureItemFir:  {ID: pureItemFir, Count: 1, FIR: true},
				pureItemBoth: {ID: pureItemBoth, Count: 3},
			},
			"t2": {
				pureItemDone: {ID: pureItemDone, Count: 1},
			},
			"t3": {
				pureItemPend: {ID: pureItemPend, Count: 5},
				pureItemBoth: {ID: pureItemBoth, Count: 3},
			},
		},
		items: &catalog.ItemIndex{
			ByID: map[string]*catalog.ItemInfo{
				pureItemTask:  taskInfo,
				pureItemFir:   info(pureItemFir, "必交品"),
				pureItemPend:  info(pureItemPend, "未接物品"),
				pureItemBoth:  info(pureItemBoth, "两难物品"),
				pureItemDone:  info(pureItemDone, "已交物品"),
				pureItemHouse: info(pureItemHouse, "藏身处物品"),
				pureItemNone:  info(pureItemNone, "没人要的"),
			},
			// 只放一条无歧义别名，验证「id 查不到时按归一化名回退」。
			Exact: map[string]*catalog.ItemInfo{
				catalog.NormName("任务物品"): taskInfo,
			},
		},
		house: &quest.ItemNeeds{HouseRaw: map[string][]quest.HideoutNeed{
			// 同一设施两级逐级累加：1 级 ×2、3 级 ×5。levels 只建到 1 级，3 级必须被过滤。
			pureItemHouse: {
				{ST: "工作台", Lv: 1, Qty: 2},
				{ST: "工作台", Lv: 3, Qty: 5},
			},
		}},
		levels: map[string]int{"工作台": 1},
	}
}

// TestPhoneJudgeCoreBranches 是判定主干的分支表：
// 进行中任务要 / 未接任务要 / 要 FIR / 已完成任务要 / 藏身处要 / 都不要。
func TestPhoneJudgeCoreBranches(t *testing.T) {
	ctx := pureJudgeCtx()

	// 1) 进行中任务要，且不要求 FIR → 留着交任务。
	task := JudgeWithCtx(ctx, pureItemTask, "")
	if task.Verdict != VerdictKeep || task.Head != "留着交任务" {
		t.Fatalf("进行中任务要的物品应为 keep/留着交任务，实际 %s/%s", task.Verdict, task.Head)
	}
	if len(task.Tasks) != 1 || task.Tasks[0] != "进行中任务 ×2" {
		t.Errorf("要它的任务名与数量不对：%v", task.Tasks)
	}
	if len(task.Reasons) == 0 || !strings.HasPrefix(task.Reasons[0], "进行中任务要：") {
		t.Errorf("第一条理由应是进行中任务要：，实际 %v", task.Reasons)
	}
	if task.FIR {
		t.Error("没人标 FIR 时 row.FIR 必须是 false")
	}
	if task.Price != 100000 || task.Slot != 2 || task.PerSlot != 50000 {
		t.Errorf("价格/格数/每格价不对：price=%d slot=%d perSlot=%d", task.Price, task.Slot, task.PerSlot)
	}
	if last := task.Reasons[len(task.Reasons)-1]; !strings.Contains(last, "PVE 跳蚤 10.0 万") || !strings.Contains(last, "5.0 万") {
		t.Errorf("价格理由不对：%q", last)
	}

	// 2) 任务要 AND FIR → 必交（要战局中找到）。
	fir := JudgeWithCtx(ctx, pureItemFir, "")
	if fir.Verdict != VerdictHand || fir.Head != "必交（要战局中找到）" || !fir.FIR {
		t.Fatalf("FIR 需求应判 hand/必交（要战局中找到），实际 %s/%s fir=%v", fir.Verdict, fir.Head, fir.FIR)
	}

	// 3) 只有未接任务要 → 留着（以后的任务要）。
	pend := JudgeWithCtx(ctx, pureItemPend, "")
	if pend.Verdict != VerdictKeep || pend.Head != "留着（以后的任务要）" {
		t.Fatalf("未接任务要的物品应为 keep/留着（以后的任务要），实际 %s/%s", pend.Verdict, pend.Head)
	}
	if len(pend.Tasks) != 1 || pend.Tasks[0] != "未接任务 ×5" {
		t.Errorf("未接任务的标签不对：%v", pend.Tasks)
	}

	// 4) 同时被进行中与未接任务要 → 进行中优先，不能两边都列。
	both := JudgeWithCtx(ctx, pureItemBoth, "")
	if len(both.Tasks) != 1 || both.Tasks[0] != "进行中任务 ×3" {
		t.Errorf("同时被两种任务要时应只列进行中任务，实际 %v", both.Tasks)
	}
	if both.Head != "留着交任务" {
		t.Errorf("进行中优先时结论应是留着交任务，实际 %s", both.Head)
	}

	// 5) 唯一要它的任务已完成 → 不再算任务需求，降级成可以卖。
	done := JudgeWithCtx(ctx, pureItemDone, "")
	if done.Verdict != VerdictDrop || done.Head != "可以卖" {
		t.Fatalf("任务已完成且别处不要时应为 drop/可以卖，实际 %s/%s", done.Verdict, done.Head)
	}
	if len(done.Tasks) != 0 {
		t.Errorf("已完成任务不该出现在 Tasks 里：%v", done.Tasks)
	}

	// 6) 只有藏身处要（且只算已建到的等级）→ 留着盖藏身处。
	house := JudgeWithCtx(ctx, pureItemHouse, "")
	if house.Verdict != VerdictKeep || house.Head != "留着盖藏身处" {
		t.Fatalf("藏身处要的物品应为 keep/留着盖藏身处，实际 %s/%s", house.Verdict, house.Head)
	}
	wantHouse := "藏身处要 2 件：工作台 1 级 ×2"
	if len(house.Reasons) == 0 || house.Reasons[0] != wantHouse {
		t.Errorf("藏身处理由应只含已建的 1 级、总量 2：%v（want %q）", house.Reasons, wantHouse)
	}

	// 7) 谁都不需要 → 可以卖（名字仍按库里的写法回填）。
	none := JudgeWithCtx(ctx, pureItemNone, "")
	if none.Verdict != VerdictDrop || none.Head != "可以卖" {
		t.Fatalf("没人要的物品应为 drop/可以卖，实际 %s/%s", none.Verdict, none.Head)
	}
	if none.Name != "没人要的" {
		t.Errorf("命中库时应回填库内名字，实际 %q", none.Name)
	}

	// 8) id 为空但名字能命中唯一别名 → 回填 id 并继续走判定。
	byName := JudgeWithCtx(ctx, "", "任 务 物 品")
	if byName.ID != pureItemTask {
		t.Fatalf("按归一化名应回填物品 id %q，实际 %q", pureItemTask, byName.ID)
	}
	if byName.Verdict != VerdictKeep || byName.Head != "留着交任务" {
		t.Errorf("别名命中后应继续走任务判定，实际 %s/%s", byName.Verdict, byName.Head)
	}

	// 9) 查不到 id 也查不到名字 → 不 panic，结论保持「数据里查不到」。
	// 这里**不能**降级成「可以卖」：库里没有这件东西就判不出价格与需求，
	// 「查不到」和「没人要」是两种结论（P1-8）。
	unknown := JudgeWithCtx(ctx, "", "库里没有的东西")
	if unknown.Verdict != VerdictNone || unknown.Head != "数据里查不到" {
		t.Errorf("查不到的东西应保持 none/数据里查不到，实际 %s/%s", unknown.Verdict, unknown.Head)
	}
}
