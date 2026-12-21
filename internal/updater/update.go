// Package updater 是「数据更新」这条网络管道的收口处（L2：只依赖 Go 标准库、
// tarkovmap/internal/fsutil 与 tarkovmap/internal/mapstate）。
//
// 从根目录 update.go 整段迁过来，除了名字变大写，语义一个字节都没动：
//   - 数据健全性门槛（5 / 100 / 1000）拦在任何落盘动作之前；
//   - 一次更新要换掉十几个文件，整批事务化落盘（备份 → 替换 → 失败逆序回滚）；
//   - 「更新闸门」TryStart 必须是一次原子操作（双击时只放行一个协程）。
//
// 与根目录之间只剩两个接缝：
//   - SetOnDataUpdated(fn)：数据换完之后「谁该清缓存」由根目录桥接注入
//     （根目录 updater_bridge.go 里注入的是 notifyDataUpdated）；
//   - 共享数据结构（TaskOut / TasksFile …）与地图投影纯函数由根目录做类型别名与薄转发，
//     调用点签名零改动。
package updater

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tarkovmap/internal/fsutil"
	"tarkovmap/internal/mapstate"
)

// 数据更新中断日志 / 整套版本清单（清单 06）。
const (
	dataJournalFile  = "data-update-journal.json"
	dataManifestFile = "data-manifest.json"
)

// journalFile 是中断日志里的一个待替换文件。
type journalFile struct {
	Name     string `json:"name"`
	Temp     string `json:"temp"` // 暂存的新版文件名 <name>.new.<pid>
	New      string `json:"new"`  // 同上（显式字段，便于阅读与未来扩展）
	Bak      string `json:"bak"`  // 备份文件名 <name>.bak.<pid>
	Existed  bool   `json:"existed"`
	Checksum string `json:"checksum"` // 预期新版校验值
}

// updateJournal 是批量替换进入阶段 2 之前落盘的中断日志。
type updateJournal struct {
	ID      string        `json:"id"`
	Started string        `json:"started"`
	Files   []journalFile `json:"files"`
}

// manifestFile 是整套版本清单里的一个文件条目。
type manifestFile struct {
	Name  string `json:"name"`
	Stamp string `json:"stamp"`
	Size  int64  `json:"size"`
}

// dataManifest 是整套数据落盘成功后的版本清单。
type dataManifest struct {
	Batch   string         `json:"batch"`
	Updated string         `json:"updated"`
	Source  string         `json:"source"`
	Files   []manifestFile `json:"files"`
}

// RecoveryReport 是 RecoverOnStart 的结果摘要（同时用于日志与测试断言）。
type RecoveryReport struct {
	Recovered       bool     `json:"recovered"`
	Restored        []string `json:"restored,omitempty"`
	Removed         []string `json:"removed,omitempty"`
	CleanedTemps    int      `json:"cleanedTemps"`
	ManifestChecked bool     `json:"manifestChecked"`
	ManifestOK      bool     `json:"manifestOK"`
	Warnings        []string `json:"warnings,omitempty"`
}

// fileStamp 与 assets.RawSourceStamp 同格式：长度:sha256 前 16 字节。
func fileStamp(raw []byte) string {
	sum := sha256.Sum256(raw)
	return strconv.Itoa(len(raw)) + ":" + hex.EncodeToString(sum[:16])
}

// 数据更新：从 json.tarkov.dev 重新拉官方数据，按本程序的地图标定重新生成
// doors/loot/caches/spawns/switches/transits/weapons/mapinfo/keys/tasks 这些文件，
// 写进程序目录，页面刷新即可用。整个过程在后台跑，页面轮询 /update-status。
const dataEndpoint = "https://json.tarkov.dev/regular/"

// dataTaskEndpoint 是任务数据专用的源：PVE 版。
//
// 为什么任务单独走 pve：用户只玩 PVE，而 regular（PVP）数据集里混着一批
// PVE 根本没有的条目 —— 23 个带「（PVP）」/「[PVP ZONE]」的赛季任务、
// 以及 4 段「新起点」（New_Beginning_(Prestige_1..4)）声望任务。
// 两边 wikiLink 一一配对，目标（objectives）逐条比对完全一致，
// 差别只在名字后缀和「PVE 版多出来的 23 条」（PVP 版没有）。
// 所以取 pve 那份就等于自动剔除 PVP 专属条目，不需要维护黑名单。
//
// 地图 / 物品 / 商人仍走 regular：id 与 normalizedName 两边一致，
// 换源只会让 9MB 的地图数据白下一遍。
const dataTaskEndpoint = "https://json.tarkov.dev/pve/"
const dataUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var dataClient = &http.Client{Timeout: 150 * time.Second}

// Status 是 /update-status 的响应，JSON 字段与迁移前的 updateStatus 逐字一致。
type Status struct {
	Running bool `json:"running"`
	Done    bool `json:"done"`
	// Percent 是这一次更新整体走到百分之几（0-100，Done 时固定 100）。
	// 只有 Step 一句话时，9MB 的地图数据下到一半和卡死长得一模一样 ——
	// 用户没法判断该等还是该重开。按阶段权重算，下载阶段再按字节细分。
	Percent int      `json:"percent"`
	Step    string   `json:"step"`
	Error   string   `json:"error"`
	Updated string   `json:"updated"`
	Msgs    []string `json:"msgs"`
}

var (
	updateMu    sync.Mutex
	updateState = Status{}

	// onDataUpdated 是「数据换完了」的回调，由根目录桥接注入（见 SetOnDataUpdated）。
	// 子包不再直接依赖 phone 域符号，也不再 import 根目录。
	onDataUpdated func()
)

// SetOnDataUpdated 注入「数据更新完成后要做什么」。
// 根目录 updater_bridge.go 在 init() 里注入 notifyDataUpdated。
func SetOnDataUpdated(fn func()) {
	updateMu.Lock()
	onDataUpdated = fn
	updateMu.Unlock()
}

// StatusSnapshot 读一份状态副本给页面轮询（Msgs 切片独立拷贝，避免调用方原位改写污染内部状态）。
func StatusSnapshot() Status {
	updateMu.Lock()
	defer updateMu.Unlock()
	snap := updateState
	if updateState.Msgs != nil {
		snap.Msgs = make([]string, len(updateState.Msgs))
		copy(snap.Msgs, updateState.Msgs)
	}
	return snap
}

func setUpdateStep(step string) {
	updateMu.Lock()
	updateState.Step = step
	updateMu.Unlock()
}

// setUpdatePercent 只在值前进时写，避免并发阶段回退（下载回落成 0 会看着像重来一遍）。
func setUpdatePercent(p int) {
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	updateMu.Lock()
	if p > updateState.Percent {
		updateState.Percent = p
	}
	updateMu.Unlock()
}

func addUpdateMsg(msg string) {
	updateMu.Lock()
	updateState.Msgs = append(updateState.Msgs, msg)
	updateMu.Unlock()
}

// TryStart 原子地占用「数据更新」这个闸门：检查没在跑 + 置 Running + 重置进度，
// 全在 updateState 的锁里一次做完，返回 true 表示这一轮归你起协程。
//
// 为什么必须是一个原子操作：以前路由先 StatusSnapshot() 看 Running、再重置状态
// 置位，两步之间没有任何互斥 —— 双击「更新数据」时两个请求都读到 Running=false，
// 各起一个 Run 协程，两份数据对着同一批文件互相覆盖（TOCTOU）。
// 那种情况下最终落盘的内容取决于时序，和「数据坏了」长得一模一样，却查不出原因。
func TryStart() bool {
	updateMu.Lock()
	defer updateMu.Unlock()
	if updateState.Running {
		return false
	}
	updateState = Status{Running: true, Step: "准备中…"}
	return true
}

// Finish 收尾一轮更新：Running/Done/Error/Step/Percent/Updated 全在这把锁里一次写完
// （原来长在根目录 routes_system.go 的 POST /update-data 协程尾部）。
// 成功时顺带作废进程内缓存 —— 磁盘上的 items/tasks/guides/task-fir 已经全换了一遍。
func Finish(err error) {
	updateMu.Lock()
	updateState.Running = false
	updateState.Done = err == nil
	if err != nil {
		updateState.Error = err.Error()
		updateState.Step = "更新失败"
	} else {
		updateState.Step = "更新完成"
		updateState.Percent = 100
		updateState.Updated = time.Now().Format("2006-01-02 15:04")
	}
	updateMu.Unlock()
	if err == nil {
		// 磁盘上的 items/tasks/guides 全换了一遍：所有进程内缓存都要立刻作废，
		// 别等下次重启 exe 才认新数据（按 sourceStamp 判重的那些自己会重建，
		// 这里清的是攻略图清单这类没有指纹的，外加手机面板的 3 秒缓存）。
		InvalidateDataCaches()
	}
}

// ResetForTest 把闸门还原成「没在跑」，供单测在每条用例前后调。
func ResetForTest() {
	updateMu.Lock()
	updateState = Status{}
	updateMu.Unlock()
}

// InvalidateDataCaches 是「数据变了，进程内的缓存全部作废」的唯一入口。
//
// 什么时候调：/update-data 成功收尾（磁盘上的 items/tasks/guides/task-fir 全换了一遍）。
// 为什么需要它：大部分索引（taskneeds / itemneeds / taskfir / 物品名表 / 手机物品表 / 攻略）
// 已经改成按 sourceStamp 判重，文件一变下次读就自动重建，不需要在这里点名清；
// 但还有两处没有可信的指纹 ——
//   - 攻略图清单（phoneGuideImgSet）是按 guide-images/ 目录扫的，目录 mtime 不好当指纹；
//   - 手机面板的 3 秒整份缓存（phoneBoardCache）按时间失效，与数据无关。
//
// 这两处必须在这里显式清，否则「点了更新数据、页面还是旧的」。
// 具体清哪几个缓存由钩子说了算（routes_phone.go / phone_board.go 各自在 init 里注册），
// updater 不再直接依赖 phone 域符号。
//
// 以后新加缓存，先问一句「它有 sourceStamp 吗」：没有就注册一个 data-updated 钩子。
func InvalidateDataCaches() {
	updateMu.Lock()
	fn := onDataUpdated
	updateMu.Unlock()
	if fn != nil {
		fn()
	}
	fsutil.LogEvent("data caches: 已作废（攻略图清单 / 手机面板）")
}

// fetchTaskData 从 PVE 源取任务相关数据（见 dataTaskEndpoint 的说明）。
func fetchTaskData(kind string, v any) error {
	return fetchFrom(dataTaskEndpoint, kind, v)
}

func fetchFrom(base, kind string, v any) error {
	return fetchFromP(base, kind, v, nil)
}

// fetchFromP 和 fetchFrom 一样，但会把「已收到多少字节 / 总共多少字节」回调出去。
// 下载阶段不报进度，9MB 的地图数据和卡死在下拉框里长得一模一样；total 为 -1 表示
// 服务端没给 Content-Length（chunked），这时只报已收字节数，百分比交给阶段权重。
func fetchFromP(base, kind string, v any, onBytes func(got, total int64)) error {
	req, err := http.NewRequest(http.MethodGet, base+kind, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", dataUA)
	req.Header.Set("Accept", "application/json")
	resp, err := dataClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s：%v", kind, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s：HTTP %d", kind, resp.StatusCode)
	}
	var body []byte
	if onBytes == nil {
		body, err = io.ReadAll(io.LimitReader(resp.Body, 96<<20))
		if err != nil {
			return fmt.Errorf("%s：%v", kind, err)
		}
	} else {
		total := resp.ContentLength
		var buf bytes.Buffer
		buf.Grow(int(min64(total, 4<<20)))
		chunk := make([]byte, 64<<10)
		var got int64
		last := time.Now()
		for {
			n, rerr := resp.Body.Read(chunk)
			if n > 0 {
				got += int64(n)
				if got > 96<<20 {
					return fmt.Errorf("%s：超过 96 MB 上限", kind)
				}
				buf.Write(chunk[:n])
				// 每 120ms 报一次就够了：报得太密反而把主线程刷满。
				if time.Since(last) > 120*time.Millisecond {
					onBytes(got, total)
					last = time.Now()
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return fmt.Errorf("%s：%v", kind, rerr)
			}
		}
		onBytes(got, total)
		body = buf.Bytes()
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%s：%v", kind, err)
	}
	return nil
}

func min64(a, b int64) int64 {
	if a < 0 || a > b {
		return b
	}
	return a
}

// ---- 官方数据（json.tarkov.dev）的结构 ----

type srcPos struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type srcLock struct {
	LockType string `json:"lockType"`
	Key      string `json:"key"`
	Position srcPos `json:"position"`
}

type srcContainer struct {
	LootContainer string `json:"lootContainer"`
	Position      srcPos `json:"position"`
}

type srcPoint struct {
	Position srcPos `json:"position"`
}

type srcSpawn struct {
	Position   srcPos   `json:"position"`
	Sides      []string `json:"sides"`
	Categories []string `json:"categories"`
}

type srcSwitch struct {
	SwitchType string `json:"switchType"`
	Position   srcPos `json:"position"`
}

type srcMap struct {
	NormalizedName    string         `json:"normalizedName"`
	Locks             []srcLock      `json:"locks"`
	LootContainers    []srcContainer `json:"lootContainers"`
	LootLoose         []srcPoint     `json:"lootLoose"`
	Spawns            []srcSpawn     `json:"spawns"`
	Switches          []srcSwitch    `json:"switches"`
	Transits          []srcPoint     `json:"transits"`
	StationaryWeapons []srcPoint     `json:"stationaryWeapons"`
	RaidDuration      any            `json:"raidDuration"`
	Players           any            `json:"players"`
	Enemies           []any          `json:"enemies"`
}

type srcMapsPayload struct {
	Data struct {
		Maps map[string]srcMap `json:"maps"`
	} `json:"data"`
}

type srcItemsZh struct {
	Data map[string]string `json:"data"`
}

type srcTaskZone struct {
	Map      string   `json:"map"`
	Position srcPos   `json:"position"`
	Outline  []srcPos `json:"outline"`
	Top      any      `json:"top"`
	Bottom   any      `json:"bottom"`
}

type srcObjective struct {
	ID          string        `json:"id"`
	Type        string        `json:"type"`
	Description string        `json:"description"`
	Optional    bool          `json:"optional"`
	Zones       []srcTaskZone `json:"zones"`
}

type srcRequirement struct {
	Task   string   `json:"task"`
	Status []string `json:"status"`
}

type srcTask struct {
	Name             string           `json:"name"`
	NormalizedName   string           `json:"normalizedName"`
	WikiLink         string           `json:"wikiLink"`
	Trader           string           `json:"trader"`
	Map              string           `json:"map"`
	MinPlayerLevel   any              `json:"minPlayerLevel"`
	TaskRequirements []srcRequirement `json:"taskRequirements"`
	Objectives       []srcObjective   `json:"objectives"`
}

type srcTasksPayload struct {
	Data struct {
		Tasks map[string]srcTask `json:"tasks"`
	} `json:"data"`
}

type srcTrader struct {
	NormalizedName string `json:"normalizedName"`
}

type srcTradersPayload struct {
	Data map[string]srcTrader `json:"data"`
}

// ---- 我们自己的输出结构 ----

type doorPoint struct {
	N string  `json:"n"`
	U float64 `json:"u"`
	V float64 `json:"v"`
	F string  `json:"f"`
}

type lootPoint struct {
	U float64 `json:"u"`
	V float64 `json:"v"`
	F string  `json:"f"`
}

type spawnPoint struct {
	U float64 `json:"u"`
	V float64 `json:"v"`
	F string  `json:"f"`
	T string  `json:"t"`
}

type namedPoint struct {
	U float64 `json:"u"`
	V float64 `json:"v"`
	F string  `json:"f"`
	N string  `json:"n"`
}

type mapInfo struct {
	Duration any `json:"duration"`
	Players  any `json:"players"`
	Enemies  int `json:"enemies"`
}

// TaskZoneOut 是任务目标的一个区域（字段与 JSON tag 与迁移前逐字一致）。
type TaskZoneOut struct {
	Map    string       `json:"map"`
	Image  string       `json:"image"`
	Floor  string       `json:"floor,omitempty"`
	Poly   [][2]float64 `json:"poly"`
	C      [2]float64   `json:"c"`
	Top    any          `json:"top"`
	Bottom any          `json:"bottom"`
}

// TaskObjOut 是任务的一个目标（字段与 JSON tag 与迁移前逐字一致）。
type TaskObjOut struct {
	Desc     string        `json:"desc"`
	Type     string        `json:"type"`
	Optional bool          `json:"optional"`
	Zones    []TaskZoneOut `json:"zones"`
}

// PrereqOut 是任务前置的一条引用。
type PrereqOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// TaskOut 是 tasks.json 里的一条任务（字段与 JSON tag 与迁移前逐字一致）。
type TaskOut struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Trader     string       `json:"trader"`
	Wiki       string       `json:"wiki"`
	Level      any          `json:"level"`
	Maps       []string     `json:"maps"`
	Objectives []TaskObjOut `json:"objectives"`
	Prereq     []PrereqOut  `json:"prereq,omitempty"`
}

// TasksFile 是 tasks.json 的整体形状。
type TasksFile struct {
	Updated string    `json:"updated"`
	Tasks   []TaskOut `json:"tasks"`
}

// DataAlias 是我们的地图 id 与官方 normalizedName 的对应；donor 是没有自己数据时借用的图。
//
// 导出而不是只留在包内：根目录 phone_board.go 的「官方图 id → 我们的图名」映射
// 一直在用同一张表（`all[dataAlias[mapID]]`），updater_bridge.go 用 `var dataAlias =
// updater.DataAlias` 指回这一份，两张表不会分叉。
var DataAlias = map[string]string{
	"factory4_day": "factory", "factory4_night": "night-factory", "bigmap": "customs",
	"rezervbase": "reserve", "laboratory": "the-lab", "labyrinth": "the-labyrinth",
	"tarkovstreets": "streets-of-tarkov", "sandbox": "ground-zero", "sandbox_high": "ground-zero-21",
}

var dataDonor = map[string]string{
	"the-lab-dark": "the-lab", "infected-lab": "the-lab", "infected-factory": "factory",
	"ground-zero-tutorial": "ground-zero", "the-labyrinth": "the-labyrinth",
}

// 官方地图 id -> 我们的地图 id（任务用）
var officialToOurs = map[string]string{
	"factory": "factory4_day", "night-factory": "factory4_night", "customs": "bigmap",
	"reserve": "rezervbase", "the-lab": "laboratory", "the-lab-dark": "the-lab-dark",
	"the-labyrinth": "labyrinth", "streets-of-tarkov": "tarkovstreets",
	"ground-zero": "sandbox", "ground-zero-21": "sandbox_high", "ground-zero-tutorial": "sandbox",
	"woods": "woods", "interchange": "interchange", "shoreline": "shoreline",
	"lighthouse": "lighthouse", "terminal": "terminal", "icebreaker": "icebreaker",
	"laboratory": "laboratory",
}

// TraderNames 是官方商人 id -> 中文名。导出原因同 DataAlias：根目录 questlog.go
// 一直在查这张表（`traderNames[out[i].Trader]`）。
var TraderNames = map[string]string{
	"prapor": "普拉波", "therapist": "医生", "fence": "黑市商人 Fence", "skier": "滑雪者",
	"peacekeeper": "和事佬", "mechanic": "技工", "ragman": "收破烂的", "jaeger": "猎人",
	"lightkeeper": "灯塔看守人", "taran": "塔兰", "radio-station": "广播站",
	"btr-driver": "BTR 司机", "ref": "Ref", "mr-kerman": "克曼先生", "voevoda": "沃耶沃达",
}

const containerBarrel = "5d6d2bb386f774785b07a77a"
const containerBox = "5d6d2b5486f774785c2ba8ea"

// MapProjection 是 u = A*x + B*z + C、v = D*x + E*z + F 的系数顺序（错一个整张图偏移）。
func MapProjection(m mapstate.Map, x, z float64) (float64, float64) {
	return m.A*x + m.B*z + m.C, m.D*x + m.E*z + m.F
}

// InsideBase 判断投影结果是否落在底图范围内（留 8% 余量）。
func InsideBase(u, v float64) bool {
	return u >= -0.08 && u <= 1.08 && v >= -0.08 && v <= 1.08
}

// nearestFloor 是「没有楼层命中区间」时的兜底：取中点离 y 最近的一层。
//
// 跳过 Low == 0 && High == 0 的占位层（与上面区间命中循环同一个判据）：这类楼层
// 只是「这张图有这么一层」的占位，没有真实高度；把它们算进「最近中点」会在
// y 远离所有真实层时选中占位层，前端于是切到一张并不存在的楼层底图。
// 整张图的楼层全是占位层时退回全量遍历 —— 没有真实高度可依时仍要选一层，行为与旧版一致。
func nearestFloor(floors []mapstate.Projection, y float64) mapstate.Projection {
	best, bestDist := floors[0], math.Inf(1)
	real := 0
	for _, f := range floors {
		if f.Low == 0 && f.High == 0 {
			continue
		}
		real++
		if d := math.Abs((f.Low+f.High)/2 - y); d < bestDist {
			best, bestDist = f, d
		}
	}
	if real > 0 {
		return best
	}
	for _, f := range floors {
		if d := math.Abs((f.Low+f.High)/2 - y); d < bestDist {
			best, bestDist = f, d
		}
	}
	return best
}

// PickFloorImage 只取底图文件路径（任务区块用，不含工厂那种 #分组 后缀）。
func PickFloorImage(m mapstate.Map, y float64) string {
	if len(m.Floors) == 0 {
		return m.Image
	}
	for _, f := range m.Floors {
		if f.Low == 0 && f.High == 0 {
			continue
		}
		if f.Low <= y && y < f.High {
			return f.Image
		}
	}
	return nearestFloor(m.Floors, y).Image
}

// PickFloorKey 取「同一张底图上不同楼层」的图层键（楼层号/分组名的拼法见 mapstate.FloorKey）。
func PickFloorKey(m mapstate.Map, y float64) string {
	if len(m.Floors) == 0 {
		return ""
	}
	for _, f := range m.Floors {
		if f.Low == 0 && f.High == 0 {
			continue
		}
		if f.Low <= y && y < f.High {
			return mapstate.FloorKey(f)
		}
	}
	return mapstate.FloorKey(nearestFloor(m.Floors, y))
}

// PickFloorImageAt / PickFloorKeyAt 是 PickFloorImage / PickFloorKey 的「带平面坐标」版本：
// 储备站、街区这种同一 x/z 上叠着 5~6 层的图，只给 y 无法区分「同一栋楼的一楼与二楼」，
// 必须把 x/z 一起交给 m.FloorAt 走楼层标定样本。
//
// 关键是「没有 FloorSamples 就整段退回老函数」，不是「走 FloorAt 再看结果对不对」：
// 老函数有两处 floor(y) 没有的语义 —— 跳过 Low==0&&High==0 的占位层、无命中时用
// nearestFloor 取中点最近的真实层。无样本图必须原样继承这两条，否则就是回归。
func PickFloorImageAt(m mapstate.Map, y, x, z float64) string {
	if len(m.FloorSamples) == 0 {
		return PickFloorImage(m, y)
	}
	return m.FloorAt(y, x, z).Image
}

// PickFloorKeyAt 返回与 PickFloorKey 同构的图层键，不是 Projection.Key 里的裸楼层号。
func PickFloorKeyAt(m mapstate.Map, y, x, z float64) string {
	if len(m.FloorSamples) == 0 {
		return PickFloorKey(m, y)
	}
	// 返回值**必须**是与 PickFloorKey 同构的图层键，不能是 Projection.Key 里的裸楼层号
	// （"1" / "-1"）：F 字段的消费方是前端 `p.f === floorKey`，而 floorKey 由
	// `floorKeyOf(f)` = Image + ("#"+Group) 生成。返回裸编号会让储备站/街区的全部
	// 门、资源、刷怪、任务区块一次性静默消失（不报错，只是图上什么都没有）。
	return mapstate.FloorKey(m.FloorAt(y, x, z))
}

// pointLayers 是「一张图重算出来的七个点图层」。
//
// 抽成独立类型只有一个目的：让点位生成这段逻辑能脱离网络与落盘被单测直接调用。
// 它原来内联在 Run 的循环体里，于是「F 字段该走三维判层」这条只能靠人工读代码守 ——
// 已实测过代价（清单 02：储备站 14/95、街区 3/14 个标定点与玩家定位判层不一致）。
type pointLayers struct {
	Doors    []doorPoint
	Caches   []doorPoint
	Loot     []lootPoint
	Spawns   []spawnPoint
	Switches []namedPoint
	Transits []namedPoint
	Weapons  []namedPoint
}

// buildPointLayers 按一张图的官方点位数据重算七个图层（纯函数：不联网、不落盘）。
//
// **F 字段必须走 PickFloorKeyAt(m, y, x, z)，不许退回 PickFloorKey(m, y)**：
// 储备站/街区同一 x/z 上叠着 6 层，只给高度会与玩家定位（routes_map.go 走 m.FloorAt）
// 判出不同的楼层 —— 点位画在没有它的那一层上，看起来像「这张图没有门」。
// 无 FloorSamples 的图由 PickFloorKeyAt 内部整段退回老函数，行为逐字不变。
func buildPointLayers(m mapstate.Map, src srcMap, keyName func(string) string) pointLayers {
	var out pointLayers
	floorKeyAt := func(p srcPos) string { return PickFloorKeyAt(m, p.Y, p.X, p.Z) }

	for _, l := range src.Locks {
		if l.LockType != "door" || l.Key == "" {
			continue
		}
		u, v := MapProjection(m, l.Position.X, l.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		out.Doors = append(out.Doors, doorPoint{N: keyName(l.Key), U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(l.Position)})
	}
	for _, c := range src.LootContainers {
		u, v := MapProjection(m, c.Position.X, c.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		if c.LootContainer == containerBarrel || c.LootContainer == containerBox {
			name := "埋藏桶"
			if c.LootContainer == containerBox {
				name = "草盖埋藏点"
			}
			out.Caches = append(out.Caches, doorPoint{N: name, U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(c.Position)})
		}
		out.Loot = append(out.Loot, lootPoint{U: roundTo(u, 3), V: roundTo(v, 3), F: floorKeyAt(c.Position)})
	}
	for _, s := range src.Spawns {
		u, v := MapProjection(m, s.Position.X, s.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		kind := "bot"
		if hasString(s.Categories, "boss") {
			kind = "boss"
		} else if hasString(s.Sides, "pmc") || hasString(s.Categories, "botpmc") {
			kind = "pmc"
		} else if hasString(s.Sides, "scav") {
			kind = "scav"
		}
		out.Spawns = append(out.Spawns, spawnPoint{U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(s.Position), T: kind})
	}
	for _, sw := range src.Switches {
		u, v := MapProjection(m, sw.Position.X, sw.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		name := sw.SwitchType
		if name == "" {
			name = "开关"
		}
		out.Switches = append(out.Switches, namedPoint{U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(sw.Position), N: name})
	}
	for _, tr := range src.Transits {
		u, v := MapProjection(m, tr.Position.X, tr.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		out.Transits = append(out.Transits, namedPoint{U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(tr.Position), N: "转移点"})
	}
	for _, w := range src.StationaryWeapons {
		u, v := MapProjection(m, w.Position.X, w.Position.Z)
		if !InsideBase(u, v) {
			continue
		}
		out.Weapons = append(out.Weapons, namedPoint{U: roundTo(u, 4), V: roundTo(v, 4), F: floorKeyAt(w.Position), N: "固定武器"})
	}
	return out
}

// buildTaskZone 重算任务目标的一个区域（纯函数）。Image / Floor 同样必须走三维判层，
// 否则区域框会画在玩家永远不在的那一层，表现为「这个任务在图上没有区域」。
func buildTaskZone(m mapstate.Map, key string, z srcTaskZone) (TaskZoneOut, bool) {
	poly := make([][2]float64, 0, len(z.Outline))
	for _, p := range z.Outline {
		u, v := MapProjection(m, p.X, p.Z)
		poly = append(poly, [2]float64{roundTo(u, 4), roundTo(v, 4)})
	}
	cu, cv := MapProjection(m, z.Position.X, z.Position.Z)
	if !InsideBase(cu, cv) {
		return TaskZoneOut{}, false
	}
	return TaskZoneOut{
		Map:    key,
		Image:  PickFloorImageAt(m, z.Position.Y, z.Position.X, z.Position.Z),
		Floor:  PickFloorKeyAt(m, z.Position.Y, z.Position.X, z.Position.Z),
		Poly:   poly,
		C:      [2]float64{roundTo(cu, 4), roundTo(cv, 4)},
		Top:    z.Top,
		Bottom: z.Bottom,
	}, true
}

// roundTo 按十进制四舍六入五取偶（和 Python 的 round 一致），
// 直接乘 10^n 再取整会受浮点误差影响，末尾 1 位会和旧数据对不上。
func roundTo(v float64, digits int) float64 {
	out, err := strconv.ParseFloat(strconv.FormatFloat(v, 'f', digits, 64), 64)
	if err != nil {
		return v
	}
	return out
}

// 按 key 排序输出 JSON，保证文件内容稳定（Go 的 map 迭代顺序是随机的）。
func marshalByKey[T any](m map[string][]T) ([]byte, error) {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if len(v) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		b.Write(kb)
		b.WriteByte(':')
		vb, err := json.Marshal(m[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// updateMinMaps / updateMinTasks / updateMinItems 是「数据健全性门槛」。
// 实测基线：地图约 20 张、任务约 700 条、中文物品名约 3000 条，门槛取的是它们的零头。
//
// 为什么要这道门槛：/update-data 是**批量覆盖**磁盘上的数据文件。源站返回半份 JSON、
// 换了 schema、或者 CDN 把错误页当 200 返回时，旧版照样重算并落盘，结果是把好好的
// doors.json / tasks.json / items.json 覆盖成空表 —— 页面不报错，只显示「更新完成」，
// 用户要等下一个小版本才发现图上一个点都没有。
const (
	updateMinMaps  = 5
	updateMinTasks = 100
	updateMinItems = 1000
)

// validateUpdatePayloads 是纯函数，便于直接单测：任一数据集不达标就返回明确错误。
// 调用点必须在**任何落盘动作之前**，这样「数据不健全」= 一个文件都不动。
func validateUpdatePayloads(mapsCount, tasksCount, itemsCount int) error {
	if mapsCount < updateMinMaps {
		return fmt.Errorf("数据不健全：地图只有 %d 张（至少 %d 张），这次一个文件都不写", mapsCount, updateMinMaps)
	}
	if tasksCount < updateMinTasks {
		return fmt.Errorf("数据不健全：任务只有 %d 条（至少 %d 条），这次一个文件都不写", tasksCount, updateMinTasks)
	}
	if itemsCount < updateMinItems {
		return fmt.Errorf("数据不健全：物品名只有 %d 条（至少 %d 条），这次一个文件都不写", itemsCount, updateMinItems)
	}
	return nil
}

// pendingDataFile 是一个待落盘的数据文件（名字 + 已经算好的完整内容）。
type pendingDataFile struct {
	name string
	data []byte
}

// dataRename 是 commitDataFiles 前进方向（备份旧版 / 换上新版）唯一的重命名入口。
//
// 做成包级变量只为让单测能把「第 1 个 / 中间 / 最后一个替换失败」稳定复现出来：
// Windows 上没有任何可移植的办法命令某一次 os.Rename 失败（以前用来制造失败的
// 「目标路径是个目录」现在已经在校验阶段就被拦下，见阶段 1）。生产路径永远指向 os.Rename。
// 回滚路径**不走**它 —— 注入的失败必须只影响前进方向，否则回滚本身会被同一个坑挡住。
var dataRename = os.Rename

// onCommitStep 是包内可注入的步骤钩子（生产默认 nil），用于单测模拟「进程在替换
// 第 N 个文件时突然被强杀」：钩子返回错误时 commitDataFiles 直接返回，**不执行内存
// 回滚**，把 .new.* / .bak.* / journal 原样留在磁盘上，随后由 RecoverOnStart 模拟重启恢复。
// stage 取值：journal / backup / replace / manifest。
var onCommitStep func(stage string, index int, name string) error

func commitStep(stage string, index int, name string) error {
	if onCommitStep == nil {
		return nil
	}
	return onCommitStep(stage, index, name)
}

// 数据落盘的临时文件标记：<数据文件>.new.<pid>（暂存的新版）与 <数据文件>.bak.<pid>（换下来的旧版）。
var dataTempMarks = []string{".new.", ".bak."}

// isDataTempName 判断某个文件名是不是落盘过程留下的临时文件（<名字>.json.new.<pid> / .json.bak.<pid>）。
//
// 为什么判得这么死：程序目录里的 *.json 会被当成覆盖层读（loadLayerFile 磁盘优先），
// 真数据文件和临时文件只差几个字符 —— 启动清理多删一个就是用户的真实数据没了。
// 所以要求「前缀以 .json 结尾 + 标记 + 纯数字进程号」三条同时成立。
func isDataTempName(name string) bool {
	for _, mark := range dataTempMarks {
		idx := strings.LastIndex(name, mark)
		if idx <= 0 {
			continue
		}
		stem, pid := name[:idx], name[idx+len(mark):]
		if !strings.HasSuffix(stem, ".json") || pid == "" {
			continue
		}
		digits := true
		for _, r := range pid {
			if r < '0' || r > '9' {
				digits = false
				break
			}
		}
		if digits {
			return true
		}
	}
	return false
}

// CleanStaleDataTemps 清掉上一次更新崩在中间留下的 <数据文件>.new.<pid> / .bak.<pid>，
// 返回删掉的个数。只认 isDataTempName 那套命名，正常数据文件一律不碰。
func CleanStaleDataTemps(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() || !isDataTempName(e.Name()) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
			removed++
		}
	}
	return removed
}

// commitDataFiles 整批事务化落盘：一次更新要换掉 doors/loot/… 十几个文件，
// 要么整批都是新版，要么整批保持旧版 —— 不允许「doors 新的、tasks 还是旧的」。
//
// 为什么不能像以前那样「算一份、写一份」：doors.json 写完了、loot 算到一半出错时，
// 磁盘上是**半旧半新**的两套数据 —— 页面按同一份地图 id 混着读旧门新资源点，
// 点位和楼层都会错，而且这种状态要等下次更新才自愈，中间没有任何报错。
// 光把写阶段做成原子的还不够：逐个 rename 顶掉目标时第 k 个失败，前面已经换掉的那几个
// 同样退不回去，磁盘上照样是半新半旧。所以旧版必须先在磁盘上留一份备份。
//
// 三个阶段：
//  1. 校验 + 暂存：先用 os.Lstat 把全部目标路径检查一遍（目标被目录占着就直接报错中止，
//     绝不把那个目录 rename 走再盖文件上去），再把内容全写进同目录的 <target>.new.<pid>
//     并 Sync() 落盘。这一步失败 → 清掉全部临时文件，目标文件零改动。
//  2. 备份 + 切换：逐个 目标 → <target>.bak.<pid>，再 临时文件 → 目标。
//     备份先于替换，所以整批切换完成前旧版一直留在磁盘上。
//  3. 收尾：全部成功 → 删掉全部备份；任何一步失败 → 逆向回滚已处理的 0..i
//     （放上去的新版删掉、原本不存在的新文件撤回，旧版从 .bak.<pid> 改回来），
//     再清掉所有 .new.<pid> / .bak.<pid>，失败返回后整批保持更新前的旧版。
//
// 残留清理为什么必须做：这些临时文件落在程序目录里，而程序目录里的 *.json 会被
// 当成覆盖层读（loadLayerFile 是磁盘优先），名字再像一点就会有人去手改。
func commitDataFiles(dir string, files []pendingDataFile) error {
	if len(files) == 0 {
		return nil
	}
	pid := strconv.Itoa(os.Getpid())
	n := len(files)
	targets := make([]string, n)
	temps := make([]string, n)
	baks := make([]string, n)
	existed := make([]bool, n)
	journalPath := filepath.Join(dir, dataJournalFile)

	removeTemps := func() {
		for _, tmp := range temps {
			if tmp != "" {
				os.Remove(tmp)
			}
		}
	}

	// 阶段 1：先校验全部目标路径。目标被目录占着时**一个字节都不写**就返回 ——
	// 若是先备份再替换，就是把那个目录 rename 走，用户放错位置的东西会跟着丢。
	for i, f := range files {
		targets[i] = filepath.Join(dir, f.name)
		if info, err := os.Lstat(targets[i]); err == nil && info.IsDir() {
			return fmt.Errorf("%s：目标路径是个目录，不能覆盖（这次一个文件都没动）", f.name)
		}
	}

	// 阶段 1 续：全部写成同目录临时文件并 fsync。
	for i, f := range files {
		temps[i] = targets[i] + ".new." + pid
		handle, err := os.OpenFile(temps[i], os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			removeTemps()
			return fmt.Errorf("%s：%v", f.name, err)
		}
		_, err = handle.Write(f.data)
		if err == nil {
			// fsync：不带它的话「rename 成功但内容还在系统缓存里」，
			// 断电 / 被杀进程时目标文件会变成 0 字节 —— 这正是这次要防的半更新。
			err = handle.Sync()
		}
		if closeErr := handle.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			removeTemps()
			return fmt.Errorf("%s：%v", f.name, err)
		}
	}

	// rollback 把 0..upto 恢复成更新前的样子：删掉换上去的新版（原本不存在的新文件也一起撤回，
	// 不能让失败返回后目录里多出一个「失败的更新其实写成了」的文件），旧版从备份改回去。
	// 用的是 os.Rename 而不是 dataRename：注入的失败只该拦住前进方向。
	rollback := func(upto int) {
		for j := upto; j >= 0; j-- {
			if baks[j] == "" {
				if !existed[j] {
					os.Remove(targets[j])
				}
				continue
			}
			os.Remove(targets[j])
			if err := os.Rename(baks[j], targets[j]); err != nil {
				// 还原不了就**不能删备份**：那是磁盘上仅剩的一份旧数据，留着比删掉好。
				continue
			}
			baks[j] = ""
		}
		removeTemps()
		// 内存回滚成功后这次更新等于没发生：中断日志也一并撤掉，下次启动不再重放。
		os.Remove(journalPath)
	}

	// 阶段 1 续：在替换任何目标文件之前，原子写入中断日志（清单 06）。
	// 记录本批次标识、开始时间与全部待替换文件（含 .new.<pid> / .bak.<pid> 全名、
	// 更新前是否存在、预期新版校验值），进程在阶段 2 任何一处被强杀后都能据此恢复。
	now := time.Now()
	journal := updateJournal{
		ID:      fmt.Sprintf("%s-%d", now.Format("20060102-150405"), os.Getpid()),
		Started: now.Format(time.RFC3339),
		Files:   make([]journalFile, n),
	}
	for i, f := range files {
		_, statErr := os.Lstat(targets[i])
		existed[i] = statErr == nil
		tmpBase := filepath.Base(temps[i])
		journal.Files[i] = journalFile{
			Name:     f.name,
			Temp:     tmpBase,
			New:      tmpBase,
			Bak:      filepath.Base(targets[i]) + ".bak." + pid,
			Existed:  existed[i],
			Checksum: fileStamp(f.data),
		}
	}
	journalData, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		removeTemps()
		return fmt.Errorf("%s：%v", dataJournalFile, err)
	}
	if err := fsutil.WriteFileAtomic(journalPath, journalData); err != nil {
		removeTemps()
		return fmt.Errorf("写 %s 失败：%v", dataJournalFile, err)
	}
	// 钩子返回错误 = 模拟进程在这里突然终止：不跑 rollback、清 temps，原样保留现场。
	if err := commitStep("journal", -1, ""); err != nil {
		return err
	}

	// 阶段 2：逐个「备份旧版 → 换上新版」，任何一步失败立刻逆向回滚。
	for i := range files {
		if info, err := os.Lstat(targets[i]); err == nil {
			if info.IsDir() {
				// 校验之后目标位置被塞了个目录进来：绝不动它，按失败处理并回滚前面的。
				rollback(i - 1)
				return fmt.Errorf("%s：目标路径变成了目录，不能覆盖", files[i].name)
			}
			existed[i] = true
			bak := targets[i] + ".bak." + pid
			if err := dataRename(targets[i], bak); err != nil {
				rollback(i - 1)
				return fmt.Errorf("%s：备份旧版失败（%v），整批已回滚", files[i].name, err)
			}
			baks[i] = bak
		}
		if err := commitStep("backup", i, files[i].name); err != nil {
			return err
		}
		if err := dataRename(temps[i], targets[i]); err != nil {
			// 这一项可能已经备份走了：回滚到 i（含）才能把它还原回旧版。
			rollback(i)
			return fmt.Errorf("%s：替换失败（%v），整批已回滚", files[i].name, err)
		}
		temps[i] = ""
		if err := commitStep("replace", i, files[i].name); err != nil {
			return err
		}
	}

	// 阶段 3：整批都换好了，先写整套版本清单（data-manifest.json），再删备份与中断日志。
	// 顺序不能反：先删日志再写清单时中途被杀，下次启动既没有 journal 可回滚，
	// 也看不到新清单。
	manifest := dataManifest{
		Batch:   journal.ID,
		Updated: time.Now().Format(time.RFC3339),
		Source:  "json.tarkov.dev",
		Files:   make([]manifestFile, 0, n),
	}
	for _, f := range files {
		manifest.Files = append(manifest.Files, manifestFile{
			Name:  f.name,
			Stamp: fileStamp(f.data),
			Size:  int64(len(f.data)),
		})
	}
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("%s：%v", dataManifestFile, err)
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(dir, dataManifestFile), manifestData); err != nil {
		fsutil.LogEvent("data update: 写 %s 失败：%v（中断日志保留，下次启动重放）", dataManifestFile, err)
		return fmt.Errorf("写 %s 失败：%v", dataManifestFile, err)
	}
	for _, bak := range baks {
		if bak != "" {
			os.Remove(bak)
		}
	}
	os.Remove(journalPath)
	if err := commitStep("manifest", -1, ""); err != nil {
		return err
	}
	return nil
}

// RecoverOnStart 在启动时恢复上次中断的数据更新（清单 06）。
//
// 有 data-update-journal.json：按逆序逐项恢复（bak 存在 → 删残留目标并把 bak 改回 target；
// 更新前不存在 → 删掉半成品 target；清掉对应的 .new.<pid>），完成后删 journal 并记日志。
// 没有 journal：清孤立残留 .new.<pid>/.bak.<pid>；若有 data-manifest.json 则核验整套
// 文件齐全且校验值一致，缺失/损坏记入 Warnings 供 /diagnose 读取。
func RecoverOnStart(dir string) RecoveryReport {
	var report RecoveryReport
	if strings.TrimSpace(dir) == "" {
		return report
	}
	journalPath := filepath.Join(dir, dataJournalFile)
	if raw, err := os.ReadFile(journalPath); err == nil {
		var journal updateJournal
		if jerr := json.Unmarshal(raw, &journal); jerr != nil {
			msg := fmt.Sprintf("%s 解析失败：%v", dataJournalFile, jerr)
			report.Warnings = append(report.Warnings, msg)
			fsutil.LogEvent("data recover: %s", msg)
		} else {
			report.Recovered = true
			failed := false
			for i := len(journal.Files) - 1; i >= 0; i-- {
				f := journal.Files[i]
				target := filepath.Join(dir, f.Name)
				bakName := f.Bak
				if bakName == "" {
					bakName = filepath.Base(target) + ".bak." + strconv.Itoa(os.Getpid())
				}
				bak := filepath.Join(dir, bakName)
				if _, statErr := os.Stat(bak); statErr == nil {
					os.Remove(target)
					if rerr := os.Rename(bak, target); rerr != nil {
						failed = true
						msg := fmt.Sprintf("%s 恢复失败：%v", f.Name, rerr)
						report.Warnings = append(report.Warnings, msg)
						fsutil.LogEvent("data recover: %s", msg)
					} else {
						report.Restored = append(report.Restored, f.Name)
					}
				} else if !f.Existed {
					if _, statErr := os.Stat(target); statErr == nil {
						if rerr := os.Remove(target); rerr == nil {
							report.Removed = append(report.Removed, f.Name)
						}
					}
				}
				for _, tmpName := range []string{f.Temp, f.New} {
					if tmpName == "" {
						continue
					}
					tmp := filepath.Join(dir, tmpName)
					if _, statErr := os.Stat(tmp); statErr == nil {
						if rerr := os.Remove(tmp); rerr == nil {
							report.Removed = append(report.Removed, tmpName)
						}
					}
				}
			}
			if !failed {
				if rerr := os.Remove(journalPath); rerr != nil && !os.IsNotExist(rerr) {
					msg := fmt.Sprintf("删除 %s 失败：%v", dataJournalFile, rerr)
					report.Warnings = append(report.Warnings, msg)
					fsutil.LogEvent("data recover: %s", msg)
				}
			}
			fsutil.LogEvent("data recover: 按中断日志 %s 恢复完成（批次 %s，恢复 %d 个文件，清理 %d 个残留，失败=%v）",
				dataJournalFile, journal.ID, len(report.Restored), len(report.Removed), failed)
			return report
		}
	}

	// 没有可用 journal：清理任何孤立残留的临时文件，再核验整套版本清单。
	report.CleanedTemps = CleanStaleDataTemps(dir)
	if report.CleanedTemps > 0 {
		fsutil.LogEvent("data recover: 清掉 %d 个孤立残留的更新临时文件", report.CleanedTemps)
	}
	manifestPath := filepath.Join(dir, dataManifestFile)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return report
	}
	report.ManifestChecked = true
	var manifest dataManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("%s 解析失败：%v", dataManifestFile, err))
		fsutil.LogEvent("data recover: %s 解析失败：%v", dataManifestFile, err)
		return report
	}
	report.ManifestOK = true
	for _, mf := range manifest.Files {
		path := filepath.Join(dir, mf.Name)
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			report.ManifestOK = false
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s 缺失（批次 %s）：%v", mf.Name, manifest.Batch, rerr))
			continue
		}
		if int64(len(data)) != mf.Size || fileStamp(data) != mf.Stamp {
			report.ManifestOK = false
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s 与整套版本清单不一致（批次 %s）", mf.Name, manifest.Batch))
		}
	}
	if len(report.Warnings) > 0 {
		fsutil.LogEvent("data recover: 整套版本清单核验发现 %d 处异常（批次 %s）：%s",
			len(report.Warnings), manifest.Batch, strings.Join(report.Warnings, "；"))
	}
	return report
}

// readOurMaps 读本程序的地图标定：磁盘优先，没有就用 embed 里的 maps.json。
//
// embed 兜底那一路不能直接读 assets：go:embed 只能嵌自己目录及子目录，maps.json 在
// 仓库根目录。根目录 mapstate_bridge.go 的 init() 已经把 embed 里的那份解析进
// mapstate.SetMaps，这里取同一份（拷贝一份只读副本，语义与原来的
// `assets.ReadFile("maps.json")` 完全一致，也不会把共享 map 交出去被改）。
func readOurMaps(dir string) (map[string]mapstate.Map, error) {
	data, err := os.ReadFile(filepath.Join(dir, "maps.json"))
	if err != nil {
		if lib := mapstate.Maps(); len(lib) > 0 {
			out := make(map[string]mapstate.Map, len(lib))
			for k, v := range lib {
				out[k] = v
			}
			return out, nil
		}
		return nil, err
	}
	var maps map[string]mapstate.Map
	if err := json.Unmarshal(data, &maps); err != nil {
		return nil, err
	}
	return maps, nil
}

func prettifyTaskID(t srcTask, id string) string {
	name := strings.TrimSpace(t.NormalizedName)
	if name == "" {
		wiki := strings.TrimRight(t.WikiLink, "/")
		if idx := strings.LastIndex(wiki, "/"); idx >= 0 {
			name = wiki[idx+1:]
		}
	}
	if name == "" || name == id {
		return id
	}
	small := map[string]bool{"of": true, "the": true, "and": true, "in": true, "on": true, "at": true, "to": true, "for": true, "a": true, "an": true, "with": true, "by": true, "part": true}
	acr := map[string]string{"pvp": "PvP", "pve": "PvE", "btr": "BTR", "svd": "SVD", "usec": "USEC", "bear": "BEAR", "nato": "NATO", "ak": "AK", "m4a1": "M4A1", "lmg": "LMG", "hmg": "HMG", "smg": "SMG", "dmr": "DMR"}
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(name))
	out := make([]string, 0, len(words))
	for i, w := range words {
		low := strings.ToLower(w)
		switch {
		case acr[low] != "":
			out = append(out, acr[low])
		case i > 0 && small[low]:
			out = append(out, low)
		case low == w:
			out = append(out, strings.ToUpper(w[:1])+w[1:])
		default:
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// 更新各阶段的进度区间（百分比）。加起来的权重按实测耗时分配：
// 下载占大头（9MB 地图 + 任务数据），重算点位第二，重建清单第三。
// 只在阶段之间给百分比，阶段内部靠字节数细分，这样进度条不会长时间不动。
var (
	updateStageDownloadMaps  = [2]int{0, 30}
	updateStageDownloadItems = [2]int{30, 34}
	updateStageDownloadTasks = [2]int{34, 52}
	updateStageCalibrate     = [2]int{52, 58}
	updateStageRecalc        = [2]int{58, 86}
	updateStageRebuild       = [2]int{86, 97}
)

// stageProgress 返回一个把 0..1 的完成度映射到阶段区间内的回调。
func stageProgress(stage [2]int) func(float64) {
	lo, hi := stage[0], stage[1]
	return func(frac float64) {
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
		setUpdatePercent(lo + int(math.Round(frac*float64(hi-lo))))
	}
}

// byteProgress 把字节数映射成阶段内完成度；没有 Content-Length 时返回 0（只有阶段起点）。
func byteProgress(stage [2]int) func(got, total int64) {
	apply := stageProgress(stage)
	return func(got, total int64) {
		if total <= 0 {
			apply(0)
			return
		}
		apply(float64(got) / float64(total))
	}
}

// Run 拉数据、重新生成全部图层文件。出错就返回错误，这次更新没有落盘任何文件。
func Run(dir string) error {
	// 入口先做启动恢复（清单 06）：有中断日志按日志回滚成一套一致的旧版，
	// 没有日志则清孤立残留 .new.<pid> / .bak.<pid> 并核验整套版本清单。
	// 放在下载之前：早失败早清，且此刻没有任何更新的临时文件在写。
	RecoverOnStart(dir)
	setUpdateStep("下载地图数据（约 9 MB）…")
	stageProgress(updateStageDownloadMaps)(0)
	var mapsPayload srcMapsPayload
	if err := fetchFromP(dataEndpoint, "maps", &mapsPayload, byteProgress(updateStageDownloadMaps)); err != nil {
		return err
	}
	setUpdateStep("下载中文物品名…")
	stageProgress(updateStageDownloadItems)(0)
	var itemsZh srcItemsZh
	if err := fetchFromP(dataEndpoint, "items_zh", &itemsZh, byteProgress(updateStageDownloadItems)); err != nil {
		return err
	}
	setUpdateStep("下载任务数据…")
	stageProgress(updateStageDownloadTasks)(0)
	var tasksPayload srcTasksPayload
	if err := fetchFromP(dataTaskEndpoint, "tasks", &tasksPayload, byteProgress(updateStageDownloadTasks)); err != nil {
		return err
	}
	var tasksZh srcItemsZh
	if err := fetchFromP(dataTaskEndpoint, "tasks_zh", &tasksZh, byteProgress(updateStageDownloadTasks)); err != nil {
		return err
	}
	var tradersPayload srcTradersPayload
	if err := fetchFromP(dataEndpoint, "traders", &tradersPayload, byteProgress(updateStageDownloadTasks)); err != nil {
		return err
	}
	// 门槛放在「所有下载都回来了、任何文件还没动」这个点上：
	// 数据不健全就直接返回，磁盘上什么都不改（一个文件都不写）。
	if err := validateUpdatePayloads(len(mapsPayload.Data.Maps), len(tasksPayload.Data.Tasks), len(itemsZh.Data)); err != nil {
		return err
	}
	setUpdateStep("读取本程序的标定…")
	stageProgress(updateStageCalibrate)(0)
	ours, err := readOurMaps(dir)
	if err != nil {
		return err
	}
	byName := make(map[string]srcMap, len(mapsPayload.Data.Maps))
	for _, m := range mapsPayload.Data.Maps {
		byName[strings.ToLower(m.NormalizedName)] = m
	}
	setUpdateStep("重新计算点位…")
	stageProgress(updateStageRecalc)(0)

	doors := map[string][]doorPoint{}
	loot := map[string][]lootPoint{}
	caches := map[string][]doorPoint{}
	spawns := map[string][]spawnPoint{}
	switches := map[string][]namedPoint{}
	transits := map[string][]namedPoint{}
	weapons := map[string][]namedPoint{}
	infos := map[string]mapInfo{}
	keyNames := map[string][]string{}

	keyName := func(id string) string {
		if name := itemsZh.Data[id+" Name"]; name != "" {
			return name
		}
		return "未知钥匙"
	}

	recalcTotal := len(ours)
	recalcDone := 0
	recalcStep := stageProgress(updateStageRecalc)
	for key, m := range ours {
		recalcDone++
		// 每张图报一次（12 张图，够细也不会刷屏）
		recalcStep(float64(recalcDone) / float64(recalcTotal))
		norm := DataAlias[key]
		if norm == "" {
			norm = key
		}
		norm = strings.ToLower(norm)
		src, ok := byName[norm]
		if !ok {
			if donor := dataDonor[norm]; donor != "" {
				src, ok = byName[donor]
			}
		}
		if !ok {
			continue
		}
		infos[key] = mapInfo{Duration: src.RaidDuration, Players: src.Players, Enemies: len(src.Enemies)}
		// 七个点图层统一由 buildPointLayers 生成（F 字段走三维判层）。
		// 空切片不用自己滤：marshalByKey 只输出 len>0 的键，与旧版落盘结果逐字一致。
		pts := buildPointLayers(m, src, keyName)
		doors[key] = pts.Doors
		caches[key] = pts.Caches
		loot[key] = pts.Loot
		spawns[key] = pts.Spawns
		switches[key] = pts.Switches
		transits[key] = pts.Transits
		weapons[key] = pts.Weapons

		counts := map[string]int{}
		var order []string
		countLock := func(s srcMap) {
			for _, l := range s.Locks {
				if l.LockType != "door" || l.Key == "" {
					continue
				}
				name := keyName(l.Key)
				if counts[name] == 0 {
					order = append(order, name)
				}
				counts[name]++
			}
		}
		countLock(src)
		// 变体图（黑暗实验室、疫区工厂）自己没有门锁数据时，沿用母图的清单。
		if len(order) == 0 {
			if donor := dataDonor[norm]; donor != "" {
				countLock(byName[donor])
			}
		}
		if len(order) > 0 {
			sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
			list := make([]string, 0, len(order))
			for _, name := range order {
				if counts[name] > 1 {
					list = append(list, fmt.Sprintf("%s（%d 处）", name, counts[name]))
				} else {
					list = append(list, name)
				}
			}
			keyNames[key] = list
		}
	}

	// 资源点去重（同一位置同一楼层只留一个）
	for key, rows := range loot {
		seen := map[string]bool{}
		out := rows[:0]
		for _, row := range rows {
			sig := fmt.Sprintf("%.3f|%.3f|%s", row.U, row.V, row.F)
			if seen[sig] {
				continue
			}
			seen[sig] = true
			out = append(out, row)
		}
		loot[key] = out
	}

	setUpdateStep("重建任务与钥匙清单…")
	officialName := make(map[string]string, len(mapsPayload.Data.Maps))
	for id, m := range mapsPayload.Data.Maps {
		officialName[id] = strings.ToLower(m.NormalizedName)
	}
	traderName := func(id string) string {
		if t, ok := tradersPayload.Data[id]; ok {
			nn := strings.ToLower(t.NormalizedName)
			if zh := TraderNames[nn]; zh != "" {
				return zh
			}
			return nn
		}
		return ""
	}
	ourTaskName := map[string]string{}
	tasks := make([]TaskOut, 0, len(tasksPayload.Data.Tasks))
	rebuildStep := stageProgress(updateStageRebuild)
	rebuildTodo := len(tasksPayload.Data.Tasks)*2 + 10 // 每任务两遍 + 10 个落盘文件
	rebuildDone := 0
	rebuildTick := func() {
		rebuildDone++
		rebuildStep(float64(rebuildDone) / float64(rebuildTodo))
	}
	for id := range tasksPayload.Data.Tasks {
		ourTaskName[id] = stripPveSuffix(tasksZh.Data[id+" name"])
		rebuildTick()
	}

	for id, t := range tasksPayload.Data.Tasks {
		rebuildTick()
		objectives := make([]TaskObjOut, 0, len(t.Objectives))
		mapSet := map[string]bool{}
		if key := officialToOurs[officialName[t.Map]]; key != "" {
			if _, ok := ours[key]; ok {
				mapSet[key] = true
			}
		}
		for _, o := range t.Objectives {
			zones := make([]TaskZoneOut, 0, len(o.Zones))
			for _, z := range o.Zones {
				key := officialToOurs[officialName[z.Map]]
				m, ok := ours[key]
				if !ok {
					continue
				}
				if len(z.Outline) < 3 {
					continue
				}
				zone, ok := buildTaskZone(m, key, z)
				if !ok {
					continue
				}
				zones = append(zones, zone)
				mapSet[key] = true
			}
			desc := tasksZh.Data[o.ID]
			if desc == "" {
				desc = o.Description
			}
			objectives = append(objectives, TaskObjOut{Desc: desc, Type: o.Type, Optional: o.Optional, Zones: zones})
		}
		// 不再丢弃「没有地图点位」的任务：用户要看全量任务进度（接没接/完没完），
		// 点位只是地图上的副产品。maps 为空的任务前端照常能勾选、能扫，只是地图上不画点。
		maps := make([]string, 0, len(mapSet))
		for k := range mapSet {
			maps = append(maps, k)
		}
		sort.Strings(maps)
		name := ourTaskName[id]
		if name == "" {
			name = t.Name
		}
		tasks = append(tasks, TaskOut{
			ID: id, Name: name, Trader: traderName(t.Trader), Wiki: t.WikiLink,
			Level: t.MinPlayerLevel, Maps: maps, Objectives: objectives,
		})
	}
	for i := range tasks {
		rebuildTick()
		t := tasksPayload.Data.Tasks[tasks[i].ID]
		var pre []PrereqOut
		for _, r := range t.TaskRequirements {
			if hasString(r.Status, "failed") {
				continue
			}
			pname := ourTaskName[r.Task]
			if pname == "" {
				pname = prettifyTaskID(tasksPayload.Data.Tasks[r.Task], r.Task)
			}
			pre = append(pre, PrereqOut{ID: r.Task, Name: pname})
		}
		tasks[i].Prereq = pre
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		a, b := tasks[i], tasks[j]
		if a.Trader != b.Trader {
			return a.Trader < b.Trader
		}
		ai, _ := numberOrZero(a.Level)
		bi, _ := numberOrZero(b.Level)
		if ai != bi {
			return ai < bi
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})

	// ---- 落盘 ----
	// 先把所有文件都算出来（内存里），交给 commitDataFiles 一次整批事务化落盘：
	// 写阶段或替换阶段任何一步失败都会整批回滚，磁盘上不会留下半旧半新的一套数据。
	writers := []struct {
		name  string
		build func() ([]byte, error)
	}{
		{"doors.json", func() ([]byte, error) { return marshalByKey(doors) }},
		{"loot.json", func() ([]byte, error) { return marshalByKey(loot) }},
		{"caches.json", func() ([]byte, error) { return marshalByKey(caches) }},
		{"spawns.json", func() ([]byte, error) { return marshalByKey(spawns) }},
		{"switches.json", func() ([]byte, error) { return marshalByKey(switches) }},
		{"transits.json", func() ([]byte, error) { return marshalByKey(transits) }},
		{"weapons.json", func() ([]byte, error) { return marshalByKey(weapons) }},
	}
	pending := make([]pendingDataFile, 0, len(writers)+3)
	for _, w := range writers {
		rebuildTick()
		data, err := w.build()
		if err != nil {
			return fmt.Errorf("%s：%v", w.name, err)
		}
		pending = append(pending, pendingDataFile{name: w.name, data: data})
	}
	infoData, err := json.Marshal(infos)
	if err != nil {
		return err
	}
	keysData, err := json.MarshalIndent(keyNames, "", "  ")
	if err != nil {
		return err
	}
	tasksData, err := json.Marshal(TasksFile{Updated: time.Now().Format("2006-01-02"), Tasks: tasks})
	if err != nil {
		return err
	}
	pending = append(pending,
		pendingDataFile{name: "mapinfo.json", data: infoData},
		pendingDataFile{name: "keys.json", data: keysData},
		pendingDataFile{name: "tasks.json", data: tasksData},
	)
	if err := commitDataFiles(dir, pending); err != nil {
		return err
	}

	addUpdateMsg(fmt.Sprintf("钥匙门 %d 个 · 资源点 %d 个 · 彩蛋点 %d 个", sumLen(doors), sumLen(loot), sumLen(caches)))
	addUpdateMsg(fmt.Sprintf("出生点 %d 个 · 开关 %d 个 · 转移点 %d 个 · 固定武器 %d 个", sumLen(spawns), sumLen(switches), sumLen(transits), sumLen(weapons)))
	addUpdateMsg(fmt.Sprintf("钥匙清单 %d 张图 · 任务 %d 条", len(keyNames), len(tasks)))
	setUpdatePercent(100)
	return nil
}

func sumLen[T any](m map[string][]T) int {
	total := 0
	for _, v := range m {
		total += len(v)
	}
	return total
}

// stripPveSuffix 去掉官方 PVE 数据集里加在任务名后的「（PVE）」。
//
// pve 源的 tasks_zh 名字长这样：「赚点快钱 - 1（PVE）」「天降大礼（PVE）」。
// 我们只在 PVE 里跑，后缀没有信息量，留着会污染扫任务匹配
// （扫任务容差按字数算，多 5 个字直接改变容差档）和手机面板上的显示宽度。
// 只删末尾的「（PVE）」，中间的不动 —— 「天降大礼 [PVP ZONE]」这类在 pve 源里已不存在。
func stripPveSuffix(name string) string {
	name = strings.TrimSpace(name)
	for _, suf := range []string{"（PVE）", "(PVE)", "［PVE］", "[PVE]"} {
		if strings.HasSuffix(name, suf) {
			return strings.TrimSpace(strings.TrimSuffix(name, suf))
		}
	}
	return name
}

func numberOrZero(v any) (float64, bool) {
	if f, ok := v.(float64); ok {
		return f, true
	}
	return 0, false
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
