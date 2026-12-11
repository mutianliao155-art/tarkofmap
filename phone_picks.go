package main

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

// phonePickUnpickable 是「不是实体物品」的分类，这些不该出现在「该捡」里。
// 只有「改装武器」—— 它是枪械预设，不是能捡起来的东西。
//
// 近战武器**不在这里排除**：冰镐、求生砍刀这些都能捡。
// 但近战武器里有一半是任务奖励 / Boss 专属（鲨鱼匕首、杀人鲸、M48 军刀…），
// 局内根本刷不出来，那类靠 items.json 的 ct 字段判（见 phonePickable）。
//
// 曾经有一份 phonePickAlways 白名单（点名放行 M48 军刀、杀人鲸推刃匕首），
// 已删除：用户澄清「狗腿刀 = 求生砍刀（UVSR 针叶林-1）」，M48 是另一件、
// 且 ct 为空捡不到；杀人鲸同鲨鱼匕首一样是奖励物。白名单留着只会把
// 捡不到的东西重新列回来，判据统一交给 ct。
var phonePickUnpickable = map[string]bool{
	"改装武器": true,
}

// phonePickable 判断这东西能不能真的在局内捡到。
func phonePickable(it *phoneItemInfo) bool {
	if it == nil || phonePickUnpickable[it.Cat] {
		return false
	}
	// 近战武器：ct 非空 = 会在容器/箱子里刷出（冰镐、求生砍刀、SP-8、野营斧…）；
	// 没 ct 的基本是任务奖励或 Boss 专属，列出来只会让人白找一趟。
	if it.Cat == "近战武器" && !it.Lootable {
		return false
	}
	return true
}

// phonePickValueSlot 是「值得为它腾格子」的门槛（每格跳蚤价）。// 50000 在 4993 件里筛出 319 件，一局里真能碰到十来件，不至于把清单灌满。
const phonePickValueSlot = 50000

// phonePickMeleeSlot 是近战武器单独的每格门槛，比普通物品低。
// 全库 29 件近战里只有 6 件有 ct（真能捡到）：冰镐 24.7 万、求生砍刀 11.9 万、
// 古董斧 2.1 万；野营斧 5814、ER 支点刺刀 8333 这种「能捡但不值钱」用 2 万挡掉。
const phonePickMeleeSlot int64 = 20000

// phonePickValueTop 限制高价值最多列几条。
const phonePickValueTop = 12

// phonePickKeyPrice 是「值得记的钥匙」的价格门槛：10 万以下的钥匙不列。
const phonePickKeyPrice int64 = 100000

// phonePickKeyTop 限制钥匙最多列几条。
const phonePickKeyTop = 10

// buildPhonePicks 把「这局该捡什么」拼成四组：任务要的 / 藏身处缺的 / 值钱的 / 能开门的。
// needSeen 里已经是任务维度的结果，这里只补另外三类并去重。
func buildPhonePicks(mapID string, needSeen map[string]*phoneNeed) []phonePick {
	idx := loadPhoneItems()
	if idx == nil {
		return nil
	}
	out := []phonePick{}
	taken := map[string]bool{} // 已出现的物品 id，后面几组不再重复

	for _, row := range needSeen {
		key := row.ID
		if key == "" {
			key = "n:" + normPhoneName(row.Name)
		}
		taken[key] = true
		if row.ID != "" {
			taken[row.ID] = true
		}
	}

	// 1) 藏身处缺的：只算「下一个要升的等级」。
	// 同一个设施有 2/3/4 级时不能全加起来（电线会算成 124 件），只取最低那一级。
	in := loadItemNeeds(exeFolder)
	levels := loadHideoutLevels()
	if in != nil {
		type houseRow struct {
			id   string
			qty  int
			text string
		}
		var rows []houseRow
		for id, raw := range in.HouseRaw {
			if taken[id] {
				continue
			}
			need := filterHideoutNeeds(raw, levels)
			// 每个设施只留最低一级
			lowest := map[string]hideoutNeed{}
			for _, h := range need {
				if cur, ok := lowest[h.ST]; !ok || h.Lv < cur.Lv {
					lowest[h.ST] = h
				}
			}
			if len(lowest) == 0 {
				continue
			}
			total, parts := 0, []string{}
			for _, h := range lowest {
				total += h.Qty
				parts = append(parts, h.ST+" "+strconv.Itoa(h.Lv)+" 级 ×"+strconv.Itoa(h.Qty))
			}
			if total == 0 {
				continue
			}
			sort.Strings(parts)
			why := parts[0]
			if len(parts) > 1 {
				why += " 等 " + strconv.Itoa(len(parts)) + " 处"
			}
			rows = append(rows, houseRow{id: id, qty: total, text: why})
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].qty != rows[j].qty {
				return rows[i].qty > rows[j].qty
			}
			return rows[i].id < rows[j].id
		})
		limit := len(rows)
		if limit > 20 {
			limit = 20
		}
		for _, r := range rows[:limit] {
			it := idx.byID[r.id]
			if it == nil {
				continue
			}
			taken[it.ID] = true
			out = append(out, phonePick{ID: it.ID, Name: it.Name, Icon: it.Icon, Group: "house",
				Why: "藏身处还差 " + strconv.Itoa(r.qty) + " 件 · " + r.text, Count: r.qty})
		}
	}

	// 2) 能开门的：本图 keys.json 里列到的钥匙，只留贵的（10 万以上）按价排前 10。
	// keys.json 一张图能列 45 条，全列出来等于没筛。
	type keyRow struct {
		it  *phoneItemInfo
		raw string
	}
	var keys []keyRow
	for _, k := range phoneKeysForMap(mapID) {
		name := k
		if i := strings.IndexAny(name, "（("); i > 0 {
			name = strings.TrimSpace(name[:i])
		}
		it := phoneItemByName(name)
		if it == nil || taken[it.ID] || it.Price < phonePickKeyPrice {
			continue
		}
		taken[it.ID] = true
		keys = append(keys, keyRow{it, k})
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].it.Price != keys[j].it.Price {
			return keys[i].it.Price > keys[j].it.Price
		}
		return keys[i].it.Name < keys[j].it.Name
	})
	if len(keys) > phonePickKeyTop {
		keys = keys[:phonePickKeyTop]
	}
	for _, k := range keys {
		out = append(out, phonePick{ID: k.it.ID, Name: k.it.Name, Icon: k.it.Icon, Group: "key",
			Why: "这张图的钥匙 · PVE 跳蚤 " + moneyText(k.it.Price), Price: k.it.Price})
	}

	// 3) 值钱的：每格价过门槛，取前 N（钥匙已在上面单独列过，不重复）
	//
	// 排行（近万件物品按每格价排序）与 taken 无关，按物品库指针缓存一份；
	// 以前每次 /phone/board（3 秒一刷）都要把全库重排一遍，手机面板一开就持续吃 CPU。
	rank := phoneValueRanking(idx)
	n := 0
	for _, v := range rank.vals {
		if taken[v.it.ID] {
			continue
		}
		if n >= phonePickValueTop {
			break
		}
		n++
		taken[v.it.ID] = true
		why := "每格 " + moneyText(v.per) + " · " + strconv.Itoa(v.it.Slot) + " 格"
		out = append(out, phonePick{ID: v.it.ID, Name: v.it.Name, Icon: v.it.Icon, Group: "value",
			Why: why, Price: v.it.Price, PerSlot: v.per})
	}
	for _, v := range rank.melee {
		if taken[v.it.ID] {
			continue
		}
		taken[v.it.ID] = true
		why := "每格 " + moneyText(v.per) + " · " + strconv.Itoa(v.it.Slot) + " 格"
		if v.per == 0 {
			why = "能捡的近战武器 · " + strconv.Itoa(v.it.Slot) + " 格"
		}
		out = append(out, phonePick{ID: v.it.ID, Name: v.it.Name, Icon: v.it.Icon, Group: "value",
			Why: why, Price: v.it.Price, PerSlot: v.per})
	}
	return out
}

// phoneValueItem 是「值钱排行」里的一件：物品 + 它的每格价（除一次缓存起来）。
type phoneValueItem struct {
	it  *phoneItemInfo
	per int64
}

// phoneValueRank 是全库值钱排行：已按每格价降序排好，key 是建排行时那份物品索引。
// 过滤条件（槽位、钥匙、能不能捡、每格门槛）都与「本局已列过什么」无关，所以整份可复用；
// 每次调用只需要按 taken 跳过重复项、取前 N 条。
type phoneValueRank struct {
	idx   *phoneItemIndex
	vals  []phoneValueItem
	melee []phoneValueItem
}

var phoneValueRankStore struct {
	sync.Mutex
	cur *phoneValueRank
}

// phoneValueRanking 返回（必要时构建）当前物品库的值钱排行。
func phoneValueRanking(idx *phoneItemIndex) *phoneValueRank {
	phoneValueRankStore.Lock()
	defer phoneValueRankStore.Unlock()
	if cur := phoneValueRankStore.cur; cur != nil && cur.idx == idx {
		return cur
	}
	var vals, melee []phoneValueItem
	for _, it := range idx.byID {
		if it.Slot <= 0 {
			continue
		}
		// 钥匙和钥匙卡已经在「能开门」那组列过，这里只列能卖的实物，
		// 否则「值钱」会变成清一色钥匙，看不出该捡什么。
		if it.Cat == "钥匙" || strings.Contains(it.Name, "钥匙") {
			continue
		}
		// 局内刷不出来的（任务奖励、Boss 专属）不列，见 phonePickable。
		if !phonePickable(it) {
			continue
		}
		per := int64(0)
		if it.Price > 0 {
			per = it.Price / int64(it.Slot)
		}
		// 近战武器用更低的门槛（每格 2 万）：全库 29 件里只有 6 件有 ct，
		// 冰镐 24.7 万、求生砍刀 11.9 万都过得了，而野营斧 5814、ER 刺刀 8333
		// 这种「能捡但不值钱」的会被挡在外面 —— 用户要的是值钱的那几件。
		// per==0 是库里没价格数据（不是不值钱），ct 非空就保留，别按价格误杀。
		floor := int64(phonePickValueSlot)
		isMelee := it.Cat == "近战武器"
		if isMelee {
			floor = phonePickMeleeSlot
		}
		if per < floor && !(isMelee && per == 0) {
			continue
		}
		row := phoneValueItem{it, per}
		// 近战武器单独一队：它们数量少、又常被价格截断挤掉，
		// 冰镐 26.6 万正好卡在第 13 名，不单独留就永远看不到。
		if isMelee {
			melee = append(melee, row)
		} else {
			vals = append(vals, row)
		}
	}
	byPer := func(rows []phoneValueItem) {
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].per != rows[j].per {
				return rows[i].per > rows[j].per
			}
			return rows[i].it.Name < rows[j].it.Name
		})
	}
	byPer(vals)
	byPer(melee)
	cur := &phoneValueRank{idx: idx, vals: vals, melee: melee}
	phoneValueRankStore.cur = cur
	return cur
}

// phoneFindHit 是搜索命中的一件候选：rank 越小越相关
// （完全匹配 0 / 前缀匹配 1 / 仅包含 2），seq 是它在 idx.sorted 里首次出现的顺序。
// seq 保留「别名长名优先」的旧顺序，用来给同档候选定序。
type phoneFindHit struct {
	info *phoneItemInfo
	rank int
	seq  int
}

// phoneFindItems 搜索框：按名字找物品并直接给判决。
//
// 排序按相关性而不是别名长度：以前遍历 idx.sorted（按别名长度降序）边扫边收，
// 搜「eagle」时「Eagle 弹药」可能排在一条名字更长、只是碰巧包含 eagle 的别名后面。
// 现在把全部命中收齐，按 完全匹配 > 前缀匹配 > 包含匹配 排，同档再按旧顺序。
func phoneFindItems(tf *tasksFile, state taskState, query string, limit int) []phoneLootRow {
	idx := loadPhoneItems()
	if idx == nil || strings.TrimSpace(query) == "" {
		return nil
	}
	q := normPhoneName(query)
	if q == "" {
		return nil
	}
	hits := phoneFindHits(idx, q)
	out := []phoneLootRow{}
	// 判定上下文（进度三张表 + 任务物品反向索引 + 物品库）建一次，N 条候选共用。
	jctx := buildPhoneJudgeCtx(tf, state)
	for _, h := range hits {
		out = append(out, phoneJudgeWithCtx(jctx, h.info.ID, h.info.Name))
		if len(out) >= limit {
			break
		}
	}
	return out
}

// phoneFindHits 把「按名字搜」拆成可单测的一步：只依赖物品索引，不碰任务状态/磁盘。
func phoneFindHits(idx *phoneItemIndex, q string) []*phoneFindHit {
	seen := map[string]*phoneFindHit{}
	seq := 0
	for _, cand := range idx.sorted {
		cn := cand.Norm
		if cn == "" || !strings.Contains(cn, q) {
			continue
		}
		info := idx.byID[cand.ID]
		if info == nil {
			continue
		}
		rank := 2
		if cn == q {
			rank = 0
		} else if strings.HasPrefix(cn, q) {
			rank = 1
		}
		if hit, ok := seen[info.ID]; ok {
			// 同一件物品的多个别名都命中时取最好的那一档（别名长度顺序不变）。
			if rank < hit.rank {
				hit.rank = rank
			}
			continue
		}
		seen[info.ID] = &phoneFindHit{info: info, rank: rank, seq: seq}
		seq++
	}
	hits := make([]*phoneFindHit, 0, len(seen))
	for _, h := range seen {
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].rank != hits[j].rank {
			return hits[i].rank < hits[j].rank
		}
		return hits[i].seq < hits[j].seq
	})
	return hits
}
