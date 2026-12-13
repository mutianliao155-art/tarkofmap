package main

// mapstate_bridge.go 是 internal/mapstate 与根目录之间的唯一接缝。
//
// 迁移原则是「零签名破坏」：地图投影、楼层判层、战局日志解析、截图坐标解析、
// 跟随状态机与手动选图/选层这 6 组东西的实现都进了子包，但根目录其余文件
// （update.go / autoshot.go / phone_board.go / taskscan_all.go / questlog.go …）
// 仍然照旧调用 parse / latest / floorKey / detectRaid / follow.observe 这些名字。
//
// 这里只做三件事：
//   1. init() 把 embed 里的 maps.json 注入子包（go:embed 只能嵌自己目录及子目录，
//      maps.json 在仓库根目录，所以只能由根包读出来交给它），并把 exeFolder
//      的取法交进去 —— last-map.json 必须落在 exe 同级目录；
//   2. 类型别名：Projection / Map / Position / raid / shotFile / followStep …
//      让调用点的类型声明一个字都不用改；
//   3. 薄转发函数与常量，签名与迁移前逐字一致。

import (
	"time"

	"tarkovmap/internal/mapstate"
)

// maps 是整包共用的地图库。值由 init() 从 embed 的 maps.json 解析而来，
// 与 mapstate.Maps() 返回的是**同一个 map**（map 是引用类型）：测试往
// maps[id] 里塞探针图，子包的 CanonicalMapID 立刻也能看见。
var maps map[string]Map

func init() {
	raw, err := assets.ReadFile("maps.json")
	if err != nil {
		panic(err)
	}
	loaded, err := mapstate.LoadMapsJSON(raw)
	if err != nil {
		panic(err)
	}
	maps = loaded
	mapstate.SetMaps(loaded)
	mapstate.SetAppDirProvider(func() string { return exeFolder })
}

type (
	Projection  = mapstate.Projection
	FloorSample = mapstate.FloorSample
	Map         = mapstate.Map

	Position = mapstate.Position

	raid = mapstate.Raid

	shotFile = mapstate.ShotFile

	followStep    = mapstate.FollowStep
	followMachine = mapstate.FollowMachine
)

// 战局阶段与跟随步进：名字保持迁移前的小写写法，调用点零改动。
const (
	phaseMenu    = mapstate.PhaseMenu
	phaseLoading = mapstate.PhaseLoading
	phaseRaid    = mapstate.PhaseRaid

	followIdle   = mapstate.FollowIdle
	followPress  = mapstate.FollowPress
	followDisarm = mapstate.FollowDisarm
)

// follow 是跟随状态机的包级实例。子包的 FollowMachine 把方法导出了
// （Reset / Observe / Snapshot），但根目录的 autoshot.go、routes_system.go
// 还在调老名字，这里用同签名薄桥接把它们接上，不做两份状态。
type followShim struct{ *mapstate.FollowMachine }

func (f followShim) reset() { f.Reset() }

func (f followShim) observe(files []shotFile, now time.Time, interval time.Duration, canPress bool) followStep {
	return f.Observe(files, now, interval, canPress)
}

func (f followShim) snapshot() (bool, int, string) { return f.Snapshot() }

var follow = followShim{&mapstate.DefaultFollow}

// floorKey 是「同一张底图上不同楼层」的唯一标识，规则实现在 mapstate.FloorKey
// （Image + "#key=" + Key + "#" + Group，必须与 web/app.js 的 floorKeyOf 逐字符同构）。
func floorKey(p Projection) string { return mapstate.FloorKey(p) }

// normalizeSide / presetMapID / canonicalMapID / unixMilli：纯函数转发。
func normalizeSide(raw string) string  { return mapstate.NormalizeSide(raw) }
func presetMapID(raw string) string    { return mapstate.PresetMapID(raw) }
func canonicalMapID(raw string) string { return mapstate.CanonicalMapID(raw) }
func unixMilli(t time.Time) int64      { return mapstate.UnixMilli(t) }

// 战局日志：detectRaid 是根目录唯一的读取入口（/position、/autoshot、手机面板都用它）。
func detectRaid(root string) (raid, error)  { return mapstate.DetectRaid(root) }
func logsFolder(dir string) (string, error) { return mapstate.LogsFolder(dir) }

// logDirTime 解析 EFT 会话目录名（log_2026.11.30_23-13-06_…），questlog.go 用它过滤目录。
func logDirTime(name string) (time.Time, bool) { return mapstate.LogDirTime(name) }

// 截图坐标解析与最新一张扫描。
func shotHasCoords(name string) bool { return mapstate.ShotHasCoords(name) }

func parse(name string, m Map) *Position { return mapstate.ParsePosition(name, m) }

func latest(folder string, m Map, since time.Time) (*Position, error) {
	return mapstate.Latest(folder, m, since)
}

func latestWithTime(folder string, m Map, since time.Time) (*Position, time.Time, error) {
	return mapstate.LatestWithTime(folder, m, since)
}

// newestShotFile 返回目录里最新的 PNG 与是否找到（/tasks-selected 与全扫都用它）。
func newestShotFile(dir string) (shotFile, bool) {
	files, err := listShotFiles(dir)
	if err != nil || len(files) == 0 {
		return shotFile{}, false
	}
	return files[len(files)-1], true
}

// 上一局识别到的图与手动选图：状态在 mapstate.DefaultManager 里，这里只转发。
func rememberedMap() (string, string) { return mapstate.DefaultManager.RememberedMap() }

func rememberMap(id, raidID string) { mapstate.DefaultManager.RememberMap(id, raidID) }

func pickedMap(activeRaid string) string { return mapstate.DefaultManager.PickedMap(activeRaid) }
