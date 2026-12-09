package main

import (
	"sort"
	"strconv"
	"strings"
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
	type valRow struct {
		it  *phoneItemInfo
		per int64
	}
	var vals, melee []valRow
	for _, it := range idx.byID {
		if taken[it.ID] || it.Slot <= 0 {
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
		row := valRow{it, per}
		// 近战武器单独一队：它们数量少、又常被价格截断挤掉，
		// 冰镐 26.6 万正好卡在第 13 名，不单独留就永远看不到。
		if it.Cat == "近战武器" {
			melee = append(melee, row)
		} else {
			vals = append(vals, row)
		}
	}
	byPer := func(rows []valRow) {
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].per != rows[j].per {
				return rows[i].per > rows[j].per
			}
			return rows[i].it.Name < rows[j].it.Name
		})
	}
	byPer(vals)
	if len(vals) > phonePickValueTop {
		vals = vals[:phonePickValueTop]
	}
	byPer(melee)
	vals = append(vals, melee...)
	for _, v := range vals {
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

// phoneFindItems 搜索框：按名字找物品并直接给判决。
func phoneFindItems(tf *tasksFile, state taskState, query string, limit int) []phoneLootRow {
	idx := loadPhoneItems()
	if idx == nil || strings.TrimSpace(query) == "" {
		return nil
	}
	q := normPhoneName(query)
	if q == "" {
		return nil
	}
	out := []phoneLootRow{}
	seen := map[string]bool{}
	// 判定上下文（进度三张表 + 任务物品反向索引 + 物品库）建一次，N 条候选共用。
	jctx := buildPhoneJudgeCtx(tf, state)
	for _, cand := range idx.sorted {
		cn := cand.Norm
		if cn == "" || !strings.Contains(cn, q) {
			continue
		}
		info := idx.byID[cand.ID]
		if info == nil || seen[info.ID] {
			continue
		}
		seen[info.ID] = true
		out = append(out, phoneJudgeWithCtx(jctx, info.ID, info.Name))
		if len(out) >= limit {
			break
		}
	}
	return out
}
