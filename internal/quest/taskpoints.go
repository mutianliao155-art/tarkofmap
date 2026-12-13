package quest

import (
	"encoding/json"
	"sort"
	"sync"
)

// 任务点位合并库：把两份来源的任务目标点合成一份 task-points.json。
//
// 为什么要合并（实测数据，不是拍脑袋）：
//   - 我们自己的点位在 task-steps.json 的 maps 里（536 点 / 13 图），来自 tarkov.dev 的
//     objectives.zones —— 有区域多边形（p），但**没有楼层**（zones 里的 top/bottom 是
//     命中框高度，不是楼层号）。
//   - 另一份现成数据 yx-taskpoints.json（818 点 / 12 图）有楼层（fl 字段全覆盖），
//     但只有单点没有区域，且混着 PVE/PVP 赛季变体任务。
//   - 同一任务在两边的位置中位偏差 33.7‰、p75 56.9‰，只有 5% 落在 5‰ 内 ——
//     **按坐标硬合会造出两边都不认的中间点**，所以只做同源去重，跨源各自保留，
//     楼层用「同图同任务 25‰ 内最近的那个」借过来（生成期算好，运行期不猜）。
//
// 生成脚本：tools/gen_point_merge.py（改了任一份源数据都要重跑）。
// 运行期只读这份 task-points.json，磁盘优先、embed 兜底，可热替换。
//
// 迁移说明（T09a）：本文件原在根目录 taskpoints.go。方法名改成导出（BuildIndex / Count /
// PointsOn / PointsOf / TaskPointName / Info），运行期索引字段仍留在包内 ——
// 根目录只通过方法读它，指针直连 Maps 的热替换契约不变。
type TaskPoints struct {
	Updated string                             `json:"updated"`
	Maps    map[string][]TaskPoint             `json:"maps"`
	Tasks   map[string]string                  `json:"tasks"`
	byMap   map[string][]*TaskPoint            // 运行期索引：图 id → 点（指针，渲染时读字段）
	byTask  map[string]map[string][]*TaskPoint // 任务 id → 图 id → 点
	taskIDs []string
	stamp   string
}

// TaskPoint 是 task-points.json 里的一个点。字段名极短（文件要嵌进二进制，2 万多个点）。
//
//	s  来源位：1=我们自己的 zone、2=另一份现成数据。同源重复已合并，跨源不合并。
//	f  楼层字符串（"1" / "-1" / ""）。我们的点原本没有，生成期从隔壁借来。
//	i  步骤序号（只对我们那份有意义）。
//	it 这一步涉及的物品 id（从目标描述里认出物品名反查，供前端点一下跳物价页）。
type TaskPoint struct {
	Task  string      `json:"t"`
	U     float64     `json:"u"`
	V     float64     `json:"v"`
	Floor string      `json:"f,omitempty"`
	Desc  string      `json:"d,omitempty"`
	Src   int         `json:"s,omitempty"`
	Step  int         `json:"i,omitempty"`
	Poly  [][]float64 `json:"p,omitempty"`
	Type  string      `json:"ty,omitempty"`
	Opt   bool        `json:"o,omitempty"`
	Items []string    `json:"it,omitempty"`
	// Guide 是悬停卡片里那张攻略图（`guide-images/` 下的文件名），
	// Seq/SeqAll 是「本图第几个点 / 本图共几个点」。v1.1.71 合并时漏了这三个字段，
	// 表现是悬停只剩文字、没有图 —— 前端 stepTipShow 读 p.g / p.k / p.tt。
	Guide  string `json:"g,omitempty"`
	Seq    int    `json:"k,omitempty"`
	SeqAll int    `json:"tt,omitempty"`
}

var taskPointStore struct {
	sync.Mutex
	data  *TaskPoints
	stamp string
}

// LoadTaskPoints 读 task-points.json（磁盘优先、embed 兜底），按 mtime+size 判缓存。
func LoadTaskPoints() *TaskPoints {
	raw := loadLayerFile(AppDir(), "task-points.json")
	if len(raw) == 0 {
		return &TaskPoints{}
	}
	stamp := sourceStamp(raw)
	taskPointStore.Lock()
	defer taskPointStore.Unlock()
	if taskPointStore.data != nil && taskPointStore.stamp == stamp {
		return taskPointStore.data
	}
	// task-points.json 里的 maps/tasks 都是对象，但字段名是 t/d/f 这种缩写，
	// 用宽松解（decodeObjectLenient）先转成 map 再逐条解，避免一处字段类型不对整份报废。
	var envelope struct {
		Updated string          `json:"updated"`
		Maps    json.RawMessage `json:"maps"`
		Tasks   json.RawMessage `json:"tasks"`
	}
	tp := &TaskPoints{}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		logEvent("task points: 解析失败: %v", err)
		return &TaskPoints{}
	}
	tp.Updated = envelope.Updated
	tp.Maps = map[string][]TaskPoint{}
	tp.Tasks = map[string]string{}
	if err := json.Unmarshal(envelope.Maps, &tp.Maps); err != nil {
		logEvent("task points: maps 解析失败: %v", err)
	}
	if err := json.Unmarshal(envelope.Tasks, &tp.Tasks); err != nil {
		logEvent("task points: tasks 解析失败: %v", err)
	}
	tp.BuildIndex()
	taskPointStore.data, taskPointStore.stamp = tp, stamp
	logEvent("task points: %d 图 / %d 任务 / %d 点（更新于 %s）",
		len(tp.Maps), len(tp.Tasks), tp.Count(), tp.Updated)
	return tp
}

// BuildIndex 建两张运行期索引。每次重载都会重建，指针指向 Maps 里的元素本身，
// 所以前端拿到的 u/v/p 直接就是最新数据（热替换不用重启）。
func (tp *TaskPoints) BuildIndex() {
	if tp == nil {
		return
	}
	tp.byMap = map[string][]*TaskPoint{}
	tp.byTask = map[string]map[string][]*TaskPoint{}
	tp.taskIDs = tp.taskIDs[:0]
	seen := map[string]bool{}
	for mp, arr := range tp.Maps {
		for i := range arr {
			p := &tp.Maps[mp][i]
			tp.byMap[mp] = append(tp.byMap[mp], p)
			if tp.byTask[p.Task] == nil {
				tp.byTask[p.Task] = map[string][]*TaskPoint{}
			}
			tp.byTask[p.Task][mp] = append(tp.byTask[p.Task][mp], p)
			if !seen[p.Task] {
				seen[p.Task] = true
				tp.taskIDs = append(tp.taskIDs, p.Task)
			}
		}
	}
	sort.Strings(tp.taskIDs)
	for mp := range tp.byMap {
		arr := tp.byMap[mp]
		sort.SliceStable(arr, func(i, j int) bool {
			if arr[i].Task != arr[j].Task {
				return arr[i].Task < arr[j].Task
			}
			if arr[i].Floor != arr[j].Floor {
				return arr[i].Floor < arr[j].Floor
			}
			return arr[i].Step < arr[j].Step
		})
	}
}

// Count 数一遍全部点位。
func (tp *TaskPoints) Count() int {
	if tp == nil {
		return 0
	}
	n := 0
	for _, arr := range tp.Maps {
		n += len(arr)
	}
	return n
}

// PointsOn 返回某张图上的全部点位（按 任务 → 楼层 → 步骤 排好序）。
func (tp *TaskPoints) PointsOn(mapID string) []*TaskPoint {
	if tp == nil {
		return nil
	}
	return tp.byMap[mapID]
}

// PointsOf 返回某个任务在某张图上的点位；mapID 传空表示不限图。
func (tp *TaskPoints) PointsOf(taskID, mapID string) []*TaskPoint {
	if tp == nil || taskID == "" {
		return nil
	}
	byMap := tp.byTask[taskID]
	if mapID != "" {
		return byMap[mapID]
	}
	out := []*TaskPoint{}
	keys := make([]string, 0, len(byMap))
	for mp := range byMap {
		keys = append(keys, mp)
	}
	sort.Strings(keys)
	for _, mp := range keys {
		out = append(out, byMap[mp]...)
	}
	return out
}

// TaskPointName 取任务名（合并库里存了一份，任务库读不到时也不会显示光秃秃的 id）。
func (tp *TaskPoints) TaskPointName(taskID string) string {
	if tp != nil && tp.Tasks != nil {
		if n := tp.Tasks[taskID]; n != "" {
			return n
		}
	}
	return taskID
}

// TaskPointsInfo 给 /task-points 用的元信息（不把 2 万多个点全吐出去）。
type TaskPointsInfo struct {
	Updated string         `json:"updated"`
	Count   int            `json:"count"`
	Maps    map[string]int `json:"maps"`
}

// Info 算 /task-points 的元信息。空库也返回空 map 而不是 nil（前端不用额外判空）。
func (tp *TaskPoints) Info() TaskPointsInfo {
	out := TaskPointsInfo{Updated: tp.Updated, Maps: map[string]int{}}
	for mp, arr := range tp.Maps {
		out.Maps[mp] = len(arr)
		out.Count += len(arr)
	}
	return out
}

// TaskIDs 是本图任务 id 的去重升序表（单测靠它验重建幂等）。
func (tp *TaskPoints) TaskIDs() []string {
	if tp == nil {
		return nil
	}
	return tp.taskIDs
}
