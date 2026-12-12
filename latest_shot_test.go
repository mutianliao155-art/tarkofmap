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

	// 20 张普通截图：文件名与 mtime 同序（真实截图目录就是这样落盘的），每张隔一分钟。
	// 20 > 12，历史上「只倒着看末尾 12 张」的上限还在时，这条路径真的会截断 ——
	// 现在按分钟分组全收，但目录项依然多，能顺带盯住跨分钟时的贪婪遍历。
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

// writeCoordShot 写一张坐标由调用方指定的截图（真实文件名格式），mtime 设成 when。
// 坐标串直接写进文件名，好构造「同一分钟里 X 递减 / 负数」这种字典序与时间序相反的现场。
func writeCoordShot(t *testing.T, dir string, when time.Time, x, label string) string {
	t.Helper()
	name := fmt.Sprintf("%s_%s, 17.72, 123.07_0.00000, 0.74010, 0.00000, 0.67249_%s.png",
		when.Format("2006-01-02[15-04]"), x, label)
	writeShotFile(t, dir, name, when)
	return name
}

// TestLatestShotSameMinuteDescendingX 复现审查报告里的 TestAuditSameMinute：
// 同一分钟内每 3 秒一张，X 从 119 递减到 100。
//
// 文件名只精确到分钟，同一分钟里紧跟时间的是坐标字段 —— 所以 X 递减时，
// 「更晚拍的那张」在字典序上排在**前面**。旧实现只倒着看末尾 12 张，取到的就是
// 最老的那批里的最后一张（X=108，比最新那张落后 24 秒），地图箭头也就停在旧位置上。
func TestLatestShotSameMinuteDescendingX(t *testing.T) {
	dir := t.TempDir()
	m := testShotMap()
	base := time.Date(2026, 11, 14, 16, 47, 0, 0, time.UTC)
	for i := 0; i < 20; i++ {
		// 和审查用例一样用 %.6f：等宽正数时字典序与时间序**相反**，正是漏图的现场。
		writeCoordShot(t, dir, base.Add(time.Duration(3*i)*time.Second),
			fmt.Sprintf("%.6f", float64(119-i)), fmt.Sprintf("s%02d", i))
	}

	pos, at, err := scanLatestShot(dir, m, time.Time{})
	if err != nil || pos == nil {
		t.Fatalf("同分钟递减：取不到位置 err=%v pos=%v", err, pos)
	}
	want := base.Add(57 * time.Second)
	if pos.X != 100 || !at.Equal(want) {
		t.Fatalf("同分钟递减：应该选中 X=100 @ %v，实际 X=%g @ %v（落后 %v）",
			want, pos.X, at, want.Sub(at))
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantPos, wantAt, wantErr := scanLatestShotAll(entries, m, time.Time{})
	if wantErr != nil {
		t.Fatal(wantErr)
	}
	shotEqual(t, "同分钟递减：快路径 vs 全量扫描", pos, at, wantPos, wantAt)
}

// TestLatestShotSameMinuteScrambledEqualsFullScan 锁住「同分钟超过 12 张、字典序乱序
// （含负坐标 / 手动改名 / 非坐标 PNG）」时快路径与全量扫描给出同一个答案：
//
//   - 同一分钟 16 张，坐标在正负之间跳，字典序完全不代表落盘顺序；
//   - 一张手动改名的同分钟 PNG（标签是中文），旧上限只看 12 张时很容易被挤出去；
//   - 上一分钟里有一张 mtime 更晚的图：跨分钟边界时秒级落盘顺序会错位，
//     所以快路径必须把相邻上一分钟一起纳入评估；
//   - 同分钟和下一分钟都掺了不合格式的 PNG，倒着扫时必须跳过而不是当成锚点。
func TestLatestShotSameMinuteScrambledEqualsFullScan(t *testing.T) {
	dir := t.TempDir()
	m := testShotMap()
	minute := time.Date(2026, 11, 14, 16, 48, 0, 0, time.UTC)

	// 落盘顺序（mtime 递增）与字典序完全错位：数值上先降后跳，正负混排。
	xs := []string{
		"-10.000000", "-200.000000", "-9.000000", "-100.000000",
		"7.000000", "-7.000000", "100.000000", "99.000000",
		"-1000.000000", "5.000000", "-5.000000", "0.000000",
		"-1.000000", "1.000000", "-2.000000", "-20.000000",
	}
	for i, x := range xs {
		writeCoordShot(t, dir, minute.Add(time.Duration(3*i)*time.Second), x, fmt.Sprintf("s%02d", i))
	}
	// 手动改名的同分钟截图：坐标合法、标签是人写的，mtime 夹在中段。
	writeCoordShot(t, dir, minute.Add(10*time.Second), "123.450000", "手工改名")
	// 上一分钟（文件名 16:47）里的一张，落盘却晚于同分钟所有图：跨分钟边界时
	// 文件名里的分钟与 mtime 就是这么错位的，锚点分钟必须把上一分钟一起评估。
	writeShotFile(t, dir, "2026-11-14[16-47]_-300.000000, 17.72, 123.07_0.00000, 0.74010, 0.00000, 0.67249_跨分钟.png",
		minute.Add(55*time.Second))
	// 不合格式的 PNG：同分钟与下一分钟各一张，倒着扫时会先撞到它们。
	writeShotFile(t, dir, "2026-11-14[16-48]_拼图.png", minute.Add(20*time.Second))
	writeShotFile(t, dir, "2026-11-14[16-49]_截图.png", minute.Add(40*time.Second))

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) <= 12 {
		t.Fatalf("前置条件：同分钟候选要超过 12 张，实际目录里只有 %d 项", len(entries))
	}

	check := func(label string, since time.Time) {
		t.Helper()
		wantPos, wantAt, wantErr := scanLatestShotAll(entries, m, since)
		gotPos, gotAt, gotErr := scanLatestShot(dir, m, since)
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("%s：错误不一致 %v vs %v", label, gotErr, wantErr)
		}
		shotEqual(t, label, gotPos, gotAt, wantPos, wantAt)
	}

	check("同分钟乱序：since 是零值", time.Time{})
	check("同分钟乱序：since 在最早一张之前", minute.Add(-time.Hour))
	check("同分钟乱序：since 落在中段", minute.Add(20*time.Second))
	check("同分钟乱序：since 正好等于跨分钟那张的 mtime", minute.Add(55*time.Second))
	check("同分钟乱序：since 比所有都新", minute.Add(10*time.Minute))

	// 显式钉住选中的是 mtime 最新那张（上一分钟、X=-300），
	// 而不是字典序最大的那张 —— 否则「相等」可能只是两边一起选错。
	pos, at, err := scanLatestShot(dir, m, time.Time{})
	if err != nil || pos == nil {
		t.Fatalf("同分钟乱序：取不到位置 err=%v", err)
	}
	if pos.X != -300 || !at.Equal(minute.Add(55*time.Second)) {
		t.Fatalf("同分钟乱序：应该选中上一分钟的 X=-300 @ %v，实际 X=%g @ %v",
			minute.Add(55*time.Second), pos.X, at)
	}

	// since 落在跨分钟那张之后：只剩下最早的那批（都早于 since）以外的候选，
	// 两条路径仍必须一致 —— 不允许快路径因为「锚点分钟里没合格的」就提前返回 nil。
	check("同分钟乱序：since 卡在最新两张之间", minute.Add(50*time.Second))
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
