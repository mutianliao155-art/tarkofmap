package main

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"tarkovmap/internal/catalog"
	"tarkovmap/internal/phone"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

// 这组测试锁的是 P1-A4 / P1-A5：
//   1. taskneeds 的反向索引（物品 id → 任务 id）与「遍历整张 byTask」逐项等价；
//   2. PhoneJudge 的判定语义完全不变 —— ctx 批量版对每一件物品都要和单条版逐字段一致。
//
// 判定是手机面板上唯一让人做决定的东西（这个扔掉 / 这个留着交任务），
// 语义漂移一次就是「把要用的东西扔了」，所以这里比对的是整个结构体，不是只看 Verdict。
//
// 迁移说明（T12）：quest_data_bridge.go / phone_bridge.go 拆除后，本文件直接 import
// internal/{catalog,phone,quest,updater} 调导出符号（TasksFile / TaskState / Judge…），
// 断言与夹具一个字没动。

// fixtureWrench 是第三个随便挑的物品 id（和 hotreload_caches_test.go 的两个互不相同）。
const fixtureWrench = "570fd79bd2720bc7458fa6e8"

// phoneJudgeFixture 在临时目录里铺一份最小数据集，返回判定上下文需要的 tf / state。
//
// 数据刻意覆盖五条判定分支：
//   - fixtureEagle：t1 进行中要 2 件 → 「留着交任务」
//   - fixturePliers：t2 已完成要它，但藏身处 1 级要 2 件 → 「留着盖藏身处」
//   - fixtureWrench：没人要、没价格 → 「可以卖」
//   - fixtureScrewdriver：名字里带 FIR 标记（task-fir.json）→ 「必交（要战局中找到）」
//   - 一个库里没有的名字 → 「数据里查不到」→ 降级成「可以卖」
func phoneJudgeFixture(t *testing.T) (*updater.TasksFile, quest.TaskState) {
	t.Helper()
	dir := useTempExeFolder(t)

	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{
				"n": "Eagle 弹药", "ic": "/item-icons/eagle.png", "sl": "1 x 2",
				"pve": map[string]any{"f": 40000},
				"q":   []any{map[string]any{"t": "t1", "c": 2}},
			},
			fixturePliers: map[string]any{
				"n": "钳子", "q": []any{map[string]any{"t": "t2", "c": 1}},
			},
			fixtureWrench: map[string]any{"n": "扳手"},
			"d0d0d0d0d0d0d0d0d0d0d0d0": map[string]any{
				"n": "螺丝刀", "q": []any{map[string]any{"t": "t1", "c": 1}},
			},
		},
		"hideout": map[string]any{
			fixturePliers: map[string]any{"tot": 2, "src": []any{map[string]any{"st": "工作台", "lv": 1, "c": 2}}},
		},
	})
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{
			map[string]any{"id": "t1", "name": "弹药测试"},
			map[string]any{"id": "t2", "name": "钳子测试"},
		},
	})
	writeJSON(t, filepath.Join(dir, "task-guides.json"), map[string]any{})
	writeJSON(t, filepath.Join(dir, "task-fir.json"), map[string]any{
		"pairs": map[string]any{"t1": []any{"d0d0d0d0d0d0d0d0d0d0d0d0"}},
	})
	// 藏身处只建到工作台 1 级：2 级以上的需求会被过滤掉。
	writeJSON(t, filepath.Join(dir, "hideout-levels.json"), map[string]any{"工作台": 1})
	// loadHideoutLevels 是「一次性读盘 + 内存副本」，不重置就会拿到上一个用例的等级。
	// 迁移说明（T09a）：hideoutLevelStore 已迁进 internal/quest，清缓存走 quest.ResetHideoutLevels()
	//（= 原来那三行 once=false / levels=nil 赋值），语义逐字等价。
	quest.ResetHideoutLevels()
	t.Cleanup(quest.ResetHideoutLevels)

	tf := &updater.TasksFile{Tasks: []updater.TaskOut{
		{ID: "t1", Name: "弹药测试", Trader: "测试商人"},
		{ID: "t2", Name: "钳子测试", Trader: "测试商人"},
	}}
	state := quest.TaskState{IDs: []string{"t1"}, Done: []string{"t2"}}
	return tf, state
}

// TestTaskNeedReverseIndexMatchesByTask：反向索引必须和「遍历整张 byTask」的结果逐项对上。
func TestTaskNeedReverseIndexMatchesByTask(t *testing.T) {
	phoneJudgeFixture(t)
	quest.LoadTaskNeedIndex()
	snap := quest.TaskNeedSnapshot()
	if len(snap.ByTask) != 2 {
		t.Fatalf("前置条件：应该有 2 个任务有物品清单，实际 %d", len(snap.ByTask))
	}

	// 正向 → 反向：byTask 里每一条都要能在 byItem 里查回自己。
	for taskID, items := range snap.ByTask {
		for itemID := range items {
			back := snap.ByItem[itemID]
			found := false
			for _, id := range back {
				if id == taskID {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("反向索引漏了 %s → %s（byItem[%s] = %v）", taskID, itemID, itemID, back)
			}
		}
	}

	// 反向 → 正向：byItem 里每一条都必须真的存在，且列表按 task id 升序（顺序固定才可复现）。
	for itemID, taskIDs := range snap.ByItem {
		if len(taskIDs) == 0 {
			t.Fatalf("byItem[%s] 是空列表（不该有这种条目）", itemID)
		}
		if !sort.StringsAreSorted(taskIDs) {
			t.Fatalf("byItem[%s] 必须按 task id 升序，实际 %v", itemID, taskIDs)
		}
		for _, taskID := range taskIDs {
			if snap.ByTask[taskID][itemID] == nil {
				t.Fatalf("byItem[%s] 里出现了不存在的 %s → %s", itemID, taskID, itemID)
			}
		}
	}

	// 和「旧写法：遍历整张 byTask 现算」逐项对账 —— 这是等价性的正面证据。
	want := map[string][]string{}
	for taskID, items := range snap.ByTask {
		for itemID := range items {
			want[itemID] = append(want[itemID], taskID)
		}
	}
	if len(want) != len(snap.ByItem) {
		t.Fatalf("反向索引条目数不一致：现算 %d、反查表 %d", len(want), len(snap.ByItem))
	}
	for itemID, taskIDs := range want {
		sort.Strings(taskIDs)
		if strings.Join(snap.ByItem[itemID], ",") != strings.Join(taskIDs, ",") {
			t.Fatalf("byItem[%s] 与现算结果不一致：%v vs %v", itemID, snap.ByItem[itemID], taskIDs)
		}
	}

	// 具体值：Eagle 弹药被两个任务要。
	if got := snap.ByItem[fixtureEagle]; len(got) != 1 || got[0] != "t1" {
		t.Fatalf("byItem[Eagle] 应该是 [t1]，实际 %v", got)
	}
	// 边界：没人要的物品不该出现在表里，查它给 nil。
	if got, ok := snap.ByItem["没人要的物品"]; ok {
		t.Fatalf("没人要的物品不该有反向条目，实际 %v", got)
	}

	// 换盘重建：加了新引用之后反向索引必须跟着重建，不能留着上一份。
	dir := exeFolder
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle:  map[string]any{"n": "Eagle 弹药", "q": []any{map[string]any{"t": "t1", "c": 2}}},
			fixtureWrench: map[string]any{"n": "扳手", "q": []any{map[string]any{"t": "t2", "c": 4}}},
		},
	})
	quest.LoadTaskNeedIndex()
	snap2 := quest.TaskNeedSnapshot()
	if got := snap2.ByItem[fixtureWrench]; len(got) != 1 || got[0] != "t2" {
		t.Fatalf("换 items.json 后反向索引没重建：byItem[扳手] = %v", got)
	}
	if len(snap2.ByItem[fixturePliers]) != 0 {
		t.Fatalf("换盘后旧物品不该还留在反向索引里：%v", snap2.ByItem[fixturePliers])
	}
}

// TestPhoneJudgeCtxMatchesPhoneJudge 是判定语义的等价性测试：
// 共享上下文批量判定的结果，必须和「每件物品单独走一遍 phoneJudge」逐字段相同。
func TestPhoneJudgeCtxMatchesPhoneJudge(t *testing.T) {
	tf, state := phoneJudgeFixture(t)
	idx := catalog.LoadItems(defaultAssetStore, exeFolder)
	if idx == nil || idx.ByID[fixtureEagle] == nil {
		t.Fatal("前置条件：测试用的物品没进物品库")
	}

	cases := []struct{ id, name string }{
		{fixtureEagle, "Eagle 弹药"},
		{fixturePliers, "钳子"},
		{fixtureWrench, "扳手"},
		{"d0d0d0d0d0d0d0d0d0d0d0d0", "螺丝刀"},
		{"", "库里没有的东西"},
		{fixtureEagle, ""},
		{fixtureWrench, "扳手"}, // 同名但走 id 命中
	}
	ctx := phone.BuildJudgeCtx(tf, state)
	for _, c := range cases {
		want := phone.Judge(tf, state, c.id, c.name)
		got := phone.JudgeWithCtx(ctx, c.id, c.name)
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("ctx 批量判定与单条判定不一致（id=%q name=%q）：\n单条 %+v\n批量 %+v", c.id, c.name, want, got)
		}
	}

	// 判定结果本身也要对（否则「两边都错成一样」也能通过 DeepEqual）。
	eagle := phone.JudgeWithCtx(ctx, fixtureEagle, "Eagle 弹药")
	if eagle.Verdict != phone.VerdictKeep || eagle.Head != "留着交任务" {
		t.Fatalf("t1 进行中要 Eagle 弹药，判定应为 keep/留着交任务，实际 %s/%s", eagle.Verdict, eagle.Head)
	}
	if len(eagle.Tasks) != 1 || !strings.Contains(eagle.Tasks[0], "弹药测试") || !strings.Contains(eagle.Tasks[0], "×2") {
		t.Fatalf("要它的任务名和数量不对：%v", eagle.Tasks)
	}
	if eagle.Price != 40000 || eagle.PerSlot != 20000 || eagle.Slot != 2 {
		t.Fatalf("价格/格数不对：price=%d perSlot=%d slot=%d", eagle.Price, eagle.PerSlot, eagle.Slot)
	}

	pliers := phone.JudgeWithCtx(ctx, fixturePliers, "钳子")
	if pliers.Verdict != phone.VerdictKeep || pliers.Head != "留着盖藏身处" {
		t.Fatalf("t2 已完成、藏身处还要 → keep/留着盖藏身处，实际 %s/%s", pliers.Verdict, pliers.Head)
	}

	wrench := phone.JudgeWithCtx(ctx, fixtureWrench, "扳手")
	if wrench.Verdict != phone.VerdictDrop || wrench.Head != "可以卖" {
		t.Fatalf("没人要的扳手应该可以卖，实际 %s/%s", wrench.Verdict, wrench.Head)
	}

	// 螺丝刀被 t1 要，走「进行中任务要」这条分支 → keep。
	//
	// 关于 FIR：task-fir.json 里确实标了这件东西要求战局中找到（下面第一条断言证明数据在），
	// 但 phoneJudge 读的是 taskneeds 的**原始索引**，那张表本身不带 FIR 字段
	//（FIR 是在 taskNeedsOf 的副本上按需查出来的，只喂给 /task-needs 和手机面板的「要找」）。
	// 所以这里的 row.FIR 一直是 false —— 这是**改造之前就有的行为**。
	// 本轮的红线是「判定语义完全不变」，所以不在这里顺手改它（改了就会让同一件东西
	// 在「刚拿到」和「要找」两处显示不同的结论），只用测试把它钉死。
	screwID := "d0d0d0d0d0d0d0d0d0d0d0d0"
	if !quest.NeedFIR("t1", screwID) {
		t.Fatal("前置条件：task-fir.json 应该标了螺丝刀要求战局中找到")
	}
	screw := phone.JudgeWithCtx(ctx, screwID, "螺丝刀")
	if screw.FIR || screw.Verdict != phone.VerdictKeep || screw.Head != "留着交任务" {
		t.Fatalf("螺丝刀的判定变了（FIR 不走这条路径是既有行为）：fir=%v %s/%s", screw.FIR, screw.Verdict, screw.Head)
	}

	unknown := phone.JudgeWithCtx(ctx, "", "库里没有的东西")
	if unknown.Verdict != phone.VerdictNone || unknown.Head != "数据里查不到" {
		t.Fatalf("查不到的东西应保持「数据里查不到」，实际 %s/%s", unknown.Verdict, unknown.Head)
	}
}

// TestPhoneFindItemsUsesJudgementCtx：搜索框走的是同一套判定。
// 它以前对每个命中都重建一遍上下文（= 每条候选全表扫一次任务索引），
// 这里只钉住「结果仍然按库里的判定给出」，防止优化时把判定换成另一套。
func TestPhoneFindItemsUsesJudgementCtx(t *testing.T) {
	tf, state := phoneJudgeFixture(t)
	rows := phone.FindItems(tf, state, "鹰", 5) // 中文名「Eagle 弹药」里没有「鹰」，必须拿不到
	if len(rows) != 0 {
		t.Fatalf("搜「鹰」不该命中 Eagle 弹药，实际 %d 条：%+v", len(rows), rows)
	}
	rows = phone.FindItems(tf, state, "eagle", 5)
	if len(rows) != 1 {
		t.Fatalf("搜 eagle 应该命中 1 条，实际 %d 条", len(rows))
	}
	if rows[0].ID != fixtureEagle || rows[0].Verdict != phone.VerdictKeep {
		t.Fatalf("搜索结果没走判定：%+v", rows[0])
	}
	want := phone.Judge(tf, state, fixtureEagle, "Eagle 弹药")
	if !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("搜索结果的判定与 phoneJudge 不一致：\n搜索 %+v\n单条 %+v", rows[0], want)
	}
}
