package quest

// 状态版本号（清单 04）的三条回归：
//  1. 老格式（没有 version 键）必须能读，读出来是 0，且不影响 ids/done 的读取；
//  2. MutateTaskState 每次有效写盘都必须把 Version 严格推 +1（5 个写者共用这一处）；
//  3. changed=false 时既不递增、也不写盘。
//
// 全部在 t.TempDir() 里跑（withQuestExeFolder），绝不碰仓库根目录的真实
// tasks-selected.json —— 那是项目红线。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 老文件没有 version 字段：读成 0，ids/done 照旧。这条保证「加字段不破坏既有文件」。
func TestLoadTaskStateOldFileWithoutVersion(t *testing.T) {
	const activeID = "5c0bbaa886f7746941031d82"
	const doneID = "597a0b2986f77426d66c0633"
	withQuestExeFolder(t, `{"ids":["`+activeID+`"],"done":["`+doneID+`"]}`)

	state := LoadTaskState()
	if state.Version != 0 {
		t.Fatalf("老文件没有 version 键时应该读成 0，实际 %d", state.Version)
	}
	if len(state.IDs) != 1 || state.IDs[0] != activeID {
		t.Fatalf("老文件的 ids 读丢了：%v", state.IDs)
	}
	if len(state.Done) != 1 || state.Done[0] != doneID {
		t.Fatalf("老文件的 done 读丢了：%v", state.Done)
	}
}

// 有 version 键时按数字读回来（大写键也认，与 ids/done 的处理一致）。
func TestLoadTaskStateReadsVersion(t *testing.T) {
	withQuestExeFolder(t, `{"ids":[],"done":[],"version":7}`)
	if v := LoadTaskState().Version; v != 7 {
		t.Fatalf("version 应该读成 7，实际 %d", v)
	}
	withQuestExeFolder(t, `{"IDs":[],"Done":[],"Version":9}`)
	if v := LoadTaskState().Version; v != 9 {
		t.Fatalf("大写 Version 应该读成 9，实际 %d", v)
	}
	// 坏值不能把整份进度带走：只当 0。
	withQuestExeFolder(t, `{"ids":[],"done":[],"version":"abc"}`)
	if v := LoadTaskState().Version; v != 0 {
		t.Fatalf("version 不是数字时应该当 0，实际 %d", v)
	}
}

// 每次有效写盘 Version 必须严格 +1，并且落盘之后重新读出来还是那个值。
func TestMutateTaskStateIncrementsVersion(t *testing.T) {
	dir := withQuestExeFolder(t, `{"ids":[],"done":[]}`)
	if v := LoadTaskState().Version; v != 0 {
		t.Fatalf("起始版本应该是 0，实际 %d", v)
	}

	for want := int64(1); want <= 3; want++ {
		var seen int64
		err := MutateTaskState(func(state *TaskState) (bool, error) {
			seen = state.Version // 闭包里看到的还是「写盘前」的版本
			state.IDs = append(state.IDs, "5c0bbaa886f7746941031d8"+string(rune('0'+want)))
			return true, nil
		})
		if err != nil {
			t.Fatalf("第 %d 次写盘失败：%v", want, err)
		}
		if seen != want-1 {
			t.Fatalf("第 %d 次进闭包时看到的版本应该是 %d，实际 %d", want, want-1, seen)
		}
		if got := LoadTaskState().Version; got != want {
			t.Fatalf("第 %d 次写盘后版本应该是 %d，实际 %d", want, want, got)
		}
	}

	// 文件里也必须真的有这个键（不是只在内存里 +1）。
	raw, err := os.ReadFile(filepath.Join(dir, "tasks-selected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatalf("文件不是合法 JSON：%v，内容 %q", err, raw)
	}
	if probe.Version != 3 {
		t.Fatalf("文件里的 version 应该是 3，实际 %d（%q）", probe.Version, raw)
	}
}

// changed=false 既不递增版本，也不写盘：文件字节逐字不变。
// 这条很关键 —— 否则前端会因为版本变了白重画一次，冲突合并也会被推导成
// 「有一个不存在的并发写者」。
func TestMutateTaskStateNoChangeKeepsVersion(t *testing.T) {
	dir := withQuestExeFolder(t, `{"ids":[],"done":[],"version":4}`)
	path := filepath.Join(dir, "tasks-selected.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	err = MutateTaskState(func(state *TaskState) (bool, error) { return false, nil })
	if err != nil {
		t.Fatalf("changed=false 不该报错：%v", err)
	}
	if got := LoadTaskState().Version; got != 4 {
		t.Fatalf("changed=false 时版本不许递增，实际 %d", got)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("changed=false 不该写盘：\nbefore=%q\nafter =%q", before, after)
	}

	// fn 返回 error 时同样不许递增。
	err = MutateTaskState(func(state *TaskState) (bool, error) {
		state.IDs = append(state.IDs, "5c0bbaa886f7746941031d82")
		return true, errTestAbort
	})
	if err == nil {
		t.Fatal("fn 返回 error 时 MutateTaskState 必须把错误带出来")
	}
	if got := LoadTaskState().Version; got != 4 {
		t.Fatalf("fn 报错时版本不许递增，实际 %d", got)
	}
}

// errTestAbort 是上面那条「fn 中途报错」用例用的哨兵错误。
var errTestAbort = &abortError{}

type abortError struct{}

func (e *abortError) Error() string { return "test: abort before save" }
