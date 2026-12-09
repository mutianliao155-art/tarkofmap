package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// phone.go —— 手机「行动面板」：这趟带什么 / 做什么 / 刚拿到的留不留。
//
// 设计前提（别改回去）：
//   1. 手机不显示地图，只显示「要拿什么、拿到的东西留不留」。地图还在桌面端和手机地图页。
//   2. 判定逻辑只在 Go 里写一份（phoneJudge），前端只负责画。前端自己算一套必然会和这里分叉。
//   3. 截图识别走「读字」这条路：能读到物品名的界面（改装、交易、查看物品）都认；
//      背包格子只画图标不写名字，所以「刚拿到什么」的主路径是点清单里的「＋1」。
//      不认图标 —— item-icons 那 4992 张要网格定位 + 相似品区分，误判代价是「把要用的东西扔了」。
//   4. 第一次扫描只建基线、不报「刚拿到」，否则每局开头都会刷一百条你身上已经穿着的装备。

// ---------------------------------------------------------------------------
// 物品索引（一次解析，别在 handler 里反复读 4.5MB 的 items.json）
// ---------------------------------------------------------------------------

type phoneItemInfo struct {
	ID    string
	Name  string
	Short string
	Cat   string
	Icon  string
	Slot  int   // 占几格（sl 字段 "1 x 2" → 2）
	Price int64 // 默认 PVE 价（用户只玩 PVE）；pve 段没数才退回 PVP
	// PriceMode 记这次用的是哪一套价："pve" 或 ""（退回 PVP）。
	// 界面上要标出来，否则同一件东西和别处的报价对不上会被当成 bug。
	PriceMode string
	// Lootable 表示 items.json 的 ct 字段非空 —— 也就是它会在某个容器/箱子里刷出来。
	// 近战武器靠这个区分「局内能捡」和「只能任务奖励/Boss 掉落」。
	Lootable bool

	// 归一化名在建库时算一次就存下来。
	//
	// 以前 phoneItemInDesc / phoneItemByName / phoneFindItems / matchInSlotCats 都在循环里
	// 对全库（近万个别名 = 上万次 normPhoneName）现算：手机面板一轮要判几十条，
	// 每条都重复扫一遍全库。归一化是纯函数、输入只有名字，没理由每次重算。
	Norm         string // normPhoneName(Name)
	NormLen      int
	NormShort    string // normPhoneName(Short)
	NormShortLen int
}

// phoneNameNorm 是一个归一化名 + 它的字数（建库时算好，循环里直接用，不再 runeLen）。
type phoneNameNorm struct {
	Text string
	Len  int
}

// norms 返回全名与简称两个归一化名。返回数组值（不落地到堆），range 它零分配。
func (p *phoneItemInfo) norms() [2]phoneNameNorm {
	return [2]phoneNameNorm{{p.Norm, p.NormLen}, {p.NormShort, p.NormShortLen}}
}

// setNorms 预计算归一化名与字数。建库时调一次，热路径只读。
func (p *phoneItemInfo) setNorms() {
	p.Norm = normPhoneName(p.Name)
	p.NormLen = utf8.RuneCountInString(p.Norm)
	p.NormShort = normPhoneName(p.Short)
	p.NormShortLen = utf8.RuneCountInString(p.NormShort)
}

type phoneItemIndex struct {
	byID map[string]*phoneItemInfo
	// exact 只在「这个别名只对应一件东西」时才有值。
	// 早先是「先到先得」，而 items.json 是 map 迭代顺序随机 —— 同一张截图两次识别
	// 会给出不同的物品（「臂带」这一行有时变「臂带（蓝）」有时变「臂带（Beta）」）。
	exact map[string]*phoneItemInfo
	// aliases 记每个规范化别名可能对应的所有物品 id，用来判歧义。
	aliases map[string][]string
	// byCat 按物品类别分组：槽位已知时只在这一组里比对，噪声立刻掉一个量级。
	byCat  map[string][]*phoneItemInfo
	sorted []*phoneItemInfo // 只放名字（含英文/简称），长的在前
}

// phoneItemStore 缓存物品索引，按 items.json 的 sourceStamp 判重。
// 以前是 sync.Once：items.json 换了（/update-data）之后手机面板还在用启动时那份价格/图标/别名，
// 新物品认不出来、价格全是旧的，只能重启 exe。范式照 taskpoints.go。
var phoneItemStore struct {
	sync.Mutex
	idx   *phoneItemIndex
	stamp string
}

func loadPhoneItems() *phoneItemIndex {
	raw := loadLayerFile(exeFolder, "items.json")
	stamp := sourceStamp(raw)
	phoneItemStore.Lock()
	defer phoneItemStore.Unlock()
	if phoneItemStore.idx != nil && phoneItemStore.stamp == stamp {
		return phoneItemStore.idx
	}
	idx, ok := buildPhoneItems(raw)
	if !ok {
		// 解析失败不写缓存（否则一次坏文件就让整局判定退化成空），下次请求重试。
		if phoneItemStore.idx != nil {
			return phoneItemStore.idx
		}
		return idx
	}
	phoneItemStore.idx, phoneItemStore.stamp = idx, stamp
	return idx
}

var phoneSlotRe = regexp.MustCompile(`(\d+)\s*[xX×*]\s*(\d+)`)

func buildPhoneItems(raw []byte) (*phoneItemIndex, bool) {
	idx := &phoneItemIndex{byID: map[string]*phoneItemInfo{}, exact: map[string]*phoneItemInfo{}, aliases: map[string][]string{}, byCat: map[string][]*phoneItemInfo{}}
	var file struct {
		Items map[string]struct {
			N  string `json:"n"`
			E  string `json:"e"`
			S  string `json:"s"`
			C  string `json:"c"`
			IC string `json:"ic"`
			SL string `json:"sl"`
			CT []string `json:"ct"`
			PV struct {
				B  int64 `json:"b"`
				F  int64 `json:"f"`
				AV int64 `json:"av"`
			} `json:"pv"`
			PVE struct {
				B  int64 `json:"b"`
				F  int64 `json:"f"`
				AV int64 `json:"av"`
			} `json:"pve"`
		} `json:"items"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &file) != nil {
		logEvent("phone: items.json 解析失败，判定只剩任务/藏身处")
		return idx, false
	}
	for id, v := range file.Items {
		info := &phoneItemInfo{ID: id, Name: strings.TrimSpace(v.N), Short: strings.TrimSpace(v.S), Cat: v.C, Icon: v.IC, Slot: 1, Lootable: len(v.CT) > 0}
		info.setNorms()
		if m := phoneSlotRe.FindStringSubmatch(v.SL); len(m) == 3 {
			w, _ := strconv.Atoi(m[1])
			h, _ := strconv.Atoi(m[2])
			if w > 0 && h > 0 && w*h <= 64 {
				info.Slot = w * h
			}
		}
		// 价格默认按 PVE 算（用户只玩 PVE）：pve 段有数就用 pve，
		// 没有才退回 pv（PVP 跳蚤 → 均价 → 基础价）。两者价差能到几倍，
		// 混用会让「值不值钱」的判断整体失真。
		switch {
		case v.PVE.F > 0:
			info.Price = v.PVE.F
			info.PriceMode = "pve"
		case v.PVE.AV > 0:
			info.Price = v.PVE.AV
			info.PriceMode = "pve"
		case v.PVE.B > 0:
			info.Price = v.PVE.B
			info.PriceMode = "pve"
		case v.PV.F > 0:
			info.Price = v.PV.F
		case v.PV.AV > 0:
			info.Price = v.PV.AV
		case v.PV.B > 0:
			info.Price = v.PV.B
		}
		idx.byID[id] = info
		if info.Cat != "" {
			idx.byCat[info.Cat] = append(idx.byCat[info.Cat], info)
		}
		for _, cand := range []string{v.N, v.E, v.S} {
			cand = strings.TrimSpace(cand)
			if runeLen(cand) < 2 {
				continue
			}
			norm := normPhoneName(cand)
			if norm == "" {
				continue
			}
			idx.aliases[norm] = append(idx.aliases[norm], id)
			// 别名条目的 Short 存的就是归一化后的名字（bestPhoneMatch 直接拿它做包含比对），
			// 同时把 Norm/NormLen 填上：phoneItemInDesc / phoneFindItems 遍历的就是这张表。
			idx.sorted = append(idx.sorted, &phoneItemInfo{
				ID: id, Name: cand, Short: norm,
				Norm: norm, NormLen: utf8.RuneCountInString(norm),
				NormShort: norm, NormShortLen: utf8.RuneCountInString(norm),
			})
		}
	}
	// 只有唯一指向一件物品的别名才进 exact。歧义别名（「臂带」→ 臂带（Beta）/（蓝）/（为了全人类））
	// 一律不给精确命中 —— 光一个「臂带」根本没法知道是哪条，硬猜就是凭空造物品。
	for norm, ids := range idx.aliases {
		if len(ids) != 1 {
			continue
		}
		idx.exact[norm] = idx.byID[ids[0]]
	}
	sort.SliceStable(idx.sorted, func(i, j int) bool {
		ri, rj := runeLen(idx.sorted[i].Name), runeLen(idx.sorted[j].Name)
		if ri != rj {
			return ri > rj
		}
		return idx.sorted[i].Name < idx.sorted[j].Name
	})
	// byCat 是 map 迭代攒出来的，同一长度的两个候选谁先被看到是随机的。
	// matchInSlotCats 用「严格大于」择优，长度打平时就会留先到的那个 ——
	// 于是同一张图两次扫可能给出不同的涂装。按名字排序把它钉死。
	for cat := range idx.byCat {
		list := idx.byCat[cat]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Name != list[j].Name {
				return list[i].Name < list[j].Name
			}
			return list[i].ID < list[j].ID
		})
	}
	logEvent("phone: 物品索引 %d 件 / %d 个名字 / %d 个无歧义别名", len(idx.byID), len(idx.sorted), len(idx.exact))
	return idx, true
}

// normPhoneName 把 OCR 读出来的「车 载 急 救 包」压成「车载急救包」，丢掉标点与空格。
func normPhoneName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	rs := []rune(s)
	for i, r := range rs {
		// OCR 把连字符认成汉字「一」：「CR-MK2突击型」→「CR一MK2突击型」。
		// 只在它两边都是 ASCII 字母数字时才丢（「一」当汉字用的场合没有这种邻居）。
		//
		// 这段必须放在写汉字的分支**之前**：`一` 落在 0x4e00~0x9fff 里，先写进 builder
		// 再 continue 是撤不回来的 —— 那正是「CR一MK2」归一不成「crmk2」的原因。
		if r == '一' || r == '—' || r == '–' || r == '－' {
			prevOK := i > 0 && isASCIIAlnum(rs[i-1])
			nextOK := i+1 < len(rs) && isASCIIAlnum(rs[i+1])
			if prevOK && nextOK {
				continue
			}
		}
		// 全角数字（０-９）先折成半角，否则「车载急救包 ２」里那个２会被整段滤掉，
		// 归一化结果少一位，跟库里的名字永远对不上。
		if d := digitValue(r); d >= 0 {
			b.WriteRune('0' + rune(d))
			continue
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			b.WriteRune(unicode.ToLower(r))
		case r >= 0x4e00 && r <= 0x9fff:
			b.WriteRune(r)
		case r == '·' || r == '・':
			continue
		}
	}
	return b.String()
}

func isASCIIAlnum(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// ---------------------------------------------------------------------------
// 判定：这个物品留不留
// ---------------------------------------------------------------------------

const (
	phoneHand = "hand" // 必交（任务要，可能还要 FIR）
	phoneKeep = "keep" // 留着
	phoneDrop = "drop" // 只值钱，可以卖
	phoneNone = "none" // 数据里查不到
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
	levels map[string]int
}

// buildPhoneJudgeCtx 建一份判定上下文（一次请求一次）。
func buildPhoneJudgeCtx(tf *tasksFile, state taskState) *phoneJudgeCtx {
	ctx := &phoneJudgeCtx{
		selected: make(map[string]bool, len(state.IDs)),
		done:     make(map[string]bool, len(state.Done)),
		nameOf:   map[string]string{},
		items:    loadPhoneItems(),
		house:    loadItemNeeds(exeFolder),
		levels:   loadHideoutLevels(),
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
	ctx.byTask, ctx.byItem = snap.byTask, snap.byItem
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
	info := items.byID[id]
	if info == nil && name != "" {
		info = items.exact[normPhoneName(name)]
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

	// 1) 任务要：把「谁要它」列全，进行中的排前面
	// 走 byItem 反向索引（物品 id → 任务 id），不再遍历整张 byTask 表。
	var active, pending []string
	fir := false
	if itemID != "" {
		for _, taskID := range ctx.byItem[itemID] {
			need := ctx.byTask[taskID][itemID]
			if need == nil {
				continue
			}
			if need.FIR {
				fir = true
			}
			label := ctx.nameOf[taskID]
			if label == "" {
				label = taskID
			}
			if need.Count > 0 {
				label += " ×" + strconv.Itoa(need.Count)
			}
			if ctx.done[taskID] {
				continue
			}
			if ctx.selected[taskID] {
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
	if idx := ctx.house; idx != nil && itemID != "" {
		needs := filterHideoutNeeds(idx.HouseRaw[itemID], ctx.levels)
		total, parts := 0, []string{}
		for _, h := range needs {
			total += h.Qty
			parts = append(parts, h.ST+" "+strconv.Itoa(h.Lv)+" 级 ×"+strconv.Itoa(h.Qty))
		}
		if total > 0 {
			sort.Strings(parts)
			houseText = "藏身处要 " + strconv.Itoa(total) + " 件：" + strings.Join(parts, "、")
		}
		// 3) 能换 / 能造（作为材料被用掉）
		if extra := idx.UsedIn[itemID]; len(extra) > 0 {
			if len(extra) > 2 {
				extra = extra[:2]
			}
			row.Reasons = append(row.Reasons, "能换/能造："+strings.Join(extra, "、"))
		}
	}

	row.FIR = fir
	switch {
	case len(active) > 0:
		row.Tasks = active
		if len(active) > 3 {
			active = active[:3]
		}
		row.Reasons = append([]string{"进行中任务要：" + strings.Join(active, "、")}, row.Reasons...)
		if fir {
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
	case row.Verdict == phoneNone:
		row.Verdict, row.Head = phoneDrop, "可以卖"
	}
	if row.Verdict == phoneNone {
		row.Verdict = phoneDrop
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

// ---------------------------------------------------------------------------
// 已拿清单（phone-loot.json）：手机和电脑共用一份，换局清空
// ---------------------------------------------------------------------------

type phoneLootSaved struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
	At    int64  `json:"at,omitempty"`
	// Text 存下当时认出来的那行 OCR 原文。已拿清单要跨设备、跨重启，
	// 不存下来的话回到「拿到」页就只剩结果，认错了没法回看是读歪还是匹配歪。
	Text string `json:"text,omitempty"`
}

type phoneLootFile struct {
	Raid     string              `json:"raid"`
	Items    []phoneLootSaved    `json:"items"`
	Packed   map[string][]string `json:"packed"` // 任务 id → 已经带上的东西（名字）
	Baseline bool                `json:"baseline"`
	At       int64               `json:"at"`
}

var phoneLootStore struct {
	sync.Mutex
	loaded bool
	data   phoneLootFile
}

func phoneLootPath() string {
	return filepath.Join(exeFolder, "phone-loot.json")
}

func clonePacked(in map[string][]string) map[string][]string {
	out := map[string][]string{}
	for k, v := range in {
		out[k] = append([]string{}, v...)
	}
	return out
}

// clonePhoneLoot 深拷贝一份清单：Items 切片和 Packed 里的每个子切片都要另开一份。
//
// 为什么必须拷贝：清单是「内存缓存 + 磁盘文件」双份，而 Items 是切片。
// 以前热路径只拷了 Packed，Items 直接共享底层数组，于是 A 请求 append 出来的元素
// 会出现在 B 请求拿到的列表里、A 的 del 会改掉 B 正在序列化的数据 ——
// 表现是「删掉的东西又回来了」「同一件东西出现两次」这种没法复现的错乱。
func clonePhoneLoot(in phoneLootFile) phoneLootFile {
	out := in
	out.Items = append([]phoneLootSaved{}, in.Items...)
	out.Packed = clonePacked(in.Packed)
	if out.Packed == nil {
		out.Packed = map[string][]string{}
	}
	return out
}

func loadPhoneLoot() phoneLootFile {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	return loadPhoneLootLocked()
}

// loadPhoneLootLocked 是 loadPhoneLoot 的无锁版本，只能给已经持锁的调用方用
// （updatePhoneLoot 在锁里既要读又要写，再调带锁的那份就是自己等自己）。
func loadPhoneLootLocked() phoneLootFile {
	if phoneLootStore.loaded {
		return clonePhoneLoot(phoneLootStore.data)
	}
	var data phoneLootFile
	if raw, err := os.ReadFile(phoneLootPath()); err == nil && json.Valid(raw) {
		if json.Unmarshal(raw, &data) == nil {
			// 读到坏文件就当空的重来，别让手机端整块白屏
		}
	}
	if data.Packed == nil {
		data.Packed = map[string][]string{}
	}
	data.Items = append([]phoneLootSaved{}, data.Items...)
	phoneLootStore.loaded = true
	phoneLootStore.data = clonePhoneLoot(data)
	return clonePhoneLoot(data)
}

func savePhoneLoot(data phoneLootFile) error {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	return savePhoneLootLocked(data)
}

// savePhoneLootLocked 是 savePhoneLoot 的无锁版本（同上，只能给已持锁的调用方用）。
//
// 写盘走 writeFileAtomic：以前是手写 `phone-loot.json.tmp` + os.Rename，固定临时名
// 让「抓一张」和手机上的 +1 / 删除 互相截断对方的内容（见 atomicfile.go 的说明）。
func savePhoneLootLocked(data phoneLootFile) error {
	if data.Packed == nil {
		data.Packed = map[string][]string{}
	}
	if data.Items == nil {
		data.Items = []phoneLootSaved{}
	}
	data.At = time.Now().Unix()
	// 缓存里存一份深拷贝：调用方手里那份还会被继续改（比如 handler 直接把 data 编成响应），
	// 共享底层数组就等于把缓存也改了。
	phoneLootStore.data = clonePhoneLoot(data)
	phoneLootStore.loaded = true
	out, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return writeFileAtomic(phoneLootPath(), out)
}

// updatePhoneLoot 是改已拿清单的唯一入口：持同一把 phoneLootMu 完成
// load → fn(&data) → 写盘 → 更新内存缓存。
//
// 以前每个写点各写一遍「load → 改 → savePhoneLoot」，两个请求交错时后写的那个
// 用自己那份旧快照把前一个的结果整份盖掉（手机连点 +1、同时桌面「抓一张」就会丢条目）。
// fn 里不要再调 loadPhoneLoot / savePhoneLoot / updatePhoneLoot（会死锁）；
// 要报「参数不对」就返回 phoneLootBadRequest，handler 会翻成 400。
func updatePhoneLoot(fn func(*phoneLootFile) error) (phoneLootFile, error) {
	phoneLootStore.Lock()
	defer phoneLootStore.Unlock()
	data := loadPhoneLootLocked()
	if err := fn(&data); err != nil {
		return data, err
	}
	if err := savePhoneLootLocked(data); err != nil {
		return data, err
	}
	return loadPhoneLootLocked(), nil
}

// phoneLootBadRequest 是「这次请求本身不合法」的标记（缺 name / 未知 action）。
// handler 靠它区分 400 和 500：参数错不该报成「保存失败」。
type phoneLootBadRequest string

func (e phoneLootBadRequest) Error() string { return string(e) }

// ensurePhoneRaid 换局就清空已拿清单：同一局的识别结果才是「刚拿到的」。
func ensurePhoneRaid(raidID string) phoneLootFile {
	data := loadPhoneLoot()
	if raidID == "" || data.Raid == raidID {
		return data
	}
	// 换局清空也走 updatePhoneLoot：两次 load 之间可能已经有人换过局/记过账，
	// 在锁里再确认一次，别把别人刚记下的东西清掉。
	updated, err := updatePhoneLoot(func(f *phoneLootFile) error {
		if f.Raid == raidID {
			return nil // 别人已经换过局了，这次什么都不用做
		}
		logEvent("phone: 换局 %q → %q，清空已拿清单（旧 %d 条）", f.Raid, raidID, len(f.Items))
		f.Raid = raidID
		f.Items = []phoneLootSaved{}
		f.Packed = map[string][]string{}
		f.Baseline = false
		return nil
	})
	if err != nil {
		logEvent("phone: 换局清空已拿清单写盘失败: %v", err)
		return data
	}
	return updated
}

// ---------------------------------------------------------------------------
// 截图识别
// ---------------------------------------------------------------------------

type phoneScanItem struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Count int    `json:"count,omitempty"`
	// Text 是这一行 OCR 的原文，用来在「拿到」页上给用户看「我认的是这行字」。
	// 认错了能一眼看出是 OCR 读歪了还是匹配错了，不然只能靠猜。
	Text string `json:"text,omitempty"`
}

type phoneSnapReply struct {
	OK       bool            `json:"ok"`
	Error    string          `json:"error,omitempty"`
	File     string          `json:"file,omitempty"`
	Rows     int             `json:"rows"`
	Total    int             `json:"total"`
	New      []phoneLootRow  `json:"new"`
	Items    []phoneLootRow  `json:"items"`
	Baseline bool            `json:"baseline"`
	At       int64           `json:"at"`
}

var phoneLastSnap struct {
	sync.Mutex
	reply phoneSnapReply
}

// phoneSlotLabels 是装备界面上「槽位名」而不是物品名的那批字。
// 它们和物品名长得一样（「臂带」「狗牌」），以前会被当成物品认出来，
// 于是背包里明明没有臂带，清单里却冒出「臂带（为了全人类）」。
// 判据：这些词单独成行时一定是槽位/分栏标签，永远是噪声。
var phoneSlotLabels = map[string]bool{}

// phoneSlotList 与 phoneSlotLabels 同源，但保留顺序，供「OCR 认错一个字」时做模糊比对。
var phoneSlotList []string

var phoneSlotOnce sync.Once

func initPhoneSlotLabels() {
	phoneSlotOnce.Do(func() {
		for _, s := range []string{
			"耳机", "臂带", "狗牌", "头部装备", "面部装备", "眼部装备", "身体护甲",
			"战术胸挂", "枪套", "刀鞘", "口袋", "背包", "特殊装备栏", "保险箱",
			"主武器吊索", "主武器背部", "快捷栏", "容器", "装备", "总览",
			"健康", "技能", "地图", "任务", "成就", "转生", "返回", "抽屉",
			"搜索中", "尚未搜索", "买入", "卖出", "全部", "商城",
		} {
			n := normPhoneName(s)
			phoneSlotLabels[n] = true
			phoneSlotList = append(phoneSlotList, n)
		}
	})
}

// phoneSlotLabelOf 判断这一行是不是槽位标签，是就返回它的规范写法。
// OCR 会认错字（「特殊装备栏」→「特殊装各栏」），所以精确比对之后还要允许 1 个字的差错
// —— 槽位标签都是 2~5 个字的短词，错一个字仍然唯一可辨。
func phoneSlotLabelOf(text string) string {
	initPhoneSlotLabels()
	norm := normPhoneName(text)
	if norm == "" {
		return ""
	}
	if phoneSlotLabels[norm] {
		return norm
	}
	if runeLen(norm) < 3 {
		return ""
	}
	for _, lab := range phoneSlotList {
		if runeLen(lab) < 3 {
			continue
		}
		if d := editDistance(norm, lab, 1); d <= 1 {
			return lab
		}
	}
	return ""
}

// phoneDigitsOnly 判断一行是不是纯数字（耐久 54/54、数量 32 这类肯定不是物品名）。
func phoneDigitsOnly(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// phoneMatchRows 把一张截图的 OCR 行压成物品列表。
//
// 三条硬规则，都是踩过的坑：
//  1. **一行最多出一件。** 以前一行能扩到 4 件，于是 `6L2ø`（OCR 把 6L23 认残）一次
//     吐出 6L20/6L23/6L23黑红/6L29 四个弹匣，`EXFIL` 吐四件护具 —— 清单比背包长。
//  2. **槽位标签不算物品。** 「臂带」「狗牌」是装备栏的分区名。
//  3. **歧义别名不猜。** 「臂带」在库里对应 6 件不同的臂带，光凭这两个字无从判断，
//     猜一个就是凭空造物品。只有唯一指向的别名才允许精确命中。
func phoneMatchRows(rows []ocrRow) []phoneScanItem {
	idx := loadPhoneItems()
	if idx == nil {
		return nil
	}
	initPhoneSlotLabels()
	// 先把所有槽位标签挑出来，后面每行都用它算「我在哪个槽下面」。
	var tags []ocrRow
	for _, row := range rows {
		if phoneSlotLabelOf(row.Text) != "" {
			tags = append(tags, row)
		}
	}
	hits := map[string]*phoneScanItem{}
	order := []string{}
	for _, row := range rows {
		norm := normPhoneName(row.Text)
		if runeLen(norm) < 2 || phoneDigitsOnly(norm) {
			continue
		}
		if phoneSlotLabelOf(row.Text) != "" {
			continue
		}
		info := bestPhoneMatchWithSlot(idx, norm, tags, row)
		if info == nil {
			continue
		}
		if _, dup := hits[info.ID]; dup {
			continue
		}
		hits[info.ID] = &phoneScanItem{ID: info.ID, Name: info.Name, Count: 1, Text: row.Text}
		order = append(order, info.ID)
	}
	out := make([]phoneScanItem, 0, len(order))
	for _, id := range order {
		out = append(out, *hits[id])
	}
	return out
}

// bestPhoneMatchWithSlot 先按纯文本规则认；认不出来（或撞上歧义）再用槽位收敛。
func bestPhoneMatchWithSlot(idx *phoneItemIndex, norm string, tags []ocrRow, row ocrRow) *phoneItemInfo {
	if info := bestPhoneMatch(idx, norm); info != nil {
		return info
	}
	hint := phoneSlotHint(tags, row)
	// 槽位已知就先在「这个槽位能装的类别」里找。噪声行（「0成就」「孬物资」）
	// 一旦落进「口袋」，拿 5 个字的短串去整个物品库里模糊比对必然撞出东西，
	// 限定在医疗/弹药十几件里就撞不出假货了。
	if hint != "" {
		if info := matchInSlotCats(idx, norm, hint); info != nil {
			return info
		}
	}
	// 兜底：用别名候选 + 槽位筛。只对「本来就是这个别名」的行有效，不做全库模糊。
	ids := idx.aliases[norm]
	if len(ids) == 0 {
		return nil
	}
	return phonePickBySlot(idx, ids, hint)
}

// matchInSlotCats 在这个槽位允许的类别里做「包含 / 双向前缀」比对。
func matchInSlotCats(idx *phoneItemIndex, norm, hint string) *phoneItemInfo {
	cats := phoneSlotCats[hint]
	if len(cats) == 0 {
		return nil
	}
	var best *phoneItemInfo
	bestLen := 0
	for _, cat := range cats {
		for _, info := range idx.byCat[cat] {
			// 归一化名在建库时就算好了（info.norms），这里不再对全库调 normPhoneName。
			for _, cand := range info.norms() {
				a := cand.Text
				if cand.Len < 3 {
					continue
				}
				ok := strings.Contains(norm, a) // 库名整个出现在这一行里
				if !ok {
					// OCR 只读到半截：库名以这行为前缀（「SAS硬盘」之于「SAS硬盘64G」），
					// 或者这行是库名的一部分（「弹簧刀」之于「Eberlestock F5 弹簧刀 背包」）。
					rest := cand.Len - runeLen(norm)
					// 前缀补全至少要 3 个字：「ps」补成「ps12a」是型号级别的错认
					//（5.45 步枪弹 → 12.7 亚音速弹），「6l2」补成「6l20」才是 OCR 截断。
					if rest >= 0 && rest <= 3 && runeLen(norm) >= 3 && strings.HasPrefix(a, norm) {
						ok = true
					} else if rest < 0 && -rest <= 3 && runeLen(norm) >= 3 && strings.Contains(a, norm) {
						// 两字短串绝不做「部分包含」：「PS」会命中「PS12B」，把口袋里的
						// 5.45 PS 说成 12.7x55 的亚音速弹 —— 宁可这一行不认。
						ok = true
					}
				}
				if ok && cand.Len > bestLen {
					bestLen, best = cand.Len, info
				}
			}
		}
	}
	if best != nil {
		return best
	}
	// 最后一道：整行只差一两个字。装备界面的短名是「M7290」「CR MK2突击型」这种
	// 字母+数字混排，OCR 常把 9 认成 g、C 认成 p（「m72g2」「pr一mk2突击型」），
	// 前缀/包含都对不上。限定在当前槽位的类别里做小距离比对，撞不出假货。
	// 八字以下不做：两三个字的东西差一个字就是另一件了。
	if runeLen(norm) < 4 {
		return nil
	}
	bestDist, bestLen := 3, 0
	for _, cat := range cats {
		for _, info := range idx.byCat[cat] {
			for _, cand := range info.norms() {
				if cand.Len < 4 {
					continue
				}
				d := editDistance(norm, cand.Text, 2)
				if d > 2 {
					continue
				}
				if d < bestDist || (d == bestDist && cand.Len > bestLen) {
					bestDist, bestLen, best = d, cand.Len, info
				}
			}
		}
	}
	return best
}

// bestPhoneMatch 从一行 OCR 文本里挑出**唯一**最可能的那件物品。
// 顺序：无歧义全等 → 行里包含的最长库名 → 库名以该行为前缀且剩余最短（OCR 截断）。
//
// 所有三条规则都先过「歧义闸」：如果一个名字在库里指向多件不同物品
//（「BEAR」指向 34 件、「EXFIL」8 件、「臂带」6 件），这行文本本身就不含
// 足以分辨的信息。以前它在包含规则里会随手命中排在前面的那件，
// 于是背包里的臂带标签变成「臂带（Beta）」、BEAR 狗牌变成「BEAR 两片式狗牌」。
func bestPhoneMatch(idx *phoneItemIndex, norm string) *phoneItemInfo {
	if idx.isAmbiguous(norm) {
		// 还有一种「安全歧义」：候选虽然多，但都是同一类东西的变体
		//（「6L23」→ 普通弹匣 / 黑红弹匣，「绷带」→ 军用 / 无菌）。
		// 这时取一件代表作就够了 —— 用户要判断的是「这玩意值不值得捡」，
		// 光一个「6L23」也不可能知道具体是哪个涂装。
		// 跨类别的歧义（「BEAR」→ 狗牌/棒球帽/臂带/录音带）仍然拒绝。
		if rep := idx.sameCatRep(norm); rep != nil {
			return rep
		}
		return nil
	}
	if info, ok := idx.exact[norm]; ok {
		return info
	}
	// 包含：库名整个出现在这一行里。取最长的那个（越具体越可信）：
	// 「6L23 5.45x39 AK-74 30发弹匣」同时被「6L23」和「6L23 5.45x39」命中时选后者。
	var best *phoneItemInfo
	bestLen := 0
	for _, cand := range idx.sorted {
		cn := cand.Short
		if runeLen(cn) < 3 || !strings.Contains(norm, cn) {
			continue
		}
		if idx.isAmbiguous(cn) {
			continue
		}
		if l := runeLen(cn); l > bestLen {
			if info := idx.byID[cand.ID]; info != nil {
				bestLen, best = l, info
			}
		}
	}
	if best != nil {
		return best
	}
	// 反向前缀 / 反包含：OCR 把长名字读短了。
	// 「SAS硬盘」之于「SAS硬盘64G」是前缀；「弹簧刀」之于「F5 弹簧刀」是中间一段 ——
	// 装备界面里物品名常常只剩后两个字（格子太窄），前缀比对抓不到。
	// 两种都只接受剩余 3 字以内，否则「6l2」会把「6L23 …30发弹匣」当命中。
	if runeLen(norm) < 3 {
		return nil
	}
	var alt *phoneItemInfo
	altRest := 1 << 30
	for _, cand := range idx.sorted {
		cn := cand.Short
		if runeLen(cn) < 3 {
			continue
		}
		if !strings.HasPrefix(cn, norm) && !strings.Contains(cn, norm) {
			continue
		}
		if idx.isAmbiguous(cn) {
			continue
		}
		if rest := runeLen(cn) - runeLen(norm); rest >= 0 && rest < altRest {
			if info := idx.byID[cand.ID]; info != nil {
				altRest, alt = rest, info
			}
		}
	}
	if alt != nil && altRest <= 3 {
		return alt
	}
	return nil
}

// phoneSlotCats 把槽位名映射到它可能装的物品类别。
// 装备界面的硬规律：物品名永远画在槽位标签正下方（实测 26~30px，窗口缩放后同步变化）。
// 于是「这行文字属于哪个槽位」是可算的 —— 歧义别名（臂带/BEAR/OTV/EXFIL）
// 就能靠槽位类别收敛到唯一一件，而不是瞎猜。
var phoneSlotCats = map[string][]string{
	"头部装备": {"防弹头盔", "头盔配件", "面罩", "头部装饰"},
	"面部装备": {"面罩", "面部装备", "头部装饰"},
	"眼部装备": {"眼镜", "眼部装备"},
	"身体护甲": {"防弹衣", "护甲", "装备组件"},
	// 战术胸挂是个 6 列大网格，弹匣/手雷/药全挂在它下面，类别必须给全。
	"战术胸挂": {"胸挂", "战术胸挂", "弹匣", "弹药", "弹药包", "投掷物", "医疗物品", "钥匙", "交换用物品", "武器"},
	"臂带":   {"臂带"},
	"狗牌":   {"狗牌"},
	"耳机":   {"耳机"},
	"枪套":   {"枪套"},
	"刀鞘":   {"近战武器"},
	"背包":   {"背包"},
	"特殊装备栏": {"特殊装备", "任务剧情道具"},
	"保险箱":  {"安全箱"},
	"口袋":   {"弹药", "投掷物", "医疗物品", "交换用物品", "钥匙", "食品", "弹药包"},
}

// phoneSlotHint 算出这一行属于哪个槽位：在它上方 8~160px 内、竖向最近的那个槽位标签。
// 横向给 600px 余量 —— 战术胸挂是个 6 列大网格，第 3 列的弹匣离标签 480px 远，
// 但它仍然挂在那个标签下面；而「枪套」(x≈1022) 离右边的摄像头 (x≈1743) 有 723px，
// 必须排除，否则「摄像头」会被认成装在枪套里。
// 竖向优先、横向只做排除与平分：特殊装备栏的标签比它下面的物品高出 123px，
// 那仍然比 100px 外的「枪套」更可信。
func phoneSlotHint(tags []ocrRow, row ocrRow) string {
	best := ""
	bestDy := 1e18
	bestDx := 1e18
	for _, t := range tags {
		dy := row.Y - t.Y
		if dy < 8 || dy > 160 {
			continue
		}
		dx := (t.X + t.W/2) - (row.X + row.W/2)
		if dx < 0 {
			dx = -dx
		}
		if dx > 600 {
			continue
		}
		if dy < bestDy-6 || (dy < bestDy+6 && dx < bestDx) {
			bestDy, bestDx = dy, dx
			best = normPhoneName(t.Text)
		}
	}
	// 模糊比对过的标签（「特殊装各栏」）在 tags 里存的是原文，这里再规整一次。
	if best != "" {
		if lab := phoneSlotLabelOf(best); lab != "" {
			return lab
		}
	}
	return best
}

// phonePickBySlot 在有歧义的候选里，按槽位类别挑出唯一的那个。
// 返回 nil 表示槽位也救不了（候选跨了不同类别），这时宁可不认。
//
// 全程按 id 排序后再挑，保证同一张图两次识别结果一致 ——
// ids 来自 map 迭代，不排序会「同样的背包，清单却在变」。
func phonePickBySlot(idx *phoneItemIndex, ids []string, hint string) *phoneItemInfo {
	if hint == "" || len(ids) == 0 {
		return nil
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	wantCats := phoneSlotCats[hint]
	want := map[string]bool{}
	for _, c := range wantCats {
		want[c] = true
	}
	// 第一轮：类别对得上。这一轮最硬 —— 「臂带」槽只会装臂带。
	var hits []*phoneItemInfo
	for _, id := range sorted {
		info := idx.byID[id]
		if info == nil || !want[info.Cat] {
			continue
		}
		hits = append(hits, info)
	}
	// 第二轮：名字里含槽位名。狗牌是「交换用物品」类，只能靠名字认（「BEAR 狗牌」含「狗牌」）。
	if len(hits) == 0 {
		for _, id := range sorted {
			info := idx.byID[id]
			if info == nil {
				continue
			}
			if strings.Contains(normPhoneName(info.Name), hint) {
				hits = append(hits, info)
			}
		}
	}
	if len(hits) == 0 {
		return nil
	}
	// 候选跨了不同类别就说明这个名字不含分辨信息 —— 但有一个例外值得救：
	// 「PS」在口袋下同时命中「弹药」（单颗子弹）和「弹药包」（整盒）。
	// 装备界面的口袋/胸挂放的是散弹，弹盒只会出现在背包；取最贵的那件会把
	// 口袋里的 63 发散弹报成 120 发整盒（价差 3 倍，判断全歪）。
	// 所以跨类别时按固定优先级收敛，收敛不了才放弃。
	if pick := phonePickCrossCat(hits); pick != nil {
		return pick
	}
	cat := hits[0].Cat
	for _, h := range hits[1:] {
		if h.Cat != cat {
			return nil
		}
	}
	// 还有多件同名（「BEAR 狗牌」在库里重复 20 多条）就按名字收成一个；
	// 名字都不同（OTV 通用/林地迷彩）就取最值钱的那件当代表 —— 判断"留还是卖"够用了。
	seen := map[string]bool{}
	var uniq []*phoneItemInfo
	for _, h := range hits {
		if seen[h.Name] {
			continue
		}
		seen[h.Name] = true
		uniq = append(uniq, h)
	}
	best := uniq[0]
	for _, h := range uniq[1:] {
		if h.Price > best.Price {
			best = h
		}
	}
	return best
}

// phoneCrossCatRank 跨类别歧义的收敛顺序：数字小的优先。
// 只登记**同一件东西的不同包装形态**，也就是「散装 / 整盒」这唯一一类：
// 口袋和胸挂装的是散弹散药，整盒只会在背包里，所以同名的「弹药」永远比「弹药包」更可能是眼前这件。
// 别的跨类别歧义（「BEAR」→ 狗牌/臂带/录音带）是真歧义，表里查不到就照旧放弃。
var phoneCrossCatRank = map[string]int{
	"弹药":  0,
	"弹药包": 1,
	"医疗物品": 0,
}

// phonePickCrossCat 在跨类别的候选里，按「包装形态」优先级收敛到一组。
// 收敛不了（有表外类别、或收敛后仍跨类）返回 nil，让调用方照旧放弃。
func phonePickCrossCat(hits []*phoneItemInfo) *phoneItemInfo {
	if len(hits) < 2 {
		return nil
	}
	bestRank := -1
	for _, h := range hits {
		r, ok := phoneCrossCatRank[h.Cat]
		if !ok {
			return nil
		}
		if bestRank < 0 || r < bestRank {
			bestRank = r
		}
	}
	var group []*phoneItemInfo
	cat := ""
	for _, h := range hits {
		if phoneCrossCatRank[h.Cat] != bestRank {
			continue
		}
		if cat == "" {
			cat = h.Cat
		} else if h.Cat != cat {
			return nil
		}
		group = append(group, h)
	}
	if len(group) == 0 {
		return nil
	}
	seen := map[string]bool{}
	best := group[0]
	for _, h := range group {
		if seen[h.Name] {
			continue
		}
		seen[h.Name] = true
		if h.Price > best.Price || (h.Price == best.Price && h.ID < best.ID) {
			best = h
		}
	}
	return best
}

// isAmbiguous 判断这个规范化名字在库里是否指向多件不同物品。
func (idx *phoneItemIndex) isAmbiguous(norm string) bool {
	ids := idx.aliases[norm]
	if len(ids) < 2 {
		return false
	}
	// 同名不同 id 但其实是同一件（items.json 里有重复条目），不算歧义。
	first := ids[0]
	for _, id := range ids[1:] {
		if id != first {
			return true
		}
	}
	return false
}

// sameCatRep 在「同类别变体」的歧义里挑一件代表作：取最值钱的。
// 价格相同就按 id 字典序取，保证同一张图两次识别给同一个结果 ——
// items.json 是 map 迭代，不排序的话「BEAR 狗牌」有 20 多个同价候选，
// 每次扫都会换一个 id，用户看到的就是「同样的背包，清单却在变」。
// 跨类别返回 nil —— 那说明这个名字本身不含足以分辨的信息。
func (idx *phoneItemIndex) sameCatRep(norm string) *phoneItemInfo {
	ids := idx.aliases[norm]
	if len(ids) == 0 {
		return nil
	}
	// 纯 ASCII 的短名（「PS」「OTV」「EXFIL」）不做这个妥协：它们的变体是**不同口径 / 不同型号**，
	// 猜错等于报错货。「PS」有 5 个候选（5.45 / 7.62 / 9x18 / 两个弹药包），
	// 随手取一件就会把口袋里的 AK 弹说成 PM 手枪弹。
	// 中文短名（「臂带」「绷带」「干扰器」）的变体才是同一件东西的涂装/牌子，取代表有意义。
	if asciiOnly(norm) && runeLen(norm) <= 4 {
		return nil
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	cat := ""
	var best *phoneItemInfo
	for _, id := range sorted {
		info := idx.byID[id]
		if info == nil {
			continue
		}
		if cat == "" {
			cat = info.Cat
		} else if info.Cat != cat {
			return nil
		}
		if best == nil || info.Price > best.Price {
			best = info
		}
	}
	return best
}

// phoneSnap 按一次截图键，等新文件出来，再 OCR。返回新截图路径。
func phoneSnap(folder string) (string, []ocrRow, error) {
	if !foregroundTarkov() {
		return "", nil, errPhoneSnap("游戏不在前台：先切回游戏再点「抓一张」")
	}
	before := map[string]bool{}
	if files, err := listShotFiles(folder); err == nil {
		for _, f := range files {
			before[f.Name] = true
		}
	}
	if currentShotKey().Name == "" {
		refreshShotKey()
	}
	pressShotKey()
	deadline := time.Now().Add(6 * time.Second)
	var newest string
	for time.Now().Before(deadline) {
		time.Sleep(260 * time.Millisecond)
		files, err := listShotFiles(folder)
		if err != nil {
			continue
		}
		var best shotFile
		for _, f := range files {
			if before[f.Name] {
				continue
			}
			if newest == "" || f.Mod.After(best.Mod) {
				best = f
			}
		}
		if best.Name != "" {
			newest = filepath.Join(folder, best.Name)
			updateLatestShot(best.Name)
			break
		}
	}
	if newest == "" {
		return "", nil, errPhoneSnap("按了截图键，但 6 秒内没有新截图：检查游戏里截图键是否可用")
	}
	rows, err := ocrRowsMulti(newest, 25*time.Second)
	if err != nil {
		return newest, nil, errPhoneSnap("OCR 失败：" + err.Error())
	}
	if len(rows) == 0 {
		return newest, nil, errPhoneSnap("这一张没认出字：界面可能是纯图标的")
	}
	return newest, rows, nil
}

// ocrRowsMulti 跑两档缩放并合并。1.0 是主力（2.0 反而会把长行切碎），
// 但 1.0 会整个吞掉一些格子里的小字（「绳索」），那部分只有 2.0 读得到。
// 两档都跑再按位置合并，比只跑一档稳。
//
// timeout 是**整次抓图的总预算**，两档共享剩余时间：以前两档各自拿满 timeout，
// 抓一张最坏 2×25s = 50s，手机上就是一直转圈直到自己放弃（抓图失败还找不到原因）。
// 第二档只有在剩余预算 ≥ ocrMultiMinBudget 时才跑；不够就直接用第一档的结果，
// 而不是拿一个「反正会超时」的预算再硬跑一遍。
const ocrMultiMinBudget = 3 * time.Second

func ocrRowsMulti(path string, timeout time.Duration) ([]ocrRow, error) {
	deadline := time.Now().Add(timeout)
	rows, err := ocrRows(path, timeout, 1)
	if err != nil {
		// 1.0 整个失败（脚本报错 / 图打不开）才值得换 2.0 再试一次。
		if left := time.Until(deadline); left >= ocrMultiMinBudget {
			return ocrRows(path, left, 2)
		}
		return nil, err
	}
	if left := time.Until(deadline); left >= ocrMultiMinBudget {
		if rows2, err2 := ocrRows(path, left, 2); err2 == nil && len(rows2) > 0 {
			return mergeOCRRowScales(rows, rows2), nil
		}
	}
	return rows, nil
}

type errPhoneSnap string

func (e errPhoneSnap) Error() string { return string(e) }

// mergeOCRRowScales 合并两个缩放档位的 OCR 结果。
// 同一位置（±24px）认出的文本，取字数多的那一条 —— 「6L2ø」和「6L23」同时存在时保留后者；
// 位置不同的全留，因为 2.0 档确实能读到 1.0 档漏掉的格子（「绳索」只在 2.0 出现）。
func mergeOCRRowScales(a, b []ocrRow) []ocrRow {
	out := make([]ocrRow, 0, len(a)+len(b))
	out = append(out, a...)
	for _, r := range b {
		dup := -1
		for i, o := range out {
			dx, dy := o.X-r.X, o.Y-r.Y
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			if dx <= 24 && dy <= 24 {
				dup = i
				break
			}
		}
		if dup < 0 {
			out = append(out, r)
			continue
		}
		if runeLen(normPhoneName(r.Text)) > runeLen(normPhoneName(out[dup].Text)) {
			out[dup] = r
		}
	}
	return out
}

// ingestPhoneRows 把识别结果并进已拿清单：第一次只建基线，之后只把新增的标成「刚拿到」。
//
// 判决（认出来的是什么东西、值不值得留）先算好 —— 它只读 tasks / 进度，不碰清单；
// 真正改清单的部分交给 updatePhoneLoot 在锁里做，避免和手机上的 +1 / 删除 互相盖掉。
func ingestPhoneRows(raidID string, rows []ocrRow, tf *tasksFile, state taskState) phoneSnapReply {
	items := phoneMatchRows(rows)
	now := time.Now().Unix()
	reply := phoneSnapReply{OK: true, Rows: len(rows), Total: len(items), At: now}
	judged := make([]phoneLootRow, len(items))
	// 判定上下文建一次：一张截图几十上百条，每条都重建三张 map + 全表扫任务索引就是这里的热点。
	jctx := buildPhoneJudgeCtx(tf, state)
	for i, it := range items {
		judged[i] = phoneJudgeWithCtx(jctx, it.ID, it.Name)
		judged[i].Count = it.Count
		judged[i].Text = it.Text
	}
	reply.Items = judged
	// 换局清理先做（它自己也是一次持锁更新）。
	ensurePhoneRaid(raidID)
	_, err := updatePhoneLoot(func(f *phoneLootFile) error {
		known := map[string]bool{}
		for _, it := range f.Items {
			known[it.ID+it.Name] = true
		}
		// 基线的判定以锁里这份为准：ensurePhoneRaid 之后可能已经有人把基线建好了。
		reply.Baseline = f.Baseline
		reply.New = nil
		for i, it := range items {
			key := it.ID + it.Name
			switch {
			case f.Baseline && !known[key]:
				judged[i].Fresh = true
				reply.New = append(reply.New, judged[i])
				f.Items = append(f.Items, phoneLootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
			case !f.Baseline:
				// 建基线：只记账，不报新增
				f.Items = append(f.Items, phoneLootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
			}
		}
		if !f.Baseline {
			f.Baseline = true
			reply.Baseline = false // 这次就是基线，前端要说「已认过一遍，之后只报新增」
		}
		if len(f.Items) > 400 {
			f.Items = f.Items[len(f.Items)-400:]
		}
		return nil
	})
	// Fresh 标记是在锁里定的，回填给响应里的那批行。
	reply.Items = judged
	if err != nil {
		reply.Error = "已拿清单没写下去：" + err.Error()
	}
	phoneLastSnap.Lock()
	phoneLastSnap.reply = reply
	phoneLastSnap.Unlock()
	return reply
}

// ---------------------------------------------------------------------------
// 面板数据
// ---------------------------------------------------------------------------

type phoneBring struct {
	Kind  string   `json:"kind"` // key / carry
	Name  string   `json:"name"`
	Icon  string   `json:"icon,omitempty"`
	Count int      `json:"count,omitempty"` // 这一局要带几件
	Note  string   `json:"note,omitempty"`  // 目标原文，照着核对
	From  []string `json:"from,omitempty"`
	Done  bool     `json:"done,omitempty"`
}

type phoneNeed struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name"`
	Icon    string   `json:"icon,omitempty"`
	Need    int      `json:"need,omitempty"`
	Got     int      `json:"got,omitempty"`
	FIR     bool     `json:"fir,omitempty"`
	Where   string   `json:"where,omitempty"`
	Verdict string   `json:"verdict,omitempty"`
	Tasks   []string `json:"tasks,omitempty"`
}

// phonePick 是「这局该捡什么」的一条：任务要的、藏身处缺的、值钱的、能开门的。
type phonePick struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Icon    string `json:"icon,omitempty"`
	Group   string `json:"group"` // task / house / value / key
	Why     string `json:"why,omitempty"`
	Price   int64  `json:"price,omitempty"`
	PerSlot int64  `json:"perSlot,omitempty"`
	Count   int    `json:"count,omitempty"`
}

type phonePoint struct {
	Floor string `json:"floor,omitempty"`
	Desc  string `json:"desc,omitempty"`
	Img   string `json:"img,omitempty"`
	Step  int    `json:"step,omitempty"`
}

type phoneGoal struct {
	Text string   `json:"text"`
	Tip  string   `json:"tip,omitempty"`
	Imgs []string `json:"imgs,omitempty"`
}

type phoneTask struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Trader string       `json:"trader"`
	Level  any          `json:"level,omitempty"`
	Status string       `json:"status"`
	Intro  string       `json:"intro,omitempty"`
	Needs  []phoneNeed  `json:"needs,omitempty"`
	Points []phonePoint `json:"points,omitempty"`
	Goals  []phoneGoal  `json:"goals,omitempty"`
}

type phoneBoard struct {
	Map       string        `json:"map"`
	MapName   string        `json:"mapName"`
	Raid      string        `json:"raid"`
	Phase     string        `json:"phase"`
	Elapsed   int           `json:"elapsed"`
	InRaid    bool          `json:"inRaid"`
	Foreground bool         `json:"foreground"`
	SnapKey   string        `json:"snapKey,omitempty"`
	Bring     []phoneBring  `json:"bring"`
	Needs     []phoneNeed   `json:"needs"`
	TurnIn    []phoneNeed   `json:"turnIn"`
	Pick      []phonePick   `json:"pick"`
	Tasks     []phoneTask   `json:"tasks"`
	Loot      []phoneLootRow `json:"loot"`
	Baseline  bool          `json:"baseline"`
	ScannedAt int64         `json:"scannedAt"`
	Error     string        `json:"error,omitempty"`
}

type phoneGuideGoal struct {
	Text string   `json:"text"`
	Tip  string   `json:"tip"`
	Imgs []string `json:"imgs"`
}

type phoneGuideTask struct {
	Intro  string           `json:"intro"`
	Unlock string           `json:"unlock"`
	Goals  []phoneGuideGoal `json:"goals"`
}

// phoneGuideStore 缓存 task-guides.json 的解析结果，按 sourceStamp 判重。
// 以前是 sync.Once：换掉攻略（/update-data 或手工补）之后，手机上的任务详情还是旧文字。
var phoneGuideStore struct {
	sync.Mutex
	guides map[string]phoneGuideTask
	stamp  string
}

func loadPhoneGuides() map[string]phoneGuideTask {
	raw := loadLayerFile(exeFolder, "task-guides.json")
	stamp := sourceStamp(raw)
	phoneGuideStore.Lock()
	defer phoneGuideStore.Unlock()
	if phoneGuideStore.guides != nil && phoneGuideStore.stamp == stamp {
		return phoneGuideStore.guides
	}
	guides := map[string]phoneGuideTask{}
	if len(raw) == 0 || json.Unmarshal(raw, &guides) != nil {
		logEvent("phone: task-guides.json 解析失败，任务详情没有攻略文字")
		// 不缓存失败态：文件修好后下一次请求就能用上（调用方对 nil map 是安全的，取值得零值）。
		if phoneGuideStore.guides != nil {
			return phoneGuideStore.guides
		}
		return guides
	}
	phoneGuideStore.guides, phoneGuideStore.stamp = guides, stamp
	return guides
}

// phoneGuideImgs 把攻略里的图片 URL 换成本地 guide-images 路径。
// 规则：只取 URL 最后一段当文件名，且文件必须真的在 guide-images 里 ——
// 少一张就让详情页出一个 404 破图，比不显示更糟。
// 相对前缀 `../` 的原因和点位图一样：手机走 /<token>/phone/，绝对路径会绕过令牌。
//
// 文件清单是懒建的缓存：以前用 sync.Once 建一次就钉死，往 guide-images/ 里补一张图
// 必须重启 exe 才认。现在加锁缓存 + 提供 resetPhoneGuideImages()，
// /update-data 收尾（invalidateDataCaches）会清一次，新增的攻略图立刻生效。
var (
	phoneGuideImgMu  sync.Mutex
	phoneGuideImgSet map[string]bool
)

func phoneGuideImgExists(name string) bool {
	phoneGuideImgMu.Lock()
	defer phoneGuideImgMu.Unlock()
	if phoneGuideImgSet == nil {
		phoneGuideImgSet = map[string]bool{}
		dir := filepath.Join(exeFolder, "guide-images")
		ents, err := os.ReadDir(dir)
		if err != nil {
			logEvent("phone: guide-images 读不到：" + err.Error())
			return false
		}
		for _, e := range ents {
			if !e.IsDir() {
				phoneGuideImgSet[e.Name()] = true
			}
		}
	}
	return phoneGuideImgSet[name]
}

// resetPhoneGuideImages 丢掉攻略图清单缓存，下次查询重新扫目录。
func resetPhoneGuideImages() {
	phoneGuideImgMu.Lock()
	phoneGuideImgSet = nil
	phoneGuideImgMu.Unlock()
}

func phoneGuideImgs(urls []string) []string {
	var out []string
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		name := u
		if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
			name = name[i+1:]
		}
		if i := strings.IndexAny(name, "?#"); i >= 0 {
			name = name[:i]
		}
		if name == "" || !phoneGuideImgExists(name) {
			continue
		}
		out = append(out, "../guide-images/"+name)
	}
	return out
}

// phoneTasksStore 缓存 parsePhoneTasks 的结果。
//
// 为什么值得缓存：tasks.json 354 KB / 719 条任务，json.Unmarshal 一次几十毫秒；
// 而 /phone/board、/phone/snap、/phone/find 每次请求都要一份 *tasksFile，
// 手机端 3 秒一轮就是每 3 秒解一遍。这里照 taskpoints.go 的做法按 sourceStamp 判重：
// 指纹一样就直接返回同一个指针，磁盘上 tasks.json 被热替换了指纹就变、自动重解。
//
// **返回的 *tasksFile 只读，调用方不许改**：目前三处用法都是 range tf.Tasks 只取
// ID / Name / Maps / Objectives（phoneJudge 建 nameOf、buildPhoneBoard 找本图任务），
// 没有一处写入。共享同一份对象因此是安全的；要加写操作必须先深拷贝。
var phoneTasksStore struct {
	sync.Mutex
	file  *tasksFile
	stamp string
}

func parsePhoneTasks() *tasksFile {
	raw := loadTasks(exeFolder)
	if len(raw) == 0 {
		return nil
	}
	stamp := sourceStamp(raw)
	phoneTasksStore.Lock()
	defer phoneTasksStore.Unlock()
	if phoneTasksStore.file != nil && phoneTasksStore.stamp == stamp {
		return phoneTasksStore.file
	}
	var file tasksFile
	if json.Unmarshal(raw, &file) != nil {
		return nil
	}
	phoneTasksStore.file, phoneTasksStore.stamp = &file, stamp
	return &file
}

// phoneKeysForMap 读 keys.json：图 id → 该图钥匙名表。
func phoneKeysForMap(mapID string) []string {
	raw := loadKeys(exeFolder)
	if len(raw) == 0 {
		return nil
	}
	var all map[string][]string
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	out := all[mapID]
	if len(out) == 0 {
		out = all[dataAlias[mapID]]
	}
	return out
}

var (
	phoneRoomRe = regexp.MustCompile(`(\d{2,3})\s*(?:号)?\s*(?:房间|房|室)`)
	phoneKeyRe  = regexp.MustCompile(`([\p{Han}A-Za-z0-9][\p{Han}A-Za-z0-9\-–—· ]{0,20}?钥匙(?:卡)?)`)
	phoneKeyParen = regexp.MustCompile(`[（(][^）)]*[)）]`)
	phoneKeyNoise = regexp.MustCompile(`^(?:用|使用|找到|取得|拿到|拿走|捡起|带上?|打开|需要|先|再|从|在|把|将|去找)\s*`)
)

// phoneKeysIn 照 app.js 的 gearKeysOf 抄过来的：全名命中 → 房间号命中 → 文本里的「XX钥匙」。
func phoneKeysIn(desc string, mapKeys []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, k := range mapKeys {
		base := strings.TrimSpace(phoneKeyParen.ReplaceAllString(k, ""))
		if runeLen(base) >= 4 && strings.Contains(desc, base) {
			add(k)
		}
	}
	for _, m := range phoneRoomRe.FindAllStringSubmatch(desc, -1) {
		num := m[1]
		for _, k := range mapKeys {
			if strings.Contains(k, num) {
				add(k)
			}
		}
	}
	for _, m := range phoneKeyRe.FindAllStringSubmatch(desc, -1) {
		name := strings.TrimSpace(phoneKeyNoise.ReplaceAllString(m[1], ""))
		name = strings.Trim(name, "的、， ")
		if fixed, ok := phoneFixItemName(name); ok {
			add(fixed)
		} else if runeLen(fixed) >= 3 {
			add(fixed)
		}
	}
	return out
}

// phoneLeadVerbStrip 是从目标描述里抠出来的名字前面常粘着的动词
//（「上交Shturman的宝箱钥匙」整句抠出来会带上「上交」）。
var phoneLeadVerbStrip = []string{
	"上交", "交给", "交付", "出售", "找到并", "并获取", "并找到", "并带回", "并交给",
	"找到", "搜索", "携带", "带去", "带上", "拿出", "取出", "取得", "拿起",
	"使用", "放置", "藏匿", "安放",
}

// phoneOrdinalStrip 去掉「第一个/第四辆」这种序数前缀（目标描述里到处是）。
var phoneOrdinalStrip = []string{
	"第一个", "第二个", "第三个", "第四个", "第五个", "第六个", "第七个", "第八个",
	"第一辆", "第二辆", "第三辆", "第四辆", "第一块", "第二块", "第三块",
}

// phoneVagueNames 是「看上去像物品、其实啥也没说」的词，不能单独当成一件要带/要找的东西。
var phoneVagueNames = map[string]bool{
	"物品": true, "东西": true, "货物": true, "战利品": true, "物资": true,
	"装备": true, "武器": true, "配件": true, "样本": true, "资料": true,
	"信息": true, "文件": true, "他的": true, "她的": true,
}

// phonePronounPrefix 是指代人的前缀（「搜索 Shturman 的尸体，找到他的储物箱钥匙」）。
var phonePronounPrefix = []string{"他的", "她的", "它的", "该", "这个", "那个"}

// phoneFixItemName 把抠出来的名字收拾干净，并尽量换成物品库里的正式名。
// 返回 (名字, 是否在库里命中)；库里没命中且带代词时返回空串（宁可少列，不要列错）。
func phoneFixItemName(name string) (string, bool) {
	s := strings.TrimSpace(name)
	for i := 0; i < 3; i++ {
		changed := false
		for _, v := range phoneLeadVerbStrip {
			if strings.HasPrefix(s, v) && runeLen(s) > runeLen(v) {
				s = strings.TrimSpace(strings.TrimPrefix(s, v))
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	for _, o := range phoneOrdinalStrip {
		if strings.HasPrefix(s, o) && runeLen(s) > runeLen(o) {
			s = strings.TrimSpace(strings.TrimPrefix(s, o))
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	if s == "" || phoneVagueNames[s] {
		return "", false
	}
	if it := phoneItemByName(s); it != nil {
		return it.Name, true
	}
	for _, p := range phonePronounPrefix {
		if strings.HasPrefix(s, p) {
			rest := strings.TrimSpace(strings.TrimPrefix(s, p))
			if it := phoneItemByName(rest); it != nil {
				return it.Name, true
			}
			return "", false
		}
	}
	return s, false
}

var phoneCarryKeywords = []struct {
	re    *regexp.Regexp
	name  string
	types string // 空 = 不看类型
}{
	{regexp.MustCompile(`(?i)MS2000`), "MS2000 指示器", `^(mark|useItem|giveItem)$`},
	{regexp.MustCompile(`信号棒|信号弹|照明弹`), "信号棒/信号弹", ""},
	{regexp.MustCompile(`冰镐`), "冰镐", `^(useItem|giveItem)$`},
	{regexp.MustCompile(`(?i)SAS\s*硬盘`), "SAS 硬盘", `^(plantItem|plantQuestItem|giveItem)$`},
	{regexp.MustCompile(`(?i)U\s?盘|闪存盘`), "U 盘", `^(plantItem|plantQuestItem|giveItem)$`},
}

var phoneCarryTypeRe = map[string]*regexp.Regexp{
	"plantItem":      regexp.MustCompile(`(?:藏匿|放置|安置|埋设)\s*(?:一个|一支|一把|一枚|一颗|任意一个|任意)?\s*([^，。；]{2,40})`),
	"plantQuestItem": regexp.MustCompile(`(?:藏匿|放置|安置|埋设)\s*(?:一个|一支|一把|一枚|一颗|任意一个|任意)?\s*([^，。；]{2,40})`),
	"useItem":        regexp.MustCompile(`(?:使用|用)\s*(?:一个|一支|一把)?\s*([^，。；]{2,40})`),
	"giveItem":       regexp.MustCompile(`(?:交付|交给|上交)\s*(?:一个|一支|一把|一枚)?\s*([^，。；]{2,40})`),
	// 「在森林找到并获取第一个单轴光纤陀螺仪」「取得物品：青铜怀表」
	"findItem":      regexp.MustCompile(`(?:找到并获取|找到并拿到|找到|取得|获取|获得|寻找|拾取)\s*(?:物品[：:]|该物品)?\s*(?:一个|一支|一把|一枚|任意)?\s*([^，。；]{2,40})`),
	"findQuestItem": regexp.MustCompile(`(?:找到并获取|找到|取得|获取|获得|寻找|拾取)\s*(?:物品[：:]|该物品)?\s*(?:一个|一支|一把|一枚|任意)?\s*([^，。；]{2,40})`),
}

// ---------------------------------------------------------------------------
// 目标语义：一条 objective 是「带进去」「战局里找」还是「回城交」
//
// 全库 1424 条目标（tasks.json，506 个任务）的类型分布：
//
//	giveItem 297 / visit 204 / shoot 196 / findItem 144 / plantItem 127 /
//	findQuestItem 108 / giveQuestItem 95 / extract 86 / mark 76 / buildWeapon 30 /
//	plantQuestItem 15 / traderLevel 10 / useItem 9 / taskStatus 9 /
//	sellItem 5 / skill 5 / globalVariable 4 / experience 2 / traderStanding 1 / dialogue 1
//
// 逐条核过描述文本后的判据：
//
//	plantItem / plantQuestItem / useItem → 带进去（放/用，东西得自己备）
//	mark 且含「放置/安置/埋设/放下/藏匿」→ 带进去（全库仅 5 条：恶意环伺 ×2、信号 - 3 ×3，都是信号干扰器）
//	mark 其余 67 条 → 忽略（用任务发的标记器；顺利搬迁那 3 条英文原文也是 MS2000 标记）
//	findItem / findQuestItem → 战局里找（FIR）
//	giveItem / giveQuestItem 且含「找到/取得」→ 战局里找（全库 156 条，措辞「上交战局中找到的…」= FIR 交付）
//	giveItem / giveQuestItem 其余 → 回城交（可以买、仓库里有就行，不必带进图）
//	visit / shoot / extract / buildWeapon / … → 忽略（没有要带的东西）
const (
	phoneRoleCarry  = "carry"  // 带进图
	phoneRoleFind   = "find"   // 战局里找
	phoneRoleTurnIn = "turnin" // 回城交
	phoneRoleSkip   = "skip"   // 与本局无关
)

var (
	phonePlaceVerb = regexp.MustCompile(`放置|安置|埋设|放下|藏匿`)
	phoneFoundWord = regexp.MustCompile(`找到|取得|获得|获取`)
	phoneCountRe   = regexp.MustCompile(`(?:[×xX*]\s*(\d+))|(\d+)\s*(?:个|件|支|枚|瓶|份|把|包|台|张)`)
	phoneCnCountRe = regexp.MustCompile(`(一|二|两|三|四|五|六|七|八|九|十)\s*(?:个|件|支|枚|瓶|份|把|包|台|张)`)
	phoneCnNum     = map[string]int{"一": 1, "二": 2, "两": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9, "十": 10}
)

// phoneRoleOf 判定这条目标属于哪一类。
func phoneRoleOf(typ, desc string) string {
	switch typ {
	case "plantItem", "plantQuestItem", "useItem":
		return phoneRoleCarry
	case "mark":
		if phonePlaceVerb.MatchString(desc) {
			return phoneRoleCarry
		}
		return phoneRoleSkip
	case "findItem", "findQuestItem":
		return phoneRoleFind
	case "giveItem", "giveQuestItem":
		if phoneFoundWord.MatchString(desc) {
			return phoneRoleFind
		}
		return phoneRoleTurnIn
	}
	return phoneRoleSkip
}

// phoneCountIn 从描述里读数量：「×2」「2 个」「两个」，默认 1。
func phoneCountIn(desc string) int {
	if m := phoneCountRe.FindStringSubmatch(desc); len(m) == 3 {
		if m[1] != "" {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 50 {
				return n
			}
		}
		if m[2] != "" {
			if n, err := strconv.Atoi(m[2]); err == nil && n > 0 && n <= 50 {
				return n
			}
		}
	}
	if m := phoneCnCountRe.FindStringSubmatch(desc); len(m) == 2 {
		if n, ok := phoneCnNum[m[1]]; ok {
			return n
		}
	}
	return 1
}

// phoneItemInDesc 拿物品全名在描述里做最长匹配（已规范化），命中就返回库里那件，带图标与 id。
// 全库实测：plant 类规范化后 54% 能命中、find 类 63%；命不中的退回正则/原文，不硬凑。
var (
	phoneNoiseOnce sync.Once
	phoneNoiseSet  map[string]bool
)

func phoneItemInDesc(desc string) *phoneItemInfo {
	idx := loadPhoneItems()
	if idx == nil {
		return nil
	}
	nd := normPhoneName(desc)
	if runeLen(nd) < 3 {
		return nil
	}
	for _, it := range idx.sorted {
		// 归一化名建库时算好了（it.Norm / it.NormLen），这里不再对全库现算。
		nn := it.Norm
		if it.NormLen < 3 {
			continue
		}
		// 地图名 / 商人名在 items.json 里也有同名道具（「塔科夫街区」「Prapor」），
		// 它们在目标描述里出现得比真物品还勤，必须当噪声跳过，否则「取得记录」会变成「找塔科夫街区」。
		if phoneNoiseName(nn) {
			continue
		}
		// 三四个字母的缩写（PRA / ADAR）在中文描述里到处碰巧出现，不能当物品名用。
		if asciiOnly(it.Name) && it.NormLen <= 4 {
			continue
		}
		if strings.Contains(nd, nn) {
			// sorted 里同时存了 n/e/s 三种别名，命中别名要换回官方名（「摄像头」→「WIFI摄像头」）
			if full, ok := idx.byID[it.ID]; ok {
				return full
			}
			return it
		}
	}
	return nil
}

// phoneItemByName 按名字取库里的物品（先精确、再用「库名包含候选」补全前缀，只补不超过 6 字）。
func phoneItemByName(name string) *phoneItemInfo {
	idx := loadPhoneItems()
	if idx == nil || name == "" {
		return nil
	}
	nn := normPhoneName(name)
	if runeLen(nn) < 2 {
		return nil
	}
	if it, ok := idx.exact[nn]; ok {
		if full, ok2 := idx.byID[it.ID]; ok2 {
			return full
		}
		return it
	}
	// 「摄像头」→「WIFI摄像头」是有用的补全；「物品」→「物品箱」不是，所以要求候选够长。
	if runeLen(nn) < 3 {
		return nil
	}
	for _, it := range idx.sorted {
		lib := it.Norm
		if it.NormLen < runeLen(nn) {
			break
		}
		if it.NormLen-runeLen(nn) > 6 {
			continue
		}
		if strings.Contains(lib, nn) {
			if full, ok := idx.byID[it.ID]; ok {
				return full
			}
			return it
		}
	}
	return nil
}

// phoneNeedsMarker 判断一条 mark 类目标是不是「用 MS2000 标记」。
// 全库 30 个任务、67 条目标是这种写法（「使用MS2000指示器标记…」），
// 它们不涉及任何物品清单，但没带标记器就白跑一趟，所以必须进「必带」。
func phoneNeedsMarker(desc string) bool {
	// 游戏里所有「标记」类目标都用 MS2000 指示器，而任务描述经常省掉工具名
	//（「标记第一辆BMP-2步战车」），所以「标记」本身就是判据。
	if strings.Contains(desc, "标记") {
		return true
	}
	d := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(desc, " ", ""), "-", ""))
	return strings.Contains(d, "MS2000")
}

// phoneNoiseName 判断一个规范化后的物品名是不是「地名/商人名」这类假物品。
func phoneNoiseName(nn string) bool {
	phoneNoiseOnce.Do(func() {
		phoneNoiseSet = map[string]bool{}
		for _, m := range maps {
			phoneNoiseSet[normPhoneName(m.Title)] = true
			phoneNoiseSet[normPhoneName(m.Name)] = true
		}
		for _, nm := range []string{
			"塔科夫街区", "街区", "海关", "海岸线", "森林", "立交桥", "实验室", "储备站",
			"灯塔", "工厂", "塔科夫", "港口", "郊区", "商业区",
			"prapor", "therapist", "fence", "skier", "peacekeeper", "mechanic",
			"ragman", "jaeger", "lightkeeper", "btr",
		} {
			phoneNoiseSet[normPhoneName(nm)] = true
		}
	})
	return phoneNoiseSet[nn]
}

// phoneCarryName 给一条目标算出「要带的东西叫什么」。
// 优先级：库里命中的物品全名 → 正则抽出的短语 → 目标原文裁短后的名词；
// 最后一步只收「看着像物品」的结果，否则返回空（宁可这条目标不列出，也不编一个假名字）。
func phoneCarryName(desc, typ string) (string, string) {
	name, icon, _ := phoneCarryItem(desc, typ)
	return name, icon
}

// phoneCarryItem 和 phoneCarryName 完全一样，只是把「库里命中的那件物品」也带回来。
//
// 为什么要多这个返回值：buildPhoneBoard 先拿名字/图标，紧接着又对同一条 o.Desc 调了一次
// phoneItemInDesc(o.Desc) 去取 itemID —— 那是第二次全库（上万个别名）扫描，
// 每个任务每条目标都要多扫一遍。命中结果本来就产生了，顺手带出去就行。
func phoneCarryItem(desc, typ string) (string, string, *phoneItemInfo) {
	if it := phoneItemInDesc(desc); it != nil {
		return it.Name, it.Icon, it
	}
	if names := phoneCarryIn(desc, typ); len(names) > 0 {
		for _, n := range names {
			if fixed, ok := phoneFixItemName(n); ok {
				return fixed, "", nil
			}
		}
		if fixed, _ := phoneFixItemName(names[0]); fixed != "" {
			return fixed, "", nil
		}
	}
	if s := phoneDescShort(desc); s != "" {
		// 只认物品库里真的存在的名字：从整句里截出来的片段（「找到的物品」
		// 「并获取第一个单轴光纤陀螺仪」）宁可这一条不列，也不往清单里塞假名字。
		if fixed, ok := phoneFixItemName(s); ok && phonePlausibleNoun(fixed) {
			return fixed, "", nil
		}
	}
	return "", "", nil
}

// asciiOnly 判断是不是纯 ASCII 字符串。
func asciiOnly(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

// phonePlausibleNoun 粗筛「这像不像一个物品名」，专挡「收集任何与…有关的信息」这类整句。
func phonePlausibleNoun(s string) bool {
	n := runeLen(s)
	if n < 2 || n > 20 {
		return false
	}
	if asciiOnly(s) && n <= 4 {
		return false
	}
	for _, bad := range []string{"任何", "有关", "信息", "下落", "相关", "关于", "某个", "某种", "一下", "的时候"} {
		if strings.Contains(s, bad) {
			return false
		}
	}
	return true
}

// phoneDescShort 把「在海岸线第一个信号源放置信号干扰器」压成「信号干扰器」这种能看的短名。
// 步骤：找句子里最早的动词 → 扔掉地点前缀和动词本身 → 剩下名词。
func phoneDescShort(desc string) string {
	s := strings.TrimSpace(desc)
	best, bestVerb := -1, ""
	for _, v := range phoneLeadVerbs {
		if i := strings.Index(s, v); i >= 0 && (best < 0 || i < best || (i == best && len(v) > len(bestVerb))) {
			best, bestVerb = i, v
		}
	}
	if best == 0 {
		s = strings.TrimSpace(s[len(bestVerb):])
	} else if best > 0 {
		if after := strings.TrimSpace(s[best+len(bestVerb):]); after != "" {
			s = after
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	s = strings.TrimPrefix(s, "一个")
	s = strings.TrimPrefix(s, "任意")
	s = strings.TrimPrefix(s, "所有")
	s = strings.TrimSpace(s)
	if runeLen(s) > 30 {
		s = string([]rune(s)[:30]) + "…"
	}
	return s
}

// phoneLeadVerbs 是任务目标里常见的引导动词，按长度降序（先匹配长的，避免「获取」吃掉「获取到」）。
var phoneLeadVerbs = []string{
	"获取到", "在战局中找到", "战局中找到", "取得", "找到", "获取", "获得", "拿到",
	"上交", "交给", "交付", "带给", "带出", "带回", "带来", "放置", "安置", "埋设",
	"放下", "藏匿", "使用", "消灭", "杀掉", "标记出", "标记", "安装",
}

// phoneCarryIn 从目标描述里认出「要带进图的东西」。
func phoneCarryIn(desc, typ string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.Trim(strings.TrimSpace(v), "的、，")
		if i := strings.IndexAny(v, "标记打开激活对给"); i > 1 && typ == "useItem" {
			v = strings.TrimSpace(v[:i])
		}
		// 抠出来的片段先换成物品库里的正式名（「摄像头」→「WIFI摄像头」），
		// 库里没有的再交给下面的兜底判断。
		if fixed, ok := phoneFixItemName(v); ok {
			v = fixed
		}
		if runeLen(v) < 2 || runeLen(v) > 40 || seen[v] {
			return
		}
		if v == "找到的物品" || v == "物品" || v == "东西" || v == "战利品" {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	if re := phoneCarryTypeRe[typ]; re != nil {
		if m := re.FindStringSubmatch(desc); len(m) == 2 {
			add(strings.ReplaceAll(m[1], "并", ""))
			add(strings.ReplaceAll(m[1], "和", ""))
		}
	}
	for _, kw := range phoneCarryKeywords {
		if kw.types != "" {
			if ok, _ := regexp.MatchString(kw.types, typ); !ok {
				continue
			}
		}
		if kw.re.MatchString(desc) {
			add(kw.name)
		}
	}
	return out
}

// buildPhoneBoard 组装一屏数据。mapID 为空就用日志/最近一局识别到的图。
func buildPhoneBoard(env *appEnv, mapID string) phoneBoard {
	board := phoneBoard{Bring: []phoneBring{}, Needs: []phoneNeed{}, TurnIn: []phoneNeed{}, Tasks: []phoneTask{}, Loot: []phoneLootRow{}}
	var active raid
	if env != nil {
		if found, err := detectRaid(env.logs); err == nil {
			active = found
		}
	}
	if mapID == "" {
		// 桌面端手动选的图优先：玩家在电脑上点了「海关」，手机面板也该立刻看海关。
		// 日志识别要等开局几十秒后才有结果，而且换图/换局时这里会自动交还（规则在 pickedMap 里）。
		if id := pickedMap(active.Raid); id != "" {
			mapID = id
		}
	}
	if mapID == "" {
		mapID = active.ID
	}
	if mapID == "" {
		if id, _ := rememberedMap(); id != "" {
			mapID = id
		}
	}
	board.Map, board.Raid, board.Phase = mapID, active.Raid, active.Phase
	if m, ok := maps[mapID]; ok {
		board.MapName = m.Title
		if board.MapName == "" {
			board.MapName = m.Name
		}
	}
	if active.ID != "" && active.Phase == phaseRaid {
		board.InRaid = true
		if !active.Since.IsZero() {
			board.Elapsed = int(time.Since(active.Since).Seconds())
		}
	}
	board.Foreground = foregroundTarkov()
	if k := currentShotKey(); k.Name != "" {
		board.SnapKey = k.Name
	}

	state := loadTaskState()
	selected := map[string]bool{}
	for _, id := range state.IDs {
		selected[id] = true
	}
	done := map[string]bool{}
	for _, id := range state.Done {
		done[id] = true
	}
	tf := parsePhoneTasks()
	guides := loadPhoneGuides()
	mapKeys := phoneKeysForMap(mapID)
	// 点位库在任务循环外取一次：loadTaskPoints 以前写在循环里，每个任务重取一遍。
	tpAll := loadTaskPoints()
	// 判定上下文只给「刚拿到」那一段用，所以是懒建的：
	// 这一屏没有要判的东西时（刚进局、清单是空的），连一次物品库/任务索引都不用碰。
	var jctx *phoneJudgeCtx
	judgeCtx := func() *phoneJudgeCtx {
		if jctx == nil {
			jctx = buildPhoneJudgeCtx(tf, state)
		}
		return jctx
	}

	bringSeen := map[string]*phoneBring{}
	addBring := func(b phoneBring, from string) {
		if b.Name == "" {
			return
		}
		key := b.Kind + "|" + b.Name
		row := bringSeen[key]
		if row == nil {
			row = &phoneBring{Kind: b.Kind, Name: b.Name}
			bringSeen[key] = row
		}
		if b.Icon != "" && row.Icon == "" {
			row.Icon = b.Icon
		}
		if b.Count > row.Count {
			row.Count = b.Count
		}
		if b.Note != "" && row.Note == "" {
			row.Note = b.Note
		}
		if from != "" {
			dup := false
			for _, f := range row.From {
				if f == from {
					dup = true
					break
				}
			}
			if !dup {
				row.From = append(row.From, from)
			}
		}
	}

	needSeen := map[string]*phoneNeed{}
	turnSeen := map[string]*phoneNeed{}
	// addNeed 合并同一件东西：数量取最大、任务名去重。
	addNeed := func(bucket map[string]*phoneNeed, row phoneNeed, taskName string) {
		if row.Name == "" {
			return
		}
		key := row.ID
		if key == "" {
			key = normPhoneName(row.Name)
		}
		if cur, ok := bucket[key]; ok {
			if row.Need > cur.Need {
				cur.Need = row.Need
			}
			if cur.Icon == "" {
				cur.Icon = row.Icon
			}
			dup := false
			for _, t := range cur.Tasks {
				if t == taskName {
					dup = true
					break
				}
			}
			if !dup {
				cur.Tasks = append(cur.Tasks, taskName)
			}
			return
		}
		cp := row
		if taskName != "" {
			cp.Tasks = []string{taskName}
		}
		bucket[key] = &cp
	}

	if tf != nil {
		for _, task := range tf.Tasks {
			if done[task.ID] {
				continue
			}
			onMap := false
			for _, m := range task.Maps {
				if m == mapID {
					onMap = true
					break
				}
			}
			if !onMap {
				for _, o := range task.Objectives {
					for _, z := range o.Zones {
						if z.Map == mapID {
							onMap = true
							break
						}
					}
					if onMap {
						break
					}
				}
			}
			if !onMap {
				continue
			}
			isActive := selected[task.ID]
			if !isActive {
				continue
			}
			// 逐条目标按语义分流：带进去 / 战局里找 / 回城交
			carried := map[string]bool{}
			for _, o := range task.Objectives {
				for _, k := range phoneKeysIn(o.Desc, mapKeys) {
					addBring(phoneBring{Kind: "key", Name: k}, task.Name)
					carried[normPhoneName(k)] = true
				}
				role := phoneRoleOf(o.Type, o.Desc)
				// 需要标记器的目标：本身不产物品，但没带 MS2000 就白跑
				//（全库 67 条 mark + 2 条 plantItem 都是这种写法）
				if phoneNeedsMarker(o.Desc) {
					icon, mid := "", ""
					if mi := phoneItemByName("MS2000指示器"); mi != nil {
						icon, mid = mi.Icon, mi.ID
					}
					addBring(phoneBring{Kind: "marker", Name: "MS2000指示器", Icon: icon, Count: 1, Note: o.Desc}, task.Name)
					// 「大都会之谜」那种「把标记器带进战局」是 findItem，别让它同时挂在「要找」里
					carried[normPhoneName("MS2000指示器")] = true
					if mid != "" {
						carried["id:"+mid] = true
					}
				}
				if role == phoneRoleSkip {
					continue
				}
				name, icon, hitItem := phoneCarryItem(o.Desc, o.Type)
				if name == "" {
					continue
				}
				itemID := ""
				// 命中的那件物品随 phoneCarryItem 一起带回来，不再对同一条 o.Desc
				// 重调一次 phoneItemInDesc（那是第二次全库扫描）。
				if hitItem != nil {
					itemID = hitItem.ID
					if icon == "" {
						icon = hitItem.Icon
					}
				}
				row := phoneNeed{ID: itemID, Name: name, Icon: icon, Need: phoneCountIn(o.Desc), Where: o.Desc}
				switch role {
				case phoneRoleCarry:
					row.FIR = false
					addBring(phoneBring{Kind: "carry", Name: name, Icon: icon, Count: row.Need, Note: o.Desc}, task.Name)
					carried[normPhoneName(name)] = true
					if itemID != "" {
						carried["id:"+itemID] = true
					}
				case phoneRoleFind:
					row.FIR = true
					addNeed(needSeen, row, task.Name)
					// give* 的「在战局中找到 X」= 找到且要上交：拿到手先记着，回城还得交一次
					if strings.HasPrefix(o.Type, "give") {
						addNeed(turnSeen, row, task.Name)
					}
				case phoneRoleTurnIn:
					addNeed(turnSeen, row, task.Name)
				}
			}
			// 找什么：任务物品清单
			set := taskNeedsOf(task.ID, task.Name)
			pt := phoneTask{ID: task.ID, Name: task.Name, Trader: task.Trader, Level: task.Level, Status: "active"}
			if g, ok := guides[task.ID]; ok {
				pt.Intro = g.Intro
				for _, goal := range g.Goals {
					pt.Goals = append(pt.Goals, phoneGoal{Text: goal.Text, Tip: goal.Tip, Imgs: phoneGuideImgs(goal.Imgs)})
				}
			}
			// wiki 有 252 个任务没写目标（只给了一段简介），详情页就会空着「目标」一整块。
			// 这时退回我们自己 objectives 的 desc —— 没有技巧提示，但「这任务到底要干什么」是准的。
			if len(pt.Goals) == 0 {
				seenGoal := map[string]bool{}
				for _, o := range task.Objectives {
					d := strings.TrimSpace(o.Desc)
					if d == "" || seenGoal[d] {
						continue
					}
					seenGoal[d] = true
					pt.Goals = append(pt.Goals, phoneGoal{Text: d})
				}
			}
			// 整任务的描述拼在一起：taskNeedsOf 会把「用突击步枪消灭」展开成几十把枪，
			// 只有描述里真的点到名字的项才可能是你要捡的东西。
			//
			// 分隔符必须是 "\x00" 而不是空串：首尾直接相接会让上一条目标的结尾和下一条的开头
			// 拼出一个库里根本不存在的「假物品名」（「…取得U盘」+「交易员…」→ 命中「U盘交易员」）。
			// 归一化后的物品名不可能含 NUL，所以跨目标匹配到这里就被截断了。
			objParts := make([]string, 0, len(task.Objectives))
			for _, o := range task.Objectives {
				if d := normPhoneName(o.Desc); d != "" {
					objParts = append(objParts, d)
				}
			}
			descAll := strings.Join(objParts, "\x00")
			for _, it := range set.Items {
				if it.Opt && it.Count == 0 {
					continue
				}
				// 已经在「带进去」里的东西不能同时出现在「要找」里
				// （信号干扰器就是这么两边都挂的：taskNeedsOf 只认物品→任务，不看目标是放置还是寻找）
				if carried[normPhoneName(it.Name)] || (it.ID != "" && carried["id:"+it.ID]) {
					continue
				}
				nn := normPhoneName(it.Name)
				if runeLen(nn) >= 3 && !strings.Contains(descAll, nn) {
					continue
				}
				row := phoneNeed{ID: it.ID, Name: it.Name, Need: it.Count, FIR: it.FIR, Where: it.Where}
				if it.HideoutQty > 0 {
					row.Verdict = phoneKeep
				}
				pt.Needs = append(pt.Needs, row)
				addNeed(needSeen, row, task.Name)
			}
			// 点位 + 攻略图（task-points.json 里 g 是 guide-images 下的文件名）
			// tpAll 在任务循环外取一次：loadTaskPoints 每调一次都要重新取数据。
			for _, p := range tpAll.pointsOf(task.ID, mapID) {
				pp := phonePoint{Floor: p.Floor, Desc: p.Desc, Step: p.Step}
				if p.Guide != "" {
					// 相对路径：桌面是 /phone/ → /guide-images/；手机走带令牌的网关 /<token>/phone/ → /<token>/guide-images/。
			// 写死 /guide-images/ 的话手机上会绕过令牌前缀，图片全 404（拿到页的图标就是这样挂的）。
			pp.Img = "../guide-images/" + p.Guide
				}
				if pp.Desc == "" && pp.Img == "" {
					continue
				}
				pt.Points = append(pt.Points, pp)
				if len(pt.Points) >= 12 {
					break
				}
			}
			board.Tasks = append(board.Tasks, pt)
		}
	}
	sort.SliceStable(board.Tasks, func(i, j int) bool {
		if board.Tasks[i].Trader != board.Tasks[j].Trader {
			return board.Tasks[i].Trader < board.Tasks[j].Trader
		}
		return board.Tasks[i].Name < board.Tasks[j].Name
	})

	for _, row := range bringSeen {
		board.Bring = append(board.Bring, *row)
	}
	sort.SliceStable(board.Bring, func(i, j int) bool {
		if board.Bring[i].Kind != board.Bring[j].Kind {
			return board.Bring[i].Kind < board.Bring[j].Kind
		}
		return board.Bring[i].Name < board.Bring[j].Name
	})

	for _, row := range needSeen {
		board.Needs = append(board.Needs, *row)
	}
	sort.SliceStable(board.Needs, func(i, j int) bool {
		if board.Needs[i].FIR != board.Needs[j].FIR {
			return board.Needs[i].FIR
		}
		return board.Needs[i].Name < board.Needs[j].Name
	})

	for _, row := range turnSeen {
		board.TurnIn = append(board.TurnIn, *row)
	}
	sort.SliceStable(board.TurnIn, func(i, j int) bool { return board.TurnIn[i].Name < board.TurnIn[j].Name })

	// 已带打勾
	loot := loadPhoneLoot()
	packedAll := map[string]bool{}
	for _, list := range loot.Packed {
		for _, n := range list {
			packedAll[n] = true
		}
	}
	for i := range board.Bring {
		board.Bring[i].Done = packedAll[board.Bring[i].Name]
	}
	board.Baseline = loot.Baseline

	// 该捡什么：任务要的排最前，后面接藏身处缺的、本图钥匙、值钱的
	for _, row := range board.Needs {
		why := ""
		if len(row.Tasks) > 0 {
			why = strings.Join(row.Tasks, "、")
			if len(row.Tasks) > 2 {
				why = strings.Join(row.Tasks[:2], "、") + " 等"
			}
		}
		board.Pick = append(board.Pick, phonePick{
			ID: row.ID, Name: row.Name, Icon: row.Icon, Group: "task",
			Why: why, Count: row.Need,
		})
	}
	board.Pick = append(board.Pick, buildPhonePicks(mapID, needSeen)...)

	// 刚拿到的（判决现算，跟着任务进度刷新）
	recent := loot.Items
	if len(recent) > 40 {
		recent = recent[len(recent)-40:]
	}
	for i := len(recent) - 1; i >= 0; i-- {
		it := recent[i]
		row := phoneJudgeWithCtx(judgeCtx(), it.ID, it.Name)
		row.Count = it.Count
		row.At = it.At
		row.Text = it.Text
		board.Loot = append(board.Loot, row)
	}
	phoneLastSnap.Lock()
	board.ScannedAt = phoneLastSnap.reply.At
	phoneLastSnap.Unlock()
	return board
}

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

// ---------------------------------------------------------------------------
// 在手机上直接打开面板（走无线调试）
// ---------------------------------------------------------------------------

// phonePanelURL 是手机端面板地址，main 里算出局域网地址后写进来。
var phonePanelURL string

// phoneAdb 找 adb：先看这台机器上已有的 platform-tools，再退回 PATH。
func phoneAdb() string {
	for _, p := range []string{
		`D:\dsh\GKD\tools\platform-tools\adb.exe`,
		`C:\platform-tools\adb.exe`,
		`C:\Users\XOS\platform-tools\adb.exe`,
		`D:\platform-tools\adb.exe`,
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 1<<20 {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	return ""
}

// phoneDevices 列一下当前连着的设备（无线调试那台会出现在这里）。
func phoneDevices(adb string) []string {
	out, err := hideWindow(exec.Command(adb, "devices")).Output()
	if err != nil {
		return nil
	}
	var list []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices") {
			continue
		}
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == "device" {
			list = append(list, f[0])
		}
	}
	return list
}

// phoneOpenOnDevice 把面板地址推到手机上：亮屏、别自动灭、用浏览器打开。
// 手机锁屏时 am start 也会先排队，解锁后自己就弹出来。
func phoneOpenOnDevice(url string) (string, error) {
	adb := phoneAdb()
	if adb == "" {
		return "", errors.New("没找到 adb：把 platform-tools 放到 C:\\platform-tools 或装进 PATH")
	}
	devices := phoneDevices(adb)
	if len(devices) == 0 {
		return "", errors.New("adb 没看到手机：先在手机上开「无线调试」并允许这台电脑")
	}
	steps := [][]string{
		{"shell", "svc", "power", "stayon", "true"},
		{"shell", "input", "keyevent", "KEYCODE_WAKEUP"},
		{"shell", "am", "start", "-a", "android.intent.action.VIEW",
			"-c", "android.intent.category.BROWSABLE", "-d", url},
	}
	var log strings.Builder
	for _, args := range steps {
		cmd := hideWindow(exec.Command(adb, append([]string{"-s", devices[0]}, args...)...))
		out, err := cmd.CombinedOutput()
		log.WriteString(strings.TrimSpace(string(out)))
		log.WriteString("\n")
		if err != nil && strings.Contains(string(out), "Error") {
			return strings.TrimSpace(log.String()), errors.New("推送到手机失败：" + strings.TrimSpace(string(out)))
		}
	}
	return strings.TrimSpace(log.String()), nil
}
