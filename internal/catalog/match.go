package catalog

// match.go —— 名称 / 槽位 / 并排标签匹配引擎（L1）。手机抓图与鼠标取价共用同一套，
// 以前这两处都在根目录 phone_snap.go 里，靠 package main 共享。
//
// 迁移只改了标识符名字与索引字段的导出（byID→ByID …），判据一字未动：
//   - 一行最多出一件；
//   - 槽位标签不算物品；
//   - 歧义别名不猜（同类别变体取代表作，跨类别放弃）；
//   - 整行优先、拆词只作兜底；
//   - 中心优先（距离由调用方算，本包不碰屏幕）。

import (
	"math"
	"sort"
	"strings"
	"sync"

	"tarkovmap/internal/ocr"
)

// SlotLabels 是装备界面上「槽位名」而不是物品名的那批字。
// 它们和物品名长得一样（「臂带」「狗牌」），以前会被当成物品认出来，
// 于是背包里明明没有臂带，清单里却冒出「臂带（为了全人类）」。
// 判据：这些词单独成行时一定是槽位/分栏标签，永远是噪声。
//
// 只收**背包/装备界面自己的**槽位与分区名。「健康 / 技能 / 地图 / 任务 / 成就 / 转生」
// 是角色界面的顶部全局页签，「买入 / 卖出 / 全部 / 商城」是交易界面的筛选栏，
// 「返回」是按钮 —— 它们在任何界面都会出现，收进来就等于把非背包界面的行
// 也标成了槽位：SlotHint 会算出「健康」这种 hint，而 SlotCats 里没有它的
// 类别，于是「名字里含槽位名」那条兜底反而可能把旁边一行物品认成健康相关的东西。
var slotLabels = map[string]bool{}

// slotList 与 slotLabels 同源，但保留顺序，供「OCR 认错一个字」时做模糊比对。
var slotList []string

var slotOnce sync.Once

// InitSlotLabels 建槽位标签表（幂等）。
func InitSlotLabels() {
	slotOnce.Do(func() {
		for _, s := range []string{
			"耳机", "臂带", "狗牌", "头部装备", "面部装备", "眼部装备", "身体护甲",
			"战术胸挂", "枪套", "刀鞘", "口袋", "背包", "特殊装备栏", "保险箱",
			"主武器吊索", "主武器背部", "快捷栏", "容器", "装备", "总览",
			"抽屉", "搜索中", "尚未搜索",
		} {
			n := NormName(s)
			slotLabels[n] = true
			slotList = append(slotList, n)
		}
	})
}

// SlotLabelOf 判断这一行是不是槽位标签，是就返回它的规范写法。
// OCR 会认错字（「特殊装备栏」→「特殊装各栏」），所以精确比对之后还要允许 1 个字的差错
// —— 槽位标签都是 2~5 个字的短词，错一个字仍然唯一可辨。
func SlotLabelOf(text string) string {
	InitSlotLabels()
	norm := NormName(text)
	if norm == "" {
		return ""
	}
	if slotLabels[norm] {
		return norm
	}
	if runeLen(norm) < 3 {
		return ""
	}
	for _, lab := range slotList {
		if runeLen(lab) < 3 {
			continue
		}
		if d := editDistance(norm, lab, 1); d <= 1 {
			return lab
		}
	}
	return ""
}

// DigitsOnly 判断一行是不是纯数字（耐久 54/54、数量 32 这类肯定不是物品名）。
func DigitsOnly(s string) bool {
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

// labelSegMinGap 是「两个标签之间至少有这么大空隙」的下限（像素）。
// 同一件物品的名字会被 OCR 切成好几个词，词间距只有几个像素；并排两个标签之间是格子边距。
const labelSegMinGap = 6.0

// LabelSegments 把一行 OCR 的词表按词间距切成「并排的标签」。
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
func LabelSegments(r ocr.Row) []string {
	if len(r.Words) < 2 || len(r.Words) > 12 {
		return nil
	}
	if runeLen(NormName(r.Text)) > 40 {
		return nil
	}
	words := append([]ocr.Word(nil), r.Words...)
	sort.SliceStable(words, func(i, j int) bool { return words[i].X < words[j].X })
	var segs []string
	var cur strings.Builder
	prevEnd := 0.0
	for i, w := range words {
		if i > 0 {
			// 空隙判据用当前词的 H 当尺子：字号变了阈值跟着变，
			// 下限 6px 兜住「缩得很小、H*0.8 小到没有判别力」的情形。
			if gap := w.X - prevEnd; gap > math.Max(labelSegMinGap, w.H*0.8) {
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
		if !LabelLooksName(seg) {
			return nil
		}
	}
	return segs
}

// LabelLooksName 判断一段拆出来的文字像不像物品名：
// 归一化后至少 2 字，且至少含一个汉字或 ASCII 字母。
// 纯数字段（「54/54」这种耐久）一律不合格 —— 拆出来的段要是数字，
// 说明空隙判据切在了数量/耐久上，不是两个标签。
func LabelLooksName(seg string) bool {
	norm := NormName(seg)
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

// MatchSplitLabel 是整行匹配失败后的兜底：按词间距拆成并排标签，逐段认。
//
// 返回的 string 是**这一段自己的原文**，调用方要把它写进物品行 Text ——
// 否则用户看到「我认的是这行字」里还是那串对不上的整行，排查时反而误导。
//
// tags 是页面上的槽位标签名（已归一化）。拆出来的段在纯文本规则下认不出时，
// 才用它做槽位收敛；而且要求**所有给出结果的槽位都指向同一件**，否则放弃 ——
// 拆词本来就是兜底，宁可漏一件也不许凭空造一件。
// 一行仍然最多出一件：拆词只取第一个能认出来的段，这是调用方的硬规则。
func MatchSplitLabel(idx *ItemIndex, tags []string, row ocr.Row) (*ItemInfo, string) {
	if idx == nil {
		return nil, ""
	}
	for _, seg := range LabelSegments(row) {
		norm := NormName(seg)
		if runeLen(norm) < 2 || DigitsOnly(norm) {
			continue
		}
		if info := BestMatch(idx, norm); info != nil {
			return info, seg
		}
		if info := MatchInAnySlot(idx, norm, tags); info != nil {
			return info, seg
		}
	}
	return nil, ""
}

// MatchInAnySlot 在给定的一批槽位类别里找，只接受「唯一指向」的结果：
// 任何一个槽位给出不同物品就返回 nil（那说明这个名字本身不含分辨信息）。
func MatchInAnySlot(idx *ItemIndex, norm string, tags []string) *ItemInfo {
	var best *ItemInfo
	for _, tag := range tags {
		if tag == "" || len(SlotCats[tag]) == 0 {
			continue
		}
		info := MatchInSlotCats(idx, norm, tag)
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

// BestMatchWithSlot 先按纯文本规则认；认不出来（或撞上歧义）再用槽位收敛。
func BestMatchWithSlot(idx *ItemIndex, norm string, tags []ocr.Row, row ocr.Row) *ItemInfo {
	if info := BestMatch(idx, norm); info != nil {
		return info
	}
	hint := SlotHint(tags, row)
	// 槽位已知就先在「这个槽位能装的类别」里找。噪声行（「0成就」「孬物资」）
	// 一旦落进「口袋」，拿 5 个字的短串去整个物品库里模糊比对必然撞出东西，
	// 限定在医疗/弹药十几件里就撞不出假货了。
	if hint != "" {
		if info := MatchInSlotCats(idx, norm, hint); info != nil {
			return info
		}
	}
	// 兜底：用别名候选 + 槽位筛。只对「本来就是这个别名」的行有效，不做全库模糊。
	ids := idx.Aliases[norm]
	if len(ids) == 0 {
		return nil
	}
	return PickBySlot(idx, ids, hint)
}

// MatchInSlotCats 在这个槽位允许的类别里做「包含 / 双向前缀」比对。
func MatchInSlotCats(idx *ItemIndex, norm, hint string) *ItemInfo {
	cats := SlotCats[hint]
	if len(cats) == 0 {
		return nil
	}
	var best *ItemInfo
	bestLen := 0
	for _, cat := range cats {
		for _, info := range idx.ByCat[cat] {
			// 归一化名在建库时就算好了（info.Norms），这里不再对全库调 NormName。
			for _, cand := range info.Norms() {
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
		for _, info := range idx.ByCat[cat] {
			for _, cand := range info.Norms() {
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

// BestMatch 从一行 OCR 文本里挑出**唯一**最可能的那件物品。
// 顺序：无歧义全等 → 行里包含的最长库名 → 库名以该行为前缀且剩余最短（OCR 截断）。
//
// 所有三条规则都先过「歧义闸」：如果一个名字在库里指向多件不同物品
// （「BEAR」指向 34 件、「EXFIL」8 件、「臂带」6 件），这行文本本身就不含
// 足以分辨的信息。以前它在包含规则里会随手命中排在前面的那件，
// 于是背包里的臂带标签变成「臂带（Beta）」、BEAR 狗牌变成「BEAR 两片式狗牌」。
func BestMatch(idx *ItemIndex, norm string) *ItemInfo {
	if idx.IsAmbiguous(norm) {
		// 还有一种「安全歧义」：候选虽然多，但都是同一类东西的变体
		//（「6L23」→ 普通弹匣 / 黑红弹匣，「绷带」→ 军用 / 无菌）。
		// 这时取一件代表作就够了 —— 用户要判断的是「这玩意值不值得捡」，
		// 光一个「6L23」也不可能知道具体是哪个涂装。
		// 跨类别的歧义（「BEAR」→ 狗牌/棒球帽/臂带/录音带）仍然拒绝。
		if rep := idx.SameCatRep(norm); rep != nil {
			return rep
		}
		return nil
	}
	if info, ok := idx.Exact[norm]; ok {
		return info
	}
	// 包含：库名整个出现在这一行里。取最长的那个（越具体越可信）：
	// 「6L23 5.45x39 AK-74 30发弹匣」同时被「6L23」和「6L23 5.45x39」命中时选后者。
	//
	// 长度一律读建库时算好的 cand.NormLen（Sorted 里的条目 Short 存的就是归一化名，
	// Norm / NormShort 与它是同一个串，三个长度字段在建库时被写成同一个值）。
	// 以前这层循环每条都调一次 runeLen(cand.Short) 现算 UTF-8 字数：Sorted 有近万个
	// 别名，一张图几十行 OCR，等于每张图白扫几十万次 —— 而长度是纯函数，早就该算一次。
	normLen := runeLen(norm)
	var best *ItemInfo
	bestLen := 0
	for _, cand := range idx.Sorted {
		cn := cand.Short
		cl := cand.NormLen
		if cl < 3 || !strings.Contains(norm, cn) {
			continue
		}
		if idx.IsAmbiguous(cn) {
			continue
		}
		if cl > bestLen {
			if info := idx.ByID[cand.ID]; info != nil {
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
	var alt *ItemInfo
	altRest := 1 << 30
	for _, cand := range idx.Sorted {
		cn := cand.Short
		cl := cand.NormLen
		if cl < 3 {
			continue
		}
		if !strings.HasPrefix(cn, norm) && !strings.Contains(cn, norm) {
			continue
		}
		if idx.IsAmbiguous(cn) {
			continue
		}
		if rest := cl - normLen; rest >= 0 && rest < altRest {
			if info := idx.ByID[cand.ID]; info != nil {
				altRest, alt = rest, info
			}
		}
	}
	if alt != nil && altRest <= 3 {
		return alt
	}
	return nil
}

// SlotCats 把槽位名映射到它可能装的物品类别。
// 装备界面的硬规律：物品名永远画在槽位标签正下方（实测 26~30px，窗口缩放后同步变化）。
// 于是「这行文字属于哪个槽位」是可算的 —— 歧义别名（臂带/BEAR/OTV/EXFIL）
// 就能靠槽位类别收敛到唯一一件，而不是瞎猜。
var SlotCats = map[string][]string{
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

// SlotHint 算出这一行属于哪个槽位：在它上方 8~160px 内、竖向最近的那个槽位标签。
// 横向给 600px 余量 —— 战术胸挂是个 6 列大网格，第 3 列的弹匣离标签 480px 远，
// 但它仍然挂在那个标签下面；而「枪套」(x≈1022) 离右边的摄像头 (x≈1743) 有 723px，
// 必须排除，否则「摄像头」会被认成装在枪套里。
// 竖向优先、横向只做排除与平分：特殊装备栏的标签比它下面的物品高出 123px，
// 那仍然比 100px 外的「枪套」更可信。
func SlotHint(tags []ocr.Row, row ocr.Row) string {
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
			best = NormName(t.Text)
		}
	}
	// 模糊比对过的标签（「特殊装各栏」）在 tags 里存的是原文，这里再规整一次。
	if best != "" {
		if lab := SlotLabelOf(best); lab != "" {
			return lab
		}
	}
	return best
}

// PickBySlot 在有歧义的候选里，按槽位类别挑出唯一的那个。
// 返回 nil 表示槽位也救不了（候选跨了不同类别），这时宁可不认。
//
// 全程按 id 排序后再挑，保证同一张图两次识别结果一致 ——
// ids 来自 map 迭代，不排序会「同样的背包，清单却在变」。
func PickBySlot(idx *ItemIndex, ids []string, hint string) *ItemInfo {
	if hint == "" || len(ids) == 0 {
		return nil
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	wantCats := SlotCats[hint]
	want := map[string]bool{}
	for _, c := range wantCats {
		want[c] = true
	}
	// 第一轮：类别对得上。这一轮最硬 —— 「臂带」槽只会装臂带。
	var hits []*ItemInfo
	for _, id := range sorted {
		info := idx.ByID[id]
		if info == nil || !want[info.Cat] {
			continue
		}
		hits = append(hits, info)
	}
	// 第二轮：名字里含槽位名。狗牌是「交换用物品」类，只能靠名字认（「BEAR 狗牌」含「狗牌」）。
	if len(hits) == 0 {
		for _, id := range sorted {
			info := idx.ByID[id]
			if info == nil {
				continue
			}
			if strings.Contains(NormName(info.Name), hint) {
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
	if pick := PickCrossCat(hits); pick != nil {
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
	var uniq []*ItemInfo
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

// crossCatRank 跨类别歧义的收敛顺序：数字小的优先。
// 只登记**同一件东西的不同包装形态**，也就是「散装 / 整盒」这唯一一类：
// 口袋和胸挂装的是散弹散药，整盒只会在背包里，所以同名的「弹药」永远比「弹药包」更可能是眼前这件。
// 别的跨类别歧义（「BEAR」→ 狗牌/臂带/录音带）是真歧义，表里查不到就照旧放弃。
var crossCatRank = map[string]int{
	"弹药":   0,
	"弹药包":  1,
	"医疗物品": 0,
}

// PickCrossCat 在跨类别的候选里，按「包装形态」优先级收敛到一组。
// 收敛不了（有表外类别、或收敛后仍跨类）返回 nil，让调用方照旧放弃。
func PickCrossCat(hits []*ItemInfo) *ItemInfo {
	if len(hits) < 2 {
		return nil
	}
	bestRank := -1
	for _, h := range hits {
		r, ok := crossCatRank[h.Cat]
		if !ok {
			return nil
		}
		if bestRank < 0 || r < bestRank {
			bestRank = r
		}
	}
	var group []*ItemInfo
	cat := ""
	for _, h := range hits {
		if crossCatRank[h.Cat] != bestRank {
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

// IsAmbiguous 判断这个规范化名字在库里是否指向多件不同物品。
func (idx *ItemIndex) IsAmbiguous(norm string) bool {
	ids := idx.Aliases[norm]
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

// SameCatRep 在「同类别变体」的歧义里挑一件代表作：取最值钱的。
// 价格相同就按 id 字典序取，保证同一张图两次识别给同一个结果 ——
// items.json 是 map 迭代，不排序的话「BEAR 狗牌」有 20 多个同价候选，
// 每次扫都会换一个 id，用户看到的就是「同样的背包，清单却在变」。
// 跨类别返回 nil —— 那说明这个名字本身不含足以分辨的信息。
func (idx *ItemIndex) SameCatRep(norm string) *ItemInfo {
	ids := idx.Aliases[norm]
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
	var best *ItemInfo
	for _, id := range sorted {
		info := idx.ByID[id]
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
