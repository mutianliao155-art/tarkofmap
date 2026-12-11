package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 自动截图每隔几秒按一次，一局就能堆几百张。而截图文件夹是游戏自己在用的正式目录，
// 玩家手动按截图键拍的也躺在里面，所以清理只针对「本程序按出来的」那些：
// 每按一次记一个时间点（落盘到 shotmarks.json），清理时看文件修改时间是否落在
// 某个时间点后面 5 秒内来判定，手动截图永远不会被动。

const (
	shotMarkBefore = 1 * time.Second // 文件可能比按键时间稍早一点
	shotMarkAfter  = 5 * time.Second // 按键到游戏写盘之间的延迟
	shotMarkCap    = 4000
	shotCleanEvery = 20 * time.Second
	shotMinAge     = 60 * time.Second // 太新的不删，可能正在被读
)

var shotMarks struct {
	sync.Mutex
	times    []int64
	loaded   bool
	dirty    bool // 有还没落盘的新标记：退出时 flushShotMarks 靠它判断要不要写
	lastSave time.Time
}

func shotMarksPath() string {
	if exeFolder == "" {
		return "shotmarks.json"
	}
	return filepath.Join(exeFolder, "shotmarks.json")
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
		Marks []int64 `json:"marks"`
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
	shotMarks.Unlock()
}

func saveShotMarksLocked() {
	file := struct {
		Marks []int64 `json:"marks"`
	}{Marks: shotMarks.times}
	data, err := json.Marshal(file)
	if err != nil {
		return
	}
	path := shotMarksPath()
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o644) != nil {
		return
	}
	if os.Rename(tmp, path) == nil {
		shotMarks.lastSave = time.Now()
		shotMarks.dirty = false
	}
}

// markAutoShot 记下「这一次按键」的时间点。
func markAutoShot(t time.Time) {
	loadShotMarks()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	shotMarks.times = appendShotMark(shotMarks.times, t.Unix(), shotMarkCap)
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

// flushShotMarks 立刻把内存里的自动截图标记落盘，返回是否真的写了。
//
// markAutoShot 只在「距上次落盘超过 10 秒」时才写文件（一局几百张，逐张写盘太吵），
// 于是最后不满 10 秒的那几次按键只在内存里。进程一退（窗口关掉 / 托盘退出 /
// POST /quit / fatal），这些标记就丢了，对应截图以后会被当成手动截图、永远清不掉。
// 主程序的每条退出路径都必须调一次。
//
// 只写程序目录下的 shotmarks.json（shotMarksPath），不碰别处：火绒只放行 exe 目录，
// 见 cleaner_purge.go 顶部那段 HIPS 说明。
func flushShotMarks() bool {
	shotMarks.Lock()
	defer shotMarks.Unlock()
	if !shotMarks.loaded || !shotMarks.dirty {
		return false
	}
	saveShotMarksLocked()
	return !shotMarks.dirty
}

// isAutoShot 判断某个文件的修改时间是否落在某次自动按键附近。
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

// shotCleanConfig 存 shotclean.json。
type shotCleanConfig struct {
	Enabled bool `json:"enabled"`
	Keep    int  `json:"keep"`
}

func shotCleanPath() string {
	if exeFolder == "" {
		return "shotclean.json"
	}
	return filepath.Join(exeFolder, "shotclean.json")
}

func loadShotCleanConfig() shotCleanConfig {
	cfg := shotCleanConfig{Enabled: true, Keep: 300}
	if data, err := os.ReadFile(shotCleanPath()); err == nil {
		var c shotCleanConfig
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

func saveShotCleanConfig(cfg shotCleanConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	path := shotCleanPath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// shotFile 是截图目录里的一个 PNG。
type shotFile struct {
	Name string
	Mod  time.Time
	Size int64
}

func listShotFiles(dir string) ([]shotFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]shotFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, shotFile{Name: e.Name(), Mod: info.ModTime(), Size: info.Size()})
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
func shotSortTime(f shotFile) time.Time {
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
func sortShots(files []shotFile) {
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

// shotCleanView 是 /shotclean 的响应。
type shotCleanView struct {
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

func shotCleanSnapshot(dir string) shotCleanView {
	refreshShotCounts(dir)
	cfg := loadShotCleanConfig()
	shotClean.Lock()
	defer shotClean.Unlock()
	view := shotCleanView{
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
	files, err := listShotFiles(dir)
	total, auto := 0, 0
	if err == nil {
		total = len(files)
		for _, f := range files {
			if isAutoShot(f.Mod) {
				auto++
			}
		}
	}
	shotClean.Lock()
	shotClean.Total, shotClean.Auto = total, auto
	shotClean.Folder, shotClean.Scanned = dir, time.Now()
	if err != nil {
		shotClean.Error = "读取截图文件夹失败：" + err.Error()
	}
	shotClean.Unlock()
}

// runShotClean 保留最近 Keep 张自动截图，删掉更早的（手动截图不动）。
func runShotClean(dir string, force bool) (deleted int, freed int64, err error) {
	cfg := loadShotCleanConfig()
	if !cfg.Enabled && !force {
		return 0, 0, nil
	}
	if dir == "" {
		return 0, 0, os.ErrNotExist
	}
	files, err := listShotFiles(dir)
	if err != nil {
		return 0, 0, err
	}
	auto := make([]shotFile, 0, len(files))
	for _, f := range files {
		if isAutoShot(f.Mod) {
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
	var blocked []shotFile // os.Remove 删不掉的，写成批处理等用户双击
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

// cleanShotNow 跑一次清理并写状态（页面点「立即清理」也走这里）。
func cleanShotNow(dir string, force bool) shotCleanView {
	shotClean.Lock()
	if shotClean.Running {
		shotClean.Unlock()
		return shotCleanSnapshot(dir)
	}
	shotClean.Running = true
	shotClean.Unlock()

	deleted, freed, err := runShotClean(dir, force)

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
	return shotCleanSnapshot(dir)
}

// startShotCleaner 后台每 20 秒检查一次，超过保留张数就删最旧的自动截图。
func startShotCleaner(dir string) {
	loadShotMarks()
	go func() {
		for {
			time.Sleep(shotCleanEvery)
			if dir == "" {
				continue
			}
			cleanShotNow(dir, false)
		}
	}()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
