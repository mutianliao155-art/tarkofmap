package main

import (
	"testing"
)

// 这批断言锁的是 task-fir.json 的口径：它是外部数据，改了文件名/结构会让 FIR 标记
// 静默失效（前端只是不显示那个标，不报错）。所以至少钉住「能读出来」和「Salewa 要 FIR」。

func TestTaskFIRLoaded(t *testing.T) {
	loadTaskFIR()
	if taskFIRStore.tasks == 0 {
		t.Fatal("task-fir.json 没读出来（tasks=0），FIR 标记会整体失效")
	}
	if taskFIRStore.pairs == 0 {
		t.Fatal("task-fir.json 读到了但没有 (任务,物品) 对")
	}
	t.Logf("FIR: %d 个任务 / %d 对 / %d 个物品", taskFIRStore.tasks, taskFIRStore.pairs, len(taskFIRStore.byItem))
}

func TestNeedFIRSalewa(t *testing.T) {
	// Salewa 在「急救措施」等四个任务里都要求战局中找到（实测 tarkov.dev regular+pve）。
	const salewa = "544fb45d4bdc2dee738b4568"
	const firstAid = "5c10c8fd86f7743d7d5db7a9" // 随便一个：只要 needFIR 对 Salewa 在某任务为 true
	_ = firstAid
	loadTaskFIR()
	if len(taskFIRStore.byItem[salewa]) == 0 {
		t.Fatal("Salewa 应该有 FIR 需求，但 byItem 里没有")
	}
	t.Logf("Salewa FIR 任务: %v", firTaskNames(salewa, 4))
	found := false
	for tid := range taskFIRStore.byTask {
		if taskFIRStore.byTask[tid][salewa] {
			found = true
			if !needFIR(tid, salewa) {
				t.Fatalf("needFIR(%s, salewa) 应为 true", tid)
			}
			break
		}
	}
	if !found {
		t.Fatal("没有任何任务对 Salewa 要 FIR")
	}
}

func TestNeedFIRNegative(t *testing.T) {
	loadTaskFIR()
	if needFIR("", "544fb45d4bdc2dee738b4568") {
		t.Fatal("空任务 id 应为 false")
	}
	if needFIR("5c10c8fd86f7743d7d5db7a9", "") {
		t.Fatal("空物品 id 应为 false")
	}
	if needFIR("deadbeefdeadbeefdeadbeef", "544fb45d4bdc2dee738b4568") {
		t.Fatal("不存在的任务应为 false")
	}
}

func TestTaskNeedsCarriesFIR(t *testing.T) {
	// 「急救措施」的 Salewa 那条必须带 fir:true（前端靠它加「需战局中找到」）。
	loadTaskFIR()
	var tid string
	for id, m := range taskFIRStore.byTask {
		if m["544fb45d4bdc2dee738b4568"] {
			tid = id
			break
		}
	}
	if tid == "" {
		t.Skip("数据里没有对 Salewa 要 FIR 的任务")
	}
	set := taskNeedsOf(tid, "")
	got := false
	for _, it := range set.Items {
		if it.ID == "544fb45d4bdc2dee738b4568" {
			got = true
			if !it.FIR {
				t.Fatalf("taskNeedsOf(%s) 里 Salewa 的 FIR 应为 true，实际 false", tid)
			}
		}
	}
	if !got {
		t.Fatalf("taskNeedsOf(%s) 里没有 Salewa 这一条（任务物品清单没建起来）", tid)
	}
}
