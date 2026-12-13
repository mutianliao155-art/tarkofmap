package automation

// 截图清理的两组回归（从根目录 cleaner_test.go 迁过来）：
//  1. 归属判据：只有精确登记 / 无歧义的时间窗才删，手动截图与归属不明的整段一律保留；
//  2. 防误删红线：没有 shotclean.json 时默认不删、shotMinAge 没到的不删、
//     shotmarks.json 的老格式（只有 marks）照样能读。
//
// 程序目录由 SetAppDirProvider 注入 t.TempDir()：autoshot.json / shotclean.json /
// shotmarks.json 与「清理截图.bat」全部落在临时目录，绝不碰用户的真实 exe 目录。

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %s: %v", name, err)
	}
	return path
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

	if err := os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":true,"keep":20}`), 0o644); err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-60 * time.Minute)
	for i := 0; i < 25; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		touchShot(t, dir, "a"+itoa(i)+".png", mod)
		MarkAutoShot(mod.Add(-2 * time.Second)) // 按键在写盘前 2 秒
	}
	// 手动截图：没有对应的按键标记，必须留着。
	touchShot(t, dir, "m1.png", base.Add(-30*time.Minute))
	touchShot(t, dir, "m2.png", time.Now().Add(-2*time.Minute))

	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 5 {
		t.Fatalf("deleted = %d, want 5", deleted)
	}
	for i := 0; i < 5; i++ {
		name := "a" + itoa(i) + ".png"
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s should be deleted", name)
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

	if err := os.WriteFile(filepath.Join(dir, "shotclean.json"), []byte(`{"enabled":false,"keep":20}`), 0o644); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-40 * time.Minute)
	for i := 0; i < 22; i++ {
		mod := base.Add(time.Duration(i) * time.Minute)
		touchShot(t, dir, "f"+itoa(i)+".png", mod)
		MarkAutoShot(mod)
	}
	deleted, _, err := RunShotClean(dir, false)
	if err != nil {
		t.Fatalf("RunShotClean: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0 when disabled", deleted)
	}
	deleted, _, err = RunShotClean(dir, true)
	if err != nil {
		t.Fatalf("force RunShotClean: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("forced deleted = %d, want 2", deleted)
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
// 301 张每 5 秒一张的自动截图 + 首张按键后 2 秒插进来的一张手动截图，Keep=300、Enabled=true。
// 改前这里会删掉 2 张（含手动那张），改后手动截图必须完整保留。
func TestRunShotCleanKeepsManualInOverlappingWindows(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)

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
	// 整段时间窗互相连通、文件数比按键数还多，全部归属不明 → 一张都不该删。
	left, err := ListShotFiles(dir)
	if err != nil {
		t.Fatalf("ListShotFiles: %v", err)
	}
	if len(left) != 302 {
		t.Fatalf("归属不明时不该删任何文件，剩下 %d 张，应为 302", len(left))
	}
}

// TestRunShotCleanKeepsAmbiguousBatch 覆盖三种「归属不明」：
// 同秒多张 PNG、混入无关 PNG、没有标记的历史旧文件 —— 都必须原样保留。
// 同时放一批 1-to-1 无歧义的自动截图，保证这条用例在判据退化时真的会红
// （不然「一张都没删」可能只是因为没超过 Keep）。
func TestRunShotCleanKeepsAmbiguousBatch(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)

	if err := SaveShotCleanConfig(ShotCleanConfig{Enabled: true, Keep: 20}); err != nil {
		t.Fatalf("SaveShotCleanConfig: %v", err)
	}

	base := time.Now().Add(-3 * time.Hour).Truncate(time.Minute)
	// 30 张无歧义的自动截图（间隔 1 分钟，每张一个标记）→ Keep=20 时要删掉最旧 10 张。
	for i := 0; i < 30; i++ {
		when := base.Add(time.Duration(i) * time.Minute)
		MarkAutoShot(when)
		touchShot(t, dir, shotNameAt(when, "auto"+itoa(i)), when)
	}
	// 同一秒按了两次键、却落了三张图：多出来的那张是谁的不明 → 整段保留。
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
	if deleted != 10 {
		t.Fatalf("deleted = %d, want 10（只清无歧义的那批）", deleted)
	}
	for _, path := range append(burst, unrelated, legacy) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s 归属不明，必须保留: %v", filepath.Base(path), err)
		}
	}
	// 30 张自动截图里只该剩 20 张。
	autoLeft := 0
	for i := 0; i < 30; i++ {
		name := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			autoLeft++
		}
	}
	if autoLeft != 20 {
		t.Fatalf("无歧义自动截图应剩 20 张，实际 %d 张", autoLeft)
	}
}

// TestRunShotCleanRegisteredFiles 验证精确归属路径：登记过的文件按 Keep 正常清理，
// 同一时间段里没登记的手动截图必须留着。
func TestRunShotCleanRegisteredFiles(t *testing.T) {
	dir := withTempAppDir(t)
	resetShotMarksForClean(t)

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
	if deleted != 5 {
		t.Fatalf("deleted = %d, want 5（25 张登记过的、Keep=20）", deleted)
	}
	for i := 0; i < 5; i++ {
		name := shotNameAt(base.Add(time.Duration(i)*time.Minute), "auto"+itoa(i))
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s 应该被删（已登记且超出 Keep）", name)
		}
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
