package automation

// 截图清理：自动截图每隔几秒按一次，一局就能堆几百张。而截图文件夹是游戏自己在用的
// 正式目录，玩家手动按截图键拍的也躺在里面，所以清理只针对「本程序按出来的」那些。判据有两路：
//
//  1. 精确文件名（首选）：按完键、确认新落盘的那张图之后把名字登记进 shotmarks.json
//     的 "files"（MarkAutoShotFile）。这是唯一可信的归属。
//  2. 历史时间点（"marks"，老版本只有这个）：每按一次记一个时间点，只能说明「这个时刻
//     按过一次键」。3 秒/5 秒间隔时相邻窗口首尾相连，整段时间都落窗 —— 所以**不许**
//     单文件独立落窗就判定，必须按时间窗连通分量做「文件 ↔ 标记」碰撞检测：
//     每个按键最多对应 1 张自动截图，分量里文件数多于标记数就是归属不明（混进了手动
//     截图或别的 PNG），该分量内所有未确权文件一律保留。
//
// 归属不明就保留：少删几张只是占点硬盘，误删一张就是永久丢数据。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
)

const (
	shotMarkBefore = 1 * time.Second // 文件可能比按键时间稍早一点
	shotMarkAfter  = 5 * time.Second // 按键到游戏写盘之间的延迟
	shotMarkCap    = 4000
	shotCleanEvery = 20 * time.Second
	shotMinAge     = 60 * time.Second // 太新的不删，可能正在被读
)

var shotMarks struct {
	sync.Mutex
	times    []int64  // 按键时间点（秒），升序
	files    []string // 精确登记过的自动截图文件名，旧 → 新，同样受 shotMarkCap 封顶
	loaded   bool
	dirty    bool // 有还没落盘的新标记：退出时 FlushShotMarks 靠它判断要不要写
	lastSave time.Time
}

func shotMarksPath() string {
	if dir := appDirValue(); dir != "" {
		return filepath.Join(dir, "shotmarks.json")
	}
	return "shotmarks.json"
}

// loadShotMarks 读一次历史标记，程序重启后仍然认得出以前自动拍的截图。
func loadShotMarks() {
	shotMarks.Lock()
	if shotMarks.loaded {
		shotMarks.Unlock()
		return
	}
	shotMarks.loaded = true
	shotMarks.Unlock()

	var file struct {
		Marks []int64  `json:"marks"`
		Files []string `json:"files,omitempty"` // 老版本没有这个键：读不到就是空集合，纯时间窗兜底
	}
	data, err := os.ReadFile(shotMarksPath())
	if err != nil {
		return
	}
	if json.Unmarshal(data, &file) != nil {
		return
	}
	sort.Slice(file.Marks, func(i, j int) bool { return file.Marks[i] < file.Marks[j] })

	shotMarks.Lock()
	shotMarks.times = file.Marks
	if len(shotMarks.times) > shotMarkCap {
		shotMarks.times = shotMarks.times[len(shotMarks.times)-shotMarkCap:]
	}
	shotMarks.files = file.Files
	if len(shotMarks.files) > shotMarkCap {
		shotMarks.files = shotMarks.files[len(shotMarks.files)-shotMarkCap:]
	}
	shotMarks.Unlock()
}

func saveShotMarksLocked() {
	file := struct {
		Marks []int64  `json:"marks"`
		Files []string `json:"files,omitempty"`
	}{Marks: shotMarks.times, Files: shotMarks.files}
	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	if fsutil.WriteFileAtomic(shotMarksPath(), data) == nil {
		shotMarks.lastSave = time.Now()
		shotMarks.dirty = false
	}
}

// MarkAutoShot 记下「这一次按键」的时间点。
func MarkAutoShot(t time.Time) {
	loadShotMarks()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	shotMarks.times = appendShotMark(shotMarks.times, t.Unix(), shotMarkCap)
	shotMarks.dirty = true
	if time.Since(shotMarks.lastSave) > 10*time.Second {
		saveShotMarksLocked()
	}
}

// MarkAutoShotFile 精确登记「这张 PNG 是本程序按出来的」，是清理时唯一可信的归属。
//
// 时间点只能说明「那一秒按过键」，隔 3~5 秒连按时整段时间都落窗，落窗的手动截图
// 会被一起算成自动的（v1.3.11 审查报告里的 TestAuditManual 就是这条）。
// 只有确认了新落盘的文件名，才敢写进这里。
func MarkAutoShotFile(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	loadShotMarks()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	// 同名重复登记只留一份：files 是「哪些文件属于我」的集合，不是按键流水。
	for i := len(shotMarks.files) - 1; i >= 0; i-- {
		if shotMarks.files[i] == name {
			return
		}
	}
	shotMarks.files = append(shotMarks.files, name)
	if len(shotMarks.files) > shotMarkCap {
		shotMarks.files = shotMarks.files[len(shotMarks.files)-shotMarkCap:]
	}
	shotMarks.dirty = true
	if time.Since(shotMarks.lastSave) > 10*time.Second {
		saveShotMarksLocked()
	}
}

// appendShotMark 把 sec 放进已按升序排好的标记列表，并保持升序。
//
// 正常情况就是 append（快路径）。但本机时钟回拨时新标记会比尾部小，
// 直接 append 就破坏了 isAutoShot 二分查找依赖的有序前提 ——
// 回拨那段时间的截图全部认不出来，等于永远清不掉（漏清）。
// 回拨是罕见事件，所以只有真正乱序时才做一次插入。
func appendShotMark(times []int64, sec int64, maxLen int) []int64 {
	if len(times) == 0 || sec >= times[len(times)-1] {
		times = append(times, sec)
	} else {
		i := sort.Search(len(times), func(i int) bool { return times[i] > sec })
		times = append(times, 0)
		copy(times[i+1:], times[i:])
		times[i] = sec
	}
	if maxLen > 0 && len(times) > maxLen {
		times = times[len(times)-maxLen:]
	}
	return times
}

// FlushShotMarks 立刻把内存里的自动截图标记落盘，返回是否真的写了。
//
// MarkAutoShot 只在「距上次落盘超过 10 秒」时才写文件（一局几百张，逐张写盘太吵），
// 于是最后不满 10 秒的那几次按键只在内存里。进程一退（窗口关掉 / 托盘退出 /
// POST /quit / fatal），这些标记就丢了，对应截图以后会被当成手动截图、永远清不掉。
// 主程序的每条退出路径都必须调一次。
//
// 只写程序目录下的 shotmarks.json（shotMarksPath），不碰别处：火绒只放行 exe 目录，
// 见 cleaner_purge.go 顶部那段 HIPS 说明。
func FlushShotMarks() bool {
	shotMarks.Lock()
	defer shotMarks.Unlock()
	if !shotMarks.loaded || !shotMarks.dirty {
		return false
	}
	saveShotMarksLocked()
	return !shotMarks.dirty
}

// isAutoShot 判断某个文件的修改时间是否落在某次自动按键附近。
//
// 注意：这只是「落窗」这一层的判据，单独用它判定归属会被相邻按键的重叠窗口骗到
// （3 秒/5 秒间隔时窗口首尾相连，整段时间里任何 PNG 都落窗）。真正决定删不删的是
// shotAutoNames 的碰撞检测，本函数只服务于历史用例与单点查询。
func isAutoShot(mod time.Time) bool {
	loadShotMarks()
	sec := mod.Unix()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	// 文件可能比按键早一点（缓存刷盘），也可能晚几秒（游戏写盘慢）。
	lo := sec - int64(shotMarkAfter/time.Second)
	hi := sec + int64(shotMarkBefore/time.Second)
	i := sort.Search(len(shotMarks.times), func(i int) bool { return shotMarks.times[i] >= lo })
	return i < len(shotMarks.times) && shotMarks.times[i] <= hi
}

// shotMarkSpan 是一段「窗口彼此重叠」的按键标记的连通分量。
type shotMarkSpan struct {
	from, to int64 // 这段所有窗口的并集（秒）
	marks    int   // 段内按键次数
	lastMark int64 // 段内最后一个标记（判断下一段是否与之相接）
}

// shotMarkSpans 把按键时间点折成连通分量。
//
// 单次按键的归属窗口是 [标记-1s, 标记+5s]：文件可能比按键稍早一点落盘（缓存刷盘），
// 也可能晚几秒（游戏写盘慢）—— 与 isAutoShot 的偏移完全一致。两次按键相隔 ≤6 秒时
// 两个窗口首尾相接，文件落在这段时间里根本无法区分是哪一次按出来的；3 秒/5 秒的
// 自动间隔正好整段重叠，所以必须以「段」为单位判定，不能逐文件独立落窗。
func shotMarkSpans(marks []int64) []shotMarkSpan {
	before := int64(shotMarkBefore / time.Second)
	after := int64(shotMarkAfter / time.Second)
	spans := make([]shotMarkSpan, 0, len(marks))
	for _, m := range marks {
		if n := len(spans); n > 0 && m-spans[n-1].lastMark <= before+after {
			spans[n-1].lastMark = m
			spans[n-1].to = m + after
			spans[n-1].marks++
			continue
		}
		spans = append(spans, shotMarkSpan{from: m - before, to: m + after, marks: 1, lastMark: m})
	}
	return spans
}

// shotAutoNames 返回 files 里「确认属于本程序按出来」的那些名字。
//
// 两层判据，宁可少认不可错认：
//  1. 精确登记（shotMarks.files）—— 按完键确认了新落盘的文件名，直接认定。
//  2. 只有历史时间戳的老标记 —— 按连通分量做「文件 ↔ 标记」碰撞检测：
//     每个按键最多对应 1 张截图，所以分量内**落窗文件总数**（含已登记的那些）
//     不能超过分量内的标记数。超了就说明这段时间里混进了别的 PNG（手动截图、
//     同秒连拍、改过名的文件），分量内所有未确权文件全部视为归属不明、一个都不删。
//     没超时按 1-to-1 认领（现有间隔 1 分钟的用例走这条）。
//
// 返回的集合只包含 files 里真实存在的名字。
func shotAutoNames(files []mapstate.ShotFile) map[string]bool {
	auto := make(map[string]bool, len(files))
	if len(files) == 0 {
		return auto
	}
	loadShotMarks()
	shotMarks.Lock()
	marks := append([]int64(nil), shotMarks.times...)
	registered := make(map[string]bool, len(shotMarks.files))
	for _, name := range shotMarks.files {
		registered[name] = true
	}
	shotMarks.Unlock()

	type cand struct {
		name  string
		sec   int64
		owned bool // 已精确登记
	}
	all := make([]cand, 0, len(files))
	for _, f := range files {
		owned := registered[f.Name]
		if owned {
			auto[f.Name] = true // 精确登记：唯一可信的归属
		}
		all = append(all, cand{name: f.Name, sec: f.Mod.Unix(), owned: owned})
	}
	if len(marks) == 0 {
		return auto
	}
	sort.Slice(marks, func(i, j int) bool { return marks[i] < marks[j] })
	sort.Slice(all, func(i, j int) bool { return all[i].sec < all[j].sec })

	// 两边一起扫：分量之间互不重叠，指针只会前进。
	idx := 0
	for _, sp := range shotMarkSpans(marks) {
		for idx < len(all) && all[idx].sec < sp.from {
			idx++ // 落在所有窗口之外：不是自动截图
		}
		start := idx
		unknown := 0
		for idx < len(all) && all[idx].sec <= sp.to {
			if !all[idx].owned {
				unknown++
			}
			idx++
		}
		if unknown == 0 {
			continue
		}
		if total := idx - start; total > sp.marks {
			// 这段归属不明：落窗文件比按键还多，分不清哪张是程序拍的 —— 整段保留。
			// 少删几张只占硬盘，误删一张是永久丢数据。
			continue
		}
		for _, c := range all[start:idx] {
			if !c.owned {
				auto[c.name] = true
			}
		}
	}
	return auto
}

// ShotCleanConfig 存 shotclean.json。
type ShotCleanConfig struct {
	Enabled bool `json:"enabled"`
	Keep    int  `json:"keep"`
}

func shotCleanPath() string {
	if dir := appDirValue(); dir != "" {
		return filepath.Join(dir, "shotclean.json")
	}
	return "shotclean.json"
}

// LoadShotCleanConfig 读 shotclean.json。没有这个文件时默认关闭（一律不删）。
func LoadShotCleanConfig() ShotCleanConfig {
	// 默认关闭：没有 shotclean.json 时一律不删。首次启动就默认开启永久删除，
	// 等于把一个还没被验证过的判据直接接到用户唯一的截图目录上。
	// 用户在页面上显式保存过（文件存在）之后，才按配置值生效。
	cfg := ShotCleanConfig{Enabled: false, Keep: 300}
	if data, err := os.ReadFile(shotCleanPath()); err == nil {
		var c ShotCleanConfig
		if json.Unmarshal(data, &c) == nil {
			cfg = c
		}
	}
	if cfg.Keep < 20 {
		cfg.Keep = 20
	}
	if cfg.Keep > 5000 {
		cfg.Keep = 5000
	}
	return cfg
}

// SaveShotCleanConfig 原子写 shotclean.json。
func SaveShotCleanConfig(cfg ShotCleanConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(shotCleanPath(), data)
}

// ListShotFiles 列出目录里的 PNG（按「旧 → 新」排好），复用 mapstate.ShotFile。
func ListShotFiles(dir string) ([]mapstate.ShotFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]mapstate.ShotFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, mapstate.ShotFile{Name: e.Name(), Mod: info.ModTime(), Size: info.Size()})
	}
	sortShots(files)
	return files, nil
}

// shotNameTime 抠出游戏截图文件名里的时间：形如 2026-12-08[23-15]_80.41,...png。
// 游戏自己写进名字里，精度到分钟；名字不是这个格式（手动截图、改过名）时返回 false。
func shotNameTime(name string) (time.Time, bool) {
	if len(name) < 17 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02[15-04]", name[:17])
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// shotSortTime 是单个文件的排序时刻：名字里有游戏时间就用它，否则退回 mtime。
//
// 每个文件独立算 key 再比较，才是严格全序。若改成「两边都有名字时间才比名字、
// 否则比 mtime」，比较关系会出现 a<b、b<c、c<a 的环，排序结果随目录枚举顺序变。
func shotSortTime(f mapstate.ShotFile) time.Time {
	if t, ok := shotNameTime(f.Name); ok {
		return t
	}
	return f.Mod
}

// sortShots 把截图按「旧 → 新」排好，给「保留最近 Keep 张」用。
//
// 主键是文件名里的游戏时间，不是 mtime：本机时钟回拨/夏令时跳变时 mtime 会整体倒退，
// 按 mtime 排序会把旧图当成最新留下、把刚拍的新图当最早删掉。
// 同一分钟里可能连拍十几张（间隔 5 秒），第二键用 mtime；最后用文件名兜底 ——
// 任何情况下顺序都确定，同秒并列也不会随实现变化翻来覆去。
func sortShots(files []mapstate.ShotFile) {
	sort.SliceStable(files, func(i, j int) bool {
		ti, tj := shotSortTime(files[i]), shotSortTime(files[j])
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if !files[i].Mod.Equal(files[j].Mod) {
			return files[i].Mod.Before(files[j].Mod)
		}
		return files[i].Name < files[j].Name
	})
}

var shotClean struct {
	sync.Mutex
	Total   int
	Auto    int
	Deleted int
	Freed   int64
	Last    string
	Error   string
	Folder  string
	Scanned time.Time
	Running bool

	// 删不掉时留给用户双击的那份批处理。三个字段只描述「待清理」，不是已释放的量。
	PendingBat   string
	PendingCount int
	PendingBytes int64
}

// ShotCleanView 是 /shotclean 的响应。
type ShotCleanView struct {
	Enabled bool   `json:"enabled"`
	Keep    int    `json:"keep"`
	Folder  string `json:"folder"`
	Total   int    `json:"total"`
	Auto    int    `json:"auto"`
	Deleted int    `json:"deleted"`
	Freed   int64  `json:"freed"`
	Last    string `json:"last"`
	Error   string `json:"error"`
	Running bool   `json:"running"`

	// 火绒一类 HIPS 拦住本进程树时，程序自己删不动，只能把清单写成 bat 让用户点一下。
	// blocked 为 true 时前端要把 pendingBat / pendingCount / pendingBytes 显示出来。
	Blocked      bool   `json:"blocked"`
	PendingBat   string `json:"pendingBat,omitempty"`
	PendingCount int    `json:"pendingCount,omitempty"`
	PendingBytes int64  `json:"pendingBytes,omitempty"`
}

// ShotCleanSnapshot 汇总清理状态给页面轮询（含 5 秒内的目录计数快照）。
func ShotCleanSnapshot(dir string) ShotCleanView {
	refreshShotCounts(dir)
	cfg := LoadShotCleanConfig()
	shotClean.Lock()
	defer shotClean.Unlock()
	view := ShotCleanView{
		Enabled: cfg.Enabled,
		Keep:    cfg.Keep,
		Folder:  shotClean.Folder,
		Total:   shotClean.Total,
		Auto:    shotClean.Auto,
		Deleted: shotClean.Deleted,
		Freed:   shotClean.Freed,
		Last:    shotClean.Last,
		Error:   shotClean.Error,
		Running: shotClean.Running,

		Blocked:      shotClean.PendingCount > 0,
		PendingBat:   shotClean.PendingBat,
		PendingCount: shotClean.PendingCount,
		PendingBytes: shotClean.PendingBytes,
	}
	return view
}

// PendingPurgeCount 是「删不掉、等着用户双击 bat」的张数。
//
// 这根线让根目录 heartbeat_windows.go 读得到待清理量，而不必直接摸 shotClean 的内部锁 ——
// 指纹里少一个量就会让「待清理数变了」这类状态变化被节流掉。
func PendingPurgeCount() int {
	shotClean.Lock()
	defer shotClean.Unlock()
	return shotClean.PendingCount
}

// InvalidateShotCleanScan 让下一次 Snapshot 强制重数目录（/shotclean 的 POST 保存配置后调）。
func InvalidateShotCleanScan() {
	shotClean.Lock()
	shotClean.Scanned = time.Time{}
	shotClean.Unlock()
}

// refreshShotCounts 数一下目录里总共有多少 PNG、其中多少是自动拍的（5 秒缓存）。
func refreshShotCounts(dir string) {
	if dir == "" {
		return
	}
	shotClean.Lock()
	stale := shotClean.Folder != dir || time.Since(shotClean.Scanned) > 5*time.Second
	shotClean.Unlock()
	if !stale {
		return
	}
	files, err := ListShotFiles(dir)
	total, auto := 0, 0
	if err == nil {
		total = len(files)
		auto = len(shotAutoNames(files))
	}
	shotClean.Lock()
	shotClean.Total, shotClean.Auto = total, auto
	shotClean.Folder, shotClean.Scanned = dir, time.Now()
	if err != nil {
		shotClean.Error = "读取截图文件夹失败：" + err.Error()
	}
	shotClean.Unlock()
}

// RunShotClean 保留最近 Keep 张自动截图，删掉更早的（手动截图不动）。
func RunShotClean(dir string, force bool) (deleted int, freed int64, err error) {
	cfg := LoadShotCleanConfig()
	if !cfg.Enabled && !force {
		return 0, 0, nil
	}
	if dir == "" {
		return 0, 0, os.ErrNotExist
	}
	files, err := ListShotFiles(dir)
	if err != nil {
		return 0, 0, err
	}
	// 归属判定走 shotAutoNames：精确登记的文件直接认定，只有历史时间戳的走碰撞检测，
	// 归属不明的整段保留。别退回「逐文件 isAutoShot」——那正是误删手动截图的判据。
	owned := shotAutoNames(files)
	auto := make([]mapstate.ShotFile, 0, len(owned))
	for _, f := range files {
		if owned[f.Name] {
			auto = append(auto, f)
		}
	}
	if len(auto) <= cfg.Keep {
		// 已经回到保留线以内：上一轮攒下的「待清理」提示不再成立，清掉它。
		// 这一条不能漏——否则用户双击跑完 bat、自动截图降到 keep 以下，
		// 下一轮直接在这里 return，页面会一直挂着「还有 30 张删不动」的假警报。
		clearPendingPurge()
		return 0, 0, nil
	}
	cut := time.Now().Add(-shotMinAge)
	var blocked []mapstate.ShotFile // os.Remove 删不掉的，写成批处理等用户双击
	for _, f := range auto[:len(auto)-cfg.Keep] {
		if f.Mod.After(cut) {
			continue
		}
		full := filepath.Join(dir, f.Name)
		if os.Remove(full) == nil {
			deleted++
			freed += f.Size
			continue
		}
		// 删不掉基本只有一种原因：HIPS 拦了本程序的进程树（见 cleaner_purge.go 顶部注释）。
		// 这里不逐张尝试别的 API——实测那几条路全被拦，只是白花时间。
		blocked = append(blocked, f)
	}
	if len(blocked) > 0 {
		paths := make([]string, 0, len(blocked))
		var sum int64
		for _, f := range blocked {
			paths = append(paths, filepath.Join(dir, f.Name))
			sum += f.Size
		}
		if bat, n := writePurgeBat(paths); n > 0 {
			// 批处理还没被执行，这几个数只是「待清理」，不能当成已释放。
			shotClean.Lock()
			shotClean.PendingBat = bat
			shotClean.PendingCount = n
			shotClean.PendingBytes = sum
			shotClean.Unlock()
		}
	} else if deleted > 0 {
		// 上一轮攒的 bat 已经被用户点过（或本来就没拦住），清掉待清理状态，
		// 否则页面会一直挂着一条早就不成立的「请双击」提示。
		clearPendingPurge()
	}
	return deleted, freed, nil
}

// clearPendingPurge 撤销「待清理」状态。注意它只清状态、不删 bat 文件：
// 用户可能正拿着那个文件，或想留着以后点。
func clearPendingPurge() {
	shotClean.Lock()
	shotClean.PendingBat = ""
	shotClean.PendingCount = 0
	shotClean.PendingBytes = 0
	shotClean.Unlock()
}

// CleanShotNow 跑一次清理并写状态（页面点「立即清理」也走这里）。
func CleanShotNow(dir string, force bool) ShotCleanView {
	shotClean.Lock()
	if shotClean.Running {
		shotClean.Unlock()
		return ShotCleanSnapshot(dir)
	}
	shotClean.Running = true
	shotClean.Unlock()

	deleted, freed, err := RunShotClean(dir, force)

	shotClean.Lock()
	shotClean.Running = false
	if err != nil {
		shotClean.Error = err.Error()
	} else {
		shotClean.Error = ""
	}
	shotClean.Deleted += deleted
	shotClean.Freed += freed
	if deleted > 0 {
		shotClean.Last = time.Now().Format("15:04:05") + " 删了 " + itoa(deleted) + " 张"
	}
	shotClean.Scanned = time.Time{} // 强制重数
	shotClean.Unlock()
	return ShotCleanSnapshot(dir)
}

// StartShotCleaner 后台每 20 秒检查一次，超过保留张数就删最旧的自动截图。
func StartShotCleaner(dir string) {
	loadShotMarks()
	go func() {
		for {
			time.Sleep(shotCleanEvery)
			if dir == "" {
				continue
			}
			CleanShotNow(dir, false)
		}
	}()
}
