package updater

// 数据更新（/update-data）的三道闸门：
//  1. 健全性门槛 —— 拉到的数据不达标就一个文件都不写；
//  2. 批量原子落盘 —— 写阶段失败时目标文件一个都不动、也不留 .new.* 残留；
//  3. TryStart —— 并发点击只放行一个更新协程。
// 三条都是纯本地逻辑（不联网、不碰根目录真实数据），全部跑在 t.TempDir() 里。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

// ---- 三维判层（清单 02）----
//
// 这一组用例锁的是「点位生成与玩家定位用同一套判层」：
//   - 生成侧：PickFloorKeyAt / PickFloorImageAt（有 FloorSamples 时走 m.FloorAt）；
//   - 定位侧：internal/server/routes_map.go 的 /position 走 m.FloorAt。
// 两边只要有一边退回二维 PickFloorKey(m, y) 就分叉：储备站 14/95、街区 3/14 个标定点
// 会判到别的楼层 —— 点位画在没有它的那一层上，看起来像「这张图没有门」。
//
// 用例分三层，缺一层就会出现「改了也没人发现」：
//  1. 真实数据逐条比对（109 个标定点，差异必须 0）；
//  2. 无 FloorSamples 的图（工厂/实验室/单层图）必须与二维函数逐字相同（零回归）；
//  3. 生成路径（buildPointLayers / buildTaskZone）确实产出了三维结果（防未来回退）。

// loadRealMapsForTest 读仓库根目录的真实 maps.json（本包在 internal/updater 下，退两层）。
func loadRealMapsForTest(t *testing.T) map[string]mapstate.Map {
	t.Helper()
	maps, err := readOurMaps(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("读仓库根目录的 maps.json 失败：%v", err)
	}
	if len(maps) == 0 {
		t.Fatal("maps.json 里一张图都没有（测试失效）")
	}
	return maps
}

// TestPickFloorAtMatchesFloorAtOnRealSamples 是清单 02 的判据：
// 储备站 95 条 + 街区 14 条标定样本，PickFloorKeyAt / PickFloorImageAt 必须与
// m.FloorAt（= /position 用的那条）逐条一致，差异 0/109。
//
// 判别力（负控）：同一条样本上用二维 PickFloorKey(m, y) 会错 14 + 3 条，
// 所以「差异为 0」不是因为没有可分辨的样本，而是因为真的走了三维判层。
func TestPickFloorAtMatchesFloorAtOnRealSamples(t *testing.T) {
	maps := loadRealMapsForTest(t)
	// 标定样本条数写死：数据被换掉时这条会先红，而不是悄悄少测一批。
	wantSamples := map[string]int{"rezervbase": 95, "tarkovstreets": 14}
	// 二维判层的错误条数（实测基线）：它必须大于 0，否则这条用例没有判别力。
	want2DMiss := map[string]int{"rezervbase": 14, "tarkovstreets": 3}

	total, bad, badImage := 0, 0, 0
	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		m, ok := maps[id]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", id)
		}
		if len(m.FloorSamples) != wantSamples[id] {
			t.Fatalf("%s：标定样本 %d 条，want %d（数据被改过？）", id, len(m.FloorSamples), wantSamples[id])
		}
		miss2D := 0
		for i, s := range m.FloorSamples {
			expect := m.FloorAt(s.Y, s.X, s.Z)
			wantKey := mapstate.FloorKey(expect)
			gotKey := PickFloorKeyAt(m, s.Y, s.X, s.Z)
			if gotKey != wantKey {
				bad++
				if bad <= 3 {
					t.Errorf("%s 第 %d 条样本 (x=%g, y=%g, z=%g)：PickFloorKeyAt = %q，FloorAt = %q",
						id, i, s.X, s.Y, s.Z, gotKey, wantKey)
				}
			}
			if gotImage := PickFloorImageAt(m, s.Y, s.X, s.Z); gotImage != expect.Image {
				badImage++
				if badImage <= 3 {
					t.Errorf("%s 第 %d 条样本 (x=%g, y=%g, z=%g)：PickFloorImageAt = %q，FloorAt.Image = %q",
						id, i, s.X, s.Y, s.Z, gotImage, expect.Image)
				}
			}
			// 负控：二维版本在真实数据上确实会判错（否则上面两条断言等于没测）。
			if PickFloorKey(m, s.Y) != wantKey {
				miss2D++
			}
			total++
		}
		if miss2D != want2DMiss[id] {
			t.Fatalf("%s：二维判层错 %d 条，基线是 %d —— 样本或楼层高度带被改过，判别力已失效",
				id, miss2D, want2DMiss[id])
		}
	}
	if total != 109 {
		t.Fatalf("一共核对了 %d 条标定样本，want 109（储备站 95 + 街区 14）", total)
	}
	if bad != 0 || badImage != 0 {
		t.Fatalf("三维判层与 FloorAt 不一致：楼层键 %d/%d、底图 %d/%d", bad, total, badImage, total)
	}
	t.Logf("核对 %d 条标定样本：三维判层差异 0/%d（二维基线错 %d 条）", total, total, want2DMiss["rezervbase"]+want2DMiss["tarkovstreets"])
}

// TestPickFloorAtFallsBackWithoutSamples 锁「无 FloorSamples 的图零回归」：
// 工厂（同 SVG 按 Group 切层）、实验室（一层一个文件）、单层图（woods/bigmap）
// 走三维函数必须与二维函数逐字相同 —— 包括占位层跳过与「无命中取最近中点」两条老语义。
func TestPickFloorAtFallsBackWithoutSamples(t *testing.T) {
	maps := loadRealMapsForTest(t)
	ids := []string{"factory4_day", "factory4_night", "laboratory", "woods", "bigmap"}
	checked := 0
	for _, id := range ids {
		m, ok := maps[id]
		if !ok {
			t.Fatalf("maps.json 里缺少 %s", id)
		}
		if len(m.FloorSamples) != 0 {
			t.Fatalf("%s 现在有 %d 条 FloorSamples，这条用例的前提（无样本图）不成立了",
				id, len(m.FloorSamples))
		}
		ys := []float64{-100000, -10000, -5000, -1, 0, 0.5, 1, 2.999, 3, 6.3, 10000, 100000}
		for _, f := range m.Floors {
			ys = append(ys, f.Low, f.High, (f.Low+f.High)/2)
		}
		for _, y := range ys {
			// x/z 取大值：无样本图压根不看它们，容易写错的地方正是「顺手用了它们」。
			for _, xz := range [][2]float64{{0, 0}, {123.45, -678.9}, {-10000, 10000}} {
				gotKey := PickFloorKeyAt(m, y, xz[0], xz[1])
				wantKey := PickFloorKey(m, y)
				if gotKey != wantKey {
					t.Errorf("%s y=%g x=%g z=%g：PickFloorKeyAt = %q，PickFloorKey = %q（无样本图必须逐字相同）",
						id, y, xz[0], xz[1], gotKey, wantKey)
				}
				gotImage := PickFloorImageAt(m, y, xz[0], xz[1])
				wantImage := PickFloorImage(m, y)
				if gotImage != wantImage {
					t.Errorf("%s y=%g x=%g z=%g：PickFloorImageAt = %q，PickFloorImage = %q",
						id, y, xz[0], xz[1], gotImage, wantImage)
				}
				checked++
			}
		}
	}
	if checked < 100 {
		t.Fatalf("只核对了 %d 组，覆盖不足（用例可能失效）", checked)
	}
	t.Logf("核对 %d 组无样本图判层（%v）", checked, ids)
}

// probeFloorMap 是生成路径用例的手搓图：两层高度区间完全相同（只靠高度分不开），
// 样本按 (x, z) + 高度区分 —— 与储备站/街区的真实形状一致。
func probeFloorMap() mapstate.Map {
	return mapstate.Map{
		Projection: mapstate.Projection{
			Image: "maps/Probe.svg", Name: "判层探针",
			Width: 100, Height: 100,
			A: 0.01, B: 0, C: 0.5, D: 0, E: 0.01, F: 0.5,
		},
		Title: "判层探针",
		Floors: []mapstate.Projection{
			{Image: "maps/Probe.svg", Name: "一层", Key: "1", Low: -100, High: 100},
			{Image: "maps/Probe.svg", Name: "二层", Key: "2", Low: -100, High: 100},
		},
		FloorSamples: []mapstate.FloorSample{
			{X: 10, Y: 0, Z: 10, Key: "1"},
			{X: 10, Y: 4, Z: 10, Key: "2"},
		},
		FloorSampleRadius:  8,
		FloorSampleYRadius: 3,
	}
}

// TestBuildPointLayersUsesFloorAt 是生成路径的判据（清单 02 的防回退闸门）：
// doors / caches / loot / spawns / switches / transits / weapons 的 F 字段必须是三维判层结果。
//
// 探针图的两层高度区间完全相同，所以：
//   - 站在二层样本上（y=4），二维 PickFloorKey 只能命中第一层；
//   - 三维 PickFloorKeyAt 走样本，命中二层。
//
// 七条路径里任何一条退回二维，下面的 F 断言就会红在具体字段上。
func TestBuildPointLayersUsesFloorAt(t *testing.T) {
	m := probeFloorMap()
	pos := srcPos{X: 10, Y: 4, Z: 10}
	wantKey := PickFloorKeyAt(m, pos.Y, pos.X, pos.Z)
	wantImage := PickFloorImageAt(m, pos.Y, pos.X, pos.Z)
	if wantKey != "maps/Probe.svg#key=2" || wantImage != "maps/Probe.svg" {
		t.Fatalf("探针图前置条件不成立：PickFloorKeyAt = %q、PickFloorImageAt = %q", wantKey, wantImage)
	}
	// 负控：同一条点位二维判层会落到一层，所以下面的断言有判别力。
	if old := PickFloorKey(m, pos.Y); old == wantKey {
		t.Fatalf("负控不成立：二维 PickFloorKey 也得到 %q，这条用例分辨不出版本差异", old)
	}

	src := srcMap{
		NormalizedName:    "probe",
		Locks:             []srcLock{{LockType: "door", Key: "key-1", Position: pos}},
		LootContainers:    []srcContainer{{LootContainer: containerBarrel, Position: pos}, {LootContainer: "other", Position: pos}},
		Spawns:            []srcSpawn{{Position: pos, Sides: []string{"scav"}}},
		Switches:          []srcSwitch{{SwitchType: "拉闸", Position: pos}},
		Transits:          []srcPoint{{Position: pos}},
		StationaryWeapons: []srcPoint{{Position: pos}},
	}
	pts := buildPointLayers(m, src, func(id string) string { return id })

	type row struct {
		name string
		n    int
		keys []string
	}
	rows := []row{
		{"doors", len(pts.Doors), nil},
		{"caches", len(pts.Caches), nil},
		{"loot", len(pts.Loot), nil},
		{"spawns", len(pts.Spawns), nil},
		{"switches", len(pts.Switches), nil},
		{"transits", len(pts.Transits), nil},
		{"weapons", len(pts.Weapons), nil},
	}
	for _, d := range pts.Doors {
		rows[0].keys = append(rows[0].keys, d.F)
	}
	for _, c := range pts.Caches {
		rows[1].keys = append(rows[1].keys, c.F)
	}
	for _, l := range pts.Loot {
		rows[2].keys = append(rows[2].keys, l.F)
	}
	for _, s := range pts.Spawns {
		rows[3].keys = append(rows[3].keys, s.F)
	}
	for _, s := range pts.Switches {
		rows[4].keys = append(rows[4].keys, s.F)
	}
	for _, tr := range pts.Transits {
		rows[5].keys = append(rows[5].keys, tr.F)
	}
	for _, w := range pts.Weapons {
		rows[6].keys = append(rows[6].keys, w.F)
	}
	for i, r := range rows {
		// 每条路径都要真的产出点位：0 条意味着这条路径没被覆盖到（断言会空转）。
		wantCount := 1
		if i == 2 { // caches 只认埋藏桶/草盖（两个容器里只有一个算），loot 两条容器都收
			wantCount = 2
		}
		if r.n != wantCount {
			t.Errorf("%s：产出 %d 个点位，want %d（这条路径没被覆盖到）", r.name, r.n, wantCount)
			continue
		}
		for j, f := range r.keys {
			if f != wantKey {
				t.Errorf("%s 第 %d 个点位：F = %q，want %q（生成侧必须走 PickFloorKeyAt）",
					r.name, j, f, wantKey)
			}
		}
	}
}

// TestBuildTaskZoneUsesFloorAt 锁任务区块那条路径：zones 的 Image / Floor 都必须来自三维判层。
// 退回二维的后果是区域框画在玩家永远不在的那一层，前端 zoneOnFloor 判否 → 图上没有框。
func TestBuildTaskZoneUsesFloorAt(t *testing.T) {
	m := probeFloorMap()
	pos := srcPos{X: 10, Y: 4, Z: 10}
	wantKey := PickFloorKeyAt(m, pos.Y, pos.X, pos.Z)
	wantImage := PickFloorImageAt(m, pos.Y, pos.X, pos.Z)
	if old := PickFloorKey(m, pos.Y); old == wantKey {
		t.Fatalf("负控不成立：二维 PickFloorKey 也得到 %q", old)
	}

	zone, ok := buildTaskZone(m, "probe", srcTaskZone{
		Map:      "probe",
		Position: pos,
		Outline: []srcPos{
			{X: 9, Y: 4, Z: 9},
			{X: 11, Y: 4, Z: 9},
			{X: 11, Y: 4, Z: 11},
		},
		Top: 5, Bottom: 3,
	})
	if !ok {
		t.Fatal("探针区域应当落在底图范围内，buildTaskZone 却判了 false")
	}
	if zone.Image != wantImage {
		t.Errorf("zone.Image = %q，want %q（必须走 PickFloorImageAt）", zone.Image, wantImage)
	}
	if zone.Floor != wantKey {
		t.Errorf("zone.Floor = %q，want %q（必须走 PickFloorKeyAt）", zone.Floor, wantKey)
	}
	if len(zone.Poly) != 3 {
		t.Errorf("zone.Poly 有 %d 个点，want 3", len(zone.Poly))
	}
	if zone.Map != "probe" {
		t.Errorf("zone.Map = %q，want probe", zone.Map)
	}

	// 区域中心落到底图外时要整条丢掉（与旧版的 continue 语义一致）。
	if _, ok := buildTaskZone(m, "probe", srcTaskZone{
		Position: srcPos{X: -100000, Y: 4, Z: -100000},
		Outline:  []srcPos{{}, {}, {}},
	}); ok {
		t.Error("中心点在底图外时 buildTaskZone 必须返回 false")
	}
}

// TestPointLayersMatchOnRealMaps 把生成路径也接到真实数据上：
// 储备站/街区每个标定点都造一个「所有点图层都落在这一点」的 srcMap，
// 断言七个 F 字段全等于 FloorAt 的楼层键（差异 0）。
//
// 这一条只能走纯函数：Run 会联网下载，不能在单测里跑。
func TestPointLayersMatchOnRealMaps(t *testing.T) {
	maps := loadRealMapsForTest(t)
	total := 0
	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		m := maps[id]
		for i, s := range m.FloorSamples {
			// 样本点是「踩过的地板」，用它当点位就是最贴近真实数据的一类输入。
			pos := srcPos{X: s.X, Y: s.Y, Z: s.Z}
			u, v := MapProjection(m, pos.X, pos.Z)
			if !InsideBase(u, v) {
				continue // 底图外的点位生成期本来就会丢，不算差异
			}
			want := mapstate.FloorKey(m.FloorAt(pos.Y, pos.X, pos.Z))
			src := srcMap{
				Locks:             []srcLock{{LockType: "door", Key: "k", Position: pos}},
				LootContainers:    []srcContainer{{LootContainer: containerBox, Position: pos}},
				Spawns:            []srcSpawn{{Position: pos}},
				Switches:          []srcSwitch{{Position: pos}},
				Transits:          []srcPoint{{Position: pos}},
				StationaryWeapons: []srcPoint{{Position: pos}},
			}
			pts := buildPointLayers(m, src, func(string) string { return "钥匙" })
			// 每条路径都必须真产出点位；哪条没产出就红在哪条上（否则下面的下标会 panic，
			// 或者断言空转成「没有可比的字段」）。
			if len(pts.Doors) != 1 || len(pts.Caches) != 1 || len(pts.Loot) != 1 || len(pts.Spawns) != 1 ||
				len(pts.Switches) != 1 || len(pts.Transits) != 1 || len(pts.Weapons) != 1 {
				t.Fatalf("%s 第 %d 条样本：七条路径的产出数量是 %d/%d/%d/%d/%d/%d/%d，每条都该是 1",
					id, i, len(pts.Doors), len(pts.Caches), len(pts.Loot), len(pts.Spawns),
					len(pts.Switches), len(pts.Transits), len(pts.Weapons))
			}
			got := []string{pts.Doors[0].F, pts.Caches[0].F, pts.Loot[0].F, pts.Spawns[0].F,
				pts.Switches[0].F, pts.Transits[0].F, pts.Weapons[0].F}
			for j, f := range got {
				if f != want {
					t.Fatalf("%s 第 %d 条样本 (x=%g, y=%g, z=%g) 第 %d 个点图层：F = %q，want %q",
						id, i, s.X, s.Y, s.Z, j, f, want)
				}
			}
			total++
		}
	}
	if total != 109 {
		t.Fatalf("一共核对了 %d 条样本，want 109", total)
	}
	t.Logf("生成路径核对 %d 条标定样本 × 7 个点图层：差异 0", total)
}

// ---- 储备站 / 街区资源点楼层标识（清单 03）----
//
// 这两张图的 6 层共用一张底图（FloorKey = Image + "#key=" + Key），前端 `floorMatch(p)`
// 对**已知层**做的是 `p.f === floorKey` 精确比对。loot.json 是这套比对的唯一数据源，
// 它的 f 一旦退回空串或写成裸楼层号（"1"/"-1"），储备站 770 个、街区 980 个资源点会
// 一次性静默消失 —— 不报错，只是切层时图上一个点都没有。
//
// 所以这条用例读仓库里真实的 loot.json / maps.json / web/app.js 三个文件：
// 数据文件被重生成错、被手改成非法标识、或前端把未知层兜底删了，都会红在这里。

// lootFixture 是读出来的那一份真实 loot.json。
type lootFixture struct {
	maps map[string]mapstate.Map
	loot map[string][]lootPoint
}

// readLootFixture 读仓库根目录（本包在 internal/updater 下，退两层）的 loot.json + maps.json。
func readLootFixture(t *testing.T) lootFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "loot.json"))
	if err != nil {
		t.Fatalf("读仓库根目录的 loot.json 失败：%v", err)
	}
	var loot map[string][]lootPoint
	if err := json.Unmarshal(raw, &loot); err != nil {
		t.Fatalf("解析 loot.json 失败：%v", err)
	}
	return lootFixture{maps: loadRealMapsForTest(t), loot: loot}
}

// legalKeys 把合法楼层标识集合摊成有序切片，只用于失败信息（让报错能直接看出合法值）。
func legalKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestLootJSONReserveAndStreetsFloorKeysValid 锁「储备站 / 街区资源点已按三维判层补齐楼层」。
//
// 判据四条，缺一条就会出现「改了也没人发现」：
//  1. 两个键都在、点数非空（整键被删掉时下面的循环会空转成绿）；
//  2. 每一个非空 f 都是该图 maps.json 里真实存在的 FloorKey —— 杜绝拼写错误、
//     裸楼层号（"1"/"-1"）与别的图的底图路径混进来；
//  3. 已知层覆盖率 ≥ 90%，且至少铺满 4 个不同楼层（只往一层糊满也会「覆盖率 100%」，
//     但那等于没有切层）；
//  4. 同一 (u, v, f) 不重复 —— 与 Run 里那条去重规则（%.3f|%.3f|%s）同构。
//
// 判别力（负控）：同一条数据把 f 换成二维判层（PickFloorKey(m, y) 没有 x/z 可喂，
// 直接用楼层号当 f）立刻会在第 2 条上红；把 f 清空则第 3 条红。
func TestLootJSONReserveAndStreetsFloorKeysValid(t *testing.T) {
	fx := readLootFixture(t)
	// 点数下限是实测基线的零头（储备站 770 / 街区 980）：数据被换掉一半时会先红。
	wantMin := map[string]int{"rezervbase": 700, "tarkovstreets": 900}

	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		rows, ok := fx.loot[id]
		if !ok {
			t.Fatalf("loot.json 里没有 %s", id)
		}
		if len(rows) < wantMin[id] {
			t.Fatalf("%s：loot.json 只有 %d 个资源点，至少 %d（数据被换掉或生成失败）",
				id, len(rows), wantMin[id])
		}
		m, ok := fx.maps[id]
		if !ok {
			t.Fatalf("maps.json 里没有 %s", id)
		}
		if len(m.Floors) < 2 || len(m.FloorSamples) == 0 {
			t.Fatalf("%s：Floors %d 层、FloorSamples %d 条 —— 前置条件不成立（这张图本该是多层图）",
				id, len(m.Floors), len(m.FloorSamples))
		}
		// 合法标识集合：本图每一条楼层条目的 FloorKey（前端 floorMatch 的 floorKey 同一套）。
		legal := make(map[string]bool, len(m.Floors))
		for _, f := range m.Floors {
			legal[mapstate.FloorKey(f)] = true
		}

		known, unknown := 0, 0
		perFloor := map[string]int{}
		seen := make(map[string]bool, len(rows))
		for i, p := range rows {
			sig := fmt.Sprintf("%.3f|%.3f|%s", p.U, p.V, p.F)
			if seen[sig] {
				t.Errorf("%s 第 %d 个资源点：(%g, %g) 楼层 %q 重复（生成期 %.3f|%.3f|%s 去重漏了）",
					id, i, p.U, p.V, p.F, p.U, p.V, p.F)
			}
			seen[sig] = true
			if p.U < -0.08 || p.U > 1.08 || p.V < -0.08 || p.V > 1.08 {
				t.Errorf("%s 第 %d 个资源点：(%g, %g) 落在底图范围外（生成期 InsideBase 应当已滤掉）",
					id, i, p.U, p.V)
			}
			if p.F == "" {
				// 未知层是合法兜底（官方源里匹配不到坐标的点），前端 `if (!p.f) return true` 让它始终可见。
				unknown++
				continue
			}
			if !legal[p.F] {
				t.Errorf("%s 第 %d 个资源点 (%g, %g)：f = %q 不是本图 maps.json 里的楼层标识（合法值 %v）",
					id, i, p.U, p.V, p.F, legalKeys(legal))
			}
			known++
			perFloor[p.F]++
		}
		total := known + unknown
		if total != len(rows) {
			t.Fatalf("%s：统计 %d 条与点数 %d 不一致", id, total, len(rows))
		}
		// 覆盖率门槛：已知层 ≥ 90%（清单 03 实测储备站 100%、街区 100%）。
		if known*100 < total*90 {
			t.Errorf("%s：已知层 %d/%d = %d%%，低于 90%%（楼层信息没补齐；未知层 %d 个）",
				id, known, total, known*100/total, unknown)
		}
		// 至少铺满 4 个不同楼层：只往一层糊满同样能到 100%，但那就等于没有切层。
		if len(perFloor) < 4 {
			t.Errorf("%s：只有 %d 个楼层有资源点（%v），多层图至少该有 4 层",
				id, len(perFloor), perFloor)
		}
		t.Logf("%s：%d 个资源点，已知层 %d（%d%%）、未知层 %d，分布 %v",
			id, total, known, known*100/total, unknown, perFloor)
	}
}

// TestLootJSONFloorDistributionBaseline 钉住两张图的逐层点数基线（清单 03 重算结果）。
//
// 为什么要把具体数字写死：上一层用例只查「f 合法 + 覆盖率 ≥ 90%」。把整张图的 f 全写成
// 同一层（比如都写 "#key=1"）同样合法、覆盖率也 100%，但那样等于完全没切层 ——
// 而切层正是这张单子的目的。逐层点数一变，说明生成时的判层规则（三维 vs 二维、
// 有没有 FloorSamples、样本半径）被换过，必须人工复核一遍再更新基线。
//
// 基线来源：2026-12-14 按 internal/updater 的 PickFloorKeyAt 从官方
// https://json.tarkov.dev/regular/maps 重算（储备站 770 点、街区 980 点）。
func TestLootJSONFloorDistributionBaseline(t *testing.T) {
	fx := readLootFixture(t)
	want := map[string]map[string]int{
		// 地下 + 1~5 层（储备站没有四层资源点，这是数据本身如此，不是漏算）。
		"rezervbase": {
			"maps/Reserve.svg#key=-1": 10,
			"maps/Reserve.svg#key=1":  732,
			"maps/Reserve.svg#key=2":  18,
			"maps/Reserve.svg#key=3":  7,
			"maps/Reserve.svg#key=5":  3,
		},
		"tarkovstreets": {
			"maps/StreetsOfTarkov.svg#key=-1": 15,
			"maps/StreetsOfTarkov.svg#key=1":  758,
			"maps/StreetsOfTarkov.svg#key=2":  145,
			"maps/StreetsOfTarkov.svg#key=3":  37,
			"maps/StreetsOfTarkov.svg#key=4":  22,
			"maps/StreetsOfTarkov.svg#key=5":  3,
		},
	}
	for _, id := range []string{"rezervbase", "tarkovstreets"} {
		rows := fx.loot[id]
		got := map[string]int{}
		for _, p := range rows {
			got[p.F]++
		}
		for key, n := range want[id] {
			if got[key] != n {
				t.Errorf("%s 楼层 %q：%d 个资源点，基线是 %d（判层规则被换过？）", id, key, got[key], n)
			}
		}
		for key, n := range got {
			if _, ok := want[id][key]; !ok {
				t.Errorf("%s：多出楼层键 %q（%d 个点），基线里没有这一层", id, key, n)
			}
		}
		sum := 0
		for _, n := range got {
			sum += n
		}
		if sum != len(rows) {
			t.Fatalf("%s：逐层合计 %d 与点数 %d 不一致", id, sum, len(rows))
		}
		t.Logf("%s：%d 个资源点按层分布 %v", id, len(rows), got)
	}
}

// TestWebFloorMatchKeepsUnknownVisible 静态核对前端 web/app.js 的未知层兜底还在。

// ---- 数据更新中断日志 / 启动自动恢复 / 整套版本清单（清单 06）----

// withInterruptOn 注入「替换第 targetIndex 个文件后进程突然终止」：
// 钩子在 replace 阶段返回错误，commitDataFiles 不执行内存回滚，
// .new.<pid> / .bak.<pid> / journal 原样留在磁盘上，用来模拟被强杀。
func withInterruptOn(t *testing.T, targetIndex int) {
	t.Helper()
	prev := onCommitStep
	onCommitStep = func(stage string, index int, name string) error {
		if stage == "replace" && index == targetIndex {
			return errors.New("模拟进程在替换 " + name + " 后被强杀")
		}
		return nil
	}
	t.Cleanup(func() { onCommitStep = prev })
}

// assertNoJournalOrManifestResidue 断言中断日志已被清理（恢复后不应残留）。
func assertNoJournalResidue(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{dataJournalFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("中断日志 %s 应已删除（%v）", name, err)
		}
	}
}

// TestRecoverOnStartAfterInterrupt 逐个模拟「首个 / 中间 / 末个」文件替换时进程被强杀，
// 随后调用 RecoverOnStart 模拟重启：整批文件必须全部恢复成更新前的一套旧版，
// 零半新半旧、零临时文件与 journal 残留。
func TestRecoverOnStartAfterInterrupt(t *testing.T) {
	names := []string{"doors.json", "loot.json", "tasks.json"}
	oldContent := map[string]string{
		"doors.json": `{"old":"doors"}`,
		"loot.json":  `{"old":"loot"}`,
		"tasks.json": `{"old":"tasks"}`,
	}
	newContent := map[string]string{
		"doors.json": `{"new":"doors"}`,
		"loot.json":  `{"new":"loot"}`,
		"tasks.json": `{"new":"tasks"}`,
	}
	cases := []struct {
		name  string
		index int
	}{
		{"首个文件替换后中断", 0},
		{"中间文件替换后中断", 1},
		{"末个文件替换后中断", 2},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, n := range names {
				writeOld(t, dir, n, oldContent[n])
			}
			withInterruptOn(t, c.index)

			files := make([]pendingDataFile, 0, len(names))
			for _, n := range names {
				files = append(files, pendingDataFile{name: n, data: []byte(newContent[n])})
			}
			err := commitDataFiles(dir, files)
			if err == nil {
				t.Fatal("模拟中断必须返回错误（代表进程没有走完）")
			}
			// 中断现场：必须留下 journal（否则这条用例没有模拟到崩溃）。
			if _, statErr := os.Stat(filepath.Join(dir, dataJournalFile)); statErr != nil {
				t.Fatalf("中断后应留下 %s：%v", dataJournalFile, statErr)
			}
			// 立刻把钩子还原，避免后续操作受当前子用例的注入影响。
			onCommitStep = nil

			// 模拟重启：先让钩子恢复生产默认（不拦截），再执行启动恢复。
			onCommitStep = nil
			report := RecoverOnStart(dir)
			if !report.Recovered {
				t.Fatalf("有中断日志时 RecoverOnStart 应走恢复分支：%+v", report)
			}

			// 整批文件必须恢复为更新前一致的一套旧版：零半新半旧。
			for _, n := range names {
				got := readOrEmpty(t, filepath.Join(dir, n))
				if got != oldContent[n] {
					t.Fatalf("%s 恢复后应为旧版 %q，实际 %q（出现半新半旧或未恢复）", n, oldContent[n], got)
				}
			}
			assertNoDataTempResidue(t, dir)
			assertNoJournalResidue(t, dir)
			if len(report.Warnings) > 0 {
				t.Fatalf("正常恢复不应产生告警：%v", report.Warnings)
			}
		})
	}
}

// TestRecoverOnStartReplaysBrandNewFilesAndCleansTemps：更新前不存在的新文件在中断后
// 必须被撤回（不能留下半成品），孤立临时文件与 journal 清理干净。
func TestRecoverOnStartReplaysBrandNewFilesAndCleansTemps(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, "doors.json", `{"old":true}`)
	withInterruptOn(t, 1)

	err := commitDataFiles(dir, []pendingDataFile{
		{name: "doors.json", data: []byte(`{"new":true}`)},
		{name: "caches.json", data: []byte(`{"new":true}`)}, // 更新前不存在
	})
	if err == nil {
		t.Fatal("模拟中断必须返回错误")
	}
	onCommitStep = nil

	report := RecoverOnStart(dir)
	if !report.Recovered {
		t.Fatalf("应走恢复分支：%+v", report)
	}
	if got := readOrEmpty(t, filepath.Join(dir, "doors.json")); got != `{"old":true}` {
		t.Fatalf("doors.json 应恢复旧版，实际 %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "caches.json")); !os.IsNotExist(statErr) {
		t.Fatalf("更新前不存在的 caches.json 应被撤回，实际还在（%v）", statErr)
	}
	assertNoDataTempResidue(t, dir)
	assertNoJournalResidue(t, dir)
}

// TestRecoverOnStartNoJournalChecksManifest：正常落盘应生成 data-manifest.json 且摘要与
// 新文件一致；没有 journal 时启动恢复只清孤立临时文件并核验整套版本清单，
// 损坏或缺失的文件必须进入 report.Warnings。
func TestRecoverOnStartNoJournalChecksManifest(t *testing.T) {
	dir := t.TempDir()
	files := []pendingDataFile{
		{name: "doors.json", data: []byte(`{"new":"doors"}`)},
		{name: "tasks.json", data: []byte(`{"updated":"2026-12-14","tasks":[]}`)},
	}
	if err := commitDataFiles(dir, files); err != nil {
		t.Fatalf("正常落盘失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, dataJournalFile)); !os.IsNotExist(err) {
		t.Fatalf("成功落盘后不应残留 %s", dataJournalFile)
	}

	raw, err := os.ReadFile(filepath.Join(dir, dataManifestFile))
	if err != nil {
		t.Fatalf("成功落盘后应写出 %s：%v", dataManifestFile, err)
	}
	var manifest dataManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("%s 不是合法 JSON：%v", dataManifestFile, err)
	}
	if manifest.Batch == "" || manifest.Updated == "" || manifest.Source == "" {
		t.Fatalf("整套版本清单缺少批次/时间/来源：%+v", manifest)
	}
	if len(manifest.Files) != len(files) {
		t.Fatalf("清单应记录 %d 个文件，实际 %d 个", len(files), len(manifest.Files))
	}
	for _, mf := range manifest.Files {
		if mf.Name == "" || mf.Stamp == "" || mf.Size <= 0 {
			t.Fatalf("清单条目缺少 stamp/size：%+v", mf)
		}
	}

	// 正常核验：通过。
	report := RecoverOnStart(dir)
	if !report.ManifestChecked || !report.ManifestOK || len(report.Warnings) != 0 {
		t.Fatalf("完整一致的清单应核验通过：%+v", report)
	}

	// 损坏一个文件 → 必须报警。
	if err := os.WriteFile(filepath.Join(dir, "doors.json"), []byte(`{"tampered":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 再删掉一个文件 → 必须报警。
	if err := os.Remove(filepath.Join(dir, "tasks.json")); err != nil {
		t.Fatal(err)
	}
	// 放一个孤立临时文件 → 应被清理。
	if err := os.WriteFile(filepath.Join(dir, "orphan.json.new.1234"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	report = RecoverOnStart(dir)
	if !report.ManifestChecked {
		t.Fatal("应执行清单核验")
	}
	if report.ManifestOK {
		t.Fatal("文件损坏/缺失时清单核验不能判 OK")
	}
	if len(report.Warnings) < 2 {
		t.Fatalf("应至少报告损坏与缺失两处告警，实际：%v", report.Warnings)
	}
	if report.CleanedTemps != 1 {
		t.Fatalf("应清掉 1 个孤立临时文件，实际 %d", report.CleanedTemps)
	}
	assertNoDataTempResidue(t, dir)
}

// 判据是源码里的那一行 `if (!p.f) return true;`：它让「没有楼层信息的点位」在任何楼层都可见。
// 删掉它，储备站/街区里将来重新出现的未知层点位就会在切层时静默消失（不报错），
// 而这正是清单 03 要保留的兜底语义。同时确认已知层走的是与 FloorKey 同构的精确比对。
func TestWebFloorMatchKeepsUnknownVisible(t *testing.T) {
	path := filepath.Join("..", "..", "web", "app.js")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s 失败：%v", path, err)
	}
	src := string(raw)
	start := strings.Index(src, "function floorMatch(p)")
	if start < 0 {
		t.Fatal("web/app.js 里找不到 function floorMatch(p)")
	}
	end := strings.Index(src[start:], "\nfunction ")
	if end < 0 {
		t.Fatal("web/app.js 的 floorMatch 没有闭合（找不到下一个函数声明）")
	}
	body := src[start : start+end]
	for _, want := range []string{
		"if (!p.f) return true;", // 未知层始终可见
		"if (floors.some(f => floorKeyOf(f) === p.f)) return p.f === floorKey;", // 已知层精确匹配
	} {
		if !strings.Contains(body, want) {
			t.Errorf("web/app.js 的 floorMatch 里缺少 %q（当前实现：\n%s）", want, body)
		}
	}
}
