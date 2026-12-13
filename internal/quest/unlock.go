package quest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// 交完任务之后「解锁了什么」。
//
// 前置关系在 tasks.json 的 prereq 里（每个任务一组 {id,name}），一张图只往后走一层：
// 谁是「刚刚完成这几个任务」的直接后继、且那个后继自己的前置已经全部完成、且它还没被做掉
// —— 这几条同时成立，才是「这一交能接了」。
//
// 刻意不做的事：
//   - 不把「还差三条前置」的任务报出来，那叫进度，不叫解锁；
//   - 不判断等级够不够、商人忠诚够不够（本地没有玩家等级和商人声望的可靠来源），
//     只在结果里带上要求，界面自己决定怎么说；
//   - 不改进度、不写盘 —— 纯查询，和 ClosePrereqs 那条「往 done 里加」的推理分开。
//
// 迁移说明（T09a）：Unlock 结构体原本定义在根目录 questlog.go 里（unlock.go 用它），
// 现在两处都在本包，JSON tag 与根目录那份逐字一致 —— /quest-events 的回包形状不能变。
type UnlockIndex struct {
	next   map[string][]UnlockTask // 前置任务 id → 以它为前置的任务
	tasks  map[string]UnlockTask   // 任务 id → 任务
	maxLvl int                     // 数据里最大的等级要求，用来给「等级不够」留余地
}

type UnlockTask struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Trader string   `json:"trader"`
	Level  int      `json:"level"`
	Prereq []string `json:"prereq"`
}

// Unlock 是「交完这个任务，后续有哪些能做了」中的一条。
// 只报「前置全部完成」的任务，不报还差好几条的 —— 那种报出来没用。
type Unlock struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Trader  string `json:"trader"`  // 商人名，中文
	TraderL string `json:"traderL"` // 商人要的忠诚等级，0 = 不限制
	Level   int    `json:"level"`   // 玩家等级要求，0 = 不限制
	After   string `json:"after"`   // 刚完成的那个前置任务名
}

// LoadUnlockIndex 读 tasks.json 建「前置 → 后继」索引。读不到就给空索引（算不出东西）。
//
// 注意 tasks.json 的 trader 是**字符串**（"BTR 司机" / "治疗师"），不是对象；
// 按对象解会整份 `json: cannot unmarshal string`，索引直接空掉。
func LoadUnlockIndex(dir string) *UnlockIndex {
	return LoadUnlockIndexRaw(loadTasks(dir))
}

// LoadUnlockIndexRaw 用给定字节建索引 —— 测试里喂一份临时 JSON 用，绕开按路径走的缓存。
func LoadUnlockIndexRaw(raw []byte) *UnlockIndex {
	idx := &UnlockIndex{next: map[string][]UnlockTask{}, tasks: map[string]UnlockTask{}}
	var payload struct {
		Tasks []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Trader string `json:"trader"`
			Level  int    `json:"level"`
			Prereq []struct {
				ID string `json:"id"`
			} `json:"prereq"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return idx
	}
	for _, t := range payload.Tasks {
		if t.ID == "" {
			continue
		}
		task := UnlockTask{ID: t.ID, Name: t.Name, Trader: t.Trader, Level: t.Level}
		for _, p := range t.Prereq {
			if p.ID != "" {
				task.Prereq = append(task.Prereq, p.ID)
			}
		}
		idx.tasks[t.ID] = task
		if task.Level > idx.maxLvl {
			idx.maxLvl = task.Level
		}
		for _, p := range task.Prereq {
			idx.next[p] = append(idx.next[p], task)
		}
	}
	return idx
}

// UnlockedBy 返回「刚完成 justDone 这几个之后，新变成可接」的任务。
//
// done 是**写回进度之前**的完成集合 —— 判断「前置齐没齐」要用交任务之前那一刻的眼光：
// 如果一个任务的两个前置是同一轮交掉的，用写回之后的 done 去看，它永远「齐」，会被漏报；
// 用之前的 done，虽然会把它当成「这次新解锁」，但那是玩家关心的那条信息，宁可多报这一条。
//
// limit 是上限，0 表示默认 6。
func (idx *UnlockIndex) UnlockedBy(justDone []string, done map[string]bool, active map[string]bool, limit int) []Unlock {
	if idx == nil || len(justDone) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 6
	}
	byID := map[string]Unlock{}
	for _, seed := range justDone {
		for _, cand := range idx.next[seed] {
			if done[cand.ID] || cand.ID == seed {
				continue // 已经做完的不算「新解锁」
			}
			ready := true
			for _, p := range cand.Prereq {
				if !done[p] && !containsID(justDone, p) {
					ready = false
					break
				}
			}
			if !ready {
				continue
			}
			name := idx.tasks[cand.ID].Name
			if name == "" {
				name = cand.Name
			}
			u := byID[cand.ID]
			u.ID = cand.ID
			u.Name = name
			u.Trader = cand.Trader
			u.Level = cand.Level
			u.TraderL = traderLevelOf(cand.ID)
			u.After = idx.tasks[seed].Name
			if u.After == "" {
				u.After = seed
			}
			byID[cand.ID] = u
		}
	}
	out := make([]Unlock, 0, len(byID))
	for _, u := range byID {
		out = append(out, u)
	}
	// 稳定的顺序：等级低的先（马上能接的排前面），同等级按名字。
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level < out[j].Level
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Describe 给日志和通知用的一句话，例如「解锁 2 个：水到渠成、小试牛刀」。
func (idx *UnlockIndex) Describe(list []Unlock) string {
	if len(list) == 0 {
		return ""
	}
	names := make([]string, 0, len(list))
	for _, u := range list {
		if u.Name != "" {
			names = append(names, u.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) > 3 {
		return fmt.Sprintf("解锁 %d 个：%s 等", len(list), strings.Join(names[:3], "、"))
	}
	return fmt.Sprintf("解锁 %d 个：%s", len(list), strings.Join(names, "、"))
}

// traderLevelOf 查 quest-locale.json 里这个任务的商人忠诚等级要求（没有就 0）。
//
// 这张表是手工核对出来的覆盖层，字段名可能是 taskId / minTraderLevel / loyaltyLevel，
// 所以按「能在对象里找到这三个键」的顺序试，找不到就当没有 —— 不猜。
func traderLevelOf(taskID string) string {
	raw := loadLayerFile(AppDir(), "quest-locale.json")
	if len(raw) == 0 {
		return ""
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	entry, ok := payload[taskID]
	if !ok {
		return ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(entry, &obj); err != nil {
		return ""
	}
	for _, key := range []string{"minTraderLevel", "loyaltyLevel", "traderLevel"} {
		if v, ok := obj[key]; ok {
			return strings.Trim(string(v), `"`)
		}
	}
	return ""
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
