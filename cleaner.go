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
	}
}

// markAutoShot 记下「这一次按键」的时间点。
func markAutoShot(t time.Time) {
	loadShotMarks()
	shotMarks.Lock()
	defer shotMarks.Unlock()
	shotMarks.times = append(shotMarks.times, t.Unix())
	if len(shotMarks.times) > shotMarkCap {
		shotMarks.times = shotMarks.times[len(shotMarks.times)-shotMarkCap:]
	}
	if time.Since(shotMarks.lastSave) > 10*time.Second {
		saveShotMarksLocked()
	}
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
	sort.Slice(files, func(i, j int) bool { return files[i].Mod.Before(files[j].Mod) })
	return files, nil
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
		return 0, 0, nil
	}
	cut := time.Now().Add(-shotMinAge)
	for _, f := range auto[:len(auto)-cfg.Keep] {
		if f.Mod.After(cut) {
			continue
		}
		if os.Remove(filepath.Join(dir, f.Name)) == nil {
			deleted++
			freed += f.Size
		}
	}
	return deleted, freed, nil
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
