package quest

// 日志同步写盘的三条回归（P0-3 / P0-4）：
//  1. 老文件（还没有 sources / gens / at 账本）走失败事件不能 panic —— 以前是裸赋值 nil map；
//  2. 写盘失败时事件不能被「内存里已报过」吞掉 —— 以前 seen 在写盘之前就提交了；
//  3. 5 个写者共用 mutateTaskState 时不能互相盖掉（并发加任务，一个都不能丢）。
//
// 全部在 t.TempDir() 里跑，exeFolder 指到临时目录 —— 绝不碰用户根目录里的真实
// tasks-selected.json / quest-gen.json（项目红线）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// withQuestExeFolder 把运行态目录（AppDir）指到一个临时目录，可选地先写一份 tasks-selected.json。
// 迁移说明（T09b）：原实现直接改根目录的 exeFolder；本包里目录来源是注入的 AppDirProvider，
// 所以这里换成 SetAppDirProvider，语义完全一样（都只影响本用例）。
func withQuestExeFolder(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() { SetAppDirProvider(func() string { return filepath.Join("..", "..") }) })
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "tasks-selected.json"), []byte(body), 0o644); err != nil {
			t.Fatalf("写测试文件失败：%v", err)
		}
	}
	// seen 是包级状态：不清干净，上一个测试的「已应用」会让这次一条都不报。
	questApplied.Lock()
	questApplied.seen = map[string]bool{}
	questApplied.Unlock()
	t.Cleanup(func() {
		questApplied.Lock()
		questApplied.seen = map[string]bool{}
		questApplied.Unlock()
	})
	return dir
}

// 老文件没有账本表 → loadTaskState 以前给 nil map，失败事件那条
// `state.Sources[ev.ID] = SrcLog` 直接 panic。现在必须安静地跑完并落账。
func TestParseQuestApplyOldStateFailEventNoPanic(t *testing.T) {
	const taskID = "5c0bbaa886f7746941031d82"
	// 老格式：只有 ids / done，没有 sources / gens / at。
	dir := withQuestExeFolder(t, `{"ids":["`+taskID+`"],"done":[]}`)

	ev := QuestEvent{ID: taskID, Kind: questFail, Time: "2026-12-09 10:00:00", Name: "测试任务"}

	first := parseQuestApply(dir, []QuestEvent{ev})
	if len(first.Failed) != 1 {
		t.Fatalf("失败事件应该报一次，拿到 %d 条：%+v", len(first.Failed), first.Failed)
	}
	if !first.Changed {
		t.Fatal("报了失败事件就应该写盘（Changed=true）")
	}
	state := LoadTaskState()
	if state.Sources[taskID] != SrcLog {
		t.Fatalf("失败事件应该落成 log 来源，实际 %q（整表 %v）", state.Sources[taskID], state.Sources)
	}
	if _, ok := state.Gens[taskID]; !ok {
		t.Fatalf("代次没写上：%v", state.Gens)
	}
	if len(state.IDs) != 0 {
		t.Fatalf("失败事件应该把它从进行中拿掉，实际 ids=%v", state.IDs)
	}

	// 同一批事件再来一次：seen 已提交，不该重复报。
	second := parseQuestApply(dir, []QuestEvent{ev})
	if len(second.Failed) != 0 {
		t.Fatalf("同一批失败事件不该重复报，拿到 %d 条", len(second.Failed))
	}
}

// 写盘失败时，失败事件不能被吞：seen 只能在 save 成功之后提交。
//
// 制造失败：把 tasks-selected.json 做成一个**非空目录**，rename 顶不掉它
// （和 atomicfile_test.go 里 TestWriteFileAtomicTargetIsDir 同一个手法，不依赖权限模型）。
func TestParseQuestApplySaveFailureKeepsEvent(t *testing.T) {
	const taskID = "5c0bbaa886f7746941031d82"
	dir := withQuestExeFolder(t, "")
	blocked := filepath.Join(dir, "tasks-selected.json")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "keep.txt"), []byte("占位，别让 rename 成功"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := QuestEvent{ID: taskID, Kind: questFail, Time: "2026-12-09 10:00:00", Name: "测试任务"}

	first := parseQuestApply(dir, []QuestEvent{ev})
	if len(first.Failed) != 1 {
		t.Fatalf("第一次应该报出这条失败事件，拿到 %d 条", len(first.Failed))
	}
	if first.Changed {
		t.Fatal("写盘失败时不能报 Changed（前端会以为已经同步了）")
	}

	// 关键断言：写盘没成功，这条事件下一次轮询必须还能报出来。
	second := parseQuestApply(dir, []QuestEvent{ev})
	if len(second.Failed) != 1 {
		t.Fatalf("写盘失败后事件被吞了：第二次只报出 %d 条（seen 不该在写盘之前提交）", len(second.Failed))
	}

	// 占位目录不能被写坏。
	if fi, err := os.Stat(blocked); err != nil || !fi.IsDir() {
		t.Fatalf("失败后占位目录应完好，实际 fi=%v err=%v", fi, err)
	}
}

// markSourceForce 必须自己兜住 nil 账本：它是「老文件 + 后台 goroutine」这条路上的
// 最后一处裸赋值风险（goroutine 里 panic 会直接把进程带走，recover 都在更外层）。
func TestMarkSourceForceInitializesNilLedgers(t *testing.T) {
	var state TaskState // 三张表全是 nil，正是老文件读出来的样子
	markSourceForce(&state, "aaaaaaaaaaaaaaaaaaaaaa01", SrcLog, "2026-12-09 10:00:00")
	if state.Sources == nil || state.Gens == nil || state.At == nil {
		t.Fatalf("markSourceForce 之后三张表都该可用，实际 sources=%v gens=%v at=%v",
			state.Sources, state.Gens, state.At)
	}
	if state.Sources["aaaaaaaaaaaaaaaaaaaaaa01"] != SrcLog {
		t.Fatalf("来源没写上：%v", state.Sources)
	}

	// 手动 / 截图来源永不降级成 log。
	manual := TaskState{Sources: map[string]string{"aaaaaaaaaaaaaaaaaaaaaa02": SrcManual}}
	markSourceForce(&manual, "aaaaaaaaaaaaaaaaaaaaaa02", SrcLog, "2026-12-09 10:00:00")
	if manual.Sources["aaaaaaaaaaaaaaaaaaaaaa02"] != SrcManual {
		t.Fatalf("手动的被日志覆盖了：%v", manual.Sources)
	}
}

// 5 个写者（网页勾选 / 前置补完成 / 日志同步 / 代次清理 / 截图同步）都走 mutateTaskState：
// 并发往里加不同的任务，一个都不能丢，文件也必须始终是合法 JSON。
func TestMutateTaskStateSerializesWriters(t *testing.T) {
	dir := withQuestExeFolder(t, `{"ids":[],"done":[]}`)

	const writers, perWriter = 5, 12
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				id := fmt.Sprintf("%02d%022d", w, i) // 24 位十六进制（filterTaskIDs 的闸门）
				err := MutateTaskState(func(state *TaskState) (bool, error) {
					state.IDs = append(state.IDs, id)
					return true, nil
				})
				if err != nil {
					errs <- fmt.Errorf("第 %d 个写者第 %d 轮：%w", w, i, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	state := LoadTaskState()
	if len(state.IDs) != writers*perWriter {
		t.Fatalf("并发写丢了条目：想要 %d 条，实际 %d 条", writers*perWriter, len(state.IDs))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tasks-selected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatalf("文件不是合法 JSON：%v，内容 %q", err, raw)
	}
	if len(probe.IDs) != writers*perWriter {
		t.Fatalf("文件里只落了 %d 条", len(probe.IDs))
	}
}
