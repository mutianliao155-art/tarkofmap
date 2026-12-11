package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 这组测试锁的是 P1-A1：/position 热路径上的截图目录扫描。
//
// 判据刻意选「逆序快路径的结果 == 原来那条全量扫描的结果」，而不是「快路径跑得更快」：
// 后者在小目录里测不出来，而前者是这次改造唯一不能破的东西 ——
// 快路径一旦少找一张，位置就会停在上一张截图上，界面上看不出任何区别。
// 全部在 t.TempDir() 里跑，不碰真实截图目录。

// testShotMap 是一张最小可用的图：parse 只要求 floor(y) 不 panic、A..F 有值。
func testShotMap() Map {
	return Map{Projection: Projection{Image: "test.png", Width: 1000, Height: 1000, A: 1, D: 1}}
}

// resetLatestShotCache 清掉 200ms 快照，让下一次调用真的去扫目录。
func resetLatestShotCache(t *testing.T) {
	t.Helper()
	clearLatestShotCache()
	t.Cleanup(clearLatestShotCache)
}

func clearLatestShotCache() {
	latestShotCache.Lock()
	latestShotCache.valid = false
	latestShotCache.entry = latestShotResult{}
	latestShotCache.Unlock()
}

// writeShot 写一张名字合法的截图，并把 mtime 设成 when。
// 文件名照真实格式：`2026-12-05[17-08]_x, y, z_a, b, c, d_标签.png`。
func writeShot(t *testing.T, dir string, when time.Time, tag string) string {
	t.Helper()
	name := fmt.Sprintf("%s_100, 20, 300_0, 0, 0, 1_%s.png", when.Format("2006-01-02[15-04]"), tag)
	writeShotFile(t, dir, name, when)
	return name
}

// writeShotFile 写一个指定名字的 PNG（junk 用它，塞不合格式的名字）。
func writeShotFile(t *testing.T, dir, name string, when time.Time) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
		t.Fatalf("写测试截图 %s 失败：%v", name, err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatalf("改 mtime %s 失败：%v", name, err)
	}
}

// shotEqual 比较两条路径的结果：位置名、坐标、mtime 三者都要一致（含「都是 nil」）。
func shotEqual(t *testing.T, label string, gotPos *Position, gotAt time.Time, wantPos *Position, wantAt time.Time) {
	t.Helper()
	if (gotPos == nil) != (wantPos == nil) {
		t.Fatalf("%s：快路径给 %v、全量扫描给 %v（一边找到一边没找到）", label, posText(gotPos), posText(wantPos))
	}
	if gotPos == nil {
		return
	}
	if gotPos.Name != wantPos.Name {
		t.Fatalf("%s：快路径选中 %q、全量扫描选中 %q", label, gotPos.Name, wantPos.Name)
	}
	if gotPos.U != wantPos.U || gotPos.V != wantPos.V {
		t.Fatalf("%s：坐标不一致 %v/%v vs %v/%v", label, gotPos.U, gotPos.V, wantPos.U, wantPos.V)
	}
	if !gotAt.Equal(wantAt) {
		t.Fatalf("%s：mtime 不一致 %v vs %v", label, gotAt, wantAt)
	}
}

func posText(p *Position) string {
	if p == nil {
		return "<nil>"
	}
	return p.Name
}

// TestLatestShotScanFastPathEqualsFullScan 是本轮改造的核心判据：
// 普通目录、混杂非坐标文件名、空目录、全部早于 since 这四种情形下，
// scanLatestShot（逆序快路径 + 自动回退）必须和 scanLatestShotAll（原来的全量扫描）给出同一个答案。
func TestLatestShotScanFastPathEqualsFullScan(t *testing.T) {
	dir := t.TempDir()
	m := testShotMap()
	base := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)

	// 20 张普通截图：文件名与 mtime 同序（真实截图目录就是这样落盘的）。
	// 20 > latestShotFastCandidates(12)，所以「只倒着看 12 张」这条路径真的被用上了。
	for i := 0; i < 20; i++ {
		writeShot(t, dir, base.Add(time.Duration(i)*time.Minute), fmt.Sprintf("s%02d", i))
	}
	// 混进去的非 PNG 不能被当成候选。
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	check := func(label string, since time.Time) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("%s：读目录失败 %v", label, err)
		}
		wantPos, wantAt, wantErr := scanLatestShotAll(entries, m, since)
		gotPos, gotAt, gotErr := scanLatestShot(dir, m, since)
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("%s：错误不一致 %v vs %v", label, gotErr, wantErr)
		}
		shotEqual(t, label, gotPos, gotAt, wantPos, wantAt)
	}

	check("普通目录：since 在最早一张之前", base.Add(-time.Hour))
	check("普通目录：since 落在中间（第 8、第 9 张之间）", base.Add(7*time.Minute+30*time.Second))
	check("普通目录：since 正好等于某一张的 mtime", base.Add(3*time.Minute))
	check("普通目录：since 比所有都新", base.Add(24*time.Hour))
	check("普通目录：since 是零值", time.Time{})

	// 末尾 10 个 PNG 全是「不合截图格式」的名字：快路径倒着看的 12 张里只剩 2 张合法，
	// 拿不到坐标就必须回退全量扫描，否则会静默少找一张（玩家手改过文件名的那种现场）。
	for i := 0; i < 10; i++ {
		writeShotFile(t, dir, fmt.Sprintf("zzz-junk-%02d.png", i), base.Add(time.Duration(30+i)*time.Minute))
	}
	check("混杂非坐标文件名：since 在最早一张之前", base.Add(-time.Hour))
	check("混杂非坐标文件名：since 比所有合法截图都新", base.Add(25*time.Minute))

	// 整个目录一张合法截图都没有：两条路径都给 nil，且不报错。
	empty := t.TempDir()
	writeShotFile(t, empty, "0成就.png", base)
	writeShotFile(t, empty, "screenshot.png", base.Add(time.Minute))
	entries, err := os.ReadDir(empty)
	if err != nil {
		t.Fatal(err)
	}
	wantPos, _, _ := scanLatestShotAll(entries, m, base.Add(-time.Hour))
	gotPos, _, err := scanLatestShot(empty, m, base.Add(-time.Hour))
	if err != nil {
		t.Fatalf("全部是废名字的目录不该报错：%v", err)
	}
	if wantPos != nil || gotPos != nil {
		t.Fatalf("目录里没有合法截图时两条路径都该返回 nil，拿到快=%v 全=%v", posText(gotPos), posText(wantPos))
	}
}

// TestLatestWithTimeSnapshotWindow 钉住 200ms 快照的语义：
//
//   - 窗口内复用同一份结果（主页面 + 小地图两个 750ms 轮询者合并成一次目录扫描）；
//   - 窗口一过立刻重扫，新落盘的截图马上能看到 —— 快照绝不能变成「一直返回旧位置」。
//
// 快照过期用「把 built 往回拨」来模拟，不睡 200ms，避免测试靠时间抖。
func TestLatestWithTimeSnapshotWindow(t *testing.T) {
	resetLatestShotCache(t)
	dir := t.TempDir()
	m := testShotMap()
	base := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	first := writeShot(t, dir, base, "s00")
	since := base.Add(-time.Minute)

	pos, at, err := latestWithTime(dir, m, since)
	if err != nil || pos == nil {
		t.Fatalf("前置条件：第一张截图应该被找到，pos=%v err=%v", pos, err)
	}
	if pos.Name != first {
		t.Fatalf("前置条件：应该选中 %q，实际 %q", first, pos.Name)
	}
	if !at.Equal(base) {
		t.Fatalf("mtime 应该是 %v，实际 %v", base, at)
	}

	// 窗口内新落一张更新的截图：期望命中快照（证明缓存真的生效）。
	second := writeShot(t, dir, base.Add(time.Minute), "s01")
	pos2, _, err := latestWithTime(dir, m, since)
	if err != nil || pos2 == nil {
		t.Fatalf("第二次调用失败：%v", err)
	}
	if pos2.Name != first {
		t.Fatalf("200ms 窗口内应该复用快照（拿到 %q），说明缓存没生效 —— 两个轮询者会各扫一遍目录", pos2.Name)
	}

	// 把快照时间往回拨出窗口：下一次调用必须重扫并看到新截图。
	latestShotCache.Lock()
	latestShotCache.entry.built = time.Now().Add(-2 * latestShotCacheTTL)
	latestShotCache.Unlock()

	pos3, at3, err := latestWithTime(dir, m, since)
	if err != nil || pos3 == nil {
		t.Fatalf("窗口过期后的调用失败：%v", err)
	}
	if pos3.Name != second {
		t.Fatalf("快照过期后应该看到新截图 %q，实际 %q（缓存过期不生效 = 位置永远停在旧截图上）", second, pos3.Name)
	}
	if !at3.Equal(base.Add(time.Minute)) {
		t.Fatalf("过期后的 mtime 不对：%v", at3)
	}

	// 换图必须立刻穿透缓存：同一张截图在不同底图上的 u/v 不一样，
	// 键里不带图的话手动换图后的 200ms 内会拿到按旧图投影算出来的坐标。
	other := Map{Projection: Projection{Image: "other.png", Width: 1000, Height: 1000, A: 2, D: 2}}
	pos5, _, err := latestWithTime(dir, other, since)
	if err != nil || pos5 == nil {
		t.Fatalf("换图后调用失败：%v", err)
	}
	if pos5.Name != second {
		t.Fatalf("换图后应该仍取最新那张（%q），实际 %q", second, pos5.Name)
	}
	if pos5.U != pos3.U*2 {
		t.Fatalf("换图后没有重算投影：u=%v（旧图同坐标是 %v），说明缓存键没带图", pos5.U, pos3.U)
	}

	// since 变了（换局）必须立刻穿透缓存：两个不同局不能共用同一份结果。
	pos4, _, err := latestWithTime(dir, m, base.Add(30*time.Second))
	if err != nil {
		t.Fatalf("换局后调用失败：%v", err)
	}
	if pos4 == nil || pos4.Name != second {
		t.Fatalf("换局（since 变新）后应该立刻重扫并仍取最新那张，实际 %v", posText(pos4))
	}
}
