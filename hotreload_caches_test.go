package main

// 这批测试锁的是 P1-B1：所有「进程内数据索引」都必须能跟着磁盘文件热替换，
// 而不是被 sync.Once 钉死在启动那一刻。全部在 t.TempDir() 里跑，不碰根目录的真实 JSON。
//
// 判据刻意选「换盘之后再读一次」，而不是「两个指针不一样」——
// 后者即使缓存没失效也可能因为实现细节而通过，前者直接对应玩家看到的数据。
//
// 迁移说明（T09a）：itemNeedIndex 已随 itemneeds.go 迁进 internal/quest。本文件原先直接
// 摸 itemNeedIndex.idx/rows/stamp 来清缓存与读指纹，现在只能走子包给的两个入口：
// quest.ResetItemNeeds()（清）与 quest.ItemNeedsStamp()（读）。语义逐字等价 ——
// 前者就是「idx/rows/stamp = nil/nil/""」，后者就是「读 stamp」。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"tarkovmap/internal/quest"
)

// useTempExeFolder 把 exeFolder 指到临时目录。
// 加载器是「磁盘优先、embed 兜底」：临时目录里没放的文件会自动落回二进制里的内置数据，
// 所以这里既不会读到、也不会写到根目录的覆盖层。
//
// 迁移说明（T12）：quest_bridge.go 拆除后，loadItemNeeds / loadItemNeedRows /
// loadTaskFIR / needFIR / firTaskNames / taskNeedsOf 一律改成 quest.* 导出符号。
func useTempExeFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	t.Cleanup(func() { exeFolder = old })
	return dir
}

// writeJSON 把一份结构体写进临时目录（夹具用）。
// 它本来定义在根目录 itemneeds_test.go 里，那份已随 itemneeds.go 迁进 internal/quest；
// 这里留一份给根目录仍在用的几个用例（hotreload / contract / etag / phone_snap）。
func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	fixtureEagle  = "5d6fc78386f77449d825f9dc" // 随便挑的两个真实物品 id，和根目录数据无关
	fixturePliers = "590c2b4386f77425357b6123"
)

// TestItemNeedsHotReload：items.json 换掉之后 /item-needs 的画像必须立刻是新的。
//
// 以前 itemNeedIndex 是 sync.Once：整个进程只建一次。改数据只能重启 exe，
// 而且重启前页面上一直是旧的数量 —— 用户会觉得「更新数据按钮没反应」。
func TestItemNeedsHotReload(t *testing.T) {
	dir := useTempExeFolder(t)
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{
			map[string]any{"id": "t1", "name": "弹药测试"},
			map[string]any{"id": "t2", "name": "钳子测试"},
		},
	})
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{"n": "Eagle 弹药", "q": []any{
				map[string]any{"t": "t1", "c": 2},
			}},
		},
	})

	quest.LoadItemNeeds(dir)
	first := quest.LoadItemNeedRows()
	if len(first) != 1 {
		t.Fatalf("前置条件：第一次应只有 1 条需求，实际 %d", len(first))
	}
	if len(first[0].Task) != 1 || first[0].Task[0] != "弹药测试 ×2" {
		t.Fatalf("第一次的任务引用不对：%v", first[0].Task)
	}

	// 换盘：数量 2 → 5，并多一件「钳子」（模拟 /update-data 或手工改 JSON）。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{"n": "Eagle 弹药", "q": []any{
				map[string]any{"t": "t1", "c": 5},
			}},
			fixturePliers: map[string]any{"n": "钳子", "q": []any{
				map[string]any{"t": "t2", "c": 1},
			}},
		},
	})

	quest.LoadItemNeeds(dir)
	second := quest.LoadItemNeedRows()
	if len(second) != 2 {
		t.Fatalf("换了 items.json 之后应该变成 2 条需求，实际 %d（索引没重建 = 仍被一次性缓存锁死）", len(second))
	}
	var gotEagle, gotPliers bool
	for _, r := range second {
		switch r.ID {
		case fixtureEagle:
			gotEagle = true
			if len(r.Task) != 1 || r.Task[0] != "弹药测试 ×5" {
				t.Fatalf("数量没跟着磁盘更新：%v", r.Task)
			}
		case fixturePliers:
			gotPliers = true
			if len(r.Task) != 1 || r.Task[0] != "钳子测试" {
				t.Fatalf("新物品的任务引用不对：%v", r.Task)
			}
		}
	}
	if !gotEagle || !gotPliers {
		t.Fatalf("缺物品：eagle=%v pliers=%v", gotEagle, gotPliers)
	}
}

// TestItemNeedsFailureNotCached 是 P1-11 本身：构建失败（一件物品都没解出来）时
// **不许把失败态写进缓存**，文件恢复正常后下一次请求必须能自己补上。
//
// 真实现场：启动瞬间 /update-data 正把 items.json 重写成截断的中间态，
// 这一次构建出 0 条，sync.Once 把它钉死一整局 —— 物价页整页没有需求，日志里只有一行 0 rows。
func TestItemNeedsFailureNotCached(t *testing.T) {
	dir := useTempExeFolder(t)
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{map[string]any{"id": "t1", "name": "弹药测试"}},
	})
	// 能解析、但一件物品都没有：这就是「读到一半」的样子。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{"items": map[string]any{}})

	// 清掉别的用例可能留下的成功索引，单独验这一条。
	quest.ResetItemNeeds()
	t.Cleanup(func() {
		// 不留临时目录的索引给后面的用例（stamp 判重会自己纠正，这里只是干净）。
		quest.ResetItemNeeds()
	})

	quest.LoadItemNeeds(dir)
	if rows := quest.LoadItemNeedRows(); len(rows) != 0 {
		t.Fatalf("空 items.json 时不该有需求，实际 %d 条", len(rows))
	}
	if stamp := quest.ItemNeedsStamp(); stamp != "" {
		t.Fatal("构建失败不该写 stamp 缓存（写进去就是一整局空需求，P1-11）")
	}

	// 文件恢复正常：不重启也要能拿到需求。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{"n": "Eagle 弹药", "q": []any{
				map[string]any{"t": "t1", "c": 3},
			}},
		},
	})
	quest.LoadItemNeeds(dir)
	rows := quest.LoadItemNeedRows()
	if len(rows) != 1 {
		t.Fatalf("文件恢复后应该建出 1 条需求（证明失败态没被锁死），实际 %d", len(rows))
	}
	if len(rows[0].Task) != 1 || rows[0].Task[0] != "弹药测试 ×3" {
		t.Fatalf("恢复后的引用不对：%v", rows[0].Task)
	}
}

// TestTaskNeedsHotReload：/task-needs 的索引依赖 items.json + tasks.json + task-guides.json
// 三份文件，任何一份换了都要重建。
func TestTaskNeedsHotReload(t *testing.T) {
	dir := useTempExeFolder(t)
	writeJSON(t, filepath.Join(dir, "task-guides.json"), map[string]any{})
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{map[string]any{"id": "t1", "name": "弹药测试"}},
	})
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{"n": "Eagle 弹药", "q": []any{
				map[string]any{"t": "t1", "c": 2},
			}},
		},
	})

	set := quest.TaskNeedsOf("t1", "弹药测试")
	if !set.Known {
		t.Fatal("前置条件：t1 应该有物品清单")
	}
	if len(set.Items) != 1 || set.Items[0].Name != "Eagle 弹药" || set.Items[0].Count != 2 {
		t.Fatalf("第一次的清单不对：%+v", set.Items)
	}

	// 换盘：数量 2 → 7，同一任务再多要一件钳子。
	writeJSON(t, filepath.Join(dir, "items.json"), map[string]any{
		"items": map[string]any{
			fixtureEagle: map[string]any{"n": "Eagle 弹药", "q": []any{
				map[string]any{"t": "t1", "c": 7},
			}},
			fixturePliers: map[string]any{"n": "钳子", "q": []any{
				map[string]any{"t": "t1", "c": 1},
			}},
		},
	})

	set = quest.TaskNeedsOf("t1", "弹药测试")
	if len(set.Items) != 2 {
		t.Fatalf("换了 items.json 之后 t1 应该有 2 件物品，实际 %d（索引没重建）", len(set.Items))
	}
	counts := map[string]int{}
	for _, it := range set.Items {
		counts[it.ID] = it.Count
	}
	if counts[fixtureEagle] != 7 {
		t.Fatalf("Eagle 弹药 数量应为 7，实际 %d", counts[fixtureEagle])
	}
	if counts[fixturePliers] != 1 {
		t.Fatalf("钳子 应该出现在清单里（q 的 c=1），实际 %v", counts)
	}
}

// TestTaskFIRHotReload：task-fir.json 换掉之后 FIR 判定必须跟上。
// 换数据（/update-data 会重写这份）之后新任务拿不到 FIR 标，玩家会把买来的东西
// 带去交任务、然后交不上 —— 这类静默错误比报错更贵。
func TestTaskFIRHotReload(t *testing.T) {
	dir := useTempExeFolder(t)
	writeJSON(t, filepath.Join(dir, "tasks.json"), map[string]any{
		"tasks": []any{map[string]any{"id": "t1", "name": "弹药测试"}},
	})
	writeJSON(t, filepath.Join(dir, "task-fir.json"), map[string]any{
		"pairs": map[string]any{"t1": []any{fixtureEagle}},
	})

	quest.LoadTaskFIR()
	if !quest.NeedFIR("t1", fixtureEagle) {
		t.Fatal("前置条件：t1 的 Eagle 弹药应该要求战局中找到")
	}
	if quest.NeedFIR("t1", fixturePliers) {
		t.Fatal("前置条件：t1 的钳子不该要求战局中找到")
	}

	// 换盘：FIR 从 Eagle 改成钳子。
	writeJSON(t, filepath.Join(dir, "task-fir.json"), map[string]any{
		"pairs": map[string]any{"t1": []any{fixturePliers}},
	})

	quest.LoadTaskFIR()
	if !quest.NeedFIR("t1", fixturePliers) {
		t.Fatal("换了 task-fir.json 之后钳子应要求 FIR（判定表没重建 = 仍被一次性缓存锁死）")
	}
	if quest.NeedFIR("t1", fixtureEagle) {
		t.Fatal("换盘后 Eagle 弹药不该再要求 FIR")
	}
	names := quest.FIRTaskNames(fixturePliers, 4)
	if len(names) != 1 || names[0] != "弹药测试" {
		t.Fatalf("任务名没跟着 tasks.json 翻出来：%v", names)
	}
}
