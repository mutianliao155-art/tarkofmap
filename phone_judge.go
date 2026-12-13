package main

import (
	"sort"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------
// 判定：这个物品留不留
// ---------------------------------------------------------------------------

const (
	phoneHand = "hand" // 必交（进行中任务要，且要战局中找到）
	phoneKeep = "keep" // 留着
	phoneDrop = "drop" // 库里有、没人要，只值钱，可以卖
	// phoneNone = 数据里查不到（items.json 里根本没有这件）。
	// 它**不等于**「可以卖」：库里没有这件东西就判不出它值不值钱、有没有人要用，
	// 把 Head 改成「可以卖」等于让用户把不认识的贵重物品卖掉。
	phoneNone = "none"
)

type phoneLootRow struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name"`
	Count   int      `json:"count,omitempty"`
	At      int64    `json:"at,omitempty"`
	Verdict string   `json:"verdict"`
	Head    string   `json:"head"`
	Reasons []string `json:"reasons,omitempty"`
	Tasks   []string `json:"tasks,omitempty"`
	FIR     bool     `json:"fir,omitempty"`
	Price   int64    `json:"price,omitempty"`
	PerSlot int64    `json:"perSlot,omitempty"`
	Slot    int      `json:"slot,omitempty"`
	Icon    string   `json:"icon,omitempty"`
	Fresh   bool     `json:"fresh,omitempty"`
	// Text 是认出来时那行 OCR 原文，界面上放在物品名下面小字显示。
	// 认错的时候一眼能分清是 OCR 读歪了（原文就歪）还是匹配错了（原文正确、结果不对）。
	Text string `json:"text,omitempty"`
}

// phoneJudgeCtx 是一次请求里要反复用的判定上下文。
//
// 为什么要有它：phoneJudge 每判一件东西都要重建 selected/done/nameOf 三张 map，
// 再 for range 整张 taskNeedStore.byTask（1200+ 个任务）去找「谁要它」。
// 手机面板一轮最多 40 条刚拿到的 + 一屏需求，等于几百次全表扫描。
// 现在三张表 + 反向索引 + 物品库 + 藏身处都只建一次，判定本身只查表。
type phoneJudgeCtx struct {
	selected map[string]bool
	done     map[string]bool
	nameOf   map[string]string
	// byItem / byTask 是 taskneeds 的同一次构建出来的两张表（快照，只读）。
	byItem map[string][]string
	byTask map[string]map[string]*taskNeedItem
	items  *phoneItemIndex
	house  *itemNeeds
	// usedIn 是「材料物品 → 能换/能造」的反向表（取自 house.UsedIn），单独拎一份出来。
	// 兑换/制造用途和藏身处需求是两件事：house 拿不到、或者 house 里根本没有这件物品的
	// 藏身处条目时，用途提示不该跟着一起消失（以前它嵌在 `if idx := ctx.house; idx != nil` 里）。
	usedIn map[string][]string
	levels map[string]int
}

// buildPhoneJudgeCtx 建一份判定上下文（一次请求一次）。
func buildPhoneJudgeCtx(tf *tasksFile, state taskState) *phoneJudgeCtx {
	house := loadItemNeeds(exeFolder)
	ctx := &phoneJudgeCtx{
		selected: make(map[string]bool, len(state.IDs)),
		done:     make(map[string]bool, len(state.Done)),
		nameOf:   map[string]string{},
		items:    loadPhoneItems(),
		house:    house,
		levels:   loadHideoutLevels(),
	}
	if house != nil {
		ctx.usedIn = house.UsedIn
	}
	for _, tid := range state.IDs {
		ctx.selected[tid] = true
	}
	for _, tid := range state.Done {
		ctx.done[tid] = true
	}
	if tf != nil {
		for _, t := range tf.Tasks {
			ctx.nameOf[t.ID] = t.Name
		}
	}
	loadTaskNeedIndex()
	snap := taskNeedSnapshot()
	ctx.byTask, ctx.byItem = snap.ByTask, snap.ByItem
	return ctx
}

// phoneJudge 是唯一的判定入口。tf / state 由调用方传进来，避免每个物品都重读一次任务表。
// 批量判定时请自己建一次上下文再调 phoneJudgeWithCtx —— 这个包装是给单条判定和单测用的。
func phoneJudge(tf *tasksFile, state taskState, id, name string) phoneLootRow {
	return phoneJudgeWithCtx(buildPhoneJudgeCtx(tf, state), id, name)
}

// phoneJudgeWithCtx 是判定本体：语义、字段、顺序与老 phoneJudge 完全一致，
// 只是「查什么」都从 ctx 里拿，不再每次重建。
func phoneJudgeWithCtx(ctx *phoneJudgeCtx, id, name string) phoneLootRow {
	if ctx == nil {
		ctx = buildPhoneJudgeCtx(nil, taskState{})
	}
	row := phoneLootRow{ID: id, Name: name, Verdict: phoneNone, Head: "数据里查不到"}
	items := ctx.items
	if items == nil {
		items = loadPhoneItems()
	}
	info := items.ByID[id]
	if info == nil && name != "" {
		info = items.Exact[normPhoneName(name)]
		if info != nil {
			row.ID = info.ID
		}
	}
	if info != nil {
		row.Name = info.Name
		row.Icon = info.Icon
		row.Slot = info.Slot
		row.Price = info.Price
		if info.Slot > 0 && info.Price > 0 {
			row.PerSlot = info.Price / int64(info.Slot)
		}
	}
	itemID := row.ID
	// known = 库里真有这件。false 时后面不许把 Verdict 从 phoneNone 改成 phoneDrop：
	// 「数据里查不到」和「没人要、可以卖」是两种完全不同的结论。
	known := info != nil

	// 1) 任务要：把「谁要它」列全，进行中的排前面
	// 走 byItem 反向索引（物品 id → 任务 id），不再遍历整张 byTask 表。
	//
	// FIR 只看「进行中且未完成」的任务：已完成的任务不再产生需求，
	// 未接取的任务也还没轮到用户去交。以前 fir 在 done 判断之前就算，
	// 于是做完的任务照样把 Head 顶成「必交（要战局中找到）」，物品永远卖不掉。
	var active, pending []string
	firActive := false
	if itemID != "" {
		for _, taskID := range ctx.byItem[itemID] {
			need := ctx.byTask[taskID][itemID]
			if need == nil {
				continue
			}
			if ctx.done[taskID] {
				continue
			}
			label := ctx.nameOf[taskID]
			if label == "" {
				label = taskID
			}
			if need.Count > 0 {
				label += " ×" + strconv.Itoa(need.Count)
			}
			if ctx.selected[taskID] {
				if need.FIR {
					firActive = true
				}
				active = append(active, label)
			} else {
				pending = append(pending, label)
			}
		}
	}
	sort.Strings(active)
	sort.Strings(pending)

	// 2) 藏身处要（只算已经建到的等级）
	var houseText string
	if itemID != "" {
		if idx := ctx.house; idx != nil {
			needs := filterHideoutNeeds(idx.HideoutOf(itemID), ctx.levels)
			total, parts := 0, []string{}
			for _, h := range needs {
				total += h.Qty
				parts = append(parts, h.ST+" "+strconv.Itoa(h.Lv)+" 级 ×"+strconv.Itoa(h.Qty))
			}
			if total > 0 {
				sort.Strings(parts)
				houseText = "藏身处要 " + strconv.Itoa(total) + " 件：" + strings.Join(parts, "、")
			}
		}
	}

	// 3) 能换 / 能造（作为材料被用掉）。这段**不属于**藏身处需求：
	// 藏身处不要、甚至 house 索引整个拿不到，只要 usedIn 有数据就照常提示 ——
	// 「这东西能拿去换/造」本身就是留下的理由。
	if itemID != "" {
		if extra := ctx.usedIn[itemID]; len(extra) > 0 {
			if len(extra) > 2 {
				extra = extra[:2]
			}
			row.Reasons = append(row.Reasons, "能换/能造："+strings.Join(extra, "、"))
		}
	}

	row.FIR = firActive
	switch {
	case len(active) > 0:
		row.Tasks = active
		if len(active) > 3 {
			active = active[:3]
		}
		row.Reasons = append([]string{"进行中任务要：" + strings.Join(active, "、")}, row.Reasons...)
		if firActive {
			row.Verdict, row.Head = phoneHand, "必交（要战局中找到）"
		} else {
			row.Verdict, row.Head = phoneKeep, "留着交任务"
		}
	case len(pending) > 0:
		row.Tasks = pending
		if len(pending) > 3 {
			pending = pending[:3]
		}
		row.Reasons = append([]string{"未完成任务要：" + strings.Join(pending, "、")}, row.Reasons...)
		row.Verdict, row.Head = phoneKeep, "留着（以后的任务要）"
	case houseText != "":
		row.Reasons = append([]string{houseText}, row.Reasons...)
		row.Verdict, row.Head = phoneKeep, "留着盖藏身处"
	case known:
		// 库里有这件、任务/藏身处都不要 → 只能卖。
		row.Verdict, row.Head = phoneDrop, "可以卖"
	}
	if row.Price > 0 {
		row.Reasons = append(row.Reasons, "PVE 跳蚤 "+moneyText(row.Price)+"，每格 "+moneyText(row.PerSlot))
	}
	return row
}

// moneyText 把 185000 写成 18.5 万，手机上不占宽度。
func moneyText(v int64) string {
	if v <= 0 {
		return "—"
	}
	if v >= 10000 {
		return strconv.FormatFloat(float64(v)/10000, 'f', 1, 64) + " 万"
	}
	return strconv.FormatInt(v, 10)
}
