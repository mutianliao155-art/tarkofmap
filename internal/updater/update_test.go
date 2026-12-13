package updater

// 数据更新（/update-data）的三道闸门：
//  1. 健全性门槛 —— 拉到的数据不达标就一个文件都不写；
//  2. 批量原子落盘 —— 写阶段失败时目标文件一个都不动、也不留 .new.* 残留；
//  3. TryStart —— 并发点击只放行一个更新协程。
// 三条都是纯本地逻辑（不联网、不碰根目录真实数据），全部跑在 t.TempDir() 里。

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"tarkovmap/internal/mapstate"
)

// resetUpdateGateForTest 把 updateState 还原成「没在跑」，并在用例结束后再还原一次，
// 免得污染同一个包里的其它用例（updateState 是全局的，go test 默认串行）。
func resetUpdateGateForTest(t *testing.T) {
	t.Helper()
	ResetForTest()
	t.Cleanup(func() { ResetForTest() })
}

// 门槛拦的是「空 / 过小」的数据，刚过线必须放行 —— 别把正常数据也挡在门外。
func TestValidateUpdatePayloads(t *testing.T) {
	cases := []struct {
		name               string
		maps, tasks, items int
		wantErr            bool
		wantErrSubstr      string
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
func TestTryStartOnlyOnce(t *testing.T) {
	resetUpdateGateForTest(t)
	updateMu.Lock()
	updateState = Status{Percent: 80, Msgs: []string{"上一次的残留"}, Step: "上一次的步骤"}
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
			if TryStart() {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := wins.Load(); got != 1 {
		t.Fatalf("%d 个并发请求里有 %d 个拿到了启动权，应该只有 1 个", workers, got)
	}
	snap := StatusSnapshot()
	if !snap.Running {
		t.Fatal("放行之后 Running 应该是 true")
	}
	if snap.Percent != 0 || len(snap.Msgs) != 0 || snap.Step != "准备中…" {
		t.Fatalf("启动时没把上一次的进度清干净：%+v", snap)
	}
	if TryStart() {
		t.Fatal("已经在跑的时候不该再放行")
	}
}

// Finish 收尾：Running 归零、Done 按结果、成功时 Percent 100 且有 Updated，失败时带错误文案。
// 这是原来长在根目录 routes_system.go 的持锁收尾逻辑，搬出来后必须逐字段对得上。
func TestFinishWritesTerminalState(t *testing.T) {
	resetUpdateGateForTest(t)
	if !TryStart() {
		t.Fatal("空闸门应当放行")
	}

	Finish(nil)
	snap := StatusSnapshot()
	if snap.Running {
		t.Fatal("收尾后 Running 必须归零")
	}
	if !snap.Done || snap.Percent != 100 || snap.Error != "" || snap.Step != "更新完成" {
		t.Fatalf("成功收尾的状态不对：%+v", snap)
	}
	if snap.Updated == "" {
		t.Fatalf("成功收尾必须写 Updated：%+v", snap)
	}

	// 失败：Done=false、Error 保留原文、Step 是「更新失败」，Updated 不回填。
	resetUpdateGateForTest(t)
	if !TryStart() {
		t.Fatal("重置后应当放行")
	}
	Finish(errors.New("源站 503"))
	snap = StatusSnapshot()
	if snap.Running || snap.Done {
		t.Fatalf("失败收尾后不该是 Done/Running：%+v", snap)
	}
	if snap.Error != "源站 503" || snap.Step != "更新失败" {
		t.Fatalf("失败收尾的文案不对：%+v", snap)
	}
	if snap.Updated != "" {
		t.Fatalf("失败时不该写 Updated：%+v", snap)
	}
}

// Finish 成功时必须叫一次「数据变了」的通知（根目录桥接注入的钩子），失败时一次都不能叫。
func TestFinishNotifiesOnlyOnSuccess(t *testing.T) {
	resetUpdateGateForTest(t)
	var calls atomic.Int32
	SetOnDataUpdated(func() { calls.Add(1) })
	t.Cleanup(func() { SetOnDataUpdated(nil) })

	if !TryStart() {
		t.Fatal("空闸门应当放行")
	}
	Finish(errors.New("boom"))
	if got := calls.Load(); got != 0 {
		t.Fatalf("失败收尾叫了 %d 次通知，应当是 0", got)
	}
	if !TryStart() {
		t.Fatal("收尾后闸门应当重新放行")
	}
	Finish(nil)
	if got := calls.Load(); got != 1 {
		t.Fatalf("成功收尾叫了 %d 次通知，应当是 1", got)
	}
}

// assertNoDataTempResidue 检查目录里没有 .new.<pid> 也没有 .bak.<pid> 残留。
// 备份文件同样会落在程序目录里（而且 *.json 会被当覆盖层读），必须一起查。
func assertNoDataTempResidue(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		for _, mark := range dataTempMarks {
			if strings.Contains(e.Name(), mark) {
				t.Fatalf("残留临时文件：%s", e.Name())
			}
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

// rename 阶段失败：目标位置被一个目录占着。这种情况在阶段 1（校验）就被拦下 ——
// 绝不把那个目录 rename 走再盖文件上去，也绝不留下任何临时文件。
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
	// 之前那个文件也不能被写新：校验阶段失败 = 一个文件都不动。
	if _, statErr := os.Stat(filepath.Join(dir, "doors.json")); statErr == nil {
		t.Fatal("校验阶段就失败了，doors.json 不该被创建")
	}
	if info, statErr := os.Stat(filepath.Join(dir, "tasks.json")); statErr != nil || !info.IsDir() {
		t.Fatalf("占位的目录被动了：%v", statErr)
	}
}

// withRenameFailure 让满足 pred 的那次重命名失败，用来稳定复现「第 k 个文件替换失败」。
// 只拦前进方向：回滚在 commitDataFiles 里走的是 os.Rename 本体，注入的失败不会连回滚一起挡掉。
func withRenameFailure(t *testing.T, pred func(old, new string) bool) {
	t.Helper()
	prev := dataRename
	dataRename = func(old, new string) error {
		if pred(old, new) {
			return errors.New("注入的重命名失败")
		}
		return prev(old, new)
	}
	t.Cleanup(func() { dataRename = prev })
}

// failReplacing 只在「临时文件 → 指定目标」这一步失败；备份旧版（目标 → .bak）仍然成功。
func failReplacing(name string) func(old, new string) bool {
	suffix := ".new." + strconv.Itoa(os.Getpid())
	return func(old, new string) bool {
		return strings.HasSuffix(old, suffix) && filepath.Base(new) == name
	}
}

// readOrEmpty 读文件内容；文件不存在时返回 ""（用来断言「本来不存在的新文件被撤回了」）。
func readOrEmpty(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("读 %s 失败：%v", filepath.Base(path), err)
	}
	return string(data)
}

// writeOld 先在目录里放一份「更新前的旧版」。
func writeOld(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// assertAllOld 断言整批文件仍然是更新前的旧版，且一个临时文件都没留下。
func assertAllOld(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	for name, content := range want {
		if got := readOrEmpty(t, filepath.Join(dir, name)); got != content {
			t.Fatalf("%s 没回到更新前的样子：%q（期望 %q）", name, got, content)
		}
	}
	assertNoDataTempResidue(t, dir)
}

// 首个文件替换失败：一个都没换上，磁盘必须整批还是旧版。
func TestCommitDataFilesFirstReplaceFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", "old-doors")
	writeOld(t, dir, "tasks.json", "old-tasks")
	withRenameFailure(t, failReplacing("doors.json"))

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte("new-doors")},
		{name: "tasks.json", data: []byte("new-tasks")},
	})
	if err == nil {
		t.Fatal("第一个文件替换失败时必须报错")
	}
	assertAllOld(t, dir, map[string]string{"doors.json": "old-doors", "tasks.json": "old-tasks"})
}

// 中间文件替换失败（等价审查报告里的 TestAuditMixedUpdate）：前一个已经换上了新版，
// 必须把它连备份一起退回旧版 —— 这正是原来的半更新。
func TestCommitDataFilesMiddleReplaceFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", "old")
	writeOld(t, dir, "tasks.json", "old")
	writeOld(t, dir, "loot.json", "old")
	withRenameFailure(t, failReplacing("loot.json"))

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte("new")},
		{name: "loot.json", data: []byte("new")},
		{name: "tasks.json", data: []byte("new")},
	})
	if err == nil {
		t.Fatal("中间文件替换失败时必须报错")
	}
	assertAllOld(t, dir, map[string]string{"doors.json": "old", "loot.json": "old", "tasks.json": "old"})
}

// 末尾文件替换失败：前面两个都已经换成新版，必须全部退回旧版。
func TestCommitDataFilesLastReplaceFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", "old")
	writeOld(t, dir, "loot.json", "old")
	writeOld(t, dir, "tasks.json", "old")
	withRenameFailure(t, failReplacing("tasks.json"))

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte("new")},
		{name: "loot.json", data: []byte("new")},
		{name: "tasks.json", data: []byte("new")},
	})
	if err == nil {
		t.Fatal("末尾文件替换失败时必须报错")
	}
	assertAllOld(t, dir, map[string]string{"doors.json": "old", "loot.json": "old", "tasks.json": "old"})
}

// 全新文件创建到一半失败：本来不存在的新文件也必须撤回，不能留下「失败的更新其实写成了」的文件；
// 同批里被换掉的已有文件照样要退回旧版。
func TestCommitDataFilesRollsBackBrandNewFiles(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", "old-doors")
	writeOld(t, dir, "tasks.json", "old-tasks")
	withRenameFailure(t, failReplacing("tasks.json"))

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte("new-doors")},
		{name: "caches.json", data: []byte("new-caches")}, // 更新前不存在
		{name: "tasks.json", data: []byte("new-tasks")},
	})
	if err == nil {
		t.Fatal("末尾文件替换失败时必须报错")
	}
	assertAllOld(t, dir, map[string]string{
		"doors.json":  "old-doors",
		"tasks.json":  "old-tasks",
		"caches.json": "", // 撤回：必须不存在
	})
	if _, statErr := os.Stat(filepath.Join(dir, "caches.json")); !os.IsNotExist(statErr) {
		t.Fatalf("全新文件 caches.json 应该被撤回，实际还在（%v）", statErr)
	}
}

// 备份阶段自己失败（目标 → .bak 这一步）也要整批回滚。
func TestCommitDataFilesBackupFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", "old-doors")
	writeOld(t, dir, "loot.json", "old-loot")
	suffix := ".bak." + strconv.Itoa(os.Getpid())
	withRenameFailure(t, func(old, new string) bool {
		return strings.HasSuffix(new, suffix) && filepath.Base(old) == "loot.json"
	})

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte("new-doors")},
		{name: "loot.json", data: []byte("new-loot")},
	})
	if err == nil {
		t.Fatal("备份旧版失败时必须报错")
	}
	assertAllOld(t, dir, map[string]string{"doors.json": "old-doors", "loot.json": "old-loot"})
}

// 上一轮更新崩溃留下的 .new.<pid> / .bak.<pid> 要在启动时清掉，
// 但正常数据文件、名字只像临时文件的其它文件一律不许删。
func TestCleanStaleDataTemps(t *testing.T) {
	dir := t.TempDir()
	keep := []string{"doors.json", "loot.json", "items.json", "notes.txt", "doors.json.bak", "doors.json.new", "x.new.abc"}
	stale := []string{"doors.json.new.1234", "loot.json.bak.999", "tasks.json.new.0", "tasks.json.bak.12"}
	for _, name := range append(append([]string{}, keep...), stale...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := CleanStaleDataTemps(dir); got != len(stale) {
		t.Fatalf("清掉 %d 个，期望 %d 个", got, len(stale))
	}
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("残留的临时文件 %s 没删掉（%v）", name, err)
		}
	}
	for _, name := range keep {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("正常文件 %s 被误删了：%v", name, err)
		}
	}
}

// maps.json 优先从磁盘读：更新时用户可能刚换过一份标定，不能拿 embed 里的旧图覆盖计算。
// 磁盘上没有时才回落到注入的地图库（根目录 init() 交进来的 embed 那份）。
func TestReadOurMapsDiskFirstThenInjected(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "maps.json"), []byte(`{"disk":{"Title":"磁盘版"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readOurMaps(dir)
	if err != nil {
		t.Fatalf("读磁盘 maps.json 失败：%v", err)
	}
	if got["disk"].Title != "磁盘版" {
		t.Fatalf("应当读到磁盘那份，实际 %+v", got)
	}

	empty := t.TempDir()
	prev := mapstate.Maps()
	mapstate.SetMaps(nil)
	t.Cleanup(func() { mapstate.SetMaps(prev) })
	if _, err := readOurMaps(empty); err == nil {
		t.Fatal("磁盘没有、注入库也为空时必须报错（不能静默返回空标定）")
	}
}
