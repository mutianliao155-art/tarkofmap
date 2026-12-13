package quest

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// 任务前置图：任务 id → 它的前置任务 id（tasks.json 的 prereq 字段）。
//
// 只用它做一件事：某个任务已经接取、或者已经完成，那么它的前置任务必然也做完了
// —— 塔科夫不允许跳着接任务。前置可以一层套一层，所以一次要往前推到底。
//
// 这条推断只往「完成」方向加，不会把已完成改回进行中；每次写回之前都会先备份
// tasks-selected.json，推错了拿同目录的 .bak 还原就行。
//
// 迁移说明（T09a）：本文件原在根目录 prereq.go。字段 prereq/name 保持未导出（外部只能
// 通过 NameOf / Describe 访问），因为根目录的调用点只需要「查名字」和「写一句话」两件事。

type QuestGraph struct {
	prereq map[string][]string // 任务 id → 前置任务 id
	name   map[string]string   // 任务 id → 任务名，写日志用
}

// LoadQuestGraph 读 tasks.json 建前置图。读不到或者字段不对就返回空图（推不出东西）。
func LoadQuestGraph(dir string) *QuestGraph {
	var payload struct {
		Tasks []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Prereq []struct {
				ID string `json:"id"`
			} `json:"prereq"`
		} `json:"tasks"`
	}
	g := &QuestGraph{prereq: map[string][]string{}, name: map[string]string{}}
	if err := json.Unmarshal(loadTasks(dir), &payload); err != nil {
		return g
	}
	for _, t := range payload.Tasks {
		g.name[t.ID] = t.Name
		for _, p := range t.Prereq {
			if p.ID == "" {
				continue
			}
			g.prereq[t.ID] = append(g.prereq[t.ID], p.ID)
		}
	}
	return g
}

// NameOf 取任务名；不认得这个 id 时返回空串（调用方自己决定退回 id）。
func (g *QuestGraph) NameOf(id string) string {
	if g == nil {
		return ""
	}
	return g.name[id]
}

// PrereqsOf 返回某个任务的直接前置 id（顺序与 tasks.json 一致）。
// 单测与「有前置却推不出」这类断言要读它，所以给一个只读访问器。
func (g *QuestGraph) PrereqsOf(id string) []string {
	if g == nil {
		return nil
	}
	return g.prereq[id]
}

// ClosePrereqs 沿前置关系往回推，把「必然已经做完」的任务加进 done。
//
// seeds 决定拿哪些任务当证据：
//   - nil：拿 done 和 active 的全部（补存量用，/close-prereqs 走这条）
//   - 非 nil：只从这些任务往前推（只认「这一次新勾的」「这一次截图认出来的」，
//     免得把历史里错的推断一直传下去，也免得撤销一个任务又被它的后续推回来）
//
// 就地修改 done / active，返回这次新加进 done 的 id 和顺手从 active 里拿掉的 id。
func ClosePrereqs(g *QuestGraph, seeds, done, active map[string]bool) (added, unactivated []string) {
	if g == nil {
		return nil, nil
	}
	// 已经完成的任务不该还挂在「进行中」里。
	for id := range active {
		if done[id] {
			delete(active, id)
		}
	}
	if seeds == nil {
		seeds = map[string]bool{}
		for id := range done {
			seeds[id] = true
		}
		for id := range active {
			seeds[id] = true
		}
	}
	queue := make([]string, 0, len(seeds))
	for id := range seeds {
		queue = append(queue, id)
	}
	sort.Strings(queue)

	// 用下标遍历当队列：只有「还不算完成」的前置才会入队，
	// 所以就算数据里有环，也一定收敛。
	var pushed []string
	for i := 0; i < len(queue); i++ {
		for _, pre := range g.prereq[queue[i]] {
			if done[pre] {
				continue
			}
			done[pre] = true
			pushed = append(pushed, pre)
			if active[pre] {
				delete(active, pre)
				unactivated = append(unactivated, pre)
			}
			queue = append(queue, pre)
		}
	}
	sort.Strings(pushed)
	sort.Strings(unactivated)
	return pushed, unactivated
}

// CopyIDSet 复制一份 id 集合，给「只拿可靠证据推前置」用。
func CopyIDSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for id := range in {
		out[id] = true
	}
	return out
}

// Describe 把一组 id 转成任务名，给日志用；超过 n 个就写「等 N 个」。
func (g *QuestGraph) Describe(ids []string, n int) string {
	if g == nil || len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, n+1)
	for i, id := range ids {
		if i == n {
			// 根目录的 itoa 不在本包可用范围内（分层铁律），统一走 strconv.Itoa。
			parts = append(parts, "等"+strconv.Itoa(len(ids))+"个")
			break
		}
		if name := g.name[id]; name != "" {
			parts = append(parts, name)
		} else {
			parts = append(parts, id)
		}
	}
	return strings.Join(parts, "、")
}
