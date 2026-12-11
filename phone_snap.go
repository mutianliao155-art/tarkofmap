package main

import (
	"context"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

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
	OK    bool           `json:"ok"`
	Error string         `json:"error,omitempty"`
	File  string         `json:"file,omitempty"`
	Rows  int            `json:"rows"`
	Total int            `json:"total"`
	New   []phoneLootRow `json:"new"`
	Items []phoneLootRow `json:"items"`
	// Baseline 是老字段，语义是「进这次识别之前基线已经建好了吗」——
	// 为 false 时前端说「第一次抓图只建基线」。老前端（phone.html）还在读它，不许删。
	Baseline bool `json:"baseline"`
	// BaselineBefore / BaselineCreated 把老字段那一句话拆成两个可分辨的事实：
	//   - BaselineBefore：这次识别之前（换局清空之后）是否已经有基线；
	//   - BaselineCreated：这次识别是不是**新建**了基线。
	// 以前只有一个 Baseline，手机端分不清「本来没基线、这次建了」和「本来就没基线、
	// 这次也一件没认出来」，只能靠 new 是否为空猜。
	BaselineBefore  bool  `json:"baselineBefore,omitempty"`
	BaselineCreated bool  `json:"baselineCreated,omitempty"`
	At              int64 `json:"at"`
}

var phoneLastSnap struct {
	sync.Mutex
	reply phoneSnapReply
}

// phoneSlotLabels 是装备界面上「槽位名」而不是物品名的那批字。
// 它们和物品名长得一样（「臂带」「狗牌」），以前会被当成物品认出来，
// 于是背包里明明没有臂带，清单里却冒出「臂带（为了全人类）」。
// 判据：这些词单独成行时一定是槽位/分栏标签，永远是噪声。
//
// 只收**背包/装备界面自己的**槽位与分区名。「健康 / 技能 / 地图 / 任务 / 成就 / 转生」
// 是角色界面的顶部全局页签，「买入 / 卖出 / 全部 / 商城」是交易界面的筛选栏，
// 「返回」是按钮 —— 它们在任何界面都会出现，收进来就等于把非背包界面的行
// 也标成了槽位：phoneSlotHint 会算出「健康」这种 hint，而 phoneSlotCats 里没有它的
// 类别，于是「名字里含槽位名」那条兜底反而可能把旁边一行物品认成健康相关的东西。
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
			"抽屉", "搜索中", "尚未搜索",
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
	// 拆词兜底只认「规范化后的槽位名」（phoneSlotCats 的键就是这套写法），
	// 单独摊一份，省得每段重复归一化 + 模糊比对。
	var tagNames []string
	for _, t := range tags {
		if lab := phoneSlotLabelOf(t.Text); lab != "" {
			tagNames = append(tagNames, lab)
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
		text := row.Text
		if info == nil {
			// 整行认不出时才拆词：两个标签并排画在同一行时，整行原文在库里必然对不上，
			// 但拆开之后每一半都是完整物品名。整行优先是硬规矩 —— 拆词只作兜底。
			var seg string
			if info, seg = phoneMatchSplitLabel(idx, tagNames, row); info != nil {
				text = seg
			}
		}
		if info == nil {
			continue
		}
		if _, dup := hits[info.ID]; dup {
			continue
		}
		hits[info.ID] = &phoneScanItem{ID: info.ID, Name: info.Name, Count: 1, Text: text}
		order = append(order, info.ID)
	}
	out := make([]phoneScanItem, 0, len(order))
	for _, id := range order {
		out = append(out, *hits[id])
	}
	return out
}

// phoneLabelSegMinGap 是「两个标签之间至少有这么大空隙」的下限（像素）。
// 同一件物品的名字会被 OCR 切成好几个词，词间距只有几个像素；并排两个标签之间是格子边距。
const phoneLabelSegMinGap = 6.0

// phoneLabelSegments 把一行 OCR 的词表按词间距切成「并排的标签」。
//
// 装备界面里两个标签常常画在同一行（「绳索 | 螺钉」），OCR 把它们当成一条 OcrLine：
// 整行原文在物品库里对不上，于是两件东西一起丢掉。词框给了切分依据 ——
// 空隙大于 max(6px, 行高*0.8) 就是两个标签。
//
// 返回 nil 表示「这一行不拆，整行回退」。判据刻意严：
//   - 词数 2~12（一个词的格子没有可拆的，十几个词的是一整段句子）；
//   - 整行原文不超过 40 字（长句不是装备界面的标签）；
//   - 每一段都必须像名字（≥2 字、至少含一个汉字或 ASCII 字母），
//     任何一段不合格就整行放弃 —— 只拆一半会凭空造出「第二件物品」；
//   - 段数 < 2 也没意义。
func phoneLabelSegments(r ocrRow) []string {
	if len(r.Words) < 2 || len(r.Words) > 12 {
		return nil
	}
	if runeLen(normPhoneName(r.Text)) > 40 {
		return nil
	}
	words := append([]ocrWord(nil), r.Words...)
	sort.SliceStable(words, func(i, j int) bool { return words[i].X < words[j].X })
	var segs []string
	var cur strings.Builder
	prevEnd := 0.0
	for i, w := range words {
		if i > 0 {
			// 空隙判据用当前词的 H 当尺子：字号变了阈值跟着变，
			// 下限 6px 兜住「缩得很小、H*0.8 小到没有判别力」的情形。
			if gap := w.X - prevEnd; gap > math.Max(phoneLabelSegMinGap, w.H*0.8) {
				segs = append(segs, cur.String())
				cur.Reset()
			}
		}
		cur.WriteString(w.Text)
		if i == 0 || w.X+w.W > prevEnd {
			prevEnd = w.X + w.W
		}
	}
	segs = append(segs, cur.String())
	if len(segs) < 2 {
		return nil
	}
	for _, seg := range segs {
		if !phoneLabelLooksName(seg) {
			return nil
		}
	}
	return segs
}

// phoneLabelLooksName 判断一段拆出来的文字像不像物品名：
// 归一化后至少 2 字，且至少含一个汉字或 ASCII 字母。
// 纯数字段（「54/54」这种耐久）一律不合格 —— 拆出来的段要是数字，
// 说明空隙判据切在了数量/耐久上，不是两个标签。
func phoneLabelLooksName(seg string) bool {
	norm := normPhoneName(seg)
	if runeLen(norm) < 2 {
		return false
	}
	for _, r := range norm {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}

// phoneMatchSplitLabel 是整行匹配失败后的兜底：按词间距拆成并排标签，逐段认。
//
// 返回的 string 是**这一段自己的原文**，调用方要把它写进 phoneScanItem.Text ——
// 否则用户看到「我认的是这行字」里还是那串对不上的整行，排查时反而误导。
//
// tags 是页面上的槽位标签名（已归一化）。拆出来的段在纯文本规则下认不出时，
// 才用它做槽位收敛；而且要求**所有给出结果的槽位都指向同一件**，否则放弃 ——
// 拆词本来就是兜底，宁可漏一件也不许凭空造一件。
// 一行仍然最多出一件：拆词只取第一个能认出来的段，这是 phoneMatchRows 的硬规则。
func phoneMatchSplitLabel(idx *phoneItemIndex, tags []string, row ocrRow) (*phoneItemInfo, string) {
	if idx == nil {
		return nil, ""
	}
	for _, seg := range phoneLabelSegments(row) {
		norm := normPhoneName(seg)
		if runeLen(norm) < 2 || phoneDigitsOnly(norm) {
			continue
		}
		if info := bestPhoneMatch(idx, norm); info != nil {
			return info, seg
		}
		if info := matchInAnySlot(idx, norm, tags); info != nil {
			return info, seg
		}
	}
	return nil, ""
}

// matchInAnySlot 在给定的一批槽位类别里找，只接受「唯一指向」的结果：
// 任何一个槽位给出不同物品就返回 nil（那说明这个名字本身不含分辨信息）。
func matchInAnySlot(idx *phoneItemIndex, norm string, tags []string) *phoneItemInfo {
	var best *phoneItemInfo
	for _, tag := range tags {
		if tag == "" || len(phoneSlotCats[tag]) == 0 {
			continue
		}
		info := matchInSlotCats(idx, norm, tag)
		if info == nil {
			continue
		}
		if best == nil {
			best = info
			continue
		}
		if info.ID != best.ID {
			return nil
		}
	}
	return best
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
// （「BEAR」指向 34 件、「EXFIL」8 件、「臂带」6 件），这行文本本身就不含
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
	//
	// 长度一律读建库时算好的 cand.NormLen（sorted 里的条目 Short 存的就是归一化名，
	// Norm / NormShort 与它是同一个串，三个长度字段在建库时被写成同一个值）。
	// 以前这层循环每条都调一次 runeLen(cand.Short) 现算 UTF-8 字数：sorted 有近万个
	// 别名，一张图几十行 OCR，等于每张图白扫几十万次 —— 而长度是纯函数，早就该算一次。
	normLen := runeLen(norm)
	var best *phoneItemInfo
	bestLen := 0
	for _, cand := range idx.sorted {
		cn := cand.Short
		cl := cand.NormLen
		if cl < 3 || !strings.Contains(norm, cn) {
			continue
		}
		if idx.isAmbiguous(cn) {
			continue
		}
		if cl > bestLen {
			if info := idx.byID[cand.ID]; info != nil {
				bestLen, best = cl, info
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
	if normLen < 3 {
		return nil
	}
	var alt *phoneItemInfo
	altRest := 1 << 30
	for _, cand := range idx.sorted {
		cn := cand.Short
		cl := cand.NormLen
		if cl < 3 {
			continue
		}
		if !strings.HasPrefix(cn, norm) && !strings.Contains(cn, norm) {
			continue
		}
		if idx.isAmbiguous(cn) {
			continue
		}
		if rest := cl - normLen; rest >= 0 && rest < altRest {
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
	"战术胸挂":  {"胸挂", "战术胸挂", "弹匣", "弹药", "弹药包", "投掷物", "医疗物品", "钥匙", "交换用物品", "武器"},
	"臂带":    {"臂带"},
	"狗牌":    {"狗牌"},
	"耳机":    {"耳机"},
	"枪套":    {"枪套"},
	"刀鞘":    {"近战武器"},
	"背包":    {"背包"},
	"特殊装备栏": {"特殊装备", "任务剧情道具"},
	"保险箱":   {"安全箱"},
	"口袋":    {"弹药", "投掷物", "医疗物品", "交换用物品", "钥匙", "食品", "弹药包"},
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
	"弹药":   0,
	"弹药包":  1,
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

// ---------------------------------------------------------------------------
// 抓图：防重入、目录读取、Context 取消
// ---------------------------------------------------------------------------

const (
	// phoneSnapWait 是按了截图键之后等「新文件出现」的总预算。
	phoneSnapWait = 6 * time.Second
	// phoneSnapPoll 是轮询截图目录的间隔。
	phoneSnapPoll = 260 * time.Millisecond
	// phoneSnapOCRTimeout 是整次抓图 OCR 的总预算（1.0 + 2.0 两档共享）。
	phoneSnapOCRTimeout = 25 * time.Second
	// errPhoneSnapBusy 是「上一张还在认」的固定回包文案：手机连点两下时第二个请求读到的就是它。
	errPhoneSnapBusy = "正在识别上一张，请稍候"
)

// phoneSnapBusy 是包级「抓图在途」标记，用原子比较交换抢。
//
// 为什么必须有：手机连点两下「抓一张」（或页面重发）时，两个请求都会走
// listShotFiles 取基线、各按一次截图键，于是两次抓图都在等「新截图」：
// 先完成的那次把另一张图的文件也算成自己的，清单里凭空多出上一张的东西，
// 而游戏那边被多按了一次键。抢不到锁就直接拒绝，**绝不再按截图键**。
var phoneSnapBusy atomic.Bool

// tryBeginPhoneSnap / endPhoneSnap 是这把锁的唯一入口，单测直接驱动它们。
func tryBeginPhoneSnap() bool { return phoneSnapBusy.CompareAndSwap(false, true) }
func endPhoneSnap()           { phoneSnapBusy.Store(false) }

// phoneForegroundFn / phonePressShotFn 是抓图链路里「碰外部世界」的两步，做成变量是为了
// 单测能在不切游戏窗口、不真的按截图键的前提下走到目录读取 / 取消分支。生产代码不替换。
var (
	phoneForegroundFn = foregroundTarkov
	phonePressShotFn  = pressShotKey
)

// phoneSnapCanceled 把 ctx 的取消/超时折成手机端能读的一句话；ctx 还活着时返回 nil。
// 文案必须说清「没识别完」：被取消时既没有新截图、也没动清单。
func phoneSnapCanceled(ctx context.Context) error {
	switch err := ctx.Err(); err {
	case nil:
		return nil
	case context.DeadlineExceeded:
		return errPhoneSnap("抓图超时：没等到/没认完，再点一次「抓一张」")
	default:
		return errPhoneSnap("抓图已取消：页面关了或请求断了，抓图没做完，再点一次「抓一张」")
	}
}

// phoneShotNames 读当前截图目录里的文件名集合，作为「按截图键之前已经有哪些图」的基线。
// 读不到目录必须把错误交回去，不能拿空集合硬跑（见 phoneSnapCtx 的说明）。
func phoneShotNames(folder string) (map[string]bool, error) {
	files, err := listShotFiles(folder)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(files))
	for _, f := range files {
		names[f.Name] = true
	}
	return names, nil
}

// phoneSnap 按一次截图键，等新文件出来，再 OCR。返回新截图路径。
// 无超时的调用方走这里；要能中途放弃（页面关了 / 请求被取消）就用 phoneSnapCtx。
func phoneSnap(folder string) (string, []ocrRow, error) {
	return phoneSnapCtx(context.Background(), folder)
}

// phoneSnapCtx 是抓图本体，带 Context 取消/超时：
//   - 在途互斥锁在 listShotFiles / pressShotKey **之前**抢，抢不到立刻回「正在识别上一张」；
//   - 等新截图的轮询循环里每次等待都 select ctx.Done()，取消立即退出；
//   - OCR 前后各查一次 ctx，取消就不把结果交回去（handler 因此不会 ingestPhoneRows）；
//   - ctx 的 deadline 比内置预算更早时以 ctx 为准，OCR 也只拿剩余时间。
func phoneSnapCtx(ctx context.Context, folder string) (string, []ocrRow, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// 锁只能在这一层抢：phoneSnap 已经委托过来，两个入口共用同一把锁，
	// 若外面再加一层就是自己等自己。
	if !tryBeginPhoneSnap() {
		return "", nil, errPhoneSnap(errPhoneSnapBusy)
	}
	defer endPhoneSnap()

	if err := phoneSnapCanceled(ctx); err != nil {
		return "", nil, err
	}
	if !phoneForegroundFn() {
		return "", nil, errPhoneSnap("游戏不在前台：先切回游戏再点「抓一张」")
	}
	// 读不到目录就直接报错。以前 err != nil 时带着空 before 继续，于是目录里最近那张
	// 旧图（或上一张刚抓的）会被当成「这次新出的」去 OCR —— 用户看到「抓了张旧图」，
	// 回包却一切正常，这是最坏的一种静默。
	before, err := phoneShotNames(folder)
	if err != nil {
		return "", nil, errPhoneSnap("读不到截图目录：" + err.Error())
	}
	if currentShotKey().Name == "" {
		refreshShotKey()
	}
	phonePressShotFn()
	deadline := time.Now().Add(phoneSnapWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var newest string
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", nil, phoneSnapCanceled(ctx)
		case <-time.After(phoneSnapPoll):
		}
		files, err := listShotFiles(folder)
		if err != nil {
			return "", nil, errPhoneSnap("读不到截图目录：" + err.Error())
		}
		var best shotFile
		for _, f := range files {
			if before[f.Name] {
				continue
			}
			if best.Name == "" || f.Mod.After(best.Mod) {
				best = f
			}
		}
		if best.Name != "" {
			newest = filepath.Join(folder, best.Name)
			updateLatestShot(best.Name)
			break
		}
	}
	if err := phoneSnapCanceled(ctx); err != nil {
		return "", nil, err
	}
	if newest == "" {
		return "", nil, errPhoneSnap("按了截图键，但 6 秒内没有新截图：检查游戏里截图键是否可用")
	}
	if err := phoneSnapCanceled(ctx); err != nil {
		return newest, nil, err
	}
	budget := phoneSnapOCRTimeout
	if d, ok := ctx.Deadline(); ok {
		if left := time.Until(d); left < budget {
			budget = left
		}
	}
	if budget <= 0 {
		if err := phoneSnapCanceled(ctx); err != nil {
			return newest, nil, err
		}
		return newest, nil, errPhoneSnap("抓图超时：没剩下时间做识别，再点一次「抓一张」")
	}
	rows, err := ocrRowsMulti(newest, budget)
	if err != nil {
		return newest, nil, errPhoneSnap("OCR 失败：" + err.Error())
	}
	// OCR 期间被取消（页面关了 / 请求超时）：结果丢掉，别让调用方把它并进清单。
	if err := phoneSnapCanceled(ctx); err != nil {
		return newest, nil, err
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

// phoneSeen 记「这一局已经记过账的物品键」（ID+Name），与 phone-loot.json 的
// 400 条滑动窗口解耦。
//
// 为什么不能只拿文件里的条目当「已知」：phone-loot.json 只保留最新 400 条
// （否则一局几百张图会把文件撑到几 MB），更早的条目会被截掉。截断后的下一次抓图
// 若只按文件内容判「新增」，那件早已记过账的旧东西就会被重新 append 一遍，
// 手机「拿到」页报一次「刚拿到」—— 这就是「截断复活」。
// 这份集合只参与「是不是新增」的判断：不显示、不落盘、换局清空。
var phoneSeen struct {
	mu   sync.Mutex
	raid string
	keys map[string]bool
}

// phoneLootMaxItems 是 phone-loot.json 里保留的条目上限（最新 N 条）。
const phoneLootMaxItems = 400

// phoneSeenKeysForRaidLocked 返回本局「已经记过账的物品键」集合，换局时重建。
// 调用方必须已持 phoneLootStore 锁（为的是与 updatePhoneLootForRaid 的换局判断同拍），
// 且**只读**它：本批新键要等写盘成功之后由 phoneRememberSeen 并入，
// 否则写盘失败时改了内存集合，用户重试会被静默吞掉。
func phoneSeenKeysForRaidLocked(raidID string) map[string]bool {
	phoneSeen.mu.Lock()
	defer phoneSeen.mu.Unlock()
	if phoneSeen.keys == nil || phoneSeen.raid != raidID {
		phoneSeen.raid = raidID
		phoneSeen.keys = map[string]bool{}
	}
	return phoneSeen.keys
}

// phoneRememberSeen 在事务**写盘成功之后**才把本批键并入本局已见集合。
func phoneRememberSeen(raidID string, keys []string) {
	if len(keys) == 0 {
		return
	}
	phoneSeen.mu.Lock()
	defer phoneSeen.mu.Unlock()
	if phoneSeen.keys == nil || phoneSeen.raid != raidID {
		phoneSeen.raid = raidID
		phoneSeen.keys = map[string]bool{}
	}
	for _, k := range keys {
		phoneSeen.keys[k] = true
	}
}

// resetPhoneSeen 清掉这份内存集合（单测用：它跨用例存活，不清会互相串）。
func resetPhoneSeen() {
	phoneSeen.mu.Lock()
	phoneSeen.raid = ""
	phoneSeen.keys = nil
	phoneSeen.mu.Unlock()
}

// trimPhoneLootItems 只保留最新 phoneLootMaxItems 条，并另开一份切片。
// 另开一份是因为 items[len-N:] 与整份 items 共享底层数组，内存里会一直挂着
// 被截掉的那几百条（一局下来就是几千条）。
func trimPhoneLootItems(items []phoneLootSaved) []phoneLootSaved {
	if len(items) <= phoneLootMaxItems {
		return items
	}
	out := make([]phoneLootSaved, phoneLootMaxItems)
	copy(out, items[len(items)-phoneLootMaxItems:])
	return out
}

// ingestPhoneRows 把识别结果并进已拿清单：第一次只建基线，之后只把新增的标成「刚拿到」。
//
// 判决（认出来的是什么东西、值不值得留）先算好 —— 它只读 tasks / 进度，不碰清单；
// 真正改清单的部分交给 updatePhoneLootForRaid 在**一次**持锁事务里做：
// 「换局判断 + 清空 + 写入」原子完成，避免和另一局的抓图 / 手机上的 +1 互相盖掉。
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

	// 写盘成功之后才并进「已见」集合的键（见 phoneSeen 的说明）。
	var addSeen []string
	_, err := updatePhoneLootForRaid("", raidID, func(f *phoneLootFile) {
		// known 收两份：文件里还在的条目 + 本局所有记过账的键（跨 400 条截断保留）。
		// 另开一份局部 map，别直接往 phoneSeen 里写：事务失败时它不该被污染。
		seen := phoneSeenKeysForRaidLocked(raidID)
		known := make(map[string]bool, len(seen)+len(f.Items))
		for k := range seen {
			known[k] = true
		}
		for _, old := range f.Items {
			known[old.ID+old.Name] = true
		}
		// 进入 fn 时 f.Baseline 已经是「换局之后」的状态：换局会把它重置成 false。
		baselineBefore := f.Baseline
		reply.Baseline = baselineBefore
		reply.BaselineBefore = baselineBefore
		reply.BaselineCreated = !baselineBefore
		reply.New = nil
		for i, it := range items {
			key := it.ID + it.Name
			switch {
			case baselineBefore && !known[key]:
				judged[i].Fresh = true
				reply.New = append(reply.New, judged[i])
				f.Items = append(f.Items, phoneLootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
				addSeen = append(addSeen, key)
			case !baselineBefore:
				// 建基线：只记账，不报新增
				f.Items = append(f.Items, phoneLootSaved{ID: it.ID, Name: it.Name, Count: it.Count, At: now, Text: it.Text})
				known[key] = true
				addSeen = append(addSeen, key)
			}
		}
		if !baselineBefore {
			f.Baseline = true
		}
		f.Items = trimPhoneLootItems(f.Items)
	})
	// Fresh 标记是在锁里定的，回填给响应里的那批行。
	reply.Items = judged
	if err != nil {
		reply.Error = "已拿清单没写下去：" + err.Error()
	} else {
		phoneRememberSeen(raidID, addSeen)
	}
	phoneLastSnap.Lock()
	phoneLastSnap.reply = reply
	phoneLastSnap.Unlock()
	return reply
}
