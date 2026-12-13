package quest

// 代次（prestige）与来源账本的单元测试。
// 这一层的价值全在「该删的删、不该删的不动」，所以每条规则都单独钉一个用例。

import (
	"testing"
	"time"
)

// 首次启用：老文件里什么都没有，应当记下 cutoff（用读到的最近一次登录），不动进度。
func TestPlanQuestGenUpgrade(t *testing.T) {
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.Local)
	samples := []profileSample{
		{At: "2026-12-02 22:00:00", Profile: "aaaaaaaaaaaaaaaaaaaaaaaa"},
		{At: "2026-12-02 23:00:01", Profile: "aaaaaaaaaaaaaaaaaaaaaaaa"},
	}
	plan := planQuestGen(QuestGenState{}, samples, now)
	if plan.Action != "upgrade" {
		t.Fatalf("action = %q, want upgrade", plan.Action)
	}
	if plan.Cutoff != "2026-12-02 23:00:01" {
		t.Fatalf("cutoff = %q, want 最近一次登录", plan.Cutoff)
	}
	if plan.State.Profile != "aaaaaaaaaaaaaaaaaaaaaaaa" || plan.State.Gen != 0 {
		t.Fatalf("state = %+v", plan.State)
	}
}

// 没有 ProfileId（老版本日志）时，仍有 ProfileId 的分支不能把 cutoff 丢成空。
func TestPlanQuestGenUpgradeNoProfile(t *testing.T) {
	now := time.Date(2026, 12, 3, 1, 0, 0, 0, time.Local)
	plan := planQuestGen(QuestGenState{}, nil, now)
	if plan.Action != "upgrade" || plan.Cutoff != "2026-12-03 01:00:00" {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.State.Profile != "" {
		t.Fatalf("无档案时不该编一个：%+v", plan.State)
	}
}

// 已经启用过、档案没变：什么都不做，cutoff 也不能被覆盖。
func TestPlanQuestGenSteady(t *testing.T) {
	st := QuestGenState{Profile: "aaaaaaaaaaaaaaaaaaaaaaaa", Gen: 0, Cutoff: "2026-12-01 00:00:00"}
	samples := []profileSample{{At: "2026-12-02 23:00:01", Profile: "aaaaaaaaaaaaaaaaaaaaaaaa"}}
	plan := planQuestGen(st, samples, time.Now())
	if plan.Action != "sweep" {
		t.Fatalf("action = %q, want sweep（档没变，但每轮仍要按 cutoff 复核）", plan.Action)
	}
	// sweep 不能动 cutoff / 档案，否则每次轮询都在重写状态文件。
	if plan.Cutoff != st.Cutoff || plan.State.Cutoff != st.Cutoff || plan.State.Profile != st.Profile {
		t.Fatalf("sweep 改了状态：%+v", plan)
	}
}

// 换了档案：抬 cutoff 到最近一次登录，并要求清理旧代日志结论。
func TestPlanQuestGenProfileSwitch(t *testing.T) {
	st := QuestGenState{Profile: "aaaaaaaaaaaaaaaaaaaaaaaa", Gen: 0, Cutoff: "2026-12-01 00:00:00"}
	samples := []profileSample{{At: "2026-12-03 00:30:00", Profile: "bbbbbbbbbbbbbbbbbbbbbbbb"}}
	plan := planQuestGen(st, samples, time.Now())
	if plan.Action != "reset" {
		t.Fatalf("action = %q, want reset", plan.Action)
	}
	if plan.Cutoff != "2026-12-03 00:30:00" || plan.State.Profile != "bbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("plan = %+v", plan)
	}
}

// dropStaleGen 的核心规则：日志/前置推理写的旧代条目摘掉，
// 手动的、截图的、来源不明的、以及 cutoff 之后重新写的，一个都不能动。
func TestDropStaleGenKeepsManualAndShot(t *testing.T) {
	cutoff := "2026-12-02 23:00:00"
	state := TaskState{
		IDs:  []string{"aaaaaaaaaaaaaaaaaaaaaa01", "aaaaaaaaaaaaaaaaaaaaaa02"},
		Done: []string{"aaaaaaaaaaaaaaaaaaaaaa03", "aaaaaaaaaaaaaaaaaaaaaa04", "aaaaaaaaaaaaaaaaaaaaaa05", "aaaaaaaaaaaaaaaaaaaaaa06"},
		Sources: map[string]string{
			"aaaaaaaaaaaaaaaaaaaaaa01": SrcLog,    // 旧代日志 → 摘（进行中）
			"aaaaaaaaaaaaaaaaaaaaaa02": SrcManual, // 手动 → 留
			"aaaaaaaaaaaaaaaaaaaaaa03": SrcLog,    // 旧代日志 → 摘
			"aaaaaaaaaaaaaaaaaaaaaa04": SrcShot,   // 截图 → 留
			"aaaaaaaaaaaaaaaaaaaaaa05": SrcPrereq, // 旧代推理 → 摘
			// 06 没有来源记录 → 留（说不清就不删）
		},
		Gens: map[string]int{
			"aaaaaaaaaaaaaaaaaaaaaa01": GenUnknown,
			"aaaaaaaaaaaaaaaaaaaaaa02": 0,
			"aaaaaaaaaaaaaaaaaaaaaa03": GenUnknown,
			"aaaaaaaaaaaaaaaaaaaaaa04": 0,
			"aaaaaaaaaaaaaaaaaaaaaa05": GenUnknown,
		},
		At: map[string]string{
			"aaaaaaaaaaaaaaaaaaaaaa03": "2026-12-01 10:00:00", // 早于 cutoff
		},
	}
	gone := dropStaleGen(&state, cutoff)
	wantGone := map[string]bool{
		"aaaaaaaaaaaaaaaaaaaaaa01": true,
		"aaaaaaaaaaaaaaaaaaaaaa03": true,
		"aaaaaaaaaaaaaaaaaaaaaa05": true,
	}
	if len(gone) != len(wantGone) {
		t.Fatalf("gone = %v, want %d 条", gone, len(wantGone))
	}
	for _, id := range gone {
		if !wantGone[id] {
			t.Fatalf("不该摘 %s", id)
		}
	}
	keep := func(list []string, id string) bool {
		for _, v := range list {
			if v == id {
				return true
			}
		}
		return false
	}
	// 02 是「进行中」那条，要在 IDs 里找；04/06 在 done 里。
	if !keep(state.IDs, "aaaaaaaaaaaaaaaaaaaaaa02") {
		t.Fatalf("02 应该保留在进行中，ids = %v", state.IDs)
	}
	for _, id := range []string{"aaaaaaaaaaaaaaaaaaaaaa04", "aaaaaaaaaaaaaaaaaaaaaa06"} {
		if !keep(state.Done, id) {
			t.Fatalf("%s 应该保留，done = %v", id, state.Done)
		}
	}
	if keep(state.Done, "aaaaaaaaaaaaaaaaaaaaaa03") {
		t.Fatal("旧代日志条目没被摘掉")
	}
	// 摘掉的条目，账本也要一起清掉，别留下孤儿。
	if _, ok := state.Sources["aaaaaaaaaaaaaaaaaaaaaa03"]; ok {
		t.Fatal("sources 没跟着清")
	}
}

// cutoff 之后重新写的日志条目算本代，必须保留（转生后玩家又交了一遍）。
func TestDropStaleGenKeepsNewer(t *testing.T) {
	state := TaskState{
		Done:    []string{"aaaaaaaaaaaaaaaaaaaaaa07"},
		Sources: map[string]string{"aaaaaaaaaaaaaaaaaaaaaa07": SrcLog},
		Gens:    map[string]int{"aaaaaaaaaaaaaaaaaaaaaa07": GenUnknown},
		At:      map[string]string{"aaaaaaaaaaaaaaaaaaaaaa07": "2026-12-03 09:00:00"},
	}
	if gone := dropStaleGen(&state, "2026-12-02 23:00:00"); len(gone) != 0 {
		t.Fatalf("不该摘：%v", gone)
	}
}

// cutoff 为空（还没启用代次）时一律不动 —— 老用户第一次升级不能被凭空截断。
func TestDropStaleGenNoCutoff(t *testing.T) {
	state := TaskState{
		Done:    []string{"aaaaaaaaaaaaaaaaaaaaaa08"},
		Sources: map[string]string{"aaaaaaaaaaaaaaaaaaaaaa08": SrcLog},
	}
	if gone := dropStaleGen(&state, ""); len(gone) != 0 {
		t.Fatalf("cutoff 空时不该摘：%v", gone)
	}
}

// 事件过滤：cutoff 之前的事件不进进度。
func TestQuestFilterByCutoff(t *testing.T) {
	events := []QuestEvent{
		{ID: "aaaaaaaaaaaaaaaaaaaaaa09", Kind: questDone, Time: "2026-11-30 23:41:08"},
		{ID: "aaaaaaaaaaaaaaaaaaaaaa10", Kind: questDone, Time: "2026-12-02 23:41:08"},
		{ID: "aaaaaaaaaaaaaaaaaaaaaa11", Kind: questDone, Time: ""},
	}
	got := questFilterByCutoff(events, "2026-12-01 00:00:00")
	if len(got) != 2 {
		t.Fatalf("got %d 条，want 2（11-30 那条要丢掉，没时间的保留）", len(got))
	}
	if got[0].ID != "aaaaaaaaaaaaaaaaaaaaaa10" || got[1].ID != "aaaaaaaaaaaaaaaaaaaaaa11" {
		t.Fatalf("顺序/内容不对：%+v", got)
	}
}

// markSource 不能把手动/截图降级成日志。
func TestMarkSourceDoesNotDowngrade(t *testing.T) {
	state := TaskState{}
	MarkSource(&state, "aaaaaaaaaaaaaaaaaaaaaa12", SrcManual, "2026-12-03 00:00:00")
	MarkSource(&state, "aaaaaaaaaaaaaaaaaaaaaa12", SrcLog, "2026-12-03 01:00:00")
	if state.Sources["aaaaaaaaaaaaaaaaaaaaaa12"] != SrcManual {
		t.Fatalf("手动的被日志覆盖了：%v", state.Sources)
	}

	// 日志同步这一刻写进去的结论，来源是明确的 → 必须标 log。
	state2 := TaskState{}
	MarkSource(&state2, "aaaaaaaaaaaaaaaaaaaaaa13", SrcLog, "2026-12-03 01:00:00")
	if state2.Sources["aaaaaaaaaaaaaaaaaaaaaa13"] != SrcLog {
		t.Fatalf("日志写进来的没标 log：%v", state2.Sources)
	}
	if state2.At["aaaaaaaaaaaaaaaaaaaaaa13"] != "2026-12-03 01:00:00" {
		t.Fatalf("时刻没记上：%v", state2.At)
	}
	// 而「回填」只能补说不清的老数据，不能把已有的 manual 改掉。
	state3 := TaskState{Sources: map[string]string{"aaaaaaaaaaaaaaaaaaaaaa14": SrcManual}}
	backfillSource(&state3, "aaaaaaaaaaaaaaaaaaaaaa14", SrcLog, "2026-12-03 01:00:00")
	if state3.Sources["aaaaaaaaaaaaaaaaaaaaaa14"] != SrcManual {
		t.Fatalf("回填把手动标记改了：%v", state3.Sources)
	}
}
