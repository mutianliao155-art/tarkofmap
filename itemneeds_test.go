package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 真数据：items.json + tasks.json 都在项目根（磁盘优先），索引应该建出几千条。
func TestItemNeedsRealData(t *testing.T) {
	if _, err := os.Stat("items.json"); err != nil {
		t.Skip("没有 items.json")
	}
	rows := (&itemNeeds{}).build(".")
	if len(rows) < 500 {
		t.Fatalf("有需求的物品只有 %d 个，太少了（items.json 应该能撑起几千条）", len(rows))
	}
	for _, r := range rows[:5] {
		t.Logf("score=%d %s(%s) task=%v barter=%v craft=%v usedIn=%v",
			r.Score, r.Name, r.ID, r.Task, r.Barter, r.Craft, r.UsedIn)
	}
	if len(rows[0].Task)+len(rows[0].Barter)+len(rows[0].Craft)+len(rows[0].UsedIn) == 0 {
		t.Fatalf("排最前的物品一条需求都没有: %+v", rows[0])
	}
}

// 夹具：一个任务点名要某物品，索引必须把它挂到这个物品 id 上。
func TestItemNeedsTaskMatch(t *testing.T) {
	dir := t.TempDir()
	items := map[string]any{
		"items": map[string]any{
			"5d6fc78386f77449d825f9dc": map[string]any{"n": "Eagle 弹药", "e": "Eagle ammo", "s": "Eagle"},
			"590c2b4386f77425357b6123": map[string]any{"n": "钳子", "e": "Pliers", "s": "Pliers"},
		},
		"barters": []any{
			map[string]any{"r": "590c2b4386f77425357b6123", "rn": "钳子", "m": []any{
				map[string]any{"i": "5d6fc78386f77449d825f9dc", "n": "Eagle 弹药", "c": 2, "u": 100},
			}, "t": "Mechanic", "ll": "LL1"},
		},
		"crafts": []any{},
	}
	tasks := map[string]any{
		"tasks": []any{
			map[string]any{"id": "t1", "name": "弹药测试", "trader": "机械师", "objectives": []any{
				map[string]any{"type": "findItem", "desc": "在宿舍里找到 2 个 Eagle 弹药 交给机械师"},
				map[string]any{"type": "visit", "desc": "去机库看看"},
			}},
		},
	}
	writeJSON(t, filepath.Join(dir, "items.json"), items)
	writeJSON(t, filepath.Join(dir, "tasks.json"), tasks)

	idx := &itemNeeds{
		Names:    map[string]string{},
		TaskRefs: map[string][]string{},
		Hideout:  map[string][]string{},
		Barter:   map[string][]string{},
		Craft:    map[string][]string{},
		UsedIn:   map[string][]string{},
	}
	rows := idx.build(dir)
	var eagle bool
	for _, r := range rows {
		if r.ID == "5d6fc78386f77449d825f9dc" {
			eagle = true
			if len(r.Task) == 0 {
				t.Fatalf("Eagle 弹药 应该挂上任务需求: %+v", r)
			}
			if len(r.UsedIn) == 0 {
				t.Fatalf("Eagle 弹药 是换钳子的材料，UsedIn 应该有: %+v", r)
			}
		}
	}
	if !eagle {
		t.Fatalf("Eagle 弹药 没进索引：%+v", rows)
	}
}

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
