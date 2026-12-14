package mapstate

// 共享截图目录文件索引（清单 30）。
//
// 为什么要有它：截图目录里常态有 3000~5000 张 PNG，而同一份目录同时被三处反复枚举：
//   - 定位（shot.go 的 ScanLatestShot，/position 每 750ms 一拍、两个轮询者）；
//   - 自动截图跟随（automation 的跟随循环，500ms 一拍）；
//   - 清理统计（cleaner.go 的 ListShotFiles，被 refreshShotCounts / RunShotClean 调）。
//
// 以前每条路径都自己 os.ReadDir + 逐张 e.Info()，等于每秒几千次 stat、几十次全目录枚举。
// 这里把「目录 → PNG 元数据」收成一份**线程安全**的缓存，三条路径共用：
//   - 每次查询只做一次 os.Stat(dir) 的轻量检测，再按两档节奏决定要不要重新枚举；
//   - 重新枚举时只给新增条目与最新分钟组补 Info()，已知条目复用缓存元数据；
//   - 每 30 秒（或显式 ForceRefresh）做一次全量补扫，纠正「同名文件被就地覆盖」；
//   - 对外只给副本（按文件名升序），绝不把内部切片交出去。
//
// 语义红线：索引只负责**文件清单**，选哪张图仍然由 ScanLatestShot 的同一套判据决定，
// 所以接入索引不会改变选图结果（见 shot_index_test.go 的逐条一致性断言）。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 索引的两档刷新节奏。
//
//   - QuickTTL：目录 mtime 没变时，「多久之内可以不再 ReadDir」的上限。**不能没有** ——
//     实测（本机 NTFS，40 轮）删掉一个文件后有 16 轮 os.Stat(dir) 的 mtime 与 size
//     一个字节都没变，目录时间戳在删/改名上根本不可靠。所以「mtime 变了」只当加速信号，
//     真正的兜底是这条时间上限：过期就无条件重新枚举一次（只枚举，不逐张 stat）。
//     取 200ms 是有依据的：它小于本仓所有轮询间隔（手机抓图 260ms、跟随 500ms、
//     /position 750ms），也正好等于历史上 latestShotCacheTTL，所以任何「到下一拍该看见」
//     的文件，下一拍照样看得见。
//   - FullRescan：全量补扫周期。文件被**就地覆盖**（名字不变、mtime 变）时目录 mtime
//     也可能一动不动，只有这一档会把所有条目重新 Info 一遍。
const (
	shotIndexQuickTTL   = 200 * time.Millisecond
	shotIndexFullRescan = 30 * time.Second
)

// ShotIndexStats 是索引累计干活的次数，只给单测与诊断用（不是性能指标）。
type ShotIndexStats struct {
	DirStats  int64 // os.Stat(dir) 次数
	DirReads  int64 // os.ReadDir(dir) 次数
	FileInfos int64 // 逐文件 Info()（stat）次数
}

// shotIndexEntry 是索引里的一条：文件名 + 元数据 + 是否普通文件。
//
// 为什么单独记 regular：定位扫描（shotEntry）只认普通文件，清理统计只要「不是目录的 .png」。
// 两份语义必须各自保持原样，所以索引把判断结果一起存下来，由调用方挑。
type shotIndexEntry struct {
	file    ShotFile
	regular bool
}

// shotDirIndex 是单个目录的缓存。
type shotDirIndex struct {
	entries []shotIndexEntry          // 按文件名升序（os.ReadDir 的顺序）
	byName  map[string]shotIndexEntry // 复用元数据用：名字还在就抄这份

	dirMod  time.Time // 上次扫描时目录的 mtime
	dirSize int64     // 上次扫描时目录的 size（目录项变了它也会变，多一根判据）

	readAt  time.Time // 上次 ReadDir
	scanned time.Time // 上次全量补扫（所有条目都重新 Info）

	valid bool // 至少成功扫过一次
	dirty bool // 调用方要求下一次查询必须重新 ReadDir（InvalidateShotIndex）
}

// 说明：这里没有单独的「上次轻量检测时间」字段。QuickTTL 是按 readAt 算的 ——
// 一次成功的枚举本身就包含了目录时间戳检测，再单独记一份只会让两套时钟打架。

// ShotIndex 是共享的截图目录索引。零值不可用，请用 NewShotIndex。
type ShotIndex struct {
	// 两档节奏都是可写字段而不是常量：单测要把它们调小/调零来构造场景，
	// 生产代码一律用 NewShotIndex 给的默认值，不在这里改。
	//
	// QuickTTL 设成负数表示「每次都重新枚举目录」：单测要断言「目录内容一变，
	// 下一次查询立刻看得到」，不想让「1 秒内可以复用」这档缓存把断言变成靠运气。
	QuickTTL   time.Duration
	FullRescan time.Duration

	mu    sync.Mutex
	dirs  map[string]*shotDirIndex
	now   func() time.Time
	stat  func(string) (os.FileInfo, error)
	stats ShotIndexStats
}

// NewShotIndex 建一个空索引（默认节奏见文件顶部说明）。
func NewShotIndex() *ShotIndex {
	return &ShotIndex{
		QuickTTL:   shotIndexQuickTTL,
		FullRescan: shotIndexFullRescan,
		dirs:       make(map[string]*shotDirIndex),
		now:        time.Now,
		stat:       os.Stat,
	}
}

// NewStrictShotIndex 建一个「每次查询都重新枚举目录」的索引：只给单测用。
//
// 它仍然复用已知条目的元数据、仍然按全量补扫周期纠正就地覆盖，
// 所以既能断言「目录一变立刻可见」，又能断言「不再逐张 stat」。
func NewStrictShotIndex() *ShotIndex {
	idx := NewShotIndex()
	idx.QuickTTL = -1
	return idx
}

// DefaultShotIndex 是全仓共用的那一份索引：定位、跟随、清理统计都走它。
var DefaultShotIndex = NewShotIndex()

// ListShotFiles 返回目录里的 PNG（按文件名升序），复用索引，不触碰内部切片。
func (idx *ShotIndex) ListShotFiles(dir string) ([]ShotFile, error) {
	return idx.list(dir, false, false)
}

// ListShotFilesFresh 与 ListShotFiles 一样，但本次一定重新 os.ReadDir。
//
// 给「不能让缓存挡住刚落盘的新截图」的采样点用（自动截图的跟随循环）：
// 重新枚举仍然复用已知条目的元数据（不再 stat 3000 张），只是省掉「刚查过就复用」
// 这条捷径，所以既不会漏看新文件，也不会退化成原来那种逐张 stat。
func (idx *ShotIndex) ListShotFilesFresh(dir string) ([]ShotFile, error) {
	return idx.list(dir, false, true)
}

// listShots 只返回**普通文件**（定位扫描的语义：符号链接/设备文件不算截图）。
//
// 走完整的「轻量检测 + 两档节奏」：定位是 750ms 一拍的热路径，靠 os.Stat(dir) +
// QuickTTL(200ms) 就够 —— 这两个数都比一拍小，所以晚一拍的风险是 0，而旧实现里
// 紧跟每次 ReadDir 的 3000 次 Info() 被彻底省掉了。
func (idx *ShotIndex) listShots(dir string) ([]ShotFile, error) {
	return idx.list(dir, true, false)
}

// InvalidateShotIndex 让下一次查询重新读目录（写操作后调用：挪进暂存区 / 恢复回来）。
//
// 它**不清空已缓存的元数据**：下一次扫描仍然复用已知条目，只对新增与最新分钟组取 Info，
// 所以「清一次就退化成全量 3000 次 stat」不会发生。
func InvalidateShotIndex(dir string) { DefaultShotIndex.Invalidate(dir) }

// Invalidate 是 InvalidateShotIndex 的实例版。
func (idx *ShotIndex) Invalidate(dir string) {
	if dir == "" {
		return
	}
	idx.mu.Lock()
	if st := idx.dirs[dir]; st != nil {
		st.dirty = true
	}
	idx.mu.Unlock()
}

// ForceRefreshShotIndex 立刻做一次全量补扫（所有条目重新 Info）。
func ForceRefreshShotIndex(dir string) error { return DefaultShotIndex.ForceRefresh(dir) }

// ForceRefresh 是 ForceRefreshShotIndex 的实例版。
func (idx *ShotIndex) ForceRefresh(dir string) error {
	if dir == "" {
		return os.ErrNotExist
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	st := idx.dirs[dir]
	if st == nil {
		st = &shotDirIndex{}
		idx.dirs[dir] = st
	}
	return idx.refreshLocked(dir, st, true, idx.clock())
}

// ShotIndexStatsSnapshot 取默认索引的累计计数（单测用）。
func ShotIndexStatsSnapshot() ShotIndexStats { return DefaultShotIndex.Stats() }

// Stats 是 ShotIndexStatsSnapshot 的实例版。
func (idx *ShotIndex) Stats() ShotIndexStats {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.stats
}

// list 是索引的取数入口。regularOnly=true 时只留普通文件（定位扫描的语义）；
// forceRead=true 时跳过「刚查过且目录没变」这条捷径。
func (idx *ShotIndex) list(dir string, regularOnly, forceRead bool) ([]ShotFile, error) {
	if dir == "" {
		return nil, os.ErrNotExist
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	now := idx.clock()
	st := idx.dirs[dir]
	if st == nil {
		st = &shotDirIndex{}
		idx.dirs[dir] = st
	}

	// 全量补扫到了（或从来没扫成功过）：这次必须重新取所有条目的 Info。
	full := !st.valid ||
		(idx.FullRescan > 0 && now.Sub(st.scanned) >= idx.FullRescan)

	scan := full || st.dirty || forceRead
	if !scan {
		// 两条判据，缺一不可：
		//  1. 目录 mtime/size 变了 —— 最便宜的「可能有新文件」信号，但它在删/改名上不可靠，
		//     所以只能用来**提前**触发，不能用来判定「没变化」；
		//  2. 距上次枚举超过 QuickTTL —— 真正的兜底。实测有 40% 的删除完全不动目录时间戳，
		//     只靠判据 1 就会把已删掉的文件一直当成截图。
		info, err := idx.statDir(dir)
		if err != nil {
			// 目录读不到（被删/被拒）：缓存作废，错误原样交回，不能拿旧清单硬撑。
			delete(idx.dirs, dir)
			return nil, err
		}
		idx.stats.DirStats++
		if !info.IsDir() {
			scan = true // 不是目录：交给下面的 ReadDir 报错，语义与直接 os.ReadDir 一致
		} else if !info.ModTime().Equal(st.dirMod) || info.Size() != st.dirSize {
			scan = true
		}
		if !scan && (idx.QuickTTL < 0 || now.Sub(st.readAt) >= idx.QuickTTL) {
			scan = true
		}
	}
	if scan {
		if err := idx.refreshLocked(dir, st, full, now); err != nil {
			return nil, err
		}
	}
	return snapshotShots(st.entries, regularOnly), nil
}

// refreshLocked 重新枚举目录并刷新缓存。调用方必须持有 idx.mu。
func (idx *ShotIndex) refreshLocked(dir string, st *shotDirIndex, full bool, now time.Time) error {
	// 先取目录时间戳、再 ReadDir：这样记录下来的 mtime 只可能比实际内容旧。
	// 反过来的顺序会在「stat 与 readdir 之间刚落了新文件」时记住一个过新的 mtime，
	// 于是下一次查询以为没变化 —— 宁可多扫一次，也不许漏看新截图。
	var dirMod time.Time
	var dirSize int64
	if info, err := idx.statDir(dir); err == nil {
		idx.stats.DirStats++
		dirMod, dirSize = info.ModTime(), info.Size()
	}

	dirents, err := os.ReadDir(dir)
	idx.stats.DirReads++
	if err != nil {
		delete(idx.dirs, dir)
		return err
	}

	// 目录里最新的分钟组（以及相邻上一分钟）：增量刷新时这几个组也必须重新 Info()。
	// 只有它们会影响「哪张最新」的判定，也最可能被就地覆盖（同名重拍）。
	anchor, prev := latestShotMinuteIn(dirents)

	entries := make([]shotIndexEntry, 0, len(dirents))
	byName := make(map[string]shotIndexEntry, len(dirents))
	for _, de := range dirents {
		name := de.Name()
		if de.IsDir() || !strings.EqualFold(filepath.Ext(name), ".png") {
			continue
		}
		if old, ok := st.byName[name]; ok && !full && !ShotInMinuteGroup(name, anchor, prev) {
			// 已知条目、且不在最新分钟组：元数据直接复用，不再 stat。
			entries = append(entries, old)
			byName[name] = old
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue // 单张读不到（正在被写/被删）：跳过，下一轮再看
		}
		idx.stats.FileInfos++
		e := shotIndexEntry{
			file:    ShotFile{Name: name, Mod: info.ModTime(), Size: info.Size()},
			regular: de.Type().IsRegular(),
		}
		entries = append(entries, e)
		byName[name] = e
	}

	st.entries = entries
	st.byName = byName
	st.dirMod, st.dirSize = dirMod, dirSize
	st.readAt = now
	st.dirty = false
	if full || st.scanned.IsZero() {
		st.scanned = now
	}
	st.valid = true
	return nil
}

// StartShotIndexReaper 起一个后台清理：目录集合不该跟着进程一直涨。
//
// 只清「很久没被查询过」的目录记录（默认 10 分钟）；正在被定位/跟随/清理统计用到的
// 目录永远在几秒内有查询，不会被误清。进程退出时不需要停它。
func (idx *ShotIndex) StartShotIndexReaper(idleAfter time.Duration) {
	if idleAfter <= 0 {
		idleAfter = 10 * time.Minute
	}
	go func() {
		for {
			time.Sleep(idleAfter)
			now := idx.clock()
			idx.mu.Lock()
			for dir, st := range idx.dirs {
				if now.Sub(st.readAt) > idleAfter {
					delete(idx.dirs, dir)
				}
			}
			idx.mu.Unlock()
		}
	}()
}

// statDir 包一层 os.Stat：单测可以注入一个「目录时间戳永远不变」的假实现，
// 用来证明「只靠目录 mtime 会漏检删除」时的时间兜底真的在工作。
func (idx *ShotIndex) statDir(dir string) (os.FileInfo, error) {
	if idx.stat != nil {
		return idx.stat(dir)
	}
	return os.Stat(dir)
}

// clock 取当前时间（单测可替换）。
func (idx *ShotIndex) clock() time.Time {
	if idx.now != nil {
		return idx.now()
	}
	return time.Now()
}

// snapshotShots 复制出一份调用方能随便改的切片（按文件名升序，与 os.ReadDir 一致）。
func snapshotShots(entries []shotIndexEntry, regularOnly bool) []ShotFile {
	out := make([]ShotFile, 0, len(entries))
	for _, e := range entries {
		if regularOnly && !e.regular {
			continue
		}
		out = append(out, e.file)
	}
	return out
}

// latestShotMinuteIn 找出目录里最新的分钟组（只认能解析成 `2006-01-02[15-04]` 的名字）。
//
// 目录里混着 `0成就.png` 这类名字时它们不参与计算：拿一个解析不出来的键去算「上一分钟」
// 只会得到空串，等于把增量刷新的范围缩成零。
func latestShotMinuteIn(dirents []os.DirEntry) (anchor, prev string) {
	for _, de := range dirents {
		if de.IsDir() || !strings.EqualFold(filepath.Ext(de.Name()), ".png") {
			continue
		}
		key := ShotMinuteKey(de.Name())
		if _, err := time.Parse(shotMinuteLayout, key); err != nil {
			continue
		}
		if key > anchor {
			anchor = key
		}
	}
	if anchor == "" {
		return "", ""
	}
	return anchor, ShotPrevMinuteKey(anchor)
}
