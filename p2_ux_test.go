//go:build windows

package main

// Batch 4.2b 的 P2 体验打磨回归：
//   1. ClampMiniRect 在正/负坐标虚拟桌面里的边界（左/上副屏合法负坐标不能跳回主屏）
//   2. FlushShotMarks 退出前落盘、shotmarks 排序在时钟回拨下不丢新图
//   3. 心跳日志「状态变化立即写、无变化 5 分钟一行」
//   4. 热键动作异步派发：不阻塞轮询、同动作防重入、worker 不会被 panic 带走
//
// 迁移说明（T12）：winos_bridge.go / automation_bridge.go / fsutil_bridge.go 拆除后，
// 这里直接 import 三个子包调导出符号。断言一个字没动 —— 桥接层本来就是同签名转发。

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/winos"
)

// withTempExeFolder 把程序目录换成本次临时目录（app.log / shotmarks.json 都落这里），
// 免测试往真实 exe 目录写文件。
func withTempExeFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := exeFolder
	exeFolder = dir
	t.Cleanup(func() { exeFolder = old })
	return dir
}

// resetShotMarksForUX 清掉 shotmarks 的内存状态（含 dirty），让每条测试从零开始。
//
// shotmarks 的状态已经收口进 internal/automation，根目录只能经
// automation.ResetShotMarksForTest 复位 —— 不再有第二份包级状态。
func resetShotMarksForUX() {
	automation.ResetShotMarksForTest()
}

func readShotMarkFile(t *testing.T) []int64 {
	t.Helper()
	raw, err := os.ReadFile(automation.ShotMarksPath())
	if err != nil {
		t.Fatalf("读 shotmarks.json 失败: %v", err)
	}
	var file struct {
		Marks []int64 `json:"marks"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("shotmarks.json 不是合法 JSON: %v\n%s", err, raw)
	}
	return file.Marks
}

// ===== 1. 虚拟桌面边界 =====

func TestClampMiniRectVirtualDesktop(t *testing.T) {
	cases := []struct {
		name           string
		x, y, w, h     int
		vx, vy, vw, vh int
		wantX, wantY   int
	}{
		{"主屏内不动", 100, 200, 420, 300, 0, 0, 1920, 1080, 100, 200},
		{"主屏左上只留 120 可见", -50, -30, 420, 300, 0, 0, 1920, 1080, -50, -30},
		{"主屏右下越界留 120", 1900, 1000, 420, 300, 0, 0, 1920, 1080, 1800, 960},
		// 双屏：左侧副屏占 -1920..0，虚拟桌面从 -1920 起、宽 3840。
		{"左侧副屏负坐标必须放行", -1800, 100, 420, 300, -1920, 0, 3840, 1080, -1800, 100},
		{"上方副屏负 y 必须放行", 100, -900, 420, 300, 0, -1080, 1920, 2160, 100, -900},
		{"拖到虚拟桌面左外", -3000, 100, 420, 300, -1920, 0, 3840, 1080, -2220, 100},
		{"拖到虚拟桌面右外", 5000, 100, 420, 300, -1920, 0, 3840, 1080, 1800, 100},
		{"拖到虚拟桌面下外", 100, 5000, 420, 300, -1920, 0, 3840, 1080, 100, 960},
		{"窗口尺寸未知只保左上角", -50, -50, 0, 0, 0, 0, 1920, 1080, 0, 0},
		{"桌面指标不可信时原样返回", 123, 456, 420, 300, 0, 0, 0, 0, 123, 456},
		{"极小桌面不 panic", 500, 500, 0, 0, 0, 0, 100, 50, 0, 0},
		{"窗口比桌面还宽也不丢坐标", -500, 100, 4000, 300, 0, 0, 1920, 1080, -500, 100},
	}
	for _, c := range cases {
		gotX, gotY := winos.ClampMiniRect(c.x, c.y, c.w, c.h, c.vx, c.vy, c.vw, c.vh)
		if gotX != c.wantX || gotY != c.wantY {
			t.Errorf("%s: winos.ClampMiniRect(%d,%d,%d,%d,%d,%d,%d,%d) = (%d,%d), want (%d,%d)",
				c.name, c.x, c.y, c.w, c.h, c.vx, c.vy, c.vw, c.vh, gotX, gotY, c.wantX, c.wantY)
		}
	}
}

// 右侧副屏：主屏 1920 宽、副屏接在右边时虚拟桌面是 (0,0,3840,1080)，
// 副屏上的合法坐标是 1920+ 而不是负数 —— 两种方向都得放行。
func TestClampMiniRectRightSideMonitor(t *testing.T) {
	if x, y := winos.ClampMiniRect(2400, 300, 420, 300, 0, 0, 3840, 1080); x != 2400 || y != 300 {
		t.Fatalf("右侧副屏合法位置被夹: (%d,%d)", x, y)
	}
}

// ===== 2. shotmarks 落盘与时钟回拨 =====

func TestFlushShotMarksPersistsPendingMarks(t *testing.T) {
	withTempExeFolder(t)
	resetShotMarksForUX()

	if automation.FlushShotMarks() {
		t.Fatalf("一个标记都没有时不该写盘")
	}
	if _, err := os.Stat(automation.ShotMarksPath()); !os.IsNotExist(err) {
		t.Fatalf("没有标记却创建了 shotmarks.json: %v", err)
	}

	first := time.Date(2026, 12, 8, 23, 15, 0, 0, time.Local)
	automation.MarkAutoShot(first) // 距上次落盘很久 → 立即写盘
	second := first.Add(5 * time.Second)
	automation.MarkAutoShot(second) // 10 秒内第二次 → 只留在内存里

	if marks := readShotMarkFile(t); len(marks) != 1 || marks[0] != first.Unix() {
		t.Fatalf("落盘内容不对: %v", marks)
	}
	if !automation.FlushShotMarks() {
		t.Fatalf("内存里有新标记，flushShotMarks 必须写盘")
	}
	if marks := readShotMarkFile(t); len(marks) != 2 || marks[1] != second.Unix() {
		t.Fatalf("flush 后应有两个标记，实际 %v", marks)
	}
	// 没有新标记时不该重复写：退出路径会调用，不能每次退出都重写文件。
	if automation.FlushShotMarks() {
		t.Fatalf("没有新标记时 flushShotMarks 不该再写")
	}
}

func TestSortShotsSurvivesClockRollback(t *testing.T) {
	older := mapstate.ShotFile{Name: "2026-12-08[23-15]_a.png", Mod: time.Date(2026, 12, 8, 22, 30, 0, 0, time.Local)}
	newer := mapstate.ShotFile{Name: "2026-12-08[23-20]_b.png", Mod: time.Date(2026, 12, 8, 22, 0, 0, 0, time.Local)} // mtime 被回拨到更早

	files := []mapstate.ShotFile{newer, older}
	automation.SortShots(files)
	if files[0].Name != older.Name || files[1].Name != newer.Name {
		t.Fatalf("时钟回拨后仍应按文件名时间排旧→新，实际 %v", []string{files[0].Name, files[1].Name})
	}
}

func TestSortShotsSameMinuteDeterministic(t *testing.T) {
	base := time.Date(2026, 12, 8, 23, 15, 0, 0, time.Local)
	a := mapstate.ShotFile{Name: "2026-12-08[23-15]_a.png", Mod: base.Add(time.Second)}
	b := mapstate.ShotFile{Name: "2026-12-08[23-15]_b.png", Mod: base.Add(5 * time.Second)}

	for run := 0; run < 3; run++ {
		files := []mapstate.ShotFile{b, a}
		automation.SortShots(files)
		if files[0].Name != a.Name {
			t.Fatalf("同分钟应按 mtime 升序，实际 %v", []string{files[0].Name, files[1].Name})
		}
	}

	// mtime 完全并列（同秒）时按文件名兜底，顺序必须稳定。
	a.Mod, b.Mod = base, base
	files := []mapstate.ShotFile{b, a}
	automation.SortShots(files)
	if files[0].Name != a.Name {
		t.Fatalf("同秒并列应按文件名兜底，实际 %v", []string{files[0].Name, files[1].Name})
	}
}

func TestAppendShotMarkKeepsAscendingOnRollback(t *testing.T) {
	times := []int64{1000, 2000}
	times = automation.AppendShotMark(times, 1500, 10) // 时钟回拨：比尾部小
	want := []int64{1000, 1500, 2000}
	if len(times) != len(want) {
		t.Fatalf("长度不对: %v", times)
	}
	for i := range want {
		if times[i] != want[i] {
			t.Fatalf("回拨插入后应为 %v，实际 %v", want, times)
		}
	}

	times = automation.AppendShotMark(times, 2500, 10)
	times = automation.AppendShotMark(times, 3000, 3)
	want = []int64{2000, 2500, 3000}
	for i := range want {
		if times[i] != want[i] {
			t.Fatalf("截断后应保留最新 3 个 %v，实际 %v", want, times)
		}
	}
}

func TestIsAutoShotFindsMarkAfterClockRollback(t *testing.T) {
	withTempExeFolder(t)
	resetShotMarksForUX()
	automation.SetShotMarksLoadedForTest(true)

	automation.MarkAutoShot(time.Unix(2000, 0))
	automation.MarkAutoShot(time.Unix(1500, 0)) // 回拨：比上一个小

	if !automation.IsAutoShot(time.Unix(1500, 0)) {
		t.Fatalf("回拨那一次的标记必须能被 isAutoShot 的二分查找命中")
	}
	if !automation.IsAutoShot(time.Unix(2000, 0)) {
		t.Fatalf("正常标记也必须命中")
	}
}

// ===== 3. 心跳日志降噪 =====

func TestLogThrottleRules(t *testing.T) {
	var th fsutil.LogThrottle
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	const five = 5 * time.Minute

	if !th.Allow("k", "same", at, five) {
		t.Fatalf("首次必须放行")
	}
	if th.Allow("k", "same", at.Add(time.Minute), five) {
		t.Fatalf("指纹没变且不到 5 分钟，必须压掉")
	}
	if !th.Allow("k", "other", at.Add(2*time.Minute), five) {
		t.Fatalf("指纹变化必须立即放行")
	}
	if th.Allow("k", "other", at.Add(6*time.Minute), five) {
		t.Fatalf("指纹没变、只过了 4 分钟，应继续压着")
	}
	if !th.Allow("k", "other", at.Add(7*time.Minute+time.Second), five) {
		t.Fatalf("指纹没变但满 5 分钟，应放行")
	}
	if !th.Allow("k", "other", at.Add(3*time.Minute), five) {
		t.Fatalf("时钟回拨后不能把日志永久吞掉")
	}
}

func TestHeartbeatLogThrottledAndImmediateOnChange(t *testing.T) {
	withTempExeFolder(t)
	fsutil.ResetLogThrottle()

	if !fsutil.LogEventWhenChanged("alive", "mini=off hotkeys=true", fsutil.HeartbeatQuietEvery, "alive %s", "mini=off hotkeys=true") {
		t.Fatalf("首次心跳必须写")
	}
	if fsutil.LogEventWhenChanged("alive", "mini=off hotkeys=true", fsutil.HeartbeatQuietEvery, "alive %s", "mini=off hotkeys=true") {
		t.Fatalf("状态没变且不到 5 分钟，不该写")
	}
	if !fsutil.LogEventWhenChanged("alive", "mini=on hotkeys=true", fsutil.HeartbeatQuietEvery, "alive %s", "mini=on hotkeys=true") {
		t.Fatalf("小地图开起来属于状态变化，必须立即写")
	}

	raw, err := os.ReadFile(fsutil.AppLogPath())
	if err != nil {
		t.Fatalf("读 app.log 失败: %v", err)
	}
	if lines := strings.Count(string(raw), "\n"); lines != 2 {
		t.Fatalf("app.log 应只有 2 行心跳，实际 %d 行:\n%s", lines, raw)
	}
}

func TestHeartbeatFingerprintCoversState(t *testing.T) {
	fp := winos.ProbeHeartbeatStatus()
	for _, key := range []string{"mini=", "hotkeys=", "shotPurge="} {
		if !strings.Contains(fp, key) {
			t.Fatalf("心跳指纹缺 %s: %q", key, fp)
		}
	}
}

// ===== 4. 热键异步派发 =====

func TestHotkeyDispatchNonBlockingAndDedup(t *testing.T) {
	d := winos.NewHotkeyDispatcher(1)
	started := make(chan string, 4)
	release := make(chan struct{})
	go d.Run(func(a winos.HotkeyAction) {
		started <- a.ID
		<-release
	})
	defer func() {
		// release 可能已被 close；再 close 会 panic，所以用 select 兜一下。
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	begin := time.Now()
	if !d.Submit(winos.HotkeyAction{ID: "shot"}) {
		t.Fatalf("队列空时应能排上")
	}
	if elapsed := time.Since(begin); elapsed > 100*time.Millisecond {
		t.Fatalf("Submit 阻塞了 %s，轮询线程会被拖住", elapsed)
	}
	if d.Submit(winos.HotkeyAction{ID: "shot"}) {
		t.Fatalf("同一动作还在执行，必须被防重入挡掉（长按不能堆 goroutine）")
	}
	<-started // worker 已取走并卡在 release 上
	if !d.Submit(winos.HotkeyAction{ID: "topmost"}) {
		t.Fatalf("worker 取走动作后队列应为空，另一个动作可以排上")
	}
	close(release)
	select {
	case id := <-started:
		if id != "topmost" {
			t.Fatalf("第二个执行的动作应是 topmost，实际 %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("第二个动作没被执行")
	}
}

// 队列满时 Submit 必须立刻回 false，不能阻塞轮询线程。
func TestHotkeyDispatchQueueFullDoesNotBlock(t *testing.T) {
	d := winos.NewHotkeyDispatcher(1)
	if !d.Submit(winos.HotkeyAction{ID: "a"}) {
		t.Fatalf("队列空时应能排上")
	}
	begin := time.Now()
	if d.Submit(winos.HotkeyAction{ID: "b"}) {
		t.Fatalf("队列已满，应拒绝")
	}
	if elapsed := time.Since(begin); elapsed > 100*time.Millisecond {
		t.Fatalf("队列满时 Submit 阻塞了 %s", elapsed)
	}
	if d.Submit(winos.HotkeyAction{ID: "a"}) {
		t.Fatalf("被拒绝的动作不能残留重入占位")
	}
}

// 一个动作 panic 不能把 worker 带走：后面的快捷键（包括还原提亮）必须照常跑。
func TestHotkeyDispatcherSurvivesPanic(t *testing.T) {
	withTempExeFolder(t)
	d := winos.NewHotkeyDispatcher(2)
	go d.Run(winos.RunHotkeyAction)

	done := make(chan struct{})
	if !d.Submit(winos.HotkeyAction{ID: "boom", Run: func() { panic("boom") }}) {
		t.Fatalf("boom 应能排上")
	}
	if !d.Submit(winos.HotkeyAction{ID: "ok", Run: func() { close(done) }}) {
		t.Fatalf("ok 应能排上")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("worker 被前一个动作的 panic 带走了")
	}
}
