package mapstate

// 共享截图目录索引的一致性 / 省读取次数单测（清单 30）。
//
// 判据都不靠「耗时对比」那种会抖的东西：
//  1. 一致性：共享索引喂出来的选图结果，必须与直接 os.ReadDir + ScanLatestShotAll
//     逐条一致（位置名、坐标、mtime）；
//  2. 省读取：目录没变化时连续多次查询，os.ReadDir 与逐文件 Info() 的次数不再增长；
//  3. 不漏检：目录时间戳**完全不变**时（本机实测 40% 的删除就是这样）也不能把已经
//     删掉的文件当成截图 —— 靠注入一个「mtime 永远不动」的 stat 来构造这个现场，
//     再推进假时钟跨过 QuickTTL，断言删除立刻被看见。

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// assertIndexEqualsFullScan 是这组用例的主判据：同一份目录、同一批 since，
// 共享索引路径（scanLatestShotWith）与全量扫描（ScanLatestShotAll）必须选中同一张、同一时刻。
func assertIndexEqualsFullScan(t *testing.T, idx *ShotIndex, dir string, m Map, sinces map[string]time.Time) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录失败：%v", err)
	}
	for label, since := range sinces {
		wantPos, wantAt, wantErr := ScanLatestShotAll(entries, m, since)
		gotPos, gotAt, gotErr := scanLatestShotWith(idx, dir, m, since)
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("%s：错误不一致 %v vs %v", label, gotErr, wantErr)
		}
		shotEqual(t, "索引路径 "+label, gotPos, gotAt, wantPos, wantAt)
	}
}

// TestShotIndexMatchesFullScan 覆盖需求里点名的五种现场：普通新增、同分钟 X 递减、
// 文件删除、文件 mtime 更新、以及 300+ 张规模 —— 每种都要与全量扫描逐条一致。
//
// 用 NewStrictShotIndex（每次查询都重新枚举目录、仍复用已知条目的元数据）：
// 这条用例要验的是「索引层不会漏文件、不会拿旧元数据」，不是缓存命中率，
// 让它被「1 秒内可以复用」那档缓存挡住只会把断言变成靠运气。
func TestShotIndexMatchesFullScan(t *testing.T) {
	dir := t.TempDir()
	idx := NewStrictShotIndex()
	m := testShotMap()
	base := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

	// 300+ 张规模：每分钟一张，横跨 5 小时多。
	for i := 0; i < 320; i++ {
		writeShot(t, dir, base.Add(time.Duration(i)*time.Minute), fmt.Sprintf("s%03d", i))
	}
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{
		"320 张：since 为 0":        {},
		"320 张：since 在最早之前":      base.Add(-time.Hour),
		"320 张：since 落在中段":       base.Add(160 * time.Minute),
		"320 张：since 等于某张 mtime": base.Add(77 * time.Minute),
		"320 张：since 比全部新":       base.Add(24 * time.Hour),
	})

	// 同分钟 X 递减：字典序与落盘顺序相反的那种真实现场（20 张，3 秒一张）。
	minute := base.Add(400 * time.Minute)
	for i := 0; i < 20; i++ {
		writeCoordShot(t, dir, minute.Add(time.Duration(3*i)*time.Second),
			fmt.Sprintf("%.6f", float64(119-i)), fmt.Sprintf("desc%02d", i))
	}
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{
		"同分钟递减：since 为 0": {},
		"同分钟递减：since 在中段": minute.Add(20 * time.Second),
	})
	// 显式钉住选中的是 mtime 最新那张（X=100），不是字典序最大的那张。
	pos, at, err := scanLatestShotWith(idx, dir, m, time.Time{})
	if err != nil || pos == nil {
		t.Fatalf("同分钟递减：取不到位置 err=%v pos=%v", err, pos)
	}
	if pos.X != 100 || !at.Equal(minute.Add(57*time.Second)) {
		t.Fatalf("同分钟递减：应选中 X=100 @ %v，实际 X=%g @ %v",
			minute.Add(57*time.Second), pos.X, at)
	}

	// 普通新增：新落一张更新的图，必须立刻成为选中项。
	newest := writeShot(t, dir, minute.Add(time.Hour), "tail")
	if pos, _, _ := scanLatestShotWith(idx, dir, m, time.Time{}); pos == nil || pos.Name != newest {
		t.Fatalf("新增后应选中最新的 %q，实际 %v", newest, posText(pos))
	}
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{"新增后：since 为 0": {}})

	// 文件删除：删掉最新那张，索引必须跟着变（选图退回上一张）。
	if err := os.Remove(filepath.Join(dir, newest)); err != nil {
		t.Fatal(err)
	}
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{"删除最新那张后：since 为 0": {}})
	if pos, _, _ := scanLatestShotWith(idx, dir, m, time.Time{}); pos == nil || pos.Name == newest {
		t.Fatalf("删掉的文件不该再被选中，实际 %v", posText(pos))
	}

	// 文件 mtime 更新（同名就地覆盖）：最新分钟组会被重新 Info()，所以这里必须立刻一致。
	anchorName := writeCoordShot(t, dir, minute.Add(2*time.Hour), "55.000000", "rewrite")
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{"就地覆盖最新那张：since 为 0": {}})
	if pos, at, _ := scanLatestShotWith(idx, dir, m, time.Time{}); pos == nil || pos.Name != anchorName ||
		!at.Equal(minute.Add(2*time.Hour)) {
		t.Fatalf("就地覆盖最新那张后应选中它，实际 %v @ %v", posText(pos), at)
	}

	// 旧分钟里的文件被就地覆盖（目录 mtime 可能一动不动）：这一档只能靠定期全量补扫纠正，
	// 所以显式 ForceRefresh 之后再比。
	writeShotFile(t, dir, fmt.Sprintf("%s_110, 20, 300_0, 0, 0, 1_old.png",
		base.Format("2006-01-02[15-04]")), base.Add(5*time.Hour))
	if err := idx.ForceRefresh(dir); err != nil {
		t.Fatalf("ForceRefresh: %v", err)
	}
	assertIndexEqualsFullScan(t, idx, dir, m, map[string]time.Time{"旧分钟就地覆盖 + ForceRefresh": {}})
}

// TestShotIndexStatsStopGrowingWhenDirUnchanged 是「减少重复读取」的硬判据：
// 目录没变化时，连续 20 次查询的 os.ReadDir 与逐文件 Info() 次数都不许再涨。
func TestShotIndexStatsStopGrowingWhenDirUnchanged(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	const total = 300
	for i := 0; i < total; i++ {
		writeShot(t, dir, base.Add(time.Duration(i)*time.Minute), fmt.Sprintf("s%03d", i))
	}

	// 假时钟停住：这条用例要验「短时间内什么都没变就一次都别读」，
	// 让真实时钟往前走会跨过 QuickTTL，变成在验另一件事。
	frozen := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	idx := NewShotIndex()
	idx.now = func() time.Time { return frozen }

	if _, err := idx.ListShotFiles(dir); err != nil {
		t.Fatalf("首次列举失败：%v", err)
	}
	first := idx.Stats()
	if first.FileInfos < total {
		t.Fatalf("首次扫描应该把 %d 张全部 stat 一遍，实际只有 %d", total, first.FileInfos)
	}
	if first.DirReads != 1 {
		t.Fatalf("首次扫描应该只读 1 次目录，实际 %d", first.DirReads)
	}

	for i := 0; i < 20; i++ {
		if _, err := idx.ListShotFiles(dir); err != nil {
			t.Fatalf("第 %d 次列举失败：%v", i, err)
		}
	}
	second := idx.Stats()
	if second.DirReads != first.DirReads {
		t.Fatalf("目录没变化却又读了 %d 次目录（原来 %d）", second.DirReads-first.DirReads, first.DirReads)
	}
	if second.FileInfos != first.FileInfos {
		t.Fatalf("目录没变化却又 stat 了 %d 次文件（原来 %d）", second.FileInfos-first.FileInfos, first.FileInfos)
	}

	// 跨过 QuickTTL 之后允许重新枚举一次目录，但绝不把 300 张再 stat 一遍。
	frozen = frozen.Add(shotIndexQuickTTL + time.Second)
	if _, err := idx.ListShotFiles(dir); err != nil {
		t.Fatalf("过期后列举失败：%v", err)
	}
	third := idx.Stats()
	if grew := third.DirReads - second.DirReads; grew != 1 {
		t.Fatalf("QuickTTL 过期后应该只重新读 1 次目录，实际 %d", grew)
	}
	if grew := third.FileInfos - second.FileInfos; grew > 4 {
		t.Fatalf("目录没变化时重新枚举不该逐张 stat，实际多 stat 了 %d 次（%d 张的目录）", grew, total)
	}

	// 目录里只多了一张新图：重新枚举一次目录，且只给新增 / 最新分钟组补 Info()。
	writeShot(t, dir, base.Add(time.Duration(total)*time.Minute), "brand-new")
	frozen = frozen.Add(shotIndexQuickTTL + time.Second)
	if _, err := idx.ListShotFiles(dir); err != nil {
		t.Fatalf("新增后列举失败：%v", err)
	}
	fourth := idx.Stats()
	if grewInfos := fourth.FileInfos - third.FileInfos; grewInfos > 4 {
		t.Fatalf("新增一张却 stat 了 %d 次文件（%d 张的目录，旧实现每次 300 次）",
			grewInfos, total+1)
	}
	files, err := idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("新增后列举失败：%v", err)
	}
	if len(files) != total+1 {
		t.Fatalf("新增后应有 %d 张，实际 %d", total+1, len(files))
	}
}

// TestShotIndexSeesDeletionWhenDirTimestampFrozen 是这轮改造里最要紧的一条：
// 本机实测「删掉文件后目录 mtime 与 size 一个字节都不变」有 40% 的概率，
// 所以只靠目录时间戳判断「没变化」会把已删掉的文件一直当成截图。
//
// 这里把 stat 注入成「mtime/size 永远是第一次那份」，直接构造出最坏情况：
// 删除之后推进时钟跨过 QuickTTL，索引必须自己重新枚举并丢掉已删的文件。
func TestShotIndexSeesDeletionWhenDirTimestampFrozen(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	keep := writeShot(t, dir, base, "keep")
	gone := writeShot(t, dir, base.Add(time.Minute), "gone")

	frozen := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	idx := NewShotIndex()
	idx.now = func() time.Time { return frozen }

	// 冻结目录时间戳：之后任何删除都不会体现在 os.Stat(dir) 上。
	realInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	idx.stat = func(string) (os.FileInfo, error) { return realInfo, nil }

	files, err := idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("首次列举失败：%v", err)
	}
	if len(files) != 2 {
		t.Fatalf("前置条件：应有 2 张，实际 %d", len(files))
	}

	if err := os.Remove(filepath.Join(dir, gone)); err != nil {
		t.Fatal(err)
	}

	// 目录时间戳没变、时钟也还没过期：这一次仍然命中缓存（这就是缓存该有的行为）。
	files, err = idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("列举失败：%v", err)
	}
	if len(files) != 2 {
		t.Fatalf("QuickTTL 内应当复用缓存（2 张），实际 %d 张", len(files))
	}

	// 跨过 QuickTTL：即使目录 mtime 一动不动，也必须重新枚举并看到删除。
	frozen = frozen.Add(shotIndexQuickTTL + time.Second)
	files, err = idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("过期后列举失败：%v", err)
	}
	if len(files) != 1 || files[0].Name != keep {
		t.Fatalf("目录时间戳冻结时也要看见删除：应只剩 %q，实际 %v", keep, files)
	}
}

// TestShotIndexInvalidateAfterWriteOps 锁住「挪走 / 恢复文件后主动失效」这条路：
// 不清索引就可能看到已经不在目录里的文件（清理统计会多算、定位会选中空路径）。
func TestShotIndexInvalidateAfterWriteOps(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	name := writeShot(t, dir, base, "keep")
	gone := writeShot(t, dir, base.Add(time.Minute), "gone")

	idx := NewShotIndex()
	files, err := idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("列举失败：%v", err)
	}
	if len(files) != 2 {
		t.Fatalf("前置条件：应有 2 张，实际 %d", len(files))
	}

	// 模拟「挪进暂存区」：文件消失 → 立刻失效 → 下一次查询必须看不到它。
	if err := os.Remove(filepath.Join(dir, gone)); err != nil {
		t.Fatal(err)
	}
	idx.Invalidate(dir)
	files, err = idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("失效后列举失败：%v", err)
	}
	if len(files) != 1 || files[0].Name != name {
		t.Fatalf("失效后应只剩 %q，实际 %v", name, files)
	}
}

// TestShotIndexReturnsCopies 锁住「绝不把内部切片交给调用方改」。
func TestShotIndexReturnsCopies(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	writeShot(t, dir, base, "a")
	writeShot(t, dir, base.Add(time.Minute), "b")

	idx := NewShotIndex()
	files, err := idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("列举失败：%v", err)
	}
	if len(files) != 2 {
		t.Fatalf("应有 2 张，实际 %d", len(files))
	}
	// 调用方随便改（清理统计要按「旧 → 新」重排，就是改自己那份）。
	files[0].Name = "被调用方改坏了"
	files[0].Mod = time.Time{}
	files[1] = ShotFile{}

	again, err := idx.ListShotFiles(dir)
	if err != nil {
		t.Fatalf("再次列举失败：%v", err)
	}
	if again[0].Name == "被调用方改坏了" || again[1].Name == "" {
		t.Fatalf("索引内部的切片被调用方改到了：%v", again)
	}
}

// TestShotIndexSeesBrandNewShotImmediately 是「宁可多扫一次，也不许漏看新截图」的红线：
// 刚落盘一张同分钟内更晚拍的图，下一次查询就必须看得到（默认索引，不靠 Strict）。
func TestShotIndexSeesBrandNewShotImmediately(t *testing.T) {
	dir := t.TempDir()
	m := testShotMap()
	minute := time.Date(2026, 12, 8, 12, 30, 0, 0, time.UTC)
	// 同分钟 X 递减：新图在字典序上排在**前面**，靠「倒着看末尾」是找不到的。
	writeCoordShot(t, dir, minute.Add(10*time.Second), "119.000000", "first")
	if pos, _, err := scanLatestShotWith(DefaultShotIndex, dir, m, time.Time{}); err != nil || pos == nil || pos.X != 119 {
		t.Fatalf("前置条件：应选中 X=119，实际 %v err=%v", posText(pos), err)
	}

	writeCoordShot(t, dir, minute.Add(20*time.Second), "100.000000", "second")
	pos, at, err := scanLatestShotWith(DefaultShotIndex, dir, m, time.Time{})
	if err != nil || pos == nil {
		t.Fatalf("新图落盘后取不到位置：%v", err)
	}
	if pos.X != 100 || !at.Equal(minute.Add(20*time.Second)) {
		t.Fatalf("新图落盘后应立刻选中 X=100 @ %v，实际 X=%g @ %v（索引让选图滞后）",
			minute.Add(20*time.Second), pos.X, at)
	}
}

// TestShotIndexFreshAlwaysReadsDir 锁住 ListShotFilesFresh 的语义：
// 每次都重新枚举（跟随模式靠它感知刚落盘的新图），但已知条目的元数据仍复用。
func TestShotIndexFreshAlwaysReadsDir(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)
	for i := 0; i < 50; i++ {
		writeShot(t, dir, base.Add(time.Duration(i)*time.Minute), fmt.Sprintf("s%02d", i))
	}
	frozen := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	idx := NewShotIndex()
	idx.now = func() time.Time { return frozen }
	if _, err := idx.ListShotFiles(dir); err != nil {
		t.Fatalf("首次列举失败：%v", err)
	}
	before := idx.Stats()
	if _, err := idx.ListShotFilesFresh(dir); err != nil {
		t.Fatalf("Fresh 列举失败：%v", err)
	}
	after := idx.Stats()
	if after.DirReads != before.DirReads+1 {
		t.Fatalf("Fresh 必须重新读一次目录，实际 %d 次", after.DirReads-before.DirReads)
	}
	// 允许「最新分钟组（含相邻上一分钟）」补一次 Info：那几张才可能被就地覆盖，
	// 也是选图唯一会看的那一组。这份测试目录每分钟一张，所以是 2 张。
	if grew := after.FileInfos - before.FileInfos; grew > 4 {
		t.Fatalf("Fresh 不该把 50 张重新 stat 一遍，实际多 stat 了 %d 次", grew)
	}
}

// TestShotIndexConcurrentReads 让多个 goroutine 同时查询同一份索引（定位、跟随、清理统计
// 就是并发打的），断言没有数据竞争导致的错乱、结果始终完整。
func TestShotIndexConcurrentReads(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)
	const total = 120
	for i := 0; i < total; i++ {
		writeShot(t, dir, base.Add(time.Duration(i)*time.Minute), fmt.Sprintf("s%03d", i))
	}
	idx := NewStrictShotIndex()
	done := make(chan error, 8)
	for g := 0; g < 8; g++ {
		go func(g int) {
			for i := 0; i < 20; i++ {
				files, err := idx.ListShotFiles(dir)
				if err != nil {
					done <- err
					return
				}
				if len(files) != total {
					done <- fmt.Errorf("并发读拿到 %d 张，应为 %d", len(files), total)
					return
				}
				if g%2 == 0 {
					idx.Invalidate(dir)
				}
			}
			done <- nil
		}(g)
	}
	for g := 0; g < 8; g++ {
		if err := <-done; err != nil {
			t.Fatalf("并发读取失败：%v", err)
		}
	}
}
