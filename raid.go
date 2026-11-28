package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Projection struct {
	Image, Name              string
	Width, Height, Low, High float64
	A, B, C, D, E, F         float64
	Group                    string
	SvgGroup                 string
	Svg                      string
}

type Map struct {
	Projection
	Title  string
	Floors []Projection
}

// floorKey 是「同一张底图上不同楼层」的唯一标识：普通楼层就是图层文件路径，
// 同一张矢量图按分组切层的楼层（工厂）用 路径#分组名。
func floorKey(p Projection) string {
	if p.Group == "" {
		return p.Image
	}
	return p.Image + "#" + p.Group
}

// merge 把楼层条目里没写的投影字段补齐成整张图的值。
// maps.json 里 Floors 只写 Image/Name/Low/High（工厂再加 Group/SvgGroup），
// A..F、Width、Height 都继承整图 —— 不补齐就会出现 0,0 的箭头。
func (m Map) merge(f Projection) Projection {
	if f.Image == "" {
		f.Image = m.Image
	}
	if f.Svg == "" {
		f.Svg = m.Svg
	}
	if f.Width == 0 {
		f.Width = m.Width
	}
	if f.Height == 0 {
		f.Height = m.Height
	}
	if f.A == 0 && f.B == 0 && f.C == 0 && f.D == 0 && f.E == 0 && f.F == 0 {
		f.A, f.B, f.C, f.D, f.E, f.F = m.A, m.B, m.C, m.D, m.E, m.F
	}
	return f
}

func (m Map) floorByKey(key string) (Projection, bool) {
	for _, floor := range m.Floors {
		if floorKey(floor) == key {
			return m.merge(floor), true
		}
	}
	return Projection{}, false
}

func (m Map) floor(y float64) Projection {
	best := m.Projection
	distance := math.Inf(1)
	for _, floor := range m.Floors {
		if y >= floor.Low && y < floor.High {
			return m.merge(floor)
		}
		gap := math.Max(floor.Low-y, y-floor.High)
		if gap < distance {
			best, distance = floor, gap
		}
	}
	return m.merge(best)
}

var maps = func() map[string]Map {
	data, err := assets.ReadFile("maps.json")
	if err != nil {
		panic(err)
	}
	var result map[string]Map
	if err := json.Unmarshal(data, &result); err != nil {
		panic(err)
	}
	return result
}()

var logTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3}(?: [+-]\d{2}:\d{2})?`)
var legacyMap = regexp.MustCompile(`Location:\s*([\w-]+)`)
var sideLog = regexp.MustCompile(`(?i)\b(?:side|role|playerside)\s*[:=]\s*"?([a-z]+)`)

// normalizeSide 把日志里的阵营写法统一成 pmc / scav，认不出来返回空串。
func normalizeSide(raw string) string {
	switch strings.ToLower(raw) {
	case "pmc", "bear", "usec":
		return "pmc"
	case "scav", "savage":
		return "scav"
	}
	return ""
}
var transitLog = regexp.MustCompile(`\[Transit\][^|]*RaidId:([0-9a-fA-F]+)[^|]*Locations:([^|]*)`)
var presetLog = regexp.MustCompile(`scene preset path:maps/([a-z0-9_]+?)(?:\.bundle|\.bundle\.\w+)`)

type raid struct {
	ID    string
	Raid  string
	Since time.Time
	Side  string // pmc / scav；日志里读不到就是空串
}

// 1.3.0.x 的日志不再写 TRACE-NetworkGameCreate 里的 Location 行，改成这两行：
//
//	scene preset path:maps/factory_day_preset.bundle rcid:factory_day.scenespreset.asset
//	[Transit] Flag:Common, RaidId:6af9..., Count:0, Locations:factory4_day ->
//
// Transit 那行给的 ID 和 maps.json 完全一致，优先用它；没有就退回 scene preset 的短名。
var mapAliases = map[string]string{
	"customs":       "bigmap",
	"shopping_mall": "interchange",
	"factory_day":   "factory4_day",
	"factory_night": "factory4_night",
	"factory4":      "factory4_day",
	"ground_zero":   "sandbox",
	"sandbox_start": "sandbox",
	"reserve":       "rezervbase",
	"rezerv":        "rezervbase",
	"streets":       "tarkovstreets",
	"lab":           "laboratory",
	"labs":          "laboratory",
	"the_lab":       "laboratory",
	"the_labyrinth": "labyrinth",
	"wood":          "woods",
}

// canonicalMapID 把日志里的写法统一成 maps.json 的键；认不出来就返回空串。
func canonicalMapID(raw string) string {
	key := strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + 32
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			return r
		}
		return -1
	}, raw)
	if key == "" {
		return ""
	}
	if _, ok := maps[key]; ok {
		return key
	}
	return mapAliases[key]
}

func logStamp(line string) (time.Time, bool) {
	stamp := logTime.FindString(line)
	if stamp == "" {
		return time.Time{}, false
	}
	layout := "2006-01-02 15:04:05.000"
	if len(stamp) > 23 {
		layout += " -07:00"
	}
	t, err := time.ParseInLocation(layout, stamp, time.Local)
	return t, err == nil
}

var raidCache struct {
	sync.Mutex
	path  string
	mtime time.Time
	size  int64
	value raid
}

// newestApplicationLog 只看最近的几个 log_ 会话目录，省得每次遍历整个 Logs。
// logDirName 从会话目录名里读时间：log_2026.11.28_12-58-19_1.3.5.1.48982
var logDirName = regexp.MustCompile(`^log_(\d{4})\.(\d{2})\.(\d{2})_(\d{1,2})-(\d{2})-(\d{2})`)

// logDirTime 把会话目录名解析成时间；名字不合格式就返回 false。
func logDirTime(name string) (time.Time, bool) {
	m := logDirName.FindStringSubmatch(strings.ToLower(name))
	if m == nil {
		return time.Time{}, false
	}
	var n [6]int
	for i := range n {
		value, err := strconv.Atoi(m[i+1])
		if err != nil {
			return time.Time{}, false
		}
		n[i] = value
	}
	return time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.Local), true
}

func newestApplicationLog(root string) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(strings.ToLower(entry.Name()), "log_") {
			dirs = append(dirs, entry.Name())
		}
	}
	// 不能按名字字符串排序：目录名里的小时没补零，log_..._6-41-24 会排在
	// log_..._12-58-19 之后（'6' > '1'），于是永远读上一个小时的旧目录，
	// 新目录里明明有 scene preset / [Transit]，却读到空 raid。
	// 按名字里的时间解析后排序，解析不出来再退回字符串序。
	sort.SliceStable(dirs, func(i, j int) bool {
		ti, oki := logDirTime(dirs[i])
		tj, okj := logDirTime(dirs[j])
		if oki && okj {
			if !ti.Equal(tj) {
				return ti.Before(tj)
			}
			return dirs[i] < dirs[j]
		}
		if oki != okj {
			return okj // 解析得出时间的算更新
		}
		return dirs[i] < dirs[j]
	})
	if len(dirs) > 6 {
		dirs = dirs[len(dirs)-6:]
	}
	var path string
	for _, dir := range dirs {
		files, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			continue
		}
		var inDir string
		var modified time.Time
		for _, file := range files {
			name := strings.ToLower(file.Name())
			if !strings.HasSuffix(name, "application.log") && !strings.HasSuffix(name, "application_000.log") {
				continue
			}
			info, err := file.Info()
			if err != nil {
				continue
			}
			if inDir == "" || info.ModTime().After(modified) {
				inDir, modified = filepath.Join(root, dir, file.Name()), info.ModTime()
			}
		}
		// 会话目录名带时间，按名字排的最后一个才是这一局，别只比 mtime（同一秒内会打平）。
		if inDir != "" {
			path = inDir
		}
	}
	if path == "" {
		return "", errors.New("EFT application log not found")
	}
	return path, nil
}

func scanRaid(path string) (raid, error) {
	file, err := os.Open(path)
	if err != nil {
		return raid{}, err
	}
	defer file.Close()
	var result raid
	var side string
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scan.Scan() {
		line := scan.Text()
		switch {
		case strings.Contains(line, "[Transit]") && strings.Contains(line, "Locations:"):
			match := transitLog.FindStringSubmatch(line)
			stamp, ok := logStamp(line)
			if match == nil || !ok {
				continue
			}
			// Locations 是 "起点 -> 中途 -> 当前" 的链条，最后一个认得出的就是现在这张图。
			current := ""
			for _, part := range strings.Split(match[2], "->") {
				if id := canonicalMapID(part); id != "" {
					current = id
				}
			}
			if current != "" {
				result = raid{ID: current, Raid: strings.ToLower(match[1]), Since: stamp, Side: side}
			}
		case strings.Contains(line, "scene preset path:maps/"):
			match := presetLog.FindStringSubmatch(line)
			stamp, ok := logStamp(line)
			id := ""
			if match != nil {
				id = canonicalMapID(match[1])
			}
			if !ok || id == "" || (result.ID != "" && !stamp.After(result.Since)) {
				continue
			}
			result = raid{ID: id, Raid: result.Raid, Since: stamp, Side: side}
		case strings.Contains(line, "TRACE-NetworkGameCreate profileStatus"):
			match := legacyMap.FindStringSubmatch(line)
			stamp, ok := logStamp(line)
			if match == nil || !ok {
				continue
			}
			side = ""
			if m := sideLog.FindStringSubmatch(line); m != nil {
				side = normalizeSide(m[1])
			}
			result = raid{ID: strings.ToLower(match[1]), Since: stamp, Side: side}
		case strings.Contains(line, "NetworkGameCreate") || strings.Contains(line, "TRACE-Matching"):
			// 阵营通常只在这类行里出现一次；读到就记下，后面的 scene preset / profileStatus 行沿用。
			if m := sideLog.FindStringSubmatch(line); m != nil {
				if s := normalizeSide(m[1]); s != "" {
					side = s
					result.Side = s
				}
			}
		case strings.Contains(line, "Got notification | UserMatchOver"),
			strings.Contains(line, "application|Network game matching aborted"),
			strings.Contains(line, "application|Network game matching cancelled"):
			result = raid{}
			side = ""
		}
	}
	return result, scan.Err()
}

func detectRaid(root string) (raid, error) {
	path, err := newestApplicationLog(root)
	if err != nil {
		return raid{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return raid{}, err
	}
	raidCache.Lock()
	if raidCache.path == path && raidCache.size == info.Size() && raidCache.mtime.Equal(info.ModTime()) {
		value := raidCache.value
		raidCache.Unlock()
		return value, nil
	}
	raidCache.Unlock()
	value, err := scanRaid(path)
	if err != nil {
		return raid{}, err
	}
	raidCache.Lock()
	raidCache.path, raidCache.size, raidCache.mtime, raidCache.value = path, info.Size(), info.ModTime(), value
	raidCache.Unlock()
	return value, nil
}

func logsFolder(dir string) (string, error) {
	config := filepath.Join(dir, "logs-folder.txt")
	if data, err := os.ReadFile(config); err == nil {
		path := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
		if path == "" {
			return "", errors.New("logs-folder.txt is empty")
		}
		return path, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	candidates := []string{
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Battlestate Games", "EFT", "Logs"),
		filepath.Join(os.Getenv("ProgramFiles"), "Battlestate Games", "EFT", "Logs"),
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Steam", "steamapps", "common", "Escape from Tarkov", "Logs"),
	}
	if runtime.GOOS == "windows" {
		for _, key := range []string{
			`HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\EscapeFromTarkov`,
			`HKLM\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\EscapeFromTarkov`,
		} {
			out, err := hideWindow(exec.Command("reg.exe", "query", key, "/v", "InstallLocation")).Output()
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(out), "\n") {
				if _, path, ok := strings.Cut(line, "REG_SZ"); ok {
					install := strings.Trim(strings.TrimSpace(path), `"`)
					candidates = append([]string{filepath.Join(install, "Logs"), filepath.Join(install, "build", "Logs")}, candidates...)
				}
			}
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, nil
		}
	}
	return "", errors.New("EFT Logs folder not found")
}
