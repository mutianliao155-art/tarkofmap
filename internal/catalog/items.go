package catalog

// items.go —— 物品索引与名字归一化（目录模块化重构阶段 2，L1 领域包）。
//
// 以前这份逻辑在根目录 phone_items.go 的 package main 里：手机面板、任务物品判定、
// 鼠标取价三处共用一张 items.json 索引，但谁也没法脱离根包复用。现在整份搬进
// internal/catalog，根目录只留一层同签名转发（catalog_bridge.go），
// internal/peek 直接 import 本包。
//
// 依赖分层铁律：只许 import Go 标准库与 tarkovmap/internal/assets、internal/fsutil。
// 包内自带零外部依赖的纯辅助（runeLen / digitValue / editDistance / asciiOnly），
// 语义与根目录 taskscan.go 里的同名函数逐字等价，**不反向依赖根目录**。
//
// 行为一字未改：三价独立回退（Flea/Avg24/Base 各自 pve→pv）、Price 的
// 「跳蚤→均价→基础价」兜底、歧义别名只留唯一指向、别名表与 byCat 的排序判据。

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"tarkovmap/internal/assets"
	"tarkovmap/internal/fsutil"
)

// ---------------------------------------------------------------------------
// 物品索引（一次解析，别在 handler 里反复读 4.5MB 的 items.json）
// ---------------------------------------------------------------------------

type ItemInfo struct {
	ID    string
	Name  string
	Short string
	Cat   string
	Icon  string
	Slot  int   // 占几格（sl 字段 "1 x 2" → 2）
	Price int64 // 默认 PVE 价（用户只玩 PVE）；pve 段没数才退回 PVP
	// Flea / Avg24 / Base 是「三个价」的**各自原值**，与 Price 并行存在、互不影响：
	// Price 仍然按「跳蚤 → 均价 → 基础价」挑第一个有数的（判「值不值钱」用它），
	// 而鼠标取价浮层要同时把三个口径都摆出来，否则用户看到跳蚤价 12 万、
	// 和商人卖的均价差了 3 倍会以为是 bug。同样先 PVE、没数才退 PVP。
	Flea  int64 // 跳蚤市场价（pve.f → pv.f）
	Avg24 int64 // 24 小时均价（pve.av → pv.av）
	Base  int64 // 商人基础价（pve.b → pv.b）
	// PriceMode 记这次用的是哪一套价："pve" 或 ""（退回 PVP）。
	// 界面上要标出来，否则同一件东西和别处的报价对不上会被当成 bug。
	PriceMode string
	// Lootable 表示 items.json 的 ct 字段非空 —— 也就是它会在某个容器/箱子里刷出来。
	// 近战武器靠这个区分「局内能捡」和「只能任务奖励/Boss 掉落」。
	Lootable bool

	// 归一化名在建库时算一次就存下来。
	//
	// 以前 phoneItemInDesc / phoneItemByName / phoneFindItems / matchInSlotCats 都在循环里
	// 对全库（近万个别名 = 上万次 NormName）现算：手机面板一轮要判几十条，
	// 每条都重复扫一遍全库。归一化是纯函数、输入只有名字，没理由每次重算。
	Norm         string // NormName(Name)
	NormLen      int
	NormShort    string // NormName(Short)
	NormShortLen int
}

// NameNorm 是一个归一化名 + 它的字数（建库时算好，循环里直接用，不再 runeLen）。
type NameNorm struct {
	Text string
	Len  int
}

// Norms 返回全名与简称两个归一化名。返回数组值（不落地到堆），range 它零分配。
func (p *ItemInfo) Norms() [2]NameNorm {
	return [2]NameNorm{{p.Norm, p.NormLen}, {p.NormShort, p.NormShortLen}}
}

// SetNorms 预计算归一化名与字数。建库时调一次，热路径只读。
func (p *ItemInfo) SetNorms() {
	p.Norm = NormName(p.Name)
	p.NormLen = utf8.RuneCountInString(p.Norm)
	p.NormShort = NormName(p.Short)
	p.NormShortLen = utf8.RuneCountInString(p.NormShort)
}

type ItemIndex struct {
	// ByID / Exact / Aliases / ByCat / Sorted 是导出字段：根目录尚未迁出的 phone 域
	// 文件（phone_board / phone_judge / phone_picks / phone_snap）要透明访问它们。
	//
	// Exact 只在「这个别名只对应一件东西」时才有值。
	// 早先是「先到先得」，而 items.json 是 map 迭代顺序随机 —— 同一张截图两次识别
	// 会给出不同的物品（「臂带」这一行有时变「臂带（蓝）」有时变「臂带（Beta）」）。
	ByID    map[string]*ItemInfo
	Exact   map[string]*ItemInfo
	Aliases map[string][]string // 每个规范化别名可能对应的所有物品 id，用来判歧义
	ByCat   map[string][]*ItemInfo
	Sorted  []*ItemInfo // 只放名字（含英文/简称），长的在前
}

// itemStore 缓存物品索引，按 items.json 的 sourceStamp 判重。
// 以前是 sync.Once：items.json 换了（/update-data）之后手机面板还在用启动时那份价格/图标/别名，
// 新物品认不出来、价格全是旧的，只能重启 exe。范式照 taskpoints.go。
var itemStore struct {
	sync.Mutex
	idx   *ItemIndex
	stamp string
}

// LoadItems 读 dir 下的 items.json（磁盘优先、embed 兜底由资产层负责）并返回索引。
func LoadItems(store *assets.Store, dir string) *ItemIndex {
	var raw []byte
	var stamp string
	if store != nil {
		raw = store.LoadLayerFile(dir, "items.json")
		stamp = store.SourceStamp(raw)
	}
	itemStore.Lock()
	defer itemStore.Unlock()
	if itemStore.idx != nil && itemStore.stamp == stamp {
		return itemStore.idx
	}
	idx, ok := BuildItems(raw)
	if !ok {
		// 解析失败不写缓存（否则一次坏文件就让整局判定退化成空），下次请求重试。
		if itemStore.idx != nil {
			return itemStore.idx
		}
		return idx
	}
	itemStore.idx, itemStore.stamp = idx, stamp
	return idx
}

// ResetCache 丢掉缓存（单测换 items.json 时用；生产代码不调）。
func ResetCache() {
	itemStore.Lock()
	itemStore.idx, itemStore.stamp = nil, ""
	itemStore.Unlock()
}

var slotRe = regexp.MustCompile(`(\d+)\s*[xX×*]\s*(\d+)`)

// BuildItems 解析 items.json 的字节，建一张物品索引。
// ok=false 表示解析失败（此时返回的是空索引，调用方按「只剩任务/藏身处」处理）。
func BuildItems(raw []byte) (*ItemIndex, bool) {
	idx := &ItemIndex{ByID: map[string]*ItemInfo{}, Exact: map[string]*ItemInfo{}, Aliases: map[string][]string{}, ByCat: map[string][]*ItemInfo{}}
	var file struct {
		Items map[string]struct {
			N  string   `json:"n"`
			E  string   `json:"e"`
			S  string   `json:"s"`
			C  string   `json:"c"`
			IC string   `json:"ic"`
			SL string   `json:"sl"`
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
		fsutil.LogEvent("phone: items.json 解析失败，判定只剩任务/藏身处")
		return idx, false
	}
	for id, v := range file.Items {
		info := &ItemInfo{ID: id, Name: strings.TrimSpace(v.N), Short: strings.TrimSpace(v.S), Cat: v.C, Icon: v.IC, Slot: 1, Lootable: len(v.CT) > 0}
		info.SetNorms()
		if m := slotRe.FindStringSubmatch(v.SL); len(m) == 3 {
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
		// 三个口径各自独立回退（pve 有数用 pve，没数用 pv），与上面的 Price **互不影响**：
		// Price 是「一个代表价」，这里是「三个口径各自的原值」，两者取值顺序刻意不同
		// —— Price 会在 pve 跳蚤缺失时拿 pve 均价顶上，而 Flea 就该是 0（真的没有跳蚤价）。
		info.Flea = PickPrice(v.PVE.F, v.PV.F)
		info.Avg24 = PickPrice(v.PVE.AV, v.PV.AV)
		info.Base = PickPrice(v.PVE.B, v.PV.B)
		idx.ByID[id] = info
		if info.Cat != "" {
			idx.ByCat[info.Cat] = append(idx.ByCat[info.Cat], info)
		}
		for _, cand := range []string{v.N, v.E, v.S} {
			cand = strings.TrimSpace(cand)
			if runeLen(cand) < 2 {
				continue
			}
			norm := NormName(cand)
			if norm == "" {
				continue
			}
			idx.Aliases[norm] = append(idx.Aliases[norm], id)
			// 别名条目的 Short 存的就是归一化后的名字（BestMatch 直接拿它做包含比对），
			// 同时把 Norm/NormLen 填上：phoneItemInDesc / phoneFindItems 遍历的就是这张表。
			idx.Sorted = append(idx.Sorted, &ItemInfo{
				ID: id, Name: cand, Short: norm,
				Norm: norm, NormLen: utf8.RuneCountInString(norm),
				NormShort: norm, NormShortLen: utf8.RuneCountInString(norm),
			})
		}
	}
	// 只有唯一指向一件物品的别名才进 Exact。歧义别名（「臂带」→ 臂带（Beta）/（蓝）/（为了全人类））
	// 一律不给精确命中 —— 光一个「臂带」根本没法知道是哪条，硬猜就是凭空造物品。
	for norm, ids := range idx.Aliases {
		if len(ids) != 1 {
			continue
		}
		idx.Exact[norm] = idx.ByID[ids[0]]
	}
	sort.SliceStable(idx.Sorted, func(i, j int) bool {
		ri, rj := runeLen(idx.Sorted[i].Name), runeLen(idx.Sorted[j].Name)
		if ri != rj {
			return ri > rj
		}
		return idx.Sorted[i].Name < idx.Sorted[j].Name
	})
	// ByCat 是 map 迭代攒出来的，同一长度的两个候选谁先被看到是随机的。
	// MatchInSlotCats 用「严格大于」择优，长度打平时就会留先到的那个 ——
	// 于是同一张图两次扫可能给出不同的涂装。按名字排序把它钉死。
	for cat := range idx.ByCat {
		list := idx.ByCat[cat]
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Name != list[j].Name {
				return list[i].Name < list[j].Name
			}
			return list[i].ID < list[j].ID
		})
	}
	fsutil.LogEvent("phone: 物品索引 %d 件 / %d 个名字 / %d 个无歧义别名", len(idx.ByID), len(idx.Sorted), len(idx.Exact))
	return idx, true
}

// PickPrice 取「PVE 优先、没数才退回 PVP」的单个口径价格。
// 只给 Flea / Avg24 / Base 用：这三个字段要的是「这个口径本身」，不许跨口径补位
// （pve 没有跳蚤价时 Flea 就该是 0，而不是拿 pve 均价冒充跳蚤价）。
func PickPrice(pve, pv int64) int64 {
	if pve > 0 {
		return pve
	}
	if pv > 0 {
		return pv
	}
	return 0
}

// NormName 把 OCR 读出来的「车 载 急 救 包」压成「车载急救包」，丢掉标点与空格。
func NormName(s string) string {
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
			prevOK := i > 0 && IsASCIIAlnum(rs[i-1])
			nextOK := i+1 < len(rs) && IsASCIIAlnum(rs[i+1])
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

func IsASCIIAlnum(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// ---------------------------------------------------------------------------
// 包内纯辅助（与根目录 taskscan.go 的同名函数逐字等价，不反向依赖根目录）
// ---------------------------------------------------------------------------

// runeLen 按字符数算长度（中文名必须按 rune 而不是 byte 计）。
func runeLen(s string) int { return len([]rune(s)) }

// digitValue 取一个 Unicode 十进制数字的值（'０'→0、'５'→5）；非十进制数字返回 -1。
// unicode 包没有 DigitValue，只能自己按 unicode.Digit 的块表反推：每个数字块的起始就是 0。
func digitValue(r rune) int {
	if r >= '0' && r <= '9' {
		return int(r - '0')
	}
	if r < 0x80 || !unicode.IsDigit(r) {
		return -1
	}
	for _, t := range []*unicode.RangeTable{unicode.Digit} {
		for _, rt := range t.R16 {
			if rt.Stride == 1 && r >= rune(rt.Lo) && r <= rune(rt.Hi) {
				if v := int(r - rune(rt.Lo)); v < 10 {
					return v
				}
			}
		}
		for _, rt := range t.R32 {
			if rt.Stride == 1 && r >= rune(rt.Lo) && r <= rune(rt.Hi) {
				if v := int(r - rune(rt.Lo)); v < 10 {
					return v
				}
			}
		}
	}
	return -1
}

// editDistance 计算两个字符串的编辑距离；超过 cap 就提前返回 cap+1，省得白算。
func editDistance(a, b string, cap int) int {
	la, lb := utf8.RuneCountInString(a), utf8.RuneCountInString(b)
	if d := la - lb; d > cap || -d > cap {
		return cap + 1
	}
	if a == b {
		return 0
	}
	ar, br := []rune(a), []rune(b)
	if d := len(ar) - len(br); d > cap || -d > cap {
		return cap + 1
	}
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		minRow := cur[0]
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			v := prev[j-1] + cost
			if x := prev[j] + 1; x < v {
				v = x
			}
			if x := cur[j-1] + 1; x < v {
				v = x
			}
			cur[j] = v
			if v < minRow {
				minRow = v
			}
		}
		if minRow > cap {
			return cap + 1
		}
		prev, cur = cur, prev
	}
	if prev[len(br)] > cap {
		return cap + 1
	}
	return prev[len(br)]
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
