package main

import "testing"

// 直接喂字节建索引：loadTasks 按路径缓存，同一进程里换模板会拿旧的那份。
func withTaskLib(t *testing.T, body string) *unlockIndex {
	t.Helper()
	idx := loadUnlockIndexRaw([]byte(body))
	if len(idx.tasks) == 0 {
		t.Fatal("夹具没解析出来")
	}
	return idx
}

const unlockFixture = `{"tasks":[
 {"id":"a","name":"起手","trader":"治疗师","level":1},
 {"id":"b","name":"水到渠成","trader":"治疗师","level":5,"prereq":[{"id":"a","name":"起手"}]},
 {"id":"c","name":"还差一条","trader":"治疗师","level":8,"prereq":[{"id":"b","name":"水到渠成"},{"id":"z","name":"别的"}]},
 {"id":"d","name":"两条前置","trader":"收破烂的","level":3,"prereq":[{"id":"a","name":"起手"},{"id":"b","name":"水到渠成"}]}
]}`

func TestUnlockedByReportsReadySuccessors(t *testing.T) {
	idx := withTaskLib(t, unlockFixture)
	if len(idx.next) == 0 {
		t.Fatal("索引为空：tasks.json 没读进来")
	}
	got := idx.unlockedBy([]string{"b"}, map[string]bool{"a": true, "b": true}, nil, 0)
	if len(got) != 1 || got[0].ID != "d" {
		t.Fatalf("应只报 d（c 还差 z），实际 %+v", got)
	}
	if got[0].Level != 3 || got[0].After != "水到渠成" {
		t.Fatalf("字段不对: %+v", got[0])
	}
}

// 同一轮交掉两条前置时，后续任务不能被漏掉：
// 用写回之后的 done 判断会「前置永远齐全」而漏报，用之前的 done 才对。
func TestUnlockedBySameRoundPrereqs(t *testing.T) {
	idx := withTaskLib(t, unlockFixture)
	// done 里只有 a：b 和 d 都是这一轮刚交的，还没写进 done
	got := idx.unlockedBy([]string{"a", "b"}, map[string]bool{"a": true}, map[string]bool{}, 0)
	seen := map[string]bool{}
	for _, u := range got {
		seen[u.ID] = true
	}
	if !seen["d"] {
		t.Fatalf("d 的前置 a/b 都在这一轮完成，应该报解锁: %+v", got)
	}
	if seen["c"] {
		t.Fatalf("c 还缺前置 z，不该报: %+v", got)
	}
}

// 做完的任务不再算「新解锁」；不认得的 id 不能把索引搞崩。
func TestUnlockedBySkipsDoneAndUnknown(t *testing.T) {
	idx := withTaskLib(t, unlockFixture)
	if got := idx.unlockedBy([]string{"b"}, map[string]bool{"a": true, "b": true, "d": true}, nil, 0); len(got) != 0 {
		t.Fatalf("d 已完成，不该再报: %+v", got)
	}
	if got := idx.unlockedBy([]string{"不存在"}, map[string]bool{}, nil, 0); len(got) != 0 {
		t.Fatalf("未知前置不该产出: %+v", got)
	}
}

func TestUnlockedByLimitAndDescribe(t *testing.T) {
	idx := withTaskLib(t, unlockFixture)
	got := idx.unlockedBy([]string{"a"}, map[string]bool{}, nil, 1)
	if len(got) != 1 {
		t.Fatalf("limit 没生效: %d", len(got))
	}
	line := idx.describe(idx.unlockedBy([]string{"a"}, map[string]bool{}, nil, 0))
	if line == "" {
		t.Fatal("describe 应该给出一句话")
	}
}

// tasks.json 的 trader 是字符串；要是哪天被改成对象，这里会立刻炸出来。
func TestUnlockIndexTraderIsString(t *testing.T) {
	idx := withTaskLib(t, unlockFixture)
	if idx.tasks["b"].Trader != "治疗师" {
		t.Fatalf("trader 没解出来: %+v", idx.tasks["b"])
	}
}
