package quest

// 「这件东西必须**战局中找到**（FIR，found in raid）才算数」的判定表。
//
// 为什么要单独一张表：`items.json` 的 `q` 只有 `{t(任务), c(数量), o(可选), n(任务名)}`，
// **没有 FIR 标记**（实测 2218 条一条都没有）；`task-guides.json` 的 686 条 goal 里
// 只有 13 条文字提到「战局中找到」。于是「这玩意要不要留」在 FIR 任务上是判错的 ——
// 买来的 Salewa 交不了「急救措施」，但页面上和带出来的一模一样。
//
// 数据来源：`json.tarkov.dev/{regular,pve}/tasks` 的 `objectives[]`，
// 只有 giveItem / findItem / plantItem / sellItem 四种目标带 `foundInRaid` 字段
// （实测 regular 506 任务：这类目标 583 条、其中 350 条为 true）。
// 生成脚本：一次性拉两个模式，取 foundInRaid===true 的 (任务 id, 物品 id) 对，
// 只保留本地任务库里存在的任务，落成 `task-fir.json`（约 30KB，1007 对 / 86 个任务）。
//
// 取舍：`pve` 与 `regular` 的 FIR 集合取**并集**。两个模式的任务需求几乎一致，
// 并集最多让某个物品多出一句「需战局中找到」，不会漏掉真的需要的（宁可多说，不可漏说）。
//
// 读不到 / 文件坏了就整表为空 → 判据退化成「不知道」，前端不显示 FIR 标，不影响其它功能。
//
// 迁移说明（T09a）：本文件原在根目录 taskfir.go。taskFIRStore 仍留在本包（未导出），
// 根目录只通过 NeedFIR / FIRForItem / FIRTaskNames / FIRStats 这几个函数看结果。

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

type TaskFIRFile struct {
	Updated string              `json:"updated"`
	Source  string              `json:"source"`
	Pairs   map[string][]string `json:"pairs"` // 任务 id → 需要「战局中找到」的物品 id
}

// taskFIRStore 是 FIR 判定表的缓存。以前是 sync.Once（一张表用一整局），
// 现在按 task-fir.json + tasks.json 的组合 sourceStamp 判重：/update-data 换掉数据后
// 立刻跟上，不用重启 exe（不然新任务永远拿不到 FIR 标）。
var taskFIRStore struct {
	sync.Mutex
	// byTask 是原始形状（任务 → 物品集合），查「这个任务里这件要不要 FIR」用它。
	byTask map[string]map[string]bool
	// byItem 是反过来的（物品 → 任务名列表），物价页/物品详情用它直接显示。
	byItem map[string][]string
	tasks  int
	pairs  int
	stamp  string
}

// LoadTaskFIR 建索引；源文件变了就重建。
func LoadTaskFIR() {
	dir := AppDir()
	firRaw := loadLayerFile(dir, "task-fir.json")
	// 任务名要从 tasks.json 翻（表里只存 id），所以那份也算进指纹。
	taskRaw := loadTasks(dir)
	stamp := sourceStamp(firRaw) + "|" + sourceStamp(taskRaw)
	taskFIRStore.Lock()
	defer taskFIRStore.Unlock()
	if taskFIRStore.byTask != nil && taskFIRStore.stamp == stamp {
		return
	}
	buildTaskFIR(stamp)
}

// buildTaskFIR 真正干活。**调用方必须持有 taskFIRStore 的锁**。
func buildTaskFIR(stamp string) {
	dir := AppDir()
	byTask := map[string]map[string]bool{}
	byItem := map[string][]string{}
	tasks, pairs := 0, 0

	raw := loadLayerFile(dir, "task-fir.json")
	var f TaskFIRFile
	if err := json.Unmarshal(raw, &f); err == nil && len(f.Pairs) > 0 {
		// 任务名要靠 tasks.json 翻：表里只存 id，名字一处维护，改任务库不会不同步。
		names := taskNamesByID()
		for tid, items := range f.Pairs {
			if byTask[tid] == nil {
				byTask[tid] = map[string]bool{}
			}
			label := strings.TrimSpace(names[tid])
			if label == "" {
				label = "任务 " + tid
			}
			got := 0
			for _, iid := range items {
				if iid == "" || byTask[tid][iid] {
					continue
				}
				byTask[tid][iid] = true
				got++
			}
			if got > 0 {
				tasks++
				pairs += got
				for iid := range byTask[tid] {
					byItem[iid] = append(byItem[iid], label)
				}
			}
		}
	} else if len(raw) > 0 && string(raw) != "{}" {
		logEvent("task fir: task-fir.json 解析失败（%d 字节），FIR 标记不可用", len(raw))
	}

	for iid := range byItem {
		list := byItem[iid]
		sort.Strings(list)
		// 同一物品被多个任务要，名字去重后按长度降序 —— 前端只用前两条，先给信息量大的。
		seen := map[string]bool{}
		out := list[:0]
		for _, n := range list {
			if seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
		sort.SliceStable(out, func(i, j int) bool {
			if len(out[i]) != len(out[j]) {
				return len(out[i]) > len(out[j])
			}
			return out[i] < out[j]
		})
		byItem[iid] = out
	}

	taskFIRStore.byTask = byTask
	taskFIRStore.byItem = byItem
	taskFIRStore.tasks = tasks
	taskFIRStore.pairs = pairs
	taskFIRStore.stamp = stamp
	if tasks > 0 {
		logEvent("task fir: %d 个任务 / %d 条 (任务,物品) 要求战局中找到", tasks, pairs)
	}
}

// NeedFIR 报告「这个任务的这件东西是不是必须战局中找到」。
func NeedFIR(taskID, itemID string) bool {
	LoadTaskFIR()
	if taskID == "" || itemID == "" {
		return false
	}
	taskFIRStore.Lock()
	defer taskFIRStore.Unlock()
	return taskFIRStore.byTask[taskID][itemID]
}

// FIRForItem 是 /task-fir?item= 用的只读查询：这件东西要不要 FIR、哪些任务要。
//
// 没有任务要的时候返回 nil（不是空切片）：接口原来的 JSON 是 `"tasks":null`，
// 换成 `[]` 会改掉 /task-fir 的返回形状（前端对 null 与 [] 的处理不一定一样）。
func FIRForItem(itemID string) (bool, []string) {
	LoadTaskFIR()
	taskFIRStore.Lock()
	defer taskFIRStore.Unlock()
	list := taskFIRStore.byItem[itemID]
	if len(list) == 0 {
		return false, nil
	}
	return true, append([]string(nil), list...)
}

// FIRStats 是 /task-fir 不带 item 时的元信息（几个任务 / 几对 / 几件东西）。
func FIRStats() (tasks, pairs, items int) {
	LoadTaskFIR()
	taskFIRStore.Lock()
	defer taskFIRStore.Unlock()
	return taskFIRStore.tasks, taskFIRStore.pairs, len(taskFIRStore.byItem)
}

// FIRTaskNames 返回「要求战局中找到这件东西」的任务名（最多 n 条），物价页/物品详情用。
func FIRTaskNames(itemID string, n int) []string {
	LoadTaskFIR()
	taskFIRStore.Lock()
	defer taskFIRStore.Unlock()
	list := taskFIRStore.byItem[itemID]
	if len(list) == 0 {
		return nil
	}
	if n > 0 && len(list) > n {
		return append([]string(nil), list[:n]...)
	}
	return append([]string(nil), list...)
}

// taskNamesByID 从 tasks.json 拿 id → 名字。loadTasks 内部按 mtime/size 缓存，不用自己管。
func taskNamesByID() map[string]string {
	out := map[string]string{}
	var doc struct {
		Tasks []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(loadTasks(AppDir()), &doc); err != nil {
		return out
	}
	for _, t := range doc.Tasks {
		if t.ID != "" && strings.TrimSpace(t.Name) != "" {
			out[t.ID] = t.Name
		}
	}
	return out
}
