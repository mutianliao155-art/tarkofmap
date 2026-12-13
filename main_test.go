package main

import (
	"os"
	"path/filepath"
	"testing"

	"tarkovmap/internal/quest"
)

// 迁移说明（T12）：本文件原先直接调根目录的 filterTaskIDs / filterStoryIDs /
// loadTaskState（它们来自 quest_bridge.go 的薄转发）。桥接层已拆除，这里改成直接
// import tarkovmap/internal/quest 调导出符号 —— 断言一个字没动。
//
// withTaskState 仍在根目录：它改的是 main.go 的 exeFolder，而 quest 的
// AppDirProvider 是 `func() string { return exeFolder }`（main.go 的 init 注入），
// 所以改一次变量，全部子包一起跟着走 —— 与迁移前逐字等价。

// filterTaskIDs 是读写任务状态的第一道闸：网页、手机、外部脚本都能往 ids/done 里塞东西，
// 只有 24 位十六进制的 BSG 任务 id 才放行，其余（名字、空串、被改坏的 id）直接丢掉。
func TestFilterTaskIDs(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"空输入给空切片不是 nil", nil, []string{}},
		{"合法 24 位全留", []string{"5bc4776586f774512d07cf05", "597a0b2986f77426d66c0633"}, []string{"5bc4776586f774512d07cf05", "597a0b2986f77426d66c0633"}},
		{"长度不对的丢掉", []string{"5bc4776586f774512d07cf0", "5bc4776586f774512d07cf055"}, []string{}},
		{"非十六进制丢掉", []string{"5bc4776586f774512d07cfg5", "zzc4776586f774512d07cf05"}, []string{}},
		{"名字和空串丢掉", []string{"塔科夫神射手 - 5", "", " "}, []string{}},
		{"前后空格不修正直接丢", []string{" 5bc4776586f774512d07cf05"}, []string{}},
		{"大小写不统一：大写十六进制也丢", []string{"5BC4776586F774512D07CF05"}, []string{}},
		{"混着来只留合法的", []string{"塔科夫神射手 - 5", "5bc4776586f774512d07cf05", ""}, []string{"5bc4776586f774512d07cf05"}},
	}
	for _, c := range cases {
		got := quest.FilterTaskIDs(c.in)
		if got == nil {
			t.Fatalf("%s：返回了 nil，页面拿到 null 会在 .length 上炸", c.name)
		}
		if len(got) != len(c.want) {
			t.Fatalf("%s：想要 %v，拿到 %v", c.name, c.want, got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s：第 %d 个想要 %q，拿到 %q", c.name, i, c.want[i], got[i])
			}
		}
	}
}

// 剧情章节 id 是 story.json 里的小写短名。注意这个正则宽松到任务 id 也能过，
// 所以 FilterStoryIDs 只防住「大写、太短、带斜杠」这类明显不合法的值。
func TestFilterStoryIDs(t *testing.T) {
	got := quest.FilterStoryIDs([]string{"tour", "falling-skies", "TOUR", "a", "有中文", "a/b", "5bc4776586f774512d07cf05"})
	want := []string{"tour", "falling-skies", "5bc4776586f774512d07cf05"}
	if len(got) != len(want) {
		t.Fatalf("想要 %v，拿到 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个想要 %q，拿到 %q", i, want[i], got[i])
		}
	}
	if quest.FilterStoryIDs(nil) == nil {
		t.Fatal("空输入要给空切片")
	}
}

// withTaskState 把 exeFolder 指到一个临时目录，测试期间写的文件都落在那里。
func withTaskState(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	t.Cleanup(func() { exeFolder = old })
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "tasks-selected.json"), []byte(body), 0o644); err != nil {
			t.Fatalf("写测试文件失败：%v", err)
		}
	}
}

func TestLoadTaskStateMissingFile(t *testing.T) {
	withTaskState(t, "")
	state := quest.LoadTaskState()
	if state.IDs == nil || state.Done == nil {
		t.Fatal("文件不存在时要给空切片，不能是 nil")
	}
	if len(state.IDs) != 0 || len(state.Done) != 0 {
		t.Fatalf("文件不存在时不该读出内容，拿到 ids=%v done=%v", state.IDs, state.Done)
	}
}

func TestLoadTaskStateReadsAndFilters(t *testing.T) {
	withTaskState(t, `{"ids":["5bc4776586f774512d07cf05","塔科夫神射手 - 5"],"done":["5bc480a686f7741af0342e29"],"story":["tour","TOUR"],"storyDone":["batya"]}`)
	state := quest.LoadTaskState()
	if len(state.IDs) != 1 || state.IDs[0] != "5bc4776586f774512d07cf05" {
		t.Fatalf("ids 应该只留合法 id，拿到 %v", state.IDs)
	}
	if len(state.Done) != 1 || state.Done[0] != "5bc480a686f7741af0342e29" {
		t.Fatalf("done 读错了：%v", state.Done)
	}
	if len(state.Story) != 1 || state.Story[0] != "tour" {
		t.Fatalf("story 应该滤掉大写的 TOUR，拿到 %v", state.Story)
	}
	if len(state.StoryDone) != 1 || state.StoryDone[0] != "batya" {
		t.Fatalf("storyDone 读错了：%v", state.StoryDone)
	}
}

// 旧版本写的是大写开头的字段名（IDs/Done），现在还认，不然老文件读进来是空的。
func TestLoadTaskStateUppercaseKeys(t *testing.T) {
	withTaskState(t, `{"IDs":["5bc4776586f774512d07cf05"],"Done":["5bc480a686f7741af0342e29"],"Story":["tour"],"StoryDone":["batya"]}`)
	state := quest.LoadTaskState()
	if len(state.IDs) != 1 {
		t.Fatalf("大写 IDs 没读到：%v", state.IDs)
	}
	if len(state.Done) != 1 {
		t.Fatalf("大写 Done 没读到：%v", state.Done)
	}
	if len(state.Story) != 1 || len(state.StoryDone) != 1 {
		t.Fatalf("大写剧情字段没读到：story=%v storyDone=%v", state.Story, state.StoryDone)
	}
}

// 写到一半崩掉的文件（半截 JSON）要当成空进度，不能把半截内容读进去。
func TestLoadTaskStateBrokenJSON(t *testing.T) {
	withTaskState(t, `{"ids":["5bc4776586f774512d07cf05"`)
	state := quest.LoadTaskState()
	if len(state.IDs) != 0 || len(state.Done) != 0 {
		t.Fatalf("坏文件应该读成空，拿到 ids=%v done=%v", state.IDs, state.Done)
	}
}

// 空文件、只有空白，同样当成空进度。
func TestLoadTaskStateEmptyFile(t *testing.T) {
	withTaskState(t, "   \n")
	state := quest.LoadTaskState()
	if len(state.IDs) != 0 || len(state.Done) != 0 {
		t.Fatalf("空文件应该读成空，拿到 ids=%v done=%v", state.IDs, state.Done)
	}
}
