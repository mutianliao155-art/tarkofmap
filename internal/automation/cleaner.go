package automation

// 截图清理：自动截图每隔几秒按一次，一局就能堆几百张。而截图文件夹是游戏自己在用的
// 正式目录，玩家手动按截图键拍的也躺在里面，所以清理只针对「本程序按出来的」那些。
//
// **判据只有一条**：精确文件名（shotmarks.json 的 "files"，见 MarkAutoShotFile）——
// 按完键、确认新落盘的那张图之后把名字登记进去。只有这里登记过的文件才可能被清理。
//
// 历史时间点（"marks"/MarkAutoShot）**只作历史记录与向后兼容**，绝不参与删除判定：
// 它只能说明「这个时刻按过一次键」。旧实现按 [t-1s, t+5s] 连通分量做「文件 ↔ 标记」
// 碰撞检测，只要分量内文件数不超过按键数就整段认领 —— 清单 01 的误删就是这么来的：
// 某次自动按键没出图（观察窗口内 0 张新增、不写 files），玩家 4 秒后手动存了一张，
// 分量里 total(1) <= marks(1) 成立，手动截图被当成自动截图永久删掉。现在这条路已封死。
//
// 清理也不是永久删除：超额的已登记自动截图移进截图目录下的隐藏暂存区
// （shotTrashDirName），随时可以用 RestoreStagedShots 搬回来。归属不明就保留：
// 少清几张只是占点硬盘，误删一张就是永久丢数据。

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
	shotMarkBefore = 1 * time.Second // 文件可能比按键时间稍早一点（只服务 isAutoShot 单点查询）
	shotMarkAfter  = 5 * time.Second // 按键到游戏写盘之间的延迟（同上）
	shotMarkCap    = 4000
	shotCleanEvery = 20 * time.Second
	shotMinAge     = 60 * time.Second // 太新的不收，可能正在被读

	// shotTrashDirName 是截图目录内的固定隐藏暂存区名。清理先将超额的已登记自动截图
	// 挪进这里作为可恢复缓冲，超过暂存区保留时长或数量上限后再彻底删除以释放空间。
	// ListShotFiles 只收 .png 文件、跳过子目录，所以暂存区不会混进截图计数或定位扫描。
	shotTrashDirName = ".tarkovmap-trash"
)

// 暂存区自动淘汰阈值（变量便于单测覆盖）：
// 超过 shotTrashMaxAge 或超出最近 shotTrashMaxFiles 张的已暂存自动截图会被彻底删除，
// 防止 .tarkovmap-trash 无限膨胀占满硬盘。
var (
	shotTrashMaxAge   = 24 * time.Hour
	shotTrashMaxFiles = 200
)

var shotMarks struct {
	sync.Mutex
	times    []int64  // 按键时间点（秒），升序。**只作历史记录与兼容，不参与删除判定**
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
		Files []string `json:"files,omitempty"` // 老版本没有这个键：读不到就是空集合（= 一张都不清理）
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
//
// 注意：这些时间点**只作历史记录与向后兼容**（shotmarks.json 的 "marks"），
// 绝不参与删除判定 —— 时间点只能说明「那一刻按过键」，说不出目录里哪一张是程序拍的。
// 决定清理目标的唯一依据是 MarkAutoShotFile 写下的精确文件名。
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

// unmarkAutoShotFiles 从精确登记集合里移除已经移出主目录的文件名，
// 避免暂存区里的旧记录长期占满 shotMarkCap(4000) 挤掉主目录里还在的自动截图。
func unmarkAutoShotFiles(names []string) {
	if len(names) == 0 {
		return
	}
	drop := make(map[string]bool, len(names))
	for _, n := range names {
		if n != "" {
			drop[n] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	loadShotMarks()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	kept := shotMarks.files[:0]
	removed := false
	for _, f := range shotMarks.files {
		if drop[f] {
			removed = true
			continue
		}
		kept = append(kept, f)
	}
	if !removed {
		return
	}
	shotMarks.files = kept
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
// 注意：它只回答「这一刻按过键」，**绝不能**用它决定清理目标。相邻按键的窗口首尾相连
// （3 秒/5 秒间隔时整段时间里任何 PNG 都落窗），单点落窗判定会把玩家手动截图算成自动的 ——
// 清单 01 的误删就是这个判据的升级版。保留它只为历史用例与人工排查用；
// 真正的归属只看 shotAutoNames，而 shotAutoNames 只认精确登记的文件名。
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

// shotAutoNames 返回 files 里「确认属于本程序按出来」的那些名字。
//
// **只认精确登记（shotMarks.files）**：按完键、观察到恰好 1 张新落盘的 PNG 之后才登记，
// 那才是唯一可信的归属。shotMarks.times（历史按键时间点）在这里完全不参与判定 ——
// 时间窗只能说明「那一刻按过键」，无法说明目录里哪一张是程序拍的。
//
// 旧实现在这里还有第二路判据：按 [t-1s, t+5s] 连通分量做「文件 ↔ 标记」碰撞检测，
// 分量内文件数不超过按键数就把未登记的文件整段认领。清单 01 的误删正是它：
// 一次自动按键没出图（不写 files），玩家 4 秒后手动存了一张，分量里
// total(1) <= marks(1) 成立，手动截图于是被永久删掉。这条路已经彻底拆掉，
// 不要再以任何形式加回来（见 TestRunShotCleanKeepsManualWhenAutoKeyProducesNoShot、
// TestRunShotCleanNeverDeletesOnTimestampsOnly）。
//
// 返回的集合只包含 files 里真实存在的名字。
func shotAutoNames(files []mapstate.ShotFile) map[string]bool {
	auto := make(map[string]bool, len(files))
	if len(files) == 0 {
		return auto
	}
	loadShotMarks()
	shotMarks.Lock()
	registered := make(map[string]bool, len(shotMarks.files))
	for _, name := range shotMarks.files {
		registered[name] = true
	}
	shotMarks.Unlock()

	for _, f := range files {
		if registered[f.Name] {
			auto[f.Name] = true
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
//
// 目录枚举与逐张 stat 全交给 mapstate 的共享索引（清单 30）：定位扫描、跟随循环、
// 清理统计三处共用同一份缓存，3000+ 张的目录不再被反复 ReadDir + Info。
// 这里只对索引给的副本做排序 —— 副本可以随便改，索引内部的切片不会被碰到。
func ListShotFiles(dir string) ([]mapstate.ShotFile, error) {
	files, err := mapstate.DefaultShotIndex.ListShotFiles(dir)
	if err != nil {
		return nil, err
	}
	sortShots(files)
	return files, nil
}

// ListShotFilesFresh 与 ListShotFiles 一样，但本次一定重新枚举目录。
//
// 给「不能让缓存挡住刚落盘的新截图」的采样点用（自动截图跟随循环）。
func ListShotFilesFresh(dir string) ([]mapstate.ShotFile, error) {
	files, err := mapstate.DefaultShotIndex.ListShotFilesFresh(dir)
	if err != nil {
		return nil, err
	}
	sortShots(files)
	return files, nil
}

// InvalidateShotIndex 让共享索引下次重新枚举目录（截图目录内有文件进出后调用）。
func InvalidateShotIndex(dir string) { mapstate.InvalidateShotIndex(dir) }

// ShotTrashDir 返回截图目录里的可恢复暂存区路径（dir\.tarkovmap-trash）。
//
// 放在截图目录内部而不是程序目录：os.Rename 同卷才原子、才便宜，而且
// ListShotFiles 只收 .png 文件、跳过子目录，暂存区不会混进截图计数或定位扫描。
func ShotTrashDir(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, shotTrashDirName)
}

// stagedShotName 给暂存区里的同名文件挑一个不冲突的名字：a.png → a (1).png → a (2).png …
//
// 暂存区里绝不覆盖已有文件：那里面每一张都可能是删错了的、等着被恢复的图。
func stagedShotName(trash, name string) string {
	if _, err := os.Stat(filepath.Join(trash, name)); err != nil {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		cand := base + " (" + itoa(i) + ")" + ext
		if _, err := os.Stat(filepath.Join(trash, cand)); err != nil {
			return cand
		}
	}
	// 极端情况：同名 1 万个，加时间戳兜底（宁可名字难看，也不能覆盖）。
	return base + "-" + itoa(int(time.Now().UnixNano())) + ext
}

// stageShotFile 把截图目录里的 name 原子移动进暂存区，返回落定后的暂存文件名。
//
// 这是清理的替代动作：不再 os.Remove，用户随时能 RestoreStagedShots 搬回来。
// 移动失败（火绒一类 HIPS 拦了截图目录写操作）时由调用方转走 blocked → writePurgeBat。
func stageShotFile(dir, name string) (string, error) {
	if dir == "" || name == "" {
		return "", os.ErrInvalid
	}
	src := filepath.Join(dir, name)
	trash := ShotTrashDir(dir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return "", err
	}
	dst := stagedShotName(trash, name)
	if err := os.Rename(src, filepath.Join(trash, dst)); err != nil {
		return "", err
	}
	return dst, nil
}

// ListStagedShots 列出暂存区里的 PNG（按「旧 → 新」排好）。目录不存在时返回空切片和 nil ——
// 「从没清理过」是最常见的情况，不该让调用方把它当成错误。
func ListStagedShots(dir string) ([]mapstate.ShotFile, error) {
	trash := ShotTrashDir(dir)
	if trash == "" {
		return []mapstate.ShotFile{}, nil
	}
	files, err := ListShotFiles(trash)
	if err != nil {
		if os.IsNotExist(err) {
			return []mapstate.ShotFile{}, nil
		}
		return nil, err
	}
	return files, nil
}

// RestoreStagedShots 把暂存区里的指定文件搬回截图目录，返回成功恢复的张数。
//
// names 为空表示恢复暂存区里的全部 PNG。目标目录里已存在同名文件时**跳过不覆盖**：
// 同名很可能意味着游戏已经又写了一张新图，盖上去等于用旧图换掉新图。
// 不在暂存区里的名字、非 PNG 的名字一律跳过（不报错，只不计入成功数）。
func RestoreStagedShots(dir string, names []string) (int, error) {
	if dir == "" {
		return 0, os.ErrNotExist
	}
	staged, err := ListStagedShots(dir)
	if err != nil {
		return 0, err
	}
	if len(staged) == 0 {
		return 0, nil
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			want[n] = true
		}
	}
	trash := ShotTrashDir(dir)
	restored := 0
	for _, f := range staged {
		if len(want) > 0 && !want[f.Name] {
			continue
		}
		dst := filepath.Join(dir, f.Name)
		if _, err := os.Stat(dst); err == nil {
			continue // 目标目录已有同名文件：不覆盖
		}
		if err := os.Rename(filepath.Join(trash, f.Name), dst); err != nil {
			continue // 单张失败不拖累其余，最后只回传成功张数
		}
		restored++
	}
	if restored > 0 {
		// 两个目录都变了：截图目录多了文件、暂存区少了文件，共享索引两边都要作废。
		InvalidateShotIndex(dir)
		InvalidateShotIndex(trash)
	}
	return restored, nil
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

	// 暂存区：超额的已登记自动截图先挪进这里作为可恢复缓冲，超期或超量后再彻底删除。
	StagedCount int
	StagedBytes int64
	StagedDir   string
	LastStaged  int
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

	// 暂存区（.tarkovmap-trash）：超额的自动截图先挪进去缓冲，超期或超量后彻底删除。
	// 以下字段均为可选，老前端读不到就当没有；stagedDir 在暂存区为空时省略。
	StagedCount int    `json:"stagedCount,omitempty"`
	StagedBytes int64  `json:"stagedBytes,omitempty"`
	StagedDir   string `json:"stagedDir,omitempty"`
	LastStaged  int    `json:"lastStaged,omitempty"`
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

		StagedCount: shotClean.StagedCount,
		StagedBytes: shotClean.StagedBytes,
		StagedDir:   shotClean.StagedDir,
		LastStaged:  shotClean.LastStaged,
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

// refreshShotCounts 数一下目录里总共有多少 PNG、其中多少是自动拍的、暂存区里有多少张
// （5 秒缓存）。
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
	// 暂存区只是「挪走的自动截图」，不进 total/auto —— 那两个数是「截图目录里还有多少张」，
	// 混进暂存区会让页面显示的总数比文件夹里实际看到的还多。
	stagedFiles, stagedErr := ListStagedShots(dir)
	staged, stagedDir := len(stagedFiles), ""
	var stagedBytes int64
	if staged > 0 {
		stagedDir = ShotTrashDir(dir)
		for _, f := range stagedFiles {
			stagedBytes += f.Size
		}
	}
	shotClean.Lock()
	shotClean.Total, shotClean.Auto = total, auto
	shotClean.StagedCount, shotClean.StagedBytes, shotClean.StagedDir = staged, stagedBytes, stagedDir
	shotClean.Folder, shotClean.Scanned = dir, time.Now()
	if err != nil {
		shotClean.Error = "读取截图文件夹失败：" + err.Error()
	} else if stagedErr != nil {
		shotClean.Error = "读取暂存区失败：" + stagedErr.Error()
	}
	shotClean.Unlock()
}

// purgeTrashFiles 清理暂存区（.tarkovmap-trash）里的自动截图。
//
// purgeAll 为 false 时只删除超过 shotTrashMaxAge（默认 24 小时）或超出最近
// shotTrashMaxFiles（默认 200 张）的旧图；purgeAll 为 true 时清空整个暂存区。
// 暂存区里只存放已确认归属本程序并被收走的自动截图，手动截图绝不进这里。
func purgeTrashFiles(dir string, purgeAll bool) (deleted int, freed int64, blockedPaths []string, blockedBytes int64, err error) {
	trash := ShotTrashDir(dir)
	if trash == "" {
		return 0, 0, nil, 0, nil
	}
	staged, err := ListStagedShots(dir)
	if err != nil {
		return 0, 0, nil, 0, err
	}
	if len(staged) == 0 {
		return 0, 0, nil, 0, nil
	}
	now := time.Now()
	excess := 0
	if !purgeAll && shotTrashMaxFiles >= 0 && len(staged) > shotTrashMaxFiles {
		excess = len(staged) - shotTrashMaxFiles
	}
	var deletedNames []string
	for i, f := range staged {
		shouldPurge := purgeAll ||
			i < excess ||
			(shotTrashMaxAge > 0 && now.Sub(f.Mod) > shotTrashMaxAge)
		if !shouldPurge {
			continue
		}
		p := filepath.Join(trash, f.Name)
		if rmErr := os.Remove(p); rmErr == nil {
			deleted++
			freed += f.Size
			deletedNames = append(deletedNames, f.Name)
		} else if !os.IsNotExist(rmErr) {
			blockedPaths = append(blockedPaths, p)
			blockedBytes += f.Size
		}
	}
	if deleted > 0 {
		// 同步清理旧版本遗留在 shotMarks.files 中的暂存区记录。
		unmarkAutoShotFiles(deletedNames)
		InvalidateShotIndex(trash)
	}
	return deleted, freed, blockedPaths, blockedBytes, nil
}

// RunShotClean 保留最近 Keep 张已登记的自动截图，把更早的移进暂存区（手动截图不动），
// 同时淘汰暂存区里超期（默认 >24h）或超量（默认 >200 张）的旧自动截图以真正释放磁盘空间。
//
// deleted/freed 反映本轮从暂存区真正删除的张数与释放的字节；刚挪进暂存区且未超期/超量的图
// 仍保留可恢复缓冲（deleted=0）。遇到 HIPS 拦截写操作时退回 blocked → writePurgeBat 兜底。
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
	// 归属判定只走 shotAutoNames，且它只认精确登记的文件名。别退回「逐文件 isAutoShot」
	// 或任何形式的时间戳窗口认领 —— 那正是误删手动截图的判据（清单 01）。
	owned := shotAutoNames(files)
	auto := make([]mapstate.ShotFile, 0, len(owned))
	for _, f := range files {
		if owned[f.Name] {
			auto = append(auto, f)
		}
	}
	shotClean.Lock()
	shotClean.LastStaged = 0
	shotClean.Unlock()

	var blockedPaths []string
	var blockedBytes int64
	staged := 0
	var stagedOrigNames []string

	if len(auto) > cfg.Keep {
		cut := time.Now().Add(-shotMinAge)
		for _, f := range auto[:len(auto)-cfg.Keep] {
			if f.Mod.After(cut) {
				continue
			}
			if _, err := stageShotFile(dir, f.Name); err == nil {
				staged++ // 进暂存区了：可恢复，不算删除
				stagedOrigNames = append(stagedOrigNames, f.Name)
				continue
			}
			// 挪不动基本只有一种原因：HIPS 拦了本程序的进程树（见 cleaner_purge.go 顶部注释）。
			// 这里不逐张尝试别的 API——实测那几条路全被拦，只是白花时间。
			blockedPaths = append(blockedPaths, filepath.Join(dir, f.Name))
			blockedBytes += f.Size
		}
		shotClean.Lock()
		shotClean.LastStaged = staged
		shotClean.Unlock()
		if staged > 0 {
			// 已移出主目录的名字从 shotMarks.files 剔除，腾出 4000 条登记额度，
			// 且用户日后手动恢复它们时不会被下一轮自动清理再次收走。
			unmarkAutoShotFiles(stagedOrigNames)
			// 目录里的文件刚被挪走：共享索引必须立刻作废，否则定位 / 跟随 / 计数在
			// 下一次轻量检测之前还会把这些已经不存在的文件当成截图（选图会选中空路径）。
			InvalidateShotIndex(dir)
			InvalidateShotIndex(ShotTrashDir(dir))
		}
	}

	// 即使主目录已在 Keep 以内，也要检查暂存区是否有超期或超量的旧自动截图需要彻底删除。
	trashDel, trashFreed, trashBlocked, trashBlockedBytes, trashErr := purgeTrashFiles(dir, false)
	deleted += trashDel
	freed += trashFreed
	blockedPaths = append(blockedPaths, trashBlocked...)
	blockedBytes += trashBlockedBytes

	if len(blockedPaths) > 0 {
		if bat, n := writePurgeBat(blockedPaths); n > 0 {
			// 批处理还没被执行，这几个数只是「待清理」，不能当成已释放。
			shotClean.Lock()
			shotClean.PendingBat = bat
			shotClean.PendingCount = n
			shotClean.PendingBytes = blockedBytes
			shotClean.Unlock()
		}
	} else if trashErr == nil {
		// 上一轮攒的 bat 已经被用户点过（或本来就没拦住），清掉待清理状态，
		// 否则页面会一直挂着一条早就不成立的「请双击」提示。
		clearPendingPurge()
	}
	return deleted, freed, trashErr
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
	staged := shotClean.LastStaged
	if err != nil {
		shotClean.Error = err.Error()
	} else {
		shotClean.Error = ""
	}
	shotClean.Deleted += deleted
	shotClean.Freed += freed
	nowStr := time.Now().Format("15:04:05")
	switch {
	case staged > 0 && deleted > 0:
		shotClean.Last = nowStr + " 收走 " + itoa(staged) + " 张，彻底删 " + itoa(deleted) + " 张"
	case staged > 0:
		shotClean.Last = nowStr + " 收走 " + itoa(staged) + " 张到暂存区"
	case deleted > 0:
		shotClean.Last = nowStr + " 彻底删了 " + itoa(deleted) + " 张"
	}
	shotClean.Scanned = time.Time{} // 强制重数
	shotClean.Unlock()
	return ShotCleanSnapshot(dir)
}

// PurgeStagedShotsNow 立刻清空暂存区（.tarkovmap-trash）里的所有自动截图并释放磁盘空间。
func PurgeStagedShotsNow(dir string) ShotCleanView {
	if dir == "" {
		return ShotCleanSnapshot(dir)
	}
	shotClean.Lock()
	if shotClean.Running {
		shotClean.Unlock()
		return ShotCleanSnapshot(dir)
	}
	shotClean.Running = true
	shotClean.LastStaged = 0
	shotClean.Unlock()

	deleted, freed, blockedPaths, blockedBytes, purgeErr := purgeTrashFiles(dir, true)

	if len(blockedPaths) > 0 {
		if bat, n := writePurgeBat(blockedPaths); n > 0 {
			shotClean.Lock()
			shotClean.PendingBat = bat
			shotClean.PendingCount = n
			shotClean.PendingBytes = blockedBytes
			shotClean.Unlock()
		}
	} else if purgeErr == nil {
		clearPendingPurge()
	}

	shotClean.Lock()
	shotClean.Running = false
	if purgeErr != nil {
		shotClean.Error = purgeErr.Error()
	} else {
		shotClean.Error = ""
	}
	shotClean.Deleted += deleted
	shotClean.Freed += freed
	if deleted > 0 {
		shotClean.Last = time.Now().Format("15:04:05") + " 清空暂存区 " + itoa(deleted) + " 张"
	}
	shotClean.Scanned = time.Time{} // 强制重数
	shotClean.Unlock()
	return ShotCleanSnapshot(dir)
}

// StartShotCleaner 后台每 20 秒检查一次，超过保留张数就把最旧的自动截图收进暂存区。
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
