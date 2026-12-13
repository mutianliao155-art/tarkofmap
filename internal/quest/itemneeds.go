package quest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// 物品需求索引：某个物品「现在还有没有用」。
//
// 数据全部来自本地已经有的 items.json / tasks.json，不联网：
//   - 任务需求：782 条物品类目标（giveItem / findItem / plantItem …）只有一句中文描述，
//     没有物品 id —— 所以按「名字出现在描述里」反推。名字表取 items.json 的 n（中文）/
//     e（英文）/ s（简称），取**最长命中**，避免「弹药箱」压过「RPG 弹药箱」。
//   - 藏身处需求：items.json 的 `barters` 里能买到这个东西的条目（`r` = 产出物品 id）。
//     注意**不能用 `hideout`**：那张表的 `src` 只有 `{st,lv,c}`，没有物品 id，拿它算不出来（实测）。
//   - 交易 / 制作：`barters` / `crafts` 的材料表 `m[].i`，给「这东西能换什么 / 造什么」当参考。
//
// 只读：一个缓存 + 一个包头，不改任何数据。
//
// 迁移说明（T09a）：本文件原在根目录 itemneeds.go。HideoutOf 是 HouseRaw 的访问器，
// 因为根目录（phone_judge / phone_picks / hideoutlevels）只读它、不再直接摸 map。
type ItemNeeds struct {
	Names    map[string]string   // 名字（n/e/s）→ 物品 id
	TaskRefs map[string][]string // 物品 id → 「任务名·目标」去重后的引用
	Hideout  map[string][]string // 物品 id → 「建筑 Lv ×N」去重后的需求（给排序评分 / 物价页用）
	// HouseRaw 是同一份数据没拼成句子的样子：物品 id → 每条 {设施, 级别, 数量}。
	// 任务物品清单要按设施分组渲染「医疗站：2 级 ×3、3 级 ×5」，拆字符串太脆。
	HouseRaw map[string][]HideoutNeed
	// HouseTask 是「交完任务也别扔」的判定依据：物品 id → 「任务名 ×N」。
	// 只有同时被任务和藏身处要的东西才进来 —— 任务交完就以为没用了、结果盖房还差一堆，踩过。
	HouseTask map[string][]string
	Barter    map[string][]string // 产物物品 id → 「商人：换法」去重后的可换
	Craft     map[string][]string // 产物物品 id → 「工作台 LV1 用 X 造」去重后的可造
	UsedIn    map[string][]string // 材料物品 id → 被哪些 barter / craft 用掉（反向）
}

// itemNeedIndex 是物价页那份画像的缓存。
//
// 以前它挂在 sync.Once 上，于是有两个问题：
//  1. items.json / tasks.json 换了（/update-data、手工改）永远不重建，只能重启 exe；
//  2. **P1-11 失败永久空**：启动瞬间如果 items.json 正被别的进程重写，这一次构建出 0 条，
//     sync.Once 就把这个失败态钉死一整局 —— 物价页整页没有需求，app.log 里也只有一行
//     "0 rows"，用户看到的是「所有物品都没用」，不报错、不自愈。
//
// 现在按组合 sourceStamp 判重（文件真变了才重建），并且**失败态不写缓存**（见 LoadItemNeeds）。
var itemNeedIndex struct {
	sync.Mutex
	idx   *ItemNeeds
	rows  []ItemNeedRow
	stamp string
}

// ItemNeedRow 是 /item-needs 的返回体：一个物品的完整需求画像。
//
// 形状契约：Hideout 必须是**字符串数组**（前端 keepScore / 物价页按数组遍历）。
// 换成对象就是「所有物品都没需求」且不报错 —— routes_contract_test.go 钉着这条。
type ItemNeedRow struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Task    []string `json:"task,omitempty"`
	Hideout []string `json:"hideout,omitempty"`
	// HouseTask 只在「任务 + 藏身处同时要」时有值，前端据此打「别扔」标。
	HouseTask []string `json:"houseTask,omitempty"`
	Barter    []string `json:"barter,omitempty"`
	Craft     []string `json:"craft,omitempty"`
	UsedIn    []string `json:"usedIn,omitempty"`
	Score     int      `json:"score"` // 需求条数，前端直接按它排序/上色
}

// LoadItemNeeds 建索引（按 items.json + tasks.json 的组合 sourceStamp 判重）。
// 读不到数据时返回一个空索引（不报错），但**不把这个失败态缓存下来**：
// 下一次调用会重新读一遍文件，文件恢复正常就自动补上（P1-11）。
func LoadItemNeeds(dir string) *ItemNeeds {
	itemsRaw := loadLayerFile(dir, "items.json")
	tasksRaw := loadTasks(dir)
	stamp := sourceStamp(itemsRaw) + "|" + sourceStamp(tasksRaw)
	itemNeedIndex.Lock()
	defer itemNeedIndex.Unlock()
	if itemNeedIndex.idx != nil && itemNeedIndex.stamp == stamp {
		return itemNeedIndex.idx
	}
	n := &ItemNeeds{}
	rows, ok := n.buildOrFail(dir)
	if !ok {
		// 只留一行日志，不写 stamp/idx：下次请求重试。上一次成功的结果还在就先接着用，
		// 免得一次抖动把整页清空。
		logEvent("item needs: 本次构建失败（items.json %d 字节 / tasks.json %d 字节），不写缓存，下次请求重试",
			len(itemsRaw), len(tasksRaw))
		if itemNeedIndex.idx != nil {
			return itemNeedIndex.idx
		}
		return n
	}
	itemNeedIndex.idx, itemNeedIndex.rows, itemNeedIndex.stamp = n, rows, stamp
	return n
}

// LoadItemNeedRows 返回建好的画像列表（跟着索引一起换）。
func LoadItemNeedRows() []ItemNeedRow {
	itemNeedIndex.Lock()
	defer itemNeedIndex.Unlock()
	return itemNeedIndex.rows
}

// ResetItemNeeds 清空进程内的价格画像缓存（下次 LoadItemNeeds 一定重建）。
//
// 为什么要有：以前根目录单测直接摸 itemNeedIndex.idx/rows/stamp 三个字段来「清缓存」，
// 跨包之后那样写不了；这个入口把「清缓存」收成一处，语义与直接赋值逐字一致。
// 只为热重载测试与排障存在，运行路径不调它。
func ResetItemNeeds() {
	itemNeedIndex.Lock()
	itemNeedIndex.idx, itemNeedIndex.rows, itemNeedIndex.stamp = nil, nil, ""
	itemNeedIndex.Unlock()
}

// ItemNeedsStamp 读当前缓存的指纹（空串 = 上一次构建失败、没写缓存）。
// TestItemNeedsFailureNotCached 靠它证明「失败态没被缓存」。
func ItemNeedsStamp() string {
	itemNeedIndex.Lock()
	defer itemNeedIndex.Unlock()
	return itemNeedIndex.stamp
}

// build 保留「只要 rows」的老签名（测试和单点调用用它）。失败时返回 nil，语义和以前一致。
func (n *ItemNeeds) build(dir string) []ItemNeedRow {
	rows, _ := n.buildOrFail(dir)
	return rows
}

// buildOrFail 真正干活，第二个返回值表示这次数据能不能用。
//
// 判「失败」只有两条：items.json 读不到/解析不动，或者解出来的物品数是 0。
// 这两种情况返回 ok=false，调用方不许把它写进缓存 —— 启动瞬间撞上文件重写时，
// 这正是「整局物价页空需求」的来源。注意别把赋值写进闭包再整体拷贝出去：
// 早期用 sync.Once 时，闭包里写 itemNeedIndex 拿到的是副本，rows 全落空还不报错。
func (n *ItemNeeds) buildOrFail(dir string) ([]ItemNeedRow, bool) {
	n.ensure()
	var items struct {
		Items map[string]struct {
			N string `json:"n"`
			E string `json:"e"`
			S string `json:"s"`
			// Q 是「哪些任务要它」的精确引用：t=任务 id（对得上 tasks.json）、c=数量、o=可选。
			Q []struct {
				T string `json:"t"`
				C int    `json:"c"`
				O bool   `json:"o"`
			} `json:"q"`
		} `json:"items"`
		Barters []struct {
			R string `json:"r"`
			N string `json:"rn"`
			M []struct {
				I string `json:"i"`
			} `json:"m"`
			T  string `json:"t"`  // 商人
			LL string `json:"ll"` // 忠诚等级
		} `json:"barters"`
		Crafts []struct {
			R  string `json:"r"`
			RN string `json:"rn"`
			M  []struct {
				I string `json:"i"`
			} `json:"m"`
			ST string `json:"st"` // 建筑
			LV string `json:"lv"`
		} `json:"crafts"`
	}
	// 藏身处需求：`items.json` 顶层的 hideout 表是 **物品 id → {tot, src:[{st,lv,c}]}**，
	// 和物品的 q 正好相反（q 是「物品→任务」，hideout 是「物品→设施」）。116 个物品有这张表，
	// 覆盖 26 个设施、等级 1~6；同一物品在同一设施可能占多个等级（18 个物品是这样）——
	// 那是**逐级累加**不是重复，每一级都要单独列，别去重。
	var hideout struct {
		Hideout map[string]struct {
			Tot int `json:"tot"`
			Src []struct {
				ST string `json:"st"`
				LV int    `json:"lv"`
				C  int    `json:"c"`
			} `json:"src"`
		} `json:"hideout"`
	}
	if err := json.Unmarshal(loadLayerFile(dir, "items.json"), &items); err != nil {
		logEvent("item needs: items.json 解析失败: %v", err)
		return nil, false
	}
	if len(items.Items) == 0 {
		// 文件在、但不是这份数据（或者是被截断的中间态）。同样算失败，不缓存。
		logEvent("item needs: items.json 里一件物品都没解出来（%d 字节）", len(loadLayerFile(dir, "items.json")))
		return nil, false
	}
	if err := json.Unmarshal(loadLayerFile(dir, "items.json"), &hideout); err != nil {
		logEvent("item needs: hideout 表解析失败: %v", err)
	}
	names := make([]string, 0, len(items.Items)*3)
	for id, it := range items.Items {
		for _, cand := range []string{it.N, it.E, it.S} {
			cand = strings.TrimSpace(cand)
			// 太短的名字（"枪"、"包"）在描述里几乎必然误命中，丢掉。
			if utf8.RuneCountInString(cand) < 2 {
				continue
			}
			if _, dup := n.Names[cand]; dup {
				continue
			}
			n.Names[cand] = id
			names = append(names, cand)
		}
	}
	// 长的先试：描述里同时有「弹药箱」和「RPG 弹药箱」时，应该认后者。
	sort.Slice(names, func(i, j int) bool {
		ri, rj := utf8.RuneCountInString(names[i]), utf8.RuneCountInString(names[j])
		if ri != rj {
			return ri > rj
		}
		return names[i] < names[j]
	})

	// 任务：**优先用 items.json 自带的 `q`** —— 那是精确到物品 id 的「哪些任务要它、要几个、是不是可选」，
	// 1211 个物品带这个字段，任务 id 直接对得上本地 tasks.json（抽样 1903 条引用命中 1873）。
	// 只有 `q` 没覆盖到的物品（约 400 个）才退回「任务描述里点名字」的模糊匹配。
	var tasks struct {
		Tasks []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Objectives []struct {
				Desc string `json:"desc"`
				Type string `json:"type"`
			} `json:"objectives"`
		} `json:"tasks"`
	}
	taskName := map[string]string{}
	if err := json.Unmarshal(loadTasks(dir), &tasks); err == nil {
		for _, t := range tasks.Tasks {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				name = t.ID
			}
			taskName[t.ID] = name
		}
	}
	exact := map[string]bool{}
	for itemID, it := range items.Items {
		for _, x := range it.Q {
			name := taskName[x.T]
			if name == "" {
				name = "任务 " + x.T
			}
			line := name
			if x.O {
				line += "（可选）"
			}
			if x.C > 1 {
				line += fmt.Sprintf(" ×%d", x.C)
			}
			n.TaskRefs[itemID] = appendNeed(n.TaskRefs[itemID], line)
			exact[itemID] = true
		}
	}

	if err := json.Unmarshal(loadTasks(dir), &tasks); err == nil {
		for _, t := range tasks.Tasks {
			label := strings.TrimSpace(t.Name)
			if label == "" {
				label = t.ID
			}
			for _, o := range t.Objectives {
				switch o.Type {
				case "giveItem", "findItem", "plantItem", "findQuestItem", "giveQuestItem", "plantQuestItem", "buildWeapon":
				default:
					continue
				}
				desc := strings.TrimSpace(o.Desc)
				if desc == "" {
					continue
				}
				// 一个描述里只认最长的那几个名字：整句遍历一遍名字表太长，
				// 但名字表已经按长度降序排好，命中就继续往后看，最多取 3 个。
				taken := 0
				for _, cand := range names {
					if taken >= 3 {
						break
					}
					if !strings.Contains(desc, cand) {
						continue
					}
					taken++
					itemID := n.Names[cand]
					if exact[itemID] {
						// 已经有精确的 q 了，模糊匹配不再补，免得同一张任务挂两遍。
						continue
					}
					n.TaskRefs[itemID] = appendNeed(n.TaskRefs[itemID], label+"·"+desc)
				}
			}
		}
	}

	// 藏身处：物品 id → 「医疗站 2 级 ×3」（同一设施多等级各列一行，等级升序）。
	// 设施名 ROS 里只出现一次，前端做筛选时按 `st` 分组更稳；这里只拼人能读的一行。
	{
		ids := make([]string, 0, len(hideout.Hideout))
		for id := range hideout.Hideout {
			ids = append(ids, id)
		}
		sort.Strings(ids) // 稳定输出，便于测试比对
		for _, id := range ids {
			h := hideout.Hideout[id]
			// 同一设施的多级按等级升序排在相邻位置，读起来才是「2 级 ×3、3 级 ×5」
			src := append([]struct {
				ST string `json:"st"`
				LV int    `json:"lv"`
				C  int    `json:"c"`
			}(nil), h.Src...)
			sort.SliceStable(src, func(i, j int) bool {
				if src[i].ST != src[j].ST {
					return src[i].ST < src[j].ST
				}
				return src[i].LV < src[j].LV
			})
			for _, x := range src {
				st := strings.TrimSpace(x.ST)
				if st == "" {
					continue
				}
				line := fmt.Sprintf("%s %d 级", st, x.LV)
				if x.C > 1 {
					line += fmt.Sprintf(" ×%d", x.C)
				}
				n.Hideout[id] = appendNeedAll(n.Hideout[id], line)
				if n.HouseRaw == nil {
					n.HouseRaw = map[string][]HideoutNeed{}
				}
				n.HouseRaw[id] = append(n.HouseRaw[id], HideoutNeed{ST: st, Lv: x.LV, Qty: x.C})
			}
		}
	}

	// 能换到手 = 藏身处要它的时候有人肯换（barters 是「用材料换成品」，
	// 它在这里的作用是「这个物品有正规获取渠道」）。
	for _, b := range items.Barters {
		if b.R == "" {
			continue
		}
		get := strings.TrimSpace(b.T)
		if b.LL != "" {
			get += " " + b.LL
		}
		line := strings.TrimSpace(get + "：换 " + b.N)
		n.Barter[b.R] = appendNeed(n.Barter[b.R], line)
		for _, m := range b.M {
			if m.I != "" {
				n.UsedIn[m.I] = appendNeed(n.UsedIn[m.I], "换 "+b.N)
			}
		}
	}
	for _, c := range items.Crafts {
		if c.R == "" {
			continue
		}
		line := strings.TrimSpace(c.ST + " " + c.LV + "：造 " + c.RN)
		n.Craft[c.R] = appendNeed(n.Craft[c.R], line)
		for _, m := range c.M {
			if m.I != "" {
				n.UsedIn[m.I] = appendNeed(n.UsedIn[m.I], "造 "+c.RN)
			}
		}
	}

	// 任务 + 藏身处同时要 = 「交完任务也别扔」。任务名去重后拼「名字 ×N」。
	for id, refs := range n.TaskRefs {
		if len(refs) == 0 || len(n.HouseRaw[id]) == 0 {
			continue
		}
		seen := map[string]bool{}
		var list []string
		for _, r := range refs {
			if seen[r] {
				continue
			}
			seen[r] = true
			list = append(list, r)
		}
		n.HouseTask[id] = list
	}

	rows := make([]ItemNeedRow, 0, len(items.Items))
	for id, it := range items.Items {
		row := ItemNeedRow{
			ID:        id,
			Name:      it.N,
			Task:      n.TaskRefs[id],
			Hideout:   n.Hideout[id],
			HouseTask: n.HouseTask[id],
			Barter:    n.Barter[id],
			Craft:     n.Craft[id],
			UsedIn:    n.UsedIn[id],
		}
		row.Score = len(row.Task)*2 + len(row.Hideout) + len(row.Barter) + len(row.Craft) + len(row.UsedIn)
		if row.Score == 0 {
			continue // 没人要的东西不进索引，省得前端拿一大堆空画像
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Score != rows[j].Score {
			return rows[i].Score > rows[j].Score
		}
		return rows[i].ID < rows[j].ID
	})
	logEvent("item needs: %d 个物品有需求（任务 %d / 可换 %d / 可造 %d）",
		len(rows), countKeys(n.TaskRefs), countKeys(n.Barter), countKeys(n.Craft))
	return rows, true
}

// HideoutOf 查某个物品的藏身处需求（结构化）。没建索引时返回 nil。
func (n *ItemNeeds) HideoutOf(itemID string) []HideoutNeed {
	if n == nil || n.HouseRaw == nil {
		return nil
	}
	return n.HouseRaw[itemID]
}

// appendNeed 是 appendUnique 的「限长 + trim」版本：需求画像每个字段最多留 8 条，
// 否则一个常见材料能挂几十条「被谁用掉」。
// appendNeedAll 和 appendNeed 一样去重，但**不截断**。
// 藏身处需求必须用这个：一个物品最多能在 12 个设施/等级上出现（电线），
// 拿 appendNeed 的 8 条上限去截，件数会静默算少（124 变成 82）。
func appendNeedAll(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	return appendUnique(list, v)
}

func appendNeed(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" || len(list) >= 8 {
		return list
	}
	return appendUnique(list, v)
}

// appendUnique 去重追加（保持首次出现的顺序）。
func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func countKeys(m map[string][]string) int { return len(m) }

// ensure 把六个 map 补齐。零值 ItemNeeds 也能直接 build（测试里就是这么用的），
// 否则往 nil map 里写会 panic: assignment to entry in nil map。
func (n *ItemNeeds) ensure() {
	if n.Names == nil {
		n.Names = map[string]string{}
	}
	if n.TaskRefs == nil {
		n.TaskRefs = map[string][]string{}
	}
	if n.Hideout == nil {
		n.Hideout = map[string][]string{}
	}
	if n.HouseTask == nil {
		n.HouseTask = map[string][]string{}
		if n.HouseRaw == nil {
			n.HouseRaw = map[string][]HideoutNeed{}
		}
	}
	if n.HouseRaw == nil {
		n.HouseRaw = map[string][]HideoutNeed{}
	}
	if n.Barter == nil {
		n.Barter = map[string][]string{}
	}
	if n.Craft == nil {
		n.Craft = map[string][]string{}
	}
	if n.UsedIn == nil {
		n.UsedIn = map[string][]string{}
	}
}
