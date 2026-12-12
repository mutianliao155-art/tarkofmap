package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// extracts.json 只在这里嵌一次：它走 /extracts.json 的白名单路由（loadLayerFile），
// 根路径的 FileServer 永远轮不到它。以前两处都写，二进制里白躺 23 KB。
//
// 页面（HTML / CSS / JS / manifest）单独一份 embed，根是 web/；URL 仍然是 /app.js 这种，
// 靠 handler() 里的 fs.Sub(webAssets, "web") + multiFS 把它们摊回根路径。
//
//go:embed web/*
var webAssets embed.FS

// 数据与底图：maps/ 下的 svg/png 加根目录几个 JSON 和图标，根路径 FileServer 也要服务它们。
//
//go:embed maps/*.svg maps/*.png maps.json keys.json tasks.json taskgear.json story.json TarkovLocalMap.ico
var assets embed.FS

// multiFS 把多个只读 fs 按顺序串成一份：Open 依次尝试，第一个成功的就是结果。
//
// 为什么需要它：根路径要同时命中 web/ 里的页面和 maps/、*.json 里的数据，而
// http.FileServer 只吃一个 fs.FS。没有它就得把 13 个页面文件继续摊在根目录的 embed 清单里。
type multiFS []fs.FS

func (m multiFS) Open(name string) (fs.File, error) {
	var lastErr error
	for _, sub := range m {
		if sub == nil {
			continue
		}
		file, err := sub.Open(name)
		if err == nil {
			return file, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return nil, fs.ErrNotExist
	}
	return nil, lastErr
}

// readWebAsset 读 web/ 下的单个页面文件：给不走根路径 FileServer 的那几条路由用
// （/phone/ 的 manifest、/phone/ 的页面、/mini 的小地图页）。
func readWebAsset(name string) ([]byte, error) {
	return webAssets.ReadFile("web/" + name)
}

// task-steps.json / yx-taskpoints.json 不再嵌二进制：运行期没有任何代码读它们，
// 只有 tools/gen_point_merge.py 在生成 task-points.json 时读磁盘原件。
//
//go:embed doors.json loot.json caches.json spawns.json switches.json transits.json weapons.json mapinfo.json extracts.json yx-markers.json items.json yx-tree.json yx-tasks.json task-points.json task-fir.json task-unlock.json extract-switchneed.json
var layerAssets embed.FS

// 语音片段是 Opus（.ogg）：原始 wav 24 MB，同内容转 Opus 32k/24kHz 单声道只有 2.3 MB。
// 重生成流程：tools/gen_voice_pack.py 出 wav → tools/wav2ogg.py --replace 转 ogg 并删 wav。
//
//go:embed voice/*.ogg voice/pack.json
var voiceAssets embed.FS

// exeFolder 是程序所在目录；keys.json 每次请求都从那里重读，改完不用重启。
var exeFolder string

// loadKeys 优先用程序目录下的 keys.json，方便随时改；没有或格式不对就用内置的。
// 这几个 JSON 都是几百 KB 的大文件，页面每刷新一次都要重新读一遍：
// tasks.json 356KB、task-guides.json 883KB、loot.json 209KB……而且读完还要
// json.Valid 扫一遍全部字节。按「大小 + 修改时间」缓存住，文件被 update.go
// 重写了就自动重新读，改标注（手工编辑 tasks.json）同样能立刻生效。
type fileCacheEntry struct {
	data  []byte
	mtime time.Time
	size  int64
	// stamp 是这份字节的 sourceStamp，跟 data 一起缓存。
	//
	// 为什么放在这里：同一份 items.json 在一轮 /phone/board 里要过好几次指纹判重
	// （物品库、藏身处索引、任务需求索引各算一次），4.5 MB 的文件每次 SHA-256 都要几毫秒，
	// 手机面板 3 秒一刷就是持续的 CPU 白烧。指纹只跟字节内容有关，跟 (path, size, mtime)
	// 一一对应 —— 文件没变就是同一份字节，算一次就够了。文件真被重写了这里会整体换新
	// （新 data、stamp 重新算），所以不会把旧指纹套到新内容上。
	stamp string
}

var fileCache struct {
	sync.RWMutex
	entries map[string]fileCacheEntry
}

// readCachedJSON 读一个 JSON 文件并缓存；文件不存在或不是合法 JSON 时返回 ok=false。
func readCachedJSON(path string) ([]byte, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	fileCache.RLock()
	hit, ok := fileCache.entries[path]
	fileCache.RUnlock()
	if ok && hit.size == fi.Size() && hit.mtime.Equal(fi.ModTime()) {
		return hit.data, true
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		return nil, false
	}
	fileCache.Lock()
	if fileCache.entries == nil {
		fileCache.entries = make(map[string]fileCacheEntry)
	}
	fileCache.entries[path] = fileCacheEntry{data: data, mtime: fi.ModTime(), size: fi.Size(), stamp: rawSourceStamp(data)}
	fileCache.Unlock()
	return data, true
}

func loadKeys(dir string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, "keys.json")); ok {
		return data
	}
	if data, err := assets.ReadFile("keys.json"); err == nil {
		return data
	}
	return nil
}

// loadTasks 同样优先生效程序目录下的 tasks.json，方便补任务/改标注。
func loadTasks(dir string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, "tasks.json")); ok {
		return data
	}
	if data, err := assets.ReadFile("tasks.json"); err == nil {
		return data
	}
	return nil
}

// 图层数据（钥匙门、资源点、散落物资）同样优先用程序目录下的文件，方便以后替换。
func loadLayerFile(dir, name string) []byte {
	if data, ok := readCachedJSON(filepath.Join(dir, name)); ok {
		return data
	}
	if data, err := layerAssets.ReadFile(name); err == nil {
		return data
	}
	return []byte("{}")
}

// 图层开关存在 layers.json：电脑和手机共用，换设备不用重新勾。
var layerDefaults = map[string]bool{
	"extracts": true, "doors": true, "quests": true, "loot": false, "caches": true,
	"spawns": false, "switches": false, "transits": true, "weapons": false, "track": true,
	"yxpoi": false, "yxtask": true, "tasksteps": true, "yx_mark": true, "yx_key": true, "yx_doc": true, "yx_boss": true,
	"yx_side": true, "yx_misc": true,
	// 已完成任务的点位：默认不画（用户 m04995：做完的任务一直留在图上）。
	// 这个键必须在这里登记，否则 /layers 的 POST 只遍历 layerDefaults，
	// 前端勾了也存不下来，刷新就丢。
	"showdonepoi": false,
}

// 上一局识别到的地图存在 last-map.json：还没进战局时先把那张图铺上，进局自动切换。
var lastMap struct {
	sync.RWMutex
	ID, Raid string
	loaded   bool
}

func lastMapPath() string {
	if exeFolder == "" {
		return "last-map.json"
	}
	return filepath.Join(exeFolder, "last-map.json")
}

func rememberedMap() (string, string) {
	lastMap.Lock()
	defer lastMap.Unlock()
	if !lastMap.loaded {
		lastMap.loaded = true
		if data, err := os.ReadFile(lastMapPath()); err == nil {
			var stored struct{ ID, Raid string }
			if json.Unmarshal(data, &stored) == nil {
				lastMap.ID, lastMap.Raid = stored.ID, stored.Raid
			}
		}
	}
	return lastMap.ID, lastMap.Raid
}

func rememberMap(id, raid string) {
	if id == "" {
		return
	}
	lastMap.Lock()
	lastMap.ID, lastMap.Raid = id, raid
	lastMap.Unlock()
	if data, err := json.Marshal(struct{ ID, Raid string }{id, raid}); err == nil {
		// 原子写：每进一局都要重写一次，被杀进程时留半截 JSON 会让
		// rememberedMap 静默退回"没有上一局"，用户看到的是开局前不铺图。
		_ = writeFileAtomic(lastMapPath(), data)
	}
}

func layersFilePath() string {
	if exeFolder == "" {
		return "layers.json"
	}
	return filepath.Join(exeFolder, "layers.json")
}

func loadLayers() map[string]bool {
	out := make(map[string]bool, len(layerDefaults))
	for name, on := range layerDefaults {
		out[name] = on
	}
	data, err := os.ReadFile(layersFilePath())
	if err != nil || !json.Valid(data) {
		return out
	}
	var stored map[string]bool
	if json.Unmarshal(data, &stored) == nil {
		for name := range layerDefaults {
			if on, ok := stored[name]; ok {
				out[name] = on
			}
		}
	}
	return out
}

// 任务勾选保存在 tasks-selected.json：电脑和手机共用同一份，换设备不用重新勾。
var taskIDs = regexp.MustCompile(`^[0-9a-f]{24}$`)

func selectedTasksPath() string {
	if exeFolder == "" {
		return "tasks-selected.json"
	}
	return filepath.Join(exeFolder, "tasks-selected.json")
}

type taskState struct {
	IDs       []string `json:"ids"`
	Done      []string `json:"done"`
	Story     []string `json:"story,omitempty"`
	StoryDone []string `json:"storyDone,omitempty"`

	// 下面三样是 v1.1.69 起的「来源 / 代次」账本，老文件里没有，读到 nil 就当空。
	//   Sources：这个 id 是谁写进来的（manual / shot / log / prereq）
	//   Gens：这个 id 属于第几代（-1 = 说不清，清理旧代时不碰）
	//   At：写进来那一刻的日志时间，和 quest-gen.json 的 cutoff 直接字符串比大小
	Sources map[string]string `json:"sources,omitempty"`
	Gens    map[string]int    `json:"gens,omitempty"`
	At      map[string]string `json:"at,omitempty"`
}

func filterTaskIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if taskIDs.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// 剧情章节目录：id 是 story.json 里的小写短名，story = 进行中，storyDone = 已完成。
var storyIDs = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)

func filterStoryIDs(in []string) []string {
	ids := []string{}
	for _, id := range in {
		if storyIDs.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// loadTaskState 读任务状态：ids = 进行中，done = 已完成。旧文件只有 ids 也能正常读。
//
// 三张账本表（sources / gens / at）在这里就初始化成空 map，**不留 nil**：
// 老文件里没有这几段，读出来是 nil map，任何一处 `state.Sources[id] = …` 的裸赋值
// 都会 panic（后台截图同步就在 goroutine 里，panic 直接带走整个进程）。
// 空 map 不会污染文件：字段都带 omitempty，空 map 序列化时整段省略，
// 所以「老文件读进来再写出去」的字节形状和以前一样。
func loadTaskState() taskState {
	state := taskState{
		IDs:     []string{},
		Done:    []string{},
		Sources: map[string]string{},
		Gens:    map[string]int{},
		At:      map[string]string{},
	}
	data, err := os.ReadFile(selectedTasksPath())
	if err != nil || !json.Valid(data) {
		return state
	}
	var stored map[string]json.RawMessage
	if json.Unmarshal(data, &stored) != nil {
		return state
	}
	for _, key := range []string{"ids", "IDs"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.IDs = append(state.IDs, raw...)
		}
	}
	for _, key := range []string{"done", "Done"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Done = append(state.Done, raw...)
		}
	}
	for _, key := range []string{"story", "Story"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.Story = append(state.Story, raw...)
		}
	}
	for _, key := range []string{"storyDone", "StoryDone"} {
		var raw []string
		if value, ok := stored[key]; ok && json.Unmarshal(value, &raw) == nil {
			state.StoryDone = append(state.StoryDone, raw...)
		}
	}
	state.IDs = filterTaskIDs(state.IDs)
	state.Done = filterTaskIDs(state.Done)
	state.Story = filterStoryIDs(state.Story)
	state.StoryDone = filterStoryIDs(state.StoryDone)
	// 账本：老文件里没有这几段，读不到就留上面建好的空 map（表示「来源不明」）。
	if value, ok := stored["sources"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Sources = m
		}
	}
	if value, ok := stored["gens"]; ok {
		var m map[string]int
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.Gens = m
		}
	}
	if value, ok := stored["at"]; ok {
		var m map[string]string
		if json.Unmarshal(value, &m) == nil && m != nil {
			state.At = m
		}
	}
	return state
}

const defaultFolder = `D:\TarkovScreenshots`
const number = `([+-]?\d+(?:\.\d+)?)`

var filename = regexp.MustCompile(`(?i)^\d{4}-\d{2}-\d{2}\[\d{2}-\d{2}\]_` + strings.Repeat(number+`,\s*`, 2) + number + "_" + strings.Repeat(number+`,\s*`, 3) + number + `_[^_]+?(?:\.png)?$`)

type Position struct {
	Name                 string
	X, Y, Z, U, V, Angle float64
}

func parse(name string, m Map) *Position {
	fields := filename.FindStringSubmatch(name)
	if fields == nil {
		return nil
	}
	var values [7]float64
	for i := range values {
		value, err := strconv.ParseFloat(fields[i+1], 64)
		if err != nil {
			return nil
		}
		values[i] = value
	}
	x, y, z, a, b, c, d := values[0], values[1], values[2], values[3], values[4], values[5], values[6]
	norm := math.Sqrt(a*a + b*b + c*c + d*d)
	if norm == 0 || math.IsInf(norm, 0) {
		return nil
	}
	a, b, c, d = a/norm, b/norm, c/norm, d/norm
	// 有楼层标定样本的图（储备站/街区）按 (x, y, z) 判层；没有样本时 floorAt 内部
	// 早退到原来的 floor(y)，所以无样本图的位置结果一个字节都不变。
	p := m.floorAt(y, x, z)
	fx, fz := 2*(a*c+b*d), 1-2*(a*a+b*b)
	dx, dy := (p.A*fx+p.B*fz)*p.Width, (p.D*fx+p.E*fz)*p.Height
	return &Position{name, x, y, z, p.A*x + p.B*z + p.C, p.D*x + p.E*z + p.F, math.Atan2(dx, -dy) * 180 / math.Pi}
}

func latest(folder string, m Map, since time.Time) (*Position, error) {
	pos, _, err := latestWithTime(folder, m, since)
	return pos, err
}

// latestWithTime 跟 latest 一样，但把「这张截图是什么时候拍的」也带回来。
//
// 前端要拿它判断位置新不新鲜：截图程序是玩家自己按的，一旦没按（开镜、看背包、
// 换了屏），位置会一直停在最后一张上，屏幕上却看不出任何区别 —— 路线和语音都还在
// 按老坐标算。有这个时间戳，界面才能标「位置已 42 秒未更新」、语音才能不硬播「到了」。
//
// 用文件 mtime 而不是文件名里的时间：文件名里没有日期，只有 `[00-23]` 这种时:分，
// 跨天要猜。mtime 在本地截图文件夹上就是落盘那一刻，够用。
func latestWithTime(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	pos, at, err := latestShotCached(folder, m, since)
	return pos, at, err
}

// latestShotCacheTTL 是截图目录扫描结果的短期快照寿命。
//
// 主页面和小地图是**两个** 750ms 轮询者，都打 /position，也都会走到这里；
// 目录里常态有 3000~5000 张 PNG，以前每轮都全量 stat 一遍 = 每秒几千次 stat。
// 200ms 内同一 (folder, since) 复用同一份结果：750ms 的两个轮询者必然吃到同一份，
// 而 since 一变（换局）key 就变，立刻重扫 —— 玩家看不到任何区别。
const latestShotCacheTTL = 200 * time.Millisecond

// 历史上这里还有一个 latestShotFastCandidates = 12 的「倒着最多看 12 张」上限，
// 已随同分钟漏图缺陷一起删掉：同一分钟内的文件名顺序不含时间信息，12 张这个数字
// 与「该看多少张」没有关系（见 scanLatestShot 的注释）。

type latestShotResult struct {
	folder string
	// image 是这张图的底图路径：同一张截图在不同图上会算成不同的 u/v，
	// 缓存键里必须带上它，否则手动换图后的 200ms 内会拿到按旧图投影算出来的坐标。
	image string
	since int64
	pos   *Position
	at    time.Time
	err   error
	built time.Time
}

var latestShotCache struct {
	sync.Mutex
	entry latestShotResult
	valid bool
}

// latestShotCached 包一层 200ms 快照，真正的扫描在 scanLatestShot 里。
func latestShotCached(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	key := since.UnixNano()
	image := m.Image
	if image == "" {
		image = m.Title
	}
	now := time.Now()
	latestShotCache.Lock()
	if latestShotCache.valid && latestShotCache.entry.folder == folder && latestShotCache.entry.image == image &&
		latestShotCache.entry.since == key && now.Sub(latestShotCache.entry.built) < latestShotCacheTTL {
		hit := latestShotCache.entry
		latestShotCache.Unlock()
		return hit.pos, hit.at, hit.err
	}
	latestShotCache.Unlock()

	pos, at, err := scanLatestShot(folder, m, since)

	latestShotCache.Lock()
	latestShotCache.entry = latestShotResult{folder: folder, image: image, since: key, pos: pos, at: at, err: err, built: now}
	latestShotCache.valid = true
	latestShotCache.Unlock()
	return pos, at, err
}

// scanLatestShot 扫目录找「since 之后最新的一张带坐标截图」。
//
// 快路径：os.ReadDir 按文件名排序，截图文件名（`2026-12-05[17-08]_x,y,z_...png`）
// 里只有前 17 个字符（`2006-01-02[15-04]`）是时间，精确到分钟；同一分钟之内紧接着
// 就是坐标字段。所以「文件名顺序 == 落盘顺序」只在跨分钟时成立：同一分钟里 X 递减
// （或负坐标）时，更晚拍的新图在字典序上反而排在前面。曾经这里「只倒着看末尾 12 张」，
// 结果同分钟高频截图时会漏掉更新的那张，地图箭头卡在旧位置（落后半分钟）。
//
// 现在的做法：
//  1. 从末尾倒着找到第一张真能 parse 出坐标的截图，记下它的分钟键 anchorMinute；
//  2. 继续把这一个分钟分组（以及相邻上一分钟，防跨分钟边界时秒级落盘顺序错位）
//     的候选**全部**纳入评估，不设张数上限 —— 因为同分钟内的顺序不可信；
//     别的分钟的分组在字典序上可能更晚拍吗？不会：文件名前 17 个字符就是分钟。
//  3. 按 mtime 最新（同一时刻比文件名）选，且必须不早于 since。
//
// 一张带坐标的都找不到（目录里混着别的 PNG、或者有人手改过文件名）就整段回退到全量扫描，
// 保证「遍历所有 PNG 取 mtime 最新」的原语义不丢。
func scanLatestShot(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, time.Time{}, err
	}
	var result *Position
	var newest time.Time
	anchorMinute, prevMinute := "", ""
	sawCoords := false
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if !shotEntry(entry) {
			continue
		}
		name := entry.Name()
		// 已经锁定分钟分组之后，别的分钟的分组既不可能是锚点分钟、也不可能更晚拍，
		// 只做一次字符串前缀比较就跳过，不 parse、更不 stat。
		if anchorMinute != "" && !shotInMinuteGroup(name, anchorMinute, prevMinute) {
			continue
		}
		position := parse(name, m)
		if position == nil {
			continue
		}
		if anchorMinute == "" {
			anchorMinute = shotMinuteKey(name)
			prevMinute = shotPrevMinuteKey(anchorMinute)
		}
		sawCoords = true
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(since) {
			continue
		}
		if result == nil || info.ModTime().After(newest) || (info.ModTime().Equal(newest) && name > result.Name) {
			result, newest = position, info.ModTime()
		}
	}
	if result != nil {
		return result, newest, nil
	}
	if sawCoords {
		// 锚点分钟（含上一分钟）的候选都带坐标、只是都早于 since —— 「这局还没拍过新图」。
		// 更早的分钟分组按文件名就是更早拍的，不必再去全量扫一遍。
		return nil, time.Time{}, nil
	}
	// 快路径连一张带坐标的都没看到：目录里混着别的 PNG（`0成就.png`）、或者有人手改过文件名。
	// 分不清是哪种，只能退回全量扫描，否则会静默少找一张。
	return scanLatestShotAll(entries, m, since)
}

// scanLatestShotAll 是原来的全量扫描，作为快路径的兜底，语义逐字节保持不变。
func scanLatestShotAll(entries []os.DirEntry, m Map, since time.Time) (*Position, time.Time, error) {
	var result *Position
	var newest time.Time
	for _, entry := range entries {
		if !shotEntry(entry) {
			continue
		}
		position := parse(entry.Name(), m)
		if position == nil {
			continue
		}
		info, err := entry.Info()
		if err == nil && !info.ModTime().Before(since) && (result == nil || info.ModTime().After(newest) || (info.ModTime().Equal(newest) && entry.Name() > result.Name)) {
			result, newest = position, info.ModTime()
		}
	}
	return result, newest, nil
}

// shotEntry 判断这一项是不是候选截图文件（普通文件 + .png）。
func shotEntry(entry os.DirEntry) bool {
	return entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(entry.Name()), ".png")
}

// shotMinuteLayout 是截图文件名里唯一精确到时间的那一段：`2026-12-05[17-08]`。
const shotMinuteLayout = "2006-01-02[15-04]"

// shotMinuteKey 取文件名的分钟键（前 17 个字符）。
//
// 只做切片、不做解析：这个函数在热路径上每张 PNG 都要调一次，而且名字不合法时
// 也必须是纯字符串操作（parse 已经先挡过一遍，这里只是给分组用）。
func shotMinuteKey(name string) string {
	if len(name) <= len(shotMinuteLayout) {
		return name
	}
	return name[:len(shotMinuteLayout)]
}

// shotPrevMinuteKey 给出「上一分钟」的分钟键，跨小时/跨天由 time 负责。
// 键本身就解析不出来（手改过的文件名）时返回空串，表示「只看这一分钟」。
func shotPrevMinuteKey(key string) string {
	at, err := time.Parse(shotMinuteLayout, key)
	if err != nil {
		return ""
	}
	return at.Add(-time.Minute).Format(shotMinuteLayout)
}

// shotInMinuteGroup 判断文件名是否属于 anchor（或相邻上一分钟 prev）这个分组。
func shotInMinuteGroup(name, anchor, prev string) bool {
	key := shotMinuteKey(name)
	return key == anchor || (prev != "" && key == prev)
}

var mapChoice struct {
	sync.RWMutex
	ID   string
	Raid string
}

// pickedMap 读「桌面端手动选的图」，并顺手维护「只对选时那一局有效」的规则：
// 一旦日志识别出的是另一局（RaidId 变了），手动选择自动交还给日志。
//
// 这段逻辑原来只长在 /position 里，手机面板要用就得再抄一份 —— 抄出来的第二份
// 一定会和第一份分叉（这个仓库已经踩过好几次：地名摆位、居中公式）。所以收口到这里。
func pickedMap(activeRaid string) string {
	mapChoice.Lock()
	defer mapChoice.Unlock()
	manual := mapChoice.ID
	if manual == "" {
		return ""
	}
	if mapChoice.Raid == "" && activeRaid != "" {
		mapChoice.Raid = activeRaid
	}
	if mapChoice.Raid != "" && activeRaid != "" && mapChoice.Raid != activeRaid {
		mapChoice.ID, mapChoice.Raid, manual = "", "", ""
	}
	return manual
}

// floorChoice 记住"手动切的楼层"：只对当时那张图那一局有效，换图或换局自动交还给按高度判断。
var floorChoice struct {
	sync.RWMutex
	Map, Raid, Image string
}

// activeState 只记录最近一次 /position 识别到的图和局，供切换楼层时绑定。
var activeState struct {
	sync.RWMutex
	Map, Raid string
}

func handler(folder, logs string, logConfigErr error, mobile bool) http.Handler {
	mux := http.NewServeMux()
	env := &appEnv{folder: folder, logs: logs, logConfigErr: logConfigErr, mobile: mobile}
	// 23 个路由分三组注册：系统（退出/开浏览器/置顶/图层/更新/自动截图/清理）、
	// 地图（选图/选层/定位/路线转发/小地图）、任务（数据/进度/前置/扫描）。
	// 原来这些全塞在这一个函数里，640 行，改一个接口要在里面翻半天。
	registerSystemRoutes(mux, env)
	registerMapRoutes(mux, env)
	registerTaskRoutes(mux, env)
	registerItemRoutes(mux, env)
	registerPhoneRoutes(mux, env)
	mux.Handle("/voice/", noCache(http.StripPrefix("/voice/",
		http.FileServer(http.FS(voiceFSFolder())))))
	// 根路径同时服务两套内容：web/（页面，摊到 /app.js 这种）与 assets（maps/、*.json、图标）。
	// 顺序是先页面后数据；multiFS 逐个 Open，命中即返回。
	subWeb, err := fs.Sub(webAssets, "web")
	if err != nil {
		log.Fatalf("web 资源目录缺失: %v", err)
	}
	mux.Handle("/", noCache(http.FileServer(http.FS(multiFS{subWeb, assets}))))
	return mux
}

// registerMiniStateRoute 把 /mini/state 挂到 mux 上。
//
// 单独抽出来是给 routes_contract_test.go 用的：这段本来匿名写在 main() 的 desktop mux 里，
// 测试拿不到那份装配，于是「/mini/state 必须 200、/mini-window/state 必须 404」这条契约
// 只能靠重启 exe 手工敲 curl 验。抽成函数后 main() 与测试跑的是同一份代码，
// 运行期行为一字未改（desktop 里只多了一个调用点）。
//
// 注意：**只有这一个状态端点**。/mini-window/state 是错的路径，它必须继续 404 ——
// AGENTS.md 与 build 排障都写死了「/mini/state 不是 /mini-window/state」。
func registerMiniStateRoute(mux *http.ServeMux) {
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	mux.HandleFunc("/mini/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case http.MethodGet:
			json.NewEncoder(w).Encode(loadMiniWindowState())
		case http.MethodPost:
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				http.Error(w, "Invalid origin", 403)
				return
			}
			// 用指针区分"没给这个字段"和"给了 0"：否则只改穿透会把透明度拉到底。
			// x/y 是小地图窗口拖完自己报上来的位置，缺省表示这次不涉及位置。
			var body struct {
				Opacity      *float64 `json:"opacity"`
				ClickThrough *bool    `json:"clickThrough"`
				X            *int     `json:"x"`
				Y            *int     `json:"y"`
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12))
			if err := decoder.Decode(&body); err != nil {
				http.Error(w, "Invalid body", 400)
				return
			}
			current := mergeMiniWindowState(loadMiniWindowState(), body.Opacity, body.ClickThrough, body.X, body.Y)
			saved, err := saveMiniWindowState(current)
			if err != nil {
				http.Error(w, "Cannot save", 500)
				return
			}
			json.NewEncoder(w).Encode(saved)
		default:
			http.Error(w, "Method not allowed", 405)
		}
	})
}

// voiceFSFolder：导航语音片段（tools/gen_voice_pack.py 用本机大肥鱼音色离线合成）。
// 和图层 JSON 一个思路——程序目录下的 voice/ 优先，改完重生成不用重编译；没有就用内置的。
//
// 注意这里读的是 exeFolder，不是 folder：folder 是**截图目录**（D:\TarkovScreenshots），
// 以前传它，磁盘优先那条分支永远落空（截图目录里当然没有 voice/），等于永远读 embed，
// 重新生成语音后不重新编译就听不到新版。实测：往 exe 同级的 voice/ 放一个 ogg 照样 404。
func voiceFSFolder() fs.FS {
	vdir := filepath.Join(exeFolder, "voice")
	if st, err := os.Stat(vdir); err == nil && st.IsDir() {
		if _, err := os.Stat(filepath.Join(vdir, "pack.json")); err == nil {
			return os.DirFS(vdir)
		}
	}
	sub, err := fs.Sub(voiceAssets, "voice")
	if err != nil {
		return voiceAssets
	}
	return sub
}

// noCache：静态资源是 embed 进二进制的，URL 又永远不变（/app.js），浏览器会按自己的
// 启发式缓存把旧脚本留很久 —— 于是改了 app.js、重编译、重启，界面还在跑上一版逻辑
// （本机实测：v1.0.4 里查看点位的过滤规则改了，页面里还是旧的）。
// 本地服务、体积又小，直接 no-cache 让它每次回来问一句，代价可以忽略。
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

const headerTimeout = 5 * time.Second

func visiblePath(path string, mobile bool) string {
	if mobile {
		return ""
	}
	return path
}

func main() {
	// --mini：小地图独立置顶窗口（由主进程的 /mini-window/toggle 拉起，不参与单实例检查）。
	if len(os.Args) > 2 && os.Args[1] == "--mini" {
		runMiniWindow(os.Args[2])
		return
	}

	if !singleInstance() {
		// 已经有一份在跑：把它的窗口叫到前面来，不再弹「已经在运行」。
		if !activateRunningInstance() {
			// 窗口叫不出来（WebView2 崩过就不再恢复）：用浏览器打开上次的地址。
			if savedURL() != "" && probeURL(savedURL()) {
				openBookmark()
			} else {
				messageBox("塔科夫本地地图已经在运行，请使用已经打开的页面。", "塔科夫本地地图")
			}
		}
		return
	}

	// 单实例一拿到就建激活事件，别等窗口起来：从 CreateMutex 成功到
	// runWindowUI 里 startActivationListener 之间有一整段（读配置、起 HTTP、
	// WebView2 初始化，几百毫秒到几秒）。这期间用户再双击一次，第二个实例
	// OpenEventW 拿不到句柄 → 走"已经在运行"的弹窗分支，第一次双击就白费了。
	// ensureActivationEvent 幂等，startActivationListener 里再调不会重复建。
	ensureActivationEvent()

	logEvent("start args=%q", os.Args)
	logEvent("version %s", versionLine())
	startHeartbeat()
	defer logEvent("main returned")

	// 手机同步默认开启；桌面独享时传 --desktop。
	mobile := true
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--mobile":
			os.Args = append(os.Args[:1], os.Args[2:]...)
		case "--desktop", "--no-mobile":
			mobile = false
			os.Args = append(os.Args[:1], os.Args[2:]...)
		}
	}

	// --browser 这类开关不算截图目录：只把不以 - 开头的参数当路径。
	positional := make([]string, 0, len(os.Args))
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		positional = append(positional, arg)
	}
	folder := defaultFolder
	// os.Executable() 只调一次：以前这里调一次、下面 exeFolder 又调一次，而且两次都
	// `err == nil` / `err = _` 地把错误吞掉。拿不到自身路径时 exeFolder 会退化成 "."
	// （进程当前工作目录），于是所有「磁盘优先、embed 兜底」的覆盖层 JSON 全都落空、
	// 更新写进别的地方 —— 而且全程没有一行报错。这属于「静默退化」，直接拒绝启动。
	exePath, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	config := filepath.Join(filepath.Dir(exePath), "screenshots-folder.txt")
	if data, err := os.ReadFile(config); err == nil {
		folder = strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
	} else if !os.IsNotExist(err) {
		fatal(err)
	}
	if len(positional) > 0 {
		folder = positional[0]
	}
	if folder == "" {
		fatal("Screenshot folder is empty.")
	}
	listener, err := listenLocal()
	if err != nil {
		fatal(err)
	}
	url := "http://" + listener.Addr().String() + "/"
	// windowsgui 子系统没有控制台，写 stdout 等于丢进黑洞；启动信息一律进 app.log。
	logEvent("ready url=%s", url)
	logEvent("screenshots %s", folder)
	exeFolder = filepath.Dir(exePath)
	writeURLFile(url)
	logEvent("listening %s", url)
	logs, logErr := logsFolder(filepath.Dir(exePath))
	if len(positional) > 1 {
		logs, logErr = positional[1], nil
	}
	logEvent("logs %s", logs)
	startAutoShot(folder, logs)
	// 任务日志同步：把上一局/本局已经交完的任务先读一遍缓存起来，
	// 网页第一次轮询只处理「之后新发生的」，不会把旧事件重新报一遍。
	go questStartupScan(logs)
	// 物品需求索引启动时就建好（5000 物品 × 3 个名字，约 200~400ms），省得第一次开物价面板干等。
	go loadItemNeeds(exeFolder)
	startShotCleaner(folder)
	// 截图目录里的任务界面会自动 OCR 并写回进度，不需要切窗口。
	startTaskSync(folder, exeFolder)
	// 显示器伽马：先把上次异常退出没还原的还原掉，再挂热键（Ctrl+Alt+0~7）。
	// defer 放在这里，窗口关掉、回退浏览器这两条正常退出路径都会执行还原。
	recoverGammaOnStart()
	defer gammaShutdown()
	// 退出前把内存里的自动截图标记落盘：markAutoShot 只在距上次落盘 10 秒以上才写，
	// 最后几次按键 otherwise 会随进程一起消失，那些截图以后被当成手动图、永远清不掉。
	defer flushShotMarks()
	// 全局快捷键（含伽马那几条）统一由 hotkeys.go 轮询；小地图开关这个动作要连主进程。
	hotkeyBase = url
	startGammaHotkeys()
	app := handler(folder, logs, logErr, false)
	desktop := http.NewServeMux()
	desktop.Handle("/", app)
	// 小地图置顶窗口：窗口模式下页面点「小地图」时调这里，起/停独立的置顶小窗进程。
	desktop.HandleFunc("/mini-window/toggle", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		open, err := toggleMiniWindow(url)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(map[string]bool{"open": open})
	})
	// 小地图「还原位置」：拖丢了、移到副屏找不回来时，一键摆回主屏右上角。
	desktop.HandleFunc("/mini-window/reset-position", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		x, y, ok := resetMiniPosition()
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图标题条拖动：页面算出这次移动了多少（窗口像素），这里转给窗口执行。
	desktop.HandleFunc("/mini-window/nudge", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", 405)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
			http.Error(w, "Invalid origin", 403)
			return
		}
		var body struct {
			DX int `json:"dx"`
			DY int `json:"dy"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
			http.Error(w, "Invalid body", 400)
			return
		}
		if body.DX < -4000 || body.DX > 4000 || body.DY < -4000 || body.DY > 4000 {
			http.Error(w, "Out of range", 400)
			return
		}
		x, y, ok := nudgeMiniWindow(body.DX, body.DY)
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": ok, "x": x, "y": y})
	})
	// 小地图的透明度 / 鼠标穿透：页面和 Ctrl+Alt+M 热键都写到这儿，
	// 小地图进程每 300ms 读一次再应用到窗口上（主进程是唯一写者）。
	registerMiniStateRoute(desktop)
	// 小地图的透明由 WebView2 DirectComposition 视觉托管逐像素完成（Composition:true +
	// PutDefaultBackgroundColor(A=0) + WEBVIEW2_DEFAULT_BACKGROUND_COLOR=0x00000000，见 mini_window.go）：
	// 底板/建筑填充随 --panel-alpha / --fill-alpha 真透明，墙/路 stroke、房间号/地名 text、
	// 任务圈、红箭头与标题栏/底栏 100% 不透明；进程内不再截屏抓背景，窗口也不再对屏幕捕获隐身，
	// 所以这两个端点只剩兼容旧页面的作用 —— 不再截屏、不再 BitBlt。
	//
	// /mini/backdrop 保留是因为旧页面开窗时会先问一句"能不能抓背景"；
	// 现在一律回 excluded:false + mode:dwm-alpha，旧页面看到 false 会退回实心底盘（正是我们要的）。
	desktop.HandleFunc("/mini/backdrop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]interface{}{"excluded": false, "mode": "dwm-alpha"})
	})
	// /mini/backdrop.jpg 彻底停用：不再 BitBlt 抓"窗口背后的游戏"（那条"变色龙"假透明）。
	// 回 204 而不是 404 —— 旧缓存页面还在轮询它，204 是"没有内容"的合法答复，不会报错。
	desktop.HandleFunc("/mini/backdrop.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	var phoneURLs, phoneHosts []string
	if mobile {
		port, token := phoneConfig(filepath.Dir(exePath))
		name, _ := os.Hostname()
		listeners, listenErr := mobileListeners(port)
		if listenErr != nil {
			log.Print(listenErr)
			messageBox(fmt.Sprintf("手机端口 %s 打不开：%v\n可以修改程序目录下的 %s 换一个端口后重开。", port, listenErr, phonePortFile), "塔科夫本地地图")
		}
		hosts := []string{}
		if name != "" {
			hosts = append(hosts, name+":"+port)
		}
		for _, listener := range listeners {
			hosts = append(hosts, listener.Addr().String())
		}
		phoneURLs = mobileAccess(handler(folder, logs, logErr, true), listeners, "/"+token, hosts)
		if name != "" && len(phoneURLs) > 0 {
			phoneHosts = append(phoneHosts, "http://"+name+":"+port+"/"+token+"/")
		}
		for _, url := range phoneURLs {
			// app.log 里不留明文令牌：打码只作用于这一行，phoneURLs 本身照旧是完整地址。
			logEvent("phone %s", redactTokens(url))
		}
		// phonePanelURL 已经由 mobileAccess 在**启动监听之前**写好（见 mobile.go 的注释：
		// 先 go server.Serve 再赋值，会和 /phone/open 的读点构成 data race），这里只读不写。
		if len(phoneURLs) > 0 {
			logEvent("phone panel %s", redactTokens(phonePanelURL))
		}
		if len(phoneURLs) == 0 {
			logEvent("phone: no private IPv4 network interface found")
			messageBox("手机端没找到可用的局域网地址：这台机器现在没有私有 IPv4（WiFi/网线都断了？）。\n地图本身不受影响。", "塔科夫本地地图")
		}
	}
	desktop.HandleFunc("/mobile-links", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Enabled  bool
			URLs     []string
			HostURLs []string
		}{mobile, phoneURLs, phoneHosts})
	})
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != listener.Addr().String() {
			http.Error(w, "Invalid host", http.StatusBadRequest)
			return
		}
		desktop.ServeHTTP(w, r)
	}), ReadHeaderTimeout: headerTimeout,
		// 只连不发的连接不能一直占着：页面每 3 秒轮询一次、小地图每 700ms 一次，
		// 断网或休眠后这些连接会僵在那儿，没有 IdleTimeout 就永远不回收。
		IdleTimeout: 120 * time.Second,
	}

	// 后台起本地服务；界面用原生窗口显示，窗口关掉进程就结束。
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			fatal(err)
		}
	}()
	if windowMode() && runWindowUI(url) {
		logEvent("native window closed")
		return
	}
	logEvent("fallback to browser url=%s", url)
	// 回退：没有 WebView2 或传了 --browser 时按老办法用默认浏览器打开。
	if runtime.GOOS == "windows" {
		if err := hideWindow(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)).Start(); err != nil {
			logEvent("open default browser failed: %v", err)
		}
	}
	select {}
}
