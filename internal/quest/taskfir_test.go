package quest

import (
	"testing"
)

// 这批断言锁的是 task-fir.json 的口径：它是外部数据，改了文件名/结构会让 FIR 标记
// 静默失效（前端只是不显示那个标，不报错）。所以至少钉住「能读出来」和「Salewa 要 FIR」。
//
// 数据是仓库根目录那份（TestMain 把 AppDirProvider 指到 "../.."），不是夹具 ——
// 迁移前根目录单测读的也是这一份。

func TestTaskFIRLoaded(t *testing.T) {
	LoadTaskFIR()
	tasks, pairs, items := FIRStats()
	if tasks == 0 {
		t.Fatal("task-fir.json 没读出来（tasks=0），FIR 标记会整体失效")
	}
	if pairs == 0 {
		t.Fatal("task-fir.json 读到了但没有 (任务,物品) 对")
	}
	t.Logf("FIR: %d 个任务 / %d 对 / %d 个物品", tasks, pairs, items)
}

func TestNeedFIRSalewa(t *testing.T) {
	// Salewa 在「急救措施」等四个任务里都要求战局中找到（实测 tarkov.dev regular+pve）。
	const salewa = "544fb45d4bdc2dee738b4568"
	LoadTaskFIR()
	if !needFIRInTable(salewa) {
		t.Fatal("Salewa 应该有 FIR 需求，但 byItem 里没有")
	}
	t.Logf("Salewa FIR 任务: %v", FIRTaskNames(salewa, 4))
	found := false
	for tid := range taskFIRStore.byTask {
		if taskFIRStore.byTask[tid][salewa] {
			found = true
			if !NeedFIR(tid, salewa) {
				t.Fatalf("NeedFIR(%s, salewa) 应为 true", tid)
			}
			break
		}
	}
	if !found {
		t.Fatal("没有任何任务对 Salewa 要 FIR")
	}
}

// needFIRInTable 是「byItem 里有这个物品」的只读判据（不碰缓存字段）。
func needFIRInTable(itemID string) bool {
	_, list := FIRForItem(itemID)
	return len(list) > 0
}

func TestNeedFIRNegative(t *testing.T) {
	LoadTaskFIR()
	if NeedFIR("", "544fb45d4bdc2dee738b4568") {
		t.Fatal("空任务 id 应为 false")
	}
	if NeedFIR("5c10c8fd86f7743d7d5db7a9", "") {
		t.Fatal("空物品 id 应为 false")
	}
	if NeedFIR("deadbeefdeadbeefdeadbeef", "544fb45d4bdc2dee738b4568") {
		t.Fatal("不存在的任务应为 false")
	}
}

func TestTaskNeedsCarriesFIR(t *testing.T) {
	// 「急救措施」的 Salewa 那条必须带 fir:true（前端靠它加「需战局中找到」）。
	LoadTaskFIR()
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
	set := TaskNeedsOf(tid, "")
	got := false
	for _, it := range set.Items {
		if it.ID == "544fb45d4bdc2dee738b4568" {
			got = true
			if !it.FIR {
				t.Fatalf("TaskNeedsOf(%s) 里 Salewa 的 FIR 应为 true，实际 false", tid)
			}
		}
	}
	if !got {
		t.Fatalf("TaskNeedsOf(%s) 里没有 Salewa 这一条（任务物品清单没建起来）", tid)
	}
}

// FIRForItem 的 null 契约：没有任务要的时候第二返回值必须 nil，不是空切片。
// /task-fir?item= 的 `"tasks":null` 就靠这条形状（前端对 null 与 [] 处理不一定一样）。
func TestFIRForItemNullWhenUnwanted(t *testing.T) {
	LoadTaskFIR()
	fir, list := FIRForItem("这不是任何物品的 id")
	if fir || list != nil {
		t.Fatalf("没人要的物品应返回 (false, nil)，实际 (%v, %v)", fir, list)
	}
}
