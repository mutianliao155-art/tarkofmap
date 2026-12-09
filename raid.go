package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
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
var sessionLog = regexp.MustCompile(`Session mode:\s*(\w+)`)

// 战局阶段。日志里能明确读到的只有这三段：
//
//	menu    回到菜单（登录后、本局结束回菜单）
//	loading 已经在进这张图（scene preset / [Transit] / LocationLoaded）
//	raid    已开局（GameStarted / GameRunned），到下一次 PrepareSelectedProfileLocally 为止
//
// 空串表示「日志里还没读到能判断的行」，此时按老办法处理（有 ID 就当作在战局里）。
const (
	phaseMenu    = "menu"
	phaseLoading = "loading"
	phaseRaid    = "raid"
)

type raid struct {
	ID      string
	Raid    string
	Since   time.Time
	Side    string // pmc / scav；日志里读不到就是空串
	Phase   string // menu / loading / raid；读不到就是空串
	Session string // Pve / Pvp；来自 "Session mode:"
	Started time.Time
	Ended   time.Time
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
	"city":          "tarkovstreets",
	"rezerv_base":   "rezervbase",
	"lab":           "laboratory",
	"labs":          "laboratory",
	"the_lab":       "laboratory",
	"the_labyrinth": "labyrinth",
	"wood":          "woods",
}

// presetMapID 把 scene preset 的文件名（customs_preset、rezerv_base_preset …）
// 剥掉 _preset / _base 这类后缀再查表。以前只查一层，于是只有 factory_day、
// sandbox_start、shopping_mall 少数几个能认出来，其余全靠后面的 [Transit] 兜。
func presetMapID(raw string) string {
	if id := canonicalMapID(raw); id != "" {
		return id
	}
	for _, suffix := range []string{"_preset", "_base"} {
		if trimmed := strings.TrimSuffix(raw, suffix); trimmed != raw && trimmed != "" {
			if id := canonicalMapID(trimmed); id != "" {
				return id
			}
		}
	}
	return ""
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

// unixMilli 给前端返回毫秒时间戳；零值返回 0，别让 JS 拿到 -62135596800000。
func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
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

// applyLogLine 是整条解析链路的唯一实现：整份重扫和增量追加都走它，
// 免得「重启后全扫」和「开着程序边玩边读」两种模式各写一份规则、慢慢跑偏。
func applyLogLine(cur raid, line string) raid {
	stamp, hasStamp := logStamp(line)
	switch {
	case strings.Contains(line, "[Transit]") && strings.Contains(line, "Locations:"):
		match := transitLog.FindStringSubmatch(line)
		if match == nil || !hasStamp {
			return cur
		}
		// Locations 是 "起点 -> 中途 -> 当前" 的链条，最后一个认得出的就是现在这张图。
		current := ""
		for _, part := range strings.Split(match[2], "->") {
			if id := canonicalMapID(part); id != "" {
				current = id
			}
		}
		if current == "" {
			return cur
		}
		cur.ID, cur.Raid, cur.Since = current, strings.ToLower(match[1]), stamp
		cur.Phase = phaseLoading
		return cur
	case strings.Contains(line, "scene preset path:maps/"):
		match := presetLog.FindStringSubmatch(line)
		id := ""
		if match != nil {
			id = presetMapID(match[1])
		}
		if !hasStamp || id == "" || (cur.ID != "" && !stamp.After(cur.Since)) {
			return cur
		}
		cur.ID, cur.Since, cur.Phase = id, stamp, phaseLoading
		return cur
	case strings.Contains(line, "TRACE-NetworkGameCreate profileStatus"):
		match := legacyMap.FindStringSubmatch(line)
		if match == nil || !hasStamp {
			return cur
		}
		side := ""
		if m := sideLog.FindStringSubmatch(line); m != nil {
			side = normalizeSide(m[1])
		}
		return raid{ID: strings.ToLower(match[1]), Since: stamp, Side: side,
			Session: cur.Session, Phase: phaseLoading}
	case strings.Contains(line, "NetworkGameCreate") || strings.Contains(line, "TRACE-Matching"):
		// 阵营通常只在这类行里出现一次；读到就记下，后面的 scene preset / profileStatus 行沿用。
		if m := sideLog.FindStringSubmatch(line); m != nil {
			if s := normalizeSide(m[1]); s != "" {
				cur.Side = s
			}
		}
		return cur
	case strings.Contains(line, "Got notification | UserMatchOver"),
		strings.Contains(line, "application|Network game matching aborted"),
		strings.Contains(line, "application|Network game matching cancelled"):
		// 排到一半取消/结束：图和阵营都要清掉，但会话模式（Pve/Pvp）留着。
		return raid{Session: cur.Session}
	case strings.Contains(line, "Session mode:"):
		if m := sessionLog.FindStringSubmatch(line); m != nil {
			cur.Session = m[1]
		}
		return cur
	case strings.Contains(line, "LocationLoaded"):
		if cur.ID != "" && cur.Phase != phaseRaid {
			cur.Phase = phaseLoading
		}
		return cur
	case strings.Contains(line, "GameStarted") || strings.Contains(line, "GameRunned"):
		if cur.ID == "" {
			return cur
		}
		cur.Phase = phaseRaid
		if cur.Started.IsZero() && hasStamp {
			cur.Started = stamp
		}
		return cur
	case strings.Contains(line, "PrepareSelectedProfileLocally"):
		// 回菜单。登录时也会打这行，所以只在「确实开过局」之后才算本局结束。
		if cur.Phase == phaseRaid {
			cur.Phase = phaseMenu
			if hasStamp {
				cur.Ended = stamp
			}
		}
		return cur
	}
	return cur
}

func scanRaid(path string) (raid, error) {
	file, err := os.Open(path)
	if err != nil {
		return raid{}, err
	}
	defer file.Close()
	var result raid
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scan.Scan() {
		result = applyLogLine(result, scan.Text())
	}
	return result, scan.Err()
}

// parseChunk 只解析已经写完的整行，返回新状态和还没写完的尾巴。
// 日志是边写边读的，最后一行经常半截；把它当整行解析会漏掉一半信息
// （比如只读到 "Session mo"），留到下次拼起来才准。
func parseChunk(state raid, data []byte) (raid, string) {
	text := string(data)
	cut := strings.LastIndexByte(text, '\n')
	if cut < 0 {
		return state, text
	}
	for _, line := range strings.Split(text[:cut], "\n") {
		state = applyLogLine(state, strings.TrimSuffix(line, "\r"))
	}
	return state, text[cut+1:]
}

// raidTail 记住「读到哪了」，每次只解析新追加的完整行。
// 换会话目录、日志被重建或截短时退回整份重扫，保证状态不会缺前半段。
var raidTail struct {
	sync.Mutex
	path   string
	offset int64
	rest   string // 上次没读完的半行
	state  raid
}

func tailRaid(path string) (raid, error) {
	raidTail.Lock()
	defer raidTail.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return raid{}, err
	}
	if raidTail.path != path || info.Size() < raidTail.offset {
		data, err := os.ReadFile(path)
		if err != nil {
			return raid{}, err
		}
		state, rest := parseChunk(raid{}, data)
		raidTail.path, raidTail.offset, raidTail.rest, raidTail.state = path, int64(len(data)), rest, state
		return state, nil
	}
	if info.Size() == raidTail.offset {
		return raidTail.state, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return raid{}, err
	}
	defer file.Close()
	if _, err := file.Seek(raidTail.offset, io.SeekStart); err != nil {
		return raid{}, err
	}
	buf := make([]byte, info.Size()-raidTail.offset)
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return raid{}, err
	}
	state, rest := parseChunk(raidTail.state, []byte(raidTail.rest+string(buf[:n])))
	raidTail.rest = rest
	raidTail.offset = info.Size()
	raidTail.state = state
	return state, nil
}

func detectRaid(root string) (raid, error) {
	path, err := newestApplicationLog(root)
	if err != nil {
		return raid{}, err
	}
	return tailRaid(path)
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
