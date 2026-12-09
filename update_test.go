package main

// 数据更新（/update-data）的三道闸门：
//  1. 健全性门槛 —— 拉到的数据不达标就一个文件都不写；
//  2. 批量原子落盘 —— 写阶段失败时目标文件一个都不动、也不留 .new.* 残留；
//  3. tryStartDataUpdate —— 并发点击只放行一个更新协程。
// 三条都是纯本地逻辑（不联网、不碰根目录真实数据），全部跑在 t.TempDir() 里。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// resetUpdateGateForTest 把 updateState 还原成「没在跑」，并在用例结束后再还原一次，
// 免得污染同一个包里的其它用例（updateState 是全局的，go test 默认串行）。
func resetUpdateGateForTest(t *testing.T) {
	t.Helper()
	updateMu.Lock()
	updateState = updateStatus{}
	updateMu.Unlock()
	t.Cleanup(func() {
		updateMu.Lock()
		updateState = updateStatus{}
		updateMu.Unlock()
	})
}

// 门槛拦的是「空 / 过小」的数据，刚过线必须放行 —— 别把正常数据也挡在门外。
func TestValidateUpdatePayloads(t *testing.T) {
	cases := []struct {
		name                   string
		maps, tasks, items     int
		wantErr                bool
		wantErrSubstr          string
	}{
		{"全空", 0, 0, 0, true, "地图"},
		{"地图太少", 4, 700, 3000, true, "地图"},
		{"任务太少", 20, 99, 3000, true, "任务"},
		{"物品太少", 20, 700, 999, true, "物品"},
		{"刚好过线", 5, 100, 1000, false, ""},
		{"正常数据", 20, 700, 3000, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateUpdatePayloads(c.maps, c.tasks, c.items)
			if c.wantErr {
				if err == nil {
					t.Fatalf("maps=%d tasks=%d items=%d 应该被拦下", c.maps, c.tasks, c.items)
				}
				if !strings.Contains(err.Error(), c.wantErrSubstr) {
					t.Fatalf("错误里没说清是哪一项：%v", err)
				}
				if !strings.Contains(err.Error(), "一个文件都不写") {
					t.Fatalf("错误里没说明「没落盘」：%v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("正常数据被拦了：%v", err)
			}
		})
	}
}

// 并发点击只能有一个赢家，而且赢家的那次要把进度重置干净（否则页面上还挂着上一次的 80%）。
func TestTryStartDataUpdateOnlyOnce(t *testing.T) {
	resetUpdateGateForTest(t)
	updateMu.Lock()
	updateState = updateStatus{Percent: 80, Msgs: []string{"上一次的残留"}, Step: "上一次的步骤"}
	updateMu.Unlock()

	const workers = 16
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if tryStartDataUpdate() {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := wins.Load(); got != 1 {
		t.Fatalf("%d 个并发请求里有 %d 个拿到了启动权，应该只有 1 个", workers, got)
	}
	snap := updateStatusSnapshot()
	if !snap.Running {
		t.Fatal("放行之后 Running 应该是 true")
	}
	if snap.Percent != 0 || len(snap.Msgs) != 0 || snap.Step != "准备中…" {
		t.Fatalf("启动时没把上一次的进度清干净：%+v", snap)
	}
	if tryStartDataUpdate() {
		t.Fatal("已经在跑的时候不该再放行")
	}
}

// assertNoDataTempResidue 检查目录里没有 .new.<pid> 残留。
func assertNoDataTempResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".new.") {
			t.Fatalf("残留临时文件：%s", e.Name())
		}
	}
}

// 正常路径：所有文件都换成新内容，且不留下任何临时文件。
func TestCommitDataFilesWritesAll(t *testing.T) {
	dir := t.TempDir()
	files := []pendingDataFile{
		{name: "doors.json", data: []byte(`{"bigmap":[]}`)},
		{name: "tasks.json", data: []byte(`{"tasks":[]}`)},
	}
	if err := commitDataFiles(dir, files); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(dir, f.name))
		if err != nil {
			t.Fatalf("%s 没写成：%v", f.name, err)
		}
		if string(got) != string(f.data) {
			t.Fatalf("%s 内容不对：%q", f.name, got)
		}
	}
	assertNoDataTempResidue(t, dir)
}

// 写阶段中途失败：所有目标文件都必须保持原样（不能出现「doors 新的、loot 还是旧的」），
// 临时文件也要清干净。
func TestCommitDataFilesLeavesTargetsUntouchedOnWriteFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "doors.json")
	if err := os.WriteFile(target, []byte(`{"old":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte(`{"new":true}`)},
		// 第二项写不出来：子目录不存在。
		{name: filepath.Join("missing-dir", "loot.json"), data: []byte(`{}`)},
	})
	if err == nil {
		t.Fatal("第二项写不出来时必须报错，不能当成成功")
	}
	got, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatalf("目标文件被删了：%v", readErr)
	}
	if string(got) != `{"old":true}` {
		t.Fatalf("目标文件被半更新了：%q", got)
	}
	assertNoDataTempResidue(t, dir)
}

// rename 阶段失败：已经 rename 成功的是完整文件，失败的那个临时文件必须和后面没轮到的
// 一起清掉 —— 程序目录里的 *.json 会被当覆盖层读，残留文件会误导排查的人。
func TestCommitDataFilesRenameFailureCleansTemps(t *testing.T) {
	dir := t.TempDir()
	// 目标位置被一个目录占着，os.Rename 覆盖不了目录。
	if err := os.Mkdir(filepath.Join(dir, "tasks.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte(`{"a":1}`)},
		{name: "tasks.json", data: []byte(`{"b":2}`)},
	})
	if err == nil {
		t.Fatal("目标的路径是个目录时必须报错")
	}
	assertNoDataTempResidue(t, dir)
}
