package quest

import (
	"reflect"
	"testing"
)

func testGraph(edges map[string][]string) *QuestGraph {
	return &QuestGraph{prereq: edges, name: map[string]string{}}
}

// 一条链推到底：做完了 a，b 和 c 也算做完。
func TestClosePrereqsChain(t *testing.T) {
	g := testGraph(map[string][]string{"a": {"b"}, "b": {"c"}})
	done := map[string]bool{"a": true}
	active := map[string]bool{}

	added, cleared := ClosePrereqs(g, nil, done, active)

	if want := []string{"b", "c"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if !done["b"] || !done["c"] {
		t.Fatalf("前置没进 done: %v", done)
	}
	if len(cleared) != 0 {
		t.Fatalf("cleared = %v, want 空", cleared)
	}
}

// 只是「已接取」也证明前置做完了，但自己还在进行中。
func TestClosePrereqsFromActive(t *testing.T) {
	g := testGraph(map[string][]string{"x": {"y"}})
	done := map[string]bool{}
	active := map[string]bool{"x": true}

	added, cleared := ClosePrereqs(g, nil, done, active)

	if want := []string{"y"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if len(cleared) != 0 {
		t.Fatalf("cleared = %v, want 空", cleared)
	}
	if !active["x"] {
		t.Fatal("x 还在做，不该从进行中拿掉")
	}
	if active["y"] {
		t.Fatal("y 被推出完成，不该还挂着进行中")
	}
}

// 进行中列表里自己成为别人的前置时，要从进行中拿掉。
func TestClosePrereqsClearsActive(t *testing.T) {
	g := testGraph(map[string][]string{"x": {"y"}})
	done := map[string]bool{}
	active := map[string]bool{"x": true, "y": true}

	added, cleared := ClosePrereqs(g, nil, done, active)

	if want := []string{"y"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if want := []string{"y"}; !reflect.DeepEqual(cleared, want) {
		t.Fatalf("cleared = %v, want %v", cleared, want)
	}
	if active["y"] {
		t.Fatal("y 已算完成，还在进行中")
	}
}

// 数据里有环也不能死循环。
func TestClosePrereqsCycle(t *testing.T) {
	g := testGraph(map[string][]string{"a": {"b"}, "b": {"a"}})
	done := map[string]bool{"a": true}
	active := map[string]bool{}

	added, _ := ClosePrereqs(g, nil, done, active)

	if want := []string{"b"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
}

// 同时出现在 done 和进行中，按已完成的算。
func TestClosePrereqsDoneWins(t *testing.T) {
	g := testGraph(map[string][]string{})
	done := map[string]bool{"a": true}
	active := map[string]bool{"a": true}

	added, cleared := ClosePrereqs(g, nil, done, active)

	if len(added) != 0 || len(cleared) != 0 {
		t.Fatalf("added = %v, cleared = %v, want 都为空", added, cleared)
	}
	if active["a"] {
		t.Fatal("a 已完成，不该还在进行中")
	}
}

// 空图和 nil 图都不该崩。
func TestClosePrereqsEmptyGraph(t *testing.T) {
	done := map[string]bool{"a": true}
	active := map[string]bool{"b": true}
	if added, cleared := ClosePrereqs(nil, nil, done, active); added != nil || cleared != nil {
		t.Fatalf("nil 图返回了 %v / %v", added, cleared)
	}
	if added, _ := ClosePrereqs(testGraph(nil), nil, done, active); len(added) != 0 {
		t.Fatalf("空图推出了 %v", added)
	}
}

// 只给的 seeds 当证据：文件里已有的完成状态不参与推，
// 否则撤销一个任务会被它的后续任务立刻推回来。
func TestClosePrereqsSeedsOnly(t *testing.T) {
	g := testGraph(map[string][]string{"b": {"a"}, "c": {"x"}})
	done := map[string]bool{"b": true} // b 已完成（它的前置 a 本该被推，但这次不许）
	active := map[string]bool{}
	seeds := map[string]bool{"c": true}

	added, _ := ClosePrereqs(g, seeds, done, active)

	if want := []string{"x"}; !reflect.DeepEqual(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if done["a"] {
		t.Fatal("a 不该被推成完成：b 不在这次的证据里")
	}

	// 空的 seeds = 这次什么都没勾，什么都不推。
	added2, _ := ClosePrereqs(g, map[string]bool{}, done, active)
	if len(added2) != 0 {
		t.Fatalf("空证据推出了 %v", added2)
	}
}

// 撤销场景：把 a 从已完成里撤掉，它的后续 b 还在完成列表里，
// 也不该把 a 再推回完成。
func TestClosePrereqsUndoSticks(t *testing.T) {
	g := testGraph(map[string][]string{"b": {"a"}})
	prevDone := map[string]bool{"a": true, "b": true}
	stateDone := map[string]bool{"b": true} // a 被用户撤掉了
	active := map[string]bool{"a": true}

	seeds := map[string]bool{}
	for id := range stateDone {
		if !prevDone[id] {
			seeds[id] = true
		}
	}
	for id := range active {
		seeds[id] = true // a 是这次新加进「进行中」的
	}
	added, _ := ClosePrereqs(g, seeds, stateDone, active)

	if stateDone["a"] {
		t.Fatalf("a 被推回完成了，撤销失效（added=%v）", added)
	}
	if !active["a"] {
		t.Fatal("a 应该留在进行中")
	}
}

// Describe 的口径：超过 n 个就写「等 N 个」，N 是**总数**不是剩余数。
// 这条钉住 itoa → strconv.Itoa 的搬迁（数字转字符串的写法换了，输出不能换）。
func TestQuestGraphDescribe(t *testing.T) {
	g := &QuestGraph{prereq: map[string][]string{}, name: map[string]string{"a": "起手", "b": "水到渠成"}}
	if got := g.Describe(nil, 3); got != "" {
		t.Fatalf("空列表应返回空串，实际 %q", got)
	}
	var nilGraph *QuestGraph
	if got := nilGraph.Describe([]string{"a"}, 3); got != "" {
		t.Fatalf("nil receiver 应返回空串，实际 %q", got)
	}
	if got := g.Describe([]string{"a", "b"}, 3); got != "起手、水到渠成" {
		t.Fatalf("不超过 n 个时应全列，实际 %q", got)
	}
	// 不认得的 id 退回 id 本身，别吞掉。
	if got := g.Describe([]string{"a", "zz"}, 3); got != "起手、zz" {
		t.Fatalf("未知 id 应退回 id，实际 %q", got)
	}
	// 4 个里只列前 2 个 + 「等 4 个」（总数 4，不是剩下的 2）。
	if got := g.Describe([]string{"a", "b", "c", "d"}, 2); got != "起手、水到渠成、等4个" {
		t.Fatalf("截断口径不对，实际 %q", got)
	}
}

// 用项目里真实的 tasks.json 验一遍：任意取一个有前置的任务，
// 它的直接前置都应该被推成完成。
//
// 路径是 "../.."（子包目录 → 仓库根）：数据在根目录，由 TestMain 注入的 AppDirProvider
// 与本包「磁盘优先」的加载器读出来，和迁移前 loadQuestGraph(".") 读的是同一份文件。
func TestClosePrereqsRealTasks(t *testing.T) {
	g := LoadQuestGraph("../..")
	if len(g.PrereqsOf("")) != 0 {
		t.Fatal("访问器不该给空 id 造出前置")
	}
	seed := ""
	for id := range g.prereq {
		seed = id
		break
	}
	if seed == "" {
		t.Skip("tasks.json 里没有前置数据")
	}
	prereqs := g.PrereqsOf(seed)
	if len(prereqs) == 0 {
		t.Skip("找不到带前置的任务")
	}
	done := map[string]bool{seed: true}
	added, _ := ClosePrereqs(g, nil, done, map[string]bool{})

	for _, pre := range prereqs {
		if !done[pre] {
			t.Fatalf("%s 的前置 %q 没被推成完成", seed, g.NameOf(pre))
		}
	}
	if len(added) == 0 {
		t.Fatalf("%s 有前置却没推出任何任务", seed)
	}
}
