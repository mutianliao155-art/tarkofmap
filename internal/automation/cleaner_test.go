package automation

// 截图清理的两组回归（从根目录 cleaner_test.go 迁过来）：
//  1. 归属判据：只有精确登记（MarkAutoShotFile）的文件才可能被收走，手动截图、
//     归属不明的一律保留；时间戳（MarkAutoShot）只作历史记录，绝不参与清理判定；
//  2. 防误删红线：没有 shotclean.json 时默认不动、shotMinAge 没到的不收、
//     shotmarks.json 的老格式（只有 marks）照样能读，且清理只把文件挪进可恢复暂存区。
//
// 程序目录由 SetAppDirProvider 注入 t.TempDir()：autoshot.json / shotclean.json /
// shotmarks.json 与「清理截图.bat」全部落在临时目录，绝不碰用户的真实 exe 目录。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"tarkovmap/internal/mapstate"
)

// withTempAppDir 把程序目录指到本次临时目录，用例结束后还原。
//
// 传函数而不是字符串：子包内部每次写文件都重新问一遍目录，所以用例中途换目录也生效
// （与根目录 fsutil_bridge.go 注入 exeFolder 的做法一致）。
func withTempAppDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := appDir
	SetAppDirProvider(func() string { return dir })
	t.Cleanup(func() {
		appDirMu.Lock()
		appDir = prev
		appDirMu.Unlock()
	})
	return dir
}

func touchShot(t *testing.T, dir, name string, mod time.Time) string {
	t.Helper()
	return writeShotBytes(t, dir, name, mod, "x")
}

// writeShotBytes 造一张带指定内容的截图，用来验证「进暂存区 / 恢复回来」字节没被改。
func writeShotBytes(t *testing.T, dir, name string, mod time.Time, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %s: %v", name, err)
	}
	return path
}

// stagedNames 列出暂存区里的文件名（目录不存在时是空切片）。
func stagedNames(t *testing.T, dir string) []string {
	t.Helper()
	files, err := ListStagedShots(dir)
	if err != nil {
		t.Fatalf("ListStagedShots: %v", err)
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}
	return names
}

// resetShotCleanForTest 清空清理状态机的累计量与 5 秒扫描缓存，让每条用例从零开始
// （这些是包级状态，上一条用例的 StagedCount / Deleted 会漏到下一条）。
func resetShotCleanForTest(t *testing.T) {
	t.Helper()
	shotClean.Lock()
	shotClean.Total, shotClean.Auto = 0, 0
	shotClean.Deleted, shotClean.Freed = 0, 0
	shotClean.Last, shotClean.Error = "", ""
	shotClean.Folder, shotClean.Scanned = "", time.Time{}
	shotClean.Running = false
	shotClean.PendingBat, shotClean.PendingCount, shotClean.PendingBytes = "", 0, 0
	shotClean.StagedCount, shotClean.StagedDir = 0, ""
	shotClean.LastStaged = 0
	shotClean.Unlock()
}

// resetShotMarksForClean 清空内存里的标记与精确登记，让每条用例从零开始。
func resetShotMarksForClean(t *testing.T) {
	t.Helper()
	ResetShotMarksForTest()
	t.Cleanup(ResetShotMarksForTest)
}

func TestIsAutoShotWindow(t *testing.T) {
	withTempAppDir(t)
	resetShotMarksForClean(t)

	now := time.Now()
	MarkAutoShot(now)

	cases := []struct {
		offset time.Duration
		want   bool
	}{
		{0, true},
		{2 * time.Second, true},
		{5 * time.Second, true},
		{6 * time.Second, false},
		{-2 * time.Second, false},
		{-31 * time.Second, false},
	}
	for _, c := range cases {
		if got := isAutoShot(now.Add(c.offset)); got != c.want {
			t.Errorf("isAutoShot(%+v) = %v, want %v", c.offset, got, c.want)
		}
	}
}

func TestRunShotCleanKeepsNewestAndSkipsManual(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":true,"keep":20}`), 0o644); err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-60 * time.Minute)
	for i := 0; i < 25; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		name := "a" + itoa(i) + ".png"
		touchShot(t, dir, name, mod)
		MarkAutoShot(mod.Add(-2 * time.Second)) // 按键在写盘前 2 秒
		MarkAutoShotFile(name)                  // 归属只认精确登记
	}
	// 手动截图：没有登记过，必须留着。
	touchShot(t, dir, "m1.png", base.Add(-30*time.Minute))
	touchShot(t, dir, "m2.png", time.Now().Add(-2*time.Minute))

	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0（清理只挪进暂存区，不永久删除）", deleted)
	}
	staged := stagedNames(t, dir)
	if len(staged) != 5 {
		t.Fatalf("暂存区应有 5 张，实际 %d：%v", len(staged), staged)
	}
	for i := 0; i < 5; i++ {
		name := "a" + itoa(i) + ".png"
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s 应被收进暂存区", name)
		}
	}
	for i := 5; i < 25; i++ {
		name := "a" + itoa(i) + ".png"
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s should be kept: %v", name, err)
		}
	}
	for _, name := range []string{"m1.png", "m2.png"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("manual %s must be kept: %v", name, err)
		}
	}
}

func TestRunShotCleanDisabled(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":false,"keep":20}`), 0o644); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-40 * time.Minute)
	for i := 0; i < 22; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		name := "f" + itoa(i) + ".png"
		touchShot(t, dir, name, mod)
		MarkAutoShot(mod)
		MarkAutoShotFile(name) // 归属只认精确登记
	}
	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0 when disabled", deleted)
	}
	if got := stagedNames(t, dir); len(got) != 0 {
		t.Fatalf("关闭时不该动任何文件，暂存区却是 %v", got)
	}
	forceDeleted, _, err := RunShotClean(dir, true)
	if err != nil {
		t.Fatalf("force RunShotClean: %v", err)
	}
	if forceDeleted != 0 {
		t.Fatalf("force deleted = %d, want 0（只挪进暂存区）", forceDeleted)
	}
	got := stagedNames(t, dir)
	if len(got) != 2 {
		t.Fatalf("强制清理应把最旧 2 张收进暂存区，实际 %d：%v", len(got), got)
	}
}

// ===== v1.3.12：手动截图误删修复的回归 =====
//
// 这一组用例锁死两件事：
//  1. 没有 shotclean.json 时默认**不删**（默认开启永久删除 = 把未验证的判据接到用户唯一的截图目录）；
//  2. 只有时间戳标记的老判据必须做碰撞检测 —— 3~5 秒的自动间隔让相邻窗口首尾相连，
//     逐文件独立落窗会把落在这段时间里的手动截图一起算成自动截图并删掉。

// shotNameAt 造一个游戏同形的截图文件名（带游戏时间），保证排序走名字而不是 mtime。
func shotNameAt(t time.Time, tag string) string {
	return t.Format("2006-01-02[15-04]") + "_" + tag + ".png"
}

// TestShotCleanDefaultsDisabledWithoutConfig 是默认值的安全检查：
// 没写过 shotclean.json 就不能删任何东西，且 Keep 仍是 300。
func TestShotCleanDefaultsDisabledWithoutConfig(t *testing.T) {
	dir := withTempAppDir(t)

	cfg := LoadShotCleanConfig()
	if cfg.Enabled {
		t.Fatalf("没有 shotclean.json 时 Enabled 必须为 false，实际 true")
	}
	if cfg.Keep != 300 {
		t.Fatalf("默认 Keep 应为 300，实际 %d", cfg.Keep)
	}

	// 显式保存过的配置按配置值生效（不能被默认值盖掉）。
	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 120}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}
	if cfg := LoadShotCleanConfig(); !cfg.Enabled || cfg.Keep != 120 {
		t.Fatalf("显式配置未生效: %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(dir, "shotclean.json")); err != nil {
		t.Fatalf("配置没落在注入的程序目录里：%v", err)
	}
}

// TestRunShotCleanKeepsManualInOverlappingWindows 等价于审查报告的 TestAuditManual：
// 301 张每 5 秒一张的截图（只记了时间戳、一张都没登记）+ 首张按键后 2 秒插进来的一张
// 手动截图，Keep=300、Enabled=true。
//
// 旧实现按时间窗连通分量认领，这里会删掉 2 张（含手动那张）；现在时间戳完全不参与
// 删除判定 → 一张都不该动。这条用例因此兼作「仅凭时间戳不删图」的红线。
func TestRunShotCleanKeepsManualInOverlappingWindows(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 300}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	start := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	for i := 0; i < 301; i++ {
		when := start.Add(time.Duration(5*i) * time.Second)
		MarkAutoShot(when)
		touchShot(t, dir, shotNameAt(when, "auto"+itoa(i)), when)
	}
	manual := touchShot(t, dir, shotNameAt(start.Add(2*time.Second), "manual"), start.Add(2*time.Second))

	if _, _, err := RunShotClean(dir, false); err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("手动截图被删了（重叠时间窗误判）: %v", err)
	}
	if staged := stagedNames(t, dir); len(staged) != 0 {
		t.Fatalf("只有时间戳、没有精确登记就不该动任何文件，暂存区却是 %v", staged)
	}
	// 301 张自动截图都没登记 → 一张都不该被收走，302 张全在。
	left, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 302 {
		t.Fatalf("没有精确登记时不该动任何文件，剩下 %d 张，应为 302", len(left))
	}
}

// TestRunShotCleanKeepsAmbiguousBatch 覆盖三种「归属不明」：
// 同秒多张 PNG、混入无关 PNG、有没有时间戳但没登记的文件 —— 都必须原样保留。
// 同时放一批精确登记的自动截图，保证这条用例在判据退化时真的会红
// （不然「一张都没收」可能只是因为没超过 Keep）。
func TestRunShotCleanKeepsAmbiguousBatch(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	base := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	// 30 张精确登记的自动截图（间隔 1 分钟）→ Keep=20 时最旧 10 张要进暂存区。
	for i := 0; i < 30; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		MarkAutoShot(when)
		touchShot(t, dir, name, when)
		MarkAutoShotFile(name) // 归属只认精确登记
	}
	// 同一秒按了两次键、却落了三张图：这三张都没登记 → 谁的不明，一张都不动。
	same := base.Add(10*time.Minute + 30*time.Second)
	MarkAutoShot(same)
	MarkAutoShot(same)
	var burst []string
	for i := 0; i < 3; i++ {
		burst = append(burst, touchShot(t, dir, shotNameAt(same, "burst"+itoa(i)), same))
	}
	// 混进目录的无关 PNG：没有任何按键标记，永远不能碰。
	unrelated := touchShot(t, dir, shotNameAt(base.Add(2*time.Hour), "other"), base.Add(2*time.Hour))
	// 没有标记的历史旧文件（老版本留下的、或玩家自己的）：同样必须保留。
	legacy := touchShot(t, dir, shotNameAt(base.Add(3*time.Hour), "legacy"), base.Add(3*time.Hour))

	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0（只挪进暂存区）", deleted)
	}
	for _, path := range append(burst, unrelated, legacy) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s 归属不明，必须保留: %v", filepath.Base(path), err)
		}
	}
	// 30 张自动截图里只该剩 20 张，另外 10 张在暂存区。
	autoLeft := 0
	for i := 0; i < 30; i++ {
		name := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			autoLeft++
		}
	}
	if autoLeft != 20 {
		t.Fatalf("已登记的自动截图应剩 20 张，实际 %d 张", autoLeft)
	}
	if staged := stagedNames(t, dir); len(staged) != 10 {
		t.Fatalf("暂存区应有 10 张，实际 %d：%v", len(staged), staged)
	}
}

// TestRunShotCleanRegisteredFiles 验证精确归属路径：登记过的文件按 Keep 正常收走，
// 同一时间段里没登记的手动截图必须留着。
func TestRunShotCleanRegisteredFiles(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	base := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	// 25 张自动截图：每张都精确登记（间隔 1 分钟，时间窗互不重叠）。
	for i := 0; i < 25; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShot(when)
		MarkAutoShotFile(name)
	}
	// 与第 10 张同一秒落盘的手动截图：没登记，必须留着。
	manualWhen := base.Add(10 * time.Minute)
	manual := touchShot(t, dir, shotNameAt(manualWhen, "manual"), manualWhen)

	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0（只挪进暂存区）", deleted)
	}
	for i := 0; i < 5; i++ {
		name := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s 应该被收进暂存区（已登记且超出 Keep）", name)
		}
	}
	if staged := stagedNames(t, dir); len(staged) != 5 {
		t.Fatalf("暂存区应有 5 张，实际 %d：%v", len(staged), staged)
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("未登记的同秒手动截图必须保留: %v", err)
	}
}

// TestObserveNewShotFileOnlyClaimsUnambiguous 锁住 TryAutoShot 的归属判据：
// 观察窗口内恰好 1 张新增 PNG 才登记；0 张或 ≥2 张一律不登记（归属不明就保留）。
func TestObserveNewShotFileOnlyClaimsUnambiguous(t *testing.T) {
	dir := t.TempDir()
	// 必须把程序目录也指到临时目录：登记会落盘 shotmarks.json，
	// 否则会往真实 exe 目录的 shotmarks.json 里写测试用的假文件名。
	withTempAppDir(t)
	oldFolder, oldObserve := shotFolder, autoShotObserve
	shotFolder, autoShotObserve = dir, 400*time.Millisecond
	t.Cleanup(func() { shotFolder, autoShotObserve = oldFolder, oldObserve })
	resetShotMarksForClean(t)

	registeredNames := func() []string {
		shotMarks.Lock()
		defer shotMarks.Unlock()
		return append([]string(nil), shotMarks.files...)
	}
	// 等后台观察跑完（它自己会 sleep 到 deadline）。
	settle := func() {
		time.Sleep(autoShotObserve + 400*time.Millisecond)
	}

	// 1) 窗口内没有新增 PNG：不登记。
	before, err := shotPNGNames(dir)
	if err != nil {
		t.Fatalf("shotPNGNames: %v", err)
	}
	observeNewShotFile(dir, before)
	settle()
	if got := registeredNames(); len(got) != 0 {
		t.Fatalf("没有新增 PNG 时不该登记，实际 %v", got)
	}

	// 2) 窗口内恰好 1 张新增：登记这一张。
	touchShot(t, dir, "one.png", time.Now())
	observeNewShotFile(dir, before)
	settle()
	if got := registeredNames(); len(got) != 1 || got[0] != "one.png" {
		t.Fatalf("恰好 1 张新增时应登记 one.png，实际 %v", got)
	}

	// 3) 窗口内出现 2 张新增（期间混进了手动截图）：归属不明，一张都不登记。
	before2, err := shotPNGNames(dir)
	if err != nil {
		t.Fatalf("shotPNGNames: %v", err)
	}
	touchShot(t, dir, "two.png", time.Now())
	touchShot(t, dir, "three.png", time.Now()) // 与自动那张几乎同时落盘
	observeNewShotFile(dir, before2)
	settle()
	if got := registeredNames(); len(got) != 1 {
		t.Fatalf("出现 2 张新增时不该再登记，实际 %v", got)
	}
}

// TestMarkAutoShotFileRoundTrips 锁住 shotmarks.json 的向后兼容：
// 老文件只有 "marks"、没有 "files" 时照样能读；新登记的名字要能落盘再读回来。
func TestMarkAutoShotFileRoundTrips(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)

	// 老格式：只有 marks，没有 files —— 不能报错，也不能把时间戳丢掉。
	if err := os.WriteFile(shotMarksPath(), []byte(`{"marks":[1000,2000]}`), 0o644); err != nil {
		t.Fatalf("写旧格式 shotmarks.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "shotmarks.json")); err != nil {
		t.Fatalf("shotmarks.json 没落在注入的程序目录里：%v", err)
	}
	loadShotMarks()
	shotMarks.Lock()
	gotTimes := append([]int64(nil), shotMarks.times...)
	gotFiles := append([]string(nil), shotMarks.files...)
	shotMarks.Unlock()
	if len(gotTimes) != 2 || len(gotFiles) != 0 {
		t.Fatalf("旧格式应读出 2 个时间戳、0 个文件名，实际 %v / %v", gotTimes, gotFiles)
	}

	MarkAutoShotFile("a.png")
	MarkAutoShotFile("a.png") // 重复登记只留一份
	MarkAutoShotFile("  ")    // 空名字忽略
	// 距上次落盘很久 → MarkAutoShotFile 当场写盘，这里不该再有未落盘内容。
	if FlushShotMarks() {
		t.Fatalf("刚刚已落盘，FlushShotMarks 不该再写")
	}
	resetShotMarksForClean(t)
	loadShotMarks()
	shotMarks.Lock()
	gotFiles = append([]string(nil), shotMarks.files...)
	shotMarks.Unlock()
	if len(gotFiles) != 1 || gotFiles[0] != "a.png" {
		t.Fatalf("落盘再读回应只有一个 a.png，实际 %v", gotFiles)
	}

	// 10 秒内的第二次登记只留在内存，必须靠 FlushShotMarks 落盘（退出路径依赖它）。
	shotMarks.Lock()
	shotMarks.lastSave = time.Now()
	shotMarks.Unlock()
	MarkAutoShotFile("b.png")
	if !FlushShotMarks() {
		t.Fatalf("内存里有未落盘的名字，FlushShotMarks 必须写盘")
	}
	resetShotMarksForClean(t)
	loadShotMarks()
	shotMarks.Lock()
	gotFiles = append([]string(nil), shotMarks.files...)
	shotMarks.Unlock()
	if len(gotFiles) != 2 || gotFiles[1] != "b.png" {
		t.Fatalf("flush 后应有两个名字，实际 %v", gotFiles)
	}
}

// TestPendingPurgeCountReadsWithoutTouchLock 锁住心跳指纹那根线：
// PendingPurgeCount 必须给出与 shotClean 内部一致的待清理数（根目录不再直接摸锁）。
func TestPendingPurgeCountAndSnapshotAgree(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)

	shotClean.Lock()
	shotClean.PendingBat, shotClean.PendingCount, shotClean.PendingBytes = "", 0, 0
	shotClean.Unlock()
	if got := PendingPurgeCount(); got != 0 {
		t.Fatalf("没有待清理时应当为 0，实际 %d", got)
	}

	shotClean.Lock()
	shotClean.PendingBat, shotClean.PendingCount, shotClean.PendingBytes = filepath.Join(dir, "清理截图.bat"), 3, 1024
	shotClean.Unlock()
	t.Cleanup(func() {
		shotClean.Lock()
		shotClean.PendingBat, shotClean.PendingCount, shotClean.PendingBytes = "", 0, 0
		shotClean.Unlock()
	})
	if got := PendingPurgeCount(); got != 3 {
		t.Fatalf("待清理数应为 3，实际 %d", got)
	}
	view := ShotCleanSnapshot(dir)
	if !view.Blocked || view.PendingCount != 3 || view.PendingBytes != 1024 {
		t.Fatalf("/shotclean 快照没带出待清理状态：%+v", view)
	}

	// 保存配置后要强制重数目录：InvalidateShotCleanScan 之后 Scanned 归零。
	InvalidateShotCleanScan()
	shotClean.Lock()
	scanned := shotClean.Scanned
	shotClean.Unlock()
	if !scanned.IsZero() {
		t.Fatalf("InvalidateShotCleanScan 之后 Scanned 应归零，实际 %v", scanned)
	}
}

// ===== 清单 01：自动按键没出图 → 4 秒后的手动截图被误删 =====
//
// 旧 shotAutoNames 的时间戳兜底分支按 [t-1s, t+5s] 连通分量认领：一次自动按键没生成 PNG
// （观察窗口内没有新图、不写 shotMarks.files），玩家 4 秒后手动存了一张，分量里
// total(1) <= marks(1) 成立 → 手动截图被当成自动截图永久删除。这是真实的手动截图误删。

// TestRunShotCleanKeepsManualWhenAutoKeyProducesNoShot 是清单 01 的精准复现：
// 自动清理与立即清理各跑一次，手动截图都必须完好留在原目录（也不能进暂存区）。
func TestRunShotCleanKeepsManualWhenAutoKeyProducesNoShot(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	// 1) 记下一次自动按键，但不生成对应截图（不调 MarkAutoShotFile）。
	t0 := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	MarkAutoShot(t0)

	// 2) 4 秒后玩家手动存了一张 —— 正好落在旧的 [t0-1s, t0+5s] 窗口里。
	manualWhen := t0.Add(4 * time.Second)
	manual := touchShot(t, dir, shotNameAt(manualWhen, "manual"), manualWhen)

	// 3) 再生成 20 张已登记的自动截图（时间都超过 shotMinAge）。
	for i := 0; i < 20; i++ {
		when := t0.Add(time.Duration(i+1) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShot(when)
		MarkAutoShotFile(name)
	}

	// 自动清理：20 张已登记 == Keep，什么都不会动；手动截图当然要留着。
	if _, _, err := RunShotClean(dir, false); err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("自动清理后手动截图被删了（清单 01 误删）: %v", err)
	}

	// 立即清理（force）：再压一批登记过的自动截图，把清理真的推过 Keep 线。
	for i := 20; i < 25; i++ {
		when := t0.Add(time.Duration(i+1) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShot(when)
		MarkAutoShotFile(name)
	}
	view := CleanShotNow(dir, true)
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("立即清理后手动截图被删了（清单 01 误删）: %v", err)
	}
	for _, name := range stagedNames(t, dir) {
		if name == filepath.Base(manual) {
			t.Fatalf("手动截图被挪进了暂存区，不该被清理判据认领: %v", view)
		}
	}
	// 25 张登记过的、Keep=20 → 最旧 5 张进暂存区，目录里剩 20 张自动 + 1 张手动。
	if view.StagedCount != 5 {
		t.Fatalf("StagedCount = %d, want 5（25 张登记过的、Keep=20）", view.StagedCount)
	}
	if view.Total != 21 {
		t.Fatalf("目录里应剩 20 张自动 + 1 张手动 = 21 张，实际 %d", view.Total)
	}
	if view.StagedDir != ShotTrashDir(dir) {
		t.Fatalf("StagedDir = %q, want %q", view.StagedDir, ShotTrashDir(dir))
	}
}

// TestRunShotCleanNeverDeletesOnTimestampsOnly 是「仅时间戳不删图」的红线：
// 30 张只记过 MarkAutoShot（间隔 1 分钟）、从未 MarkAutoShotFile 的截图，清理必须 0 删除。
func TestRunShotCleanNeverDeletesOnTimestampsOnly(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	base := time.Now().Add(-4 * time.Hour).Truncate(time.Minute)
	for i := 0; i < 30; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShot(when) // 只有时间戳，没有精确登记
	}

	deleted, freed, err := RunShotClean(dir, true) // force：连 Enabled 都不依赖
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 || freed != 0 {
		t.Fatalf("仅凭时间戳不许删/收任何文件，实际 deleted=%d freed=%d", deleted, freed)
	}
	if staged := stagedNames(t, dir); len(staged) != 0 {
		t.Fatalf("仅凭时间戳不许把文件挪进暂存区，实际 %v", staged)
	}
	left, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 30 {
		t.Fatalf("30 张仅时间戳的截图必须全部保留，实际剩 %d 张", len(left))
	}
	// 快照里的 auto 计数同样是 0：那 30 张在判据里根本不算自动截图。
	if view := ShotCleanSnapshot(dir); view.Auto != 0 || view.Total != 30 || view.StagedCount != 0 {
		t.Fatalf("快照计数不对（auto 必须为 0）：%+v", view)
	}
}

// TestRunShotCleanStagesAndRestores 锁住可恢复暂存区：
// 25 张已登记自动截图 + 1 张手动截图、Keep=20 → 最旧 5 张自动截图进暂存区（字节完整），
// RestoreStagedShots(dir, nil) 全部搬回；目标目录已有同名文件时跳过不覆盖。
func TestRunShotCleanStagesAndRestores(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	base := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	body := func(i int) string { return "auto-body-" + itoa(i) }
	for i := 0; i < 25; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		writeShotBytes(t, dir, name, when, body(i))
		MarkAutoShot(when)
		MarkAutoShotFile(name)
	}
	manualWhen := base.Add(25 * time.Minute)
	manual := touchShot(t, dir, shotNameAt(manualWhen, "manual"), manualWhen)

	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0（进暂存区，不是永久删除）", deleted)
	}

	// 原目录：20 张自动 + 1 张手动。
	left, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 21 {
		t.Fatalf("目录里应剩 21 张（20 自动 + 1 手动），实际 %d", len(left))
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("手动截图必须留在原目录: %v", err)
	}
	if _, err := os.Stat(ShotTrashDir(dir)); err != nil {
		t.Fatalf("暂存区没建出来: %v", err)
	}

	// 暂存区：最旧 5 张，内容字节完整。
	staged, err := ListStagedShots(dir)
	if err != nil {
		t.Fatalf("ListStagedShots: %v", err)
	}
	if len(staged) != 5 {
		t.Fatalf("暂存区应有 5 张，实际 %d", len(staged))
	}
	for i := 0; i < 5; i++ {
		want := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		if staged[i].Name != want {
			t.Fatalf("暂存区第 %d 张应是 %s，实际 %s", i, want, staged[i].Name)
		}
		raw, err := os.ReadFile(filepath.Join(ShotTrashDir(dir), want))
		if err != nil {
			t.Fatalf("读暂存文件 %s: %v", want, err)
		}
		if string(raw) != body(i) {
			t.Fatalf("暂存文件 %s 内容被改：%q", want, raw)
		}
	}

	// 快照带出暂存区状态。
	view := ShotCleanSnapshot(dir)
	if view.StagedCount != 5 || view.StagedDir != ShotTrashDir(dir) {
		t.Fatalf("快照没带出暂存区：%+v", view)
	}
	if view.Total != 21 {
		t.Fatalf("Total 只数截图目录本身（21），实际 %d", view.Total)
	}

	// 全部恢复：5 张回到原目录、字节完整、暂存区清空。
	restored, err := RestoreStagedShots(dir, nil)
	if err != nil {
		t.Fatalf("RestoreStagedShots: %v", err)
	}
	if restored != 5 {
		t.Fatalf("restored = %d, want 5", restored)
	}
	for i := 0; i < 5; i++ {
		name := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("恢复后读 %s: %v", name, err)
		}
		if string(raw) != body(i) {
			t.Fatalf("恢复后 %s 内容不对：%q", name, raw)
		}
	}
	if staged := stagedNames(t, dir); len(staged) != 0 {
		t.Fatalf("恢复后暂存区应清空，实际 %v", staged)
	}
	left, err = ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 26 {
		t.Fatalf("恢复后目录应有 26 张，实际 %d", len(left))
	}
}

// TestRestoreStagedShotsSkipsExistingTarget 锁死「恢复不覆盖新图」：
// 暂存区里有 a.png，目标目录又被游戏写了一张同名的新 a.png → 必须跳过，保持新图不变。
func TestRestoreStagedShotsSkipsExistingTarget(t *testing.T) {
	dir := t.TempDir()

	// 空暂存区：返回空切片与 nil（「从没清理过」不是错误）。
	if files, err := ListStagedShots(dir); err != nil || len(files) != 0 {
		t.Fatalf("没有暂存区时应返回空切片与 nil，实际 %v / %v", files, err)
	}
	if n, err := RestoreStagedShots(dir, nil); err != nil || n != 0 {
		t.Fatalf("没有暂存文件时 restored 应为 0，实际 %d / %v", n, err)
	}

	// 手动造出暂存区（不经过清理，直接验恢复的边界）。
	trash := ShotTrashDir(dir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trash, "a.png"), []byte("old-staged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(trash, "b.png"), []byte("b-staged"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 目标目录已有一张同名新图：恢复必须跳过它。
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("new-live"), 0o644); err != nil {
		t.Fatal(err)
	}

	restored, err := RestoreStagedShots(dir, nil)
	if err != nil {
		t.Fatalf("RestoreStagedShots: %v", err)
	}
	if restored != 1 {
		t.Fatalf("restored = %d, want 1（a.png 因同名被跳过）", restored)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "a.png"))
	if err != nil || string(raw) != "new-live" {
		t.Fatalf("同名的新图被覆盖了：%q / %v", raw, err)
	}
	raw, err = os.ReadFile(filepath.Join(dir, "b.png"))
	if err != nil || string(raw) != "b-staged" {
		t.Fatalf("b.png 应已恢复：%q / %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(trash, "a.png")); err != nil {
		t.Fatalf("被跳过的那张应留在暂存区: %v", err)
	}

	// 指定名字恢复：只搬要求的那一张，不在暂存区里的名字安全忽略。
	if err := os.WriteFile(filepath.Join(trash, "c.png"), []byte("c-staged"), 0o644); err != nil {
		t.Fatal(err)
	}
	restored, err = RestoreStagedShots(dir, []string{"c.png", "nope.png"})
	if err != nil {
		t.Fatalf("RestoreStagedShots(c.png): %v", err)
	}
	if restored != 1 {
		t.Fatalf("restored = %d, want 1（只恢复 c.png）", restored)
	}
	if _, err := os.Stat(filepath.Join(dir, "c.png")); err != nil {
		t.Fatalf("c.png 应已恢复: %v", err)
	}
	if _, err := os.Stat(filepath.Join(trash, "a.png")); err != nil {
		t.Fatalf("没被要求恢复的 a.png 应留在暂存区: %v", err)
	}
}

// TestStageShotFileNeverOverwritesStaged 锁住暂存区内部的同名保护：
// 两张同名文件先后进暂存区，第二张必须换名落定，谁都不能被覆盖。
func TestStageShotFileNeverOverwritesStaged(t *testing.T) {
	dir := t.TempDir()

	writeShotBytes(t, dir, "same.png", time.Now().Add(-2*time.Hour), "first")
	first, err := stageShotFile(dir, "same.png")
	if err != nil {
		t.Fatalf("stageShotFile: %v", err)
	}
	writeShotBytes(t, dir, "same.png", time.Now().Add(-time.Hour), "second")
	second, err := stageShotFile(dir, "same.png")
	if err != nil {
		t.Fatalf("stageShotFile: %v", err)
	}
	if first == second {
		t.Fatalf("同名文件进暂存区时被覆盖了：%q", first)
	}
	raw, err := os.ReadFile(filepath.Join(ShotTrashDir(dir), first))
	if err != nil || string(raw) != "first" {
		t.Fatalf("先暂存的那张内容被改：%q / %v", raw, err)
	}
	raw, err = os.ReadFile(filepath.Join(ShotTrashDir(dir), second))
	if err != nil || string(raw) != "second" {
		t.Fatalf("后暂存的那张内容不对：%q / %v", raw, err)
	}
	if _, err := stageShotFile(dir, "missing.png"); err == nil {
		t.Fatalf("源文件不存在时 stageShotFile 必须报错")
	}
}

// TestListShotFilesSkipsTrash 锁住「暂存区不进截图计数」：
// ListShotFiles 只看 .png 文件、跳过子目录，所以暂存区既不会被当成截图、也不会被定位扫描。
func TestListShotFilesSkipsTrash(t *testing.T) {
	dir := t.TempDir()
	touchShot(t, dir, "live.png", time.Now())
	if err := os.MkdirAll(ShotTrashDir(dir), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ShotTrashDir(dir), "staged.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	files, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(files) != 1 || files[0].Name != "live.png" {
		t.Fatalf("暂存区不该出现在截图列表里，实际 %v", files)
	}
	if got := ShotTrashDir(dir); got != filepath.Join(dir, shotTrashDirName) {
		t.Fatalf("ShotTrashDir = %q，应为截图目录下的 %s", got, shotTrashDirName)
	}
}

// ===== 清单 30：共享截图目录索引接入清理统计 =====

// TestListShotFilesUsesSharedIndex 锁住「清理统计不再自己枚举目录」：
// 同一个目录列举两次，共享索引的 os.ReadDir 只应该增加 1 次（第二次命中缓存），
// 而旧实现是每次调用都 os.ReadDir + 逐张 Info。
func TestListShotFilesUsesSharedIndex(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		touchShot(t, dir, shotNameAt(base.Add(time.Duration(i)*time.Minute), "s"+itoa(i)),
			base.Add(time.Duration(i)*time.Minute))
	}

	first, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(first) != 40 {
		t.Fatalf("应有 40 张，实际 %d", len(first))
	}
	before := mapstate.ShotIndexStatsSnapshot()

	// 立刻再列一次：目录没变，索引直接给缓存，不该再读目录。
	second, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles（第二次）: %v", err)
	}
	after := mapstate.ShotIndexStatsSnapshot()
	if grew := after.DirReads - before.DirReads; grew != 0 {
		t.Fatalf("目录没变化时第二次列举不该再读目录，实际读了 %d 次", grew)
	}
	if len(second) != len(first) {
		t.Fatalf("两次列举结果不一致：%d vs %d", len(first), len(second))
	}

	// 排序仍是「旧 → 新」：第一条必须是最早那张。
	if second[0].Name != first[0].Name || !second[0].Mod.Equal(first[0].Mod) {
		t.Fatalf("排序结果不稳定：%v vs %v", second[0], first[0])
	}
}

// TestRunShotCleanInvalidatesIndex 锁住「挪走文件后主动失效」：
// 清理把几张图挪进暂存区之后，跟着 Index 的定位 / 计数不能还看得见它们。
func TestRunShotCleanInvalidatesIndex(t *testing.T) {
	dir := t.TempDir()
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	for i := 0; i < 25; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "auto"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShotFile(name)
	}
	// 先列一次，把索引填满（否则「失效了吗」根本测不出来）。
	if files, err := ListShotFiles(dir); err != nil || len(files) != 25 {
		t.Fatalf("前置条件：应先看到 25 张，实际 %d / %v", len(files), err)
	}

	if _, _, err := RunShotClean(dir, false); err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if staged := stagedNames(t, dir); len(staged) != 5 {
		t.Fatalf("暂存区应有 5 张，实际 %d：%v", len(staged), staged)
	}

	left, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 20 {
		t.Fatalf("挪走 5 张后应只剩 20 张，实际 %d（索引没失效）", len(left))
	}
	for _, f := range left {
		if _, err := os.Stat(filepath.Join(dir, f.Name)); err != nil {
			t.Fatalf("索引里还留着已经不存在的文件 %q：%v", f.Name, err)
		}
	}
}

// TestRestoreStagedShotsInvalidatesIndex 锁住恢复方向的失效：
// 文件搬回截图目录之后，索引必须马上看得见它们（否则定位/计数会漏掉刚恢复的图）。
func TestRestoreStagedShotsInvalidatesIndex(t *testing.T) {
	dir := t.TempDir()
	trash := ShotTrashDir(dir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// 先列一次目录（此时为空），让索引里有一份「空清单」。
	if files, err := ListShotFiles(dir); err != nil || len(files) != 0 {
		t.Fatalf("前置条件：空目录应列成 0 张，实际 %d / %v", len(files), err)
	}
	for i := 0; i < 3; i++ {
		name := shotNameAt(time.Date(2026, 12, 12, 10, i, 0, 0, time.UTC), "back"+itoa(i))
		if err := os.WriteFile(filepath.Join(trash, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	n, err := RestoreStagedShots(dir, nil)
	if err != nil {
		t.Fatalf("RestoreStagedShots: %v", err)
	}
	if n != 3 {
		t.Fatalf("应恢复 3 张，实际 %d", n)
	}
	files, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("恢复后索引应立刻看到 3 张，实际 %d（索引没失效）", len(files))
	}
}

// TestListShotFilesFreshSeesNewFile 锁住跟随模式用的 Fresh 语义：
// 新图落盘后立刻可见，且**不依赖目录时间戳**（本机实测删/改名有 40% 不动目录 mtime，
// 新增同样不能只靠它）—— 所以这里同时断言 Fresh 确实重新读了一次目录。
func TestListShotFilesFreshSeesNewFile(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	touchShot(t, dir, shotNameAt(base, "a"), base)
	if files, err := ListShotFiles(dir); err != nil || len(files) != 1 {
		t.Fatalf("前置条件：应先看到 1 张，实际 %d / %v", len(files), err)
	}
	before := mapstate.ShotIndexStatsSnapshot()

	newest := shotNameAt(base.Add(time.Minute), "b")
	touchShot(t, dir, newest, base.Add(time.Minute))
	files, err := ListShotFilesFresh(dir)
	if err != nil {
		t.Fatalf("ListShotFilesFresh: %v", err)
	}
	if len(files) != 2 || files[len(files)-1].Name != newest {
		t.Fatalf("Fresh 应立刻看到刚落盘的 %q，实际 %v", newest, files)
	}
	after := mapstate.ShotIndexStatsSnapshot()
	if grew := after.DirReads - before.DirReads; grew < 1 {
		t.Fatalf("Fresh 必须重新读一次目录（否则跟随模式可能漏看新图），实际读了 %d 次", grew)
	}
}

// TestRunShotCleanPurgesExpiredAndExcessTrash 锁住暂存区自动淘汰：
// 即使主目录已在 Keep 以内，暂存区里超过 shotTrashMaxAge 或超出 shotTrashMaxFiles 的
// 旧自动截图也必须被彻底删除释放空间，而仍在保护期且未超量的暂存图继续保留。
func TestRunShotCleanPurgesExpiredAndExcessTrash(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	oldMaxAge, oldMaxFiles := shotTrashMaxAge, shotTrashMaxFiles
	shotTrashMaxAge = 24 * time.Hour
	shotTrashMaxFiles = 3
	t.Cleanup(func() {
		shotTrashMaxAge, shotTrashMaxFiles = oldMaxAge, oldMaxFiles
	})

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}
	// 主目录只放 1 张手动图（远低于 Keep=20），验证不会因为 len(auto)<=Keep 跳过暂存区淘汰。
	manual := touchShot(t, dir, "manual.png", time.Now().Add(-2*time.Hour))

	trash := ShotTrashDir(dir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	now := time.Now()
	// 1 张超过 24 小时 + 4 张近期图 → 共 5 张，maxFiles=3 且最旧那张超龄，应删最旧 2 张，留最新 3 张。
	writeShotBytes(t, trash, shotNameAt(now.Add(-48*time.Hour), "old0"), now.Add(-48*time.Hour), "0123456789")
	for i := 0; i < 4; i++ {
		when := now.Add(-time.Duration(4-i) * time.Hour)
		writeShotBytes(t, trash, shotNameAt(when, "recent"+itoa(i)), when, "abcdefghij")
	}

	deleted, freed, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2（1 张超龄 + 1 张超量）", deleted)
	}
	if freed != 20 {
		t.Fatalf("freed = %d, want 20", freed)
	}
	if left := stagedNames(t, dir); len(left) != 3 {
		t.Fatalf("暂存区应剩 3 张，实际 %d：%v", len(left), left)
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatalf("主目录手动截图不能动: %v", err)
	}
}

// TestPurgeStagedShotsNowEmptiesTrash 锁住「清空暂存区」接口：
// 立即删除暂存区全部 PNG 并释放字节，不影响主目录文件。
func TestPurgeStagedShotsNowEmptiesTrash(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	live := touchShot(t, dir, "live.png", time.Now().Add(-time.Hour))
	trash := ShotTrashDir(dir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeShotBytes(t, trash, "t1.png", time.Now().Add(-2*time.Hour), "12345")
	writeShotBytes(t, trash, "t2.png", time.Now().Add(-1*time.Hour), "67890")

	view := PurgeStagedShotsNow(dir)
	if view.StagedCount != 0 || view.StagedBytes != 0 {
		t.Fatalf("清空后暂存区应归零，实际 %+v", view)
	}
	if view.Deleted != 2 || view.Freed != 10 {
		t.Fatalf("应累计删除 2 张 / 10 字节，实际 deleted=%d freed=%d", view.Deleted, view.Freed)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("主目录文件不能被清空暂存区波及: %v", err)
	}
}

// TestRunShotCleanUnmarksStagedFiles 锁住收进暂存区后同步释放 shotMarks.files 额度。
func TestRunShotCleanUnmarksStagedFiles(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)
	resetShotCleanForTest(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	for i := 0; i < 24; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		name := shotNameAt(when, "u"+itoa(i))
		touchShot(t, dir, name, when)
		MarkAutoShotFile(name)
	}
	if _, _, err := RunShotClean(dir, false); err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	shotMarks.Lock()
	gotLen := len(shotMarks.files)
	shotMarks.Unlock()
	if gotLen != 20 {
		t.Fatalf("移出 4 张后 shotMarks.files 应剩 20 条，实际 %d", gotLen)
	}
}

// TestObserveNewShotFileWindowBelowMinInterval 锁住观察窗严格小于最小自动截图间隔（3 秒），
// 防止 3 秒连拍时下一拍撞进上一拍的观察窗导致漏登记。
func TestObserveNewShotFileWindowBelowMinInterval(t *testing.T) {
	if autoShotObserve >= 3*time.Second {
		t.Fatalf("autoShotObserve = %v，必须严格小于最小自动截图间隔 3s", autoShotObserve)
	}
}
