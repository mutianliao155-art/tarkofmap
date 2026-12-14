package mapstate

// 截图文件名里解析坐标与「最新一张截图」的快路径扫描。
//
// 全部逻辑从根目录 main.go 原样搬过来：热路径（/position 每 750ms 一拍、两个轮询者）
// 对扫描语义的变化极其敏感 —— 少找一张就是「地图箭头停在上一张截图上」，
// 界面上看不出任何区别。所以这里除了名字变大写，语义一个字节都没动。

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const number = `([+-]?\d+(?:\.\d+)?)`

// ShotFilename 是游戏截图文件名的坐标格式：
// `2026-12-05[17-08]_x, y, z_a, b, c, d_标签.png`。
var ShotFilename = regexp.MustCompile(`(?i)^\d{4}-\d{2}-\d{2}\[\d{2}-\d{2}\]_` + strings.Repeat(number+`,\s*`, 2) + number + "_" + strings.Repeat(number+`,\s*`, 3) + number + `_[^_]+?(?:\.png)?$`)

type Position struct {
	Name                 string
	X, Y, Z, U, V, Angle float64
}

// ShotHasCoords 判断截图文件名里有没有坐标（不依赖地图，纯看命名）。
func ShotHasCoords(name string) bool {
	return ShotFilename.MatchString(name)
}

// ParsePosition 把截图文件名解析成投影后的位置；名字不合格式就返回 nil。
func ParsePosition(name string, m Map) *Position {
	fields := ShotFilename.FindStringSubmatch(name)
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
	// 有楼层标定样本的图（储备站/街区）按 (x, y, z) 判层；没有样本时 FloorAt 内部
	// 早退到原来的 Floor(y)，所以无样本图的位置结果一个字节都不变。
	p := m.FloorAt(y, x, z)
	fx, fz := 2*(a*c+b*d), 1-2*(a*a+b*b)
	dx, dy := (p.A*fx+p.B*fz)*p.Width, (p.D*fx+p.E*fz)*p.Height
	return &Position{name, x, y, z, p.A*x + p.B*z + p.C, p.D*x + p.E*z + p.F, math.Atan2(dx, -dy) * 180 / math.Pi}
}

func Latest(folder string, m Map, since time.Time) (*Position, error) {
	pos, _, err := LatestWithTime(folder, m, since)
	return pos, err
}

// LatestWithTime 跟 Latest 一样，但把「这张截图是什么时候拍的」也带回来。
//
// 前端要拿它判断位置新不新鲜：截图程序是玩家自己按的，一旦没按（开镜、看背包、
// 换了屏），位置会一直停在最后一张上，屏幕上却看不出任何区别 —— 路线和语音都还在
// 按老坐标算。有这个时间戳，界面才能标「位置已 42 秒未更新」、语音才能不硬播「到了」。
//
// 用文件 mtime 而不是文件名里的时间：文件名里没有日期，只有 `[00-23]` 这种时:分，
// 跨天要猜。mtime 在本地截图文件夹上就是落盘那一刻，够用。
func LatestWithTime(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	pos, at, err := LatestShotCached(folder, m, since)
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
// 与「该看多少张」没有关系（见 ScanLatestShot 的注释）。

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

// ClearLatestShotCache 清掉 200ms 快照，让下一次调用真的去扫目录。
// 数据热替换（/update-data 换地图）后必须清，否则会继续按旧投影算坐标。
func ClearLatestShotCache() {
	latestShotCache.Lock()
	latestShotCache.valid = false
	latestShotCache.entry = latestShotResult{}
	latestShotCache.Unlock()
}

// LatestShotCached 包一层 200ms 快照，真正的扫描在 ScanLatestShot 里。
func LatestShotCached(folder string, m Map, since time.Time) (*Position, time.Time, error) {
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

	pos, at, err := ScanLatestShot(folder, m, since)

	latestShotCache.Lock()
	latestShotCache.entry = latestShotResult{folder: folder, image: image, since: key, pos: pos, at: at, err: err, built: now}
	latestShotCache.valid = true
	latestShotCache.Unlock()
	return pos, at, err
}

// ScanLatestShot 扫目录找「since 之后最新的一张带坐标截图」。
//
// 快路径：目录按文件名排序，截图文件名（`2026-12-05[17-08]_x,y,z_...png`）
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
// 文件清单来自共享索引（shotindex.go）：3000+ 张截图的目录不再每轮全量 stat，
// 但**判据与 ScanLatestShotAll 一个字都没变** —— 索引只是替我们省掉重复的
// ReadDir / Info，选图仍由下面这段完全相同的水位比较决定。
func ScanLatestShot(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	return scanLatestShotWith(DefaultShotIndex, folder, m, since)
}

// scanLatestShotWith 是 ScanLatestShot 的实现体：索引可注入，单测才能用私有索引 +
// 可控时钟验证「缓存感知延迟」与「与全量扫描一致」这两件事。
func scanLatestShotWith(idx *ShotIndex, folder string, m Map, since time.Time) (*Position, time.Time, error) {
	files, err := idx.listShots(folder)
	if err != nil {
		return nil, time.Time{}, err
	}
	// 索引给的是升序切片（与 os.ReadDir 同一顺序），这里倒着走与原实现一致。
	var result *Position
	var newest time.Time
	anchorMinute, prevMinute := "", ""
	sawCoords := false
	for i := len(files) - 1; i >= 0; i-- {
		entry := files[i]
		name := entry.Name
		// 已经锁定分钟分组之后，别的分钟的分组既不可能是锚点分钟、也不可能更晚拍，
		// 只做一次字符串前缀比较就跳过，不 parse、更不比较 mtime。
		if anchorMinute != "" && !ShotInMinuteGroup(name, anchorMinute, prevMinute) {
			continue
		}
		position := ParsePosition(name, m)
		if position == nil {
			continue
		}
		if anchorMinute == "" {
			anchorMinute = ShotMinuteKey(name)
			prevMinute = ShotPrevMinuteKey(anchorMinute)
		}
		sawCoords = true
		if entry.Mod.Before(since) {
			continue
		}
		if result == nil || entry.Mod.After(newest) || (entry.Mod.Equal(newest) && name > result.Name) {
			result, newest = position, entry.Mod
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
	return scanLatestShotFiles(files, m, since)
}

// ScanLatestShotAll 是原来的全量扫描，作为快路径的兜底，语义逐字节保持不变。
func ScanLatestShotAll(entries []os.DirEntry, m Map, since time.Time) (*Position, time.Time, error) {
	files := make([]ShotFile, 0, len(entries))
	for _, entry := range entries {
		if !shotEntry(entry) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, ShotFile{Name: entry.Name(), Mod: info.ModTime(), Size: info.Size()})
	}
	return scanLatestShotFiles(files, m, since)
}

// scanLatestShotFiles 是全量语义的实现：遍历所有带坐标的 PNG，按 mtime 最新选一张。
//
// 快路径（ScanLatestShot）与兜底（ScanLatestShotAll）共用这一份，所以「回退到全量扫描」
// 与「直接调全量扫描」不可能给出不同答案。
func scanLatestShotFiles(files []ShotFile, m Map, since time.Time) (*Position, time.Time, error) {
	var result *Position
	var newest time.Time
	for _, entry := range files {
		position := ParsePosition(entry.Name, m)
		if position == nil {
			continue
		}
		if !entry.Mod.Before(since) && (result == nil || entry.Mod.After(newest) || (entry.Mod.Equal(newest) && entry.Name > result.Name)) {
			result, newest = position, entry.Mod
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

// ShotMinuteKey 取文件名的分钟键（前 17 个字符）。
//
// 只做切片、不做解析：这个函数在热路径上每张 PNG 都要调一次，而且名字不合法时
// 也必须是纯字符串操作（ParsePosition 已经先挡过一遍，这里只是给分组用）。
func ShotMinuteKey(name string) string {
	if len(name) <= len(shotMinuteLayout) {
		return name
	}
	return name[:len(shotMinuteLayout)]
}

// ShotPrevMinuteKey 给出「上一分钟」的分钟键，跨小时/跨天由 time 负责。
// 键本身就解析不出来（手改过的文件名）时返回空串，表示「只看这一分钟」。
func ShotPrevMinuteKey(key string) string {
	at, err := time.Parse(shotMinuteLayout, key)
	if err != nil {
		return ""
	}
	return at.Add(-time.Minute).Format(shotMinuteLayout)
}

// ShotInMinuteGroup 判断文件名是否属于 anchor（或相邻上一分钟 prev）这个分组。
func ShotInMinuteGroup(name, anchor, prev string) bool {
	key := ShotMinuteKey(name)
	return key == anchor || (prev != "" && key == prev)
}
