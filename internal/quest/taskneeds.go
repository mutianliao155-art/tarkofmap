package quest

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// 任务「要捡什么」清单：把一个任务涉及的物品聚起来，告诉玩家「进图该往包里塞什么」。
//
// 数据全部来自本地文件，不联网：
//   - items.json 的 `items.<id>.q = [{t:任务id, c:数量, o:可选}]` —— 1211 个物品带这个字段，
//     任务 id 直接对得上 tasks.json（抽样 1903 条引用命中 1873）。这是**最准**的一份。
//   - 任务库的物品类目标（giveItem / plantItem …）用名字反查：只补 q 没覆盖到的物品
//     （约 400 个），命中长名就跳过它的子串（「RPG 弹药箱」不会再算一次「弹药箱」）。
//   - task-guides.json 的 goals[].text —— 686 条目标里 129 条含已知物品名，能补出
//     「任务页没写、攻略里写了」的那种（比如「取得油罐车钥匙」）。
//
// 三份合起来按物品 id 去重，前端只显示名字 + 数量 + 这一步在哪做，不显示来源。
//
// 迁移说明（T09a）：本文件原在根目录 taskneeds.go。TaskNeedSnap 的两个字段改成导出
// （ByTask / ByItem），因为根目录的 phone_judge 与 taskneeds_byitem_test 要读它们；
// 语义（同一次构建出来的两张只读表）与「建好之后不再改写」的契约一字未改。
type TaskNeedItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
	Opt   bool   `json:"opt,omitempty"`   // 这条目标标了「可选」
	Where string `json:"where,omitempty"` // 这一步在哪做（目标描述，最长 40 字）

	// 藏身处那条线：这个物品除了任务要，藏身处还要（items.json 的 hideout 表，116 个物品有）。
	// 两者都列出来，玩家才知道「这个别扔，交完任务还要留着盖房」。
	//
	// 注意：藏身处需求是**逐级累加**的，同一个物品在同一设施上可能同时要 2 级 ×3 和 3 级 ×5，
	// 那是两级各自的消耗，不是重复记账 —— 所以这里是 map[设施]→[(级,数量)]，不是去重的字符串集合。
	Hideout map[string][]HideoutNeed `json:"hideout,omitempty"`

	// HideoutQty 是这个物品在藏身处各级的**总需求量**（各设施各级相加），前端只显示这一个数。
	HideoutQty int `json:"hideoutQty,omitempty"`

	// FIR 表示这条需求要求「战局中找到」（found in raid）才算数。
	// 数据来自 task-fir.json（见 taskfir.go）：items.json 的 q 里没有这个字段，
	// 光看 q 会把「买一个 Salewa 交任务」当成可行 —— 实际必须自己带出来。
	FIR bool `json:"fir,omitempty"`
}

// HideoutNeed 是藏身处某设施某一级的消耗。
type HideoutNeed struct {
	ST  string `json:"st"`
	Lv  int    `json:"lv"`
	Qty int    `json:"qty"`
}

type TaskNeedSet struct {
	TaskID string         `json:"taskId"`
	Name   string         `json:"name"`
	Items  []TaskNeedItem `json:"items"`
	Known  bool           `json:"known"` // false = 这个任务在本地数据里没有物品类目标
	// HideoutFiltered 表示藏身处的数量是「按已建等级算过的」。
	// 前端据此把标题写成「藏身处还要（只算已建等级）」还是「藏身处还要」，
	// 免得玩家以为 124 件是对的。
	HideoutFiltered bool `json:"hideoutFiltered,omitempty"`
}

// taskNeedStore 是「任务 → 物品」索引的缓存。
//
// 以前它挂在 sync.Once 上：这张表依赖三份文件（items.json 的 q、tasks.json 的目标、
// task-guides.json 的 goals），只要进程还活着，任何一份被换掉都不会重建 ——
// /update-data 之后、手工补攻略之后，任务物品清单一直是启动时那份，只能重启 exe。
// 现在照 taskpoints.go 的范式：按三份源的组合 sourceStamp 判重，谁变了整份重建；
// 赋值一律在写锁里做，读方拿到的 map 建完就不再改写，因此是安全的只读快照。
var taskNeedStore struct {
	sync.Mutex
	byTask map[string]map[string]*TaskNeedItem
	// byItem 是反过来的那张表：物品 id → 需要它的任务 id 列表（按 task id 升序）。
	// 手机面板要回答「这件东西有没有任务要」，以前是遍历整张 byTask（1200+ 个任务）
	// 去找同一个物品 id —— 每件物品一次全表扫描。有了它就是一次 map 查表。
	byItem map[string][]string
	stamp  string
}

// TaskNeedSnap 是同一次构建出来的两张只读表。
// 必须一起取：分开查会出现「按任务查是新的、按物品查还是旧的」这种半新半旧的组合。
type TaskNeedSnap struct {
	ByTask map[string]map[string]*TaskNeedItem
	ByItem map[string][]string
}

// TaskNeedSnapshot 返回当前索引的只读快照（建好之后不再改写，遍历是安全的）。
func TaskNeedSnapshot() TaskNeedSnap {
	taskNeedStore.Lock()
	defer taskNeedStore.Unlock()
	return TaskNeedSnap{ByTask: taskNeedStore.byTask, ByItem: taskNeedStore.byItem}
}

// LoadTaskNeedIndex 建「任务 → 物品」索引；三份源文件任一份变了就重建。
func LoadTaskNeedIndex() {
	dir := AppDir()
	itemsRaw := loadLayerFile(dir, "items.json")
	tasksRaw := loadTasks(dir)
	guidesRaw := loadLayerFile(dir, "task-guides.json")
	stamp := sourceStamp(itemsRaw) + "|" + sourceStamp(tasksRaw) + "|" + sourceStamp(guidesRaw)
	taskNeedStore.Lock()
	defer taskNeedStore.Unlock()
	if taskNeedStore.byTask != nil && taskNeedStore.stamp == stamp {
		return
	}
	buildTaskNeedIndex(stamp)
}

// TaskNeedByTask 返回当前索引的只读快照。建好之后不会再往这张 map 里写
// （重建是整体换一张新的），所以调用方拿着它遍历时不会被别的 goroutine 改到。
func TaskNeedByTask() map[string]map[string]*TaskNeedItem {
	taskNeedStore.Lock()
	defer taskNeedStore.Unlock()
	return taskNeedStore.byTask
}

// buildTaskNeedIndex 真正干活。**调用方必须持有 taskNeedStore 的锁**。
func buildTaskNeedIndex(stamp string) {
	dir := AppDir()
	byTask := map[string]map[string]*TaskNeedItem{}
	names := map[string]string{}

	add := func(taskID, itemID string, count int, opt bool, where string) {
		if taskID == "" || itemID == "" {
			return
		}
		if byTask[taskID] == nil {
			byTask[taskID] = map[string]*TaskNeedItem{}
		}
		it := byTask[taskID][itemID]
		if it == nil {
			it = &TaskNeedItem{ID: itemID, Name: names[itemID], Opt: true}
			byTask[taskID][itemID] = it
		}
		if count > it.Count {
			it.Count = count
		}
		if !opt {
			it.Opt = false // 只要有一条目标不标可选，整体就不算可选
		}
		if where != "" && it.Where == "" {
			it.Where = clipRunes(where, 40)
		}
	}

	// 第一遍：先拿到 id → 中文名（后面写条目要用），同时收精确引用 q。
	var inv struct {
		Items map[string]struct {
			N string `json:"n"`
			Q []struct {
				T string `json:"t"`
				C int    `json:"c"`
				O bool   `json:"o"`
			} `json:"q"`
		} `json:"items"`
	}
	if err := json.Unmarshal(loadLayerFile(dir, "items.json"), &inv); err != nil {
		logEvent("task needs: items.json 解析失败: %v", err)
	}
	for id, v := range inv.Items {
		if name := strings.TrimSpace(v.N); name != "" {
			names[id] = name
		}
	}
	exact := map[string]bool{} // 已经被 q 精确覆盖的 (任务,物品)，模糊匹配不再补
	for id, v := range inv.Items {
		for _, q := range v.Q {
			add(q.T, id, q.C, q.O, "")
			exact[q.T+"|"+id] = true
		}
	}

	// 第二遍：任务描述里的物品名（补 q 没覆盖的）。
	nameList := sortedItemNames()
	var tasks struct {
		Tasks []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Objectives []struct {
				Desc string `json:"desc"`
				Type string `json:"type"`
				Opt  bool   `json:"optional"`
			} `json:"objectives"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(loadTasks(dir), &tasks); err == nil {
		for _, t := range tasks.Tasks {
			for _, o := range t.Objectives {
				if !questItemObjective(o.Type) {
					continue
				}
				for _, hit := range sniffItemNames(o.Desc, nameList, 3) {
					if exact[t.ID+"|"+hit.ID] {
						continue
					}
					add(t.ID, hit.ID, 0, o.Opt, o.Desc)
				}
			}
		}
	} else {
		logEvent("task needs: tasks.json 解析失败: %v", err)
	}

	// 第三遍：攻略文本（补「取得油罐车钥匙」这种任务页没标物品名的）。
	for taskID, items := range loadTaskGuideNeeds() {
		for _, it := range items {
			if exact[taskID+"|"+it.ID] {
				continue
			}
			add(taskID, it.ID, 0, false, it.Where)
		}
	}

	// 反向索引：物品 id → 需要它的任务 id 列表。
	// 外层按 task id 排序后再攒，保证「同一件东西被哪几个任务要」这个列表的顺序固定
	// （byTask[x] 是 map，直接迭代顺序随机，会让同一份数据两次跑出不同顺序）。
	byItem := map[string][]string{}
	taskIDs := make([]string, 0, len(byTask))
	for taskID := range byTask {
		taskIDs = append(taskIDs, taskID)
	}
	sort.Strings(taskIDs)
	for _, taskID := range taskIDs {
		for itemID := range byTask[taskID] {
			byItem[itemID] = append(byItem[itemID], taskID)
		}
	}

	taskNeedStore.byTask = byTask
	taskNeedStore.byItem = byItem
	taskNeedStore.stamp = stamp
	logEvent("task needs: %d 个任务有物品清单 / %d 件物品被任务要", len(byTask), len(byItem))
}

// questItemObjective 报告这个目标类型是不是「要拿到/带上某件东西」。
func questItemObjective(ty string) bool {
	switch ty {
	case "giveItem", "findItem", "plantItem", "findQuestItem", "giveQuestItem", "plantQuestItem", "buildWeapon":
		return true
	}
	return false
}

// loadTaskGuideNeeds 从 task-guides.json 的 goals 文本里认物品，返回 任务 id → 条目。
func loadTaskGuideNeeds() map[string][]TaskNeedItem {
	raw := loadLayerFile(AppDir(), "task-guides.json")
	if len(raw) == 0 {
		return nil
	}
	var guides map[string]struct {
		Goals []struct {
			Text string `json:"text"`
		} `json:"goals"`
	}
	if err := json.Unmarshal(raw, &guides); err != nil {
		logEvent("task needs: task-guides.json 解析失败: %v", err)
		return nil
	}
	nameList := sortedItemNames()
	out := map[string][]TaskNeedItem{}
	for taskID, g := range guides {
		var got []TaskNeedItem
		seen := map[string]bool{}
		for _, goal := range g.Goals {
			if goal.Text == "" {
				continue
			}
			for _, hit := range sniffItemNames(goal.Text, nameList, 2) {
				if seen[hit.ID] {
					continue
				}
				seen[hit.ID] = true
				got = append(got, TaskNeedItem{ID: hit.ID, Name: hit.Name, Where: clipRunes(goal.Text, 40)})
			}
		}
		if len(got) > 0 {
			out[taskID] = got
		}
	}
	return out
}

type nameHit struct {
	ID   string
	Name string
}

// itemNameCache 是「全部物品名（含英文与简称）」的缓存，同样按 items.json 的
// sourceStamp 判重。它以前也是 sync.Once：items.json 一换，名字表还是旧的，
// 新物品的任务目标就永远认不出来（静默少条，不报错）。
var itemNameCache struct {
	sync.Mutex
	list  []nameHit
	stamp string
}

// sortedItemNames 全部物品名（含英文与简称），按长度降序 —— 贪心匹配时长的先命中。
func sortedItemNames() []nameHit {
	raw := loadLayerFile(AppDir(), "items.json")
	stamp := sourceStamp(raw)
	itemNameCache.Lock()
	defer itemNameCache.Unlock()
	if itemNameCache.list != nil && itemNameCache.stamp == stamp {
		return itemNameCache.list
	}
	var inv struct {
		Items map[string]struct {
			N string `json:"n"`
			E string `json:"e"`
			S string `json:"s"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &inv); err != nil {
		// 解析失败不写缓存：文件修好之后下一次调用要能自愈。
		logEvent("task needs: 物品名表解析失败: %v", err)
		return itemNameCache.list
	}
	list := make([]nameHit, 0, len(inv.Items)*2)
	seen := map[string]bool{}
	for id, v := range inv.Items {
		for _, cand := range []string{strings.TrimSpace(v.N), strings.TrimSpace(v.E), strings.TrimSpace(v.S)} {
			if len([]rune(cand)) < 3 || seen[cand] {
				continue // 两字名（"钥匙""卢布"）在句子里几乎必然误命中
			}
			seen[cand] = true
			list = append(list, nameHit{ID: id, Name: cand})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		ri, rj := len([]rune(list[i].Name)), len([]rune(list[j].Name))
		if ri != rj {
			return ri > rj
		}
		return list[i].Name < list[j].Name
	})
	itemNameCache.list, itemNameCache.stamp = list, stamp
	logEvent("task needs: 物品名表 %d 条", len(list))
	return list
}

// sniffItemNames 从一句描述里认出物品。命中长名之后跳过它的子串。
func sniffItemNames(text string, names []nameHit, limit int) []nameHit {
	if text == "" || len(names) == 0 {
		return nil
	}
	var out []nameHit
	var used []string
	for _, n := range names {
		if len(out) >= limit {
			break
		}
		if !strings.Contains(text, n.Name) {
			continue
		}
		skip := false
		for _, u := range used {
			if strings.Contains(u, n.Name) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, n)
		used = append(used, n.Name)
	}
	return out
}

// TaskNeedsOf 返回一个任务的物品清单（排好序：不是可选的在前，数量多的在前）。
func TaskNeedsOf(taskID, name string) TaskNeedSet {
	LoadTaskNeedIndex()
	set := TaskNeedSet{TaskID: taskID, Name: name}
	m := TaskNeedByTask()[taskID]
	if len(m) == 0 {
		return set
	}
	set.Known = true
	// 藏身处需求走 itemneeds 已经建好的索引（它从 items.json 的 hideout 表算的），
	// 这里只按物品 id 查一次，不重复解析 —— 那张表是「物品→{tot,src:[{st,lv,c}]}」。
	// 玩家设过藏身处等级时只算「已经建到的那几级」，否则全量（老行为）。
	house := LoadItemNeeds(AppDir())
	levels := LoadHideoutLevels()
	set.HideoutFiltered = HideoutFilterOn(levels)
	for _, it := range m {
		row := *it
		// FIR 标记：这个任务要的这件东西是不是必须自己带出来。
		row.FIR = NeedFIR(taskID, row.ID)
		if house != nil {
			attachHideout(&row, FilterHideoutNeeds(house.HideoutOf(row.ID), levels))
		}
		set.Items = append(set.Items, row)
	}
	sort.Slice(set.Items, func(i, j int) bool {
		a, b := set.Items[i], set.Items[j]
		if a.Opt != b.Opt {
			return !a.Opt
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Name < b.Name
	})
	return set
}

// attachHideout 把藏身处需求挂到一条任务物品上，并算出总需求量。
func attachHideout(row *TaskNeedItem, needs []HideoutNeed) {
	if len(needs) == 0 {
		return
	}
	row.Hideout = map[string][]HideoutNeed{}
	total := 0
	for _, h := range needs {
		row.Hideout[h.ST] = append(row.Hideout[h.ST], h)
		total += h.Qty
	}
	// 设施内按等级升序：前端直接照序渲染「医疗站：2 级 ×3、3 级 ×5」
	for st := range row.Hideout {
		list := row.Hideout[st]
		sort.Slice(list, func(i, j int) bool { return list[i].Lv < list[j].Lv })
		row.Hideout[st] = list
	}
	row.HideoutQty = total
}

// TaskNeedsWithItems 返回「有物品清单」的任务 id 列表，前端拿它给任务行打角标。
func TaskNeedsWithItems() []string {
	LoadTaskNeedIndex()
	byTask := TaskNeedByTask()
	out := make([]string, 0, len(byTask))
	for id, m := range byTask {
		if len(m) > 0 {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// clipRunes 按「字」截断，不能按字节切（中文会被劈成乱码）。
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
