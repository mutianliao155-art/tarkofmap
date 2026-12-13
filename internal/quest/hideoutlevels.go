package quest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"tarkovmap/internal/fsutil"
)

// 藏身处已建等级。
//
// 为什么要有这个：items.json 的 hideout 表里，一个物品的需求是「1 级要 10 件、2 级要 15 件…」
// 逐级累加的。全算上是「通关要多少」（电线 124 件），但玩家通常只建到某一级，
// 那个数对他没意义 —— 他要的是「我这一级还差几件」。
//
// 存在 hideout-levels.json，和 layers.json 一样是磁盘优先、程序自己读写：
//
//	{"武器架":3,"医疗站":2}
//
// 语义（刻意选严格的那一种，因为猜错方向会让人白捡垃圾）：
//   - 文件不存在 / 空对象 → **不过滤**，照旧显示全量（老行为，用户没设过就保持不变）。
//   - 文件里有内容 → 只保留 `级 <= 已建级` 的需求；**没列出来的设施当成 0 级（还没盖）**，
//     不参与统计。想算某个设施就在界面上把它设成实际等级。
//
// 迁移说明（T09a）：本文件原在根目录 hideoutlevels.go。目录来源改成 AppDir()
// （根包注入 func() string { return exeFolder }），落盘改走 fsutil.WriteFileAtomic ——
// 与迁移前 writeFileAtomic 是同一份实现，原子性/唯一临时文件名/重试语义一字未改。
var hideoutLevelStore struct {
	sync.RWMutex
	once   bool
	levels map[string]int
}

func hideoutLevelsPath() string {
	dir := AppDir()
	if dir == "" {
		return "hideout-levels.json"
	}
	return filepath.Join(dir, "hideout-levels.json")
}

// LoadHideoutLevels 读磁盘（只读一次），返回副本，调用方随便改。
func LoadHideoutLevels() map[string]int {
	hideoutLevelStore.RLock()
	if hideoutLevelStore.once {
		out := cloneLevels(hideoutLevelStore.levels)
		hideoutLevelStore.RUnlock()
		return out
	}
	hideoutLevelStore.RUnlock()

	hideoutLevelStore.Lock()
	defer hideoutLevelStore.Unlock()
	if !hideoutLevelStore.once {
		hideoutLevelStore.once = true
		hideoutLevelStore.levels = map[string]int{}
		if data, err := os.ReadFile(hideoutLevelsPath()); err == nil && json.Valid(data) {
			var stored map[string]int
			if json.Unmarshal(data, &stored) == nil {
				hideoutLevelStore.levels = sanitizeLevels(stored)
			}
		}
	}
	return cloneLevels(hideoutLevelStore.levels)
}

// SaveHideoutLevels 落盘并换掉内存副本。空 map 也写（写 `{}` = 回到不过滤）。
func SaveHideoutLevels(in map[string]int) error {
	clean := sanitizeLevels(in)
	data, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	// 走 fsutil.WriteFileAtomic：这个文件也是启动时直接读的，半截 JSON 会被当成
	// 「用户没设过等级」→ 界面悄悄回到全量过滤，看着像设置没保存上。
	if err := fsutil.WriteFileAtomic(hideoutLevelsPath(), data); err != nil {
		return err
	}
	hideoutLevelStore.Lock()
	hideoutLevelStore.once = true
	hideoutLevelStore.levels = clean
	hideoutLevelStore.Unlock()
	logEvent("hideout levels: %d 个设施设了等级", len(clean))
	return nil
}

// ResetHideoutLevels 清掉进程内的等级副本（下次 LoadHideoutLevels 重新读盘）。
//
// 为什么要有：以前根目录单测直接摸 hideoutLevelStore.once/levels 来「清缓存」，
// 跨包之后那样写不了；这里把「清缓存」收成一处，语义与直接赋值逐字一致
// （once=false + levels=nil → 下一次调用重读磁盘）。只为测试与排障存在。
func ResetHideoutLevels() {
	hideoutLevelStore.Lock()
	hideoutLevelStore.once = false
	hideoutLevelStore.levels = nil
	hideoutLevelStore.Unlock()
}

// HideoutFilterOn 表示用户设过等级（要过滤）。空 map = 不过滤。
func HideoutFilterOn(levels map[string]int) bool { return len(levels) > 0 }

// BuiltLevel 返回某设施已建等级；没设过就是 0。
func BuiltLevel(levels map[string]int, station string) int {
	return levels[strings.TrimSpace(station)]
}

// FilterHideoutNeeds 只留下「已经建到的那几级」的需求。
// levels 为空时原样返回（不过滤），保持老行为。
func FilterHideoutNeeds(needs []HideoutNeed, levels map[string]int) []HideoutNeed {
	if len(needs) == 0 || !HideoutFilterOn(levels) {
		return needs
	}
	out := make([]HideoutNeed, 0, len(needs))
	for _, h := range needs {
		if h.Lv <= BuiltLevel(levels, h.ST) {
			out = append(out, h)
		}
	}
	return out
}

func cloneLevels(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// sanitizeLevels 去掉空名字、负数和超过 6 的等级（藏身处最高 6 级）。
func sanitizeLevels(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		name := strings.TrimSpace(k)
		if name == "" || v <= 0 {
			continue
		}
		if v > 6 {
			v = 6
		}
		out[name] = v
	}
	return out
}

// HideoutStations 列出数据里出现过的全部设施名（给界面画设置项）。
// 从 items.json 的 hideout 表反推，不写死 —— 以后加了设施自动出现。
func HideoutStations() []string {
	// 走 AppDir() 而不是 "."：加载器是「磁盘优先、embed 兜底」，而 "." 是**进程当前工作目录**，
	// 从快捷方式/计划任务/别的目录启动时它根本不是程序目录 —— 那样连磁盘覆盖层都读不到，
	// 只能吃 embed 里的旧数据。exeFolder 在 main.go 设好，测试里由各测试自己临时改。
	house := LoadItemNeeds(AppDir())
	if house == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, list := range house.HouseRaw {
		for _, h := range list {
			if h.ST != "" {
				seen[h.ST] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// HideoutLine 把一条需求拼成物价页用的那句「武器架 2 级 ×10」。
// 和 itemneeds.go 建索引时的拼法必须逐字一致，否则同一个物品在两个页面显示不同。
func HideoutLine(h HideoutNeed) string {
	line := h.ST + " " + strconv.Itoa(h.Lv) + " 级"
	if h.Qty > 1 {
		line += " ×" + strconv.Itoa(h.Qty)
	}
	return line
}

// ApplyHideoutLevels 按已建等级重算物价页的画像（只动藏身处那两块 + 评分）。
// levels 为空时原样返回。返回的是新切片，不改索引里的那份。
func ApplyHideoutLevels(rows []ItemNeedRow, levels map[string]int) []ItemNeedRow {
	if !HideoutFilterOn(levels) || len(rows) == 0 {
		return rows
	}
	house := LoadItemNeeds(AppDir())
	out := make([]ItemNeedRow, 0, len(rows))
	for _, row := range rows {
		kept := FilterHideoutNeeds(house.HideoutOf(row.ID), levels)
		if len(kept) == 0 {
			// 这个物品的需求全在还没盖的等级上 —— 从「有用」里摘掉，
			// 但别的用处（任务/兑换/制造）还在的话要留着。
			if len(row.Task) == 0 && len(row.Barter) == 0 && len(row.Craft) == 0 && len(row.UsedIn) == 0 {
				continue
			}
			row.Hideout, row.HouseTask, row.Score = nil, nil, len(row.Task)*2+len(row.Barter)+len(row.Craft)+len(row.UsedIn)
			out = append(out, row)
			continue
		}
		lines := make([]string, 0, len(kept))
		for _, h := range kept {
			lines = append(lines, HideoutLine(h))
		}
		row.Hideout = lines
		row.Score = len(row.Task)*2 + len(lines) + len(row.Barter) + len(row.Craft) + len(row.UsedIn)
		out = append(out, row)
	}
	return out
}

// HideoutLevelView 是 /hideout-levels 的返回体。
type HideoutLevelView struct {
	// Stations 是全部设施名（数据里出现过的），前端照它画行。
	Stations []string `json:"stations"`
	// Levels 是用户设过的，没设的不会出现在这里。
	Levels map[string]int `json:"levels"`
	// Filtering 表示现在是否在按等级过滤（Levels 非空才是）。
	Filtering bool `json:"filtering"`
}
