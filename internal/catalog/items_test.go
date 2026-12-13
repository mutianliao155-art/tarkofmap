package catalog

// items_test.go —— 物品索引与匹配引擎的核心判据（纯合成数据，不读磁盘）。
//
// 两条用例是从根目录整段迁过来的（迁出自 phone_item_index_test.go 与 peek_test.go）：
//   - TestPhoneItemNormsWeirdNames：归一化对空格 / 全角数字 / OCR 假连字符 / 英文大写的处理；
//   - TestPhoneItemsFleaAvg24Base：三价各自独立回退 + Price 的老语义。
//
// 其余是本单补的匹配边界：歧义闸、同类别代表作、槽位收敛、最长包含、
// 纯数字行与并排标签拆分 —— 这些判据以前只能靠真实截图回放来碰，迁包时一并钉在合成库上。

import (
	"testing"
	"unicode/utf8"

	"tarkovmap/internal/ocr"
)

// TestPhoneItemNormsWeirdNames 专挑归一化会改字的几种写法：空格、全角数字、
// 被 OCR 认成汉字「一」的连字符、点号。
func TestPhoneItemNormsWeirdNames(t *testing.T) {
	raw := []byte(`{"items":{
		"a1":{"n":"车 载 急 救 包","s":"急救包"},
		"a2":{"n":"PR-MK2突击型","s":""},
		"a3":{"n":"车载急救包 ２","s":"·"},
		"a4":{"n":"SanDisk Extreme PRO","e":"SSD"}
	}}`)
	idx, ok := BuildItems(raw)
	if !ok {
		t.Fatal("合成 items.json 解析失败")
	}
	cases := map[string]string{
		"a1": "车载急救包",    // 空格全去掉
		"a2": "prmk2突击型", // 大写降下来、连字符去掉
		"a3": "车载急救包2",   // 全角 ２ 折成半角 2
	}
	for id, want := range cases {
		info := idx.ByID[id]
		if info == nil {
			t.Fatalf("合成数据里缺 %s", id)
		}
		if info.Norm != want {
			t.Fatalf("%s 的归一化名应该是 %q，实际 %q", id, want, info.Norm)
		}
		if info.NormLen != utf8.RuneCountInString(want) {
			t.Fatalf("%s 的字数不对：%d vs %d", id, info.NormLen, utf8.RuneCountInString(want))
		}
	}
	if got := idx.ByID["a4"].Norm; got != "sandiskextremepro" {
		t.Fatalf("英文名归一化不对：%q", got)
	}
	// 别名条目也必须有 Norm：phoneItemInDesc / phoneFindItems 遍历的就是这张表。
	for _, info := range idx.Sorted {
		if info.Norm == "" {
			t.Fatalf("别名条目 %s/%q 没有 Norm", info.ID, info.Name)
		}
		if info.NormLen != utf8.RuneCountInString(info.Norm) {
			t.Fatalf("别名条目 %s 的字数不对：%d", info.ID, info.NormLen)
		}
	}
}

// TestPhoneItemsFleaAvg24Base 验三个价各自独立回退，同时把 Price 的老语义逐件对账。
//
// Price 的规矩（不许变）：PVE 的 跳蚤 → 均价 → 基础价，都没有才退 PVP 的同三条。
// Flea/Avg24/Base 的规矩（新增）：每个口径各自 pve 优先、没数退 pv 的**同一个口径**，
// 绝不跨口径补位 —— 所以「pve 没有跳蚤价、只有均价」时 Price 拿均价顶上，而 Flea 是 0。
func TestPhoneItemsFleaAvg24Base(t *testing.T) {
	raw := []byte(`{"items":{
		"all":{"n":"三价都有","pve":{"f":100,"av":90,"b":80},"pv":{"f":10,"av":9,"b":8}},
		"noFleaPve":{"n":"pve 缺跳蚤","pve":{"av":90,"b":80},"pv":{"f":10,"av":9,"b":8}},
		"pvOnly":{"n":"只有 pvp","pv":{"f":10,"av":9,"b":8}},
		"basePve":{"n":"pve 只有基础价","pve":{"b":80}},
		"empty":{"n":"一个价都没有"}
	}}`)
	idx, ok := BuildItems(raw)
	if !ok {
		t.Fatal("合成 items.json 解析失败")
	}

	type want struct {
		price       int64
		mode        string
		flea, avg24 int64
		base        int64
	}
	cases := map[string]want{
		// pve 三段全有：Price 走 pve.f，三价全取 pve。
		"all": {100, "pve", 100, 90, 80},
		// pve 缺 f：Price 拿 pve.av 顶上（老语义），Flea 退到 pv.f（同口径回退）。
		"noFleaPve": {90, "pve", 10, 90, 80},
		// 只有 pvp：PriceMode 必须是空串（界面靠它标「这是 PVP 价」）。
		"pvOnly": {10, "", 10, 9, 8},
		// pve 只有基础价：Price=80，Flea/Avg24 都是 0（不许拿 pv 补，pv 本来也空）。
		"basePve": {80, "pve", 0, 0, 80},
		"empty":   {0, "", 0, 0, 0},
	}
	for id, w := range cases {
		info := idx.ByID[id]
		if info == nil {
			t.Fatalf("合成库里缺 %s", id)
		}
		if info.Price != w.price || info.PriceMode != w.mode {
			t.Fatalf("%s 的 Price 语义变了：得到 Price=%d mode=%q，want %d/%q",
				id, info.Price, info.PriceMode, w.price, w.mode)
		}
		if info.Flea != w.flea || info.Avg24 != w.avg24 || info.Base != w.base {
			t.Fatalf("%s 的三个价不对：Flea=%d Avg24=%d Base=%d，want %d/%d/%d",
				id, info.Flea, info.Avg24, info.Base, w.flea, w.avg24, w.base)
		}
	}

	// 三价与 Price 必须能同时存在且不互相顶替：noFleaPve 就是活证据 ——
	// Price=90（均价顶位）而 Flea=10，两者差 9 倍，界面上要能分得清。
	if info := idx.ByID["noFleaPve"]; info.Price == info.Flea {
		t.Fatalf("Price 与 Flea 被混成一个值了（都是 %d）：Price 会跨口径补位，Flea 不会", info.Price)
	}
}

// matchTestIndex 是匹配边界用例共用的合成库：
//   - 唯一别名 / 长名的前缀补全 / 同类别变体歧义 / 跨类别歧义 / 纯 ASCII 短名歧义
//     五种名字各一组，覆盖 BestMatch 的三条规则与歧义闸。
func matchTestIndex(t *testing.T) *ItemIndex {
	t.Helper()
	raw := []byte(`{"items":{
		"rope01":{"n":"绳索","e":"Rope","c":"交换用物品","pve":{"f":3000}},
		"screw01":{"n":"螺钉","e":"Screw","c":"交换用物品","pve":{"f":2000}},
		"whole01":{"n":"绳索 螺钉","e":"Rope Screw","c":"交换用物品","pve":{"f":9000}},
		"sas32":{"n":"SAS硬盘","e":"SAS HDD","c":"电子元件","pve":{"f":5000}},
		"sas64":{"n":"SAS硬盘64G","e":"SAS HDD 64G","c":"电子元件","pve":{"f":7000}},
		"band_blue":{"n":"臂带（蓝）","e":"Armband Blue","s":"臂带","c":"臂带","pve":{"f":4000}},
		"band_beta":{"n":"臂带（Beta）","e":"Armband Beta","s":"臂带","c":"臂带","pve":{"f":9000}},
		"bear":{"n":"BEAR 狗牌","e":"BEAR","c":"狗牌","pve":{"f":1000}},
		"bear_hat":{"n":"BEAR 棒球帽","e":"BEAR","c":"头部装饰","pve":{"f":2000}},
		"ps545":{"n":"PS 5.45","e":"PS","c":"弹药","pve":{"f":100}},
		"ps762":{"n":"PS 7.62","e":"PS","c":"弹药","pve":{"f":200}}
	}}`)
	idx, ok := BuildItems(raw)
	if !ok {
		t.Fatal("合成 items.json 解析失败")
	}
	return idx
}

// TestBestMatchLongestContainment 整行里含多个库名时取最长的那件，读残时按前缀补全。
func TestBestMatchLongestContainment(t *testing.T) {
	idx := matchTestIndex(t)

	// 整行原文同时含「绳索」与「绳索 螺钉」：必须取更长的那个（越具体越可信）。
	if got := BestMatch(idx, NormName("绳索 螺钉 x2")); got == nil || got.ID != "whole01" {
		t.Fatalf("最长包含规则没生效：%+v", got)
	}
	// OCR 把名字读短了：库名以这一行为前缀，剩余 3 字以内要补全。
	if got := BestMatch(idx, NormName("SAS硬盘")); got == nil || got.ID != "sas32" {
		t.Fatalf("前缀补全没有命中 sas32：%+v", got)
	}
	// 无歧义的短别名仍走 Exact。
	if got := BestMatch(idx, NormName("螺钉")); got == nil || got.ID != "screw01" {
		t.Fatalf("精确别名没命中：%+v", got)
	}
}

// TestBestMatchAmbiguityGate 歧义闸的两条出口：
// 同类别变体取最值钱的代表作，跨类别一律拒绝。
//
// 判别力：把歧义闸去掉后「臂带」会随手命中 map 里先出现的那件（这是历史上
// 「同一张图两次识别给出不同物品」的根因），而「BEAR」会跨类别乱认。
func TestBestMatchAmbiguityGate(t *testing.T) {
	idx := matchTestIndex(t)

	// 「臂带」在库里指向两件同类别变体：取贵的那个（band_beta），且必须稳定。
	for i := 0; i < 5; i++ {
		got := BestMatch(idx, NormName("臂带"))
		if got == nil || got.ID != "band_beta" {
			t.Fatalf("同类别歧义没有取最值钱的那件：第 %d 次得到 %+v", i, got)
		}
	}
	// 「BEAR」跨了狗牌/头部装饰两个类别：拒绝猜测。
	if got := BestMatch(idx, NormName("BEAR")); got != nil {
		t.Fatalf("跨类别歧义被猜出来了：%+v", got)
	}
	// 纯 ASCII 短名（PS）的变体是不同型号，不做「取代表作」的妥协。
	if got := BestMatch(idx, NormName("PS")); got != nil {
		t.Fatalf("ASCII 短名歧义被猜出来了：%+v", got)
	}
	// 唯一指向的别名照样能命中（歧义闸不能把正常路径一起关掉）。
	if got := BestMatch(idx, NormName("Rope")); got == nil || got.ID != "rope01" {
		t.Fatalf("唯一别名被歧义闸误伤：%+v", got)
	}
}

// TestMatchInSlotCatsAndSlotHint 槽位收敛：已知槽位时只在该槽位的类别里比对，
// 并验证 SlotHint 的「竖向优先、横向 600px 排除」。
func TestMatchInSlotCatsAndSlotHint(t *testing.T) {
	idx := matchTestIndex(t)
	InitSlotLabels()

	// 槽位限定在「背包」里时，交换用物品不在它的类别表内 → 不许命中。
	if got := MatchInSlotCats(idx, NormName("绳索 螺钉"), "保险箱"); got != nil {
		t.Fatalf("槽位类别之外的物品被认出来了：%+v", got)
	}
	// 槽位标签本身永远不算物品。
	if lab := SlotLabelOf("战术胸挂"); lab == "" {
		t.Fatal("「战术胸挂」不再是槽位标签")
	}
	// digitsOnly 判据：耐久/数量行不是物品名。
	for _, s := range []string{"", "54", "5454"} {
		if !DigitsOnly(s) {
			t.Fatalf("%q 应该被判成纯数字", s)
		}
	}
	if DigitsOnly("6l23") {
		t.Fatal("含字母的行不该被判成纯数字")
	}

	// SlotHint：物品在标签正下方 30px → 归属该标签。
	tag := ocr.Row{X: 100, Y: 100, W: 80, H: 16, Text: "口袋"}
	row := ocr.Row{X: 110, Y: 130, W: 60, H: 14, Text: "弹药"}
	if got := SlotHint([]ocr.Row{tag}, row); got != SlotLabelOf("口袋") {
		t.Fatalf("正下方的行没归到「口袋」：%q", got)
	}
	// 横向超出 600px 的标签必须排除（不然「摄像头」会被认成装在枪套里）。
	far := ocr.Row{X: 900, Y: 100, W: 80, H: 16, Text: "枪套"}
	if got := SlotHint([]ocr.Row{far}, ocr.Row{X: 110, Y: 130, W: 60, H: 14}); got != "" {
		t.Fatalf("横向超出 600px 的标签仍然生效：%q", got)
	}
	// 竖向超出 160px 的标签不生效（物品不在它下面）。
	if got := SlotHint([]ocr.Row{{X: 100, Y: 0, W: 80, H: 16, Text: "口袋"}}, ocr.Row{X: 110, Y: 300, W: 60, H: 14}); got != "" {
		t.Fatalf("竖向超出 160px 的标签仍然生效：%q", got)
	}
}

// TestLabelSegmentsAndSplitLabel 并排标签拆分与「一行最多出一件」的兜底规则。
func TestLabelSegmentsAndSplitLabel(t *testing.T) {
	idx := matchTestIndex(t)
	row := ocr.Row{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 螺钉", Words: []ocr.Word{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	segs := LabelSegments(row)
	if len(segs) != 2 || segs[0] != "绳索" || segs[1] != "螺钉" {
		t.Fatalf("并排标签没拆开：%v", segs)
	}
	// 间距不足（3px）不拆：那是同一件物品被 OCR 切开的词。
	tight := ocr.Row{X: 10, Y: 20, W: 130, H: 12, Text: "绳索螺钉", Words: []ocr.Word{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 73, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}}
	if segs := LabelSegments(tight); segs != nil {
		t.Fatalf("间距不足却拆开了：%v", segs)
	}
	// 含纯数字段（耐久 / 数量）整行回退。
	numeric := ocr.Row{X: 10, Y: 20, W: 320, H: 12, Text: "绳索 54", Words: []ocr.Word{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "54"},
	}}
	if segs := LabelSegments(numeric); segs != nil {
		t.Fatalf("含纯数字段必须整行回退：%v", segs)
	}

	// 整行在库里对不上时，拆词取第一段；返回的必须**是那一段自己的原文**。
	info, text := MatchSplitLabel(idx, nil, ocr.Row{X: 10, Y: 20, W: 320, H: 12, Text: "绳索|螺钉", Words: []ocr.Word{
		{X: 10, Y: 20, W: 60, H: 12, Text: "绳索"},
		{X: 190, Y: 20, W: 60, H: 12, Text: "螺钉"},
	}})
	if info == nil || info.ID != "rope01" {
		t.Fatalf("拆词兜底没认出第一段：%+v", info)
	}
	if text != "绳索" {
		t.Fatalf("拆词命中必须回该段原文，实际 %q", text)
	}
	// 整行本身在库里（「绳索 螺钉」也是物品）时 MatchSplitLabel 不会被调用，
	// 但即使调用也只取第一段 —— 一行最多出一件这条规矩不变。
	info, _ = MatchSplitLabel(idx, nil, row)
	if info == nil || info.ID != "rope01" {
		t.Fatalf("拆词命中顺序变了：%+v", info)
	}
}

// TestPickCrossCatAndPickBySlot 跨类别收敛只对「散装/整盒」这一种包装形态成立。
func TestPickCrossCatAndPickBySlot(t *testing.T) {
	loose := &ItemInfo{ID: "a", Name: "PS 弹药", Cat: "弹药", Price: 100}
	box := &ItemInfo{ID: "b", Name: "PS 弹药包", Cat: "弹药包", Price: 900}
	if got := PickCrossCat([]*ItemInfo{box, loose}); got == nil || got.ID != "a" {
		t.Fatalf("散装/整盒没有按包装形态收敛到「弹药」：%+v", got)
	}
	// 表外类别（狗牌 / 头部装饰）是真歧义：放弃。
	tag := &ItemInfo{ID: "c", Name: "BEAR 狗牌", Cat: "狗牌"}
	hat := &ItemInfo{ID: "d", Name: "BEAR 棒球帽", Cat: "头部装饰"}
	if got := PickCrossCat([]*ItemInfo{tag, hat}); got != nil {
		t.Fatalf("跨类别真歧义被收敛了：%+v", got)
	}
	// 单件候选不算「跨类别」。
	if got := PickCrossCat([]*ItemInfo{loose}); got != nil {
		t.Fatalf("单件候选不该走跨类别收敛：%+v", got)
	}

	idx := matchTestIndex(t)
	// 槽位已知时，同名候选里只留类别对得上的那件。
	ids := idx.Aliases[NormName("臂带")]
	if got := PickBySlot(idx, ids, "臂带"); got == nil {
		t.Fatalf("「臂带」槽位没收敛出结果（候选 %v）", ids)
	}
	// 空槽位 / 空候选一律 nil。
	if got := PickBySlot(idx, ids, ""); got != nil {
		t.Fatalf("没有槽位 hint 时不该猜：%+v", got)
	}
	if got := PickBySlot(idx, nil, "臂带"); got != nil {
		t.Fatalf("空候选里不该出结果：%+v", got)
	}
}
